package game

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/ai"
	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/store"
)

// ---- Staff check: is a soft "auto overlap" warning a real duplicate? ----
//
// The rule-based detection (autooverlap.go) only knows the topic of a question. CheckQuestionOverlap collects the
// recorded facts (family tree, or profile/org chart) about the people involved – only what the creator may see – and
// decides whether the asked information is really recorded: deterministically first (an automatic question about
// these people can be generated → duplicate), then with the AI judging the question against the facts (optional;
// without it the deterministic result is returned).

// OverlapCheck: result of CheckQuestionOverlap (JSON for staff).
type OverlapCheck struct {
	Verdict       string   `json:"verdict"` // duplicate | not_recorded | partly | unclear
	ExplanationDe string   `json:"explanationDe"`
	ExplanationEn string   `json:"explanationEn"`
	FactsDe       []string `json:"facts"`
	FactsEn       []string `json:"factsEn"`
	AIUsed        bool     `json:"aiUsed"`
	// AINote: why the AI was not used although it could have helped (disabled | unavailable | quota | failed; "" =
	// used or not needed) – set by the caller.
	AINote string `json:"aiNote,omitempty"`
}

// OverlapJudge: the AI step (nil = no AI). An error → the deterministic result is returned.
type OverlapJudge func(ctx context.Context, in ai.OverlapCheckInput) (ai.OverlapCheckResult, error)

// maxCheckPersons bounds the people whose facts are collected.
const maxCheckPersons = 8

// CheckQuestionOverlap checks the stored question id of tenant (see the section comment).
func (e *Engine) CheckQuestionOverlap(ctx context.Context, tenant store.Tenant, id uuid.UUID, judge OverlapJudge) (OverlapCheck, error) {
	var out OverlapCheck
	var in ai.OverlapCheckInput
	var det *AutoOverlap
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		q, err := store.GetQuestion(ctx, tx, id)
		if err != nil {
			return err
		}
		text, who := storedQuestionText(q), overlapSubject(q)
		if text == "" {
			return store.ErrNotFound
		}
		full, err := e.Directory(ctx, tx, tenant.ID)
		if err != nil {
			return err
		}
		viewer := questionViewer(q)
		view := full
		if full.IsFamily() && viewer != uuid.Nil {
			if view, _, err = e.ViewerDirectory(ctx, tx, tenant, viewer); err != nil {
				return err
			}
		}
		me := view.PlayerID(viewer)
		seesID := func(id uuid.UUID) bool { return id != uuid.Nil && (view.visible(id) || id == me) }

		// people involved: subject, named in the text, the correct person answer, then the creator
		var people []uuid.UUID
		add := func(id uuid.UUID) {
			if !seesID(id) || len(people) >= maxCheckPersons {
				return
			}
			for _, p := range people {
				if p == id {
					return
				}
			}
			people = append(people, id)
		}
		if who != uuid.Nil {
			add(full.PlayerID(who))
		}
		for _, id := range namedForCheck(view, q) {
			add(id)
		}
		correct := ""
		var others []string
		for i, o := range q.Options {
			label, pid := optionLabelFor(view, q, o)
			if i == 0 {
				correct = label
				add(pid)
			} else if label != "" {
				others = append(others, label)
			}
		}
		add(me)

		// deterministic: the rule detection with the full list of people (incl. the correct answer)
		disabled, err := store.DisabledAutogen(ctx, tx)
		if err != nil {
			return err
		}
		if who != uuid.Nil {
			var extra []uuid.UUID
			for _, p := range people {
				if p != full.PlayerID(who) {
					extra = append(extra, p)
				}
			}
			det = DetectAutoOverlap(full, who, OverlapInput{Text: text, Category: overlapCategory(q.Category),
				Shortcodes: tenant.Settings.Shortcodes, Disabled: disabled, Extra: extra})
		}
		out.FactsDe, out.FactsEn = checkFacts(view, people, me, seesID, tenant.Settings.Shortcodes)
		src := "family tree"
		if !view.IsFamily() {
			src = "profile and org chart"
		}
		facts := out.FactsDe
		if q.SourceLang == "en" {
			facts = out.FactsEn
		}
		in = ai.OverlapCheckInput{Question: text, CorrectAnswer: correct, OtherAnswers: others, Source: src, Facts: facts}
		return nil
	})
	if err != nil {
		return out, err
	}
	if out.FactsDe == nil {
		out.FactsDe, out.FactsEn = []string{}, []string{}
	}
	if det != nil && det.Hard {
		out.Verdict = ai.OverlapDuplicate
		out.ExplanationDe = "Danach wird schon automatisch gefragt: „" + det.ExampleDe + "“"
		out.ExplanationEn = "This is already asked automatically: “" + det.ExampleEn + "”"
		return out, nil
	}
	if judge != nil {
		if res, err := judge(ctx, in); err == nil {
			out.Verdict, out.ExplanationDe, out.ExplanationEn, out.AIUsed = res.Verdict, res.ExplanationDe, res.ExplanationEn, true
			return out, nil
		}
	}
	switch {
	case det != nil && det.Reason == OverlapMissingData:
		out.Verdict = ai.OverlapNotRecorded
		out.ExplanationDe = "Für die beteiligten Personen ist dazu nichts hinterlegt – es gibt keine automatische Frage dazu."
		out.ExplanationEn = "Nothing on this is recorded for the people involved – there is no automatic question about it."
	case det == nil:
		out.Verdict = ai.OverlapNotRecorded
		out.ExplanationDe = "Keine passende automatische Frage gefunden."
		out.ExplanationEn = "No matching automatic question found."
	default:
		out.Verdict = ai.OverlapUnclear
		out.ExplanationDe = "Das Thema passt nur ungefähr – bitte anhand der hinterlegten Daten selbst prüfen."
		out.ExplanationEn = "The topic matches only loosely – please check against the recorded data yourself."
	}
	return out, nil
}

