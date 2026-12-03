package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/directory"
	"github.com/teamguess/backend/internal/store"
)

func ovSession(t *testing.T, e *manualEnv, tn store.Tenant, id uuid.UUID, role string) *http.Cookie {
	t.Helper()
	w := httptest.NewRecorder()
	if err := e.s.Sessions.Create(context.Background(), w, auth.Principal{UserID: id, TenantID: tn.ID, Role: role}); err != nil {
		t.Fatal(err)
	}
	return w.Result().Cookies()[0]
}

func ovUser(t *testing.T, e *manualEnv, tn store.Tenant, id uuid.UUID) store.User {
	t.Helper()
	var u store.User
	if err := e.s.DB.InTenant(context.Background(), tn.ID, func(tx pgx.Tx) error {
		var err error
		u, err = store.GetUser(context.Background(), tx, id)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return u
}

func ovDate(u store.User) string {
	if u.HireDate == nil {
		return ""
	}
	return u.HireDate.Format("2006-01-02")
}

// Graph/Entra import (same store writers as graph.Syncer.Sync): overrides survive, unchecking restores the
// imported value immediately, the snapshot follows later imports.
func TestOverridesSurviveGraphImport(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false, "corp.test")
	// Entra tenant (the manual helper creates manual tenants)
	if _, err := e.s.DB.Sys.Exec(context.Background(), `UPDATE tenants SET settings = settings - 'authMode' || '{"shortcodes": true}' WHERE id=$1`, tn.ID); err != nil {
		t.Fatal(err)
	}
	admin := e.user(tn, "admin."+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	sess := ovSession(t, e, tn, admin, store.RoleTenantAdmin)
	ctx := context.Background()

	var anna, boss, boss2 uuid.UUID
	sync := func(title string, hire int, mgr *uuid.UUID, photo *string) {
		t.Helper()
		if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
			dept, extras, err := store.ResolveDepartments(ctx, tx, tn.ID, []string{"Sales"}, nil)
			if err != nil {
				return err
			}
			if boss, err = store.UpsertDirectoryUser(ctx, tx, tn.ID, store.DirectoryUser{EntraOID: "oid-boss", Email: "boss@corp.test",
				DisplayName: "Big Boss", Enabled: true}); err != nil {
				return err
			}
			if boss2, err = store.UpsertDirectoryUser(ctx, tx, tn.ID, store.DirectoryUser{EntraOID: "oid-boss2", Email: "boss2@corp.test",
				DisplayName: "Other Boss", Enabled: true}); err != nil {
				return err
			}
			if anna, err = store.UpsertDirectoryUser(ctx, tx, tn.ID, store.DirectoryUser{EntraOID: "oid-anna", Email: "anna@corp.test",
				UPN: "anna.long@corp.test", DisplayName: "Anna Alpha", GivenName: "Anna", Surname: "Alpha", DepartmentID: dept, ExtraDeptIDs: extras,
				JobTitle: title, Location: "Berlin", HireDate: mtDate(hire, 1, 1), Enabled: true}); err != nil {
				return err
			}
			if err := store.SetManager(ctx, tx, anna, mgr); err != nil {
				return err
			}
			return store.SetPhotoKey(ctx, tx, anna, photo)
		}); err != nil {
			t.Fatal(err)
		}
	}
	entraPhoto := tn.ID.String() + "/photos/entra.jpg"
	sync("Dev", 2010, nil, &entraPhoto)
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error { return store.SetManager(ctx, tx, anna, &boss) }); err != nil {
		t.Fatal(err)
	}

	// List: all people incl. source and short code (anna.long is no valid code)
	r := e.do("GET", "/api/admin/tenants/"+tn.ID.String()+"/userdata", nil, sess)
	if r.code != 200 {
		t.Fatalf("userdata: %d %v", r.code, r.body)
	}
	users := r.body["users"].([]any)
	var annaRow map[string]any
	for _, x := range users {
		if m := x.(map[string]any); m["email"] == "anna@corp.test" {
			annaRow = m
		}
	}
	if len(users) != 4 || annaRow == nil || annaRow["source"] != "entra" || annaRow["hireDate"] != "2010-01-01" ||
		annaRow["managerName"] != "Big Boss" || annaRow["shortCode"] != nil || len(mtStrings(annaRow["overridden"])) != 0 {
		t.Fatalf("userdata rows: %d %v", len(users), annaRow)
	}

	// Override hire date, title, departments (multi format), manager, short code
	path := "/api/admin/users/" + anna.String() + "/overrides"
	r = e.do("PUT", path, map[string]any{"fields": map[string]any{"hireDate": "2019-05-01", "jobTitle": "Lead",
		"departments": []string{"Marketing", "Sales"}, "managerId": boss2.String(), "shortCode": "aa"}}, sess)
	if r.code != 200 {
		t.Fatalf("put overrides: %d %v", r.code, r.body)
	}
	if imp := r.body["imported"].(map[string]any); imp["hireDate"] != "2010-01-01" || imp["jobTitle"] != "Dev" || imp["managerName"] != "Big Boss" {
		t.Errorf("imported values: %v", imp)
	}
	u := ovUser(t, e, tn, anna)
	if ovDate(u) != "2019-05-01" || *u.JobTitle != "Lead" || !slices.Equal(u.Departments, []string{"Marketing", "Sales"}) ||
		u.ManagerID == nil || *u.ManagerID != boss2 || *u.CodeSource() != "AA" {
		t.Fatalf("effective after override: %s %v %v %v %v", ovDate(u), *u.JobTitle, u.Departments, *u.ManagerID, *u.CodeSource())
	}

	// New sync with changed source values: overridden fields stay, others follow
	newPhoto := tn.ID.String() + "/photos/entra2.jpg"
	sync("Senior Dev", 2011, &boss, &newPhoto)
	u = ovUser(t, e, tn, anna)
	if ovDate(u) != "2019-05-01" || *u.JobTitle != "Lead" || !slices.Equal(u.Departments, []string{"Marketing", "Sales"}) || *u.ManagerID != boss2 {
		t.Fatalf("sync overwrote overrides: %s %v %v", ovDate(u), *u.JobTitle, u.Departments)
	}
	if u.PhotoKey == nil || *u.PhotoKey != newPhoto || *u.Location != "Berlin" {
		t.Errorf("non-overridden photo should follow the sync: %v", u.PhotoKey)
	}
	// Short code in the game directory comes from the override
	var dir []store.DirEntry
	_ = e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error { var err error; dir, err = store.LoadDirectory(ctx, tx); return err })
	for _, d := range dir {
		if d.ID == anna && (d.UPN == nil || directory.ShortCode(*d.UPN) != "AA") {
			t.Errorf("directory short code: %v", d.UPN)
		}
	}

	// Uncheck title + hire date + manager → imported (latest sync) values immediately; departments stay overridden
	r = e.do("PUT", path, map[string]any{"fields": map[string]any{"departments": "Marketing", "shortCode": ""}}, sess)
	if r.code != 200 {
		t.Fatalf("uncheck: %d %v", r.code, r.body)
	}
	u = ovUser(t, e, tn, anna)
	if ovDate(u) != "2011-01-01" || *u.JobTitle != "Senior Dev" || *u.ManagerID != boss || !slices.Equal(u.Departments, []string{"Marketing"}) {
		t.Fatalf("restore: %s %v %v %v", ovDate(u), *u.JobTitle, u.ManagerID, u.Departments)
	}
	if c := u.CodeSource(); c == nil || *c != "" {
		t.Errorf("short code overridden to none: %v", c)
	}
	if got := mtStrings(r.body["overridden"]); !slices.Equal(got, []string{"departments", "shortCode"}) {
		t.Errorf("overridden: %v", got)
	}

	// Photo override: upload wins over the sync, removing restores the Entra photo
	r = e.do("POST", path+"/photo", mtPhotoForm(t), sess)
	if r.code != 200 {
		t.Fatalf("photo override: %d %v", r.code, r.body)
	}
	ovPhoto := *ovUser(t, e, tn, anna).PhotoKey
	if !strings.HasPrefix(ovPhoto, tn.ID.String()+"/photos/"+anna.String()+"-") {
		t.Fatalf("override photo key: %s", ovPhoto)
	}
	sync("Senior Dev", 2011, &boss, &entraPhoto)
	if u = ovUser(t, e, tn, anna); *u.PhotoKey != ovPhoto || *u.SourcePhotoKey() != entraPhoto {
		t.Fatalf("sync replaced the photo override: %v / %v", *u.PhotoKey, u.SourcePhotoKey())
	}
	r = e.do("PUT", path+"/photo", map[string]any{"mode": "none"}, sess)
	if u = ovUser(t, e, tn, anna); r.code != 200 || u.PhotoKey != nil {
		t.Fatalf("photo none: %d %v", r.code, u.PhotoKey)
	}
	if _, _, _, err := e.s.Storage.Get(ctx, ovPhoto); err == nil {
		t.Errorf("old override photo should be deleted")
	}
	r = e.do("PUT", path+"/photo", map[string]any{"mode": "imported"}, sess)
	if u = ovUser(t, e, tn, anna); r.code != 200 || u.PhotoKey == nil || *u.PhotoKey != entraPhoto {
		t.Fatalf("photo restore: %d %v", r.code, u.PhotoKey)
	}
	// Other overrides were kept by the photo endpoints
	if !slices.Equal(u.Departments, []string{"Marketing"}) {
		t.Errorf("photo endpoint dropped other overrides: %v", u.Departments)
	}

	// Validation
	for body, code := range map[string]map[string]any{
		"invalid_date":          {"hireDate": "01.02.2020"},
		"display_name_required": {"displayName": " "},
		"invalid_manager":       {"managerId": anna.String()},
		"invalid_short_code":    {"shortCode": "a.b"},
		"unknown_field":         {"email": "x@corp.test"},
	} {
		if r := e.do("PUT", path, map[string]any{"fields": code}, sess); r.code != 400 || r.body["error"] != body {
			t.Errorf("%s: %d %v", body, r.code, r.body)
		}
	}
}

