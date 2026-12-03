package api

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/directory"
	"github.com/teamguess/backend/internal/graph"
	"github.com/teamguess/backend/internal/store"
)

// XLSX import with "disable missing": disabled accounts are signed out immediately (not in dry run).
func TestImportDeactivationEndsSessions(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.tenant(store.TenantActive, false, "corp.test")
	admin := e.user(tn, "admin."+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	emp := e.user(tn, "old."+uuid.NewString()[:6]+"@corp.test", store.RoleEmployee)
	var kicked []uuid.UUID
	e.s.Sessions.OnDestroyUser = func(_ context.Context, id uuid.UUID, _ string) { kicked = append(kicked, id) }

	rows := []directory.ImportRow{{Row: 2, Surname: "Alt", GivenName: "Anna", JobTitle: "CEO", Department: "Leitung",
		Location: "Berlin", Email: "anna@corp.test", HireDate: mtDate(2019, 4, 1)}}
	if _, sum, err := e.s.applyImport(ctx, tn, rows, true, true); err != nil || sum.Deactivated != 1 {
		t.Fatalf("dry run: %+v %v", sum, err)
	}
	if len(kicked) != 0 {
		t.Fatalf("Dry-Run darf niemanden abmelden: %v", kicked)
	}
	if _, sum, err := e.s.applyImport(ctx, tn, rows, true, false); err != nil || sum.Deactivated != 1 {
		t.Fatalf("apply: %+v %v", sum, err)
	}
	if !slices.Equal(kicked, []uuid.UUID{emp}) || slices.Contains(kicked, admin) {
		t.Fatalf("abgemeldet: %v, erwartet nur %s", kicked, emp)
	}
}

// demoTenant: tenant without Entra and not manual → Graph sync uses the demo directory (existing accounts).
func demoTenant(e *manualEnv, sep string, rules *directory.Rules) store.Tenant {
	e.t.Helper()
	slug := "dm-" + uuid.NewString()[:8]
	tn, err := store.CreateTenant(context.Background(), e.s.DB.Sys, store.TenantInput{Name: "Demo " + slug, Slug: slug,
		Status: store.TenantActive, Settings: store.TenantSettings{DepartmentSeparator: sep, ImportRules: rules}}, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _, _ = e.s.DB.Sys.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, tn.ID) })
	return tn
}

// demoUser creates an account with name, UPN and (raw) department.
func demoUser(e *manualEnv, tn store.Tenant, upn, dept string) uuid.UUID {
	e.t.Helper()
	ctx := context.Background()
	var id uuid.UUID
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		var err error
		if id, err = store.CreateUser(ctx, tx, tn.ID, nil, upn, upn, store.RoleEmployee); err != nil {
			return err
		}
		dep, _, err := store.ResolveDepartments(ctx, tx, tn.ID, []string{dept}, map[string]uuid.UUID{})
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE users SET given_name='Max', surname='Muster', upn=$2, department_id=$3 WHERE id=$1`, id, upn, dep)
		return err
	}); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// Graph sync (demo directory): accounts disabled by rule go to OnDisabled; department rules also match
// individual parts via separator; the preview shows the short code from the UPN.
func TestSyncDisabledCallbackAndDepartmentParts(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	rules := directory.Rules{Mode: "rules", Include: []directory.Rule{{Conditions: []directory.Condition{
		{Field: directory.FieldDepartment, Op: directory.OpEquals, Values: []string{"marketing"}}}}}}
	tn := demoTenant(e, ";", &rules)
	keep := demoUser(e, tn, "ms@demo.test", "Vertrieb; Marketing")
	drop := demoUser(e, tn, "max.mustermann@demo.test", "IT")
	var off []uuid.UUID
	sy := &graph.Syncer{DB: e.s.DB, Storage: e.s.Storage, Box: e.s.Box,
		OnDisabled: func(_ context.Context, ids []uuid.UUID) { off = append(off, ids...) }}

	p, err := sy.Preview(ctx, tn.ID, rules, 0)
	if err != nil {
		t.Fatal(err)
	}
	codes := map[string]string{}
	for _, r := range p.Rows {
		codes[r.UPN] = r.ShortCode
		if r.UPN == "ms@demo.test" && !r.Import {
			t.Errorf("Teil-Abteilung „Marketing“ sollte passen: %+v", r)
		}
	}
	if codes["ms@demo.test"] != "MS" || codes["max.mustermann@demo.test"] != "" {
		t.Errorf("Kürzel: %v", codes)
	}

	rep, err := sy.Sync(ctx, tn.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Users != 1 || rep.Disabled != 1 || !slices.Equal(off, []uuid.UUID{drop}) {
		t.Fatalf("report %+v, OnDisabled %v (keep %s, drop %s)", rep, off, keep, drop)
	}
	// Sync again: nobody newly disabled → no callback
	off = nil
	if _, err := sy.Sync(ctx, tn.ID); err != nil || len(off) != 0 {
		t.Fatalf("zweiter Sync: %v %v", off, err)
	}
}

// DisableMissingUsers returns the IDs of the disabled Entra accounts.
func TestDisableMissingUsersReturnsIDs(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := demoTenant(e, "", nil)
	var gone, stay uuid.UUID
	err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		a, b := "oid-a-"+uuid.NewString()[:6], "oid-b-"+uuid.NewString()[:6]
		var err error
		if stay, err = store.CreateUser(ctx, tx, tn.ID, &a, "a@demo.test", "A", store.RoleEmployee); err != nil {
			return err
		}
		if gone, err = store.CreateUser(ctx, tx, tn.ID, &b, "b@demo.test", "B", store.RoleEmployee); err != nil {
			return err
		}
		ids, err := store.DisableMissingUsers(ctx, tx, tn.ID, []string{a})
		if err != nil {
			return err
		}
		if !slices.Equal(ids, []uuid.UUID{gone}) {
			t.Errorf("deaktiviert: %v, erwartet %s (nicht %s)", ids, gone, stay)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
