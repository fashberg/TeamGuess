package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ---- Gesichts-Match: coarse traits of a person's displayed photo (migration 00043) ----
//
// Computed by the photo traits job (game/phototraits.go) locally on the server with an age/gender model from the
// square-cropped photo that players see: coarse age bracket + apparent gender only. Only used to pick look-alike distractors for photo questions; never shown to anyone.

// PhotoTraits: what is stored per person. Empty fields = unknown (e.g. no face found).
type PhotoTraits struct {
	AgeBracket string  `json:"age,omitempty"`        // 0-2 | 3-9 | 10-19 | 20-29 | 30-39 | 40-49 | 50-59 | 60-69 | 70+
	Gender     string  `json:"gender,omitempty"`     // apparent gender m | f
	GenderConf float64 `json:"genderConf,omitempty"` // model probability of Gender (0.5..1)
	Minor      bool    `json:"minor,omitempty"`      // known minor (birth date): stricter gender threshold
}

// AgeYoung: coarse bracket for every estimated age below 20 (unreliable range of the model).
const AgeYoung = "0-19"

// PhotoGenderMinConf: the apparent gender of a photo counts (prefills the gender) only from this probability on;
// PhotoGenderMinConfYoung for young-looking faces and known minors.
const (
	PhotoGenderMinConf      = 0.8
	PhotoGenderMinConfYoung = 0.9
)

// NormalizeAgeBracket maps the model's brackets to the stored ones (everything below 20 → AgeYoung).
func NormalizeAgeBracket(b string) string {
	switch b {
	case "0-2", "3-9", "10-19", AgeYoung:
		return AgeYoung
	case "20-29", "30-39", "40-49", "50-59", "60-69", "70+":
		return b
	}
	return ""
}

// ConfidentGender: the apparent gender if the model is confident enough, otherwise "".
func (t *PhotoTraits) ConfidentGender() string {
	if t == nil || (t.Gender != "m" && t.Gender != "f") {
		return ""
	}
	min := PhotoGenderMinConf
	if t.AgeBracket == AgeYoung || t.Minor {
		min = PhotoGenderMinConfYoung
	}
	if t.GenderConf < min {
		return ""
	}
	return t.Gender
}

// Empty: nothing usable was detected – stored anyway so the photo isn't analyzed again.
func (t PhotoTraits) Empty() bool { return t.AgeBracket == "" && t.Gender == "" }

// TraitSubject: a person with an eligible photo and the cache state of its traits.
type TraitSubject struct {
	ID       uuid.UUID `db:"id"`
	PhotoKey string    `db:"photo_key"`
	OldKey   *string   `db:"old_key"`   // photo_traits.photo_key (nil = never analyzed)
	OldHash  *string   `db:"old_hash"`  // photo_traits.photo_hash
	OldModel *string   `db:"old_model"` // photo_traits.model_id
	// known birth year (family persons; year-only dates as January 1): the photo age is never stored/used then
	BirthDate *time.Time `db:"birth_date"`
}

// eligible photos: company = enabled, not deleted, not opted out, no demo guest; family = persons (no pets), not
// excluded, not deleted, photo not private.
const (
	traitUsersSQL = `SELECT u.id, u.photo_key, NULL::date AS birth_date FROM users u WHERE u.photo_key IS NOT NULL AND u.account_enabled
		AND u.deleted_at IS NULL AND NOT u.user_opt_out AND NOT u.admin_opt_out AND NOT u.guest`
	traitPersonsSQL = `SELECT p.id, p.photo_key, COALESCE(p.birth_date, make_date(p.birth_year::int, 1, 1)) AS birth_date FROM family_persons p WHERE p.photo_key IS NOT NULL AND p.kind = 'person'
		AND NOT p.excluded AND p.deleted_at IS NULL AND NOT ('photo' = ANY(p.private_fields))`
)

func traitSource(family bool) string {
	if family {
		return traitPersonsSQL
	}
	return traitUsersSQL
}

// TraitSubjects: all eligible people of the tenant (RLS) with their cache state, never analyzed first.
func TraitSubjects(ctx context.Context, q Q, family bool) ([]TraitSubject, error) {
	rows, _ := q.Query(ctx, `SELECT s.id, s.photo_key, s.birth_date, t.photo_key AS old_key, t.photo_hash AS old_hash, t.model_id AS old_model
		FROM (`+traitSource(family)+`) s LEFT JOIN photo_traits t ON t.subject_id = s.id
		ORDER BY (t.subject_id IS NOT NULL), s.id`)
	return pgx.CollectRows(rows, pgx.RowToStructByName[TraitSubject])
}

