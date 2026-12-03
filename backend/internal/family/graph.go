// Package family contains the family-edition domain model: the kinship graph of a family tenant
// (persons + canonical relation edges), relationship inference up to 5 steps, German/English labels and
// the sanity rules for new relations. Pure Go, no database access (loading: store.LoadFamily).
//
// Canonical edges (see migration 00024_family.sql):
//   - parent:    A = parent, B = child (≤ 2 parents per child)
//   - partner:   unordered (A < B), status current|former, married flag, wedding dates
//   - godparent: A = godparent, B = godchild
//   - owner:     A = owner (person), B = pet
//   - sibling:   unordered, only when the two persons share no stored parent (half flag)
//   - social edges (no kinship, never part of the inference, generations or distances):
//     friend, colleague, neighbor: unordered (A < B); boss: A = boss, B = employee
//
// Pets have no kinship: they only take part in owner edges and are left out of the kinship inference,
// DistAll and generations.
package family

import (
	"hash/fnv"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// person kinds
const (
	KindPerson = "person"
	KindPet    = "pet"
)

// canonical relation kinds
const (
	RelParent    = "parent"
	RelPartner   = "partner"
	RelGodparent = "godparent"
	RelOwner     = "owner"
	RelSibling   = "sibling"
	// social relations: no kinship; only shown and asked as direct edges
	RelFriend    = "friend"
	RelColleague = "colleague"
	RelNeighbor  = "neighbor"
	RelBoss      = "boss" // A = boss, B = employee
)

// SocialKinds: the social (non-kinship) relation kinds.
var SocialKinds = []string{RelFriend, RelColleague, RelNeighbor, RelBoss}

// IsSocial reports whether a relation kind is a social (non-kinship) edge.
func IsSocial(kind string) bool {
	return kind == RelFriend || kind == RelColleague || kind == RelNeighbor || kind == RelBoss
}

// Symmetric reports whether a relation kind is unordered (stored with A < B).
func Symmetric(kind string) bool {
	return kind == RelPartner || kind == RelSibling || kind == RelFriend || kind == RelColleague || kind == RelNeighbor
}

// Social is a social edge seen from one side: Kind is the canonical kind; for boss edges Boss reports whether
// Other is the boss (true) or the employee (false) of the person.
type Social struct {
	Other      uuid.UUID
	Kind       string
	Boss       bool
	RelationID uuid.UUID
}

// partner status
const (
	StatusCurrent = "current"
	StatusFormer  = "former"
)

// private field names (family_persons.private_fields)
const (
	FieldBirthDate  = "birth_date"
	FieldResidence  = "residence"
	FieldProfession = "profession"
	FieldPhoto      = "photo"
	FieldMiddleName = "middle_name" // hidden from others, never displayed, never asked
)

// PrivateFieldNames: all fields that can be marked private.
var PrivateFieldNames = []string{FieldBirthDate, FieldResidence, FieldProfession, FieldPhoto, FieldMiddleName}

// MinorAge: persons younger than this (and without login) count as minors (guardian rules, no residence); the
// questions use the stricter AdultAge.
const MinorAge = 16

// Person is one family_persons row (all fields; privacy filtering is up to the caller).
type Person struct {
	ID            uuid.UUID
	UserID        *uuid.UUID // linked login account (nil: child, deceased, pet, not invited yet)
	Kind          string     // person | pet
	GivenName     string
	MiddleName    string
	ShowMiddle    bool // middle name is part of the display name (default off; it can still be asked for)
	Surname       string
	MaidenName    string
	Nickname      string // optional Spitzname ('' = none)
	ShowNickname  bool   // the display name uses the nickname instead of the given name (default off)
	Gender        string // m | f | x
	Residence     string
	Profession    string
	Species       string // pets
	Birth         *PDate // partial birth date (full, day/month or year only; see partialdate.go)
	Death         *PDate // partial death date
	Deceased      bool   // deceased flag (without known date) or Death != nil (completed by New)
	PhotoKey      string
	PrivateFields []string
	Excluded      bool // opt-out: never used in questions
	Confirmed     bool
	Source        string // manual | xlsx | demo
	CreatedBy     *uuid.UUID
	ClaimPending  bool // UserID claimed the person, not confirmed yet (visibility filter ignores the link)
}

// IsPet reports whether the record is a pet.
func (p *Person) IsPet() bool { return p.Kind == KindPet }

// IsPrivate reports whether a field (FieldBirthDate, …) is marked private.
func (p *Person) IsPrivate(field string) bool {
	for _, f := range p.PrivateFields {
		if f == field {
			return true
		}
	}
	return false
}

// DisplayName: "Given [Middle] Surname" (pets: given name only); the middle name only when ShowMiddle is set, the
// nickname instead of the given name when ShowNickname is set
// and it is not private.
func (p *Person) DisplayName() string {
	return DisplayName(p.Kind, p.ShownGivenName(), p.ShownMiddleName(), p.Surname)
}

// ShownGivenName: the first name as displayed – the nickname when ShowNickname is set (persons only), otherwise
// the given name.
func (p *Person) ShownGivenName() string {
	if p.NicknameShown() {
		return strings.TrimSpace(p.Nickname)
	}
	return p.GivenName
}

// NicknameShown: the display name uses the nickname (ShowNickname with a nickname, not a pet).
func (p *Person) NicknameShown() bool {
	return p.ShowNickname && !p.IsPet() && strings.TrimSpace(p.Nickname) != ""
}

// ShownMiddleName: the middle name if it is part of the display name, otherwise "".
func (p *Person) ShownMiddleName() string {
	if !p.ShowMiddle || p.IsPrivate(FieldMiddleName) {
		return ""
	}
	return p.MiddleName
}

// PublicMiddleName: the middle name if it may be used in questions (set and not private), otherwise "".
func (p *Person) PublicMiddleName() string {
	if p.IsPet() || p.IsPrivate(FieldMiddleName) {
		return ""
	}
	return strings.TrimSpace(p.MiddleName)
}

// DisplayName builds the display name from the name parts.
func DisplayName(kind, given, middle, surname string) string {
	if kind == KindPet {
		return strings.TrimSpace(given)
	}
	parts := []string{}
	for _, s := range []string{given, middle, surname} {
		if s = strings.TrimSpace(s); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " ")
}

// BirthAt: the birth date used for ages (full date, January 1 for a year-only date; nil: unknown or day/month).
func (p *Person) BirthAt() *time.Time { return approxOf(p.Birth) }

// DeathAt: the death date used for ages at death (full date, January 1 for a year-only date; nil otherwise).
func (p *Person) DeathAt() *time.Time { return approxOf(p.Death) }

// BirthLo / BirthHi / DeathLo / DeathHi: earliest / latest possible day (nil without a year) – plausibility checks.
func (p *Person) BirthLo() *time.Time { return approxOf(p.Birth) }
func (p *Person) BirthHi() *time.Time { return hiOf(p.Birth) }
func (p *Person) DeathLo() *time.Time { return approxOf(p.Death) }
func (p *Person) DeathHi() *time.Time { return hiOf(p.Death) }

// BirthdayKnown: day and month of the birth are known (full or day/month date) – birthday features.
func (p *Person) BirthdayKnown() bool { return p.Birth != nil && p.Birth.HasDayMonth() }

// Age in whole years at `at` (deceased: age at death if at is after the death). ok=false without a birth year
// (year-only dates count from January 1).
func (p *Person) Age(at time.Time) (int, bool) {
	b := p.BirthAt()
	if b == nil {
		return 0, false
	}
	end := at
	if d := p.DeathAt(); d != nil && d.Before(at) {
		end = *d
	}
	return YearsBetween(*b, end), true
}

// AgeToday: age the person has (or would have, if deceased) at `at`. ok=false without a birth year.
func (p *Person) AgeToday(at time.Time) (int, bool) {
	b := p.BirthAt()
	if b == nil {
		return 0, false
	}
	return YearsBetween(*b, at), true
}

// IsMinor: person (no pet) without login, alive, younger than MinorAge (unknown birth date: not a minor).
func (p *Person) IsMinor(at time.Time) bool {
	if p.IsPet() || p.UserID != nil || p.Deceased {
		return false
	}
	age, ok := p.AgeToday(at)
	return ok && age < MinorAge
}

// MonthsBetween: full months from a to b.
func MonthsBetween(a, b time.Time) int {
	m := (b.Year()-a.Year())*12 + int(b.Month()) - int(a.Month())
	if b.Day() < a.Day() {
		m--
	}
	return m
}

// YearsBetween: full years from a to b.
func YearsBetween(a, b time.Time) int {
	y := b.Year() - a.Year()
	if b.Month() < a.Month() || (b.Month() == a.Month() && b.Day() < a.Day()) {
		y--
	}
	return y
}

// Relation is one family_relations row.
type Relation struct {
	ID         uuid.UUID
	Kind       string // parent | partner | godparent | owner | sibling | friend | colleague | neighbor | boss
	A, B       uuid.UUID
	Status     string // partner: current | former
	Married    bool
	CivilDate  *time.Time
	ChurchDate *time.Time
	NoCivil    bool // partner: no civil wedding / not known
	NoChurch   bool // partner: no church wedding / not known
	Half       bool // sibling
	CreatedBy  *uuid.UUID
	Confirmed  bool
	DisputedBy *uuid.UUID
	ModPending bool // entered by a player, not moderated or confirmed by the other side yet
}

// Partner is a partner edge seen from one side.
type Partner struct {
	Other      uuid.UUID
	Married    bool
	Current    bool
	Civil      *time.Time
	Church     *time.Time
	NoCivil    bool // no civil wedding / not known (no date to ask for)
	NoChurch   bool // no church wedding / not known
	RelationID uuid.UUID
}

// Sibling: a sibling (via shared parents or an explicit edge).
type Sibling struct {
	ID   uuid.UUID
	Half bool
}

type sibEdge struct {
	other uuid.UUID
	half  bool
	rel   uuid.UUID // relation id = id of the virtual shared parent
}

// Graph is the immutable kinship graph of one tenant. Build it with New; derived results are memoized.
type Graph struct {
	Persons map[uuid.UUID]*Person
	byUser  map[uuid.UUID]*Person
	rels    []Relation

	parents    map[uuid.UUID][]uuid.UUID
	children   map[uuid.UUID][]uuid.UUID
	partners   map[uuid.UUID][]Partner
	siblings   map[uuid.UUID][]sibEdge
	godkids    map[uuid.UUID][]uuid.UUID
	godparents map[uuid.UUID][]uuid.UUID
	pets       map[uuid.UUID][]uuid.UUID
	owners     map[uuid.UUID][]uuid.UUID
	social     map[uuid.UUID][]Social
	marks      map[uuid.UUID]Mark // person → children completeness mark (completeness.go)

	version uint64

	memo     sync.Map // [2]uuid.UUID → kinResult
	ancMemo  sync.Map // uuid.UUID → map[uuid.UUID]int
	genOnce  sync.Once
	hhOnce   sync.Once
	hh       map[uuid.UUID]*Household // person → household (households.go)
	gens     map[uuid.UUID]int
	distMemo sync.Map // uuid.UUID → map[uuid.UUID]int
	bOnce    sync.Once
	bounds   map[uuid.UUID]BirthRange // bounds.go
}

// New builds a graph. Relations referencing unknown persons are ignored; relations that pets must not
// take part in (everything but owner→pet) are ignored as well.
func New(persons []Person, relations []Relation) *Graph { return NewWithMarks(persons, relations, nil) }

// NewWithMarks builds a graph with completeness marks (completeness.go); marks of unknown persons or pets and
// other aspects are ignored. The marks are part of Version.
func NewWithMarks(persons []Person, relations []Relation, marks []Mark) *Graph {
	g := &Graph{
		marks:      map[uuid.UUID]Mark{},
		Persons:    make(map[uuid.UUID]*Person, len(persons)),
		byUser:     map[uuid.UUID]*Person{},
		parents:    map[uuid.UUID][]uuid.UUID{},
		children:   map[uuid.UUID][]uuid.UUID{},
		partners:   map[uuid.UUID][]Partner{},
		siblings:   map[uuid.UUID][]sibEdge{},
		godkids:    map[uuid.UUID][]uuid.UUID{},
		godparents: map[uuid.UUID][]uuid.UUID{},
		pets:       map[uuid.UUID][]uuid.UUID{},
		owners:     map[uuid.UUID][]uuid.UUID{},
		social:     map[uuid.UUID][]Social{},
	}
	h := fnv.New64a()
	for i := range persons {
		p := persons[i]
		p.Deceased = p.Deceased || p.Death != nil
		if p.Kind == "" {
			p.Kind = KindPerson
		}
		g.Persons[p.ID] = &p
		if p.UserID != nil {
			g.byUser[*p.UserID] = &p
		}
	}
	// deterministic order for the version hash
	ids := make([]uuid.UUID, 0, len(g.Persons))
	for id := range g.Persons {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return lessID(ids[i], ids[j]) })
	for _, id := range ids {
		p := g.Persons[id]
		h.Write(id[:])
		h.Write([]byte(p.Kind + p.Gender))
	}
	rels := append([]Relation(nil), relations...)
	sort.Slice(rels, func(i, j int) bool { return lessID(rels[i].ID, rels[j].ID) })
	for _, r := range rels {
		a, b := g.Persons[r.A], g.Persons[r.B]
		if a == nil || b == nil || r.A == r.B {
			continue
		}
		if r.Kind == RelOwner {
			if a.IsPet() || !b.IsPet() {
				continue
			}
		} else if a.IsPet() || b.IsPet() {
			continue
		}
		g.rels = append(g.rels, r)
		h.Write(r.ID[:])
		h.Write(r.A[:])
		h.Write(r.B[:])
		h.Write([]byte(r.Kind + r.Status))
		if r.Married {
			h.Write([]byte{1})
		}
		if r.Half {
			h.Write([]byte{2})
		}
		switch r.Kind {
		case RelParent:
			g.parents[r.B] = append(g.parents[r.B], r.A)
			g.children[r.A] = append(g.children[r.A], r.B)
		case RelPartner:
			cur := r.Status != StatusFormer
			g.partners[r.A] = append(g.partners[r.A], Partner{Other: r.B, Married: r.Married, Current: cur, Civil: r.CivilDate, Church: r.ChurchDate, NoCivil: r.NoCivil, NoChurch: r.NoChurch, RelationID: r.ID})
			g.partners[r.B] = append(g.partners[r.B], Partner{Other: r.A, Married: r.Married, Current: cur, Civil: r.CivilDate, Church: r.ChurchDate, NoCivil: r.NoCivil, NoChurch: r.NoChurch, RelationID: r.ID})
		case RelGodparent:
			g.godkids[r.A] = append(g.godkids[r.A], r.B)
			g.godparents[r.B] = append(g.godparents[r.B], r.A)
		case RelOwner:
			g.pets[r.A] = append(g.pets[r.A], r.B)
			g.owners[r.B] = append(g.owners[r.B], r.A)
		case RelSibling:
			g.siblings[r.A] = append(g.siblings[r.A], sibEdge{other: r.B, half: r.Half, rel: r.ID})
			g.siblings[r.B] = append(g.siblings[r.B], sibEdge{other: r.A, half: r.Half, rel: r.ID})
		case RelFriend, RelColleague, RelNeighbor, RelBoss:
			// b's view of a boss edge: a is b's boss; a's view: b is the employee
			g.social[r.A] = append(g.social[r.A], Social{Other: r.B, Kind: r.Kind, RelationID: r.ID})
			g.social[r.B] = append(g.social[r.B], Social{Other: r.A, Kind: r.Kind, Boss: r.Kind == RelBoss, RelationID: r.ID})
		}
	}
	ms := make([]Mark, 0, len(marks))
	for _, m := range marks {
		if p := g.Persons[m.PersonID]; p != nil && !p.IsPet() && m.Aspect == AspectChildren {
			ms = append(ms, m)
		}
	}
	sort.Slice(ms, func(i, j int) bool { return lessID(ms[i].PersonID, ms[j].PersonID) })
	for _, m := range ms {
		m.ChildIDs = append([]uuid.UUID(nil), m.ChildIDs...)
		sort.Slice(m.ChildIDs, func(i, j int) bool { return lessID(m.ChildIDs[i], m.ChildIDs[j]) })
		g.marks[m.PersonID] = m
		h.Write([]byte("complete:" + m.Aspect))
		h.Write(m.PersonID[:])
		for _, c := range m.ChildIDs {
			h.Write(c[:])
		}
	}
	g.version = h.Sum64()
	return g
}

