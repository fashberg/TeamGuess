package api

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// Self-service account deletion (Settings → Security → "Delete account"):
//
//	POST /api/me/delete/start  → {code, expiresIn} – a random 6-digit confirmation code shown in the dialog; stored
//	                             as an HMAC in Redis for 10 minutes, bound to the current session
//	POST /api/me/delete {code} → soft delete of the own account, all sessions end, the cookie is cleared
//
// Only for manual sign-in accounts: refused for SSO tenants and Entra-linked accounts ("sso"), visitors and
// impersonation, platform super admins ("super_admin"), the last tenant admin ("last_admin"), demo tenants and guests.
// The deletion is the same soft delete as the admin delete (admin_delete.go, store/softdelete.go) with deleted_by =
// the account itself: hidden immediately, purged for good by the daily privacy job after store.DeletedRetention.
// Family tenants: unlike the admin delete, the linked family person stays in the tree – it is the other members'
// family data; while the account is deleted it counts as a person without login, the final purge unlinks it (FK).
//
// Re-registering with the same address via the email-code flow (sign-in, self-registration, invitation link) while
// the row still exists restores a self-deleted account with all its game data (restoreSelfDeleted). Accounts deleted
// by an admin are never restored that way.

const (
	selfDeleteCodeTTL  = 10 * time.Minute
	selfDeleteMaxTries = 5
)

type selfDeletePending struct {
	CodeMAC string `json:"codeMac"`
}

func selfDeleteKey(ref string) string { return "selfdel:" + ref }

