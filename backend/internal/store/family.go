package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/teamguess/backend/internal/family"
)

// Family edition storage (tables family_persons, family_relations, family_contributions – migration 00024).
// All functions are tenant-scoped through RLS (run them inside db.InTenant) unless stated otherwise.

// FamilyPerson is one family_persons row.
type FamilyPerson struct {
	ID           uuid.UUID  `db:"id"`
	TenantID     uuid.UUID  `db:"tenant_id"`
	UserID       *uuid.UUID `db:"user_id"`
	Kind         string     `db:"kind"`
	GivenName    string     `db:"given_name"`
	MiddleName   string     `db:"middle_name"`
	ShowMiddle   bool       `db:"show_middle_name"` // middle name is part of the display name (00037, default off)
	Surname      string     `db:"surname"`
	MaidenName   string     `db:"maiden_name"`
	Nickname     string     `db:"nickname"`      // optional Spitzname (00056), '' = none
	ShowNickname bool       `db:"show_nickname"` // display name uses the nickname instead of the given name (00056)
	Gender       string     `db:"gender"`
	Residence    string     `db:"residence"`
	// Birth / Death: partial dates (full, day/month or year only – family/partialdate.go). They are the fields to use;
	// the db* fields below are the raw columns (filled/consumed by the store functions only).
	Birth         *family.PDate `db:"-"`
	Death         *family.PDate `db:"-"`
	Deceased      bool          `db:"deceased"` // deceased without known date (00035); effective: Deceased || Death != nil
	Profession    string        `db:"profession"`
	Species       string        `db:"species"`
	PhotoKey      *string       `db:"photo_key"`
	PrivateFields []string      `db:"private_fields"`
	Excluded      bool          `db:"excluded"`
	Source        string        `db:"source"`
	CreatedBy     *uuid.UUID    `db:"created_by"`
	ConfirmedAt   *time.Time    `db:"confirmed_at"`
	CreatedAt     time.Time     `db:"created_at"`
	UpdatedAt     time.Time     `db:"updated_at"`
	ModPending    bool          `db:"mod_pending"` // entered by a player, waiting for moderation (00042)
	// ClaimPending: claimed by a login ("Bist du …?") while the tenant requires claim confirmations (00051); until a
	// moderator/admin or the person's creator confirms it, the visibility filter ignores the link
	ClaimPending bool `db:"claim_pending"`
	// GenderSource "photo": the gender was prefilled from the Gesichts-Match photo estimate (00043) and not confirmed
	// yet; nil = entered explicitly (or unset). An explicit change/confirmation clears it (UpdateFamilyPerson).
	GenderSource *string `db:"gender_source"`
	// GenderConfirm (input only): confirm a prefilled gender unchanged (clears GenderSource)
	GenderConfirm bool `db:"-"`

	// raw date columns (00070): birth_date/death_date hold full dates only, partial dates the *_year or
	// *_month+*_day columns. Read via Birth/Death (fillDates), written from them (dateArgs).
	DBBirthDate  *time.Time `db:"birth_date"`
	DBBirthYear  *int       `db:"birth_year"`
	DBBirthMonth *int       `db:"birth_month"`
	DBBirthDay   *int       `db:"birth_day"`
	DBDeathDate  *time.Time `db:"death_date"`
	DBDeathYear  *int       `db:"death_year"`
	DBDeathMonth *int       `db:"death_month"`
	DBDeathDay   *int       `db:"death_day"`
}

// fillDates sets Birth/Death from the raw columns (after every scan).
func (p *FamilyPerson) fillDates() {
	p.Birth = family.PDateFromParts(p.DBBirthDate, p.DBBirthYear, p.DBBirthMonth, p.DBBirthDay)
	p.Death = family.PDateFromParts(p.DBDeathDate, p.DBDeathYear, p.DBDeathMonth, p.DBDeathDay)
}

// fillAllDates: fillDates for a list.
func fillAllDates(ps []FamilyPerson, err error) ([]FamilyPerson, error) {
	for i := range ps {
		ps[i].fillDates()
	}
	return ps, err
}

// filled: fillDates for a single scanned row.
func filled(p FamilyPerson, err error) (FamilyPerson, error) {
	p.fillDates()
	return p, err
}

// dateArgs: the raw column values of Birth and Death (birth_date, birth_year, birth_month, birth_day, death_date, …).
func (p FamilyPerson) dateArgs() []any {
	bf, by, bm, bd := p.Birth.Parts()
	df, dy, dm, dd := p.Death.Parts()
	return []any{bf, by, bm, bd, df, dy, dm, dd}
}

// family person sources
const (
	FamilySourceManual = "manual" // players via profile/family screens
	FamilySourceAdmin  = "admin"  // admins via the admin UI (no points)
	FamilySourceXLSX   = "xlsx"
	FamilySourceDemo   = "demo"
)

// DisplayName of the person (middle name only with show_middle_name and not private; the nickname instead of the
// given name with show_nickname).
func (p FamilyPerson) DisplayName() string {
	fp := p.ToFamily()
	return fp.DisplayName()
}

// IsDeceased: the effective deceased state (flag or known date of death).
func (p FamilyPerson) IsDeceased() bool { return p.Deceased || p.Death != nil }

// ToFamily converts the row to the pure domain type.
func (p FamilyPerson) ToFamily() family.Person {
	photo := ""
	if p.PhotoKey != nil {
		photo = *p.PhotoKey
	}
	return family.Person{
		ID: p.ID, UserID: p.UserID, Kind: p.Kind, GivenName: p.GivenName, MiddleName: p.MiddleName,
		ShowMiddle: p.ShowMiddle, Surname: p.Surname, MaidenName: p.MaidenName, Nickname: p.Nickname, ShowNickname: p.ShowNickname, Gender: p.Gender, Residence: p.Residence,
		Profession: p.Profession, Species: p.Species, Birth: p.Birth, Death: p.Death,
		Deceased: p.IsDeceased(), PhotoKey: photo, PrivateFields: p.PrivateFields, Excluded: p.Excluded,
		Confirmed: p.ConfirmedAt != nil, Source: p.Source, CreatedBy: p.CreatedBy, ClaimPending: p.ClaimPending,
	}
}

