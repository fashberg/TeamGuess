package game

import (
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/store"
)

// ---- Family edition: question catalogue (design §4) ----
//
// Rules baked into Eligible/Build:
//   - excluded persons never appear (they are not in Directory.Users/byID; counts and proof lists that would
//     need them are skipped),
//   - private fields are blanked when the directory is built (family.go),
//   - deceased: no profession or birthday-month questions, age in the conditional ("Wie alt wäre …"), residence
//     in the past tense, counts in the present tense with "(†)", death year only ≥ 5 years after the death,
//   - minors (< MinorAgeQuestions): never residence,
//   - pets only in the pet templates (subject = pet via Pool, or the owner for the pet name); pet options are
//     only other pet names / species, people options never contain pets,
//   - the player's own person is never the subject (Generate) nor the correct answer of a people question.

const familyPrefix = "fam_"

// famOK wraps an eligibility check for person subjects (no pets).
func famOK(f func(d *Directory, fp *famPerson) bool) func(d *Directory, u *store.DirEntry) bool {
	return func(d *Directory, u *store.DirEntry) bool {
		fp := d.fp(u.ID)
		return fp != nil && !fp.p.IsPet() && f(d, fp)
	}
}

// petOK wraps an eligibility check for pet subjects.
func petOK(f func(d *Directory, fp *famPerson) bool) func(d *Directory, u *store.DirEntry) bool {
	return func(d *Directory, u *store.DirEntry) bool {
		fp := d.fp(u.ID)
		return fp != nil && fp.p.IsPet() && d.visible(u.ID) && f(d, fp)
	}
}

func petPool(d *Directory) []*store.DirEntry {
	if d.fam == nil {
		return nil
	}
	return d.fam.pets
}

func (b *builder) sfp() *famPerson { return b.d.fp(b.subject.ID) }

// pickID: random visible id from ids that is not the player (nil if none).
func (b *builder) pickID(ids []uuid.UUID) *store.DirEntry {
	var cands []*store.DirEntry
	for _, id := range ids {
		if e := b.d.byID[id]; e != nil && id != b.player {
			cands = append(cands, e)
		}
	}
	if len(cands) == 0 {
		return nil
	}
	return cands[b.rng.IntN(len(cands))]
}

func inIDs(ids []uuid.UUID, id uuid.UUID) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

func parentsOfGender(d *Directory, id uuid.UUID, gender string) []uuid.UUID {
	var out []uuid.UUID
	for _, p := range d.fam.g.Parents(id) {
		if fp := d.fp(p); fp != nil && fp.p.Gender == gender && d.visible(p) {
			out = append(out, p)
		}
	}
	return out
}

func partnerIDs(ps []family.Partner) []uuid.UUID {
	out := make([]uuid.UUID, len(ps))
	for i, p := range ps {
		out[i] = p.Other
	}
	return out
}

// answerPerson: question whose correct answer is a person (photo answers): reveal = that person with the
// relation to the subject.
func (b *builder) answerPerson(key, de, en string, correct *store.DirEntry, gender bool, skip func(*famPerson) bool) (*Generated, bool) {
	people := b.famPick(correct, 3, gender, skip)
	if people == nil {
		return nil, false
	}
	g := b.finish(key, de, en, "", b.personOptions(people, true))
	g.Reveal = famReveal(b.d, correct.ID)
	g.Reveal.Relation, g.Reveal.RelationEn = b.d.relation(b.subject.ID, correct.ID)
	g.Reveal.Path, g.Reveal.PathEn = b.d.kinPath(b.subject.ID, correct.ID)
	return g, true
}

// godparentAnswer: the revealed godparent's relation names the godparenthood ("Patenonkel und Onkel von Lena
// Weber") – the plain kinship label would hide the asked fact when godparent and godchild are also related.
func (b *builder) godparentAnswer(g *Generated, ok bool) (*Generated, bool) {
	if !ok || g.Reveal == nil || g.Reveal.PersonID == nil {
		return g, ok
	}
	gp := *g.Reveal.PersonID
	k, of := family.Kinship{Direct: family.DirectGodparent}, b.d.fam.g.Person(gp)
	g.Reveal.Relation, g.Reveal.RelationEn = b.d.relationWith(b.subject.ID, gp, b.d.fam.g.Label(k, "de", of), b.d.fam.g.Label(k, "en", of))
	g.Reveal.Path, g.Reveal.PathEn = b.d.kinPath(b.subject.ID, gp)
	return g, ok
}

func parentTemplate(key, gender, de, en string) Template {
	return Template{Key: key, MinTier: 1, Difficulty: 1, Condition: "parent(" + gender + ")",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool { return len(parentsOfGender(d, fp.p.ID, gender)) > 0 }),
		Build: func(b *builder) (*Generated, bool) {
			ps := parentsOfGender(b.d, b.subject.ID, gender)
			correct := b.pickID(ps)
			if correct == nil || len(ps) != 1 && len(ps) != 2 {
				return nil, false
			}
			g := b.d.fam.g
			// neither real parents nor step-parents (partners of the parents) as distractors
			var steps []uuid.UUID
			for _, p := range g.Parents(b.subject.ID) {
				steps = append(steps, partnerIDs(g.Partners(p))...)
			}
			n := b.subject.Name
			return b.answerPerson(key, strings.ReplaceAll(de, "{name}", n), strings.ReplaceAll(en, "{name}", n), correct, true,
				func(fx *famPerson) bool {
					return inIDs(g.Parents(b.subject.ID), fx.p.ID) || inIDs(steps, fx.p.ID)
				})
		}}
}

// countTemplate: "how many …" with a proof list (all counted persons must be visible).
// complete gates the question on the counted set being known to be complete (completeness marks, family/
// completeness.go) – counting an incomplete tree would be unfair.
func countTemplate(key string, minTier, diff, minCount int, cond string, ids func(d *Directory, id uuid.UUID) []uuid.UUID,
	complete func(g *family.Graph, id uuid.UUID, at time.Time) bool, text func(name string) (string, string)) Template {
	return Template{Key: key, MinTier: minTier, Difficulty: diff, Condition: cond + ",complete",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool {
			xs := ids(d, fp.p.ID)
			return len(xs) >= minCount && d.visibleAll(xs) && complete(d.fam.g, fp.p.ID, d.fam.now)
		}),
		Build: func(b *builder) (*Generated, bool) {
			xs := ids(b.d, b.subject.ID)
			// deceased: present tense with a cross – the relatives usually still live, so "hatte" would be wrong
			n := b.subject.Name
			if b.sfp().deceased() {
				n += " (†)"
			}
			de, en := text(n)
			g := b.finish(key, de, en, photo(b.subject), intOptions(NumericOptions(len(xs), b.rng)))
			g.Reveal = famReveal(b.d, b.subject.ID)
			g.Reveal.People = famProof(b.d, b.subject.ID, xs)
			return g, true
		}}
}

// weddingTemplate: year of the civil/church wedding of the subject with a partner.
func weddingTemplate(key string, minTier, diff int, church bool, de, en string) Template {
	date := func(p family.Partner) *time.Time {
		if church {
			return p.Church
		}
		return p.Civil
	}
	edges := func(d *Directory, id uuid.UUID) []family.Partner {
		return d.partnersOf(id, func(p family.Partner) bool { return p.Married && date(p) != nil })
	}
	cond := "civilDate"
	if church {
		cond = "churchDate"
	}
	return Template{Key: key, MinTier: minTier, Difficulty: diff, Condition: cond,
		Eligible: famOK(func(d *Directory, fp *famPerson) bool { return len(edges(d, fp.p.ID)) > 0 }),
		Build: func(b *builder) (*Generated, bool) {
			es := edges(b.d, b.subject.ID)
			p := es[b.rng.IntN(len(es))]
			if p.Other == b.player {
				return nil, false
			}
			vals := nearValues(date(p).Year(), 1850, time.Now().Year(), b.rng)
			if vals == nil {
				return nil, false
			}
			if b.level >= WeddingTrapLevel && separateWeddings(p) { // the other wedding's year as a trap
				other := p.Civil
				if !church {
					other = p.Church
				}
				vals = withTrap(vals, other.Year())
			}
			r := strings.NewReplacer("{a}", b.subject.Name, "{b}", b.d.byID[p.Other].Name)
			g := b.finish(key, r.Replace(de), r.Replace(en), "", intOptions(vals))
			// the card names the asked couple and wedding (the default partner line shows the current partner and
			// prefers the civil date)
			g.Reveal = famReveal(b.d, b.subject.ID)
			g.Reveal.Partner = "⚭ " + b.d.byID[p.Other].Name + ", " + strconv.Itoa(date(p).Year())
			g.Reveal.Wedding = map[bool]string{false: "civil", true: "church"}[church]
			return g, true
		}}
}

// weddingYearsBothTemplate: "In welchen Jahren haben A und B geheiratet (standesamtlich / kirchlich)?" for couples
// whose civil and church weddings fall in different calendar years; the answer names both years ("1983 / 1984").
// Distractors: the swapped pair, both years shifted alike, or one of them shifted.
func weddingYearsBothTemplate(key string, minTier, minLevel int) Template {
	edges := func(d *Directory, id uuid.UUID) []family.Partner {
		return d.partnersOf(id, func(p family.Partner) bool { return p.Married && separateWeddings(p) })
	}
	return Template{Key: key, MinTier: minTier, MinLevel: minLevel, Difficulty: 4, Condition: "civilDate,churchDate,differentYears",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool { return len(edges(d, fp.p.ID)) > 0 }),
		Build: func(b *builder) (*Generated, bool) {
			es := edges(b.d, b.subject.ID)
			p := es[b.rng.IntN(len(es))]
			if p.Other == b.player {
				return nil, false
			}
			civil, church := p.Civil.Year(), p.Church.Year()
			opts := weddingPairOptions(civil, church, time.Now().Year(), b.rng)
			if opts == nil {
				return nil, false
			}
			a, o := b.subject.Name, b.d.byID[p.Other].Name
			g := b.finish(key, "In welchen Jahren haben "+a+" und "+o+" geheiratet (standesamtlich / kirchlich)?",
				"In which years did "+a+" and "+o+" marry (civil / church wedding)?", "", opts)
			g.Reveal = famReveal(b.d, b.subject.ID)
			g.Reveal.Partner = "⚭ " + o + ", " + yearPair(civil, church)
			g.Reveal.Wedding = "both"
			return g, true
		}}
}

