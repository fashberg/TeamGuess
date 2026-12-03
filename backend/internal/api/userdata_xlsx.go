package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/xuri/excelize/v2"

	"github.com/teamguess/backend/internal/directory"
	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/store"
)

// User data as XLSX (admins, company tenants): export of all people with their effective directory values
// (overridden cells green), a template (ID + email of everybody, field cells empty) and the import of that file,
// which sets or removes admin overrides (userdata.go) cell by cell:
//
//	empty cell                              → unchanged
//	value = imported (directory) value      → override removed (the directory value applies again)
//	"-"                                     → overridden to empty
//	any other value ≠ current value         → override set
//
// Rows are matched by ID, else by email (case-insensitive); nobody is created or deleted. Values are validated by
// parseOverrides – the same code as PUT /api/admin/users/{id}/overrides. The photo is not part of the file.

// udColumn: one column of the user data sheet. Ov = override key (users.overrides), API = field name of
// PUT …/overrides; read-only columns have neither.
type udColumn struct {
	Key, De, En string
	Ov, API     string
}

var udColumns = []udColumn{
	{Key: "id", De: "ID", En: "ID"},
	{Key: "email", De: "E-Mail", En: "Email"},
	{Key: "displayName", De: "Anzeigename", En: "Display name", Ov: store.OvDisplayName, API: "displayName"},
	{Key: "givenName", De: "Vorname", En: "First name", Ov: store.OvGivenName, API: "givenName"},
	{Key: "surname", De: "Nachname", En: "Last name", Ov: store.OvSurname, API: "surname"},
	{Key: "departments", De: "Abteilungen", En: "Departments", Ov: store.OvDepartments, API: "departments"},
	{Key: "jobTitle", De: "Titel", En: "Job title", Ov: store.OvJobTitle, API: "jobTitle"},
	{Key: "manager", De: "Vorgesetzte:r (E-Mail)", En: "Manager (email)", Ov: store.OvManager, API: "managerId"},
	{Key: "location", De: "Standort", En: "Location", Ov: store.OvLocation, API: "location"},
	{Key: "hireDate", De: "Im Unternehmen seit", En: "Hire date", Ov: store.OvHireDate, API: "hireDate"},
	{Key: "shortCode", De: "Kürzel", En: "Short code", Ov: store.OvShortCode, API: "shortCode"},
	{Key: "gender", De: "Geschlecht", En: "Gender", Ov: store.OvGender, API: "gender"},
	{Key: "overridden", De: "Überschrieben", En: "Overridden"},
}

func (c udColumn) label(lang string) string {
	if lang == "en" {
		return c.En
	}
	return c.De
}

// udHeaderAliases: normalized header → column key (besides the DE/EN labels and the keys themselves).
var udHeaderAliases = map[string]string{
	"userid": "id", "uuid": "id", "benutzerid": "id", "personid": "id",
	"mail": "email", "emailadresse": "email", "emailaddress": "email",
	"name": "displayName", "anzeigename": "displayName",
	"firstname": "givenName", "lastname": "surname", "familienname": "surname",
	"abteilung": "departments", "department": "departments", "bereich": "departments",
	"jobtitel": "jobTitle", "title": "jobTitle", "position": "jobTitle", "funktion": "jobTitle", "stellenbezeichnung": "jobTitle",
	"managerid": "manager", "manageremail": "manager", "vorgesetzter": "manager", "vorgesetzte": "manager",
	"vorgesetzterr": "manager", "vorgesetzteremail": "manager", "vorgesetzteemail": "manager", "vorgesetzterremail": "manager",
	"ort": "location", "office": "location",
	"imunternehmenseit": "hireDate", "eintrittsdatum": "hireDate", "eintritt": "hireDate", "startdate": "hireDate", "seit": "hireDate",
	"kuerzel": "shortCode", "code": "shortCode",
	"geschlecht":     "gender",
	"ueberschrieben": "overridden",
}

