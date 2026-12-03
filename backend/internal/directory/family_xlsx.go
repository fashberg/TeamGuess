package directory

import (
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"

	"github.com/teamguess/backend/internal/family"
)

// XLSX import for family edition tenants: one sheet "Personen" with base data only (relations are entered
// in the UI). Matching on import: by email, else by given name + surname + birth date.

// FamilyTemplateColumns: columns of the family template (order = template; when reading, the header counts).
var FamilyTemplateColumns = []struct{ Key, De, En string }{
	{"givenName", "Vorname", "Given name"},
	{"middleName", "Zweiter Vorname", "Middle name"},
	{"surname", "Nachname", "Surname"},
	{"maidenName", "Geburtsname", "Maiden name"},
	{"gender", "Geschlecht", "Gender"},
	{"email", "E-Mail", "Email"},
	{"residence", "Wohnort", "Residence"},
	{"birthDate", "Geburtsdatum", "Date of birth"},
	{"deathDate", "Sterbedatum", "Date of death"},
	{"profession", "Beruf", "Profession"},
	{"kind", "Art", "Kind"},
}

var familyHeaderAliases = map[string]string{
	"vorname": "givenName", "givenname": "givenName", "firstname": "givenName", "rufname": "givenName",
	"zweitervorname": "middleName", "middlename": "middleName", "weiterevornamen": "middleName", "secondname": "middleName",
	"nachname": "surname", "familienname": "surname", "surname": "surname", "lastname": "surname", "name": "surname",
	"geburtsname": "maidenName", "maidenname": "maidenName", "geborene": "maidenName", "geb": "maidenName", "birthname": "maidenName",
	"geschlecht": "gender", "gender": "gender", "sex": "gender",
	"email": "email", "mail": "email", "emailadresse": "email", "emailaddress": "email",
	"wohnort": "residence", "residence": "residence", "ort": "residence", "stadt": "residence", "city": "residence",
	"geburtsdatum": "birthDate", "geboren": "birthDate", "dateofbirth": "birthDate", "birthdate": "birthDate", "birthday": "birthDate",
	"sterbedatum": "deathDate", "gestorben": "deathDate", "todestag": "deathDate", "dateofdeath": "deathDate", "deathdate": "deathDate",
	"verstorben": "deceased", "deceased": "deceased", "tot": "deceased", "dead": "deceased",
	"beruf": "profession", "profession": "profession", "job": "profession", "occupation": "profession",
	"art": "kind", "kind": "kind", "typ": "kind", "type": "kind", "tierart": "kind", "species": "kind",
}

// FamilyImportRow: one data row of a family import incl. validation result (Row = Excel row number).
type FamilyImportRow struct {
	Row        int
	GivenName  string
	MiddleName string
	Surname    string
	MaidenName string
	Gender     string // m | f | x
	Email      string
	Residence  string
	BirthDate  *family.PDate // full, day/month or year only (ParseFamilyPDate)
	DeathDate  *family.PDate
	Deceased   bool // optional yes/no column "Verstorben" (deceased without known date)
	Profession string
	Kind       string // person | pet
	Species    string // pets
	Errors     []string
	Warnings   []string
}

// parseYes: yes/no cell ("ja", "x", "1", "true", "†" …) → true; empty/anything else → false.
func parseYes(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "ja", "j", "yes", "y", "x", "1", "true", "wahr", "†", "verstorben", "deceased":
		return true
	}
	return false
}

// OK: row can be imported.
func (r FamilyImportRow) OK() bool { return len(r.Errors) == 0 }

// DisplayName: "Given Surname" (pets: given name). Imported persons do not show their middle name by default
// (family_persons.show_middle_name = false).
func (r FamilyImportRow) DisplayName() string {
	if r.Kind == "pet" {
		return r.GivenName
	}
	return strings.Join(strings.Fields(r.GivenName+" "+r.Surname), " ")
}

// ParseFamilyXLSX reads the first sheet of a family import file.
func ParseFamilyXLSX(r io.Reader) ([]FamilyImportRow, error) {
	f, err := excelize.OpenReader(r)
	if err != nil {
		return nil, ErrNotXLSX
	}
	defer f.Close()
	sheets := f.GetSheetList()
	if len(sheets) == 0 {
		return nil, ErrNotXLSX
	}
	rows, err := f.GetRows(sheets[0], excelize.Options{RawCellValue: true})
	if err != nil {
		return nil, ErrNotXLSX
	}
	return ParseFamilyRows(rows, time.Now())
}

