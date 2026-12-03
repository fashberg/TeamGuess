package store

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ---- Admin overrides of directory data ----
//
// users.overrides holds field → value pairs set by admins; they win over every source (Graph/Entra sync,
// XLSX import, self-edit in manual tenants). users.imported is the snapshot of the last values the source
// delivered. The effective columns (display_name, hire_date, …) always hold the value in use: the source
// writers (UpsertDirectoryUser, SaveProfile, SetManager, SetPhotoKey, SetUserDepartments) leave overridden
// columns untouched and only refresh the snapshot; SetOverrides writes the override values into the columns
// and restores the snapshot values of overrides that were removed.

// override keys (JSON keys in users.overrides / users.imported)
const (
	OvDisplayName = "displayName"
	OvGivenName   = "givenName"
	OvSurname     = "surname"
	OvDepartments = "departmentIds" // uuid array, primary first
	OvJobTitle    = "jobTitle"
	OvManager     = "managerId"
	OvLocation    = "location"
	OvHireDate    = "hireDate" // YYYY-MM-DD
	OvShortCode   = "shortCode"
	OvPhoto       = "photoKey"
)

// OverrideKeys: all keys that can be overridden (photo via SetPhotoOverride).
var OverrideKeys = []string{OvDisplayName, OvGivenName, OvSurname, OvDepartments, OvJobTitle, OvManager, OvLocation,
	OvHireDate, OvShortCode, OvPhoto}

// snapshotSQL: the effective values of a user row u as an imported snapshot (same keys).
const snapshotSQL = `jsonb_build_object('displayName', u.display_name, 'givenName', u.given_name, 'surname', u.surname,
	'departmentIds', CASE WHEN u.department_id IS NULL THEN '[]'::jsonb ELSE to_jsonb(ARRAY[u.department_id] || u.extra_department_ids) END,
	'jobTitle', u.job_title, 'managerId', u.manager_id, 'location', u.location, 'hireDate', u.hire_date, 'photoKey', u.photo_key)`

// applySQL sets the effective columns from the keys present in $2 (jsonb); absent keys stay unchanged.
// References to deleted managers/departments are dropped instead of violating foreign keys.
const applySQL = `display_name = CASE WHEN $2::jsonb ? 'displayName' THEN coalesce(nullif($2::jsonb->>'displayName', ''), display_name) ELSE display_name END,
	given_name = CASE WHEN $2::jsonb ? 'givenName' THEN $2::jsonb->>'givenName' ELSE given_name END,
	surname = CASE WHEN $2::jsonb ? 'surname' THEN $2::jsonb->>'surname' ELSE surname END,
	job_title = CASE WHEN $2::jsonb ? 'jobTitle' THEN $2::jsonb->>'jobTitle' ELSE job_title END,
	location = CASE WHEN $2::jsonb ? 'location' THEN $2::jsonb->>'location' ELSE location END,
	hire_date = CASE WHEN $2::jsonb ? 'hireDate' THEN ($2::jsonb->>'hireDate')::date ELSE hire_date END,
	manager_id = CASE WHEN $2::jsonb ? 'managerId' THEN (SELECT m.id FROM users m WHERE m.id = ($2::jsonb->>'managerId')::uuid) ELSE manager_id END,
	department_id = CASE WHEN $2::jsonb ? 'departmentIds'
		THEN (SELECT d.id FROM departments d WHERE d.id = ($2::jsonb->'departmentIds'->>0)::uuid) ELSE department_id END,
	extra_department_ids = CASE WHEN $2::jsonb ? 'departmentIds'
		THEN coalesce((SELECT array_agg(d.id ORDER BY x.n) FROM jsonb_array_elements_text($2::jsonb->'departmentIds') WITH ORDINALITY x(v, n)
			JOIN departments d ON d.id = x.v::uuid WHERE x.n > 1), '{}') ELSE extra_department_ids END,
	photo_key = CASE WHEN $2::jsonb ? 'photoKey' THEN $2::jsonb->>'photoKey' ELSE photo_key END`

