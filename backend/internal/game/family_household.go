package game

import (
	"strings"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/store"
)

// ---- Family edition: household question ("Zu welcher Familie gehört Anja?") ----
//
// The answer is the "Familie <label>" of the subject's household (family.Graph.HouseholdOf); the label is the
// surname, plus the head's given name when several visible households share it ("Familie Brandt (Bernd)"). The
// distractors are other visible households' labels (similar ones – other Brandts – first). Fewer than 4 labels →
// no question. A subject whose surname alone names the household (unique surname) would give the answer away:
// asked by given name with their photo (no photo → not eligible).

func householdLabels(label string) (string, string) {
	if i := strings.Index(label, " ("); i > 0 { // "Brandt (Bernd)" → "The Brandt family (Bernd)"
		return "Familie " + label, "The " + label[:i] + " family" + label[i:]
	}
	return "Familie " + label, "The " + label + " family"
}

// householdOf: the subject's household and its label ("" when it has none for this viewer).
func (d *Directory) householdOf(fp *famPerson) (*family.Household, string) {
	h := d.fam.g.HouseholdOf(fp.p.ID)
	if h == nil {
		return nil, ""
	}
	return h, d.fam.hhLabel[h.ID]
}

// householdGivesAway: the label is the plain surname and the subject carries it → ask by given name + photo.
func householdGivesAway(fp *famPerson, label string) bool {
	return strings.EqualFold(strings.TrimSpace(fp.p.Surname), label)
}

func householdTemplate() Template {
	return Template{Key: "fam_household", MinTier: 2, Difficulty: 2, Condition: "household(label),households>=4",
		Eligible: famOK(func(d *Directory, fp *famPerson) bool {
			if len(d.fam.hhLabels) < 4 {
				return false
			}
			_, label := d.householdOf(fp)
			if label == "" {
				return false
			}
			return !householdGivesAway(fp, label) || (fp.entry.PhotoKey != nil && strings.TrimSpace(fp.p.ShownGivenName()) != "")
		}),
		Build: func(b *builder) (*Generated, bool) {
			fp := b.sfp()
			h, label := b.d.householdOf(fp)
			if label == "" {
				return nil, false
			}
			opts := b.textOptions(label, b.d.fam.hhLabels)
			if opts == nil {
				return nil, false
			}
			for i := range opts {
				opts[i].De, opts[i].En = householdLabels(opts[i].De)
			}
			n, image := b.subject.Name, ""
			if householdGivesAway(fp, label) {
				if fp.entry.PhotoKey == nil {
					return nil, false
				}
				n, image = strings.TrimSpace(fp.p.ShownGivenName()), photo(b.subject)
			}
			de, en := "Zu welcher Familie gehört "+n+"?", "Which family does "+n+" belong to?"
			if fp.deceased() {
				de, en = "Zu welcher Familie gehörte "+n+"?", "Which family did "+n+" belong to?"
			}
			g := b.finish("fam_household", de, en, image, opts)
			g.Reveal = famReveal(b.d, b.subject.ID)
			g.Reveal.Household, g.Reveal.HouseholdEn = householdLabels(label)
			// proof: the other members the viewer sees
			var others []store.RevealPerson
			for _, p := range famProof(b.d, b.subject.ID, h.Members) {
				if p.ID != b.subject.ID {
					others = append(others, p)
				}
			}
			g.Reveal.People = others
			return g, true
		}}
}
