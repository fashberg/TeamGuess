package game

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

// ---- Rewards for justified question reports ----
//
// When staff decide that a report was justified (confirm, or dismiss with justified = true because a bug has been
// fixed), every open report on the question that is resolved by this decision is rewarded once: the reporter gets
// back the points the answer cost them (ReportLostPoints) plus ReportFinderFee. Points are credited like the other
// bonuses (referral, accepted suggestion): player_stats.points + points_ledger, not XP (a refund must not level
// anybody up). Reporters who can't play any more (disabled, deleted, opted out, no playing role) get nothing; their
// report is resolved anyway.

const (
	ReportFinderFee = 250

	// points_ledger reasons
	ReasonReportRefund = "report_refund"
	ReasonReportFinder = "report_finder"
)

// MissedPoints: what a correct answer would have earned at the moment of a wrong one – base + speed component for
// the combo before the reset, × family points factor, + question of the day bonus (no daily bonus).
func MissedPoints(difficulty, combo int, score, server time.Duration, factor float64, qotd bool) int {
	return MissedPointsFor(difficulty, combo, score, server, factor, qotd, false)
}

// MissedPointsFor is MissedPoints with the kids flag (kids mode: no time penalty).
func MissedPointsFor(difficulty, combo int, score, server time.Duration, factor float64, qotd, kids bool) int {
	base, speed := FairPointsDetailFor(difficulty, combo, score, server, kids)
	n := scaled(base, factor) + scaled(speed, factor)
	if qotd {
		n += QotDBonus
	}
	return n
}

// ReportLostPoints: the points a reported answer cost the reporter, and whether the value is an estimate.
//   - lost_points of the report (recorded when it was created) wins;
//   - otherwise (report from before this was recorded) the served instance, if it still exists: recorded
//     missed_points + penalty, or – for answers from before they were recorded – an estimate for a wrong pick: base
//     points of its difficulty with combo 0 and no speed component, × points factor, + question of the day bonus
//     (the penalty is unknown → 0);
//   - no instance any more → 0.
//
// Correct, skipped and expired answers cost nothing; a timeout only its penalty.
func ReportLostPoints(l store.ReportLoss) (points int, estimated bool) {
	if l.LostPoints != nil {
		return max(*l.LostPoints, 0), false
	}
	if l.InstResult == nil { // instance gone: unknown
		return 0, true
	}
	if *l.InstResult != "wrong" {
		return 0, false
	}
	missed, penalty := deref0(l.InstMissed), deref0(l.InstPenalty)
	if missed > 0 || penalty > 0 {
		return missed + penalty, false
	}
	if l.InstChosen == nil || *l.InstChosen < 0 { // timeout
		return 0, true
	}
	var p store.StoredPayload
	_ = json.Unmarshal(l.InstPayload, &p)
	base, _ := PointsDetail(deref0(l.InstDiff), 0, speedWindow) // speedWindow: time factor 1 → no speed component
	return scaled(base, p.PointsFactor) + qotdBonusIf(l.InstQotd), true
}

// scaled applies the family points factor like answerIn (0 or 1 = no factor).
func scaled(n int, factor float64) int {
	if factor > 0 && factor != 1 {
		return int(math.Round(float64(n) * factor))
	}
	return n
}

func qotdBonusIf(b *bool) int {
	if b != nil && *b {
		return QotDBonus
	}
	return 0
}

func deref0(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// answerLoss: lost points of an own instance (recorded into a new report).
func answerLoss(inst store.Instance) int {
	n, _ := ReportLostPoints(store.ReportLoss{InstResult: inst.Result, InstChosen: inst.ChosenIndex,
		InstDiff: &inst.Difficulty, InstQotd: &inst.IsQotd, InstMissed: &inst.MissedPoints, InstPenalty: &inst.Penalty,
		InstPayload: inst.Payload})
	return n
}

// ReportReward: points credited to one reporter.
type ReportReward struct {
	ReportID uuid.UUID
	UserID   uuid.UUID
	Refund   int // lost points given back
	Finder   int // finder's fee
	Unread   int // reporter's report threads with unread staff messages afterwards (realtime badge)
}

func (r ReportReward) Total() int { return r.Refund + r.Finder }

// RewardMessage: the system line in the reporter's report conversation (lang de | en).
func RewardMessage(lang string, refund, finder int) string {
	if lang == "en" {
		if refund > 0 {
			return fmt.Sprintf("TeamGuess credited you %d points: %d lost points back + %d finder's fee. Thanks for reporting!",
				refund+finder, refund, finder)
		}
		return fmt.Sprintf("TeamGuess credited you a %d-point finder's fee. Thanks for reporting!", finder)
	}
	if refund > 0 {
		return fmt.Sprintf("TeamGuess hat dir %d Punkte gutgeschrieben: %d verlorene Punkte zurück + %d Finderlohn. Danke fürs Melden!",
			refund+finder, refund, finder)
	}
	return fmt.Sprintf("TeamGuess hat dir %d Punkte Finderlohn gutgeschrieben. Danke fürs Melden!", finder)
}

// rewardReporters credits every open, not yet rewarded report of the question (in the resolving transaction, under
// the report key lock; MarkReportRewarded guards against double credits).
func rewardReporters(ctx context.Context, tx pgx.Tx, tenant store.Tenant, key string) ([]ReportReward, error) {
	cands, err := store.OpenReportsForReward(ctx, tx, key)
	if err != nil {
		return nil, err
	}
	var out []ReportReward
	for _, c := range cands {
		u, err := store.GetUser(ctx, tx, c.ReporterID)
		if err != nil {
			return nil, err
		}
		if !u.AccountEnabled || u.DeletedAt != nil || u.UserOptOut || u.AdminOptOut || u.Guest || !store.CanPlay(u.Role) {
			continue // can't (or doesn't want to) play: no credit, the report is resolved anyway
		}
		refund, _ := ReportLostPoints(c.ReportLoss)
		rw := ReportReward{ReportID: c.ID, UserID: c.ReporterID, Refund: refund, Finder: ReportFinderFee}
		ok, err := store.MarkReportRewarded(ctx, tx, c.ID, rw.Total(), rw.Refund)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		st, err := store.GetStatsForUpdate(ctx, tx, c.ReporterID, tenant.ID)
		if err != nil {
			return nil, err
		}
		st.Points += int64(rw.Total()) // points only, not XP (like referral / suggestion bonuses)
		if err := store.SaveStats(ctx, tx, st); err != nil {
			return nil, err
		}
		if err := store.AddPoints(ctx, tx, tenant.ID, c.ReporterID, rw.Refund, ReasonReportRefund); err != nil {
			return nil, err
		}
		if err := store.AddPoints(ctx, tx, tenant.ID, c.ReporterID, rw.Finder, ReasonReportFinder); err != nil {
			return nil, err
		}
		lang := "de" // the reporter's language; "auto" → the tenant's question language if it has only one
		if set, err := store.GetSettings(ctx, tx, c.ReporterID, tenant.ID); err == nil && (set.Locale == "de" || set.Locale == "en") {
			lang = set.Locale
		} else if l := tenant.Settings.QuestionLang(); l != "" {
			lang = l
		}
		if _, err := store.InsertReportMessage(ctx, tx, tenant.ID, c.ID, uuid.Nil, store.ReportMsgStaff,
			RewardMessage(lang, rw.Refund, rw.Finder), store.ReportMsgReward); err != nil {
			return nil, err
		}
		if rw.Unread, err = store.CountPlayerUnreadThreads(ctx, tx, c.ReporterID); err != nil {
			return nil, err
		}
		out = append(out, rw)
	}
	return out, nil
}
