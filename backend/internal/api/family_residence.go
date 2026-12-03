package api

// Residence guesses ("Wohnt Anna auch in Kassel?"): a person without a residence probably lives with the current
// partner, and a child with the parents. Offered as to-dos: one candidate → "Stimmt so" / "Stimmt nicht", several
// (mother and father live apart) → one button per place + "Nichts davon". POST /api/family/persons/{id}/residence-guess
// sets the residence or stores the no (family_suggestion_rejects with person = other = the person, kind
// "residence:<place>"); both are worth familySuggestionPoints once per person.

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/store"
)

// residenceGuessMax: places offered at most per guess.
const residenceGuessMax = 3

func residenceRejectKind(place string) string {
	return "residence:" + strings.ToLower(strings.TrimSpace(place))
}

// residenceGuesses: the places the person probably lives in (the current partners', for children – minors, or
// without birth date, partner and children – the parents'); none when the residence is known, the person can't be
// edited by the viewer or every candidate was answered "Stimmt nicht". Private residences of others are no source.
func (c *famCtx) residenceGuesses(id uuid.UUID) []string {
	p := c.person(id)
	if p == nil || p.IsPet() || p.Deceased || p.Residence != "" || c.guest() || !c.canEdit(p) {
		return nil
	}
	var from []uuid.UUID
	partner := false
	for _, pt := range c.g.Partners(id) {
		if pt.Current {
			from = append(from, pt.Other)
			partner = true
		}
	}
	_, known := p.AgeToday(c.now)
	if p.IsMinor(c.now) || (!known && !partner && len(c.g.Children(id)) == 0) {
		from = append(from, c.g.Parents(id)...)
	}
	var out []string
	seen := map[string]bool{}
	for _, o := range from {
		src := c.person(o)
		if src == nil || src.Deceased || src.Residence == "" || (src.IsPrivate(family.FieldResidence) && !c.canSeePrivate(src)) {
			continue
		}
		k := residenceRejectKind(src.Residence)
		if seen[k] || c.sugNo[id.String()+"|"+id.String()+"|"+k] {
			continue
		}
		seen[k] = true
		out = append(out, strings.TrimSpace(src.Residence))
		if len(out) == residenceGuessMax {
			break
		}
	}
	return out
}

// residenceGuessTexts: "Wohnt Anna auch in Kassel?" / "Wo wohnt Anna?" (own person: "Wohnst du …").
func (c *famCtx) residenceGuessTexts(id uuid.UUID, places []string) (string, string) {
	name := c.g.Person(id).DisplayName()
	self := c.isMe(id)
	if len(places) == 1 {
		if self {
			return "Wohnst du auch in " + places[0] + "?", "Do you live in " + places[0] + " too?"
		}
		return "Wohnt " + name + " auch in " + places[0] + "?", "Does " + name + " live in " + places[0] + " too?"
	}
	if self {
		return "Wo wohnst du?", "Where do you live?"
	}
	return "Wo wohnt " + name + "?", "Where does " + name + " live?"
}

type residenceGuessInput struct {
	Value  string   `json:"value"`  // the place that is right
	Reject []string `json:"reject"` // "Stimmt nicht" / "Nichts davon": the places offered
}

// residenceGuess: POST /api/family/persons/{id}/residence-guess {value} | {reject: [...]}.
func (s *Server) residenceGuess(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var in residenceGuessInput
	if err := decode(r, &in); err != nil || (in.Value == "") == (len(in.Reject) == 0) {
		writeErr(w, 400, "bad_request")
		return
	}
	if !s.familyWriteAllowed(w, r, false) {
		return
	}
	var res familyWriteResult
	pts, reason := 0, ""
	if s.withFamily(w, r, false, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		p := c.person(id)
		if p == nil {
			return store.ErrNotFound
		}
		if c.guest() || !c.canEdit(p) {
			return errStatus(403, "forbidden")
		}
		offered := map[string]string{}
		for _, pl := range c.residenceGuesses(id) {
			offered[residenceRejectKind(pl)] = pl
		}
		if in.Value != "" {
			pl, ok := offered[residenceRejectKind(in.Value)]
			if !ok {
				return errStatus(409, "stale_guess") // residence set meanwhile or not a candidate any more
			}
			row := c.rows[id]
			row.Residence = pl
			if _, err := store.UpdateFamilyPerson(ctx, tx, row); err != nil {
				return err
			}
			pts, reason = s.awardFamily(ctx, tx, c, &res, store.ContribPerson, id, "resyes|"+id.String(), familySuggestionPoints)
		} else {
			for _, pl := range in.Reject {
				if err := store.RejectFamilySuggestion(ctx, tx, c.t.ID, id, id, residenceRejectKind(pl), c.userID); err != nil {
					return err
				}
			}
			pts, reason = s.awardFamily(ctx, tx, c, &res, store.ContribPerson, id, "resno|"+id.String()+"|"+strings.ToLower(strings.Join(in.Reject, "|")),
				familySuggestionPoints)
		}
		slog.InfoContext(ctx, "family residence guess answered", "person", id, "accepted", in.Value != "")
		res.changed = true
		return nil
	}) {
		s.afterFamilyWrite(r, res)
		writeOK(w, map[string]any{"ok": true, "points": pts, "reason": reason})
	}
}
