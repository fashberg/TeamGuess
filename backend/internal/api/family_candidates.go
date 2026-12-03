package api

import (
	"context"
	"net/http"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/family"
)

// GET /api/family/relation-candidates?kind=<ui kind>&of=<id>         candidate is <kind> of <id> (RelationAdder)
// GET /api/family/relation-candidates?kind=<ui kind>&subject=<id|new> <subject> is <kind> of candidate
//
//	(AddPersonDialog: subject=new is the person being created; &gender=m|f|x, default: implied by the kind)
//
// Optional &half=true (siblings). Answers {"blocked":[{"id","code","soft"}]}: the persons for whom the relation is
// impossible, checked with exactly the rules POST /relations applies (family.Graph.Check = Expand + Validate), so
// the person picker and the server can't diverge. Soft = only a plausibility rule fails (admins may force it).
// Persons not listed are allowed (missing dates never block).
func (s *Server) familyRelationCandidates(w http.ResponseWriter, r *http.Request) {
	s.relationCandidates(w, r, false)
}
func (s *Server) adminFamilyRelationCandidates(w http.ResponseWriter, r *http.Request) {
	s.relationCandidates(w, r, true)
}

func (s *Server) relationCandidates(w http.ResponseWriter, r *http.Request, admin bool) {
	q := r.URL.Query()
	kind := q.Get("kind")
	if _, ok := (relationInput{Kind: kind}).canonical(); !ok {
		writeErr(w, 400, "invalid_relation_kind")
		return
	}
	of, subject := q.Get("of"), q.Get("subject")
	if (of == "") == (subject == "") {
		writeErr(w, 400, "bad_request")
		return
	}
	var anchor uuid.UUID
	if id := of + subject; id != "new" {
		var err error
		if anchor, err = uuid.Parse(id); err != nil {
			writeErr(w, 400, "bad_id")
			return
		}
	}
	half := q.Get("half") == "true"
	var out []family.Blocked
	_ = s.withFamily(w, r, admin, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		g := c.g
		if anchor == uuid.Nil { // virtual new person: no dates and no relations yet
			gender := q.Get("gender")
			if gi := genderFromRelKind(kind); gi != "" && subject != "" { // "new is <kind> of cand": the kind implies the new person's gender
				gender = gi
			}
			if gender != family.GenderMale && gender != family.GenderFemale {
				gender = family.GenderNeutral
			}
			anchor = uuid.New()
			persons := make([]family.Person, 0, len(g.Persons)+1)
			for _, p := range g.Persons {
				persons = append(persons, *p)
			}
			persons = append(persons, family.Person{ID: anchor, Kind: family.KindPerson, GivenName: "?", Gender: gender})
			g = family.New(persons, g.Relations())
		} else if c.person(anchor) == nil {
			return errStatus(404, "not_found")
		}
		out = g.Candidates(anchor, func(cand uuid.UUID) (family.Relation, family.ValidateOpts, bool) {
			in := relationInput{Kind: kind, PersonID: cand, OtherID: anchor, Half: half}
			if subject != "" {
				in.PersonID, in.OtherID = anchor, cand
			}
			rel, ok := in.canonical()
			return rel, in.validateOpts(), ok
		})
		// visibility filter: never list persons the viewer doesn't see (they can't be picked anyway)
		out = slices.DeleteFunc(out, func(b family.Blocked) bool { return !c.sees(b.ID) })
		return nil
	}) && writeOK(w, map[string]any{"blocked": out})
}
