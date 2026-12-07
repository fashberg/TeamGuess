package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/ai"
	"github.com/teamguess/backend/internal/directory"
	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/jobs"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// maxAIMonthlyOverride: upper bound of the super admin's monthly AI override.
const maxAIMonthlyOverride = 1_000_000

// slugRe: 2–40 characters, usable as a DNS label (subdomain mode), no hyphen at the edges.
var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,38}[a-z0-9]$`)

// slugify: "ACME GmbH" → "acme-gmbh", "https://www.example.de" → "example".
func slugify(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	s = strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "http://")
	s = strings.TrimPrefix(s, "www.")
	if i := strings.IndexAny(s, "./"); i > 0 && !strings.Contains(s[:i], " ") {
		s = s[:i] // domain → first part
	}
	s = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss").Replace(s)
	var b strings.Builder
	dash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 40 {
		out = strings.Trim(out[:40], "-")
	}
	if len(out) < 2 {
		out = "org-" + out
	}
	return out
}

// reservedSlugs: URL paths under /login/…, technical names and reserved subdomains (subdomain mode) –
// no tenant may be named like that.
var reservedSlugs = func() map[string]bool {
	m := map[string]bool{"local": true, "admin": true, "api": true, "login": true, "logout": true,
		"invite": true, "ws": true, "auth": true, "static": true, "skins": true, "verify": true}
	for _, s := range reservedSubdomains {
		m[s] = true
	}
	return m
}()

// tenantView: tenant with its app and login URL (https://<slug>.<base>[/login] or PUBLIC_URL[/login/<slug>]).
type tenantView struct {
	store.Tenant
	URL      string     `json:"url"`
	LoginURL string     `json:"loginUrl"`
	Brand    *brandView `json:"brand,omitempty"` // company skin package (brand.go)
}

func (s *Server) tenantView(t store.Tenant) tenantView {
	return tenantView{Tenant: t, URL: s.tenantURL(t.Slug), LoginURL: s.tenantLoginURL(t.Slug), Brand: brandOf(t)}
}

// uniqueSlug appends -2, -3 … on collision or reserved name.
func (s *Server) uniqueSlug(r *http.Request, base string, self uuid.UUID) string {
	slug := base
	for i := 2; i < 100; i++ {
		if !reservedSlugs[slug] {
			t, err := store.GetTenantBySlug(r.Context(), s.DB.Sys, slug)
			if err != nil || t.ID == self {
				return slug
			}
		}
		slug = fmt.Sprintf("%s-%d", base, i)
	}
	return slug
}

func (s *Server) adminTenant(w http.ResponseWriter, r *http.Request) (store.Tenant, bool) {
	id, ok := adminTenantID(r)
	if !ok {
		writeErr(w, http.StatusForbidden, "forbidden")
		return store.Tenant{}, false
	}
	t, err := store.GetTenant(r.Context(), s.DB.Sys, id)
	if err != nil {
		s.fail(w, r, err)
		return store.Tenant{}, false
	}
	return t, true
}

func requireSuper(w http.ResponseWriter, r *http.Request) bool {
	if !principal(r).IsSuperAdmin() {
		writeErr(w, http.StatusForbidden, "forbidden")
		return false
	}
	return true
}

// ---- Overview & tenants ----

func (s *Server) adminOverview(w http.ResponseWriter, r *http.Request) {
	counts, err := store.ListTenantCounts(r.Context(), s.DB.Sys)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p := principal(r)
	out := []store.TenantCounts{}
	for _, c := range counts {
		if p.IsSuperAdmin() || c.TenantID == p.TenantID {
			out = append(out, c)
		}
	}
	writeJSON(w, 200, map[string]any{"tenants": out, "superAdmin": p.IsSuperAdmin()})
}

func (s *Server) adminTenants(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	list, err := store.ListTenants(r.Context(), s.DB.Sys)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	counts, _ := store.ListTenantCounts(r.Context(), s.DB.Sys)
	byID := map[uuid.UUID]store.TenantCounts{}
	for _, c := range counts {
		byID[c.TenantID] = c
	}
	usage, err := store.ListPlanUsage(r.Context(), s.DB.Sys)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	type row struct {
		tenantView
		Counts         store.TenantCounts `json:"counts"`
		HasGraphSecret bool               `json:"hasGraphSecret"`
		DemoAI         *game.AIQuota      `json:"demoAi,omitempty"` // demo tenants: shared AI pool
		AIOverride     bool               `json:"aiOverride"`
		Limits         plans.Limits       `json:"limits"` // effective plan limits (null = unlimited)
		Usage          planUsage          `json:"usage"`
	}
	out := []row{}
	for _, t := range list {
		if !p.IsSuperAdmin() && t.ID != p.TenantID {
			continue
		}
		ov := ai.Resolve(nil, t.AISettings).Override
		u := usage[t.ID]
		rw := row{tenantView: s.tenantView(t), Counts: byID[t.ID], HasGraphSecret: t.GraphSecretEnc != nil, AIOverride: ov,
			Limits: plans.Effective(t), Usage: planUsage{PlanUsage: u, AIMonth: s.Engine.AIMonthUsed(r.Context(), t)}}
		if t.Settings.Demo {
			q := s.Engine.GetAIQuota(r.Context(), t, p.UserID)
			rw.DemoAI = &q
		}
		out = append(out, rw)
	}
	// plans: the plan definitions for the UI (plan select, limits) – single source is internal/plans
	writeJSON(w, 200, map[string]any{"tenants": out, "plans": plans.All})
}

// planUsage: current usage of the plan limits (aiMonth = tenant-wide AI requests this calendar month).
type planUsage struct {
	store.PlanUsage
	AIMonth int `json:"aiMonth"`
}

// tenantInput parses and validates a tenant; currentSlug/currentEdition = the tenant's slug and edition on
// update ("" on create).
func (s *Server) tenantInput(w http.ResponseWriter, r *http.Request, currentSlug, currentEdition string) (store.TenantInput, *string, bool) {
	var in store.TenantInput
	if err := decode(r, &in); err != nil || strings.TrimSpace(in.Name) == "" {
		writeErr(w, 400, "name_required")
		return in, nil, false
	}
	in.Name = strings.TrimSpace(in.Name)
	if code := validateTenantSkins(&in.Settings); code != "" {
		writeErr(w, 400, code)
		return in, nil, false
	}
	if !oneOf(in.Settings.AuthMode, "", store.AuthEntra, store.AuthManual) {
		writeErr(w, 400, "invalid_auth_mode")
		return in, nil, false
	}
	if !directory.ValidDepartmentSeparator(in.Settings.DepartmentSeparator) {
		writeErr(w, 400, "invalid_department_separator")
		return in, nil, false
	}
	if !store.ValidQuestionLanguages(in.Settings.QuestionLanguages) {
		writeErr(w, 400, "invalid_question_languages")
		return in, nil, false
	}
	// The slug (URL/subdomain key) is chosen once on create and immutable afterwards (also for super admins).
	in.Slug = strings.ToLower(strings.TrimSpace(in.Slug))
	switch {
	case currentSlug != "":
		if in.Slug != "" && in.Slug != currentSlug {
			writeErr(w, 400, "slug_immutable")
			return in, nil, false
		}
		in.Slug = currentSlug
	case in.Slug == "":
		// create without a slug: the caller derives it from the name (unique via suffix)
	case !slugRe.MatchString(in.Slug):
		writeErr(w, 400, "invalid_slug")
		return in, nil, false
	case reservedSlugs[in.Slug]:
		writeErr(w, 400, "slug_reserved") // explicitly chosen reserved slug (derived slugs get a suffix instead)
		return in, nil, false
	}
	var enc *string
	if in.GraphSecret != nil && *in.GraphSecret != "" {
		e, err := s.Box.Encrypt(*in.GraphSecret)
		if err != nil {
			s.fail(w, r, err)
			return in, nil, false
		}
		enc = &e
	}
	if in.Status == "" {
		in.Status = store.TenantActive
		if in.Edition == store.EditionFamily || currentEdition == store.EditionFamily {
			in.Status = store.TenantInvite // family tenants have no "active" (everyone with a matching domain)
		}
	}
	if !store.ValidTenantStatus(in.Status) {
		writeErr(w, 400, "invalid_status")
		return in, nil, false
	}
	if code := applyEditionRules(&in, currentEdition); code != "" {
		writeErr(w, 400, code)
		return in, nil, false
	}
	if in.Edition == store.EditionFamily {
		enc = nil // family tenants have no Graph credentials
	}
	if in.Plan != "" && !plans.Valid(in.Plan) {
		writeErr(w, 400, "invalid_plan")
		return in, nil, false
	}
	if o := in.AIMonthlyOverride; o != nil && (*o < 0 || *o > maxAIMonthlyOverride) {
		writeErr(w, 400, "invalid_ai_monthly")
		return in, nil, false
	}
	return in, enc, true
}

// applyEditionRules validates the edition (required on create, immutable afterwards) and enforces the
// family tenant rules: manual sign-in only, no email domains/Entra/Graph, status invite or inactive.
// Returns an error code ("" = ok).
func applyEditionRules(in *store.TenantInput, currentEdition string) string {
	switch {
	case currentEdition == "" && in.Edition == "":
		return "edition_required"
	case currentEdition == "" && !store.ValidEdition(in.Edition):
		return "invalid_edition"
	case currentEdition != "" && in.Edition != "" && in.Edition != currentEdition:
		return "edition_immutable"
	case currentEdition != "":
		in.Edition = currentEdition
	}
	if in.Edition != store.EditionFamily {
		return ""
	}
	if in.Settings.AuthMode == store.AuthEntra {
		return "edition_requires_manual"
	}
	if in.Status == store.TenantActive {
		return "invalid_status_for_edition"
	}
	in.Settings.AuthMode = store.AuthManual
	in.EmailDomains = []string{}
	in.EntraTenantID, in.GraphClientID, in.GraphSecret = nil, nil, nil
	return ""
}

func (s *Server) adminCreateTenant(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	in, enc, ok := s.tenantInput(w, r, "", "")
	if !ok {
		return
	}
	if newBrandSkin(store.TenantSettings{}, in.Settings) {
		writeErr(w, 400, "brand_missing") // a new tenant has no brand package yet
		return
	}
	if code := validateFamilyVisibility(&in.Settings, in.Edition); code != "" {
		writeErr(w, 400, code)
		return
	}
	if in.Plan == "" {
		in.Plan = plans.Default // new tenants start on the free plan unless the super admin picks another one
	}
	if in.Settings.AuthMode == "" && !plans.Get(in.Plan).Limits.SSO {
		in.Settings.AuthMode = store.AuthManual // free/basic without explicit choice: manual sign-in (no Entra SSO in the plan)
	}
	if in.Slug == "" { // not chosen: derived from the name, suffix on collision
		in.Slug = s.uniqueSlug(r, slugify(in.Name), uuid.Nil)
	} else if _, err := store.GetTenantBySlug(r.Context(), s.DB.Sys, in.Slug); err == nil {
		writeErr(w, 409, "slug_exists") // explicitly chosen slug must be free
		return
	}
	t, err := store.CreateTenant(r.Context(), s.DB.Sys, in, enc)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate") {
			writeErr(w, 409, "slug_or_entra_exists")
			return
		}
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "audit: tenant created", "tenant", t.ID, "by", principal(r).UserID, "name", t.Name,
		"plan", t.Plan, "edition", t.Edition, "status", t.Status, "authMode", t.Settings.AuthMode, "critical", true)
	writeJSON(w, 201, s.tenantView(t))
}

// tenantChanges: changed tenant fields for the audit log (old → new for plain values, true for secrets/lists) and
// whether one of them is security/billing relevant (status, plan, slug, sign-in, SSO, domains → critical).
func tenantChanges(cur, t store.Tenant, secretChanged bool) (map[string]any, bool) {
	ch := map[string]any{}
	critical := false
	diff := func(key, a, b string, crit bool) {
		if a != b {
			ch[key] = a + " → " + b
			critical = critical || crit
		}
	}
	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	diff("name", cur.Name, t.Name, false)
	diff("slug", cur.Slug, t.Slug, true)
	diff("status", cur.Status, t.Status, true)
	diff("plan", cur.Plan, t.Plan, true)
	diff("edition", cur.Edition, t.Edition, true)
	diff("authMode", cur.Settings.AuthMode, t.Settings.AuthMode, true)
	diff("entraTenantId", str(cur.EntraTenantID), str(t.EntraTenantID), true)
	diff("graphClientId", str(cur.GraphClientID), str(t.GraphClientID), true)
	if a, b := cur.AIMonthlyOverride, t.AIMonthlyOverride; (a == nil) != (b == nil) || (a != nil && *a != *b) {
		ch["aiMonthlyOverride"] = true
	}
	if !slices.Equal(cur.EmailDomains, t.EmailDomains) {
		ch["emailDomains"] = strings.Join(t.EmailDomains, ",")
		critical = true
	}
	if secretChanged {
		ch["graphSecret"] = true // never the value
		critical = true
	}
	if a, err1 := json.Marshal(cur.Settings); err1 == nil {
		if b, err2 := json.Marshal(t.Settings); err2 == nil && string(a) != string(b) {
			ch["settings"] = true
		}
	}
	return ch, critical
}

func (s *Server) adminUpdateTenant(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	p := principal(r)
	if err != nil || (!p.IsSuperAdmin() && id != p.TenantID) {
		writeErr(w, http.StatusForbidden, "forbidden")
		return
	}
	cur, err := store.GetTenant(r.Context(), s.DB.Sys, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	in, enc, ok := s.tenantInput(w, r, cur.Slug, cur.Edition)
	if !ok {
		return
	}
	// Only change the settings that were sent – import rules, self-signup etc. are kept
	if in.Settings, err = in.MergeSettings(cur.Settings); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	if code := validateTenantSkins(&in.Settings); code != "" { // again on the merged settings (partial updates)
		writeErr(w, 400, code)
		return
	}
	if !p.IsSuperAdmin() && newPrivateSkins(cur.Settings, in.Settings) {
		writeErr(w, http.StatusForbidden, "private_skin") // private skins (company CI) are assigned by super admins only
		return
	}
	if cur.Brand == nil && newBrandSkin(cur.Settings, in.Settings) {
		writeErr(w, 400, "brand_missing") // the company skin needs an uploaded brand package first (brand.go)
		return
	}
	if l := in.Settings.DailyQuestionLimit; (l != nil && !validDailyLimit(*l)) || !validLimitHours(in.Settings.DailyLimitHours) {
		writeErr(w, 400, "invalid_daily_limit")
		return
	}
	if !game.ValidFaceMode(in.Settings.FaceMatch) {
		writeErr(w, 400, "invalid_face_match")
		return
	}
	if code := validateFamilyVisibility(&in.Settings, cur.Edition); code != "" {
		writeErr(w, 400, code)
		return
	}
	in.Settings.LobbyEmbedOrigin = cur.Settings.LobbyEmbedOrigin // validated + audited only by PUT …/lobby-link/embed
	if !p.IsSuperAdmin() {                                       // tenant admins may only change settings, not SSO/domains/status
		settings := in.Settings
		settings.AuthMode = cur.Settings.AuthMode // sign-in method (Entra/manual) is set only by the super admin
		settings.Demo = cur.Settings.Demo         // demo tenant: super admin only (tenant admins see it read-only)
		in = store.TenantInput{Name: cur.Name, Slug: cur.Slug, EntraTenantID: cur.EntraTenantID, EmailDomains: cur.EmailDomains,
			GraphClientID: cur.GraphClientID, Settings: settings, Status: cur.Status, Plan: cur.Plan,
			AIMonthlyOverride: cur.AIMonthlyOverride} // plan + AI override: super admin only
		enc = nil
	}
	if p.IsSuperAdmin() && !in.PlanSent {
		in.AIMonthlyOverride = cur.AIMonthlyOverride // older clients without plan fields keep the override
	}
	t, err := store.UpdateTenant(r.Context(), s.DB.Sys, id, in, enc)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.invalidateTenant(id)
	if ch, crit := tenantChanges(cur, t, enc != nil); len(ch) > 0 {
		slog.InfoContext(r.Context(), "audit: tenant updated", "tenant", id, "by", p.UserID, "changes", ch, "critical", crit)
	}
	if a, b := cur.Settings.FamilyVisibility, t.Settings.FamilyVisibility; (a == nil) != (b == nil) || (a != nil && *a != *b) {
		var v store.FamilyVisibility
		if b != nil {
			v = *b
		}
		slog.InfoContext(r.Context(), "audit: family visibility changed", "tenant", id, "by", p.UserID,
			"enabled", v.Enabled, "default", v.Default, "max", v.Max, "confirmClaims", v.ConfirmClaims, "critical", true)
	}
	// Gesichts-Match switched off → delete the tenant's photo traits (privacy); switched on → analyze now
	gs := s.Engine.LoadGameSettings(r.Context())
	if err := s.afterFaceModeChange(r, id, game.ConfiguredFaceMode(gs, cur), game.ConfiguredFaceMode(gs, t)); err != nil {
		s.fail(w, r, err)
		return
	}
	// Learning trainer disabled for the tenant → delete all of the tenant's learning trainer data (privacy;
	// the dialog asks first). When re-enabled, learning progress starts at zero.
	if cur.Settings.LearnTrainerEnabled() && !t.Settings.LearnTrainerEnabled() {
		var n int64
		if err := s.DB.InTenant(r.Context(), id, func(tx pgx.Tx) error {
			var e error
			n, e = store.DeleteTenantKnowledge(r.Context(), tx, id)
			return e
		}); err != nil {
			s.fail(w, r, err)
			return
		}
		s.Engine.ClearTrainerCache()
		slog.InfoContext(r.Context(), "learn trainer disabled", "tenant", t.Slug, "deleted", n)
	}
	// Apply a changed department separator to the stored departments immediately (the next
	// import/sync rewrites them from the source anyway)
	if oldSep, newSep := cur.Settings.DepartmentSeparator, t.Settings.DepartmentSeparator; oldSep != newSep {
		var n int
		if err := s.DB.InTenant(r.Context(), id, func(tx pgx.Tx) error {
			var e error
			n, e = store.ResplitDepartments(r.Context(), tx, id, oldSep, newSep)
			return e
		}); err != nil {
			s.fail(w, r, err)
			return
		}
		slog.InfoContext(r.Context(), "departments resplit", "tenant", t.Slug, "from", oldSep, "to", newSep, "users", n)
		s.Engine.InvalidateDirectory(id)
	}
	writeJSON(w, 200, s.tenantView(t))
}

func (s *Server) adminSyncTenant(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	p := principal(r)
	if err != nil || (!p.IsSuperAdmin() && id != p.TenantID) {
		writeErr(w, http.StatusForbidden, "forbidden")
		return
	}
	if t, err := s.tenant(r.Context(), id); err == nil && t.Settings.IsManual() {
		writeErr(w, 400, "manual_tenant") // directory via XLSX import
		return
	} else if err == nil && !plans.SSOAllowed(t) {
		s.fail(w, r, plans.ErrSSO)
		return
	}
	if err := s.Queue.Enqueue(r.Context(), jobs.KindGraphSync, jobs.TenantPayload{TenantID: id},
		"sync:"+id.String()+":manual:"+time.Now().Format("20060102150405"), time.Time{}); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 202, map[string]bool{"queued": true})
}

// ---- User ----

func (s *Server) adminUsers(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	// ?role=employee|player|admin; ?admins=1 remains as alias for role=admin
	q, role := r.URL.Query().Get("q"), r.URL.Query().Get("role")
	if role == "" && r.URL.Query().Get("admins") == "1" {
		role = "admin"
	}
	if !oneOf(role, "", store.RoleEmployee, store.RolePlayer, store.RoleModerator, "admin") {
		writeErr(w, 400, "invalid_role")
		return
	}
	deleted := r.URL.Query().Get("deleted") == "1" // the "deleted" section (soft-deleted accounts only)
	var users []store.User
	var total int
	var counts map[string]int
	stats := map[uuid.UUID]store.PlayerStats{}
	genders := map[uuid.UUID]store.GenderInfo{}
	var famPersons map[uuid.UUID]adminFamilyRef // family tenants: linked person per login
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		if t.Edition != store.EditionFamily {
			if genders, e = store.GenderInfos(r.Context(), tx); e != nil {
				return e
			}
		} else if famPersons, e = adminUserFamilyPersons(r.Context(), tx); e != nil {
			return e
		}
		users, total, e = store.ListUsers(r.Context(), tx, store.UserFilter{Query: q, Role: role,
			Limit: queryInt(r, "limit", 50), Offset: queryInt(r, "offset", 0), Deleted: deleted})
		if e != nil {
			return e
		}
		if counts, e = store.CountUsersByRole(r.Context(), tx, q); e != nil {
			return e
		}
		for _, u := range users {
			st, e := store.GetStats(r.Context(), tx, u.ID)
			if e != nil {
				return e
			}
			stats[u.ID] = st
		}
		return nil
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := []adminUserRow{}
	for _, u := range users {
		row := newAdminUserRow(u, stats[u.ID])
		if gi, ok := genders[u.ID]; ok {
			row.GenderInfo = &gi
		}
		if fp, ok := famPersons[u.ID]; ok {
			row.FamilyPerson = &fp
		}
		out = append(out, row)
	}
	writeJSON(w, 200, map[string]any{"users": out, "total": total, "counts": counts})
}

func (s *Server) adminPatchUser(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var in struct {
		Role        *string `json:"role"`
		AdminOptOut *bool   `json:"adminOptOut"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	p := principal(r)
	if in.Role != nil {
		// Any admin may switch employee ↔ player ↔ moderator; only the super admin appoints admins.
		if !oneOf(*in.Role, store.RoleEmployee, store.RolePlayer, store.RoleModerator, store.RoleTenantAdmin, store.RoleSuperAdmin) {
			writeErr(w, 400, "invalid_role")
			return
		}
		if store.IsAdminRole(*in.Role) && !p.IsSuperAdmin() {
			writeErr(w, http.StatusForbidden, "role_not_allowed")
			return
		}
		if id == p.UserID {
			writeErr(w, 400, "cannot_change_own_role")
			return
		}
	}
	var oldRole string
	err = s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		target, err := store.GetUser(r.Context(), tx, id)
		if err != nil {
			return err
		}
		oldRole = target.Role
		if target.Guest && in.Role != nil && !oneOf(*in.Role, store.RoleEmployee, store.RolePlayer) { // demo guests never get staff rights
			return game.ValidationError{Code: "guest"}
		}
		// Only the super admin may demote admins
		if (target.Role == store.RoleSuperAdmin || (in.Role != nil && store.IsAdminRole(target.Role))) && !p.IsSuperAdmin() {
			return game.ValidationError{Code: "role_not_allowed"}
		}
		// plan limits: a new player/moderator/admin seat needs capacity (existing seats are never questioned)
		after := target
		if in.Role != nil {
			after.Role = *in.Role
		}
		if in.AdminOptOut != nil {
			after.AdminOptOut = *in.AdminOptOut
		}
		if err := plans.CheckUserChange(r.Context(), tx, t, target, after); err != nil {
			return err
		}
		if in.Role != nil {
			if err := store.SetUserRole(r.Context(), tx, id, *in.Role); err != nil {
				return err
			}
		}
		if in.AdminOptOut != nil {
			if err := store.SetAdminOptOut(r.Context(), tx, id, *in.AdminOptOut); err != nil {
				return err
			}
			if *in.AdminOptOut { // disable own questions and delete all of the person's game data
				_, err := store.PurgeGameData(r.Context(), tx, id)
				return err
			}
			if _, err := store.RestoreOptOutQuestions(r.Context(), tx, id); err != nil { // opt-in: questions active again
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if in.Role != nil && *in.Role != oldRole {
		slog.InfoContext(r.Context(), "audit: role changed", "tenant", t.ID, "by", p.UserID, "user", id, "from", oldRole,
			"to", *in.Role, "critical", store.IsAdminRole(oldRole) || store.IsAdminRole(*in.Role))
	}
	if in.AdminOptOut != nil {
		slog.InfoContext(r.Context(), "audit: admin opt-out changed", "tenant", t.ID, "by", p.UserID, "user", id,
			"optOut", *in.AdminOptOut, "critical", *in.AdminOptOut) // opt-out deletes the person's game data
	}
	if in.AdminOptOut != nil && *in.AdminOptOut {
		s.Engine.AfterPurge(r.Context(), t.ID, id)
	}
	if in.AdminOptOut != nil {
		// Remember the override for future syncs too
		_ = s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
			u, err := store.GetUser(r.Context(), tx, id)
			if err == nil && u.EntraOID != nil {
				return store.SetDirectoryOverride(r.Context(), s.DB.Sys, t.ID, *u.EntraOID, *in.AdminOptOut)
			}
			return err
		})
	}
	s.Engine.InvalidateDirectory(t.ID)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// ---- Questions ----

