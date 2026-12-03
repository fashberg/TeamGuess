package game

import (
	"maps"
	"math"
	"math/rand/v2"
	"strings"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/store"
)

// Random answers of own person questions ("Wer von uns war schon mal in Australien?"): the creator is the correct
// answer, so the wrong answers should be just as plausible. Each candidate of the creator's gender (anybody when
// there are too few) is weighted by
//   - closeness to the creator (same team / close relatives first),
//   - a similar distance to the player as the creator (no "I don't know her at all" giveaway),
//   - a similar age (family birth date, otherwise the photo's age bracket),
//   - activity: recently active players and above all players with own questions are preferred.

// AttachActivity sets the game activity per user id (family: on the user's linked person).
func (d *Directory) AttachActivity(m map[uuid.UUID]store.PlayerActivity) {
	for id, a := range m {
		e := d.all[id]
		if e == nil && d.self != nil {
			e = d.all[d.self[id]]
		}
		if e != nil {
			e.Activity = a
		}
	}
}

// approxAge: age in years (family: public birth date; else the middle of the photo's age bracket).
func (d *Directory) approxAge(e *store.DirEntry) (float64, bool) {
	if fp := d.fp(e.ID); fp != nil && fp.birth != nil {
		return d.fam.now.Sub(*fp.birth).Hours() / (24 * 365.25), true
	}
	if e.Traits != nil {
		if i := ageIndex(e.Traits.AgeBracket); i >= 0 {
			return float64(10*i + 15), true // <20 → 15, 20-29 → 25, …, 70+ → 75
		}
	}
	return 0, false
}

// activityWeight: ×2 recently active, ×1.3 played before; ×2.5 with own active questions.
func activityWeight(a store.PlayerActivity) float64 {
	w := 1.0
	switch {
	case a.Recent:
		w = 2
	case a.Played:
		w = 1.3
	}
	if a.Questions > 0 {
		w *= 2.5
	}
	return w
}

// distractorWeight: plausibility of c as a wrong answer next to the correct person ref (closeness, distance to
// the player, age – see above; activity is added by personalDistractor). player/near: distances from the player /
// from ref (nil = unknown).
func (d *Directory) distractorWeight(c, ref *store.DirEntry, player, near *Distances) float64 {
	w := 1.0
	if dc, ok := near.Of(c.ID); ok { // closeness to ref: 1 for the closest, then falling off
		w *= math.Max(math.Pow(0.6, math.Max(dc-1, 0)), 0.03)
	}
	if dr, ok := player.Of(ref.ID); ok {
		w *= [...]float64{1, 0.8, 0.4, 0.15, 0.06}[player.distBucket(dr, c)]
	}
	ar, okr := d.approxAge(ref)
	ac, okc := d.approxAge(c)
	if okr && okc {
		w *= math.Max(math.Exp(-math.Abs(ar-ac)/8), 0.05)
	} else {
		w *= 0.4 // unknown age: neither preferred nor ruled out
	}
	return w
}

// isDeceased: family persons who died (flag or date of death); always false in company tenants.
func (d *Directory) isDeceased(id uuid.UUID) bool {
	if !d.IsFamily() {
		return false
	}
	fp := d.fam.persons[id]
	return fp != nil && fp.deceased()
}

// personalDistractor: a weighted random wrong answer for ref among the unused people, preferably of ref's gender.
// Deceased persons are left out unless ref died as well ("Who drives a Mazda?" must not offer a late grandmother);
// wrong answers the creator picked by hand are kept as chosen, dead or alive.
func personalDistractor(d *Directory, used map[uuid.UUID]bool, player, near *Distances, ref *store.DirEntry) *store.DirEntry {
	if !d.isDeceased(ref.ID) {
		living := maps.Clone(used)
		for _, u := range d.Users {
			if d.isDeceased(u.ID) {
				living[u.ID] = true
			}
		}
		if p := personalDistractorFrom(d, living, player, near, ref); p != nil {
			return p
		}
	}
	return personalDistractorFrom(d, used, player, near, ref)
}