// FamilyRelation is one family_relations row (soft-deleted rows – deleted_at set – are never loaded).
type FamilyRelation struct {
	ID          uuid.UUID  `db:"id"`
	TenantID    uuid.UUID  `db:"tenant_id"`
	Kind        string     `db:"kind"`
	AID         uuid.UUID  `db:"a_id"`
	BID         uuid.UUID  `db:"b_id"`
	Status      string     `db:"status"`
	Married     bool       `db:"married"`
	CivilDate   *time.Time `db:"civil_date"`
	ChurchDate  *time.Time `db:"church_date"`
	NoCivil     bool       `db:"no_civil"`  // no civil wedding / not known (00081); cleared by a civil date
	NoChurch    bool       `db:"no_church"` // no church wedding / not known
	Half        bool       `db:"half"`
	CreatedBy   *uuid.UUID `db:"created_by"`
	ConfirmedAt *time.Time `db:"confirmed_at"`
	DisputedBy  *uuid.UUID `db:"disputed_by"`
	DisputedAt  *time.Time `db:"disputed_at"`
	CreatedAt   time.Time  `db:"created_at"`
	ModPending  bool       `db:"mod_pending"` // entered by a player, waiting for moderation (00042)
}

// ToFamily converts the row to the pure domain type.
func (r FamilyRelation) ToFamily() family.Relation {
	return family.Relation{
		ID: r.ID, Kind: r.Kind, A: r.AID, B: r.BID, Status: r.Status, Married: r.Married,
		CivilDate: r.CivilDate, ChurchDate: r.ChurchDate, NoCivil: r.NoCivil, NoChurch: r.NoChurch, Half: r.Half, CreatedBy: r.CreatedBy,
		Confirmed: r.ConfirmedAt != nil, DisputedBy: r.DisputedBy, ModPending: r.ModPending,
	}
}

const familyPersonCols = `id, tenant_id, user_id, kind, given_name, middle_name, show_middle_name, surname, maiden_name, gender, residence,
	birth_date, death_date, deceased, profession, species, photo_key, private_fields, excluded, source, created_by, confirmed_at,
	created_at, updated_at, mod_pending, gender_source, claim_pending, nickname, show_nickname,
	birth_year, birth_month, birth_day, death_year, death_month, death_day`

const familyRelationCols = `id, tenant_id, kind, a_id, b_id, status, married, civil_date, church_date, half, created_by,
	confirmed_at, disputed_by, disputed_at, created_at, mod_pending, no_civil, no_church`

// ListFamilyPersons: all live (not soft-deleted) persons of the tenant (incl. pets), ordered by name.
func ListFamilyPersons(ctx context.Context, q Q) ([]FamilyPerson, error) {
	rows, _ := q.Query(ctx, `SELECT `+familyPersonCols+` FROM family_persons WHERE deleted_at IS NULL ORDER BY lower(surname), lower(given_name), id`)
	return fillAllDates(pgx.CollectRows(rows, pgx.RowToStructByName[FamilyPerson]))
}

// liveRelation: the edge isn't soft-deleted and neither of its persons is (SQL condition on family_relations).
const liveRelation = `deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM family_persons dp
	WHERE dp.id IN (family_relations.a_id, family_relations.b_id) AND dp.deleted_at IS NOT NULL)`

// Family moderation queue (00042; SQL conditions, also used by ListTenantCounts): live persons entered by players and
// not yet moderated (alias fp), live relations entered by players and not yet moderated or disputed ("Stimmt nicht").
const (
	familyPersonPending   = `fp.deleted_at IS NULL AND (fp.mod_pending OR fp.claim_pending)`
	familyRelationPending = `(family_relations.mod_pending OR family_relations.disputed_by IS NOT NULL) AND ` + liveRelation
)

// ListFamilyRelations: all live relation edges of the tenant (not soft-deleted, both persons live).
func ListFamilyRelations(ctx context.Context, q Q) ([]FamilyRelation, error) {
	rows, _ := q.Query(ctx, `SELECT `+familyRelationCols+` FROM family_relations WHERE `+liveRelation+` ORDER BY created_at, id`)
	return pgx.CollectRows(rows, pgx.RowToStructByName[FamilyRelation])
}

// LoadFamily loads all persons and relations of the tenant as domain types (two queries).
func LoadFamily(ctx context.Context, q Q) ([]family.Person, []family.Relation, error) {
	ps, err := ListFamilyPersons(ctx, q)
	if err != nil {
		return nil, nil, err
	}
	rs, err := ListFamilyRelations(ctx, q)
	if err != nil {
		return nil, nil, err
	}
	persons := make([]family.Person, len(ps))
	for i, p := range ps {
		persons[i] = p.ToFamily()
	}
	rels := make([]family.Relation, len(rs))
	for i, r := range rs {
		rels[i] = r.ToFamily()
	}
	return persons, rels, nil
}

// LoadFamilyGraph loads the tenant's kinship graph.
func LoadFamilyGraph(ctx context.Context, q Q) (*family.Graph, error) {
	persons, rels, err := LoadFamily(ctx, q)
	if err != nil {
		return nil, err
	}
	marks, err := ListFamilyMarks(ctx, q)
	if err != nil {
		return nil, err
	}
	return family.NewWithMarks(persons, rels, marks), nil
}

// GetFamilyPerson loads one live person (soft-deleted → ErrNotFound; see GetDeletedFamilyPerson).
func GetFamilyPerson(ctx context.Context, q Q, id uuid.UUID) (FamilyPerson, error) {
	rows, _ := q.Query(ctx, `SELECT `+familyPersonCols+` FROM family_persons WHERE id=$1 AND deleted_at IS NULL`, id)
	p, err := filled(pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[FamilyPerson]))
	return p, notFound(err)
}

// GetFamilyPersonByUser: the live person linked to a login account (ErrNotFound if none).
func GetFamilyPersonByUser(ctx context.Context, q Q, userID uuid.UUID) (FamilyPerson, error) {
	rows, _ := q.Query(ctx, `SELECT `+familyPersonCols+` FROM family_persons WHERE user_id=$1 AND deleted_at IS NULL`, userID)
	p, err := filled(pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[FamilyPerson]))
	return p, notFound(err)
}

// ErrDuplicatePerson: a person with the same name and birth date exists (unique index family_persons_dup).
var ErrDuplicatePerson = errors.New("duplicate_person")

func isUniqueViolation(err error, constraint string) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505" && (constraint == "" || pe.ConstraintName == constraint)
}

