package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// startSelfDelete: POST /api/me/delete/start → the confirmation code.
func (e *manualEnv) startSelfDelete(c ...*http.Cookie) string {
	e.t.Helper()
	r := e.do("POST", "/api/me/delete/start", nil, c...)
	code, _ := r.body["code"].(string)
	if r.code != 200 || len(code) != 6 || r.body["expiresIn"] != 600.0 {
		e.t.Fatalf("delete start: %d %v", r.code, r.body)
	}
	return code
}

// reRegister runs the email-code flow (start → mail → verify) for an address; returns the verify response.
func (e *manualEnv) reRegister(tn store.Tenant, email string, mailNo int) mtResp {
	e.t.Helper()
	if r := e.do("POST", "/api/auth/email/start", map[string]string{"tenant": tn.Slug, "email": email}); r.code != 200 {
		e.t.Fatalf("email start: %d %v", r.code, r.body)
	}
	pin := mtPinRe.FindStringSubmatch(e.mail.wait(e.t, mailNo).Text)[1]
	return e.do("POST", "/api/auth/email/verify", map[string]string{"tenant": tn.Slug, "email": email, "pin": pin})
}

// TestSelfDeleteAccount: code confirmation (wrong/expired/other session/correct), soft delete with sessions ended
// and the account hidden, restore with game data via the email-code flow, too many attempts.
func TestSelfDeleteAccount(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.tenant(store.TenantActive, false)
	admin := e.sdUser(tn, "Ada", store.RoleTenantAdmin, 0)
	adminSess := e.sessionFor(tn, admin, store.RoleTenantAdmin).cookies
	viewer := e.sdUser(tn, "Vera", store.RolePlayer, 10)
	target := e.sdUser(tn, "Tim", store.RolePlayer, 500)
	sess := e.sessionFor(tn, target, store.RolePlayer).cookies
	other := e.sessionFor(tn, target, store.RolePlayer).cookies // second device

	if r := e.do("GET", "/api/me/security", nil, sess...); r.code != 200 || r.body["accountDeletion"] != "" {
		t.Fatalf("security: %d %v", r.code, r.body)
	}
	// no code started yet
	if r := e.do("POST", "/api/me/delete", map[string]string{"code": "123456"}, sess...); r.code != 410 || r.body["error"] != "code_expired" {
		t.Errorf("delete without start: %d %v", r.code, r.body)
	}
	code := e.startSelfDelete(sess...)
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	if r := e.do("POST", "/api/me/delete", map[string]string{"code": wrong}, sess...); r.code != 401 || r.body["attemptsLeft"] != 4.0 {
		t.Errorf("wrong code: %d %v", r.code, r.body)
	}
	// the code is bound to the session that started it
	if r := e.do("POST", "/api/me/delete", map[string]string{"code": code}, other...); r.code != 410 {
		t.Errorf("code from another session: %d %v", r.code, r.body)
	}
	// expired (Redis TTL over)
	e.s.RDB.Del(ctx, selfDeleteKey(auth.Ref(sess[0].Value)))
	if r := e.do("POST", "/api/me/delete", map[string]string{"code": code}, sess...); r.code != 410 {
		t.Errorf("expired code: %d %v", r.code, r.body)
	}
	if u := e.getUser(tn, target); u.DeletedAt != nil {
		t.Fatal("deleted without a valid code")
	}

	code = e.startSelfDelete(sess...)
	r := e.do("POST", "/api/me/delete", map[string]string{"code": code[:3] + " " + code[3:]}, sess...)
	if r.code != 200 || r.body["purgeAt"] == nil {
		t.Fatalf("delete: %d %v", r.code, r.body)
	}
	cleared := false
	for _, c := range r.cookies {
		if c.Name == auth.CookieName && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Error("session cookie not cleared")
	}
	u := e.getUser(tn, target)
	if u.DeletedAt == nil || u.AccountEnabled || u.DeletedBy == nil || *u.DeletedBy != target {
		t.Fatalf("account after self delete: %+v", u)
	}
	for _, c := range [][]*http.Cookie{sess, other} {
		if r := e.do("GET", "/api/me", nil, c...); r.code != 401 {
			t.Errorf("session after self delete: %d", r.code)
		}
	}
	if e.inDirectory(tn, target) || e.onLeaderboard(tn, viewer, target) {
		t.Error("self-deleted account still visible")
	}
	if r := e.do("GET", "/api/admin/users", nil, adminSess...); slices.Contains(listIDs(r, "users"), target.String()) {
		t.Error("self-deleted account in the active users list")
	}
	if r := e.do("GET", "/api/admin/users?deleted=1", nil, adminSess...); !slices.Contains(listIDs(r, "users"), target.String()) {
		t.Errorf("self-deleted account missing from the deleted list: %v", r.body)
	}

	// re-registering with the same address (closed tenant, no self-registration) restores the account
	r = e.reRegister(tn, u.Email, 1)
	if r.code != 200 || r.body["setup"] == nil {
		t.Fatalf("verify after self delete: %d %v", r.code, r.body)
	}
	if u := e.getUser(tn, target); u.DeletedAt != nil || !u.AccountEnabled {
		t.Fatalf("not restored: deleted=%v enabled=%v", u.DeletedAt, u.AccountEnabled)
	}
	if n := e.count(`SELECT count(*) FROM users WHERE tenant_id=$1 AND lower(email)=lower($2)`, tn.ID, u.Email); n != 1 {
		t.Errorf("accounts with the address: %d", n)
	}
	if n := e.count(`SELECT coalesce(sum(points),0)::int FROM player_stats WHERE user_id=$1`, target); n != 500 {
		t.Errorf("points after restore: %d", n)
	}
	if !e.inDirectory(tn, target) || !e.onLeaderboard(tn, viewer, target) {
		t.Error("restored account not visible again")
	}
	sess2 := mtSession(t, e.do("POST", "/api/auth/email/password", map[string]string{"setup": r.body["setup"].(string), "mode": "play"}))
	if r := e.do("GET", "/api/me", nil, sess2); r.code != 200 {
		t.Errorf("sign-in after restore: %d", r.code)
	}

	// too many wrong attempts burn the code
	code = e.startSelfDelete(sess2)
	for i := 0; i < selfDeleteMaxTries; i++ {
		e.do("POST", "/api/me/delete", map[string]string{"code": wrong}, sess2)
	}
	if r := e.do("POST", "/api/me/delete", map[string]string{"code": code}, sess2); r.code == 200 {
		t.Error("code still valid after too many attempts")
	}
	if u := e.getUser(tn, target); u.DeletedAt != nil {
		t.Error("deleted after too many attempts")
	}
}

