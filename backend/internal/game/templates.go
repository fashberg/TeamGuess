package game

import (
	"math/rand/v2"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/store"
)

// Directory is the in-memory index of all (non-excluded) colleagues of a tenant.
type Directory struct {
	Users     []*store.DirEntry
	all       map[uuid.UUID]*store.DirEntry // incl. those excluded from autogen (for own questions)
	deptName  map[uuid.UUID]string
	byID      map[uuid.UUID]*store.DirEntry
	byDept    map[uuid.UUID][]*store.DirEntry
	reports   map[uuid.UUID][]*store.DirEntry
	managers  []*store.DirEntry
	depts     []deptRef
	titles    []string
	locations []string  // locations (trimmed, unique case-insensitively) – random answers of company questions
	weights   []float64 // cumulative selection weights for subjects (newbies slightly preferred)

	codeCount map[string]int    // short code → count (all active, including excluded)
	coded     []*store.DirEntry // people with a unique short code

	given, surnames      nameIndex         // similar spellings of given names and surnames
	similarPeople        []*store.DirEntry // people with a similar given name or surname
	similarGivenPeople   []*store.DirEntry
	similarSurnamePeople []*store.DirEntry

	tree orgTree // org chart for distances player ↔ person (distance.go)

	chartOnce sync.Once // visible org chart (orgchart.go), built lazily once per cached directory
	chart     []ChartPerson

	// learning trainer (knowledge.go): askable people per facet, people with spelling questions
	facetTotal      [numFacets]int
	similarSpelling map[uuid.UUID]bool

	// family edition (family.go): persons instead of users; nil for company tenants
	fam  *famIndex
	self map[uuid.UUID]uuid.UUID // user id → the player's person id
	// family visibility filter (visibility.go): the viewer's view this directory was cut to (nil = everyone)
	view *family.View
}

type deptRef struct {
	ID   uuid.UUID
	Name string
}

func NewDirectory(entries []store.DirEntry) *Directory {
	d := &Directory{
		all:      map[uuid.UUID]*store.DirEntry{},
		deptName: map[uuid.UUID]string{},
		byID:     map[uuid.UUID]*store.DirEntry{},
		byDept:   map[uuid.UUID][]*store.DirEntry{},
		reports:  map[uuid.UUID][]*store.DirEntry{},

		codeCount: map[string]int{},
	}
	seenDept := map[uuid.UUID]bool{}
	seenTitle := map[string]bool{}
	seenLoc := map[string]bool{}
	for i := range entries {
		e := &entries[i]
		d.all[e.ID] = e
		if e.Gender == "" { // company: override, else inferred from the given name (photo: AttachTraits); family: famEntry
			e.Gender, _ = store.ResolveGender(deref(e.GenderOverride), "",
				store.InferredGender(e.GenderInferred, e.GenderKey, e.GivenName, e.Name))
		}
		if e.Code = ShortCode(e.UPN); e.Code != "" {
			d.codeCount[e.Code]++
		}
		if e.DepartmentID != nil && e.Department != nil {
			d.deptName[*e.DepartmentID] = *e.Department
		}
		// Additional departments only as known names (e.g. as distractor of own questions) – all
		// department questions and byDept/depts use the primary department exclusively.
		for i, id := range e.ExtraDeptIDs {
			if i < len(e.ExtraDepts) {
				if _, ok := d.deptName[id]; !ok {
					d.deptName[id] = e.ExtraDepts[i]
				}
			}
		}
		if e.Excluded {
			continue // privacy: never appears in auto-generated questions
		}
		d.Users = append(d.Users, e)
		d.byID[e.ID] = e
		if e.DepartmentID != nil && e.Department != nil {
			d.byDept[*e.DepartmentID] = append(d.byDept[*e.DepartmentID], e)
			if !seenDept[*e.DepartmentID] {
				seenDept[*e.DepartmentID] = true
				d.depts = append(d.depts, deptRef{*e.DepartmentID, *e.Department})
			}
		}
		if e.Title != nil && !seenTitle[*e.Title] {
			seenTitle[*e.Title] = true
			d.titles = append(d.titles, *e.Title)
		}
		if e.Location != nil {
			if l := strings.TrimSpace(*e.Location); l != "" && !seenLoc[strings.ToLower(l)] {
				seenLoc[strings.ToLower(l)] = true
				d.locations = append(d.locations, l)
			}
		}
	}
	now := time.Now()
	total := 0.0
	for _, e := range d.Users {
		total += NewbieWeight(e.HireDate, now)
		d.weights = append(d.weights, total)
	}
	for _, e := range d.Users {
		if d.hasCode(e) {
			d.coded = append(d.coded, e)
		}
	}
	d.given = buildNameIndex(d.Users, givenOf)
	d.surnames = buildNameIndex(d.Users, surnameOf)
	for _, e := range d.Users {
		g, s := len(d.given.similarTo(givenOf(e))) > 0, len(d.surnames.similarTo(surnameOf(e))) > 0
		if g {
			d.similarGivenPeople = append(d.similarGivenPeople, e)
		}
		if s {
			d.similarSurnamePeople = append(d.similarSurnamePeople, e)
		}
		if g || s {
			d.similarPeople = append(d.similarPeople, e)
		}
		if (g || s) && e.PhotoKey != nil {
			if d.similarSpelling == nil {
				d.similarSpelling = map[uuid.UUID]bool{}
			}
			d.similarSpelling[e.ID] = true
		}
	}
	for _, e := range d.Users {
		if e.ManagerID != nil {
			if m, ok := d.byID[*e.ManagerID]; ok {
				if len(d.reports[m.ID]) == 0 {
					d.managers = append(d.managers, m)
				}
				d.reports[m.ID] = append(d.reports[m.ID], e)
			}
		}
	}
	nodes := make([]*store.DirEntry, len(entries))
	for i := range entries {
		nodes[i] = &entries[i]
	}
	d.tree = buildOrgTree(nodes, d.Users)
	d.countFacets()
	return d
}

