package game

import (
	"math/rand/v2"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/store"
)

// ---- Learning trainer ----
//
// Per player, for each person (subject) and property (facet) we store how well they know them
// (table player_knowledge). A familiar face doesn't mean the department or title is known
// – so each facet counts separately. When selecting auto-generated questions, template and subject are
// additionally weighted by knowledge (multiplied with tier, newbie weight and distance band):
//
//	unseen               3    – over time you get to know everyone
//	seen, weak           2    – streak 0 (last wrong or skipped)
//	in progress          1.2  – correct once in a row
//	mastered             0.1  – streak >= 2: "don't quiz people you know 5 more times"
//	mastered, due        0.5  – last seen >= 14 days ago: occasional refresh
//
// The template weight is multiplied by 0.25 + 0.75 × need of the facet (need = mean
// knowledge weight / 3 over all people for whom the facet can be asked). If someone knows all
// faces, face questions come less often, but never not at all – tiers and rare question types are
// kept. If every facet is equally well known, selection behaves as without the trainer.
//
// Implied face knowledge: whoever correctly answers deeper questions about a person (department, title, manager;
// family: parents, siblings, generation, partner …) evidently knows who that is. An unseen or not-yet-mastered
// face counts as "in progress" once another facet of the person was answered correctly twice in a row, and as
// mastered once two other facets are mastered – so "Wer ist das?" doesn't come again and again for people the
// player knows well. A face answered wrongly last time (streak 0) stays weak.
//
// Recorded only when the trainer is in effect (tenant allows it AND the player hasn't turned it off):
// "If enabled, the database stores …". When turned off the data is kept; when
// turned back on it continues from there. Personalized questions and company questions are not recorded.

// KnowFacet: queried property of a person.
type KnowFacet uint8

const (
	FacetNone       KnowFacet = iota
	FacetFace                 // face ↔ name
	FacetDepartment           // department
	FacetTitle                // position/title
	FacetManager              // manager or reporting line
	FacetTenure               // tenure
	FacetCode                 // short code
	FacetSpelling             // spelling of given name/surname
	// family edition
	FacetParents    // parents/children
	FacetPartner    // partner, wedding
	FacetKinship    // godparents, cousins, kinship labels, generations, social relations (friends, boss, …)
	FacetDates      // birth/death dates, age
	FacetPlace      // residence
	FacetProfession // profession
	FacetPets       // pets
	FacetName       // maiden name, middle name, nickname
	numFacets
)

var facetNames = [numFacets]string{"", "face", "department", "title", "manager", "tenure", "code", "spelling",
	"parents", "partner", "kinship", "dates", "place", "profession", "pets", "name"}

// Facets: all facets (for progress/tests). Facets that can't be asked in a tenant (e.g. department in family
// tenants, parents in company tenants) have no askable people and are left out of progress.
var Facets = []KnowFacet{FacetFace, FacetDepartment, FacetTitle, FacetManager, FacetTenure, FacetCode, FacetSpelling,
	FacetParents, FacetPartner, FacetKinship, FacetDates, FacetPlace, FacetProfession, FacetPets, FacetName}

func (f KnowFacet) String() string { return facetNames[f] }

func ParseFacet(s string) KnowFacet {
	for i, n := range facetNames {
		if i > 0 && n == s {
			return KnowFacet(i)
		}
	}
	return FacetNone
}

