package game

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/family"
)

func overlapFor(t *testing.T, d *Directory, creator uuid.UUID, text, category string) *AutoOverlap {
	t.Helper()
	return DetectAutoOverlap(d, creator, OverlapInput{Text: text, Category: category})
}

func TestAutoOverlapFamilyRefused(t *testing.T) {
	f := newFamFix()
	f.link("stefan") // owns the dog Rocky
	d := f.dir()
	sabine, stefan := f.users["sabine"], f.users["stefan"]
	cases := []struct {
		creator  uuid.UUID
		text     string
		category string
		topic    string
		tmpl     string // template prefix
	}{
		{sabine, "Wer hat am 13.09 Geburtstag?", "personal", "birthday", "fam_birthday_"},
		{sabine, "Wer hat am 15. Januar Geburtstag?", "personal", "birthday", "fam_birthday_"},
		{sabine, "Whose birthday is on January 15?", "personal", "birthday", "fam_birthday_"},
		{sabine, "In welchem Monat hat Thomas Hoffmann Geburtstag?", "general", "birthday", "fam_birthday_"},
		{sabine, "Wer von uns ist 46 Jahre alt?", "personal", "age", "fam_"},
		{sabine, "In welchem Jahr bin ich geboren?", "personal", "age", "fam_"},
		{sabine, "Wie viele Kinder habe ich? Wer hat zwei Kinder?", "personal", "count_children", "fam_count_children"},
		{sabine, "Wer ist die Mutter von Lena?", "personal", "parents", "fam_"},
		{sabine, "Mit wem ist Markus verheiratet?", "personal", "partner", "fam_partner_of"},
		{sabine, "In welchem Jahr haben Markus und ich geheiratet?", "personal", "wedding", "fam_"},
		{sabine, "Wieviele Jahre sind Markus und ich verheiratet?", "personal", "wedding", "fam_"},
		{sabine, "Wie viele Jahre sind Thomas Hoffmann und Sabine schon verheiratet?", "general", "wedding", "fam_"},
		{sabine, "Wer ist die Patentante von Mia?", "personal", "godparents", "fam_god"},
		{sabine, "Wie lautet mein Mädchenname?", "personal", "maiden_name", "fam_maiden_"},
		{sabine, "Wo wohnt Sabine?", "personal", "residence", "fam_residence"},
		{sabine, "Was bin ich von Beruf?", "personal", "profession", "fam_profession"},
		{stefan, "Wer hat einen Hund namens Rocky?", "personal", "pets", "fam_pet_"},
	}
	for _, c := range cases {
		ov := overlapFor(t, d, c.creator, c.text, c.category)
		if ov == nil || !ov.Hard || ov.Reason != OverlapExists {
			t.Errorf("%q: want a refusal, got %+v", c.text, ov)
			continue
		}
		if ov.Topic != c.topic || !strings.HasPrefix(ov.Template, c.tmpl) {
			t.Errorf("%q: topic/template %s/%s, want %s/%s*", c.text, ov.Topic, ov.Template, c.topic, c.tmpl)
		}
		if ov.Source != SourceFamilyTree || ov.ExampleDe == "" || ov.ExampleEn == "" || len(ov.SuggestionsDe) == 0 ||
			len(ov.SuggestionsDe) != len(ov.SuggestionsEn) {
			t.Errorf("%q: incomplete notice %+v", c.text, ov)
		}
	}
	// the example is a real automatic question about the creator
	ov := overlapFor(t, d, sabine, "Wer hat am 13.09 Geburtstag?", "personal")
	if ov.ExampleDe != "Wer hat am 15. Januar Geburtstag?" && ov.ExampleDe != "In welchem Monat hat Sabine Weber Geburtstag?" {
		t.Errorf("example not about Sabine: %q", ov.ExampleDe)
	}
}

func TestAutoOverlapFamilyAllowed(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	sabine := f.users["sabine"]
	for _, text := range []string{
		"Wer war schon mal in Australien?",
		"Wer hat als Kind Geige gespielt?",
		"Who has been to Australia?",
		"Who played the violin as a child?",
		"Wer hat an seinem 18. Geburtstag eine Weltreise gemacht?",
		"Wer hat zum Geburtstag einen Fallschirmsprung geschenkt bekommen?",
		"Who got a parachute jump for their birthday?",
		"Wer hatte als Kind einen Hamster?",
		"Wer hat Angst vor Hunden?",
		"Wer hat schon mal in einem Zelt gewohnt?",
		"Wer wohnt in einem Haus mit Garten?",
		"Wer hatte in der Schule den Spitznamen Blitz?",
		"Wer spricht fünf Sprachen?",
		"Wer ist mit einem Fußballprofi befreundet?",
		"Wer wollte als Kind Astronaut werden?",
		"Wer hat schon mal einen Marathon unter vier Stunden geschafft?",
		"Wer ist das?", // with a picture: a childhood photo is fine – only a warning, see below
	} {
		if ov := overlapFor(t, d, sabine, text, "personal"); ov != nil && (ov.Hard || text != "Wer ist das?") {
			t.Errorf("%q: unexpected overlap %+v", text, ov)
		}
	}
}

