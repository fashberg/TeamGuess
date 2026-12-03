package game_test

import (
	"context"
	"errors"
	"os"
	"slices"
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

// TestCompanySuggestions: suggestions from players – validation, AI pre-check (fake provider) with
// rejection/quota, always manual review, one-time points, rejection, rate limit, exclusion when
// serving, deleted account (local DB, otherwise skip).
func TestCompanySuggestions(t *testing.T) {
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

	slug := "cs-" + uuid.NewString()[:8]
	tn, err := store.CreateTenant(ctx, d.Sys, store.TenantInput{Name: slug, Slug: slug}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Sys.Exec(ctx, `DELETE FROM tenants WHERE id=$1`, tn.ID) })
	setAI := func(raw string) {
		if err := store.SetTenantAISettings(ctx, d.Sys, tn.ID, []byte(raw)); err != nil {
			t.Fatal(err)
		}
	}
	setAI(`{"version":2,"override":true,"enabled":true,"provider":"fake","dailyLimit":2}`)
	if tn, err = store.GetTenant(ctx, d.Sys, tn.ID); err != nil {
		t.Fatal(err)
	}
	mkUser := func(name, role string) uuid.UUID {
		var id uuid.UUID
		if err := d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
			var e error
			id, e = store.CreateUser(ctx, tx, tn.ID, nil, name+"@example.com", name, role)
			return e
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	admin := mkUser("admin", "tenant_admin")
	suggester, other, gone := mkUser("sven", "player"), mkUser("olga", "player"), mkUser("gina", "player")
	for _, n := range []string{"anna", "ben", "cem"} {
		mkUser(n, "player")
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
	points := func(u uuid.UUID) int {
		var st store.PlayerStats
		if err := d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
			var e error
			st, e = store.GetStats(ctx, tx, u)
			return e
		}); err != nil {
			t.Fatal(err)
		}
		return int(st.Points)
	}
	summary := func(u uuid.UUID) game.SuggestionSummary {
		s, err := eng.MySuggestionSummary(ctx, tn.ID, u)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	input := func(text string) game.CompanyInput {
		return game.CompanyInput{Lang: "de", Text: text, CorrectIndex: 1, Answers: []game.CompanyAnswer{
			{Kind: "text", Text: "1999"}, {Kind: "text", Text: "2004"}, {Kind: "text", Text: "2010"}, {Kind: "text", Text: "2015"}}}
	}
	str := func(p *string) string {
		if p == nil {
			return "<nil>"
		}
		return *p
	}

	// validation as in the admin editor
	var ve game.ValidationError
	if _, err := eng.SuggestCompanyQuestion(ctx, tn.ID, suggester, game.CompanyInput{Lang: "de", Text: "kurz"}); !errors.As(err, &ve) || ve.Code != "text_length" {
		t.Fatalf("expected text_length, got %v", err)
	}

	// create: company question without creator, pending, no credits used
	q1, err := eng.SuggestCompanyQuestion(ctx, tn.ID, suggester, input("Wann wurde die Firma gegründet?"))
	if err != nil {
		t.Fatal(err)
	}
	if q := get(q1); q.Category != game.CategoryCompany || q.CreatorID != uuid.Nil || q.Status != "pending" ||
		str(q.SuggestionStatus) != "pending" || q.SuggestedByID == nil || *q.SuggestedByID != suggester ||
		q.Options[0].De != "2004" {
		t.Fatalf("created: %+v", q)
	}
	if err := d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		mine, err := store.ListQuestionsByCreator(ctx, tx, suggester)
		if err == nil && len(mine) != 0 {
			t.Errorf("suggestions must not appear in own questions: %d", len(mine))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// AI ok → always review (never active), with translation; counts against the person's quota
	if err := eng.ProcessQuestion(ctx, tn.ID, q1, false); err != nil {
		t.Fatal(err)
	}
	if q := get(q1); q.Status != "review" || str(q.StatusReason) != game.SuggestionReviewReason ||
		str(q.TextEn) != "[EN] Wann wurde die Firma gegründet?" || q.Options[0].En != "[EN] 2004" {
		t.Fatalf("ai ok must go to review: %s %s %s %+v", q.Status, str(q.StatusReason), str(q.TextEn), q.Options)
	}
	if used := eng.GetAIQuota(ctx, tn, suggester).Used; used != 1 {
		t.Fatalf("suggestion moderation must be charged, used=%d", used)
	}
	if s := summary(suggester); s != (game.SuggestionSummary{Submitted: 1, Pending: 1}) {
		t.Fatalf("summary pending: %+v", s)
	}

	// in the moderation list (review) with suggestion marker; not playable
	if err := d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		list, _, err := store.ListQuestions(ctx, tx, store.QuestionFilter{Status: "review"})
		if err != nil {
			return err
		}
		if len(list) != 1 || list[0].ID != q1 || list[0].Suggester() == nil || str(list[0].Suggester().Name) != "sven" {
			t.Errorf("review list must contain the suggestion: %+v", list)
		}
		c, err := store.CandidateQuestions(ctx, tx, other, 30)
		if err == nil && len(c) != 0 {
			t.Errorf("suggestion in review must not be playable: %d", len(c))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// AI rejects
	q2, err := eng.SuggestCompanyQuestion(ctx, tn.ID, suggester, input("Wer sagt hier badword am liebsten?"))
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.ProcessQuestion(ctx, tn.ID, q2, false); err != nil {
		t.Fatal(err)
	}
	if q := get(q2); q.Status != "rejected" || str(q.SuggestionStatus) != "rejected" || q.StatusReason == nil {
		t.Fatalf("ai reject: %s %s", q.Status, str(q.SuggestionStatus))
	}

	// quota exhausted (2/day) → stays pending with ai_quota
	q3, err := eng.SuggestCompanyQuestion(ctx, tn.ID, suggester, input("Welche Farbe hat unser Logo eigentlich?"))
	if err != nil {
		t.Fatal(err)
	}
	var qe game.AIQuotaError
	if err := eng.ProcessQuestion(ctx, tn.ID, q3, false); !errors.As(err, &qe) {
		t.Fatalf("expected quota error, got %v", err)
	}
	if q := get(q3); q.Status != "pending" || str(q.StatusReason) != game.ReasonAIQuota {
		t.Fatalf("quota: %s %s", q.Status, str(q.StatusReason))
	}
	// final AI error → manual review (do not activate as with admin company questions)
	if err := eng.MarkForReview(ctx, tn.ID, q3, "ai_error"); err != nil {
		t.Fatal(err)
	}
	if q := get(q3); q.Status != "review" {
		t.Fatalf("give up must go to review: %s", q.Status)
	}
	// hourly AI retry: ai_error questions go back to pending for a new moderation run
	refs, err := store.RequeueAIErrors(ctx, d.Sys)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(refs, func(r store.PendingRef) bool { return r.ID == q3 }) {
		t.Fatalf("ai_error question not requeued: %+v", refs)
	}
	if q := get(q3); q.Status != "pending" || q.StatusReason != nil {
		t.Fatalf("requeue: %s %s", q.Status, str(q.StatusReason))
	}

	// acceptance via moderation: 50 points exactly once
	before := points(suggester)
	if err := d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		return store.SetQuestionStatus(ctx, tx, q1, "active", nil)
	}); err != nil {
		t.Fatal(err)
	}
	eng.ReviewSuggestion(ctx, tn, q1, admin, true)
	eng.ReviewSuggestion(ctx, tn, q1, admin, true) // accept again
	if err := eng.SetCompanyActive(ctx, tn.ID, q1, false); err != nil {
		t.Fatal(err)
	}
	eng.ReviewSuggestion(ctx, tn, q1, admin, false) // off → stays accepted
	if err := eng.SetCompanyActive(ctx, tn.ID, q1, true); err != nil {
		t.Fatal(err)
	}
	eng.ReviewSuggestion(ctx, tn, q1, admin, true) // on again → no further points
	if got := points(suggester) - before; got != game.SuggestionPoints {
		t.Fatalf("expected exactly %d points, got %d", game.SuggestionPoints, got)
	}
	if q := get(q1); str(q.SuggestionStatus) != "accepted" || q.SuggestionPoints != game.SuggestionPoints || q.Status != "active" {
		t.Fatalf("accepted: %+v", q)
	}
	var ledger int
	if err := d.Sys.QueryRow(ctx, `SELECT count(*) FROM points_ledger WHERE user_id=$1 AND reason='company_suggestion'`, suggester).Scan(&ledger); err != nil || ledger != 1 {
		t.Fatalf("ledger entries: %d %v", ledger, err)
	}

	// active: playable for others, not for the suggesting person; lifecycle exception applies
	if err := d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		c, err := store.CandidateQuestions(ctx, tx, other, 30)
		if err != nil {
			return err
		}
		if len(c) != 1 || c[0].ID != q1 {
			t.Errorf("accepted suggestion must be playable for others: %d", len(c))
		}
		c, err = store.CandidateQuestions(ctx, tx, suggester, 30)
		if err == nil && len(c) != 0 {
			t.Errorf("suggester must not get own suggestion: %d", len(c))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// rejection from review → rejected, no points
	if err := d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		r := "admin"
		return store.SetQuestionStatus(ctx, tx, q3, "rejected", &r)
	}); err != nil {
		t.Fatal(err)
	}
	eng.ReviewSuggestion(ctx, tn, q3, admin, false)
	if q := get(q3); str(q.SuggestionStatus) != "rejected" || q.SuggestionPoints != 0 {
		t.Fatalf("admin reject: %s %d", str(q.SuggestionStatus), q.SuggestionPoints)
	}
	if s := summary(suggester); s != (game.SuggestionSummary{Submitted: 3, Accepted: 1, Rejected: 2, Points: game.SuggestionPoints}) {
		t.Fatalf("summary: %+v", s)
	}

	// admin list: suggesting person resolved
	list, err := eng.ListCompanyQuestions(ctx, tn.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[0].SuggestedBy == nil || list[0].SuggestedBy.ID != suggester {
		t.Fatalf("company list must show suggester: %+v", list)
	}

	// rate limit: max. open suggestions
	for i := range game.MaxPendingSuggestions {
		if _, err := eng.SuggestCompanyQuestion(ctx, tn.ID, other, input("Wie viele Standorte haben wir? "+string(rune('A'+i)))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := eng.SuggestCompanyQuestion(ctx, tn.ID, other, input("Noch eine Frage zu viel?")); !errors.Is(err, game.ErrTooManySuggestions) {
		t.Fatalf("expected rate limit, got %v", err)
	}

	// deleted account: question stays (suggested_by NULL), acceptance without points, others' summary unchanged
	qg, err := eng.SuggestCompanyQuestion(ctx, tn.ID, gone, input("Wo war die erste Weihnachtsfeier?"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Sys.Exec(ctx, `DELETE FROM users WHERE id=$1`, gone); err != nil {
		t.Fatal(err)
	}
	if q := get(qg); q.SuggestedByID != nil || str(q.SuggestionStatus) != "pending" {
		t.Fatalf("question must stay after user deletion: %+v", q)
	}
	if err := eng.SetCompanyActive(ctx, tn.ID, qg, true); err != nil {
		t.Fatal(err)
	}
	eng.ReviewSuggestion(ctx, tn, qg, admin, true)
	if q := get(qg); str(q.SuggestionStatus) != "accepted" || q.SuggestionPoints != 0 {
		t.Fatalf("orphan accept: %s %d", str(q.SuggestionStatus), q.SuggestionPoints)
	}
	if s := summary(suggester); s.Submitted != 3 || s.Points != game.SuggestionPoints {
		t.Fatalf("summary of others must be unaffected: %+v", s)
	}

	// admin company questions are not suggestions: ReviewSuggestion is a no-op
	aq, err := eng.CreateCompanyQuestion(ctx, tn.ID, admin, input("Wann ist unser Sommerfest?"))
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.SetCompanyActive(ctx, tn.ID, aq, true); err != nil {
		t.Fatal(err)
	}
	eng.ReviewSuggestion(ctx, tn, aq, admin, true)
	if q := get(aq); q.SuggestionStatus != nil || q.SuggestionPoints != 0 {
		t.Fatalf("admin question must stay a non-suggestion: %+v", q)
	}
	// new format: image answers with caption (checked and translated too), short codes only if enabled
	nina := mkUser("nina", "player")
	img := func(n string) *string { k := tn.ID.String() + "/uploads/" + n + ".jpg"; return &k }
	in := game.CompanyInput{Lang: "de", Text: "Welches war unser erstes Firmenlogo?", AnswerType: game.AnswerImage, CorrectIndex: 2,
		Answers: []game.CompanyAnswer{{Mode: "fixed", Media: img("a")}, {Mode: "fixed", Media: img("b"), De: "Blau"},
			{Mode: "fixed", Media: img("c"), De: "Rot", En: "Red (manual)"}, {Mode: "fixed", Media: img("d")}}}
	qi, err := eng.SuggestCompanyQuestion(ctx, tn.ID, nina, in)
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.ProcessQuestion(ctx, tn.ID, qi, false); err != nil {
		t.Fatal(err)
	}
	if q := get(qi); q.Status != "review" || str(q.AnswerType) != game.AnswerImage || q.Options[0].Media != *img("c") ||
		q.Options[0].En != "Red (manual)" || q.Options[2].En != "[EN] Blau" || q.Options[1].En != "" {
		t.Fatalf("image suggestion: %s %s %+v", q.Status, str(q.AnswerType), q.Options)
	}
	cq := game.CompanyInput{Lang: "de", Text: "Wer hat das Kürzel des Monats?", AnswerType: game.AnswerPersonCode,
		Answers: []game.CompanyAnswer{{Mode: "fixed", Ref: &other}, {Mode: "random"}, {Mode: "random"}, {Mode: "random"}}}
	if _, err := eng.SuggestCompanyQuestion(ctx, tn.ID, nina, cq); !errors.As(err, &ve) || ve.Code != "shortcodes_disabled" {
		t.Fatalf("expected shortcodes_disabled, got %v", err)
	}
}