// templateFacets: which facet of the subject person a question type tests. Each template tests exactly one.
var templateFacets = map[string]KnowFacet{
	"photo_who":          FacetFace,       // photo → name
	"name_photo":         FacetFace,       // name → photo
	"similar_name_photo": FacetFace,       // name → photo (similar names)
	"name_department":    FacetDepartment, // name → department
	"photo_department":   FacetDepartment, // photo → department (the department is tested, the photo is a hint)
	"dept_member":        FacetDepartment, // department → person: subject = correct person, their department is learned
	"name_title":         FacetTitle,      // name → title
	"manager_of":         FacetManager,    // subject = employee, their manager is asked
	"reports_to":         FacetManager,    // subject = reporting person (correct answer), given the manager
	"years_at_company":   FacetTenure,     // years at the company
	"photo_code":         FacetCode,       // photo → short code
	"code_photo":         FacetCode,       // short code → photo
	"dept_code":          FacetCode,       // department → short code (the subject's short code is tested)
	"name_spelling":      FacetSpelling,   // spelling of given name
	"surname_spelling":   FacetSpelling,   // spelling of surname
	// special questions (special:…) don't test a single person → FacetNone

	// family edition
	"fam_photo_who":            FacetFace,
	"fam_name_photo":           FacetFace,
	"fam_mother_of":            FacetParents,
	"fam_father_of":            FacetParents,
	"fam_child_of":             FacetParents,
	"fam_count_children":       FacetParents,
	"fam_count_siblings":       FacetParents,
	"fam_partner_of":           FacetPartner,
	"fam_ex_partner_of":        FacetPartner,
	"fam_wedding_year_civil":   FacetPartner,
	"fam_wedding_year_church":  FacetPartner,
	"fam_wedding_years_both":   FacetPartner,
	"fam_married_years":        FacetPartner,
	"fam_married_years_church": FacetPartner,
	"fam_godparent_of":         FacetKinship,
	"fam_godchild_of":          FacetKinship,
	"fam_friend_of":            FacetKinship,
	"fam_neighbor_of":          FacetKinship,
	"fam_colleague_of":         FacetKinship,
	"fam_boss_of":              FacetKinship,
	"fam_employee_of":          FacetKinship,
	"fam_count_grandchildren":  FacetKinship,
	"fam_count_cousins":        FacetKinship,
	"fam_kinship_label":        FacetKinship,
	"fam_kinship_person":       FacetKinship,
	"fam_generation":           FacetKinship,
	"fam_same_generation":      FacetKinship,
	"fam_household":            FacetKinship,
	"fam_birth_year":           FacetDates,
	"fam_age":                  FacetDates,
	"fam_older":                FacetDates,
	"fam_age_gap":              FacetDates,
	"fam_birthday_month":       FacetDates,
	"fam_birthday_who":         FacetDates,
	"fam_deceased_year":        FacetDates,
	"fam_residence":            FacetPlace,
	"fam_profession":           FacetProfession,
	"fam_pet_name":             FacetPets,
	"fam_pet_owner":            FacetPets,
	"fam_pet_species":          FacetPets,
	"fam_pet_age":              FacetPets,
	"fam_pet_photo_owner":      FacetPets,
	"fam_pet_photo_name":       FacetPets,
	"fam_maiden_name":          FacetName,
	"fam_middle_name":          FacetName,
	"fam_maiden_who":           FacetName,
	"fam_nickname_who":         FacetName,
	"fam_nickname_of":          FacetName,
	"fam_real_name":            FacetName,
}

// FacetOf: facet of a template (FacetNone = not recorded, e.g. special questions).
func FacetOf(template string) KnowFacet { return templateFacets[template] }

const (
	MasteryStreak = 2                   // correct answers in a row until "mastered"
	RefreshAfter  = 14 * 24 * time.Hour // mastered entries may come back afterwards for a refresh

	weightUnseen   = 3.0
	weightWeak     = 2.0
	weightLearning = 1.2
	weightMastered = 0.1
	weightRefresh  = 0.5
)

// KnowItem: knowledge of a person and facet.
type KnowItem struct {
	Correct, Wrong, Streak int
	LastSeen               time.Time
	MasteredAt             *time.Time
}

func (it KnowItem) Mastered() bool { return it.Streak >= MasteryStreak }

// Weight: selection weight of the entry (see table above).
func (it KnowItem) Weight(now time.Time) float64 {
	switch {
	case it.Mastered() && now.Sub(it.LastSeen) >= RefreshAfter:
		return weightRefresh
	case it.Mastered():
		return weightMastered
	case it.Streak > 0:
		return weightLearning
	}
	return weightWeak
}

// Apply accounts for an answer (result: correct | wrong | skipped) – same rule as store.RecordKnowledge.
func (it KnowItem) Apply(result string, now time.Time) KnowItem {
	switch result {
	case "correct":
		it.Correct++
		it.Streak++
		if it.Streak >= MasteryStreak && it.MasteredAt == nil {
			t := now
			it.MasteredAt = &t
		}
	default: // wrong/timeout counts as wrong, skip only as "don't know"
		if result == "wrong" {
			it.Wrong++
		}
		it.Streak = 0
		it.MasteredAt = nil
	}
	it.LastSeen = now
	return it
}

func knowItemOf(r store.KnowledgeRow) KnowItem {
	return KnowItem{Correct: r.Correct, Wrong: r.Wrong, Streak: r.Streak, LastSeen: r.LastSeenAt, MasteredAt: r.MasteredAt}
}

// Knowledge: knowledge of a player, one map per facet. Immutable (shared between
// requests) – changes create a copy via with that copies only the affected facet.
type Knowledge struct {
	byFacet [numFacets]map[uuid.UUID]KnowItem
}