// WeddingTrapLevel: from this player level wedding questions get harder when civil and church wedding fall in
// different years – the single-year/years-married questions offer the other wedding's value as a distractor, and
// fam_wedding_years_both asks for both years.
const WeddingTrapLevel = 12

// withTrap: vals (correct first, then distractors) with trap among the distractors – replaces the last one unless
// trap is already there or is the correct value.
func withTrap(vals []int, trap int) []int {
	for _, v := range vals {
		if v == trap {
			return vals
		}
	}
	out := append([]int(nil), vals...)
	out[len(out)-1] = trap
	return out
}

func yearPair(civil, church int) string { return strconv.Itoa(civil) + " / " + strconv.Itoa(church) }

// weddingPairOptions: the correct "civil / church" pair first plus 3 distinct distractor pairs within 1850 … maxYear.
func weddingPairOptions(civil, church, maxYear int, rng *rand.Rand) []store.PayloadOption {
	type pair struct{ c, k int }
	seen := map[pair]bool{{civil, church}: true}
	vals := []pair{{civil, church}}
	add := func(c, k int) {
		q := pair{c, k}
		if len(vals) < 4 && c != k && c >= 1850 && k >= 1850 && c <= maxYear && k <= maxYear && !seen[q] {
			seen[q] = true
			vals = append(vals, q)
		}
	}
	add(church, civil) // swapped: who remembers which came first?
	for _, i := range rng.Perm(12) {
		d := i/4 + 1
		if i%2 == 1 {
			d = -d
		}
		switch i % 4 / 2 {
		case 0:
			add(civil+d, church+d) // both shifted alike
		default:
			if rng.IntN(2) == 0 {
				add(civil+d, church)
			} else {
				add(civil, church+d)
			}
		}
	}
	if len(vals) < 4 {
		return nil
	}
	opts := make([]store.PayloadOption, len(vals))
	for i, v := range vals {
		s := yearPair(v.c, v.k)
		opts[i] = store.PayloadOption{De: s, En: s}
	}
	return opts
}

// socialIDs: visible persons of a social edge kind of id (boss edges: bosses=true → id's bosses, false → id's
// employees).
func socialIDs(d *Directory, id uuid.UUID, kind string, bosses bool) []uuid.UUID {
	g := d.fam.g
	var xs []uuid.UUID
	switch kind {
	case family.RelFriend:
		xs = g.Friends(id)
	case family.RelColleague:
		xs = g.Colleagues(id)
	case family.RelNeighbor:
		xs = g.Neighbors(id)
	case family.RelBoss:
		if bosses {
			xs = g.Bosses(id)
		} else {
			xs = g.Employees(id)
		}
	}
	var out []uuid.UUID
	for _, x := range xs {
		if d.visible(x) {
			out = append(out, x)
		}
	}
	return out
}

// socialTemplate: "Wer ist mit {name} befreundet?" & co. – the answer is a person with a direct social edge of
// that kind to the subject (no inference); distractors never have such an edge to the subject. text gets the
// subject's name, the correct person's gender and whether the subject has more than one such person.
func socialTemplate(key string, minTier, diff int, kind string, bosses bool, text func(n, gender string, several bool) (string, string)) Template {
	cond := kind
	if kind == family.RelBoss && !bosses {
		cond = "employee"
	}
	return Template{Key: key, MinTier: minTier, Difficulty: diff, Condition: cond,
		Eligible: famOK(func(d *Directory, fp *famPerson) bool { return len(socialIDs(d, fp.p.ID, kind, bosses)) > 0 }),
		Build: func(b *builder) (*Generated, bool) {
			xs := socialIDs(b.d, b.subject.ID, kind, bosses)
			correct := b.pickID(xs)
			if correct == nil {
				return nil, false
			}
			de, en := text(b.subject.Name, b.d.fp(correct.ID).p.Gender, len(xs) > 1)
			// the question implies the gender only where the wording does (Chef/Chefin, Nachbar/Nachbarin, …)
			gender := kind != family.RelFriend && !(kind == family.RelBoss && !bosses)
			g, ok := b.answerPerson(key, de, en, correct, gender, func(fx *famPerson) bool {
				return fx.p.ID == b.subject.ID || inIDs(xs, fx.p.ID)
			})
			if ok { // name the social edge even when the two are also related ("Freundin und Cousine von …")
				sg := b.d.fam.g
				g.Reveal.Relation, g.Reveal.RelationEn = b.d.relationWith(b.subject.ID, correct.ID,
					sg.SocialLabelOf(b.subject.ID, correct.ID, "de"), sg.SocialLabelOf(b.subject.ID, correct.ID, "en"))
				g.Reveal.Path, g.Reveal.PathEn = b.d.kinPath(b.subject.ID, correct.ID)
			}
			return g, ok
		}}
}

// qualifiesForLabel: relationship usable in label questions (blood or in-law, no direct edge, not parent/child).
// kinshipPickWeight: "around the corner" relatives (cousins, aunts, nieces, in-laws) are preferred over straight
// lines up/down – a family has few grandparents, so "Wer ist der Opa/Uropa von …?" would keep hitting the same person.
func kinshipPickWeight(k family.Kinship) float64 {
	switch {
	case k.IsBlood() && (k.Up == 0 || k.Down == 0): // grandparents, great-grandparents, grandchildren …
		return 0.25
	case k.IsBlood(): // lateral: siblings' lines, cousins, aunts/uncles, nieces/nephews
		return 3
	}
	return 1.5 // in-laws, step relations
}

// pickKinship draws one of cands weighted by kinshipPickWeight (cands sorted for determinism).
func pickKinship(cands []uuid.UUID, kin func(uuid.UUID) family.Kinship, rng *rand.Rand) uuid.UUID {
	total := 0.0
	for _, id := range cands {
		total += kinshipPickWeight(kin(id))
	}
	x := rng.Float64() * total
	for _, id := range cands {
		if x -= kinshipPickWeight(kin(id)); x < 0 {
			return id
		}
	}
	return cands[len(cands)-1]
}

func qualifiesForLabel(k family.Kinship) bool {
	if k.Direct != "" {
		return false
	}
	if k.IsBlood() && ((k.Up == 1 && k.Down == 0) || (k.Up == 0 && k.Down == 1)) {
		return false
	}
	return true
}

// labelSet: German labels (primary + also) of b relative to a.
func labelSet(g *family.Graph, k family.Kinship, of *family.Person) []string {
	var out []string
	add := func(k family.Kinship) {
		out = append(out, g.Label(k, "de", of))
		// a spouse is a partner too: "Nichte (angeheiratet)" also counts as "Partnerin des Neffen"
		if k.Affinal != "" && k.Married {
			k.Married = false
			out = append(out, g.Label(k, "de", of))
		}
	}
	add(k)
	for _, a := range k.Also {
		add(a)
	}
	return out
}

