package api

import (
	"context"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/directory"
	"github.com/teamguess/backend/internal/store"
)

// Multiple departments: separator in tenant settings, import, admin profile, people list, re-splitting.
func TestMultipleDepartments(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false, "corp.test")
	admin := e.user(tn, "admin."+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	emp := e.user(tn, "emp."+uuid.NewString()[:6]+"@corp.test", store.RoleEmployee)
	ctx := context.Background()
	w := httptest.NewRecorder()
	_ = e.s.Sessions.Create(ctx, w, auth.Principal{UserID: admin, TenantID: tn.ID, Role: store.RoleTenantAdmin})
	sess := w.Result().Cookies()[0]

	setSep := func(sep string) mtResp {
		t.Helper()
		return e.do("PUT", "/api/admin/tenants/"+tn.ID.String(), map[string]any{"name": tn.Name, "settings": map[string]any{"departmentSeparator": sep}}, sess)
	}
	if r := setSep(","); r.code != 400 || r.body["error"] != "invalid_department_separator" {
		t.Fatalf("ungültiges Trennzeichen: %d %v", r.code, r.body)
	}
	if r := setSep(";"); r.code != 200 || r.body["settings"].(map[string]any)["departmentSeparator"] != ";" ||
		r.body["settings"].(map[string]any)["authMode"] != "manual" {
		t.Fatalf("Trennzeichen setzen: %d %v", r.code, r.body)
	}

	// Import: "Vertrieb; Marketing ; vertrieb" → Vertrieb (primary) + Marketing
	tn.Settings.DepartmentSeparator = ";"
	rows := []directory.ImportRow{{Row: 2, Surname: "Bau", GivenName: "Bob", JobTitle: "Dev", Department: "Vertrieb; Marketing ; vertrieb",
		Location: "Hamburg", Email: "bob@corp.test", HireDate: mtDate(2021, 1, 15)}}
	if _, sum, err := e.s.applyImport(ctx, tn, rows, false, false); err != nil || sum.Created != 1 {
		t.Fatalf("import: %+v %v", sum, err)
	}
	if _, sum, _ := e.s.applyImport(ctx, tn, rows, false, false); sum.Unchanged != 1 {
		t.Errorf("re-import sollte unverändert sein: %+v", sum)
	}
	get := func(email string) store.User {
		t.Helper()
		var u store.User
		if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
			var err error
			u, err = store.GetUserByEmail(ctx, tx, tn.ID, email)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return u
	}
	bob := get("bob@corp.test")
	if bob.DepartmentName == nil || *bob.DepartmentName != "Vertrieb" || !slices.Equal(bob.Departments, []string{"Vertrieb", "Marketing"}) ||
		len(bob.ExtraDeptIDs) != 1 {
		t.Fatalf("bob: %v %v", bob.DepartmentName, bob.Departments)
	}

	// Admin profile: "HR; Marketing" → HR (primary) + Marketing; form field shows both
	r := e.do("PUT", "/api/admin/users/"+emp.String()+"/profile", map[string]any{"givenName": "Olga", "surname": "Old", "jobTitle": "HR",
		"department": " HR ;Marketing", "location": "Köln", "hireDate": "2015-02-01"}, sess)
	if r.code != 200 {
		t.Fatalf("admin profile: %d %v", r.code, r.body)
	}
	prof := r.body["profile"].(map[string]any)
	if prof["department"] != "HR; Marketing" || !slices.Equal(mtStrings(prof["departments"]), []string{"HR", "Marketing"}) {
		t.Errorf("profil: %v", prof)
	}

	// People list and department list also contain additional departments
	_ = e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		names := func(dep string) []string {
			ps, err := store.PeopleByGroup(ctx, tx, dep, "")
			if err != nil {
				t.Fatal(err)
			}
			var out []string
			for _, p := range ps {
				out = append(out, p.DisplayName)
			}
			return out
		}
		if got := names("Marketing"); !slices.Equal(got, []string{"Bob Bau", "Olga Old"}) {
			t.Errorf("Marketing: %v", got)
		}
		if got := names("HR"); !slices.Equal(got, []string{"Olga Old"}) {
			t.Errorf("HR: %v", got)
		}
		deps, _ := store.ListDepartments(ctx, tx)
		var dn []string
		for _, d := range deps {
			dn = append(dn, d.Name)
		}
		if !slices.Equal(dn, []string{"HR", "Marketing", "Vertrieb"}) {
			t.Errorf("Abteilungen: %v", dn)
		}
		return nil
	})

	// Turning off merges the departments back into one, turning on splits them again
	if r := setSep(""); r.code != 200 {
		t.Fatalf("aus: %d %v", r.code, r.body)
	}
	if bob = get("bob@corp.test"); !slices.Equal(bob.Departments, []string{"Vertrieb; Marketing"}) || len(bob.ExtraDeptIDs) != 0 {
		t.Errorf("nach Ausschalten: %v", bob.Departments)
	}
	if r := setSep(";"); r.code != 200 {
		t.Fatalf("ein: %d %v", r.code, r.body)
	}
	if bob = get("bob@corp.test"); !slices.Equal(bob.Departments, []string{"Vertrieb", "Marketing"}) {
		t.Errorf("nach Einschalten: %v", bob.Departments)
	}
}
