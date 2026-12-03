package game_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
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

type demoEnv struct {
	t   *testing.T
	ctx context.Context
	d   *db.DB
	eng *game.Engine
}

func newDemoEnv(t *testing.T) *demoEnv {
	t.Helper()
	if os.Getenv("SKIP_DB_TESTS") != "" {
		t.Skip("SKIP_DB_TESTS set")
	}
	cfg := config.Load()
	ctx := context.Background()
	d, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabaseApp)
	if err != nil {
		t.Skipf("no database: %v", err)
	}
	t.Cleanup(d.Close)
	opt, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		t.Skipf("redis url: %v", err)
	}
	rdb := redis.NewClient(opt)
	t.Cleanup(func() { _ = rdb.Close() })
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Skipf("no Redis: %v", err)
	}
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	eng := game.NewEngine(d, realtime.NewHub(rdb, nil), leaderboard.New(rdb, d), nil, nil)
	eng.RDB = rdb
	return &demoEnv{t: t, ctx: ctx, d: d, eng: eng}
}

func (e *demoEnv) tenant(demo bool) store.Tenant {
	e.t.Helper()
	slug := "demo-t-" + uuid.NewString()[:8]
	off := 0
	tn, err := store.CreateTenant(e.ctx, e.d.Sys, store.TenantInput{Name: slug, Slug: slug,
		Settings: store.TenantSettings{Demo: demo, DailyQuestionLimit: &off}}, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _, _ = e.d.Sys.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, tn.ID) })
	return tn
}

