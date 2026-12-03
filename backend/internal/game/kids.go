package game

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/store"
)

// ---- Kids mode (family edition) ----
//
// A player under KidsMaxAge (by the birth date of the linked family person) may switch on kids mode
// (user_settings.kids_mode). Effective flag = family tenant && switch on && under 14 – computed on read, so it ends
// by itself on the 14th birthday (no job). Partial birth dates: year only → the latest possible day (31 Dec), so the
// child stays eligible as long as possible; day/month only or no date / no linked person → not eligible.
//
// Effects: normal game – one answer clock of KidsAnswerTTL per question (fixed on the instance at issue time), the
// time factor never drops below ×1 (the fast bonus stays), no wrong-answer penalty. 1:1 duel with at least one kid –
// shared clock KidsDuelQuestionTime; the kid scores with factor ≥ ×1, the adult on the normal curve stretched to the
// longer clock. Others see a teddy next to the kid's name (`kids: true` in player lists).

const (
	KidsMaxAge           = 14
	KidsHideAge          = 15 // older than this: kids mode isn't shown in the profile any more
	KidsAnswerTTL        = 2 * time.Minute
	KidsDuelQuestionTime = 60 * time.Second
	kidsCacheTTL         = 30 * time.Second
)

// KidsEligible: the person born on birth is younger than KidsMaxAge on today's calendar day (year-only dates count
// from 31 December; without a year → false).
func KidsEligible(birth *family.PDate, today time.Time) bool {
	if birth == nil {
		return false
	}
	hi, ok := birth.Hi()
	if !ok {
		return false
	}
	y, m, d := today.Date()
	day := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	return day.Before(hi.AddDate(KidsMaxAge, 0, 0))
}

// KidsState: the kids mode of a player – the switch, whether it may be switched on, the effective flag, and whether
// the 14 rule ended it (one-time hint in the UI).
type KidsState struct {
	Enabled   bool `json:"enabled"`
	Eligible  bool `json:"eligible"`
	Active    bool `json:"active"`
	EndedAt14 bool `json:"endedAt14,omitempty"`
	// Hidden: older than KidsHideAge by the birth date – the profile doesn't offer kids mode at all (14/15-year-olds
	// still see it, switched off)
	Hidden    bool `json:"hidden,omitempty"`
	reached14 bool // the birth date says 14 or older (merge rule)
}

// kidsOlderThan: the person born on birth is older than age years today, i.e. at least age+1 (latest possible day
// for partial dates, so in doubt younger; false without a year).
func kidsOlderThan(birth *family.PDate, today time.Time, age int) bool {
	if birth == nil {
		return false
	}
	hi, ok := birth.Hi()
	if !ok {
		return false
	}
	y, m, d := today.Date()
	return !time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Before(hi.AddDate(age+1, 0, 0))
}

// KidsReached14: the person born on birth is 14 or older today (latest possible day for year-only dates; false
// without a year).
func KidsReached14(birth *family.PDate, today time.Time) bool {
	if birth == nil || !birth.HasYear() {
		return false
	}
	return !KidsEligible(birth, today)
}

// KidsStateOf: the player's kids mode (zero value in company tenants).
func KidsStateOf(ctx context.Context, tx pgx.Tx, tenant store.Tenant, userID uuid.UUID) (KidsState, error) {
	if !tenant.IsFamily() {
		return KidsState{}, nil
	}
	on, err := store.KidsModeSetting(ctx, tx, userID)
	if err != nil {
		return KidsState{}, err
	}
	birth, err := store.LinkedBirth(ctx, tx, userID)
	if err != nil {
		return KidsState{}, err
	}
	ended, err := store.KidsModeEndedAt(ctx, tx, userID)
	if err != nil {
		return KidsState{}, err
	}
	today := time.Now().In(tenant.Location())
	el := KidsEligible(birth, today)
	return KidsState{Enabled: on, Eligible: el, Active: on && el, EndedAt14: ended != nil && !on,
		Hidden: kidsOlderThan(birth, today, KidsHideAge), reached14: KidsReached14(birth, today)}, nil
}

// IsKid: the player's effective kids flag (uncached – used where a decision is fixed: question issue, duel creation).
func IsKid(ctx context.Context, tx pgx.Tx, tenant store.Tenant, userID uuid.UUID) (bool, error) {
	st, err := KidsStateOf(ctx, tx, tenant, userID)
	return st.Active, err
}