// ParseFamilyRows validates the rows (first non-empty row = header; required header: given name).
func ParseFamilyRows(rows [][]string, now time.Time) ([]FamilyImportRow, error) {
	start := 0
	for start < len(rows) && emptyRow(rows[start]) {
		start++
	}
	if start == len(rows) {
		return nil, ErrNoHeader
	}
	col := map[string]int{}
	for i, h := range rows[start] {
		if key, ok := familyHeaderAliases[normHeader(h)]; ok {
			if _, dup := col[key]; !dup {
				col[key] = i
			}
		}
	}
	if _, ok := col["givenName"]; !ok {
		return nil, ErrNoHeader
	}
	if len(rows)-start-1 > MaxImportRows {
		return nil, ErrTooManyRows
	}
	var out []FamilyImportRow
	for i := start + 1; i < len(rows); i++ {
		raw := rows[i]
		if emptyRow(raw) {
			continue
		}
		get := func(key string) string {
			if c, ok := col[key]; ok && c < len(raw) {
				return strings.TrimSpace(raw[c])
			}
			return ""
		}
		row := FamilyImportRow{Row: i + 1, GivenName: get("givenName"), MiddleName: get("middleName"), Surname: get("surname"),
			MaidenName: get("maidenName"), Email: strings.ToLower(get("email")), Residence: get("residence"),
			Profession: get("profession"), Kind: "person"}
		var ok bool
		if row.Gender, ok = ParseGender(get("gender")); !ok {
			row.Errors = append(row.Errors, "invalid_gender")
		}
		row.Kind, row.Species = ParseFamilyKind(get("kind"))
		if row.GivenName == "" {
			row.Errors = append(row.Errors, "missing_given_name")
		}
		if row.Kind == "person" && row.Surname == "" {
			row.Errors = append(row.Errors, "missing_surname")
		}
		if row.Email != "" && !ValidEmail(row.Email) {
			row.Errors = append(row.Errors, "invalid_email")
		}
		if row.Kind == "pet" && row.Email != "" {
			row.Errors = append(row.Errors, "pet_email")
		}
		for _, d := range []struct {
			key, code string
			dst       **family.PDate
		}{{"birthDate", "invalid_birth_date", &row.BirthDate}, {"deathDate", "invalid_death_date", &row.DeathDate}} {
			v := get(d.key)
			if v == "" {
				continue
			}
			pd, err := ParseFamilyPDate(v, now)
			if err != nil {
				row.Errors = append(row.Errors, d.code)
				continue
			}
			*d.dst = pd
		}
		row.Deceased = parseYes(get("deceased"))
		// partial dates: compare only what is known (year-only = the whole year)
		if row.DeathDate != nil {
			if lo, ok := row.DeathDate.Lo(); ok && lo.After(now) {
				row.Errors = append(row.Errors, "death_in_future")
			}
		}
		if row.BirthDate != nil && row.DeathDate != nil {
			dHi, ok1 := row.DeathDate.Hi()
			bLo, ok2 := row.BirthDate.Lo()
			if ok1 && ok2 && dHi.Before(bLo) {
				row.Errors = append(row.Errors, "death_before_birth")
			}
		}
		for _, v := range []string{row.GivenName, row.MiddleName, row.Surname, row.MaidenName, row.Residence, row.Profession, row.Species} {
			if len([]rune(v)) > 80 {
				row.Errors = append(row.Errors, "too_long")
				break
			}
		}
		out = append(out, row)
	}
	return out, nil
}

// ParseGender: m / w / – plus English and long forms; "" = x (unknown).
func ParseGender(s string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "m", "männlich", "maennlich", "mann", "male", "man", "junge", "boy":
		return "m", true
	case "w", "f", "weiblich", "frau", "female", "woman", "mädchen", "girl":
		return "f", true
	case "", "-", "–", "x", "d", "divers", "diverse", "other", "unbekannt", "unknown":
		return "x", true
	}
	return "x", false
}

// ParseFamilyKind: "" / Person → person; Haustier/pet → pet without species; anything else → pet with that species.
func ParseFamilyKind(s string) (kind, species string) {
	v := strings.TrimSpace(s)
	switch strings.ToLower(v) {
	case "", "person", "mensch", "human":
		return "person", ""
	case "haustier", "tier", "pet", "animal":
		return "pet", ""
	}
	return "pet", v
}

var (
	reYearOnly    = regexp.MustCompile(`^\d{4}$`)
	reDayMonthDE  = regexp.MustCompile(`^(\d{1,2})\.(\d{1,2})\.?$`)
	reDayMonthISO = regexp.MustCompile(`^--\d{2}-\d{2}$`)
)

// ParseFamilyPDate: a person date of the family import – a full date (ParseFamilyDate), a year only ("1952",
// 1800 … this year; a bare 4-digit number is a year, never an Excel serial) or day and month only ("--03-14",
// "14.03." / "14.3").
func ParseFamilyPDate(raw string, now time.Time) (*family.PDate, error) {
	raw = strings.TrimSpace(raw)
	switch {
	case reYearOnly.MatchString(raw):
		y, _ := strconv.Atoi(raw)
		if y < 1800 || y > now.Year() {
			return nil, fmt.Errorf("implausible year %q", raw)
		}
		return &family.PDate{Year: y}, nil
	case reDayMonthISO.MatchString(raw):
		return family.ParsePDate(raw)
	case reDayMonthDE.MatchString(raw):
		m := reDayMonthDE.FindStringSubmatch(raw)
		d, _ := strconv.Atoi(m[1])
		mo, _ := strconv.Atoi(m[2])
		return family.ParsePDate(fmt.Sprintf("--%02d-%02d", mo, d))
	}
	t, err := ParseFamilyDate(raw, now)
	if err != nil {
		return nil, err
	}
	d := family.FullPDate(t)
	return &d, nil
}