// questionViewer: whose view limits the facts – the suggester of a suggestion, otherwise the creator (user ids).
func questionViewer(q store.Question) uuid.UUID {
	if q.Category == CategoryCompany && q.SuggestedByID != nil {
		return *q.SuggestedByID
	}
	return q.CreatorID
}

// namedForCheck: the people named in the question (namedIn) plus, in family tenants, persons named by given and middle
// name ("Anna Emma") or by a unique nickname.
func namedForCheck(d *Directory, q store.Question) []uuid.UUID {
	out := namedIn(d, q)
	if !d.IsFamily() {
		return out
	}
	text := normalizeOverlap(deref(q.TextDe) + " " + deref(q.TextEn))
	nick := map[string][]uuid.UUID{}
	for _, u := range d.Users {
		fp := d.fp(u.ID)
		if fp == nil {
			continue
		}
		if g, m := strings.TrimSpace(fp.p.GivenName), strings.TrimSpace(fp.p.PublicMiddleName()); g != "" && m != "" &&
			strings.Contains(text, normalizeOverlap(g+" "+m)) {
			out = append(out, u.ID)
		}
		if n := strings.ToLower(strings.TrimSpace(fp.p.Nickname)); len([]rune(n)) >= 3 {
			nick[n] = append(nick[n], u.ID)
		}
	}
	for n, ids := range nick {
		if len(ids) == 1 && strings.Contains(text, normalizeOverlap(n)) {
			out = append(out, ids[0])
		}
	}
	return out
}

