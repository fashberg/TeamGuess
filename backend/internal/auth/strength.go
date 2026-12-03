package auth

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/trustelem/zxcvbn"
)

// Password strength classes stored in local_credentials.password_strength. Only the class is ever stored next to
// the bcrypt hash – never the password or its zxcvbn details.
const (
	StrengthWeak   = "weak"
	StrengthMedium = "medium"
	StrengthStrong = "strong"
)

// strengthMaxRunes: zxcvbn is super-linear in the password length; longer inputs are evaluated on a prefix (a
// password of that length is never weak because of the length anyway, and bcrypt caps at 72 bytes).
const strengthMaxRunes = 72

// commonWords: German (and app-specific) words the English zxcvbn dictionaries miss; matched like user inputs.
var commonWords = []string{
	"passwort", "kennwort", "geheim", "hallo", "willkommen", "sommer", "winter", "fruehling", "herbst", "liebe",
	"schatz", "familie", "mama", "papa", "oma", "opa", "fussball", "schalke", "bayern", "borussia", "deutschland",
	"berlin", "hamburg", "muenchen", "koeln", "sonne", "mond", "stern", "blume", "katze", "hund", "maus", "hase",
	"teamguess", "guesswho", "team", "kollegen", "firma", "test", "admin", "login", "anmelden", "qwertz", "asdfgh",
	"ichliebedich", "dasisteintest", "einszweidrei", "zuhause", "haus", "garten", "urlaub", "freund", "freundin",
}

// PasswordStrength classifies a password with zxcvbn (score 0–4): weak = score ≤ 1 or fewer than 10 characters;
// strong = score 4 and at least 12 characters; medium otherwise. context: words the password must not lean on
// (name, email address, tenant name/slug) – they count as dictionary words.
func PasswordStrength(pw string, context ...string) string {
	n := utf8.RuneCountInString(pw)
	if n < 10 || !utf8.ValidString(pw) {
		return StrengthWeak
	}
	eval := pw
	if n > strengthMaxRunes {
		eval = string([]rune(pw)[:strengthMaxRunes])
	}
	var inputs []string // context first: zxcvbn ranks user inputs by position (earlier = more guessable)
	for _, c := range context {
		inputs = append(inputs, contextWords(c)...)
	}
	inputs = append(inputs, commonWords...)
	score := zxcvbn.PasswordStrength(eval, inputs).Score
	switch {
	case score <= 1:
		return StrengthWeak
	case score >= 4 && n >= 12:
		return StrengthStrong
	}
	return StrengthMedium
}

// contextWords splits a context string (name, email, tenant) into lower-case words of at least 3 characters plus
// the whole string; an email contributes its local part and the parts of it.
func contextWords(s string) []string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return nil
	}
	if at := strings.Index(s, "@"); at > 0 {
		s = s[:at]
	}
	out := []string{}
	add := func(w string) {
		if utf8.RuneCountInString(w) >= 3 && !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	for _, v := range []string{s, umlauts.Replace(s)} { // "müller" and "mueller"
		add(v)
		fields := strings.FieldsFunc(v, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
		add(strings.Join(fields, "")) // "anna.mueller" → "annamueller"
		for _, f := range fields {
			add(f)
		}
	}
	return out
}

var umlauts = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss")
