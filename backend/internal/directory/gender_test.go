package directory

import "testing"

func TestInferGender(t *testing.T) {
	cases := []struct{ given, display, want string }{
		{"Peter", "", "m"}, {"Anna", "", "f"}, {"Sören", "", "m"}, {"Soeren", "", "m"}, {"Jörg", "", "m"}, {"Joerg", "", "m"},
		{"José", "", "m"}, {"Jose", "", "m"}, {"Hans-Peter", "", "m"}, {"Anna Maria", "", "f"}, {"Anna-Lena", "", "f"},
		{"Karl Maria", "", "m"}, {"Marie-Luc", "", "x"}, {"Maria José", "", "x"}, {"Maria", "", "f"}, {"Marie Sophie", "", "f"},
		// ambiguous / unisex
		{"Kim", "", "x"}, {"Andrea", "", "x"}, {"Sascha", "", "x"}, {"Robin", "", "x"}, {"Alex", "", "x"}, {"Simone", "", "x"},
		{"Kim-Lea", "", "x"}, {"Luca", "", "x"},
		// unknown
		{"Xyzzy", "", "x"}, {"", "", "x"},
		// display name fallback
		{"", "Müller, Peter", "m"}, {"", "Julia Schmidt", "f"}, {"  ", "Dr", "x"},
		{"MICHAEL", "", "m"}, {"sarah", "", "f"}, {"Mehmet", "", "m"}, {"Zeynep", "", "f"}, {"Priya", "", "f"},
	}
	for _, c := range cases {
		if got := InferGender(c.given, c.display); got != c.want {
			t.Errorf("InferGender(%q, %q) = %q, want %q", c.given, c.display, got, c.want)
		}
	}
}

func TestGenderListConsistency(t *testing.T) {
	if len(genderNames) < 1000 {
		t.Fatalf("name list too small: %d", len(genderNames))
	}
	for _, n := range []string{"kim", "andrea", "sascha"} {
		if genderNames[n] != GenderUnknown {
			t.Errorf("%s should be ambiguous, got %q", n, genderNames[n])
		}
	}
}

// Names seen as "unknown" in a real tenant (photo/override had to fill in) are now in the list.
func TestInferGenderAddedNames(t *testing.T) {
	for name, want := range map[string]string{"Claire": GenderFemale, "Kiara": GenderFemale, "Naima": GenderFemale,
		"Nicolas": GenderMale, "Dmytro-Orest": GenderMale, "Matěj": GenderMale, "Yash": GenderMale, "Luca": GenderUnknown} {
		if got := InferGender(name, ""); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}
