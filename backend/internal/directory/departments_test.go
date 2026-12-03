package directory

import (
	"slices"
	"testing"
)

func TestSplitDepartments(t *testing.T) {
	cases := []struct {
		raw, sep string
		want     []string
	}{
		{"Sales; Marketing", "", []string{"Sales; Marketing"}}, // off: whole value
		{"  Sales  ", "", []string{"Sales"}},
		{"", ";", nil},
		{"   ", "", nil},
		{"Sales; Marketing", ";", []string{"Sales", "Marketing"}},
		{"Sales/Marketing / IT", "/", []string{"Sales", "Marketing", "IT"}},
		{"Sales - Marketing", "-", []string{"Sales", "Marketing"}},
		{"Sales|Marketing||", "|", []string{"Sales", "Marketing"}},
		{"Sales; Marketing", "/", []string{"Sales; Marketing"}}, // only the configured separator
		{" ; Sales ;; sales; SALES ; IT ", ";", []string{"Sales", "IT"}},
		{"Sales,Marketing", ",", []string{"Sales,Marketing"}}, // unknown separator = off
	}
	for _, c := range cases {
		if got := SplitDepartments(c.raw, c.sep); !slices.Equal(got, c.want) {
			t.Errorf("Split(%q, %q) = %q, want %q", c.raw, c.sep, got, c.want)
		}
	}
}

func TestJoinDepartmentsRoundTrip(t *testing.T) {
	names := []string{"Sales", "Marketing", "IT"}
	for _, sep := range []string{";", "/", "-", "|"} {
		if got := SplitDepartments(JoinDepartments(names, sep), sep); !slices.Equal(got, names) {
			t.Errorf("%q: %q", sep, got)
		}
	}
	if got := JoinDepartments([]string{"Sales"}, ""); got != "Sales" {
		t.Errorf("aus: %q", got)
	}
	if got := JoinDepartments([]string{"Sales", "IT"}, ";"); got != "Sales; IT" {
		t.Errorf("; → %q", got)
	}
	if !ValidDepartmentSeparator("") || !ValidDepartmentSeparator("|") || ValidDepartmentSeparator(",") {
		t.Error("ValidDepartmentSeparator")
	}
}