func (s *Server) adminQuestions(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	var list []store.Question
	var total int
	var counts store.QuestionStatusCounts
	var threads map[uuid.UUID]*store.ThreadSummary
	var overlaps map[uuid.UUID]*game.AutoOverlap
	qs := r.URL.Query()
	f := store.QuestionFilter{Status: qs.Get("status"), Query: qs.Get("q"), Sort: qs.Get("sort"),
		Limit: queryInt(r, "limit", 50), Offset: queryInt(r, "offset", 0)}
	switch qs.Get("dir") {
	case "asc":
		f.Desc = new(bool)
	case "desc":
		desc := true
		f.Desc = &desc
	}
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		list, total, counts, e = store.ListQuestionsPage(r.Context(), tx, f)
		if e != nil {
			return e
		}
		ids := make([]uuid.UUID, len(list))
		for i, q := range list {
			ids[i] = q.ID
		}
		if threads, e = store.QuestionThreadSummaries(r.Context(), tx, ids); e != nil {
			return e
		}
		overlaps, e = s.Engine.QuestionOverlaps(r.Context(), tx, t, list)
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]myQuestion, 0, len(list))
	for _, q := range list {
		st := game.QuestionStats{Plays: q.Plays, Correct: q.Correct, Skips: q.Skips}
		m := myQuestion{Question: q, Accuracy: st.Accuracy(), SkipRate: st.SkipRate(), SuggestedBy: q.Suggester(), Thread: threads[q.ID],
			AutoOverlap: overlaps[q.ID]}
		if q.ImageKey != nil {
			m.Image = *q.ImageKey
		}
		out = append(out, m)
	}
	writeJSON(w, 200, map[string]any{"questions": out, "total": total, "counts": counts})
}