func containsStr(xs []string, s string) bool {
	for _, x := range xs {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

var familyTemplates = []Template{
	{Key: "fam_photo_who", MinTier: 1, Difficulty: 1, Condition: "photo",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool { return fp.entry.PhotoKey != nil }),
		Build: func(b *builder) (*Generated, bool) {
			people := b.famPick(b.subject, 3, true, nil)
			if people == nil {
				return nil, false
			}
			return b.finish("fam_photo_who", "Wer ist das?", "Who is this?", photo(b.subject), b.personOptions(people, false)), true
		}},
	{Key: "fam_name_photo", MinTier: 2, Difficulty: 2, PhotoOnly: true, Condition: "photo,distractorPhotos",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool { return fp.entry.PhotoKey != nil }),
		Build: func(b *builder) (*Generated, bool) {
			people := b.famPick(b.subject, 3, true, func(fx *famPerson) bool { return fx.entry.PhotoKey == nil })
			if people == nil {
				return nil, false
			}
			opts := make([]store.PayloadOption, len(people))
			for i, p := range people {
				id := p.ID
				opts[i] = store.PayloadOption{Image: photo(p), Ref: &id}
			}
			n := b.subject.Name
			return b.finish("fam_name_photo", "Wer ist "+n+"?", "Which one is "+n+"?", "", opts), true
		}},
	parentTemplate("fam_mother_of", family.GenderFemale, "Wer ist die Mutter von {name}?", "Who is {name}'s mother?"),
	parentTemplate("fam_father_of", family.GenderMale, "Wer ist der Vater von {name}?", "Who is {name}'s father?"),
	{Key: "fam_child_of", MinTier: 1, Difficulty: 1, Condition: "children>=1",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool { return len(d.entries(d.fam.g.Children(fp.p.ID))) > 0 }),
		Build: func(b *builder) (*Generated, bool) {
			g := b.d.fam.g
			correct := b.pickID(g.Children(b.subject.ID))
			if correct == nil {
				return nil, false
			}
			// neither own children nor children of (former) partners (step-children) as distractors
			var steps []uuid.UUID
			for _, p := range g.Partners(b.subject.ID) {
				steps = append(steps, g.Children(p.Other)...)
			}
			n := b.subject.Name
			return b.answerPerson("fam_child_of", "Wer ist ein Kind von "+n+"?", "Who is one of "+n+"'s children?", correct, false,
				func(fx *famPerson) bool {
					return fx.p.ID == b.subject.ID || inIDs(g.Children(b.subject.ID), fx.p.ID) || inIDs(steps, fx.p.ID)
				})
		}},
	{Key: "fam_godparent_of", MinTier: 2, Difficulty: 2, Condition: "godparent",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool { return len(d.entries(d.fam.g.Godparents(fp.p.ID))) > 0 }),
		Build: func(b *builder) (*Generated, bool) {
			gps := b.d.fam.g.Godparents(b.subject.ID)
			correct := b.pickID(gps)
			if correct == nil {
				return nil, false
			}
			n := b.subject.Name
			var de, en string
			switch b.d.fp(correct.ID).p.Gender {
			case family.GenderFemale:
				de, en = "Wer ist die Patentante von "+n+"?", "Who is "+n+"'s godmother?"
			case family.GenderMale:
				de, en = "Wer ist der Patenonkel von "+n+"?", "Who is "+n+"'s godfather?"
			default:
				de, en = "Wer ist Pate oder Patin von "+n+"?", "Who is "+n+"'s godparent?"
			}
			return b.godparentAnswer(b.answerPerson("fam_godparent_of", de, en, correct, true, func(fx *famPerson) bool {
				return fx.p.ID == b.subject.ID || inIDs(gps, fx.p.ID)
			}))
		}},
	{Key: "fam_godchild_of", MinTier: 3, Difficulty: 3, Condition: "godparent",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool { return len(d.entries(d.fam.g.Godparents(fp.p.ID))) > 0 }),
		Build: func(b *builder) (*Generated, bool) {
			gps := b.d.fam.g.Godparents(b.subject.ID)
			correct := b.pickID(gps)
			if correct == nil {
				return nil, false
			}
			n := b.subject.Name
			return b.godparentAnswer(b.answerPerson("fam_godchild_of", "Wessen Patenkind ist "+n+"?", "Whose godchild is "+n+"?", correct, false,
				func(fx *famPerson) bool { return fx.p.ID == b.subject.ID || inIDs(gps, fx.p.ID) }))
		}},
	{Key: "fam_partner_of", MinTier: 1, Difficulty: 1, Condition: "currentPartner",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool {
			return len(d.partnersOf(fp.p.ID, func(p family.Partner) bool { return p.Current })) > 0
		}),
		Build: func(b *builder) (*Generated, bool) {
			cur := b.d.partnersOf(b.subject.ID, func(p family.Partner) bool { return p.Current })
			p := cur[b.rng.IntN(len(cur))]
			correct := b.d.byID[p.Other]
			if correct.ID == b.player {
				return nil, false
			}
			past := b.sfp().deceased() || b.d.fp(correct.ID).deceased()
			n := b.subject.Name
			var de, en string
			switch {
			case p.Married && past:
				de, en = "Mit wem war "+n+" verheiratet?", "Who was "+n+" married to?"
			case p.Married:
				de, en = "Mit wem ist "+n+" verheiratet?", "Who is "+n+" married to?"
			case past:
				de, en = "Wer war Partner:in von "+n+"?", "Who was "+n+"'s partner?"
			default:
				de, en = "Wer ist Partner:in von "+n+"?", "Who is "+n+"'s partner?"
			}
			all := partnerIDs(cur)
			return b.answerPerson("fam_partner_of", de, en, correct, true, func(fx *famPerson) bool {
				return fx.p.ID == b.subject.ID || inIDs(all, fx.p.ID)
			})
		}},
	{Key: "fam_ex_partner_of", MinTier: 3, Difficulty: 3, Condition: "formerSpouse",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool {
			return len(d.partnersOf(fp.p.ID, func(p family.Partner) bool { return !p.Current && p.Married })) > 0
		}),
		Build: func(b *builder) (*Generated, bool) {
			ex := b.d.partnersOf(b.subject.ID, func(p family.Partner) bool { return !p.Current && p.Married })
			correct := b.d.byID[ex[b.rng.IntN(len(ex))].Other]
			if correct.ID == b.player {
				return nil, false
			}
			n := b.subject.Name
			all := partnerIDs(ex)
			return b.answerPerson("fam_ex_partner_of", "Mit wem war "+n+" früher verheiratet?", "Who was "+n+" formerly married to?",
				correct, true, func(fx *famPerson) bool { return fx.p.ID == b.subject.ID || inIDs(all, fx.p.ID) })
		}},
	socialTemplate("fam_friend_of", 1, 1, family.RelFriend, false, func(n, _ string, _ bool) (string, string) {
		return "Wer ist mit " + n + " befreundet?", "Who is friends with " + n + "?"
	}),
	socialTemplate("fam_neighbor_of", 1, 1, family.RelNeighbor, false, func(n, gender string, several bool) (string, string) {
		en := "Who is " + n + "'s neighbor?"
		if several {
			en = "Who is one of " + n + "'s neighbors?"
		}
		switch gender {
		case family.GenderMale:
			return "Wer ist ein Nachbar von " + n + "?", en
		case family.GenderFemale:
			return "Wer ist eine Nachbarin von " + n + "?", en
		}
		return "Wer ist Nachbar:in von " + n + "?", en
	}),
	socialTemplate("fam_colleague_of", 2, 2, family.RelColleague, false, func(n, gender string, several bool) (string, string) {
		en := "Who is " + n + "'s colleague?"
		if several {
			en = "Who is one of " + n + "'s colleagues?"
		}
		switch gender {
		case family.GenderMale:
			return "Wer ist ein Kollege von " + n + "?", en
		case family.GenderFemale:
			return "Wer ist eine Kollegin von " + n + "?", en
		}
		return "Wer ist Kolleg:in von " + n + "?", en
	}),
	socialTemplate("fam_boss_of", 1, 1, family.RelBoss, true, func(n, gender string, several bool) (string, string) {
		en := "Who is " + n + "'s boss?"
		if several {
			en = "Who is one of " + n + "'s bosses?"
		}
		switch {
		case gender == family.GenderMale && several:
			return "Wer ist ein Chef von " + n + "?", en
		case gender == family.GenderFemale && several:
			return "Wer ist eine Chefin von " + n + "?", en
		case gender == family.GenderMale:
			return "Wer ist der Chef von " + n + "?", en
		case gender == family.GenderFemale:
			return "Wer ist die Chefin von " + n + "?", en
		}
		return "Wer ist Chef:in von " + n + "?", en
	}),
	socialTemplate("fam_employee_of", 2, 2, family.RelBoss, false, func(n, _ string, _ bool) (string, string) {
		return "Wer arbeitet für " + n + "?", "Who works for " + n + "?"
	}),
	countTemplate("fam_count_children", 1, 2, 1, "children>=1",
		func(d *Directory, id uuid.UUID) []uuid.UUID { return d.fam.g.Children(id) },
		(*family.Graph).ChildrenComplete,
		func(n string) (string, string) {
			return "Wie viele Kinder hat " + n + "?", "How many children does " + n + " have?"
		}),
	countTemplate("fam_count_grandchildren", 2, 2, 2, "grandchildren>=2",
		func(d *Directory, id uuid.UUID) []uuid.UUID { return d.fam.g.Grandchildren(id) },
		(*family.Graph).GrandchildrenComplete,
		func(n string) (string, string) {
			return "Wie viele Enkelkinder hat " + n + "?", "How many grandchildren does " + n + " have?"
		}),
	countTemplate("fam_count_siblings", 2, 2, 1, "siblings>=1,parentsKnown",
		func(d *Directory, id uuid.UUID) []uuid.UUID {
			if len(d.fam.g.Parents(id)) == 0 {
				return nil
			}
			return d.siblings(id)
		},
		(*family.Graph).SiblingsComplete,
		func(n string) (string, string) {
			return "Wie viele Geschwister hat " + n + " (inkl. Halbgeschwister)?", "How many siblings (incl. half-siblings) does " + n + " have?"
		}),
	countTemplate("fam_count_cousins", 3, 3, 2, "cousins>=2,bothParentsKnown",
		func(d *Directory, id uuid.UUID) []uuid.UUID {
			if len(d.fam.g.Parents(id)) < 2 {
				return nil
			}
			return d.cousins(id)
		},
		(*family.Graph).CousinsComplete,
		func(n string) (string, string) {
			return "Wie viele Cousins und Cousinen hat " + n + "?", "How many first cousins does " + n + " have?"
		}),
	// kinship questions ("um die Ecke": cousins, great-aunts …) from level 5 and more often (Weight 1.5)
	{Key: "fam_kinship_label", MinTier: 2, MinLevel: 5, Weight: 1.5, Difficulty: 3, Condition: "kinship(blood|in-law, not parent/child)",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool { return len(d.fam.g.DistAll(fp.p.ID)) > 2 }),
		Build: func(b *builder) (*Generated, bool) {
			g := b.d.fam.g
			bID := b.subject.ID
			var cands []uuid.UUID
			for id := range g.DistAll(bID) {
				if id == bID || id == b.player || !b.d.visible(id) {
					continue
				}
				if k, ok := g.Kinship(id, bID); ok && qualifiesForLabel(k) {
					cands = append(cands, id)
				}
			}
			if len(cands) == 0 {
				return nil, false
			}
			sortIDs(cands)
			aID := pickKinship(cands, func(id uuid.UUID) family.Kinship { k, _ := g.Kinship(id, bID); return k }, b.rng)
			k, _ := g.Kinship(aID, bID)
			of := g.Person(bID)
			gender := of.Gender
			correctDe, correctEn := g.Label(k, "de", of), g.Label(k, "en", of)
			if correctDe == "" {
				return nil, false
			}
			avoid := labelSet(g, k, of)
			// distractor labels: neighbouring blood patterns first, then labels of a's other relatives (same gender)
			type lab struct{ de, en string }
			var near, other []lab
			if k.IsBlood() {
				for _, ud := range [][2]int{{k.Up + 1, k.Down}, {k.Up - 1, k.Down}, {k.Up, k.Down + 1}, {k.Up, k.Down - 1},
					{k.Down, k.Up}, {k.Up + 1, k.Down + 1}, {k.Up - 1, k.Down - 1}} {
					if ud[0] >= 0 && ud[1] >= 0 && ud[0]+ud[1] >= 1 && ud[0]+ud[1] <= family.MaxSteps {
						near = append(near, lab{family.BloodLabel(ud[0], ud[1], false, "de", gender), family.BloodLabel(ud[0], ud[1], false, "en", gender)})
					}
				}
			} else {
				for _, ud := range [][2]int{{2, 1}, {1, 2}, {2, 2}, {1, 1}} {
					near = append(near, lab{family.BloodLabel(ud[0], ud[1], false, "de", gender), family.BloodLabel(ud[0], ud[1], false, "en", gender)})
				}
			}
			for id, kx := range g.KinshipAll(aID) {
				px := g.Person(id)
				if px == nil || px.IsPet() || px.Gender != gender || kx.Direct != "" {
					continue
				}
				other = append(other, lab{g.Label(kx, "de", px), g.Label(kx, "en", px)})
			}
			b.rng.Shuffle(len(near), func(i, j int) { near[i], near[j] = near[j], near[i] })
			b.rng.Shuffle(len(other), func(i, j int) { other[i], other[j] = other[j], other[i] })
			opts := []store.PayloadOption{{De: correctDe, En: correctEn}}
			usedDe, usedEn := map[string]bool{}, map[string]bool{strings.ToLower(correctEn): true}
			for _, a := range avoid {
				usedDe[strings.ToLower(a)] = true
			}
			for _, l := range append(near, other...) {
				if len(opts) == 4 {
					break
				}
				if l.de == "" || l.en == "" || usedDe[strings.ToLower(l.de)] || usedEn[strings.ToLower(l.en)] {
					continue
				}
				usedDe[strings.ToLower(l.de)], usedEn[strings.ToLower(l.en)] = true, true
				opts = append(opts, store.PayloadOption{De: l.de, En: l.en})
			}
			if len(opts) < 4 {
				return nil, false
			}
			an, bn := b.d.byID[aID].Name, b.subject.Name
			gen := b.finish("fam_kinship_label", "Wie ist "+bn+" mit "+an+" verwandt? "+bn+" ist … von "+an+".",
				"How is "+bn+" related to "+an+"? "+bn+" is "+an+"'s …", "", opts)
			gen.Reveal = famReveal(b.d, bID)
			gen.Reveal.Relation, gen.Reveal.RelationEn = b.d.relation(aID, bID)
			gen.Reveal.Path, gen.Reveal.PathEn = b.d.kinPath(aID, bID)
			return gen, true
		}},
	{Key: "fam_kinship_person", MinTier: 2, MinLevel: 5, Weight: 1.5, Difficulty: 3, Condition: "uniqueKinshipLabel",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool { return len(d.fam.g.DistAll(fp.p.ID)) > 4 }),
		Build: func(b *builder) (*Generated, bool) {
			g := b.d.fam.g
			aID := b.subject.ID
			all := g.KinshipAll(aID)
			count := map[string]int{}
			sets := map[uuid.UUID][]string{}
			for id, k := range all {
				px := g.Person(id)
				if px == nil || px.IsPet() {
					continue
				}
				sets[id] = labelSet(g, k, px)
				seen := map[string]bool{}
				for _, l := range sets[id] {
					if l != "" && !seen[strings.ToLower(l)] {
						seen[strings.ToLower(l)] = true
						count[strings.ToLower(l)]++
					}
				}
			}
			var cands []uuid.UUID
			for id, k := range all {
				px := g.Person(id)
				if px == nil || px.IsPet() || id == b.player || !b.d.visible(id) || !qualifiesForLabel(k) {
					continue
				}
				if l := g.Label(k, "de", px); l != "" && count[strings.ToLower(l)] == 1 {
					cands = append(cands, id)
				}
			}
			if len(cands) == 0 {
				return nil, false
			}
			sortIDs(cands)
			xID := pickKinship(cands, func(id uuid.UUID) family.Kinship { return all[id] }, b.rng)
			px := g.Person(xID)
			labDe, labEn := g.Label(all[xID], "de", px), g.Label(all[xID], "en", px)
			n := b.subject.Name
			// distractors never hold the same relationship in another gender: "der Enkel" must not offer the
			// granddaughter (in German "Enkel" also means any grandchild) – compare the gender-neutral labels
			neutral := labelSet(g, all[xID], nil)
			return b.answerPerson("fam_kinship_person", "Wer ist "+articleDE(px.Gender)+labDe+" von "+n+"?",
				"Who is "+n+"'s "+labEn+"?", b.d.byID[xID], false, func(fx *famPerson) bool {
					if fx.p.ID == aID || containsStr(sets[fx.p.ID], labDe) {
						return true
					}
					if k, ok := all[fx.p.ID]; ok {
						for _, l := range labelSet(g, k, nil) {
							if l != "" && containsStr(neutral, l) {
								return true
							}
						}
					}
					return false
				})
		}},
	{Key: "fam_maiden_name", MinTier: 2, Difficulty: 2, Condition: "maidenName",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool { return fp.p.MaidenName != "" && len(d.fam.birthNames) >= 4 }),
		Build: func(b *builder) (*Generated, bool) {
			fp := b.sfp()
			opts := b.textOptions(fp.p.MaidenName, b.d.fam.birthNames, fp.p.Surname)
			if opts == nil {
				return nil, false
			}
			n := b.subject.Name
			return b.finish("fam_maiden_name", "Wie lautet der Geburtsname von "+n+"?", "What was "+n+"'s surname at birth?", "", opts), true
		}},
	{Key: "fam_middle_name", MinTier: 2, Difficulty: 2, Condition: "middleName,sameGenderNames>=3",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool {
			return fp.p.PublicMiddleName() != "" && len(d.fam.firstNames) >= 4
		}),
		Build: func(b *builder) (*Generated, bool) {
			fp := b.sfp()
			opts := b.middleNameOptions(fp)
			if opts == nil {
				return nil, false
			}
			// the subject's name without the middle name (a shown middle name would give the answer away)
			n := family.DisplayName(fp.p.Kind, fp.p.ShownGivenName(), "", fp.p.Surname)
			g := b.finish("fam_middle_name", "Wie lautet der zweite Vorname von "+n+"?", "What is "+n+"'s middle name?", "", opts)
			g.Reveal = famReveal(b.d, b.subject.ID)
			g.Reveal.MiddleName = fp.p.PublicMiddleName() // the answer is not on the regular card
			return g, true
		}},
	{Key: "fam_maiden_who", MinTier: 3, Difficulty: 3, Condition: "maidenName",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool { return fp.p.MaidenName != "" }),
		Build: func(b *builder) (*Generated, bool) {
			m := b.sfp().p.MaidenName
			people := b.famPick(b.subject, 3, true, func(fx *famPerson) bool { return strings.EqualFold(fx.birthName(), m) })
			if people == nil {
				return nil, false
			}
			return b.finish("fam_maiden_who", "Wer wurde als „"+m+"“ geboren?", "Who was born with the surname "+m+"?", "",
				b.personOptions(people, true)), true
		}},
	// nicknames: only while the display name does not show the nickname (it would give the answer away);
	// with a shown nickname the real given name is asked instead (fam_real_name)
	{Key: "fam_nickname_of", MinTier: 2, Difficulty: 2, Condition: "nickname,!showNickname,nicknames>=4",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool {
			return fp.p.Nickname != "" && !fp.p.NicknameShown() && len(d.fam.nicknames) >= 4
		}),
		Build: func(b *builder) (*Generated, bool) {
			fp := b.sfp()
			nick := strings.TrimSpace(fp.p.Nickname)
			opts := b.nameOptions(fp, nick, b.d.fam.nicknames, fp.p.GivenName)
			if opts == nil {
				return nil, false
			}
			n := b.subject.Name
			g := b.finish("fam_nickname_of", "Wie wird "+n+" genannt?", "What is "+n+"'s nickname?", "", opts)
			g.Reveal = famReveal(b.d, b.subject.ID)
			g.Reveal.Nickname = nick // the answer is not on the regular card
			return g, true
		}},
	{Key: "fam_nickname_who", MinTier: 3, Difficulty: 3, Condition: "nickname,!showNickname",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool { return fp.p.Nickname != "" && !fp.p.NicknameShown() }),
		Build: func(b *builder) (*Generated, bool) {
			nick := strings.TrimSpace(b.sfp().p.Nickname)
			// never someone else called (or named) the same
			people := b.famPick(b.subject, 3, true, func(fx *famPerson) bool {
				return strings.EqualFold(strings.TrimSpace(fx.p.Nickname), nick) ||
					strings.EqualFold(strings.TrimSpace(fx.p.GivenName), nick) ||
					slices.ContainsFunc(strings.Fields(fx.p.GivenName), func(w string) bool { return strings.EqualFold(w, nick) })
			})
			if people == nil {
				return nil, false
			}
			g := b.finish("fam_nickname_who", "Wer wird „"+nick+"“ genannt?", "Who is called “"+nick+"”?", "",
				b.personOptions(people, true))
			g.Reveal = famReveal(b.d, b.subject.ID)
			g.Reveal.Nickname = nick
			return g, true
		}},
	{Key: "fam_real_name", MinTier: 2, Difficulty: 2, Condition: "showNickname,sameGenderNames>=3",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool {
			return fp.p.NicknameShown() && strings.TrimSpace(fp.p.GivenName) != "" &&
				!strings.EqualFold(strings.TrimSpace(fp.p.GivenName), strings.TrimSpace(fp.p.Nickname)) && len(d.fam.firstNames) >= 4
		}),
		Build: func(b *builder) (*Generated, bool) {
			fp := b.sfp()
			given := strings.TrimSpace(fp.p.GivenName)
			opts := b.nameOptions(fp, given, b.d.realGivenNames(), fp.p.Nickname)
			if opts == nil {
				return nil, false
			}
			n := b.subject.Name
			g := b.finish("fam_real_name", "Wie lautet der richtige Name von "+n+"?", "What is "+n+"'s real name?", "", opts)
			g.Reveal = famReveal(b.d, b.subject.ID)
			g.Reveal.Nickname, g.Reveal.GivenName = strings.TrimSpace(fp.p.Nickname), given
			return g, true
		}},
	weddingTemplate("fam_wedding_year_civil", 2, 2, false, "In welchem Jahr haben {a} und {b} standesamtlich geheiratet?",
		"In which year did {a} and {b} have their civil wedding?"),
	weddingTemplate("fam_wedding_year_church", 3, 3, true, "In welchem Jahr haben {a} und {b} kirchlich geheiratet?",
		"In which year did {a} and {b} have their church wedding?"),
	weddingYearsBothTemplate("fam_wedding_years_both", 3, WeddingTrapLevel),
	marriedYearsTemplate("fam_married_years", 2, false),
	marriedYearsTemplate("fam_married_years_church", 3, true),
	// up to BirthYearAgeHintMaxLevel each year option also shows the age it means today: "1984 (41)"
	// partial dates: full or year-only (the age hint of a year-only date counts from January 1)
	{Key: "fam_birth_year", MinTier: 1, Difficulty: 2, Condition: "birthDate(public, with year)",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool { return fp.birth != nil }),
		Build: func(b *builder) (*Generated, bool) {
			birth := *b.sfp().birth
			vals := nearValues(birth.Year(), 1800, time.Now().Year(), b.rng)
			if vals == nil {
				return nil, false
			}
			opts := intOptions(vals)
			if b.level <= BirthYearAgeHintMaxLevel { // beginner help: "1984 (41)" – the age today for each year
				for i, y := range vals {
					s := strconv.Itoa(y) + " (" + strconv.Itoa(family.YearsBetween(time.Date(y, birth.Month(), birth.Day(), 0, 0, 0, 0, time.UTC), time.Now())) + ")"
					opts[i] = store.PayloadOption{De: s, En: s}
				}
			}
			n := b.subject.Name
			return b.finish("fam_birth_year", "In welchem Jahr wurde "+n+" geboren?", "In which year was "+n+" born?",
				photo(b.subject), opts), true
		}},
	// partial dates: a full date asks for the age today; a year-only date asks for the age reached this year (the
	// exact age today is ambiguous by one year and the options are adjacent numbers); day/month: not eligible
	{Key: "fam_age", MinTier: 1, Difficulty: 2, Condition: "birthDate(public, with year); deceased: conditional",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool {
			age, ok := famAgeAnswer(fp, time.Now())
			return ok && age >= 1 && age <= 110
		}),
		Build: func(b *builder) (*Generated, bool) {
			fp := b.sfp()
			age, ok := famAgeAnswer(fp, time.Now()) // deceased: the age they would be today
			if !ok {
				return nil, false
			}
			vals := nearValues(age, 0, 0, b.rng)
			if vals == nil {
				return nil, false
			}
			n := b.subject.Name
			de, en := "Wie alt ist "+n+"?", "How old is "+n+"?"
			switch {
			case fp.birthYearOnly() && fp.deceased():
				de, en = "Wie alt wäre "+n+" in diesem Jahr geworden?", "How old would "+n+" have turned this year?"
			case fp.birthYearOnly():
				de, en = "Wie alt wird "+n+" in diesem Jahr?", "How old does "+n+" turn this year?"
			case fp.deceased():
				de, en = "Wie alt wäre "+n+" heute?", "How old would "+n+" be today?"
			}
			g := b.finish("fam_age", de, en, photo(b.subject), intOptions(vals))
			g.Reveal = famReveal(b.d, b.subject.ID)
			if !fp.birthYearOnly() {
				g.Reveal.Age = &age // the answer belongs on the card, also the would-be age: "geboren 1984 (41)"
			}
			return g, true
		}},
	// "who was born first": options of about the same age (famPick narrows by birth years); more often from level 5
	// partial dates: full or year-only; every option must be certainly younger (a year-only date in the same year as
	// the other date is undecidable and excluded)
	{Key: "fam_older", MinTier: 2, Weight: 1.5, Difficulty: 2, Condition: "birthDate(public, with year),3 certainly younger of the same generation",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool { return fp.birth != nil }),
		Build: func(b *builder) (*Generated, bool) {
			sfp := b.sfp()
			people := b.famPick(b.subject, 3, false, func(fx *famPerson) bool { return !sfp.bornBefore(fx) })
			if people == nil {
				return nil, false
			}
			return b.finish("fam_older", "Wer von ihnen wurde zuerst geboren?", "Which of them was born first?", "",
				b.personOptions(people, true)), true
		}},
	// "Wie groß ist der Altersunterschied zwischen X und Y?" (years and months): the partner is a sibling or first cousin (other
	// same-generation relatives only if there are none); both with public birth dates, never pets or the player
	// partial dates: full dates only (the answer is in years and months)
	{Key: "fam_age_gap", MinTier: 2, Difficulty: 2, Condition: "full birthDate(public),sibling/cousin/same-generation relative with full birthDate",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool {
			return fp.birthFull() != nil && len(ageGapPeers(d, fp, uuid.Nil, nil)) > 0
		}),
		Build: func(b *builder) (*Generated, bool) {
			fp := b.sfp()
			peers := ageGapPeers(b.d, fp, b.player, b.rng)
			if len(peers) == 0 {
				return nil, false
			}
			other := b.d.fp(peers[b.rng.IntN(len(peers))])
			older, younger := *fp.birthFull(), *other.birthFull()
			if younger.Before(older) {
				older, younger = younger, older
			}
			// years and months ("1 Jahr und 4 Monate"): full years alone read as wrong when the birth years differ by one more
			gap := family.MonthsBetween(older, younger)
			a, o := b.subject.Name, other.entry.Name
			de, en := "Wie groß ist der Altersunterschied zwischen "+a+" und "+o+"?", "How big is the age gap between "+a+" and "+o+"?"
			if fp.deceased() || other.deceased() {
				de, en = "Wie groß war der Altersunterschied zwischen "+a+" und "+o+"?", "How big was the age gap between "+a+" and "+o+"?"
			}
			g := b.finish("fam_age_gap", de, en, "", ageGapOptions(gap, b.rng))
			g.Reveal = famReveal(b.d, b.subject.ID)
			// proof: both persons with their birth dates (the client adds the gap = the correct answer below)
			g.Reveal.People = famProof(b.d, b.subject.ID, []uuid.UUID{b.subject.ID, other.p.ID})
			for i := range g.Reveal.People {
				if px := b.d.fp(g.Reveal.People[i].ID); px != nil && px.birthFull() != nil {
					g.Reveal.People[i].BirthDate = px.birthFull().Format("2006-01-02")
					g.Reveal.People[i].BirthPrecision = string(family.PrecisionFull)
				}
			}
			slices.SortStableFunc(g.Reveal.People, func(x, y store.RevealPerson) int { return strings.Compare(x.BirthDate, y.BirthDate) }) // older first
			return g, true
		}},
	// partial dates: full or day/month (year-only: no birthday)
	{Key: "fam_birthday_month", MinTier: 1, Difficulty: 1, Condition: "birthDate(public, with day+month),alive",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool { _, ok := fp.birthday(); return ok && !fp.deceased() }),
		Build: func(b *builder) (*Generated, bool) {
			bd, ok := b.sfp().birthday()
			if !ok {
				return nil, false
			}
			m := int(bd.Month()) - 1
			opts := []store.PayloadOption{{De: monthsDE[m], En: monthsEN[m]}}
			for _, i := range b.rng.Perm(12) {
				if i != m && len(opts) < 4 {
					opts = append(opts, store.PayloadOption{De: monthsDE[i], En: monthsEN[i]})
				}
			}
			n := b.subject.Name
			return b.finish("fam_birthday_month", "In welchem Monat hat "+n+" Geburtstag?", "In which month is "+n+"'s birthday?",
				photo(b.subject), opts), true
		}},
	// "Wer hat am 13. September Geburtstag?": options are living persons with a public birth date on another day,
	// preferably close to it (same month or nearby), then famPick's age/generation narrowing
	// partial dates: full or day/month for the subject and every option (a year-only or unknown birthday could be
	// the asked day)
	{Key: "fam_birthday_who", MinTier: 2, Difficulty: 2, Condition: "birthDate(public, with day+month),alive,3 others with another birthday",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool { _, ok := fp.birthday(); return ok && !fp.deceased() }),
		Build: func(b *builder) (*Generated, bool) {
			birth, ok := b.sfp().birthday()
			if !ok {
				return nil, false
			}
			var people []*store.DirEntry
			for _, maxDays := range []int{31, 61, 366} {
				people = b.famPick(b.subject, 3, false, func(fx *famPerson) bool {
					fb, ok := fx.birthday()
					if !ok || fx.deceased() { // unknown/private/year-only birthday could be the asked day
						return true
					}
					dist := birthdayDistance(birth, fb)
					return dist == 0 || dist > maxDays
				})
				if people != nil {
					break
				}
			}
			if people == nil {
				return nil, false
			}
			de, en := birthdayDE(birth), birthdayEN(birth)
			g := b.finish("fam_birthday_who", "Wer hat am "+de+" Geburtstag?", "Whose birthday is on "+en+"?", "",
				b.personOptions(people, true))
			g.Reveal = famReveal(b.d, b.subject.ID)
			return g, true
		}},
	{Key: "fam_residence", MinTier: 1, Difficulty: 1, Condition: "residence(public),adult,residences>=4",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool { return fp.residence != "" && len(d.fam.residences) >= 4 }),
		Build: func(b *builder) (*Generated, bool) {
			fp := b.sfp()
			opts := b.textOptions(fp.residence, b.d.fam.residences)
			if opts == nil {
				return nil, false
			}
			n := b.subject.Name
			de, en := "Wo wohnt "+n+"?", "Where does "+n+" live?"
			if fp.deceased() {
				de, en = "Wo hat "+n+" zuletzt gewohnt?", "Where did "+n+" last live?"
			}
			return b.finish("fam_residence", de, en, "", opts), true
		}},
	// householdTemplate() ("Zu welcher Familie gehört …?") is switched off: the answers were a wall of surnames
	{Key: "fam_profession", MinTier: 2, Difficulty: 2, Condition: "profession(public),alive,professions>=4",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool {
			return fp.profession != "" && !fp.deceased() && len(d.fam.professions) >= 4
		}),
		Build: func(b *builder) (*Generated, bool) {
			opts := b.textOptions(b.sfp().profession, b.d.fam.professions)
			if opts == nil {
				return nil, false
			}
			n := b.subject.Name
			return b.finish("fam_profession", "Was ist "+n+" von Beruf?", "What is "+n+"'s profession?", photo(b.subject), opts), true
		}},
	{Key: "fam_pet_name", MinTier: 1, Difficulty: 1, Condition: "ownsPet",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool { return len(d.entries(d.fam.g.Pets(fp.p.ID))) > 0 }),
		Build: func(b *builder) (*Generated, bool) {
			own := b.d.entries(b.d.fam.g.Pets(b.subject.ID))
			pet := own[b.rng.IntN(len(own))]
			pp := b.d.fp(pet.ID).p
			var avoid []string
			for _, o := range own {
				if o.ID != pet.ID {
					avoid = append(avoid, o.Name)
				}
			}
			values := append(append([]string(nil), b.d.fam.petNames...), inventedPetNames...)
			opts := b.textOptions(pet.Name, values, avoid...)
			if opts == nil {
				return nil, false
			}
			spDe, spEn := pp.Species, family.SpeciesEN(pp.Species)
			if spDe == "" {
				spDe, spEn = "Haustier", "pet"
			}
			n := b.subject.Name
			de, en := "Wie heißt "+genitiveDE(n)+" "+spDe+"?", "What is the name of "+n+"'s "+spEn+"?"
			if pp.Deceased {
				de, en = "Wie hieß "+genitiveDE(n)+" "+spDe+"?", "What was the name of "+n+"'s "+spEn+"?"
			}
			g := b.finish("fam_pet_name", de, en, "", opts)
			g.Reveal = famReveal(b.d, pet.ID)
			g.Reveal.Relation, g.Reveal.RelationEn = b.d.relation(b.subject.ID, pet.ID)
			return g, true
		}},
	{Key: "fam_pet_owner", MinTier: 2, Difficulty: 2, Condition: "pet", Pool: petPool,
		Eligible: petOK(func(d *Directory, fp *famPerson) bool { return len(d.entries(d.fam.g.Owners(fp.p.ID))) > 0 }),
		Build: func(b *builder) (*Generated, bool) {
			owners := b.d.fam.g.Owners(b.subject.ID)
			correct := b.pickID(owners)
			if correct == nil {
				return nil, false
			}
			pp := b.sfp().p
			sp := ""
			spEn := ""
			if pp.Species != "" {
				sp, spEn = " ("+pp.Species+")", " ("+family.SpeciesEN(pp.Species)+")"
			}
			n := b.subject.Name
			de, en := "Wem gehört "+n+sp+"?", "Whose pet is "+n+spEn+"?"
			if pp.Deceased {
				de, en = "Wem gehörte "+n+sp+"?", "Whose pet was "+n+spEn+"?"
			}
			people := b.famPick(correct, 3, false, func(fx *famPerson) bool { return inIDs(owners, fx.p.ID) })
			if people == nil {
				return nil, false
			}
			g := b.finish("fam_pet_owner", de, en, photo(b.subject), b.personOptions(people, true))
			g.Reveal = famReveal(b.d, correct.ID)
			g.Reveal.Relation, g.Reveal.RelationEn = b.d.relation(b.subject.ID, correct.ID)
			g.Reveal.Path, g.Reveal.PathEn = b.d.kinPath(b.subject.ID, correct.ID)
			return g, true
		}},
	{Key: "fam_pet_species", MinTier: 1, Difficulty: 1, Condition: "pet,species", Pool: petPool,
		Eligible: petOK(func(d *Directory, fp *famPerson) bool { return fp.p.Species != "" }),
		Build: func(b *builder) (*Generated, bool) {
			sp := b.sfp().p.Species
			values := append([]string(nil), commonSpecies...)
			for _, p := range b.d.fam.pets {
				if s := b.d.fp(p.ID).p.Species; s != "" {
					values = append(values, s)
				}
			}
			used := map[string]bool{strings.ToLower(sp): true}
			opts := []store.PayloadOption{{De: sp, En: family.SpeciesEN(sp)}}
			for _, i := range b.rng.Perm(len(values)) {
				v := values[i]
				if len(opts) < 4 && !used[strings.ToLower(v)] {
					used[strings.ToLower(v)] = true
					opts = append(opts, store.PayloadOption{De: v, En: family.SpeciesEN(v)})
				}
			}
			n := b.subject.Name
			return b.finish("fam_pet_species", "Was für ein Tier ist "+n+"?", "What kind of animal is "+n+"?", photo(b.subject), opts), true
		}},
	// partial dates: full dates only (the options are adjacent ages)
	{Key: "fam_pet_age", MinTier: 2, Difficulty: 2, Condition: "pet,full birthDate(public),alive", Pool: petPool,
		Eligible: petOK(func(d *Directory, fp *famPerson) bool {
			return fp.birthFull() != nil && !fp.deceased() && family.YearsBetween(*fp.birthFull(), time.Now()) >= 1
		}),
		Build: func(b *builder) (*Generated, bool) {
			if b.sfp().birthFull() == nil {
				return nil, false
			}
			vals := nearValues(family.YearsBetween(*b.sfp().birthFull(), time.Now()), 0, 0, b.rng)
			if vals == nil {
				return nil, false
			}
			n := b.subject.Name
			return b.finish("fam_pet_age", "Wie alt ist "+n+"?", "How old is "+n+"?", photo(b.subject), intOptions(vals)), true
		}},
	{Key: "fam_pet_photo_owner", MinTier: 2, Difficulty: 2, PhotoOnly: true, Condition: "ownsPet(photo),petPhotos>=4",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool {
			return len(petsWithPhoto(d)) >= 4 && len(ownPetsWithPhoto(d, fp.p.ID)) > 0
		}),
		Build: func(b *builder) (*Generated, bool) {
			own := ownPetsWithPhoto(b.d, b.subject.ID)
			pet := own[b.rng.IntN(len(own))]
			var pool []*store.DirEntry
			for _, p := range petsWithPhoto(b.d) {
				if !inIDs(b.d.fam.g.Owners(p.ID), b.subject.ID) {
					pool = append(pool, p)
				}
			}
			if len(pool) < 3 {
				return nil, false
			}
			pets := b.pickPeople(pet, nil, 3, pool...)
			if pets == nil {
				return nil, false
			}
			opts := make([]store.PayloadOption, len(pets))
			for i, p := range pets {
				id := p.ID
				opts[i] = store.PayloadOption{Image: photo(p), Ref: &id}
			}
			n := b.subject.Name
			de, en := "Welches ist das Tier von "+n+"?", "Which one is "+n+"'s pet?"
			if sp, ok := sharedSpecies(b.d, pets); ok { // species only if all four photos show it
				if w := whichDE(sp); w != "" {
					de, en = w+" "+sp+" gehört "+n+"?", "Which "+family.SpeciesEN(sp)+" belongs to "+n+"?"
				}
			}
			g := b.finish("fam_pet_photo_owner", de, en, "", opts)
			g.Reveal = famReveal(b.d, pet.ID)
			g.Reveal.Relation, g.Reveal.RelationEn = b.d.relation(b.subject.ID, pet.ID)
			return g, true
		}},
	{Key: "fam_pet_photo_name", MinTier: 2, Difficulty: 2, PhotoOnly: true, Condition: "pet(photo),petPhotos>=4",
		Pool: func(d *Directory) []*store.DirEntry {
			if ps := petsWithPhoto(d); len(ps) >= 4 {
				return ps
			}
			return nil
		},
		Eligible: petOK(func(d *Directory, fp *famPerson) bool { return fp.entry.PhotoKey != nil && len(petsWithPhoto(d)) >= 4 }),
		Build: func(b *builder) (*Generated, bool) {
			pets := b.pickPeople(b.subject, nil, 3, petsWithPhoto(b.d)...)
			if pets == nil {
				return nil, false
			}
			opts := make([]store.PayloadOption, len(pets))
			for i, p := range pets {
				id := p.ID
				opts[i] = store.PayloadOption{Image: photo(p), Ref: &id}
			}
			n := b.subject.Name
			return b.finish("fam_pet_photo_name", "Wer ist "+n+"?", "Who is "+n+"?", "", opts), true
		}},
	// Weight 0.3: easy and repetitive – rarer, like "same generation"
	{Key: "fam_generation", MinTier: 2, Difficulty: 2, Weight: 0.3, Condition: "generation,>=3 generations",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool {
			c, _, _, ok := d.genInfo(fp.p.ID)
			return ok && d.fam.compMaxGen[c] >= 2
		}),
		Build: func(b *builder) (*Generated, bool) {
			c, _, fy, _ := b.d.genInfo(b.subject.ID)
			maxV := max(b.d.fam.compMaxGen[c]+1, 3)
			vals := []int{fy}
			for dist := 1; len(vals) < 4 && dist <= maxV; dist++ {
				for _, v := range []int{fy - dist, fy + dist} {
					if v >= 0 && v <= maxV && len(vals) < 4 {
						vals = append(vals, v)
					}
				}
			}
			if len(vals) < 4 {
				return nil, false
			}
			opts := make([]store.PayloadOption, len(vals))
			for i, v := range vals {
				de, en := generationName(v)
				opts[i] = store.PayloadOption{De: de, En: en}
			}
			n := b.subject.Name
			g := b.finish("fam_generation", "Zu welcher Generation der Familie gehört "+n+" (von den Jüngsten aus gezählt)?",
				"Which generation of the family does "+n+" belong to (counted from the youngest)?", photo(b.subject), opts)
			g.Reveal = famReveal(b.d, b.subject.ID)
			g.Reveal.Generation, g.Reveal.GenerationEn = generationName(fy)
			return g, true
		}},
	// Weight 0.22: easy and repetitive ("same row as …") – about 4–5× rarer than other family templates
	{Key: "fam_same_generation", MinTier: 3, Difficulty: 3, Weight: 0.22, Condition: "generation,>=1 same,>=3 other",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool { _, _, _, ok := d.genInfo(fp.p.ID); return ok }),
		Build: func(b *builder) (*Generated, bool) {
			c, gen, _, _ := b.d.genInfo(b.subject.ID)
			var same, adjacent, other []*store.DirEntry
			for _, x := range b.d.Users {
				if x.ID == b.subject.ID || x.ID == b.player {
					continue
				}
				cx, gx, _, ok := b.d.genInfo(x.ID)
				switch {
				case !ok || cx != c:
				case gx == gen:
					same = append(same, x)
				case gx == gen-1 || gx == gen+1:
					adjacent = append(adjacent, x)
					other = append(other, x)
				default:
					other = append(other, x)
				}
			}
			if len(same) == 0 || len(other) < 3 {
				return nil, false
			}
			correct := same[b.rng.IntN(len(same))]
			pool := other
			if len(adjacent) >= 3 {
				pool = adjacent
			}
			people := b.pickPeople(correct, nil, 3, pool...)
			if people == nil {
				return nil, false
			}
			n := b.subject.Name
			g := b.finish("fam_same_generation", "Wer gehört zur selben Generation wie "+n+"?",
				"Who belongs to the same generation as "+n+"?", "", b.personOptions(people, true))
			g.Reveal = famReveal(b.d, correct.ID)
			g.Reveal.Relation, g.Reveal.RelationEn = b.d.relation(b.subject.ID, correct.ID)
			g.Reveal.Path, g.Reveal.PathEn = b.d.kinPath(b.subject.ID, correct.ID)
			if _, _, fy, ok := b.d.genInfo(correct.ID); ok {
				g.Reveal.Generation, g.Reveal.GenerationEn = generationName(fy)
			}
			return g, true
		}},
	// partial dates: death date full or year-only (year-only counts from January 1); day/month: not eligible
	{Key: "fam_deceased_year", MinTier: 3, Difficulty: 3, Condition: "deathDate(with year)>=5y ago",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool {
			at := fp.p.DeathAt()
			return at != nil && family.YearsBetween(*at, time.Now()) >= 5
		}),
		Build: func(b *builder) (*Generated, bool) {
			fp := b.sfp()
			if fp.p.Death == nil || !fp.p.Death.HasYear() {
				return nil, false
			}
			lo := 1800
			if fp.p.Birth != nil && fp.p.Birth.HasYear() {
				lo = fp.p.Birth.Year
			}
			vals := nearValues(fp.p.Death.Year, lo, time.Now().Year(), b.rng)
			if vals == nil {
				return nil, false
			}
			n := b.subject.Name
			return b.finish("fam_deceased_year", "In welchem Jahr ist "+n+" gestorben?", "In which year did "+n+" die?",
				photo(b.subject), intOptions(vals)), true
		}},
}

