package store

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const tenantCols = `t.id, t.name, t.slug, t.entra_tenant_id, t.email_domains, t.graph_client_id, t.graph_client_secret_enc,
	t.ai_settings, t.settings, t.status, t.last_sync_at, t.last_sync_status, t.created_at, t.plan, t.ai_monthly_override, t.edition,
	(SELECT jsonb_build_object('version', b.version, 'manifest', b.manifest) FROM tenant_brands b WHERE b.tenant_id = t.id) AS brand`

// tenant status
const (
	TenantActive   = "active"   // active – everyone (employees become players on login)
	TenantInvite   = "invite"   // active – invitation only (trial operation); players may invite
	TenantBeta     = "beta"     // active – closed beta: only admins invite (admin invitations, tenant invite link)
	TenantInactive = "inactive" // locked (super admins only)
)

func ValidTenantStatus(s string) bool {
	return s == TenantActive || s == TenantInvite || s == TenantBeta || s == TenantInactive
}

// Open: tenant is usable (active, invitation mode or closed beta).
func (t Tenant) Open() bool {
	return t.Status == TenantActive || t.Status == TenantInvite || t.Status == TenantBeta
}

// PlayersInvite: players' personal invite links unlock new people (not in closed beta: admins only).
func (t Tenant) PlayersInvite() bool { return t.Status == TenantActive || t.Status == TenantInvite }

func ListTenants(ctx context.Context, q Q) ([]Tenant, error) {
	rows, _ := q.Query(ctx, `SELECT `+tenantCols+` FROM tenants t ORDER BY t.name`)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[Tenant])
}

func GetTenant(ctx context.Context, q Q, id uuid.UUID) (Tenant, error) {
	rows, _ := q.Query(ctx, `SELECT `+tenantCols+` FROM tenants t WHERE t.id = $1`, id)
	t, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByNameLax[Tenant])
	return t, notFound(err)
}

func GetTenantBySlug(ctx context.Context, q Q, slug string) (Tenant, error) {
	rows, _ := q.Query(ctx, `SELECT `+tenantCols+` FROM tenants t WHERE t.slug = $1`, slug)
	t, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByNameLax[Tenant])
	return t, notFound(err)
}

// FindTenantsForEmail finds tenants exclusively via the email domain. Deliberately not via known
// users: otherwise the (public) home realm discovery would reveal which addresses exist in which tenant.
func FindTenantsForEmail(ctx context.Context, q Q, email string) ([]Tenant, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	domain := email[strings.LastIndex(email, "@")+1:]
	rows, _ := q.Query(ctx, `SELECT `+tenantCols+` FROM tenants t WHERE $1 = ANY(t.email_domains) ORDER BY t.name`, domain)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[Tenant])
}

type TenantInput struct {
	Name          string         `json:"name"`
	Slug          string         `json:"slug"`
	EntraTenantID *string        `json:"entraTenantId"`
	EmailDomains  []string       `json:"emailDomains"`
	GraphClientID *string        `json:"graphClientId"`
	GraphSecret   *string        `json:"graphClientSecret"` // plain text in, stored encrypted
	Settings      TenantSettings `json:"settings"`
	Status        string         `json:"status"`
	// Plan and AIMonthlyOverride: super admin only (the handler enforces it). Plan "" on create = column
	// default ("unlimited" – the admin API passes "free" explicitly); on update "" keeps the current plan.
	Plan              string `json:"plan"`
	AIMonthlyOverride *int   `json:"aiMonthlyOverride"`
	// Edition: company | family – written on create only (immutable, the admin handler rejects changes)
	Edition     string          `json:"edition"`
	PlanSent    bool            `json:"-"` // request contained "plan" (form with plan fields → override is authoritative)
	SettingsRaw json.RawMessage `json:"-"` // sent settings in the original (for partial updates)
}

// UnmarshalJSON keeps the sent settings raw so that an update only changes the fields sent
// (otherwise e.g. import rules would be lost if the form doesn't know them).
func (t *TenantInput) UnmarshalJSON(b []byte) error {
	type plain TenantInput
	var a struct {
		plain
		Settings json.RawMessage `json:"settings"`
	}
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	var keys map[string]json.RawMessage
	_ = json.Unmarshal(b, &keys)
	_, planSent := keys["plan"]
	*t = TenantInput(a.plain)
	t.SettingsRaw = a.Settings
	t.PlanSent = planSent
	if len(a.Settings) > 0 && string(a.Settings) != "null" {
		return json.Unmarshal(a.Settings, &t.Settings)
	}
	return nil
}

