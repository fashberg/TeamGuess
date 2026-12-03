package api

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/store"
)

// Tenant question language: tenant admins set it (invalid values 400), /me exposes it, a single language
// disables the translation preview and accepts questions only in that language.
func TestQuestionLanguagesSetting(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false, "corp.test")
	admin := e.user(tn, "adm."+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	player := e.user(tn, "p."+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)
	ca := mtSession(t, *e.sessionFor(tn, admin, store.RoleTenantAdmin))
	cp := mtSession(t, *e.sessionFor(tn, player, store.RolePlayer))
	put := func(v string) mtResp {
		return e.do("PUT", "/api/admin/tenants/"+tn.ID.String(), map[string]any{"name": tn.Name,
			"settings": map[string]any{"questionLanguages": v}}, ca)
	}
	meLang := func() any {
		r := e.do("GET", "/api/me", nil, cp)
		if r.code != 200 {
			t.Fatalf("me: %d %v", r.code, r.body)
		}
		return r.body["tenant"].(map[string]any)["questionLanguages"]
	}
	if l := meLang(); l != "both" {
		t.Fatalf("default must be both, got %v", l)
	}
	if r := put("fr"); r.code != 400 || r.body["error"] != "invalid_question_languages" {
		t.Fatalf("invalid value: %d %v", r.code, r.body)
	}
	if r := put("de"); r.code != 200 {
		t.Fatalf("tenant admin sets de: %d %v", r.code, r.body)
	}
	if l := meLang(); l != "de" {
		t.Fatalf("me after set: %v", l)
	}
	// other settings are kept on a partial update
	if cur, err := store.GetTenant(context.Background(), e.s.DB.Sys, tn.ID); err != nil || cur.Settings.AuthMode != store.AuthManual ||
		cur.Settings.QuestionLang() != "de" {
		t.Fatalf("stored settings: %+v %v", cur.Settings, err)
	}
	// no translation preview (and no AI call) with a single language
	if r := e.do("POST", "/api/questions/translate", map[string]any{"text": "Wer von uns war schon in Rom?"}, cp); r.code != 409 ||
		r.body["error"] != "translation_disabled" {
		t.Fatalf("translate preview: %d %v", r.code, r.body)
	}
	// questions only in the tenant's language
	q := map[string]any{"category": "general", "lang": "en", "text": "Which city is the capital of Italy?",
		"answers": []string{"Rome", "Milan", "Naples", "Turin"}, "correctIndex": 0}
	if r := e.do("POST", "/api/questions", q, cp); r.code != 400 || r.body["error"] != "question_lang" {
		t.Fatalf("english question in a German-only tenant: %d %v", r.code, r.body)
	}
	if r := put("both"); r.code != 200 {
		t.Fatalf("back to both: %d %v", r.code, r.body)
	}
	if l := meLang(); l != "both" {
		t.Fatalf("me after reset: %v", l)
	}
}

// The API collapses De/En pairs of questions and reveals to the tenant's question language.
func TestLocalizeForQuestionLanguage(t *testing.T) {
	de := store.Tenant{Settings: store.TenantSettings{QuestionLanguages: "de"}}
	both := store.Tenant{}
	q := &game.QuestionView{InstancePayload: store.InstancePayload{TextDe: "Wer ist das?", TextEn: "Who is this?",
		Options: []store.PayloadOption{{De: "Hund", En: "Dog"}, {De: "Anna", En: "Anna"}, {De: "", En: "only en"}}}}
	if got := localizeQuestion(both, q); got != q {
		t.Fatal("both: payload must stay untouched")
	}
	got := localizeQuestion(de, q)
	if got.TextEn != "Wer ist das?" || got.TextDe != "Wer ist das?" || got.Options[0].En != "Hund" || got.Options[2].De != "only en" {
		t.Fatalf("collapsed: %+v", got.InstancePayload)
	}
	if q.TextEn != "Who is this?" || q.Options[0].En != "Dog" {
		t.Fatal("original payload must not be modified")
	}
	res := &game.AnswerResult{
		Reveal: &store.Reveal{Kinship: "deine Tante", KinshipEn: "your aunt", Relation: "Tante von Lena", RelationEn: "Lena's aunt",
			People: []store.RevealPerson{{Kinship: "Enkelin", KinshipEn: "granddaughter"}}},
		Chosen: &store.Reveal{ExplainDe: "Anna ist Tante von Lena.", ExplainEn: "Anna is Lena's aunt.", Species: "Hund", SpeciesEn: "dog"},
	}
	en := store.Tenant{Settings: store.TenantSettings{QuestionLanguages: "en"}}
	lr := localizeResult(en, res)
	if lr.Reveal.Kinship != "your aunt" || lr.Reveal.Relation != "Lena's aunt" || lr.Reveal.People[0].Kinship != "granddaughter" ||
		lr.Chosen.ExplainDe != "Anna is Lena's aunt." || lr.Chosen.Species != "dog" {
		t.Fatalf("reveal: %+v chosen: %+v", lr.Reveal, lr.Chosen)
	}
	if res.Reveal.Kinship != "deine Tante" || res.Reveal.People[0].Kinship != "Enkelin" {
		t.Fatal("original reveal must not be modified")
	}
}
