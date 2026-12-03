package api

// Family edition API (§8.1 of the family design): persons, relations, to-dos, options, tree, kinship.
// Player routes live under /api/family/…, admin routes (no points, full rights, ?tenant= for super admins)
// under /api/admin/family/…. All of them answer 403 "edition" for company tenants.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/famview"
	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/store"
)

// family write limits (per person; admin routes are exempt)
const (
	familyWritesPerHour     = 60
	familyPersonsPerDay     = 10 // person creations per day (beyond: 429)
	familyRewardedPersons   = 5  // rewarded persons per day (beyond: saved without points)
	familyRewardedRelations = 20 // rewarded relations per day
	familyPersonPoints      = 100
	familyRelationPoints    = 50
	familyOwnDeleteWindow   = 24 * time.Hour
)

// famCtx: everything a family request needs, loaded inside one tenant transaction.
type famCtx struct {
	t            store.Tenant
	userID       uuid.UUID
	user         store.User // viewer (zero for super admins managing a foreign tenant)
	admin        bool       // tenant_admin / super_admin
	mod          bool       // moderator
	adminMode    bool       // admin routes: no points, source=admin
	me           *family.Person
	g            *family.Graph
	rows         map[uuid.UUID]store.FamilyPerson
	rels         map[uuid.UUID]store.FamilyRelation
	names        map[uuid.UUID]string                             // user id → display name (createdBy)
	unusedLogins map[uuid.UUID]bool                               // logins that never signed in: their persons are edited like persons without login
	emails       map[uuid.UUID]string                             // user id → visible email (admins)
	notRec       map[uuid.UUID]map[string]store.FamilyNotRecorded // person → aspect → "not recorded" mark
	marks        []family.Mark                                    // completeness marks (family_completeness), part of g
	activeUsers  map[uuid.UUID]bool                               // logins that used the app or played within store.ActiveDays
	sugNo        map[string]bool                                  // relation suggestions answered "Stimmt nicht" (person|other|kind)
	witnesses    map[uuid.UUID][]uuid.UUID                        // wedding witnesses: partner relation id → person ids
	view         *family.View                                     // visibility filter of the viewer (nil = sees everyone)
	fresh        map[uuid.UUID]bool                               // persons created in this request (visible to their creator)
	kids         map[uuid.UUID]bool                               // user ids with effective kids mode (teddy next to the name, game/kids.go)
	now          time.Time
}

func (c *famCtx) guest() bool { return c.user.Guest }

// householdJSON: the household ("Familie <surname>", family.Graph.HouseholdOf) of person id – {id, surname, head};
// the id is the head's person id, or the first member the viewer sees when the head is outside their range.
func (c *famCtx) householdJSON(id uuid.UUID) map[string]any {
	h := c.g.HouseholdOf(id)
	if h == nil {
		return nil
	}
	hid := h.Head
	if !c.sees(hid) {
		hid = id
		for _, m := range h.Members {
			if c.sees(m) {
				hid = m
				break
			}
		}
	}
	return map[string]any{"id": hid, "surname": h.Surname, "head": h.Head == id}
}

// sees: the viewer may see person id (visibility filter, internal/famview); always true when the filter is off
// and for admins.
func (c *famCtx) sees(id uuid.UUID) bool { return c.fresh[id] || c.view.Sees(id) }

// person: the person if it exists and the viewer may see it – handlers answer 404 for invisible persons exactly
// like for missing ones.
func (c *famCtx) person(id uuid.UUID) *family.Person {
	if !c.sees(id) {
		return nil
	}
	return c.g.Person(id)
}

// relation: the relation if it exists and the viewer sees both of its persons.
func (c *famCtx) relation(id uuid.UUID) (store.FamilyRelation, bool) {
	r, ok := c.rels[id]
	if !ok || !c.sees(r.AID) || !c.sees(r.BID) {
		return store.FamilyRelation{}, false
	}
	return r, true
}

// visibleOwners: the owners of pet id the viewer may see.
func (c *famCtx) visibleOwners(id uuid.UUID) []famRef {
	owners := []famRef{}
	for _, o := range c.g.Owners(id) {
		if c.sees(o) {
			owners = append(owners, famRef{ID: o, Name: c.g.Person(o).DisplayName()})
		}
	}
	return owners
}

// hiddenCount: persons (no pets) the visibility filter hides from the viewer (0 = unfiltered).
func (c *famCtx) hiddenCount() int {
	if !c.view.Filtered() {
		return 0
	}
	n := 0
	for id, p := range c.g.Persons {
		if !p.IsPet() && !c.sees(id) {
			n++
		}
	}
	return n
}

// hiddenByRadius: like hiddenCount for every radius the player may choose ("5": 22, "6": 20 …); nil without the
// filter. Persons still hidden at the maximum are not connected to the viewer at all (no range reaches them).
func (c *famCtx) hiddenByRadius(ctx context.Context, tx pgx.Tx) (map[string]int, error) {
	if !c.view.Filtered() {
		return nil, nil
	}
	fv := familyVisibilityJSON(c.t, nil, false)
	if fv == nil {
		return nil, nil
	}
	views, err := famview.ViewsByRadius(ctx, tx, c.t, c.g, c.userID, store.FamilyRadiusMin, fv["max"].(int))
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(views))
	for r, v := range views {
		n := 0
		for id, p := range c.g.Persons {
			if !p.IsPet() && !c.fresh[id] && !v.Sees(id) {
				n++
			}
		}
		out[strconv.Itoa(r)] = n
	}
	return out, nil
}

// loadFamCtx loads the viewer, all persons and relations and builds the graph.
func (s *Server) loadFamCtx(ctx context.Context, tx pgx.Tx, t store.Tenant, userID uuid.UUID, role string, adminMode bool) (*famCtx, error) {
	c := &famCtx{t: t, userID: userID, adminMode: adminMode, now: time.Now().In(t.Location()),
		rows: map[uuid.UUID]store.FamilyPerson{}, rels: map[uuid.UUID]store.FamilyRelation{}}
	if u, err := store.GetUser(ctx, tx, userID); err == nil {
		c.user = u
		role = u.Role
		if p, ok := auth.FromContext(ctx); ok && p.UserID == userID && !p.Elevated && store.IsStaffRole(role) {
			role = store.RolePlayer // admin mode off: staff act as players (admin_mode.go)
		}
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	c.admin = store.IsAdminRole(role)
	c.mod = role == store.RoleModerator
	persons, err := store.ListFamilyPersons(ctx, tx)
	if err != nil {
		return nil, err
	}
	rels, err := store.ListFamilyRelations(ctx, tx)
	if err != nil {
		return nil, err
	}
	fp := make([]family.Person, len(persons))
	for i, p := range persons {
		c.rows[p.ID] = p
		fp[i] = p.ToFamily()
	}
	fr := make([]family.Relation, len(rels))
	for i, r := range rels {
		c.rels[r.ID] = r
		fr[i] = r.ToFamily()
	}
	if c.marks, err = store.ListFamilyMarks(ctx, tx); err != nil {
		return nil, err
	}
	c.g = family.NewWithMarks(fp, fr, c.marks)
	c.me = c.g.PersonByUser(userID)
	if c.kids, err = s.Engine.KidsSet(ctx, tx, t); err != nil {
		return nil, err
	}
	if !adminMode || c.mod { // admin routes: moderators keep their radius (moderation queue)
		if c.view, err = famview.For(ctx, tx, t, c.g, userID, role); err != nil {
			return nil, err
		}
		// no own person yet ("Wer bist du?"): the inviter is visible already – the "invited" anchor created with the
		// own person makes it visible for good (the first relation may point to the inviter)
		if c.view != nil && c.me == nil {
			if inv, err := c.inviterPerson(ctx, tx); err != nil {
				return nil, err
			} else if inv != nil {
				c.markFresh(inv.ID)
			}
		}
	}
	if c.sugNo, err = store.FamilySuggestionRejects(ctx, tx); err != nil {
		return nil, err
	}
	if c.witnesses, err = store.FamilyWitnesses(ctx, tx); err != nil {
		return nil, err
	}
	if err := c.loadNotRecorded(ctx, tx); err != nil {
		return nil, err
	}
	c.names, c.emails, err = store.FamilyUserNames(ctx, tx)
	if err != nil {
		return nil, err
	}
	var linked []uuid.UUID
	for _, p := range c.g.Persons {
		if p.UserID != nil {
			linked = append(linked, *p.UserID)
		}
	}
	if c.unusedLogins, err = store.UnusedLogins(ctx, tx, linked); err != nil {
		return nil, err
	}
	c.activeUsers, err = store.RecentlyActiveUsers(ctx, tx)
	return c, err
}

// ownLogin: the person maintains their own data – has a login that was used at least once.
func (c *famCtx) ownLogin(p *family.Person) bool {
	return p.UserID != nil && !c.unusedLogins[*p.UserID]
}

// familyTenant: the request's tenant (player routes) – 403 edition for company tenants.
func (s *Server) familyTenant(w http.ResponseWriter, r *http.Request, admin bool) (store.Tenant, bool) {
	var t store.Tenant
	if admin {
		var ok bool
		if t, ok = s.adminTenant(w, r); !ok {
			return t, false
		}
	} else {
		t = tenantFrom(r.Context())
	}
	if !t.IsFamily() {
		writeErr(w, http.StatusForbidden, "edition")
		return t, false
	}
	return t, true
}

// withFamily runs fn with a loaded famCtx in a tenant transaction.
func (s *Server) withFamily(w http.ResponseWriter, r *http.Request, admin bool, fn func(ctx context.Context, tx pgx.Tx, c *famCtx) error) bool {
	t, ok := s.familyTenant(w, r, admin)
	if !ok {
		return false
	}
	p := principal(r)
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		c, err := s.loadFamCtx(r.Context(), tx, t, p.UserID, p.Role, admin)
		if err != nil {
			return err
		}
		return fn(r.Context(), tx, c)
	})
	if err != nil {
		var he httpErr
		if errors.As(err, &he) {
			writeJSON(w, he.status, he.body())
			return false
		}
		if errors.Is(err, store.ErrDuplicatePerson) {
			writeErr(w, http.StatusConflict, "duplicate_person")
			return false
		}
		s.fail(w, r, err)
		return false
	}
	return true
}

