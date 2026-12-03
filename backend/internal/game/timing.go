package game

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

// Fair timing, image handles and abandoned questions (see also rules.go: ScoreElapsed, FairPointsDetail).

var ErrNotAnswered = errors.New("Frage ist noch nicht beantwortet")

// MediaGrace: how long after the answer a question's image handles stay valid (result view).
const MediaGrace = 10 * time.Minute

// abandonedWindow: abandoned questions are counted as a timeout only this far back; older ones
// (e.g. from before this rule) are only marked as expired by the lifecycle job.
const abandonedWindow = 24 * time.Hour

// ---- RTT estimate per person (Redis, minimum of the last measurements) ----

const (
	rttSamples = 5
	rttTTL     = 30 * time.Minute
)

func rttKey(userID uuid.UUID) string { return "rtt:" + userID.String() }

// rttEstimate: smallest of the last measurements (nil = no measurement or no Redis).
func (e *Engine) rttEstimate(ctx context.Context, userID uuid.UUID) *time.Duration {
	if e.RDB == nil {
		return nil
	}
	vals, err := e.RDB.LRange(ctx, rttKey(userID), 0, rttSamples-1).Result()
	if err != nil || len(vals) == 0 {
		return nil
	}
	var best *time.Duration
	for _, v := range vals {
		ms, err := strconv.Atoi(v)
		if err != nil {
			continue
		}
		d := ClampRTT(ms)
		if best == nil || d < *best {
			best = &d
		}
	}
	return best
}

func (e *Engine) recordRTT(ctx context.Context, userID uuid.UUID, d time.Duration) {
	if e.RDB == nil {
		return
	}
	k := rttKey(userID)
	p := e.RDB.TxPipeline()
	p.LPush(ctx, k, int(d/time.Millisecond))
	p.LTrim(ctx, k, 0, rttSamples-1)
	p.Expire(ctx, k, rttTTL)
	if _, err := p.Exec(ctx); err != nil {
		slog.Warn("rtt record", "err", err)
	}
}

// ---- Display confirmation ----

// Shown: the client displayed question and images → shown_at = min(now, issued_at + 5 s), once and only
// for the person's open questions (idempotent). Returns true if shown_at was set now.
func (e *Engine) Shown(ctx context.Context, tenant store.Tenant, userID, instanceID uuid.UUID) (bool, error) {
	var set bool
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		var err error
		set, err = store.MarkShown(ctx, tx, instanceID, userID, ShownMaxDelay)
		return err
	})
	return set, err
}

// ---- Image handles ----

// MediaHandle: opaque image reference of a served question (n = 0 question image, 1..4 answers),
// served at /api/media/q/<instance>/<n>. The real keys (with person ID) stay server-side.
func MediaHandle(instanceID uuid.UUID, n int) string { return fmt.Sprintf("q/%s/%d", instanceID, n) }

// clientPayload replaces all image keys with handles of the instance.
func clientPayload(id uuid.UUID, p store.InstancePayload) store.InstancePayload {
	if p.Image != "" {
		p.Image = MediaHandle(id, 0)
	}
	opts := make([]store.PayloadOption, len(p.Options))
	for i, o := range p.Options {
		if o.Image != "" {
			o.Image = MediaHandle(id, i+1)
		}
		opts[i] = o
	}
	p.Options = opts
	return p
}

// InstanceMedia resolves an image handle: only for the own question, while it is open (answer deadline) or
// until MediaGrace after the answer.
func (e *Engine) InstanceMedia(ctx context.Context, tenant store.Tenant, userID, instanceID uuid.UUID, n int) (string, error) {
	var key string
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		inst, err := store.GetInstance(ctx, tx, instanceID, userID)
		if err != nil {
			return err
		}
		now := time.Now()
		switch {
		case inst.Result == nil && now.Sub(inst.IssuedAt) <= instanceTTL(inst)+answerGrace:
		case inst.Result != nil && inst.AnsweredAt != nil && now.Sub(*inst.AnsweredAt) <= MediaGrace:
		default:
			return store.ErrNotFound
		}
		var p store.StoredPayload
		if err := json.Unmarshal(inst.Payload, &p); err != nil {
			return err
		}
		switch {
		case n == 0:
			key = p.Image
		case n >= 1 && n <= len(p.Options):
			key = p.Options[n-1].Image
		}
		if key == "" {
			return store.ErrNotFound
		}
		return nil
	})
	return key, err
}

