package api

// Super admin elevation: a session can be elevated to super_admin without touching users.role
// (auth.Principal.SuperAdmin; requireAuth applies it per request). Two ways lead there:
//
//   - the tenant "enter" handoff (enter.go) started by a super admin on the admin host;
//   - a login of an account whose email is in SUPER_ADMIN_EMAILS – but only when a login actually proved control of
//     that address: email code, mailed/super-admin invitation, Entra with a verified login (verifiedLogin) record it
//     in users.email_verified; password and passkey logins elevate only while that record matches the current email.
//     An address a tenant admin typed in (or changed an account to) never elevates by itself.
//
// Elevated logins with a password keep the admin rule of a mandatory second factor (TOTP).

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/store"
)

// isSuperAdminEmail: the address is listed in SUPER_ADMIN_EMAILS.
func (s *Server) isSuperAdminEmail(email string) bool {
	e := strings.ToLower(strings.TrimSpace(email))
	return e != "" && slices.Contains(s.Cfg.SuperAdmins, e)
}

// superElevated: the account's current email is proven (users.email_verified) and belongs to a super admin – listed in
// SUPER_ADMIN_EMAILS or the email of a super admin account (one person, accounts in several tenants). The proof
// matters: a tenant admin can create an account with any address, but never prove it.
func (s *Server) superElevated(ctx context.Context, userID uuid.UUID) bool {
	v, err := store.VerifiedEmail(ctx, s.DB.Sys, userID)
	if err != nil || v == "" {
		return false
	}
	if s.isSuperAdminEmail(v) {
		return true
	}
	ok, err := store.SuperAdminEmailExists(ctx, s.DB.Sys, v)
	return err == nil && ok
}

// elevatedRole: the role a login of this account gets (super_admin when elevated) and whether the session is
// elevated (only when the stored role isn't super_admin anyway).
func (s *Server) elevatedRole(ctx context.Context, userID uuid.UUID, role string) (string, bool) {
	if role == store.RoleSuperAdmin || !s.superElevated(ctx, userID) {
		return role, false
	}
	return store.RoleSuperAdmin, true
}

// effectivePrincipal applies a session elevation (requireAuth).
func effectivePrincipal(p auth.Principal) auth.Principal {
	if p.SuperAdmin || p.Visitor != nil {
		p.Role = store.RoleSuperAdmin
	}
	return p
}

// realRoleOf: the principal's role regardless of admin mode.
func realRoleOf(p auth.Principal) string {
	if p.RealRole != "" {
		return p.RealRole
	}
	return p.Role
}