// httpErr: an error with HTTP status and code (+ extra fields), returned from inside transactions.
type httpErr struct {
	status int
	code   string
	extra  map[string]any
}

func (e httpErr) Error() string { return e.code }

func (e httpErr) body() map[string]any {
	b := map[string]any{"error": e.code}
	for k, v := range e.extra {
		b[k] = v
	}
	return b
}

func errStatus(status int, code string) error { return httpErr{status: status, code: code} }

// ---- permissions (authorization matrix §2.4) ----

func (c *famCtx) isMe(id uuid.UUID) bool { return c.me != nil && c.me.ID == id }

// isParentOf: the viewer's person is a stored parent of id.
func (c *famCtx) isParentOf(id uuid.UUID) bool {
	if c.me == nil {
		return false
	}
	for _, p := range c.g.Parents(id) {
		if p == c.me.ID {
			return true
		}
	}
	return false
}

// isOwnerOf: the viewer owns the pet id.
func (c *famCtx) isOwnerOf(id uuid.UUID) bool {
	if c.me == nil {
		return false
	}
	for _, o := range c.g.Owners(id) {
		if o == c.me.ID {
			return true
		}
	}
	return false
}

// directRelative: parent, child, partner or sibling of the viewer.
func (c *famCtx) directRelative(id uuid.UUID) bool {
	if c.me == nil {
		return false
	}
	k, ok := c.g.Kinship(c.me.ID, id)
	if !ok {
		return false
	}
	return k.Direct == family.DirectPartner || (k.IsBlood() && k.Up+k.Down == 1) || (k.IsBlood() && k.Up == 1 && k.Down == 1)
}

// guardian: may manage private fields / exclusion of the person (self, parent of a minor, owner of a pet, admin).
func (c *famCtx) guardian(p *family.Person) bool {
	if c.admin || c.isMe(p.ID) {
		return true
	}
	if p.IsPet() {
		return c.isOwnerOf(p.ID)
	}
	return p.IsMinor(c.now) && c.isParentOf(p.ID)
}

// familyEditSteps: players update persons (data and photos, children included) up to this many kinship steps from
// themselves (4 = cousins, great-aunts/-uncles); persons who maintain their own data (used login) excepted.
const familyEditSteps = 4

// inEditRange: p is within familyEditSteps of the viewer, a pet, or was entered by the viewer.
func (c *famCtx) inEditRange(p *family.Person) bool {
	if p.IsPet() || (c.rows[p.ID].CreatedBy != nil && *c.rows[p.ID].CreatedBy == c.userID) {
		return true
	}
	if c.me == nil {
		return false
	}
	k, ok := c.g.Kinship(c.me.ID, p.ID)
	return ok && k.Steps <= familyEditSteps
}

func (c *famCtx) canEdit(p *family.Person) bool {
	if c.guest() {
		return false
	}
	// moderators may correct the data of every person like admins (incl. players with a login); a login that was
	// never used doesn't count as maintaining one's own data
	return c.admin || c.mod || c.isMe(p.ID) || (!c.ownLogin(p) && (c.inEditRange(p) || c.isDescendantKin(p)))
}

// isDescendantKin: the viewer is a blood child/grandchild/… (any depth), niece/nephew (also grand-) or cousin of p –
// they maintain p completely, including the date of death.
func (c *famCtx) isDescendantKin(p *family.Person) bool {
	if c.me == nil || c.isMe(p.ID) || p.IsPet() {
		return false
	}
	k, ok := c.g.Kinship(c.me.ID, p.ID) // p is the viewer's …
	if !ok || !k.IsBlood() {
		return false
	}
	return (k.Down == 0 && k.Up >= 1) || // parent, grandparent, …
		(k.Down == 1 && k.Up >= 2) || // aunt/uncle, great-aunt/-uncle, …
		(k.Up == 2 && k.Down == 2) // cousin
}

// canSetDeath: date of death / deceased – staff, plus children, grandchildren, nieces/nephews and cousins of the
// person (isDescendantKin); never for oneself.
func (c *famCtx) canSetDeath(p *family.Person) bool {
	if c.guest() || c.isMe(p.ID) {
		return false
	}
	return c.staff() || (c.canEdit(p) && c.isDescendantKin(p))
}

func (c *famCtx) canPhoto(p *family.Person) bool {
	if c.guest() {
		return false
	}
	if c.admin || c.mod || c.isMe(p.ID) { // moderators: like admins for person data and photos
		return true
	}
	if c.ownLogin(p) {
		return false
	}
	return c.inEditRange(p) || c.isDescendantKin(p) || (p.IsMinor(c.now) && c.isParentOf(p.ID)) // children in range included
}

func (c *famCtx) canDeletePerson(p *family.Person) bool {
	if c.guest() {
		return false
	}
	if c.admin || c.isMe(p.ID) || c.guardian(p) {
		return true
	}
	// the contributor may undo a mistake: own person without login, unconfirmed, within 24 h
	row := c.rows[p.ID]
	return p.UserID == nil && row.CreatedBy != nil && *row.CreatedBy == c.userID && row.ConfirmedAt == nil &&
		c.now.Sub(row.CreatedAt) < familyOwnDeleteWindow
}

// touches: the relation involves the viewer's own person.
func (c *famCtx) touches(r store.FamilyRelation) bool { return c.isMe(r.AID) || c.isMe(r.BID) }

func (c *famCtx) canDeleteRelation(r store.FamilyRelation) bool {
	if c.guest() {
		return false
	}
	if c.admin || c.mod || c.touches(r) {
		return true
	}
	own := r.CreatedBy != nil && *r.CreatedBy == c.userID
	return own && (r.ConfirmedAt == nil || c.now.Sub(r.CreatedAt) < familyOwnDeleteWindow)
}

func (c *famCtx) canEditRelation(r store.FamilyRelation) bool {
	if c.guest() {
		return false
	}
	if c.admin || c.mod || c.touches(r) || (r.CreatedBy != nil && *r.CreatedBy == c.userID) {
		return true
	}
	// children may complete the marriages of their parents (wedding dates, "wedding_dates" to-do)
	return r.Kind == family.RelPartner && (c.isChildOf(r.AID) || c.isChildOf(r.BID))
}

// isChildOf: id is a stored parent of the viewer's person.
func (c *famCtx) isChildOf(id uuid.UUID) bool {
	return c.me != nil && slices.Contains(c.g.Parents(c.me.ID), id)
}