// ParseFamilyDate: like ParseDate but for family data (1800 … today; no future dates).
func ParseFamilyDate(raw string, now time.Time) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	var d time.Time
	if f, err := strconv.ParseFloat(raw, 64); err == nil && !strings.Contains(raw, "-") {
		t, err := excelize.ExcelDateToTime(f, false)
		if err != nil || f < 1 {
			return d, fmt.Errorf("invalid serial %q", raw)
		}
		d = t
	} else {
		ok := false
		for _, l := range dateLayouts {
			if t, err := time.Parse(l, raw); err == nil {
				d, ok = t, true
				break
			}
		}
		if !ok {
			return d, fmt.Errorf("invalid date %q", raw)
		}
	}
	d = time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC)
	if d.Year() < 1800 || d.After(now) {
		return d, fmt.Errorf("implausible date %q", raw)
	}
	return d, nil
}

// FamilyTemplate generates the family import template (sheet 1: persons, sheet 2: notes).
func FamilyTemplate(lang string) ([]byte, error) {
	f := excelize.NewFile()
	defer f.Close()
	data, help := "Personen", "Hinweise"
	if lang == "en" {
		data, help = "Persons", "Instructions"
	}
	if err := f.SetSheetName("Sheet1", data); err != nil {
		return nil, err
	}
	head, err := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true, Color: "FFFFFF"},
		Fill: excelize.Fill{Type: "pattern", Color: []string{"4F46E5"}, Pattern: 1}})
	if err != nil {
		return nil, err
	}
	dateFmt := "dd.mm.yyyy"
	if lang == "en" {
		dateFmt = "yyyy-mm-dd"
	}
	dateStyle, err := f.NewStyle(&excelize.Style{CustomNumFmt: &dateFmt})
	if err != nil {
		return nil, err
	}
	for i, c := range FamilyTemplateColumns {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		label := c.De
		if lang == "en" {
			label = c.En
		}
		if err := f.SetCellValue(data, cell, label); err != nil {
			return nil, err
		}
		colName, _ := excelize.ColumnNumberToName(i + 1)
		_ = f.SetColWidth(data, colName, colName, 20)
	}
	_ = f.SetColStyle(data, "H:I", dateStyle)
	_ = f.SetCellStyle(data, "A1", "K1", head)
	_ = f.SetPanes(data, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"})
	if _, err := f.NewSheet(help); err != nil {
		return nil, err
	}
	lines := []string{
		"Eine Zeile pro Person oder Haustier. Pflichtfelder: Vorname und (bei Personen) Nachname.",
		"Geschlecht: m, w oder – (leer = unbekannt).",
		"E-Mail (optional): legt einen Login an bzw. verknüpft einen vorhandenen; die Person wird über die Einladung freigeschaltet.",
		"Ohne E-Mail (Kinder, Verstorbene, Haustiere) entsteht nur ein Eintrag ohne Login.",
		"Geburts- und Sterbedatum als Datum (z.B. 14.03.1952); das Sterbedatum darf nicht in der Zukunft liegen.",
		"Art: leer oder „Person“; für Haustiere die Tierart (z.B. Hund, Katze).",
		"Vorhandene Einträge werden über die E-Mail, sonst über Vorname + Nachname + Geburtsdatum aktualisiert.",
		"Beziehungen (Eltern, Ehe, Paten, Haustier-Besitzer) werden in der App eingetragen, nicht in dieser Datei.",
	}
	if lang == "en" {
		lines = []string{
			"One row per person or pet. Required: given name and (for persons) surname.",
			"Gender: m, f or – (empty = unknown).",
			"Email (optional): creates or links a login; the person is unlocked by the invitation.",
			"Without email (children, deceased relatives, pets) only a record without login is created.",
			"Dates of birth and death as dates (e.g. 1952-03-14); the date of death must not be in the future.",
			"Kind: empty or “Person”; for pets the species (e.g. dog, cat).",
			"Existing records are updated by email, otherwise by given name + surname + date of birth.",
			"Relations (parents, marriages, godparents, pet owners) are entered in the app, not in this file.",
		}
	}
	for i, l := range lines {
		cell, _ := excelize.CoordinatesToCellName(1, i+1)
		_ = f.SetCellValue(help, cell, l)
	}
	_ = f.SetColWidth(help, "A", "A", 120)
	f.SetActiveSheet(0)
	buf, err := f.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