// SetOverrides replaces a person's overrides with ov (keys of OverrideKeys; values already validated: strings,
// nil, []uuid.UUID for departments) – the caller passes the complete set, incl. a photo override to keep.
// Newly overridden fields first snapshot their current (source) value; removed overrides restore it.
func SetOverrides(ctx context.Context, q Q, userID uuid.UUID, ov map[string]any) error {
	var oldOv, imported map[string]json.RawMessage
	// 1. snapshot: fields not overridden so far take their effective (= source) value
	err := q.QueryRow(ctx, `UPDATE users u SET imported = u.imported || (`+snapshotSQL+` - ARRAY(SELECT jsonb_object_keys(u.overrides)))
		WHERE u.id=$1 RETURNING u.overrides, u.imported`, userID).Scan(&oldOv, &imported)
	if err != nil {
		return notFound(err)
	}
	next := map[string]any{}
	for k, v := range ov {
		next[k] = v
	}
	// the age group is set only in the gender review (SetAgeOverride), never in this dialog → keep it
	if _, has := next[OvAge]; !has {
		if v, ok := oldOv[OvAge]; ok {
			next[OvAge] = v
		}
	}
	// 2. effective values: overrides plus the snapshot values of removed overrides
	eff := map[string]any{}
	for k := range oldOv {
		if _, still := next[k]; !still {
			if v, ok := imported[k]; ok {
				eff[k] = v
			}
		}
	}
	for k, v := range next {
		eff[k] = v
	}
	nextJSON, err := json.Marshal(next)
	if err != nil {
		return err
	}
	effJSON, err := json.Marshal(eff)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `UPDATE users SET `+applySQL+`, overrides=$3::jsonb, updated_at=now() WHERE id=$1`, userID, effJSON, nextJSON)
	return err
}

// UserOverrides returns the current overrides (raw JSON per key).
func UserOverrides(ctx context.Context, q Q, userID uuid.UUID) (map[string]json.RawMessage, error) {
	var ov map[string]json.RawMessage
	err := q.QueryRow(ctx, `SELECT overrides FROM users WHERE id=$1`, userID).Scan(&ov)
	return ov, notFound(err)
}

// OverrideString: value of a string override (nil = not overridden or overridden to empty).
func OverrideString(ov map[string]json.RawMessage, key string) (string, bool) {
	raw, ok := ov[key]
	if !ok {
		return "", false
	}
	var s *string
	_ = json.Unmarshal(raw, &s)
	if s == nil {
		return "", true
	}
	return *s, true
}

// SourcePhotoKey: the photo delivered by the source (own upload/Graph) – differs from PhotoKey when an admin
// overrode the photo. Own uploads replace (and delete) this one, never the override photo.
func (u User) SourcePhotoKey() *string {
	if _, ok := u.Overrides[OvPhoto]; !ok {
		return u.PhotoKey
	}
	s, _ := OverrideString(u.Imported, OvPhoto)
	if s == "" {
		return nil
	}
	return &s
}

// CodeSource: input for the short code – the overridden short code if set, otherwise the UPN.
func (u User) CodeSource() *string {
	if s, ok := OverrideString(u.Overrides, OvShortCode); ok {
		return &s
	}
	return u.UPN
}

// ---- User data view (admin) ----

// UserDataRow: all data fields of a person for the admin user data list.
type UserDataRow struct {
	ID                uuid.UUID                  `db:"id"`
	EntraOID          *string                    `db:"entra_oid"`
	Email             string                     `db:"email"`
	UPN               *string                    `db:"upn"`
	DisplayName       string                     `db:"display_name"`
	GivenName         *string                    `db:"given_name"`
	Surname           *string                    `db:"surname"`
	Departments       []string                   `db:"department_names"`
	JobTitle          *string                    `db:"job_title"`
	ManagerID         *uuid.UUID                 `db:"manager_id"`
	ManagerName       *string                    `db:"manager_name"`
	Location          *string                    `db:"location"`
	HireDate          *time.Time                 `db:"hire_date"`
	PhotoKey          *string                    `db:"photo_key"`
	Role              string                     `db:"role"`
	AccountEnabled    bool                       `db:"account_enabled"`
	UserOptOut        bool                       `db:"user_opt_out"`
	AdminOptOut       bool                       `db:"admin_opt_out"`
	LeaderboardHidden bool                       `db:"leaderboard_hidden"`
	LastActiveAt      *time.Time                 `db:"last_active_at"`
	CreatedAt         time.Time                  `db:"created_at"`
	Overrides         map[string]json.RawMessage `db:"overrides"`
	Imported          map[string]json.RawMessage `db:"imported"`
	GenderInferred    *string                    `db:"gender_inferred"`
	GenderKey         *string                    `db:"gender_key"`
	PhotoTraits       *PhotoTraits               `db:"photo_traits"`
}