func lessID(a, b uuid.UUID) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// Version: hash of all persons and edges (cache fingerprint).
func (g *Graph) Version() uint64 { return g.version }

// Person returns the person with that id (nil if unknown).
func (g *Graph) Person(id uuid.UUID) *Person { return g.Persons[id] }

// PersonByUser returns the person linked to a login account (nil if none).
func (g *Graph) PersonByUser(userID uuid.UUID) *Person { return g.byUser[userID] }

// Relations: all (valid) edges of the graph.
func (g *Graph) Relations() []Relation { return g.rels }

// RelationsOf: all edges touching the person.
func (g *Graph) RelationsOf(id uuid.UUID) []Relation {
	var out []Relation
	for _, r := range g.rels {
		if r.A == id || r.B == id {
			out = append(out, r)
		}
	}
	return out
}

// Parents: stored parents of a person (≤ 2).
func (g *Graph) Parents(id uuid.UUID) []uuid.UUID { return g.parents[id] }

// Children: stored children.
func (g *Graph) Children(id uuid.UUID) []uuid.UUID { return g.children[id] }

// Partners: all partner edges (current and former).
func (g *Graph) Partners(id uuid.UUID) []Partner { return g.partners[id] }

// CurrentPartners: partners with status current.
func (g *Graph) CurrentPartners(id uuid.UUID) []Partner {
	var out []Partner
	for _, p := range g.partners[id] {
		if p.Current {
			out = append(out, p)
		}
	}
	return out
}