// FindDuplicatePerson: id of a person with the same normalized name and full birth date (uuid.Nil if none; partial
// birth dates are never treated as duplicates – the same year or birthday is common).
func FindDuplicatePerson(ctx context.Context, q Q, given, surname string, birthDate *family.PDate, except uuid.UUID) (uuid.UUID, error) {
	birth, _, _, _ := birthDate.Parts()
	if birth == nil {
		return uuid.Nil, nil
	}
	var id uuid.UUID
	err := q.QueryRow(ctx, `SELECT id FROM family_persons WHERE kind='person' AND lower(given_name)=lower($1)
		AND lower(surname)=lower($2) AND birth_date=$3 AND id<>$4 AND deleted_at IS NULL LIMIT 1`, strings.TrimSpace(given),
		strings.TrimSpace(surname), birth, except).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, nil
	}
	return id, err
}

// InsertFamilyPerson creates a person (ID, timestamps are generated). Returns ErrDuplicatePerson on the
// unique index.
func InsertFamilyPerson(ctx context.Context, q Q, tenantID uuid.UUID, p FamilyPerson) (FamilyPerson, error) {
	if p.PrivateFields == nil {
		p.PrivateFields = []string{}
	}
	if p.Source == "" {
		p.Source = FamilySourceManual
	}
	if p.Kind == "" {
		p.Kind = family.KindPerson
	}
	if p.Gender == "" {
		p.Gender = family.GenderNeutral
	}
	// a partial death date also sets the flag: readers of death_date alone (old pods) still see the person as deceased
	p.Deceased = p.Deceased || (p.Death != nil && !p.Death.IsFull())
	args := append([]any{tenantID, p.UserID, p.Kind, p.GivenName, p.MiddleName, p.Surname, p.MaidenName, p.Gender, p.Residence,
		p.Profession, p.Species, p.PhotoKey, p.PrivateFields, p.Excluded, p.Source,
		p.CreatedBy, p.ConfirmedAt, p.Deceased, p.ShowMiddle, p.ModPending, p.Nickname, p.ShowNickname}, p.dateArgs()...)
	rows, _ := q.Query(ctx, `INSERT INTO family_persons (tenant_id, user_id, kind, given_name, middle_name, surname,
		maiden_name, gender, residence, profession, species, photo_key, private_fields, excluded,
		source, created_by, confirmed_at, deceased, show_middle_name, mod_pending, nickname, show_nickname,
		birth_date, birth_year, birth_month, birth_day, death_date, death_year, death_month, death_day)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,
		$23,$24,$25,$26,$27,$28,$29,$30) RETURNING `+familyPersonCols, args...)
	out, err := filled(pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[FamilyPerson]))
	if isUniqueViolation(err, "family_persons_dup") {
		return out, ErrDuplicatePerson
	}
	if err != nil {
		return out, err
	}
	if err := EnsureFamilyAnchors(ctx, q, out.ID); err != nil {
		return out, err
	}
	note := ""
	if out.ModPending {
		note = "pending_moderation"
	}
	if err := AuditFamily(ctx, q, FamilyAuditEntry{PersonID: out.ID, Action: AuditPersonCreated, New: out.DisplayName(), Note: note}); err != nil {
		return out, err
	}
	return out, MirrorPersonToUser(ctx, q, out)
}

// UpdateFamilyPerson writes the editable fields (not user_id, source, created_by, photo) and mirrors
// name/photo to the linked user.
func UpdateFamilyPerson(ctx context.Context, q Q, p FamilyPerson) (FamilyPerson, error) {
	if p.PrivateFields == nil {
		p.PrivateFields = []string{}
	}
	old, err := familyPersonAny(ctx, q, p.ID)
	if err != nil {
		return old, err
	}
	// a partial death date also sets the flag: readers of death_date alone (old pods) still see the person as deceased
	p.Deceased = p.Deceased || (p.Death != nil && !p.Death.IsFull())
	args := append([]any{p.ID, p.Kind, p.GivenName, p.MiddleName, p.Surname, p.MaidenName, p.Gender, p.Residence,
		p.Profession, p.Species, p.PrivateFields, p.Excluded, p.Deceased, p.ShowMiddle, p.GenderConfirm,
		p.Nickname, p.ShowNickname}, p.dateArgs()...)
	rows, _ := q.Query(ctx, `UPDATE family_persons SET kind=$2, given_name=$3, middle_name=$4, surname=$5,
		maiden_name=$6, gender=$7, residence=$8, profession=$9, species=$10,
		private_fields=$11, excluded=$12, deceased=$13, show_middle_name=$14, nickname=$16, show_nickname=$17,
		birth_date=$18, birth_year=$19, birth_month=$20, birth_day=$21, death_date=$22, death_year=$23, death_month=$24, death_day=$25,
		-- a gender prefilled from the photo becomes explicit once it is changed or confirmed
		gender_source = CASE WHEN gender IS DISTINCT FROM $7 OR $15 THEN NULL ELSE gender_source END,
		updated_at=now() WHERE id=$1 RETURNING `+familyPersonCols, args...)
	out, err := filled(pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[FamilyPerson]))
	if isUniqueViolation(err, "family_persons_dup") {
		return out, ErrDuplicatePerson
	}
	if err != nil {
		return out, notFound(err)
	}
	if err := AuditFamily(ctx, q, auditPersonDiff(old, out)...); err != nil {
		return out, err
	}
	return out, MirrorPersonToUser(ctx, q, out)
}

// SetFamilyPersonPhoto sets/clears the photo key (mirrored to the linked user).
func SetFamilyPersonPhoto(ctx context.Context, q Q, id uuid.UUID, key *string) error {
	var userID *uuid.UUID
	var oldKey *string
	err := q.QueryRow(ctx, `WITH o AS (SELECT id, photo_key FROM family_persons WHERE id=$1 FOR UPDATE)
		UPDATE family_persons p SET photo_key=$2, updated_at=now() FROM o WHERE p.id=o.id RETURNING p.user_id, o.photo_key`,
		id, key).Scan(&userID, &oldKey)
	if err != nil {
		return notFound(err)
	}
	if key == nil || *key == "" {
		if oldKey != nil && *oldKey != "" {
			if err := AuditFamily(ctx, q, FamilyAuditEntry{PersonID: id, Action: AuditPhotoRemoved}); err != nil {
				return err
			}
		}
	} else if oldKey == nil || *oldKey != *key {
		if err := AuditFamily(ctx, q, FamilyAuditEntry{PersonID: id, Action: AuditPhotoSet}); err != nil {
			return err
		}
	}
	if userID != nil {
		return SetPhotoKey(ctx, q, *userID, key)
	}
	return nil
}