// Gender: effective gender with its source (admin views).
func (r UserDataRow) Gender() GenderInfo {
	return GenderOf(r.Overrides, r.GenderInferred, r.GenderKey, r.GivenName, r.DisplayName, r.PhotoTraits.ConfidentGender())
}

// Source: where the person's data comes from – entra | seed | xlsx | manual.
func (r UserDataRow) Source() string {
	if s, ok := OverrideString(r.Imported, "source"); ok && s != "" {
		return s
	}
	if r.EntraOID != nil {
		if strings.HasPrefix(*r.EntraOID, "seed") || strings.HasPrefix(*r.EntraOID, DemoDirectoryOIDPrefix) {
			return "seed"
		}
		return "entra"
	}
	return "manual"
}

// ListUserData: all people of the tenant (RLS) with all data fields, alphabetically.
func ListUserData(ctx context.Context, q Q) ([]UserDataRow, error) {
	rows, _ := q.Query(ctx, `SELECT u.id, u.entra_oid, u.email, u.upn, u.display_name, u.given_name, u.surname,
		`+departmentNamesSQL+` AS department_names, u.job_title, u.manager_id, m.display_name AS manager_name, u.location,
		u.hire_date, u.photo_key, u.role, u.account_enabled, u.user_opt_out, u.admin_opt_out, u.leaderboard_hidden,
		u.last_active_at, u.created_at, u.overrides, u.imported, u.gender_inferred, u.gender_key, pt.traits AS photo_traits
		FROM users u
		LEFT JOIN departments d ON d.id = u.department_id
		LEFT JOIN users m ON m.id = u.manager_id
		LEFT JOIN photo_traits pt ON pt.subject_id = u.id
		WHERE u.deleted_at IS NULL -- soft-deleted people only appear in Admin → Users → Deleted
		ORDER BY lower(u.display_name), u.id`)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[UserDataRow])
}

// GetUserData: one person (RLS) with all data fields.
func GetUserData(ctx context.Context, q Q, id uuid.UUID) (UserDataRow, error) {
	rows, _ := q.Query(ctx, `SELECT u.id, u.entra_oid, u.email, u.upn, u.display_name, u.given_name, u.surname,
		`+departmentNamesSQL+` AS department_names, u.job_title, u.manager_id, m.display_name AS manager_name, u.location,
		u.hire_date, u.photo_key, u.role, u.account_enabled, u.user_opt_out, u.admin_opt_out, u.leaderboard_hidden,
		u.last_active_at, u.created_at, u.overrides, u.imported, u.gender_inferred, u.gender_key, pt.traits AS photo_traits
		FROM users u
		LEFT JOIN departments d ON d.id = u.department_id
		LEFT JOIN users m ON m.id = u.manager_id
		LEFT JOIN photo_traits pt ON pt.subject_id = u.id
		WHERE u.id = $1`, id)
	r, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByNameLax[UserDataRow])
	return r, notFound(err)
}

// DepartmentNames resolves department IDs to names (unknown IDs are skipped, order kept).
func DepartmentNames(ctx context.Context, q Q, ids []uuid.UUID) ([]string, error) {
	if len(ids) == 0 {
		return []string{}, nil
	}
	rows, _ := q.Query(ctx, `SELECT d.name FROM unnest($1::uuid[]) WITH ORDINALITY x(id, n) JOIN departments d ON d.id = x.id ORDER BY x.n`, ids)
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// UserName: display name of a person (RLS), "" if unknown.
func UserName(ctx context.Context, q Q, id uuid.UUID) string {
	var n string
	_ = q.QueryRow(ctx, `SELECT display_name FROM users WHERE id=$1`, id).Scan(&n)
	return n
}
