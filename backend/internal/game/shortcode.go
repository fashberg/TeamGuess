package game

import (
	"sort"
	"strings"

	"github.com/teamguess/backend/internal/directory"
	"github.com/teamguess/backend/internal/store"
)

// Short code limits: see directory.ShortCode (lives there so the import preview can use them too).
const (
	ShortCodeMin = directory.ShortCodeMin
	ShortCodeMax = directory.ShortCodeMax
)

// ShortCode returns the short code in upper case or "" (no valid short code).
func ShortCode(upn *string) string {
	if upn == nil {
		return ""
	}
	return directory.ShortCode(*upn)
}

// ComplexCodeLevel: from this level on, short code distractors are chosen by similarity (MS vs. MAS vs. MSA).
const ComplexCodeLevel = 8

// hasCode: person has a unique short code (duplicate short codes would be ambiguous as an answer).
func (d *Directory) hasCode(u *store.DirEntry) bool {
	return u.Code != "" && d.codeCount[u.Code] == 1
}

// initials: first letters of given name and surname ("Michaela Schwarz" → "MS").
func initials(e *store.DirEntry) string {
	g, s := givenOf(e), surnameOf(e)
	out := ""
	for _, n := range []string{g, s} {
		if r := []rune(foldName(n)); len(r) > 0 {
			out += strings.ToUpper(string(r[0]))
		}
	}
	return out
}

// isSubsequence: all characters of a appear in b in the same order ("MS" ⊂ "MAS").
func isSubsequence(a, b string) bool {
	ra, rb := []rune(a), []rune(b)
	i := 0
	for _, r := range rb {
		if i < len(ra) && ra[i] == r {
			i++
		}
	}
	return i == len(ra)
}

// letterOverlap (0..1): Dice coefficient of the letter multisets ("MAS" ~ "SMA" = 1).
func letterOverlap(a, b string) float64 {
	ca := map[rune]int{}
	for _, r := range a {
		ca[r]++
	}
	common := 0
	for _, r := range b {
		if ca[r] > 0 {
			ca[r]--
			common++
		}
	}
	if n := len([]rune(a)) + len([]rune(b)); n > 0 {
		return 2 * float64(common) / float64(n)
	}
	return 0
}

// codeSimilarity rates how easily x is confused with e: same initials, similar short codes
// (shared letters, prefix, subsequence) and similar given names/surnames ("Michaela Schwarz" ~ "Martin Sauer").
func codeSimilarity(e, x *store.DirEntry) float64 {
	a, b := e.Code, x.Code
	sc := 0.0
	if ie, ix := initials(e), initials(x); len(ie) == 2 && ie == ix {
		sc += 2
	}
	if a != "" && b != "" {
		if []rune(a)[0] == []rune(b)[0] {
			sc += 1
		}
		if isSubsequence(a, b) || isSubsequence(b, a) {
			sc += 1.5
		}
		sc += 2 * letterOverlap(a, b)
	}
	sc += 0.75*similarity(givenOf(e), givenOf(x)) + 0.75*similarity(surnameOf(e), surnameOf(x))
	return sc
}

// complexCodes: short code questions with similar distractors (level ≥ 8, not for the "easier" variant).
func (b *builder) complexCodes() bool {
	return b.level >= ComplexCodeLevel && b.tier >= Tier(ComplexCodeLevel)
}

const codeNearPool = 6

// pickCoded picks n distractors from pool (distinct short codes, not player/correct); from level 8 at random
// from the most similar (codeSimilarity). Returns: [correct, d1..dn] or nil.
func (b *builder) pickCoded(correct *store.DirEntry, pool []*store.DirEntry, n int) []*store.DirEntry {
	used := map[string]bool{correct.Code: true}
	names := map[string]bool{strings.ToLower(correct.Name): true}
	var cands []*store.DirEntry
	for _, x := range pool {
		if x.ID != correct.ID && x.ID != b.player && x.Code != "" && x.Code != correct.Code {
			cands = append(cands, x)
		}
	}
	if b.complexCodes() {
		sc := make(map[*store.DirEntry]float64, len(cands))
		for _, x := range cands {
			sc[x] = codeSimilarity(correct, x)
		}
		sort.SliceStable(cands, func(i, j int) bool { return sc[cands[i]] > sc[cands[j]] })
		// at random from the most similar (otherwise always the same ones); the rest stays behind as a reserve.
		top := cands[:min(len(cands), codeNearPool)]
		b.rng.Shuffle(len(top), func(i, j int) { top[i], top[j] = top[j], top[i] })
	} else {
		b.rng.Shuffle(len(cands), func(i, j int) { cands[i], cands[j] = cands[j], cands[i] })
		b.dist.nearFirst(correct, cands) // similar distance to the player as the correct person
	}
	out := []*store.DirEntry{correct}
	for _, x := range cands {
		if len(out) > n {
			break
		}
		if used[x.Code] || names[strings.ToLower(x.Name)] {
			continue
		}
		used[x.Code] = true
		names[strings.ToLower(x.Name)] = true
		out = append(out, x)
	}
	if len(out) <= n {
		return nil
	}
	return out
}

