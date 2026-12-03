package api

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// sdUser creates a player with a complete profile (so it appears in the directory and in questions) and points.
func (e *manualEnv) sdUser(tn store.Tenant, given, role string, points int) uuid.UUID {
	e.t.Helper()
	ctx := context.Background()
	id := e.user(tn, given+"-"+uuid.NewString()[:6]+"@corp.test", role)
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		if err := store.SaveProfile(ctx, tx, tn.ID, id, store.Profile{GivenName: given, Surname: "Muster", JobTitle: "Dev",
			Departments: []string{"R&D"}, Location: "Köln"}); err != nil {
			return err
		}
		if points == 0 {
			return nil
		}
		if _, err := tx.Exec(ctx, `INSERT INTO player_stats (user_id, tenant_id, points, xp) VALUES ($1,$2,$3,$3)`, id, tn.ID, points); err != nil {
			return err
		}
		return store.AddPoints(ctx, tx, tn.ID, id, points, "test")
	}); err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e *manualEnv) inDirectory(tn store.Tenant, id uuid.UUID) bool {
	e.t.Helper()
	var found bool
	if err := e.s.DB.InTenant(context.Background(), tn.ID, func(tx pgx.Tx) error {
		dir, err := e.s.Engine.Directory(context.Background(), tx, tn.ID)
		found = err == nil && dir.Get(id) != nil
		return err
	}); err != nil {
		e.t.Fatal(err)
	}
	return found
}

func (e *manualEnv) onLeaderboard(tn store.Tenant, viewer, id uuid.UUID) bool {
	e.t.Helper()
	res, err := e.s.Board.Top(context.Background(), tn, "all", 50, viewer)
	if err != nil {
		e.t.Fatal(err)
	}
	return slices.ContainsFunc(res.Rows, func(r store.LeaderRow) bool { return r.UserID == id })
}

func (e *manualEnv) planObjects(tn store.Tenant) int {
	e.t.Helper()
	u, err := store.CountPlanUsage(context.Background(), e.s.DB.Sys, tn.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return u.Objects
}

func listIDs(r mtResp, key string) []string {
	var out []string
	list, _ := r.body[key].([]any)
	for _, x := range list {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m["id"].(string))
		}
	}
	return out
}

