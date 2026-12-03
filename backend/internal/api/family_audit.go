package api

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/store"
)

// Per-person audit log of the family edition (store/family_audit.go). The store records every change itself;
// the API only supplies the actor (requireAuth → withAuditActor) and the source of a route group.

// withAuditActor attaches the request's actor to ctx: the logged-in user (an impersonating admin is named in the
// note), a visiting super admin with the home account's name, source "mcp" for in-process MCP calls.
func withAuditActor(ctx context.Context, p auth.Principal, mcp bool) context.Context {
	uid := p.UserID
	a := store.AuditActor{UserID: &uid, Source: store.AuditSrcApp,
		SuperAdmin: p.SuperAdmin || p.Visitor != nil || p.Role == store.RoleSuperAdmin || p.RealRole == store.RoleSuperAdmin}
	if mcp {
		a.Source = store.AuditSrcMCP
	}
	if p.Visitor != nil {
		a.Name = p.Visitor.Name
	}
	if p.Impersonation != nil {
		by := p.Impersonation.By
		a.SuperAdmin = by.SuperAdmin || by.Visitor != nil || by.Role == store.RoleSuperAdmin || by.RealRole == store.RoleSuperAdmin
		a.Note = "impersonated_by: " + p.Impersonation.Name
	}
	return store.WithAuditActor(ctx, a)
}

// auditSource: route group middleware setting the audit source (MCP calls keep "mcp").
func auditSource(source string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(store.WithAuditSource(r.Context(), source)))
		})
	}
}

// auditModeration: the family moderation queue (approvals become moderation_approved).
func auditModeration(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(store.WithAuditModeration(r.Context())))
	})
}

// adminFamilyAudit: GET /api/admin/family/persons/{id}/audit?limit=100&before=<RFC3339> – the change history of a
// person (also soft-deleted ones), newest first. Tenant admins and super admins (requireAdmin).
func (s *Server) adminFamilyAudit(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	if !t.IsFamily() { // contract: 404 (no audit log outside the family edition)
		writeErr(w, 404, "not_found")
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 404, "not_found")
		return
	}
	limit := 100
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 {
		limit = min(v, 500)
	}
	var before *time.Time
	if v := r.URL.Query().Get("before"); v != "" {
		b, err := time.Parse(time.RFC3339Nano, v)
		if err != nil {
			writeErr(w, 400, "bad_before")
			return
		}
		before = &b
	}
	var list []store.FamilyAuditRow
	found := false
	err = s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var err error
		if found, err = store.FamilyPersonExists(r.Context(), tx, id); err != nil || !found {
			return err
		}
		list, err = store.ListFamilyAudit(r.Context(), tx, id, before, limit+1)
		return err
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !found {
		writeErr(w, 404, "not_found")
		return
	}
	hasMore := len(list) > limit
	if hasMore {
		list = list[:limit]
	}
	entries := make([]map[string]any, 0, len(list))
	for _, e := range list {
		var other any
		if e.OtherPersonID != nil {
			name := ""
			if e.OtherPersonName != nil {
				name = *e.OtherPersonName
			}
			other = map[string]any{"id": *e.OtherPersonID, "name": name}
		}
		entries = append(entries, map[string]any{
			"id": e.ID, "at": e.At.UTC().Format(time.RFC3339Nano),
			"actor":  map[string]any{"userId": e.ActorUserID, "name": e.ActorName, "superAdmin": e.ActorSuperAdmin},
			"source": e.Source, "action": e.Action, "field": e.Field, "old": e.OldValue, "new": e.NewValue,
			"otherPerson": other, "relationId": e.RelationID, "note": e.Note,
		})
	}
	writeJSON(w, 200, map[string]any{"entries": entries, "hasMore": hasMore})
}