func (d *Directory) Get(id uuid.UUID) *store.DirEntry {
	if e := d.byID[id]; e != nil || d.self == nil {
		return e
	}
	return d.byID[d.self[id]] // family: user id → linked person
}

// Newbies: whoever started recently appears more often as the target person – also outside the
// distance band (see bandWeights). Deliberately not a multiple, so not all new people get "ticked off" first.
const (
	NewbieDays    = 6 * 7  // "newbie" tag + weight NewbieBoost
	NewcomerDays  = 10 * 7 // still slightly preferred
	NewbieBoost   = 2.5
	NewcomerBoost = 1.6
)

func daysSince(hire *time.Time, now time.Time) int {
	if hire == nil || hire.After(now) {
		return -1
	}
	return int(now.Sub(*hire).Hours() / 24)
}

// IsNewbie: less than 6 weeks at the company (according to the start date from the directory).
func IsNewbie(hire *time.Time, now time.Time) bool {
	d := daysSince(hire, now)
	return d >= 0 && d < NewbieDays
}

func NewbieWeight(hire *time.Time, now time.Time) float64 {
	switch d := daysSince(hire, now); {
	case d < 0:
		return 1
	case d < NewbieDays:
		return NewbieBoost
	case d < NewcomerDays:
		return NewcomerBoost
	}
	return 1
}

// RandomSubject draws a weighted subject (newbies slightly preferred).
func (d *Directory) RandomSubject(rng *rand.Rand) *store.DirEntry {
	if len(d.Users) == 0 {
		return nil
	}
	r := rng.Float64() * d.weights[len(d.weights)-1]
	i := sort.SearchFloat64s(d.weights, r)
	return d.Users[min(i, len(d.Users)-1)]
}

// Any returns any active user, even if excluded from auto-generated questions.
func (d *Directory) Any(id uuid.UUID) *store.DirEntry {
	if e := d.all[id]; e != nil || d.self == nil {
		return e
	}
	return d.all[d.self[id]] // family: user id → linked person
}

func (d *Directory) DeptName(id uuid.UUID) (string, bool) {
	n, ok := d.deptName[id]
	return n, ok
}

// Departments returns all department names (for personalized department questions).
func (d *Directory) Departments() []deptRef { return d.depts }

// Generated is a fully generated question.
type Generated struct {
	Template   string
	SubjectID  uuid.UUID
	TextDe     string
	TextEn     string
	Image      string
	Options    []store.PayloadOption
	Correct    int
	Difficulty int
	Reveal     *store.Reveal
	PhotoOnly  bool
	Category   string // "special" for special questions
}

// Template describes a question type for auto-generated questions.
type Template struct {
	Key        string
	MinTier    int
	MinLevel   int     // additionally: only from this player level (0 = MinTier only)
	Shortcodes bool    // only if the tenant has enabled short codes
	Weight     float64 // factor on the selection weight (0 = 1); special types rarer so they don't dominate the mix
	Difficulty int
	PhotoOnly  bool   // answers as photos only (without names)
	Condition  string // condition (admin overview)
	Eligible   func(d *Directory, u *store.DirEntry) bool
	// Pool: possible subjects (nil = all). For rare conditions (similar names, short codes), so the
	// question type doesn't fail on randomly drawn, unsuitable people.
	Pool  func(d *Directory) []*store.DirEntry
	Build func(b *builder) (*Generated, bool)
}

