package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/directory"
)

// departmentNamesSQL: all department names of a person (u, primary d), primary first, then the others in order.
const departmentNamesSQL = `(CASE WHEN d.name IS NULL THEN '{}'::text[] ELSE ARRAY[d.name] END) ||
	coalesce((SELECT array_agg(xd.name ORDER BY x.n) FROM unnest(u.extra_department_ids) WITH ORDINALITY x(id, n)
		JOIN departments xd ON xd.id = x.id), '{}'::text[])`

const userSelect = `SELECT u.id, u.tenant_id, u.entra_oid, u.email, u.display_name, u.given_name, u.surname,
	u.department_id, d.name AS department_name, u.extra_department_ids, ` + departmentNamesSQL + ` AS department_names, u.job_title, u.manager_id, m.display_name AS manager_name,
	u.photo_key, u.upn, u.location, u.groups, u.hire_date, u.account_enabled, u.role, u.user_opt_out,
	u.admin_opt_out, u.leaderboard_hidden, u.guest, u.last_active_at, u.created_at, u.overrides, u.imported,
	u.deleted_at, u.deleted_by, u.enabled_before_delete
	FROM users u
	LEFT JOIN departments d ON d.id = u.department_id
	LEFT JOIN users m ON m.id = u.manager_id`

// PeopleByGroup lists active colleagues (without opt-out) of a department (primary or additional) or a location.
func PeopleByGroup(ctx context.Context, q Q, department, location string) ([]User, error) {
	rows, _ := q.Query(ctx, userSelect+` WHERE u.account_enabled AND NOT u.user_opt_out AND NOT u.admin_opt_out AND NOT u.guest
		AND ($1 = '' OR d.name = $1 OR EXISTS (SELECT 1 FROM departments xd
			WHERE xd.name = $1 AND xd.id = ANY(u.extra_department_ids)))
		AND ($2 = '' OR u.location = $2)
		ORDER BY u.display_name LIMIT 500`, department, location)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[User])
}

func GetUser(ctx context.Context, q Q, id uuid.UUID) (User, error) {
	rows, _ := q.Query(ctx, userSelect+` WHERE u.id = $1`, id)
	u, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByNameLax[User])
	return u, notFound(err)
}

func GetUserByOID(ctx context.Context, q Q, tenantID uuid.UUID, oid string) (User, error) {
	rows, _ := q.Query(ctx, userSelect+` WHERE u.tenant_id = $1 AND u.entra_oid = $2`, tenantID, oid)
	u, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByNameLax[User])
	return u, notFound(err)
}

func GetUserByEmail(ctx context.Context, q Q, tenantID uuid.UUID, email string) (User, error) {
	rows, _ := q.Query(ctx, userSelect+` WHERE u.tenant_id = $1 AND (lower(u.email) = lower($2) OR lower(coalesce(u.upn,'')) = lower($2))`, tenantID, email)
	u, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByNameLax[User])
	return u, notFound(err)
}

// roles
const (
	RoleEmployee    = "employee"  // employee (default from the directory, not playing yet)
	RolePlayer      = "player"    // player
	RoleModerator   = "moderator" // player + question/company question moderation in the admin area
	RoleTenantAdmin = "tenant_admin"
	RoleSuperAdmin  = "super_admin"
)

// IsAdminRole: tenant_admin or super_admin.
func IsAdminRole(role string) bool { return role == RoleTenantAdmin || role == RoleSuperAdmin }

// StaffUserRoles: the enabled moderators, tenant admins and super admins of a tenant (user id → role).
func StaffUserRoles(ctx context.Context, q Q, tenantID uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := q.Query(ctx, `SELECT id, role FROM users WHERE tenant_id=$1 AND role IN ('moderator', 'tenant_admin', 'super_admin')
		AND account_enabled`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]string{}
	for rows.Next() {
		var id uuid.UUID
		var role string
		if err := rows.Scan(&id, &role); err != nil {
			return nil, err
		}
		out[id] = role
	}
	return out, rows.Err()
}

// IsStaffRole: may open the admin area – moderators (moderation only) and admins.
func IsStaffRole(role string) bool { return role == RoleModerator || IsAdminRole(role) }

// CanPlay: players, moderators and admins may play (employees only after being unlocked).
func CanPlay(role string) bool { return role == RolePlayer || IsStaffRole(role) }