// XLSX import (manual tenant): overrides survive, the snapshot follows; tenant admins only their tenant.
func TestOverridesSurviveXLSXImport(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false, "corp.test")
	other := e.tenant(store.TenantActive, false, "other.test")
	admin := e.user(tn, "admin."+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	sess := ovSession(t, e, tn, admin, store.RoleTenantAdmin)
	ctx := context.Background()
	rows := func(hire int, title string) []directory.ImportRow {
		return []directory.ImportRow{{Row: 2, GivenName: "Carl", Surname: "Clay", JobTitle: title, Department: "Ops", Location: "Köln",
			Email: "carl@corp.test", HireDate: mtDate(hire, 3, 1)}}
	}
	if _, sum, err := e.s.applyImport(ctx, tn, rows(2001, "Ops"), false, false); err != nil || sum.Created != 1 {
		t.Fatalf("import: %+v %v", sum, err)
	}
	var carl uuid.UUID
	_ = e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		u, err := store.GetUserByEmail(ctx, tx, tn.ID, "carl@corp.test")
		carl = u.ID
		return err
	})
	path := "/api/admin/users/" + carl.String() + "/overrides"
	if r := e.do("PUT", path, map[string]any{"fields": map[string]any{"hireDate": "2015-03-01", "displayName": "Carl C."}}, sess); r.code != 200 {
		t.Fatalf("override: %d %v", r.code, r.body)
	}
	// Re-import with the same data: "unchanged" (overridden fields don't count), values stay
	if _, sum, _ := e.s.applyImport(ctx, tn, rows(2001, "Ops"), false, false); sum.Unchanged != 1 {
		t.Errorf("re-import: %+v", sum)
	}
	// Import with new values: title follows, hire date + display name stay
	if _, sum, _ := e.s.applyImport(ctx, tn, rows(2002, "Ops Lead"), false, false); sum.Updated != 1 {
		t.Errorf("import 2: %+v", sum)
	}
	u := ovUser(t, e, tn, carl)
	if ovDate(u) != "2015-03-01" || u.DisplayName != "Carl C." || *u.JobTitle != "Ops Lead" {
		t.Fatalf("xlsx overwrote overrides: %s %s %s", ovDate(u), u.DisplayName, *u.JobTitle)
	}
	r := e.do("GET", path, nil, sess)
	if imp := r.body["imported"].(map[string]any); r.code != 200 || imp["hireDate"] != "2002-03-01" || imp["displayName"] != "Carl Clay" {
		t.Errorf("imported snapshot: %d %v", r.code, r.body)
	}
	if src := r.body["user"].(map[string]any)["source"]; src != "xlsx" {
		t.Errorf("source: %v", src)
	}
	// Uncheck everything → current import values
	if r := e.do("PUT", path, map[string]any{"fields": map[string]any{}}, sess); r.code != 200 {
		t.Fatalf("clear: %d %v", r.code, r.body)
	}
	if u = ovUser(t, e, tn, carl); ovDate(u) != "2002-03-01" || u.DisplayName != "Carl Clay" || len(u.Overrides) != 0 {
		t.Fatalf("restore: %s %s %v", ovDate(u), u.DisplayName, u.Overrides)
	}
	// Self-edit (profile = source) doesn't beat an override either
	if r := e.do("PUT", path, map[string]any{"fields": map[string]any{"location": "Bonn"}}, sess); r.code != 200 {
		t.Fatal(r.body)
	}
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		return store.SaveProfile(ctx, tx, tn.ID, carl, store.Profile{GivenName: "Carl", Surname: "Clay", Location: "Hamburg", Departments: []string{"Ops"}})
	}); err != nil {
		t.Fatal(err)
	}
	if u = ovUser(t, e, tn, carl); *u.Location != "Bonn" {
		t.Errorf("self-edit beat the override: %v", *u.Location)
	}

	// Tenant admins: not other tenants (list and overrides)
	if r := e.do("GET", "/api/admin/tenants/"+other.ID.String()+"/userdata", nil, sess); r.code != 403 {
		t.Errorf("foreign tenant list: %d", r.code)
	}
	if r := e.do("PUT", path+"?tenant="+other.ID.String(), map[string]any{"fields": map[string]any{}}, sess); r.code != 403 {
		t.Errorf("foreign tenant override: %d", r.code)
	}
	stranger := e.user(other, "x."+uuid.NewString()[:6]+"@other.test", store.RolePlayer)
	if r := e.do("PUT", "/api/admin/users/"+stranger.String()+"/overrides", map[string]any{"fields": map[string]any{}}, sess); r.code != 404 {
		t.Errorf("user of another tenant: %d", r.code)
	}
	// Players: no access
	player := e.user(tn, "p."+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)
	if r := e.do("GET", "/api/admin/tenants/"+tn.ID.String()+"/userdata", nil, ovSession(t, e, tn, player, store.RolePlayer)); r.code != 403 {
		t.Errorf("player list: %d", r.code)
	}
}