// GenOpts: generation context – the player's level and tenant switches.
type GenOpts struct {
	Level      int
	Shortcodes bool
	// Dist: distances of the player to all people (nil = without distance weighting, e.g. QotD).
	// Controls the selection of the target person by tier and distractors at a similar distance.
	Dist *Distances
	// Know: knowledge (learning trainer); nil = trainer off, selection as before.
	Know *KnowView
	// Edition: tenant edition (EditionCompany | EditionFamily; "" = derived from the directory). Selects the
	// template set (Templates vs FamilyTemplates); a mismatch with the directory generates nothing.
	Edition string
}

// WeightAt: selection weight in a tier (TemplateWeight × Weight).
func (t *Template) WeightAt(tier int) float64 {
	w := TemplateWeight(t.MinTier, tier)
	if t.Weight > 0 {
		w *= t.Weight
	}
	return w
}

// Allowed: question type unlocked for this level/tenant?
func (t *Template) Allowed(o GenOpts) bool {
	return t.MinTier <= Tier(o.Level) && t.MinLevel <= o.Level && (!t.Shortcodes || o.Shortcodes)
}

type builder struct {
	d       *Directory
	subject *store.DirEntry
	player  uuid.UUID
	tier    int
	level   int
	rng     *rand.Rand
	dist    *Distances // nil = without distances
	near    *Distances // distances from nearFor (the correct person of the current question), see nearOf
	nearFor uuid.UUID
}

