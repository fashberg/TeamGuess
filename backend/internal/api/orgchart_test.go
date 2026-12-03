package api

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

// Org chart: only visible people, nearest visible manager, departments; family tenants get 403.
func TestDirectoryChart(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.tenant(store.TenantActive, false, "chart.test")
	mk := func(name string) uuid.UUID {
		return e.user(tn, name+"."+uuid.NewString()[:6]+"@chart.test", store.RolePlayer)
	}
	boss, hiddenMgr, dev, sales, opted, guest, disabled := mk("boss"), mk("hidden"), mk("dev"), mk("sales"), mk("opted"), mk("guest"), mk("disabled")
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		eng, err := store.UpsertDepartment(ctx, tx, tn.ID, "Engineering")
		if err != nil {
			return err
		}
		mkt, err := store.UpsertDepartment(ctx, tx, tn.ID, "Marketing")
		if err != nil {
			return err
		}
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{`UPDATE users SET display_name='Ada Boss', job_title='CEO' WHERE id=$1`, []any{boss}},
			{`UPDATE users SET display_name='Hugo Hidden', manager_id=$2, admin_opt_out=true WHERE id=$1`, []any{hiddenMgr, boss}},
			{`UPDATE users SET display_name='Dora Dev', manager_id=$2, department_id=$3, extra_department_ids=ARRAY[$4::uuid] WHERE id=$1`, []any{dev, hiddenMgr, eng, mkt}},
			{`UPDATE users SET display_name='Sam Sales', manager_id=$2, department_id=$3 WHERE id=$1`, []any{sales, boss, mkt}},
			{`UPDATE users SET display_name='Otto Opted', manager_id=$2, user_opt_out=true WHERE id=$1`, []any{opted, boss}},
			{`UPDATE users SET display_name='Gus Guest', guest=true WHERE id=$1`, []any{guest}},
			{`UPDATE users SET display_name='Dis Abled', account_enabled=false WHERE id=$1`, []any{disabled}},
		} {
			if _, err := tx.Exec(ctx, q.sql, q.args...); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.s.Engine.InvalidateDirectory(tn.ID)

	r := e.do("GET", "/api/directory/chart", nil, e.sessionFor(tn, sales, store.RolePlayer).cookies...)
	if r.code != 200 {
		t.Fatalf("chart: %d %v", r.code, r.body)
	}
	people := map[string]map[string]any{}
	var order []string
	for _, x := range r.body["people"].([]any) {
		p := x.(map[string]any)
		people[p["id"].(string)] = p
		order = append(order, p["name"].(string))
	}
	if len(people) != 3 || people[boss.String()] == nil || people[dev.String()] == nil || people[sales.String()] == nil {
		t.Fatalf("visible people: %v", order)
	}
	if order[0] != "Ada Boss" || order[1] != "Dora Dev" || order[2] != "Sam Sales" {
		t.Errorf("sorted by name: %v", order)
	}
	if people[boss.String()]["managerId"] != nil || people[boss.String()]["title"] != "CEO" {
		t.Errorf("boss: %v", people[boss.String()])
	}
	// hidden manager is skipped: Dora reports to the next visible manager above
	if people[dev.String()]["managerId"] != boss.String() || people[sales.String()]["managerId"] != boss.String() {
		t.Errorf("managers: dev %v sales %v", people[dev.String()]["managerId"], people[sales.String()]["managerId"])
	}
	if d := people[dev.String()]; d["department"] != "Engineering" || len(d["departments"].([]any)) != 2 {
		t.Errorf("departments: %v", d)
	}
	if d := people[boss.String()]["departments"]; d == nil || len(d.([]any)) != 0 {
		t.Errorf("no departments → empty list: %v", d)
	}

	if _, ok := people[boss.String()]["code"]; ok {
		t.Errorf("short codes off → no code: %v", people[boss.String()])
	}
	// the creator flag (easter egg): the super admin
	if _, err := e.s.DB.Sys.Exec(ctx, `UPDATE users SET role='super_admin' WHERE id=$1`, dev); err != nil {
		t.Fatal(err)
	}
	// short codes on: the code from the UPN comes along (the directory cache is per tenant, so invalidate)
	if _, err := e.s.DB.Sys.Exec(ctx, `UPDATE users SET upn='ADB@chart.test' WHERE id=$1`, boss); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.DB.Sys.Exec(ctx, `UPDATE tenants SET settings = settings || '{"shortcodes": true}' WHERE id=$1`, tn.ID); err != nil {
		t.Fatal(err)
	}
	e.s.Engine.InvalidateDirectory(tn.ID)
	e.s.invalidateTenant(tn.ID)
	r = e.do("GET", "/api/directory/chart", nil, e.sessionFor(tn, sales, store.RolePlayer).cookies...)
	for _, x := range r.body["people"].([]any) {
		p := x.(map[string]any)
		if p["id"] == boss.String() && (p["code"] != "ADB" || p["creator"] != nil) {
			t.Errorf("short code: %v", p)
		}
		if p["id"] == dev.String() && p["creator"] != true {
			t.Errorf("creator flag: %v", p)
		}
	}

	// family tenants have the family tree instead
	fam := e.familyTenant("free", false)
	fid, fc := e.famPlayer(fam, "chart."+uuid.NewString()[:6]+"@fam.test")
	_ = fid
	if r := e.do("GET", "/api/directory/chart", nil, fc); r.code != 403 || r.body["error"] != "edition" {
		t.Errorf("family: %d %v", r.code, r.body)
	}
}