// Godparents of a person.
func (g *Graph) Godparents(id uuid.UUID) []uuid.UUID { return g.godparents[id] }

// Godchildren of a person.
func (g *Graph) Godchildren(id uuid.UUID) []uuid.UUID { return g.godkids[id] }

// Pets owned by a person.
func (g *Graph) Pets(id uuid.UUID) []uuid.UUID { return g.pets[id] }

// Owners of a pet.
func (g *Graph) Owners(id uuid.UUID) []uuid.UUID { return g.owners[id] }

// SocialOf: all social edges of a person (friends, colleagues, neighbours, bosses, employees).
func (g *Graph) SocialOf(id uuid.UUID) []Social { return g.social[id] }

// socialIDs: the other persons of the person's social edges of one kind (boss edges: bosses=true → the
// person's bosses, false → the person's employees).
func (g *Graph) socialIDs(id uuid.UUID, kind string, bosses bool) []uuid.UUID {
	var out []uuid.UUID
	for _, s := range g.social[id] {
		if s.Kind == kind && (kind != RelBoss || s.Boss == bosses) {
			out = append(out, s.Other)
		}
	}
	return out
}

// Friends of a person (direct friend edges only – no inference).
func (g *Graph) Friends(id uuid.UUID) []uuid.UUID { return g.socialIDs(id, RelFriend, false) }