var Templates = []Template{
	{Key: "photo_who", MinTier: 1, Difficulty: 1, Condition: "photo",
		Eligible: func(d *Directory, u *store.DirEntry) bool { return u.PhotoKey != nil },
		Build: func(b *builder) (*Generated, bool) {
			people := b.pickPeople(b.subject, b.samePeoplePool(b.subject), 3)
			if people == nil {
				return nil, false
			}
			return b.finish("photo_who", "Wer ist das?", "Who is this?", photo(b.subject), b.personOptions(people, false)), true
		}},
	{Key: "name_department", MinTier: 1, Difficulty: 1, Condition: "department,departments>=4",
		Eligible: func(d *Directory, u *store.DirEntry) bool { return u.Department != nil && len(d.depts) >= 4 },
		Build: func(b *builder) (*Generated, bool) {
			n := b.subject.Name
			return b.finish("name_department", "In welcher Abteilung arbeitet "+n+"?",
				"Which department does "+n+" work in?", "", b.deptOptions()), true
		}},
	{Key: "name_photo", MinTier: 2, Difficulty: 2, PhotoOnly: true, Condition: "photo,distractorPhotos",
		Eligible: func(d *Directory, u *store.DirEntry) bool { return u.PhotoKey != nil },
		Build: func(b *builder) (*Generated, bool) {
			// photos only as answers → all distractors need a photo
			withPhoto := b.filterPeople(func(e *store.DirEntry) bool { return e.PhotoKey != nil })
			people := b.pickPeople(b.subject, b.samePeoplePoolFrom(b.subject, withPhoto), 3, withPhoto...)
			if people == nil {
				return nil, false
			}
			opts := make([]store.PayloadOption, len(people))
			for i, p := range people {
				id := p.ID
				opts[i] = store.PayloadOption{Image: photo(p), Ref: &id} // name stays secret until the reveal
			}
			n := b.subject.Name
			return b.finish("name_photo", "Wer ist "+n+"?", "Who is "+n+"?", "", opts), true
		}},
	{Key: "photo_department", MinTier: 2, Difficulty: 2, Condition: "photo,department,departments>=4",
		Eligible: func(d *Directory, u *store.DirEntry) bool {
			return u.PhotoKey != nil && u.Department != nil && len(d.depts) >= 4
		},
		Build: func(b *builder) (*Generated, bool) {
			return b.finish("photo_department", "In welcher Abteilung arbeitet diese Person?",
				"Which department does this person work in?", photo(b.subject), b.deptOptions()), true
		}},
	{Key: "name_title", MinTier: 2, Difficulty: 2, Condition: "title,titles>=4",
		Eligible: func(d *Directory, u *store.DirEntry) bool { return u.Title != nil && len(d.titles) >= 4 },
		Build: func(b *builder) (*Generated, bool) {
			opts := b.titleOptions()
			if opts == nil {
				return nil, false
			}
			n := b.subject.Name
			return b.finish("name_title", "Welche Position hat "+n+"?", "What is "+n+"'s job title?", "", opts), true
		}},
	{Key: "dept_member", MinTier: 1, Difficulty: 1, Condition: "department,departments>=2",
		Eligible: func(d *Directory, u *store.DirEntry) bool { return u.Department != nil && len(d.depts) >= 2 },
		Build: func(b *builder) (*Generated, bool) {
			// Distractors must NOT work in the same department – not even as an additional department,
			// otherwise there would be two correct answers. The subject's primary department is asked.
			others := b.filterPeople(func(e *store.DirEntry) bool {
				return !e.InDepartment(*b.subject.DepartmentID)
			})
			people := b.pickPeople(b.subject, nil, 3, others...)
			if people == nil {
				return nil, false
			}
			dep := *b.subject.Department
			return b.finish("dept_member", "Wer arbeitet in der Abteilung "+dep+"?",
				"Who works in the "+dep+" department?", "", b.personOptions(people, true)), true
		}},
	{Key: "years_at_company", MinTier: 2, Difficulty: 2, Condition: "hireDate>=1y",
		Eligible: func(d *Directory, u *store.DirEntry) bool { return yearsAtCompany(u.HireDate, time.Now()) >= 1 },
		Build: func(b *builder) (*Generated, bool) {
			n := yearsAtCompany(b.subject.HireDate, time.Now())
			opts := make([]store.PayloadOption, 0, 4)
			for _, v := range NumericOptions(n, b.rng) {
				label := strconv.Itoa(v)
				opts = append(opts, store.PayloadOption{De: label, En: label})
			}
			name := b.subject.Name
			return b.finish("years_at_company", "Seit wie vielen Jahren ist "+name+" schon bei uns?",
				"How many years has "+name+" been with us?", photo(b.subject), opts), true
		}},
	{Key: "manager_of", MinTier: 3, Difficulty: 3, Condition: "manager,managers>=4",
		Eligible: func(d *Directory, u *store.DirEntry) bool {
			return u.ManagerID != nil && d.byID[*u.ManagerID] != nil && len(d.managers) >= 4
		},
		Build: func(b *builder) (*Generated, bool) {
			mgr := b.d.byID[*b.subject.ManagerID]
			if mgr.ID == b.player {
				return nil, false
			}
			pool := []*store.DirEntry{}
			for _, m := range b.d.managers {
				if m.ID != mgr.ID && m.ID != b.subject.ID {
					pool = append(pool, m)
				}
			}
			people := b.pickPeople(mgr, b.samePeoplePoolFrom(mgr, pool), 3, pool...)
			if people == nil {
				return nil, false
			}
			n := b.subject.Name
			g := b.finish("manager_of", "Wer ist die Führungskraft von "+n+"?", "Who is "+n+"'s manager?", "",
				b.personOptions(people, true))
			// the card shows X (the person asked about) with the manager as the highlighted answer
			g.Reveal = reveal(b.subject)
			g.Reveal.Manager, g.Reveal.ManagerImage = mgr.Name, photo(mgr)
			id := mgr.ID
			g.Reveal.ManagerID = &id
			return g, true
		}},
	{Key: "reports_to", MinTier: 4, Difficulty: 4, Condition: "manager",
		Eligible: func(d *Directory, u *store.DirEntry) bool {
			return u.ManagerID != nil && d.byID[*u.ManagerID] != nil
		},
		Build: func(b *builder) (*Generated, bool) {
			mgr := b.d.byID[*b.subject.ManagerID]
			if mgr.ID == b.player {
				return nil, false
			}
			others := b.filterPeople(func(e *store.DirEntry) bool {
				return e.ID != mgr.ID && (e.ManagerID == nil || *e.ManagerID != mgr.ID)
			})
			people := b.pickPeople(b.subject, b.samePeoplePoolFrom(b.subject, others), 3, others...)
			if people == nil {
				return nil, false
			}
			n := mgr.Name
			return b.finish("reports_to", "Wer berichtet direkt an "+n+"?", "Who reports directly to "+n+"?", "",
				b.personOptions(people, true)), true
		}},
}