// directory creates n colleagues in 3 departments with titles and locations (no photos); returns their ids.
func (e *demoEnv) directory(tn store.Tenant, n int) []uuid.UUID {
	e.t.Helper()
	var ids []uuid.UUID
	err := e.d.InTenant(e.ctx, tn.ID, func(tx pgx.Tx) error {
		var depts []uuid.UUID
		for _, name := range []string{"Sales", "Engineering", "Finance", "People"} {
			id, err := store.UpsertDepartment(e.ctx, tx, tn.ID, name)
			if err != nil {
				return err
			}
			depts = append(depts, id)
		}
		titles := []string{"Engineer", "Manager", "Analyst", "Designer", "Recruiter"}
		givens := []string{"Anna", "Ben", "Clara", "David", "Emma", "Felix", "Greta", "Hannes", "Ida", "Jonas", "Klara", "Lukas", "Mia", "Noah"}
		surnames := []string{"Abel", "Brandt", "Cölln", "Dietz", "Ebert", "Fink", "Graf", "Hahn", "Imhof", "Jahn", "Kunz", "Lenz", "Mohr", "Nagel"}
		for i := 0; i < n; i++ {
			local := fmt.Sprintf("p%d.%s", i, uuid.NewString()[:6])
			hire := time.Date(2015+i%8, time.Month(1+i%12), 1, 0, 0, 0, 0, time.UTC)
			dep := depts[i%len(depts)]
			id, err := store.UpsertDirectoryUser(e.ctx, tx, tn.ID, store.DirectoryUser{EntraOID: "t-" + local,
				Email: local + "@corp.test", UPN: local + "@corp.test", DisplayName: givens[i%len(givens)] + " " + surnames[i%len(surnames)],
				GivenName: givens[i%len(givens)], Surname: surnames[i%len(surnames)], DepartmentID: &dep,
				JobTitle: titles[i%len(titles)], Enabled: true, Location: []string{"Berlin", "Munich", "Hamburg"}[i%3], HireDate: &hire})
			if err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return nil
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return ids
}

func (e *demoEnv) guest(tn store.Tenant, name string) uuid.UUID {
	e.t.Helper()
	var id uuid.UUID
	if err := e.d.InTenant(e.ctx, tn.ID, func(tx pgx.Tx) error {
		var err error
		id, err = store.CreateGuest(e.ctx, tx, tn.ID, name)
		return err
	}); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// TestDemoGuestsNeverInQuestions: guests are not in the question pool, not in directory searches, can't
// create personal questions; served questions of a demo tenant carry the hint lamp (correct index), those of
// a normal tenant don't.
func TestDemoGuestsNeverInQuestions(t *testing.T) {
	e := newDemoEnv(t)
	for _, demo := range []bool{true, false} {
		tn := e.tenant(demo)
		people := e.directory(tn, 14)
		g1 := e.guest(tn, "Guest 0001")
		g2 := e.guest(tn, "Guest 0002")
		if err := e.d.InTenant(e.ctx, tn.ID, func(tx pgx.Tx) error {
			return store.SetUserRole(e.ctx, tx, people[0], store.RolePlayer)
		}); err != nil {
			t.Fatal(err)
		}
		players := map[string]uuid.UUID{"directory player": people[0], "guest": g1}

		// directory index and searches
		if err := e.d.InTenant(e.ctx, tn.ID, func(tx pgx.Tx) error {
			dir, err := e.eng.Directory(e.ctx, tx, tn.ID)
			if err != nil {
				return err
			}
			if dir.Get(g1) != nil || dir.Get(g2) != nil {
				t.Error("guest in the question pool")
			}
			if dir.Get(people[1]) == nil {
				t.Error("colleague missing from the question pool")
			}
			found, err := store.SearchDirectory(e.ctx, tx, "guest", uuid.Nil)
			if err != nil || len(found) != 0 {
				t.Errorf("directory search finds guests: %v %v", len(found), err)
			}
			random, err := store.RandomColleagues(e.ctx, tx, nil, 100)
			if err != nil {
				return err
			}
			for _, u := range random {
				if u.Guest {
					t.Error("random colleagues include a guest")
				}
			}
			byGroup, err := store.PeopleByGroup(e.ctx, tx, "", "")
			if err != nil {
				return err
			}
			for _, u := range byGroup {
				if u.Guest {
					t.Error("people list includes a guest")
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}

		for who, player := range players {
			served := 0
			for i := 0; i < 40; i++ {
				v, err := e.eng.Next(e.ctx, tn, player)
				if errors.Is(err, game.ErrNoQuestion) {
					break
				}
				if err != nil {
					t.Fatalf("%s next: %v", who, err)
				}
				served++
				for _, o := range v.Options {
					if strings.Contains(o.De+o.En, "Guest") {
						t.Fatalf("guest as answer option: %+v", v.Options)
					}
				}
				if strings.Contains(v.TextDe+v.TextEn, "Guest") {
					t.Fatalf("guest in question text: %s", v.TextEn)
				}
				if !demo {
					if v.Hint != nil {
						t.Fatalf("hint sent for a normal tenant: %+v", v.Hint)
					}
					if _, err := e.eng.Answer(e.ctx, tn, player, v.ID, nil); err != nil {
						t.Fatal(err)
					}
					continue
				}
				if v.Hint == nil || v.Hint.AfterMs != 3000 {
					t.Fatalf("demo tenant without hint: %+v", v.Hint)
				}
				// Reload (open question) keeps the hint
				again, err := e.eng.Next(e.ctx, tn, player)
				if err != nil || again.ID != v.ID || again.Hint == nil || again.Hint.Index != v.Hint.Index {
					t.Fatalf("reload: %v %+v", err, again)
				}
				choice := v.Hint.Index
				res, err := e.eng.Answer(e.ctx, tn, player, v.ID, &choice)
				if err != nil {
					t.Fatal(err)
				}
				if !res.Correct || res.CorrectIndex != v.Hint.Index {
					t.Fatalf("hint index %d is not the correct answer (%d)", v.Hint.Index, res.CorrectIndex)
				}
			}
			if served < 5 {
				t.Fatalf("%s (demo=%v): only %d questions served", who, demo, served)
			}
		}
		var n int
		if err := e.d.Sys.QueryRow(e.ctx, `SELECT count(*) FROM question_instances WHERE tenant_id=$1 AND subject_id = ANY($2)`,
			tn.ID, []uuid.UUID{g1, g2}).Scan(&n); err != nil || n != 0 {
			t.Errorf("guest as question subject: %d %v", n, err)
		}
	}
}

// TestDemoGuestQuestionRules: guests may create general questions right away but never personal ones.
func TestDemoGuestQuestionRules(t *testing.T) {
	e := newDemoEnv(t)
	tn := e.tenant(true)
	e.directory(tn, 6)
	g := e.guest(tn, "Guest 0003")
	el, err := e.eng.Eligibility(e.ctx, tn.ID, g)
	if err != nil {
		t.Fatal(err)
	}
	if !el.Guest || !el.GeneralAllowed {
		t.Fatalf("eligibility: %+v", el)
	}
	if err := e.d.InTenant(e.ctx, tn.ID, func(tx pgx.Tx) error {
		st, err := store.GetStatsForUpdate(e.ctx, tx, g, tn.ID)
		if err != nil {
			return err
		}
		st.Credits = 3
		return store.SaveStats(e.ctx, tx, st)
	}); err != nil {
		t.Fatal(err)
	}
	_, err = e.eng.CreateQuestion(e.ctx, tn.ID, g, game.CreateInput{Category: "personal", Target: "person", Lang: "en",
		Text: "Who loves pizza the most?", Distractors: []game.Distractor{{Mode: "random"}, {Mode: "random"}, {Mode: "random"}}})
	var ve game.ValidationError
	if !errors.As(err, &ve) || ve.Code != "guest_personal" {
		t.Fatalf("personal question by a guest: %v", err)
	}
	if _, err := e.eng.CreateQuestion(e.ctx, tn.ID, g, game.CreateInput{Category: "general", Lang: "en",
		Text: "What is the capital of France?", Answers: []string{"Paris", "Lyon", "Nice", "Lille"}, CorrectIndex: 0}); err != nil {
		t.Fatalf("general question by a guest: %v", err)
	}
}

// TestDemoAIPool: one shared pool of game.DemoAIPool requests for the whole demo tenant; exhausted → AI
// features unavailable for everyone (moderation goes to manual review); reset refills it.
func TestDemoAIPool(t *testing.T) {
	e := newDemoEnv(t)
	tn := e.tenant(true)
	if err := store.SetTenantAISettings(e.ctx, e.d.Sys, tn.ID, []byte(`{"version":2,"override":true,"enabled":true,"provider":"fake","dailyLimit":100}`)); err != nil {
		t.Fatal(err)
	}
	tn, _ = store.GetTenant(e.ctx, e.d.Sys, tn.ID)
	a, b := e.guest(tn, "Guest 0010"), e.guest(tn, "Guest 0011")
	s := e.eng.AISettings(e.ctx, tn)
	for i := 0; i < game.DemoAIPool; i++ {
		who := uuid.New() // all guests share the pool (each at most game.DemoAIPerAccount)
		switch i {
		case 0:
			who = a
		case 1:
			who = b
		}
		if _, err := e.eng.ChargeAI(e.ctx, tn, s, who); err != nil {
			t.Fatalf("charge %d: %v", i, err)
		}
	}
	_, err := e.eng.ChargeAI(e.ctx, tn, s, uuid.New())
	var qe game.AIQuotaError
	if !errors.As(err, &qe) || !qe.Pool || qe.Limit != game.DemoAIPool {
		t.Fatalf("pool exhausted: %v", err)
	}
	if q := e.eng.GetAIQuota(e.ctx, tn, a); q.Used != game.DemoAIPool || q.Limit != game.DemoAIPool || !q.Pool {
		t.Errorf("quota: %+v", q)
	}

	// Moderation of a guest's question with an empty pool → manual review (not deferred to tomorrow)
	var qid uuid.UUID
	if err := e.d.InTenant(e.ctx, tn.ID, func(tx pgx.Tx) error {
		text := "What is the capital of Italy?"
		opts := []store.Option{{Kind: "text", En: "Rome"}, {Kind: "text", En: "Milan"}, {Kind: "text", En: "Turin"}, {Kind: "text", En: "Naples"}}
		var err error
		qid, err = store.CreateQuestion(e.ctx, tx, store.NewQuestion{TenantID: tn.ID, CreatorID: a, Category: "general",
			Target: "freetext", SourceLang: "en", TextEn: &text, Options: opts})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.eng.ProcessQuestion(e.ctx, tn.ID, qid, false); err != nil {
		t.Fatalf("process: %v", err)
	}
	var status, reason string
	if err := e.d.Sys.QueryRow(e.ctx, `SELECT status, coalesce(status_reason,'') FROM questions WHERE id=$1`, qid).Scan(&status, &reason); err != nil {
		t.Fatal(err)
	}
	if status != "review" || reason != game.ReasonDemoAIPool {
		t.Errorf("question with empty pool: %s/%s", status, reason)
	}

	if err := store.ResetDemoAI(e.ctx, e.d.Sys, tn.ID); err != nil {
		t.Fatal(err)
	}
	refund, err := e.eng.ChargeAI(e.ctx, tn, s, a)
	if err != nil {
		t.Fatalf("after reset: %v", err)
	}
	refund()
	if q := e.eng.GetAIQuota(e.ctx, tn, a); q.Used != 0 {
		t.Errorf("refund: %+v", q)
	}

	// Normal tenants keep the per-person daily quota
	normal := e.tenant(false)
	if q := e.eng.GetAIQuota(e.ctx, normal, a); q.Pool || q.ResetAt.IsZero() {
		t.Errorf("normal tenant quota: %+v", q)
	}
}

// TestCleanupGuests: guests inactive for more than 7 days are deleted incl. game data; active guests and
// regular accounts stay.
func TestCleanupGuests(t *testing.T) {
	e := newDemoEnv(t)
	tn := e.tenant(true)
	people := e.directory(tn, 2)
	old, fresh := e.guest(tn, "Guest 0020"), e.guest(tn, "Guest 0021")
	if err := e.d.InTenant(e.ctx, tn.ID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(e.ctx, `UPDATE users SET last_active_at = now() - interval '8 days' WHERE id = ANY($1)`,
			[]uuid.UUID{old, people[0]}); err != nil {
			return err
		}
		st, err := store.GetStatsForUpdate(e.ctx, tx, old, tn.ID)
		if err != nil {
			return err
		}
		st.Points = 42
		if err := store.SaveStats(e.ctx, tx, st); err != nil {
			return err
		}
		return store.AddPoints(e.ctx, tx, tn.ID, old, 42, "test")
	}); err != nil {
		t.Fatal(err)
	}
	n, err := e.eng.CleanupGuests(e.ctx, tn.ID, time.Now())
	if err != nil || n != 1 {
		t.Fatalf("cleanup: %d %v", n, err)
	}
	count := func(sql string, id uuid.UUID) int {
		var c int
		if err := e.d.Sys.QueryRow(e.ctx, sql, id).Scan(&c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	if count(`SELECT count(*) FROM users WHERE id=$1`, old) != 0 || count(`SELECT count(*) FROM player_stats WHERE user_id=$1`, old) != 0 ||
		count(`SELECT count(*) FROM points_ledger WHERE user_id=$1`, old) != 0 {
		t.Error("stale guest not deleted completely")
	}
	if count(`SELECT count(*) FROM users WHERE id=$1`, fresh) != 1 || count(`SELECT count(*) FROM users WHERE id=$1`, people[0]) != 1 {
		t.Error("active guest or regular account deleted")
	}
}