func NewKnowledge(rows []store.KnowledgeRow) *Knowledge {
	k := &Knowledge{}
	for _, r := range rows {
		f := ParseFacet(r.Facet)
		if f == FacetNone {
			continue
		}
		if k.byFacet[f] == nil {
			k.byFacet[f] = map[uuid.UUID]KnowItem{}
		}
		k.byFacet[f][r.SubjectID] = knowItemOf(r)
	}
	return k
}

func (k *Knowledge) Get(subject uuid.UUID, f KnowFacet) (KnowItem, bool) {
	if k == nil || f == FacetNone {
		return KnowItem{}, false
	}
	it, ok := k.byFacet[f][subject]
	return it, ok
}

// Len: number of entries (all facets).
func (k *Knowledge) Len() int {
	n := 0
	if k != nil {
		for _, m := range k.byFacet {
			n += len(m)
		}
	}
	return n
}

// with: copy with a changed entry (only the facet's map is copied).
func (k *Knowledge) with(subject uuid.UUID, f KnowFacet, it KnowItem) *Knowledge {
	out := &Knowledge{}
	if k != nil {
		out.byFacet = k.byFacet
	}
	m := make(map[uuid.UUID]KnowItem, len(out.byFacet[f])+1)
	for id, x := range out.byFacet[f] {
		m[id] = x
	}
	m[subject] = it
	out.byFacet[f] = m
	return out
}

// KnowView: knowledge relative to a directory state and point in time (built once per question selection).
type KnowView struct {
	k    *Knowledge
	dir  *Directory
	now  time.Time
	need [numFacets]float64 // template factor per facet (1 = all unseen)
}

// View builds the view for one selection: O(entries) for the need per facet.
func (k *Knowledge) View(dir *Directory, player uuid.UUID, now time.Time) *KnowView {
	v := &KnowView{k: k, dir: dir, now: now}
	player = dir.PlayerID(player) // family: user id → person id
	for _, f := range Facets {
		v.need[f] = 1
		total := dir.facetTotal[f]
		if dir.facetEligible(f, dir.byID[player]) {
			total--
		}
		if total <= 0 || k == nil || (len(k.byFacet[f]) == 0 && (f != FacetFace || k.Len() == 0)) {
			continue
		}
		sum := weightUnseen * float64(total)
		if f == FacetFace { // incl. implied knowledge: everyone with any entry
			for id := range k.subjects() {
				if id != player && dir.facetEligible(f, dir.byID[id]) {
					sum += v.faceWeight(id) - weightUnseen
				}
			}
		} else {
			for id, it := range k.byFacet[f] {
				if id != player && dir.facetEligible(f, dir.byID[id]) {
					sum += it.Weight(now) - weightUnseen
				}
			}
		}
		v.need[f] = 0.25 + 0.75*max(sum, 0)/(weightUnseen*float64(total))
	}
	return v
}

// TemplateFactor: factor on the template weight (facets with much unknown appear more often).
func (v *KnowView) TemplateFactor(f KnowFacet) float64 {
	if v == nil || f == FacetNone {
		return 1
	}
	return v.need[f]
}

// BasicsFactor: face/name and department are learned first. Up to tier 3 these question types appear 1.5× as often;
// the remaining facets (title, manager, tenure, short code, spelling) are slowed down by the knowledge of the basics:
// with learning trainer 0.35 + 0.65 × share of known faces/departments, without trainer by tier (0.6 / 0.8 / 1).
func BasicsFactor(f KnowFacet, tier int, v *KnowView) float64 {
	switch f {
	case FacetNone:
		return 1 // special questions
	case FacetFace, FacetDepartment, FacetParents, FacetPartner: // family basics: face, parents, partner
		if tier <= 3 {
			return 1.5
		}
		return 1
	}
	if v == nil {
		return min(1, 0.4+0.2*float64(tier))
	}
	basics := (v.need[FacetFace] + v.need[FacetDepartment]) / 2
	if v.dir != nil && v.dir.IsFamily() {
		basics = (v.need[FacetFace] + v.need[FacetParents] + v.need[FacetPartner]) / 3
	}
	known := 1 - (basics-0.25)/0.75 // need: 1 = all unknown, 0.25 = all mastered
	return 0.35 + 0.65*min(1, max(0, known))
}

// Weight: weight of a subject for a facet (1 = unseen; always 1 without trainer).
func (v *KnowView) Weight(subject uuid.UUID, f KnowFacet) float64 {
	if v == nil || f == FacetNone {
		return 1
	}
	if f == FacetFace {
		return v.faceWeight(subject) / weightUnseen
	}
	it, ok := v.k.byFacet[f][subject]
	if !ok {
		return 1
	}
	return it.Weight(v.now) / weightUnseen
}

