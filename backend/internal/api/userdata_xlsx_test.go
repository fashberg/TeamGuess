package api

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/xuri/excelize/v2"

	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// udEnv: Entra-like company tenant with an admin, two managers and Anna (Dev, Berlin, Sales, 2010).
type udEnv struct {
	e                     *manualEnv
	tn                    store.Tenant
	admin                 *http.Cookie
	anna, boss, boss2     uuid.UUID
	annaEmail, bossEmail  string
	boss2Email, adminMail string
	sfx                   string
}

func newUDEnv(t *testing.T) udEnv {
	t.Helper()
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false, "corp.test")
	if _, err := e.s.DB.Sys.Exec(context.Background(), `UPDATE tenants SET settings = settings - 'authMode' WHERE id=$1`, tn.ID); err != nil {
		t.Fatal(err)
	}
	sfx := uuid.NewString()[:6]
	u := udEnv{e: e, tn: tn, sfx: sfx, annaEmail: "anna." + sfx + "@corp.test", bossEmail: "boss." + sfx + "@corp.test",
		boss2Email: "boss2." + sfx + "@corp.test", adminMail: "admin." + sfx + "@corp.test"}
	adminID := e.user(tn, u.adminMail, store.RoleTenantAdmin)
	u.admin = ovSession(t, e, tn, adminID, store.RoleTenantAdmin)
	ctx := context.Background()
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		dept, extras, err := store.ResolveDepartments(ctx, tx, tn.ID, []string{"Sales"}, nil)
		if err != nil {
			return err
		}
		if u.boss, err = store.UpsertDirectoryUser(ctx, tx, tn.ID, store.DirectoryUser{EntraOID: "oid-b-" + sfx, Email: u.bossEmail,
			DisplayName: "Big Boss", JobTitle: "CEO", Enabled: true}); err != nil {
			return err
		}
		if u.boss2, err = store.UpsertDirectoryUser(ctx, tx, tn.ID, store.DirectoryUser{EntraOID: "oid-b2-" + sfx, Email: u.boss2Email,
			DisplayName: "Other Boss", GivenName: "Olga", Enabled: true}); err != nil {
			return err
		}
		if u.anna, err = store.UpsertDirectoryUser(ctx, tx, tn.ID, store.DirectoryUser{EntraOID: "oid-a-" + sfx, Email: u.annaEmail,
			DisplayName: "Anna Alpha", GivenName: "Anna", Surname: "Alpha", DepartmentID: dept, ExtraDeptIDs: extras,
			JobTitle: "Dev", Location: "Berlin", HireDate: mtDate(2010, 1, 1), Enabled: true}); err != nil {
			return err
		}
		return store.SetManager(ctx, tx, u.anna, &u.boss)
	}); err != nil {
		t.Fatal(err)
	}
	return u
}

func (u udEnv) get(t *testing.T, path string, c *http.Cookie) (*httptest.ResponseRecorder, *excelize.File) {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	req.RemoteAddr = u.e.ip
	req.AddCookie(c)
	rec := httptest.NewRecorder()
	u.e.h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		return rec, nil
	}
	f, err := excelize.OpenReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("open xlsx: %v", err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return rec, f
}

// udSheet: the data rows as header → value maps (+ the cell names for style checks).
func udSheet(t *testing.T, f *excelize.File) (header []string, rows []map[string]string, cells []map[string]string) {
	t.Helper()
	sheet := f.GetSheetList()[0]
	all, err := f.GetRows(sheet)
	if err != nil || len(all) == 0 {
		t.Fatalf("rows: %v", err)
	}
	header = all[0]
	for ri, r := range all[1:] {
		m, c := map[string]string{}, map[string]string{}
		for i, h := range header {
			if i < len(r) {
				m[h] = r[i]
			}
			c[h], _ = excelize.CoordinatesToCellName(i+1, ri+2)
		}
		rows, cells = append(rows, m), append(cells, c)
	}
	return header, rows, cells
}

func udUpload(t *testing.T, sheet [][]string) mtMultipart {
	t.Helper()
	f := excelize.NewFile()
	defer f.Close()
	for ri, r := range sheet {
		for ci, v := range r {
			cell, _ := excelize.CoordinatesToCellName(ci+1, ri+1)
			_ = f.SetCellStr("Sheet1", cell, v)
		}
	}
	var xb bytes.Buffer
	if err := f.Write(&xb); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "users.xlsx")
	_, _ = fw.Write(xb.Bytes())
	_ = mw.Close()
	return mtMultipart{buf: &buf, ct: mw.FormDataContentType()}
}

