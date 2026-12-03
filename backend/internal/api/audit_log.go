package api

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/logs"
	"github.com/teamguess/backend/internal/store"
)

// Sign-in events for the log viewer (category auth, see logs.Classify). Never log passwords, PINs, tokens or
// full email addresses of unknown people – only the domain (emailDomain).

// logLogin: successful sign-in. Super admin logins are critical (kept AUDIT_RETENTION_DAYS).
func logLogin(r *http.Request, method string, tenantID uuid.UUID, userID uuid.UUID, role string) {
	ri := logs.FromContext(r.Context())
	ri.SetTenant(tenantID, "")
	ri.SetUser(userID)
	slog.InfoContext(r.Context(), "login", "method", method, "tenant", tenantID, "user", userID, "role", role,
		"critical", role == store.RoleSuperAdmin)
}

// logLoginFailed: failed sign-in attempt (level warn). attrs: additional key/value pairs (e.g. "user", id).
func logLoginFailed(r *http.Request, method, reason string, attrs ...any) {
	slog.WarnContext(r.Context(), "login failed", append([]any{"method", method, "reason", reason}, attrs...)...)
}

// emailDomain: only the domain of an address ("" if none) – enough to spot attacks without storing addresses.
func emailDomain(addr string) string {
	if i := strings.LastIndex(addr, "@"); i >= 0 {
		return strings.ToLower(strings.TrimSpace(addr[i+1:]))
	}
	return ""
}
