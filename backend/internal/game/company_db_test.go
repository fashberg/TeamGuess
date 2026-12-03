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

// TestCompanyQuestions: creation by a super admin from another tenant, translation without
// moderation/quota, serving, no auto-deactivation, editing, on/off, deletion (local DB, otherwise skip).
func TestCompanyQuestions(t *testing.T) {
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

	mkTenant := func(prefix string) store.Tenant {
		slug := prefix + uuid.NewString()[:8]
		tn, err := store.CreateTenant(ctx, d.Sys, store.TenantInput{Name: slug, Slug: slug}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = d.Sys.Exec(ctx, `DELETE FROM tenants WHERE id=$1`, tn.ID) })
		return tn
	}
	tn, home := mkTenant("cq-"), mkTenant("cq-home-")
	setAI := func(raw string) {
		if err := store.SetTenantAISettings(ctx, d.Sys, tn.ID, []byte(raw)); err != nil {
			t.Fatal(err)
		}
	}
	setAI(`{"version":2,"override":true,"enabled":true,"provider":"fake","dailyLimit":1}`)
	mkUser := func(tid uuid.UUID, name, role string) uuid.UUID {
		var id uuid.UUID
		if err := d.InTenant(ctx, tid, func(tx pgx.Tx) error {
			var e error
			id, e = store.CreateUser(ctx, tx, tid, nil, name+"@example.com", name+" Tester", role) // display name ≠ email prefix (otherwise "empty profile")
			return e
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	super := mkUser(home.ID, "super", "super_admin") // account in another tenant
	var people []uuid.UUID
	for _, n := range []string{"anna", "ben", "cem", "dana", "eva", "finn"} {
		people = append(people, mkUser(tn.ID, n, "player"))
	}
	player := people[5]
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
	ref := func(id uuid.UUID) *uuid.UUID { return &id }

	// validation
	_, err = eng.CreateCompanyQuestion(ctx, tn.ID, super, game.CompanyInput{Lang: "de", Text: "Wer hat die Firma gegründet?",
		Answers: []game.CompanyAnswer{{Kind: "random"}, {Kind: "random"}, {Kind: "random"}, {Kind: "random"}}})
	var ve game.ValidationError
	if !errors.As(err, &ve) || ve.Code != "correct_must_be_fixed" {
		t.Fatalf("expected correct_must_be_fixed, got %v", err)
	}

	// create person question + translate (without moderation, without quota)
	pq, err := eng.CreateCompanyQuestion(ctx, tn.ID, super, game.CompanyInput{Lang: "de", Text: "Wer hat die Firma gegründet?",
		CorrectIndex: 2, Answers: []game.CompanyAnswer{{Kind: "random"}, {Kind: "user", Ref: ref(people[1])},
			{Kind: "user", Ref: ref(people[0])}, {Kind: "random"}}})
	if err != nil {
		t.Fatal(err)
	}
	if q := get(pq); q.Status != "pending" || q.Category != game.CategoryCompany || q.Target != "person" ||
		q.CreatorID != uuid.Nil || *q.Options[0].Ref != people[0] {
		t.Fatalf("created: %+v", q)
	}
	for range 3 { // quota (1/day) must not apply
		if err := eng.ProcessQuestion(ctx, tn.ID, pq, false); err != nil {
			t.Fatal(err)
		}
	}
	if q := get(pq); q.Status != "active" || q.TextEn == nil || *q.TextEn != "[EN] Wer hat die Firma gegründet?" || q.StatusReason != nil {
		t.Fatalf("processed: %s %v %v", q.Status, q.TextEn, q.StatusReason)
	}
	if tn, err = store.GetTenant(ctx, d.Sys, tn.ID); err != nil {
		t.Fatal(err)
	}
	if used := eng.GetAIQuota(ctx, tn, super).Used; used != 0 {
		t.Fatalf("admin translation must not be charged, used=%d", used)
	}

	// moderation list without company questions, candidates included
	if err := d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		if _, total, err := store.ListQuestions(ctx, tx, store.QuestionFilter{}); err != nil || total != 0 {
			t.Errorf("admin question list must exclude company questions: %d %v", total, err)
		}
		c, err := store.CandidateQuestions(ctx, tx, player, 30)
		if err == nil && (len(c) != 1 || c[0].ID != pq) {
			t.Errorf("company question must be a candidate: %+v", c)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// serving (personalized only)
	// past the onboarding window for company/family questions (CompanyQuestionsAfter ≤ n < PersonalizedAfter)
	if _, err := d.Sys.Exec(ctx, `INSERT INTO player_stats (user_id, tenant_id, answered) VALUES ($1, $2, 15)
		ON CONFLICT (user_id) DO UPDATE SET answered = 15`, player, tn.ID); err != nil {
		t.Fatal(err)
	}
	tn.Settings.PersonalizedShare = 1
	view, err := eng.Next(ctx, tn, player)
	if err != nil {
		t.Fatal(err)
	}
	if view.Kind != "personalized" || view.Category != game.CategoryCompany || view.CreatorName != "" || len(view.Options) != 4 {
		t.Fatalf("view: %+v", view)
	}
	res, err := eng.Answer(ctx, tn, player, view.ID, ptr(0))
	if err != nil {
		t.Fatal(err)
	}
	if res.Reveal == nil || res.Reveal.UserID == nil || *res.Reveal.UserID != people[0] {
		t.Fatalf("reveal must show the correct person: %+v", res.Reveal)
	}

	// lifecycle: bad rate → stays active
	if _, err := d.Sys.Exec(ctx, `UPDATE questions SET plays=40, correct=0, skips=40, activated_at=now()-interval '60 days',
		last_shown_at=now()-interval '60 days' WHERE id=$1`, pq); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.RunLifecycle(ctx, tn.ID); err != nil {
		t.Fatal(err)
	}
	if q := get(pq); q.Status != "active" {
		t.Fatalf("lifecycle must not deactivate company questions: %s %v", q.Status, q.StatusReason)
	}

	// editing: only image/same text → no new translation; new text → translated again
	same := game.CompanyInput{Lang: "de", Text: "Wer hat die Firma gegründet?", CorrectIndex: 0,
		Answers: []game.CompanyAnswer{{Kind: "user", Ref: ref(people[0])}, {Kind: "random"}, {Kind: "user", Ref: ref(people[1])}, {Kind: "random"}}}
	if re, err := eng.UpdateCompanyQuestion(ctx, tn.ID, pq, same); err != nil || re {
		t.Fatalf("unchanged text must keep translation: %v %v", re, err)
	}
	if q := get(pq); q.TextEn == nil || q.Plays != 40 {
		t.Fatalf("unchanged content keeps stats and translation: %+v", q)
	}
	same.Text = "Wer hat unsere Firma gegründet?"
	if re, err := eng.UpdateCompanyQuestion(ctx, tn.ID, pq, same); err != nil || !re {
		t.Fatalf("changed text must retranslate: %v %v", re, err)
	}
	if q := get(pq); q.TextEn != nil || q.Status != "active" || q.Plays != 0 {
		t.Fatalf("stale translation must be cleared, status kept: %+v", q)
	}
	if err := eng.ProcessQuestion(ctx, tn.ID, pq, true); err != nil {
		t.Fatal(err)
	}
	if q := get(pq); q.TextEn == nil || *q.TextEn != "[EN] Wer hat unsere Firma gegründet?" {
		t.Fatalf("retranslated: %v", q.TextEn)
	}

	// on/off
	if err := eng.SetCompanyActive(ctx, tn.ID, pq, false); err != nil {
		t.Fatal(err)
	}
	if q := get(pq); q.Status != "deactivated" {
		t.Fatalf("disable: %s", q.Status)
	}
	if err := eng.SetCompanyActive(ctx, tn.ID, pq, true); err != nil {
		t.Fatal(err)
	}
	if q := get(pq); q.Status != "active" {
		t.Fatalf("enable: %s", q.Status)
	}

	// without AI: free-text question is activated in the source language
	setAI(`{"version":2,"override":true,"enabled":false,"provider":"fake"}`)
	fq, err := eng.CreateCompanyQuestion(ctx, tn.ID, super, game.CompanyInput{Lang: "en", Text: "When was the company founded?",
		CorrectIndex: 1, Answers: []game.CompanyAnswer{{Kind: "text", Text: "1990"}, {Kind: "text", Text: "2004"},
			{Kind: "text", Text: "2012"}, {Kind: "text", Text: "1999"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.ProcessQuestion(ctx, tn.ID, fq, false); err != nil {
		t.Fatal(err)
	}
	if q := get(fq); q.Status != "active" || q.StatusReason == nil || *q.StatusReason != game.UntranslatedReason ||
		q.Text("de") != "When was the company founded?" || q.Options[0].En != "2004" || q.Target != "freetext" {
		t.Fatalf("no-AI activation: %+v", q)
	}
	list, err := eng.ListCompanyQuestions(ctx, tn.ID)
	if err != nil || len(list) != 2 {
		t.Fatalf("list: %d %v", len(list), err)
	}

	// new answer types: profile photo question (tiles without names), changing the type resets the stats
	if _, err := d.Sys.Exec(ctx, `UPDATE users SET photo_key = tenant_id::text || '/photos/' || id::text || '.jpg' WHERE tenant_id=$1`, tn.ID); err != nil {
		t.Fatal(err)
	}
	eng.InvalidateDirectory(tn.ID)
	setAI(`{"version":2,"override":true,"enabled":false,"provider":"fake"}`)
	photoQ := game.CompanyInput{Lang: "de", Text: "Wer leitet unser Sommerfest-Team?", AnswerType: game.AnswerPersonPhoto,
		CorrectIndex: 1, Answers: []game.CompanyAnswer{{Mode: "random"}, {Mode: "fixed", Ref: ref(people[2])}, {Mode: "random"}, {Mode: "random"}}}
	phq, err := eng.CreateCompanyQuestion(ctx, tn.ID, super, photoQ)
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.ProcessQuestion(ctx, tn.ID, phq, false); err != nil {
		t.Fatal(err)
	}
	if q := get(phq); q.Status != "active" || str(q.AnswerType) != game.AnswerPersonPhoto || q.Target != "person" {
		t.Fatalf("photo question: %+v", q)
	}
	if err := eng.SetCompanyActive(ctx, tn.ID, fq, false); err != nil { // only the profile photo question is playable
		t.Fatal(err)
	}
	pv, err := eng.Next(ctx, tn, player)
	if err != nil {
		t.Fatal(err)
	}
	if !pv.PhotoOnly || len(pv.Options) != 4 {
		t.Fatalf("photo view: %+v", pv)
	}
	for _, o := range pv.Options {
		if o.De != "" || o.En != "" || o.Image == "" {
			t.Fatalf("photo options must not carry names: %+v", o)
		}
	}
	list, err = eng.ListCompanyQuestions(ctx, tn.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range list {
		if v.ID == phq && (v.AnswerType != game.AnswerPersonPhoto || v.Options[0].Mode != "fixed" || v.Options[0].Name != "cem Tester" ||
			v.Options[0].Photo == nil || !v.Options[0].Available || v.Options[1].Mode != "random") {
			t.Fatalf("list view: %+v", v.Options)
		}
	}
	if _, err := d.Sys.Exec(ctx, `UPDATE questions SET plays=7 WHERE id=$1`, phq); err != nil {
		t.Fatal(err)
	}
	photoQ.AnswerType = game.AnswerPersonName
	if _, err := eng.UpdateCompanyQuestion(ctx, tn.ID, phq, photoQ); err != nil {
		t.Fatal(err)
	}
	if q := get(phq); str(q.AnswerType) != game.AnswerPersonName || q.Plays != 0 {
		t.Fatalf("answer type change must reset stats: %+v", q)
	}
	if err := eng.DeleteCompanyQuestion(ctx, tn.ID, phq); err != nil {
		t.Fatal(err)
	}

	// foreign/missing IDs and deletion
	if err := eng.SetCompanyActive(ctx, tn.ID, uuid.New(), true); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown id: %v", err)
	}
	for _, id := range []uuid.UUID{pq, fq} {
		if err := eng.DeleteCompanyQuestion(ctx, tn.ID, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := eng.DeleteCompanyQuestion(ctx, tn.ID, pq); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("double delete: %v", err)
	}

	// soft delete: listed under "deleted" with a purge date; deleted questions can't be toggled
	page := func(f store.CompanyQuestionFilter) game.CompanyQuestionPage {
		t.Helper()
		p, err := eng.ListCompanyQuestionsPage(ctx, tn.ID, f)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if p := page(store.CompanyQuestionFilter{Status: "deleted"}); p.Total != 3 || p.Counts.Deleted != 3 || p.Counts.All != 3 ||
		p.Questions[0].PurgeAt == nil || p.Questions[0].Status != game.StatusDeleted {
		t.Fatalf("deleted page: %+v", p.Counts)
	}
	if err := eng.SetCompanyActive(ctx, tn.ID, pq, true); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("toggle a deleted question: %v", err)
	}
	// restore → inactive; search over texts/options; status order: moderate, active, inactive, deleted
	if err := eng.RestoreCompanyQuestion(ctx, tn.ID, pq); err != nil {
		t.Fatal(err)
	}
	if err := eng.RestoreCompanyQuestion(ctx, tn.ID, pq); !errors.Is(err, store.ErrNotDeleted) {
		t.Fatalf("restore twice: %v", err)
	}
	if err := eng.SetCompanyActive(ctx, tn.ID, fq, false); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("toggle deleted fq: %v", err)
	}
	if err := eng.RestoreCompanyQuestion(ctx, tn.ID, fq); err != nil {
		t.Fatal(err)
	}
	if err := eng.SetCompanyActive(ctx, tn.ID, fq, true); err != nil {
		t.Fatal(err)
	}
	p := page(store.CompanyQuestionFilter{})
	if p.Counts.Active != 1 || p.Counts.Inactive != 1 || p.Counts.Deleted != 1 || len(p.Questions) != 3 ||
		p.Questions[0].ID != fq || p.Questions[1].ID != pq || p.Questions[2].ID != phq {
		t.Fatalf("status order: %+v %v", p.Counts, []uuid.UUID{p.Questions[0].ID, p.Questions[1].ID, p.Questions[2].ID})
	}
	if p := page(store.CompanyQuestionFilter{Query: "FOUNDED"}); p.Total != 1 || p.Questions[0].ID != fq {
		t.Fatalf("search text: %+v", p.Counts)
	}
	if p := page(store.CompanyQuestionFilter{Query: "2004"}); p.Total != 1 || p.Questions[0].ID != fq {
		t.Fatalf("search answer: %+v", p.Counts)
	}
	if p := page(store.CompanyQuestionFilter{Query: "100%"}); p.Total != 0 {
		t.Fatalf("wildcards are literal: %d", p.Total)
	}
	if p := page(store.CompanyQuestionFilter{Status: "inactive", Limit: 1}); p.Total != 1 || len(p.Questions) != 1 || p.Questions[0].ID != pq {
		t.Fatalf("inactive filter: %+v", p)
	}
	if p := page(store.CompanyQuestionFilter{Limit: 2, Offset: 2}); len(p.Questions) != 1 || p.Total != 3 {
		t.Fatalf("paging: %d of %d", len(p.Questions), p.Total)
	}
	for _, sort := range []string{"created", "creator", "type", "plays", "accuracy", "skips", "bogus"} {
		if p := page(store.CompanyQuestionFilter{Sort: sort}); len(p.Questions) != 3 {
			t.Fatalf("sort %s: %d", sort, len(p.Questions))
		}
	}
	// final purge only for deleted questions
	if err := eng.PurgeCompanyQuestion(ctx, tn.ID, pq); !errors.Is(err, store.ErrNotDeleted) {
		t.Fatalf("purge a live question: %v", err)
	}
	if err := eng.PurgeCompanyQuestion(ctx, tn.ID, phq); err != nil {
		t.Fatal(err)
	}
	if n, err := eng.PurgeDeletedCompanyQuestions(ctx, tn.ID, time.Now().Add(31*24*time.Hour)); err != nil || n != 0 {
		t.Fatalf("auto purge: %d %v", n, err)
	}
	if p := page(store.CompanyQuestionFilter{}); p.Counts.All != 2 {
		t.Fatalf("after purge: %+v", p.Counts)
	}
}

func ptr[T any](v T) *T { return &v }

func str(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}
