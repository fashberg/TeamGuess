package game

import (
	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/photocolor"

	"github.com/teamguess/backend/internal/directory"
	"github.com/teamguess/backend/internal/store"
)

// Gender + Gesichts-Match in distractor selection:
//   - company person questions (pickPeople) prefer distractors of the subject's effective gender (admin override,
//     else inferred from the given name, else the apparent gender of the photo) and fall back to everyone if
//     there are too few; family questions narrow by gender in famPick where the question implies it.
//   - the look-alike score of the "similar" pools (samePeoplePoolFrom, famSimilarPool) is 67 % the photo's age
//     bracket (local age/gender model) and 33 % its colour grid (internal/photocolor: background, hair – also
//     without Gesichts-Match); the age bracket also narrows family distractors when no birth date is public.

// ageBrackets: age groups in order (store.PhotoTraits.AgeBracket).
var ageBrackets = []string{store.AgeYoung, "20-29", "30-39", "40-49", "50-59", "60-69", "70+"}

func ageIndex(b string) int {
	for i, x := range ageBrackets {
		if x == b {
			return i
		}
	}
	return -1
}

// AttachTraits sets the photo traits of all people (incl. excluded). Company: a confident photo gender ranks
// above the first-name inference (precedence override > photo > name, store.ResolveGender). Family: the gender
// prefill from the photo is stored on the person by the job (famEntry already carries it).
// A manual age group (company: users.overrides "age") replaces the photo's age bracket, also without photo traits.
func (d *Directory) AttachTraits(m map[uuid.UUID]store.PhotoTraits) {
	merged := make(map[uuid.UUID]store.PhotoTraits, len(m))
	for id, t := range m {
		merged[id] = t
	}
	for id, e := range d.all {
		if e.AgeOverride != nil && store.ValidAgeBracket(*e.AgeOverride) {
			t := merged[id]
			t.AgeBracket = *e.AgeOverride
			merged[id] = t
		}
	}
	for id, t := range merged {
		e := d.all[id]
		if e == nil {
			continue
		}
		tr := t
		if fp := d.fp(id); fp != nil && fp.p.BirthAt() != nil {
			tr.AgeBracket = "" // a known birth year (also year-only) always wins over the photo estimate
		}
		e.Traits = &tr
		if d.fam == nil {
			e.Gender, _ = store.ResolveGender(deref(e.GenderOverride), tr.ConfidentGender(),
				store.InferredGender(e.GenderInferred, e.GenderKey, e.GivenName, e.Name))
		}
	}
}

// knownGender: m or f (x/"" = unknown).
func knownGender(e *store.DirEntry) string {
	if e != nil && (e.Gender == directory.GenderMale || e.Gender == directory.GenderFemale) {
		return e.Gender
	}
	return ""
}

// traitSimilarity (0..1): how alike two photos look by their traits – same age bracket 1, adjacent 0.5.
func traitSimilarity(a, b *store.DirEntry) float64 {
	if a.Traits == nil || b.Traits == nil {
		return 0
	}
	ia, ib := ageIndex(a.Traits.AgeBracket), ageIndex(b.Traits.AgeBracket)
	if ia < 0 || ib < 0 {
		return 0
	}
	switch d := ia - ib; {
	case d == 0:
		return 1
	case d == 1 || d == -1:
		return 0.5
	}
	return 0
}

// AttachColors sets the colour grids of the people's photos (internal/photocolor).
func (d *Directory) AttachColors(m map[uuid.UUID][]byte) {
	for id, c := range m {
		if e := d.all[id]; e != nil && len(c) == photocolor.Size {
			e.Colors = c
		}
	}
}

// colorShare: share of the colour similarity (background, hair, …) in the look-alike score; the rest is the age
// bracket of the photo (Gesichts-Match). Colours work without Gesichts-Match.
const colorShare = 0.33

// lookSimilarity (0..1): how alike two photos look – 67 % age bracket (traitSimilarity), 33 % colours.
func lookSimilarity(a, b *store.DirEntry) float64 {
	return (1-colorShare)*traitSimilarity(a, b) + colorShare*photocolor.Similarity(a.Colors, b.Colors)
}

// traitWeight: weight of the look-alike score in the similar pools – same age bracket alone 0.6 (as before the
// colours), same colours alone 0.3, both 0.9.
const traitWeight = 0.9

// genderClass (company): only the people of correct's gender class (knownGender: m, f or unknown) – for templates
// that pick their distractors without pickPeople (similar names, short codes). Family: unchanged (famPick decides).
func (b *builder) genderClass(correct *store.DirEntry, people []*store.DirEntry) []*store.DirEntry {
	if b.d.fam != nil {
		return people
	}
	return sameGender(people, knownGender(correct))
}

// sameGender filters people to the given gender (knownGender: m, f or "" = unknown; nil if none match).
func sameGender(people []*store.DirEntry, g string) []*store.DirEntry {
	var out []*store.DirEntry
	for _, x := range people {
		if knownGender(x) == g {
			out = append(out, x)
		}
	}
	return out
}