// MergeSettings overlays the sent settings onto the existing ones; missing fields are kept.
func (t TenantInput) MergeSettings(cur TenantSettings) (TenantSettings, error) {
	if len(t.SettingsRaw) == 0 || string(t.SettingsRaw) == "null" {
		return cur, nil
	}
	// json.Unmarshal reuses a slice's backing array – copy it so the caller's current settings stay untouched
	cur.AllowedSkins = slices.Clone(cur.AllowedSkins)
	// … and into the value a pointer points to (the caller compares old and new settings, e.g. learnTrainer)
	cur.DailyQuestionLimit = clonePtr(cur.DailyQuestionLimit)
	cur.DailyLimitHours = clonePtr(cur.DailyLimitHours)
	cur.LearnTrainer = clonePtr(cur.LearnTrainer)
	cur.FamilyVisibility = clonePtr(cur.FamilyVisibility)
	err := json.Unmarshal(t.SettingsRaw, &cur)
	return cur, err
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func normalizeDomains(in []string) []string {
	out := []string{}
	for _, d := range in {
		if d = strings.ToLower(strings.TrimSpace(d)); d != "" {
			out = append(out, d)
		}
	}
	return out
}

func emptyToNil(s *string) *string {
	if s == nil || strings.TrimSpace(*s) == "" {
		return nil
	}
	v := strings.TrimSpace(*s)
	return &v
}

func CreateTenant(ctx context.Context, q Q, in TenantInput, secretEnc *string) (Tenant, error) {
	if in.Status == "" {
		in.Status = "active"
	}
	if in.Edition == "" {
		in.Edition = EditionCompany
	}
	var id uuid.UUID
	err := q.QueryRow(ctx, `INSERT INTO tenants (name, slug, entra_tenant_id, email_domains, graph_client_id,
		graph_client_secret_enc, settings, status, plan, ai_monthly_override, edition)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,COALESCE(NULLIF($9,''),'unlimited'),$10,$11) RETURNING id`,
		in.Name, strings.ToLower(in.Slug), emptyToNil(in.EntraTenantID), normalizeDomains(in.EmailDomains),
		emptyToNil(in.GraphClientID), secretEnc, in.Settings, in.Status, in.Plan, in.AIMonthlyOverride, in.Edition).Scan(&id)
	if err != nil {
		return Tenant{}, err
	}
	return GetTenant(ctx, q, id)
}

// UpdateTenant updates master data; secretEnc == nil leaves the stored secret unchanged, Plan "" the plan.
// AIMonthlyOverride is always written (nil = plan default) – callers pass the current value to keep it.
func UpdateTenant(ctx context.Context, q Q, id uuid.UUID, in TenantInput, secretEnc *string) (Tenant, error) {
	_, err := q.Exec(ctx, `UPDATE tenants SET name=$2, slug=$3, entra_tenant_id=$4, email_domains=$5,
		graph_client_id=$6, graph_client_secret_enc=COALESCE($7, graph_client_secret_enc), settings=$8, status=$9,
		plan=COALESCE(NULLIF($10,''), plan), ai_monthly_override=$11
		WHERE id=$1`, id, in.Name, strings.ToLower(in.Slug), emptyToNil(in.EntraTenantID),
		normalizeDomains(in.EmailDomains), emptyToNil(in.GraphClientID), secretEnc, in.Settings, in.Status,
		in.Plan, in.AIMonthlyOverride)
	if err != nil {
		return Tenant{}, err
	}
	return GetTenant(ctx, q, id)
}

func SetTenantAISettings(ctx context.Context, q Q, id uuid.UUID, raw json.RawMessage) error {
	_, err := q.Exec(ctx, `UPDATE tenants SET ai_settings=$2 WHERE id=$1`, id, raw)
	return err
}

func SetSyncStatus(ctx context.Context, q Q, id uuid.UUID, status string) error {
	_, err := q.Exec(ctx, `UPDATE tenants SET last_sync_at=now(), last_sync_status=$2 WHERE id=$1`, id, status)
	return err
}

// SetTenantSettingsKeys sets individual keys in tenants.settings (other settings are kept).
func SetTenantSettingsKeys(ctx context.Context, q Q, id uuid.UUID, kv map[string]any) error {
	raw, err := json.Marshal(kv)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `UPDATE tenants SET settings = coalesce(settings, '{}'::jsonb) || $2::jsonb WHERE id=$1`, id, raw)
	return err
}