// FamilyTemplates: auto-generated question types of family tenants (replace Templates there).
var FamilyTemplates = familyTemplates

// petsWithPhoto: visible pets with a (non-private) photo.
func petsWithPhoto(d *Directory) []*store.DirEntry {
	var out []*store.DirEntry
	for _, p := range petPool(d) {
		if p.PhotoKey != nil {
			out = append(out, p)
		}
	}
	return out
}

func ownPetsWithPhoto(d *Directory, owner uuid.UUID) []*store.DirEntry {
	var out []*store.DirEntry
	for _, p := range d.entries(d.fam.g.Pets(owner)) {
		if p.PhotoKey != nil {
			out = append(out, p)
		}
	}
	return out
}

// sharedSpecies: the species all given pets share (ok=false if mixed or unknown).
func sharedSpecies(d *Directory, pets []*store.DirEntry) (string, bool) {
	sp := ""
	for i, p := range pets {
		s := strings.TrimSpace(d.fp(p.ID).p.Species)
		if s == "" || (i > 0 && !strings.EqualFold(s, sp)) {
			return "", false
		}
		sp = s
	}
	return sp, sp != ""
}

// whichDE: interrogative matching the grammatical gender of a species ("" = unknown → neutral wording).
func whichDE(species string) string {
	switch strings.ToLower(species) {
	case "hund", "kater", "hamster", "hase", "vogel", "wellensittich", "papagei", "fisch", "esel":
		return "Welcher"
	case "katze", "schildkröte", "maus", "ratte", "schlange":
		return "Welche"
	case "pferd", "pony", "kaninchen", "meerschweinchen", "huhn":
		return "Welches"
	}
	return ""
}