// Colleagues of a person.
func (g *Graph) Colleagues(id uuid.UUID) []uuid.UUID { return g.socialIDs(id, RelColleague, false) }

// Neighbors of a person.
func (g *Graph) Neighbors(id uuid.UUID) []uuid.UUID { return g.socialIDs(id, RelNeighbor, false) }

// Bosses: the persons who are the person's boss.
func (g *Graph) Bosses(id uuid.UUID) []uuid.UUID { return g.socialIDs(id, RelBoss, true) }

// Employees: the persons whose boss the person is.
func (g *Graph) Employees(id uuid.UUID) []uuid.UUID { return g.socialIDs(id, RelBoss, false) }

// SocialKinship: b's social role relative to a as a direct Kinship (DirectFriend, …, DirectBoss = b is a's boss,
// DirectEmployee = b works for a), for labels only – social roles are never part of Kinship/KinshipAll.
// Several edges (e.g. friend and neighbour) are returned in a stable order: boss, employee, colleague, friend, neighbour.
func (g *Graph) SocialKinship(a, b uuid.UUID) []Kinship {
	var out []Kinship
	for _, s := range g.social[a] {
		if s.Other == b {
			out = append(out, SocialDirect(s))
		}
	}
	rank := map[string]int{DirectBoss: 0, DirectEmployee: 1, DirectColleague: 2, DirectFriend: 3, DirectNeighbor: 4}
	sort.SliceStable(out, func(i, j int) bool { return rank[out[i].Direct] < rank[out[j].Direct] })
	return out
}

