package directory

import (
	"strings"
	"unicode"
)

// Short code: the UPN part before the @ ("ms@firma.de" → "MS"), if 2–6 characters, only letters/digits and
// at least one letter. Longer names ("max.mustermann") are not short codes and are ignored.
const (
	ShortCodeMin = 2
	ShortCodeMax = 6
)

// ShortCode returns the short code in upper case or "" (no valid short code).
func ShortCode(upn string) string {
	local, _, _ := strings.Cut(strings.TrimSpace(upn), "@")
	n, letters := 0, 0
	for _, r := range local {
		switch {
		case unicode.IsLetter(r):
			letters++
		case unicode.IsDigit(r):
		default:
			return ""
		}
		n++
	}
	if n < ShortCodeMin || n > ShortCodeMax || letters == 0 {
		return ""
	}
	return strings.ToUpper(local)
}