// optionLabelFor: the visible label of an answer option and the person behind it (uuid.Nil for non-person answers).
func optionLabelFor(d *Directory, q store.Question, o store.Option) (string, uuid.UUID) {
	switch o.Kind {
	case "self":
		if e := d.Any(questionViewer(q)); e != nil {
			return e.Name, e.ID
		}
	case store.OptionUser, store.OptionPerson:
		if o.Ref == nil {
			break
		}
		e := d.Any(*o.Ref)
		if e == nil && d.IsFamily() {
			if fp := d.fp(*o.Ref); fp != nil && fp.entry != nil {
				e = fp.entry
			}
		}
		if e != nil {
			return e.Name, e.ID
		}
	case "department":
		if o.Ref != nil {
			if n, ok := d.DeptName(*o.Ref); ok {
				return n, uuid.Nil
			}
		}
	case "random":
	default:
		if o.De != "" {
			return o.De, uuid.Nil
		}
		return o.En, uuid.Nil
	}
	return "", uuid.Nil
}

// checkFacts: the recorded facts about people (German and English sentences), only visible people and public fields.
func checkFacts(d *Directory, people []uuid.UUID, me uuid.UUID, sees func(uuid.UUID) bool, shortcodes bool) (de, en []string) {
	de, en = []string{}, []string{}
	addF := func(fde, fen string) {
		if len(de) < ai.MaxOverlapFacts {
			de, en = append(de, fde), append(en, fen)
		}
	}
	for _, id := range people {
		if d.IsFamily() {
			familyFacts(d, id, me, sees, addF)
		} else {
			companyFacts(d, id, shortcodes, addF)
		}
	}
	return de, en
}

func pdateText(p *family.PDate) string {
	switch p.Precision() {
	case family.PrecisionDayMonth:
		return fmt.Sprintf("%02d.%02d.", p.Day, int(p.Month))
	case family.PrecisionYear:
		return fmt.Sprintf("%04d", p.Year)
	}
	return fmt.Sprintf("%02d.%02d.%04d", p.Day, int(p.Month), p.Year)
}

func familyFacts(d *Directory, id, me uuid.UUID, sees func(uuid.UUID) bool, addF func(de, en string)) {
	fp := d.fp(id)
	if fp == nil {
		return
	}
	g, p, n := d.fam.g, fp.p, d.famName(id)
	names := func(ids []uuid.UUID) string {
		var out []string
		for _, x := range ids {
			if sees(x) {
				out = append(out, d.famName(x))
			}
		}
		return strings.Join(out, ", ")
	}
	list := func(de, en string, ids []uuid.UUID) {
		if s := names(ids); s != "" {
			addF(n+" – "+de+": "+s, n+" – "+en+": "+s)
		}
	}
	if id != me && me != uuid.Nil {
		if l := d.label(me, id, "de"); l != "" {
			m := d.famName(me)
			addF(n+" ist "+l+" von "+m, n+" is "+m+"'s "+d.label(me, id, "en"))
		}
	}
	if fp.bdate != nil {
		s := pdateText(fp.bdate)
		addF(n+" – geboren: "+s, n+" – born: "+s)
	}
	if p.Death != nil {
		s := pdateText(p.Death)
		addF(n+" – gestorben: "+s, n+" – died: "+s)
	} else if p.Deceased {
		addF(n+" ist verstorben", n+" is deceased")
	}
	if fp.residence != "" {
		addF(n+" – Wohnort: "+fp.residence, n+" – lives in: "+fp.residence)
	}
	if fp.profession != "" {
		addF(n+" – Beruf: "+fp.profession, n+" – profession: "+fp.profession)
	}
	if m := strings.TrimSpace(p.MaidenName); m != "" {
		addF(n+" – Geburtsname: "+m, n+" – maiden name: "+m)
	}
	if m := strings.TrimSpace(p.PublicMiddleName()); m != "" {
		addF(n+" – zweiter Vorname: "+m, n+" – middle name: "+m)
	}
	if m := strings.TrimSpace(p.Nickname); m != "" {
		addF(n+" – Spitzname: "+m, n+" – nickname: "+m)
	}
	list("Eltern", "parents", g.Parents(id))
	list("Kinder", "children", g.Children(id))
	var sibs []uuid.UUID
	for _, s := range g.Siblings(id) {
		sibs = append(sibs, s.ID)
	}
	list("Geschwister", "siblings", sibs)
	for _, pt := range g.Partners(id) {
		if !sees(pt.Other) {
			continue
		}
		o := d.famName(pt.Other)
		de, en := "Partner:in", "partner"
		switch {
		case pt.Married && pt.Current:
			de, en = "verheiratet mit", "married to"
		case pt.Married:
			de, en = "früher verheiratet mit", "formerly married to"
		case !pt.Current:
			de, en = "frühere:r Partner:in", "former partner"
		}
		extraDe, extraEn := "", ""
		if pt.Civil != nil {
			extraDe += fmt.Sprintf(", standesamtlich %d", pt.Civil.Year())
			extraEn += fmt.Sprintf(", civil wedding %d", pt.Civil.Year())
		}
		if pt.Church != nil {
			extraDe += fmt.Sprintf(", kirchlich %d", pt.Church.Year())
			extraEn += fmt.Sprintf(", church wedding %d", pt.Church.Year())
		}
		addF(n+" – "+de+": "+o+extraDe, n+" – "+en+": "+o+extraEn)
	}
	list("Pate/Patin", "godparent", g.Godparents(id))
	list("Patenkind(er)", "godchild(ren)", g.Godchildren(id))
	for _, pet := range g.Pets(id) {
		pp := g.Person(pet)
		if pp == nil || pp.Excluded {
			continue
		}
		sp, spEn := strings.TrimSpace(pp.Species), family.SpeciesEN(pp.Species)
		de, en := n+" – Haustier: "+pp.DisplayName(), n+" – pet: "+pp.DisplayName()
		if sp != "" {
			de, en = de+" ("+sp+")", en+" ("+spEn+")"
		}
		addF(de, en)
	}
	list("Freund:innen", "friends", g.Friends(id))
	list("Kolleg:innen", "colleagues", g.Colleagues(id))
	list("Nachbar:innen", "neighbours", g.Neighbors(id))
	list("Chef:in", "boss", g.Bosses(id))
	list("Mitarbeitende", "employees", g.Employees(id))
}