func (s *Server) adminQuestion(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var q store.Question
	var log []store.ModerationEntry
	var msgs []store.ThreadMessage
	var labels []string
	err = s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		if q, e = store.GetQuestion(r.Context(), tx, id); e != nil {
			return e
		}
		if msgs, e = store.ListQuestionMessages(r.Context(), tx, id); e != nil {
			return e
		}
		if log, e = store.ListModerationLog(r.Context(), tx, id); e != nil {
			return e
		}
		labels, e = optionLabels(r.Context(), tx, q)
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	st := game.QuestionStats{Plays: q.Plays, Correct: q.Correct, Skips: q.Skips}
	m := myQuestion{Question: q, Accuracy: st.Accuracy(), SkipRate: st.SkipRate(), SuggestedBy: q.Suggester()}
	if q.ImageKey != nil {
		m.Image = *q.ImageKey
	}
	// thread with the creator (read-only here; GET …/messages marks the creator's messages as read)
	writeJSON(w, 200, map[string]any{"question": m, "optionLabels": labels, "moderation": log, "messages": msgs,
		"threadState": store.QuestionThreadState(msgs)})
}

// optionLabels: readable answer options for the moderation view (index = option index): names for self/user/person,
// department names, the answer text; "" for random slots (the UI says "random") and unknown references.
func optionLabels(ctx context.Context, tx pgx.Tx, q store.Question) ([]string, error) {
	out := make([]string, len(q.Options))
	for i, o := range q.Options {
		switch o.Kind {
		case "self":
			out[i] = store.UserName(ctx, tx, q.CreatorID)
		case store.OptionUser, store.OptionPerson: // family: family_persons.id (legacy "user" rows: login or person id)
			if o.Ref == nil {
				break
			}
			if o.Kind == store.OptionUser {
				out[i] = store.UserName(ctx, tx, *o.Ref)
			}
			if out[i] == "" {
				if p, err := store.GetFamilyPerson(ctx, tx, *o.Ref); err == nil {
					out[i] = p.DisplayName()
				}
			}
		case "department":
			if o.Ref != nil {
				names, err := store.DepartmentNames(ctx, tx, []uuid.UUID{*o.Ref})
				if err != nil {
					return nil, err
				}
				if len(names) == 1 {
					out[i] = names[0]
				}
			}
		case "random":
		default: // text, location, image caption
			out[i] = o.De
			if out[i] == "" {
				out[i] = o.En
			}
		}
	}
	return out, nil
}

