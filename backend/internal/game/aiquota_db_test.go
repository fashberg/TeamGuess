package game_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/teamguess/backend/internal/config"
	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/leaderboard"
	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/store"
)

// TestProcessQuestionAIQuota: moderation counts against the daily quota; beyond it the question stays
// pending (ai_quota), the sweep skips it, the moderation filter shows it, an admin retry bypasses the limit.
func TestProcessQuestionAIQuota(t *testing.T) {
	if os.Getenv("SKIP_DB_TESTS") != "" {
		t.Skip("SKIP_DB_TESTS gesetzt")
	}
	cfg := config.Load()
	ctx := context.Background()
	d, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabaseApp)
	if err != nil {
		t.Skipf("keine Datenbank: %v", err)
	}
	t.Cleanup(d.Close)
	opt, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		t.Skipf("redis url: %v", err)
	}
	rdb := redis.NewClient(opt)
	t.Cleanup(func() { _ = rdb.Close() })
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Skipf("kein Redis: %v", err)
	}
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	eng := game.NewEngine(d, realtime.NewHub(rdb, nil), leaderboard.New(rdb, d), nil, nil)
	eng.RDB = rdb

	slug := "aiq-" + uuid.NewString()[:8]
	tn, err := store.CreateTenant(ctx, d.Sys, store.TenantInput{Name: slug, Slug: slug}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Sys.Exec(ctx, `DELETE FROM tenants WHERE id=$1`, tn.ID) })
	if err := store.SetTenantAISettings(ctx, d.Sys, tn.ID, []byte(`{"version":2,"override":true,"enabled":true,"provider":"fake","dailyLimit":1,"hints":"Schreibe ACME groß"}`)); err != nil {
		t.Fatal(err)
	}

	var user uuid.UUID
	mkQuestion := func(text string) uuid.UUID {
		var id uuid.UUID
		if err := d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
			var e error
			if user == uuid.Nil {
				if user, e = store.CreateUser(ctx, tx, tn.ID, nil, "q@example.com", "Quinn", "player"); e != nil {
					return e
				}
			}
			opts := []store.Option{{Kind: "text", De: "A"}, {Kind: "text", De: "B"}, {Kind: "text", De: "C"}, {Kind: "text", De: "D"}}
			id, e = store.CreateQuestion(ctx, tx, store.NewQuestion{TenantID: tn.ID, CreatorID: user, Category: "general",
				Target: "freetext", SourceLang: "de", TextDe: &text, Options: opts})
			return e
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	get := func(id uuid.UUID) store.Question {
		var q store.Question
		if err := d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
			var e error
			q, e = store.GetQuestion(ctx, tx, id)
			return e
		}); err != nil {
			t.Fatal(err)
		}
		return q
	}

	q1, q2 := mkQuestion("Wer mag Pizza?"), mkQuestion("Wer mag Sushi?")
	t.Cleanup(func() { rdb.Del(ctx, game.AIDayKey(user, time.Now(), tn.Location())) })

	if err := eng.ProcessQuestion(ctx, tn.ID, q1, false); err != nil {
		t.Fatal(err)
	}
	if q := get(q1); q.Status != "active" {
		t.Fatalf("q1 status %s", q.Status)
	}
	var qe game.AIQuotaError
	if err := eng.ProcessQuestion(ctx, tn.ID, q2, false); !errors.As(err, &qe) || qe.Limit != 1 {
		t.Fatalf("quota error expected, got %v", err)
	}
	if q := get(q2); q.Status != "pending" || q.StatusReason == nil || *q.StatusReason != game.ReasonAIQuota {
		t.Fatalf("q2 must stay pending with ai_quota: %s %v", q.Status, q.StatusReason)
	}
	refs, err := store.PendingQuestions(ctx, d.Sys, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range refs {
		if r.ID == q2 {
			t.Fatal("sweep must skip ai_quota questions")
		}
	}
	if err := d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		list, total, err := store.ListQuestions(ctx, tx, store.QuestionFilter{Status: "review"})
		if err == nil && (total != 1 || list[0].ID != q2) {
			t.Errorf("moderation list must contain the deferred question, got %d", total)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// Admin retry: immediately, without quota
	if err := eng.ProcessQuestion(ctx, tn.ID, q2, true); err != nil {
		t.Fatal(err)
	}
	if q := get(q2); q.Status != "active" || q.StatusReason != nil || q.TextEn == nil || *q.TextEn != "[EN] Wer mag Sushi?" {
		t.Fatalf("q2 after bypass: %s %v %v", q.Status, q.StatusReason, q.TextEn)
	}
	if tn, err = store.GetTenant(ctx, d.Sys, tn.ID); err != nil {
		t.Fatal(err)
	}
	if q := eng.GetAIQuota(ctx, tn, user); q.Used != 1 || q.Limit != 1 {
		t.Fatalf("quota %+v", q)
	}
	if used := eng.GetAIQuota(ctx, tn, user).Used; used != 1 {
		t.Fatalf("bypass must not be charged, used=%d", used)
	}
}
