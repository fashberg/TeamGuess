package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/store"
)

// familyWriteResult collects what a family write did (points to credit after the commit etc.).
type familyWriteResult struct {
	person    store.FamilyPerson
	points    int // person points
	reason    string
	relPoints int
	relReason string
	relations []map[string]any
	warnings  []string
	changed   bool
	json      map[string]any
	credits   map[uuid.UUID]int // user → points delta (leaderboard after the commit)
}

func (r familyWriteResult) totalPoints() int { return r.points + r.relPoints }

func (r *familyWriteResult) credit(user uuid.UUID, pts int) {
	if r.credits == nil {
		r.credits = map[uuid.UUID]int{}
	}
	r.credits[user] += pts
}

// afterFamilyWrite: invalidate the engine's directory cache and push leaderboard updates.
func (s *Server) afterFamilyWrite(r *http.Request, res familyWriteResult) {
	tid := tenantFrom(r.Context()).ID
	if id, ok := adminTenantID(r); ok && r.URL.Query().Get("tenant") != "" {
		tid = id
	}
	s.Engine.InvalidateDirectory(tid)
	if len(res.credits) == 0 {
		return
	}
	t, err := s.tenant(r.Context(), tid)
	if err != nil {
		return
	}
	for user, pts := range res.credits {
		if pts == 0 {
			continue
		}
		s.Board.Add(r.Context(), t, user, pts)
		s.Hub.ToTenant(r.Context(), t.ID, realtime.Event{Type: "leaderboard", Data: map[string]any{"userId": user, "points": pts}})
	}
}

func plansCheckNewObject(ctx context.Context, tx pgx.Tx, t store.Tenant) error {
	return plans.CheckNewObject(ctx, tx, t)
}

// relationInput: POST /api/family/relations body in UI vocabulary: "personId is <kind> of otherId".
type relationInput struct {
	Kind     string    `json:"kind"`
	PersonID uuid.UUID `json:"personId"`
	OtherID  uuid.UUID `json:"otherId"`
	Married  *bool     `json:"married"`
	Status   string    `json:"status"`
	Civil    *string   `json:"civilDate"`
	Church   *string   `json:"churchDate"`
	Half     bool      `json:"half"`
	Force    bool      `json:"force"` // skip the plausibility rules (family.IsSoft) – anyone, after "Trotzdem speichern"
	points   int       // contribution points of the first edge (0 = familyRelationPoints; suggestions: familySuggestionPoints)
	noPoints bool      // no contribution points (relation entered with the own person, "Wer bist du?")
}

// canonical maps the UI vocabulary to a canonical edge (A/B per family package conventions).
func (in relationInput) canonical() (family.Relation, bool) {
	r := family.Relation{ID: uuid.New()}
	p, o := in.PersonID, in.OtherID
	switch in.Kind {
	case "mother", "father", "parent":
		r.Kind, r.A, r.B = family.RelParent, p, o
	case "child", "son", "daughter":
		r.Kind, r.A, r.B = family.RelParent, o, p
	case "brother", "sister", "sibling", "half_sibling":
		r.Kind, r.A, r.B, r.Half = family.RelSibling, p, o, in.Half || in.Kind == "half_sibling"
	case "married", "husband", "wife", "spouse":
		r.Kind, r.A, r.B, r.Married, r.Status = family.RelPartner, p, o, true, family.StatusCurrent
	case "was_married", "ex_spouse":
		r.Kind, r.A, r.B, r.Married, r.Status = family.RelPartner, p, o, true, family.StatusFormer
	case "partner":
		r.Kind, r.A, r.B, r.Status = family.RelPartner, p, o, family.StatusCurrent
		if in.Married != nil {
			r.Married = *in.Married
		}
		if in.Status == family.StatusFormer {
			r.Status = family.StatusFormer
		}
	case "was_partner", "ex_partner":
		r.Kind, r.A, r.B, r.Status = family.RelPartner, p, o, family.StatusFormer
	case "godmother", "godfather", "godparent":
		r.Kind, r.A, r.B = family.RelGodparent, p, o
	case "godchild":
		r.Kind, r.A, r.B = family.RelGodparent, o, p
	case "pet":
		r.Kind, r.A, r.B = family.RelOwner, o, p
	case "owner":
		r.Kind, r.A, r.B = family.RelOwner, p, o
	case "friend", "colleague", "neighbor": // social, unordered
		r.Kind, r.A, r.B = in.Kind, p, o
	case "boss": // p is the boss of o
		r.Kind, r.A, r.B = family.RelBoss, p, o
	case "employee": // p works for o
		r.Kind, r.A, r.B = family.RelBoss, o, p
	default:
		return r, false
	}
	if r.Kind == family.RelPartner {
		r.CivilDate, _ = parseDate(in.Civil)
		r.ChurchDate, _ = parseDate(in.Church)
		if r.CivilDate != nil || r.ChurchDate != nil {
			r.Married = true
		}
	}
	return family.Normalize(r), true
}

