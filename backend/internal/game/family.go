package game

import (
	"encoding/binary"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/store"
)

// ---- Family edition: directory of persons ----
//
// In family tenants the question subjects are family_persons (not users). The directory holds one DirEntry per
// person (ID = person id); pets are kept outside of Directory.Users (they are never people answers, distractors
// or subjects of people templates) and only reachable via Get and the pet templates' pool. Private fields are
// blanked here once, so no template or reveal can leak them: private photo → PhotoKey nil, private birth date
// → famPerson.birth nil, private residence/profession → "".

// Editions (tenants.edition).
const (
	EditionCompany = store.EditionCompany
	EditionFamily  = store.EditionFamily
)

// famIndex: family facts of a family directory.
type famIndex struct {
	g       *family.Graph
	persons map[uuid.UUID]*famPerson // all persons and pets (incl. excluded)
	pets    []*store.DirEntry        // non-excluded pets with at least one non-excluded owner
	now     time.Time

	residences  []string  // public residences (not minors), unique case-insensitively
	professions []string  // public professions
	birthNames  []string  // surnames + maiden names (for maiden name distractors)
	firstNames  []famName // public middle names + given names (for middle name distractors)
	nicknames   []famName // distinct nicknames of visible persons (nickname questions), each with its first holder
	petNames    []string
	// households (family.Household) with a surname and at least one visible member: one entry per household
	hhLabels   []string             // visible households' labels ("Brandt", "Brandt (Bernd)" when the surname repeats)
	hhLabel    map[uuid.UUID]string // household id → its label (missing: no name or ambiguous with an invisible head)
	comp       map[uuid.UUID]int    // connected family part (parent/partner/sibling edges) per person
	compMaxGen map[int]int          // youngest generation index per part
}

// famName: a given or middle name of a person (middle name distractors; the person explains a wrong pick).
type famName struct {
	name   string
	id     uuid.UUID
	gender string
	middle bool
}

// famPerson: one person/pet with privacy-filtered fields.
type famPerson struct {
	p     *family.Person
	entry *store.DirEntry
	// bdate: the public partial birth date (nil if unknown or private). birth: the date used for ages and age
	// comparisons – the full date or January 1 of a year-only date (nil if unknown, private or day/month only).
	// Birthday features use birthday(), exact-date features birthFull().
	bdate      *family.PDate
	birth      *time.Time
	residence  string // "" if unknown, private or minor
	profession string // "" if unknown or private
	minor      bool
	gen        int
	genOK      bool
}

func (fp *famPerson) deceased() bool { return fp.p.Deceased }

// birthFull: the public birth date if it is known completely (nil otherwise).
func (fp *famPerson) birthFull() *time.Time {
	if fp.bdate == nil || !fp.bdate.IsFull() {
		return nil
	}
	t, _ := fp.bdate.Time()
	return &t
}

// birthYearOnly: the public birth date is known only by its year.
func (fp *famPerson) birthYearOnly() bool {
	return fp.bdate != nil && fp.bdate.Precision() == family.PrecisionYear
}

// birthday: day and month of the public birth date (full or day/month; year-only → ok=false). The returned time
// carries the real year if known, else the leap year 2000 (only Month/Day are meaningful).
func (fp *famPerson) birthday() (time.Time, bool) {
	if fp.bdate == nil || !fp.bdate.HasDayMonth() {
		return time.Time{}, false
	}
	y := fp.bdate.Year
	if y == 0 {
		y = 2000
	}
	return time.Date(y, fp.bdate.Month, fp.bdate.Day, 0, 0, 0, 0, time.UTC), true
}

// bornBefore: fp was certainly born before fx (both years known; a year-only date in the same year as the other
// date is undecidable → false).
func (fp *famPerson) bornBefore(fx *famPerson) bool {
	if fp.bdate == nil || fx.bdate == nil || family.DateOrderUnknown(fp.bdate, fx.bdate) {
		return false
	}
	hi, _ := fp.bdate.Hi()
	lo, _ := fx.bdate.Lo()
	return hi.Before(lo)
}

// birthName: surname at birth (maiden name if set, otherwise the surname).
func (fp *famPerson) birthName() string {
	if fp.p.MaidenName != "" {
		return fp.p.MaidenName
	}
	return fp.p.Surname
}

// NewFamilyDirectory builds the directory of a family tenant from its kinship graph.
func NewFamilyDirectory(g *family.Graph) *Directory {
	return newFamilyDirectoryAt(g, time.Now(), nil)
}

