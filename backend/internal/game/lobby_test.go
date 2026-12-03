package game

import "testing"

func TestHasSecondPerson(t *testing.T) {
	for text, want := range map[string]bool{
		"Wer ist deine Tante?":                  true,
		"Wie viele Kinder hast du?":             true,
		"Who is your cousin?":                   true,
		"Which of them have you met?":           true,
		"Du bist Enkelin von …":                 true,
		"Wer ist das?":                          false,
		"Who is this?":                          false,
		"Wie viele Kolleg:innen arbeiten in HR": false,
		"Durchwahl, Dublin, Dune, Youth":        false, // only whole words
		"In welcher Abteilung arbeitet Anna?":   false,
	} {
		if got := HasSecondPerson(text); got != want {
			t.Errorf("%q: %v", text, got)
		}
	}
}