func udNormHeader(s string) string {
	s = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss").Replace(strings.ToLower(s))
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// udHeaderKey: column key of a header cell ("" = unknown column, ignored).
func udHeaderKey(h string) string {
	n := udNormHeader(h)
	if n == "" {
		return ""
	}
	for _, c := range udColumns {
		if n == udNormHeader(c.Key) || n == udNormHeader(c.De) || n == udNormHeader(c.En) {
			return c.Key
		}
	}
	return udHeaderAliases[n]
}

// udColumnsFor: the columns of a tenant (short code only with short codes on); template without "overridden".
func udColumnsFor(t store.Tenant, template bool) []udColumn {
	out := []udColumn{}
	for _, c := range udColumns {
		if (c.Key == "shortCode" && !t.Settings.Shortcodes) || (template && c.Key == "overridden") {
			continue
		}
		out = append(out, c)
	}
	return out
}

func udColumnByKey(key string) udColumn {
	for _, c := range udColumns {
		if c.Key == key {
			return c
		}
	}
	return udColumn{}
}

// udSep: separator of multiple departments in the file – the tenant's separator, ";" when none is configured.
func udSep(t store.Tenant) string {
	if sep := t.Settings.DepartmentSeparator; sep != "" && directory.ValidDepartmentSeparator(sep) {
		return sep
	}
	return ";"
}

func udJoinDepartments(names []string, sep string) string {
	if sep == ";" {
		return strings.Join(names, "; ")
	}
	return strings.Join(names, " "+sep+" ")
}

func udSplitDepartments(raw, sep string) []string {
	if sep == ";" && !strings.Contains(raw, ";") {
		return directory.SplitDepartments(raw, "")
	}
	return directory.SplitDepartments(raw, sep)
}

// udValue: a field value in the file's vocabulary – canon for comparisons, display for the cell/preview.
type udValue struct{ canon, display string }

// udPerson: one person with effective and imported values per column key.
type udPerson struct {
	row  store.UserDataRow
	eff  map[string]udValue
	imp  map[string]udValue
	over map[string]bool
}

// udData: all people of a tenant with lookups.
type udData struct {
	people  []udPerson
	byID    map[uuid.UUID]int
	byEmail map[string]int
	depts   map[uuid.UUID]string
}

func (d *udData) managerDisplay(id uuid.UUID) string {
	i, ok := d.byID[id]
	if !ok {
		return ""
	}
	r := d.people[i].row
	if e := store.VisibleEmail(r.Email); e != "" {
		return e
	}
	return r.DisplayName
}

// loadUserDataXLSX reads all people (RLS) and computes their effective and imported values.
func loadUserDataXLSX(ctx context.Context, tx pgx.Tx, t store.Tenant) (*udData, error) {
	rows, err := store.ListUserData(ctx, tx)
	if err != nil {
		return nil, err
	}
	list, err := store.ListDepartments(ctx, tx)
	if err != nil {
		return nil, err
	}
	d := &udData{byID: map[uuid.UUID]int{}, byEmail: map[string]int{}, depts: map[uuid.UUID]string{}}
	for _, x := range list {
		d.depts[x.ID] = x.Name
	}
	for i, u := range rows {
		d.byID[u.ID] = i
		if e := strings.ToLower(strings.TrimSpace(u.Email)); e != "" {
			d.byEmail[e] = i
		}
	}
	sep := udSep(t)
	d.people = make([]udPerson, len(rows))
	for i, u := range rows { // rows first: managerDisplay looks up other people
		d.people[i].row = u
	}
	for i, u := range rows {
		p := udPerson{row: u, eff: map[string]udValue{}, imp: map[string]udValue{}, over: map[string]bool{}}
		str := func(v *string) udValue { s := strings.TrimSpace(deref(v)); return udValue{s, s} }
		mgr := func(id *uuid.UUID) udValue {
			if id == nil {
				return udValue{}
			}
			return udValue{id.String(), d.managerDisplay(*id)}
		}
		depts := func(names []string) udValue {
			return udValue{strings.Join(names, "\x00"), udJoinDepartments(names, sep)}
		}
		p.eff["displayName"] = udValue{u.DisplayName, u.DisplayName}
		p.eff["givenName"], p.eff["surname"] = str(u.GivenName), str(u.Surname)
		p.eff["jobTitle"], p.eff["location"] = str(u.JobTitle), str(u.Location)
		p.eff["departments"] = depts(orEmpty(u.Departments))
		p.eff["manager"] = mgr(u.ManagerID)
		p.eff["hireDate"] = str(dateStr(u.HireDate))
		code := u.UPN
		if s, ok := store.OverrideString(u.Overrides, store.OvShortCode); ok {
			code = &s
		}
		c := game.ShortCode(code)
		p.eff["shortCode"] = udValue{c, c}
		gi := u.Gender()
		p.eff["gender"] = udValue{gi.Gender, gi.Gender}
		for k, v := range p.eff {
			p.imp[k] = v
		}
		// imported = the source value: snapshot for overridden fields (like overrideResponse)
		for _, col := range udColumns {
			if col.Ov == "" {
				continue
			}
			if _, ok := u.Overrides[col.Ov]; !ok {
				continue
			}
			p.over[col.Key] = true
			raw, has := u.Imported[col.Ov]
			switch col.Key {
			case "shortCode":
				c := directory.ShortCode(deref(u.UPN)) // short code source is always the UPN
				p.imp[col.Key] = udValue{c, c}
			case "gender":
				g, _ := store.ResolveGender("", gi.Photo, gi.Name) // value without the override
				p.imp[col.Key] = udValue{g, g}
			case "departments":
				var ids []uuid.UUID
				if has {
					_ = json.Unmarshal(raw, &ids)
				}
				names := []string{}
				for _, id := range ids {
					if n, ok := d.depts[id]; ok {
						names = append(names, n)
					}
				}
				p.imp[col.Key] = depts(names)
			case "manager":
				s, _ := store.OverrideString(u.Imported, col.Ov)
				if id, err := uuid.Parse(s); err == nil && has {
					p.imp[col.Key] = mgr(&id)
				} else {
					p.imp[col.Key] = udValue{}
				}
			case "hireDate":
				s, _ := store.OverrideString(u.Imported, col.Ov)
				if len(s) >= 10 {
					s = s[:10]
				}
				p.imp[col.Key] = udValue{s, s}
			default:
				s, _ := store.OverrideString(u.Imported, col.Ov)
				s = strings.TrimSpace(s)
				p.imp[col.Key] = udValue{s, s}
			}
		}
		d.people[i] = p
	}
	return d, nil
}

// userDataXLSXTenant: tenant of /api/admin/tenants/{id}/userdata… (super admins: every tenant, tenant admins: their
// own); company edition only.
func (s *Server) userDataXLSXTenant(w http.ResponseWriter, r *http.Request) (store.Tenant, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	p := principal(r)
	if err != nil || (!p.IsSuperAdmin() && id != p.TenantID) {
		writeErr(w, http.StatusForbidden, "forbidden")
		return store.Tenant{}, false
	}
	t, err := store.GetTenant(r.Context(), s.DB.Sys, id)
	if err != nil {
		s.fail(w, r, err)
		return t, false
	}
	if t.IsFamily() {
		writeErr(w, http.StatusBadRequest, "edition")
		return t, false
	}
	return t, true
}

func xlsxLang(r *http.Request) string {
	if r.URL.Query().Get("lang") == "en" {
		return "en"
	}
	return "de"
}

// adminUserDataXLSX: GET /api/admin/tenants/{id}/userdata.xlsx?lang= – all people with their effective values.
func (s *Server) adminUserDataXLSX(w http.ResponseWriter, r *http.Request) {
	s.userDataXLSX(w, r, false)
}

// adminUserDataTemplate: GET /api/admin/tenants/{id}/userdata/template.xlsx?lang= – ID + email of everybody, empty
// field cells (fill only what should be overridden).
func (s *Server) adminUserDataTemplate(w http.ResponseWriter, r *http.Request) {
	s.userDataXLSX(w, r, true)
}

func (s *Server) userDataXLSX(w http.ResponseWriter, r *http.Request, template bool) {
	t, ok := s.userDataXLSXTenant(w, r)
	if !ok {
		return
	}
	lang := xlsxLang(r)
	var d *udData
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		d, e = loadUserDataXLSX(r.Context(), tx, t)
		return e
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	raw, err := buildUserDataXLSX(t, d, lang, template)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	name := map[bool]map[string]string{
		false: {"de": "teamguess-benutzerdaten.xlsx", "en": "teamguess-user-data.xlsx"},
		true:  {"de": "teamguess-benutzerdaten-vorlage.xlsx", "en": "teamguess-user-data-template.xlsx"},
	}[template][lang]
	slog.InfoContext(r.Context(), "user data exported", "tenant", t.Slug, "by", principal(r).UserID, "template", template,
		"people", len(d.people))
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(raw)
}

func buildUserDataXLSX(t store.Tenant, d *udData, lang string, template bool) ([]byte, error) {
	f := excelize.NewFile()
	defer f.Close()
	data, help := "Benutzerdaten", "Hinweise"
	if lang == "en" {
		data, help = "User data", "Instructions"
	}
	if err := f.SetSheetName("Sheet1", data); err != nil {
		return nil, err
	}
	head, err := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true, Color: "FFFFFF"},
		Fill: excelize.Fill{Type: "pattern", Color: []string{"4F46E5"}, Pattern: 1}})
	if err != nil {
		return nil, err
	}
	readOnly, err := f.NewStyle(&excelize.Style{Font: &excelize.Font{Color: "6B7280"},
		Fill: excelize.Fill{Type: "pattern", Color: []string{"F3F4F6"}, Pattern: 1}})
	if err != nil {
		return nil, err
	}
	green, err := f.NewStyle(&excelize.Style{Font: &excelize.Font{Color: "006100"},
		Fill: excelize.Fill{Type: "pattern", Color: []string{"C6EFCE"}, Pattern: 1}})
	if err != nil {
		return nil, err
	}
	cols := udColumnsFor(t, template)
	for i, c := range cols {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		if err := f.SetCellStr(data, cell, c.label(lang)); err != nil {
			return nil, err
		}
		colName, _ := excelize.ColumnNumberToName(i + 1)
		width := 22.0
		switch c.Key {
		case "id":
			width = 38
		case "email", "departments", "overridden":
			width = 30
		case "gender", "shortCode":
			width = 12
		}
		_ = f.SetColWidth(data, colName, colName, width)
	}
	last, _ := excelize.CoordinatesToCellName(len(cols), 1)
	_ = f.SetCellStyle(data, "A1", last, head)
	_ = f.SetPanes(data, &excelize.Panes{Freeze: true, XSplit: 2, YSplit: 1, TopLeftCell: "C2", ActivePane: "bottomRight"})
	for ri, p := range d.people {
		row := ri + 2
		for ci, c := range cols {
			cell, _ := excelize.CoordinatesToCellName(ci+1, row)
			var v string
			switch c.Key {
			case "id":
				v = p.row.ID.String()
			case "email":
				v = store.VisibleEmail(p.row.Email)
			case "overridden":
				labels := []string{}
				for _, oc := range udColumns {
					if p.over[oc.Key] {
						labels = append(labels, oc.label(lang))
					}
				}
				if _, ok := p.row.Overrides[store.OvPhoto]; ok {
					labels = append(labels, map[string]string{"de": "Foto", "en": "Photo"}[lang])
				}
				v = strings.Join(labels, ", ")
			default:
				if !template {
					v = p.eff[c.Key].display
				}
			}
			if v != "" {
				if err := f.SetCellStr(data, cell, v); err != nil {
					return nil, err
				}
			}
			switch {
			case c.Ov == "":
				_ = f.SetCellStyle(data, cell, cell, readOnly)
			case p.over[c.Key] && !template:
				_ = f.SetCellStyle(data, cell, cell, green)
			}
		}
	}

	if _, err := f.NewSheet(help); err != nil {
		return nil, err
	}
	sep := udSep(t)
	var lines []string
	if lang == "en" {
		lines = []string{
			"One row per person. ID (or, if empty, the email address) identifies the person; ID, Email and Overridden are never changed by the import.",
			"Green cells: the field is overridden by an admin – the manual value wins over the directory (Microsoft/Entra sync or XLSX import).",
			"Import rules per cell:",
			"  • empty cell → unchanged (the template only needs the cells you want to change)",
			"  • the imported/directory value → the override is removed, the directory value applies again",
			"  • a single “-” → overridden to empty (not possible for the display name and gender)",
			"  • any other value that differs from the current one → override set",
			"Departments: separate several with “" + sep + "” – the first one is the primary department.",
			"Manager: email address (or the display name if it is unique).",
			"Hire date: YYYY-MM-DD (e.g. 2019-04-01).",
			"Gender: m, f or x (x = explicitly unknown).",
			"The photo is not part of the file – change it in the user data dialog.",
			"Rows of unknown people are reported as errors; the import never creates or deletes anybody. Upload the file first as a preview.",
		}
		if t.Settings.Shortcodes {
			lines = append(lines, "Short code: letters/digits only, e.g. MS.")
		}
	} else {
		lines = []string{
			"Eine Zeile pro Person. Die ID (oder, falls leer, die E-Mail-Adresse) bestimmt die Person; ID, E-Mail und „Überschrieben“ ändert der Import nie.",
			"Grüne Zellen: das Feld ist von einem Admin überschrieben – der manuelle Wert gilt statt des Verzeichnisses (Microsoft/Entra-Sync oder XLSX-Import).",
			"Import-Regeln pro Zelle:",
			"  • leere Zelle → unverändert (in der Vorlage nur die Zellen ausfüllen, die geändert werden sollen)",
			"  • der importierte Wert aus dem Verzeichnis → die Überschreibung wird entfernt, der Verzeichniswert gilt wieder",
			"  • ein einzelnes „-“ → auf leer überschrieben (nicht beim Anzeigenamen und Geschlecht)",
			"  • jeder andere vom aktuellen abweichende Wert → wird überschrieben",
			"Abteilungen: mehrere mit „" + sep + "“ trennen – die erste ist die primäre.",
			"Vorgesetzte:r: E-Mail-Adresse (oder der Anzeigename, wenn er eindeutig ist).",
			"Im Unternehmen seit: JJJJ-MM-TT (z.B. 2019-04-01).",
			"Geschlecht: m, f oder x (x = ausdrücklich unbekannt).",
			"Das Foto ist nicht Teil der Datei – es wird im Benutzerdaten-Dialog geändert.",
			"Zeilen unbekannter Personen werden als Fehler gemeldet; der Import legt niemanden an und löscht niemanden. Die Datei zuerst als Vorschau hochladen.",
		}
		if t.Settings.Shortcodes {
			lines = append(lines, "Kürzel: nur Buchstaben/Ziffern, z.B. MS.")
		}
	}
	for i, l := range lines {
		_ = f.SetCellStr(help, fmt.Sprintf("A%d", i+1), l)
	}
	_ = f.SetColWidth(help, "A", "A", 130)
	f.SetActiveSheet(0)
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ---- import ----