// newFamilyDirectoryAt builds the directory; hide (optional, visibility filter): persons treated like excluded ones
// – never subjects, answers, distractors or names in questions, while facts are still computed on the full graph.
func newFamilyDirectoryAt(g *family.Graph, now time.Time, hide func(uuid.UUID) bool) *Directory {
	ids := make([]uuid.UUID, 0, len(g.Persons))
	for id := range g.Persons {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
	var entries []store.DirEntry
	var pets []*family.Person
	for _, id := range ids {
		p := g.Persons[id]
		if p.IsPet() {
			pets = append(pets, p)
			continue
		}
		e := famEntry(p)
		if hide != nil && hide(id) {
			e.Excluded = true
		}
		entries = append(entries, e)
	}
	d := NewDirectory(entries)
	fi := &famIndex{g: g, persons: map[uuid.UUID]*famPerson{}, now: now}
	d.fam = fi
	d.self = map[uuid.UUID]uuid.UUID{}
	for _, e := range d.all {
		fp := newFamPerson(g.Persons[e.ID], e, now)
		fp.gen, fp.genOK = g.Generation(e.ID)
		fi.persons[e.ID] = fp
	}
	for _, p := range pets {
		e := famEntry(p)
		pe := &e
		fi.persons[p.ID] = newFamPerson(p, pe, now)
		d.all[p.ID] = pe
		if p.Excluded || (hide != nil && hide(p.ID)) {
			continue
		}
		hasOwner := false
		for _, o := range g.Owners(p.ID) {
			if d.byID[o] != nil {
				hasOwner = true
			}
		}
		if hasOwner {
			d.byID[p.ID] = pe
			fi.pets = append(fi.pets, pe)
		}
	}
	for _, p := range g.Persons {
		if p.UserID != nil && !p.IsPet() {
			d.self[*p.UserID] = p.ID
		}
	}
	seenRes, seenProf, seenName, seenPet := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	add := func(list *[]string, seen map[string]bool, v string) {
		if v = strings.TrimSpace(v); v != "" && !seen[strings.ToLower(v)] {
			seen[strings.ToLower(v)] = true
			*list = append(*list, v)
		}
	}
	for _, e := range d.Users {
		fp := fi.persons[e.ID]
		add(&fi.residences, seenRes, fp.residence)
		add(&fi.professions, seenProf, fp.profession)
		add(&fi.birthNames, seenName, fp.p.Surname)
		add(&fi.birthNames, seenName, fp.p.MaidenName)
	}
	fi.firstNames = famFirstNames(d.Users, fi.persons)
	fi.nicknames = famNicknames(d.Users, fi.persons)
	// household labels: the surname, plus the head's given name when several visible households share it (only
	// with a visible head – an invisible person's name must not show up)
	fi.hhLabel = map[uuid.UUID]string{}
	var visHH []*family.Household
	count := map[string]int{}
	for _, h := range g.Households() {
		sn := strings.TrimSpace(h.Surname)
		if sn == "" {
			continue
		}
		for _, m := range h.Members {
			if d.byID[m] != nil {
				visHH = append(visHH, h)
				count[strings.ToLower(sn)]++
				break
			}
		}
	}
	for _, h := range visHH {
		label := strings.TrimSpace(h.Surname)
		if count[strings.ToLower(label)] > 1 {
			head := g.Person(h.Head)
			if d.byID[h.Head] == nil || head == nil || strings.TrimSpace(head.ShownGivenName()) == "" {
				continue
			}
			label += " (" + strings.TrimSpace(head.ShownGivenName()) + ")"
		}
		fi.hhLabel[h.ID] = label
		fi.hhLabels = append(fi.hhLabels, label)
	}
	for _, e := range fi.pets {
		add(&fi.petNames, seenPet, e.Name)
	}
	fi.components()
	// cache fingerprint: persons/edges of the graph (distances depend on them, not on the org tree)
	h := fnv.New64a()
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], d.tree.fp)
	h.Write(buf[:])
	binary.LittleEndian.PutUint64(buf[:], g.Version())
	h.Write(buf[:])
	d.tree.fp = h.Sum64()
	d.facetTotal = [numFacets]int{}
	d.similarSpelling = nil
	d.countFacets()
	return d
}

// famFirstNames: distinct (case-insensitive) public middle names, then given names of persons without a public
// middle name (so a wrongly picked person can be explained unambiguously), each with its first holder.
func famFirstNames(users []*store.DirEntry, persons map[uuid.UUID]*famPerson) []famName {
	var out []famName
	seen := map[string]bool{}
	for _, middle := range []bool{true, false} {
		for _, e := range users {
			fp := persons[e.ID]
			if fp == nil || fp.p.IsPet() {
				continue
			}
			v := fp.p.PublicMiddleName()
			if !middle {
				if v != "" {
					continue
				}
				v = strings.TrimSpace(fp.p.GivenName)
			}
			if v == "" || seen[strings.ToLower(v)] {
				continue
			}
			seen[strings.ToLower(v)] = true
			out = append(out, famName{name: v, id: e.ID, gender: fp.p.Gender, middle: middle})
		}
	}
	return out
}

// famNicknames: distinct (case-insensitive) nicknames of the given persons, each with its first holder.
func famNicknames(users []*store.DirEntry, persons map[uuid.UUID]*famPerson) []famName {
	var out []famName
	seen := map[string]bool{}
	for _, e := range users {
		fp := persons[e.ID]
		if fp == nil || fp.p.IsPet() {
			continue
		}
		v := strings.TrimSpace(fp.p.Nickname)
		if v == "" || seen[strings.ToLower(v)] {
			continue
		}
		seen[strings.ToLower(v)] = true
		out = append(out, famName{name: v, id: e.ID, gender: fp.p.Gender})
	}
	return out
}

