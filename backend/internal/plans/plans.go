// Package plans defines the tenant plans (free / basic / pro / unlimited) and enforces their limits.
// This is the single source of the plan numbers – the admin UI gets them via GET /api/admin/tenants ("plans").
//
// Limits only block new additions (new players, role assignments, new people records, AI requests);
// a downgrade never deletes or demotes anything – a tenant can be "over limit" afterwards.
package plans

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/store"
)

// plan IDs (tenants.plan)
const (
	Free      = "free"
	Basic     = "basic"
	Pro       = "pro"
	Unlimited = "unlimited"
)

// Default: plan of tenants created via the admin API without an explicit plan (the column default for
// existing/migrated tenants is Unlimited).
const Default = Free

// limit names (LimitError.Limit, API "limit" field)
const (
	LimitPlayers    = "players"
	LimitModerators = "moderators"
	LimitAdmins     = "admins"
	LimitObjects    = "objects"
	LimitAI         = "aiMonthly"
	LimitQuestions  = "questionsPerDay"
	LimitSSO        = "sso"
)

// Limits are the effective numbers of a plan; nil = unlimited. AIMonthly is always a number (tenant-wide AI
// requests per calendar month, overridable per tenant by super admins).
type Limits struct {
	Players    *int `json:"players"`
	Moderators *int `json:"moderators"`
	Admins     *int `json:"admins"`
	Objects    *int `json:"objects"` // people records (directory users + family persons without login)
	// FamilyObjects: object limit for family edition tenants (nil = same as Objects); Effective applies it
	FamilyObjects   *int `json:"familyObjects,omitempty"`
	AIMonthly       int  `json:"aiMonthly"`
	QuestionsPerDay *int `json:"questionsPerDay"` // cap of served questions per person and day
	SSO             bool `json:"sso"`             // Entra ID SSO + Graph sync allowed
}

// Plan is one plan definition.
type Plan struct {
	ID     string `json:"id"`
	Limits Limits `json:"limits"`
}

func n(v int) *int { return &v }

// All plans in ascending order.
var All = []Plan{
	{Free, Limits{Players: n(5), Moderators: n(0), Admins: n(1), Objects: n(50), FamilyObjects: n(100), AIMonthly: 50, QuestionsPerDay: n(50)}},
	{Basic, Limits{Players: n(50), Moderators: n(1), Admins: n(1), Objects: n(500), AIMonthly: 250, QuestionsPerDay: n(250)}},
	{Pro, Limits{Players: n(500), Moderators: n(10), Admins: n(3), Objects: n(5000), AIMonthly: 2000, SSO: true}},
	{Unlimited, Limits{AIMonthly: 10000, SSO: true}},
}

// Valid: known plan ID?
func Valid(id string) bool {
	for _, p := range All {
		if p.ID == id {
			return true
		}
	}
	return false
}

// Get returns the plan definition; unknown/empty IDs are treated as Unlimited (the column default).
func Get(id string) Plan {
	for _, p := range All {
		if p.ID == id {
			return p
		}
	}
	return All[len(All)-1]
}

// Effective returns the tenant's limits including the super admin's AI override and the edition
// (family tenants: FamilyObjects instead of Objects where defined).
func Effective(t store.Tenant) Limits {
	l := Get(t.Plan).Limits
	if t.IsFamily() && l.FamilyObjects != nil {
		l.Objects = l.FamilyObjects
	}
	if t.AIMonthlyOverride != nil && *t.AIMonthlyOverride >= 0 {
		l.AIMonthly = *t.AIMonthlyOverride
	}
	return l
}

// SSOAllowed: may the tenant use Entra ID SSO / Graph sync?
func SSOAllowed(t store.Tenant) bool { return Effective(t).SSO }

// LimitError: an action would exceed a plan limit → 403 {"error":"plan_limit","limit":…,"max":…}.
type LimitError struct {
	Limit string
	Max   int
}

func (e LimitError) Error() string { return fmt.Sprintf("plan_limit: %s (max %d)", e.Limit, e.Max) }

// ErrSSO: Entra ID SSO / Graph sync is not part of the tenant's plan.
var ErrSSO = LimitError{Limit: LimitSSO}

// seats: which limited seats a user record occupies. Guests and super admins never count; disabled
// accounts don't occupy role seats; opted-out people don't occupy a player seat.
type seats struct{ player, moderator, admin bool }

func seatsOf(u store.User) seats {
	if u.Guest || u.Role == store.RoleSuperAdmin || u.Role == "" || !u.AccountEnabled {
		return seats{}
	}
	return seats{
		player:    store.CanPlay(u.Role) && !u.UserOptOut && !u.AdminOptOut,
		moderator: u.Role == store.RoleModerator,
		admin:     u.Role == store.RoleTenantAdmin,
	}
}

