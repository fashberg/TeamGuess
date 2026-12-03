package api

import "testing"

func TestEnterTarget(t *testing.T) {
	for in, want := range map[string]string{
		"":                       "/admin",
		"/admin/users":           "/admin/users",
		"/admin/moderation":      "/admin/moderation",
		"//evil.com":             "/admin",
		"https://evil.com/admin": "/admin",
		"/admin/users/../x":      "/admin",
		"/admin/users?x=1":       "/admin",
	} {
		if got := enterTarget(in); got != want {
			t.Errorf("enterTarget(%q) = %q, want %q", in, got, want)
		}
	}
}
