package api

import (
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/directory"
	"github.com/teamguess/backend/internal/jobs"
	"github.com/teamguess/backend/internal/store"
)

// Gender review (company edition, moderators + admins): the effective gender of every person with its source
// (override > photo estimate > first name > unknown) and a narrowly scoped override endpoint – it only changes
// the "gender" key of users.overrides. Admins can also set it in the override dialog (PUT …/overrides).
// Players never see any of this; it only steers the distractor selection.

type genderPersonView struct {
	ID          uuid.UUID        `json:"id"`
	DisplayName string           `json:"displayName"`
	Photo       *string          `json:"photo"`
	GenderInfo  store.GenderInfo `json:"genderInfo"`
	AgeInfo     store.AgeInfo    `json:"ageInfo"`
}

func genderView(r store.GenderRow) genderPersonView {
	return genderPersonView{ID: r.ID, DisplayName: r.DisplayName, Photo: r.PhotoKey, GenderInfo: r.Info(), AgeInfo: r.Age()}
}

// staffGenders: GET /api/admin/genders?tenant= – all people with their effective gender.
func (s *Server) staffGenders(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	if t.Edition == store.EditionFamily {
		writeErr(w, http.StatusBadRequest, "family_tenant") // family persons have an explicit gender field
		return
	}
	var rows []store.GenderRow
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		rows, e = store.ListGenders(r.Context(), tx)
		return e
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]genderPersonView, 0, len(rows))
	for _, x := range rows {
		if x.Enabled { // deactivated accounts are never in questions → not listed
			out = append(out, genderView(x))
		}
	}
	writeJSON(w, 200, map[string]any{"people": out})
}

// staffSetGender: PUT /api/admin/users/{id}/gender?tenant= {"gender": "m"|"f"|"x"|null} – null/"" removes the
// override (back to the automatic value).
func (s *Server) staffSetGender(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	if t.Edition == store.EditionFamily {
		writeErr(w, http.StatusBadRequest, "family_tenant")
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var in struct {
		Gender *string `json:"gender"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	g := ""
	if in.Gender != nil {
		g = *in.Gender
	}
	if g != "" && !directory.ValidGender(g) {
		writeErr(w, 400, "invalid_gender")
		return
	}
	var row store.GenderRow
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		if _, err := store.GetGenderRow(r.Context(), tx, id); err != nil {
			return err
		}
		if err := store.SetGenderOverride(r.Context(), tx, id, g); err != nil {
			return err
		}
		var e error
		row, e = store.GetGenderRow(r.Context(), tx, id)
		return e
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	s.Engine.InvalidateDirectory(t.ID)
	slog.InfoContext(r.Context(), "gender override changed", "tenant", t.Slug, "user", id, "by", principal(r).UserID, "gender", g)
	writeJSON(w, 200, genderView(row))
}

// staffSetAge: PUT /api/admin/users/{id}/age?tenant= {"age": "30-39"|null} – manual age group (same groups as the
// photo estimate); null/"" removes it (back to the estimate).
func (s *Server) staffSetAge(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	if t.Edition == store.EditionFamily {
		writeErr(w, http.StatusBadRequest, "family_tenant") // family persons have a birth date
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var in struct {
		Age *string `json:"age"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	a := ""
	if in.Age != nil {
		a = *in.Age
	}
	if a != "" && !store.ValidAgeBracket(a) {
		writeErr(w, 400, "invalid_age")
		return
	}
	var row store.GenderRow
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		if _, err := store.GetGenderRow(r.Context(), tx, id); err != nil {
			return err
		}
		if err := store.SetAgeOverride(r.Context(), tx, id, a); err != nil {
			return err
		}
		var e error
		row, e = store.GetGenderRow(r.Context(), tx, id)
		return e
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	s.Engine.InvalidateDirectory(t.ID)
	slog.InfoContext(r.Context(), "age override changed", "tenant", t.Slug, "user", id, "by", principal(r).UserID, "age", a)
	writeJSON(w, 200, genderView(row))
}

// adminFaceMatch: GET /api/admin/face-match?tenant= – Gesichts-Match settings and progress of the tenant.
func (s *Server) adminFaceMatch(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	st, err := s.Engine.FaceStatusOf(r.Context(), t)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, st)
}

// afterFaceModeChange: switched off → delete the tenant's traits (privacy); switched on → analyze right away.
func (s *Server) afterFaceModeChange(r *http.Request, tenantID uuid.UUID, oldMode, newMode string) error {
	if oldMode == newMode {
		return nil
	}
	if newMode == "off" {
		_, err := s.Engine.DisableFaceMatch(r.Context(), tenantID)
		return err
	}
	if s.Queue != nil {
		jobs.EnqueuePhotoTraits(r.Context(), s.Queue, tenantID)
	}
	return nil
}