func TestAutoOverlapFamilySwitchedOffAndSoft(t *testing.T) {
	f := newFamFix()
	f.persons["klaus"].PrivateFields = []string{family.FieldBirthDate}
	f.link("klaus")
	d := f.dir()
	sabine, klaus := f.users["sabine"], f.users["klaus"]

	// the household question is not part of the catalogue → never refused
	if ov := overlapFor(t, d, sabine, "Zu welcher Familie gehört Lena?", "personal"); ov != nil {
		t.Errorf("household (switched off) triggered: %+v", ov)
	}
	// both birthday templates disabled for Sabine (reports / admin) → no refusal
	sp := d.Get(sabine).ID.String()
	ov := DetectAutoOverlap(d, sabine, OverlapInput{Text: "Wer hat am 15. Januar Geburtstag?", Category: "personal",
		Disabled: map[string]bool{"fam_birthday_who|" + sp: true, "fam_birthday_month|" + sp: true}})
	if ov != nil {
		t.Errorf("disabled templates triggered: %+v", ov)
	}
	// Klaus' birth date is private → no automatic question about him: a warning to confirm, no refusal
	ov = overlapFor(t, d, klaus, "Wer hat am 1. September Geburtstag?", "personal")
	if ov == nil || ov.Hard || ov.Reason != OverlapMissingData || ov.ExampleDe != "In welchem Monat hat Klaus Hoffmann Geburtstag?" {
		t.Errorf("missing data: %+v", ov)
	}
	// weak match → warning only
	ov = overlapFor(t, d, sabine, "Wer ist die Jüngste in der Runde?", "personal")
	if ov == nil || ov.Hard || ov.Reason != OverlapUncertain {
		t.Errorf("weak match: %+v", ov)
	}
	// general question about nobody in particular → warning only
	ov = overlapFor(t, d, sabine, "Wie viele Kinder hat eine durchschnittliche Familie?", "general")
	if ov == nil || ov.Hard {
		t.Errorf("general without names: %+v", ov)
	}
}

func TestAutoOverlapCompany(t *testing.T) {
	entries, player := testDirectory(30)
	d := NewDirectory(entries)
	other := entries[1].Name
	refused := []struct{ text, category, topic string }{
		{"In welcher Abteilung arbeitet " + other + "?", "general", "department"},
		{"Wer arbeitet in der Abteilung IT?", "personal", "department"},
		{"Which department does " + other + " work in?", "general", "department"},
		{"Seit wann bin ich schon bei uns?", "personal", "tenure"},
		{"Wer ist am längsten in der Firma?", "personal", "tenure"},
		{"Welche Position hat " + other + "?", "general", "job_title"},
		{"Wer ist die Führungskraft von " + other + "?", "personal", "manager"},
	}
	for _, c := range refused {
		ov := overlapFor(t, d, player, c.text, c.category)
		if ov == nil || !ov.Hard || ov.Topic != c.topic {
			t.Errorf("%q: want refusal (%s), got %+v", c.text, c.topic, ov)
			continue
		}
		if ov.Source == SourceFamilyTree || ov.ExampleDe == "" || len(ov.SuggestionsEn) == 0 {
			t.Errorf("%q: notice %+v", c.text, ov)
		}
		if strings.Contains(strings.Join(ov.SuggestionsDe, " "), "Familie") {
			t.Errorf("%q: family wording in a company suggestion", c.text)
		}
	}
	for _, text := range []string{
		"Wer hat am 13.09 Geburtstag?", // no birthday questions in the company edition
		"Wer war schon mal in Australien?",
		"Wer hat als Kind Geige gespielt?",
		"Welche Abteilung hat die beste Kaffeemaschine?",
		"Wer hatte vor diesem Job den ungewöhnlichsten Beruf?",
		"Welches Kürzel hat " + other + "?", // short codes off for this tenant
	} {
		if ov := overlapFor(t, d, player, text, "personal"); ov != nil {
			t.Errorf("%q: unexpected overlap %+v", text, ov)
		}
	}
	// short codes on → the short-code questions exist
	if ov := DetectAutoOverlap(d, player, OverlapInput{Text: "Welches Kürzel hat " + other + "?", Category: "general", Shortcodes: true}); ov == nil {
		t.Error("short code question not detected with short codes on")
	}
}

func TestAutoTopicsFor(t *testing.T) {
	fam := strings.Join(AutoTopicsFor(EditionFamily, false), "|")
	if !strings.Contains(fam, "birthday") || strings.Contains(fam, "household") || strings.Contains(fam, "department") {
		t.Errorf("family topics: %s", fam)
	}
	co := strings.Join(AutoTopicsFor(EditionCompany, false), "|")
	if !strings.Contains(co, "department") || strings.Contains(co, "short codes") || strings.Contains(co, "birthday") {
		t.Errorf("company topics: %s", co)
	}
	if !strings.Contains(strings.Join(AutoTopicsFor(EditionCompany, true), "|"), "short codes") {
		t.Error("short codes missing with the switch on")
	}
}

// Suggestions (category company) are checked like general questions: the named people give the example.
func TestAutoOverlapSuggestions(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	for _, c := range []struct{ text, topic string }{
		{"Wie alt ist Thomas Hoffmann?", "age"},
		{"Wieviele Jahre sind Sabine und Markus verheiratet?", "wedding"},
	} {
		ov := DetectAutoOverlap(d, f.users["bernd"], OverlapInput{Text: c.text, Category: overlapCategory(CategoryCompany)})
		if ov == nil || !ov.Hard || ov.Topic != c.topic {
			t.Errorf("%q: %+v", c.text, ov)
			continue
		}
		if r := OverlapReason(*ov, "de"); !strings.Contains(r, "automatisch gefragt") || !strings.Contains(r, ov.ExampleDe) {
			t.Errorf("reason: %q", r)
		}
	}
}
