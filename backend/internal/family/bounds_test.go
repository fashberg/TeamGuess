package family

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

// Birth ranges propagate through persons without dates: the father (no birth date) of a 45-year-old is at least 55,
// so a 6-year-old can't be his mother; a parent who died long before can't be a parent of someone born later.
func TestBirthRanges(t *testing.T) {
	now := time.Now()
	ids := map[string]uuid.UUID{}
	var persons []Person
	add := func(name string, born, died *time.Time) {
		ids[name] = uuid.New()
		persons = append(persons, Person{ID: ids[name], Kind: KindPerson, GivenName: name, Birth: PDateOf(born), Death: PDateOf(died)})
	}
	ago := func(y int) *time.Time { d := now.AddDate(-y, 0, 0); return &d }
	add("Anna", ago(45), nil)    // 45
	add("Vater", nil, nil)       // Anna's father, no dates
	add("Klein", ago(6), nil)    // 6
	add("Opa", ago(80), ago(50)) // died 50 years ago
	add("Kind", ago(30), nil)
	add("Enkel", nil, nil) // Kind's child, no dates
	rels := []Relation{
		{ID: uuid.New(), Kind: RelParent, A: ids["Vater"], B: ids["Anna"]},
		{ID: uuid.New(), Kind: RelParent, A: ids["Kind"], B: ids["Enkel"]},
	}
	g := New(persons, rels)
	code := func(parent, child string, force bool) string {
		_, err := g.Validate(Normalize(Relation{ID: uuid.New(), Kind: RelParent, A: ids[parent], B: ids[child]}), ValidateOpts{Force: force})
		if err == nil {
			return ""
		}
		return err.Error()
	}
	if c := code("Klein", "Vater", true); c != ErrParentTooYoung {
		t.Errorf("6-year-old as mother of a 45-year-old's father: %q", c)
	}
	if c := code("Opa", "Kind", true); c != ErrParentDied {
		t.Errorf("died 50 years ago, child is 30: %q", c)
	}
	if c := code("Anna", "Enkel", false); c != "" { // Enkel: born after Kind turned 10 – Anna could be the other parent
		t.Errorf("Anna as other parent of Enkel: %q", c)
	}
	if c := code("Klein", "Enkel", true); c != "" { // Enkel may be a baby: Klein can't be excluded by the hard rule
		t.Logf("Klein/Enkel: %q", c)
	}
	// age ranges: Vater at least 55; Enkel at most 20 (Kind was ≥ 10)
	if lo, _, ok := g.AgeRange(ids["Vater"], now); !ok || lo < 55 {
		t.Errorf("Vater age range: %d %v", lo, ok)
	}
	if _, hi, ok := g.AgeRange(ids["Enkel"], now); !ok || hi > 20 {
		t.Errorf("Enkel age range: hi %d %v", hi, ok)
	}
	if _, _, ok := g.AgeRange(ids["Anna"], now); ok {
		t.Error("known birth date: no range")
	}
}

func TestPossessiveNeuter(t *testing.T) {
	for label, want := range map[string]string{"Patenkind": "dein", "Enkelkind": "dein", "Haustier (Katze)": "dein", "Nichte": "deine"} {
		if got := possessiveDE(label, GenderFemale); got != want {
			t.Errorf("%s: %q, want %q", label, got, want)
		}
	}
}