func (s *Server) adminQuestionStatus(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var in struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
		Mature *bool  `json:"mature"` // 14+ flag (family edition); without status = only change the flag
	}
	if err := decode(r, &in); err != nil || (in.Status == "" && in.Mature == nil) ||
		(in.Status != "" && !oneOf(in.Status, "active", "deactivated", "rejected")) {
		writeErr(w, 400, "bad_status")
		return
	}
	if in.Mature != nil {
		if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
			return store.SetQuestionMature(r.Context(), tx, id, *in.Mature)
		}); err != nil {
			s.fail(w, r, err)
			return
		}
		slog.InfoContext(r.Context(), "audit: question mature flag changed", "tenant", t.ID, "question", id,
			"by", principal(r).UserID, "mature", *in.Mature)
		if in.Status == "" {
			writeJSON(w, 200, map[string]any{"ok": true, "mature": *in.Mature})
			return
		}
	}
	reason := in.Reason
	var extra func(tx pgx.Tx, q store.Question) error
	var notify uuid.UUID
	if in.Status == "rejected" {
		// every rejection comes with a reason: delivered to the creator/suggester as a message in the question's
		// thread (status reason "admin"); admin company questions without anybody to tell keep it as status reason
		text, ok := cleanMessageBody(w, in.Reason)
		if !ok {
			return
		}
		if text == "" || text == "admin" {
			writeErr(w, http.StatusBadRequest, "reason_required")
			return
		}
		reason = "admin"
		extra = func(tx pgx.Tx, q store.Question) error {
			to := store.QuestionRecipient(q)
			if to == uuid.Nil {
				_, err := tx.Exec(r.Context(), `UPDATE questions SET status_reason=$2 WHERE id=$1`, q.ID, text)
				return err
			}
			if _, err := store.InsertQuestionMessage(r.Context(), tx, t.ID, q.ID, principal(r).UserID, store.ReportMsgStaff, text,
				store.QuestionMsgRejected); err != nil {
				return err
			}
			notify = to
			return nil
		}
	}
	if reason == "" && in.Status != "active" {
		reason = "admin"
	}
	if _, err := s.moderateQuestion(r.Context(), t, id, in.Status, reason, principal(r).UserID, extra); err != nil {
		s.fail(w, r, err)
		return
	}
	if notify != uuid.Nil {
		var unread int
		_ = s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
			var e error
			unread, e = store.CountCreatorUnreadThreads(r.Context(), tx, notify)
			return e
		})
		s.Hub.ToUser(r.Context(), notify, realtimeEvent("question_message", map[string]any{"questionId": id, "questionMessages": unread}))
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// moderateQuestion sets a question's moderation status (active | deactivated | rejected; reactivation = fresh start
// for the stale rule), runs extra in the same transaction (nil = nothing) and notifies the creator / reviews a
// company question suggestion. Shared by the status endpoint and moderation messages (question_messages.go).
func (s *Server) moderateQuestion(ctx context.Context, t store.Tenant, id uuid.UUID, status, reason string, by uuid.UUID,
	extra func(tx pgx.Tx, q store.Question) error) (store.Question, error) {
	var q store.Question
	err := s.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		var err error
		if q, err = store.GetQuestion(ctx, tx, id); err != nil {
			return err
		}
		if q.Status == game.StatusConverted { // converted family question: kept as history only
			return game.ErrQuestionConverted
		}
		if status == "active" && q.SubjectStatus != nil && *q.SubjectStatus == game.SubjectRejected {
			return game.ErrSubjectRejected // the subject doesn't want it – staff can't override that
		}
		var rp *string
		if reason != "" {
			rp = &reason
		}
		if err := store.SetQuestionStatus(ctx, tx, id, status, rp); err != nil {
			return err
		}
		if status == "active" { // reactivation: fresh start for the stale rule
			if _, err = tx.Exec(ctx, `UPDATE questions SET activated_at=now(), last_shown_at=NULL WHERE id=$1`, id); err != nil {
				return err
			}
		}
		if extra != nil {
			return extra(tx, q)
		}
		return nil
	})
	if err != nil {
		return q, err
	}
	s.Hub.ToUser(ctx, store.QuestionRecipient(q), realtimeEvent("question_status", map[string]any{"questionId": id, "status": status, "reason": reason}))
	s.Engine.ReviewSuggestion(ctx, t, id, by, status == "active") // company question suggestion: status/points
	if status == "active" {
		s.Engine.NotifySubject(ctx, t.ID, id) // about someone else: the subject is asked to accept/reject
	}
	return q, nil
}