// KidsChange: what SyncKids changed (publish with AfterKidsChange after the commit).
type KidsChange struct {
	ModeChanged bool   // the score that counts switched (normal ↔ kids) → rebuild the leaderboard entries
	Merged      *int64 // 14th birthday: kids points merged into the normal score
}

func (c KidsChange) Any() bool { return c.ModeChanged || c.Merged != nil }

// Or combines two changes.
func (c KidsChange) Or(o KidsChange) KidsChange {
	if o.Merged != nil {
		c.Merged = o.Merged
	}
	c.ModeChanged = c.ModeChanged || o.ModeChanged
	return c
}

// SyncKids aligns the player's score mode with the effective kids flag and applies the 14 rule: once the birth date
// says 14, the kids score is merged into the normal score and the switch goes off (store.MergeKidsPoints;
// idempotent). force: also merge without visible kids state (daily job: stray kids ledger rows). Company tenants:
// no-op. Returns the (new) state.
func SyncKids(ctx context.Context, tx pgx.Tx, tenant store.Tenant, userID uuid.UUID, force bool) (KidsState, KidsChange, error) {
	var ch KidsChange
	if !tenant.IsFamily() {
		return KidsState{}, ch, nil
	}
	st, err := KidsStateOf(ctx, tx, tenant, userID)
	if err != nil {
		return st, ch, err
	}
	sc, err := store.GetKidsScores(ctx, tx, userID)
	if err != nil {
		return st, ch, err
	}
	if st.reached14 && (force || st.Enabled || sc.KidsMode || sc.Kids != 0) {
		merged, changed, err := store.MergeKidsPoints(ctx, tx, userID)
		if err != nil || !changed {
			return st, ch, err
		}
		ch.Merged, ch.ModeChanged = &merged, true
		st, err = KidsStateOf(ctx, tx, tenant, userID)
		return st, ch, err
	}
	if sc.KidsMode != st.Active {
		if ch.ModeChanged, err = store.SetScoreMode(ctx, tx, tenant.ID, userID, st.Active); err != nil {
			return st, ch, err
		}
	}
	return st, ch, nil
}

// KidsSkin is the skin new kids-mode players start with (web/src/theme.ts, backend/internal/api/skins.go).
const KidsSkin = "rocket"

// kidsSkinAllowed: no explicit allowed-skins list (= all public skins) or the list contains the kids skin.
func kidsSkinAllowed(ts store.TenantSettings) bool {
	return len(ts.AllowedSkins) == 0 || slices.Contains(ts.AllowedSkins, KidsSkin)
}

// KidsOnJoin: a player under 14 who links their family person (claim "Are you …?" or creating the own person) starts
// in kids mode automatically – unless they used kids mode before. Call inside the linking transaction, then
// AfterKidsChange after the commit. Returns the change (zero when nothing happened).
func KidsOnJoin(ctx context.Context, tx pgx.Tx, tenant store.Tenant, userID uuid.UUID) (KidsChange, error) {
	if !tenant.IsFamily() {
		return KidsChange{}, nil
	}
	st, err := KidsStateOf(ctx, tx, tenant, userID)
	if err != nil || !st.Eligible || st.Enabled {
		return KidsChange{}, err
	}
	on, err := store.EnableKidsModeOnJoin(ctx, tx, tenant.ID, userID)
	if err != nil || !on {
		return KidsChange{}, err
	}
	// new kids-mode players get the kids skin – unless they picked a skin themselves or the tenant's allowed-skins
	// list excludes it (an admin restriction wins: a disallowed choice would be ignored anyway, and storing it would
	// surprise everyone once the admin allows the skin again)
	if kidsSkinAllowed(tenant.Settings) {
		if _, err := store.SetSkinIfUnset(ctx, tx, tenant.ID, userID, KidsSkin); err != nil {
			return KidsChange{}, err
		}
	}
	_, ch, err := SyncKids(ctx, tx, tenant, userID, false)
	ch.ModeChanged = true // teddy cache etc. even without a stats row yet
	return ch, err
}

// AfterKidsChange: after the commit of a SyncKids change – rebuild the player's leaderboard entries for the score
// that counts now, refresh hint, kids cache, audit line for a merge.
func (e *Engine) AfterKidsChange(ctx context.Context, tenant store.Tenant, userID uuid.UUID, ch KidsChange) {
	if !ch.Any() {
		return
	}
	e.InvalidateKids(tenant.ID)
	if e.Board != nil {
		e.Board.RebuildUser(ctx, tenant, userID)
	}
	if e.Hub != nil {
		e.Hub.ToTenant(ctx, tenant.ID, realtime.Event{Type: "leaderboard", Data: map[string]any{"userId": userID}})
	}
	if ch.Merged != nil {
		slog.InfoContext(ctx, "audit: kids mode ended at 14, kids points merged", "tenant", tenant.ID.String(),
			"user", userID.String(), "points", *ch.Merged)
	}
}