// ---- Result of an answered question (retry after network error) ----

// InstanceResult returns the result of an already answered question of the person for the result view.
// The points breakdown (speed bonus, penalty, daily bonus) is not stored – only the total.
func (e *Engine) InstanceResult(ctx context.Context, tenant store.Tenant, userID, instanceID uuid.UUID) (*AnswerResult, error) {
	var res AnswerResult
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		inst, err := store.GetInstance(ctx, tx, instanceID, userID)
		if err != nil {
			return err
		}
		if inst.Result == nil {
			return ErrNotAnswered
		}
		var p store.StoredPayload
		_ = json.Unmarshal(inst.Payload, &p)
		// family visibility filter: persons that are invisible to the player by now are not shown again
		if tenant.FamilyVisibilityOn() {
			dir, _, err := e.ViewerDirectory(ctx, tx, tenant, userID)
			if err != nil {
				return err
			}
			if ok, err := instanceVisible(ctx, tx, dir, inst, p); err != nil {
				return err
			} else if !ok {
				return store.ErrNotFound
			}
		}
		r := *inst.Result
		res.Correct = r == "correct"
		res.Skipped = r == "skipped"
		res.TimedOut = r == "expired" || (r == "wrong" && inst.ChosenIndex != nil && *inst.ChosenIndex < 0)
		res.CorrectIndex, res.ChosenIndex, res.Points = inst.CorrectIndex, inst.ChosenIndex, inst.Points
		if res.Correct && inst.IsQotd {
			res.QotDBonus = QotDBonus
		}
		res.Reveal = e.revealCode(ctx, tx, tenant, p.Reveal)
		stats, err := store.GetStats(ctx, tx, userID)
		if err != nil {
			return err
		}
		res.Combo, res.StreakDays, res.Credits, res.CreditProgress = stats.Combo, stats.StreakDays, stats.Credits, stats.CreditProgress
		res.CreditNeeded = store.CreditsNeeded(stats.CreditsEarned)
		res.TotalPoints, res.CorrectTotal = stats.Points, stats.Correct
		res.Level = LevelFromXP(stats.XP)
		res.Recovered = true
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// ---- Abandoned questions ----

// abandonedError: Next found never-answered, expired questions → count them as a timeout first.
type abandonedError struct{ list []store.Abandoned }

func (abandonedError) Error() string { return "abgelaufene offene Fragen" }

// closeAbandoned counts never-answered, expired questions exactly like a timeout in the client (choice −1):
// wrong, combo lost, counts as answered, penalty from level 3. Time = end of the deadline (issued_at + answer time),
// so that streak/daily count are attributed to the question's day.
func (e *Engine) closeAbandoned(ctx context.Context, tenant store.Tenant, list []store.Abandoned) (int, error) {
	n := 0
	for _, a := range list {
		var post *answerPost
		err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
			inst, err := store.GetInstanceForUpdate(ctx, tx, a.ID, a.UserID)
			if err != nil {
				return err
			}
			if inst.Result != nil {
				return ErrAlreadyAnswered
			}
			timeout := -1
			post, err = e.answerIn(ctx, tx, tenant, a.UserID, inst, &timeout, AnswerOpts{}, nil, inst.IssuedAt.Add(instanceTTL(inst)))
			return err
		})
		if errors.Is(err, ErrAlreadyAnswered) || errors.Is(err, store.ErrNotFound) {
			continue // answered or deleted in the meantime
		}
		if err != nil {
			return n, err
		}
		e.afterAnswer(ctx, tenant, a.UserID, post)
		n++
	}
	return n, nil
}

// ---- Question of the day: order per person ----

// shuffleOptions shuffles the answers of a (frozen) question for a person; returns the new index
// of the correct answer. The frozen content stays unchanged.
func shuffleOptions(p store.StoredPayload, correct int) (store.StoredPayload, int) {
	n := len(p.Options)
	if correct < 0 || correct >= n {
		return p, correct
	}
	perm := rand.Perm(n)
	opts := make([]store.PayloadOption, n)
	newCorrect := correct
	for newIdx, oldIdx := range perm {
		opts[newIdx] = p.Options[oldIdx]
		if oldIdx == correct {
			newCorrect = newIdx
		}
	}
	p.Options = opts
	return p, newCorrect
}