// TestSelfDeleteRefused: SSO tenants, Entra-linked accounts, the last tenant admin, platform super admins, visitors
// and impersonation can't delete themselves.
func TestSelfDeleteRefused(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.tenant(store.TenantActive, false)
	admin := e.sdUser(tn, "Ada", store.RoleTenantAdmin, 0)
	adminSess := e.sessionFor(tn, admin, store.RoleTenantAdmin).cookies
	refused := func(name string, want string, c ...*http.Cookie) {
		t.Helper()
		if r := e.do("POST", "/api/me/delete/start", nil, c...); r.code != 403 || (want != "" && r.body["error"] != want) {
			t.Errorf("%s: start %d %v", name, r.code, r.body)
		}
		if r := e.do("POST", "/api/me/delete", map[string]string{"code": "123456"}, c...); r.code != 403 {
			t.Errorf("%s: delete %d %v", name, r.code, r.body)
		}
	}

	// last tenant admin; with a second admin it works
	refused("last admin", "last_admin", adminSess...)
	if r := e.do("GET", "/api/me/security", nil, adminSess...); r.body["accountDeletion"] != "last_admin" {
		t.Errorf("security of the last admin: %v", r.body)
	}
	e.sdUser(tn, "Otto", store.RoleTenantAdmin, 0)
	e.startSelfDelete(adminSess...)

	// Entra-linked account in a manual tenant
	linked := e.sdUser(tn, "Eva", store.RolePlayer, 0)
	if _, err := e.s.DB.Sys.Exec(ctx, `UPDATE users SET entra_oid=$2 WHERE id=$1`, linked, "oid-"+uuid.NewString()); err != nil {
		t.Fatal(err)
	}
	refused("entra user", "sso", e.sessionFor(tn, linked, store.RolePlayer).cookies...)

	// SSO tenant
	sso := e.tenant(store.TenantActive, false)
	if _, err := e.s.DB.Sys.Exec(ctx, `UPDATE tenants SET settings = settings || '{"authMode":"entra"}' WHERE id=$1`, sso.ID); err != nil {
		t.Fatal(err)
	}
	e.s.invalidateTenant(sso.ID)
	ssoUser := e.sdUser(sso, "Sam", store.RolePlayer, 0)
	refused("sso tenant", "sso", e.sessionFor(sso, ssoUser, store.RolePlayer).cookies...)

	// platform super admin (own account) and a visiting super admin
	host := e.tenant(store.TenantActive, false)
	sa := e.user(host, "sa-"+uuid.NewString()[:6]+"@x.test", store.RoleSuperAdmin)
	refused("super admin", "super_admin", e.sessionFor(host, sa, store.RoleSuperAdmin).cookies...)
	w := httptest.NewRecorder()
	if err := e.s.Sessions.Create(ctx, w, auth.Principal{UserID: sa, TenantID: tn.ID, Role: store.RoleSuperAdmin, LoginAt: time.Now().Unix(),
		Visitor: &auth.Visitor{HomeTenantID: host.ID, Name: "SA"}}); err != nil {
		t.Fatal(err)
	}
	refused("visitor", "", w.Result().Cookies()...)

	// impersonation: the admin acting as a player
	player := e.sdUser(tn, "Pia", store.RolePlayer, 0)
	w = httptest.NewRecorder()
	if err := e.s.Sessions.Create(ctx, w, auth.Principal{UserID: player, TenantID: tn.ID, Role: store.RolePlayer, LoginAt: time.Now().Unix(),
		Impersonation: &auth.Impersonation{By: auth.Principal{UserID: admin, TenantID: tn.ID, Role: store.RoleTenantAdmin}}}); err != nil {
		t.Fatal(err)
	}
	refused("impersonation", "", w.Result().Cookies()...)
	for _, id := range []uuid.UUID{admin, linked, ssoUser, sa, player} {
		if n := e.count(`SELECT count(*) FROM users WHERE id=$1 AND deleted_at IS NOT NULL`, id); n != 0 {
			t.Errorf("%s deleted", id)
		}
	}
}