var commonSpecies = []string{"Hund", "Katze", "Kaninchen", "Meerschweinchen", "Pferd", "Hamster", "Wellensittich", "Schildkröte"}

// marriedSince: current marriages with a known wedding date where both partners are alive.
// marriedYearsTemplate: "Seit wie vielen Jahren sind A und B verheiratet?" (civil wedding, otherwise church). When
// the civil and the church wedding fall in different calendar years these are two questions: the civil one gets
// "(standesamtlich)", the church one (church=true, only then eligible) "(kirchlich)".
func marriedYearsTemplate(key string, minTier int, church bool) Template {
	edges := func(d *Directory, id uuid.UUID) []family.Partner {
		es := marriedSince(d, id)
		if !church {
			return es
		}
		var out []family.Partner
		for _, p := range es {
			if separateWeddings(p) && family.YearsBetween(*p.Church, time.Now()) >= 1 {
				out = append(out, p)
			}
		}
		return out
	}
	return Template{Key: key, MinTier: minTier, Difficulty: 2, Condition: "currentMarriage,weddingDate,bothAlive",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool { return !fp.deceased() && len(edges(d, fp.p.ID)) > 0 }),
		Build: func(b *builder) (*Generated, bool) {
			es := edges(b.d, b.subject.ID)
			p := es[b.rng.IntN(len(es))]
			if p.Other == b.player {
				return nil, false
			}
			date, sufDe, sufEn := weddingDate(p), "", ""
			switch {
			case church:
				date, sufDe, sufEn = p.Church, " (kirchlich)", " (church wedding)"
			case separateWeddings(p):
				sufDe, sufEn = " (standesamtlich)", " (civil wedding)"
			}
			years := family.YearsBetween(*date, time.Now())
			vals := nearValues(years, 1, 0, b.rng)
			if vals == nil {
				return nil, false
			}
			if b.level >= WeddingTrapLevel && separateWeddings(p) { // years since the other wedding as a trap
				other := p.Civil
				if !church {
					other = p.Church
				}
				vals = withTrap(vals, family.YearsBetween(*other, time.Now()))
			}
			a, o := b.subject.Name, b.d.byID[p.Other].Name
			g := b.finish(key, "Seit wie vielen Jahren sind "+a+" und "+o+" verheiratet"+sufDe+"?",
				"How many years have "+a+" and "+o+" been married"+sufEn+"?", "", intOptions(vals))
			g.Reveal = famReveal(b.d, b.subject.ID)
			g.Reveal.Partner = "⚭ " + o + ", " + strconv.Itoa(date.Year())
			g.Reveal.MarriedYears = years
			return g, true
		}}
}

