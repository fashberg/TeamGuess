package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

// Tenant-wide admin invite link: unlocks (status "invite") and allows manual self-registration like a personal
// invitation, but creates no referral and no points; regenerating revokes the old code; admins only.
func TestTenantInviteLink(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantInvite, true, "corp.test")
	ctx := context.Background()
	admin := e.user(tn, "admin."+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	sess := ovSession(t, e, tn, admin, store.RoleTenantAdmin)
	path := "/api/admin/tenants/" + tn.ID.String() + "/invite-link"

	// Moderators and players: 403
	for _, role := range []string{store.RoleModerator, store.RolePlayer} {
		id := e.user(tn, role+"."+uuid.NewString()[:6]+"@corp.test", role)
		for _, m := range []string{"GET", "POST", "DELETE"} {
			if r := e.do(m, path, nil, ovSession(t, e, tn, id, role)); r.code != 403 {
				t.Errorf("%s %s: %d", role, m, r.code)
			}
		}
	}
	// Tenant admin of another tenant: 403
	other := e.tenant(store.TenantActive, false)
	if r := e.do("POST", "/api/admin/tenants/"+other.ID.String()+"/invite-link", nil, sess); r.code != 403 {
		t.Errorf("foreign tenant: %d", r.code)
	}

	if r := e.do("GET", path, nil, sess); r.code != 200 || r.body["code"] != nil {
		t.Fatalf("no link yet: %d %v", r.code, r.body)
	}
	r := e.do("POST", path, nil, sess)
	old, _ := r.body["code"].(string)
	if r.code != 200 || len(old) != 11 || !strings.HasSuffix(r.body["link"].(string), "/login/"+tn.Slug+"?ref="+old) {
		t.Fatalf("create: %d %v", r.code, r.body)
	}
	r = e.do("POST", path, nil, sess) // regenerate → the old code is invalid
	code := r.body["code"].(string)
	if code == old {
		t.Fatal("regenerate returned the same code")
	}
	if r := e.do("GET", path, nil, sess); r.body["code"] != code {
		t.Errorf("get after regenerate: %v", r.body)
	}

	// Manual self-registration in closed mode: old code → no mail; new code → registered + unlocked
	email := "new." + uuid.NewString()[:6] + "@corp.test"
	e.do("POST", "/api/auth/email/start", map[string]string{"tenant": tn.Slug, "email": email}, &http.Cookie{Name: refCookie, Value: old})
	time.Sleep(150 * time.Millisecond)
	if e.mail.count() != 0 {
		t.Fatal("revoked code must not allow registration")
	}
	e.do("POST", "/api/auth/email/start", map[string]string{"tenant": tn.Slug, "email": email}, &http.Cookie{Name: refCookie, Value: code})
	msg := e.mail.wait(t, 1)
	r = e.do("POST", "/api/auth/email/verify", map[string]string{"token": mtTokenRe.FindStringSubmatch(msg.Text)[1]})
	if r.code != 200 {
		t.Fatalf("verify: %d %v", r.code, r.body)
	}
	mtSession(t, e.do("POST", "/api/auth/email/password", map[string]string{"setup": r.body["setup"].(string), "password": "passwort-neu-123"}))
	var u store.User
	_ = e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		var err error
		u, err = store.GetUserByEmail(ctx, tx, tn.ID, email)
		return err
	})
	if u.Role != store.RolePlayer {
		t.Errorf("not unlocked via admin link: %s", u.Role)
	}

	// Existing employee in status "invite": OnLogin unlocks with the code, no referral row, no points anywhere
	emp := e.user(tn, "emp."+uuid.NewString()[:6]+"@corp.test", store.RoleEmployee)
	if res := e.s.Engine.OnLogin(ctx, tn, emp, old); res.Promoted {
		t.Error("revoked code unlocked")
	}
	if res := e.s.Engine.OnLogin(ctx, tn, emp, code); !res.Promoted || res.Credited {
		t.Errorf("OnLogin with admin code: %+v", res)
	}
	var referrals, points int
	_ = e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		_ = tx.QueryRow(ctx, `SELECT count(*) FROM referrals`).Scan(&referrals)
		return tx.QueryRow(ctx, `SELECT count(*) FROM points_ledger WHERE reason='referral'`).Scan(&points)
	})
	if referrals != 0 || points != 0 {
		t.Errorf("admin link credited referrals: %d rows, %d ledger entries", referrals, points)
	}

	// Revoke
	if r := e.do("DELETE", path, nil, sess); r.code != 200 || r.body["code"] != nil {
		t.Errorf("delete: %d %v", r.code, r.body)
	}
	emp2 := e.user(tn, "emp2."+uuid.NewString()[:6]+"@corp.test", store.RoleEmployee)
	if res := e.s.Engine.OnLogin(ctx, tn, emp2, code); res.Promoted {
		t.Error("revoked code still unlocks")
	}
}