func TestUserDataXLSXExportAndTemplate(t *testing.T) {
	u := newUDEnv(t)
	base := "/api/admin/tenants/" + u.tn.ID.String() + "/userdata"
	if r := u.e.do("PUT", "/api/admin/users/"+u.anna.String()+"/overrides", map[string]any{"fields": map[string]any{"jobTitle": "Lead"}}, u.admin); r.code != 200 {
		t.Fatalf("put overrides: %d %v", r.code, r.body)
	}

	rec, f := u.get(t, base+".xlsx?lang=en", u.admin)
	if f == nil {
		t.Fatalf("export: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Content-Disposition"), "teamguess-user-data.xlsx") {
		t.Errorf("filename: %s", rec.Header().Get("Content-Disposition"))
	}
	header, rows, cells := udSheet(t, f)
	if strings.Join(header, "|") != "ID|Email|Display name|First name|Last name|Departments|Job title|Manager (email)|Location|Hire date|Gender|Overridden" {
		t.Fatalf("header: %v", header)
	}
	var anna, annaCells map[string]string
	for i, r := range rows {
		if r["ID"] == u.anna.String() {
			anna, annaCells = r, cells[i]
		}
	}
	if len(rows) != 4 || anna == nil || anna["Email"] != u.annaEmail || anna["Job title"] != "Lead" || anna["Departments"] != "Sales" ||
		anna["Manager (email)"] != u.bossEmail || anna["Hire date"] != "2010-01-01" || anna["Overridden"] != "Job title" || anna["Gender"] != "f" {
		t.Fatalf("anna row: %d %v", len(rows), anna)
	}
	fill := func(cell string) string {
		id, _ := f.GetCellStyle(f.GetSheetList()[0], cell)
		st, err := f.GetStyle(id)
		if err != nil || len(st.Fill.Color) == 0 {
			return ""
		}
		return st.Fill.Color[0]
	}
	if fill(annaCells["Job title"]) != "C6EFCE" || fill(annaCells["Location"]) == "C6EFCE" {
		t.Errorf("green override marker: job title %q, location %q", fill(annaCells["Job title"]), fill(annaCells["Location"]))
	}
	if len(f.GetSheetList()) != 2 {
		t.Errorf("help sheet missing: %v", f.GetSheetList())
	}

	// template: everybody with ID + email, empty field cells, no "Overridden" column; German labels
	rec, f = u.get(t, base+"/template.xlsx", u.admin)
	if f == nil {
		t.Fatalf("template: %d", rec.Code)
	}
	header, rows, _ = udSheet(t, f)
	if header[0] != "ID" || header[1] != "E-Mail" || header[len(header)-1] != "Geschlecht" || len(rows) != 4 {
		t.Fatalf("template header/rows: %v %d", header, len(rows))
	}
	for _, r := range rows {
		if r["ID"] == "" || r["Titel"] != "" || r["Anzeigename"] != "" {
			t.Errorf("template row: %v", r)
		}
	}
}

func TestUserDataXLSXImport(t *testing.T) {
	u := newUDEnv(t)
	path := "/api/admin/tenants/" + u.tn.ID.String() + "/userdata/import"
	if r := u.e.do("PUT", "/api/admin/users/"+u.anna.String()+"/overrides", map[string]any{"fields": map[string]any{"jobTitle": "Lead"}}, u.admin); r.code != 200 {
		t.Fatalf("put overrides: %d %v", r.code, r.body)
	}
	sheet := [][]string{
		{"ID", "E-Mail", "Titel", "Standort", "Vorgesetzte:r (E-Mail)", "Gender", "Überschrieben"},
		{u.anna.String(), "", "Dev", "-", u.boss2Email, "", "Titel"},       // clear title (= directory value), empty location, new manager
		{"", strings.ToUpper(u.bossEmail), "Chief", "", "", "", ""},        // matched by email
		{"", "ghost@corp.test", "X", "", "", "", ""},                       // unknown
		{u.boss2.String(), "", "Other Title", "", "Nobody Known", "q", ""}, // bad manager + gender, title still applies
	}
	r := u.e.do("POST", path+"?dryRun=1", udUpload(t, sheet), u.admin)
	if r.code != 200 || r.body["applied"] != nil || r.body["users"] != float64(3) {
		t.Fatalf("dry run: %d %v", r.code, r.body)
	}
	got := map[string]string{}
	for _, x := range r.body["changes"].([]any) {
		c := x.(map[string]any)
		got[c["email"].(string)+"/"+c["field"].(string)] = c["action"].(string) + ":" + c["from"].(string) + "→" + c["to"].(string)
	}
	want := map[string]string{
		u.annaEmail + "/jobTitle":  "clear:Lead→Dev",
		u.annaEmail + "/location":  "set:Berlin→",
		u.annaEmail + "/manager":   "set:" + u.bossEmail + "→" + u.boss2Email,
		u.bossEmail + "/jobTitle":  "set:CEO→Chief",
		u.boss2Email + "/jobTitle": "set:→Other Title",
	}
	if len(got) != len(want) {
		t.Errorf("changes: %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("change %s = %q, want %q (all: %v)", k, got[k], v, got)
		}
	}
	errCodes := map[string]bool{}
	for _, x := range r.body["errors"].([]any) {
		e := x.(map[string]any)
		f, _ := e["field"].(string)
		errCodes[f+":"+e["code"].(string)] = true
	}
	for _, c := range []string{":unknown_user", "manager:unknown_manager", "gender:invalid_gender"} {
		if !errCodes[c] {
			t.Errorf("missing error %s in %v", c, r.body["errors"])
		}
	}
	if a := ovUser(t, u.e, u.tn, u.anna); *a.JobTitle != "Lead" || *a.Location != "Berlin" {
		t.Fatalf("dry run wrote: %v %v", *a.JobTitle, *a.Location)
	}

	r = u.e.do("POST", path, udUpload(t, sheet), u.admin)
	if r.code != 200 || r.body["applied"] != true || len(r.body["changes"].([]any)) != len(want) {
		t.Fatalf("apply: %d %v", r.code, r.body)
	}
	a := ovUser(t, u.e, u.tn, u.anna)
	if _, ov := a.Overrides[store.OvJobTitle]; ov || *a.JobTitle != "Dev" || a.Location != nil || a.ManagerID == nil || *a.ManagerID != u.boss2 {
		t.Fatalf("anna after import: %v %v %v %v", a.Overrides, *a.JobTitle, a.Location, a.ManagerID)
	}
	if _, ov := a.Overrides[store.OvLocation]; !ov {
		t.Errorf("location should be overridden to empty: %v", a.Overrides)
	}
	if b := ovUser(t, u.e, u.tn, u.boss); *b.JobTitle != "Chief" {
		t.Errorf("boss title: %v", *b.JobTitle)
	}
	// same file again: nothing left to do (idempotent)
	r = u.e.do("POST", path+"?dryRun=1", udUpload(t, sheet), u.admin)
	if r.code != 200 || len(r.body["changes"].([]any)) != 0 {
		t.Errorf("second run: %d %v", r.code, r.body["changes"])
	}
	// a directory sync keeps the overrides (location stays empty)
	_ = u.e.s.DB.InTenant(context.Background(), u.tn.ID, func(tx pgx.Tx) error {
		_, err := store.UpsertDirectoryUser(context.Background(), tx, u.tn.ID, store.DirectoryUser{EntraOID: "oid-a-" + u.sfx,
			Email: u.annaEmail, DisplayName: "Anna Alpha", GivenName: "Anna", Surname: "Alpha", JobTitle: "Dev 2", Location: "Hamburg", Enabled: true})
		return err
	})
	if a := ovUser(t, u.e, u.tn, u.anna); a.Location != nil || *a.JobTitle != "Dev 2" {
		t.Errorf("after sync: %v %v", a.Location, *a.JobTitle)
	}
}