// TestAdminSoftDeleteUser: delete → hidden everywhere (directory/questions, profile, people search, leaderboard,
// login/sessions, plan count), listed under "deleted"; permissions; restore; final purge only after soft delete.
func TestAdminSoftDeleteUser(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.tenant(store.TenantActive, false)
	admin := e.sdUser(tn, "Ada", store.RoleTenantAdmin, 0)
	adminSess := e.sessionFor(tn, admin, store.RoleTenantAdmin).cookies
	otherAdmin := e.sdUser(tn, "Otto", store.RoleTenantAdmin, 0)
	viewer := e.sdUser(tn, "Vera", store.RolePlayer, 10)
	viewerSess := e.sessionFor(tn, viewer, store.RolePlayer).cookies
	target := e.sdUser(tn, "Tim", store.RolePlayer, 500)
	targetSess := e.sessionFor(tn, target, store.RolePlayer).cookies

	if !e.inDirectory(tn, target) || !e.onLeaderboard(tn, viewer, target) {
		t.Fatal("target should be visible before the delete")
	}
	if r := e.do("GET", "/api/people/"+target.String(), nil, viewerSess...); r.code != 200 {
		t.Fatalf("profile before: %d %v", r.code, r.body)
	}
	objects := e.planObjects(tn)

	// permissions: nobody deletes themselves, only platform admins delete admins
	if r := e.do("DELETE", "/api/admin/users/"+admin.String(), nil, adminSess...); r.code != 400 || r.body["error"] != "cannot_delete_self" {
		t.Errorf("self delete: %d %v", r.code, r.body)
	}
	if r := e.do("DELETE", "/api/admin/users/"+otherAdmin.String(), nil, adminSess...); r.code != 403 || r.body["error"] != "role_not_allowed" {
		t.Errorf("admin by tenant admin: %d %v", r.code, r.body)
	}
	if r := e.do("DELETE", "/api/admin/users/"+target.String(), nil, viewerSess...); r.code != 403 {
		t.Errorf("player deletes: %d %v", r.code, r.body)
	}

	r := e.do("DELETE", "/api/admin/users/"+target.String(), nil, adminSess...)
	if r.code != 200 || r.body["purgeAt"] == nil {
		t.Fatalf("delete: %d %v", r.code, r.body)
	}
	if r := e.do("DELETE", "/api/admin/users/"+target.String(), nil, adminSess...); r.code != 409 {
		t.Errorf("delete twice: %d %v", r.code, r.body)
	}
	// hidden everywhere
	if r := e.do("GET", "/api/me", nil, targetSess...); r.code != 401 {
		t.Errorf("session of deleted account: %d", r.code)
	}
	if r := e.do("GET", "/api/people/"+target.String(), nil, viewerSess...); r.code != 404 {
		t.Errorf("profile after delete: %d", r.code)
	}
	if r := e.do("GET", "/api/directory/users?q=Tim", nil, viewerSess...); slices.Contains(listIDs(r, "users"), target.String()) {
		t.Errorf("people search still finds the deleted person: %v", r.body)
	}
	if e.inDirectory(tn, target) {
		t.Error("deleted person still in the question directory")
	}
	if e.onLeaderboard(tn, viewer, target) {
		t.Error("deleted person still on the leaderboard")
	}
	if n := e.planObjects(tn); n != objects-1 {
		t.Errorf("plan objects: %d, want %d", n, objects-1)
	}
	// admin list: hidden by default, under ?deleted=1 with purge date and counted
	r = e.do("GET", "/api/admin/users", nil, adminSess...)
	if slices.Contains(listIDs(r, "users"), target.String()) || r.body["counts"].(map[string]any)["deleted"] != 1.0 {
		t.Errorf("default list: %v", r.body)
	}
	r = e.do("GET", "/api/admin/users?deleted=1", nil, adminSess...)
	if ids := listIDs(r, "users"); len(ids) != 1 || ids[0] != target.String() {
		t.Fatalf("deleted list: %v", r.body)
	}
	if row := r.body["users"].([]any)[0].(map[string]any); row["deletedAt"] == nil || row["purgeAt"] == nil {
		t.Errorf("deleted row: %v", row)
	}
	// re-adding the address is refused (restore instead); profile saves (import/self) never re-enable
	u := e.getUser(tn, target)
	if r := e.do("POST", "/api/admin/users", personBody("Tim", u.Email, "player", false), adminSess...); r.code != 409 || r.body["error"] != "email_deleted" {
		t.Errorf("re-add deleted email: %d %v", r.code, r.body)
	}
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		return store.SaveProfile(ctx, tx, tn.ID, target, store.Profile{GivenName: "Tim", Surname: "Neu", JobTitle: "Dev", Departments: []string{"R&D"}, Location: "Köln"})
	}); err != nil {
		t.Fatal(err)
	}
	if u := e.getUser(tn, target); u.AccountEnabled || u.DeletedAt == nil {
		t.Errorf("profile save re-enabled the deleted account: %+v", u.AccountEnabled)
	}
	// final purge only for soft-deleted accounts and with confirmation
	if r := e.do("POST", "/api/admin/users/"+viewer.String()+"/purge", map[string]any{"confirm": true}, adminSess...); r.code != 409 || r.body["error"] != "not_deleted" {
		t.Errorf("purge live account: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/admin/users/"+target.String()+"/purge", map[string]any{}, adminSess...); r.code != 400 || r.body["error"] != "confirm_required" {
		t.Errorf("purge without confirm: %d %v", r.code, r.body)
	}

	// restore: everything is back (game data untouched)
	if r := e.do("POST", "/api/admin/users/"+target.String()+"/restore", nil, adminSess...); r.code != 200 {
		t.Fatalf("restore: %d %v", r.code, r.body)
	}
	if u := e.getUser(tn, target); !u.AccountEnabled || u.DeletedAt != nil {
		t.Errorf("restored account: enabled=%v deleted=%v", u.AccountEnabled, u.DeletedAt)
	}
	if !e.inDirectory(tn, target) || !e.onLeaderboard(tn, viewer, target) {
		t.Error("restored person not visible again")
	}
	if r := e.do("POST", "/api/admin/users/"+target.String()+"/restore", nil, adminSess...); r.code != 409 {
		t.Errorf("restore live: %d %v", r.code, r.body)
	}

	// delete again + purge: row, game data and sessions gone
	e.do("DELETE", "/api/admin/users/"+target.String(), nil, adminSess...)
	if r := e.do("POST", "/api/admin/users/"+target.String()+"/purge", map[string]any{"confirm": true}, adminSess...); r.code != 200 {
		t.Fatalf("purge: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT count(*) FROM users WHERE id=$1`, target); n != 0 {
		t.Errorf("users row after purge: %d", n)
	}
	if n := e.count(`SELECT count(*) FROM points_ledger WHERE user_id=$1`, target); n != 0 {
		t.Errorf("points after purge: %d", n)
	}

	// platform admins may delete admins
	host := e.tenant(store.TenantActive, false)
	sa := e.user(host, "sa-"+uuid.NewString()[:6]+"@x.test", store.RoleSuperAdmin)
	saSess := e.sessionFor(host, sa, store.RoleSuperAdmin).cookies
	if r := e.do("DELETE", "/api/admin/users/"+otherAdmin.String()+"?tenant="+tn.ID.String(), nil, saSess...); r.code != 200 {
		t.Errorf("super admin deletes tenant admin: %d %v", r.code, r.body)
	}
}

// TestSoftDeletePlanRestore: a restore needs plan capacity like a new person.
func TestSoftDeletePlanRestore(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false)
	if _, err := e.s.DB.Sys.Exec(context.Background(), `UPDATE tenants SET plan='free' WHERE id=$1`, tn.ID); err != nil {
		t.Fatal(err)
	}
	e.s.invalidateTenant(tn.ID)
	admin := e.sdUser(tn, "Ada", store.RoleTenantAdmin, 0)
	adminSess := e.sessionFor(tn, admin, store.RoleTenantAdmin).cookies
	target := e.sdUser(tn, "Tim", store.RolePlayer, 0)
	if r := e.do("DELETE", "/api/admin/users/"+target.String(), nil, adminSess...); r.code != 200 {
		t.Fatalf("delete: %d %v", r.code, r.body)
	}
	// fill the free player seats (5) while the target is deleted
	for i := 0; i < 4; i++ {
		e.sdUser(tn, "Fill", store.RolePlayer, 0)
	}
	if r := e.do("POST", "/api/admin/users/"+target.String()+"/restore", nil, adminSess...); r.code != 403 || r.body["error"] != "plan_limit" || r.body["limit"] != plans.LimitPlayers {
		t.Errorf("restore over the player limit: %d %v", r.code, r.body)
	}
}