// DeleteStaleTraits removes traits of people without an eligible photo any more (photo removed or made private,
// opt-out, excluded, deleted, disabled). Returns the number of deleted rows.
func DeleteStaleTraits(ctx context.Context, q Q, family bool) (int64, error) {
	tag, err := q.Exec(ctx, `DELETE FROM photo_traits t WHERE NOT EXISTS (SELECT 1 FROM (`+traitSource(family)+`) s WHERE s.id = t.subject_id)`)
	return tag.RowsAffected(), err
}

// TraitsByHash: cached traits of the same photo bytes analyzed with the same model (another person or an
// earlier key of this one).
func TraitsByHash(ctx context.Context, q Q, hash, model string) (PhotoTraits, bool, error) {
	var raw []byte
	err := q.QueryRow(ctx, `SELECT traits FROM photo_traits WHERE photo_hash=$1 AND model_id=$2 LIMIT 1`, hash, model).Scan(&raw)
	if err == pgx.ErrNoRows {
		return PhotoTraits{}, false, nil
	}
	if err != nil {
		return PhotoTraits{}, false, err
	}
	var t PhotoTraits
	_ = json.Unmarshal(raw, &t)
	return t, true, nil
}

// SavePhotoTraits stores (replaces) a person's traits.
func SavePhotoTraits(ctx context.Context, q Q, tenantID, subjectID uuid.UUID, key, hash, model string, t PhotoTraits) error {
	raw, _ := json.Marshal(t)
	_, err := q.Exec(ctx, `INSERT INTO photo_traits (tenant_id, subject_id, photo_key, photo_hash, model_id, traits, analyzed_at)
		VALUES ($1,$2,$3,$4,$5,$6,now()) ON CONFLICT (tenant_id, subject_id) DO UPDATE SET photo_key=EXCLUDED.photo_key,
		photo_hash=EXCLUDED.photo_hash, model_id=EXCLUDED.model_id, traits=EXCLUDED.traits, analyzed_at=now()`,
		tenantID, subjectID, key, hash, model, raw)
	return err
}

// TouchTraitsKey: the photo got a new key with identical bytes (re-import) – keep the traits, remember the key.
func TouchTraitsKey(ctx context.Context, q Q, subjectID uuid.UUID, key string) error {
	_, err := q.Exec(ctx, `UPDATE photo_traits SET photo_key=$2 WHERE subject_id=$1`, subjectID, key)
	return err
}

// LoadPhotoTraits: all traits of the tenant (RLS) by person.
func LoadPhotoTraits(ctx context.Context, q Q) (map[uuid.UUID]PhotoTraits, error) {
	rows, err := q.Query(ctx, `SELECT subject_id, traits FROM photo_traits`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]PhotoTraits{}
	for rows.Next() {
		var id uuid.UUID
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var t PhotoTraits
		_ = json.Unmarshal(raw, &t)
		out[id] = t
	}
	return out, rows.Err()
}

// DeleteTenantTraits deletes all traits of a tenant (setting switched off or changed; sys pool usable).
func DeleteTenantTraits(ctx context.Context, q Q, tenantID uuid.UUID) (int64, error) {
	tag, err := q.Exec(ctx, `DELETE FROM photo_traits WHERE tenant_id=$1`, tenantID)
	return tag.RowsAffected(), err
}

