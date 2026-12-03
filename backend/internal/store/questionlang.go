package store

// Single question language (TenantSettings.QuestionLang): every player sees questions, answers and the
// reveal in the tenant's question language, regardless of their UI language. Instead of teaching every
// producer of De/En pairs (templates, company questions, family kinship labels, explanations …) about it,
// the API collapses each De/En pair of an outgoing payload to the question language (with fallback to the
// other language for legacy single-language content) – the client keeps picking by its UI locale and gets
// the same text in both fields.

// PickLang returns the text in lang, falling back to the other language if it is empty.
func PickLang(de, en, lang string) string {
	if lang == "en" {
		if en != "" {
			return en
		}
		return de
	}
	if de != "" {
		return de
	}
	return en
}

// collapse sets both fields of a De/En pair to the text in lang.
func collapse(de, en *string, lang string) {
	v := PickLang(*de, *en, lang)
	*de, *en = v, v
}

// LocalizePayload returns the payload with all De/En pairs collapsed to lang ("" = unchanged).
func LocalizePayload(p InstancePayload, lang string) InstancePayload {
	if lang == "" {
		return p
	}
	collapse(&p.TextDe, &p.TextEn, lang)
	opts := make([]PayloadOption, len(p.Options))
	for i, o := range p.Options {
		collapse(&o.De, &o.En, lang)
		opts[i] = o
	}
	p.Options = opts
	return p
}

// LocalizeReveal returns a copy of the reveal with all De/En pairs collapsed to lang ("" = unchanged).
// The German fields have no suffix (Kinship/KinshipEn, Relation/RelationEn …).
func LocalizeReveal(r *Reveal, lang string) *Reveal {
	if r == nil || lang == "" {
		return r
	}
	c := *r
	collapse(&c.Kinship, &c.KinshipEn, lang)
	collapse(&c.Relation, &c.RelationEn, lang)
	collapse(&c.Species, &c.SpeciesEn, lang)
	collapse(&c.Generation, &c.GenerationEn, lang)
	collapse(&c.ExplainDe, &c.ExplainEn, lang)
	if c.People != nil {
		c.People = make([]RevealPerson, len(r.People))
		for i, p := range r.People {
			collapse(&p.Kinship, &p.KinshipEn, lang)
			c.People[i] = p
		}
	}
	return &c
}