func (s *Server) adminQuestionRetry(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		q, err := store.GetQuestion(r.Context(), tx, id)
		if err != nil {
			return err
		}
		if q.Status == game.StatusConverted {
			return game.ErrQuestionConverted
		}
		if q.SubjectStatus != nil && *q.SubjectStatus == game.SubjectRejected {
			return game.ErrSubjectRejected
		}
		return store.SetQuestionStatus(r.Context(), tx, id, "pending", nil)
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	// Admin action: immediately and without charging the creator's AI quota
	_ = s.Queue.Enqueue(r.Context(), jobs.KindModerate, jobs.TenantPayload{TenantID: t.ID, QuestionID: id, BypassQuota: true},
		"mod:"+id.String()+":retry:"+time.Now().Format("150405"), time.Time{})
	writeJSON(w, 202, map[string]bool{"queued": true})
}

func (s *Server) adminAutogen(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	var list []store.AutogenStat
	var total int
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		list, total, e = store.ListAutogenStats(r.Context(), tx, r.URL.Query().Get("template"),
			queryInt(r, "limit", 50), queryInt(r, "offset", 0))
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	templates := []map[string]any{}
	for _, tp := range game.TemplatesFor(t.Edition) {
		templates = append(templates, map[string]any{"key": tp.Key, "minTier": tp.MinTier, "difficulty": tp.Difficulty})
	}
	writeJSON(w, 200, map[string]any{"stats": list, "total": total, "templates": templates})
}