type udChange struct {
	UserID uuid.UUID `json:"userId"`
	Name   string    `json:"name"`
	Email  string    `json:"email"`
	Row    int       `json:"row"`
	Field  string    `json:"field"`
	From   string    `json:"from"`
	To     string    `json:"to"`
	Action string    `json:"action"` // set | clear
}

type udError struct {
	Row   int    `json:"row"`
	Field string `json:"field,omitempty"`
	Code  string `json:"code"`
	Value string `json:"value,omitempty"`
}

// udAudit: one changed person (audit log after the commit).
type udAudit struct {
	user                uuid.UUID
	changed, overridden []string
}

// adminUserDataImport: POST /api/admin/tenants/{id}/userdata/import?dryRun=1 (multipart "file") – sets/removes
// overrides from the XLSX (rules: file header). dryRun: same logic, rolled back.
func (s *Server) adminUserDataImport(w http.ResponseWriter, r *http.Request) {
	t, ok := s.userDataXLSXTenant(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	dryRun := q.Get("dryRun") == "1" || q.Get("dryRun") == "true"
	r.Body = http.MaxBytesReader(w, r.Body, maxImportBytes+64<<10)
	file, hdr, err := r.FormFile("file")
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeErr(w, http.StatusRequestEntityTooLarge, "file_too_large")
			return
		}
		writeErr(w, 400, "file_missing")
		return
	}
	defer file.Close()
	if hdr.Size > maxImportBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "file_too_large")
		return
	}
	f, err := excelize.OpenReader(file)
	if err != nil {
		writeErr(w, 400, "invalid_xlsx")
		return
	}
	defer f.Close()
	sheets := f.GetSheetList()
	if len(sheets) == 0 {
		writeErr(w, 400, "invalid_xlsx")
		return
	}
	rows, err := f.GetRows(sheets[0], excelize.Options{RawCellValue: true})
	if err != nil {
		writeErr(w, 400, "invalid_xlsx")
		return
	}
	p := principal(r)
	var changes []udChange
	var rowErrs []udError
	var audits []udAudit
	dataRows := 0
	err = s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		changes, rowErrs, audits, dataRows, e = applyUserDataImport(r.Context(), tx, t, rows, p.IsSuperAdmin())
		if e != nil {
			return e
		}
		if dryRun {
			return errDryRun
		}
		return nil
	})
	var ce udFileErr
	switch {
	case errors.As(err, &ce):
		writeErr(w, 400, ce.code)
		return
	case err != nil && !errors.Is(err, errDryRun):
		s.fail(w, r, err)
		return
	}
	users := map[uuid.UUID]bool{}
	for _, c := range changes {
		users[c.UserID] = true
	}
	if !dryRun {
		if len(audits) > 0 {
			s.Engine.InvalidateDirectory(t.ID)
		}
		for _, a := range audits {
			logOverridesChanged(r.Context(), t, a.user, p.UserID, a.changed, a.overridden, "xlsx")
		}
		slog.InfoContext(r.Context(), "audit: user data imported (xlsx)", "tenant", t.Slug, "by", p.UserID, "rows", dataRows,
			"users", len(users), "changes", len(changes), "errors", len(rowErrs))
	}
	if changes == nil {
		changes = []udChange{}
	}
	if rowErrs == nil {
		rowErrs = []udError{}
	}
	out := map[string]any{"dryRun": dryRun, "changes": changes, "errors": rowErrs, "users": len(users), "rows": dataRows}
	if !dryRun {
		out["applied"] = true
	}
	writeJSON(w, 200, out)
}