// TestSelfDeleteRestoreRules: an account deleted by an admin is not restored by re-registering; the daily purge
// still removes a self-deleted account after the retention period.
func TestSelfDeleteRestoreRules(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.tenant(store.TenantActive, false)
	admin := e.sdUser(tn, "Ada", store.RoleTenantAdmin, 0)
	adminSess := e.sessionFor(tn, admin, store.RoleTenantAdmin).cookies
	byAdmin := e.sdUser(tn, "Bea", store.RolePlayer, 0)
	if r := e.do("DELETE", "/api/admin/users/"+byAdmin.String(), nil, adminSess...); r.code != 200 {
		t.Fatalf("admin delete: %d %v", r.code, r.body)
	}
	e.do("POST", "/api/auth/email/start", map[string]string{"tenant": tn.Slug, "email": e.getUser(tn, byAdmin).Email})
	time.Sleep(200 * time.Millisecond)
	if n := e.mail.count(); n != 0 {
		t.Errorf("admin-deleted account got a login code (%d mails)", n)
	}
	if u := e.getUser(tn, byAdmin); u.DeletedAt == nil {
		t.Error("admin-deleted account restored")
	}

	// purge after the window
	self := e.sdUser(tn, "Sven", store.RolePlayer, 100)
	sess := e.sessionFor(tn, self, store.RolePlayer).cookies
	code := e.startSelfDelete(sess...)
	if r := e.do("POST", "/api/me/delete", map[string]string{"code": code}, sess...); r.code != 200 {
		t.Fatalf("self delete: %d %v", r.code, r.body)
	}
	if _, err := e.s.DB.Sys.Exec(ctx, `UPDATE users SET deleted_at = now() - interval '31 days' WHERE id=$1`, self); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.s.Engine.PurgeDeleted(ctx, tn.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	if n := e.count(`SELECT count(*) FROM users WHERE id=$1`, self); n != 0 {
		t.Errorf("self-deleted account after the purge: %d rows", n)
	}
}

// TestSelfDeleteFamily: in family tenants the linked person stays in the tree when the account is self-deleted (other
// members' family data); the account comes back when the address is registered again.
func TestSelfDeleteFamily(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.familyTenant(plans.Basic, false)
	e.user(tn, "adm-"+uuid.NewString()[:6]+"@fam.test", store.RoleTenantAdmin)
	email := "pia-" + uuid.NewString()[:6] + "@fam.test"
	player, pc := e.famPlayer(tn, email)
	_, oc := e.famPlayer(tn, "olli-"+uuid.NewString()[:6]+"@fam.test")
	var person uuid.UUID
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		p, err := store.InsertFamilyPerson(ctx, tx, tn.ID, store.FamilyPerson{UserID: &player, GivenName: "Pia", Surname: "Berg",
			Birth: family.PDateOf(mtDate(1980, 1, 2)), Source: store.FamilySourceAdmin})
		person = p.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	code := e.startSelfDelete(pc)
	if r := e.do("POST", "/api/me/delete", map[string]string{"code": code}, pc); r.code != 200 {
		t.Fatalf("self delete: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT count(*) FROM family_persons WHERE id=$1 AND deleted_at IS NULL AND user_id=$2`, person, player); n != 1 {
		t.Error("linked person deleted with the login")
	}
	if r := e.do("GET", "/api/family/persons", nil, oc); !slices.Contains(listIDs(r, "persons"), person.String()) {
		t.Error("person of the self-deleted account no longer listed")
	}
	if r := e.reRegister(tn, email, 1); r.code != 200 {
		t.Fatalf("verify: %d %v", r.code, r.body)
	}
	if u := e.getUser(tn, player); u.DeletedAt != nil || !u.AccountEnabled {
		t.Error("family account not restored")
	}
	if r := e.do("GET", "/api/family/persons", nil, oc); !slices.Contains(listIDs(r, "persons"), person.String()) {
		t.Error("person missing after the restore")
	}
}
