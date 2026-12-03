package directory

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Gender inference from given names (company edition): the effective gender of a colleague is used to pick
// distractors of the same gender for person questions ("Who is Peter Müller?" → photos of three other men).
// It is never shown to players. Admins/moderators can override it (users.overrides "gender").

// gender values (same letters as family.Gender*)
const (
	GenderMale    = "m"
	GenderFemale  = "f"
	GenderUnknown = "x" // ambiguous, unisex or not in the list
)

//go:embed gender_names.txt
var genderNamesTxt string

var genderNames = parseGenderNames(genderNamesTxt)

// genderListVersion: short hash of the name list – part of GenderKey, so editing the list makes the next refresh
// (API start: BackfillGenders) recompute every stored inferred gender, not only those of renamed people.
var genderListVersion = func() string {
	h := sha256.Sum256([]byte(genderNamesTxt))
	return hex.EncodeToString(h[:4])
}()

func parseGenderNames(txt string) map[string]string {
	m := map[string]string{}
	section := ""
	var unisex []string
	for _, line := range strings.Split(txt, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.Trim(line, "[]")
			continue
		}
		for _, n := range strings.Fields(line) {
			n = strings.ToLower(n)
			switch section {
			case GenderUnknown:
				unisex = append(unisex, n)
			case GenderMale, GenderFemale:
				for _, k := range []string{n, foldName(n)} {
					if prev, ok := m[k]; ok && prev != section {
						m[k] = GenderUnknown // listed for both genders → ambiguous
					} else {
						m[k] = section
					}
				}
			}
		}
	}
	for _, n := range unisex { // [x] always wins
		m[n], m[foldName(n)] = GenderUnknown, GenderUnknown
	}
	return m
}

// foldName: lower case without diacritics ("Sören" → "soren", "José" → "jose"); ß → ss.
func foldName(s string) string {
	s = strings.ReplaceAll(strings.ToLower(s), "ß", "ss")
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, err := transform.String(t, s)
	if err != nil {
		return s
	}
	return out
}

func lookupName(n string) string {
	n = strings.ToLower(strings.Trim(n, ".'’()"))
	if n == "" {
		return ""
	}
	if g, ok := genderNames[n]; ok {
		return g
	}
	if g, ok := genderNames[foldName(n)]; ok {
		return g
	}
	// German transliterations: "Joerg" → "jörg", "Juergen" → "jürgen"
	r := strings.NewReplacer("ae", "ä", "oe", "ö", "ue", "ü")
	if g, ok := genderNames[r.Replace(n)]; ok {
		return g
	}
	return ""
}

// InferGender: gender from a given name – m | f | x (unknown/ambiguous). Compound names ("Hans-Peter",
// "Anna Maria") are decided by their first known part; "Maria"/"Marie" followed by a male name ("Marie-Luc",
// "Maria José") is ambiguous. Without a given name the first word of the display name is used ("Müller, Peter"
// → "Peter").
func InferGender(givenName, displayName string) string {
	name := strings.TrimSpace(givenName)
	if name == "" {
		d := strings.TrimSpace(displayName)
		if i := strings.Index(d, ","); i >= 0 {
			d = strings.TrimSpace(d[i+1:])
		}
		if f := strings.Fields(d); len(f) > 0 {
			name = f[0]
		}
	}
	parts := strings.FieldsFunc(name, func(r rune) bool { return r == ' ' || r == '-' || r == '_' || r == '/' })
	first := ""
	for i, p := range parts {
		g := lookupName(p)
		if g == "" {
			continue
		}
		if first == "" {
			if g == GenderUnknown {
				return GenderUnknown // ambiguous first name decides ("Kim-Lea" stays unknown)
			}
			first = g
			if f := foldName(p); i < len(parts)-1 && (f == "maria" || f == "marie") {
				// look at the next known part: Maria + male name = male in some cultures → unknown
				for _, q := range parts[i+1:] {
					if h := lookupName(q); h == GenderMale {
						return GenderUnknown
					} else if h != "" {
						break
					}
				}
			}
			return first
		}
	}
	return GenderUnknown
}

// GenderKey: normalized input of InferGender plus the list version (stored next to the inferred value, so a refresh
// only recomputes people whose name – or the name list – changed).
func GenderKey(givenName, displayName string) string {
	return genderListVersion + ":" + strings.ToLower(strings.TrimSpace(givenName)) + "|" + strings.ToLower(strings.TrimSpace(displayName))
}

// ValidGender: m | f | x.
func ValidGender(g string) bool { return g == GenderMale || g == GenderFemale || g == GenderUnknown }