// SetFamilyPersonDeceased marks a person as deceased (without date; import CLI).
func SetFamilyPersonDeceased(ctx context.Context, q Q, id uuid.UUID) error {
	return setFamilyPersonFlag(ctx, q, `id=$1`, id, "deceased", true)
}

// setFamilyPersonFlag sets a boolean column of the persons matching where ($1 = arg) and records the change.
func setFamilyPersonFlag(ctx context.Context, q Q, where string, arg any, field string, value bool) error {
	col := map[string]string{"deceased": "deceased", "excluded": "excluded"}[field]
	rows, err := q.Query(ctx, `WITH o AS (SELECT id, `+col+` AS old FROM family_persons WHERE `+where+` FOR UPDATE)
		UPDATE family_persons p SET `+col+`=$2, updated_at=now() FROM o WHERE p.id=o.id RETURNING p.id, o.old`, arg, value)
	if err != nil {
		return err
	}
	type changed struct {
		ID  uuid.UUID
		Old bool
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[changed])
	if err != nil {
		return err
	}
	var entries []FamilyAuditEntry
	for _, c := range list {
		if c.Old != value {
			entries = append(entries, FamilyAuditEntry{PersonID: c.ID, Action: AuditFieldChanged, Field: field,
				Old: auditBool(c.Old), New: auditBool(value)})
		}
	}
	return AuditFamily(ctx, q, entries...)
}

// SetFamilyPersonExcluded sets the opt-out flag (never used in questions).
func SetFamilyPersonExcluded(ctx context.Context, q Q, id uuid.UUID, excluded bool) error {
	return setFamilyPersonFlag(ctx, q, `id=$1`, id, "excluded", excluded)
}

// SetFamilyPersonExcludedByUser sets the opt-out flag of the person linked to a user (no-op without person).
func SetFamilyPersonExcludedByUser(ctx context.Context, q Q, userID uuid.UUID, excluded bool) error {
	return setFamilyPersonFlag(ctx, q, `user_id=$1`, userID, "excluded", excluded)
}