func (s *Server) adminAutogenToggle(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	var in struct {
		Template  string    `json:"template"`
		SubjectID uuid.UUID `json:"subjectId"`
		Disabled  bool      `json:"disabled"`
	}
	if err := decode(r, &in); err != nil || game.TemplateByKey(in.Template) == nil {
		writeErr(w, 400, "bad_request")
		return
	}
	var reason *string
	if in.Disabled {
		v := "admin"
		reason = &v
	}
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		return store.SetAutogenDisabled(r.Context(), tx, t.ID, in.Template, in.SubjectID, in.Disabled, reason)
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) adminRunLifecycle(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	rep, err := s.Engine.RunLifecycle(r.Context(), t.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, rep)
}

// ---- AI settings ----

// aiScope: "global" (super admin only) or "tenant".
func (s *Server) aiScope(w http.ResponseWriter, r *http.Request) (scope string, t store.Tenant, ok bool) {
	scope = r.URL.Query().Get("scope")
	if scope == "global" {
		if !requireSuper(w, r) {
			return "", t, false
		}
		return scope, t, true
	}
	t, ok = s.adminTenant(w, r)
	return "tenant", t, ok
}

func (s *Server) loadAI(r *http.Request, scope string, t store.Tenant) (ai.Settings, error) {
	global, err := store.GetPlatformSetting(r.Context(), s.DB.Sys, "ai")
	if err != nil && err != store.ErrNotFound {
		return ai.Settings{}, err
	}
	if scope == "global" {
		return ai.Resolve(global, nil), nil
	}
	// The tenant's own values (empty policy fields = global, provider only with override)
	return ai.TenantLayer(t.AISettings), nil
}

