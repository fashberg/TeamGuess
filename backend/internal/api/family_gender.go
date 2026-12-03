package api

// Missing genders as to-dos ("Ist Kim Brandt männlich oder weiblich?"): Männlich / Weiblich / Nichts davon, each
// worth familySuggestionPoints once per person. The kinship labels (Onkel/Tante, Bruder/Schwester …) depend on it.
// POST /api/family/persons/{id}/gender-answer {gender: "m"|"f"} sets it, {none: true} stores the "nichts davon"
// (family_suggestion_rejects, person = other = the person, kind "gender") so the person isn't asked about again.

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

// genderTodosMax: gender questions in the to-do list at a time (answered ones make room for the next).
const genderTodosMax = 3

const genderRejectKind = "gender"

// genderMissing: a person (no pet) without gender the viewer may set, not answered with "nichts davon".
func (c *famCtx) genderMissing(id uuid.UUID) bool {
	p := c.person(id)
	return p != nil && !p.IsPet() && (p.Gender == "" || p.Gender == family.GenderNeutral) && !c.guest() && c.canEdit(p) &&
		!c.sugNo[id.String()+"|"+id.String()+"|"+genderRejectKind]
}

type genderAnswerInput struct {
	Gender string `json:"gender"` // m | f
	None   bool   `json:"none"`   // "Nichts davon"
}

func (s *Server) genderAnswer(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var in genderAnswerInput
	if err := decode(r, &in); err != nil || in.None == (in.Gender == family.GenderMale || in.Gender == family.GenderFemale) {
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
		if c.guest() || !c.canEdit(p) || p.IsPet() {
			return errStatus(403, "forbidden")
		}
		if !c.genderMissing(id) {
			return errStatus(409, "stale_guess") // set or answered meanwhile
		}
		if in.None {
			if err := store.RejectFamilySuggestion(ctx, tx, c.t.ID, id, id, genderRejectKind, c.userID); err != nil {
				return err
			}
		} else {
			row := c.rows[id]
			row.Gender, row.GenderSource = in.Gender, nil
			if _, err := store.UpdateFamilyPerson(ctx, tx, row); err != nil {
				return err
			}
		}
		pts, reason = s.awardFamily(ctx, tx, c, &res, store.ContribPerson, id, "gender|"+id.String(), familySuggestionPoints)
		slog.InfoContext(ctx, "family gender answered", "person", id, "none", in.None)
		res.changed = true
		return nil
	}) {
		s.afterFamilyWrite(r, res)
		writeOK(w, map[string]any{"ok": true, "points": pts, "reason": reason})
	}
}