// ConfirmFamilyPerson sets confirmed_at (the person confirmed by themselves/a guardian/an admin – no longer
// waiting for moderation either).
func ConfirmFamilyPerson(ctx context.Context, q Q, id uuid.UUID) error {
	var wasConfirmed bool
	err := q.QueryRow(ctx, `WITH o AS (SELECT id, confirmed_at IS NOT NULL AS c FROM family_persons WHERE id=$1 FOR UPDATE)
		UPDATE family_persons p SET confirmed_at=now(), mod_pending=false FROM o WHERE p.id=o.id RETURNING o.c`, id).Scan(&wasConfirmed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil || wasConfirmed {
		return err
	}
	return AuditFamily(ctx, q, FamilyAuditEntry{PersonID: id, Action: AuditFieldChanged, Field: "confirmed", Old: "false", New: "true"})
}

// ApproveFamilyPerson: a moderator approves a person entered by a player – leaves the moderation queue; a person
// without login also counts as confirmed (nobody else could confirm it). The own confirmation of a person with
// login ("Das bin ich") is not touched.
func ApproveFamilyPerson(ctx context.Context, q Q, id uuid.UUID) error {
	tag, err := q.Exec(ctx, `UPDATE family_persons SET mod_pending=false,
		confirmed_at = CASE WHEN user_id IS NULL THEN coalesce(confirmed_at, now()) ELSE confirmed_at END
		WHERE id=$1 AND deleted_at IS NULL`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return AuditFamily(ctx, q, FamilyAuditEntry{PersonID: id, Action: AuditModerationApproved, Field: "person"})
}

// SetFamilyClaimPending marks the login link of a person as waiting for confirmation (or confirms it).
func SetFamilyClaimPending(ctx context.Context, q Q, id uuid.UUID, pending bool) error {
	var was bool
	var userID *uuid.UUID
	err := q.QueryRow(ctx, `WITH o AS (SELECT id, claim_pending FROM family_persons WHERE id=$1 AND deleted_at IS NULL FOR UPDATE)
		UPDATE family_persons p SET claim_pending=$2, updated_at=now() FROM o WHERE p.id=o.id RETURNING o.claim_pending, p.user_id`,
		id, pending).Scan(&was, &userID)
	if err != nil {
		return notFound(err)
	}
	if was == pending {
		return nil
	}
	e := FamilyAuditEntry{PersonID: id, Action: AuditFieldChanged, Field: "claimPending", Old: auditBool(was), New: auditBool(pending)}
	if a := AuditActorFrom(ctx); !pending && a != nil && a.Moderation {
		e = FamilyAuditEntry{PersonID: id, Action: AuditModerationApproved, Field: "claim", New: userDisplayName(ctx, q, userID)}
	}
	return AuditFamily(ctx, q, e)
}

// LinkFamilyPerson links a person to a login account (userID nil unlinks) and mirrors name/photo. A new link starts
// confirmed (claim_pending false; the claim flow sets it afterwards).
func LinkFamilyPerson(ctx context.Context, q Q, id uuid.UUID, userID *uuid.UUID) error {
	var oldUser *uuid.UUID
	if err := q.QueryRow(ctx, `WITH o AS (SELECT id, user_id FROM family_persons WHERE id=$1 FOR UPDATE)
		UPDATE family_persons p SET user_id=$2, claim_pending=false, updated_at=now() FROM o WHERE p.id=o.id RETURNING o.user_id`,
		id, userID).Scan(&oldUser); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		if isUniqueViolation(err, "") {
			return ErrConflict
		}
		return err
	}
	if !sameUUID(oldUser, userID) {
		action := AuditPersonLinked
		if a, ok := ctx.Value(auditLinkActionKey{}).(string); ok && userID != nil {
			action = a
		}
		if err := AuditFamily(ctx, q, FamilyAuditEntry{PersonID: id, Action: action, Field: "userId",
			Old: userDisplayName(ctx, q, oldUser), New: userDisplayName(ctx, q, userID)}); err != nil {
			return err
		}
	}
	if err := EnsureFamilyAnchors(ctx, q, id); err != nil {
		return err
	}
	p, err := GetFamilyPerson(ctx, q, id)
	if err != nil {
		return err
	}
	return MirrorPersonToUser(ctx, q, p)
}

// ErrConflict: unique conflict (e.g. user already linked to another person).
var ErrConflict = errors.New("conflict")

// MirrorPersonToUser copies name and photo of a linked person to its users row (no-op without login).
func MirrorPersonToUser(ctx context.Context, q Q, p FamilyPerson) error {
	if p.UserID == nil {
		return nil
	}
	_, err := q.Exec(ctx, `UPDATE users SET given_name=$2, surname=$3, display_name=$4, photo_key=$5 WHERE id=$1`,
		*p.UserID, nilIfEmpty(p.GivenName), nilIfEmpty(p.Surname), p.DisplayName(), p.PhotoKey)
	return err
}

// DeleteFamilyPerson deletes a person (relations cascade) and purges the subject data (PurgeFamilyPerson).
// Returns the photo key so the caller can delete the file.
func DeleteFamilyPerson(ctx context.Context, q Q, id uuid.UUID) (photo *string, err error) {
	if err := PurgeFamilyPerson(ctx, q, id); err != nil {
		return nil, err
	}
	err = q.QueryRow(ctx, `DELETE FROM family_persons WHERE id=$1 RETURNING photo_key`, id).Scan(&photo)
	return photo, notFound(err)
}

// PurgeFamilyPerson is the person-level equivalent of PurgeGameData: removes the game data about a family
// person as a question subject (learning trainer knowledge, auto-question stats). Served questions and
// answers are kept (answers are purged after the retention period anyway); report snapshots stay. Stored questions
// lose the person as an answer option (RewritePersonOptions). The photo file is deleted by the caller.
func PurgeFamilyPerson(ctx context.Context, q Q, personID uuid.UUID) error {
	for _, stmt := range []string{
		`DELETE FROM player_knowledge WHERE subject_id=$1`,
		`DELETE FROM autogen_stats WHERE subject_id=$1`,
		`DELETE FROM photo_traits WHERE subject_id=$1`, // Gesichts-Match traits of the person's photo
		`DELETE FROM photo_colors WHERE subject_id=$1`, // colour grid of the person's photo
		`DELETE FROM family_completeness WHERE person_id=$1`,
		`DELETE FROM family_mod_rejections WHERE $1 = ANY(person_ids)`, // moderation rejections about the person
		`UPDATE family_completeness SET child_ids=array_remove(child_ids, $1) WHERE $1 = ANY(child_ids)`,
	} {
		if _, err := q.Exec(ctx, stmt, personID); err != nil {
			return err
		}
	}
	if err := purgeFamilyAudit(ctx, q, personID); err != nil { // the person's change history (privacy)
		return err
	}
	// stored questions naming the person as an answer (person_options.go: wrong answers become random, a family
	// question whose correct answer is the person is deactivated)
	_, err := RewritePersonOptions(ctx, q, personID, nil)
	return err
}

// FamilyPersonPhotoKeys: all photo keys of a tenant's persons (sys pool usable; tenant deletion sweep).
func FamilyPersonPhotoKeys(ctx context.Context, q Q, tenantID uuid.UUID) ([]string, error) {
	rows, _ := q.Query(ctx, `SELECT photo_key FROM family_persons WHERE tenant_id=$1 AND photo_key IS NOT NULL`, tenantID)
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// ---- Relations ----

// GetFamilyRelation loads one relation.
func GetFamilyRelation(ctx context.Context, q Q, id uuid.UUID) (FamilyRelation, error) {
	rows, _ := q.Query(ctx, `SELECT `+familyRelationCols+` FROM family_relations WHERE id=$1 AND `+liveRelation, id)
	r, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[FamilyRelation])
	return r, notFound(err)
}

// ErrRelationExists: unique (tenant, kind, a, b) violated.
var ErrRelationExists = errors.New("relation_exists")

// InsertFamilyRelation creates a (normalized) edge. A soft-deleted row of the same edge is restored with the new
// data and creator (same id; points are blocked by the kept contribution fingerprint, see awardFamily).
func InsertFamilyRelation(ctx context.Context, q Q, tenantID uuid.UUID, r FamilyRelation) (FamilyRelation, error) {
	if r.Status == "" {
		r.Status = family.StatusCurrent
	}
	rows, _ := q.Query(ctx, `INSERT INTO family_relations (tenant_id, kind, a_id, b_id, status, married, civil_date,
		church_date, half, created_by, confirmed_at, mod_pending) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
		ON CONFLICT (tenant_id, kind, a_id, b_id) DO UPDATE SET status=EXCLUDED.status, married=EXCLUDED.married,
			civil_date=EXCLUDED.civil_date, church_date=EXCLUDED.church_date, half=EXCLUDED.half,
			created_by=EXCLUDED.created_by, confirmed_at=EXCLUDED.confirmed_at, disputed_by=NULL, disputed_at=NULL,
			created_at=now(), deleted_at=NULL, deleted_by=NULL, mod_pending=EXCLUDED.mod_pending
			WHERE family_relations.deleted_at IS NOT NULL
		RETURNING `+familyRelationCols,
		tenantID, r.Kind, r.AID, r.BID, r.Status, r.Married, r.CivilDate, r.ChurchDate, r.Half, r.CreatedBy, r.ConfirmedAt,
		r.ModPending)
	out, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[FamilyRelation])
	if isUniqueViolation(err, "") || errors.Is(err, pgx.ErrNoRows) { // no row: conflict with a live edge
		return out, ErrRelationExists
	}
	if err != nil {
		return out, err
	}
	return out, AuditFamily(ctx, q, auditRelationAdded(out, "")...)
}

// UpdateFamilyRelation updates status/married/dates/half of an edge.
func UpdateFamilyRelation(ctx context.Context, q Q, r FamilyRelation) (FamilyRelation, error) {
	old, err := getFamilyRelationAny(ctx, q, r.ID)
	if err != nil {
		return old, err
	}
	rows, _ := q.Query(ctx, `UPDATE family_relations SET status=$2, married=$3, civil_date=$4, church_date=$5, half=$6,
		no_civil = $7 AND $4::date IS NULL, no_church = $8 AND $5::date IS NULL
		WHERE id=$1 AND deleted_at IS NULL RETURNING `+familyRelationCols, r.ID, r.Status, r.Married, r.CivilDate, r.ChurchDate, r.Half,
		r.NoCivil, r.NoChurch)
	out, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[FamilyRelation])
	if err != nil {
		return out, notFound(err)
	}
	return out, AuditFamily(ctx, q, auditRelationDiff(old, out)...)
}

