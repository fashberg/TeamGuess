package config

import (
	"reflect"
	"testing"
)

// TestImprintEnv: IMPRINT is split at "|" into trimmed, non-empty lines; unset = no imprint.
func TestImprintEnv(t *testing.T) {
	t.Setenv("IMPRINT", " Jane Doe | Main Street 1||12345 City ")
	t.Setenv("IMPRINT_EMAIL", " jane@example.com ")
	c := Load()
	if want := []string{"Jane Doe", "Main Street 1", "12345 City"}; !reflect.DeepEqual(c.Imprint, want) {
		t.Fatalf("imprint = %q, want %q", c.Imprint, want)
	}
	if c.ImprintEmail != "jane@example.com" {
		t.Fatalf("imprint email = %q", c.ImprintEmail)
	}
	t.Setenv("IMPRINT", "")
	t.Setenv("IMPRINT_EMAIL", "")
	if c := Load(); c.Imprint != nil || c.ImprintEmail != "" {
		t.Fatalf("unset imprint = %q / %q", c.Imprint, c.ImprintEmail)
	}
}