// canConfirm: concerned person (linked user of a or b, or a parent of a minor involved – not the creator)
// or admin.
func (c *famCtx) canConfirm(r store.FamilyRelation) bool {
	if c.guest() {
		return false
	}
	if c.admin {
		return true
	}
	if r.CreatedBy != nil && *r.CreatedBy == c.userID {
		return false
	}
	if c.touches(r) {
		return true
	}
	for _, id := range []uuid.UUID{r.AID, r.BID} {
		if p := c.g.Person(id); p != nil && p.IsMinor(c.now) && c.isParentOf(id) {
			return true
		}
	}
	return false
}

// canSeePrivate: private fields of p are visible to the viewer.
func (c *famCtx) canSeePrivate(p *family.Person) bool { return c.guardian(p) }

// ---- JSON ----

type famRef struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type famKinship struct {
	Label   string   `json:"label"`   // "deine Nichte"
	LabelEn string   `json:"labelEn"` // "your niece"
	Short   string   `json:"short"`   // "Nichte"
	ShortEn string   `json:"shortEn"` // "niece"
	Steps   int      `json:"steps"`
	Class   string   `json:"class,omitempty"` // blood | partner | affinal | godparent | godchild | pet | owner | friend | colleague | neighbor | boss | employee
	Also    []string `json:"also,omitempty"`
	AlsoEn  []string `json:"alsoEn,omitempty"`
}

// kinshipFor: the viewer's view of person id (nil if unrelated, own person or no own person).
func (c *famCtx) kinshipFor(id uuid.UUID) *famKinship {
	if c.me == nil || c.me.ID == id {
		return nil
	}
	k, ok := c.g.Kinship(c.me.ID, id)
	if !ok {
		// not related: a direct social edge ("dein Freund", "deine Chefin") still describes the person
		if soc := c.g.SocialKinship(c.me.ID, id); len(soc) > 0 {
			k = soc[0]
			k.Also = soc[1:]
			return c.kinshipJSON(k, c.g.Person(id))
		}
		return nil
	}
	return c.kinshipJSON(k, c.g.Person(id))
}

func (c *famCtx) kinshipJSON(k family.Kinship, of *family.Person) *famKinship {
	out := &famKinship{Label: c.g.LabelYour(k, "de", of), LabelEn: c.g.LabelYour(k, "en", of),
		Short: c.g.Label(k, "de", of), ShortEn: c.g.Label(k, "en", of), Steps: k.Steps, Class: kinshipClass(k)}
	for _, a := range k.Also {
		out.Also = append(out.Also, c.g.Label(a, "de", of))
		out.AlsoEn = append(out.AlsoEn, c.g.Label(a, "en", of))
	}
	return out
}

// kinshipClass: coarse category of a relationship (the tree colours nodes by it).
func kinshipClass(k family.Kinship) string {
	switch {
	case k.IsBlood():
		return "blood"
	case k.Direct != "":
		return k.Direct
	default:
		return "affinal"
	}
}

// seesUser: the viewer may see login id – its person is visible, or it has none yet (visibility filter).
func (c *famCtx) seesUser(id uuid.UUID) bool {
	p := c.g.PersonByUser(id)
	return p == nil || c.sees(p.ID)
}

// creator: attribution ("created by"); with the visibility filter only logins the viewer may see (seesUser).
func (c *famCtx) creator(id *uuid.UUID) *famRef {
	if id == nil || !c.seesUser(*id) {
		return nil
	}
	return &famRef{ID: *id, Name: c.names[*id]}
}

// staff: admins and moderators (may maintain dates of death of other persons).
func (c *famCtx) staff() bool { return c.admin || c.mod }

// deathDateFor: never shown on one's own person (the field only exists for others). Partial dates in their API
// form ("YYYY-MM-DD" | "--MM-DD" | "YYYY"), with the precision.
func (c *famCtx) deathDateFor(p *family.Person) (date, precision *string) {
	if c.me != nil && c.me.ID == p.ID {
		return nil, nil
	}
	return family.PDateString(p.Death), family.PDatePrecision(p.Death)
}

// olderFirst: sort order by birth (dates without a year last; year-only dates count from January 1), then by name.
func olderFirst(a, b *family.Person) bool {
	ab, bb := a.BirthAt(), b.BirthAt()
	if (ab == nil) != (bb == nil) {
		return ab != nil
	}
	if ab != nil && !ab.Equal(*bb) {
		return ab.Before(*bb)
	}
	return a.DisplayName() < b.DisplayName()
}

// parsePDate: a partial person date of the API ("YYYY-MM-DD" | "--MM-DD" | "YYYY"; nil or "" → nil).
func parsePDate(s *string) (*family.PDate, bool) {
	if s == nil {
		return nil, true
	}
	d, err := family.ParsePDate(*s)
	return d, err == nil
}

// personJSON: full record (private fields filtered for unprivileged viewers).
func (c *famCtx) personJSON(p *family.Person) map[string]any {
	row := c.rows[p.ID]
	priv := c.canSeePrivate(p)
	hide := func(field string) bool { return !priv && p.IsPrivate(field) }
	deathDate, deathPrecision := c.deathDateFor(p)
	out := map[string]any{
		"id": p.ID, "kind": p.Kind, "userId": p.UserID, "hasLogin": p.UserID != nil,
		"givenName": p.GivenName, "middleName": p.MiddleName, "showMiddleName": p.ShowMiddle, "surname": p.Surname,
		"maidenName": p.MaidenName, "nickname": p.Nickname, "showNickname": p.ShowNickname,
		"displayName": p.DisplayName(), "gender": p.Gender, "residence": p.Residence,
		"birthDate": family.PDateString(p.Birth), "birthPrecision": family.PDatePrecision(p.Birth),
		"deathDate": deathDate, "deathPrecision": deathPrecision, "deceased": p.Deceased,
		"profession": p.Profession, "species": p.Species, "photo": nilIfBlank(p.PhotoKey),
		"privateFields": orEmpty(p.PrivateFields), "excluded": p.Excluded, "confirmed": p.Confirmed,
		"createdBy": c.creator(row.CreatedBy), "createdAt": row.CreatedAt, "source": row.Source,
		"kinship": c.kinshipFor(p.ID), "minor": p.IsMinor(c.now), "notRecorded": c.notRecordedJSON(p),
	}
	// gender prefilled from the Gesichts-Match photo estimate, not confirmed yet: only for the person and staff
	if priv && row.GenderSource != nil && *row.GenderSource == store.GenderSrcPhoto {
		out["genderSuggested"] = true
	}
	if hide(family.FieldBirthDate) {
		out["birthDate"], out["birthPrecision"] = nil, nil
	}
	if hide(family.FieldResidence) {
		out["residence"] = ""
	}
	if hide(family.FieldProfession) {
		out["profession"] = ""
	}
	if hide(family.FieldPhoto) {
		out["photo"] = nil
	}
	if hide(family.FieldMiddleName) {
		out["middleName"] = ""
	}
	if !priv {
		out["privateFields"] = []string{} // which fields are hidden is none of the viewer's business
		if !c.admin {
			delete(out, "excluded")
		}
	}
	if p.IsPet() {
		out["owners"] = c.visibleOwners(p.ID)
	}
	if c.isKid(p) {
		out["kids"] = true
	}
	return out
}

// isKid: the person's login has kids mode on (teddy next to the name).
func (c *famCtx) isKid(p *family.Person) bool { return p.UserID != nil && c.kids[*p.UserID] }

