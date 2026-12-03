package api

// Visibility filter test for admins (docs/multifamily.md): the tree shows who a selected
// person would see with a given radius, and the "created by"/"invited by" anchors that keep persons visible
// without a relation path. Only admins can remove (or restore) an anchor.

import (
	"context"
	"log/slog"
	"net/http"
	"sort"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/famview"
	"github.com/teamguess/backend/internal/store"
)

type famAnchorJSON struct {
	ID        uuid.UUID  `json:"id"`
	Kind      string     `json:"kind"`      // created | invited
	Direction string     `json:"direction"` // by: the selected person was created/invited by other; of: … created/invited other
	PersonID  *uuid.UUID `json:"personId"`  // other side's person (nil: the creator has no person node)
	Name      string     `json:"name"`
	Removed   bool       `json:"removed"`
}

// anchorsOf: the anchors touching person id (incl. removed ones) and the set of persons they keep visible.
func (c *famCtx) anchorsOf(list []store.FamilyAnchor, id uuid.UUID) ([]famAnchorJSON, map[uuid.UUID]bool) {
	p := c.g.Person(id)
	out, anchored := []famAnchorJSON{}, map[uuid.UUID]bool{}
	for _, a := range list {
		j := famAnchorJSON{ID: a.ID, Kind: a.Kind, Removed: a.RemovedAt != nil}
		switch {
		case a.PersonID == id:
			j.Direction = "by"
			j.Name = c.names[a.UserID]
			if op := c.g.PersonByUser(a.UserID); op != nil {
				j.PersonID, j.Name = &op.ID, op.DisplayName()
			}
		case p.UserID != nil && a.UserID == *p.UserID:
			op := c.g.Person(a.PersonID)
			if op == nil { // soft-deleted
				continue
			}
			j.Direction, j.PersonID, j.Name = "of", &op.ID, op.DisplayName()
		default:
			continue
		}
		if !j.Removed && j.PersonID != nil && *j.PersonID != id {
			anchored[*j.PersonID] = true
		}
		out = append(out, j)
	}
	return out, anchored
}

// adminFamilyVisibility: GET /api/admin/family/visibility/{id}?radius=1..10&metric=kinship|hops – who person id
// would see with the visibility filter (nearest first) and how many persons stay hidden.
func (s *Server) adminFamilyVisibility(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	radius, err := strconv.Atoi(r.URL.Query().Get("radius"))
	if err != nil || radius < 1 || radius > family.MaxVisibilityRadius {
		writeErr(w, 400, "bad_radius")
		return
	}
	metric := r.URL.Query().Get("metric")
	if metric != family.MetricHops {
		metric = family.MetricKinship
	}
	var out map[string]any
	_ = s.withFamily(w, r, true, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		if c.g.Person(id) == nil {
			return store.ErrNotFound
		}
		list, err := store.ListFamilyAnchors(ctx, tx)
		if err != nil {
			return err
		}
		anchors, anchored := c.anchorsOf(list, id)
		// kinship: exactly what the real filter (internal/famview) would show; hops: comparison only
		var visible map[uuid.UUID]bool
		var dist map[uuid.UUID]int
		if metric == family.MetricHops {
			visible, dist = c.g.VisibleFrom(id, radius, metric, anchored)
		} else {
			v := famview.BuildPerson(c.g, list, id, radius)
			visible, dist = map[uuid.UUID]bool{}, v.Dist
			for _, pid := range v.IDs() {
				visible[pid] = true
			}
		}
		persons := []map[string]any{}
		for pid := range visible {
			if pid == id {
				continue
			}
			p := c.g.Person(pid)
			n := map[string]any{"id": pid, "name": p.DisplayName(), "kind": p.Kind, "deceased": p.Deceased,
				"dist": nil, "rel": nil, "anchored": anchored[pid]}
			if d, ok := dist[pid]; ok {
				n["dist"] = d
			}
			if k, ok := c.g.Kinship(id, pid); ok {
				n["rel"] = c.kinshipJSON(k, p)
			}
			persons = append(persons, n)
		}
		key := func(n map[string]any) int {
			if d, ok := n["dist"].(int); ok {
				return d
			}
			return 99
		}
		sort.Slice(persons, func(i, j int) bool {
			if a, b := key(persons[i]), key(persons[j]); a != b {
				return a < b
			}
			return persons[i]["name"].(string) < persons[j]["name"].(string)
		})
		hidden := len(c.g.Persons) - len(visible)
		if !visible[id] {
			hidden-- // the selected person itself never counts as hidden
		}
		out = map[string]any{"id": id, "radius": radius, "metric": metric, "persons": persons,
			"hidden": hidden, "anchors": anchors}
		return nil
	}) && writeOK(w, out)
}