// TestSoftDeleteDirectorySources: Graph sync / XLSX import keep a soft-deleted account deleted; the directory
// state is remembered for the restore; a purged Entra account leaves a tombstone.
func TestSoftDeleteDirectorySources(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.tenant(store.TenantActive, false)
	oid := "oid-" + uuid.NewString()
	var id uuid.UUID
	up := func(enabled bool) {
		if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
			var err error
			id, err = store.UpsertDirectoryUser(ctx, tx, tn.ID, store.DirectoryUser{EntraOID: oid, Email: oid + "@corp.test",
				DisplayName: "Eva Entra", GivenName: "Eva", Surname: "Entra", JobTitle: "Dev", Enabled: enabled})
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	up(true)
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error { return store.SoftDeleteUser(ctx, tx, id, nil) }); err != nil {
		t.Fatal(err)
	}
	up(true) // sync while deleted
	if u := e.getUser(tn, id); u.AccountEnabled || u.DeletedAt == nil {
		t.Fatalf("sync resurrected the deleted account: enabled=%v", u.AccountEnabled)
	}
	up(false) // left the directory meanwhile → a restore keeps it disabled
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		if err := store.SetEnabled(ctx, tx, id, true); err != nil { // demo-directory path
			return err
		}
		return store.SetEnabled(ctx, tx, id, false)
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error { return store.RestoreUser(ctx, tx, id) }); err != nil {
		t.Fatal(err)
	}
	if u := e.getUser(tn, id); u.AccountEnabled || u.DeletedAt != nil {
		t.Errorf("restore should apply the directory state (disabled): enabled=%v", u.AccountEnabled)
	}
	// purge → tombstone, readmit lifts it
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error { return store.SoftDeleteUser(ctx, tx, id, nil) }); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Engine.PurgeDeletedUser(ctx, tn.ID, id); err != nil {
		t.Fatal(err)
	}
	tomb, err := store.DeletedDirectoryOIDs(ctx, e.s.DB.Sys, tn.ID)
	if err != nil || !tomb[oid] {
		t.Fatalf("tombstone: %v %v", tomb, err)
	}
	if err := store.ReadmitDirectoryOID(ctx, e.s.DB.Sys, tn.ID, oid); err != nil {
		t.Fatal(err)
	}
	if tomb, _ := store.DeletedDirectoryOIDs(ctx, e.s.DB.Sys, tn.ID); tomb[oid] {
		t.Error("readmit kept the tombstone")
	}
}

