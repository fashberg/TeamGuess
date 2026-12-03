package api

import (
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/directory"
	"github.com/teamguess/backend/internal/graph"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// tenantFromPath loads the tenant from {id}; org admins only their own.
func (s *Server) tenantFromPath(w http.ResponseWriter, r *http.Request) (store.Tenant, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	p := principal(r)
	if err != nil || (!p.IsSuperAdmin() && id != p.TenantID) {
		writeErr(w, http.StatusForbidden, "forbidden")
		return store.Tenant{}, false
	}
	t, err := store.GetTenant(r.Context(), s.DB.Sys, id)
	if err != nil {
		s.fail(w, r, err)
		return t, false
	}
	if t.IsFamily() { // family tenants: manual sign-in only, no SSO/Graph/import rules
		writeErr(w, http.StatusForbidden, "edition")
		return t, false
	}
	// Entra SSO/Graph is not part of free/basic: changes, tests and previews are refused (reading stays allowed)
	if r.Method != http.MethodGet && !plans.SSOAllowed(t) {
		s.fail(w, r, plans.ErrSSO)
		return t, false
	}
	return t, true
}

func (s *Server) saveTenantSettings(r *http.Request, t store.Tenant) error {
	_, err := store.UpdateTenant(r.Context(), s.DB.Sys, t.ID, store.TenantInput{Name: t.Name, Slug: t.Slug,
		EntraTenantID: t.EntraTenantID, EmailDomains: t.EmailDomains, GraphClientID: t.GraphClientID,
		Settings: t.Settings, Status: t.Status, AIMonthlyOverride: t.AIMonthlyOverride}, nil)
	s.invalidateTenant(t.ID)
	return err
}

// ssoInfo returns everything that has to be entered in the Entra admin center.
func (s *Server) ssoInfo(w http.ResponseWriter, r *http.Request) {
	id, ok := adminTenantID(r)
	if !ok {
		writeErr(w, http.StatusForbidden, "forbidden")
		return
	}
	t, err := store.GetTenant(r.Context(), s.DB.Sys, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// Redirect URI/front-channel logout of the tenant's host (subdomain mode) or PUBLIC_URL
	appURL := s.tenantURL(t.Slug)
	redirect := appURL + "/api/auth/entra/callback"
	consentState := "consent"
	if s.host(r).Mode == hostAdmin {
		consentState = "consent:admin" // the callback sends the admin back to the admin host
	}
	clientID := s.Cfg.EntraClientID
	if t.GraphClientID != nil {
		clientID = *t.GraphClientID
	}
	consent := ""
	if t.EntraTenantID != nil && clientID != "" {
		// Same redirect URI as for login (must be registered in Entra); state marks the consent return.
		consent = "https://login.microsoftonline.com/" + *t.EntraTenantID + "/adminconsent?client_id=" + url.QueryEscape(clientID) +
			"&redirect_uri=" + url.QueryEscape(redirect) + "&state=" + url.QueryEscape(consentState)
	}
	writeJSON(w, 200, map[string]any{
		"redirectUri":         redirect,
		"frontChannelLogout":  appURL + "/login",
		"globalClientId":      s.Cfg.EntraClientID,
		"globalAppConfigured": s.Cfg.EntraClientID != "" && s.Cfg.EntraSecret != "",
		"clientId":            clientID,
		"delegated":           []string{"openid", "profile", "email", "User.Read"},
		"application":         graph.RequiredPermissions,
		"optionalClaims":      []string{"email", "upn"},
		"adminConsentUrl":     consent,
		"loginUrl":            s.tenantLoginURL(t.Slug),
		"url":                 appURL,
		"ssoReady":            s.ssoReady(t),
		"tenant": map[string]any{"entraTenantId": t.EntraTenantID, "emailDomains": t.EmailDomains,
			"graphClientId": t.GraphClientID, "hasGraphSecret": t.GraphSecretEnc != nil, "lastSyncAt": t.LastSyncAt,
			"lastSyncStatus": t.LastSyncStatus, "allowSelfSignup": t.Settings.AllowSelfSignup},
	})
}

func (s *Server) ssoResolve(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Domain string `json:"domain"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	tid, err := graph.ResolveTenantID(r.Context(), in.Domain)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "tenantId": tid})
}

func (s *Server) ssoSave(w http.ResponseWriter, r *http.Request) {
	t, ok := s.tenantFromPath(w, r)
	if !ok {
		return
	}
	var in struct {
		EntraTenantID     string  `json:"entraTenantId"`
		GraphClientID     string  `json:"graphClientId"`
		GraphClientSecret *string `json:"graphClientSecret"`
		AllowSelfSignup   bool    `json:"allowSelfSignup"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	// Connection data (Entra tenant, app ID, secret) and self-signup are set only by the super admin:
	// otherwise an org admin could enter their own Entra tenant and sign in to foreign accounts
	// via email merging. Org admins may view and test the configuration and maintain import rules.
	if !principal(r).IsSuperAdmin() {
		secretChange := in.GraphClientSecret != nil && *in.GraphClientSecret != ""
		if strings.TrimSpace(in.EntraTenantID) != deref(t.EntraTenantID) || strings.TrimSpace(in.GraphClientID) != deref(t.GraphClientID) ||
			secretChange || in.AllowSelfSignup != t.Settings.AllowSelfSignup {
			writeErr(w, http.StatusForbidden, "super_admin_only")
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	if in.EntraTenantID != "" {
		if _, err := uuid.Parse(in.EntraTenantID); err != nil {
			writeErr(w, 400, "invalid_tenant_id")
			return
		}
	}
	globalApp := s.Cfg.EntraClientID != "" && s.Cfg.EntraSecret != ""
	hasSecret := t.GraphSecretEnc != nil || (in.GraphClientSecret != nil && *in.GraphClientSecret != "")
	if in.EntraTenantID != "" && !globalApp && (strings.TrimSpace(in.GraphClientID) == "" || !hasSecret) {
		writeErr(w, 400, "app_credentials_required")
		return
	}
	var enc *string
	if in.GraphClientSecret != nil && *in.GraphClientSecret != "" {
		e, err := s.Box.Encrypt(*in.GraphClientSecret)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		enc = &e
	}
	t.Settings.AllowSelfSignup = in.AllowSelfSignup
	tid, cid := strings.TrimSpace(in.EntraTenantID), strings.TrimSpace(in.GraphClientID)
	_, err := store.UpdateTenant(r.Context(), s.DB.Sys, t.ID, store.TenantInput{Name: t.Name, Slug: t.Slug,
		EntraTenantID: &tid, EmailDomains: t.EmailDomains, GraphClientID: &cid, Settings: t.Settings, Status: t.Status,
		AIMonthlyOverride: t.AIMonthlyOverride}, enc)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate") {
			writeErr(w, 409, "entra_tenant_in_use")
			return
		}
		s.fail(w, r, err)
		return
	}
	s.invalidateTenant(t.ID)
	slog.InfoContext(r.Context(), "audit: sso settings saved", "tenant", t.ID, "by", principal(r).UserID, "entraTenantId", tid,
		"graphClientId", cid, "secretChanged", enc != nil, "allowSelfSignup", in.AllowSelfSignup, "critical", true)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// ssoTest checks the connection. Login domains are maintained exclusively by the platform admin on the tenant;
// here we only warn if one of them is not verified in Entra.
func (s *Server) ssoTest(w http.ResponseWriter, r *http.Request) {
	t, ok := s.tenantFromPath(w, r)
	if !ok {
		return
	}
	writeJSON(w, 200, s.Syncer.TestConnection(r.Context(), t))
}

func (s *Server) importRulesGet(w http.ResponseWriter, r *http.Request) {
	t, ok := s.tenantFromPath(w, r)
	if !ok {
		return
	}
	rules := directory.Default()
	if t.Settings.ImportRules != nil {
		rules = *t.Settings.ImportRules
	}
	writeJSON(w, 200, map[string]any{"rules": rules, "source": map[bool]string{true: "entra", false: "demo"}[t.EntraTenantID != nil]})
}

func validRules(rs directory.Rules) bool {
	if rs.Mode != "all" && rs.Mode != "rules" {
		return false
	}
	for _, list := range [][]directory.Rule{rs.Include, rs.Exclude} {
		for _, rule := range list {
			for _, c := range rule.Conditions {
				switch c.Field {
				case directory.FieldGroup, directory.FieldLocation, directory.FieldDepartment, directory.FieldJobTitle, directory.FieldEmail, directory.FieldName:
				default:
					return false
				}
				switch c.Op {
				case directory.OpEquals, directory.OpStartsWith, directory.OpEndsWith, directory.OpContains:
				default:
					return false
				}
			}
		}
	}
	return true
}

func (s *Server) importRulesPut(w http.ResponseWriter, r *http.Request) {
	t, ok := s.tenantFromPath(w, r)
	if !ok {
		return
	}
	var rules directory.Rules
	if err := decode(r, &rules); err != nil || !validRules(rules) {
		writeErr(w, 400, "invalid_rules")
		return
	}
	t.Settings.ImportRules = &rules
	if err := s.saveTenantSettings(r, t); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"rules": rules})
}

func (s *Server) importPreview(w http.ResponseWriter, r *http.Request) {
	t, ok := s.tenantFromPath(w, r)
	if !ok {
		return
	}
	var rules directory.Rules
	if err := decode(r, &rules); err != nil || !validRules(rules) {
		writeErr(w, 400, "invalid_rules")
		return
	}
	p, err := s.Syncer.Preview(r.Context(), t.ID, rules, 1000)
	if err != nil {
		writeJSON(w, 200, map[string]any{"error": err.Error(), "rows": []any{}})
		return
	}
	writeJSON(w, 200, p)
}

func (s *Server) importGroups(w http.ResponseWriter, r *http.Request) {
	t, ok := s.tenantFromPath(w, r)
	if !ok {
		return
	}
	groups, err := s.Syncer.SearchGroups(r.Context(), t, r.URL.Query().Get("q"))
	if err != nil {
		writeJSON(w, 200, map[string]any{"groups": []string{}, "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"groups": groups})
}

func (s *Server) importOverride(w http.ResponseWriter, r *http.Request) {
	t, ok := s.tenantFromPath(w, r)
	if !ok {
		return
	}
	var in struct {
		OID         string `json:"oid"`
		AdminOptOut bool   `json:"adminOptOut"`
		// Readmit: lift the tombstone of an account an admin purged for good (next sync imports it again)
		Readmit bool `json:"readmit"`
	}
	if err := decode(r, &in); err != nil || in.OID == "" {
		writeErr(w, 400, "bad_request")
		return
	}
	if in.Readmit {
		if err := store.ReadmitDirectoryOID(r.Context(), s.DB.Sys, t.ID, in.OID); err != nil {
			s.fail(w, r, err)
			return
		}
		slog.InfoContext(r.Context(), "audit: purged directory account readmitted", "tenant", t.Slug, "by", principal(r).UserID, "oid", in.OID, "critical", true)
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	if err := store.SetDirectoryOverride(r.Context(), s.DB.Sys, t.ID, in.OID, in.AdminOptOut); err != nil {
		s.fail(w, r, err)
		return
	}
	// Demo directory: OID may be the user ID
	if id, err := uuid.Parse(in.OID); err == nil {
		_, _ = s.DB.Sys.Exec(r.Context(), `UPDATE users SET admin_opt_out=$3 WHERE tenant_id=$1 AND id=$2`, t.ID, id, in.AdminOptOut)
	}
	slog.InfoContext(r.Context(), "audit: directory opt-out changed", "tenant", t.ID, "by", principal(r).UserID, "oid", in.OID,
		"optOut", in.AdminOptOut, "critical", in.AdminOptOut) // opt-out deletes the person's game data
	if in.AdminOptOut { // disable own questions and delete all of the person's game data
		rows, err := s.DB.Sys.Query(r.Context(), `SELECT id FROM users WHERE tenant_id=$1 AND (entra_oid=$2 OR id::text=$2)`, t.ID, in.OID)
		if err == nil {
			if ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID]); err == nil && len(ids) > 0 {
				if _, err := s.Engine.PurgeGameData(r.Context(), t.ID, ids...); err != nil {
					s.fail(w, r, err)
					return
				}
			}
		}
	}
	if !in.AdminOptOut { // opt-in: questions disabled due to opt-out become active again
		rows, err := s.DB.Sys.Query(r.Context(), `SELECT id FROM users WHERE tenant_id=$1 AND (entra_oid=$2 OR id::text=$2)`, t.ID, in.OID)
		if err == nil {
			if ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID]); err == nil && len(ids) > 0 {
				if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
					for _, id := range ids {
						if _, err := store.RestoreOptOutQuestions(r.Context(), tx, id); err != nil {
							return err
						}
					}
					return nil
				}); err != nil {
					s.fail(w, r, err)
					return
				}
			}
		}
	}
	s.Engine.InvalidateDirectory(t.ID)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