func GetPlatformSetting(ctx context.Context, q Q, key string) (json.RawMessage, error) {
	var raw json.RawMessage
	err := q.QueryRow(ctx, `SELECT value FROM platform_settings WHERE key=$1`, key).Scan(&raw)
	return raw, notFound(err)
}

func SetPlatformSetting(ctx context.Context, q Q, key string, value json.RawMessage) error {
	_, err := q.Exec(ctx, `INSERT INTO platform_settings (key, value) VALUES ($1,$2)
		ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=now()`, key, value)
	return err
}

type TenantCounts struct {
	TenantID      uuid.UUID `db:"tenant_id" json:"tenantId"`
	Users         int       `db:"users" json:"users"`
	ActiveUsers   int       `db:"active_users" json:"activeUsers"`
	Questions     int       `db:"questions" json:"questions"`
	ActiveQs      int       `db:"active_questions" json:"activeQuestions"`
	PendingReview int       `db:"pending_review" json:"pendingReview"`
	OpenReports   int       `db:"open_reports" json:"openReports"`         // questions with open reports
	OpenFlags     int       `db:"open_flags" json:"openFlags"`             // people with open bot-detection anomalies
	OpenSuggest   int       `db:"open_suggestions" json:"openSuggestions"` // company question suggestions waiting for review
	FamilyPending int       `db:"family_pending" json:"familyPending"`     // family moderation queue (persons + relations, see FamilyModerationPending)
}

func ListTenantCounts(ctx context.Context, q Q) ([]TenantCounts, error) {
	rows, _ := q.Query(ctx, tenantCountsSQL)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[TenantCounts])
}

// StaffTodos: open to-dos of one tenant for its staff (moderation, reports, anomalies, suggestions, family queue) –
// the same sum as the admin header badge.
func StaffTodos(ctx context.Context, q Q, tenantID uuid.UUID) (int, error) {
	rows, _ := q.Query(ctx, tenantCountsSQL+` WHERE t.id = $1`, tenantID)
	c, err := pgx.CollectOneRow(rows, pgx.RowToStructByNameLax[TenantCounts])
	if err != nil {
		return 0, notFound(err)
	}
	return c.PendingReview + c.OpenReports + c.OpenFlags + c.OpenSuggest + c.FamilyPending, nil
}

const tenantCountsSQL = `SELECT t.id AS tenant_id,
		(SELECT count(*) FROM users u WHERE u.tenant_id=t.id AND u.account_enabled) AS users,
		(SELECT count(*) FROM users u WHERE u.tenant_id=t.id AND u.last_active_at > now() - interval '30 days') AS active_users,
		(SELECT count(*) FROM questions x WHERE x.tenant_id=t.id) AS questions,
		(SELECT count(*) FROM questions x WHERE x.tenant_id=t.id AND x.status='active') AS active_questions,
		(SELECT count(*) FROM questions x WHERE x.tenant_id=t.id AND (x.status='review'
			OR (x.status='pending' AND x.status_reason='ai_quota'))) AS pending_review,
		(SELECT count(DISTINCT r.question_key) FROM question_reports r WHERE r.tenant_id=t.id AND r.status='open') AS open_reports,
		(SELECT count(DISTINCT f.user_id) FROM player_flags f WHERE f.tenant_id=t.id AND f.resolved_at IS NULL) AS open_flags,
		(SELECT count(*) FROM questions x WHERE x.tenant_id=t.id AND x.suggestion_status='pending' AND x.status <> 'deleted') AS open_suggestions,
		(SELECT count(*) FROM family_persons fp WHERE fp.tenant_id=t.id AND ` + familyPersonPending + `)
			+ (SELECT count(*) FROM family_relations WHERE family_relations.tenant_id=t.id AND ` + familyRelationPending + `) AS family_pending
		FROM tenants t`
