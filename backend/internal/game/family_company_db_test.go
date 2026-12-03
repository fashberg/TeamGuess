package game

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
	"github.com/teamguess/backend/internal/leaderboard"
	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/store"
)

// TestFamilyCompanyQuestionEndToEnd: an admin creates a family question whose answers are family persons (one
// without login), the editor endpoints deliver family persons/professions/residences, a player gets it served and
// answers it; the reveal shows the family person. Departments are refused.
func TestFamilyCompanyQuestionEndToEnd(t *testing.T) {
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
	eng := NewEngine(d, realtime.NewHub(rdb, nil), leaderboard.New(rdb, d), nil, nil)
	eng.RDB = rdb

	slug := "famcq-" + uuid.NewString()[:8]
	off := 0
	tn, err := store.CreateTenant(ctx, d.Sys, store.TenantInput{Name: slug, Slug: slug, Edition: store.EditionFamily,
		Status: "invite", Settings: store.TenantSettings{DailyQuestionLimit: &off}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Sys.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, tn.ID) })
	if err := store.SetTenantAISettings(ctx, d.Sys, tn.ID, []byte(`{"version":2,"override":true,"enabled":false,"provider":"fake"}`)); err != nil {
		t.Fatal(err)
	}

	f := newFamFix()
	ids := map[string]uuid.UUID{} // fixture key → db person id
	var player, admin uuid.UUID
	err = d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		if player, err = store.CreateUser(ctx, tx, tn.ID, nil, slug+"-sabine@family.test", "Sabine Weber", "player"); err != nil {
			return err
		}
		if admin, err = store.CreateUser(ctx, tx, tn.ID, nil, slug+"-admin@family.test", "Admin Familie", "tenant_admin"); err != nil {
			return err
		}
		fix := map[uuid.UUID]uuid.UUID{}
		for key, p := range f.persons {
			fp := store.FamilyPerson{Kind: p.Kind, GivenName: p.GivenName, Surname: p.Surname, MaidenName: p.MaidenName,
				Gender: p.Gender, Residence: p.Residence, Birth: p.Birth, Death: p.Death,
				Profession: p.Profession, Species: p.Species, Source: store.FamilySourceDemo}
			if p.PhotoKey != "" {
				k := p.PhotoKey
				fp.PhotoKey = &k
			}
			if key == "sabine" {
				fp.UserID = &player
			}
			out, err := store.InsertFamilyPerson(ctx, tx, tn.ID, fp)
			if err != nil {
				return err
			}
			ids[key], fix[p.ID] = out.ID, out.ID
		}
		for _, r := range f.rels {
			if _, err := store.InsertFamilyRelation(ctx, tx, tn.ID, store.FamilyRelation{Kind: r.Kind, AID: fix[r.A],
				BID: fix[r.B], Status: r.Status, Married: r.Married, CivilDate: r.CivilDate, ChurchDate: r.ChurchDate}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := func(key string) *uuid.UUID { id := ids[key]; return &id }
	random := CompanyAnswer{Mode: "random"}
	text := "Wer backt den besten Kuchen?"

	// editor endpoints: family answer types, residences, people search with professions (no pets)
	o, err := eng.GetCompanyEditorOptions(ctx, tn)
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Departments) != 0 || o.Shortcodes || len(o.AnswerTypes) != len(familyAnswerTypes) || len(o.Locations) == 0 {
		t.Fatalf("editor options: %+v", o)
	}
	for _, at := range o.AnswerTypes {
		if at == AnswerDepartment || at == AnswerPersonCode {
			t.Fatalf("answer type %s offered in a family tenant", at)
		}
	}
	people, err := eng.SearchCompanyPeople(ctx, tn, "monika", AnswerPersonTitle)
	if err != nil || len(people) != 1 || people[0].ID != ids["monika"] || people[0].Title != "Buchhalterin" {
		t.Fatalf("people search (profession): %v %+v", err, people)
	}
	if people, _ := eng.SearchCompanyPeople(ctx, tn, "bello", AnswerPersonName); len(people) != 0 {
		t.Fatalf("pets in the people search: %+v", people)
	}
	if people, _ := eng.SearchCompanyPeople(ctx, tn, "finn", AnswerPersonName); len(people) != 1 || people[0].ID != ids["finn"] {
		t.Fatalf("person without login missing in the people search: %+v", people)
	}

	// departments are refused
	_, err = eng.CreateCompanyQuestion(ctx, tn.ID, admin, CompanyInput{Lang: "de", Text: text, AnswerType: AnswerDepartment,
		Answers: []CompanyAnswer{{Mode: "fixed", Ref: ref("monika")}, random, random, random}})
	var ve ValidationError
	if !errors.As(err, &ve) || ve.Code != "answer_type" {
		t.Fatalf("department answer type: %v", err)
	}

	// create: correct = Monika (no login), one fixed wrong answer = Finn (child without login)
	qid, err := eng.CreateCompanyQuestion(ctx, tn.ID, admin, CompanyInput{Lang: "de", Text: text, AnswerType: AnswerPersonName,
		CorrectIndex: 0, Answers: []CompanyAnswer{{Mode: "fixed", Ref: ref("monika")}, {Mode: "fixed", Ref: ref("finn")}, random, random}})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.ProcessQuestion(ctx, tn.ID, qid, false); err != nil { // no AI: activated in the source language
		t.Fatal(err)
	}
	list, err := eng.ListCompanyQuestions(ctx, tn.ID)
	if err != nil || len(list) != 1 || list[0].Status != "active" || !list[0].Options[0].Available || list[0].Options[0].Name != "Monika Hoffmann" {
		t.Fatalf("list: %v %+v", err, list)
	}

	// served to the player (personalized share 1 → the company question comes first) and answered
	// past the onboarding window for company/family questions (CompanyQuestionsAfter ≤ n < PersonalizedAfter)
	if _, err := d.Sys.Exec(ctx, `INSERT INTO player_stats (user_id, tenant_id, answered) VALUES ($1, $2, 15)
		ON CONFLICT (user_id) DO UPDATE SET answered = 15`, player, tn.ID); err != nil {
		t.Fatal(err)
	}
	tn.Settings.PersonalizedShare = 1
	var view *QuestionView
	for i := 0; i < 5 && (view == nil || view.Category != CategoryCompany); i++ {
		if view, err = eng.Next(ctx, tn, player); err != nil {
			t.Fatal(err)
		}
	}
	if view == nil || view.Category != CategoryCompany || len(view.Options) != 4 {
		t.Fatalf("family question not served: %+v", view)
	}
	var inst store.Instance
	if err := d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		inst, err = store.GetInstance(ctx, tx, view.ID, player)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, op := range view.Options {
		if op.Ref != nil && *op.Ref == ids["sabine"] {
			t.Fatal("player's own person among the answers")
		}
	}
	correct := inst.CorrectIndex
	res, err := eng.Answer(ctx, tn, player, view.ID, &correct)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Correct || res.Reveal == nil || res.Reveal.PersonID == nil || *res.Reveal.PersonID != ids["monika"] {
		t.Fatalf("answer/reveal: correct=%v reveal=%+v", res.Correct, res.Reveal)
	}
}