func nilIfBlank(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// missingFields: what is missing for the person (to-do dots in the list).
func (c *famCtx) missingFields(p *family.Person) []string {
	m := []string{}
	if p.PhotoKey == "" && !p.IsPrivate(family.FieldPhoto) && !c.notRecorded(p.ID, aspectPhoto) {
		m = append(m, "photo")
	}
	if p.IsPet() {
		if len(c.g.Owners(p.ID)) == 0 && !c.notRecorded(p.ID, aspectOwner) {
			m = append(m, "owner")
		}
		return m
	}
	if p.Birth == nil && !c.notRecorded(p.ID, aspectBirthday) { // a partial birth date counts as known
		m = append(m, "birthDate")
	}
	if !p.Deceased && p.Residence == "" && !p.IsMinor(c.now) {
		m = append(m, "residence")
	}
	if len(c.missingParentAspects(p.ID)) > 0 {
		if gen, ok := c.g.Generation(p.ID); !ok || gen > 0 {
			m = append(m, "parents")
		}
	}
	return m
}

// listRow: GET /api/family/persons row.
func (c *famCtx) listRow(p *family.Person) map[string]any {
	priv := c.canSeePrivate(p)
	row := map[string]any{
		"id": p.ID, "kind": p.Kind, "displayName": p.DisplayName(), "givenName": p.GivenName, "surname": p.Surname,
		"nickname": p.Nickname, "showNickname": p.ShowNickname, "gender": p.Gender, "birthYear": family.PDateYear(p.Birth), "deathYear": family.PDateYear(p.Death), "deceased": p.Deceased,
		"photo": nilIfBlank(p.PhotoKey), "species": p.Species, "hasLogin": p.UserID != nil, "confirmed": p.Confirmed,
		"missing": c.missingFields(p), "generation": nil, "household": c.householdJSON(p.ID),
	}
	if k := c.kinshipFor(p.ID); k != nil {
		row["kinship"] = k
	} else {
		row["kinship"] = nil
	}
	if gen, ok := c.g.Generation(p.ID); ok {
		row["generation"] = gen
	}
	if !priv && p.IsPrivate(family.FieldBirthDate) {
		row["birthYear"] = nil
	}
	if !priv && p.IsPrivate(family.FieldPhoto) {
		row["photo"] = nil
	}
	if p.IsPet() {
		row["owners"] = c.visibleOwners(p.ID)
	}
	if c.isKid(p) {
		row["kids"] = true
	}
	if c.admin {
		r := c.rows[p.ID]
		row["source"] = r.Source
		row["relationCount"] = len(c.g.RelationsOf(p.ID))
		row["createdBy"] = c.creator(r.CreatedBy)
		row["excluded"] = p.Excluded
		row["email"] = ""
		row["userId"] = p.UserID
		row["loginUsed"] = c.ownLogin(p) // a login that was used already (Admin → Users: not linkable any more)
		if p.UserID != nil {
			row["email"] = c.emails[*p.UserID]
		}
	}
	return row
}

// relationLabel: label of the other person of an edge from the perspective of `from`.
func (c *famCtx) relationKinship(r store.FamilyRelation, from uuid.UUID) family.Kinship {
	other := r.BID
	if r.BID == from {
		other = r.AID
	}
	switch r.Kind {
	case family.RelParent:
		if other == r.AID {
			return family.Kinship{Up: 1, Steps: 1}
		}
		return family.Kinship{Down: 1, Steps: 1}
	case family.RelPartner:
		return family.Kinship{Direct: family.DirectPartner, Married: r.Married, Current: r.Status != family.StatusFormer, Steps: 1}
	case family.RelSibling:
		return family.Kinship{Up: 1, Down: 1, Half: r.Half, Steps: 2}
	case family.RelGodparent:
		if other == r.AID {
			return family.Kinship{Direct: family.DirectGodparent, Steps: 2}
		}
		return family.Kinship{Direct: family.DirectGodchild, Steps: 2}
	case family.RelOwner:
		if other == r.AID {
			return family.Kinship{Direct: family.DirectOwner, Steps: 1}
		}
		return family.Kinship{Direct: family.DirectPet, Steps: 1}
	case family.RelFriend, family.RelColleague, family.RelNeighbor, family.RelBoss:
		return family.SocialDirect(family.Social{Other: other, Kind: r.Kind, Boss: r.Kind == family.RelBoss && other == r.AID})
	}
	return family.Kinship{}
}

// relationJSON: an edge (from = perspective for the label and "other"; uuid.Nil = a's perspective).
func (c *famCtx) relationJSON(r store.FamilyRelation, from uuid.UUID) map[string]any {
	if from == uuid.Nil {
		from = r.AID
	}
	other := r.BID
	if r.BID == from {
		other = r.AID
	}
	op := c.g.Person(other)
	k := c.relationKinship(r, from)
	label := map[string]string{}
	var otherJSON any
	if op != nil {
		label["de"], label["en"] = c.g.Label(k, "de", op), c.g.Label(k, "en", op)
		photo := nilIfBlank(op.PhotoKey)
		if op.IsPrivate(family.FieldPhoto) && !c.canSeePrivate(op) {
			photo = nil
		}
		otherJSON = map[string]any{"id": op.ID, "name": op.DisplayName(), "photo": photo, "deceased": op.Deceased, "kind": op.Kind, "gender": op.Gender}
	}
	return map[string]any{
		"id": r.ID, "kind": r.Kind, "aId": r.AID, "bId": r.BID, "status": r.Status, "married": r.Married,
		"civilDate": dateStr(r.CivilDate), "churchDate": dateStr(r.ChurchDate), "noCivil": r.NoCivil, "noChurch": r.NoChurch, "half": r.Half,
		"label": label, "other": otherJSON, "createdBy": c.creator(r.CreatedBy), "createdAt": r.CreatedAt,
		"confirmed": r.ConfirmedAt != nil, "disputed": r.DisputedBy != nil,
		"canDelete": c.canDeleteRelation(r), "canEdit": c.canEditRelation(r), "canConfirm": c.canConfirm(r),
		"witnesses": c.witnessesJSON(r),
	}
}

// relationWitnesses: the wedding witnesses of a marriage the viewer sees (none for other relations).
func (c *famCtx) relationWitnesses(r store.FamilyRelation) []uuid.UUID {
	if !r.ToFamily().HasWitnesses() {
		return nil
	}
	var out []uuid.UUID
	for _, id := range c.witnesses[r.ID] {
		if c.person(id) != nil {
			out = append(out, id)
		}
	}
	return out
}

// witnessesJSON: [{id, name, photo, gender}] of the visible wedding witnesses of a marriage.
func (c *famCtx) witnessesJSON(r store.FamilyRelation) []map[string]any {
	out := []map[string]any{}
	for _, id := range c.relationWitnesses(r) {
		p := c.g.Person(id)
		photo := nilIfBlank(p.PhotoKey)
		if p.IsPrivate(family.FieldPhoto) && !c.canSeePrivate(p) {
			photo = nil
		}
		out = append(out, map[string]any{"id": id, "name": p.DisplayName(), "photo": photo, "gender": p.Gender})
	}
	return out
}

// relativeRef: entry of the grouped relatives of a person page.
func (c *famCtx) relativeRef(id uuid.UUID, label string) map[string]any {
	p := c.g.Person(id)
	photo := nilIfBlank(p.PhotoKey)
	if p.IsPrivate(family.FieldPhoto) && !c.canSeePrivate(p) {
		photo = nil
	}
	return map[string]any{"id": id, "name": p.DisplayName(), "photo": photo, "label": label, "deceased": p.Deceased, "kind": p.Kind}
}

// relatives groups everyone related to the person (labels relative to the person, German + English).
func (c *famCtx) relatives(id uuid.UUID, lang string) map[string][]map[string]any {
	groups := map[string][]map[string]any{}
	for _, g := range []string{"parents", "siblings", "partners", "children", "grandparents", "grandchildren",
		"auntsUncles", "niecesNephews", "cousins", "inLaws", "godparents", "godchildren", "pets", "owners",
		"bosses", "employees", "colleagues", "friends", "neighbors"} {
		groups[g] = []map[string]any{}
	}
	add := func(group string, oid uuid.UUID, k family.Kinship) {
		groups[group] = append(groups[group], c.relativeRef(oid, c.g.Label(k, lang, c.g.Person(oid))))
	}
	all := c.g.KinshipAll(id)
	ids := make([]uuid.UUID, 0, len(all))
	for oid := range all {
		if c.sees(oid) {
			ids = append(ids, oid)
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := c.g.Person(ids[i]), c.g.Person(ids[j])
		return olderFirst(a, b)
	})
	for _, oid := range ids {
		k := all[oid]
		for _, kk := range append([]family.Kinship{k}, k.Also...) {
			switch {
			case kk.Direct == family.DirectPartner:
				add("partners", oid, kk)
			case kk.Direct == family.DirectGodparent:
				add("godparents", oid, kk)
			case kk.Direct == family.DirectGodchild:
				add("godchildren", oid, kk)
			case kk.Direct == family.DirectPet:
				add("pets", oid, kk)
			case kk.Direct == family.DirectOwner:
				add("owners", oid, kk)
			case kk.Affinal != "":
				add("inLaws", oid, kk)
			case kk.Up == 1 && kk.Down == 0:
				add("parents", oid, kk)
			case kk.Up == 0 && kk.Down == 1:
				add("children", oid, kk)
			case kk.Up == 1 && kk.Down == 1:
				add("siblings", oid, kk)
			case kk.Down == 0:
				add("grandparents", oid, kk)
			case kk.Up == 0:
				add("grandchildren", oid, kk)
			case kk.Down == 1:
				add("auntsUncles", oid, kk)
			case kk.Up == 1:
				add("niecesNephews", oid, kk)
			default:
				add("cousins", oid, kk)
			}
		}
	}
	// social edges (direct only, no inference), oldest first like the relatives
	socialGroup := map[string]string{family.DirectBoss: "bosses", family.DirectEmployee: "employees",
		family.DirectColleague: "colleagues", family.DirectFriend: "friends", family.DirectNeighbor: "neighbors"}
	soc := slices.DeleteFunc(c.g.SocialOf(id), func(s family.Social) bool { return !c.sees(s.Other) })
	sort.SliceStable(soc, func(i, j int) bool {
		a, b := c.g.Person(soc[i].Other), c.g.Person(soc[j].Other)
		return olderFirst(a, b)
	})
	for _, s := range soc {
		k := family.SocialDirect(s)
		add(socialGroup[k.Direct], s.Other, k)
	}
	return groups
}

// ---- input ----

// personInput: POST/PUT body (nil = unchanged on PUT).
type personInput struct {
	Kind          *string   `json:"kind"`
	GivenName     *string   `json:"givenName"`
	MiddleName    *string   `json:"middleName"`
	ShowMiddle    *bool     `json:"showMiddleName"` // middle name is part of the display name
	Surname       *string   `json:"surname"`
	MaidenName    *string   `json:"maidenName"`
	Nickname      *string   `json:"nickname"`     // optional Spitzname; "" clears (pets: ignored)
	ShowNickname  *bool     `json:"showNickname"` // the display name uses the nickname instead of the given name
	Gender        *string   `json:"gender"`
	ConfirmGender bool      `json:"confirmGender"` // confirm a gender prefilled from the photo unchanged
	Residence     *string   `json:"residence"`
	BirthDate     *string   `json:"birthDate"` // "YYYY-MM-DD" | "--MM-DD" (day/month) | "YYYY" (year only); "" clears
	DeathDate     *string   `json:"deathDate"` // same forms as birthDate
	Deceased      *bool     `json:"deceased"`  // staff only, never for oneself (like deathDate)
	Profession    *string   `json:"profession"`
	Species       *string   `json:"species"`
	PrivateFields *[]string `json:"privateFields"`
	Excluded      *bool     `json:"excluded"`
	Self          bool      `json:"self"` // POST: create my own person (linked to me, no points; optional relation, e.g. to the inviter)
	Relation      *struct {
		Kind    string    `json:"kind"`    // UI vocabulary: the NEW person is <kind> of otherId
		OtherID uuid.UUID `json:"otherId"` //
		Married *bool     `json:"married"`
		Status  string    `json:"status"`
		Civil   *string   `json:"civilDate"`
		Church  *string   `json:"churchDate"`
		Half    bool      `json:"half"`
	} `json:"relation"`
	Force bool `json:"force"` // skip the plausibility rules of the first relation (family.IsSoft) – anyone
}

func parseDate(s *string) (*time.Time, bool) {
	if s == nil || strings.TrimSpace(*s) == "" {
		return nil, true
	}
	v := strings.TrimSpace(*s)
	if len(v) > 10 {
		v = v[:10]
	}
	t, err := time.Parse("2006-01-02", v)
	if err != nil {
		return nil, false
	}
	return &t, true
}

func trimPtr(dst *string, src *string) {
	if src != nil {
		*dst = strings.TrimSpace(*src)
	}
}

// apply writes the sent fields onto p; returns invalid field codes.
func (in personInput) apply(p *store.FamilyPerson, today time.Time) []string {
	var codes []string
	trimPtr(&p.Kind, in.Kind)
	trimPtr(&p.GivenName, in.GivenName)
	trimPtr(&p.MiddleName, in.MiddleName)
	trimPtr(&p.Surname, in.Surname)
	trimPtr(&p.MaidenName, in.MaidenName)
	trimPtr(&p.Nickname, in.Nickname)
	trimPtr(&p.Gender, in.Gender)
	trimPtr(&p.Residence, in.Residence)
	trimPtr(&p.Profession, in.Profession)
	trimPtr(&p.Species, in.Species)
	if p.Gender == "w" { // German UI letter
		p.Gender = family.GenderFemale
	}
	p.GenderConfirm = in.ConfirmGender
	if in.BirthDate != nil {
		d, ok := parsePDate(in.BirthDate)
		if !ok {
			codes = append(codes, "invalid_birth_date")
		}
		p.Birth = d
	}
	if in.DeathDate != nil {
		d, ok := parsePDate(in.DeathDate)
		if !ok {
			codes = append(codes, "invalid_death_date")
		}
		p.Death = d
	}
	if in.Deceased != nil { // flag without date; a known date of death implies deceased anyway (IsDeceased)
		p.Deceased = *in.Deceased
	}
	if in.ShowMiddle != nil {
		p.ShowMiddle = *in.ShowMiddle
	}
	if in.ShowNickname != nil {
		p.ShowNickname = *in.ShowNickname
	}
	if in.PrivateFields != nil {
		p.PrivateFields = dedupe(*in.PrivateFields)
	}
	if in.Excluded != nil {
		p.Excluded = *in.Excluded
	}
	if p.Kind == family.KindPet { // pets: no person-only fields
		p.MiddleName, p.MaidenName, p.Profession, p.Residence, p.Nickname = "", "", "", "", ""
		p.ShowMiddle, p.ShowNickname = false, false
		p.Gender = family.GenderNeutral
	} else {
		p.Species = ""
	}
	if p.Nickname == "" { // the flag only means something with a nickname
		p.ShowNickname = false
	}
	return append(codes, family.ValidatePerson(p.ToFamily(), today)...)
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func invalidPerson(codes []string) error {
	return httpErr{status: 400, code: "invalid_person", extra: map[string]any{"fields": codes}}
}

// ---- handlers: persons ----

func (s *Server) familyPersons(w http.ResponseWriter, r *http.Request) {
	s.listFamilyPersons(w, r, false)
}
func (s *Server) adminFamilyPersons(w http.ResponseWriter, r *http.Request) {
	s.listFamilyPersons(w, r, true)
}

func (s *Server) listFamilyPersons(w http.ResponseWriter, r *http.Request, admin bool) {
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	withoutLogin := r.URL.Query().Get("withoutLogin") == "true"
	kind := r.URL.Query().Get("kind")
	var out []map[string]any
	_ = s.withFamily(w, r, admin, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		ids := make([]uuid.UUID, 0, len(c.rows))
		for id := range c.rows {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool {
			a, b := c.rows[ids[i]], c.rows[ids[j]]
			if x, y := strings.ToLower(a.Surname), strings.ToLower(b.Surname); x != y {
				return x < y
			}
			return strings.ToLower(a.GivenName) < strings.ToLower(b.GivenName)
		})
		out = []map[string]any{}
		for _, id := range ids {
			p := c.person(id)
			if p == nil || withoutLogin && p.UserID != nil || kind != "" && p.Kind != kind {
				continue
			}
			if q != "" && !strings.Contains(strings.ToLower(p.DisplayName()+" "+p.GivenName+" "+p.MaidenName+" "+p.Nickname), q) {
				continue
			}
			out = append(out, c.listRow(p))
		}
		return nil
	}) && writeOK(w, map[string]any{"persons": out})
}

// writeOK writes 200 JSON and returns true (for chaining after withFamily).
func writeOK(w http.ResponseWriter, v any) bool {
	writeJSON(w, 200, v)
	return true
}

func (s *Server) familyPerson(w http.ResponseWriter, r *http.Request) { s.getFamilyPerson(w, r, false) }
func (s *Server) adminFamilyPerson(w http.ResponseWriter, r *http.Request) {
	s.getFamilyPerson(w, r, true)
}

func (s *Server) getFamilyPerson(w http.ResponseWriter, r *http.Request, admin bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	lang := langOf(r)
	var out map[string]any
	_ = s.withFamily(w, r, admin, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		p := c.person(id)
		if p == nil {
			return store.ErrNotFound
		}
		rels := []map[string]any{}
		for _, fr := range c.g.RelationsOf(id) {
			if rel, ok := c.relation(fr.ID); ok {
				rels = append(rels, c.relationJSON(rel, id))
			}
		}
		out = map[string]any{"person": c.personJSON(p), "relations": rels, "relatives": c.relatives(id, lang),
			"canEdit": c.canEdit(p), "canDelete": c.canDeletePerson(p), "canPhoto": c.canPhoto(p), "canSetDeath": c.canSetDeath(p),
			"canPrivacy": c.guardian(p), "canConfirm": !c.guest() && (c.isMe(id) || c.admin || (p.IsMinor(c.now) && c.isParentOf(id)))}
		if comp := c.completenessJSON(p); comp != nil { // "Kinder: vollständig" (family_completeness.go)
			out["completeness"] = comp
		}
		return nil
	}) && writeOK(w, out)
}

