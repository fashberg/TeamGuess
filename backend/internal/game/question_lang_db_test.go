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

// TestSingleQuestionLanguage: tenant with questionLanguages=de – questions only in German, the AI only
// moderates (one charged call, no translation stored), company questions activate without translation and
// without the "untranslated" note (local DB, otherwise skip).
func TestSingleQuestionLanguage(t *testing.T) {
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

	slug := "ql-" + uuid.NewString()[:8]
	tn, err := store.CreateTenant(ctx, d.Sys, store.TenantInput{Name: slug, Slug: slug,
		Settings: store.TenantSettings{QuestionLanguages: store.QuestionLangsDe}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Sys.Exec(ctx, `DELETE FROM tenants WHERE id=$1`, tn.ID) })
	if err := store.SetTenantAISettings(ctx, d.Sys, tn.ID, []byte(`{"version":2,"override":true,"enabled":true,"provider":"fake","dailyLimit":5}`)); err != nil {
		t.Fatal(err)
	}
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
	creator := users[0]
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
	var ve game.ValidationError

	// English input is refused (the editor fixes the language)
	_, err = eng.CreateQuestion(ctx, tn.ID, creator, game.CreateInput{Category: "personal", Target: "person", Lang: "en",
		Text: "Who of us has climbed Kilimanjaro?", Distractors: []game.Distractor{{Mode: "random"}, {Mode: "random"}, {Mode: "random"}}})
	if !errors.As(err, &ve) || ve.Code != "question_lang" {
		t.Fatalf("expected question_lang, got %v", err)
	}

	// German question: moderated only – active, no English text, exactly one charged AI request
	var pq uuid.UUID
	if err := d.Sys.QueryRow(ctx, `INSERT INTO questions (tenant_id, creator_id, category, target, source_lang, text_de, options, status)
		VALUES ($1,$2,'general','freetext','de','Wer von uns war schon in Rom?',
		'[{"kind":"text","de":"Anna"},{"kind":"text","de":"Ben"},{"kind":"text","de":"Cem"},{"kind":"text","de":"Dana"}]','pending')
		RETURNING id`, tn.ID, creator).Scan(&pq); err != nil {
		t.Fatal(err)
	}
	if err := eng.ProcessQuestion(ctx, tn.ID, pq, false); err != nil {
		t.Fatal(err)
	}
	q := get(pq)
	if q.Status != "active" || q.TextEn != nil || q.Options[0].En != "" || q.TextDe == nil || *q.TextDe != "Wer von uns war schon in Rom?" {
		t.Fatalf("moderated question: %s %v %+v", q.Status, q.TextEn, q.Options)
	}
	if used := eng.GetAIQuota(ctx, tn, creator).Used; used != 1 {
		t.Fatalf("one AI request expected, used=%d", used)
	}
	var verdict string
	var hasTranslation bool
	if err := d.Sys.QueryRow(ctx, `SELECT verdict, raw ? 'translation' FROM moderation_log WHERE question_id=$1`, pq).Scan(&verdict, &hasTranslation); err != nil {
		t.Fatal(err)
	}
	if verdict != "approved" || hasTranslation {
		t.Fatalf("moderation log: %s translation=%v", verdict, hasTranslation)
	}

	// company question: no translation job result, active without "untranslated"; other-language answers dropped
	ref := users[1]
	cq, err := eng.CreateCompanyQuestion(ctx, tn.ID, creator, game.CompanyInput{Lang: "de", Text: "Wer hat die Firma gegründet?",
		AnswerType: game.AnswerText, Answers: []game.CompanyAnswer{{Mode: "fixed", De: "Anna", En: "Anna EN"},
			{Mode: "fixed", De: "Ben"}, {Mode: "fixed", De: "Cem"}, {Mode: "fixed", De: "Dana"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.ProcessQuestion(ctx, tn.ID, cq, false); err != nil {
		t.Fatal(err)
	}
	if q := get(cq); q.Status != "active" || q.StatusReason != nil || q.TextEn != nil || q.Options[0].En != "" {
		t.Fatalf("company question: %s %v %v %+v", q.Status, q.StatusReason, q.TextEn, q.Options)
	}
	if _, err := eng.CreateCompanyQuestion(ctx, tn.ID, creator, game.CompanyInput{Lang: "en", Text: "Who founded the company?",
		CorrectIndex: 0, Answers: []game.CompanyAnswer{{Kind: "user", Ref: &ref}, {Kind: "random"}, {Kind: "random"}, {Kind: "random"}}}); !errors.As(err, &ve) || ve.Code != "question_lang" {
		t.Fatalf("english company question: %v", err)
	}
	var logs int
	if err := d.Sys.QueryRow(ctx, `SELECT count(*) FROM moderation_log WHERE question_id=$1`, cq).Scan(&logs); err != nil || logs != 0 {
		t.Fatalf("company question must not call the AI: %d %v", logs, err)
	}
}