// realGivenNames: given names of visible persons whose display name shows their given name (not the nickname –
// their real name is itself a question), distinct case-insensitively, each with its first holder (fam_real_name).
func (d *Directory) realGivenNames() []famName {
	var out []famName
	seen := map[string]bool{}
	for _, e := range d.Users {
		fp := d.fp(e.ID)
		if fp == nil || fp.p.IsPet() || fp.p.NicknameShown() {
			continue
		}
		v := strings.TrimSpace(fp.p.GivenName)
		if v == "" || seen[strings.ToLower(v)] {
			continue
		}
		seen[strings.ToLower(v)] = true
		out = append(out, famName{name: v, id: e.ID, gender: fp.p.Gender})
	}
	return out
}

// nameOptions: correct name (referencing the subject) + 3 distinct names from names (never the subject's own, the
// player's or invisible holders, nor anything in avoid), names of the subject's gender first, then any. Every option
// references its holder, so a wrong pick gets a "your pick" explanation. nil if there are not enough names.
func (b *builder) nameOptions(fp *famPerson, correct string, names []famName, avoid ...string) []store.PayloadOption {
	sid := fp.p.ID
	used := map[string]bool{strings.ToLower(correct): true}
	for _, a := range avoid {
		used[strings.ToLower(strings.TrimSpace(a))] = true
	}
	opts := []store.PayloadOption{{De: correct, En: correct, Ref: &sid}}
	g := fp.p.Gender
	for _, sameGender := range []bool{true, false} {
		for _, i := range b.rng.Perm(len(names)) {
			n := names[i]
			if len(opts) == 4 {
				return opts
			}
			if n.id == sid || n.id == b.player || !b.d.visible(n.id) || used[strings.ToLower(n.name)] {
				continue
			}
			if sameGender && g != family.GenderNeutral && g != "" && n.gender != g {
				continue
			}
			used[strings.ToLower(n.name)] = true
			id := n.id
			opts = append(opts, store.PayloadOption{De: n.name, En: n.name, Ref: &id})
		}
	}
	if len(opts) < 4 {
		return nil
	}
	return opts
}

// middleNameOptions: correct middle name + 3 other middle/given names of the family (middle names first, same
// gender if known, never the subject's own given names). Every option references its holder (the subject for
// the correct one), so a wrong pick gets a "your pick" explanation. nil if there are not enough names.
func (b *builder) middleNameOptions(fp *famPerson) []store.PayloadOption {
	correct := fp.p.PublicMiddleName()
	if correct == "" {
		return nil
	}
	sid := fp.p.ID
	used := map[string]bool{strings.ToLower(correct): true, strings.ToLower(strings.TrimSpace(fp.p.GivenName)): true}
	for _, w := range strings.Fields(fp.p.GivenName) {
		used[strings.ToLower(w)] = true
	}
	opts := []store.PayloadOption{{De: correct, En: correct, Ref: &sid}}
	g := fp.p.Gender
	names := b.d.fam.firstNames
	for _, middle := range []bool{true, false} {
		for _, i := range b.rng.Perm(len(names)) {
			n := names[i]
			if len(opts) == 4 {
				return opts
			}
			if n.middle != middle || n.id == sid || n.id == b.player || !b.d.visible(n.id) || used[strings.ToLower(n.name)] {
				continue
			}
			if g != family.GenderNeutral && g != "" && n.gender != g && n.gender != family.GenderNeutral && n.gender != "" {
				continue // implausible: name of the other gender
			}
			used[strings.ToLower(n.name)] = true
			id := n.id
			opts = append(opts, store.PayloadOption{De: n.name, En: n.name, Ref: &id})
		}
	}
	if len(opts) < 4 {
		return nil
	}
	return opts
}

func famEntry(p *family.Person) store.DirEntry {
	e := store.DirEntry{ID: p.ID, Name: p.DisplayName(), Excluded: p.Excluded, Gender: p.Gender}
	if g := p.ShownGivenName(); g != "" { // as displayed (nickname with ShowNickname)
		e.GivenName = &g
	}
	if p.Surname != "" {
		s := p.Surname
		e.Surname = &s
	}
	if p.PhotoKey != "" && !p.IsPrivate(family.FieldPhoto) {
		k := p.PhotoKey
		e.PhotoKey = &k
	}
	return e
}

func newFamPerson(p *family.Person, e *store.DirEntry, now time.Time) *famPerson {
	fp := &famPerson{p: p, entry: e, minor: isMinor(p, now)}
	if p.Birth != nil && !p.IsPrivate(family.FieldBirthDate) {
		fp.bdate, fp.birth = p.Birth, p.BirthAt()
	}
	if !p.IsPrivate(family.FieldResidence) && !fp.minor && !p.IsPet() {
		fp.residence = strings.TrimSpace(p.Residence)
	}
	if !p.IsPrivate(family.FieldProfession) && !p.IsPet() {
		fp.profession = strings.TrimSpace(p.Profession)
	}
	return fp
}