// SocialDirect: the direct Kinship of a social edge seen from one side.
func SocialDirect(s Social) Kinship {
	switch s.Kind {
	case RelFriend:
		return Kinship{Direct: DirectFriend, Steps: 1}
	case RelColleague:
		return Kinship{Direct: DirectColleague, Steps: 1}
	case RelNeighbor:
		return Kinship{Direct: DirectNeighbor, Steps: 1}
	case RelBoss:
		if s.Boss {
			return Kinship{Direct: DirectBoss, Steps: 1}
		}
		return Kinship{Direct: DirectEmployee, Steps: 1}
	}
	return Kinship{}
}

// SocialLabelOf: label(s) of b's social role(s) relative to a, joined with " / " ("" if none).
func (g *Graph) SocialLabelOf(a, b uuid.UUID, lang string) string {
	var parts []string
	for _, k := range g.SocialKinship(a, b) {
		if l := g.Label(k, lang, g.Persons[b]); l != "" {
			parts = append(parts, l)
		}
	}
	return strings.Join(parts, " / ")
}

// Siblings: full and half siblings via shared stored parents plus explicit sibling edges, sorted by id.
// Half = exactly one shared parent and both have two known (different) parents, or an explicit half edge.
func (g *Graph) Siblings(id uuid.UUID) []Sibling {
	seen := map[uuid.UUID]bool{id: true}
	var out []Sibling
	myParents := g.parents[id]
	for _, p := range myParents {
		for _, c := range g.children[p] {
			if seen[c] {
				continue
			}
			seen[c] = true
			shared := countShared(myParents, g.parents[c])
			half := shared == 1 && len(myParents) == 2 && len(g.parents[c]) == 2
			out = append(out, Sibling{ID: c, Half: half})
		}
	}
	for _, s := range g.siblings[id] {
		if seen[s.other] {
			continue
		}
		seen[s.other] = true
		out = append(out, Sibling{ID: s.other, Half: s.half})
	}
	sort.Slice(out, func(i, j int) bool { return lessID(out[i].ID, out[j].ID) })
	return out
}

