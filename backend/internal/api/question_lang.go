package api

import (
	"github.com/teamguess/backend/internal/ai"
	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/store"
)

// Tenant question language (settings.questionLanguages = de | en): all question content leaving the API is
// collapsed to that language (see store.LocalizePayload), so every player sees the same language regardless
// of their UI locale. "both" (default) leaves the payloads untouched.

func localizeQuestion(t store.Tenant, q *game.QuestionView) *game.QuestionView {
	lang := t.Settings.QuestionLang()
	if q == nil || lang == "" {
		return q
	}
	c := *q
	c.InstancePayload = store.LocalizePayload(q.InstancePayload, lang)
	return &c
}

func localizeResult(t store.Tenant, res *game.AnswerResult) *game.AnswerResult {
	lang := t.Settings.QuestionLang()
	if res == nil || lang == "" {
		return res
	}
	c := *res
	c.Reveal = store.LocalizeReveal(res.Reveal, lang)
	c.Chosen = store.LocalizeReveal(res.Chosen, lang)
	return &c
}

func localizeQotD(t store.Tenant, st *game.QotDState) *game.QotDState {
	if st == nil || st.Question == nil || t.Settings.QuestionLang() == "" {
		return st
	}
	c := *st
	c.Question = localizeQuestion(t, st.Question)
	return &c
}

// questionLanguagesOf: the tenant's question languages for clients: both | de | en.
func questionLanguagesOf(t store.Tenant) string {
	if l := t.Settings.QuestionLang(); l != "" {
		return l
	}
	return store.QuestionLangsBoth
}

// singleLangSpecial: with a single question language the special-question editor only shows that language's
// text – mirror it into the other field (both are required by ai.ValidateSpecial; nobody sees the copy).
func singleLangSpecial(t store.Tenant, in *ai.SpecialSuggestion) {
	switch t.Settings.QuestionLang() {
	case "de":
		in.TextEn = in.TextDe
	case "en":
		in.TextDe = in.TextEn
	}
}