// adminSetFamilyAnchor: DELETE /api/admin/family/anchors/{id} removes an anchor, POST …/{id}/restore brings it back.
func (s *Server) adminSetFamilyAnchor(remove bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := uuid.Parse(chi.URLParam(r, "id"))
		if err != nil {
			writeErr(w, 400, "bad_id")
			return
		}
		var by *uuid.UUID
		if remove {
			uid := principal(r).UserID
			by = &uid
		}
		var a store.FamilyAnchor
		var tenant string
		if s.withFamily(w, r, true, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
			tenant = c.t.Slug
			var err error
			a, err = store.SetFamilyAnchorRemoved(ctx, tx, id, by)
			return err
		}) {
			if remove {
				slog.InfoContext(r.Context(), "audit: family anchor removed", "tenant", tenant, "anchor", id,
					"kind", a.Kind, "user", a.UserID, "person", a.PersonID, "by", principal(r).UserID, "critical", true)
			} else {
				slog.InfoContext(r.Context(), "audit: family anchor restored", "tenant", tenant, "anchor", id,
					"kind", a.Kind, "user", a.UserID, "person", a.PersonID, "by", principal(r).UserID)
			}
			writeJSON(w, 200, map[string]any{"removed": a.RemovedAt != nil})
		}
	}
}

// familyVisibilityJSON: the visibility filter for GET /api/settings and /api/me – {enabled, default, max} plus
// "radius" (the effective own radius) when own is given (withRadius); nil when the tenant has no active filter.
func familyVisibilityJSON(t store.Tenant, own *int, withRadius bool) map[string]any {
	if !t.FamilyVisibilityOn() {
		return nil
	}
	mx := store.FamilyRadiusMax
	if v := t.Settings.FamilyVisibility; v.Max >= 1 {
		mx = max(store.FamilyRadiusMin, min(v.Max, family.MaxVisibilityRadius))
	}
	out := map[string]any{"enabled": true, "default": t.FamilyRadius(nil), "max": mx, "min": store.FamilyRadiusMin}
	if withRadius {
		out["radius"] = t.FamilyRadius(own)
	}
	return out
}

// validateFamilyVisibility checks (and completes) settings.familyVisibility of a tenant: family tenants only,
// max FamilyRadiusMin..10, default FamilyRadiusMin..max; missing values are filled with the defaults. Returns an
// error code ("" = ok).
func validateFamilyVisibility(st *store.TenantSettings, edition string) string {
	v := st.FamilyVisibility
	if v == nil {
		return ""
	}
	if edition != store.EditionFamily {
		if v.Enabled || v.ConfirmClaims {
			return "family_visibility_family_only"
		}
		st.FamilyVisibility = nil
		return ""
	}
	if v.Max == 0 {
		v.Max = store.FamilyRadiusMax
	}
	if v.Default == 0 {
		v.Default = min(store.FamilyRadiusDefault, v.Max)
	}
	if v.Max < store.FamilyRadiusMin || v.Max > family.MaxVisibilityRadius || v.Default < store.FamilyRadiusMin || v.Default > v.Max {
		return "invalid_family_visibility"
	}
	return ""
}
