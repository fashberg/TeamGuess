package game

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

// ---- Chat rules that depend on the game (api/chat.go) ----
//
// Players under 14 (family tenants: birth date or kids mode, see IsUnder14) can't use the chat – except right after
// a 1:1 duel: a conversation with a minor member opens only while its pair finished a duel together within
// ChatMinorWindow.

// ChatMinorWindow: how long after a finished duel a pair with a minor may chat.
const ChatMinorWindow = 30 * time.Minute

// Under14Set: the logins of the tenant under 14 by their linked person's birth date (nil for company tenants).
// Matches IsUnder14 (kids mode can only be on under 14).
func Under14Set(ctx context.Context, tx pgx.Tx, tenant store.Tenant) (map[uuid.UUID]bool, error) {
	if !tenant.IsFamily() {
		return nil, nil
	}
	births, err := store.LoginBirths(ctx, tx)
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
	return set, nil
}

// AnyUnder14: one of the users is under 14 (always false in company tenants).
func AnyUnder14(ctx context.Context, tx pgx.Tx, tenant store.Tenant, users ...uuid.UUID) (bool, error) {
	for _, u := range users {
		if minor, err := IsUnder14(ctx, tx, tenant, u); err != nil || minor {
			return minor, err
		}
	}
	return false, nil
}

// ChatWindowOpen: a and b finished a duel together within ChatMinorWindow before now.
func ChatWindowOpen(ctx context.Context, tx pgx.Tx, a, b uuid.UUID, now time.Time) (bool, error) {
	at, err := store.LastDuelBetween(ctx, tx, a, b)
	if err != nil || at == nil {
		return false, err
	}
	return now.Sub(*at) <= ChatMinorWindow, nil
}

// duelChatAllowed: may the players of the finished duel d chat now? Adults always; with a minor only within
// ChatMinorWindow after the duel.
// minor reports whether a player under 14 takes part (then the chat lives only in the duel result screen).
func duelChatAllowed(ctx context.Context, tx pgx.Tx, tenant store.Tenant, d store.Duel, now time.Time) (allowed, minor bool, err error) {
	if d.Status != store.DuelFinished {
		return false, false, nil
	}
	if minor, err = AnyUnder14(ctx, tx, tenant, d.PlayerA, d.PlayerB); err != nil || !minor {
		return !minor, minor, err
	}
	return d.FinishedAt != nil && now.Sub(*d.FinishedAt) <= ChatMinorWindow, true, nil
}
