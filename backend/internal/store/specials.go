package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// SpecialTemplate: count/commonality question type of a tenant (answer is computed server-side).
type SpecialTemplate struct {
	ID        uuid.UUID `db:"id" json:"id"`
	TenantID  uuid.UUID `db:"tenant_id" json:"-"`
	Kind      string    `db:"kind" json:"kind"`            // count | most | total
	Field     string    `db:"field" json:"field"`          // given_name | surname | surname_initial | department | location | job_title
	Op        string    `db:"op" json:"op"`                // equals | startsWith | endsWith | contains
	ValueMode string    `db:"value_mode" json:"valueMode"` // sample | fixed
	Value     string    `db:"value" json:"value"`
	MinCount  int       `db:"min_count" json:"minCount"`
	MinLevel  int       `db:"min_level" json:"minLevel"`
	TextDe    string    `db:"text_de" json:"textDe"`
	TextEn    string    `db:"text_en" json:"textEn"`
	Source    string    `db:"source" json:"source"` // builtin | ai | admin
	Enabled   bool      `db:"enabled" json:"enabled"`
	CreatedAt time.Time `db:"created_at" json:"createdAt"`
}

const specialCols = `id, tenant_id, kind, field, op, value_mode, value, min_count, min_level, text_de, text_en, source, enabled, created_at`

func ListSpecials(ctx context.Context, q Q, onlyEnabled bool) ([]SpecialTemplate, error) {
	rows, _ := q.Query(ctx, `SELECT `+specialCols+` FROM special_templates WHERE ($1 = false OR enabled)
		ORDER BY source, created_at`, onlyEnabled)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[SpecialTemplate])
}

func GetSpecial(ctx context.Context, q Q, id uuid.UUID) (SpecialTemplate, error) {
	rows, _ := q.Query(ctx, `SELECT `+specialCols+` FROM special_templates WHERE id=$1`, id)
	t, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByNameLax[SpecialTemplate])
	return t, notFound(err)
}

func InsertSpecial(ctx context.Context, q Q, t SpecialTemplate) (uuid.UUID, error) {
	var id uuid.UUID
	err := q.QueryRow(ctx, `INSERT INTO special_templates (tenant_id, kind, field, op, value_mode, value, min_count, min_level,
		text_de, text_en, source, enabled) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING id`,
		t.TenantID, t.Kind, t.Field, t.Op, t.ValueMode, t.Value, t.MinCount, t.MinLevel, t.TextDe, t.TextEn, t.Source, t.Enabled).Scan(&id)
	return id, err
}

func SetSpecialEnabled(ctx context.Context, q Q, id uuid.UUID, enabled bool) error {
	_, err := q.Exec(ctx, `UPDATE special_templates SET enabled=$2 WHERE id=$1`, id, enabled)
	return err
}

func DeleteSpecial(ctx context.Context, q Q, id uuid.UUID) error {
	_, err := q.Exec(ctx, `DELETE FROM special_templates WHERE id=$1`, id)
	return err
}

// DeleteSpecialsBySource removes e.g. all AI suggestions before a regeneration.
func DeleteSpecialsBySource(ctx context.Context, q Q, source string) error {
	_, err := q.Exec(ctx, `DELETE FROM special_templates WHERE source=$1`, source)
	return err
}