// MinorAgeQuestions: persons younger than this are never asked about their residence (user decision: "minors
// never with residence") – stricter than family.MinorAge (guardian rules), independent of a login. Same threshold
// as the implicit children completeness (family.AdultAge).
const MinorAgeQuestions = family.AdultAge

func isMinor(p *family.Person, now time.Time) bool {
	if p.IsPet() || p.Deceased {
		return false
	}
	age, ok := p.AgeToday(now)
	return ok && age < MinorAgeQuestions
}

// IsFamily: directory of a family tenant?
func (d *Directory) IsFamily() bool { return d != nil && d.fam != nil }

// SeenEquivalents marks count questions as seen for people with the same answer: siblings share their siblings
// and cousins, co-parents share their children and grandchildren. Otherwise a player with six siblings in the
// family gets "Wie viele Geschwister hat …?" six times – effectively the same question. seen: "template|subject".
func (d *Directory) SeenEquivalents(seen map[string]bool) {
	if !d.IsFamily() {
		return
	}
	var add []string
	for k := range seen {
		tmpl, sid, ok := strings.Cut(k, "|")
		if !ok {
			continue
		}
		id, err := uuid.Parse(sid)
		if err != nil {
			continue
		}
		switch tmpl {
		case "fam_count_siblings", "fam_count_cousins":
			for _, s := range d.siblings(id) {
				add = append(add, tmpl+"|"+s.String())
			}
		case "fam_count_children", "fam_count_grandchildren":
			for _, c := range d.fam.g.Children(id) {
				for _, p := range d.fam.g.Parents(c) {
					if p != id {
						add = append(add, tmpl+"|"+p.String())
					}
				}
			}
		}
	}
	for _, k := range add {
		seen[k] = true
	}
}

// Edition of the directory's tenant.
func (d *Directory) Edition() string {
	if d.IsFamily() {
		return EditionFamily
	}
	return EditionCompany
}

// Family returns the kinship graph (nil for company tenants).
func (d *Directory) Family() *family.Graph {
	if d.fam == nil {
		return nil
	}
	return d.fam.g
}

// PlayerID maps a user id to the player's person id in family tenants (unchanged for company tenants and
// users without a linked person).
func (d *Directory) PlayerID(userID uuid.UUID) uuid.UUID {
	if d != nil {
		if p, ok := d.self[userID]; ok {
			return p
		}
	}
	return userID
}

// fp: family facts of an entry (nil outside family directories).
func (d *Directory) fp(id uuid.UUID) *famPerson {
	if d.fam == nil {
		return nil
	}
	return d.fam.persons[id]
}

// visible: person/pet may appear in questions (not excluded, known).
func (d *Directory) visible(id uuid.UUID) bool { return d.byID[id] != nil }

// visibleAll: every id is visible (counts/proof lists must be complete, otherwise the template is skipped).
func (d *Directory) visibleAll(ids []uuid.UUID) bool {
	for _, id := range ids {
		if !d.visible(id) {
			return false
		}
	}
	return true
}

func (d *Directory) entries(ids []uuid.UUID) []*store.DirEntry {
	out := make([]*store.DirEntry, 0, len(ids))
	for _, id := range ids {
		if e := d.byID[id]; e != nil {
			out = append(out, e)
		}
	}
	return out
}

// label: kinship label of b relative to a ("" if unrelated).
func (d *Directory) label(a, b uuid.UUID, lang string) string {
	return d.fam.g.LabelOf(a, b, lang)
}

// relation: "Tante von Lena Weber" / "Lena Weber's aunt" (b relative to a; empty if unrelated).
func (d *Directory) relation(a, b uuid.UUID) (string, string) {
	if a == b || d.fam == nil {
		return "", ""
	}
	de, en := d.label(a, b, "de"), d.label(a, b, "en")
	if de == "" { // not related: a direct social edge ("Freund von Rupert Pickleton", "Rupert Pickleton's boss")
		de, en = d.fam.g.SocialLabelOf(a, b, "de"), d.fam.g.SocialLabelOf(a, b, "en")
	}
	an := d.famName(a)
	if de == "" || an == "" {
		return "", ""
	}
	return de + " von " + an, an + "'s " + en
}

// relationWith: like relation, but names the asked relationship (primary label, e.g. "Patenonkel" or a social
// edge) first – a kinship label alone ("Onkel von Lena Weber") would hide what the question asked about.
// "Patenonkel und Onkel von Lena Weber" / "Lena Weber's godfather and uncle".
func (d *Directory) relationWith(a, b uuid.UUID, primaryDe, primaryEn string) (string, string) {
	if primaryDe == "" {
		return d.relation(a, b)
	}
	an := d.famName(a)
	if a == b || d.fam == nil || an == "" {
		return "", ""
	}
	de, en := primaryDe, primaryEn
	if kde := d.label(a, b, "de"); kde != "" && !strings.Contains(strings.ToLower(kde), strings.ToLower(primaryDe)) {
		de, en = primaryDe+" und "+kde, primaryEn+" and "+d.label(a, b, "en")
	}
	return de + " von " + an, an + "'s " + en
}

