package api

import "testing"

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"ACME":                 "acme",
		"ETKn":                 "etkn",
		"https://www.acme.com": "acme",
		"Müller & Söhne GmbH":  "mueller-soehne-gmbh",
		"X":                    "org-x",
	}
	for in, want := range cases {
		if got := slugify(in); got != want {
			t.Errorf("slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestReservedSlugs(t *testing.T) {
	for _, s := range []string{"local", "admin", "api", "login"} {
		if !reservedSlugs[s] {
			t.Errorf("%q must be reserved", s)
		}
	}
}
