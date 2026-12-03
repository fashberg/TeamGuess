package game

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/store"
)

// ReferralPoints go to whoever successfully invites a colleague (first login or unlock via the invitation link).
// While a team is getting started (at most ReferralBoostPlayers players incl. the new one) invitations count double.
const (
	ReferralPoints       = 500
	ReferralBoostPlayers = 10
)

// ReferralPointsFor: points for an invitation that brings the team to `players` players.
func ReferralPointsFor(players int) int {
	if players <= ReferralBoostPlayers {
		return 2 * ReferralPoints
	}
	return ReferralPoints
}

const codeAlphabet = "abcdefghjkmnpqrstuvwxyz23456789" // without ambiguous characters

func NewReferralCode() string { return randomCode(8) }

// NewTenantInviteCode: admin invite code of a tenant ("t" + 10 characters – never collides with personal codes).
func NewTenantInviteCode() string { return "t" + randomCode(10) }

func randomCode(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = codeAlphabet[int(b[i])%len(codeAlphabet)]
	}
	return string(b)
}

// LoginResult: result of OnLogin.
type LoginResult struct {
	Promoted bool // employee became a player
	Credited bool // invitation was credited to the inviting person
	TeamFull bool // would have been unlocked, but the plan's player limit is reached (stays employee)
}

// OnLogin marks the first login, unlocks employees for playing if applicable and credits
// the points to the inviting person.
//
// Unlock (employee → player): always in status "active", in status "invite" only with a valid
// invitation code – even if it's not the first login. A code is valid if it belongs to a person from
// the same tenant who may play themselves (player/admin, active, no opt-out).
// Points are granted once per invited person, if the invitation led to the first login or to the
// unlock. The tenant-wide admin invite code (tenant_invite_codes) unlocks like a valid personal code but
// never credits points (no inviter).
func (e *Engine) OnLogin(ctx context.Context, tenant store.Tenant, userID uuid.UUID, refCode string) LoginResult {
	var inviter uuid.UUID
	var res LoginResult
	points := ReferralPoints
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		first, err := store.MarkFirstLogin(ctx, tx, userID)
		if err != nil {
			return err
		}
		u, err := store.GetUser(ctx, tx, userID)
		if err != nil {
			return err
		}
		validInviter, tenantCode := false, false
		if store.IsTenantInviteCode(ctx, tx, refCode) { // RLS: only this tenant's code
			tenantCode = true
		} else if refCode != "" && tenant.PlayersInvite() { // closed beta: personal codes neither unlock nor earn points
			inviter, err = store.ReferrerByCode(ctx, tx, refCode) // RLS: only codes from this tenant
			if err == nil && inviter != userID {
				// deactivated, opted-out or not unlocked inviters don't count
				inv, err := store.GetUser(ctx, tx, inviter)
				validInviter = err == nil && inv.AccountEnabled && !inv.UserOptOut && !inv.AdminOptOut && store.CanPlay(inv.Role)
			}
		}
		if u.Role == store.RoleEmployee && (tenant.Status == store.TenantActive || (tenant.Open() && (validInviter || tenantCode))) {
			// plan: player limit reached → stays employee ("team is full" notice), nothing is credited
			var le plans.LimitError
			if err := plans.CheckRole(ctx, tx, tenant, u, store.RolePlayer); errors.As(err, &le) {
				res.TeamFull = true
				return nil
			} else if err != nil {
				return err
			}
			if res.Promoted, err = store.PromoteToPlayer(ctx, tx, userID); err != nil {
				return err
			}
		}
		if !validInviter || !(first || res.Promoted) {
			return nil
		}
		usage, err := store.CountPlanUsage(ctx, tx, tenant.ID)
		if err != nil {
			return err
		}
		points = ReferralPointsFor(usage.Players)
		if res.Credited, err = store.CreateReferral(ctx, tx, tenant.ID, inviter, userID, points); err != nil || !res.Credited {
			return err
		}
		st, err := store.GetStatsForUpdate(ctx, tx, inviter, tenant.ID)
		if err != nil {
			return err
		}
		st.Points += int64(points)
		if err := store.SaveStats(ctx, tx, st); err != nil {
			return err
		}
		return store.AddPoints(ctx, tx, tenant.ID, inviter, points, "referral")
	})
	if err != nil {
		slog.Warn("login hook", "err", err)
		return LoginResult{}
	}
	if res.Credited {
		e.Board.Add(ctx, tenant, inviter, points)
		e.Hub.ToUser(ctx, inviter, realtime.Event{Type: "referral", Data: map[string]any{"points": points, "userId": userID}})
		e.Hub.ToTenant(ctx, tenant.ID, realtime.Event{Type: "leaderboard", Data: map[string]any{"userId": inviter, "points": points}})
	}
	return res
}
