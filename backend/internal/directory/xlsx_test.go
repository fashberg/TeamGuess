package directory

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

func TestTemplateRoundTrip(t *testing.T) {
	for _, lang := range []string{"de", "en"} {
		raw, err := Template(lang, "")
		if err != nil {
			t.Fatal(err)
		}
		rows, err := ParseXLSX(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("%s: %v", lang, err)
		}
		if len(rows) != 0 {
			t.Errorf("%s: leere Vorlage liefert %d Zeilen", lang, len(rows))
		}
	}
}

// TestTemplateSeparatorHint: hint about multiple departments only with the tenant's separator.
func TestTemplateSeparatorHint(t *testing.T) {
	cases := []struct {
		lang, sep, sheet, want string
	}{
		{"de", ";", "Hinweise", "Mehrere Abteilungen mit „;“ trennen – die erste ist die primäre."},
		{"en", "/", "Instructions", "Separate multiple departments with “/” – the first one is the primary department."},
		{"de", "", "Hinweise", ""},
	}
	for _, c := range cases {
		raw, err := Template(c.lang, c.sep)
		if err != nil {
			t.Fatal(err)
		}
		f, err := excelize.OpenReader(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		rows, _ := f.GetRows(c.sheet)
		var found bool
		for _, r := range rows {
			if len(r) > 0 && strings.Contains(r[0], "Abteilungen mit") || len(r) > 0 && strings.Contains(r[0], "multiple departments") {
				found = true
				if r[0] != c.want {
					t.Errorf("%s/%q: got %q want %q", c.lang, c.sep, r[0], c.want)
				}
			}
		}
		if found != (c.want != "") {
			t.Errorf("%s/%q: hint found=%v", c.lang, c.sep, found)
		}
		_ = f.Close()
	}
}

// TestParseXLSX generates a file with excelize (columns deliberately reordered, real date cell).
func TestParseXLSX(t *testing.T) {
	f := excelize.NewFile()
	sh := "Sheet1"
	_ = f.SetSheetRow(sh, "A1", &[]any{"E-Mail", "Vorname", "Nachname", "Titel", "Abteilung", "Standort", "Vorgesetzte:r E-Mail", "Im Unternehmen seit"})
	_ = f.SetSheetRow(sh, "A2", &[]any{"Anna@Example.com", "Anna", "Alt", "CEO", "Leitung", "Berlin", "", time.Date(2019, 4, 1, 0, 0, 0, 0, time.UTC)})
	_ = f.SetSheetRow(sh, "A3", &[]any{"bob@example.com", "Bob", "Bau", "Dev", "IT", "Hamburg", "anna@example.com", "15.01.2021"})
	_ = f.SetSheetRow(sh, "A4", &[]any{"", "", "", "", "", "", "", ""}) // empty → skipped
	_ = f.SetSheetRow(sh, "A5", &[]any{"kaputt", "", "Clown", "", "IT", "", "kaputt", "gestern"})
	_ = f.SetSheetRow(sh, "A6", &[]any{"bob@example.com", "Bob", "Zwo", "Dev", "IT", "Hamburg", "bob@example.com", "2020-02-03"})
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}
	rows, err := ParseXLSX(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 4 {
		t.Fatalf("rows = %d", len(rows))
	}
	a := rows[0]
	if !a.OK() || a.Email != "anna@example.com" || a.HireDate == nil || a.HireDate.Format("2006-01-02") != "2019-04-01" || a.DisplayName() != "Anna Alt" {
		t.Errorf("anna: %+v", a)
	}
	if b := rows[1]; !b.OK() || b.ManagerEmail != "anna@example.com" || b.HireDate.Format("2006-01-02") != "2021-01-15" {
		t.Errorf("bob: %+v", b)
	}
	bad := rows[2]
	if bad.Row != 5 {
		t.Errorf("row number %d", bad.Row)
	}
	for _, code := range []string{"invalid_email", "missing_given_name", "missing_job_title", "missing_location", "invalid_hire_date"} {
		if !slices.Contains(bad.Errors, code) {
			t.Errorf("fehlt %s in %v", code, bad.Errors)
		}
	}
	if !slices.Contains(bad.Warnings, "invalid_manager_email") {
		t.Errorf("warnings %v", bad.Warnings)
	}
	dup := rows[3]
	if !slices.Contains(dup.Errors, "duplicate_email") || !slices.Contains(dup.Warnings, "self_manager") {
		t.Errorf("dup: %+v", dup)
	}
}

func TestParseRowsHeader(t *testing.T) {
	if _, err := ParseRows([][]string{{"Foo", "Bar"}, {"a", "b"}}); err != ErrNoHeader {
		t.Errorf("err = %v", err)
	}
	if _, err := ParseXLSX(bytes.NewReader([]byte("PK nonsense"))); err != ErrNotXLSX {
		t.Errorf("err = %v", err)
	}
}

func TestParseDate(t *testing.T) {
	ok := map[string]string{"43556": "2019-04-01", "2019-04-01": "2019-04-01", "1.4.2019": "2019-04-01", "01.04.2019": "2019-04-01",
		"2019-04": "2019-04-01", "2019-04-01 00:00:00": "2019-04-01"}
	for in, want := range ok {
		d, err := ParseDate(in)
		if err != nil || d.Format("2006-01-02") != want {
			t.Errorf("%q → %v %v", in, d, err)
		}
	}
	for _, in := range []string{"", "morgen", "31.02.2019", "1800-01-01", "0", "2999-01-01"} {
		if _, err := ParseDate(in); err == nil {
			t.Errorf("%q akzeptiert", in)
		}
	}
}

func TestValidEmail(t *testing.T) {
	for _, s := range []string{"a@b.de", "first.last+x@sub.example.com"} {
		if !ValidEmail(s) {
			t.Errorf("%s abgelehnt", s)
		}
	}
	for _, s := range []string{"", "a", "a@b", "A <a@b.de>", "a@b.de,c@d.de", "a b@c.de", "a@b."} {
		if ValidEmail(s) {
			t.Errorf("%s akzeptiert", s)
		}
	}
}
