package ai

import (
	"context"
	"testing"
)

func TestJudgeOverlapFake(t *testing.T) {
	ctx := context.Background()
	in := OverlapCheckInput{Question: "Wer ist Taufpate bei Anna?", CorrectAnswer: "Max Muster", Source: "family tree",
		Facts: []string{"Anna Muster – Eltern: Eva Muster", "Anna Muster – Pate/Patin: Max Muster"}}
	res, err := JudgeOverlap(ctx, fakeProvider{}, "", in)
	if err != nil || res.Verdict != OverlapDuplicate || res.ExplanationDe == "" || res.ExplanationEn == "" {
		t.Fatalf("duplicate: %+v %v", res, err)
	}
	in.Facts = in.Facts[:1]
	if res, err = JudgeOverlap(ctx, fakeProvider{}, "", in); err != nil || res.Verdict != OverlapNotRecorded {
		t.Fatalf("not recorded: %+v %v", res, err)
	}
	if _, err = JudgeOverlap(ctx, fakeProvider{}, "", OverlapCheckInput{Question: "  "}); err != ErrTranslateInput {
		t.Fatalf("empty question: %v", err)
	}
}