func TestUserDataXLSXRejects(t *testing.T) {
	u := newUDEnv(t)
	base := "/api/admin/tenants/" + u.tn.ID.String() + "/userdata"
	// header without ID/email
	if r := u.e.do("POST", base+"/import", udUpload(t, [][]string{{"Titel"}, {"X"}}), u.admin); r.code != 400 || r.body["error"] != "header_missing" {
		t.Errorf("no key column: %d %v", r.code, r.body)
	}
	// "-" for the display name is refused
	r := u.e.do("POST", base+"/import?dryRun=1", udUpload(t, [][]string{{"ID", "Display name"}, {u.anna.String(), "-"}}), u.admin)
	if r.code != 200 || len(r.body["errors"].([]any)) != 1 || r.body["errors"].([]any)[0].(map[string]any)["code"] != "display_name_required" {
		t.Errorf("display name dash: %d %v", r.code, r.body)
	}
	// players: requireAdmin
	player := u.e.user(u.tn, "pl."+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)
	pc := ovSession(t, u.e, u.tn, player, store.RolePlayer)
	if rec, _ := u.get(t, base+".xlsx", pc); rec.Code != 403 {
		t.Errorf("player export: %d", rec.Code)
	}
	if r := u.e.do("POST", base+"/import", udUpload(t, [][]string{{"ID"}, {u.anna.String()}}), pc); r.code != 403 {
		t.Errorf("player import: %d %v", r.code, r.body)
	}
	// tenant admin of another tenant
	other := u.e.tenant(store.TenantActive, false)
	if rec, _ := u.get(t, "/api/admin/tenants/"+other.ID.String()+"/userdata.xlsx", u.admin); rec.Code != 403 {
		t.Errorf("foreign tenant: %d", rec.Code)
	}
	// family tenant
	fam := u.e.familyTenant(plans.Free, false)
	fa := u.e.user(fam, "fa."+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	fc := ovSession(t, u.e, fam, fa, store.RoleTenantAdmin)
	if rec, _ := u.get(t, "/api/admin/tenants/"+fam.ID.String()+"/userdata.xlsx", fc); rec.Code != 400 || !strings.Contains(rec.Body.String(), "edition") {
		t.Errorf("family export: %d %s", rec.Code, rec.Body.String())
	}
	if r := u.e.do("POST", "/api/admin/tenants/"+fam.ID.String()+"/userdata/import", udUpload(t, [][]string{{"ID"}}), fc); r.code != 400 || r.body["error"] != "edition" {
		t.Errorf("family import: %d %v", r.code, r.body)
	}
}
