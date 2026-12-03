package directory

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/xuri/excelize/v2"
)

// XLSX import for tenants without Entra (authMode "manual"): generate template, read file, validate rows.

// MaxImportRows limits the size of an import (protection against huge files).
const MaxImportRows = 10000

// Template columns (order = template; when reading, the header counts).
var TemplateColumns = []struct{ Key, De, En string }{
	{"surname", "Nachname", "Last name"},
	{"givenName", "Vorname", "First name"},
	{"jobTitle", "Titel", "Job title"},
	{"department", "Abteilung", "Department"},
	{"location", "Standort", "Location"},
	{"email", "E-Mail", "Email"},
	{"managerEmail", "Vorgesetzte:r E-Mail", "Manager email"},
	{"hireDate", "Im Unternehmen seit", "Hire date"},
}

// headerAliases: normalized header → field (German/English, variants).
var headerAliases = map[string]string{
	"nachname": "surname", "name": "surname", "familienname": "surname", "surname": "surname", "lastname": "surname",
	"vorname": "givenName", "givenname": "givenName", "firstname": "givenName",
	"titel": "jobTitle", "jobtitel": "jobTitle", "position": "jobTitle", "funktion": "jobTitle", "title": "jobTitle",
	"jobtitle": "jobTitle", "stellenbezeichnung": "jobTitle",
	"abteilung": "department", "department": "department", "team": "department", "bereich": "department",
	"standort": "location", "location": "location", "ort": "location", "office": "location", "buero": "location",
	"email": "email", "mail": "email", "emailadresse": "email", "emailaddress": "email",
	"vorgesetzteremail": "managerEmail", "vorgesetzteemail": "managerEmail",
	"vorgesetzter": "managerEmail", "vorgesetzte": "managerEmail", "vorgesetzterr": "managerEmail",
	"manageremail": "managerEmail", "manager": "managerEmail", "supervisoremail": "managerEmail",
	"imunternehmenseit": "hireDate", "datumseit": "hireDate", "seit": "hireDate", "eintrittsdatum": "hireDate",
	"eintritt": "hireDate", "hiredate": "hireDate", "startdate": "hireDate", "since": "hireDate", "dabeiseit": "hireDate",
	"imunternehmenseitdatum": "hireDate",
}