// udFileErr: the file as a whole can't be imported (400 with code).
type udFileErr struct{ code string }

func (e udFileErr) Error() string { return e.code }

func udCellText(row []string, i int) string {
	if i < 0 || i >= len(row) {
		return ""
	}
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, row[i]))
}

// applyUserDataImport validates every cell, computes the changes and writes them (the caller rolls back for dry runs).
func applyUserDataImport(ctx context.Context, tx pgx.Tx, t store.Tenant, rows [][]string, superAdmin bool) (
	[]udChange, []udError, []udAudit, int, error) {
	start := 0
	for start < len(rows) && emptyRowUD(rows[start]) {
		start++
	}
	if start == len(rows) {
		return nil, nil, nil, 0, udFileErr{"header_missing"}
	}
	col := map[string]int{}
	for i, h := range rows[start] {
		if key := udHeaderKey(h); key != "" {
			if _, dup := col[key]; !dup {
				col[key] = i
			}
		}
	}
	_, hasID := col["id"]
	_, hasEmail := col["email"]
	if !hasID && !hasEmail {
		return nil, nil, nil, 0, udFileErr{"header_missing"}
	}
	if len(rows)-start-1 > directory.MaxImportRows {
		return nil, nil, nil, 0, udFileErr{"too_many_rows"}
	}
	d, err := loadUserDataXLSX(ctx, tx, t)
	if err != nil {
		return nil, nil, nil, 0, err
	}
	idx := func(key string) int {
		if i, ok := col[key]; ok {
			return i
		}
		return -1
	}
	sep := udSep(t)
	var changes []udChange
	var errs []udError
	var audits []udAudit
	seen := map[uuid.UUID]int{}
	dataRows := 0
	for ri := start + 1; ri < len(rows); ri++ {
		row := rows[ri]
		if emptyRowUD(row) {
			continue
		}
		dataRows++
		rowNo := ri + 1
		pi := -1
		idCell, emailCell := udCellText(row, idx("id")), udCellText(row, idx("email"))
		if id, err := uuid.Parse(idCell); err == nil {
			if i, ok := d.byID[id]; ok {
				pi = i
			}
		}
		if pi < 0 && emailCell != "" {
			if i, ok := d.byEmail[strings.ToLower(emailCell)]; ok {
				pi = i
			}
		}
		if pi < 0 {
			v := idCell
			if v == "" {
				v = emailCell
			}
			errs = append(errs, udError{Row: rowNo, Code: "unknown_user", Value: v})
			continue
		}
		p := d.people[pi]
		if prev, dup := seen[p.row.ID]; dup {
			errs = append(errs, udError{Row: rowNo, Code: "duplicate_user", Value: fmt.Sprint(prev)})
			continue
		}
		seen[p.row.ID] = rowNo
		next := map[string]any{}
		for k, v := range p.row.Overrides {
			next[k] = v
		}
		var rowChanges []udChange
		for _, c := range udColumnsFor(t, true) {
			if c.Ov == "" {
				continue
			}
			cell := udCellText(row, idx(c.Key))
			if cell == "" {
				continue
			}
			fail := func(code string) { errs = append(errs, udError{Row: rowNo, Field: c.Key, Code: code, Value: cell}) }
			change := udChange{UserID: p.row.ID, Name: p.row.DisplayName, Email: store.VisibleEmail(p.row.Email), Row: rowNo,
				Field: c.Key, From: p.eff[c.Key].display}
			var target udValue
			var input json.RawMessage
			if cell == "-" {
				switch c.Key {
				case "displayName":
					fail("display_name_required")
					continue
				case "gender":
					fail("invalid_gender")
					continue
				case "departments":
					input = json.RawMessage("[]")
				default:
					input = json.RawMessage("null")
				}
				if p.over[c.Key] && p.eff[c.Key].canon == "" {
					continue // already overridden to empty
				}
			} else {
				var code string
				target, input, code = udParseCell(d, c.Key, cell, sep)
				if code != "" {
					fail(code)
					continue
				}
				if target.canon == p.imp[c.Key].canon {
					if p.over[c.Key] { // back to the directory value
						delete(next, c.Ov)
						change.Action, change.To = "clear", p.imp[c.Key].display
						rowChanges = append(rowChanges, change)
					}
					continue
				}
				if target.canon == p.eff[c.Key].canon {
					continue // already overridden to this value
				}
			}
			// same validation as PUT …/overrides (limits, manager in this tenant, departments)
			parsed, err := parseOverrides(ctx, tx, t, p.row.ID, map[string]json.RawMessage{c.API: input})
			var oe overrideErr
			if errors.As(err, &oe) {
				fail(oe.code)
				continue
			} else if err != nil {
				return nil, nil, nil, 0, err
			}
			next[c.Ov] = parsed[c.Ov]
			change.Action, change.To = "set", target.display
			rowChanges = append(rowChanges, change)
		}
		if len(rowChanges) == 0 {
			continue
		}
		if p.row.Role == store.RoleSuperAdmin && !superAdmin { // like overrideTarget: tenant admins can't override super admins
			errs = append(errs, udError{Row: rowNo, Code: "role_not_allowed", Value: store.VisibleEmail(p.row.Email)})
			continue
		}
		if err := store.SetOverrides(ctx, tx, p.row.ID, next); err != nil {
			return nil, nil, nil, 0, err
		}
		changes = append(changes, rowChanges...)
		audits = append(audits, udAudit{user: p.row.ID, changed: diffKeys(p.row.Overrides, next), overridden: overriddenFields(next)})
	}
	sort.SliceStable(errs, func(i, j int) bool { return errs[i].Row < errs[j].Row })
	return changes, errs, audits, dataRows, nil
}