type UserFilter struct {
	Query  string
	Limit  int
	Offset int
	Role   string // "" | employee | player | moderator | admin (= tenant_admin + super_admin)
	// Deleted: only soft-deleted accounts (admin "deleted" section); otherwise soft-deleted ones are left out
	Deleted bool
}

const userSearch = ` WHERE (lower(u.display_name) LIKE $1 OR lower(u.email) LIKE $1 OR lower(coalesce(d.name,'')) LIKE $1
	OR EXISTS (SELECT 1 FROM departments xd WHERE xd.id = ANY(u.extra_department_ids) AND lower(xd.name) LIKE $1))`

func ListUsers(ctx context.Context, q Q, f UserFilter) ([]User, int, error) {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	pattern := "%" + strings.ToLower(strings.TrimSpace(f.Query)) + "%"
	where := userSearch + ` AND u.deleted_at IS NULL`
	if f.Deleted {
		where = userSearch + ` AND u.deleted_at IS NOT NULL`
	}
	switch f.Role {
	case "admin":
		where += ` AND u.role IN ('tenant_admin','super_admin')`
	case RoleEmployee, RolePlayer, RoleModerator:
		where += ` AND u.role = '` + f.Role + `'`
	}
	var total int
	if err := q.QueryRow(ctx, `SELECT count(*) FROM users u LEFT JOIN departments d ON d.id=u.department_id`+where,
		pattern).Scan(&total); err != nil {
		return nil, 0, err
	}
	order := ` ORDER BY u.display_name`
	if f.Deleted {
		order = ` ORDER BY u.deleted_at DESC, u.display_name`
	}
	rows, _ := q.Query(ctx, userSelect+where+order+` LIMIT $2 OFFSET $3`, pattern, f.Limit, f.Offset)
	users, err := pgx.CollectRows(rows, pgx.RowToStructByNameLax[User])
	return users, total, err
}

// CountUsersByRole counts the hits of a search per role group (employee, player, moderator, admin) – live
// accounts only – plus the soft-deleted accounts under "deleted".
func CountUsersByRole(ctx context.Context, q Q, query string) (map[string]int, error) {
	pattern := "%" + strings.ToLower(strings.TrimSpace(query)) + "%"
	out := map[string]int{RoleEmployee: 0, RolePlayer: 0, RoleModerator: 0, "admin": 0, "deleted": 0}
	rows, err := q.Query(ctx, `SELECT CASE WHEN u.deleted_at IS NOT NULL THEN 'deleted'
			WHEN u.role IN ('tenant_admin','super_admin') THEN 'admin' ELSE u.role END, count(*)
		FROM users u LEFT JOIN departments d ON d.id=u.department_id`+userSearch+` GROUP BY 1`, pattern)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var role string
		var n int
		if err := rows.Scan(&role, &n); err != nil {
			return nil, err
		}
		out[role] = n
	}
	return out, rows.Err()
}

// SearchDirectory returns active colleagues for autocomplete (question creator).
func SearchDirectory(ctx context.Context, q Q, query string, exclude uuid.UUID) ([]User, error) {
	pattern := "%" + strings.ToLower(strings.TrimSpace(query)) + "%"
	rows, _ := q.Query(ctx, userSelect+` WHERE u.account_enabled AND NOT u.user_opt_out AND NOT u.admin_opt_out AND NOT u.guest
		AND u.id <> $2 AND lower(u.display_name) LIKE $1
		ORDER BY u.display_name LIMIT 20`, pattern, exclude)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[User])
}

// RandomColleagues: random active colleagues (without opt-outs, without exclude) – e.g. for the question preview.
func RandomColleagues(ctx context.Context, q Q, exclude []uuid.UUID, n int) ([]User, error) {
	rows, _ := q.Query(ctx, userSelect+` WHERE u.account_enabled AND NOT u.user_opt_out AND NOT u.admin_opt_out AND NOT u.guest
		AND NOT (u.id = ANY($1)) ORDER BY random() LIMIT $2`, exclude, n)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[User])
}

func ListDepartments(ctx context.Context, q Q) ([]Department, error) {
	rows, _ := q.Query(ctx, `SELECT d.id, d.tenant_id, d.name FROM departments d
		WHERE EXISTS (SELECT 1 FROM users u WHERE (u.department_id = d.id OR d.id = ANY(u.extra_department_ids)) AND u.account_enabled)
		ORDER BY d.name`)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[Department])
}

