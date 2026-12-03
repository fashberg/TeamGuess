// Package famview resolves the family visibility filter (docs/multifamily.md) for one viewer: which persons a player
// may see in tenants that enabled tenants.settings.familyVisibility. Shared by the API (lists, tree, to-dos …) and
// the game (questions, answer options, leaderboard).
//
// Rules: admins see everyone; everybody else (moderators included) sees the persons within their radius in kinship
// steps (family.MetricKinship, the player's own radius up to the tenant maximum), the persons tied to them by an
// anchor ("created by"/"invited by", not removed) or a direct social edge (friends and godparent/godchild links: plus
// that person's close circle – partners, parents and their partners, children, siblings), the friends and godchildren of the
// closest family (parents, siblings, current partner, children), and the pets of everyone visible.
// A relation a player entered between their own person and someone they did not create ("self-attachment") only
// counts once it is no longer mod_pending (approved by a moderator/admin or confirmed by the other side; confirmed_at
// alone isn't enough – it is set at once when nobody else with a login is concerned) – otherwise a stranger with the join
// link could attach themselves to the family and see everything. Likewise a claimed person ("Bist du …?") whose
// claim still waits for confirmation (claim_pending, tenant setting confirmClaims): the viewer is treated like a
// player without person node (own anchors only) but always sees their own person.
package famview

import (
	"context"
	"hash/fnv"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/store"
)