// separateWeddings: civil and church wedding are both known and fall in different calendar years.
func separateWeddings(p family.Partner) bool {
	return p.Civil != nil && p.Church != nil && p.Civil.Year() != p.Church.Year()
}

func marriedSince(d *Directory, id uuid.UUID) []family.Partner {
	return d.partnersOf(id, func(p family.Partner) bool {
		o := d.fp(p.Other)
		return p.Current && p.Married && weddingDate(p) != nil && o != nil && !o.deceased() &&
			family.YearsBetween(*weddingDate(p), time.Now()) >= 1
	})
}

// ageGapPeers: partners for an age-gap question about fp – visible siblings and first cousins with a public birth
// date; only without any of those other same-generation relatives. With rng: siblings or cousins at random (both
// are asked, not only the siblings); rng nil = eligibility check (any partner, stops at the first fallback match).
// The player is never a partner.
// ageGapOptions: the gap in months plus 3 nearby distractors (other months and whole years off), never negative;
// 0 ("gleich alt") only when it is the answer (twins).
func ageGapOptions(months int, rng *rand.Rand) []store.PayloadOption {
	vals := []int{months}
	for _, i := range rng.Perm(16) {
		d := []int{2, 3, 5, 7, 10, 12, 14, 24}[i/2]
		if i%2 == 1 {
			d = -d
		}
		if c := months + d; c > 0 && len(vals) < 4 {
			vals = append(vals, c)
		}
	}
	opts := make([]store.PayloadOption, len(vals))
	for i, v := range vals {
		opts[i] = store.PayloadOption{De: ageGapText(v, "de"), En: ageGapText(v, "en")}
	}
	return opts
}

