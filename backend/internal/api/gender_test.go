package api

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

// Gender review: admins and moderators see the effective gender with its source and can override it (only the
// gender key), players can't; admins can also set it via the override dialog; the user list carries it.
func TestGenderReviewAndOverride(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false, "corp.test")
	ctx := context.Background()
	admin := e.user(tn, "admin."+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	mod := e.user(tn, "mod."+uuid.NewString()[:6]+"@corp.test", store.RoleModerator)
	player := e.user(tn, "player."+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)
	kim := e.user(tn, "kim@corp.test", store.RolePlayer)
	peter := e.user(tn, "peter@corp.test", store.RolePlayer)
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE users SET given_name = CASE WHEN id=$1 THEN 'Kim' ELSE 'Peter' END,
			display_name = CASE WHEN id=$1 THEN 'Kim Lee' ELSE 'Peter Paul' END, job_title='Dev' WHERE id IN ($1,$2)`, kim, peter)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	adminS := ovSession(t, e, tn, admin, store.RoleTenantAdmin)
	modS := ovSession(t, e, tn, mod, store.RoleModerator)
	playerS := ovSession(t, e, tn, player, store.RolePlayer)

	genderOf := func(r mtResp, id uuid.UUID) map[string]any {
		t.Helper()
		people, _ := r.body["people"].([]any)
		for _, p := range people {
			m := p.(map[string]any)
			if m["id"] == id.String() {
				return m["genderInfo"].(map[string]any)
			}
		}
		t.Fatalf("person %s missing: %v", id, r.body)
		return nil
	}
	// players: no access
	if r := e.do("GET", "/api/admin/genders", nil, playerS); r.code != 403 {
		t.Fatalf("player list: %d", r.code)
	}
	if r := e.do("PUT", "/api/admin/users/"+kim.String()+"/gender", map[string]any{"gender": "f"}, playerS); r.code != 403 {
		t.Fatalf("player override: %d", r.code)
	}
	// moderator: sees name inference
	r := e.do("GET", "/api/admin/genders", nil, modS)
	if r.code != 200 {
		t.Fatalf("moderator list: %d %v", r.code, r.body)
	}
	if g := genderOf(r, peter); g["gender"] != "m" || g["genderSource"] != "name" {
		t.Fatalf("peter: %v", g)
	}
	if g := genderOf(r, kim); g["gender"] != "x" || g["genderSource"] != "unknown" {
		t.Fatalf("kim: %v", g)
	}
	// moderator overrides Kim → female; other overrides stay untouched
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		return store.SetOverrides(ctx, tx, kim, map[string]any{store.OvJobTitle: "Lead"})
	}); err != nil {
		t.Fatal(err)
	}
	r = e.do("PUT", "/api/admin/users/"+kim.String()+"/gender", map[string]any{"gender": "f"}, modS)
	if r.code != 200 || r.body["genderInfo"].(map[string]any)["genderSource"] != "override" {
		t.Fatalf("moderator override: %d %v", r.code, r.body)
	}
	if u := ovUser(t, e, tn, kim); u.JobTitle == nil || *u.JobTitle != "Lead" || string(u.Overrides["gender"]) != `"f"` {
		t.Fatalf("overrides after gender change: %v %v", u.JobTitle, u.Overrides)
	}
	if r := e.do("PUT", "/api/admin/users/"+kim.String()+"/gender", map[string]any{"gender": "q"}, modS); r.code != 400 {
		t.Fatalf("invalid gender: %d", r.code)
	}
	// moderators still can't reach the admin user list
	if r := e.do("GET", "/api/admin/users", nil, modS); r.code != 403 {
		t.Fatalf("moderator user list: %d", r.code)
	}
	// admin: user list + user data carry the gender info
	r = e.do("GET", "/api/admin/users?limit=200", nil, adminS)
	found := false
	for _, u := range r.body["users"].([]any) {
		m := u.(map[string]any)
		if m["id"] == kim.String() {
			gi := m["genderInfo"].(map[string]any)
			found = gi["gender"] == "f" && gi["genderOverride"] == "f"
		}
	}
	if !found {
		t.Fatalf("admin user list without gender: %v", r.body)
	}
	// admin override dialog: the full override set incl. gender; omitting gender removes the override
	path := "/api/admin/users/" + kim.String() + "/overrides"
	r = e.do("GET", path, nil, adminS)
	if r.code != 200 || r.body["genderAuto"].(map[string]any)["gender"] != "x" {
		t.Fatalf("override detail: %d %v", r.code, r.body)
	}
	r = e.do("PUT", path, map[string]any{"fields": map[string]any{"jobTitle": "Lead", "gender": "m"}}, adminS)
	if r.code != 200 || r.body["user"].(map[string]any)["genderInfo"].(map[string]any)["gender"] != "m" {
		t.Fatalf("override dialog gender: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", path, map[string]any{"fields": map[string]any{"gender": "z"}}, adminS); r.code != 400 {
		t.Fatalf("invalid gender in dialog: %d", r.code)
	}
	r = e.do("PUT", path, map[string]any{"fields": map[string]any{"jobTitle": "Lead"}}, adminS)
	if gi := r.body["user"].(map[string]any)["genderInfo"].(map[string]any); gi["genderSource"] != "unknown" {
		t.Fatalf("override removed: %v", gi)
	}
	// admin removes via the staff endpoint too (null = automatic)
	if r := e.do("PUT", "/api/admin/users/"+peter.String()+"/gender", map[string]any{"gender": nil}, adminS); r.code != 200 {
		t.Fatalf("admin reset: %d", r.code)
	}
	// age group: photo estimate shown, manual override wins (moderators may set it), survives the override dialog
	if _, err := e.s.DB.Sys.Exec(ctx, `INSERT INTO photo_traits (tenant_id, subject_id, photo_key, photo_hash, model_id, traits)
		VALUES ($1,$2,'k','h','m','{"age":"30-39"}')`, tn.ID, peter); err != nil {
		t.Fatal(err)
	}
	ageOf := func(r mtResp) map[string]any {
		t.Helper()
		for _, p := range r.body["people"].([]any) {
			if m := p.(map[string]any); m["id"] == peter.String() {
				return m["ageInfo"].(map[string]any)
			}
		}
		t.Fatalf("peter missing: %v", r.body)
		return nil
	}
	if a := ageOf(e.do("GET", "/api/admin/genders", nil, modS)); a["age"] != "30-39" || a["ageSource"] != "photo" {
		t.Fatalf("photo age: %v", a)
	}
	agePath := "/api/admin/users/" + peter.String() + "/age"
	if r := e.do("PUT", agePath, map[string]any{"age": "35"}, modS); r.code != 400 {
		t.Fatalf("invalid age: %d", r.code)
	}
	if r := e.do("PUT", agePath, map[string]any{"age": "50-59"}, playerS); r.code != 403 {
		t.Fatalf("player age: %d", r.code)
	}
	r = e.do("PUT", agePath, map[string]any{"age": "50-59"}, modS)
	if a := r.body["ageInfo"].(map[string]any); r.code != 200 || a["age"] != "50-59" || a["ageSource"] != "override" || a["agePhoto"] != "30-39" {
		t.Fatalf("age override: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", "/api/admin/users/"+peter.String()+"/overrides", map[string]any{"fields": map[string]any{"jobTitle": "Boss"}}, adminS); r.code != 200 {
		t.Fatalf("dialog: %d %v", r.code, r.body)
	}
	if a := ageOf(e.do("GET", "/api/admin/genders", nil, modS)); a["ageOverride"] != "50-59" {
		t.Fatalf("age override lost by the dialog: %v", a)
	}
	if r := e.do("PUT", agePath, map[string]any{"age": nil}, modS); r.body["ageInfo"].(map[string]any)["ageSource"] != "photo" {
		t.Fatalf("age reset: %v", r.body)
	}
	// deactivated accounts are not listed
	if _, err := e.s.DB.Sys.Exec(ctx, `UPDATE users SET account_enabled=false WHERE id=$1`, peter); err != nil {
		t.Fatal(err)
	}
	for _, p := range e.do("GET", "/api/admin/genders", nil, modS).body["people"].([]any) {
		if p.(map[string]any)["id"] == peter.String() {
			t.Fatal("deactivated person listed")
		}
	}
	// players never see the gender (own profile / me)
	if r := e.do("GET", "/api/me", nil, playerS); r.code == 200 {
		if _, ok := r.body["user"].(map[string]any)["genderInfo"]; ok {
			t.Fatal("gender leaked to players")
		}
	}
}

// Face match setting: tenant admins switch it (inherit/off/local); off deletes the traits; invalid values fail.
func TestFaceMatchSetting(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false, "corp.test")
	ctx := context.Background()
	admin := e.user(tn, "admin."+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	adminS := ovSession(t, e, tn, admin, store.RoleTenantAdmin)
	if _, err := e.s.DB.Sys.Exec(ctx, `INSERT INTO photo_traits (tenant_id, subject_id, photo_key, photo_hash, model_id, traits)
		VALUES ($1,$2,'k','h','m','{"age":"30-39"}')`, tn.ID, admin); err != nil {
		t.Fatal(err)
	}
	r := e.do("GET", "/api/admin/face-match", nil, adminS)
	if r.code != 200 || r.body["tenant"] != "" || r.body["global"] != "local" {
		t.Fatalf("status: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", "/api/admin/tenants/"+tn.ID.String(), map[string]any{"name": tn.Name, "slug": tn.Slug, "settings": map[string]any{"faceMatch": "bogus"}}, adminS); r.code != 400 {
		t.Fatalf("invalid mode: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", "/api/admin/tenants/"+tn.ID.String(), map[string]any{"name": tn.Name, "slug": tn.Slug, "settings": map[string]any{"faceMatch": "off"}}, adminS); r.code != 200 {
		t.Fatalf("off: %d %v", r.code, r.body)
	}
	var n int
	_ = e.s.DB.Sys.QueryRow(ctx, `SELECT count(*) FROM photo_traits WHERE tenant_id=$1`, tn.ID).Scan(&n)
	if n != 0 {
		t.Fatal("traits not deleted when switched off")
	}
	r = e.do("GET", "/api/admin/face-match", nil, adminS)
	if r.body["tenant"] != "off" || r.body["mode"] != "off" {
		t.Fatalf("status after off: %v", r.body)
	}
}
