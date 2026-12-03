package api

import (
	"context"
	"net/http"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/store"
)

// SSO-managed accounts: in a company tenant that signs in through Entra SSO (authMode != manual), employees,
// players and moderators sign in through the identity provider only. They must not set up a second, local login
// (password, passkey, TOTP): whoever is removed from the IdP has no way in any more. Exception: tenant admins and
// super admins (also elevated ones, elevation.go) keep their local password + TOTP / passkeys (break-glass access,
// platform console). Family tenants are always manual.
//
//   - credential endpoints (/api/me/password*, /api/me/totp/*, /api/me/passkeys writes) answer 403 sso_managed;
//   - GET /api/me/security reports ssoManaged: true (the UI hides the password/passkey/MFA controls);
//   - passkeyAllowed is false, and finishLocalLogin refuses every local sign-in (password, passkey, invitation,
//     email code) of such an account with 403 sso_required – so leftover credentials (a demoted admin, a tenant that
//     switched from manual to Entra) can't be used to bypass the IdP. The password login already ignores these
//     accounts (store.FindLocalAccounts only returns admins outside manual tenants).

const errSSOManaged = "sso_managed"

// ssoTenant: a company tenant whose members sign in via Entra SSO.
func ssoTenant(t store.Tenant) bool { return !t.IsFamily() && !t.Settings.IsManual() }

// ssoOnly: an account with this effective role (elevation applied) signs in through the IdP only.
func ssoOnly(t store.Tenant, effRole string) bool { return ssoTenant(t) && !store.IsAdminRole(effRole) }

// ssoManaged: the principal's own credentials are managed by the IdP (see above). Visiting super
// admins are not (no account in this tenant; the endpoints refuse them as before).
func (s *Server) ssoManaged(ctx context.Context, t store.Tenant, p auth.Principal) bool {
	if p.Visitor != nil || p.SuperAdmin || !ssoOnly(t, realRoleOf(p)) {
		return false
	}
	return !s.superElevated(ctx, p.UserID) // SUPER_ADMIN_EMAILS with a proven address count as super admins
}

// refuseSSOManaged writes 403 sso_managed for SSO-managed principals and reports whether it did.
func (s *Server) refuseSSOManaged(w http.ResponseWriter, r *http.Request) bool {
	if s.ssoManaged(r.Context(), tenantFrom(r.Context()), principal(r)) {
		writeErr(w, http.StatusForbidden, errSSOManaged)
		return true
	}
	return false
}