// ChangeFamilyRelation rewrites the type/direction and all details of an edge (same two persons) incl. its
// confirmation/moderation state; ErrRelationExists when the new edge already exists.
func ChangeFamilyRelation(ctx context.Context, q Q, r FamilyRelation) (FamilyRelation, error) {
	old, err := getFamilyRelationAny(ctx, q, r.ID)
	if err != nil {
		return old, err
	}
	rows, _ := q.Query(ctx, `UPDATE family_relations SET kind=$2, a_id=$3, b_id=$4, status=$5, married=$6, civil_date=$7, church_date=$8,
		half=$9, confirmed_at=$10, mod_pending=$11, disputed_by=NULL, disputed_at=NULL
		WHERE id=$1 AND deleted_at IS NULL RETURNING `+familyRelationCols,
		r.ID, r.Kind, r.AID, r.BID, r.Status, r.Married, r.CivilDate, r.ChurchDate, r.Half, r.ConfirmedAt, r.ModPending)
	out, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[FamilyRelation])
	if isUniqueViolation(err, "") {
		return out, ErrRelationExists
	}
	if err != nil {
		return out, notFound(err)
	}
	return out, AuditFamily(ctx, q, auditRelationDiff(old, out)...)
}

// DeleteFamilyRelation soft-deletes an edge (deleted_at/deleted_by; by may be nil). The row is removed for good
// when one of its persons is deleted (cascade).
func DeleteFamilyRelation(ctx context.Context, q Q, id uuid.UUID, by *uuid.UUID) error {
	rows, _ := q.Query(ctx, `UPDATE family_relations SET deleted_at=now(), deleted_by=$2 WHERE id=$1 AND deleted_at IS NULL
		RETURNING `+familyRelationCols, id, by)
	r, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[FamilyRelation])
	if err != nil {
		return notFound(err)
	}
	return AuditFamily(ctx, q, auditRelationDeleted(r)...)
}

// ConfirmFamilyRelation marks an edge as confirmed (clears a dispute; a confirmed fact no longer waits for
// moderation either). Used by the concerned person ("Stimmt"), admins and the moderation queue ("Bestätigen").
func ConfirmFamilyRelation(ctx context.Context, q Q, id uuid.UUID) error {
	old, err := getFamilyRelationAny(ctx, q, id)
	if errors.Is(err, ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	if _, err := q.Exec(ctx, `UPDATE family_relations SET confirmed_at=now(), disputed_by=NULL, disputed_at=NULL, mod_pending=false
		WHERE id=$1`, id); err != nil {
		return err
	}
	role := func(a bool) (string, string) { return "", auditRelationRole(old.Kind, a) }
	if a := AuditActorFrom(ctx); a != nil && a.Moderation {
		return AuditFamily(ctx, q, auditRelationBoth(old, AuditModerationApproved, "relation", "", role)...)
	}
	if old.ConfirmedAt != nil && old.DisputedBy == nil {
		return nil // already confirmed
	}
	return AuditFamily(ctx, q, auditRelationBoth(old, AuditRelationChanged, "relation.confirmed", "", func(bool) (string, string) {
		return "false", "true"
	})...)
}

// DisputeFamilyRelation marks an edge as disputed by a user (unconfirmed).
func DisputeFamilyRelation(ctx context.Context, q Q, id, by uuid.UUID) error {
	old, err := getFamilyRelationAny(ctx, q, id)
	if errors.Is(err, ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	if _, err := q.Exec(ctx, `UPDATE family_relations SET confirmed_at=NULL, disputed_by=$2, disputed_at=now() WHERE id=$1`, id, by); err != nil {
		return err
	}
	if old.DisputedBy != nil {
		return nil
	}
	return AuditFamily(ctx, q, auditRelationBoth(old, AuditRelationChanged, "relation.disputed", "", func(bool) (string, string) {
		return "false", "true"
	})...)
}

// RepointFamilyRelations moves all edges of `from` to `into` (merge); edges that would become duplicates
// or self-loops are dropped. Unordered kinds are re-normalized.
func RepointFamilyRelations(ctx context.Context, q Q, from, into uuid.UUID) error {
	if err := repointFamilyWitnesses(ctx, q, from, into); err != nil {
		return err
	}
	if err := repointFamilyMarks(ctx, q, from, into); err != nil {
		return err
	}
	rels, err := ListFamilyRelations(ctx, q)
	if err != nil {
		return err
	}
	for _, r := range rels {
		if r.AID != from && r.BID != from {
			continue
		}
		a, b := r.AID, r.BID
		if a == from {
			a = into
		}
		if b == from {
			b = into
		}
		if a != b {
			// insert the re-pointed edge first so the wedding witnesses can be carried over before the old row
			// (and its witnesses) is deleted
			n := family.Normalize(family.Relation{Kind: r.Kind, A: a, B: b, Status: r.Status, Married: r.Married,
				CivilDate: r.CivilDate, ChurchDate: r.ChurchDate, Half: r.Half})
			if _, err := q.Exec(ctx, `INSERT INTO family_relations (tenant_id, kind, a_id, b_id, status, married, civil_date,
			church_date, half, created_by, confirmed_at, created_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
			ON CONFLICT (tenant_id, kind, a_id, b_id) DO UPDATE SET deleted_at=NULL, deleted_by=NULL
			WHERE family_relations.deleted_at IS NOT NULL`, r.TenantID, n.Kind, n.A, n.B, n.Status, n.Married,
				n.CivilDate, n.ChurchDate, n.Half, r.CreatedBy, r.ConfirmedAt, r.CreatedAt); err != nil {
				return err
			}
			if err := carryFamilyWitnesses(ctx, q, r.ID, r.TenantID, n.Kind, n.A, n.B); err != nil {
				return err
			}
		}
		if _, err := q.Exec(ctx, `DELETE FROM family_relations WHERE id=$1`, r.ID); err != nil {
			return err
		}
	}
	return nil
}

// ---- Contributions (points) ----

// FamilyContribution kinds
const (
	ContribPerson   = "person"
	ContribRelation = "relation"
)

// ClaimFamilyContribution records a contribution fingerprint for a user. ok=false if the fingerprint was
// already rewarded in this tenant (nothing is written then).
func ClaimFamilyContribution(ctx context.Context, q Q, tenantID, userID uuid.UUID, kind string, ref uuid.UUID, fp string, points int) (bool, error) {
	tag, err := q.Exec(ctx, `INSERT INTO family_contributions (tenant_id, user_id, kind, ref_id, fingerprint, points)
		VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT (tenant_id, fingerprint) DO NOTHING`, tenantID, userID, kind, ref, fp, points)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// FamilyContributionExists: was this fingerprint already rewarded?
func FamilyContributionExists(ctx context.Context, q Q, fp string) (bool, error) {
	var ok bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM family_contributions WHERE fingerprint=$1)`, fp).Scan(&ok)
	return ok, err
}

// CountFamilyContributionsSince: rewarded contributions of a kind by a user since `since` (daily caps).
func CountFamilyContributionsSince(ctx context.Context, q Q, userID uuid.UUID, kind string, since time.Time) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(*) FROM family_contributions WHERE user_id=$1 AND kind=$2 AND created_at >= $3
		AND points > 0`, userID, kind, since).Scan(&n)
	return n, err
}

// RevertFamilyContributions marks the rewarded contributions referencing ref as reverted and returns them
// (user → points) so the caller can book negative points. Fingerprints are kept (no re-selling).
func RevertFamilyContributions(ctx context.Context, q Q, ref uuid.UUID) (map[uuid.UUID]int, error) {
	rows, err := q.Query(ctx, `UPDATE family_contributions SET reverted=true WHERE ref_id=$1 AND NOT reverted AND points > 0
		RETURNING user_id, points`, ref)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]int{}
	for rows.Next() {
		var u uuid.UUID
		var p int
		if err := rows.Scan(&u, &p); err != nil {
			return nil, err
		}
		out[u] += p
	}
	return out, rows.Err()
}