// validateOpts: the gender implied by the UI kind ("mother" → personId is female).
func (in relationInput) validateOpts() family.ValidateOpts {
	if g := genderFromRelKind(in.Kind); g != "" {
		return family.ValidateOpts{RoleOf: in.PersonID, Role: g}
	}
	return family.ValidateOpts{}
}

// createRelations validates and stores the relation (siblings: attached to the other's parents when
// exactly one side has stored parents) and books the points for the first edge.
func (s *Server) createRelations(ctx context.Context, tx pgx.Tx, c *famCtx, in relationInput, res *familyWriteResult) error {
	rel, ok := in.canonical()
	if !ok {
		return errStatus(400, "invalid_relation_kind")
	}
	if c.person(in.PersonID) == nil || c.person(in.OtherID) == nil {
		return store.ErrNotFound
	}
	if (in.Civil != nil && *in.Civil != "") || (in.Church != nil && *in.Church != "") {
		if _, ok1 := parseDate(in.Civil); !ok1 {
			return errStatus(400, "invalid_date")
		}
		if _, ok2 := parseDate(in.Church); !ok2 {
			return errStatus(400, "invalid_date")
		}
	}
	// siblings: prefer parent edges ("mother's other child = sibling"), see family.Graph.Expand
	edges, err := c.g.Expand(rel)
	var ve *family.ValidationError
	if errors.As(err, &ve) {
		return errStatus(409, ve.Code)
	} else if err != nil {
		return err
	}
	opts := in.validateOpts()
	opts.Force = in.Force // plausibility only (two mothers, unusual dates …); hard rules always apply
	for i, e := range edges {
		warnings, err := c.g.Validate(e, opts)
		if errors.As(err, &ve) {
			status := 409
			if ve.Code == family.ErrNotFound {
				status = 404
			}
			return errStatus(status, ve.Code)
		} else if err != nil {
			return err
		}
		res.warnings = append(res.warnings, warnings...)
		row := store.FamilyRelation{Kind: e.Kind, AID: e.A, BID: e.B, Status: e.Status, Married: e.Married,
			CivilDate: e.CivilDate, ChurchDate: e.ChurchDate, Half: e.Half, CreatedBy: &c.userID,
			ModPending: c.needsModeration()}
		if c.adminMode || c.selfConfirmed(row) { // nobody else with a login is concerned: confirmed
			now := time.Now()
			row.ConfirmedAt = &now
		}
		created, err := store.InsertFamilyRelation(ctx, tx, c.t.ID, row)
		if errors.Is(err, store.ErrRelationExists) {
			return errStatus(409, family.ErrRelationExists)
		} else if err != nil {
			return err
		}
		c.rels[created.ID] = created
		c.rebuild()
		if err := store.ClearFamilySuggestionRejects(ctx, tx, created.AID, created.BID); err != nil { // explicit relation: "Stimmt nicht" is void
			return err
		}
		if err := c.clearFilledAspects(ctx, tx, created); err != nil {
			return err
		}
		res.changed = true
		res.relations = append(res.relations, c.relationJSON(created, in.PersonID))
		// points: +25 for the (first) relation; auto-added parent edges of a sibling count once
		if i == 0 && !in.noPoints {
			worth := familyRelationPoints
			if in.points > 0 {
				worth = in.points
			}
			pts, reason := s.awardFamily(ctx, tx, c, res, store.ContribRelation, created.ID, c.relationFP(created), worth)
			res.relPoints += pts
			if reason != "" && res.relReason == "" {
				res.relReason = reason
			}
		}
	}
	return nil
}

// needsModeration: entries by players (player routes, not moderators/admins) go to the moderation queue
// (Admin → Moderation, family_moderation.go).
func (c *famCtx) needsModeration() bool { return !c.adminMode && !c.staff() }