// lock serializes the plan checks of a tenant until the end of the surrounding transaction, so two
// concurrent promotions can't both take the last seat.
func lock(ctx context.Context, q store.Q, tenantID uuid.UUID) error {
	_, err := q.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('plan:' || $1::text, 0))`, tenantID)
	return err
}

// CheckUserChange returns a LimitError if changing user `before` into `after` (role, opt-out, enabled)
// would take a seat beyond the plan's limit. Seats the user already occupies are never questioned
// (downgrades keep existing roles). Call it inside the transaction that applies the change.
func CheckUserChange(ctx context.Context, q store.Q, t store.Tenant, before, after store.User) error {
	lim := Effective(t)
	b, a := seatsOf(before), seatsOf(after)
	checks := []struct {
		name string
		max  *int
		add  bool
		used func(store.PlanUsage) int
	}{
		{LimitAdmins, lim.Admins, a.admin && !b.admin, func(u store.PlanUsage) int { return u.Admins }},
		{LimitModerators, lim.Moderators, a.moderator && !b.moderator, func(u store.PlanUsage) int { return u.Moderators }},
		{LimitPlayers, lim.Players, a.player && !b.player, func(u store.PlanUsage) int { return u.Players }},
	}
	needed := false
	for _, c := range checks {
		needed = needed || (c.add && c.max != nil)
	}
	if !needed {
		return nil // unlimited (or nothing added): no lock, no counting
	}
	if err := lock(ctx, q, t.ID); err != nil {
		return err
	}
	usage, err := store.CountPlanUsage(ctx, q, t.ID)
	if err != nil {
		return err
	}
	for _, c := range checks {
		if c.add && c.max != nil && c.used(usage) >= *c.max {
			return LimitError{Limit: c.name, Max: *c.max}
		}
	}
	return nil
}

// CheckRole: CheckUserChange for a role change of an existing user.
func CheckRole(ctx context.Context, q store.Q, t store.Tenant, u store.User, role string) error {
	after := u
	after.Role = role
	return CheckUserChange(ctx, q, t, u, after)
}

// CheckNewUser: may a new (enabled, non-guest) user record with this role be created? Checks the object
// limit and the role's seat. Super admins never count.
func CheckNewUser(ctx context.Context, q store.Q, t store.Tenant, role string) error {
	if role == store.RoleSuperAdmin {
		return nil
	}
	if err := CheckNewObject(ctx, q, t); err != nil {
		return err
	}
	return CheckUserChange(ctx, q, t, store.User{}, store.User{Role: role, AccountEnabled: true})
}

// CheckRestore: may a soft-deleted user record be restored? It counts again as a people record and – once
// enabled (enabled_before_delete) – takes its role seats, exactly like a new user. Super admins never count.
func CheckRestore(ctx context.Context, q store.Q, t store.Tenant, u store.User) error {
	if u.Guest || u.Role == store.RoleSuperAdmin {
		return nil
	}
	if err := CheckNewObject(ctx, q, t); err != nil {
		return err
	}
	after := u
	after.AccountEnabled = u.EnabledBeforeDelete == nil || *u.EnabledBeforeDelete
	return CheckUserChange(ctx, q, t, store.User{}, after)
}

// CheckNewObject returns a LimitError if the tenant can't get another people record.
func CheckNewObject(ctx context.Context, q store.Q, t store.Tenant) error {
	b, err := NewObjectBudget(ctx, q, t)
	if err != nil {
		return err
	}
	if !b.Take() {
		return LimitError{Limit: LimitObjects, Max: *Effective(t).Objects}
	}
	return nil
}

// PlayersFull: is the player limit reached (an employee can't be unlocked right now)?
func PlayersFull(ctx context.Context, q store.Q, t store.Tenant) (bool, error) {
	max := Effective(t).Players
	if max == nil {
		return false, nil
	}
	u, err := store.CountPlanUsage(ctx, q, t.ID)
	return err == nil && u.Players >= *max, err
}

// ObjectBudget hands out the remaining people records of a tenant for bulk imports (Graph sync, XLSX,
// demo data): existing records keep updating, only new ones need Take().
type ObjectBudget struct {
	unlimited bool
	left      int
	Skipped   int // new records refused because of the plan
}

// NewObjectBudget reads the remaining object capacity (locks the tenant's plan checks for the transaction).
func NewObjectBudget(ctx context.Context, q store.Q, t store.Tenant) (*ObjectBudget, error) {
	max := Effective(t).Objects
	if max == nil {
		return &ObjectBudget{unlimited: true}, nil
	}
	if err := lock(ctx, q, t.ID); err != nil {
		return nil, err
	}
	u, err := store.CountPlanUsage(ctx, q, t.ID)
	if err != nil {
		return nil, err
	}
	return &ObjectBudget{left: *max - u.Objects}, nil
}

// Take reserves one new record; false (and Skipped+1) when the plan is exhausted.
func (b *ObjectBudget) Take() bool {
	if b.unlimited {
		return true
	}
	if b.left <= 0 {
		b.Skipped++
		return false
	}
	b.left--
	return true
}

// Remaining: records still available (-1 = unlimited).
func (b *ObjectBudget) Remaining() int {
	if b.unlimited {
		return -1
	}
	return max(b.left, 0)
}