// ageGapText: "1 Jahr und 4 Monate" / "1 year and 4 months", "3 Jahre", "5 Monate", "gleich alt".
func ageGapText(months int, lang string) string {
	y, m := months/12, months%12
	unit := func(n int, one, many string) string {
		if n == 1 {
			return "1 " + one
		}
		return strconv.Itoa(n) + " " + many
	}
	var ys, ms, and string
	if lang == "en" {
		ys, ms, and = unit(y, "year", "years"), unit(m, "month", "months"), " and "
	} else {
		ys, ms, and = unit(y, "Jahr", "Jahre"), unit(m, "Monat", "Monate"), " und "
	}
	switch {
	case months == 0 && lang == "en":
		return "same age"
	case months == 0:
		return "gleich alt"
	case m == 0:
		return ys
	case y == 0:
		return ms
	}
	return ys + and + ms
}

func ageGapPeers(d *Directory, fp *famPerson, player uuid.UUID, rng *rand.Rand) []uuid.UUID {
	ok := func(id uuid.UUID) bool {
		fx := d.fp(id)
		return id != fp.p.ID && id != player && d.visible(id) && fx != nil && !fx.p.IsPet() && fx.birthFull() != nil
	}
	filter := func(ids []uuid.UUID) []uuid.UUID {
		var out []uuid.UUID
		for _, id := range ids {
			if ok(id) {
				out = append(out, id)
			}
		}
		return out
	}
	sib, cous := filter(d.siblings(fp.p.ID)), filter(d.cousins(fp.p.ID))
	switch {
	case len(sib) > 0 && len(cous) > 0:
		if rng == nil || rng.IntN(2) == 0 {
			return sib
		}
		return cous
	case len(sib) > 0:
		return sib
	case len(cous) > 0:
		return cous
	}
	if !fp.genOK {
		return nil
	}
	var out []uuid.UUID
	for _, e := range d.Users {
		if fx := d.fp(e.ID); fx != nil && fx.genOK && fx.gen == fp.gen && ok(e.ID) && d.label(fp.p.ID, e.ID, "de") != "" {
			out = append(out, e.ID)
			if rng == nil {
				break
			}
		}
	}
	return out
}

