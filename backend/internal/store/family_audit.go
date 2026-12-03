package store

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/family"
)

// Per-person audit log of the family edition (table family_audit, migration 00069). The write functions of this
// package (family.go, softdelete.go, family_rejections.go, family_witnesses.go, phototraits.go) record their
// changes themselves inside the caller's transaction, so no write path can forget it. Who acted comes from the
// context (WithAuditActor, set per request by the API); without an actor the change counts as "system".
// WithoutAudit switches recording off (demo data generators).

// audit sources
const (
	AuditSrcApp        = "app"
	AuditSrcAdmin      = "admin"
	AuditSrcMCP        = "mcp"
	AuditSrcImport     = "import"
	AuditSrcModeration = "moderation"
	AuditSrcSystem     = "system"
)

// audit actions
const (
	AuditPersonCreated      = "person_created"
	AuditFieldChanged       = "field_changed"
	AuditPhotoSet           = "photo_set"
	AuditPhotoRemoved       = "photo_removed"
	AuditPersonDeleted      = "person_deleted"
	AuditPersonRestored     = "person_restored"
	AuditPersonMerged       = "person_merged"
	AuditPersonLinked       = "person_linked"
	AuditPersonClaimed      = "person_claimed"
	AuditRelationAdded      = "relation_added"
	AuditRelationChanged    = "relation_changed"
	AuditRelationDeleted    = "relation_deleted"
	AuditModerationApproved = "moderation_approved"
	AuditModerationRejected = "moderation_rejected"
)

// AuditActor: who causes the changes of a request (snapshot written to every entry).
type AuditActor struct {
	UserID     *uuid.UUID
	Name       string // display name; empty = looked up lazily from users (same tenant) on the first entry
	SuperAdmin bool   // acted as super admin (elevated session, visitor, users.role)
	Source     string // AuditSrc*
	// Moderation: the request comes from the moderation queue – confirmations are recorded as moderation_approved
	Moderation bool
	Note       string // appended to every entry's note (e.g. impersonation)

	nameLoaded bool
}

type auditActorKey struct{}
type auditOffKey struct{}
type auditLinkActionKey struct{}

// WithAuditActor attaches the actor of the following family changes to ctx.
func WithAuditActor(ctx context.Context, a AuditActor) context.Context {
	if a.Source == "" {
		a.Source = AuditSrcApp
	}
	return context.WithValue(ctx, auditActorKey{}, &a)
}

// AuditActorFrom: the actor attached to ctx (nil = none).
func AuditActorFrom(ctx context.Context) *AuditActor {
	a, _ := ctx.Value(auditActorKey{}).(*AuditActor)
	return a
}

// WithAuditSource: the same actor with another source. An MCP source is kept (the channel tells more than the
// route the assistant used); without an actor ctx is returned unchanged.
func WithAuditSource(ctx context.Context, source string) context.Context {
	a := AuditActorFrom(ctx)
	if a == nil {
		return ctx
	}
	c := *a
	if c.Source != AuditSrcMCP {
		c.Source = source
	}
	return context.WithValue(ctx, auditActorKey{}, &c)
}

// WithAuditModeration marks the following changes as decisions of the moderation queue (source "moderation"
// unless MCP; confirmations become moderation_approved).
func WithAuditModeration(ctx context.Context) context.Context {
	ctx = WithAuditSource(ctx, AuditSrcModeration)
	if a := AuditActorFrom(ctx); a != nil {
		a.Moderation = true
	}
	return ctx
}

// WithoutAudit switches audit recording off (demo data generators).
func WithoutAudit(ctx context.Context) context.Context {
	return context.WithValue(ctx, auditOffKey{}, true)
}

// WithAuditClaim: login links written with this ctx are recorded as person_claimed instead of person_linked.
func WithAuditClaim(ctx context.Context) context.Context {
	return context.WithValue(ctx, auditLinkActionKey{}, AuditPersonClaimed)
}

func auditOff(ctx context.Context) bool { off, _ := ctx.Value(auditOffKey{}).(bool); return off }

// FamilyAuditEntry: one entry to write. Empty strings are stored as NULL.
type FamilyAuditEntry struct {
	PersonID      uuid.UUID
	Action        string
	Field         string
	Old, New      string
	RelationID    *uuid.UUID
	OtherPersonID *uuid.UUID
	OtherName     string // snapshot of the other person's display name (filled automatically when empty)
	Note          string
}

