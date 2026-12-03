package game

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

// ---- Mature questions (family edition) ----
//
// The family AI moderation (ai.ModerateAndTranslate with Family) flags questions whose text or answers should only be
// shown from age 14 (questions.mature; staff can change the flag). Explicit but harmless content is allowed in family
// tenants – it is approved and flagged instead of rejected. Mature questions are never served to a player under 14:
// normal game (personalized picks), question of the day (replacement question), duels (no mature question if either
// player is under 14). The lobby screen (public kiosk) never shows them.
//
// "Under 14" = the linked family person is younger than 14 by the birth date (partial dates like kids mode: year
// only → the latest possible day) OR the player's effective kids mode is on. Unknown age (no linked person, no birth
// year) counts as 14+ – adults often have no birth date.

// MatureMinAge: mature questions are shown from this age on.
const MatureMinAge = KidsMaxAge

// IsUnder14 reports whether mature questions must be hidden from the player (always false in company tenants).
func IsUnder14(ctx context.Context, tx pgx.Tx, tenant store.Tenant, userID uuid.UUID) (bool, error) {
	if !tenant.IsFamily() || userID == uuid.Nil {
		return false, nil
	}
	st, err := KidsStateOf(ctx, tx, tenant, userID)
	if err != nil {
		return false, err
	}
	return st.Eligible || st.Active, nil
}

// questionMature: the current 14+ flag of a stored question (nil id or missing question → false).
func questionMature(ctx context.Context, tx pgx.Tx, id *uuid.UUID) (bool, error) {
	if id == nil {
		return false, nil
	}
	var m bool
	err := tx.QueryRow(ctx, `SELECT mature FROM questions WHERE id=$1`, *id).Scan(&m)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return m, err
}