// langOf: "en" if requested via ?lang=en or Accept-Language, else "de".
func langOf(r *http.Request) string {
	if l := r.URL.Query().Get("lang"); l == "en" || l == "de" {
		return l
	}
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Accept-Language")), "en") {
		return "en"
	}
	return "de"
}

func (s *Server) createFamilyPerson(w http.ResponseWriter, r *http.Request) {
	s.postFamilyPerson(w, r, false)
}
func (s *Server) adminCreateFamilyPerson(w http.ResponseWriter, r *http.Request) {
	s.postFamilyPerson(w, r, true)
}

func (s *Server) postFamilyPerson(w http.ResponseWriter, r *http.Request, admin bool) {
	var in personInput
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	p := principal(r)
	if !admin && !s.familyWriteAllowed(w, r, true) {
		return
	}
	var res familyWriteResult
	var kidsCh game.KidsChange
	ok := s.withFamily(w, r, admin, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		if err := c.requireWriter(); err != nil {
			return err
		}
		row := store.FamilyPerson{Kind: family.KindPerson, Gender: family.GenderNeutral, CreatedBy: &p.UserID,
			Source: store.FamilySourceManual}
		if admin {
			row.Source = store.FamilySourceAdmin
		}
		row.ModPending = c.needsModeration() && !in.Self // the own person isn't moderated
		if in.Self {
			if c.me != nil {
				return errStatus(409, "already_linked")
			}
			if c.user.ID == uuid.Nil {
				return errStatus(403, "forbidden")
			}
			row.UserID = &p.UserID
			now := time.Now()
			row.ConfirmedAt = &now
		}
		// the relation kind presets the gender of the new person ("Mutter" → f)
		if in.Relation != nil && (in.Gender == nil || *in.Gender == "" || *in.Gender == "x") {
			if g := genderFromRelKind(in.Relation.Kind); g != "" {
				in.Gender = &g
			}
		}
		if in.Self { // date of death / deceased: never for oneself; others: checked once the relation exists (canSetDeath)
			in.DeathDate, in.Deceased = nil, nil
		}
		deathAsked := !c.staff() && (in.DeathDate != nil || in.Deceased != nil)
		if codes := in.apply(&row, c.now); len(codes) > 0 {
			return invalidPerson(codes)
		}
		if !in.Self && !admin && !c.admin && in.Relation == nil {
			return errStatus(409, "relation_required")
		}
		if row.Kind == family.KindPet && in.Relation != nil && !oneOf(in.Relation.Kind, "pet") {
			return errStatus(409, family.ErrPetRelation)
		}
		if dup, err := store.FindDuplicatePerson(ctx, tx, row.GivenName, row.Surname, row.Birth, uuid.Nil); err != nil {
			return err
		} else if dup != uuid.Nil && row.Kind == family.KindPerson {
			return httpErr{status: 409, code: "duplicate_person", extra: map[string]any{"existingId": dup}}
		}
		// plan: a person without login is a new people record (own person: the user row already counts)
		if row.UserID == nil {
			if err := plansCheckNewObject(ctx, tx, c.t); err != nil {
				return err
			}
		}
		created, err := store.InsertFamilyPerson(ctx, tx, c.t.ID, row)
		if err != nil {
			return err
		}
		res.person = created
		// first relation (validated against the graph incl. the new person)
		if in.Relation != nil {
			fp := created.ToFamily()
			c.addPerson(created, fp)
			rin := relationInput{Kind: in.Relation.Kind, PersonID: created.ID, OtherID: in.Relation.OtherID,
				Married: in.Relation.Married, Status: in.Relation.Status, Civil: in.Relation.Civil, Church: in.Relation.Church,
				Half: in.Relation.Half, Force: in.Force, noPoints: in.Self}
			if err := s.createRelations(ctx, tx, c, rin, &res); err != nil {
				return err
			}
		}
		// points: +50 for the new person (players only, never for the own person)
		if !in.Self {
			res.points, res.reason = s.awardFamily(ctx, tx, c, &res, store.ContribPerson, created.ID,
				personFP(created), familyPersonPoints)
		} else {
			res.reason = "self"
			// a new player under 14 starts in kids mode
			if kidsCh, err = game.KidsOnJoin(ctx, tx, c.t, c.userID); err != nil {
				return err
			}
		}
		if err := c.reload(ctx, tx); err != nil {
			return err
		}
		if deathAsked && !c.canSetDeath(c.g.Person(created.ID)) { // not a descendant, niece/nephew or cousin: dropped
			created.Death, created.Deceased = nil, false
			if _, err := store.UpdateFamilyPerson(ctx, tx, created); err != nil {
				return err
			}
			if err := c.reload(ctx, tx); err != nil {
				return err
			}
		}
		res.json = map[string]any{"person": c.personJSON(c.g.Person(created.ID))}
		return nil
	})
	if !ok {
		return
	}
	s.afterFamilyWrite(r, res)
	s.Engine.AfterKidsChange(r.Context(), tenantFrom(r.Context()), p.UserID, kidsCh)
	out := res.json
	out["points"] = res.totalPoints()
	if res.points == 0 && res.reason != "" {
		out["reason"] = res.reason
	} else if res.relReason != "" {
		out["reason"] = res.relReason
	}
	if len(res.relations) > 0 {
		out["relation"] = res.relations[0]
		out["relations"] = res.relations
	}
	if len(res.warnings) > 0 {
		out["warnings"] = res.warnings
	}
	writeJSON(w, 201, out)
}

