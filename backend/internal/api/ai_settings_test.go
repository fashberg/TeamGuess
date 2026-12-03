package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/auth"
)

func withPrincipal(r *http.Request, p auth.Principal) *http.Request {
	return r.WithContext(auth.WithPrincipal(r.Context(), p))
}

// TestAIScopePermissions: tenant admins may never use scope=global or foreign tenants.
func TestAIScopePermissions(t *testing.T) {
	s := &Server{}
	own, other := uuid.New(), uuid.New()
	tenantAdmin := auth.Principal{UserID: uuid.New(), TenantID: own, Role: "tenant_admin"}
	for _, url := range []string{"/api/admin/ai?scope=global", "/api/admin/ai?scope=tenant&tenant=" + other.String()} {
		for _, h := range []func(w http.ResponseWriter, r *http.Request){s.adminGetAI, s.adminPutAI, s.adminTestAI} {
			w := httptest.NewRecorder()
			h(w, withPrincipal(httptest.NewRequest("PUT", url, strings.NewReader(`{"apiKey":"x"}`)), tenantAdmin))
			if w.Code != 403 {
				t.Errorf("%s: tenant admin must be forbidden, got %d", url, w.Code)
			}
		}
	}
}

func TestAIPutValidation(t *testing.T) {
	s := &Server{}
	super := auth.Principal{UserID: uuid.New(), TenantID: uuid.New(), Role: "super_admin"}
	for body, code := range map[string]string{
		`{"hints":"` + strings.Repeat("ä", 1001) + `"}`: "invalid_ai_hints",
		`{"dailyLimit":-1}`: "invalid_ai_limit",
	} {
		w := httptest.NewRecorder()
		s.adminPutAI(w, withPrincipal(httptest.NewRequest("PUT", "/api/admin/ai?scope=global", strings.NewReader(body)), super))
		if w.Code != 400 || !strings.Contains(w.Body.String(), code) {
			t.Errorf("expected 400 %s, got %d %s", code, w.Code, w.Body)
		}
	}
}
