package game

import (
	"strings"
	"unicode"

	"github.com/teamguess/backend/internal/store"
)

// Similar names ("Philipp" / "Philip", "Meier" / "Meyer"): special questions that test exactly this confusion.

// givenOf / surnameOf: given name or surname, if necessary from the display name (first / last word).
func givenOf(e *store.DirEntry) string {
	if e.GivenName != nil && strings.TrimSpace(*e.GivenName) != "" {
		return strings.TrimSpace(*e.GivenName)
	}
	if f := strings.Fields(e.Name); len(f) > 1 {
		return f[0]
	}
	return ""
}

func surnameOf(e *store.DirEntry) string {
	if e.Surname != nil && strings.TrimSpace(*e.Surname) != "" {
		return strings.TrimSpace(*e.Surname)
	}
	if f := strings.Fields(e.Name); len(f) > 1 {
		return f[len(f)-1]
	}
	return ""
}

var foldMap = map[rune]string{
	'ä': "ae", 'ö': "oe", 'ü': "ue", 'ß': "ss", 'á': "a", 'à': "a", 'â': "a", 'ã': "a", 'å': "a", 'é': "e", 'è': "e",
	'ê': "e", 'ë': "e", 'í': "i", 'ì': "i", 'î': "i", 'ï': "i", 'ó': "o", 'ò': "o", 'ô': "o", 'õ': "o", 'ø': "o",
	'ú': "u", 'ù': "u", 'û': "u", 'ç': "c", 'ñ': "n", 'š': "s", 'ž': "z", 'č': "c", 'ć': "c", 'ł': "l", 'ý': "y",
}

