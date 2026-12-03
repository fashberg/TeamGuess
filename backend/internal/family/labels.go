package family

import (
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// genders
const (
	GenderMale    = "m"
	GenderFemale  = "f"
	GenderNeutral = "x"
)

// gform picks the male/female/neutral form by gender.
func gform(gender, m, f, x string) string {
	switch gender {
	case GenderMale:
		return m
	case GenderFemale:
		return f
	}
	return x
}

func genderOf(p *Person) string {
	if p == nil {
		return GenderNeutral
	}
	return p.Gender
}

// Label: German ("de") or English label of b's role relative to a ("b is a's …"); of = b (gender, species).
// Returns "" for an empty/self relationship.
func (g *Graph) Label(k Kinship, lang string, of *Person) string {
	en := lang == "en"
	gen := genderOf(of)
	switch k.Direct {
	case DirectSelf:
		return ""
	case DirectPartner:
		if en {
			switch {
			case k.Married && k.Current:
				return gform(gen, "husband", "wife", "spouse")
			case k.Married:
				return gform(gen, "ex-husband", "ex-wife", "ex-spouse")
			case k.Current:
				return "partner"
			}
			return "ex-partner"
		}
		switch {
		case k.Married && k.Current:
			return gform(gen, "Ehemann", "Ehefrau", "Ehepartner:in")
		case k.Married:
			return gform(gen, "Ex-Mann", "Ex-Frau", "Ex-Ehepartner:in")
		case k.Current:
			return gform(gen, "Partner", "Partnerin", "Partner:in")
		}
		return gform(gen, "Ex-Partner", "Ex-Partnerin", "Ex-Partner:in")
	case DirectGodparent:
		if en {
			return gform(gen, "godfather", "godmother", "godparent")
		}
		return gform(gen, "Patenonkel", "Patentante", "Pate oder Patin")
	case DirectGodchild:
		if en {
			return "godchild"
		}
		return "Patenkind"
	case DirectPet:
		species := ""
		if of != nil {
			species = strings.TrimSpace(of.Species)
		}
		if en {
			if species == "" {
				return "pet"
			}
			return "pet (" + SpeciesEN(species) + ")"
		}
		if species == "" {
			return "Haustier"
		}
		return "Haustier (" + species + ")"
	case DirectOwner:
		if en {
			return "owner"
		}
		return gform(gen, "Besitzer", "Besitzerin", "Besitzer:in")
	case DirectFriend:
		if en {
			return "friend"
		}
		return gform(gen, "Freund", "Freundin", "Freund:in")
	case DirectColleague:
		if en {
			return "colleague"
		}
		return gform(gen, "Kollege", "Kollegin", "Kolleg:in")
	case DirectNeighbor:
		if en {
			return "neighbor"
		}
		return gform(gen, "Nachbar", "Nachbarin", "Nachbar:in")
	case DirectBoss:
		if en {
			return "boss"
		}
		return gform(gen, "Chef", "Chefin", "Chef:in")
	case DirectEmployee:
		if en {
			return "employee"
		}
		return gform(gen, "Mitarbeiter", "Mitarbeiterin", "Mitarbeiter:in")
	}
	switch k.Affinal {
	case "":
		return BloodLabel(k.Up, k.Down, k.Half, lang, gen)
	case AffCoSiblingInLaw:
		// no English word: say the path ("sister-in-law's husband", "brother-in-law's brother")
		if en {
			via := g.Persons[k.ViaID]
			inLaw := gform(genderOf(via), "brother-in-law", "sister-in-law", "sibling-in-law")
			if k.Down == 0 {
				return inLaw + "'s " + gform(gen, "husband", "wife", "spouse")
			}
			return inLaw + "'s " + gform(gen, "brother", "sister", "sibling")
		}
		return gform(gen, "Schwippschwager", "Schwippschwägerin", "Schwippschwager:in")
	case AffStepSibling:
		if en {
			return gform(gen, "stepbrother", "stepsister", "step-sibling")
		}
		return gform(gen, "Stiefbruder", "Stiefschwester", "Stiefgeschwister")
	case AffPartnerRel:
		// b is a blood relative of a's partner (via)
		switch {
		case k.Up == 0 && k.Down == 1: // partner's child (not a's own)
			if en {
				return gform(gen, "stepson", "stepdaughter", "stepchild")
			}
			return gform(gen, "Stiefsohn", "Stieftochter", "Stiefkind")
		case k.Married && k.Up == 1 && k.Down == 0:
			if en {
				return gform(gen, "father-in-law", "mother-in-law", "parent-in-law")
			}
			return gform(gen, "Schwiegervater", "Schwiegermutter", "Schwiegerelternteil")
		case k.Married && k.Up == 1 && k.Down == 1:
			return inLawSibling(gen, en)
		case k.Married:
			base := BloodLabel(k.Up, k.Down, k.Half, lang, gen)
			if en {
				return base + " by marriage"
			}
			return base + " (angeheiratet)"
		}
		// unmarried: "Mutter des Partners" / "partner's mother"
		base := BloodLabel(k.Up, k.Down, k.Half, lang, gen)
		via := g.Persons[k.ViaID]
		if en {
			return "partner's " + base
		}
		return base + " " + genitive(gform(genderOf(via), "Partner", "Partnerin", "Partner:in"), genderOf(via))
	case AffRelPartner:
		// b is the partner of a's blood relative (via)
		switch {
		case k.Up == 1 && k.Down == 0: // partner of a's parent (not a's parent)
			if en {
				return gform(gen, "stepfather", "stepmother", "step-parent")
			}
			return gform(gen, "Stiefvater", "Stiefmutter", "Stiefelternteil")
		case k.Married && k.Up == 0 && k.Down == 1:
			if en {
				return gform(gen, "son-in-law", "daughter-in-law", "child-in-law")
			}
			return gform(gen, "Schwiegersohn", "Schwiegertochter", "Schwiegerkind")
		case k.Married && k.Up == 1 && k.Down == 1:
			return inLawSibling(gen, en)
		case k.Married:
			// b takes the role of the relative's pattern with b's own gender: "Tante (angeheiratet)"
			base := BloodLabel(k.Up, k.Down, false, lang, gen)
			if en {
				return base + " by marriage"
			}
			return base + " (angeheiratet)"
		}
		// unmarried: "Partner der Tochter" / "daughter's partner"
		via := g.Persons[k.ViaID]
		relLabel := BloodLabel(k.Up, k.Down, k.Half, lang, genderOf(via))
		if en {
			return relLabel + "'s partner"
		}
		return gform(gen, "Partner", "Partnerin", "Partner:in") + " " + genitive(relLabel, genderOf(via))
	}
	return ""
}

func inLawSibling(gen string, en bool) string {
	if en {
		return gform(gen, "brother-in-law", "sister-in-law", "sibling-in-law")
	}
	return gform(gen, "Schwager", "Schwägerin", "Schwager oder Schwägerin")
}

// genitive: German genitive phrase "des Bruders" / "der Tochter" for a label (best effort).
func genitive(label, gender string) string {
	if gender == GenderFemale {
		return "der " + label
	}
	if strings.ContainsAny(label, ": ") {
		return "von " + label
	}
	irregular := map[string]string{
		"Sohn": "des Sohnes", "Kind": "des Kindes", "Neffe": "des Neffen", "Partner": "des Partners",
		"Enkelkind": "des Enkelkindes", "Geschwister": "des Geschwisters", "Halbgeschwister": "des Halbgeschwisters",
	}
	if s, ok := irregular[label]; ok {
		return s
	}
	if strings.HasSuffix(label, "neffe") {
		return "des " + label + "n"
	}
	return "des " + label + "s"
}

// BloodLabel: label for a blood relationship (u steps up from a to the common ancestor, d steps down to b).
func BloodLabel(u, d int, half bool, lang, gender string) string {
	if lang == "en" {
		return bloodEN(u, d, half, gender)
	}
	return bloodDE(u, d, half, gender)
}

func bloodDE(u, d int, half bool, gen string) string {
	switch {
	case u == 1 && d == 0:
		return gform(gen, "Vater", "Mutter", "Elternteil")
	case d == 0:
		p := grossPrefix(u)
		return gform(gen, p+"vater", p+"mutter", p+"elternteil")
	case u == 0 && d == 1:
		return gform(gen, "Sohn", "Tochter", "Kind")
	case u == 0:
		p := "Enkel"
		if d >= 3 {
			p = strings.Repeat("Ur-", d-3) + "Urenkel"
		}
		return gform(gen, p, p+"in", p+"kind")
	case u == 1 && d == 1:
		if half {
			return gform(gen, "Halbbruder", "Halbschwester", "Halbgeschwister")
		}
		return gform(gen, "Bruder", "Schwester", "Geschwister")
	case d == 1:
		if u == 2 {
			return gform(gen, "Onkel", "Tante", "Onkel oder Tante")
		}
		p := grossPrefix(u - 1)
		return gform(gen, p+"onkel", p+"tante", p+"onkel oder -tante")
	case u == 1:
		if d == 2 {
			return gform(gen, "Neffe", "Nichte", "Neffe oder Nichte")
		}
		p := grossPrefix(d - 1)
		return gform(gen, p+"neffe", p+"nichte", p+"neffe oder -nichte")
	case u == 2 && d == 2:
		return gform(gen, "Cousin", "Cousine", "Cousin oder Cousine")
	case u == 3 && d == 2:
		return gform(gen, "Onkel 2. Grades (Cousin der Eltern)", "Tante 2. Grades (Cousine der Eltern)", "Onkel oder Tante 2. Grades (Cousin/Cousine der Eltern)")
	case u == 2 && d == 3:
		return gform(gen, "Neffe 2. Grades (Kind von Cousin/Cousine)", "Nichte 2. Grades (Kind von Cousin/Cousine)", "Neffe oder Nichte 2. Grades (Kind von Cousin/Cousine)")
	}
	degree := min(u, d) - 1
	removed := u - d
	if removed < 0 {
		removed = -removed
	}
	base := gform(gen, "Cousin", "Cousine", "Cousin oder Cousine")
	if removed == 0 {
		return fmt.Sprintf("%s %d. Grades", base, degree)
	}
	return fmt.Sprintf("%s %d. Grades, %d× entfernt", base, degree, removed)
}

// grossPrefix: 2 → "Groß", 3 → "Urgroß", 4 → "Ur-Urgroß", 5 → "Ur-Ur-Urgroß".
func grossPrefix(n int) string {
	switch {
	case n <= 2:
		return "Groß"
	case n == 3:
		return "Urgroß"
	}
	return strings.Repeat("Ur-", n-3) + "Urgroß"
}

func bloodEN(u, d int, half bool, gen string) string {
	great := func(n int) string {
		if n <= 0 {
			return ""
		}
		return strings.Repeat("great-", n)
	}
	switch {
	case u == 1 && d == 0:
		return gform(gen, "father", "mother", "parent")
	case d == 0:
		p := great(u - 2)
		return gform(gen, p+"grandfather", p+"grandmother", p+"grandparent")
	case u == 0 && d == 1:
		return gform(gen, "son", "daughter", "child")
	case u == 0:
		p := great(d - 2)
		return gform(gen, p+"grandson", p+"granddaughter", p+"grandchild")
	case u == 1 && d == 1:
		if half {
			return gform(gen, "half-brother", "half-sister", "half-sibling")
		}
		return gform(gen, "brother", "sister", "sibling")
	case d == 1:
		p := great(u - 2)
		return gform(gen, p+"uncle", p+"aunt", p+"aunt or uncle")
	case u == 1:
		p := great(d - 2)
		return gform(gen, p+"nephew", p+"niece", p+"nibling")
	}
	degree := min(u, d) - 1
	removed := u - d
	if removed < 0 {
		removed = -removed
	}
	ordinals := []string{"", "first", "second", "third", "fourth"}
	ord := fmt.Sprintf("%dth", degree)
	if degree < len(ordinals) {
		ord = ordinals[degree]
	}
	switch removed {
	case 0:
		return ord + " cousin"
	case 1:
		return ord + " cousin once removed"
	case 2:
		return ord + " cousin twice removed"
	}
	return fmt.Sprintf("%s cousin %d× removed", ord, removed)
}

// SpeciesEN: English name of a (German, free-text) species; unknown values are returned unchanged.
func SpeciesEN(s string) string {
	m := map[string]string{
		"hund": "dog", "katze": "cat", "kater": "cat", "pferd": "horse", "pony": "pony", "kaninchen": "rabbit",
		"hase": "rabbit", "meerschweinchen": "guinea pig", "hamster": "hamster", "vogel": "bird",
		"wellensittich": "budgie", "papagei": "parrot", "fisch": "fish", "schildkröte": "tortoise",
		"maus": "mouse", "ratte": "rat", "schlange": "snake", "huhn": "chicken", "esel": "donkey",
		"leguan": "iguana", "echse": "lizard", "hummer": "lobster", "goldfisch": "goldfish", "kanarienvogel": "canary",
		"frettchen": "ferret", "chinchilla": "chinchilla", "igel": "hedgehog", "ente": "duck", "gans": "goose",
		"ziege": "goat", "schaf": "sheep", "schwein": "pig", "kuh": "cow", "spinne": "spider", "axolotl": "axolotl",
	}
	if v, ok := m[strings.ToLower(strings.TrimSpace(s))]; ok {
		return v
	}
	return s
}

// LabelYour: label with possessive ("deine Nichte" / "your niece"); "" when the label is empty.
func (g *Graph) LabelYour(k Kinship, lang string, of *Person) string {
	l := g.Label(k, lang, of)
	if l == "" {
		return ""
	}
	if lang == "en" {
		return "your " + l
	}
	// genitive phrases put the possessive inside: "Vater deiner Partnerin", "Partnerin deines Bruders"
	if i := strings.Index(l, " der "); i >= 0 {
		return l[:i] + " deiner " + l[i+len(" der "):]
	}
	if i := strings.Index(l, " des "); i >= 0 {
		return l[:i] + " deines " + l[i+len(" des "):]
	}
	return possessiveDE(l, genderOf(of)) + " " + l
}

// possessiveDE: "dein" / "deine" / "dein:e" matching the grammatical gender of the label.
func possessiveDE(label, gender string) string {
	if neuterDE(label) { // grammatical gender wins: "dein Patenkind" also for a girl
		return "dein"
	}
	switch gender {
	case GenderFemale:
		return "deine"
	case GenderMale:
		return "dein"
	}
	if strings.Contains(label, ":") || strings.Contains(label, " oder ") || strings.HasPrefix(label, "Pate") {
		return "dein:e"
	}
	return "dein" // Elternteil, Kind, Enkelkind, Geschwister, Patenkind, Haustier …
}

// neuterDE: the label's noun is neuter (Kind, Patenkind, Enkelkind, Geschwister, Elternteil, Haustier …).
func neuterDE(label string) bool {
	w := strings.ToLower(strings.Fields(label + " ")[0])
	for _, suf := range []string{"kind", "geschwister", "elternteil", "haustier"} {
		if strings.HasSuffix(w, suf) {
			return true
		}
	}
	return false
}

// LabelOf: convenience – Label of Kinship(a, b) with b's gender; "" if unrelated.
func (g *Graph) LabelOf(a, b uuid.UUID, lang string) string {
	k, ok := g.Kinship(a, b)
	if !ok {
		return ""
	}
	return g.Label(k, lang, g.Persons[b])
}