// yearsAtCompany: full years since the start date (0 without date).
func yearsAtCompany(hire *time.Time, now time.Time) int {
	if hire == nil || hire.After(now) {
		return 0
	}
	y := now.Year() - hire.Year()
	if now.YearDay() < hire.YearDay() {
		y--
	}
	return max(y, 0)
}

func init() {
	Templates = append(Templates, codeTemplates...)
	Templates = append(Templates, nameTemplates...)
}

func TemplateByKey(key string) *Template {
	for i := range Templates {
		if Templates[i].Key == key {
			return &Templates[i]
		}
	}
	for i := range FamilyTemplates {
		if FamilyTemplates[i].Key == key {
			return &FamilyTemplates[i]
		}
	}
	return nil
}

// TemplatesFor: auto-generated question types of an edition.
func TemplatesFor(edition string) []Template {
	if edition == EditionFamily {
		return FamilyTemplates
	}
	return Templates
}

// templatesFor: template set for a directory (nil if o.Edition doesn't match the directory).
func templatesFor(d *Directory, o GenOpts) []Template {
	if o.Edition != "" && o.Edition != d.Edition() {
		return nil
	}
	return TemplatesFor(d.Edition())
}

// Generate generates a question for a given template + subject (tier = effective tier of the distractors).
func Generate(d *Directory, t *Template, subject *store.DirEntry, player uuid.UUID, tier int, o GenOpts, rng *rand.Rand) (*Generated, bool) {
	player = d.PlayerID(player) // family: the player's own person is never the subject
	if (d.fam != nil) != strings.HasPrefix(t.Key, familyPrefix) {
		return nil, false // template of the other edition
	}
	if subject == nil || subject.ID == player || (t.Shortcodes && !o.Shortcodes) || o.Level < t.MinLevel || !t.Eligible(d, subject) {
		return nil, false
	}
	dist := o.Dist
	if dist != nil && dist.dir != d {
		dist = nil // different directory state – indices don't match
	}
	g, ok := t.Build(&builder{d: d, subject: subject, player: player, tier: tier, level: o.Level, rng: rng, dist: dist})
	if !ok {
		return nil, false
	}
	g.SubjectID = subject.ID
	g.PhotoOnly = t.PhotoOnly
	g.Difficulty = t.Difficulty + (tier-1)/2
	if g.Reveal == nil {
		if d.fam != nil {
			g.Reveal = famReveal(d, subject.ID)
		} else {
			g.Reveal = reveal(subject)
		}
	}
	if g.Reveal != nil && g.Reveal.Highlight == "" {
		g.Reveal.Highlight = templateHighlight[t.Key]
	}
	return g, true
}

// templateHighlight: the fact of the revealed card each question type asks about (store.Reveal.Highlight).
// Person answers without a specific fact highlight the name; question types missing here highlight nothing.
var templateHighlight = map[string]string{
	// company
	"photo_who": "name", "name_photo": "name", "similar_name_photo": "name", "name_spelling": "name", "surname_spelling": "name",
	"name_department": "department", "photo_department": "department", "dept_member": "department", "dept_code": "department",
	"name_title": "title", "years_at_company": "since", "photo_code": "code", "code_photo": "code",
	"manager_of": "manager", "reports_to": "name",
	// family
	"fam_photo_who": "name", "fam_name_photo": "name", "fam_pet_name": "name", "fam_pet_photo_name": "name",
	"fam_mother_of": "relation", "fam_father_of": "relation", "fam_child_of": "relation", "fam_godparent_of": "relation",
	"fam_godchild_of": "relation", "fam_partner_of": "relation", "fam_ex_partner_of": "relation",
	"fam_friend_of": "relation", "fam_neighbor_of": "relation", "fam_colleague_of": "relation", "fam_boss_of": "relation",
	"fam_employee_of": "relation", "fam_kinship_label": "relation", "fam_kinship_person": "relation",
	"fam_pet_owner": "relation", "fam_pet_photo_owner": "relation",
	"fam_maiden_name": "maiden", "fam_maiden_who": "maiden", "fam_middle_name": "middle",
	"fam_nickname_who": "nickname", "fam_nickname_of": "nickname", "fam_real_name": "givenName",
	"fam_wedding_year_civil": "partner", "fam_wedding_year_church": "partner", "fam_wedding_years_both": "partner", "fam_married_years": "partner", "fam_married_years_church": "partner",
	"fam_birth_year": "born", "fam_older": "born", "fam_birthday_month": "born", "fam_birthday_who": "born",
	"fam_age_gap": "born", "fam_age": "age", "fam_pet_age": "age",
	"fam_deceased_year": "died", "fam_residence": "residence", "fam_profession": "profession", "fam_pet_species": "species",
	"fam_generation": "generation", "fam_same_generation": "generation",
	"fam_household": "household",
}