// ClearFamilyContributionRef unlinks contributions from a deleted person/relation (fingerprint stays).
func ClearFamilyContributionRef(ctx context.Context, q Q, ref uuid.UUID) error {
	_, err := q.Exec(ctx, `UPDATE family_contributions SET ref_id=NULL WHERE ref_id=$1`, ref)
	return err
}

// PersonFingerprint: p|<given>|<surname>|<birth or ->, normalized (lower case, trimmed; partial birth dates in their
// API form).
func PersonFingerprint(given, surname string, birth *family.PDate) string {
	b := "-"
	if birth != nil {
		b = birth.String()
	}
	return "p|" + normFP(given) + "|" + normFP(surname) + "|" + b
}

// RelationFingerprint: r|<kind>|<fp a>|<fp b> (a/b are person fingerprints; unordered kinds sorted).
func RelationFingerprint(kind, fpA, fpB string) string {
	if family.Symmetric(kind) && fpB < fpA {
		fpA, fpB = fpB, fpA
	}
	return "r|" + kind + "|" + fpA + "|" + fpB
}

func normFP(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// ---- Options / counts ----

// FamilyOptions: distinct values for autocomplete.
type FamilyOptions struct {
	Professions []string `json:"professions"`
	Species     []string `json:"species"`
	Residences  []string `json:"residences"`
	Surnames    []string `json:"surnames"`
}

// LoadFamilyOptions collects the distinct non-empty values (max 200 each).
func LoadFamilyOptions(ctx context.Context, q Q) (FamilyOptions, error) {
	var o FamilyOptions
	for _, x := range []struct {
		col string
		dst *[]string
	}{{"profession", &o.Professions}, {"species", &o.Species}, {"residence", &o.Residences}, {"surname", &o.Surnames}} {
		rows, _ := q.Query(ctx, `SELECT DISTINCT `+x.col+` FROM family_persons WHERE deleted_at IS NULL AND `+x.col+` <> '' ORDER BY 1 LIMIT 200`)
		list, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return o, err
		}
		if list == nil {
			list = []string{}
		}
		*x.dst = list
	}
	return o, nil
}

// DeleteDemoFamily removes all persons with source='demo' (relations cascade) and returns their photo keys.
func DeleteDemoFamily(ctx context.Context, q Q) ([]string, error) {
	rows, _ := q.Query(ctx, `DELETE FROM family_persons WHERE source='demo' RETURNING coalesce(photo_key, '')`)
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	out := keys[:0]
	for _, k := range keys {
		if k != "" {
			out = append(out, k)
		}
	}
	return out, err
}

// FamilyUserNames: display names and visible emails of the tenant's (non-guest) users – attribution
// ("created by") and the admin persons table.
func FamilyUserNames(ctx context.Context, q Q) (names, emails map[uuid.UUID]string, err error) {
	rows, err := q.Query(ctx, `SELECT id, display_name, email FROM users WHERE NOT guest`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	names, emails = map[uuid.UUID]string{}, map[uuid.UUID]string{}
	for rows.Next() {
		var id uuid.UUID
		var name, email string
		if err := rows.Scan(&id, &name, &email); err != nil {
			return nil, nil, err
		}
		names[id], emails[id] = name, VisibleEmail(email)
	}
	return names, emails, rows.Err()
}

// TenantAdminIDs: enabled tenant admins of the tenant (RLS).
func TenantAdminIDs(ctx context.Context, q Q) ([]uuid.UUID, error) {
	rows, err := q.Query(ctx, `SELECT id FROM users WHERE role='tenant_admin' AND account_enabled AND NOT guest`)
	return collectIDs(rows, err)
}

// UnusedLogins: which of the given accounts have never been used – no first login, never active, no guest,
// no admin role (accounts created by an import/admin link and never logged into). A family person linked
// to such an account may still be claimed by the real person ("Bist du …?"), merging the logins.
func UnusedLogins(ctx context.Context, q Q, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	out := map[uuid.UUID]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, _ := q.Query(ctx, `SELECT id FROM users WHERE id = ANY($1) AND first_login_at IS NULL AND last_active_at IS NULL
		AND NOT guest AND role NOT IN ('tenant_admin', 'super_admin')`, ids)
	found, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	for _, id := range found {
		out[id] = true
	}
	return out, err
}

// ---- Not recorded (migration 00033) ----

// FamilyNotRecorded: a fact about a person that is deliberately not part of the game ("father unknown",
// "no pets") – the to-do generator skips it.
type FamilyNotRecorded struct {
	PersonID  uuid.UUID  `db:"person_id"`
	Aspect    string     `db:"aspect"`
	CreatedBy *uuid.UUID `db:"created_by"`
	CreatedAt time.Time  `db:"created_at"`
}

// FamilyNotRecordedAspects: the valid aspects (CHECK constraint of family_not_recorded).
var FamilyNotRecordedAspects = []string{"mother", "father", "parents", "partner", "birthday", "photo", "owner",
	"relations", "invite", "wedding", "pets"}

// ListFamilyNotRecorded: all not-recorded marks of the tenant.
func ListFamilyNotRecorded(ctx context.Context, q Q) ([]FamilyNotRecorded, error) {
	rows, _ := q.Query(ctx, `SELECT person_id, aspect, created_by, created_at FROM family_not_recorded ORDER BY created_at, aspect`)
	return pgx.CollectRows(rows, pgx.RowToStructByName[FamilyNotRecorded])
}

// SetFamilyNotRecorded marks an aspect of a person as not recorded (idempotent: an existing mark is kept).
func SetFamilyNotRecorded(ctx context.Context, q Q, tenantID, personID uuid.UUID, aspect string, by *uuid.UUID) error {
	tag, err := q.Exec(ctx, `INSERT INTO family_not_recorded (tenant_id, person_id, aspect, created_by) VALUES ($1,$2,$3,$4)
		ON CONFLICT (person_id, aspect) DO NOTHING`, tenantID, personID, aspect, by)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return AuditFamily(ctx, q, FamilyAuditEntry{PersonID: personID, Action: AuditFieldChanged, Field: "notRecorded." + aspect,
		Old: "false", New: "true"})
}

// ClearFamilyNotRecorded removes marks of a person (all given aspects); returns how many were removed.
func ClearFamilyNotRecorded(ctx context.Context, q Q, personID uuid.UUID, aspects ...string) (int64, error) {
	rows, _ := q.Query(ctx, `DELETE FROM family_not_recorded WHERE person_id=$1 AND aspect = ANY($2) RETURNING aspect`, personID, aspects)
	removed, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, err
	}
	entries := make([]FamilyAuditEntry, 0, len(removed))
	for _, a := range removed {
		entries = append(entries, FamilyAuditEntry{PersonID: personID, Action: AuditFieldChanged, Field: "notRecorded." + a,
			Old: "true", New: "false"})
	}
	return int64(len(removed)), AuditFamily(ctx, q, entries...)
}