// famName: display name of a family person – also for persons outside the player's directory (e.g. the
// player's own person or excluded ones), which can still be the subject of an answered question.
func (d *Directory) famName(id uuid.UUID) string {
	if e := d.all[id]; e != nil {
		return e.Name
	}
	if p := d.fp(id); p != nil && p.entry != nil {
		return p.entry.Name
	}
	return ""
}

// siblings: all visible siblings (full, half and explicit edges).
func (d *Directory) siblings(id uuid.UUID) []uuid.UUID {
	var out []uuid.UUID
	for _, s := range d.fam.g.Siblings(id) {
		out = append(out, s.ID)
	}
	return out
}

// cousins: first cousins (children of the parents' siblings, incl. half).
func (d *Directory) cousins(id uuid.UUID) []uuid.UUID {
	g := d.fam.g
	seen := map[uuid.UUID]bool{id: true}
	for _, s := range d.siblings(id) {
		seen[s] = true
	}
	var out []uuid.UUID
	for _, p := range g.Parents(id) {
		for _, aunt := range d.siblings(p) {
			for _, c := range g.Children(aunt) {
				if !seen[c] {
					seen[c] = true
					out = append(out, c)
				}
			}
		}
	}
	return out
}

// partnersOf: partner edges to visible persons.
func (d *Directory) partnersOf(id uuid.UUID, keep func(family.Partner) bool) []family.Partner {
	var out []family.Partner
	for _, p := range d.fam.g.Partners(id) {
		if d.visible(p.Other) && (keep == nil || keep(p)) {
			out = append(out, p)
		}
	}
	return out
}

// branchOf: grandparents (or parents, if no grandparents are known) – "same branch" = shared entry.
func (d *Directory) branchOf(id uuid.UUID) []uuid.UUID {
	if gp := d.fam.g.Grandparents(id); len(gp) > 0 {
		return gp
	}
	return d.fam.g.Parents(id)
}

func shareAny(a, b []uuid.UUID) bool {
	for _, x := range a {
		for _, y := range b {
			if x == y {
				return true
			}
		}
	}
	return false
}