func emptyRowUD(row []string) bool {
	for _, c := range row {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

// udParseCell turns a (non-empty, not "-") cell into the comparable value and the PUT …/overrides input; code = error.
func udParseCell(d *udData, key, cell, sep string) (udValue, json.RawMessage, string) {
	js := func(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
	switch key {
	case "departments":
		names := udSplitDepartments(cell, sep)
		return udValue{strings.Join(names, "\x00"), udJoinDepartments(names, sep)}, js(names), ""
	case "manager":
		id, code := d.resolveManager(cell)
		if code != "" {
			return udValue{}, nil, code
		}
		return udValue{id.String(), d.managerDisplay(id)}, js(id.String()), ""
	case "hireDate":
		dt, err := directory.ParseDate(cell)
		if err != nil {
			if dt, err = time.Parse("2006-01-02", cell); err != nil {
				return udValue{}, nil, "invalid_date"
			}
		}
		s := dt.Format("2006-01-02")
		return udValue{s, s}, js(s), ""
	case "shortCode":
		code := directory.ShortCode(cell)
		if code == "" || strings.Contains(cell, "@") {
			return udValue{}, nil, "invalid_short_code"
		}
		return udValue{code, code}, js(cell), ""
	case "gender":
		g := strings.ToLower(cell)
		switch g {
		case "w":
			g = directory.GenderFemale
		case "d":
			g = directory.GenderUnknown
		}
		if !directory.ValidGender(g) {
			return udValue{}, nil, "invalid_gender"
		}
		return udValue{g, g}, js(g), ""
	}
	return udValue{cell, cell}, js(cell), ""
}

// resolveManager: a manager cell (email, ID or unique display name) → person id.
func (d *udData) resolveManager(cell string) (uuid.UUID, string) {
	if id, err := uuid.Parse(cell); err == nil {
		if _, ok := d.byID[id]; ok {
			return id, ""
		}
		return uuid.Nil, "unknown_manager"
	}
	if strings.Contains(cell, "@") {
		if i, ok := d.byEmail[strings.ToLower(cell)]; ok {
			return d.people[i].row.ID, ""
		}
		return uuid.Nil, "unknown_manager"
	}
	found := uuid.Nil
	for _, p := range d.people {
		if strings.EqualFold(strings.TrimSpace(p.row.DisplayName), cell) {
			if found != uuid.Nil {
				return uuid.Nil, "ambiguous_manager"
			}
			found = p.row.ID
		}
	}
	if found == uuid.Nil {
		return uuid.Nil, "unknown_manager"
	}
	return found, ""
}
