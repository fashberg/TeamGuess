package api

// "Sind das alle Kinder?" – completeness marks (family_completeness, migration 00062; derivation in
// family/completeness.go). Count questions are only asked once the counted set is known to be complete, so the
// family is asked per parent whether all children are recorded:
//   - person page: completeness.children (status, who confirmed it, undo),
//   - PUT /api/family/persons/{id}/complete {"aspect":"children","childIds":[…shown]} – writers; childIds must
//     equal the current children (else 409 changed, the UI re-renders); +familySuggestionPoints once per person,
//   - DELETE /api/family/persons/{id}/complete?aspect=children – undo (same matrix as "nicht erfassen"),
//   - to-do complete_children ("Ist es korrekt, dass deine Mutter Martina außer dir und Ben keine weiteren Kinder hat?"), at most 2 at a time.

import (
	"context"
	"log/slog"
	"net/http"
	"sort"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/store"
)

// completeTodosMax: completeness to-dos in the list at a time (answered ones make room for the next).
const completeTodosMax = 2

// completeFP: contribution fingerprint – the confirmation of a person's children pays once per tenant.
func completeFP(id uuid.UUID) string { return "complete|" + id.String() }

// seesAllChildren: the viewer sees every current child of the person.
func (c *famCtx) seesAllChildren(id uuid.UUID) bool {
	for _, ch := range c.g.Children(id) {
		if !c.sees(ch) {
			return false
		}
	}
	return true
}

// canUndoComplete: admins, the person, guardians and whoever set the mark (like canUndoNotRecorded).
func (c *famCtx) canUndoComplete(p *family.Person, m *family.Mark) bool {
	if c.guest() || m == nil {
		return false
	}
	return c.admin || c.isMe(p.ID) || c.guardian(p) || (m.CreatedBy != nil && *m.CreatedBy == c.userID)
}

// completenessJSON: the person page block {"children": {complete, stale, implicit, childIds, by, at, canUndo,
// canSet}} – nil for pets.
func (c *famCtx) completenessJSON(p *family.Person) map[string]any {
	if p.IsPet() {
		return nil
	}
	st := c.g.ChildrenOf(p.ID, c.now)
	ids := []uuid.UUID{}
	for _, ch := range c.g.Children(p.ID) {
		if c.sees(ch) {
			ids = append(ids, ch)
		}
	}
	var by *famRef
	var at any
	if st.Mark != nil {
		by, at = c.creator(st.Mark.CreatedBy), st.Mark.CreatedAt
	}
	canSet := !st.Complete && c.requireWriter() == nil && c.seesAllChildren(p.ID)
	return map[string]any{"children": map[string]any{
		"complete": st.Complete, "stale": st.Stale, "implicit": st.Implicit, "childIds": ids, "by": by, "at": at,
		"canUndo": c.canUndoComplete(p, st.Mark), "canSet": canSet,
	}}
}

// sameIDs: a and b contain the same ids (order and duplicates ignored).
func sameIDs(a, b []uuid.UUID) bool {
	sa, sb := map[uuid.UUID]bool{}, map[uuid.UUID]bool{}
	for _, x := range a {
		sa[x] = true
	}
	for _, x := range b {
		sb[x] = true
	}
	if len(sa) != len(sb) {
		return false
	}
	for x := range sa {
		if !sb[x] {
			return false
		}
	}
	return true
}

