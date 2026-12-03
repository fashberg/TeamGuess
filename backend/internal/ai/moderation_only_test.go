package ai

import (
	"context"
	"strings"
	"testing"
)

type recordingProvider struct {
	reqs []Request
	resp string
}

func (r *recordingProvider) Complete(_ context.Context, req Request) (Response, error) {
	r.reqs = append(r.reqs, req)
	return Response{Text: r.resp}, nil
}

// Single question language: one call with the moderation-only prompt/schema, no translation requested or returned.
func TestModerateOnly(t *testing.T) {
	p := &recordingProvider{resp: `{"allowed":true,"imageAllowed":true,"reason":"","categories":[]}`}
	res, _, err := ModerateAndTranslate(context.Background(), p, DefaultSettings(), ModerationInput{SourceLang: "de",
		Question: "Wer von uns war schon in Rom?", Options: []string{"Ja", "Nein"}, ModerateOnly: true})
	if err != nil || !res.Allowed || res.Translation.Question != "" || len(res.Translation.Options) != 0 {
		t.Fatalf("moderate only: %+v %v", res, err)
	}
	if len(p.reqs) != 1 {
		t.Fatalf("expected exactly one AI call, got %d", len(p.reqs))
	}
	req := p.reqs[0]
	if req.SchemaName != "moderation_only" || strings.Contains(req.System, "Translation: translate") ||
		!strings.Contains(req.System, "Do not translate") || strings.Contains(req.Prompt, `"targetLang":"en"`) {
		t.Fatalf("request: schema=%s system=%q prompt=%q", req.SchemaName, req.System, req.Prompt)
	}
	if _, ok := req.Schema["properties"].(map[string]any)["translation"]; ok {
		t.Fatal("moderation-only schema must not ask for a translation")
	}

	// default (both languages): translation part as before
	p2 := &recordingProvider{resp: `{"allowed":true,"imageAllowed":true,"reason":"","categories":[],"translation":{"question":"Who?","options":["Yes","No"]}}`}
	res, _, err = ModerateAndTranslate(context.Background(), p2, DefaultSettings(), ModerationInput{SourceLang: "de",
		Question: "Wer?", Options: []string{"Ja", "Nein"}})
	if err != nil || res.Translation.Question != "Who?" || p2.reqs[0].SchemaName != "moderation" ||
		!strings.Contains(p2.reqs[0].System, "Translation: translate") {
		t.Fatalf("both languages: %+v %v", res, err)
	}

	// fake provider understands the moderation-only schema
	fres, _, err := ModerateAndTranslate(context.Background(), fakeProvider{}, DefaultSettings(), ModerationInput{SourceLang: "en",
		Question: "badword question", ModerateOnly: true})
	if err != nil || fres.Allowed || fres.Translation.Question != "" {
		t.Fatalf("fake moderate only: %+v %v", fres, err)
	}
}