func companyFacts(d *Directory, id uuid.UUID, shortcodes bool, addF func(de, en string)) {
	e := d.Any(id)
	if e == nil {
		return
	}
	n := e.Name
	if v := strings.TrimSpace(deref(e.Department)); v != "" {
		addF(n+" – Abteilung: "+v, n+" – department: "+v)
	}
	for _, v := range e.ExtraDepts {
		if v = strings.TrimSpace(v); v != "" {
			addF(n+" – weitere Abteilung: "+v, n+" – additional department: "+v)
		}
	}
	if v := strings.TrimSpace(deref(e.Title)); v != "" {
		addF(n+" – Position: "+v, n+" – job title: "+v)
	}
	if e.ManagerID != nil {
		if m := d.Any(*e.ManagerID); m != nil && !m.Hidden {
			addF(n+" – Führungskraft: "+m.Name, n+" – manager: "+m.Name)
		}
	}
	if rs := d.reports[id]; len(rs) > 0 {
		var ns []string
		for _, r := range rs {
			if !r.Hidden {
				ns = append(ns, r.Name)
			}
		}
		if len(ns) > 0 {
			s := strings.Join(ns, ", ")
			addF(n+" – direkte Mitarbeitende: "+s, n+" – direct reports: "+s)
		}
	}
	if e.HireDate != nil {
		s := e.HireDate.Format("01/2006")
		addF(n+" – im Unternehmen seit: "+s, n+" – with the company since: "+s)
	}
	if v := strings.TrimSpace(deref(e.Location)); v != "" {
		addF(n+" – Standort: "+v, n+" – location: "+v)
	}
	if shortcodes && e.Code != "" {
		addF(n+" – Kürzel: "+e.Code, n+" – short code: "+e.Code)
	}
}
