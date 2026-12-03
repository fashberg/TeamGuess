package family

import (
	"time"

	"github.com/google/uuid"
)

// validation error codes (API: 409 with this code)
const (
	ErrTooManyParents = "too_many_parents"
	ErrCycle          = "cycle"
	ErrImplausibleAge = "implausible_age"
	ErrRelationExists = "relation_exists"
	ErrUseParents     = "use_parents"
	ErrInvalidKind    = "invalid_kind"
	ErrPetRelation    = "pet_relation"
	ErrNotFound       = "person_not_found"
	ErrCloseKin       = "close_kin"          // partner/sibling/parent edge between persons that are already closely related
	ErrParentTooYoung = "parent_too_young"   // the parent would have been younger than HardMinParentAge (birth ranges)
	ErrParentDied     = "parent_died"        // the parent died more than ParentDeathMonths before the child's birth
	ErrTooYoungToWed  = "too_young_to_marry" // married before MinMarriageAge (wedding date, else today; birth ranges)
	// plausibility rules (dates, gender roles): anyone may override them with Force (see IsSoft)
	ErrDisjointLives  = "disjoint_lifetimes" // one was born (or grew up) only after the other had died
	ErrGenderMismatch = "gender_mismatch"    // "mother"/"sister"/… but the person's gender is the other one
	ErrMotherExists   = "mother_exists"      // the child already has a (female) mother
	ErrFatherExists   = "father_exists"      // the child already has a (male) father
	ErrAlreadyMarried = "already_married"    // one of the two is still married to someone else (alive)
	// warnings (the relation is saved anyway)
	WarnAlreadyMarried = ErrAlreadyMarried // former warning code, kept for callers
)

// MinParentAge: a parent must be at least this many years older than the child (both dates known).
const MinParentAge = 12

// MinGodparentAge: a godparent must be at least this many years older than the godchild.
const MinGodparentAge = 12

// MaxSiblingGap: siblings (incl. half siblings) are born at most this many years apart.
const MaxSiblingGap = 60

// MinMarriageAge: nobody is married before this age (not overridable).
const MinMarriageAge = 16

// MinPartnerAge: a partner must have reached this age while the other one was still alive.
const MinPartnerAge = 16

// FatherDeathMonths: a father may have died up to this many months before the child's birth (mothers: not before).
const FatherDeathMonths = 10

// IsSoft reports whether a validation code is a plausibility rule that may be overridden with Force ("Trotzdem speichern").
func IsSoft(code string) bool {
	switch code {
	case ErrImplausibleAge, ErrDisjointLives, ErrGenderMismatch, ErrMotherExists, ErrFatherExists:
		return true
	}
	return false
}

// ValidationError: a relation violates a sanity rule.
type ValidationError struct{ Code string }

func (e *ValidationError) Error() string { return e.Code }

// ValidateOpts controls Validate.
type ValidateOpts struct {
	Force  bool      // skip the plausibility rules (IsSoft codes)
	Ignore uuid.UUID // relation id to ignore (update of an existing edge)
	// RoleOf/Role: the UI kind implies a gender for one side ("mother" → that person is f). Role is m|f.
	RoleOf uuid.UUID
	Role   string
}

// Normalize brings unordered edges (partner, sibling) into canonical order (A < B).
func Normalize(r Relation) Relation {
	if Symmetric(r.Kind) && lessID(r.B, r.A) {
		r.A, r.B = r.B, r.A
	}
	if r.Kind == RelPartner && r.Status == "" {
		r.Status = StatusCurrent
	}
	if r.Kind != RelPartner {
		r.Status = StatusCurrent
		r.Married, r.CivilDate, r.ChurchDate = false, nil, nil
	}
	if r.Kind != RelSibling {
		r.Half = false
	}
	return r
}