// faceWeight: absolute weight of the face facet including implied knowledge from other facets (see top).
func (v *KnowView) faceWeight(subject uuid.UUID) float64 {
	w := weightUnseen
	it, ok := v.k.byFacet[FacetFace][subject]
	if ok {
		w = it.Weight(v.now)
		if it.Streak == 0 || it.Mastered() {
			return w // answered wrongly last time → keep practising; mastered → own refresh rule
		}
	}
	mastered, learning := 0, false
	for f := FacetFace + 1; f < numFacets; f++ {
		if x, ok := v.k.byFacet[f][subject]; ok {
			if x.Mastered() && v.now.Sub(x.LastSeen) < RefreshAfter {
				mastered++
			} else if x.Mastered() || x.Streak > 0 {
				learning = true
			}
		}
	}
	switch {
	case mastered >= 2:
		w = min(w, weightMastered)
	case mastered == 1:
		w = min(w, weightLearning)
	case learning:
		w = min(w, (weightLearning+weightWeak)/2)
	}
	return w
}

// subjects: everyone with an entry in any facet.
func (k *Knowledge) subjects() map[uuid.UUID]struct{} {
	out := map[uuid.UUID]struct{}{}
	if k != nil {
		for _, m := range k.byFacet {
			for id := range m {
				out[id] = struct{}{}
			}
		}
	}
	return out
}

// active: are there entries for the facet? Otherwise all weights are equal and nothing needs to be converted.
func (v *KnowView) active(f KnowFacet) bool {
	return v != nil && f != FacetNone && v.k != nil && v.dir != nil && (len(v.k.byFacet[f]) > 0 || (f == FacetFace && v.k.Len() > 0))
}

// pickFrom: subject from pool weighted by knowledge (rare question types with their own pool).
func (v *KnowView) pickFrom(pool []*store.DirEntry, f KnowFacet, rng *rand.Rand) *store.DirEntry {
	if !v.active(f) {
		return pool[rng.IntN(len(pool))]
	}
	cum := make([]float64, len(pool))
	total := 0.0
	for i, p := range pool {
		total += v.Weight(p.ID, f)
		cum[i] = total
	}
	i := sort.SearchFloat64s(cum, rng.Float64()*total)
	return pool[min(i, len(pool)-1)]
}

// ---- Facet eligibility in the directory (for need and progress) ----

// facetEligible: can this facet of the person be asked at all? (roughly following the templates)
func (d *Directory) facetEligible(f KnowFacet, u *store.DirEntry) bool {
	if u == nil {
		return false
	}
	switch f {
	case FacetFace:
		return u.PhotoKey != nil
	case FacetDepartment:
		return u.Department != nil && len(d.depts) >= 2
	case FacetTitle:
		return u.Title != nil && len(d.titles) >= 4
	case FacetManager:
		return u.ManagerID != nil && d.byID[*u.ManagerID] != nil
	case FacetTenure:
		return yearsAtCompany(u.HireDate, time.Now()) >= 1
	case FacetCode:
		return d.hasCode(u)
	case FacetSpelling:
		return d.fam == nil && d.similarSpelling[u.ID]
	}
	if d.fam != nil {
		return d.famFacetEligible(f, u)
	}
	return false
}

// countFacets: number of askable people per facet (when building the directory).
func (d *Directory) countFacets() {
	for _, u := range d.Users {
		for _, f := range Facets {
			if d.facetEligible(f, u) {
				d.facetTotal[f]++
			}
		}
	}
}

// ---- Progress ----

// FacetProgress: progress of a facet (total = askable colleagues excluding the person themselves).
type FacetProgress struct {
	Total    int `json:"total"`
	Seen     int `json:"seen"`
	Mastered int `json:"mastered"`
}

// Progress: mastered/seen per facet over the currently askable people.
func (k *Knowledge) Progress(dir *Directory, player uuid.UUID, shortcodes bool) map[string]FacetProgress {
	out := map[string]FacetProgress{}
	player = dir.PlayerID(player) // family: user id → person id
	me := dir.byID[player]
	for _, f := range Facets {
		if f == FacetCode && !shortcodes {
			continue
		}
		p := FacetProgress{Total: dir.facetTotal[f]}
		if dir.facetEligible(f, me) {
			p.Total--
		}
		if p.Total <= 0 {
			continue
		}
		if k != nil {
			for id, it := range k.byFacet[f] {
				if id == player || !dir.facetEligible(f, dir.byID[id]) {
					continue
				}
				p.Seen++
				if it.Mastered() {
					p.Mastered++
				}
			}
		}
		out[f.String()] = p
	}
	return out
}