func (s *Server) adminGetAI(w http.ResponseWriter, r *http.Request) {
	scope, t, ok := s.aiScope(w, r)
	if !ok {
		return
	}
	st, err := s.loadAI(r, scope, t)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	resp := map[string]any{"scope": scope, "settings": st.View(), "providers": providerInfo()}
	if scope == "tenant" {
		resp["effective"] = s.Engine.AISettings(r.Context(), t).View()
		// Global policy as placeholder for empty tenant fields (without provider/API key)
		g, err := s.loadAI(r, "global", t)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		resp["global"] = map[string]any{"enabled": g.Enabled, "strictness": g.Strictness, "imagePolicy": g.ImagePolicy,
			"extraInstructions": g.ExtraInstructions, "hints": g.Hints, "dailyLimit": game.AILimit(g)}
	}
	writeJSON(w, 200, resp)
}

func providerInfo() []map[string]any {
	return []map[string]any{
		// presets: two suggested pairs (model for moderation/specials/documents, fast model for the translation preview)
		{"key": "anthropic", "label": "Anthropic Claude", "models": []string{"claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5"}, "needsKey": true, "vision": "yes",
			"defaultEndpoint": "https://api.anthropic.com", "presets": []map[string]string{
				{"key": "quality", "model": "claude-opus-5-5", "fastModel": "claude-haiku-5-5"},
				{"key": "balanced", "model": "claude-sonnet-5-5", "fastModel": "claude-haiku-5-5"}}},
		{"key": "openai", "label": "OpenAI", "models": []string{"gpt-5", "gpt-5-mini", "gpt-4.1", "gpt-4.1-mini", "gpt-4o-mini"}, "needsKey": true, "vision": "model",
			"defaultEndpoint": "https://api.openai.com/v1", "presets": []map[string]string{
				{"key": "quality", "model": "gpt-5", "fastModel": "gpt-5-mini"},
				{"key": "balanced", "model": "gpt-4.1", "fastModel": "gpt-4.1-mini"}}},
		{"key": "azure", "label": "Azure OpenAI", "models": []string{}, "needsKey": true, "needsEndpoint": true, "vision": "model",
			"endpointExample": "https://<ressource>.openai.azure.com"},
		{"key": "local", "label": "Lokal / OpenAI-kompatibel (Ollama, vLLM, LM Studio)", "models": []string{"llama3.2-vision", "qwen2.5vl", "gemma3", "llama3.1"}, "needsEndpoint": true, "vision": "model",
			"defaultEndpoint": "http://localhost:11434/v1"},
		{"key": "fake", "label": "Fake (Entwicklung)", "models": []string{"fake"}, "vision": "yes"},
	}
}