// Validate checks a new (normalized) relation against the graph. err is a *ValidationError;
// warnings are codes the caller should pass on to the user (the relation may be saved).
func (g *Graph) Validate(r Relation, opts ValidateOpts) (warnings []string, err error) {
	fail := func(code string) ([]string, error) { return nil, &ValidationError{Code: code} }
	a, b := g.Persons[r.A], g.Persons[r.B]
	if a == nil || b == nil {
		return fail(ErrNotFound)
	}
	if r.A == r.B {
		return fail(ErrInvalidKind)
	}
	switch r.Kind {
	case RelOwner:
		if a.IsPet() || !b.IsPet() {
			return fail(ErrInvalidKind)
		}
	case RelParent, RelPartner, RelGodparent, RelSibling, RelFriend, RelColleague, RelNeighbor, RelBoss:
		if a.IsPet() || b.IsPet() {
			return fail(ErrPetRelation)
		}
	default:
		return fail(ErrInvalidKind)
	}
	// duplicates (any status for partner edges); parent edges in both directions
	for _, e := range g.rels {
		if e.ID == opts.Ignore {
			continue
		}
		same := e.A == r.A && e.B == r.B
		if e.Kind == r.Kind && (same || (Symmetric(r.Kind) && e.A == r.B && e.B == r.A)) {
			return fail(ErrRelationExists)
		}
		// boss edges: the employee can't also be the boss of their boss
		if r.Kind == RelBoss && e.Kind == RelBoss && e.A == r.B && e.B == r.A {
			return fail(ErrCycle)
		}
	}
	// gender implied by the UI kind ("mother", "sister", …): only checked when the person's gender is known
	if !opts.Force && opts.Role != "" && (opts.RoleOf == r.A || opts.RoleOf == r.B) {
		if g := g.Persons[opts.RoleOf].Gender; (g == GenderMale || g == GenderFemale) && g != opts.Role {
			return fail(ErrGenderMismatch)
		}
	}
	switch r.Kind {
	case RelParent:
		n := 0
		for _, p := range g.parents[r.B] {
			if p != r.A {
				n++
			}
		}
		if n >= 2 {
			return fail(ErrTooManyParents)
		}
		// cycle: the parent must not be a descendant of the child
		if g.isDescendant(r.A, r.B) {
			return fail(ErrCycle)
		}
		if g.isSibling(r.A, r.B) || g.isPartner(r.A, r.B) {
			return fail(ErrCloseKin)
		}
		if code := g.parentRangeConflict(r.A, r.B); code != "" { // hard: also with Force
			return fail(code)
		}
		if !opts.Force {
			// a child has at most one mother and one father (genders known)
			role := a.Gender
			if opts.RoleOf == r.A && opts.Role != "" {
				role = opts.Role
			}
			if role == GenderMale || role == GenderFemale {
				for _, p := range g.parents[r.B] {
					if p != r.A && g.Persons[p].Gender == role {
						if role == GenderFemale {
							return fail(ErrMotherExists)
						}
						return fail(ErrFatherExists)
					}
				}
			}
			if code := parentAgeConflict(a, b, role); code != "" {
				return fail(code)
			}
			// plausibility with the birth ranges: parents at least MinParentAge years older
			if pb, cb := g.BirthRangeOf(r.A), g.BirthRangeOf(r.B); pb.feasible() && cb.feasible() && pb.Lo != nil && cb.Hi != nil &&
				pb.Lo.AddDate(MinParentAge, 0, 0).After(*cb.Hi) {
				return fail(ErrImplausibleAge)
			}
		}
	case RelSibling:
		if len(g.parents[r.A]) > 0 || len(g.parents[r.B]) > 0 {
			return fail(ErrUseParents)
		}
		if g.isDescendant(r.A, r.B) || g.isDescendant(r.B, r.A) || g.isPartner(r.A, r.B) {
			return fail(ErrCloseKin)
		}
		// partial dates: only when even the smallest possible gap is too large
		if aLo, aHi, bLo, bHi := a.BirthLo(), a.BirthHi(), b.BirthLo(), b.BirthHi(); !opts.Force && aLo != nil && bLo != nil {
			if aHi.AddDate(MaxSiblingGap, 0, 0).Before(*bLo) || bHi.AddDate(MaxSiblingGap, 0, 0).Before(*aLo) {
				return fail(ErrImplausibleAge)
			}
		}
	case RelPartner:
		if g.isDescendant(r.A, r.B) || g.isDescendant(r.B, r.A) || g.isSibling(r.A, r.B) {
			return fail(ErrCloseKin)
		}
		if r.Married && (g.tooYoungToWed(r.A, r) || g.tooYoungToWed(r.B, r)) { // hard: also with Force
			return fail(ErrTooYoungToWed)
		}
		if !opts.Force && (grewUpAfterDeath(a, b, MinPartnerAge) || grewUpAfterDeath(b, a, MinPartnerAge)) {
			return fail(ErrDisjointLives)
		}
		// a current marriage excludes another one (hard) – unless the spouse has died (widowed)
		if r.Married && r.Status != StatusFormer {
			for _, id := range []uuid.UUID{r.A, r.B} {
				for _, p := range g.partners[id] {
					if p.RelationID != opts.Ignore && p.Married && p.Current && p.Other != r.A && p.Other != r.B &&
						g.Persons[p.Other] != nil && !g.Persons[p.Other].Deceased {
						return fail(ErrAlreadyMarried)
					}
				}
			}
		}
	case RelGodparent:
		for _, gp := range g.godparents[r.A] { // the godchild can't also be the godparent of its godparent
			if gp == r.B {
				return fail(ErrCycle)
			}
		}
		if !opts.Force {
			if lo, hi := a.BirthLo(), b.BirthHi(); lo != nil && hi != nil && lo.AddDate(MinGodparentAge, 0, 0).After(*hi) {
				return fail(ErrImplausibleAge)
			}
			if d, lo := a.DeathHi(), b.BirthLo(); d != nil && lo != nil && d.Before(*lo) {
				return fail(ErrImplausibleAge)
			}
			if d, lo := b.DeathHi(), a.BirthLo(); d != nil && lo != nil && d.Before(*lo) {
				return fail(ErrDisjointLives)
			}
		}
	case RelFriend, RelColleague, RelNeighbor, RelBoss, RelOwner:
		if !opts.Force && (grewUpAfterDeath(a, b, 0) || grewUpAfterDeath(b, a, 0)) {
			return fail(ErrDisjointLives)
		}
	}
	return warnings, nil
}