func UpsertDepartment(ctx context.Context, q Q, tenantID uuid.UUID, name string) (uuid.UUID, error) {
	var id uuid.UUID
	err := q.QueryRow(ctx, `INSERT INTO departments (tenant_id, name) VALUES ($1,$2)
		ON CONFLICT (tenant_id, name) DO UPDATE SET name = EXCLUDED.name RETURNING id`, tenantID, name).Scan(&id)
	return id, err
}

// ResolveDepartments creates the departments (already split, primary first) if needed and returns
// the primary ID and the additional IDs. cache (name → ID) may be nil.
func ResolveDepartments(ctx context.Context, q Q, tenantID uuid.UUID, names []string, cache map[string]uuid.UUID) (*uuid.UUID, []uuid.UUID, error) {
	var primary *uuid.UUID
	extras := []uuid.UUID{}
	for i, n := range names {
		id, ok := cache[n]
		if !ok {
			var err error
			if id, err = UpsertDepartment(ctx, q, tenantID, n); err != nil {
				return nil, nil, err
			}
			if cache != nil {
				cache[n] = id
			}
		}
		if i == 0 {
			primary = &id
		} else if id != *primary && !containsID(extras, id) {
			extras = append(extras, id)
		}
	}
	return primary, extras, nil
}

func containsID(ids []uuid.UUID, id uuid.UUID) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

// SetUserDepartments sets a person's primary and additional departments.
func SetUserDepartments(ctx context.Context, q Q, userID uuid.UUID, primary *uuid.UUID, extras []uuid.UUID) error {
	if extras == nil {
		extras = []uuid.UUID{}
	}
	// Keeps admin overrides consistent: an overridden department list is re-split itself, otherwise the
	// imported snapshot follows (the effective value equals the imported one when not overridden).
	all := deptIDList(primary, extras)
	_, err := q.Exec(ctx, `UPDATE users SET department_id=$2, extra_department_ids=$3, updated_at=now(),
		overrides = CASE WHEN overrides ? 'departmentIds' THEN overrides || jsonb_build_object('departmentIds', $4::uuid[]) ELSE overrides END,
		imported = CASE WHEN NOT overrides ? 'departmentIds' AND imported ? 'departmentIds'
			THEN imported || jsonb_build_object('departmentIds', $4::uuid[]) ELSE imported END
		WHERE id=$1`, userID, primary, extras, all)
	return err
}

// deptIDList: primary department followed by the additional ones (empty without a primary department).
func deptIDList(primary *uuid.UUID, extras []uuid.UUID) []uuid.UUID {
	if primary == nil {
		return []uuid.UUID{}
	}
	return append([]uuid.UUID{*primary}, extras...)
}