func personalDistractorFrom(d *Directory, used map[uuid.UUID]bool, player, near *Distances, ref *store.DirEntry) *store.DirEntry {
	pick := func(skip map[uuid.UUID]bool) *store.DirEntry {
		var cands []*store.DirEntry
		var weights []float64
		total := 0.0
		for _, u := range d.Users {
			if skip[u.ID] {
				continue
			}
			w := d.distractorWeight(u, ref, player, near) * activityWeight(u.Activity)
			cands, weights = append(cands, u), append(weights, w)
			total += w
		}
		if len(cands) == 0 {
			return nil
		}
		r := rand.Float64() * total
		for i, w := range weights {
			if r -= w; r <= 0 {
				return cands[i]
			}
		}
		return cands[len(cands)-1]
	}
	if g := knownGender(ref); g != "" {
		other := maps.Clone(used)
		for _, u := range d.Users {
			if u.Gender != g {
				other[u.ID] = true
			}
		}
		if p := pick(other); p != nil {
			return p
		}
	}
	return pick(used)
}

// ---- Distractors of generated questions ----
//
// Generated person questions draw their wrong answers from a capped band around the correct person (family:
// kinBand, ≤ 2..5 kinship steps; company: closeBand, org distance from the correct person) and, within the band,
// weighted: closer to the correct person, similar distance to the player, similar age, look-alike photo and a
// similar given name or surname make a wrong answer more likely. The weights get sharper with the tier – beginners
// see a softer mix, experienced players the trickiest neighbours. Gender is narrowed beforehand (pickPeople/famPick).

// closeCaps: org distances (from the correct person) a company band is widened through until it has enough people;
// the start depends on the tier (closeStart): beginners get the wider surroundings, experienced players the team.
var closeCaps = []float64{1.5, 2.5, 3.5, 5, 7}

func closeStart(tier int) int { return max(0, 3-max(tier, 1)) } // tier 1 → 3.5, tier 2 → 2.5, tier 3+ → 1.5

// nearOf: distances from the correct person (computed once per question).
func (b *builder) nearOf(correct *store.DirEntry) *Distances {
	if b.near == nil || b.nearFor != correct.ID {
		b.near, b.nearFor = b.d.ComputeDistances(correct.ID), correct.ID
	}
	return b.near
}

// closeBand: company – the pool's people within the smallest closeCaps distance of correct that leaves at least
// need of them (nil = too few even at the widest cap, or no distances).
func (b *builder) closeBand(correct *store.DirEntry, pool []*store.DirEntry, need int) []*store.DirEntry {
	near := b.nearOf(correct)
	if near == nil {
		return nil
	}
	for _, c := range closeCaps[closeStart(b.tier):] {
		var out []*store.DirEntry
		for _, x := range pool {
			if d, ok := near.Of(x.ID); ok && x.ID != correct.ID && x.ID != b.player && d <= c {
				out = append(out, x)
			}
		}
		if len(out) >= need {
			return out
		}
	}
	return nil
}

// nameLikeness (0..1): how alike the given names or surnames of two people are (similarity, only clear matches).
func nameLikeness(a, c *store.DirEntry) float64 {
	best := 0.0
	for _, pair := range [][2]*string{{a.GivenName, c.GivenName}, {a.Surname, c.Surname}} {
		x, y := strings.ToLower(strings.TrimSpace(deref(pair[0]))), strings.ToLower(strings.TrimSpace(deref(pair[1])))
		if x != "" && y != "" {
			best = max(best, similarity(x, y))
		}
	}
	if best < 0.6 {
		return 0
	}
	return best
}

// distractorScore: weight of c as a wrong answer of a generated question about correct (see above).
func (b *builder) distractorScore(c, correct *store.DirEntry) float64 {
	w := b.d.distractorWeight(c, correct, b.dist, b.nearOf(correct))
	w *= 1 + lookSimilarity(correct, c) + nameLikeness(correct, c)
	return math.Pow(w, 0.6+0.2*float64(min(max(b.tier, 1), 5)-1)) // tier 1: ×0.6 … tier 5: ×1.4
}

// weightedPick: one candidate drawn by distractorScore among those ok accepts (nil = none left).
func (b *builder) weightedPick(correct *store.DirEntry, cands []*store.DirEntry, ok func(*store.DirEntry) bool) *store.DirEntry {
	var xs []*store.DirEntry
	var ws []float64
	total := 0.0
	for _, c := range cands {
		if !ok(c) {
			continue
		}
		w := b.distractorScore(c, correct)
		xs, ws = append(xs, c), append(ws, w)
		total += w
	}
	if len(xs) == 0 {
		return nil
	}
	r := b.rng.Float64() * total
	for i, w := range ws {
		if r -= w; r <= 0 {
			return xs[i]
		}
	}
	return xs[len(xs)-1]
}