// CountPhotoTraits: analyzed people of the tenant (admin status).
func CountPhotoTraits(ctx context.Context, q Q, tenantID uuid.UUID) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(*) FROM photo_traits WHERE tenant_id=$1`, tenantID).Scan(&n)
	return n, err
}

// ApplyPhotoGender prefills a family person's gender from a confident photo estimate (g = m|f) or withdraws an
// earlier prefill (g = ""). Never touches an explicitly entered gender: only unset ('x', no source) or earlier
// photo prefills (gender_source = 'photo') change. Returns whether the row changed.
func ApplyPhotoGender(ctx context.Context, q Q, personID uuid.UUID, g string) (bool, error) {
	var sql string
	var args []any
	if g == "m" || g == "f" {
		sql = `UPDATE family_persons SET gender=$2, gender_source='photo' WHERE id=$1 AND kind='person'
			AND (gender_source='photo' OR (gender_source IS NULL AND gender='x')) AND (gender<>$2 OR gender_source IS NULL)`
		args = []any{personID, g}
	} else {
		sql = `UPDATE family_persons SET gender='x', gender_source=NULL WHERE id=$1 AND gender_source='photo'`
		args = []any{personID}
	}
	var oldGender string
	if err := q.QueryRow(ctx, `SELECT gender FROM family_persons WHERE id=$1 FOR UPDATE`, personID).Scan(&oldGender); errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	tag, err := q.Exec(ctx, sql, args...)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	newGender := g
	if newGender == "" {
		newGender = "x"
	}
	if newGender != oldGender {
		if err := AuditFamily(ctx, q, FamilyAuditEntry{PersonID: personID, Action: AuditFieldChanged, Field: "gender",
			Old: oldGender, New: newGender, Note: "photo_estimate"}); err != nil {
			return true, err
		}
	}
	return true, nil
}

// ResetPhotoGenders withdraws all gender prefills from photos of a tenant (Gesichts-Match switched off; sys pool usable).
func ResetPhotoGenders(ctx context.Context, q Q, tenantID uuid.UUID) (int64, error) {
	if auditOff(ctx) {
		tag, err := q.Exec(ctx, `UPDATE family_persons SET gender='x', gender_source=NULL WHERE tenant_id=$1 AND gender_source='photo'`, tenantID)
		return tag.RowsAffected(), err
	}
	// withdraw and record the change (system) in one statement
	var n int64
	err := q.QueryRow(ctx, `WITH o AS (SELECT id, gender FROM family_persons WHERE tenant_id=$1 AND gender_source='photo' FOR UPDATE),
		u AS (UPDATE family_persons p SET gender='x', gender_source=NULL FROM o WHERE p.id=o.id RETURNING p.id, p.tenant_id, o.gender AS old),
		a AS (INSERT INTO family_audit (tenant_id, person_id, source, action, field, old_value, new_value, note)
			SELECT tenant_id, id, $2, $3, 'gender', old, 'x', 'photo_estimate_withdrawn' FROM u WHERE old <> 'x')
		SELECT count(*) FROM u`, tenantID, AuditSrcSystem, AuditFieldChanged).Scan(&n)
	return n, err
}

// TraitsProgress: eligible photos of the tenant (RLS) and how many of them are analyzed with the current key and model.
func TraitsProgress(ctx context.Context, q Q, family bool, model string) (total, analyzed int, err error) {
	err = q.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE t.photo_key = s.photo_key AND t.model_id = $1)
		FROM (`+traitSource(family)+`) s LEFT JOIN photo_traits t ON t.subject_id = s.id`, model).Scan(&total, &analyzed)
	return
}

// ---- photo colours: 4×4 CIELAB grid of the displayed photo (migration 00044, internal/photocolor) ----

// ColorSubject: an eligible photo and the photo key its colours were computed from (nil = never).
type ColorSubject struct {
	ID       uuid.UUID `db:"id"`
	PhotoKey string    `db:"photo_key"`
	OldKey   *string   `db:"old_key"`
}

// ColorSubjects: all eligible people of the tenant (RLS) whose colours are missing or outdated.
func ColorSubjects(ctx context.Context, q Q, family bool) ([]ColorSubject, error) {
	rows, _ := q.Query(ctx, `SELECT s.id, s.photo_key, c.photo_key AS old_key
		FROM (`+traitSource(family)+`) s LEFT JOIN photo_colors c ON c.subject_id = s.id
		WHERE c.photo_key IS DISTINCT FROM s.photo_key ORDER BY (c.subject_id IS NOT NULL), s.id`)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[ColorSubject])
}

// DeleteStaleColors removes colours of people without an eligible photo any more.
func DeleteStaleColors(ctx context.Context, q Q, family bool) (int64, error) {
	tag, err := q.Exec(ctx, `DELETE FROM photo_colors c WHERE NOT EXISTS (SELECT 1 FROM (`+traitSource(family)+`) s WHERE s.id = c.subject_id)`)
	return tag.RowsAffected(), err
}

// SavePhotoColors upserts the colour grid of a person.
func SavePhotoColors(ctx context.Context, q Q, tenantID, subjectID uuid.UUID, key string, colors []byte) error {
	_, err := q.Exec(ctx, `INSERT INTO photo_colors (tenant_id, subject_id, photo_key, colors, computed_at) VALUES ($1,$2,$3,$4,now())
		ON CONFLICT (tenant_id, subject_id) DO UPDATE SET photo_key=EXCLUDED.photo_key, colors=EXCLUDED.colors, computed_at=now()`,
		tenantID, subjectID, key, colors)
	return err
}

// LoadPhotoColors: colour grids of the tenant's people (RLS), by person.
func LoadPhotoColors(ctx context.Context, q Q) (map[uuid.UUID][]byte, error) {
	rows, err := q.Query(ctx, `SELECT subject_id, colors FROM photo_colors`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID][]byte{}
	for rows.Next() {
		var id uuid.UUID
		var c []byte
		if err := rows.Scan(&id, &c); err != nil {
			return nil, err
		}
		out[id] = c
	}
	return out, rows.Err()
}
