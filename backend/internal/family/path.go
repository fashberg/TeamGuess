package family

import "github.com/google/uuid"

// Path: the shortest chain of direct family edges from a to b – parent, child, partner (current or former) and
// sibling (explicit or through a shared parent, so "Vater → Sohn" collapses into "Bruder") – over persons ok accepts
// (a and b included). nil if there is none within maxEdges edges.
func (g *Graph) Path(a, b uuid.UUID, maxEdges int, ok func(uuid.UUID) bool) []uuid.UUID {
	if g.Persons[a] == nil || g.Persons[b] == nil || !ok(a) || !ok(b) {
		return nil
	}
	if a == b {
		return []uuid.UUID{a}
	}
	prev := map[uuid.UUID]uuid.UUID{a: a}
	depth := map[uuid.UUID]int{a: 0}
	queue := []uuid.UUID{a}
	for len(queue) > 0 {
		x := queue[0]
		queue = queue[1:]
		if depth[x] >= maxEdges {
			continue
		}
		for _, y := range g.neighbours(x) {
			if _, seen := prev[y]; seen || !ok(y) || g.Persons[y] == nil || g.Persons[y].IsPet() {
				continue
			}
			prev[y], depth[y] = x, depth[x]+1
			if y == b {
				var out []uuid.UUID
				for n := b; n != a; n = prev[n] {
					out = append(out, n)
				}
				out = append(out, a)
				for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
					out[i], out[j] = out[j], out[i]
				}
				return out
			}
			queue = append(queue, y)
		}
	}
	return nil
}

// neighbours: persons one family edge away (siblings and partners first, so equal-length paths prefer them).
func (g *Graph) neighbours(x uuid.UUID) []uuid.UUID {
	var out []uuid.UUID
	for _, s := range g.siblings[x] {
		out = append(out, s.other)
	}
	for _, p := range g.parents[x] {
		for _, c := range g.children[p] {
			if c != x {
				out = append(out, c)
			}
		}
	}
	for _, p := range g.partners[x] {
		out = append(out, p.Other)
	}
	out = append(out, g.parents[x]...)
	return append(out, g.children[x]...)
}

// PathText: "Max → Ehefrau Anna → Schwester Berta → Ehemann Udo" – every step names the next person's role
// relative to the previous one (lang "de" or "en"); "" when a step has no label.
func (g *Graph) PathText(path []uuid.UUID, lang string, name func(uuid.UUID) string) string {
	if len(path) < 2 {
		return ""
	}
	out := name(path[0])
	for i := 1; i < len(path); i++ {
		k, ok := g.Kinship(path[i-1], path[i])
		if !ok {
			return ""
		}
		l := g.Label(k, lang, g.Persons[path[i]])
		if l == "" {
			return ""
		}
		out += " → " + l + " " + name(path[i])
	}
	return out
}
