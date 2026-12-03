package api

// "Wen meiner Kontakte sieht diese Person?" (tree card): which of the persons the viewer could see at the tenant's
// maximum range a selected player sees at their own current range, which ones they hide because their range is
// below the maximum, and how many further persons they see that lie outside the viewer's reach. Only ids the viewer
// may see anyway leave the server, plus a count.

import (
	"context"
	"net/http"
	"sort"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/famview"
	"github.com/teamguess/backend/internal/store"
)

// familyMaxRadius: the tenant's maximum range of the visibility filter (0 = filter off).
func familyMaxRadius(t store.Tenant) int {
	fv := familyVisibilityJSON(t, nil, false)
	if fv == nil {
		return 0
	}
	return fv["max"].(int)
}

// familyPersonSees: GET /api/family/persons/{id}/sees → {radius, max, atMax, seen, hidden, extra}.
// 404 not_found (unknown, invisible or pet), 409 filter_off (everybody sees everybody), 409 no_login.
func (s *Server) familyPersonSees(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id")
		return
	}
	var out map[string]any
	_ = s.withFamily(w, r, false, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		p := c.person(id)
		if p == nil || p.IsPet() {
			return errStatus(http.StatusNotFound, "not_found")
		}
		mx := familyMaxRadius(c.t)
		if mx == 0 {
			return errStatus(http.StatusConflict, "filter_off")
		}
		if p.UserID == nil {
			return errStatus(http.StatusConflict, "no_login")
		}
		anchors, err := store.ListFamilyAnchors(ctx, tx)
		if err != nil {
			return err
		}
		own, err := store.FamilyRadiusSetting(ctx, tx, *p.UserID)
		if err != nil {
			return err
		}
		// the selected login always plays within its range here (also staff: their admin mode is their own business)
		cur := c.t.FamilyRadius(own)
		theirs := famview.Build(c.g, anchors, *p.UserID, cur)
		theirsMax := theirs
		if cur < mx {
			theirsMax = famview.Build(c.g, anchors, *p.UserID, mx)
		}
		// the viewer at the maximum (the tree switches to it); nil = sees everyone (admin mode)
		var mine *family.View
		if c.view.Filtered() {
			mine = famview.Build(c.g, anchors, c.userID, mx)
		}
		seen, hidden, extra := []uuid.UUID{}, []uuid.UUID{}, 0
		for pid, q := range c.g.Persons {
			if pid == id {
				continue
			}
			if !c.fresh[pid] && !mine.Sees(pid) {
				if !q.IsPet() && theirs.Sees(pid) {
					extra++
				}
				continue
			}
			switch {
			case theirs.Sees(pid):
				seen = append(seen, pid)
			case theirsMax.Sees(pid):
				hidden = append(hidden, pid)
			}
		}
		byID := func(l []uuid.UUID) {
			sort.Slice(l, func(i, j int) bool { return l[i].String() < l[j].String() })
		}
		byID(seen)
		byID(hidden)
		out = map[string]any{"radius": cur, "max": mx, "atMax": cur >= mx, "seen": seen, "hidden": hidden, "extra": extra}
		return nil
	}) && writeOK(w, out)
}