func CountSpecials(ctx context.Context, q Q) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(*) FROM special_templates`).Scan(&n)
	return n, err
}

func SetSpecialHash(ctx context.Context, q Q, tenantID uuid.UUID, hash string) error {
	_, err := q.Exec(ctx, `UPDATE tenants SET special_hash=$2, special_generated_at=now() WHERE id=$1`, tenantID, hash)
	return err
}

func GetSpecialHash(ctx context.Context, q Q, tenantID uuid.UUID) (string, *time.Time, error) {
	var h *string
	var at *time.Time
	err := q.QueryRow(ctx, `SELECT special_hash, special_generated_at FROM tenants WHERE id=$1`, tenantID).Scan(&h, &at)
	if h == nil {
		return "", at, err
	}
	return *h, at, err
}

// TemplateStats: overall stats per question type (across all subjects).
type TemplateStats struct {
	Template string `db:"template" json:"template"`
	Subjects int    `db:"subjects" json:"subjects"`
	Plays    int    `db:"plays" json:"plays"`
	Correct  int    `db:"correct" json:"correct"`
	Skips    int    `db:"skips" json:"skips"`
	Disabled int    `db:"disabled" json:"disabled"`
}

func AutogenTemplateStats(ctx context.Context, q Q) (map[string]TemplateStats, error) {
	rows, _ := q.Query(ctx, `SELECT template, count(*)::int AS subjects, sum(plays)::int AS plays, sum(correct)::int AS correct,
		sum(skips)::int AS skips, count(*) FILTER (WHERE disabled)::int AS disabled FROM autogen_stats GROUP BY template`)
	list, err := pgx.CollectRows(rows, pgx.RowToStructByNameLax[TemplateStats])
	if err != nil {
		return nil, err
	}
	out := map[string]TemplateStats{}
	for _, s := range list {
		out[s.Template] = s
	}
	return out, nil
}

// ---- Invitations of colleagues ----

func GetOrCreateReferralCode(ctx context.Context, q Q, userID, tenantID uuid.UUID, newCode func() string) (string, error) {
	var code string
	err := q.QueryRow(ctx, `SELECT code FROM referral_codes WHERE user_id=$1`, userID).Scan(&code)
	if err == nil {
		return code, nil
	}
	if err != pgx.ErrNoRows {
		return "", err
	}
	for i := 0; i < 5; i++ {
		code = newCode()
		tag, err := q.Exec(ctx, `INSERT INTO referral_codes (user_id, tenant_id, code) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`,
			userID, tenantID, code)
		if err != nil {
			return "", err
		}
		if tag.RowsAffected() == 1 {
			return code, nil
		}
		// conflict on user_id (a parallel call already created it) → take the existing code
		if err := q.QueryRow(ctx, `SELECT code FROM referral_codes WHERE user_id=$1`, userID).Scan(&code); err == nil {
			return code, nil
		} else if err != pgx.ErrNoRows {
			return "", err
		}
	}
	return "", pgx.ErrNoRows
}

// ReferrerByCode: due to RLS only findable within the current tenant.
func ReferrerByCode(ctx context.Context, q Q, code string) (uuid.UUID, error) {
	var id uuid.UUID
	err := q.QueryRow(ctx, `SELECT user_id FROM referral_codes WHERE code=$1`, code).Scan(&id)
	return id, notFound(err)
}

func CreateReferral(ctx context.Context, q Q, tenantID, inviter, invitee uuid.UUID, points int) (bool, error) {
	tag, err := q.Exec(ctx, `INSERT INTO referrals (tenant_id, inviter_id, invitee_id, points) VALUES ($1,$2,$3,$4)
		ON CONFLICT (invitee_id) DO NOTHING`, tenantID, inviter, invitee, points)
	return tag.RowsAffected() == 1, err
}

// InviterOf: the login whose invite link the user signed up with (uuid.Nil if none).
func InviterOf(ctx context.Context, q Q, invitee uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	err := q.QueryRow(ctx, `SELECT inviter_id FROM referrals WHERE invitee_id=$1 AND inviter_id<>$1`, invitee).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, nil
	}
	return id, err
}

type ReferralRow struct {
	UserID     uuid.UUID `db:"user_id" json:"userId"`
	Name       string    `db:"display_name" json:"name"`
	Department *string   `db:"department_name" json:"department"`
	PhotoKey   *string   `db:"photo_key" json:"photo"`
	Points     int       `db:"points" json:"points"`
	CreatedAt  time.Time `db:"created_at" json:"createdAt"`
}

func ListReferrals(ctx context.Context, q Q, inviter uuid.UUID) ([]ReferralRow, error) {
	rows, _ := q.Query(ctx, `SELECT u.id AS user_id, u.display_name, d.name AS department_name,
		CASE WHEN u.user_opt_out OR u.admin_opt_out THEN NULL ELSE u.photo_key END AS photo_key, r.points, r.created_at
		FROM referrals r JOIN users u ON u.id=r.invitee_id LEFT JOIN departments d ON d.id=u.department_id
		WHERE r.inviter_id=$1 ORDER BY r.created_at DESC`, inviter)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[ReferralRow])
}

// MarkFirstLogin sets first_login_at and reports whether it was the first login.
func MarkFirstLogin(ctx context.Context, q Q, userID uuid.UUID) (bool, error) {
	tag, err := q.Exec(ctx, `UPDATE users SET first_login_at=now() WHERE id=$1 AND first_login_at IS NULL`, userID)
	return tag.RowsAffected() == 1, err
}

// ---- Tenant-wide invite link (admins) ----

// TenantInviteCode: the tenant's admin invite code (RLS), "" if none.
func TenantInviteCode(ctx context.Context, q Q) (string, error) {
	var code string
	err := q.QueryRow(ctx, `SELECT code FROM tenant_invite_codes`).Scan(&code)
	if err == pgx.ErrNoRows {
		return "", nil
	}
	return code, err
}

// SetTenantInviteCode creates or replaces (revokes the old one) the tenant's admin invite code.
func SetTenantInviteCode(ctx context.Context, q Q, tenantID uuid.UUID, code string, by uuid.UUID) error {
	_, err := q.Exec(ctx, `INSERT INTO tenant_invite_codes (tenant_id, code, created_by) VALUES ($1,$2,$3)
		ON CONFLICT (tenant_id) DO UPDATE SET code=EXCLUDED.code, created_by=EXCLUDED.created_by, created_at=now()`, tenantID, code, by)
	return err
}

// DeleteTenantInviteCode revokes the tenant's admin invite code.
func DeleteTenantInviteCode(ctx context.Context, q Q) error {
	_, err := q.Exec(ctx, `DELETE FROM tenant_invite_codes`)
	return err
}

// IsTenantInviteCode: code is the current admin invite code of the tenant (RLS: only the current tenant).
func IsTenantInviteCode(ctx context.Context, q Q, code string) bool {
	if code == "" {
		return false
	}
	var ok bool
	_ = q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tenant_invite_codes WHERE code=$1)`, code).Scan(&ok)
	return ok
}
