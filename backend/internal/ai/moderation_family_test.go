package ai

import (
	"context"
	"testing"
)

// Family moderation: own schema with decision + mature; the verdict is normalized (allowed = decision != reject);
// company moderation keeps its schema and never reports a decision or the 14+ flag.
func TestFamilyModerationDecision(t *testing.T) {
	for _, c := range []struct {
		resp, decision string
		allowed, ok    bool
	}{
		{`{"allowed":true,"imageAllowed":true,"reason":"","categories":[],"decision":"approve","mature":true}`, DecisionApprove, true, true},
		{`{"allowed":false,"imageAllowed":true,"reason":"","categories":[],"decision":"review","mature":false}`, DecisionReview, true, true},
		{`{"allowed":true,"imageAllowed":true,"reason":"Hass","categories":[],"decision":"reject","mature":false}`, DecisionReject, false, true},
		{`{"allowed":false,"imageAllowed":true,"reason":"x","categories":[]}`, DecisionReject, false, true}, // missing decision
	} {
		p := &recordingProvider{resp: c.resp}
		res, _, err := ModerateAndTranslate(context.Background(), p, DefaultSettings(), ModerationInput{SourceLang: "de",
			Question: "Wer?", Family: true, ModerateOnly: true})
		if err != nil || res.Decision != c.decision || res.Allowed != c.allowed {
			t.Errorf("%s: %+v %v", c.resp, res, err)
		}
		if res.Decision == DecisionReview && res.Reason == "" {
			t.Errorf("review without reason: %+v", res)
		}
		req := p.reqs[0]
		if req.SchemaName != "family_moderation_only" {
			t.Errorf("schema %s", req.SchemaName)
		}
		props := req.Schema["properties"].(map[string]any)
		if _, ok := props["decision"]; !ok {
			t.Error("family schema without decision")
		}
	}
	// company: unchanged schema, decision/mature ignored even if a model sends them
	p := &recordingProvider{resp: `{"allowed":true,"imageAllowed":true,"reason":"","categories":[],"decision":"review","mature":true}`}
	res, _, err := ModerateAndTranslate(context.Background(), p, DefaultSettings(), ModerationInput{SourceLang: "de",
		Question: "Wer?", ModerateOnly: true})
	if err != nil || res.Decision != "" || res.Mature || !res.Allowed || p.reqs[0].SchemaName != "moderation_only" {
		t.Fatalf("company: %+v %v", res, err)
	}
	if _, ok := p.reqs[0].Schema["properties"].(map[string]any)["decision"]; ok {
		t.Fatal("company schema must not ask for a decision")
	}
	if _, ok := moderationSchema["properties"].(map[string]any)["mature"]; ok {
		t.Fatal("company schema was modified")
	}

	// fake provider: keywords for review / mature, with and without translation
	for _, only := range []bool{true, false} {
		r, _, err := ModerateAndTranslate(context.Background(), fakeProvider{}, DefaultSettings(), ModerationInput{SourceLang: "de",
			Question: "reviewme mature14", Options: []string{"a", "b"}, Family: true, ModerateOnly: only})
		if err != nil || r.Decision != DecisionReview || !r.Mature || (!only && len(r.Translation.Options) != 2) {
			t.Errorf("fake family (only=%v): %+v %v", only, r, err)
		}
	}
	r, _, _ := ModerateAndTranslate(context.Background(), fakeProvider{}, DefaultSettings(), ModerationInput{SourceLang: "de",
		Question: "mature14", ModerateOnly: true})
	if r.Mature || r.Decision != "" || !r.Allowed {
		t.Errorf("fake company: %+v", r)
	}
}
