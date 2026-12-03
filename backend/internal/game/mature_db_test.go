package game

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

// TestFamilyMatureQuestions: the family AI moderation decides three-way (approve → active, review → review with the
// AI reason, reject → rejected) and stores the 14+ flag; a player under 14 never gets a mature question (personalized
// pick, question of the day → replacement, duel), an adult gets it with mature: true; staff can clear the flag.
func TestFamilyMatureQuestions(t *testing.T) {
	f := newVisFix(t)
	ctx := context.Background()
	tn := f.tn
	tn.Settings.FamilyVisibility = nil // whole family visible: tenant-wide question of the day, plain directory
	if _, err := f.d.Sys.Exec(ctx, `UPDATE tenants SET settings = settings - 'familyVisibility' WHERE id=$1`, tn.ID); err != nil {
		t.Fatal(err)
	}
	f.eng.InvalidateDirectory(tn.ID)
	if err := store.SetTenantAISettings(ctx, f.d.Sys, tn.ID, []byte(`{"version":2,"override":true,"enabled":true,"provider":"fake"}`)); err != nil {
		t.Fatal(err)
	}
	// Cora is 9 years old (year-only birth date counts from 31 December)
	if err := f.d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE family_persons SET birth_date=NULL, birth_year=$2, birth_month=NULL, birth_day=NULL
			WHERE id=$1`, f.person["Cora"], time.Now().Year()-9)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	minor := func(name string) bool {
		var m bool
		if err := f.d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
			var err error
			m, err = IsUnder14(ctx, tx, tn, f.user[name])
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return m
	}
	if !minor("Cora") || minor("Alma") || minor("Benno") {
		t.Fatalf("under 14: cora=%v alma=%v benno=%v", minor("Cora"), minor("Alma"), minor("Benno"))
	}
	getQ := func(id uuid.UUID) store.Question {
		var q store.Question
		if err := f.d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
			var err error
			q, err = store.GetQuestion(ctx, tx, id)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return q
	}

	// ---- moderation of own questions: approve / review / reject + mature ----
	own := func(text string) uuid.UUID {
		var id uuid.UUID
		if err := f.d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
			var err error
			id, err = store.CreateQuestion(ctx, tx, store.NewQuestion{TenantID: tn.ID, CreatorID: f.user["Alma"],
				Category: "general", Target: "freetext", SourceLang: "de", TextDe: &text,
				Options: []store.Option{{Kind: "text", De: "Eins"}, {Kind: "text", De: "Zwei"}, {Kind: "text", De: "Drei"}, {Kind: "text", De: "Vier"}}})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if err := f.eng.ProcessQuestion(ctx, tn.ID, id, true); err != nil {
			t.Fatal(err)
		}
		return id
	}
	var matureOwn uuid.UUID // approved and mature: question of the day below
	for i, c := range []struct {
		text, status string
		mature       bool
	}{
		{"Wie viele Schnäpse hat Onkel Paul an Silvester getrunken? mature14", "active", true},
		{"Wie oft war ich schon in Italien im Urlaub?", "active", false},
		{"Wer weiß, was ich meine? reviewme mature14", "review", true},
		{"Was ist mein badword Lieblingsessen?", "rejected", false},
	} {
		q := getQ(own(c.text))
		if i == 0 {
			matureOwn = q.ID
		}
		if q.Status != c.status || q.Mature != c.mature {
			t.Errorf("%q: status=%s mature=%v, want %s/%v", c.text, q.Status, q.Mature, c.status, c.mature)
		}
		if c.status == "review" && (q.StatusReason == nil || !strings.Contains(*q.StatusReason, "Fake-Provider")) {
			t.Errorf("review without the AI reason: %v", q.StatusReason)
		}
	}

	// ---- family question suggestions: approve → active + accepted, review → review ----
	sugg := func(text string) uuid.UUID {
		id, err := f.eng.SuggestCompanyQuestion(ctx, tn.ID, f.user["Benno"], CompanyInput{Lang: "de", Text: text,
			AnswerType: AnswerPersonName, Answers: []CompanyAnswer{{Mode: "fixed", Ref: ptr(f.person["Anton"])},
				{Mode: "random"}, {Mode: "random"}, {Mode: "random"}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := f.eng.ProcessQuestion(ctx, tn.ID, id, true); err != nil {
			t.Fatal(err)
		}
		return id
	}
	if q := getQ(sugg("Wer hat beim Familienfest den Kuchen fallen lassen? mature14")); q.Status != "active" || !q.Mature ||
		q.SuggestionStatus == nil || *q.SuggestionStatus != "accepted" {
		t.Errorf("approved suggestion: status=%s mature=%v suggestion=%v", q.Status, q.Mature, q.SuggestionStatus)
	}
	if q := getQ(sugg("Wer hat die Torte reviewme gebacken?")); q.Status != "review" || q.Mature {
		t.Errorf("suggestion for review: status=%s mature=%v", q.Status, q.Mature)
	}
	// park everything but the test question below
	if err := f.d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE questions SET status='deactivated' WHERE status='active'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// ---- staff family question: the AI raises the 14+ flag, the status stays with staff ----
	qid, err := f.eng.CreateCompanyQuestion(ctx, tn.ID, f.user["admin"], CompanyInput{Lang: "de",
		Text: "Wer hat auf der Hochzeit am meisten Bier getrunken? mature14", AnswerType: AnswerPersonName,
		Answers: []CompanyAnswer{{Mode: "fixed", Ref: ptr(f.person["Anton"])}, {Mode: "random"}, {Mode: "random"}, {Mode: "random"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.eng.ProcessQuestion(ctx, tn.ID, qid, true); err != nil {
		t.Fatal(err)
	}
	if q := getQ(qid); q.Status != "active" || !q.Mature {
		t.Fatalf("staff question: status=%s mature=%v", q.Status, q.Mature)
	}

	// ---- personalized pick ----
	pick := func(name string, noMature bool) *store.NewInstance {
		var inst *store.NewInstance
		if err := f.d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
			dir, err := f.eng.Directory(ctx, tx, tn.ID)
			if err != nil {
				return err
			}
			inst, err = f.eng.pickPersonalized(ctx, tx, tn, dir, f.user[name], 1, nil, nil, persGate{noMature: noMature})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return inst
	}
	if inst := pick("Cora", true); inst != nil {
		t.Fatalf("under 14 got a mature question: %+v", inst.Payload.InstancePayload)
	}
	if inst := pick("Alma", false); inst == nil || !inst.Payload.Mature {
		t.Fatalf("adult: %+v", inst)
	}
	// the served view carries mature: true (adult past the onboarding window, personalized share 1)
	if _, err := f.d.Sys.Exec(ctx, `INSERT INTO player_stats (user_id, tenant_id, answered) VALUES ($1, $2, 15)
		ON CONFLICT (user_id) DO UPDATE SET answered = 15`, f.user["Arnold"], tn.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.d.Sys.Exec(ctx, `INSERT INTO player_stats (user_id, tenant_id, answered) VALUES ($1, $2, 15)
		ON CONFLICT (user_id) DO UPDATE SET answered = 15`, f.user["Cora"], tn.ID); err != nil {
		t.Fatal(err)
	}
	tn.Settings.PersonalizedShare = 1
	view, err := f.eng.Next(ctx, tn, f.user["Arnold"])
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(view)
	if view.Category != CategoryCompany || !strings.Contains(string(b), `"mature":true`) {
		t.Fatalf("adult view: %s", b)
	}
	if view, err := f.eng.Next(ctx, tn, f.user["Cora"]); err != nil || view.Mature || view.Category == CategoryCompany {
		t.Fatalf("under-14 view: %v %+v", err, view)
	}

	// ---- question of the day (player questions only): the hard mature one is today's; under 14 → replacement ----
	if err := f.d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE questions SET status='active', plays=20, correct=2 WHERE id=$1`, matureOwn)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	adult, err := f.eng.QotD(ctx, tn, f.user["Benno"], true)
	if err != nil {
		t.Fatal(err)
	}
	if adult.Question == nil || !adult.Question.Mature || adult.Personal {
		t.Fatalf("adult question of the day: %+v", adult)
	}
	kid, err := f.eng.QotD(ctx, tn, f.user["Cora"], true)
	if err != nil {
		t.Fatal(err)
	}
	if kid.Question == nil || kid.Question.Mature || kid.Question.TextDe == adult.Question.TextDe {
		t.Fatalf("under-14 question of the day: %+v", kid.Question)
	}
	if !kid.Personal {
		t.Fatal("under-14 replacement not marked personal")
	}

	// ---- duel: no mature question with a player under 14; the general pool honours the flag ----
	if err := f.d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		dir, err := f.eng.Directory(ctx, tx, tn.ID)
		if err != nil {
			return err
		}
		for _, allow := range []bool{true, false} {
			pool, err := f.eng.lobbyGeneral(ctx, tx, tn, dir, 4, rand.New(rand.NewPCG(1, 2)), nil, map[uuid.UUID]bool{},
				map[uuid.UUID]bool{}, allow)
			if err != nil {
				return err
			}
			has := false
			for _, q := range pool {
				has = has || q.Mature
			}
			if has != allow {
				t.Errorf("lobbyGeneral allowMature=%v: mature in pool=%v", allow, has)
			}
		}
		for seed := uint64(0); seed < 5; seed++ {
			qs, err := f.eng.duelQuestions(ctx, tx, tn, f.user["Cora"], f.user["Benno"], rand.New(rand.NewPCG(seed, 1)))
			if err != nil {
				return err
			}
			for _, q := range qs {
				if q.Mature {
					t.Errorf("duel with a player under 14 has a mature question: %s", q.TextDe)
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// ---- staff toggle ----
	if err := f.eng.SetCompanyMature(ctx, tn.ID, qid, false); err != nil {
		t.Fatal(err)
	}
	if q := getQ(qid); q.Mature {
		t.Fatal("staff toggle did not clear the flag")
	}
	if inst := pick("Cora", true); inst == nil || inst.Payload.Mature {
		t.Fatalf("cleared question not served to the child: %+v", inst)
	}
}
