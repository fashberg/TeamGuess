package game

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/ai"
	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/store"
)

// TestCheckQuestionOverlap: the staff check of a possible auto duplicate – not recorded (fake AI / deterministic
// fallback), a recorded godparent → deterministic duplicate without AI; facts never name persons outside the
// creator's view.
func TestCheckQuestionOverlap(t *testing.T) {
	f := newVisFix(t)
	ctx := context.Background()
	newQ := func(text string, correct uuid.UUID) uuid.UUID {
		var id uuid.UUID
		f.in(t, func(tx pgx.Tx) error {
			var err error
			id, err = store.CreateQuestion(ctx, tx, store.NewQuestion{TenantID: f.tn.ID, CreatorID: f.user["Alma"],
				Category: "general", Target: "person", SourceLang: "de", TextDe: &text, TextEn: &text,
				Options: []store.Option{personOpt(correct), randomOpt, randomOpt, randomOpt}})
			return err
		})
		return id
	}
	fakeJudge := func(ctx context.Context, in ai.OverlapCheckInput) (ai.OverlapCheckResult, error) {
		p, _ := ai.NewProvider(ai.Settings{Provider: "fake"}, "")
		return ai.JudgeOverlap(ctx, p, "", in)
	}
	q := newQ("Wer ist Patin von Axel?", f.person["Adele"])

	res, err := f.eng.CheckQuestionOverlap(ctx, f.tn, q, fakeJudge)
	if err != nil || res.Verdict != ai.OverlapNotRecorded || !res.AIUsed {
		t.Fatalf("not recorded (AI): %+v %v", res, err)
	}
	if !hasFactPrefix(res.FactsDe, "Axel Albrecht – Eltern: ") || len(res.FactsDe) != len(res.FactsEn) {
		t.Fatalf("facts: %v", res.FactsDe)
	}
	if res, err = f.eng.CheckQuestionOverlap(ctx, f.tn, q, nil); err != nil || res.Verdict != ai.OverlapNotRecorded || res.AIUsed {
		t.Fatalf("not recorded (deterministic): %+v %v", res, err)
	}

	// Adele recorded as Axel's godmother → duplicate without asking the AI
	f.in(t, func(tx pgx.Tx) error {
		_, err := store.InsertFamilyRelation(ctx, tx, f.tn.ID, store.FamilyRelation{Kind: family.RelGodparent,
			AID: f.person["Adele"], BID: f.person["Axel"], Status: family.StatusCurrent})
		return err
	})
	f.eng.InvalidateDirectory(f.tn.ID)
	called := false
	res, err = f.eng.CheckQuestionOverlap(ctx, f.tn, q, func(ctx context.Context, in ai.OverlapCheckInput) (ai.OverlapCheckResult, error) {
		called = true
		return fakeJudge(ctx, in)
	})
	if err != nil || res.Verdict != ai.OverlapDuplicate || res.AIUsed || called {
		t.Fatalf("duplicate: %+v %v called=%v", res, err, called)
	}
	if !hasFactPrefix(res.FactsDe, "Axel Albrecht – Pate/Patin: Adele Albers") {
		t.Fatalf("godparent fact missing: %v", res.FactsDe)
	}

	// a question naming a person outside Alma's view: no facts about family B
	q2 := newQ("Wer ist Pate von Benno Brenner?", f.person["Axel"])
	res, err = f.eng.CheckQuestionOverlap(ctx, f.tn, q2, fakeJudge)
	if err != nil {
		t.Fatal(err)
	}
	_, view := f.viewDir(t, f.tn, "Alma")
	if l := f.leaks(view, res); len(l) > 0 {
		t.Fatalf("invisible persons in the facts: %v", l)
	}
}

func hasFactPrefix(list []string, prefix string) bool {
	for _, s := range list {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}
