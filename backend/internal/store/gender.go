package store

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/directory"
)

// ---- Gender (company edition, migration 00043) ----
//
// users.gender_inferred is computed from the given name (directory.InferGender) by RefreshInferredGenders; an
// admin/moderator override lives in users.overrides under OvGender (m | f | x) like every other directory
// override and wins. The effective gender is only used for distractor selection – never shown to players.

// OvGender: override key of the gender (users.overrides). Not a column: the effective value is computed.
const OvGender = "gender"

// OvAge: override key of the age group (users.overrides; one of the stored photo brackets, see ValidAgeBracket). It
// wins over the Gesichts-Match estimate of the photo and, like it, only steers the choice of look-alike distractors.
const OvAge = "age"

// age sources (admin/moderator views only)
const (
	AgeSrcOverride = "override"
	AgeSrcPhoto    = "photo"
	AgeSrcUnknown  = "unknown"
)

// ValidAgeBracket: one of the stored age groups (0-19 | 20-29 | … | 70+).
func ValidAgeBracket(b string) bool { return b != "" && NormalizeAgeBracket(b) == b }

// AgeInfo: effective age group of a person with its inputs (admin/moderator views).
type AgeInfo struct {
	Age      string `json:"age"`         // effective age group or "" (unknown)
	Source   string `json:"ageSource"`   // override | photo | unknown
	Photo    string `json:"agePhoto"`    // Gesichts-Match estimate ("" = none)
	Override string `json:"ageOverride"` // manual age group ("" = none)
}

// AgeOf computes the AgeInfo from a user's overrides and photo traits.
func AgeOf(ov map[string]json.RawMessage, t *PhotoTraits) AgeInfo {
	ai := AgeInfo{Source: AgeSrcUnknown}
	if t != nil {
		ai.Photo = NormalizeAgeBracket(t.AgeBracket)
	}
	if a, ok := OverrideString(ov, OvAge); ok && ValidAgeBracket(a) {
		ai.Override = a
	}
	switch {
	case ai.Override != "":
		ai.Age, ai.Source = ai.Override, AgeSrcOverride
	case ai.Photo != "":
		ai.Age, ai.Source = ai.Photo, AgeSrcPhoto
	}
	return ai
}

// SetAgeOverride sets (a = age group) or removes (a = "") only the age override of a person.
func SetAgeOverride(ctx context.Context, q Q, userID uuid.UUID, a string) error {
	var err error
	if a == "" {
		_, err = q.Exec(ctx, `UPDATE users SET overrides = overrides - 'age', updated_at=now() WHERE id=$1`, userID)
	} else {
		_, err = q.Exec(ctx, `UPDATE users SET overrides = overrides || jsonb_build_object('age', $2::text), updated_at=now() WHERE id=$1`, userID, a)
	}
	return err
}

// gender sources (where the effective gender comes from; admin/moderator views only)
const (
	GenderSrcOverride = "override" // set by an admin/moderator
	GenderSrcPhoto    = "photo"    // Gesichts-Match estimate of the photo (probability >= PhotoGenderMinConf)
	GenderSrcName     = "name"     // inferred from the given name
	GenderSrcUnknown  = "unknown"
)

// ResolveGender applies the precedence override > confident photo estimate > first name > unknown.
// override: m|f|x or "" (none); photo: confident apparent gender or ""; name: m|f|x from the given name.
func ResolveGender(override, photo, name string) (gender, source string) {
	switch {
	case directory.ValidGender(override):
		return override, GenderSrcOverride
	case photo == directory.GenderMale || photo == directory.GenderFemale:
		return photo, GenderSrcPhoto
	case name == directory.GenderMale || name == directory.GenderFemale:
		return name, GenderSrcName
	}
	return directory.GenderUnknown, GenderSrcUnknown
}

// GenderInfo: effective gender of a person with its inputs (admin/moderator views).
type GenderInfo struct {
	Gender   string `json:"gender"`         // effective m | f | x
	Source   string `json:"genderSource"`   // override | photo | name | unknown
	Name     string `json:"genderName"`     // inferred from the given name (m | f | x)
	Photo    string `json:"genderPhoto"`    // confident photo estimate (m | f | "")
	Override string `json:"genderOverride"` // m | f | x | "" (none)
}

// GenderOf computes the GenderInfo from a user's overrides, stored inferred value and confident photo gender.
func GenderOf(ov map[string]json.RawMessage, inferred, key, given *string, display, photo string) GenderInfo {
	gi := GenderInfo{Name: InferredGender(inferred, key, given, display), Photo: photo}
	if g, ok := OverrideString(ov, OvGender); ok && directory.ValidGender(g) {
		gi.Override = g
	}
	gi.Gender, gi.Source = ResolveGender(gi.Override, gi.Photo, gi.Name)
	return gi
}

// InferredGender: stored inferred gender if it was computed from the current name, otherwise computed now.
func InferredGender(inferred, key *string, given *string, display string) string {
	g := deref(given)
	if inferred != nil && key != nil && *key == directory.GenderKey(g, display) && directory.ValidGender(*inferred) {
		return *inferred
	}
	return directory.InferGender(g, display)
}