// foldName: lower case, umlauts/accents folded, letters only ("Müller-Lüdenscheidt" → "muellerluedenscheidt").
func foldName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if f, ok := foldMap[r]; ok {
			b.WriteString(f)
		} else if unicode.IsLetter(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// koelnerPhonetik: Cologne phonetics (phonetic code for German names, "Meier" = "Meyer" = "Maier" = "67").
func koelnerPhonetik(s string) string {
	r := []rune(strings.NewReplacer("ae", "a", "oe", "o", "ue", "u", "ss", "s").Replace(foldName(s)))
	at := func(i int) rune {
		if i < 0 || i >= len(r) {
			return 0
		}
		return r[i]
	}
	in := func(c rune, set string) bool { return c != 0 && strings.ContainsRune(set, c) }
	var codes []byte
	for i, c := range r {
		prev, next := at(i-1), at(i+1)
		var code byte
		switch {
		case in(c, "aeijouy"):
			code = '0'
		case c == 'h':
			continue
		case c == 'b':
			code = '1'
		case c == 'p':
			code = '1'
			if next == 'h' {
				code = '3'
			}
		case in(c, "dt"):
			code = '2'
			if in(next, "csz") {
				code = '8'
			}
		case in(c, "fvw"):
			code = '3'
		case in(c, "gkq"):
			code = '4'
		case c == 'c':
			if i == 0 {
				code = '8'
				if in(next, "ahkloqrux") {
					code = '4'
				}
			} else {
				code = '8'
				if in(next, "ahkoqux") && !in(prev, "sz") {
					code = '4'
				}
			}
		case c == 'x':
			if in(prev, "ckq") {
				codes = append(codes, '8')
				continue
			}
			codes = append(codes, '4', '8')
			continue
		case c == 'l':
			code = '5'
		case in(c, "mn"):
			code = '6'
		case c == 'r':
			code = '7'
		case in(c, "sz"):
			code = '8'
		default:
			continue
		}
		codes = append(codes, code)
	}
	// merge duplicates, then remove "0" except at the start
	var res []byte
	for i, c := range codes {
		if i > 0 && c == codes[i-1] {
			continue
		}
		if c == '0' && i > 0 {
			continue
		}
		res = append(res, c)
	}
	return string(res)
}

// similarNames: different spelling of the same name, not spelled identically – equal after folding
// ("Müller"/"Mueller", "Annemarie"/"Ann-Marie") or same Cologne phonetics with at most 2 typos
// distance ("Philipp"/"Philip", "Meier"/"Meyer", "Stefan"/"Stephan"). Names that merely look similar
// ("Linde"/"Linke") don't count.
// genderVariant: male/female form of the same name (ending appended or swapped) –
// doesn't count as "similar" (Michael/Michaela, Jan/Jana, Simon/Simone, Alexander/Alexandra, Mario/Maria).
func genderVariant(a, b string) bool {
	for _, x := range [][2]string{{a, b}, {b, a}} {
		short, long := x[0], x[1]
		for _, suf := range []string{"a", "e", "ina", "ine", "ia"} {
			if long == short+suf {
				return true
			}
		}
		for _, sw := range [][2]string{{"er", "ra"}, {"o", "a"}, {"us", "a"}, {"os", "a"}} {
			if strings.HasSuffix(short, sw[0]) && strings.HasSuffix(long, sw[1]) &&
				strings.TrimSuffix(short, sw[0]) == strings.TrimSuffix(long, sw[1]) && len(strings.TrimSuffix(short, sw[0])) >= 2 {
				return true
			}
		}
	}
	return false
}

func similarNames(a, b string) bool {
	if a == "" || b == "" || strings.EqualFold(a, b) {
		return false
	}
	fa, fb := foldName(a), foldName(b)
	if fa == "" || fb == "" {
		return false
	}
	if fa == fb {
		return true
	}
	if genderVariant(fa, fb) { // Michael/Michaela, Alexander/Alexandra: a different person, not a misspelling
		return false
	}
	ra, rb := []rune(fa), []rune(fb)
	if min(len(ra), len(rb)) < 3 {
		return false
	}
	pa, pb := koelnerPhonetik(fa), koelnerPhonetik(fb)
	if pa == "" || pa != pb || levenshtein(ra, rb) > 2 {
		return false
	}
	// start spelled the same or same-sounding consonant ("Christina"/"Kristina"); different
	// vowels at the start ("Ivan"/"Avani") don't count.
	return ra[0] == rb[0] || pa[0] != '0'
}

// nameIndex: similar spellings per given name or surname (computed once per directory).
type nameIndex struct {
	people  map[string][]*store.DirEntry // spelling (lower case) → people
	spell   map[string]string            // spelling (lower case) → original
	similar map[string][]string          // spelling (lower case) → similar spellings (lower case)
}

func buildNameIndex(users []*store.DirEntry, nameOf func(*store.DirEntry) string) nameIndex {
	ix := nameIndex{people: map[string][]*store.DirEntry{}, spell: map[string]string{}, similar: map[string][]string{}}
	var names []string
	for _, u := range users {
		n := nameOf(u)
		if n == "" {
			continue
		}
		k := strings.ToLower(n)
		if _, ok := ix.spell[k]; !ok {
			ix.spell[k] = n
			names = append(names, k)
		}
		ix.people[k] = append(ix.people[k], u)
	}
	for i := range names {
		for j := i + 1; j < len(names); j++ {
			if similarNames(names[i], names[j]) {
				ix.similar[names[i]] = append(ix.similar[names[i]], names[j])
				ix.similar[names[j]] = append(ix.similar[names[j]], names[i])
			}
		}
	}
	return ix
}

func (ix nameIndex) similarTo(name string) []string { return ix.similar[strings.ToLower(name)] }

// similarPartners: people with a similar (not equal) given name or surname.
func (d *Directory) similarPartners(e *store.DirEntry) []*store.DirEntry {
	seen := map[*store.DirEntry]bool{e: true}
	var out []*store.DirEntry
	add := func(ix nameIndex, name string) {
		for _, k := range ix.similarTo(name) {
			for _, p := range ix.people[k] {
				if !seen[p] {
					seen[p] = true
					out = append(out, p)
				}
			}
		}
	}
	add(d.given, givenOf(e))
	add(d.surnames, surnameOf(e))
	return out
}

// spellingRule: typical spelling variant; both = also backwards (otherwise only from → to, e.g. "ah" → "a",
// because "a" → "ah" produces nonsense like "Ahlexandra").
type spellingRule struct {
	from, to string
	both     bool
}

var spellingRules = []spellingRule{
	{"ph", "f", true}, {"y", "i", true}, {"ck", "k", true}, {"tz", "z", true}, {"ei", "ai", true}, {"ey", "ei", true},
	{"ay", "ai", true}, {"ä", "ae", false}, {"ö", "oe", false}, {"ü", "ue", false}, {"ß", "ss", true}, {"v", "w", true},
	{"x", "chs", true}, {"k", "c", true},
	{"ie", "i", false}, {"th", "t", false}, {"dt", "t", false}, {"ah", "a", false}, {"eh", "e", false},
	{"oh", "o", false}, {"é", "e", false},
}

const (
	doubleable  = "bdfgklmnprstz"
	finalDouble = "flpst" // plausibly doubled at the end of a word ("Philipp", "Matt"), but not "Leonn"
	vowels      = "aeiouyäöü"
)

// plausibleSpelling discards generated variants nobody would write: triple letters, "hh",
// "phf", double consonant next to a consonant ("Alexanddra", "Anderrs") or at the end of a word except finalDouble ("Davidd").
// Double letters already in the original ("Matthias") are not flagged.
func plausibleSpelling(v, orig []rune) bool {
	if s := string(v); strings.Contains(s, "phf") || strings.Contains(s, "fph") {
		return false
	}
	doubles := func(r []rune) map[rune]int {
		m := map[rune]int{}
		for i := 1; i < len(r); i++ {
			if r[i] == r[i-1] {
				m[r[i]]++
			}
		}
		return m
	}
	had, has := doubles(orig), doubles(v)
	for i := 1; i < len(v); i++ {
		if v[i] != v[i-1] || has[v[i]] <= had[v[i]] {
			continue
		}
		c := v[i]
		if c == 'h' || (i >= 2 && v[i-2] == c) {
			return false
		}
		if strings.ContainsRune(vowels, c) {
			continue
		}
		if i < 2 || !strings.ContainsRune(vowels, v[i-2]) {
			return false
		}
		if i == len(v)-1 && !strings.ContainsRune(finalDouble, c) {
			return false
		}
		if i < len(v)-1 && !strings.ContainsRune(vowels, v[i+1]) {
			return false
		}
	}
	return true
}

// spellingVariants generates plausible misspellings of a name (one change per variant):
// doubling/simplifying consonants and the spellingRules. The original's capitalization is kept.
func spellingVariants(name string) []string {
	low := []rune(strings.ToLower(name))
	seen := map[string]bool{string(low): true}
	var out []string
	add := func(v []rune) {
		s := string(v)
		if len(v) < 2 || seen[s] || !plausibleSpelling(v, low) {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	for i := 1; i < len(low); i++ { // first letter stays
		c := low[i]
		if !strings.ContainsRune(doubleable, c) {
			continue
		}
		if i+1 < len(low) && low[i+1] == c { // "pp" → "p"
			add(append(append([]rune{}, low[:i]...), low[i+1:]...))
		} else if low[i-1] != c { // "p" → "pp"
			add(append(append(append([]rune{}, low[:i+1]...), c), low[i+1:]...))
		}
	}
	s := string(low)
	apply := func(from, to string) {
		for off := 0; ; {
			i := strings.Index(s[off:], from)
			if i < 0 {
				return
			}
			i += off
			off = i + len(from)
			if from == "c" && strings.HasPrefix(s[off:], "h") {
				continue // "ch" stays ("Mikhael")
			}
			if i > 0 || strings.HasPrefix(to, s[:1]) { // first letter unchanged if possible
				add([]rune(s[:i] + to + s[off:]))
			}
		}
	}
	for _, r := range spellingRules {
		apply(r.from, r.to)
		if r.both {
			apply(r.to, r.from)
		}
	}
	for i, v := range out {
		out[i] = matchCase(name, v)
	}
	return out
}

// matchCase transfers the original's capitalization (word starts) to a variant.
func matchCase(orig, v string) string {
	o := []rune(orig)
	r := []rune(v)
	if len(o) > 0 && unicode.IsUpper(o[0]) && len(r) > 0 {
		r[0] = unicode.ToUpper(r[0])
	}
	for i := 1; i < len(r); i++ { // double names "Hans-Peter"
		if r[i-1] == '-' || r[i-1] == ' ' {
			r[i] = unicode.ToUpper(r[i])
		}
	}
	return string(r)
}

// spellingOptions: correct spelling + real similar spellings from the company + generated
// variants (phonetically equal ones preferred). Index 0 = correct; nil if there aren't 4 distinct options.
func (b *builder) spellingOptions(correct string, ix nameIndex) []store.PayloadOption {
	opts := []store.PayloadOption{{De: correct, En: correct}}
	used := map[string]bool{strings.ToLower(correct): true}
	add := func(v string) {
		if len(opts) < 4 && v != "" && !used[strings.ToLower(v)] {
			used[strings.ToLower(v)] = true
			opts = append(opts, store.PayloadOption{De: v, En: v})
		}
	}
	real := ix.similarTo(correct)
	for _, i := range b.rng.Perm(len(real)) {
		add(ix.spell[real[i]])
	}
	// Generated variants: phonetically equal ones first (sound right, but are misspelled).
	var same, other []string
	ph := koelnerPhonetik(correct)
	for _, v := range spellingVariants(correct) {
		if koelnerPhonetik(v) == ph {
			same = append(same, v)
		} else {
			other = append(other, v)
		}
	}
	for _, list := range [][]string{same, other} {
		for _, i := range b.rng.Perm(len(list)) {
			add(list[i])
		}
	}
	if len(opts) < 4 {
		return nil
	}
	return opts
}

// fullNameTaken: if another person had exactly this combination, the option wouldn't be clearly wrong.
func (d *Directory) fullNameTaken(given, surname string, except *store.DirEntry) bool {
	for _, p := range d.given.people[strings.ToLower(given)] {
		if p != except && strings.EqualFold(surnameOf(p), surname) {
			return true
		}
	}
	return false
}

// nameWeight: only few people have similar names – less often, otherwise the same ones would appear constantly.
const nameWeight = 0.4

var nameTemplates = []Template{
	{Key: "similar_name_photo", MinTier: 2, MinLevel: 4, Weight: nameWeight, Difficulty: 3, PhotoOnly: true,
		Condition: "photo,similarName,distractorPhotos",
		Pool:      func(d *Directory) []*store.DirEntry { return d.similarPeople },
		Eligible: func(d *Directory, u *store.DirEntry) bool {
			if u.PhotoKey == nil {
				return false
			}
			for _, p := range d.similarPartners(u) {
				if p.PhotoKey != nil {
					return true
				}
			}
			return false
		},
		Build: func(b *builder) (*Generated, bool) {
			// Mandatory distractors: people with a similar given name/surname ("Philipp" for "Philip"), rest random.
			var partners []*store.DirEntry
			for _, p := range b.d.similarPartners(b.subject) {
				if p.PhotoKey != nil && p.ID != b.player {
					partners = append(partners, p)
				}
			}
			if len(partners) == 0 {
				return nil, false
			}
			// all answers of the subject's gender ("Marc Schmid" never next to "Claire Schmidt")
			partners = b.genderClass(b.subject, partners)
			if len(partners) == 0 {
				return nil, false
			}
			b.rng.Shuffle(len(partners), func(i, j int) { partners[i], partners[j] = partners[j], partners[i] })
			withPhoto := b.genderClass(b.subject, b.filterPeople(func(e *store.DirEntry) bool { return e.PhotoKey != nil }))
			people := b.withRequired(b.subject, partners, withPhoto, 3)
			if people == nil {
				return nil, false
			}
			n := b.subject.Name
			return b.finish("similar_name_photo", "Wer ist "+n+"?", "Who is "+n+"?", "", photoOptions(people)), true
		}},
	{Key: "name_spelling", MinTier: 2, MinLevel: 4, Weight: nameWeight, Difficulty: 3, Condition: "photo,similarGivenName",
		Pool: func(d *Directory) []*store.DirEntry { return d.similarGivenPeople },
		Eligible: func(d *Directory, u *store.DirEntry) bool {
			return u.PhotoKey != nil && surnameOf(u) != "" && len(d.given.similarTo(givenOf(u))) > 0
		},
		Build: func(b *builder) (*Generated, bool) {
			given, sur := givenOf(b.subject), surnameOf(b.subject)
			opts := b.spellingOptions(given, b.d.given)
			if opts == nil {
				return nil, false
			}
			for _, o := range opts[1:] {
				if b.d.fullNameTaken(o.De, sur, b.subject) {
					return nil, false // e.g. there are Philipp Meyer and Philip Meyer → two "correct" answers
				}
			}
			return b.finish("name_spelling", "Wie schreibt sich der Vorname dieser Person (Nachname: "+sur+")?",
				"How is this person's first name spelled (surname: "+sur+")?", photo(b.subject), opts), true
		}},
	{Key: "surname_spelling", MinTier: 2, MinLevel: 4, Weight: nameWeight, Difficulty: 3, Condition: "photo,similarSurname",
		Pool: func(d *Directory) []*store.DirEntry { return d.similarSurnamePeople },
		Eligible: func(d *Directory, u *store.DirEntry) bool {
			return u.PhotoKey != nil && givenOf(u) != "" && len(d.surnames.similarTo(surnameOf(u))) > 0
		},
		Build: func(b *builder) (*Generated, bool) {
			given, sur := givenOf(b.subject), surnameOf(b.subject)
			opts := b.spellingOptions(sur, b.d.surnames)
			if opts == nil {
				return nil, false
			}
			for _, o := range opts[1:] {
				if b.d.fullNameTaken(given, o.De, b.subject) {
					return nil, false
				}
			}
			return b.finish("surname_spelling", "Wie schreibt sich der Nachname von "+given+"?",
				"How is "+given+"'s surname spelled?", photo(b.subject), opts), true
		}},
}

// withRequired: [correct, mandatory distractors (max. n), filled up from pool] with distinct names.
func (b *builder) withRequired(correct *store.DirEntry, required, pool []*store.DirEntry, n int) []*store.DirEntry {
	used := map[string]bool{strings.ToLower(correct.Name): true}
	out := []*store.DirEntry{correct}
	add := func(x *store.DirEntry) {
		if len(out) <= n && x.ID != b.player && x.ID != correct.ID && !used[strings.ToLower(x.Name)] {
			used[strings.ToLower(x.Name)] = true
			out = append(out, x)
		}
	}
	for _, x := range required {
		add(x)
	}
	rest := make([]*store.DirEntry, 0, len(pool))
	for _, i := range b.rng.Perm(len(pool)) {
		rest = append(rest, pool[i])
	}
	b.dist.nearFirst(correct, rest) // fillers preferably at a similar distance as the correct person
	for _, x := range rest {
		add(x)
	}
	if len(out) <= n {
		return nil
	}
	return out
}

// FoldName / SimilarNames: exported for the family claim lookup ("Bist du …?", api/family_claim.go).
func FoldName(s string) string { return foldName(s) }

// SimilarNames reports a different spelling of the same name (see similarNames; equal names → false).
func SimilarNames(a, b string) bool { return similarNames(a, b) }