// SyncKidsUser is SyncKids in its own transaction plus AfterKidsChange.
func (e *Engine) SyncKidsUser(ctx context.Context, tenant store.Tenant, userID uuid.UUID, force bool) (KidsState, error) {
	var st KidsState
	var ch KidsChange
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		var err error
		st, ch, err = SyncKids(ctx, tx, tenant, userID, force)
		return err
	})
	if err == nil {
		e.AfterKidsChange(ctx, tenant, userID, ch)
	}
	return st, err
}

// RunKidsSync: daily job per family tenant – applies the 14 rule (merge) and aligns stale score modes for every
// player with kids state. Returns how many players changed.
func (e *Engine) RunKidsSync(ctx context.Context, tenant store.Tenant) (int, error) {
	if !tenant.IsFamily() {
		return 0, nil
	}
	var ids []uuid.UUID
	if err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		var err error
		ids, err = store.KidsSyncCandidates(ctx, tx)
		return err
	}); err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		var ch KidsChange
		if err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
			var err error
			_, ch, err = SyncKids(ctx, tx, tenant, id, true)
			return err
		}); err != nil {
			return n, err
		}
		if ch.Any() {
			e.AfterKidsChange(ctx, tenant, id, ch)
			n++
		}
	}
	return n, nil
}

// kidsCache: per tenant the set of players with the effective kids flag (for player lists; short TTL).
type kidsCache struct {
	mu   sync.Mutex
	sets map[uuid.UUID]kidsEntry
}

type kidsEntry struct {
	set    map[uuid.UUID]bool
	loaded time.Time
}

// KidsSet: the players of the tenant whose kids mode is effective (nil for company tenants). Cached briefly per
// instance; InvalidateKids after a settings change on this instance.
func (e *Engine) KidsSet(ctx context.Context, tx pgx.Tx, tenant store.Tenant) (map[uuid.UUID]bool, error) {
	if !tenant.IsFamily() {
		return nil, nil
	}
	e.kids.mu.Lock()
	c, ok := e.kids.sets[tenant.ID]
	e.kids.mu.Unlock()
	if ok && time.Since(c.loaded) < kidsCacheTTL {
		return c.set, nil
	}
	births, err := store.KidsModeBirths(ctx, tx)
	if err != nil {
		return nil, err
	}
	today := time.Now().In(tenant.Location())
	set := map[uuid.UUID]bool{}
	for id, b := range births {
		if KidsEligible(b, today) {
			set[id] = true
		}
	}
	e.kids.mu.Lock()
	if e.kids.sets == nil {
		e.kids.sets = map[uuid.UUID]kidsEntry{}
	}
	e.kids.sets[tenant.ID] = kidsEntry{set: set, loaded: time.Now()}
	e.kids.mu.Unlock()
	return set, nil
}

// KidsSetOf is KidsSet in its own tenant transaction (handlers without one).
func (e *Engine) KidsSetOf(ctx context.Context, tenant store.Tenant) (map[uuid.UUID]bool, error) {
	if !tenant.IsFamily() {
		return nil, nil
	}
	var set map[uuid.UUID]bool
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		var err error
		set, err = e.KidsSet(ctx, tx, tenant)
		return err
	})
	return set, err
}

// InvalidateKids drops the cached kids set of a tenant (kids mode switched, birth date changed).
func (e *Engine) InvalidateKids(tenantID uuid.UUID) {
	e.kids.mu.Lock()
	delete(e.kids.sets, tenantID)
	e.kids.mu.Unlock()
}

// ---- Answer clock per instance ----

// instanceTTL: the answer time of a served question (fixed at issue; nil = the normal answerTTL).
func instanceTTL(inst store.Instance) time.Duration {
	if inst.AnswerTTLMs != nil && *inst.AnswerTTLMs > 0 {
		return time.Duration(*inst.AnswerTTLMs) * time.Millisecond
	}
	return answerTTL
}

// instanceKids: the question was served in kids mode (longer clock).
func instanceKids(inst store.Instance) bool { return instanceTTL(inst) > answerTTL }

// kidsTTLMs: answer_ttl_ms of a new instance (nil = normal).
func kidsTTLMs(kid bool) *int {
	if !kid {
		return nil
	}
	ms := int(KidsAnswerTTL / time.Millisecond)
	return &ms
}
