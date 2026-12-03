package api

// Relation suggestions ("Stimmt?"): GET /api/family/persons/{id}/suggestions – up to 3 likely missing relations
// around a person (family.Graph.SuggestionsFor), shown below "add relation" and recomputed after every change.

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/store"
)

const (
	familySuggestionsMax = 3
	// familySuggestionPoints: "Stimmt so" and "Falsch" on a suggestion (each suggestion pays once per tenant)
	familySuggestionPoints = 25
)

// suggestionPair: the parent and the child a suggestion is about ("A is mother of B" = "B is child of A").
func suggestionPair(sg family.Suggestion) (parent, child uuid.UUID) {
	if sg.Kind == "child" {
		return sg.Other, sg.Person
	}
	return sg.Person, sg.Other
}

// suggestionKey: one key for both phrasings of the same parent/child guess (partner guesses: the unordered pair).
func suggestionKey(sg family.Suggestion) string {
	if sg.Kind == "partner" {
		a, b := sg.Person.String(), sg.Other.String()
		if b < a {
			a, b = b, a
		}
		return a + "~" + b
	}
	p, ch := suggestionPair(sg)
	return p.String() + ">" + ch.String()
}

// suggestionRejected: "Stimmt nicht" for this parent/child pair in either phrasing.
func (c *famCtx) suggestionRejected(sg family.Suggestion) bool {
	if sg.Kind == "partner" {
		return c.sugNo[sg.Person.String()+"|"+sg.Other.String()+"|partner"] || c.sugNo[sg.Other.String()+"|"+sg.Person.String()+"|partner"]
	}
	p, ch := suggestionPair(sg)
	for _, k := range []string{"mother", "father", "parent"} {
		if c.sugNo[p.String()+"|"+ch.String()+"|"+k] {
			return true
		}
	}
	return c.sugNo[ch.String()+"|"+p.String()+"|child"]
}

// suggestionSkip: suggestions not to offer – invisible persons, rejected ones, "not recorded" parents.
func (c *famCtx) suggestionSkip(sg family.Suggestion) bool {
	if c.person(sg.Person) == nil || c.person(sg.Other) == nil || c.suggestionRejected(sg) {
		return true
	}
	if sg.Kind == "partner" {
		return c.notRecorded(sg.Person, aspectPartner) || c.notRecorded(sg.Other, aspectPartner)
	}
	child := sg.Other // parent suggestions: the child's "not recorded" marks count
	if sg.Kind == "child" {
		child = sg.Person
	}
	aspect := map[string]string{"mother": aspectMother, "father": aspectFather}[sg.Kind]
	return c.notRecorded(child, aspectParents) || (aspect != "" && c.notRecorded(child, aspect))
}

// suggestionTexts: "Ist Maria die Mutter von Anna?" / "Is Maria Anna's mother?"
func (c *famCtx) suggestionTexts(sg family.Suggestion) (string, string) {
	x, y := c.g.Person(sg.Person).DisplayName(), c.g.Person(sg.Other).DisplayName()
	switch sg.Kind {
	case "partner":
		return "Waren oder sind " + x + " und " + y + " ein Paar?", "Were or are " + x + " and " + y + " a couple?"
	case "child":
		return "Ist " + x + " ein Kind von " + y + "?", "Is " + x + " a child of " + y + "?"
	case "mother":
		return "Ist " + x + " die Mutter von " + y + "?", "Is " + x + " " + y + "'s mother?"
	case "father":
		return "Ist " + x + " der Vater von " + y + "?", "Is " + x + " " + y + "'s father?"
	}
	return "Ist " + x + " ein Elternteil von " + y + "?", "Is " + x + " " + y + "'s parent?"
}

func (s *Server) familySuggestions(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var out []map[string]any
	_ = s.withFamily(w, r, false, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		out = []map[string]any{}
		if c.person(id) == nil || c.guest() {
			return nil
		}
		for _, sg := range c.g.SuggestionsFor(id, familySuggestionsMax, c.suggestionSkip) {
			p, o := c.g.Person(sg.Person), c.g.Person(sg.Other)
			out = append(out, map[string]any{"kind": sg.Kind, "personId": sg.Person, "otherId": sg.Other, "reason": sg.Reason,
				"person": c.relativeRef(p.ID, ""), "other": c.relativeRef(o.ID, ""), "points": familySuggestionPoints})
		}
		return nil
	}) && writeOK(w, map[string]any{"suggestions": out})
}

type suggestionInput struct {
	Kind     string    `json:"kind"`
	PersonID uuid.UUID `json:"personId"`
	OtherID  uuid.UUID `json:"otherId"`
}

// acceptFamilySuggestion: POST /api/family/persons/{id}/suggestions/accept {kind, personId, otherId} – "Stimmt so":
// the relation is created like POST /family/relations, worth familySuggestionPoints.
func (s *Server) acceptFamilySuggestion(w http.ResponseWriter, r *http.Request) {
	var in suggestionInput
	if err := decode(r, &in); err != nil || in.Kind == "" {
		writeErr(w, 400, "bad_request")
		return
	}
	var res familyWriteResult
	if s.withFamily(w, r, false, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		if c.guest() {
			return errStatus(403, "forbidden")
		}
		return s.createRelations(ctx, tx, c, relationInput{Kind: in.Kind, PersonID: in.PersonID, OtherID: in.OtherID, points: familySuggestionPoints}, &res)
	}) {
		s.afterFamilyWrite(r, res)
		writeJSON(w, 201, map[string]any{"relations": res.relations, "points": res.totalPoints(), "reason": res.relReason,
			"warnings": orEmpty(res.warnings)})
	}
}

// rejectFamilySuggestion: POST /api/family/persons/{id}/suggestions/reject {kind, personId, otherId} – "Stimmt nicht":
// the guess is not offered again (until a relation between the two is added explicitly).
func (s *Server) rejectFamilySuggestion(w http.ResponseWriter, r *http.Request) {
	var in suggestionInput
	if err := decode(r, &in); err != nil || in.Kind == "" {
		writeErr(w, 400, "bad_request")
		return
	}
	var res familyWriteResult
	pts, reason := 0, ""
	if s.withFamily(w, r, false, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		if c.guest() {
			return errStatus(403, "forbidden")
		}
		if c.person(in.PersonID) == nil || c.person(in.OtherID) == nil {
			return store.ErrNotFound
		}
		slog.InfoContext(ctx, "family suggestion rejected", "kind", in.Kind, "person", in.PersonID, "other", in.OtherID)
		if err := store.RejectFamilySuggestion(ctx, tx, c.t.ID, in.PersonID, in.OtherID, in.Kind, c.userID); err != nil {
			return err
		}
		// "Falsch" is worth the same as "Stimmt so" – once per suggestion and tenant (fingerprint)
		pts, reason = s.awardFamily(ctx, tx, c, &res, store.ContribRelation, in.PersonID,
			"sugno|"+in.Kind+"|"+in.PersonID.String()+"|"+in.OtherID.String(), familySuggestionPoints)
		res.changed = true
		return nil
	}) {
		s.afterFamilyWrite(r, res)
		writeOK(w, map[string]any{"rejected": true, "points": pts, "reason": reason})
	}
}
