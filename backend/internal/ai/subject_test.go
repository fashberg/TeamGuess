package ai

import (
	"context"
	"testing"
)

type stubProvider struct{ text string }

func (s stubProvider) Complete(context.Context, Request) (Response, error) {
	return Response{Text: s.text}, nil
}

// TestDetectSubject: the fake provider matches names/aliases; keys the model invents are never returned.
func TestDetectSubject(t *testing.T) {
	ctx := context.Background()
	in := SubjectInput{Question: "Welche Farbe hat Omas Auto?", Candidates: []SubjectCandidate{
		{Key: "p1", Name: "Markus Hartmann", Aliases: []string{"Markus", "Bruder"}},
		{Key: "p2", Name: "Ursula Hartmann", Aliases: []string{"Ursula", "Oma", "grandmother"}},
	}}
	res, err := DetectSubject(ctx, fakeProvider{}, "", in)
	if err != nil || !res.AboutPerson || res.Key != "p2" {
		t.Fatalf("fake: %+v %v", res, err)
	}
	in.Question = "Wer von uns war schon in Japan?"
	if res, err = DetectSubject(ctx, fakeProvider{}, "", in); err != nil || res.AboutPerson {
		t.Fatalf("nobody: %+v %v", res, err)
	}
	res, err = DetectSubject(ctx, stubProvider{`{"aboutPerson":true,"key":"p9","confidence":3}`}, "", in)
	if err != nil || res.AboutPerson || res.Key != "" || res.Confidence != 1 {
		t.Fatalf("invented key: %+v %v", res, err)
	}
	if _, err = DetectSubject(ctx, fakeProvider{}, "", SubjectInput{Question: " "}); err == nil {
		t.Fatal("empty question accepted")
	}
}