// ---- Helpers ----

func photo(e *store.DirEntry) string {
	if e.PhotoKey == nil {
		return ""
	}
	return *e.PhotoKey
}

func reveal(e *store.DirEntry) *store.Reveal {
	r := &store.Reveal{Name: e.Name, Image: photo(e)}
	id := e.ID
	r.UserID = &id
	if e.Department != nil {
		r.Department = *e.Department // primary department
		r.Departments = e.AllDepartments()
	}
	if e.Title != nil {
		r.Title = *e.Title
	}
	if e.Location != nil {
		r.Location = *e.Location
	}
	if e.HireDate != nil {
		r.Since = e.HireDate.Format("2006-01")
	}
	r.Newbie = IsNewbie(e.HireDate, time.Now())
	r.Code = e.Code // removed from the response if the tenant hasn't enabled short codes
	return r
}

// finish shuffles the options; index 0 of the given options is the correct answer.
func (b *builder) finish(key, de, en, image string, opts []store.PayloadOption) *Generated {
	perm := b.rng.Perm(len(opts))
	shuffled := make([]store.PayloadOption, len(opts))
	correct := 0
	for newIdx, oldIdx := range perm {
		shuffled[newIdx] = opts[oldIdx]
		if oldIdx == 0 {
			correct = newIdx
		}
	}
	return &Generated{Template: key, TextDe: de, TextEn: en, Image: image, Options: shuffled, Correct: correct}
}

// nearChance: probability that a distractor comes from the "similar" pool – rises from level 4 with
// every level (L5 ≈ 14 %, L10 ≈ 49 %, from L16 90 %). Easier variants (EffectiveTier below the tier) half as mean.
func (b *builder) nearChance() float64 {
	c := min(0.9, max(0, float64(b.level-3)*0.07))
	if b.tier < Tier(b.level) {
		c /= 2
	}
	return c
}

func (b *builder) filterPeople(keep func(*store.DirEntry) bool) []*store.DirEntry {
	var out []*store.DirEntry
	for _, e := range b.d.Users {
		if keep(e) {
			out = append(out, e)
		}
	}
	return out
}

// samePeoplePool: easily confused colleagues for higher levels (most similar first): same or
// similarly named department, similar title, same/similar given name or surname, close in the org chart
// (same manager, direct line), same location – and newbies, so you get to see them too.
func (b *builder) samePeoplePool(e *store.DirEntry) []*store.DirEntry {
	return b.samePeoplePoolFrom(e, b.d.Users)
}

const nearPoolSize = 12

func (b *builder) samePeoplePoolFrom(e *store.DirEntry, from []*store.DirEntry) []*store.DirEntry {
	type scored struct {
		e *store.DirEntry
		s float64
	}
	var cands []scored
	now := time.Now()
	for _, x := range from {
		if x.ID == e.ID {
			continue
		}
		sc := 0.0
		if e.DepartmentID != nil && x.DepartmentID != nil && *e.DepartmentID == *x.DepartmentID {
			sc += 1
		} else if e.Department != nil && x.Department != nil {
			sc += similarity(*e.Department, *x.Department)
		}
		if e.Title != nil && x.Title != nil {
			sc += similarity(*e.Title, *x.Title)
		}
		sc += nameCloseness(e, x)
		switch {
		case e.ManagerID != nil && x.ManagerID != nil && *e.ManagerID == *x.ManagerID:
			sc += 0.6 // same manager
		case (e.ManagerID != nil && *e.ManagerID == x.ID) || (x.ManagerID != nil && *x.ManagerID == e.ID):
			sc += 0.4 // direct line
		}
		if e.Location != nil && x.Location != nil && *e.Location == *x.Location {
			sc += 0.2
		}
		if IsNewbie(x.HireDate, now) {
			sc += 0.3
		}
		sc += traitWeight * lookSimilarity(e, x) // look-alike photo: age bracket (Gesichts-Match) + colours
		if sc >= 0.5 {
			cands = append(cands, scored{x, sc})
		}
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].s > cands[j].s })
	out := make([]*store.DirEntry, 0, min(len(cands), nearPoolSize))
	for i := 0; i < len(cands) && i < nearPoolSize; i++ {
		out = append(out, cands[i].e)
	}
	return out
}