func countShared(a, b []uuid.UUID) int {
	n := 0
	for _, x := range a {
		for _, y := range b {
			if x == y {
				n++
			}
		}
	}
	return n
}

// Grandchildren: children of children (deduplicated).
func (g *Graph) Grandchildren(id uuid.UUID) []uuid.UUID {
	seen := map[uuid.UUID]bool{}
	var out []uuid.UUID
	for _, c := range g.children[id] {
		for _, gc := range g.children[c] {
			if !seen[gc] {
				seen[gc] = true
				out = append(out, gc)
			}
		}
	}
	return out
}

// Grandparents: parents of parents (deduplicated).
func (g *Graph) Grandparents(id uuid.UUID) []uuid.UUID {
	seen := map[uuid.UUID]bool{}
	var out []uuid.UUID
	for _, p := range g.parents[id] {
		for _, gp := range g.parents[p] {
			if !seen[gp] {
				seen[gp] = true
				out = append(out, gp)
			}
		}
	}
	return out
}

// Cousins of the given degree (1 = first cousins): persons whose blood kinship to id is
// (degree+1 up, degree+1 down). Sorted by id.
func (g *Graph) Cousins(id uuid.UUID, degree int) []uuid.UUID {
	if degree < 1 {
		return nil
	}
	var out []uuid.UUID
	for oid, p := range g.Persons {
		if oid == id || p.IsPet() {
			continue
		}
		k, ok := g.Kinship(id, oid)
		if ok && k.IsBlood() && k.Up == degree+1 && k.Down == degree+1 {
			out = append(out, oid)
		}
	}
	sort.Slice(out, func(i, j int) bool { return lessID(out[i], out[j]) })
	return out
}