// AuditFamily writes audit entries with the actor from ctx (no-op with WithoutAudit). The tenant comes from the
// person row, so it works inside a tenant transaction and on the system pool alike.
func AuditFamily(ctx context.Context, q Q, entries ...FamilyAuditEntry) error {
	if len(entries) == 0 || auditOff(ctx) {
		return nil
	}
	a := AuditActorFrom(ctx)
	if a == nil {
		a = &AuditActor{Source: AuditSrcSystem, nameLoaded: true}
	}
	if a.Name == "" && !a.nameLoaded && a.UserID != nil {
		var name *string
		if err := q.QueryRow(ctx, `SELECT display_name FROM users WHERE id=$1`, *a.UserID).Scan(&name); err == nil && name != nil {
			a.Name = *name
		}
		a.nameLoaded = true
	}
	var missing []uuid.UUID
	for _, e := range entries {
		if e.OtherPersonID != nil && e.OtherName == "" {
			missing = append(missing, *e.OtherPersonID)
		}
	}
	names, err := familyPersonNames(ctx, q, missing)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.OtherPersonID != nil && e.OtherName == "" {
			e.OtherName = names[*e.OtherPersonID]
		}
		note := e.Note
		if a.Note != "" {
			if note != "" {
				note += "; "
			}
			note += a.Note
		}
		if _, err := q.Exec(ctx, `INSERT INTO family_audit (tenant_id, person_id, actor_user_id, actor_name, actor_super_admin,
			source, action, field, old_value, new_value, relation_id, other_person_id, other_person_name, note)
			SELECT p.tenant_id, p.id, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13 FROM family_persons p WHERE p.id=$1`,
			e.PersonID, a.UserID, a.Name, a.SuperAdmin, a.Source, e.Action, nilIfEmpty(e.Field), nilIfEmpty(e.Old),
			nilIfEmpty(e.New), e.RelationID, e.OtherPersonID, nilIfEmpty(e.OtherName), nilIfEmpty(note)); err != nil {
			return err
		}
	}
	return nil
}

// familyPersonNames: display names of persons incl. soft-deleted ones.
func familyPersonNames(ctx context.Context, q Q, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	out := map[uuid.UUID]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, _ := q.Query(ctx, `SELECT `+familyPersonCols+` FROM family_persons WHERE id = ANY($1)`, ids)
	list, err := fillAllDates(pgx.CollectRows(rows, pgx.RowToStructByName[FamilyPerson]))
	for _, p := range list {
		out[p.ID] = p.DisplayName()
	}
	return out, err
}

// familyPersonAny loads a person regardless of the soft-delete state (audit: the state before a change).
func familyPersonAny(ctx context.Context, q Q, id uuid.UUID) (FamilyPerson, error) {
	rows, _ := q.Query(ctx, `SELECT `+familyPersonCols+` FROM family_persons WHERE id=$1`, id)
	p, err := filled(pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[FamilyPerson]))
	return p, notFound(err)
}

// userDisplayName: display name of a login (empty when unknown).
func userDisplayName(ctx context.Context, q Q, id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	var name *string
	if err := q.QueryRow(ctx, `SELECT display_name FROM users WHERE id=$1`, *id).Scan(&name); err != nil || name == nil {
		return ""
	}
	return *name
}

func auditDate(d *time.Time) string {
	if d == nil {
		return ""
	}
	return d.Format("2006-01-02")
}

func auditPDate(d *family.PDate) string {
	if d == nil {
		return ""
	}
	return d.String()
}

func auditBool(b bool) string { return strconv.FormatBool(b) }

// auditPersonDiff: one field_changed entry per changed field (camelCase names of the admin person API).
func auditPersonDiff(old, cur FamilyPerson) []FamilyAuditEntry {
	var out []FamilyAuditEntry
	add := func(field, o, n string) {
		if o != n {
			out = append(out, FamilyAuditEntry{PersonID: cur.ID, Action: AuditFieldChanged, Field: field, Old: o, New: n})
		}
	}
	add("kind", old.Kind, cur.Kind)
	add("givenName", old.GivenName, cur.GivenName)
	add("middleName", old.MiddleName, cur.MiddleName)
	add("showMiddleName", auditBool(old.ShowMiddle), auditBool(cur.ShowMiddle))
	add("surname", old.Surname, cur.Surname)
	add("maidenName", old.MaidenName, cur.MaidenName)
	add("nickname", old.Nickname, cur.Nickname)
	add("showNickname", auditBool(old.ShowNickname), auditBool(cur.ShowNickname))
	add("gender", old.Gender, cur.Gender)
	add("residence", old.Residence, cur.Residence)
	add("birthDate", auditPDate(old.Birth), auditPDate(cur.Birth)) // "YYYY-MM-DD", "--MM-DD" or "YYYY"
	add("deathDate", auditPDate(old.Death), auditPDate(cur.Death))
	add("deceased", auditBool(old.Deceased), auditBool(cur.Deceased))
	add("profession", old.Profession, cur.Profession)
	add("species", old.Species, cur.Species)
	op, np := slices.Clone(old.PrivateFields), slices.Clone(cur.PrivateFields)
	slices.Sort(op)
	slices.Sort(np)
	add("privateFields", strings.Join(op, ","), strings.Join(np, ","))
	add("excluded", auditBool(old.Excluded), auditBool(cur.Excluded))
	return out
}

