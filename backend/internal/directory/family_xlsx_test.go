package directory

import (
	"testing"
	"time"
)

// Optional "Verstorben" yes/no column (deceased without known date).
func TestParseFamilyRowsDeceasedColumn(t *testing.T) {
	rows := [][]string{
		{"Vorname", "Nachname", "Verstorben", "Sterbedatum"},
		{"Oma", "Lind", "ja", ""},
		{"Opa", "Lind", "", "2001-02-03"},
		{"Anna", "Lind", "nein", ""},
	}
	out, err := ParseFamilyRows(rows, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || len(out) != 3 {
		t.Fatalf("parse: %v %d", err, len(out))
	}
	if !out[0].Deceased || out[1].Deceased || out[1].DeathDate == nil || out[2].Deceased {
		t.Errorf("deceased: %+v", out)
	}
}

// Partial dates in the import: a bare 4-digit number is a year, "--MM-DD" / "14.03." day and month.
func TestParseFamilyRowsPartialDates(t *testing.T) {
	rows := [][]string{
		{"Vorname", "Nachname", "Geburtsdatum", "Sterbedatum"},
		{"Oma", "Lind", "1931", "--11-20"},
		{"Opa", "Lind", "14.03.", "2001-02-03"},
		{"Anna", "Lind", "1990-05-06", "1989"},
		{"Bert", "Lind", "2099", ""},
	}
	out, err := ParseFamilyRows(rows, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || len(out) != 4 {
		t.Fatalf("parse: %v %d", err, len(out))
	}
	if out[0].BirthDate.String() != "1931" || out[0].DeathDate.String() != "--11-20" || len(out[0].Errors) > 0 {
		t.Errorf("row 1: %v %v %v", out[0].BirthDate, out[0].DeathDate, out[0].Errors)
	}
	if out[1].BirthDate.String() != "--03-14" || out[1].DeathDate.String() != "2001-02-03" {
		t.Errorf("row 2: %v %v", out[1].BirthDate, out[1].DeathDate)
	}
	if len(out[2].Errors) != 1 || out[2].Errors[0] != "death_before_birth" {
		t.Errorf("row 3 errors: %v", out[2].Errors)
	}
	if len(out[3].Errors) != 1 || out[3].Errors[0] != "invalid_birth_date" {
		t.Errorf("row 4 errors: %v", out[3].Errors)
	}
}
