package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/config"
	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/store"
)

// TestCompanyQuestionPermissions: tenant admins never for foreign tenants (no DB).
func TestCompanyQuestionPermissions(t *testing.T) {
	s := &Server{}
	tenantAdmin := auth.Principal{UserID: uuid.New(), TenantID: uuid.New(), Role: "tenant_admin"}
	url := "/api/admin/company-questions?tenant=" + uuid.NewString()
	for _, h := range []http.HandlerFunc{s.adminCompanyQuestions, s.adminCreateCompanyQuestion, s.adminUpdateCompanyQuestion,
		s.adminPatchCompanyQuestion, s.adminDeleteCompanyQuestion} {
		w := httptest.NewRecorder()
		h(w, withPrincipal(httptest.NewRequest("POST", url, strings.NewReader(`{}`)), tenantAdmin))
		if w.Code != 403 {
			t.Errorf("tenant admin of another tenant must be forbidden, got %d", w.Code)
		}
	}
}

// TestCompanyQuestionsRequireAdmin: players can't reach the admin routes (local DB, otherwise skip).
func TestCompanyQuestionsRequireAdmin(t *testing.T) {
	if os.Getenv("SKIP_DB_TESTS") != "" {
		t.Skip("SKIP_DB_TESTS gesetzt")
	}
	cfg := config.Load()
	ctx := context.Background()
	d, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabaseApp)
	if err != nil {
		t.Skipf("keine Datenbank: %v", err)
	}
	t.Cleanup(d.Close)
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	slug := "cqp-" + uuid.NewString()[:8]
	tn, err := store.CreateTenant(ctx, d.Sys, store.TenantInput{Name: slug, Slug: slug}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Sys.Exec(ctx, `DELETE FROM tenants WHERE id=$1`, tn.ID) })
	var player uuid.UUID
	if err := d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		var e error
		player, e = store.CreateUser(ctx, tx, tn.ID, nil, "p@example.com", "Pia", "player")
		return e
	}); err != nil {
		t.Fatal(err)
	}
	s := &Server{DB: d}
	reached := false
	h := s.requireStaff(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true }))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, withPrincipal(httptest.NewRequest("GET", "/api/admin/company-questions", nil),
		auth.Principal{UserID: player, TenantID: tn.ID, Role: "player"}))
	if w.Code != 403 || reached {
		t.Fatalf("player must be forbidden, got %d", w.Code)
	}
}