// auditRelationRole: the role of person `of` in the relation, read "<of> is <role> of <other>":
// parent|child, godparent|godchild, owner|pet, boss|employee; symmetric kinds (partner, sibling, friend, …) as is.
func auditRelationRole(kind string, aSide bool) string {
	if aSide {
		return kind
	}
	switch kind {
	case family.RelParent:
		return "child"
	case family.RelGodparent:
		return "godchild"
	case family.RelOwner:
		return "pet"
	case family.RelBoss:
		return "employee"
	}
	return kind
}

// auditRelationDetails: the non-default details of a relation ("status=former, married=true, civilDate=…").
func auditRelationDetails(r FamilyRelation) string {
	var parts []string
	if r.Kind == family.RelPartner && r.Status != "" && r.Status != family.StatusCurrent {
		parts = append(parts, "status="+r.Status)
	}
	if r.Married {
		parts = append(parts, "married=true")
	}
	if r.CivilDate != nil {
		parts = append(parts, "civilDate="+auditDate(r.CivilDate))
	}
	if r.ChurchDate != nil {
		parts = append(parts, "churchDate="+auditDate(r.ChurchDate))
	}
	if r.Half {
		parts = append(parts, "half=true")
	}
	return strings.Join(parts, ", ")
}

// auditRelationBoth: an entry for both persons of a relation. val returns old/new for one side (aSide = the
// person is a_id).
func auditRelationBoth(r FamilyRelation, action, field string, note string, val func(aSide bool) (string, string)) []FamilyAuditEntry {
	rid := r.ID
	mk := func(person, other uuid.UUID, aSide bool) FamilyAuditEntry {
		o, n := val(aSide)
		oid := other
		return FamilyAuditEntry{PersonID: person, Action: action, Field: field, Old: o, New: n, RelationID: &rid,
			OtherPersonID: &oid, Note: note}
	}
	return []FamilyAuditEntry{mk(r.AID, r.BID, true), mk(r.BID, r.AID, false)}
}

// auditRelationAdded / auditRelationDeleted: relation_added / relation_deleted on both persons (new/old = role).
func auditRelationAdded(r FamilyRelation, note string) []FamilyAuditEntry {
	details := auditRelationDetails(r)
	if r.ModPending {
		details = joinNote(details, "pending_moderation")
	}
	return auditRelationBoth(r, AuditRelationAdded, "relation.kind", joinNote(details, note), func(a bool) (string, string) {
		return "", auditRelationRole(r.Kind, a)
	})
}

func auditRelationDeleted(r FamilyRelation) []FamilyAuditEntry {
	return auditRelationBoth(r, AuditRelationDeleted, "relation.kind", auditRelationDetails(r), func(a bool) (string, string) {
		return auditRelationRole(r.Kind, a), ""
	})
}

// auditRelationDiff: relation_changed entries (both persons) for every changed detail of an edge between the same
// two persons (kind/direction as the role of each person).
func auditRelationDiff(old, cur FamilyRelation) []FamilyAuditEntry {
	var out []FamilyAuditEntry
	roleOf := func(r FamilyRelation, person uuid.UUID) string { return auditRelationRole(r.Kind, r.AID == person) }
	if old.Kind != cur.Kind || old.AID != cur.AID {
		rid, a, b := cur.ID, cur.AID, cur.BID
		out = append(out,
			FamilyAuditEntry{PersonID: a, Action: AuditRelationChanged, Field: "relation.kind", Old: roleOf(old, a), New: roleOf(cur, a), RelationID: &rid, OtherPersonID: &b},
			FamilyAuditEntry{PersonID: b, Action: AuditRelationChanged, Field: "relation.kind", Old: roleOf(old, b), New: roleOf(cur, b), RelationID: &rid, OtherPersonID: &a})
	}
	same := func(field, o, n string) {
		if o != n {
			out = append(out, auditRelationBoth(cur, AuditRelationChanged, field, "", func(bool) (string, string) { return o, n })...)
		}
	}
	same("relation.status", old.Status, cur.Status)
	same("relation.married", auditBool(old.Married), auditBool(cur.Married))
	same("relation.civilDate", auditDate(old.CivilDate), auditDate(cur.CivilDate))
	same("relation.churchDate", auditDate(old.ChurchDate), auditDate(cur.ChurchDate))
	same("relation.half", auditBool(old.Half), auditBool(cur.Half))
	return out
}