func genderFromRelKind(kind string) string {
	switch kind {
	case "mother", "daughter", "sister", "godmother", "wife":
		return family.GenderFemale
	case "father", "son", "brother", "godfather", "husband":
		return family.GenderMale
	}
	return ""
}

// personFP: contribution fingerprint of a person (pets: name + species).
func personFP(p store.FamilyPerson) string {
	if p.Kind == family.KindPet {
		return "pet|" + strings.ToLower(strings.TrimSpace(p.GivenName)) + "|" + strings.ToLower(strings.TrimSpace(p.Species))
	}
	return store.PersonFingerprint(p.GivenName, p.Surname, p.Birth)
}

// addPerson adds a freshly inserted person to the context (graph rebuilt).
func (c *famCtx) addPerson(row store.FamilyPerson, _ family.Person) {
	c.rows[row.ID] = row
	if c.fresh == nil {
		c.fresh = map[uuid.UUID]bool{}
	}
	c.fresh[row.ID] = true
	c.rebuild()
}

// markFresh makes person id visible within this request (like persons created in it, or the inviter before the own
// person exists).
func (c *famCtx) markFresh(id uuid.UUID) {
	if c.fresh == nil {
		c.fresh = map[uuid.UUID]bool{}
	}
	c.fresh[id] = true
}

// inviterPerson: the person of the login whose invite link the viewer signed up with – only while the viewer has
// no own person yet (first login, "Wer bist du?"); nil without referral or when the inviter has no person.
// Visibility is not checked: the "invited" anchor makes it visible as soon as the own person exists.
func (c *famCtx) inviterPerson(ctx context.Context, tx pgx.Tx) (*family.Person, error) {
	if c.me != nil || c.userID == uuid.Nil {
		return nil, nil
	}
	inviter, err := store.InviterOf(ctx, tx, c.userID)
	if err != nil || inviter == uuid.Nil {
		return nil, err
	}
	p := c.g.PersonByUser(inviter)
	if p == nil || p.Kind != family.KindPerson {
		return nil, nil
	}
	return p, nil
}

func (c *famCtx) rebuild() {
	fp := make([]family.Person, 0, len(c.rows))
	for _, p := range c.rows {
		fp = append(fp, p.ToFamily())
	}
	fr := make([]family.Relation, 0, len(c.rels))
	for _, r := range c.rels {
		fr = append(fr, r.ToFamily())
	}
	c.g = family.NewWithMarks(fp, fr, c.marks)
	c.me = c.g.PersonByUser(c.userID)
}