// selfConfirmed: every person of the edge with a login is the creator (persons without login have nobody
// who could confirm) – otherwise the edge stays unconfirmed and shows up in the other's to-dos.
func (c *famCtx) selfConfirmed(r store.FamilyRelation) bool {
	for _, id := range []uuid.UUID{r.AID, r.BID} {
		if p := c.g.Person(id); p != nil && p.UserID != nil && *p.UserID != c.userID {
			return false
		}
	}
	return true
}

// relationFP: contribution fingerprint of an edge.
func (c *famCtx) relationFP(r store.FamilyRelation) string {
	return store.RelationFingerprint(r.Kind, personFP(c.rows[r.AID]), personFP(c.rows[r.BID]))
}

// awardFamily books contribution points (ledger with fingerprints, daily caps, points_ledger + stats).
// Returns the points (0 with a reason: admin_entry, already_rewarded, daily_cap, not_player); booked points are
// also added to res.credits, so afterFamilyWrite puts them on the leaderboards.
func (s *Server) awardFamily(ctx context.Context, tx pgx.Tx, c *famCtx, res *familyWriteResult, kind string, ref uuid.UUID, fp string, points int) (int, string) {
	if c.adminMode {
		return 0, "admin_entry" // §12.4: no points for admin UI / XLSX entries
	}
	if c.user.ID == uuid.Nil || c.guest() || !store.CanPlay(c.user.Role) {
		return 0, "not_player"
	}
	exists, err := store.FamilyContributionExists(ctx, tx, fp)
	if err != nil {
		slog.WarnContext(ctx, "family contribution check", "err", err)
		return 0, "error"
	}
	if exists {
		return 0, "already_rewarded"
	}
	now := c.now
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, c.t.Location())
	capN := familyRewardedRelations
	if kind == store.ContribPerson {
		capN = familyRewardedPersons
	}
	n, err := store.CountFamilyContributionsSince(ctx, tx, c.userID, kind, dayStart)
	if err != nil {
		return 0, "error"
	}
	if n >= capN {
		return 0, "daily_cap"
	}
	ok, err := store.ClaimFamilyContribution(ctx, tx, c.t.ID, c.userID, kind, ref, fp, points)
	if err != nil || !ok {
		return 0, "already_rewarded"
	}
	if err := bookPoints(ctx, tx, c.t.ID, c.userID, points, "family_"+kind); err != nil {
		slog.WarnContext(ctx, "family points", "err", err)
		return 0, "error"
	}
	res.credit(c.userID, points) // leaderboards after the commit (afterFamilyWrite)
	return points, ""
}

// bookPoints: player_stats.points + points_ledger.
func bookPoints(ctx context.Context, tx pgx.Tx, tenantID, userID uuid.UUID, points int, reason string) error {
	st, err := store.GetStatsForUpdate(ctx, tx, userID, tenantID)
	if err != nil {
		return err
	}
	st.Points += int64(points)
	if err := store.SaveStats(ctx, tx, st); err != nil {
		return err
	}
	return store.AddPoints(ctx, tx, tenantID, userID, points, reason)
}

// revertFamilyPoints: admin deletes nonsense → contributors lose the points booked for it.
func (s *Server) revertFamilyPoints(ctx context.Context, tx pgx.Tx, c *famCtx, refs []uuid.UUID, res *familyWriteResult) error {
	for _, ref := range refs {
		byUser, err := store.RevertFamilyContributions(ctx, tx, ref)
		if err != nil {
			return err
		}
		for user, pts := range byUser {
			if err := bookPoints(ctx, tx, c.t.ID, user, -pts, "family_revert"); err != nil {
				return err
			}
			res.credit(user, -pts)
		}
	}
	return nil
}

// ---- handlers ----

func (s *Server) createFamilyRelation(w http.ResponseWriter, r *http.Request) {
	s.postFamilyRelation(w, r, false)
}
func (s *Server) adminCreateFamilyRelation(w http.ResponseWriter, r *http.Request) {
	s.postFamilyRelation(w, r, true)
}

func (s *Server) postFamilyRelation(w http.ResponseWriter, r *http.Request, admin bool) {
	var in relationInput
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	if !admin && !s.familyWriteAllowed(w, r, false) {
		return
	}
	var res familyWriteResult
	ok := s.withFamily(w, r, admin, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		if err := c.requireWriter(); err != nil {
			return err
		}
		return s.createRelations(ctx, tx, c, in, &res)
	})
	if !ok {
		return
	}
	s.afterFamilyWrite(r, res)
	out := map[string]any{"relation": res.relations[0], "relations": res.relations, "points": res.relPoints}
	if res.relReason != "" {
		out["reason"] = res.relReason
	}
	if len(res.warnings) > 0 {
		out["warnings"] = res.warnings
	}
	writeJSON(w, 201, out)
}