// famSimilarPool: easily confused relatives for higher tiers (most similar first): same generation +1, same
// branch (shared grandparent) +0.6, same surname or maiden name +0.6, same residence +0.2, same gender +0.3
// (only when the question implies a gender).
func (b *builder) famSimilarPool(e *store.DirEntry, from []*store.DirEntry, gender bool) []*store.DirEntry {
	ref := b.d.fp(e.ID)
	if ref == nil {
		return nil
	}
	refBranch := b.d.branchOf(e.ID)
	type scored struct {
		e *store.DirEntry
		s float64
	}
	var cands []scored
	for _, x := range from {
		fx := b.d.fp(x.ID)
		if x.ID == e.ID || fx == nil {
			continue
		}
		sc := 0.0
		if ref.genOK && fx.genOK && ref.gen == fx.gen {
			sc += 1
		}
		if shareAny(refBranch, b.d.branchOf(x.ID)) {
			sc += 0.6
		}
		if n := strings.ToLower(ref.p.Surname); n != "" && (n == strings.ToLower(fx.p.Surname) || n == strings.ToLower(fx.p.MaidenName)) {
			sc += 0.6
		} else if m := strings.ToLower(ref.p.MaidenName); m != "" && (m == strings.ToLower(fx.p.Surname) || m == strings.ToLower(fx.p.MaidenName)) {
			sc += 0.6
		}
		if ref.residence != "" && strings.EqualFold(ref.residence, fx.residence) {
			sc += 0.2
		}
		if gender && ref.p.Gender == fx.p.Gender {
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

// famPick picks n person distractors for correct: never excluded persons, pets, the player or persons
// rejected by skip. Preferably the same generation as correct (and the same gender if gender=true), at higher
// tiers from the same branch (famSimilarPool). Returns [correct, d1, …] or nil.
func (b *builder) famPick(correct *store.DirEntry, n int, gender bool, skip func(*famPerson) bool) []*store.DirEntry {
	ref := b.d.fp(correct.ID)
	var pool []*store.DirEntry
	for _, x := range b.d.Users {
		if x.ID == correct.ID || x.ID == b.player {
			continue
		}
		if fx := b.d.fp(x.ID); fx == nil || (skip != nil && skip(fx)) {
			continue
		}
		pool = append(pool, x)
	}
	narrow := func(keep func(*famPerson) bool) {
		var out []*store.DirEntry
		for _, x := range pool {
			if keep(b.d.fp(x.ID)) {
				out = append(out, x)
			}
		}
		if len(out) >= n {
			pool = out
		}
	}
	if gender && ref != nil && ref.p.Gender != family.GenderNeutral {
		narrow(func(fx *famPerson) bool { return fx.p.Gender == ref.p.Gender })
	}
	// about the same age (public birth dates): the tightest band that still leaves enough people
	if ref != nil && ref.birth != nil {
		for _, years := range []float64{5, 10, 20} {
			before := len(pool)
			narrow(func(fx *famPerson) bool {
				return fx.birth != nil && math.Abs(fx.birth.Sub(*ref.birth).Hours()/24/365.25) <= years
			})
			if len(pool) < before || len(pool) <= n {
				break
			}
		}
	}
	// no public birth date: about the same age by the photo (Gesichts-Match age bracket, ±1 bracket)
	if ref != nil && ref.birth == nil && correct.Traits != nil && ageIndex(correct.Traits.AgeBracket) >= 0 {
		narrow(func(fx *famPerson) bool { return traitSimilarity(correct, fx.entry) > 0 })
	}
	if ref != nil && ref.genOK {
		narrow(func(fx *famPerson) bool { return fx.genOK && fx.gen == ref.gen })
	}
	if len(pool) < n {
		return nil
	}
	return b.pickPeople(correct, b.famSimilarPool(correct, pool, gender), n, pool...)
}

// ---- Family reveal ----

// famReveal: business card of a person or pet (privacy-filtered).
func famReveal(d *Directory, id uuid.UUID) *store.Reveal {
	fp := d.fp(id)
	if fp == nil {
		return nil
	}
	e := fp.entry
	pid := id
	r := &store.Reveal{Name: e.Name, Image: photo(e), PersonID: &pid}
	if fp.bdate != nil {
		r.BirthDate, r.BirthPrecision = fp.bdate.String(), string(fp.bdate.Precision())
		if fp.bdate.HasYear() {
			r.Born = strconv.Itoa(fp.bdate.Year)
		}
		if full := fp.birthFull(); full != nil && !fp.deceased() { // exact age only with the full date
			age := family.YearsBetween(*full, time.Now())
			r.Age = &age
		}
	}
	if d := fp.p.Death; d != nil && d.HasYear() {
		r.Died = "† " + strconv.Itoa(d.Year)
	} else if fp.p.Deceased {
		r.Died = "†" // deceased without known death year
	}
	g := d.fam.g
	if fp.p.IsPet() {
		r.Pet = true
		r.Species = fp.p.Species
		r.SpeciesEn = family.SpeciesEN(fp.p.Species)
		for _, o := range d.entries(g.Owners(id)) {
			r.Owners = append(r.Owners, o.Name)
		}
		return r
	}
	r.Residence, r.Profession, r.MaidenName = fp.residence, fp.profession, fp.p.MaidenName
	for _, p := range d.partnersOf(id, func(p family.Partner) bool { return p.Current }) {
		name := d.byID[p.Other].Name
		if p.Married {
			r.Partner = "⚭ " + name
			if y := weddingDate(p); y != nil {
				r.Partner += ", " + strconv.Itoa(y.Year())
			}
		} else {
			r.Partner = "♡ " + name
		}
		break
	}
	for _, p := range d.entries(g.Parents(id)) {
		r.Parents = append(r.Parents, p.Name)
	}
	return r
}

// weddingDate: civil wedding, otherwise church wedding (nil if neither is known).
func weddingDate(p family.Partner) *time.Time {
	if p.Civil != nil {
		return p.Civil
	}
	return p.Church
}

// personalizeReveal: kinship of the revealed person relative to the answering player (family only; the
// stored reveal is shared, e.g. by the question of the day – therefore filled in at answer time).
func personalizeReveal(d *Directory, rv *store.Reveal, userID uuid.UUID) *store.Reveal {
	if rv == nil || rv.PersonID == nil || !d.IsFamily() {
		return rv
	}
	out := *rv
	out.Kinship, out.KinshipEn = "", ""
	player := d.PlayerID(userID)
	if player == *rv.PersonID {
		return &out
	}
	g := d.fam.g
	of := g.Person(*rv.PersonID)
	if k, ok := g.Kinship(player, *rv.PersonID); ok {
		out.Kinship, out.KinshipEn = g.LabelYour(k, "de", of), g.LabelYour(k, "en", of)
		if out.Path == "" { // complex relationship to the player: "Du → Ehefrau Anna → Schwester Berta → Ehemann Udo"
			you := func(word string) func(uuid.UUID) string {
				return func(id uuid.UUID) string {
					if id == player {
						return word
					}
					return d.famName(id)
				}
			}
			out.Path, out.PathEn = d.kinPathNamed(player, *rv.PersonID, you("Du"), you("You"))
		}
	} else if soc := g.SocialKinship(player, *rv.PersonID); len(soc) > 0 { // "dein Chef", "deine Nachbarin"
		out.Kinship, out.KinshipEn = g.LabelYour(soc[0], "de", of), g.LabelYour(soc[0], "en", of)
	}
	return &out
}

// famProof: proof list of a count question with the label of each person relative to the subject.
func famProof(d *Directory, subject uuid.UUID, ids []uuid.UUID) []store.RevealPerson {
	people := proofPeople(d.entries(ids))
	for i := range people {
		people[i].Kinship = d.label(subject, people[i].ID, "de")
		people[i].KinshipEn = d.label(subject, people[i].ID, "en")
		people[i].Dept = people[i].Kinship
	}
	return people
}

// ---- Option helpers ----

// nearValues: correct value + 3 distinct wrong ones at distance 1..6 within [lo, hi] (hi 0 = open).
func nearValues(v, lo, hi int, rng *rand.Rand) []int {
	var cands []int
	for _, delta := range rng.Perm(12) {
		d := delta/2 + 1
		if delta%2 == 1 {
			d = -d
		}
		c := v + d
		if c >= lo && (hi == 0 || c <= hi) {
			cands = append(cands, c)
		}
	}
	if len(cands) < 3 {
		return nil
	}
	return append([]int{v}, cands[:3]...)
}

func intOptions(vals []int) []store.PayloadOption {
	opts := make([]store.PayloadOption, len(vals))
	for i, v := range vals {
		s := strconv.Itoa(v)
		opts[i] = store.PayloadOption{De: s, En: s}
	}
	return opts
}

// textOptions: correct + 3 other values (distinct case-insensitively, not in avoid); near first with nearChance.
func (b *builder) textOptions(correct string, values []string, avoid ...string) []store.PayloadOption {
	used := map[string]bool{strings.ToLower(correct): true}
	for _, a := range avoid {
		used[strings.ToLower(a)] = true
	}
	opts := []store.PayloadOption{{De: correct, En: correct}}
	add := func(v string) {
		if len(opts) < 4 && v != "" && !used[strings.ToLower(v)] {
			used[strings.ToLower(v)] = true
			opts = append(opts, store.PayloadOption{De: v, En: v})
		}
	}
	similar := similarFirst(correct, values)
	similar = similar[:min(len(similar), 6)]
	for len(opts) < 4 && len(similar) > 0 && b.rng.Float64() < b.nearChance() {
		i := b.rng.IntN(len(similar))
		add(similar[i])
		similar = append(similar[:i], similar[i+1:]...)
	}
	for _, i := range b.rng.Perm(len(values)) {
		add(values[i])
	}
	if len(opts) < 4 {
		return nil
	}
	return opts
}

var monthsDE = [...]string{"Januar", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September", "Oktober", "November", "Dezember"}
var monthsEN = [...]string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}

// genitiveDE: "Finns", "Thomas’", "Max’".
func genitiveDE(name string) string {
	l := strings.ToLower(name)
	if strings.HasSuffix(l, "s") || strings.HasSuffix(l, "x") || strings.HasSuffix(l, "z") || strings.HasSuffix(l, "ß") {
		return name + "’"
	}
	return name + "s"
}

// articleDE: definite article for a person label by gender ("" for the neutral form).
func articleDE(gender string) string {
	switch gender {
	case family.GenderMale:
		return "der "
	case family.GenderFemale:
		return "die "
	}
	return ""
}

// inventedPetNames: extra distractors for pet names (small families have few pets).
var inventedPetNames = []string{"Luna", "Bella", "Charly", "Balu", "Kira", "Sammy", "Lucky", "Nala", "Simba", "Oskar",
	"Mogli", "Lilly", "Benji", "Tiger", "Krümel", "Flocke", "Susi", "Rex", "Mimi", "Bruno"}

// generationName: generation counted from the youngest generation (0 = youngest).
func generationName(fromYoungest int) (string, string) {
	switch fromYoungest {
	case 0:
		return "Generation der Kinder", "children's generation"
	case 1:
		return "Generation der Eltern", "parents' generation"
	case 2:
		return "Generation der Großeltern", "grandparents' generation"
	case 3:
		return "Generation der Urgroßeltern", "great-grandparents' generation"
	case 4:
		return "Generation der Ururgroßeltern", "great-great-grandparents' generation"
	}
	n := strconv.Itoa(fromYoungest + 1)
	return n + ". Generation (von den Jüngsten aus)", "generation " + n + " (counted from the youngest)"
}

// revealOf: business card of a directory entry (family: person card).
func revealOf(d *Directory, e *store.DirEntry) *store.Reveal {
	if d.IsFamily() {
		if r := famReveal(d, e.ID); r != nil {
			return r
		}
	}
	return reveal(e)
}

// components: connected family parts over parent, partner and sibling edges (union-find) and the youngest
// generation per part – generation questions are only asked relative to the person's own part.
func (fi *famIndex) components() {
	parent := map[uuid.UUID]uuid.UUID{}
	var find func(uuid.UUID) uuid.UUID
	find = func(x uuid.UUID) uuid.UUID {
		p, ok := parent[x]
		if !ok || p == x {
			parent[x] = x
			return x
		}
		r := find(p)
		parent[x] = r
		return r
	}
	for _, r := range fi.g.Relations() {
		switch r.Kind {
		case family.RelParent, family.RelPartner, family.RelSibling:
			a, b := find(r.A), find(r.B)
			if a != b {
				parent[a] = b
			}
		}
	}
	fi.comp, fi.compMaxGen = map[uuid.UUID]int{}, map[int]int{}
	roots := map[uuid.UUID]int{}
	ids := make([]uuid.UUID, 0, len(fi.persons))
	for id := range fi.persons {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
	for _, id := range ids {
		fp := fi.persons[id]
		if fp.p.IsPet() || !fp.genOK {
			continue
		}
		r := find(id)
		c, ok := roots[r]
		if !ok {
			c = len(roots)
			roots[r] = c
		}
		fi.comp[id] = c
		if fp.gen > fi.compMaxGen[c] {
			fi.compMaxGen[c] = fp.gen
		}
	}
}

// genInfo: part, generation and generation counted from the youngest (ok=false without generation).
func (d *Directory) genInfo(id uuid.UUID) (comp, gen, fromYoungest int, ok bool) {
	fp := d.fp(id)
	if fp == nil || !fp.genOK {
		return 0, 0, 0, false
	}
	c, ok := d.fam.comp[id]
	if !ok {
		return 0, 0, 0, false
	}
	return c, fp.gen, d.fam.compMaxGen[c] - fp.gen, true
}

// famFacetEligible: can this family facet of the person be asked at all? (roughly following the templates)
func (d *Directory) famFacetEligible(f KnowFacet, u *store.DirEntry) bool {
	fp := d.fp(u.ID)
	if fp == nil || fp.p.IsPet() {
		return false
	}
	g := d.fam.g
	switch f {
	case FacetParents:
		return len(d.entries(g.Parents(u.ID))) > 0 || len(d.entries(g.Children(u.ID))) > 0
	case FacetPartner:
		return len(d.partnersOf(u.ID, nil)) > 0
	case FacetKinship:
		_, _, _, ok := d.genInfo(u.ID)
		return ok || len(d.entries(g.Godparents(u.ID))) > 0 || len(g.SocialOf(u.ID)) > 0
	case FacetDates:
		return fp.bdate != nil || fp.p.Death != nil
	case FacetPlace:
		return fp.residence != "" && len(d.fam.residences) >= 4
	case FacetProfession:
		return fp.profession != "" && !fp.deceased() && len(d.fam.professions) >= 4
	case FacetPets:
		return len(d.entries(g.Pets(u.ID))) > 0
	case FacetName:
		return fp.p.MaidenName != "" || fp.p.PublicMiddleName() != "" || strings.TrimSpace(fp.p.Nickname) != ""
	}
	return false
}

// familyDistances: kinship distance instead of the org chart – steps of the kinship path (Graph.DistAll) in
// half steps (×2, cap distMaxHops); direct social edges count as 3 steps; unrelated persons get the cap
// (open-ended top band).
func (d *Directory) familyDistances(src int32) *Distances {
	t := &d.tree
	steps := d.fam.g.DistAll(t.nodes[src].ID)
	// direct social edges (friend, colleague, neighbour, boss) of otherwise unrelated persons count as 3 steps –
	// close enough to matter, never closer than the core family
	if soc := d.fam.g.SocialOf(t.nodes[src].ID); len(soc) > 0 {
		merged := make(map[uuid.UUID]int, len(steps)+len(soc))
		for id, v := range steps {
			merged[id] = v
		}
		for _, sx := range soc {
			if _, ok := merged[sx.Other]; !ok {
				merged[sx.Other] = 3
			}
		}
		steps = merged
	}
	half := make([]uint8, len(t.nodes))
	for i, n := range t.nodes {
		if int32(i) == src {
			continue
		}
		v := 2 * distMaxHops
		if s, ok := steps[n.ID]; ok {
			v = 2 * min(s, distMaxHops)
		}
		half[i] = uint8(max(v, 1))
	}
	return &Distances{dir: d, half: half}
}

// kinPath: for complex relationships of b to a (three or more family steps, or in-law siblings like Schwager and
// Schwippschwager) the chain of visible persons connecting them (Reveal.Path); "" otherwise.
func (d *Directory) kinPath(a, b uuid.UUID) (string, string) {
	return d.kinPathNamed(a, b, d.famName, d.famName)
}

// kinPathNamed: kinPath with own name functions per language ("Du → …" for the player).
func (d *Directory) kinPathNamed(a, b uuid.UUID, nameDe, nameEn func(uuid.UUID) string) (string, string) {
	if d.fam == nil || a == b {
		return "", ""
	}
	g := d.fam.g
	k, ok := g.Kinship(a, b)
	if !ok {
		return "", ""
	}
	path := g.Path(a, b, family.MaxSteps, d.visible)
	edges := len(path) - 1
	inLawSibling := k.Affinal == family.AffCoSiblingInLaw || (k.Affinal != "" && k.Up == 1 && k.Down == 1)
	if edges < 2 || (edges < 3 && !inLawSibling) {
		return "", ""
	}
	return g.PathText(path, "de", nameDe), g.PathText(path, "en", nameEn)
}