// nameCloseness: same given name 0.8, similar 0.6; same surname 0.6, similar 0.4.
func nameCloseness(a, b *store.DirEntry) float64 {
	sc := 0.0
	if ga, gb := givenOf(a), givenOf(b); ga != "" && strings.EqualFold(ga, gb) {
		sc += 0.8
	} else if similarNames(ga, gb) {
		sc += 0.6
	}
	if sa, sb := surnameOf(a), surnameOf(b); sa != "" && strings.EqualFold(sa, sb) {
		sc += 0.6
	} else if similarNames(sa, sb) {
		sc += 0.4
	}
	return sc
}

// similarity (0..1): shared words or similar spelling ("Sales DACH" ~ "Sales Nordics",
// "Consultant" ~ "Senior Consultant").
func similarity(a, b string) float64 {
	a, b = strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(b))
	if a == "" || b == "" {
		return 0
	}
	if a == b {
		return 1
	}
	split := func(s string) map[string]bool {
		m := map[string]bool{}
		for _, w := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
			if len([]rune(w)) > 1 {
				m[w] = true
			}
		}
		return m
	}
	wa, wb := split(a), split(b)
	common := 0
	for w := range wa {
		if wb[w] {
			common++
		}
	}
	jac := 0.0
	if n := len(wa) + len(wb) - common; n > 0 {
		jac = float64(common) / float64(n)
	}
	ra, rb := []rune(a), []rune(b)
	lev := 1 - float64(levenshtein(ra, rb))/float64(max(len(ra), len(rb)))
	return max(jac, lev)
}

func levenshtein(a, b []rune) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

// similarFirst: values sorted by similarity to ref (most similar first), without ref itself.
func similarFirst(ref string, values []string) []string {
	type sv struct {
		v string
		s float64
	}
	var xs []sv
	for _, v := range values {
		if !strings.EqualFold(v, ref) {
			xs = append(xs, sv{v, similarity(ref, v)})
		}
	}
	sort.SliceStable(xs, func(i, j int) bool { return xs[i].s > xs[j].s })
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = x.v
	}
	return out
}

// pickPeople picks n distractors (distinct names, not player/correct).
// near: similar people for higher tiers; pool: allowed candidates (empty = all) – preferably at a similar
// distance to the player as the correct person.
// Returns: [correct, d1, d2, d3] or nil.
func (b *builder) pickPeople(correct *store.DirEntry, near []*store.DirEntry, n int, pool ...*store.DirEntry) []*store.DirEntry {
	// company: all answers strictly of the same (effective) gender class as the correct person – a lone woman
	// among men gives the answer away. Known gender (override > confident photo > first name): only people of that
	// gender; unknown: only other people of unknown gender (in a real tenant usually too few → no question; admins
	// fix unknowns on the gender review page). Too few → nil, never a mixed set.
	// (family: famPick narrows by gender where the question implies it)
	if b.d.fam == nil {
		g := knownGender(correct)
		from := pool
		if len(from) == 0 {
			from = b.d.Users
		}
		same := sameGender(from, g)
		if len(same) <= n {
			return nil
		}
		return b.pickPeopleFrom(correct, sameGender(near, g), n, same...)
	}
	return b.pickPeopleFrom(correct, near, n, pool...)
}

// pickPeopleFrom: pickPeople without the gender preference.
func (b *builder) pickPeopleFrom(correct *store.DirEntry, near []*store.DirEntry, n int, pool ...*store.DirEntry) []*store.DirEntry {
	if len(pool) == 0 {
		pool = b.d.Users
	}
	used := map[uuid.UUID]bool{correct.ID: true, b.player: true}
	names := map[string]bool{strings.ToLower(correct.Name): true}
	out := []*store.DirEntry{correct}
	// distractors from a band around the correct person (some reserve for equal names); nil = too few, then the
	// whole pool.
	// family: preferably relatives of the correct person (closest first, 2..5 kinship steps) – not people from a
	// completely different branch; otherwise a similar distance to the player
	// company: people close to the correct person (closeBand); within the band the pick is weighted
	// (distractors.go: closeness, age, look, name)
	band := kinBand(b.d.Family(), correct, pool, n+2, b.player)
	if band == nil && b.d.fam == nil {
		band = b.closeBand(correct, pool, n+2)
	}
	if band == nil {
		band = b.dist.sameDistance(correct, pool, n+2, b.player)
	}
	try := func(cands []*store.DirEntry, attempts int) {
		for i := 0; i < attempts && len(out) <= n && len(cands) > 0; i++ {
			c := cands[b.rng.IntN(len(cands))]
			if used[c.ID] || names[strings.ToLower(c.Name)] {
				continue
			}
			used[c.ID] = true
			names[strings.ToLower(c.Name)] = true
			out = append(out, c)
		}
	}
	for len(out) <= n {
		before := len(out)
		if len(near) > 0 && b.rng.Float64() < b.nearChance() {
			try(near, 5)
		}
		if len(out) == before && band != nil {
			if c := b.weightedPick(correct, band, func(c *store.DirEntry) bool { return !used[c.ID] && !names[strings.ToLower(c.Name)] }); c != nil {
				used[c.ID] = true
				names[strings.ToLower(c.Name)] = true
				out = append(out, c)
			}
		}
		if len(out) == before {
			try(pool, 20)
		}
		if len(out) == before {
			return nil // not enough candidates
		}
	}
	return out
}

