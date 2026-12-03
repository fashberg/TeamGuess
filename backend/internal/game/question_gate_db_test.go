package game_test

import (
	"context"
	"errors"
	"os"
	"testing"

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

// TestQuestionGateNoDeadlock: a player who reached level 5 via bonuses without any credit can still create the
// question the gate requires (no credit spent); without the gate the credit rule applies as before.
func TestQuestionGateNoDeadlock(t *testing.T) {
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

	slug := "gate-" + uuid.NewString()[:8]
	tn, err := store.CreateTenant(ctx, d.Sys, store.TenantInput{Name: slug, Slug: slug}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Sys.Exec(ctx, `DELETE FROM tenants WHERE id=$1`, tn.ID) })
	var users []uuid.UUID
	for _, n := range []string{"anna", "ben", "cem", "dana", "eva"} {
		if err := d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
			id, e := store.CreateUser(ctx, tx, tn.ID, nil, n+"@example.com", n+" Tester", "player")
			users = append(users, id)
			return e
		}); err != nil {
			t.Fatal(err)
		}
	}
	me := users[0]
	in := game.CreateInput{Category: "personal", Target: "person", Lang: "de", Text: "Wer von uns war schon auf dem Kilimandscharo?",
		Distractors: []game.Distractor{{Mode: "random"}, {Mode: "random"}, {Mode: "random"}}}
	setXP := func(xp int) {
		if _, err := d.Sys.Exec(ctx, `INSERT INTO player_stats (user_id, tenant_id, xp, credits) VALUES ($1,$2,$3,0)
			ON CONFLICT (user_id) DO UPDATE SET xp=$3, credits=0`, me, tn.ID, xp); err != nil {
			t.Fatal(err)
		}
	}
	// level 1, no credit: refused as before
	setXP(0)
	var ve game.ValidationError
	if _, err := eng.CreateQuestion(ctx, tn.ID, me, in); !errors.As(err, &ve) || ve.Code != "no_credits" {
		t.Fatalf("level 1 without credit: %v", err)
	}
	// level 5 without credit (bonuses only): the gate question is allowed and costs nothing
	xp := 0
	for game.LevelFromXP(int64(xp)).Level < 5 {
		xp += 50
	}
	setXP(xp)
	el, err := eng.Eligibility(ctx, tn.ID, me)
	if err != nil || !el.CanCreate || !el.GateFree {
		t.Fatalf("eligibility at the gate: %+v %v", el, err)
	}
	if _, err := eng.CreateQuestion(ctx, tn.ID, me, in); err != nil {
		t.Fatalf("gate question: %v", err)
	}
	var credits int
	if err := d.Sys.QueryRow(ctx, `SELECT credits FROM player_stats WHERE user_id=$1`, me).Scan(&credits); err != nil || credits != 0 {
		t.Fatalf("credits after gate question: %d %v", credits, err)
	}
	// gate satisfied → normal rule again (no credit → refused)
	in.Text = "Wer von uns spielt Cello?"
	if _, err := eng.CreateQuestion(ctx, tn.ID, me, in); !errors.As(err, &ve) || ve.Code != "no_credits" {
		t.Fatalf("after the gate: %v", err)
	}
}