func (s *Server) adminPutAI(w http.ResponseWriter, r *http.Request) {
	scope, t, ok := s.aiScope(w, r)
	if !ok {
		return
	}
	var in struct {
		ai.Settings
		APIKey *string `json:"apiKey"` // nil = unchanged, "" = delete
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	if in.Hints = ai.NormalizeHints(in.Hints); utf8.RuneCountInString(in.Hints) > ai.MaxHints {
		writeErr(w, 400, "invalid_ai_hints")
		return
	}
	if in.DailyLimit < 0 || in.DailyLimit > 10000 {
		writeErr(w, 400, "invalid_ai_limit")
		return
	}
	cur, err := s.loadAI(r, scope, t)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// Own provider (endpoint, API key, model) per tenant only by the super admin: org admins could
	// otherwise trigger requests to internal addresses via the endpoint (SSRF, e.g. cloud metadata, Ollama in the cluster).
	// Org admins only maintain the policy (enabled, strictness, image rule, hints, daily limit).
	if scope == "tenant" && !principal(r).IsSuperAdmin() {
		if in.APIKey != nil || in.Override != cur.Override || (cur.Override && providerChanged(in.Settings, cur)) {
			writeErr(w, http.StatusForbidden, "provider_super_only")
			return
		}
		in.Provider, in.Model, in.FastModel, in.Endpoint, in.AzureAPIVersion = cur.Provider, cur.Model, cur.FastModel, cur.Endpoint, cur.AzureAPIVersion
		in.Vision, in.Effort = cur.Vision, cur.Effort
	}
	next := in.Settings
	next.Override, next.Version = scope == "tenant" && next.Override, 0
	if scope == "tenant" {
		next.Version = ai.TenantSettingsVersion
	}
	next.APIKeyEnc = cur.APIKeyEnc
	if in.APIKey != nil {
		next.APIKeyEnc = ""
		if *in.APIKey != "" {
			if next.APIKeyEnc, err = s.Box.Encrypt(*in.APIKey); err != nil {
				s.fail(w, r, err)
				return
			}
		}
	}
	// Provider/model changed → discard old vision test
	if next.Provider != cur.Provider || next.Model != cur.Model || next.Endpoint != cur.Endpoint {
		next.VisionTested = nil
	} else {
		next.VisionTested = cur.VisionTested
	}
	if err := s.saveAI(r, scope, t, next); err != nil {
		s.fail(w, r, err)
		return
	}
	// provider/API key changes are kept long (secret + where requests go); policy changes are normal audit events
	provider := in.APIKey != nil || next.Provider != cur.Provider || next.Endpoint != cur.Endpoint || next.Override != cur.Override
	attrs := []any{"by", principal(r).UserID, "scope", scope, "provider", next.Provider, "model", next.Model,
		"apiKeyChanged", in.APIKey != nil, "critical", provider}
	if scope == "tenant" {
		attrs = append(attrs, "tenant", t.ID)
	} else {
		attrs = append(attrs, "tenant", "") // platform-wide
	}
	slog.InfoContext(r.Context(), "audit: ai settings saved", attrs...)
	writeJSON(w, 200, map[string]any{"settings": next.View()})
}

// providerChanged: provider layer changed (empty values in the request = unchanged)?
func providerChanged(in, cur ai.Settings) bool {
	diff := func(a, b string) bool { return a != "" && a != b }
	return diff(in.Provider, cur.Provider) || diff(in.Model, cur.Model) || diff(in.FastModel, cur.FastModel) || diff(in.Endpoint, cur.Endpoint) ||
		diff(in.AzureAPIVersion, cur.AzureAPIVersion) || diff(in.Vision, cur.Vision) || diff(in.Effort, cur.Effort)
}

func (s *Server) saveAI(r *http.Request, scope string, t store.Tenant, st ai.Settings) error {
	raw, _ := json.Marshal(st)
	if scope == "global" {
		return store.SetPlatformSetting(r.Context(), s.DB.Sys, "ai", raw)
	}
	if err := store.SetTenantAISettings(r.Context(), s.DB.Sys, t.ID, raw); err != nil {
		return err
	}
	s.invalidateTenant(t.ID)
	return nil
}

func (s *Server) adminTestAI(w http.ResponseWriter, r *http.Request) {
	scope, t, ok := s.aiScope(w, r)
	if !ok {
		return
	}
	st, err := s.loadAI(r, scope, t)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	test := st
	if scope == "tenant" { // effective settings: own policy + own or global provider
		test = s.Engine.AISettings(r.Context(), t)
	}
	provider, err := s.Engine.Provider(withDefaultsForTest(test))
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	switch r.URL.Query().Get("kind") {
	case "fast": // translation preview with the fast model
		fp, err := s.Engine.Provider(withDefaultsForTest(test).Fast())
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		res, err := ai.Translate(r.Context(), fp, "Wer von uns ist schon einmal mit dem Fahrrad über die Alpen gefahren?", test.Hints)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "result": res, "model": withDefaultsForTest(test).Fast().Model})
	case "vision":
		supported, raw, err := ai.TestVision(r.Context(), provider)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error(), "visionSupported": false})
			return
		}
		if scope == "global" || st.Override { // result belongs to the tested provider
			st.VisionTested = &supported
			_ = s.saveAI(r, scope, t, st)
		}
		writeJSON(w, 200, map[string]any{"ok": true, "visionSupported": supported, "raw": raw})
	default:
		res, err := ai.TestText(r.Context(), provider, test, test.Hints)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "result": res})
	}
}

func withDefaultsForTest(s ai.Settings) ai.Settings {
	if s.Provider == "" {
		s.Provider = "anthropic"
	}
	return s
}

// adminEditQuestion: GET /api/admin/questions/{id}/edit – an own question for the staff editor (the player's editor):
// {question (with subject), options (names/photos from the creator's view), image, creator}.
func (s *Server) adminEditQuestion(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	q, opts, creator, err := s.Engine.StaffEditableQuestion(r.Context(), t.ID, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var subjects map[uuid.UUID]*questionSubject
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		subjects, e = s.subjectsOf(r.Context(), tx, t, q.CreatorID, []store.Question{q})
		return e
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	resp := map[string]any{"question": myQuestion{Question: q, Subject: subjects[q.ID]}, "options": opts, "creator": creator}
	if q.ImageKey != nil {
		resp["image"] = *q.ImageKey
	}
	writeJSON(w, 200, resp)
}

// adminUpdateQuestion: PUT /api/admin/questions/{id} – staff correct a player's own question (texts in both languages,
// free-text answers, wrong persons/departments, image); status and stats stay (game.StaffUpdateQuestion).
func (s *Server) adminUpdateQuestion(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var in game.StaffEditInput
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	if err := s.Engine.StaffUpdateQuestion(r.Context(), t.ID, id, in); err != nil {
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "audit: own question edited by staff", "tenant", t.ID, "question", id, "by", principal(r).UserID)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// adminDeleteQuestion: DELETE /api/admin/questions/{id} – soft delete (restorable until purgeAt).
func (s *Server) adminDeleteQuestion(w http.ResponseWriter, r *http.Request) {
	s.questionDeletedAction(w, r, "deleted", s.Engine.StaffDeleteQuestion)
}

// adminRestoreQuestion: POST /api/admin/questions/{id}/restore – a soft-deleted question comes back deactivated.
func (s *Server) adminRestoreQuestion(w http.ResponseWriter, r *http.Request) {
	s.questionDeletedAction(w, r, "restored", s.Engine.StaffRestoreQuestion)
}

func (s *Server) questionDeletedAction(w http.ResponseWriter, r *http.Request, what string,
	fn func(ctx context.Context, tenantID, id uuid.UUID) error) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	if err := fn(r.Context(), t.ID, id); err != nil {
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "audit: question "+what+" by staff", "tenant", t.ID, "question", id, "by", principal(r).UserID,
		"critical", what == "deleted")
	writeJSON(w, 200, map[string]any{"ok": true, "purgeAt": store.PurgeAt(time.Now())})
}
