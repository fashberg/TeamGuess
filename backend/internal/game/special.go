package game

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"math/rand/v2"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/ai"
	"github.com/teamguess/backend/internal/store"
)

// Special questions: count and commonality questions about the directory ("How many Sebastians work at …?").
// The server ALWAYS computes the correct answer; wrong answers are created by fixed rules.

const SpecialPrefix = "special:"

var SpecialFields = []string{"given_name", "surname", "surname_initial", "department", "location", "job_title"}
var SpecialKinds = []string{"count", "most", "total"}
var SpecialOps = []string{"equals", "startsWith", "endsWith", "contains"}

// BuiltinSpecials are created for every tenant (can be turned off).
func BuiltinSpecials(tenantID uuid.UUID) []store.SpecialTemplate {
	mk := func(kind, field, de, en string, minLevel int) store.SpecialTemplate {
		return store.SpecialTemplate{TenantID: tenantID, Kind: kind, Field: field, Op: "equals", ValueMode: "sample",
			MinCount: 3, MinLevel: minLevel, TextDe: de, TextEn: en, Source: "builtin", Enabled: true}
	}
	initial := mk("count", "surname_initial", "Wie viele Kolleg:innen haben einen Nachnamen, der mit „{value}“ beginnt?",
		"How many colleagues have a last name starting with “{value}”?", 4)
	initial.Op = "startsWith"
	return []store.SpecialTemplate{
		mk("count", "given_name", "Wie viele Kolleg:innen mit dem Vornamen {value} arbeiten bei {company}?",
			"How many colleagues named {value} work at {company}?", 2),
		mk("count", "department", "Wie viele Kolleg:innen arbeiten in der Abteilung {value}?",
			"How many colleagues work in the {value} department?", 3),
		mk("count", "location", "Wie viele Kolleg:innen arbeiten am Standort {value}?",
			"How many colleagues work in {value}?", 3),
		initial,
		mk("most", "given_name", "Welcher Vorname ist bei {company} am häufigsten?", "Which first name is the most common at {company}?", 2),
		mk("most", "department", "Welche Abteilung ist bei {company} am größten?", "Which department is the largest at {company}?", 2),
		mk("most", "location", "An welchem Standort arbeiten die meisten Kolleg:innen?", "Which location has the most colleagues?", 3),
		mk("total", "", "Wie viele Kolleg:innen arbeiten bei {company}?", "How many colleagues work at {company}?", 2),
	}
}

// fieldValue returns the value of a field for a colleague (empty = unknown).
func fieldValue(e *store.DirEntry, field string) string {
	given, surname := "", ""
	if e.GivenName != nil {
		given = strings.TrimSpace(*e.GivenName)
	}
	if e.Surname != nil {
		surname = strings.TrimSpace(*e.Surname)
	}
	if given == "" || surname == "" { // fallback: split the display name
		parts := strings.Fields(e.Name)
		if given == "" && len(parts) > 0 {
			given = parts[0]
		}
		if surname == "" && len(parts) > 1 {
			surname = parts[len(parts)-1]
		}
	}
	switch field {
	case "given_name":
		return given
	case "surname":
		return surname
	case "surname_initial":
		if surname == "" {
			return ""
		}
		r := []rune(strings.ToUpper(surname))
		return string(r[0])
	case "department":
		if e.Department != nil {
			return *e.Department
		}
	case "location":
		if e.Location != nil {
			return *e.Location
		}
	case "job_title":
		if e.Title != nil {
			return *e.Title
		}
	}
	return ""
}

type facetEntry struct {
	Value string
	Count int
}

// Facet counts the values of a field (descending by frequency).
func Facet(dir *Directory, field string) []facetEntry {
	counts := map[string]int{}
	for _, e := range dir.Users {
		if v := fieldValue(e, field); v != "" {
			counts[v]++
		}
	}
	out := make([]facetEntry, 0, len(counts))
	for v, c := range counts {
		out = append(out, facetEntry{v, c})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Value < out[j].Value
	})
	return out
}

func matchOp(v, op, want string) bool {
	v, want = strings.ToLower(v), strings.ToLower(want)
	switch op {
	case "startsWith":
		return strings.HasPrefix(v, want)
	case "endsWith":
		return strings.HasSuffix(v, want)
	case "contains":
		return strings.Contains(v, want)
	default:
		return v == want
	}
}

// CountMatches counts colleagues whose field satisfies the condition.
func CountMatches(dir *Directory, field, op, value string) int {
	return len(MatchingUsers(dir, field, op, value))
}

// MatchingUsers returns everyone counted by a count question (the proof list).
func MatchingUsers(dir *Directory, field, op, value string) []*store.DirEntry {
	var out []*store.DirEntry
	for _, e := range dir.Users {
		v := fieldValue(e, field)
		if field == "surname_initial" { // initial: check against the surname
			v = fieldValue(e, "surname")
		}
		if v != "" && matchOp(v, op, value) {
			out = append(out, e)
		}
	}
	return out
}

