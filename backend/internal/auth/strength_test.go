package auth

import "testing"

func TestPasswordStrength(t *testing.T) {
	ctx := []string{"Anna Müller", "anna.mueller@corp.test", "Familie Müller", "familie-mueller"}
	for _, c := range []struct {
		pw, want string
	}{
		{"kurz", StrengthWeak},
		{"Ab1!xY9#", StrengthWeak}, // random but shorter than 10
		{"1234567890", StrengthWeak},
		{"abcdefghijk", StrengthWeak},
		{"passwort1234", StrengthWeak}, // German common word + digits
		{"hallo12345", StrengthWeak},
		{"qwertz12345", StrengthWeak},
		{"annamueller1", StrengthWeak},       // the own name (context)
		{"Familie Müller!", StrengthWeak},    // tenant name
		{"Sommer2025!!", StrengthMedium},     // score 3
		{"ichliebedichsehr", StrengthMedium}, // score 2
		{"Tr4mpolin!x", StrengthMedium},      // score 4 but shorter than 12
		{"ein-gutes-passwort", StrengthStrong},
		{"korrekt Pferd Batterie Heftklammer", StrengthStrong},
		{"x7#Kp!2vQz9@Lm", StrengthStrong},
	} {
		if got := PasswordStrength(c.pw, ctx...); got != c.want {
			t.Errorf("%q: got %s, want %s", c.pw, got, c.want)
		}
	}
	// very long inputs are evaluated on a prefix (fast) and never weak because of the length
	long := ""
	for len(long) < 500 {
		long += "Zq8!mR2#vT6&"
	}
	if got := PasswordStrength(long); got == StrengthWeak {
		t.Errorf("long password: %s", got)
	}
	if got := PasswordStrength("\xff\xfe invalid utf8 password"); got != StrengthWeak {
		t.Errorf("invalid utf8: %s", got)
	}
}

func TestContextWords(t *testing.T) {
	got := contextWords("Jörg.Weiß@example.org")
	want := map[string]bool{"jörg.weiß": true, "jörgweiß": true, "jörg": true, "weiß": true, "joerg.weiss": true,
		"joergweiss": true, "joerg": true, "weiss": true}
	if len(got) != len(want) {
		t.Fatalf("words: %v", got)
	}
	for _, w := range got {
		if !want[w] {
			t.Errorf("unexpected word %q in %v", w, got)
		}
	}
	if contextWords("  ") != nil {
		t.Error("empty context")
	}
}
