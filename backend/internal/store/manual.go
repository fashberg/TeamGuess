package store

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Tenants without Entra (authMode "manual"): profile master data from XLSX import, self-service or admin maintenance.

// Profile: the maintainable master data of a person.
type Profile struct {
	GivenName    string
	Surname      string
	JobTitle     string
	Departments  []string // already split (directory.SplitDepartments), primary first
	Location     string
	HireDate     *time.Time
	ManagerID    *uuid.UUID
	SetManager   bool        // false: leave the manager unchanged
	DepartmentID *uuid.UUID  // optionally already resolved (import), otherwise from Departments
	ExtraDeptIDs []uuid.UUID // together with DepartmentID
	Source       string      // imported snapshot source: "xlsx" (import) | "" = "manual" (self/admin edit)
}

// NoEmailDomain: people an admin adds without an email address get a synthetic, non-routable placeholder
// (RFC 2606 ".invalid", like GuestEmailDomain) because users.email is NOT NULL + unique per tenant. It is never
// shown or mailed and can't be used to sign in; entering a real address later replaces it.
const NoEmailDomain = "noemail.invalid"

// PlaceholderEmail returns a fresh unique no-email placeholder address.
func PlaceholderEmail() string { return "nomail-" + uuid.NewString() + "@" + NoEmailDomain }

// HasMailbox: a real, mailable address (not a guest or no-email placeholder).
func HasMailbox(email string) bool {
	return strings.Contains(email, "@") && !strings.HasSuffix(strings.ToLower(strings.TrimSpace(email)), ".invalid")
}

// VisibleEmail: the address for display ("" for placeholders).
func VisibleEmail(email string) string {
	if HasMailbox(email) {
		return email
	}
	return ""
}

// ProfileComplete: all required fields set (manager and start date are optional).
func (u User) ProfileComplete() bool {
	ne := func(s *string) bool { return s != nil && strings.TrimSpace(*s) != "" }
	return ne(u.GivenName) && ne(u.Surname) && ne(u.JobTitle) && ne(u.DepartmentName) && ne(u.Location)
}

// SameProfile: true if the profile is already stored like this (import stat "unchanged").
func (u User) SameProfile(p Profile) bool {
	eq := func(a *string, b string) bool { return deref(a) == b }
	sameDate := (u.HireDate == nil && p.HireDate == nil) ||
		(u.HireDate != nil && p.HireDate != nil && u.HireDate.Format("2006-01-02") == p.HireDate.Format("2006-01-02"))
	sameMgr := !p.SetManager || (u.ManagerID == nil && p.ManagerID == nil) ||
		(u.ManagerID != nil && p.ManagerID != nil && *u.ManagerID == *p.ManagerID)
	// overridden fields don't count (the import can't change them); the caller still refreshes the snapshot
	ov := func(k string) bool { _, ok := u.Overrides[k]; return ok }
	return (ov(OvGivenName) || eq(u.GivenName, p.GivenName)) && (ov(OvSurname) || eq(u.Surname, p.Surname)) &&
		(ov(OvJobTitle) || eq(u.JobTitle, p.JobTitle)) && (ov(OvDepartments) || slices.Equal(u.Departments, p.Departments)) &&
		(ov(OvLocation) || eq(u.Location, p.Location)) && (ov(OvHireDate) || sameDate) && (ov(OvManager) || sameMgr) && u.AccountEnabled
}

// SaveProfile writes the master data (department is created if needed) and enables the account.
func SaveProfile(ctx context.Context, q Q, tenantID, userID uuid.UUID, p Profile) error {
	dept, extras := p.DepartmentID, p.ExtraDeptIDs
	if dept == nil && len(p.Departments) > 0 {
		var err error
		if dept, extras, err = ResolveDepartments(ctx, q, tenantID, p.Departments, nil); err != nil {
			return err
		}
	}
	if extras == nil {
		extras = []uuid.UUID{}
	}
	display := strings.TrimSpace(p.GivenName + " " + p.Surname)
	source := p.Source
	if source == "" {
		source = "manual"
	}
	// Admin overrides win (overridden columns keep their value); the imported snapshot always takes the
	// profile values, so removing an override restores them (in manual tenants the profile is the source).
	_, err := q.Exec(ctx, `UPDATE users SET
		given_name = CASE WHEN overrides ? 'givenName' THEN given_name ELSE $2 END,
		surname = CASE WHEN overrides ? 'surname' THEN surname ELSE $3 END,
		display_name = CASE WHEN overrides ? 'displayName' THEN display_name ELSE $4 END,
		job_title = CASE WHEN overrides ? 'jobTitle' THEN job_title ELSE $5 END,
		department_id = CASE WHEN overrides ? 'departmentIds' THEN department_id ELSE $6 END,
		location = CASE WHEN overrides ? 'location' THEN location ELSE $7 END,
		hire_date = CASE WHEN overrides ? 'hireDate' THEN hire_date ELSE $8 END,
		manager_id = CASE WHEN $9 AND NOT overrides ? 'managerId' THEN $10 ELSE manager_id END,
		account_enabled = deleted_at IS NULL, -- soft-deleted accounts stay disabled until restored
		enabled_before_delete = CASE WHEN deleted_at IS NULL THEN enabled_before_delete ELSE true END,
		extra_department_ids = CASE WHEN overrides ? 'departmentIds' THEN extra_department_ids ELSE $11 END,
		imported = imported || jsonb_build_object('source', $12::text, 'givenName', $2::text, 'surname', $3::text,
			'displayName', $4::text, 'jobTitle', $5::text, 'departmentIds', $13::uuid[], 'location', $7::text, 'hireDate', $8::date)
			|| CASE WHEN $9 THEN jsonb_build_object('managerId', $10::uuid) ELSE '{}'::jsonb END,
		updated_at=now()
		WHERE id=$1`, userID, nilIfEmpty(p.GivenName), nilIfEmpty(p.Surname), display, nilIfEmpty(p.JobTitle), dept,
		nilIfEmpty(p.Location), p.HireDate, p.SetManager, p.ManagerID, extras, source, deptIDList(dept, extras))
	return err
}