// proofPeople: proof list for the reveal, sorted by name.
func proofPeople(users []*store.DirEntry) []store.RevealPerson {
	out := make([]store.RevealPerson, 0, len(users))
	for _, e := range users {
		p := store.RevealPerson{ID: e.ID, Name: e.Name}
		if e.PhotoKey != nil {
			p.Image = *e.PhotoKey
		}
		if e.Department != nil {
			p.Dept = *e.Department
		}
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// NumericOptions: correct number + 3 plausible wrong ones (step ~20 %, all > 0, distinct).
func NumericOptions(n int, rng *rand.Rand) []int {
	step := int(math.Max(1, math.Round(float64(n)*0.2)))
	cands := []int{n - 2*step, n - step, n + step, n + 2*step, n + 3*step}
	seen := map[int]bool{n: true}
	var pool []int
	for _, c := range cands {
		if c > 0 && !seen[c] {
			seen[c] = true
			pool = append(pool, c)
		}
	}
	for k := 1; len(pool) < 3; k++ { // small numbers: fill upwards
		if c := n + k*step + k; !seen[c] {
			seen[c] = true
			pool = append(pool, c)
		}
	}
	rng.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
	return append([]int{n}, pool[:3]...)
}

func newRng() *rand.Rand { return rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())) }

func fill(text, value, company string) string {
	return strings.NewReplacer("{value}", value, "{company}", company).Replace(text)
}

// GenerateSpecial generates a question from a special template (false = condition can't be satisfied).
func GenerateSpecial(dir *Directory, t store.SpecialTemplate, company string, rng *rand.Rand) (*Generated, bool) {
	if rng == nil {
		rng = newRng()
	}
	var de, en string
	var opts []store.PayloadOption
	var reveal *store.Reveal
	switch t.Kind {
	case "total":
		n := len(dir.Users)
		if n < 5 {
			return nil, false
		}
		de, en = fill(t.TextDe, "", company), fill(t.TextEn, "", company)
		for _, v := range NumericOptions(n, rng) {
			s := strconv.Itoa(v)
			opts = append(opts, store.PayloadOption{De: s, En: s})
		}
		// proof: head count per department (listing everyone would be too long)
		var facts []store.RevealFact
		for _, f := range Facet(dir, "department") {
			facts = append(facts, store.RevealFact{Label: f.Value, Count: f.Count})
		}
		if len(facts) > 0 {
			reveal = &store.Reveal{Facts: facts, FactsBy: "department"}
		}
	case "count":
		if ai.SpecialOpAllowed(t.Field, t.Op, t.ValueMode, t.Value) != nil {
			return nil, false // don't serve a nonsensical (older) template
		}
		value := t.Value
		if t.ValueMode != "fixed" {
			var cands []string
			for _, f := range Facet(dir, t.Field) {
				if f.Count >= max(1, t.MinCount) {
					cands = append(cands, f.Value)
				}
			}
			if len(cands) == 0 {
				return nil, false
			}
			value = cands[rng.IntN(len(cands))]
		}
		if value == "" {
			return nil, false
		}
		op := t.Op
		if t.Field == "surname_initial" {
			op = "startsWith"
		}
		matches := MatchingUsers(dir, t.Field, op, value)
		n := len(matches)
		if n < max(1, t.MinCount) {
			return nil, false
		}
		reveal = &store.Reveal{People: proofPeople(matches)}
		de, en = fill(t.TextDe, value, company), fill(t.TextEn, value, company)
		for _, v := range NumericOptions(n, rng) {
			s := strconv.Itoa(v)
			opts = append(opts, store.PayloadOption{De: s, En: s})
		}
	case "most":
		facet := Facet(dir, t.Field)
		if len(facet) < 4 || facet[0].Count == facet[1].Count { // a clear leader is required
			return nil, false
		}
		de, en = fill(t.TextDe, "", company), fill(t.TextEn, "", company)
		opts = append(opts, store.PayloadOption{De: facet[0].Value, En: facet[0].Value})
		others := facet[1:min(len(facet), 8)] // plausible distractors from the next most frequent values
		facts := []store.RevealFact{{Label: facet[0].Value, Count: facet[0].Count, Correct: true}}
		for _, i := range rng.Perm(len(others))[:3] {
			opts = append(opts, store.PayloadOption{De: others[i].Value, En: others[i].Value})
			facts = append(facts, store.RevealFact{Label: others[i].Value, Count: others[i].Count})
		}
		// reveal: all four options with their count, most frequent first
		sort.SliceStable(facts, func(i, j int) bool { return facts[i].Count > facts[j].Count })
		reveal = &store.Reveal{Facts: facts}
	default:
		return nil, false
	}
	perm := rng.Perm(len(opts))
	shuffled := make([]store.PayloadOption, len(opts))
	correct := 0
	for newIdx, oldIdx := range perm {
		shuffled[newIdx] = opts[oldIdx]
		if oldIdx == 0 {
			correct = newIdx
		}
	}
	return &Generated{Template: SpecialPrefix + t.ID.String(), SubjectID: t.ID, TextDe: de, TextEn: en,
		Options: shuffled, Correct: correct, Difficulty: 2, Category: "special", Reveal: reveal}, true
}

// DirectoryHash: changes only when the data relevant for special questions changes
// (→ weekly AI refresh only on changes).
func DirectoryHash(dir *Directory) string {
	h := sha256.New()
	fmt.Fprintf(h, "n=%d;", len(dir.Users))
	for _, f := range []string{"given_name", "surname_initial", "department", "location", "job_title"} {
		for _, e := range Facet(dir, f) {
			fmt.Fprintf(h, "%s=%s:%d;", f, e.Value, e.Count)
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// FacetSummary for the AI prompt: most frequent values per field (no person names except given-name frequencies).
func FacetSummary(dir *Directory) map[string][]string {
	out := map[string][]string{}
	for _, f := range SpecialFields {
		var vals []string
		for i, e := range Facet(dir, f) {
			if i >= 15 {
				break
			}
			vals = append(vals, fmt.Sprintf("%s (%d)", e.Value, e.Count))
		}
		out[f] = vals
	}
	return out
}