// reload re-reads persons and relations (after writes).
func (c *famCtx) reload(ctx context.Context, tx pgx.Tx) error {
	persons, err := store.ListFamilyPersons(ctx, tx)
	if err != nil {
		return err
	}
	rels, err := store.ListFamilyRelations(ctx, tx)
	if err != nil {
		return err
	}
	if c.marks, err = store.ListFamilyMarks(ctx, tx); err != nil {
		return err
	}
	c.rows, c.rels = map[uuid.UUID]store.FamilyPerson{}, map[uuid.UUID]store.FamilyRelation{}
	for _, p := range persons {
		c.rows[p.ID] = p
	}
	for _, r := range rels {
		c.rels[r.ID] = r
	}
	c.rebuild()
	if c.witnesses, err = store.FamilyWitnesses(ctx, tx); err != nil {
		return err
	}
	return c.loadNotRecorded(ctx, tx)
}

// requireWriter: guests never write; employees (not unlocked yet) neither – admins always.
func (c *famCtx) requireWriter() error {
	if c.adminMode || c.admin {
		return nil
	}
	if c.guest() {
		return errStatus(403, "guest")
	}
	if !store.CanPlay(c.user.Role) || c.user.UserOptOut || c.user.AdminOptOut {
		return errStatus(403, "not_released")
	}
	return nil
}

// familyWriteAllowed: rate limits for player writes (429 too_many_writes).
func (s *Server) familyWriteAllowed(w http.ResponseWriter, r *http.Request, newPerson bool) bool {
	uid := principal(r).UserID.String()
	if s.limit(r.Context(), "fw:"+uid, familyWritesPerHour, time.Hour) ||
		(newPerson && s.limit(r.Context(), "fwp:"+uid, familyPersonsPerDay, 24*time.Hour)) {
		writeErr(w, http.StatusTooManyRequests, "too_many_writes")
		return false
	}
	return true
}

func (s *Server) updateFamilyPerson(w http.ResponseWriter, r *http.Request) {
	s.putFamilyPerson(w, r, false)
}
func (s *Server) adminUpdateFamilyPerson(w http.ResponseWriter, r *http.Request) {
	s.putFamilyPerson(w, r, true)
}

func (s *Server) putFamilyPerson(w http.ResponseWriter, r *http.Request, admin bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var in personInput
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	if !admin && !s.familyWriteAllowed(w, r, false) {
		return
	}
	var out map[string]any
	var res familyWriteResult
	var kidsCh game.KidsChange
	ok := s.withFamily(w, r, admin, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		p := c.person(id)
		if p == nil {
			return store.ErrNotFound
		}
		if c.guest() {
			return errStatus(403, "guest")
		}
		if !c.canEdit(p) {
			return errStatus(403, "forbidden")
		}
		if (in.PrivateFields != nil || in.Excluded != nil) && !c.guardian(p) {
			in.PrivateFields, in.Excluded = nil, nil // silently ignored for non-guardians
		}
		if in.Kind != nil && *in.Kind != p.Kind && len(c.g.RelationsOf(id)) > 0 {
			return errStatus(409, "kind_immutable") // person ↔ pet would break the edges
		}
		row := c.rows[id]
		hadBirth := row.Birth != nil
		if !c.canSetDeath(p) { // date of death / deceased: staff and the person's descendants/nieces/nephews/cousins
			in.DeathDate, in.Deceased = nil, nil
		}
		if codes := in.apply(&row, c.now); len(codes) > 0 {
			return invalidPerson(codes)
		}
		if row.Kind == family.KindPerson {
			if dup, err := store.FindDuplicatePerson(ctx, tx, row.GivenName, row.Surname, row.Birth, id); err != nil {
				return err
			} else if dup != uuid.Nil {
				return httpErr{status: 409, code: "duplicate_person", extra: map[string]any{"existingId": dup}}
			}
		}
		if _, err := store.UpdateFamilyPerson(ctx, tx, row); err != nil {
			return err
		}
		if row.Birth != nil { // a birthday after all (also partial): drop a "birthday: not recorded" mark
			if _, err := store.ClearFamilyNotRecorded(ctx, tx, id, aspectBirthday); err != nil {
				return err
			}
		}
		if row.Birth != nil && !hadBirth && c.isMe(id) { // own birth date entered for the first time: under 14 → kids mode
			var err error
			if kidsCh, err = game.KidsOnJoin(ctx, tx, c.t, c.userID); err != nil {
				return err
			}
		}
		if err := c.reload(ctx, tx); err != nil {
			return err
		}
		res.changed = true
		out = map[string]any{"person": c.personJSON(c.g.Person(id))}
		return nil
	})
	if ok {
		s.afterFamilyWrite(r, res)
		s.Engine.AfterKidsChange(r.Context(), tenantFrom(r.Context()), principal(r).UserID, kidsCh)
		writeJSON(w, 200, out)
	}
}

func (s *Server) deleteFamilyPerson(w http.ResponseWriter, r *http.Request) {
	s.delFamilyPerson(w, r, false)
}
func (s *Server) adminDeleteFamilyPerson(w http.ResponseWriter, r *http.Request) {
	s.delFamilyPerson(w, r, true)
}

// delFamilyPerson: always a soft delete (store.SoftDeleteFamilyPerson) – the person and its relations disappear
// everywhere and come back with a restore (admins: Admin → Family → Deleted); purged for good after
// store.DeletedRetention. Admins deleting a person with a login also soft-delete that account (restored and
// purged together); everyone else (own person, guardians, contributors) only removes the person and its link.
func (s *Server) delFamilyPerson(w http.ResponseWriter, r *http.Request, admin bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	pr := principal(r)
	var res familyWriteResult
	var account *uuid.UUID // login soft-deleted together with the person
	ok := s.withFamily(w, r, admin, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		p := c.person(id)
		if p == nil {
			return store.ErrNotFound
		}
		if c.guest() {
			return errStatus(403, "guest")
		}
		if !c.canDeletePerson(p) {
			return errStatus(403, "forbidden")
		}
		cascade := c.admin && p.UserID != nil && *p.UserID != pr.UserID
		if cascade {
			u, err := store.GetUser(ctx, tx, *p.UserID)
			if err != nil {
				return err
			}
			if err := canManageDeletion(pr, u); err != nil {
				return err
			}
		}
		// admins removing nonsense: revert the contributors' points (fingerprints are kept; a restore doesn't re-credit)
		if c.admin && !c.isMe(id) {
			refs := []uuid.UUID{id}
			for _, fr := range c.g.RelationsOf(id) {
				refs = append(refs, fr.ID)
			}
			if err := s.revertFamilyPoints(ctx, tx, c, refs, &res); err != nil {
				return err
			}
		}
		by := &pr.UserID
		if err := store.SoftDeleteFamilyPerson(ctx, tx, id, by, p.UserID != nil && !cascade); err != nil {
			return err
		}
		if cascade {
			if err := store.SoftDeleteUser(ctx, tx, *p.UserID, by); err != nil {
				return err
			}
			account = p.UserID
		}
		res.changed = true
		return nil
	})
	if !ok {
		return
	}
	tid := tenantIDOf(r, admin)
	if account != nil {
		s.afterUserDeleted(r.Context(), tid, *account)
	}
	slog.InfoContext(r.Context(), "audit: family person deleted", "tenant", tid, "by", pr.UserID, "person", id, "account", account,
		"critical", true)
	s.afterFamilyWrite(r, res)
	writeJSON(w, 200, map[string]any{"deleted": true, "purgeAt": store.PurgeAt(time.Now())})
}

// tenantIDOf: tenant of a family request (admin routes: ?tenant=).
func tenantIDOf(r *http.Request, admin bool) uuid.UUID {
	if admin {
		id, _ := adminTenantID(r)
		return id
	}
	return tenantFrom(r.Context()).ID
}

func (s *Server) confirmFamilyPerson(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var res familyWriteResult
	if s.withFamily(w, r, false, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		p := c.person(id)
		if p == nil {
			return store.ErrNotFound
		}
		if c.guest() || !(c.isMe(id) || c.admin || (p.IsMinor(c.now) && c.isParentOf(id))) {
			return errStatus(403, "forbidden")
		}
		res.changed = true
		return store.ConfirmFamilyPerson(ctx, tx, id)
	}) {
		s.afterFamilyWrite(r, res)
		writeJSON(w, 200, map[string]any{"confirmed": true})
	}
}