func codeOptions(people []*store.DirEntry) []store.PayloadOption {
	opts := make([]store.PayloadOption, len(people))
	for i, p := range people {
		opts[i] = store.PayloadOption{De: p.Code, En: p.Code}
	}
	return opts
}

// photoOptions: photos only as answers (name stays secret until the reveal).
func photoOptions(people []*store.DirEntry) []store.PayloadOption {
	opts := make([]store.PayloadOption, len(people))
	for i, p := range people {
		id := p.ID
		opts[i] = store.PayloadOption{Image: photo(p), Ref: &id}
	}
	return opts
}

// codeWeight: short code questions together about as frequent as two regular question types.
const codeWeight = 0.6

var codeTemplates = []Template{
	{Key: "photo_code", MinTier: 2, MinLevel: 5, Shortcodes: true, Weight: codeWeight, Difficulty: 2, Condition: "shortcodes,photo,code",
		Pool:     func(d *Directory) []*store.DirEntry { return d.coded },
		Eligible: func(d *Directory, u *store.DirEntry) bool { return u.PhotoKey != nil && d.hasCode(u) },
		Build: func(b *builder) (*Generated, bool) {
			people := b.pickCoded(b.subject, b.d.coded, 3)
			if people == nil {
				return nil, false
			}
			return b.finish("photo_code", "Welches Kürzel hat diese Person?", "Which short code does this person have?",
				photo(b.subject), codeOptions(people)), true
		}},
	{Key: "dept_code", MinTier: 2, MinLevel: 5, Shortcodes: true, Weight: codeWeight, Difficulty: 2, Condition: "shortcodes,code,department,departments>=2",
		Pool: func(d *Directory) []*store.DirEntry { return d.coded },
		Eligible: func(d *Directory, u *store.DirEntry) bool {
			return d.hasCode(u) && u.DepartmentID != nil && u.Department != nil && len(d.depts) >= 2
		},
		Build: func(b *builder) (*Generated, bool) {
			// distractors from other departments (not even as additional) – otherwise several answers would be correct.
			var others []*store.DirEntry
			for _, x := range b.d.coded {
				if !x.InDepartment(*b.subject.DepartmentID) {
					others = append(others, x)
				}
			}
			people := b.pickCoded(b.subject, others, 3)
			if people == nil {
				return nil, false
			}
			dep := *b.subject.Department
			return b.finish("dept_code", "Welches Kürzel gehört zu jemandem aus der Abteilung "+dep+"?",
				"Which short code belongs to someone from the "+dep+" department?", "", codeOptions(people)), true
		}},
	{Key: "code_photo", MinTier: 2, MinLevel: 5, Shortcodes: true, Weight: codeWeight, Difficulty: 3, PhotoOnly: true,
		Condition: "shortcodes,code,photo,distractorPhotos",
		Pool:      func(d *Directory) []*store.DirEntry { return d.coded },
		Eligible:  func(d *Directory, u *store.DirEntry) bool { return u.PhotoKey != nil && d.hasCode(u) },
		Build: func(b *builder) (*Generated, bool) {
			var withPhoto []*store.DirEntry
			for _, x := range b.d.coded {
				if x.PhotoKey != nil {
					withPhoto = append(withPhoto, x)
				}
			}
			// from level 8 people with a similar short code/name ("Who has MAS?" – Matthias Schneider or Martin Sauer);
			// photos as answers → all of the subject's gender
			people := b.pickCoded(b.subject, b.genderClass(b.subject, withPhoto), 3)
			if people == nil {
				return nil, false
			}
			c := b.subject.Code
			return b.finish("code_photo", "Wer hat das Kürzel "+c+"?", "Who has the short code "+c+"?", "",
				photoOptions(people)), true
		}},
}