// PhotoGenders: confident photo genders of the tenant's people (RLS), by person.
func PhotoGenders(ctx context.Context, q Q) (map[uuid.UUID]string, error) {
	m, err := LoadPhotoTraits(ctx, q)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]string{}
	for id, t := range m {
		if g := t.ConfidentGender(); g != "" {
			out[id] = g
		}
	}
	return out, nil
}

// RefreshInferredGenders recomputes users.gender_inferred for all people of the tenant (RLS) whose name changed
// since the last computation (or that were never computed). Returns the number of updated rows.
func RefreshInferredGenders(ctx context.Context, q Q) (int, error) {
	type row struct {
		id             uuid.UUID
		given, display string
		key            *string
	}
	var todo []row
	rows, err := q.Query(ctx, `SELECT id, coalesce(given_name, ''), display_name, gender_key FROM users`)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.given, &r.display, &r.key); err != nil {
			rows.Close()
			return 0, err
		}
		if r.key == nil || *r.key != directory.GenderKey(r.given, r.display) {
			todo = append(todo, r)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(todo) == 0 {
		return 0, nil
	}
	ids, genders, keys := make([]uuid.UUID, len(todo)), make([]string, len(todo)), make([]string, len(todo))
	for i, r := range todo {
		ids[i], genders[i], keys[i] = r.id, directory.InferGender(r.given, r.display), directory.GenderKey(r.given, r.display)
	}
	_, err = q.Exec(ctx, `UPDATE users u SET gender_inferred = x.g, gender_key = x.k
		FROM unnest($1::uuid[], $2::text[], $3::text[]) x(id, g, k) WHERE u.id = x.id`, ids, genders, keys)
	return len(todo), err
}

// SetGenderOverride sets (g = m|f|x) or removes (g = "") only the gender override of a person, keeping all
// other overrides.
func SetGenderOverride(ctx context.Context, q Q, userID uuid.UUID, g string) error {
	var err error
	if g == "" {
		_, err = q.Exec(ctx, `UPDATE users SET overrides = overrides - 'gender', updated_at=now() WHERE id=$1`, userID)
	} else {
		_, err = q.Exec(ctx, `UPDATE users SET overrides = overrides || jsonb_build_object('gender', $2::text), updated_at=now() WHERE id=$1`, userID, g)
	}
	return err
}

// GenderRow: one person in the staff gender list.
type GenderRow struct {
	ID          uuid.UUID                  `db:"id"`
	DisplayName string                     `db:"display_name"`
	GivenName   *string                    `db:"given_name"`
	PhotoKey    *string                    `db:"photo_key"`
	Inferred    *string                    `db:"gender_inferred"`
	Key         *string                    `db:"gender_key"`
	Overrides   map[string]json.RawMessage `db:"overrides"`
	PhotoTraits *PhotoTraits               `db:"photo_traits"`
	Enabled     bool                       `db:"account_enabled"`
}

// ListGenders: all live, non-guest people of the tenant (RLS), alphabetically.
func ListGenders(ctx context.Context, q Q) ([]GenderRow, error) {
	rows, _ := q.Query(ctx, `SELECT u.id, u.display_name, u.given_name, u.photo_key, u.gender_inferred, u.gender_key, u.overrides,
		t.traits AS photo_traits, u.account_enabled FROM users u LEFT JOIN photo_traits t ON t.subject_id = u.id
		WHERE u.deleted_at IS NULL AND NOT u.guest ORDER BY lower(u.display_name), u.id`)
	return pgx.CollectRows(rows, pgx.RowToStructByName[GenderRow])
}

// GetGenderRow: one person (RLS).
func GetGenderRow(ctx context.Context, q Q, id uuid.UUID) (GenderRow, error) {
	rows, _ := q.Query(ctx, `SELECT u.id, u.display_name, u.given_name, u.photo_key, u.gender_inferred, u.gender_key, u.overrides,
		t.traits AS photo_traits, u.account_enabled FROM users u LEFT JOIN photo_traits t ON t.subject_id = u.id
		WHERE u.id=$1 AND u.deleted_at IS NULL AND NOT u.guest`, id)
	r, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[GenderRow])
	return r, notFound(err)
}

// Info: effective gender of the row.
func (r GenderRow) Info() GenderInfo {
	return GenderOf(r.Overrides, r.Inferred, r.Key, r.GivenName, r.DisplayName, r.PhotoTraits.ConfidentGender())
}

// Age: effective age group of the row.
func (r GenderRow) Age() AgeInfo { return AgeOf(r.Overrides, r.PhotoTraits) }

// GenderInfos: effective genders of all live people of the tenant (RLS), by person.
func GenderInfos(ctx context.Context, q Q) (map[uuid.UUID]GenderInfo, error) {
	rows, err := ListGenders(ctx, q)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]GenderInfo, len(rows))
	for _, r := range rows {
		out[r.ID] = r.Info()
	}
	return out, nil
}