func (s *Server) updateFamilyRelation(w http.ResponseWriter, r *http.Request) {
	s.putFamilyRelation(w, r, false)
}
func (s *Server) adminUpdateFamilyRelation(w http.ResponseWriter, r *http.Request) {
	s.putFamilyRelation(w, r, true)
}

// putFamilyRelation: change status/married/dates (partner) or the half flag (sibling) – or, with kind (UI vocabulary
// like POST: "personId is <kind> of otherId", the same two persons), the type of the relation (a mistake, a wife who
// became an ex-wife …): validated like a new relation without the old one, stored in the same row.
func (s *Server) putFamilyRelation(w http.ResponseWriter, r *http.Request, admin bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var in struct {
		Status  *string `json:"status"`
		Married *bool   `json:"married"`
		Civil   *string `json:"civilDate"`
		Church  *string `json:"churchDate"`
		// NoCivil/NoChurch: "no civil / church wedding (or not known)" – ignored while a date is set
		NoCivil  *bool `json:"noCivil"`
		NoChurch *bool `json:"noChurch"`
		Half     *bool `json:"half"`
		// wedding witnesses (married partner relations): replaces the set of the persons the viewer sees
		Witnesses *[]uuid.UUID `json:"witnesses"`
		// change of type
		Kind     string    `json:"kind"`
		PersonID uuid.UUID `json:"personId"`
		OtherID  uuid.UUID `json:"otherId"`
		Force    bool      `json:"force"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	var out map[string]any
	var res familyWriteResult
	if s.withFamily(w, r, admin, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		rel, ok := c.relation(id)
		if !ok {
			return store.ErrNotFound
		}
		if !c.canEditRelation(rel) {
			return errStatus(403, "forbidden")
		}
		if in.Kind != "" {
			half := in.Half != nil && *in.Half
			changed, err := s.changeRelationKind(ctx, tx, c, rel, relationInput{Kind: in.Kind, PersonID: in.PersonID, OtherID: in.OtherID,
				Married: in.Married, Status: derefStr(in.Status), Civil: in.Civil, Church: in.Church, Half: half, Force: in.Force}, &res)
			if err != nil {
				return err
			}
			if in.Witnesses != nil {
				if err := c.setWitnesses(ctx, tx, changed, *in.Witnesses, &res); err != nil {
					return err
				}
			}
			out = map[string]any{"relation": c.relationJSON(changed, uuid.Nil), "warnings": orEmpty(res.warnings)}
			return nil
		}
		if rel.Kind == family.RelPartner {
			if in.Status != nil {
				if !oneOf(*in.Status, family.StatusCurrent, family.StatusFormer) {
					return errStatus(400, "invalid_status")
				}
				rel.Status = *in.Status
			}
			if in.Married != nil {
				rel.Married = *in.Married
			}
			for _, x := range []struct {
				src *string
				dst **time.Time
			}{{in.Civil, &rel.CivilDate}, {in.Church, &rel.ChurchDate}} {
				if x.src != nil {
					d, ok := parseDate(x.src)
					if !ok || (d != nil && d.After(c.now)) {
						return errStatus(400, "invalid_date")
					}
					*x.dst = d
				}
			}
			if in.NoCivil != nil {
				rel.NoCivil = *in.NoCivil
			}
			if in.NoChurch != nil {
				rel.NoChurch = *in.NoChurch
			}
			if rel.CivilDate != nil || rel.ChurchDate != nil || rel.NoCivil || rel.NoChurch {
				rel.Married = true
			}
		}
		if rel.Kind == family.RelSibling && in.Half != nil {
			rel.Half = *in.Half
		}
		updated, err := store.UpdateFamilyRelation(ctx, tx, rel)
		if err != nil {
			return err
		}
		c.rels[id] = updated
		c.rebuild()
		res.changed = true
		if in.Witnesses != nil {
			if err := c.setWitnesses(ctx, tx, updated, *in.Witnesses, &res); err != nil {
				return err
			}
		}
		out = map[string]any{"relation": c.relationJSON(updated, uuid.Nil)}
		return nil
	}) {
		s.afterFamilyWrite(r, res)
		writeJSON(w, 200, out)
	}
}

// changeRelationKind replaces the type/direction of rel by in (same two persons): validation as for a new relation
// with the old one taken out of the graph; the edge needs a fresh confirmation (moderation for players).
func (s *Server) changeRelationKind(ctx context.Context, tx pgx.Tx, c *famCtx, rel store.FamilyRelation, in relationInput, res *familyWriteResult) (store.FamilyRelation, error) {
	nr, ok := in.canonical()
	if !ok {
		return rel, errStatus(400, "invalid_relation_kind")
	}
	if !((nr.A == rel.AID && nr.B == rel.BID) || (nr.A == rel.BID && nr.B == rel.AID)) {
		return rel, errStatus(400, "other_persons") // only the type changes, not who is related
	}
	if c.person(in.PersonID) == nil || c.person(in.OtherID) == nil {
		return rel, store.ErrNotFound
	}
	delete(c.rels, rel.ID) // validate without the old edge
	c.rebuild()
	opts := in.validateOpts()
	opts.Force = in.Force
	warnings, err := c.g.Validate(nr, opts)
	var ve *family.ValidationError
	if errors.As(err, &ve) {
		return rel, errStatus(409, ve.Code)
	} else if err != nil {
		return rel, err
	}
	res.warnings = append(res.warnings, warnings...)
	row := rel
	row.Kind, row.AID, row.BID, row.Status, row.Married = nr.Kind, nr.A, nr.B, nr.Status, nr.Married
	row.CivilDate, row.ChurchDate, row.Half = nr.CivilDate, nr.ChurchDate, nr.Half
	if nr.Kind == family.RelPartner && nr.CivilDate == nil && nr.ChurchDate == nil && rel.Kind == family.RelPartner && nr.Married {
		row.CivilDate, row.ChurchDate = rel.CivilDate, rel.ChurchDate // married ↔ was married keeps the wedding dates
	}
	row.ModPending = c.needsModeration()
	row.ConfirmedAt = nil
	if c.adminMode || c.selfConfirmed(row) {
		now := time.Now()
		row.ConfirmedAt = &now
	}
	changed, err := store.ChangeFamilyRelation(ctx, tx, row)
	if errors.Is(err, store.ErrRelationExists) {
		return rel, errStatus(409, family.ErrRelationExists)
	} else if err != nil {
		return rel, err
	}
	c.rels[changed.ID] = changed
	c.rebuild()
	res.changed = true
	slog.InfoContext(ctx, "family relation type changed", "relation", rel.ID, "from", rel.Kind, "to", changed.Kind, "by", c.userID)
	return changed, nil
}

func derefStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (s *Server) deleteFamilyRelation(w http.ResponseWriter, r *http.Request) {
	s.delFamilyRelation(w, r, false)
}
func (s *Server) adminDeleteFamilyRelation(w http.ResponseWriter, r *http.Request) {
	s.delFamilyRelation(w, r, true)
}

func (s *Server) delFamilyRelation(w http.ResponseWriter, r *http.Request, admin bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var res familyWriteResult
	if s.withFamily(w, r, admin, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		rel, ok := c.relation(id)
		if !ok {
			return store.ErrNotFound
		}
		if !c.canDeleteRelation(rel) {
			return errStatus(403, "forbidden")
		}
		// admin/moderator removes someone else's disputed fact → revert the points
		if (c.admin || c.mod) && rel.DisputedBy != nil && (rel.CreatedBy == nil || *rel.CreatedBy != c.userID) {
			if err := s.revertFamilyPoints(ctx, tx, c, []uuid.UUID{id}, &res); err != nil {
				return err
			}
		}
		if err := store.ClearFamilyContributionRef(ctx, tx, id); err != nil {
			return err
		}
		res.changed = true
		// soft delete (deleted_at/deleted_by); the contribution fingerprint stays → re-adding earns no points
		var by *uuid.UUID
		if c.userID != uuid.Nil {
			by = &c.userID
		}
		return store.DeleteFamilyRelation(ctx, tx, id, by)
	}) {
		s.afterFamilyWrite(r, res)
		writeJSON(w, 200, map[string]any{"deleted": true})
	}
}

func (s *Server) confirmFamilyRelation(w http.ResponseWriter, r *http.Request) {
	s.judgeFamilyRelation(w, r, true)
}
func (s *Server) disputeFamilyRelation(w http.ResponseWriter, r *http.Request) {
	s.judgeFamilyRelation(w, r, false)
}

// judgeFamilyRelation: the concerned person confirms or disputes a fact (dispute → admins are notified).
func (s *Server) judgeFamilyRelation(w http.ResponseWriter, r *http.Request, confirm bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	p := principal(r)
	var res familyWriteResult
	var text string
	var t store.Tenant
	if s.withFamily(w, r, false, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		t = c.t
		rel, ok := c.relation(id)
		if !ok {
			return store.ErrNotFound
		}
		if !c.canConfirm(rel) {
			return errStatus(403, "forbidden")
		}
		res.changed = true
		if confirm {
			return store.ConfirmFamilyRelation(ctx, tx, id)
		}
		a, b := c.g.Person(rel.AID), c.g.Person(rel.BID)
		k := c.relationKinship(rel, rel.AID)
		text = b.DisplayName() + " → " + a.DisplayName() + ": " + c.g.Label(k, "de", b)
		return store.DisputeFamilyRelation(ctx, tx, id, p.UserID)
	}) {
		s.afterFamilyWrite(r, res)
		if !confirm {
			slog.InfoContext(r.Context(), "audit: family relation disputed", "tenant", t.Slug, "relation", id, "by", p.UserID)
			s.notifyFamilyAdmins(r.Context(), t, map[string]any{"relationId": id, "text": text, "by": p.UserID})
		}
		writeJSON(w, 200, map[string]any{"confirmed": confirm, "disputed": !confirm})
	}
}

// notifyFamilyAdmins: realtime event to the tenant's admins (the admin family screen and the admin to-dos
// list disputed facts).
func (s *Server) notifyFamilyAdmins(ctx context.Context, t store.Tenant, data map[string]any) {
	var admins []uuid.UUID
	_ = s.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		var e error
		admins, e = store.TenantAdminIDs(ctx, tx)
		return e
	})
	for _, a := range admins {
		s.Hub.ToUser(ctx, a, realtime.Event{Type: "family_dispute", Data: data})
	}
}

// setWitnesses replaces the wedding witnesses of a marriage with ids (PUT /relations/{id} "witnesses"). Only the
// persons the viewer sees are replaced: invisible witnesses stay (and count toward family.MaxWitnesses). Persons
// the viewer can't see are rejected like unknown ones (invalid_witness), so the endpoint reveals nothing.
func (c *famCtx) setWitnesses(ctx context.Context, tx pgx.Tx, rel store.FamilyRelation, ids []uuid.UUID, res *familyWriteResult) error {
	if len(ids) == 0 && !rel.ToFamily().HasWitnesses() {
		return nil // nothing to clear: witnesses of a relation that is no longer a marriage are hidden anyway
	}
	want := map[uuid.UUID]bool{}
	final := []uuid.UUID{}
	for _, id := range ids {
		if c.person(id) == nil {
			return errStatus(400, family.ErrInvalidWitness)
		}
		if !want[id] {
			want[id] = true
			final = append(final, id)
		}
	}
	current := c.witnesses[rel.ID]
	for _, id := range current {
		if !c.sees(id) {
			final = append(final, id) // invisible witnesses are kept untouched
		}
	}
	if code := c.g.ValidateWitnesses(rel.ToFamily(), final); code != "" {
		return errStatus(400, code)
	}
	var added, removed int
	have := map[uuid.UUID]bool{}
	for _, id := range current {
		have[id] = true
		if c.sees(id) && !want[id] {
			if err := store.RemoveFamilyWitness(ctx, tx, rel.ID, id); err != nil {
				return err
			}
			removed++
		}
	}
	var by *uuid.UUID
	if c.userID != uuid.Nil {
		by = &c.userID
	}
	for _, id := range final {
		if !have[id] {
			if err := store.AddFamilyWitness(ctx, tx, c.t.ID, rel.ID, id, by); err != nil {
				return err
			}
			added++
		}
	}
	if added+removed == 0 {
		return nil
	}
	var err error
	if c.witnesses, err = store.FamilyWitnesses(ctx, tx); err != nil {
		return err
	}
	res.changed = true
	slog.InfoContext(ctx, "family wedding witnesses changed", "tenant", c.t.Slug, "by", c.userID, "relation", rel.ID,
		"added", added, "removed", removed)
	return nil
}