func joinNote(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	return a + "; " + b
}

// getFamilyRelationAny loads an edge regardless of its soft-delete state.
func getFamilyRelationAny(ctx context.Context, q Q, id uuid.UUID) (FamilyRelation, error) {
	rows, _ := q.Query(ctx, `SELECT `+familyRelationCols+` FROM family_relations WHERE id=$1`, id)
	r, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[FamilyRelation])
	return r, notFound(err)
}

// MergeFamilyAudit (merge / claim replacing the own empty record, before `from` is deleted): records person_merged on
// `into` and moves the history of `from` to `into`; entries of other persons naming `from` name `into` afterwards.
func MergeFamilyAudit(ctx context.Context, q Q, from, into uuid.UUID) error {
	names, err := familyPersonNames(ctx, q, []uuid.UUID{from, into})
	if err != nil {
		return err
	}
	if _, err := q.Exec(ctx, `UPDATE family_audit SET person_id=$2 WHERE person_id=$1`, from, into); err != nil {
		return err
	}
	if _, err := q.Exec(ctx, `UPDATE family_audit SET other_person_id=$2 WHERE other_person_id=$1`, from, into); err != nil {
		return err
	}
	f := from
	return AuditFamily(ctx, q, FamilyAuditEntry{PersonID: into, Action: AuditPersonMerged, Old: names[from], New: names[into],
		OtherPersonID: &f, OtherName: names[from], Note: "merged_from"})
}

// purgeFamilyAudit (privacy, PurgeFamilyPerson): the person's own history goes; entries of other persons keep the
// fact (e.g. "relation deleted") but lose the link and name of the purged person (except merge entries).
func purgeFamilyAudit(ctx context.Context, q Q, personID uuid.UUID) error {
	if _, err := q.Exec(ctx, `DELETE FROM family_audit WHERE person_id=$1`, personID); err != nil {
		return err
	}
	// a merge entry names the duplicate that became the kept person – that is the same human, nothing to erase
	_, err := q.Exec(ctx, `UPDATE family_audit SET other_person_id=NULL, other_person_name=NULL WHERE other_person_id=$1
		AND action <> 'person_merged'`, personID)
	return err
}

// FamilyAuditRow: one stored entry.
type FamilyAuditRow struct {
	ID              uuid.UUID  `db:"id"`
	At              time.Time  `db:"at"`
	ActorUserID     *uuid.UUID `db:"actor_user_id"`
	ActorName       string     `db:"actor_name"`
	ActorSuperAdmin bool       `db:"actor_super_admin"`
	Source          string     `db:"source"`
	Action          string     `db:"action"`
	Field           *string    `db:"field"`
	OldValue        *string    `db:"old_value"`
	NewValue        *string    `db:"new_value"`
	RelationID      *uuid.UUID `db:"relation_id"`
	OtherPersonID   *uuid.UUID `db:"other_person_id"`
	OtherPersonName *string    `db:"other_person_name"`
	Note            *string    `db:"note"`
}

// ListFamilyAudit: the history of a person, newest first; before (optional) = only entries older than that time.
func ListFamilyAudit(ctx context.Context, q Q, personID uuid.UUID, before *time.Time, limit int) ([]FamilyAuditRow, error) {
	rows, _ := q.Query(ctx, `SELECT id, at, actor_user_id, actor_name, actor_super_admin, source, action, field, old_value,
		new_value, relation_id, other_person_id, other_person_name, note FROM family_audit
		WHERE person_id=$1 AND ($2::timestamptz IS NULL OR at < $2) ORDER BY at DESC, id DESC LIMIT $3`, personID, before, limit)
	return pgx.CollectRows(rows, pgx.RowToStructByName[FamilyAuditRow])
}

// FamilyPersonExists: the person exists (live or soft-deleted) in the current tenant.
func FamilyPersonExists(ctx context.Context, q Q, id uuid.UUID) (bool, error) {
	var ok bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM family_persons WHERE id=$1)`, id).Scan(&ok)
	return ok, err
}

func sameUUID(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}