// ---- Completeness marks (migration 00062) ----

// FamilyMark: a family_completeness row ("all children of the person are recorded").
type FamilyMark struct {
	PersonID  uuid.UUID   `db:"person_id"`
	Aspect    string      `db:"aspect"`
	ChildIDs  []uuid.UUID `db:"child_ids"`
	CreatedBy *uuid.UUID  `db:"created_by"`
	CreatedAt time.Time   `db:"created_at"`
}

// ToFamily converts the row to the pure domain type.
func (m FamilyMark) ToFamily() family.Mark {
	return family.Mark{PersonID: m.PersonID, Aspect: m.Aspect, ChildIDs: m.ChildIDs, CreatedBy: m.CreatedBy, CreatedAt: m.CreatedAt}
}

// ListFamilyMarks: all completeness marks of the tenant (live persons only).
func ListFamilyMarks(ctx context.Context, q Q) ([]family.Mark, error) {
	rows, _ := q.Query(ctx, `SELECT c.person_id, c.aspect, c.child_ids, c.created_by, c.created_at FROM family_completeness c
		JOIN family_persons p ON p.id = c.person_id AND p.deleted_at IS NULL ORDER BY c.person_id, c.aspect`)
	list, err := pgx.CollectRows(rows, pgx.RowToStructByName[FamilyMark])
	if err != nil {
		return nil, err
	}
	out := make([]family.Mark, len(list))
	for i, m := range list {
		out[i] = m.ToFamily()
	}
	return out, nil
}

// SetFamilyMark stores (or replaces) a completeness mark with the confirmed snapshot.
func SetFamilyMark(ctx context.Context, q Q, tenantID, personID uuid.UUID, aspect string, childIDs []uuid.UUID, by *uuid.UUID) error {
	if childIDs == nil {
		childIDs = []uuid.UUID{}
	}
	var existed bool
	if err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM family_completeness WHERE person_id=$1 AND aspect=$2)`,
		personID, aspect).Scan(&existed); err != nil {
		return err
	}
	_, err := q.Exec(ctx, `INSERT INTO family_completeness (tenant_id, person_id, aspect, child_ids, created_by) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (tenant_id, person_id, aspect) DO UPDATE SET child_ids=EXCLUDED.child_ids, created_by=EXCLUDED.created_by,
			created_at=now()`, tenantID, personID, aspect, childIDs, by)
	if err != nil {
		return err
	}
	e := FamilyAuditEntry{PersonID: personID, Action: AuditFieldChanged, Field: "complete." + aspect, Old: "false", New: "true"}
	if existed {
		e.Old, e.Note = "true", "reconfirmed"
	}
	return AuditFamily(ctx, q, e)
}

// ClearFamilyMark removes a completeness mark; ErrNotFound if there was none.
func ClearFamilyMark(ctx context.Context, q Q, personID uuid.UUID, aspect string) error {
	tag, err := q.Exec(ctx, `DELETE FROM family_completeness WHERE person_id=$1 AND aspect=$2`, personID, aspect)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return AuditFamily(ctx, q, FamilyAuditEntry{PersonID: personID, Action: AuditFieldChanged, Field: "complete." + aspect,
		Old: "true", New: "false"})
}

// repointFamilyMarks (merge): snapshots naming the duplicate name the kept person instead (deduplicated), and the
// duplicate's own marks move to the kept person unless it has its own.
func repointFamilyMarks(ctx context.Context, q Q, from, into uuid.UUID) error {
	if _, err := q.Exec(ctx, `UPDATE family_completeness
		SET child_ids=ARRAY(SELECT DISTINCT x FROM unnest(array_replace(child_ids, $1, $2)) x)
		WHERE $1 = ANY(child_ids)`, from, into); err != nil {
		return err
	}
	_, err := q.Exec(ctx, `UPDATE family_completeness c SET person_id=$2 WHERE c.person_id=$1
		AND NOT EXISTS (SELECT 1 FROM family_completeness o WHERE o.person_id=$2 AND o.aspect=c.aspect)`, from, into)
	return err
}

// MarkDemoChildrenComplete confirms the children of every live demo person (source demo, no pets) as complete –
// demo families are complete by construction, so their count questions are available right away.
func MarkDemoChildrenComplete(ctx context.Context, q Q, tenantID uuid.UUID) error {
	_, err := q.Exec(ctx, `INSERT INTO family_completeness (tenant_id, person_id, aspect, child_ids)
		SELECT $1, p.id, 'children', COALESCE((SELECT array_agg(r.b_id) FROM family_relations r
			WHERE r.kind='parent' AND r.a_id=p.id AND r.deleted_at IS NULL), '{}')
		FROM family_persons p WHERE p.source='demo' AND p.kind='person' AND p.deleted_at IS NULL
		ON CONFLICT (tenant_id, person_id, aspect) DO UPDATE SET child_ids=EXCLUDED.child_ids`, tenantID)
	return err
}