// setFamilyComplete: PUT /api/family/persons/{id}/complete {"aspect":"children","childIds":[…]} → {"points": n}.
func (s *Server) setFamilyComplete(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var in struct {
		Aspect   string      `json:"aspect"`
		ChildIDs []uuid.UUID `json:"childIds"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	if in.Aspect != family.AspectChildren {
		writeErr(w, 400, "invalid_aspect")
		return
	}
	if !s.familyWriteAllowed(w, r, false) {
		return
	}
	var res familyWriteResult
	var out map[string]any
	var slug string
	var children int
	if s.withFamily(w, r, false, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		slug = c.t.Slug
		if err := c.requireWriter(); err != nil {
			return err
		}
		p := c.person(id)
		if p == nil {
			return store.ErrNotFound
		}
		if p.IsPet() {
			return errStatus(400, "invalid_aspect")
		}
		if !c.seesAllChildren(id) {
			return errStatus(403, "forbidden") // can't confirm children one doesn't see
		}
		if c.g.ChildrenOf(id, c.now).Implicit {
			return errStatus(400, "implicit") // minors: complete without a mark
		}
		kids := c.g.Children(id)
		if !sameIDs(in.ChildIDs, kids) {
			return errStatus(409, "changed")
		}
		children = len(kids)
		var by *uuid.UUID
		if c.user.ID != uuid.Nil {
			by = &c.userID
		}
		if err := store.SetFamilyMark(ctx, tx, c.t.ID, id, family.AspectChildren, kids, by); err != nil {
			return err
		}
		pts, reason := s.awardFamily(ctx, tx, c, &res, store.ContribPerson, id, completeFP(id), familySuggestionPoints)
		var err error
		if c.marks, err = store.ListFamilyMarks(ctx, tx); err != nil {
			return err
		}
		c.rebuild()
		res.changed = true
		out = map[string]any{"points": pts, "completeness": c.completenessJSON(c.g.Person(id))}
		if reason != "" {
			out["reason"] = reason
		}
		return nil
	}) {
		slog.InfoContext(r.Context(), "audit: family children confirmed complete", "tenant", slug, "person", id,
			"children", children, "by", principal(r).UserID)
		s.afterFamilyWrite(r, res)
		writeJSON(w, 200, out)
	}
}

// deleteFamilyComplete: DELETE /api/family/persons/{id}/complete?aspect=children (undo) → 204.
func (s *Server) deleteFamilyComplete(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	if r.URL.Query().Get("aspect") != family.AspectChildren {
		writeErr(w, 400, "invalid_aspect")
		return
	}
	var res familyWriteResult
	var slug string
	if s.withFamily(w, r, false, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		slug = c.t.Slug
		p := c.person(id)
		if p == nil {
			return store.ErrNotFound
		}
		m := c.g.ChildrenMark(id)
		if m == nil {
			return store.ErrNotFound
		}
		if !c.canUndoComplete(p, m) {
			return errStatus(403, "forbidden")
		}
		if err := store.ClearFamilyMark(ctx, tx, id, family.AspectChildren); err != nil {
			return err
		}
		res.changed = true
		return nil
	}) {
		slog.InfoContext(r.Context(), "audit: family children completeness undone", "tenant", slug, "person", id,
			"by", principal(r).UserID)
		s.afterFamilyWrite(r, res)
		w.WriteHeader(http.StatusNoContent)
	}
}

// ---- to-dos ----

// completeCand: a parent whose children the viewer could confirm.
type completeCand struct {
	p     *family.Person
	dist  int
	stale bool
	kids  []uuid.UUID
}

func (k completeCand) category() int {
	switch {
	case k.stale:
		return 0
	case len(k.kids) > 0:
		return 1
	}
	return 2
}

// completeTodos: "Sind das alle Kinder von …?" for persons whose children aren't known to be complete, at most
// completeTodosMax – stale marks first, then parents with recorded children, then childless adults (only the
// viewer's closest: dist ≤ 1), each by distance. Viewers at distance > 2 (cousins, aunts …) are only asked when
// nobody within distance 2 of the person actively plays (loginNear).
func (c *famCtx) completeTodos(dist map[uuid.UUID]int) []familyTodo {
	if c.me == nil || c.requireWriter() != nil {
		return nil
	}
	var cands []completeCand
	for id, d := range dist {
		p := c.g.Person(id)
		if p == nil || p.IsPet() || !c.sees(id) || !c.seesAllChildren(id) {
			continue
		}
		st := c.g.ChildrenOf(id, c.now)
		if st.Complete {
			continue
		}
		kids := c.g.Children(id)
		if len(kids) == 0 && (d > 1 || p.Deceased || !c.adultForComplete(p)) {
			continue
		}
		cands = append(cands, completeCand{p: p, dist: d, stale: st.Stale, kids: kids})
	}
	sort.Slice(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if a.category() != b.category() {
			return a.category() < b.category()
		}
		if a.dist != b.dist {
			return a.dist < b.dist
		}
		return a.p.ID.String() < b.p.ID.String()
	})
	var out []familyTodo
	for _, k := range cands {
		if len(out) >= completeTodosMax {
			break
		}
		if k.dist > 2 && c.loginNear(k.p.ID) {
			continue // a closer relative with a login knows better
		}
		out = append(out, c.completeTodo(k))
	}
	return out
}

// adultForComplete: "Hat X Kinder?" only for adults – known age ≥ family.AdultAge; without a birth date when X is
// the viewer, a parent of the viewer or has a partner.
func (c *famCtx) adultForComplete(p *family.Person) bool {
	if age, ok := p.Age(c.now); ok {
		return age >= family.AdultAge
	}
	if c.isMe(p.ID) || len(c.g.Partners(p.ID)) > 0 {
		return true
	}
	for _, par := range c.g.Parents(c.me.ID) {
		if par == p.ID {
			return true
		}
	}
	return false
}

// loginNear: someone within distance 2 of the person (incl. the person) actually plays – a confirmed login (not a
// guest) that used the app or played within store.ActiveDays. An account nobody uses doesn't answer to-dos.
func (c *famCtx) loginNear(id uuid.UUID) bool {
	for oid, d := range c.g.DistAll(id) {
		if d > 2 {
			continue
		}
		if p := c.g.Person(oid); p != nil && p.UserID != nil && !p.ClaimPending && c.activeUsers[*p.UserID] {
			return true
		}
	}
	return false
}

// joinNames: "Anna", "Anna und Ben", "Anna, Ben und Carla" (and = "und" / "and").
func joinNames(names []string, and string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " " + and + " " + names[len(names)-1]
}

// parentWords: "deine Mutter" / "deiner Mutter" / "your mother" by gender.
func parentWords(gender string) (nom, gen, en string) {
	switch gender {
	case family.GenderFemale:
		return "deine Mutter", "deiner Mutter", "your mother"
	case family.GenderMale:
		return "dein Vater", "deines Vaters", "your father"
	}
	return "dein Elternteil", "deines Elternteils", "your parent"
}

// completeTexts: the question of a completeness to-do from the viewer's perspective (German, English).
func completeTexts(viewer string, p *family.Person, kids []*family.Person, me uuid.UUID, stale bool) (string, string) {
	all := make([]string, len(kids))
	var others []string // children except the viewer
	for i, k := range kids {
		all[i] = k.ShownGivenName()
		if k.ID != me {
			others = append(others, k.ShownGivenName())
		}
	}
	list := strings.Join(all, ", ")
	n := p.DisplayName()
	switch viewer {
	case "self":
		switch {
		case len(kids) == 0:
			return "Hast du Kinder?", "Do you have children?"
		case stale:
			return "Sind es jetzt alle deine Kinder: " + list + "?", "Are these now all your children: " + list + "?"
		}
		return "Sind das alle deine Kinder: " + list + "?", "Are these all your children: " + list + "?"
	case "child":
		nom, gen, en := parentWords(p.Gender)
		given := p.ShownGivenName()
		if stale {
			youList := strings.Join(append([]string{"du"}, others...), ", ")
			youListEn := strings.Join(append([]string{"you"}, others...), ", ")
			return "Sind es jetzt alle Kinder " + gen + " " + given + ": " + youList + "?",
				"Are these now all of " + en + " " + given + "'s children: " + youListEn + "?"
		}
		de := joinNames(append([]string{"dir"}, others...), "und")
		enl := joinNames(append([]string{"you"}, others...), "and")
		if p.Deceased {
			return "Ist es korrekt, dass " + nom + " " + given + " außer " + de + " keine weiteren Kinder hatte – auch nicht aus anderen Beziehungen?",
				"Is it correct that " + en + " " + given + " had no other children besides " + enl + " – not even from other relationships?"
		}
		return "Ist es korrekt, dass " + nom + " " + given + " außer " + de + " keine weiteren Kinder hat – auch nicht aus anderen Beziehungen?",
			"Is it correct that " + en + " " + given + " has no other children besides " + enl + " – not even from other relationships?"
	}
	switch {
	case len(kids) == 0:
		return "Hat " + n + " Kinder?", "Does " + n + " have children?"
	case stale:
		return "Sind es jetzt alle Kinder von " + n + ": " + list + "?", "Are these now all of " + n + "'s children: " + list + "?"
	case p.Deceased:
		return "Ist es korrekt, dass " + n + " außer " + joinNames(all, "und") + " keine weiteren Kinder hatte – auch nicht aus anderen Beziehungen?",
			"Is it correct that " + n + " had no other children besides " + joinNames(all, "and") + " – not even from other relationships?"
	}
	return "Ist es korrekt, dass " + n + " außer " + joinNames(all, "und") + " keine weiteren Kinder hat – auch nicht aus anderen Beziehungen?",
		"Is it correct that " + n + " has no other children besides " + joinNames(all, "and") + " – not even from other relationships?"
}

// completeTodo builds the complete_children to-do of a candidate.
func (c *famCtx) completeTodo(k completeCand) familyTodo {
	id := k.p.ID
	viewer := "other"
	if c.isMe(id) {
		viewer = "self"
	} else if c.me != nil && containsUUID(k.kids, c.me.ID) {
		viewer = "child"
	}
	kids := make([]*family.Person, 0, len(k.kids))
	for _, ch := range k.kids {
		kids = append(kids, c.g.Person(ch))
	}
	sort.SliceStable(kids, func(i, j int) bool { // oldest first, unknown birth dates last
		a, b := kids[i].BirthAt(), kids[j].BirthAt() // year-only: January 1; day/month: unknown
		switch {
		case a == nil || b == nil:
			return a != nil && b == nil
		case !a.Equal(*b):
			return a.Before(*b)
		}
		return kids[i].DisplayName() < kids[j].DisplayName()
	})
	ids := make([]uuid.UUID, len(kids))
	children := make([]map[string]any, len(kids))
	for i, ch := range kids {
		ids[i] = ch.ID
		photo := nilIfBlank(ch.PhotoKey)
		if ch.IsPrivate(family.FieldPhoto) && !c.canSeePrivate(ch) {
			photo = nil
		}
		children[i] = map[string]any{"id": ch.ID, "name": ch.DisplayName(), "photo": photo}
	}
	gender := k.p.Gender
	if gender != family.GenderMale && gender != family.GenderFemale {
		gender = family.GenderNeutral
	}
	var me uuid.UUID
	if c.me != nil {
		me = c.me.ID
	}
	de, en := completeTexts(viewer, k.p, kids, me, k.stale)
	return familyTodo{Kind: "complete_children", PersonID: &id, PersonName: k.p.DisplayName(), Kinship: c.kinshipFor(id),
		Text: de, TextEn: en, Points: familySuggestionPoints, Action: "confirm_complete", dist: k.dist,
		Preset: map[string]any{"childIds": ids, "children": children, "viewer": viewer, "stale": k.stale,
			"childless": len(kids) == 0, "parentGender": gender}}
}

func containsUUID(ids []uuid.UUID, id uuid.UUID) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}