// Slug: chosen once on create (validated, unique), immutable afterwards for everyone.
func TestSlugImmutable(t *testing.T) {
	e := newManualEnv(t)
	home := e.tenant(store.TenantActive, false)
	email := "sa." + uuid.NewString()[:6] + "@corp.test"
	sa := e.session(home, e.user(home, email, store.RoleSuperAdmin), store.RoleSuperAdmin, email)
	slug := "acme-" + uuid.NewString()[:6]
	r := e.do("POST", "/api/admin/tenants", map[string]any{"name": "Acme Inc", "slug": " " + strings.ToUpper(slug) + " ", "edition": "company"}, sa)
	if r.code != 201 || r.body["slug"] != slug {
		t.Fatalf("create with slug: %d %v", r.code, r.body)
	}
	id := r.body["id"].(string)
	t.Cleanup(func() { _, _ = e.s.DB.Sys.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, id) })
	if r := e.do("POST", "/api/admin/tenants", map[string]any{"name": "Acme 2", "slug": slug, "edition": "company"}, sa); r.code != 409 || r.body["error"] != "slug_exists" {
		t.Errorf("duplicate slug: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/admin/tenants", map[string]any{"name": "Bad", "slug": "-bad_slug", "edition": "company"}, sa); r.code != 400 || r.body["error"] != "invalid_slug" {
		t.Errorf("invalid slug: %d %v", r.code, r.body)
	}
	// Update: same slug or none = fine, another one = slug_immutable (super admin too)
	if r := e.do("PUT", "/api/admin/tenants/"+id, map[string]any{"name": "Acme Renamed", "slug": slug}, sa); r.code != 200 || r.body["slug"] != slug {
		t.Errorf("update same slug: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", "/api/admin/tenants/"+id, map[string]any{"name": "Acme Renamed"}, sa); r.code != 200 || r.body["slug"] != slug {
		t.Errorf("update without slug: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", "/api/admin/tenants/"+id, map[string]any{"name": "Acme", "slug": slug + "-x"}, sa); r.code != 400 || r.body["error"] != "slug_immutable" {
		t.Errorf("super admin slug change: %d %v", r.code, r.body)
	}
	// Tenant admin of the home tenant
	ta := ovSession(t, e, home, e.user(home, "ta."+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin), store.RoleTenantAdmin)
	if r := e.do("PUT", "/api/admin/tenants/"+home.ID.String(), map[string]any{"name": home.Name, "slug": "other-" + uuid.NewString()[:6]}, ta); r.code != 400 ||
		r.body["error"] != "slug_immutable" {
		t.Errorf("tenant admin slug change: %d %v", r.code, r.body)
	}
}