// SetUserEmail changes the login email (admin correction).
func SetUserEmail(ctx context.Context, q Q, userID uuid.UUID, email string) error {
	_, err := q.Exec(ctx, `UPDATE users SET email=lower($2), updated_at=now() WHERE id=$1`, userID, email)
	return err
}

// DisableUsersExcept deactivates all accounts not in keep – never admins. Returns the IDs of the
// deactivated accounts (caller ends sessions and closes WebSockets).
func DisableUsersExcept(ctx context.Context, q Q, keep []uuid.UUID) ([]uuid.UUID, error) {
	if _, err := q.Exec(ctx, `UPDATE users SET enabled_before_delete=false
		WHERE deleted_at IS NOT NULL AND role NOT IN ('tenant_admin','super_admin') AND NOT (id = ANY($1))`, keep); err != nil {
		return nil, err
	}
	return collectIDs(q.Query(ctx, `UPDATE users SET account_enabled=false, updated_at=now()
		WHERE account_enabled AND role NOT IN ('tenant_admin','super_admin') AND NOT (id = ANY($1)) RETURNING id`, keep))
}

// CountUsersExcept: how many accounts DisableUsersExcept would deactivate (preview).
func CountUsersExcept(ctx context.Context, q Q, keepEmails []string) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(*) FROM users WHERE account_enabled AND role NOT IN ('tenant_admin','super_admin')
		AND NOT (lower(email) = ANY($1))`, keepEmails).Scan(&n)
	return n, err
}

// EmailIndex: email (lower case) → user ID of all accounts of the tenant (RLS).
func EmailIndex(ctx context.Context, q Q) (map[string]uuid.UUID, error) {
	rows, err := q.Query(ctx, `SELECT lower(email), id FROM users`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]uuid.UUID{}
	for rows.Next() {
		var e string
		var id uuid.UUID
		if err := rows.Scan(&e, &id); err != nil {
			return nil, err
		}
		out[e] = id
	}
	return out, rows.Err()
}

// ProfileOptions: existing departments, titles and locations (active accounts) for dropdowns.
func ProfileOptions(ctx context.Context, q Q) (departments, titles, locations []string, err error) {
	col := func(sql string) ([]string, error) {
		rows, _ := q.Query(ctx, sql)
		return pgx.CollectRows(rows, pgx.RowTo[string])
	}
	if departments, err = col(`SELECT DISTINCT d.name FROM departments d JOIN users u ON (u.department_id=d.id OR d.id = ANY(u.extra_department_ids))
		WHERE u.account_enabled ORDER BY 1`); err != nil {
		return
	}
	if titles, err = col(`SELECT DISTINCT job_title FROM users WHERE account_enabled AND coalesce(job_title,'') <> '' ORDER BY 1`); err != nil {
		return
	}
	locations, err = col(`SELECT DISTINCT location FROM users WHERE account_enabled AND coalesce(location,'') <> '' ORDER BY 1`)
	return
}

// ---- Credentials (sys pool) ----

// SetPasswordKeepTOTP sets the password without discarding an existing TOTP setup (reset via email, change in the
// profile). strength: the class of the new password ("" = unknown → NULL).
func SetPasswordKeepTOTP(ctx context.Context, q Q, userID uuid.UUID, hash, strength string) error {
	_, err := q.Exec(ctx, `INSERT INTO local_credentials (user_id, password_hash, password_strength) VALUES ($1,$2,nullif($3,''))
		ON CONFLICT (user_id) DO UPDATE SET password_hash=$2, password_strength=nullif($3,''), failed_attempts=0,
			locked_until=NULL, updated_at=now()`, userID, hash, strength)
	return err
}

// DisableTOTP removes the (optional) TOTP setup.
func DisableTOTP(ctx context.Context, q Q, userID uuid.UUID) error {
	_, err := q.Exec(ctx, `UPDATE local_credentials SET totp_secret_enc=NULL, totp_enabled=false, updated_at=now() WHERE user_id=$1`, userID)
	return err
}