// For returns the view of user (nil = sees everyone: filter off, or an admin in admin mode). g is the tenant's full kinship graph.
func For(ctx context.Context, tx pgx.Tx, t store.Tenant, g *family.Graph, userID uuid.UUID, role string) (*family.View, error) {
	// role is the effective role: admins only bypass the filter in admin mode (api/admin_mode.go) – otherwise they
	// play within their range like everybody else
	if !t.FamilyVisibilityOn() || store.IsAdminRole(role) {
		return nil, nil
	}
	own, err := store.FamilyRadiusSetting(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	anchors, err := store.ListFamilyAnchors(ctx, tx)
	if err != nil {
		return nil, err
	}
	return cached(t.ID, g, anchors, userID, t.FamilyRadius(own)), nil
}

// Pending: relations that do not count for visibility yet (unconfirmed self-attachments, see package doc).
func Pending(g *family.Graph, anchors []store.FamilyAnchor) map[uuid.UUID]bool {
	created := map[[2]uuid.UUID]bool{} // (user, person) the user entered
	for _, a := range anchors {
		if a.Kind == store.AnchorCreated {
			created[[2]uuid.UUID{a.UserID, a.PersonID}] = true
		}
	}
	out := map[uuid.UUID]bool{}
	for _, r := range g.Relations() {
		if !r.ModPending || r.CreatedBy == nil { // moderated, confirmed by the other side, or entered by staff/imports
			continue
		}
		me := g.PersonByUser(*r.CreatedBy)
		if me == nil || (r.A != me.ID && r.B != me.ID) {
			continue
		}
		other := r.A
		if other == me.ID {
			other = r.B
		}
		if p := g.Person(other); p != nil && p.CreatedBy != nil && *p.CreatedBy == *r.CreatedBy {
			continue // a person the player entered themselves
		}
		if !created[[2]uuid.UUID{*r.CreatedBy, other}] {
			out[r.ID] = true
		}
	}
	return out
}

// Build computes the view without caching.
func Build(g *family.Graph, anchors []store.FamilyAnchor, userID uuid.UUID, radius int) *family.View {
	return build(visGraph(g, Pending(g, anchors)), g, anchors, userID, radius)
}

// BuildPerson computes the view person id would have (the admin test in the tree): the linked login's view, or
// for a person without login the same rules as if it had one (kinship radius, direct social edges, the persons
// whose login entered or invited it).
func BuildPerson(g *family.Graph, anchors []store.FamilyAnchor, id uuid.UUID, radius int) *family.View {
	p := g.Person(id)
	if p == nil {
		return nil
	}
	if p.UserID != nil {
		return Build(g, anchors, *p.UserID, radius)
	}
	return buildFrom(visGraph(g, Pending(g, anchors)), g, anchors, id, uuid.Nil, radius)
}

func visGraph(g *family.Graph, pending map[uuid.UUID]bool) *family.Graph {
	if len(pending) == 0 {
		return g
	}
	persons := make([]family.Person, 0, len(g.Persons))
	for _, p := range g.Persons {
		persons = append(persons, *p)
	}
	rels := make([]family.Relation, 0, len(g.Relations()))
	for _, r := range g.Relations() {
		if !pending[r.ID] {
			rels = append(rels, r)
		}
	}
	return family.New(persons, rels)
}

func build(vg, g *family.Graph, anchors []store.FamilyAnchor, userID uuid.UUID, radius int) *family.View {
	p := g.PersonByUser(userID)
	if p == nil {
		return buildFrom(vg, g, anchors, uuid.Nil, userID, radius)
	}
	if p.ClaimPending {
		return withPerson(buildFrom(vg, g, anchors, uuid.Nil, userID, radius), vg, p.ID, radius)
	}
	return buildFrom(vg, g, anchors, p.ID, userID, radius)
}

// withPerson: v plus the viewer's own person (pending claim: the view is that of a player without person node).
func withPerson(v *family.View, vg *family.Graph, id uuid.UUID, radius int) *family.View {
	anchored := map[uuid.UUID]bool{id: true}
	for _, o := range v.IDs() {
		anchored[o] = true
	}
	out := vg.NewView(uuid.Nil, radius, anchored)
	out.Dist = v.Dist
	return out
}

// buildFrom: the view of person me (uuid.Nil: none yet) logged in as userID (uuid.Nil: no login).
func buildFrom(vg, g *family.Graph, anchors []store.FamilyAnchor, me, userID uuid.UUID, radius int) *family.View {
	anchored := map[uuid.UUID]bool{}
	for _, a := range anchors {
		if a.RemovedAt != nil {
			continue
		}
		if userID != uuid.Nil && a.UserID == userID {
			anchored[a.PersonID] = true
		}
		if me != uuid.Nil && a.PersonID == me {
			if op := g.PersonByUser(a.UserID); op != nil {
				anchored[op.ID] = true
			}
		}
	}
	if me != uuid.Nil {
		for _, s := range vg.SocialOf(me) {
			anchored[s.Other] = true
			if s.Kind == family.RelFriend { // friends: their close circle too
				for _, o := range vg.CloseCircle(s.Other) {
					anchored[o] = true
				}
			}
		}
		// the friends and godchildren of my closest family – parents, siblings, current partner, children – are
		// visible to me (not to their partners or children, not to an ex-partner)
		// my current partner: also their close circle, like for my own friends and godchildren
		partner := map[uuid.UUID]bool{}
		for _, pt := range vg.Partners(me) {
			if pt.Current {
				partner[pt.Other] = true
			}
		}
		for _, r := range innerFamily(vg, me) {
			var theirs []uuid.UUID
			for _, sc := range vg.SocialOf(r) {
				if sc.Kind == family.RelFriend {
					theirs = append(theirs, sc.Other)
				}
			}
			theirs = append(theirs, vg.Godchildren(r)...)
			for _, x := range theirs {
				anchored[x] = true
				if partner[r] {
					for _, o := range vg.CloseCircle(x) {
						anchored[o] = true
					}
				}
			}
		}
		for id := range vg.Persons { // godchildren (godparent edges are kept apart from the social ones) and their circle
			for _, gp := range vg.Godparents(id) {
				if gp == me {
					anchored[id] = true
					for _, o := range vg.CloseCircle(id) {
						anchored[o] = true
					}
				}
			}
		}
	}
	delete(anchored, me)
	return vg.NewView(me, radius, anchored)
}

// ---- cache: views per (tenant, user), valid while graph version, anchors and radius are unchanged ----

type viewEntry struct {
	key uint64
	v   *family.View
	at  time.Time
}

type graphEntry struct {
	key uint64
	vg  *family.Graph
}

var (
	mu     sync.Mutex
	views  = map[[2]uuid.UUID]viewEntry{}
	graphs = map[uuid.UUID]graphEntry{}
)

const viewTTL = 10 * time.Minute

// linkKey: what the view depends on beyond the graph version (which hashes only the kinship structure): logins of
// the persons, pending claims and pending relations (self-attachments). Order-independent sum of item hashes.
func linkKey(g *family.Graph) uint64 {
	var sum uint64
	item := func(parts ...[]byte) {
		h := fnv.New64a()
		for _, b := range parts {
			_, _ = h.Write(b)
		}
		sum += h.Sum64()
	}
	for id, p := range g.Persons {
		if p.UserID != nil {
			flag := []byte{0}
			if p.ClaimPending {
				flag[0] = 1
			}
			item(id[:], p.UserID[:], flag)
		}
	}
	for _, r := range g.Relations() {
		if r.ModPending && r.CreatedBy != nil {
			item(r.ID[:], r.CreatedBy[:])
		}
	}
	return sum
}

func cached(tenantID uuid.UUID, g *family.Graph, anchors []store.FamilyAnchor, userID uuid.UUID, radius int) *family.View {
	h := fnv.New64a()
	var b [8]byte
	put := func(x uint64) {
		for i := range b {
			b[i] = byte(x >> (8 * i))
		}
		_, _ = h.Write(b[:])
	}
	put(g.Version())
	put(linkKey(g))
	for _, a := range anchors {
		_, _ = h.Write(a.ID[:])
		if a.RemovedAt != nil {
			put(1)
		}
	}
	gkey := h.Sum64()
	put(uint64(radius))
	vkey := h.Sum64()
	k := [2]uuid.UUID{tenantID, userID}
	mu.Lock()
	if e, ok := views[k]; ok && e.key == vkey && time.Since(e.at) < viewTTL {
		mu.Unlock()
		return e.v
	}
	ge, ok := graphs[tenantID]
	mu.Unlock()
	if !ok || ge.key != gkey {
		ge = graphEntry{key: gkey, vg: visGraph(g, Pending(g, anchors))}
	}
	v := build(ge.vg, g, anchors, userID, radius)
	mu.Lock()
	graphs[tenantID] = ge
	if len(views) > 20000 { // crude bound: drop everything rather than track usage
		views = map[[2]uuid.UUID]viewEntry{}
	}
	views[k] = viewEntry{key: vkey, v: v, at: time.Now()}
	mu.Unlock()
	return v
}

// ViewsByRadius: the user's view for every radius from..to (the tree's range slider previews how many persons each
// step would show). Not cached per radius: the view cache keeps the user's current radius only.
func ViewsByRadius(ctx context.Context, tx pgx.Tx, t store.Tenant, g *family.Graph, userID uuid.UUID, from, to int) (map[int]*family.View, error) {
	anchors, err := store.ListFamilyAnchors(ctx, tx)
	if err != nil {
		return nil, err
	}
	vg := visGraph(g, Pending(g, anchors))
	out := make(map[int]*family.View, to-from+1)
	for r := from; r <= to; r++ {
		out[r] = build(vg, g, anchors, userID, r)
	}
	return out, nil
}

// innerFamily: parents, siblings, current partners and children of id.
func innerFamily(g *family.Graph, id uuid.UUID) []uuid.UUID {
	out := append([]uuid.UUID{}, g.Parents(id)...)
	for _, sb := range g.Siblings(id) {
		out = append(out, sb.ID)
	}
	for _, pt := range g.Partners(id) {
		if pt.Current {
			out = append(out, pt.Other)
		}
	}
	return append(out, g.Children(id)...)
}