func normHeader(s string) string {
	s = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss").Replace(strings.ToLower(s))
	var b strings.Builder
	for _, r := range s {
		if r >= 'a' && r <= 'z' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ImportRow: one data row including validation result. Row is the row number in Excel (header = 1).
type ImportRow struct {
	Row          int        `json:"row"`
	Surname      string     `json:"surname"`
	GivenName    string     `json:"givenName"`
	JobTitle     string     `json:"jobTitle"`
	Department   string     `json:"department"`
	Location     string     `json:"location"`
	Email        string     `json:"email"`
	ManagerEmail string     `json:"managerEmail,omitempty"`
	HireDate     *time.Time `json:"hireDate,omitempty"`
	Errors       []string   `json:"errors,omitempty"`   // row is not imported
	Warnings     []string   `json:"warnings,omitempty"` // is imported (e.g. manager unknown)
}

func (r ImportRow) OK() bool { return len(r.Errors) == 0 }

// DisplayName: "Given name Surname".
func (r ImportRow) DisplayName() string {
	return strings.TrimSpace(r.GivenName + " " + r.Surname)
}

var (
	ErrNotXLSX     = errors.New("keine gültige .xlsx-Datei")
	ErrNoHeader    = errors.New("überschriftenzeile fehlt (mindestens Spalte E-Mail)")
	ErrTooManyRows = errors.New("zu viele Zeilen")
)

// ParseXLSX reads the first sheet. Columns are detected via the header (order doesn't matter).
func ParseXLSX(r io.Reader) ([]ImportRow, error) {
	f, err := excelize.OpenReader(r)
	if err != nil {
		return nil, ErrNotXLSX
	}
	defer f.Close()
	sheets := f.GetSheetList()
	if len(sheets) == 0 {
		return nil, ErrNotXLSX
	}
	// RawCellValue: date cells come as Excel serial numbers instead of in the (locale-dependent) display format
	rows, err := f.GetRows(sheets[0], excelize.Options{RawCellValue: true})
	if err != nil {
		return nil, ErrNotXLSX
	}
	return ParseRows(rows)
}

// ParseRows validates the rows (first non-empty row = header).
func ParseRows(rows [][]string) ([]ImportRow, error) {
	start := 0
	for start < len(rows) && emptyRow(rows[start]) {
		start++
	}
	if start == len(rows) {
		return nil, ErrNoHeader
	}
	col := map[string]int{}
	for i, h := range rows[start] {
		if key, ok := headerAliases[normHeader(h)]; ok {
			if _, dup := col[key]; !dup {
				col[key] = i
			}
		}
	}
	if _, ok := col["email"]; !ok {
		return nil, ErrNoHeader
	}
	if len(rows)-start-1 > MaxImportRows {
		return nil, ErrTooManyRows
	}
	get := func(row []string, key string) string {
		i, ok := col[key]
		if !ok || i >= len(row) {
			return ""
		}
		return strings.TrimSpace(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, row[i]))
	}
	out := []ImportRow{}
	seen := map[string]int{}
	for i := start + 1; i < len(rows); i++ {
		row := rows[i]
		if emptyRow(row) {
			continue
		}
		ir := ImportRow{Row: i + 1, Surname: get(row, "surname"), GivenName: get(row, "givenName"), JobTitle: get(row, "jobTitle"),
			Department: get(row, "department"), Location: get(row, "location"), Email: strings.ToLower(get(row, "email")),
			ManagerEmail: strings.ToLower(get(row, "managerEmail"))}
		ir.Errors = ValidateProfile(ProfileInput{GivenName: ir.GivenName, Surname: ir.Surname, JobTitle: ir.JobTitle,
			Department: ir.Department, Location: ir.Location})
		switch {
		case ir.Email == "":
			ir.Errors = append(ir.Errors, "missing_email")
		case !ValidEmail(ir.Email):
			ir.Errors = append(ir.Errors, "invalid_email")
		default:
			if _, dup := seen[ir.Email]; dup {
				ir.Errors = append(ir.Errors, "duplicate_email")
			} else {
				seen[ir.Email] = ir.Row
			}
		}
		if raw := get(row, "hireDate"); raw != "" { // optional
			if d, err := ParseDate(raw); err != nil {
				ir.Errors = append(ir.Errors, "invalid_hire_date")
			} else {
				ir.HireDate = &d
			}
		}
		if ir.ManagerEmail != "" {
			if !ValidEmail(ir.ManagerEmail) {
				ir.Warnings = append(ir.Warnings, "invalid_manager_email")
				ir.ManagerEmail = ""
			} else if ir.ManagerEmail == ir.Email {
				ir.Warnings = append(ir.Warnings, "self_manager")
				ir.ManagerEmail = ""
			}
		}
		out = append(out, ir)
	}
	return out, nil
}

func emptyRow(row []string) bool {
	for _, c := range row {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

// ValidEmail: simple, strict check (no display names, domain with a dot).
func ValidEmail(s string) bool {
	if len(s) > 254 || strings.ContainsAny(s, " <>,;\"") {
		return false
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s {
		return false
	}
	at := strings.LastIndex(s, "@")
	return at > 0 && strings.Contains(s[at+1:], ".") && !strings.HasSuffix(s, ".")
}

// EmailDomain returns the (lower-case) domain of an email address.
func EmailDomain(email string) string {
	return strings.ToLower(email[strings.LastIndex(email, "@")+1:])
}

var dateLayouts = []string{"2006-01-02", "02.01.2006", "2.1.2006", "02.01.06", "2.1.06", "2006/01/02", "2006-01-02T15:04:05Z07:00",
	"2006-01-02 15:04:05", "2006-01"}

// ParseDate accepts Excel serial numbers as well as ISO and German notations; plausible: 1950 … today + 1 year.
func ParseDate(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	var d time.Time
	if f, err := strconv.ParseFloat(strings.ReplaceAll(raw, ",", "."), 64); err == nil && !strings.Contains(raw, "-") {
		if f < 1 || f > 2958465 {
			return d, fmt.Errorf("ungültige Seriennummer %q", raw)
		}
		t, err := excelize.ExcelDateToTime(f, false)
		if err != nil {
			return d, err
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
			return d, fmt.Errorf("ungültiges Datum %q", raw)
		}
	}
	d = time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC)
	if d.Year() < 1950 || d.After(time.Now().AddDate(1, 0, 0)) {
		return d, fmt.Errorf("unplausibles Datum %q", raw)
	}
	return d, nil
}

// ---- Profile fields (import, self-service, admin) ----

type ProfileInput struct {
	GivenName, Surname, JobTitle, Department, Location string
}

// ValidateProfile: all fields required (manager and date are validated separately), max. length.
func ValidateProfile(p ProfileInput) []string {
	var errs []string
	check := func(v, field string, max int) {
		switch {
		case strings.TrimSpace(v) == "":
			errs = append(errs, "missing_"+field)
		case len([]rune(v)) > max:
			errs = append(errs, field+"_too_long")
		}
	}
	check(p.Surname, "surname", 100)
	check(p.GivenName, "given_name", 100)
	check(p.JobTitle, "job_title", 120)
	check(p.Department, "department", 120)
	check(p.Location, "location", 120)
	return errs
}

// ---- Template ----

// Template generates the import template (sheet 1: data, sheet 2: notes).
func Template(lang, sep string) ([]byte, error) {
	f := excelize.NewFile()
	defer f.Close()
	data, help := "Mitarbeitende", "Hinweise"
	if lang == "en" {
		data, help = "Employees", "Instructions"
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
	for i, c := range TemplateColumns {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		label := c.De
		if lang == "en" {
			label = c.En
		}
		if err := f.SetCellValue(data, cell, label); err != nil {
			return nil, err
		}
		colName, _ := excelize.ColumnNumberToName(i + 1)
		_ = f.SetColWidth(data, colName, colName, 24)
	}
	_ = f.SetColStyle(data, "H", dateStyle) // Column format instead of cell range: no 5000 "used" empty rows
	_ = f.SetCellStyle(data, "A1", "H1", head)
	_ = f.SetPanes(data, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"})

	if _, err := f.NewSheet(help); err != nil {
		return nil, err
	}
	lines := []string{
		"Eine Zeile pro Person. Pflichtfelder: alle Spalten außer „Vorgesetzte:r E-Mail“ und „Im Unternehmen seit“.",
		"Die E-Mail-Adresse ist der Login und eindeutig – vorhandene Personen werden anhand der E-Mail aktualisiert.",
		"„Vorgesetzte:r E-Mail“ verweist auf eine Person aus dieser Datei oder eine bereits importierte Person.",
		"„Im Unternehmen seit“ (optional) als Datum (z.B. 01.04.2019).",
		"Rollen (Admin/Spieler:in) werden durch den Import nie verändert.",
		"Personen, die nicht in der Datei stehen, bleiben erhalten – außer beim Import wird „Fehlende deaktivieren“ gewählt.",
	}
	if lang == "en" {
		lines = []string{
			"One row per person. All columns are required except “Manager email” and “Hire date”.",
			"The email address is the login and must be unique – existing people are updated by email.",
			"“Manager email” refers to a person in this file or an already imported person.",
			"“Hire date” (optional) as a date (e.g. 2019-04-01).",
			"Roles (admin/player) are never changed by the import.",
			"People missing from the file are kept unless “deactivate missing” is selected when importing.",
		}
	}
	// Multiple departments only if the tenant has configured a separator
	if sep != "" && ValidDepartmentSeparator(sep) {
		if lang == "en" {
			lines = append(lines, "Separate multiple departments with “"+sep+"” – the first one is the primary department.")
		} else {
			lines = append(lines, "Mehrere Abteilungen mit „"+sep+"“ trennen – die erste ist die primäre.")
		}
	}
	for i, l := range lines {
		_ = f.SetCellValue(help, fmt.Sprintf("A%d", i+1), l)
	}
	_ = f.SetColWidth(help, "A", "A", 110)
	f.SetActiveSheet(0)
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