// famAgeAnswer: the answer of fam_age – the age today with a full birth date, the age reached this year with a
// year-only one (ok=false: no public birth year).
func famAgeAnswer(fp *famPerson, now time.Time) (int, bool) {
	switch {
	case fp.birthFull() != nil:
		return family.YearsBetween(*fp.birthFull(), now), true
	case fp.birthYearOnly():
		return now.Year() - fp.bdate.Year, true
	}
	return 0, false
}

// birthdayDE: day and month in German ("13. September").
func birthdayDE(t time.Time) string { return strconv.Itoa(t.Day()) + ". " + monthsDE[t.Month()-1] }

// birthdayEN: month and day in English ("September 13").
func birthdayEN(t time.Time) string { return monthsEN[t.Month()-1] + " " + strconv.Itoa(t.Day()) }

// birthdayDistance: days between two birthdays (day + month only, wrapping around the year end; 0 = same day).
func birthdayDistance(a, b time.Time) int {
	// a leap year, so that Feb 29 has its own day
	da := time.Date(2000, a.Month(), a.Day(), 0, 0, 0, 0, time.UTC).YearDay()
	db := time.Date(2000, b.Month(), b.Day(), 0, 0, 0, 0, time.UTC).YearDay()
	dist := da - db
	if dist < 0 {
		dist = -dist
	}
	return min(dist, 366-dist)
}

func sortIDs(ids []uuid.UUID) {
	for i := 1; i < len(ids); i++ {
		for j := i; j > 0 && ids[j].String() < ids[j-1].String(); j-- {
			ids[j], ids[j-1] = ids[j-1], ids[j]
		}
	}
}

// ---- "Deine Wahl" (wrongly chosen person) ----

// famExplain: ready-to-render explanation for a wrongly chosen person, matching what the template asked.
func famExplain(d *Directory, template string, subject, chosen uuid.UUID) (string, string) {
	c := d.fp(chosen)
	if c == nil {
		return "", ""
	}
	g := d.fam.g
	cn := c.entry.Name
	sn := ""
	if s := d.all[subject]; s != nil {
		sn = s.Name
	}
	kin := func(about uuid.UUID) (string, string) {
		an := d.famName(about)
		if an == "" || about == chosen {
			return "", ""
		}
		de, en := d.relation(about, chosen)
		if de == "" {
			return cn + " ist nicht mit " + an + " verwandt.", cn + " is not related to " + an + "."
		}
		return cn + " ist " + de + ".", cn + " is " + en + "."
	}
	switch template {
	case "fam_photo_who", "fam_name_photo":
		de, en := "Das ist "+cn+".", "This is "+cn+"."
		if rde, ren := d.relation(subject, chosen); rde != "" {
			de, en = "Das ist "+cn+" ("+rde+").", "This is "+cn+" ("+ren+")."
		}
		return de, en
	case "fam_middle_name":
		if m := c.p.PublicMiddleName(); m != "" {
			return cn + " heißt mit zweitem Vornamen " + m + ".", cn + "'s middle name is " + m + "."
		}
		if gn := strings.TrimSpace(c.p.GivenName); gn != "" {
			return "„" + gn + "“ ist der Vorname von " + cn + ".", gn + " is " + cn + "'s first name."
		}
	case "fam_nickname_who", "fam_nickname_of":
		if nk := strings.TrimSpace(c.p.Nickname); nk != "" {
			return cn + " wird „" + nk + "“ genannt.", cn + " is called “" + nk + "”."
		}
	case "fam_real_name":
		if gn := strings.TrimSpace(c.p.GivenName); gn != "" {
			return "„" + gn + "“ ist der Vorname von " + cn + ".", gn + " is " + cn + "'s first name."
		}
	case "fam_maiden_who":
		if bn := c.birthName(); bn != "" {
			return cn + " wurde als „" + bn + "“ geboren.", cn + " was born " + bn + "."
		}
	case "fam_older":
		if c.bdate != nil && c.bdate.HasYear() {
			y := strconv.Itoa(c.bdate.Year)
			return cn + " wurde " + y + " geboren.", cn + " was born in " + y + "."
		}
		return "", ""
	case "fam_birthday_who":
		if bd, ok := c.birthday(); ok && !c.p.IsPet() {
			return cn + " hat am " + birthdayDE(bd) + " Geburtstag.", cn + "'s birthday is on " + birthdayEN(bd) + "."
		}
		return "", ""
	case "fam_pet_photo_owner", "fam_pet_photo_name":
		if !c.p.IsPet() {
			return "", ""
		}
		sp, spEn := "", ""
		if c.p.Species != "" {
			sp, spEn = " ("+c.p.Species+")", " ("+family.SpeciesEN(c.p.Species)+")"
		}
		var owners []string
		for _, o := range d.entries(g.Owners(chosen)) {
			owners = append(owners, o.Name)
		}
		if len(owners) == 0 {
			return "Das ist " + cn + sp + ".", "This is " + cn + spEn + "."
		}
		return "Das ist " + cn + sp + ", " + cn + " gehört " + strings.Join(owners, " und ") + ".",
			"This is " + cn + spEn + ", owned by " + strings.Join(owners, " and ") + "."
	case "fam_pet_owner":
		var names []string
		for _, p := range d.entries(g.Pets(chosen)) {
			names = append(names, p.Name)
		}
		if len(names) == 0 {
			return cn + " hat kein Haustier.", cn + " has no pet."
		}
		return strings.Join(names, ", ") + " gehört zu " + cn + ".", cn + " owns " + strings.Join(names, ", ") + "."
	case "fam_same_generation":
		de, en := kin(subject)
		if _, _, fy, ok := d.genInfo(chosen); ok {
			gde, gen := generationName(fy)
			de, en = strings.TrimSuffix(de, ".")+" – "+gde+".", strings.TrimSuffix(en, ".")+" – "+gen+"."
		}
		return de, en
	case "fam_friend_of", "fam_neighbor_of", "fam_colleague_of", "fam_boss_of", "fam_employee_of":
		return socialExplain(d, template, subject, chosen)
	case "fam_godparent_of", "fam_godchild_of":
		if kids := d.entries(g.Godchildren(chosen)); len(kids) > 0 {
			var names []string
			for _, k := range kids {
				names = append(names, k.Name)
			}
			p := c.p
			de := "Pate/Patin von "
			en := "godparent of "
			switch p.Gender {
			case family.GenderFemale:
				de, en = "Patentante von ", "godmother of "
			case family.GenderMale:
				de, en = "Patenonkel von ", "godfather of "
			}
			return cn + " ist " + de + strings.Join(names, ", ") + ".", cn + " is the " + en + strings.Join(names, ", ") + "."
		}
	}
	_ = sn
	return kin(subject)
}

// socialExplain: "Deine Wahl" for the social templates – the chosen person's actual relation to the subject
// (social edge or kinship), otherwise who the chosen person is friends with / works for etc.
func socialExplain(d *Directory, template string, subject, chosen uuid.UUID) (string, string) {
	g := d.fam.g
	c := d.fp(chosen)
	cn, sn := c.entry.Name, d.famName(subject)
	if sn == "" {
		return "", ""
	}
	if chosen == subject {
		return "Das ist " + sn + " selbst.", "That is " + sn + " themselves."
	}
	if de := g.SocialLabelOf(subject, chosen, "de"); de != "" {
		return cn + " ist " + de + " von " + sn + ".", cn + " is " + sn + "'s " + g.SocialLabelOf(subject, chosen, "en") + "."
	}
	if de, en := d.relation(subject, chosen); de != "" {
		return cn + " ist " + de + ".", cn + " is " + en + "."
	}
	role := func(direct string) string { return g.Label(family.Kinship{Direct: direct}, "de", c.p) } // Chef / Chefin / Chef:in
	names := func(ids []uuid.UUID) string {
		var out []string
		for _, e := range d.entries(ids) {
			out = append(out, e.Name)
		}
		if len(out) > 3 {
			out = out[:3]
		}
		return strings.Join(out, ", ")
	}
	switch template {
	case "fam_friend_of":
		if fs := names(g.Friends(chosen)); fs != "" {
			return cn + " ist mit " + fs + " befreundet – nicht mit " + sn + ".", cn + " is friends with " + fs + " – not with " + sn + "."
		}
		return cn + " ist nicht mit " + sn + " befreundet.", cn + " is not friends with " + sn + "."
	case "fam_neighbor_of":
		if c.residence != "" {
			return cn + " wohnt in " + c.residence + " – nicht neben " + sn + ".", cn + " lives in " + c.residence + " – not next to " + sn + "."
		}
		return cn + " ist nicht " + role(family.DirectNeighbor) + " von " + sn + ".", cn + " is not " + sn + "'s neighbor."
	case "fam_colleague_of":
		if c.profession != "" {
			return cn + " arbeitet als " + c.profession + " – nicht mit " + sn + " zusammen.", cn + " works as " + c.profession + " – not with " + sn + "."
		}
		return cn + " arbeitet nicht mit " + sn + " zusammen.", cn + " doesn't work with " + sn + "."
	case "fam_boss_of":
		if es := names(g.Employees(chosen)); es != "" {
			return cn + " ist " + role(family.DirectBoss) + " von " + es + " – nicht von " + sn + ".", cn + " is the boss of " + es + " – not of " + sn + "."
		}
		return cn + " ist nicht " + role(family.DirectBoss) + " von " + sn + ".", cn + " is not " + sn + "'s boss."
	case "fam_employee_of":
		if bs := names(g.Bosses(chosen)); bs != "" {
			return cn + " arbeitet für " + bs + " – nicht für " + sn + ".", cn + " works for " + bs + " – not for " + sn + "."
		}
		return cn + " arbeitet nicht für " + sn + ".", cn + " doesn't work for " + sn + "."
	}
	return "", ""
}