func (b *builder) personOptions(people []*store.DirEntry, withPhoto bool) []store.PayloadOption {
	opts := make([]store.PayloadOption, len(people))
	for i, p := range people {
		id := p.ID
		opts[i] = store.PayloadOption{De: p.Name, En: p.Name, Ref: &id}
		if withPhoto {
			opts[i].Image = photo(p)
		}
	}
	return opts
}

func (b *builder) deptOptions() []store.PayloadOption {
	correct := *b.subject.Department
	opts := []store.PayloadOption{{De: correct, En: correct}}
	used := map[string]bool{correct: true}
	for _, x := range b.subject.ExtraDepts { // additional departments of the subject would also be correct
		used[x] = true
	}
	// higher tiers: prefer departments with a similar name (at random from the 6 most similar)
	names := make([]string, len(b.d.depts))
	for i, d := range b.d.depts {
		names[i] = d.Name
	}
	similar := similarFirst(correct, names)
	similar = similar[:min(len(similar), 6)]
	for len(opts) < 4 && len(similar) > 0 && b.rng.Float64() < b.nearChance() {
		i := b.rng.IntN(len(similar))
		name := similar[i]
		similar = append(similar[:i], similar[i+1:]...)
		if !used[name] {
			used[name] = true
			opts = append(opts, store.PayloadOption{De: name, En: name})
		}
	}
	for _, i := range b.rng.Perm(len(b.d.depts)) {
		if len(opts) == 4 {
			break
		}
		name := b.d.depts[i].Name
		if !used[name] {
			used[name] = true
			opts = append(opts, store.PayloadOption{De: name, En: name})
		}
	}
	return opts
}

func (b *builder) titleOptions() []store.PayloadOption {
	correct := *b.subject.Title
	opts := []store.PayloadOption{{De: correct, En: correct}}
	used := map[string]bool{strings.ToLower(correct): true}
	add := func(t string) {
		if len(opts) < 4 && !used[strings.ToLower(t)] {
			used[strings.ToLower(t)] = true
			opts = append(opts, store.PayloadOption{De: t, En: t})
		}
	}
	// higher tiers: similar-sounding titles ("Consultant" ~ "Senior Consultant") …
	similar := similarFirst(correct, b.d.titles)
	similar = similar[:min(len(similar), 6)]
	for len(opts) < 4 && len(similar) > 0 && b.rng.Float64() < b.nearChance() {
		i := b.rng.IntN(len(similar))
		add(similar[i])
		similar = append(similar[:i], similar[i+1:]...)
	}
	// … and titles from the same department (more easily confused).
	if b.rng.Float64() < b.nearChance() {
		same := b.samePeoplePool(b.subject)
		for _, i := range b.rng.Perm(len(same)) {
			if same[i].Title != nil {
				add(*same[i].Title)
			}
		}
	}
	for _, i := range b.rng.Perm(len(b.d.titles)) {
		add(b.d.titles[i])
	}
	if len(opts) < 4 {
		return nil
	}
	return opts
}

// kinBand: the pool members within the fewest kinship steps (2..5) of the correct person so that at least need
// remain (nil: no family graph or too few relatives).
func kinBand(g *family.Graph, correct *store.DirEntry, pool []*store.DirEntry, need int, skip uuid.UUID) []*store.DirEntry {
	if g == nil {
		return nil
	}
	dists := g.DistAll(correct.ID)
	for max := 2; max <= family.MaxSteps; max++ {
		var out []*store.DirEntry
		for _, x := range pool {
			if d, ok := dists[x.ID]; ok && d > 0 && d <= max && x.ID != skip {
				out = append(out, x)
			}
		}
		if len(out) >= need {
			return out
		}
	}
	return nil
}