// ResplitDepartments applies a changed separator to the stored departments of all people of the
// tenant (RLS): the existing departments are joined again with the old separator and
// split with the new one (new "" = off → one department again). Returns the number of changed people.
func ResplitDepartments(ctx context.Context, q Q, tenantID uuid.UUID, oldSep, newSep string) (int, error) {
	rows, _ := q.Query(ctx, `SELECT u.id, `+departmentNamesSQL+` FROM users u
		JOIN departments d ON d.id = u.department_id`)
	type cur struct {
		id    uuid.UUID
		names []string
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (cur, error) {
		var c cur
		err := r.Scan(&c.id, &c.names)
		return c, err
	})
	if err != nil {
		return 0, err
	}
	cache := map[string]uuid.UUID{}
	n := 0
	for _, c := range list {
		parts := directory.SplitDepartments(directory.JoinDepartments(c.names, oldSep), newSep)
		if slices.Equal(parts, c.names) {
			continue
		}
		primary, extras, err := ResolveDepartments(ctx, q, tenantID, parts, cache)
		if err != nil {
			return n, err
		}
		if err := SetUserDepartments(ctx, q, c.id, primary, extras); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// DirectoryUser is a record from Entra ID (Graph) or the seed.
type DirectoryUser struct {
	EntraOID     string
	Email        string
	UPN          string
	Location     string
	Groups       []string
	HireDate     *time.Time
	DisplayName  string
	GivenName    string
	Surname      string
	DepartmentID *uuid.UUID
	ExtraDeptIDs []uuid.UUID // additional departments (after the primary one)
	JobTitle     string
	Enabled      bool
}

// UpsertDirectoryUser creates or updates. Already existing local accounts (e.g. invited
// admins without an Entra OID) are merged with the directory account by email or UPN.
func UpsertDirectoryUser(ctx context.Context, q Q, tenantID uuid.UUID, d DirectoryUser) (uuid.UUID, error) {
	if _, err := q.Exec(ctx, `UPDATE users SET entra_oid=$2 WHERE tenant_id=$1 AND entra_oid IS NULL
		AND (lower(email) IN (lower($3), lower($4)) OR lower(coalesce(upn,'')) IN (lower($3), lower($4)))`,
		tenantID, d.EntraOID, d.Email, coalesce(d.UPN, d.Email)); err != nil {
		return uuid.Nil, err
	}
	groups := d.Groups
	if groups == nil {
		groups = []string{}
	}
	extras := d.ExtraDeptIDs
	if extras == nil {
		extras = []uuid.UUID{}
	}
	source := "entra"
	if strings.HasPrefix(d.EntraOID, "seed") || strings.HasPrefix(d.EntraOID, DemoDirectoryOIDPrefix) {
		source = "seed"
	}
	// Admin overrides (users.overrides) win: overridden columns keep their value, the imported snapshot
	// (users.imported) is always refreshed so removing an override restores the current source value.
	var id uuid.UUID
	err := q.QueryRow(ctx, `INSERT INTO users (tenant_id, entra_oid, email, display_name, given_name, surname,
			department_id, job_title, account_enabled, upn, location, groups, hire_date, extra_department_ids, imported)
		VALUES ($1,$2,lower($3),$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,
			jsonb_build_object('source', $15::text, 'displayName', $4::text, 'givenName', $5::text, 'surname', $6::text,
				'departmentIds', $16::uuid[], 'jobTitle', $8::text, 'location', $11::text, 'hireDate', $13::date))
		ON CONFLICT (tenant_id, entra_oid) DO UPDATE SET email=EXCLUDED.email,
			display_name = CASE WHEN users.overrides ? 'displayName' THEN users.display_name ELSE EXCLUDED.display_name END,
			given_name = CASE WHEN users.overrides ? 'givenName' THEN users.given_name ELSE EXCLUDED.given_name END,
			surname = CASE WHEN users.overrides ? 'surname' THEN users.surname ELSE EXCLUDED.surname END,
			department_id = CASE WHEN users.overrides ? 'departmentIds' THEN users.department_id ELSE EXCLUDED.department_id END,
			extra_department_ids = CASE WHEN users.overrides ? 'departmentIds' THEN users.extra_department_ids ELSE EXCLUDED.extra_department_ids END,
			job_title = CASE WHEN users.overrides ? 'jobTitle' THEN users.job_title ELSE EXCLUDED.job_title END,
			location = CASE WHEN users.overrides ? 'location' THEN users.location ELSE EXCLUDED.location END,
			hire_date = CASE WHEN users.overrides ? 'hireDate' THEN users.hire_date ELSE EXCLUDED.hire_date END,
			-- soft-deleted accounts stay disabled; the directory state is remembered for a restore
			account_enabled = CASE WHEN users.deleted_at IS NULL THEN EXCLUDED.account_enabled ELSE false END,
			enabled_before_delete = CASE WHEN users.deleted_at IS NULL THEN users.enabled_before_delete ELSE EXCLUDED.account_enabled END,
			upn=EXCLUDED.upn, groups=EXCLUDED.groups,
			imported = users.imported || EXCLUDED.imported, updated_at=now()
		RETURNING id`, tenantID, d.EntraOID, d.Email, d.DisplayName, nilIfEmpty(d.GivenName), nilIfEmpty(d.Surname),
		d.DepartmentID, nilIfEmpty(d.JobTitle), d.Enabled, nilIfEmpty(d.UPN), nilIfEmpty(d.Location), groups, d.HireDate, extras,
		source, deptIDList(d.DepartmentID, extras)).Scan(&id)
	return id, err
}

func coalesce(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func nilIfEmpty(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return &s
}

// SetManager sets the manager from a source (import/profile); an admin override of the manager wins.
func SetManager(ctx context.Context, q Q, userID uuid.UUID, managerID *uuid.UUID) error {
	_, err := q.Exec(ctx, `UPDATE users SET manager_id = CASE WHEN overrides ? 'managerId' THEN manager_id ELSE $2 END,
		imported = imported || jsonb_build_object('managerId', $2::uuid) WHERE id=$1`, userID, managerID)
	return err
}

// SetPhotoKey sets the photo from a source (Graph sync, own upload); an admin photo override wins.
func SetPhotoKey(ctx context.Context, q Q, userID uuid.UUID, key *string) error {
	_, err := q.Exec(ctx, `UPDATE users SET photo_key = CASE WHEN overrides ? 'photoKey' THEN photo_key ELSE $2 END,
		imported = imported || jsonb_build_object('photoKey', $2::text) WHERE id=$1`, userID, key)
	return err
}

// DisableMissingUsers deactivates synced users no longer in the directory and returns
// their IDs (caller ends sessions and closes WebSockets).
func DisableMissingUsers(ctx context.Context, q Q, tenantID uuid.UUID, seen []string) ([]uuid.UUID, error) {
	// soft-deleted accounts that left the directory: a restore must not enable them
	if _, err := q.Exec(ctx, `UPDATE users SET enabled_before_delete=false WHERE tenant_id=$1 AND entra_oid IS NOT NULL
		AND deleted_at IS NOT NULL AND NOT (entra_oid = ANY($2))`, tenantID, seen); err != nil {
		return nil, err
	}
	return collectIDs(q.Query(ctx, `UPDATE users SET account_enabled=false, updated_at=now()
		WHERE tenant_id=$1 AND entra_oid IS NOT NULL AND account_enabled AND NOT (entra_oid = ANY($2)) RETURNING id`, tenantID, seen))
}

// collectIDs reads a column of UUIDs (e.g. from UPDATE … RETURNING id).
func collectIDs(rows pgx.Rows, err error) ([]uuid.UUID, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

func CreateUser(ctx context.Context, q Q, tenantID uuid.UUID, oid *string, email, name, role string) (uuid.UUID, error) {
	var id uuid.UUID
	err := q.QueryRow(ctx, `INSERT INTO users (tenant_id, entra_oid, email, display_name, role)
		VALUES ($1,$2,lower($3),$4,$5) RETURNING id`, tenantID, oid, email, name, role).Scan(&id)
	return id, err
}

func SetUserRole(ctx context.Context, q Q, id uuid.UUID, role string) error {
	_, err := q.Exec(ctx, `UPDATE users SET role=$2, updated_at=now() WHERE id=$1`, id, role)
	return err
}

// PromoteToPlayer turns an employee into a player (other roles stay).
func PromoteToPlayer(ctx context.Context, q Q, id uuid.UUID) (bool, error) {
	tag, err := q.Exec(ctx, `UPDATE users SET role='player', updated_at=now() WHERE id=$1 AND role='employee'`, id)
	return tag.RowsAffected() == 1, err
}

// PlayStatus: opt-out (self or by admin) → no playing, not visible anywhere; plus the current role.
func PlayStatus(ctx context.Context, q Q, id uuid.UUID) (optedOut bool, role string, err error) {
	err = q.QueryRow(ctx, `SELECT user_opt_out OR admin_opt_out, role FROM users WHERE id=$1`, id).Scan(&optedOut, &role)
	return optedOut, role, notFound(err)
}

func SetUserOptOut(ctx context.Context, q Q, id uuid.UUID, optOut bool) error {
	_, err := q.Exec(ctx, `UPDATE users SET user_opt_out=$2, updated_at=now() WHERE id=$1`, id, optOut)
	return err
}

func SetAdminOptOut(ctx context.Context, q Q, id uuid.UUID, optOut bool) error {
	_, err := q.Exec(ctx, `UPDATE users SET admin_opt_out=$2, updated_at=now() WHERE id=$1`, id, optOut)
	return err
}

// DeactivateQuestionsOf: whoever opts out must not appear in any question anymore – not even in their own.
func DeactivateQuestionsOf(ctx context.Context, q Q, creator uuid.UUID) error {
	_, err := q.Exec(ctx, `UPDATE questions SET status='deactivated', status_reason='opt_out', deactivated_at=now()
		WHERE creator_id=$1 AND status IN ('pending','review','active')`, creator)
	return err
}

// SetEnabled (de)activates an account, e.g. when it no longer falls under the import rules. A soft-deleted
// account stays disabled (the value is remembered for a restore).
func SetEnabled(ctx context.Context, q Q, id uuid.UUID, enabled bool) error {
	_, err := q.Exec(ctx, `UPDATE users SET account_enabled = $2 AND deleted_at IS NULL,
		enabled_before_delete = CASE WHEN deleted_at IS NULL THEN enabled_before_delete ELSE $2 END, updated_at=now() WHERE id=$1`, id, enabled)
	return err
}

func TouchActive(ctx context.Context, q Q, id uuid.UUID) error {
	_, err := q.Exec(ctx, `UPDATE users SET last_active_at=now() WHERE id=$1`, id)
	return err
}

// DirEntry is the compact view of a colleague for question generation.
type DirEntry struct {
	ID           uuid.UUID   `db:"id"`
	GivenName    *string     `db:"given_name"`
	Surname      *string     `db:"surname"`
	Location     *string     `db:"location"`
	HireDate     *time.Time  `db:"hire_date"`
	Name         string      `db:"display_name"`
	DepartmentID *uuid.UUID  `db:"department_id"`
	Department   *string     `db:"department_name"` // primary department (for all department questions)
	ExtraDeptIDs []uuid.UUID `db:"extra_department_ids"`
	ExtraDepts   []string    `db:"extra_department_names"` // additional departments (business card, distractor exclusion)
	Title        *string     `db:"job_title"`
	ManagerID    *uuid.UUID  `db:"manager_id"`
	PhotoKey     *string     `db:"photo_key"`
	Excluded     bool        `db:"exclude_from_autogen"`
	Guest        bool        `db:"guest"`  // demo guest: never subject, answer or distractor (always Excluded)
	Hidden       bool        `db:"hidden"` // opted out (user/admin) or guest: never shown to others (org chart, people lists)
	UPN          *string     `db:"upn"`
	Code         string      `db:"-"`       // short code (UPN part before the @), computed in game.NewDirectory
	Creator      bool        `db:"creator"` // super admin (org chart easter egg banner)
	// gender (migration 00043): override (users.overrides "gender") and the stored inferred value with its name key;
	// Gender is the effective value m | f | x computed in game.NewDirectory (family: the person's gender)
	GenderOverride *string `db:"gender_override"`
	AgeOverride    *string `db:"age_override"` // users.overrides "age": manual age group, wins over the photo estimate
	GenderInferred *string `db:"gender_inferred"`
	GenderKey      *string `db:"gender_key"`
	Gender         string  `db:"-"`
	// Gesichts-Match traits of the displayed photo (nil = none); attached by game.Engine.Directory
	Traits *PhotoTraits `db:"-"`
	// colour grid of the displayed photo (internal/photocolor, nil = none); attached by game.Engine.Directory
	Colors []byte `db:"-"`
	// game activity of the person's login (store.LoadPlayerActivity); attached by game.Engine.Directory
	Activity PlayerActivity `db:"-"`
}

// InDepartment: id is the primary or an additional department of the person.
func (e *DirEntry) InDepartment(id uuid.UUID) bool {
	return (e.DepartmentID != nil && *e.DepartmentID == id) || containsID(e.ExtraDeptIDs, id)
}

// AllDepartments: all department names, primary first (empty without a primary department).
func (e *DirEntry) AllDepartments() []string {
	if e.Department == nil {
		return nil
	}
	return append([]string{*e.Department}, e.ExtraDepts...)
}

func LoadDirectory(ctx context.Context, q Q) ([]DirEntry, error) {
	rows, _ := q.Query(ctx, `SELECT u.id, u.display_name, u.department_id, d.name AS department_name, u.job_title,
		u.manager_id, u.photo_key, u.guest, (u.user_opt_out OR u.admin_opt_out OR u.guest) AS hidden, (u.user_opt_out OR u.admin_opt_out OR u.guest
			-- Profil komplett leer (z.B. frisch selbst registriert): in keiner Frage verwenden; Teilangaben genügen
			OR (coalesce(u.given_name,'') = '' AND coalesce(u.surname,'') = ''
				AND (u.display_name = '' OR lower(u.display_name) = lower(split_part(u.email, '@', 1)))
				AND coalesce(u.job_title,'') = '' AND u.department_id IS NULL AND coalesce(u.location,'') = '')) AS exclude_from_autogen, u.location, u.hire_date,
		u.given_name, u.surname,
		CASE WHEN u.overrides ? 'gender' THEN u.overrides->>'gender' END AS gender_override,
		CASE WHEN u.overrides ? 'age' THEN u.overrides->>'age' END AS age_override, u.gender_inferred, u.gender_key,
		-- short code source: admin override (users.overrides.shortCode) or the UPN
		CASE WHEN u.overrides ? 'shortCode' THEN coalesce(u.overrides->>'shortCode', '') ELSE u.upn END AS upn, u.extra_department_ids,
		coalesce((SELECT array_agg(xd.name ORDER BY x.n) FROM unnest(u.extra_department_ids) WITH ORDINALITY x(id, n)
			JOIN departments xd ON xd.id = x.id), '{}'::text[]) AS extra_department_names,
		u.role = 'super_admin' AS creator
		FROM users u LEFT JOIN departments d ON d.id = u.department_id
		WHERE u.account_enabled`)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[DirEntry])
}

func CountActiveUsers(ctx context.Context, q Q, since time.Time) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(*) FROM users WHERE account_enabled AND last_active_at > $1`, since).Scan(&n)
	return n, err
}

// ---- User settings ----

func GetSettings(ctx context.Context, q Q, userID, tenantID uuid.UUID) (UserSettings, error) {
	rows, _ := q.Query(ctx, `SELECT user_id, tenant_id, locale, theme, notifications, audio, learn_trainer, skin, family_radius,
		kids_mode, chat_push, chat_mail, updated_at FROM user_settings WHERE user_id=$1`, userID)
	s, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByNameLax[UserSettings])
	if err == pgx.ErrNoRows {
		return UserSettings{UserID: userID, TenantID: tenantID, Locale: "auto", Theme: "system", Notifications: true, Audio: "all", LearnTrainer: true,
			ChatPush: true, ChatMail: true}, nil
	}
	return s, err
}

func SaveSettings(ctx context.Context, q Q, s UserSettings) error {
	_, err := q.Exec(ctx, `INSERT INTO user_settings (user_id, tenant_id, locale, theme, notifications, audio, learn_trainer, skin,
		family_radius, kids_mode, chat_push, chat_mail) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
		ON CONFLICT (user_id) DO UPDATE SET locale=EXCLUDED.locale, theme=EXCLUDED.theme,
			notifications=EXCLUDED.notifications, audio=EXCLUDED.audio, learn_trainer=EXCLUDED.learn_trainer,
			skin=EXCLUDED.skin, family_radius=EXCLUDED.family_radius, kids_mode=EXCLUDED.kids_mode,
			chat_push=EXCLUDED.chat_push, chat_mail=EXCLUDED.chat_mail, updated_at=now()`,
		s.UserID, s.TenantID, s.Locale, s.Theme, s.Notifications, s.Audio, s.LearnTrainer, s.Skin, s.FamilyRadius, s.KidsMode,
		s.ChatPush, s.ChatMail)
	return err
}

// FamilyRadiusSetting: the player's own visibility radius (nil = tenant default).
func FamilyRadiusSetting(ctx context.Context, q Q, userID uuid.UUID) (*int, error) {
	var r *int
	err := q.QueryRow(ctx, `SELECT (SELECT family_radius FROM user_settings WHERE user_id=$1)`, userID).Scan(&r)
	return r, err
}

// AccountEnabled: account active? (session check; deactivated accounts lose their sessions)
func AccountEnabled(ctx context.Context, q Q, id uuid.UUID) (bool, error) {
	var enabled bool
	err := q.QueryRow(ctx, `SELECT account_enabled FROM users WHERE id=$1`, id).Scan(&enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return enabled, err
}

// PhotoVisible: photo may be shown to others (account active, no opt-out)?
func PhotoVisible(ctx context.Context, q Q, id uuid.UUID) (bool, error) {
	var ok bool
	err := q.QueryRow(ctx, `SELECT account_enabled AND NOT user_opt_out AND NOT admin_opt_out FROM users WHERE id=$1`, id).Scan(&ok)
	if errors.Is(err, pgx.ErrNoRows) {
		// family edition: photos of persons without login are keyed by the person id; private photos are
		// only served to admins (checked by the caller before)
		err = q.QueryRow(ctx, `SELECT NOT ('photo' = ANY(private_fields)) AND deleted_at IS NULL FROM family_persons WHERE id=$1`, id).Scan(&ok)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
	}
	return ok, err
}
