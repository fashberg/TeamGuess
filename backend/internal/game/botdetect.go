package game

import (
	"context"
	"log/slog"
	"math"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

// Bot detection (nightly job, jobs.KindBotDetect): evaluates each person's answered questions of the last
// 7 days. Anomalies go into player_flags (admin tab "Anomalies"); from two different
// open rules on, the person is hidden from the leaderboards. Never a ban, playing always remains possible.
const (
	BotWindow      = 7 * 24 * time.Hour // only this period is evaluated (answers are deleted after 30 days)
	BotMinAnswered = 50                 // fewer answered questions → no conclusion
	BotHideRules   = 2                  // this many different open rules → hidden from leaderboards
	// BotFlagRetention: resolved anomalies are deleted after this
	BotFlagRetention = 90 * 24 * time.Hour

	// too_fast_accurate: median answer time below 700 ms with more than 90 % correct
	botFastMedianMs = 700
	botFastAccuracy = 0.90
	// robotic_cadence: coefficient of variation of the gaps between questions < 0.15 (min. 50 gaps, pauses > 2 min don't count)
	botCadenceCV      = 0.15
	botCadenceMinGaps = 50
	botCadenceMaxGap  = 2 * time.Minute
	// no_render_ack: more than 50 % of answers without the client's display confirmation
	botAckMissingRate = 0.5
	// perfect_streak: at least 30 correct in a row at difficulty ≥ 3 with a mean answer time < 1.5 s
	botStreakLen        = 30
	botStreakDifficulty = 3
	botStreakMeanMs     = 1500
)

// Rules (player_flags.rule)
const (
	RuleTooFastAccurate = "too_fast_accurate"
	RuleRoboticCadence  = "robotic_cadence"
	RuleNoRenderAck     = "no_render_ack"
	RulePerfectStreak   = "perfect_streak"
)

// FlagHit: a triggered rule with metrics (player_flags.details).
type FlagHit struct {
	Rule    string
	Details map[string]any
}

// EvaluatePlayer checks a person's answered questions (sorted by time) against all rules.
func EvaluatePlayer(samples []store.AnswerSample) []FlagHit {
	n := len(samples)
	if n < BotMinAnswered {
		return nil
	}
	var hits []FlagHit
	correct, ackMissing := 0, 0
	elapsed := make([]int, n)
	for i, s := range samples {
		elapsed[i] = max(s.ElapsedMs, 0)
		if s.Correct {
			correct++
		}
		if s.AckMissing {
			ackMissing++
		}
	}
	accuracy := float64(correct) / float64(n)

	// a) too fast and too accurate
	med := median(elapsed)
	if med < botFastMedianMs && accuracy > botFastAccuracy {
		hits = append(hits, FlagHit{RuleTooFastAccurate, map[string]any{
			"answered": n, "medianMs": med, "accuracy": round2(accuracy)}})
	}

	// b) machine-like cadence: gaps between consecutive questions
	var gaps []float64
	for i := 1; i < n; i++ {
		d := samples[i].IssuedAt.Sub(samples[i-1].IssuedAt)
		if d > 0 && d <= botCadenceMaxGap {
			gaps = append(gaps, float64(d.Milliseconds()))
		}
	}
	if len(gaps) >= botCadenceMinGaps {
		mean, sd := meanStd(gaps)
		if mean > 0 && sd/mean < botCadenceCV {
			hits = append(hits, FlagHit{RuleRoboticCadence, map[string]any{
				"intervals": len(gaps), "meanMs": int(mean), "cv": round2(sd / mean)}})
		}
	}

	// c) questions answered without the client confirming display
	if rate := float64(ackMissing) / float64(n); rate > botAckMissingRate {
		hits = append(hits, FlagHit{RuleNoRenderAck, map[string]any{
			"answered": n, "ackMissing": ackMissing, "rate": round2(rate)}})
	}

	// d) long error-free streak of hard questions in a short time (sliding window over streaks of correct answers
	// at difficulty ≥ 3; easier questions are skipped over, a wrong hard answer ends the streak)
	run, longest, bestMean := []int{}, 0, math.MaxFloat64
	for _, s := range samples {
		if s.Difficulty < botStreakDifficulty {
			continue
		}
		if !s.Correct {
			run = run[:0]
			continue
		}
		run = append(run, max(s.ElapsedMs, 0))
		if len(run) >= botStreakLen {
			sum := 0
			for _, v := range run[len(run)-botStreakLen:] {
				sum += v
			}
			if m := float64(sum) / botStreakLen; m < bestMean {
				bestMean = m
			}
		}
		longest = max(longest, len(run))
	}
	if bestMean < botStreakMeanMs {
		hits = append(hits, FlagHit{RulePerfectStreak, map[string]any{
			"longestStreak": longest, "window": botStreakLen, "meanMs": int(bestMean), "minDifficulty": botStreakDifficulty}})
	}
	return hits
}

// BotReport: result of one run per tenant.
type BotReport struct {
	Players int // evaluated people (≥ BotMinAnswered answers)
	Flags   int // newly created anomalies
	Hidden  int // newly hidden people
}

// DetectBots evaluates a tenant's last 7 days, records anomalies and hides people with
// at least BotHideRules open rules from the leaderboards.
func (e *Engine) DetectBots(ctx context.Context, tenantID uuid.UUID, now time.Time) (BotReport, error) {
	var rep BotReport
	var hide []uuid.UUID
	err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		samples, err := store.RecentAnswerSamples(ctx, tx, now.Add(-BotWindow), BotMinAnswered)
		if err != nil {
			return err
		}
		if _, err := store.DeleteOldResolvedFlags(ctx, tx, now.Add(-BotFlagRetention)); err != nil {
			return err
		}
		rep.Players = len(samples)
		for userID, list := range samples {
			for _, h := range EvaluatePlayer(list) {
				created, err := store.UpsertOpenFlag(ctx, tx, tenantID, userID, h.Rule, h.Details, BotWindow)
				if err != nil {
					return err
				}
				if created {
					rep.Flags++
				}
			}
		}
		if hide, err = store.UsersToHide(ctx, tx, BotHideRules); err != nil {
			return err
		}
		for _, id := range hide {
			if err := store.SetLeaderboardHidden(ctx, tx, id, true); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return rep, err
	}
	rep.Hidden = len(hide)
	if len(hide) > 0 && e.Board != nil {
		e.Board.SetHidden(ctx, tenantID, true, hide...)
		slog.Info("bot detection: hidden from leaderboards", "tenant", tenantID, "users", len(hide))
	}
	return rep, nil
}

func median(v []int) int {
	s := slices.Clone(v)
	slices.Sort(s)
	if len(s)%2 == 1 {
		return s[len(s)/2]
	}
	return (s[len(s)/2-1] + s[len(s)/2]) / 2
}

func meanStd(v []float64) (mean, sd float64) {
	for _, x := range v {
		mean += x
	}
	mean /= float64(len(v))
	for _, x := range v {
		sd += (x - mean) * (x - mean)
	}
	return mean, math.Sqrt(sd / float64(len(v)))
}

func round2(f float64) float64 { return math.Round(f*100) / 100 }