// selfDeleteBlocker: why the principal may not delete their own account ("" = allowed). Reasons: not_available
// (visitor/impersonation/no session), sso, demo, guest, super_admin, last_admin.
func (s *Server) selfDeleteBlocker(ctx context.Context, t store.Tenant, p auth.Principal) (string, error) {
	if p.Visitor != nil || p.Impersonation != nil {
		return "not_available", nil
	}
	if ssoTenant(t) { // sso_managed.go
		return "sso", nil
	}
	if t.Settings.Demo {
		return "demo", nil
	}
	if p.SuperAdmin || realRoleOf(p) == store.RoleSuperAdmin {
		return "super_admin", nil
	}
	reason := ""
	err := s.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		u, err := store.GetUser(ctx, tx, p.UserID)
		if err != nil {
			return err
		}
		switch {
		case u.Guest:
			reason = "guest"
		case u.EntraOID != nil:
			reason = "sso"
		case u.Role == store.RoleSuperAdmin || s.isSuperAdminEmail(u.Email):
			reason = "super_admin"
		case u.Role == store.RoleTenantAdmin:
			var others int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM users WHERE tenant_id=$1 AND id<>$2
				AND role IN ('tenant_admin', 'super_admin') AND account_enabled AND deleted_at IS NULL`, t.ID, u.ID).Scan(&others); err != nil {
				return err
			}
			if others == 0 {
				reason = "last_admin"
			}
		}
		return nil
	})
	return reason, err
}

// selfDeleteAllowed writes the refusal (403 with the reason as error code) and reports whether to continue.
func (s *Server) selfDeleteAllowed(w http.ResponseWriter, r *http.Request) (store.Tenant, auth.Principal, string, bool) {
	p, t := principal(r), tenantFrom(r.Context())
	ref := s.Sessions.CurrentRef(r)
	reason, err := s.selfDeleteBlocker(r.Context(), t, p)
	if err != nil {
		s.fail(w, r, err)
		return t, p, ref, false
	}
	if reason == "" && ref == "" {
		reason = "not_available"
	}
	if reason != "" {
		writeErr(w, http.StatusForbidden, reason)
		return t, p, ref, false
	}
	return t, p, ref, true
}

// myDeleteStart: POST /api/me/delete/start → {code, expiresIn}.
func (s *Server) myDeleteStart(w http.ResponseWriter, r *http.Request) {
	t, _, ref, ok := s.selfDeleteAllowed(w, r)
	if !ok {
		return
	}
	code := NewPIN()
	b, _ := json.Marshal(selfDeletePending{CodeMAC: s.pinMAC(t.ID, "selfdelete:"+ref, code)})
	key := selfDeleteKey(ref)
	if err := s.RDB.Set(r.Context(), key, b, selfDeleteCodeTTL).Err(); err != nil {
		s.fail(w, r, err)
		return
	}
	s.RDB.Del(r.Context(), key+":tries")
	writeJSON(w, 200, map[string]any{"code": code, "expiresIn": int(selfDeleteCodeTTL.Seconds()),
		"retentionDays": int(store.DeletedRetention.Hours() / 24)})
}

// myDelete: POST /api/me/delete {code} → {ok, purgeAt}. Errors: 410 code_expired, 401 invalid_code (attemptsLeft),
// 429 too_many_attempts, 403 <blocker reason>.
func (s *Server) myDelete(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code string `json:"code"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	t, p, ref, ok := s.selfDeleteAllowed(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	key := selfDeleteKey(ref)
	raw, err := s.RDB.Get(ctx, key).Bytes()
	var pend selfDeletePending
	if err != nil || json.Unmarshal(raw, &pend) != nil {
		writeErr(w, http.StatusGone, "code_expired")
		return
	}
	n, _ := s.RDB.Incr(ctx, key+":tries").Result()
	if n == 1 {
		s.RDB.Expire(ctx, key+":tries", selfDeleteCodeTTL)
	}
	if n > selfDeleteMaxTries {
		s.RDB.Del(ctx, key, key+":tries")
		writeErr(w, http.StatusTooManyRequests, "too_many_attempts")
		return
	}
	code := normalizePIN(in.Code)
	if code == "" || !hmac.Equal([]byte(s.pinMAC(t.ID, "selfdelete:"+ref, code)), []byte(pend.CodeMAC)) {
		left := selfDeleteMaxTries - n
		if left <= 0 {
			s.RDB.Del(ctx, key, key+":tries")
		}
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid_code", "attemptsLeft": left})
		return
	}
	s.RDB.Del(ctx, key, key+":tries")

	err = s.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		return store.SoftDeleteUser(ctx, tx, p.UserID, &p.UserID) // family: the linked person stays (see above)
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.afterUserDeleted(ctx, t.ID, p.UserID) // ends every session, leaderboards, directory cache, question of the day
	s.Sessions.Destroy(ctx, w, r)
	slog.InfoContext(ctx, "audit: account self-deleted", "tenant", t.ID, "by", p.UserID, "user", p.UserID, "critical", true)
	writeJSON(w, 200, map[string]any{"ok": true, "purgeAt": store.PurgeAt(time.Now()),
		"retentionDays": int(store.DeletedRetention.Hours() / 24)})
}

// selfDeleted: the account was soft-deleted by its owner (restorable by re-registering).
func selfDeleted(u store.User) bool {
	return u.DeletedAt != nil && u.DeletedBy != nil && *u.DeletedBy == u.ID
}

// restoreSelfDeleted restores a self-deleted account (and, in family tenants, a soft-deleted linked person) inside the
// caller's tenant transaction after the address was proven by an email code. Plan limits apply like for a new
// person. The caller runs afterSelfRestore after the commit.
func restoreSelfDeleted(ctx context.Context, tx pgx.Tx, t store.Tenant, u store.User) error {
	if err := plans.CheckRestore(ctx, tx, t, u); err != nil {
		return err
	}
	if err := store.RestoreUser(ctx, tx, u.ID); err != nil {
		return err
	}
	if t.IsFamily() {
		return restoreLinkedPerson(ctx, tx, u.ID)
	}
	return nil
}

// afterSelfRestore: leaderboards, directory cache and question of the day after a restore on re-registration.
func (s *Server) afterSelfRestore(ctx context.Context, t store.Tenant, id uuid.UUID) {
	if s.Board != nil {
		s.Board.SetHidden(ctx, t.ID, false, id)
	}
	s.afterPeopleChange(ctx, t.ID)
	slog.InfoContext(ctx, "audit: account restored on re-registration", "tenant", t.ID, "by", id, "user", id, "critical", true)
}