// familyKinship: GET /api/family/persons/{id}/kinship/{otherId} – how other is related to id.
func (s *Server) familyKinship(w http.ResponseWriter, r *http.Request) {
	a, err1 := uuid.Parse(chi.URLParam(r, "id"))
	b, err2 := uuid.Parse(chi.URLParam(r, "otherId"))
	if err1 != nil || err2 != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var out map[string]any
	_ = s.withFamily(w, r, false, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		if c.person(a) == nil || c.person(b) == nil {
			return store.ErrNotFound
		}
		k, ok := c.g.Kinship(a, b)
		if !ok {
			out = map[string]any{"related": false, "label": "", "labelEn": "", "steps": nil, "also": []string{}, "alsoEn": []string{}}
			return nil
		}
		of := c.g.Person(b)
		kj := c.kinshipJSON(k, of)
		out = map[string]any{"related": true, "label": kj.Short, "labelEn": kj.ShortEn, "steps": k.Steps,
			"also": orEmpty(kj.Also), "alsoEn": orEmpty(kj.AlsoEn)}
		return nil
	}) && writeOK(w, out)
}

// familyOptions: distinct values for autocomplete (visibility filter: only values of persons the viewer sees).
func (s *Server) familyOptions(w http.ResponseWriter, r *http.Request) {
	t, ok := s.familyTenant(w, r, false)
	if !ok {
		return
	}
	if t.FamilyVisibilityOn() {
		var o store.FamilyOptions
		_ = s.withFamily(w, r, false, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
			o = c.options()
			return nil
		}) && writeOK(w, o)
		return
	}
	var o store.FamilyOptions
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		o, e = store.LoadFamilyOptions(r.Context(), tx)
		return e
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, o)
}

// options: store.LoadFamilyOptions computed from the persons the viewer sees.
func (c *famCtx) options() store.FamilyOptions {
	sets := [4]map[string]bool{{}, {}, {}, {}}
	for id, p := range c.g.Persons {
		if !c.sees(id) {
			continue
		}
		for i, v := range []string{p.Profession, p.Species, p.Residence, p.Surname} {
			if v != "" {
				sets[i][v] = true
			}
		}
	}
	list := func(m map[string]bool) []string {
		out := make([]string, 0, len(m))
		for v := range m {
			out = append(out, v)
		}
		sort.Strings(out)
		if len(out) > 200 {
			out = out[:200]
		}
		return out
	}
	return store.FamilyOptions{Professions: list(sets[0]), Species: list(sets[1]), Residences: list(sets[2]), Surnames: list(sets[3])}
}

// familyTree: compact nodes/edges (all persons the viewer sees; the frontend lays them out). kinship is always the viewer's view;
// ?ref=<personId> adds "rel" per node: how that node is related to the reference person (interactive tree selection).
// markCreatorFallback: no visible admin person → a moderator's person, else a random person (no pets), chosen
// stably per viewer (hash of viewer + person id), so the banner always has a carrier.
func markCreatorFallback(nodes []map[string]any, rows map[uuid.UUID]store.FamilyPerson, roleOf func(store.FamilyPerson) string, viewer uuid.UUID) {
	for _, n := range nodes {
		if n["creator"] == true {
			return
		}
	}
	var best map[string]any
	var bestKey string
	for _, n := range nodes {
		id, _ := n["id"].(uuid.UUID)
		if n["kind"] == "pet" {
			continue
		}
		if roleOf(rows[id]) == store.RoleModerator {
			n["creator"] = true
			return
		}
		sum := sha256.Sum256([]byte(viewer.String() + id.String()))
		if k := hex.EncodeToString(sum[:8]); best == nil || k < bestKey {
			best, bestKey = n, k
		}
	}
	if best != nil {
		best["creator"] = true
	}
}

func (s *Server) familyTree(w http.ResponseWriter, r *http.Request) {
	rootParam := r.URL.Query().Get("root")
	refParam := r.URL.Query().Get("ref")
	// radius: show the tree at another range of the viewer for this request only (the "Wen sieht …?" check switches
	// to the maximum without touching the saved setting); clamped to FamilyRadiusMin..tenant max
	radius, _ := strconv.Atoi(r.URL.Query().Get("radius"))
	var out map[string]any
	_ = s.withFamily(w, r, false, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		if mx := familyMaxRadius(c.t); radius > 0 && mx > 0 && c.view.Filtered() {
			anchors, err := store.ListFamilyAnchors(ctx, tx)
			if err != nil {
				return err
			}
			c.view = famview.Build(c.g, anchors, c.userID, max(store.FamilyRadiusMin, min(radius, mx)))
		}
		var root any
		if id, err := uuid.Parse(rootParam); err == nil && c.person(id) != nil {
			root = id
		} else if c.me != nil {
			root = c.me.ID
		}
		var ref *uuid.UUID
		if id, err := uuid.Parse(refParam); err == nil && c.person(id) != nil {
			ref = &id
		}
		// easter egg banner ("creator", only the flag is sent): the tenant admins' persons; if the viewer sees none of
		// them (visibility filter), a moderator's person, else one random person – stable per viewer
		staff, _ := store.StaffUserRoles(ctx, tx, c.t.ID)
		roleOf := func(p store.FamilyPerson) string {
			if p.UserID == nil {
				return ""
			}
			return staff[*p.UserID]
		}
		nodes := []map[string]any{}
		for id := range c.rows {
			p := c.person(id)
			if p == nil {
				continue
			}
			priv := c.canSeePrivate(p)
			n := map[string]any{"id": id, "name": p.DisplayName(), "photo": nilIfBlank(p.PhotoKey), "gender": p.Gender,
				"kind": p.Kind, "deceased": p.Deceased, "birthYear": family.PDateYear(p.Birth), "deathYear": family.PDateYear(p.Death),
				"generation": nil, "kinship": c.kinshipFor(id), "household": c.householdJSON(id),
				"hasLogin": p.UserID != nil}
			if gen, ok := c.g.Generation(id); ok {
				n["generation"] = gen
			}
			if ref != nil {
				n["rel"] = nil
				if id != *ref {
					if k, ok := c.g.Kinship(*ref, id); ok {
						n["rel"] = c.kinshipJSON(k, p)
					}
				}
			}
			if !priv && p.IsPrivate(family.FieldPhoto) {
				n["photo"] = nil
			}
			if !priv && p.IsPrivate(family.FieldBirthDate) {
				n["birthYear"] = nil
			}
			if r := roleOf(c.rows[id]); r == store.RoleTenantAdmin || r == store.RoleSuperAdmin {
				n["creator"] = true
			}
			nodes = append(nodes, n)
		}
		sort.Slice(nodes, func(i, j int) bool { return nodes[i]["name"].(string) < nodes[j]["name"].(string) })
		markCreatorFallback(nodes, c.rows, roleOf, c.userID)
		edges := []map[string]any{}
		// social edges (friend, colleague, neighbor: unordered; boss: a = boss, b = employee; godparent: a = godparent,
		// b = godchild; witness: a = wedding witness, b = spouse – one edge per spouse) come separately: they are not
		// part of the family layout (generations) and the tree may draw or ignore them
		social := []map[string]any{}
		for _, rel := range c.g.Relations() {
			if !c.sees(rel.A) || !c.sees(rel.B) {
				continue
			}
			if family.IsSocial(rel.Kind) || rel.Kind == family.RelGodparent {
				social = append(social, map[string]any{"kind": rel.Kind, "a": rel.A, "b": rel.B})
				continue
			}
			if row, ok := c.rels[rel.ID]; ok && rel.Kind == family.RelPartner {
				for _, wid := range c.relationWitnesses(row) {
					social = append(social, map[string]any{"kind": "witness", "a": wid, "b": rel.A},
						map[string]any{"kind": "witness", "a": wid, "b": rel.B})
				}
			}
			// sibling: explicit sibling edges (siblings without stored parents) – drawn as a bracket between the two
			if rel.Kind != family.RelParent && rel.Kind != family.RelPartner && rel.Kind != family.RelOwner && rel.Kind != family.RelSibling {
				continue
			}
			edges = append(edges, map[string]any{"kind": rel.Kind, "a": rel.A, "b": rel.B, "status": rel.Status, "married": rel.Married,
				"half": rel.Half})
		}
		// hiddenCount: persons (no pets) the visibility filter hides ("+12 more relatives"; 0 = unfiltered)
		out = map[string]any{"root": root, "nodes": nodes, "edges": edges, "socialEdges": social, "hiddenCount": c.hiddenCount()}
		if hr, err := c.hiddenByRadius(ctx, tx); err != nil {
			return err
		} else if hr != nil {
			out["hiddenByRadius"] = hr // range slider in the tree: hidden persons per radius (min..max)
		}
		if ref != nil {
			out["ref"] = *ref
		}
		return nil
	}) && writeOK(w, out)
}