// TestSoftDeleteAutoPurge: the daily job purges people deleted more than DeletedRetention ago, nobody else.
func TestSoftDeleteAutoPurge(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.tenant(store.TenantActive, false)
	old := e.sdUser(tn, "Olaf", store.RolePlayer, 100)
	fresh := e.sdUser(tn, "Frida", store.RolePlayer, 100)
	live := e.sdUser(tn, "Lena", store.RolePlayer, 100)
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		for _, id := range []uuid.UUID{old, fresh} {
			if err := store.SoftDeleteUser(ctx, tx, id, nil); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `UPDATE users SET deleted_at = now() - interval '31 days' WHERE id=$1`, old)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	users, _, err := e.s.Engine.PurgeDeleted(ctx, tn.ID, time.Now())
	if err != nil || users != 1 {
		t.Fatalf("auto purge: %d %v", users, err)
	}
	for id, want := range map[uuid.UUID]int{old: 0, fresh: 1, live: 1} {
		if n := e.count(`SELECT count(*) FROM users WHERE id=$1`, id); n != want {
			t.Errorf("user %s: %d rows, want %d", id, n, want)
		}
	}
}

// TestFamilySoftDeletePerson: deleting a family person (admin or person page) is a soft delete – person and
// relations vanish from lists/tree, show up in the admin "deleted" list, come back on restore; persons with a
// login take the account along (admins); a player deleting their own person keeps the account; purge.
func TestFamilySoftDeletePerson(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.familyTenant(plans.Basic, false)
	admin := e.user(tn, "adm-"+uuid.NewString()[:6]+"@fam.test", store.RoleTenantAdmin)
	adminSess := e.sessionFor(tn, admin, store.RoleTenantAdmin).cookies
	player, pc := e.famPlayer(tn, "pia-"+uuid.NewString()[:6]+"@fam.test")
	other, oc := e.famPlayer(tn, "olli-"+uuid.NewString()[:6]+"@fam.test")

	mk := func(given string, user *uuid.UUID, birth *time.Time) uuid.UUID {
		var id uuid.UUID
		if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
			p, err := store.InsertFamilyPerson(ctx, tx, tn.ID, store.FamilyPerson{UserID: user, GivenName: given, Surname: "Berg", Birth: family.PDateOf(birth), Source: store.FamilySourceAdmin})
			id = p.ID
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	me := mk("Pia", &player, mtDate(1980, 1, 2))
	olli := mk("Olli", &other, mtDate(1982, 3, 4))
	child := mk("Kim", nil, mtDate(2010, 5, 6))
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		_, err := store.InsertFamilyRelation(ctx, tx, tn.ID, store.FamilyRelation{Kind: "parent", AID: me, BID: child})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	objects := e.planObjects(tn)
	relationsOf := func(id uuid.UUID) int {
		r := e.do("GET", "/api/family/persons/"+id.String(), nil, pc)
		rels, _ := r.body["relations"].([]any)
		return len(rels)
	}
	if relationsOf(me) != 1 {
		t.Fatal("relation missing before delete")
	}

	// admin deletes the child → hidden, in the deleted list, relation gone, plan object freed
	if r := e.do("DELETE", "/api/admin/family/persons/"+child.String(), nil, adminSess...); r.code != 200 {
		t.Fatalf("delete child: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/family/persons", nil, pc); slices.Contains(listIDs(r, "persons"), child.String()) {
		t.Error("deleted person still listed")
	}
	if r := e.do("GET", "/api/family/persons/"+child.String(), nil, pc); r.code != 404 {
		t.Errorf("deleted person page: %d", r.code)
	}
	if relationsOf(me) != 0 {
		t.Error("relation of the deleted person still visible")
	}
	if n := e.planObjects(tn); n != objects-1 {
		t.Errorf("plan objects: %d want %d", n, objects-1)
	}
	r := e.do("GET", "/api/admin/family/deleted", nil, adminSess...)
	if ids := listIDs(r, "persons"); len(ids) != 1 || ids[0] != child.String() || r.body["retentionDays"] != 30.0 {
		t.Fatalf("deleted list: %v", r.body)
	}
	// a new person with the same name/birth date is allowed while the old one is deleted; restoring the old one then conflicts
	dup := mk("Kim", nil, mtDate(2010, 5, 6))
	if r := e.do("POST", "/api/admin/family/persons/"+child.String()+"/restore", nil, adminSess...); r.code != 409 || r.body["error"] != "duplicate_person" {
		t.Errorf("restore over duplicate: %d %v", r.code, r.body)
	}
	if _, err := e.s.DB.Sys.Exec(ctx, `DELETE FROM family_persons WHERE id=$1`, dup); err != nil {
		t.Fatal(err)
	}
	if r := e.do("POST", "/api/admin/family/persons/"+child.String()+"/restore", nil, adminSess...); r.code != 200 {
		t.Fatalf("restore: %d %v", r.code, r.body)
	}
	if relationsOf(me) != 1 {
		t.Error("relation not restored")
	}

	// admin deletes a person with login → the account is soft-deleted too, restored together
	if r := e.do("DELETE", "/api/admin/family/persons/"+olli.String(), nil, adminSess...); r.code != 200 {
		t.Fatalf("delete olli: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/me", nil, oc); r.code != 401 {
		t.Errorf("session of the deleted login: %d", r.code)
	}
	if u := e.getUser(tn, other); u.DeletedAt == nil {
		t.Error("linked account not deleted")
	}
	if r := e.do("POST", "/api/admin/family/persons/"+olli.String()+"/restore", nil, adminSess...); r.code != 200 {
		t.Fatalf("restore olli: %d %v", r.code, r.body)
	}
	if u := e.getUser(tn, other); u.DeletedAt != nil || !u.AccountEnabled {
		t.Error("linked account not restored")
	}
	// user delete in Admin → Users takes the person along
	if r := e.do("DELETE", "/api/admin/users/"+other.String(), nil, adminSess...); r.code != 200 {
		t.Fatalf("delete user: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/family/persons", nil, pc); slices.Contains(listIDs(r, "persons"), olli.String()) {
		t.Error("person of the deleted user still listed")
	}
	if r := e.do("POST", "/api/admin/users/"+other.String()+"/restore", nil, adminSess...); r.code != 200 {
		t.Fatalf("restore user: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/family/persons", nil, pc); !slices.Contains(listIDs(r, "persons"), olli.String()) {
		t.Error("person of the restored user missing")
	}

	// a player deleting their own person keeps the account (link dropped)
	if r := e.do("DELETE", "/api/family/persons/"+me.String(), nil, pc); r.code != 200 {
		t.Fatalf("own delete: %d %v", r.code, r.body)
	}
	if u := e.getUser(tn, player); u.DeletedAt != nil || !u.AccountEnabled {
		t.Error("own person delete must not delete the account")
	}
	if r := e.do("GET", "/api/me", nil, pc); r.code != 200 {
		t.Errorf("player session after own delete: %d", r.code)
	}

	// final purge (confirmation required); the child's relation goes with the deleted parent's purge
	if r := e.do("POST", "/api/admin/family/persons/"+me.String()+"/purge", map[string]any{}, adminSess...); r.code != 400 {
		t.Errorf("purge without confirm: %d", r.code)
	}
	if r := e.do("POST", "/api/admin/family/persons/"+child.String()+"/purge", map[string]any{"confirm": true}, adminSess...); r.code != 409 {
		t.Errorf("purge live person: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/admin/family/persons/"+me.String()+"/purge", map[string]any{"confirm": true}, adminSess...); r.code != 200 {
		t.Fatalf("purge: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT count(*) FROM family_persons WHERE id=$1`, me); n != 0 {
		t.Errorf("person row after purge: %d", n)
	}
	if n := e.count(`SELECT count(*) FROM family_relations WHERE a_id=$1 OR b_id=$1`, me); n != 0 {
		t.Errorf("relations after purge: %d", n)
	}

	// auto purge: person + linked deleted login after the retention period
	e.do("DELETE", "/api/admin/family/persons/"+olli.String(), nil, adminSess...)
	if _, err := e.s.DB.Sys.Exec(ctx, `UPDATE family_persons SET deleted_at = now() - interval '31 days' WHERE id=$1`, olli); err != nil {
		t.Fatal(err)
	}
	users, persons, err := e.s.Engine.PurgeDeleted(ctx, tn.ID, time.Now())
	if err != nil || persons != 1 || users != 1 {
		t.Fatalf("auto purge family: users=%d persons=%d %v", users, persons, err)
	}
	if n := e.count(`SELECT count(*) FROM users WHERE id=$1`, other); n != 0 {
		t.Errorf("linked login after auto purge: %d", n)
	}
}