// parentAgeConflict: date rules of a parent edge (missing dates never conflict; partial dates conflict only when
// every possible day does). role: gender of the parent (m: may have died up to FatherDeathMonths before the birth;
// f: must have been alive at the birth).
func parentAgeConflict(parent, child *Person, role string) string {
	if lo, hi := parent.BirthLo(), child.BirthHi(); lo != nil && hi != nil && lo.AddDate(MinParentAge, 0, 0).After(*hi) {
		return ErrImplausibleAge
	}
	if d, b := parent.DeathHi(), child.BirthLo(); d != nil && b != nil {
		limit := *b // mothers: not before the birth
		if role != GenderFemale {
			limit = b.AddDate(0, -FatherDeathMonths, 0)
		}
		if d.Before(limit) {
			return ErrImplausibleAge
		}
	}
	// the child died before the parent was MinParentAge years old
	if d, b := child.DeathHi(), parent.BirthLo(); d != nil && b != nil && d.Before(b.AddDate(MinParentAge, 0, 0)) {
		return ErrImplausibleAge
	}
	return ""
}

// grewUpAfterDeath: x reached the given age (0: was born) only after y had died (both years known; partial dates:
// for every possible day).
func grewUpAfterDeath(x, y *Person, age int) bool {
	b, d := x.BirthLo(), y.DeathHi()
	return b != nil && d != nil && b.AddDate(age, 0, 0).After(*d)
}

// isSibling: a and b are (half) siblings via shared stored parents or an explicit sibling edge.
func (g *Graph) isSibling(a, b uuid.UUID) bool {
	for _, s := range g.Siblings(a) {
		if s.ID == b {
			return true
		}
	}
	return false
}

// isPartner: a and b have a partner edge (any status).
func (g *Graph) isPartner(a, b uuid.UUID) bool {
	for _, p := range g.partners[a] {
		if p.Other == b {
			return true
		}
	}
	return false
}

// isDescendant: is x a descendant of anc (or anc itself)?
func (g *Graph) isDescendant(x, anc uuid.UUID) bool {
	seen := map[uuid.UUID]bool{}
	stack := []uuid.UUID{anc}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n == x {
			return true
		}
		if seen[n] {
			continue
		}
		seen[n] = true
		stack = append(stack, g.children[n]...)
	}
	return false
}

// ValidatePerson checks person fields; returns the list of invalid-field codes (empty = ok).
// MaxNicknameLen: maximum length (runes) of a person's nickname.
const MaxNicknameLen = 40

func ValidatePerson(p Person, today time.Time) []string {
	var errs []string
	if p.GivenName == "" {
		errs = append(errs, "missing_given_name")
	}
	if p.Kind != KindPerson && p.Kind != KindPet {
		errs = append(errs, "invalid_kind")
	}
	if p.Gender != GenderMale && p.Gender != GenderFemale && p.Gender != GenderNeutral {
		errs = append(errs, "invalid_gender")
	}
	end := time.Date(today.Year(), today.Month(), today.Day(), 23, 59, 59, 0, time.UTC)
	if b := p.BirthLo(); b != nil && b.After(end) {
		errs = append(errs, "birth_in_future")
	}
	if d := p.DeathLo(); d != nil && d.After(end) {
		errs = append(errs, "death_in_future")
	}
	if d, b := p.DeathHi(), p.BirthLo(); d != nil && b != nil && d.Before(*b) {
		errs = append(errs, "death_before_birth")
	}
	for _, s := range []string{p.GivenName, p.MiddleName, p.Surname, p.MaidenName, p.Profession, p.Residence, p.Species} {
		if len([]rune(s)) > 80 {
			errs = append(errs, "too_long")
			break
		}
	}
	if len([]rune(p.Nickname)) > MaxNicknameLen {
		errs = append(errs, "nickname_too_long")
	}
	for _, f := range p.PrivateFields {
		ok := false
		for _, n := range PrivateFieldNames {
			ok = ok || f == n
		}
		if !ok {
			errs = append(errs, "invalid_private_field")
			break
		}
	}
	return errs
}

// tooYoungToWed: the person was certainly younger than MinMarriageAge at the wedding (earliest date of the
// relation; without one: today) – by the earliest possible birth date (birth ranges, contradictory data never block).
func (g *Graph) tooYoungToWed(id uuid.UUID, r Relation) bool {
	b := g.BirthRangeOf(id)
	if b.Lo == nil || !b.feasible() {
		return false
	}
	at := time.Now()
	for _, d := range []*time.Time{r.CivilDate, r.ChurchDate} {
		if d != nil && d.Before(at) {
			at = *d
		}
	}
	return b.Lo.AddDate(MinMarriageAge, 0, 0).After(at)
}
