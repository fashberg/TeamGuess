package game

import (
	"context"
	"encoding/json"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/store"
)

type AnswerResult struct {
	Correct        bool          `json:"correct"`
	Skipped        bool          `json:"skipped"`
	CorrectIndex   int           `json:"correctIndex"`
	ChosenIndex    *int          `json:"chosenIndex"`
	Points         int           `json:"points"`
	BasePoints     int           `json:"basePoints"`
	PointsFactor   float64       `json:"pointsFactor,omitempty"` // family: multiplier for the persons in play (base + speed)
	SpeedBonus     int           `json:"speedBonus"`             // Time component: + speed bonus (first 10 s), − time penalty (slow)
	TimedOut       bool          `json:"timedOut"`               // Time expired → counted as wrong
	Penalty        int           `json:"penalty"`                // Penalty for a wrong answer (from level 3: 3 % of the score, at most FastPoints)
	FirstPenalty   bool          `json:"firstPenalty"`           // very first penalty → show hint
	Gate           *GateState    `json:"gate,omitempty"`         // new level requires own questions
	DailyBonus     int           `json:"dailyBonus"`             // Streak daily bonus, credited after the 5th question
	AnsweredToday  int           `json:"answeredToday"`
	QotDBonus      int           `json:"qotdBonus"`
	Combo          int           `json:"combo"`
	StreakDays     int           `json:"streakDays"`
	Level          LevelInfo     `json:"level"`
	LevelUp        bool          `json:"levelUp"`
	CreditEarned   bool          `json:"creditEarned"`
	CorrectTotal   int           `json:"correctTotal"`  // correctly recognized colleagues in total
	OwnQuestions   int           `json:"ownQuestions"`  // own questions so far (0 → "first" question)
	CreateBlocked  bool          `json:"createBlocked"` // Credit earned, but 2 questions still in the warm-up phase
	Credits        int           `json:"credits"`
	CreditProgress int           `json:"creditProgress"`
	CreditNeeded   int           `json:"creditNeeded"` // correct answers until the next credit
	TotalPoints    int64         `json:"totalPoints"`
	Reveal         *store.Reveal `json:"reveal,omitempty"`
	// Wrong answer that names a person: who that person really is ("Peter works in …") – learning effect
	Chosen    *store.Reveal `json:"chosen,omitempty"`
	Recovered bool          `json:"recovered,omitempty"` // reloaded (GET /game/instance/{id}): without points breakdown
}

type questionEvent struct {
	creator    uuid.UUID
	questionID uuid.UUID
	textDe     string // question text for the creator's notice ("… played your question „…“")
	textEn     string
	stats      QuestionStats
	deactivate string
}

// AnswerOpts: client timing (both optional).
type AnswerOpts struct {
	ClientElapsedMs *int // performance.now() difference display → click
	RTTMs           *int // measured round-trip time of the /game/shown request
}

// answerPost: work after the commit (stats, cache, realtime events).
type answerPost struct {
	res       *AnswerResult
	qev       *questionEvent
	kup       *knowledgeUpdate // Learning trainer: apply to the cache
	autoStats *autogenResult   // Stats of auto-generated questions (recordAutogen)
	rtt       *time.Duration   // new RTT measurement of the session
}

// Answer evaluates an answer. choice == nil means skip, choice == -1 timeout (counts as wrong).
func (e *Engine) Answer(ctx context.Context, tenant store.Tenant, userID, instanceID uuid.UUID, choice *int) (*AnswerResult, error) {
	return e.AnswerWith(ctx, tenant, userID, instanceID, choice, AnswerOpts{})
}

// AnswerWith is like Answer, with client timing (fair time from display, see ScoreElapsed).
func (e *Engine) AnswerWith(ctx context.Context, tenant store.Tenant, userID, instanceID uuid.UUID, choice *int, o AnswerOpts) (*AnswerResult, error) {
	stored := e.rttEstimate(ctx, userID)
	var post *answerPost
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		inst, err := store.GetInstanceForUpdate(ctx, tx, instanceID, userID)
		if err != nil {
			return err
		}
		if inst.Result != nil {
			return ErrAlreadyAnswered
		}
		post, err = e.answerIn(ctx, tx, tenant, userID, inst, choice, o, stored, time.Now())
		return err
	})
	if err != nil {
		return nil, err
	}
	e.afterAnswer(ctx, tenant, userID, post)
	return post.res, nil
}

// answerTiming: server time since display (without confirmation: since issue), RTT estimate and answer time for scoring.
func answerTiming(inst store.Instance, o AnswerOpts, stored *time.Duration, now time.Time) (server, score time.Duration, rttSample *time.Duration, tm store.AnswerTiming) {
	start := inst.IssuedAt
	if inst.ShownAt != nil {
		start = *inst.ShownAt
	} else {
		tm.AckMissing = true
	}
	server = max(now.Sub(start), 0)
	if o.RTTMs != nil {
		d := ClampRTT(*o.RTTMs)
		// The confirmation arrived at the earliest one round trip after issue → upper bound
		if inst.ShownAt != nil {
			d = min(d, max(inst.ShownAt.Sub(inst.IssuedAt), 0))
		}
		rttSample = &d
	}
	var rtt time.Duration // without measurement: no tolerance except clientSlack
	if stored != nil {
		rtt = *stored
	}
	if rttSample != nil && (stored == nil || *rttSample < rtt) {
		rtt = *rttSample
	}
	var client *time.Duration
	if o.ClientElapsedMs != nil {
		ms := min(max(*o.ClientElapsedMs, 0), int(10*time.Minute/time.Millisecond))
		c := time.Duration(ms) * time.Millisecond
		client = &c
		tm.ClientMs = &ms
	}
	score = ScoreElapsed(server, client, rtt)
	scoreMs := int(score / time.Millisecond)
	tm.ScoreMs = &scoreMs
	return server, score, rttSample, tm
}

// answerIn evaluates a (locked, open) instance in tx; now = time of answer.
func (e *Engine) answerIn(ctx context.Context, tx pgx.Tx, tenant store.Tenant, userID uuid.UUID, inst store.Instance, choice *int, o AnswerOpts, stored *time.Duration, now time.Time) (*answerPost, error) {
	var res AnswerResult
	post := &answerPost{res: &res}
	server, score, rttSample, timing := answerTiming(inst, o, stored, now)
	post.rtt = rttSample
	// Time expired (client reports -1 or answer came too late) → counted as wrong; the deadline counts from issue
	kids := instanceKids(inst) // served in kids mode: no slowness reduction, no wrong-answer penalty
	if choice != nil && (*choice < 0 || now.Sub(inst.IssuedAt) > instanceTTL(inst)+answerGrace) {
		timeout := -1
		choice = &timeout
		res.TimedOut = true
	}
	var payload store.StoredPayload
	_ = json.Unmarshal(inst.Payload, &payload)

	stats, err := store.GetStatsForUpdate(ctx, tx, userID, tenant.ID)
	if err != nil {
		return nil, err
	}
	oldLevel, oldCombo := LevelFromXP(stats.XP).Level, stats.Combo
	today := now.In(tenant.Location())
	streak, _ := NextStreak(stats.LastPlayedDate, today, stats.StreakDays)
	stats.StreakDays = streak
	if streak > stats.BestStreak {
		stats.BestStreak = streak
	}
	day := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	stats.LastPlayedDate = &day

	result := "skipped"
	missed := 0 // wrong answer: what a correct one would have earned (refund of a justified report)
	switch {
	case choice == nil:
		stats.Skipped++
		stats.Combo = 0
		res.Skipped = true
	case *choice == inst.CorrectIndex:
		result = "correct"
		res.Correct = true
		res.BasePoints, res.SpeedBonus = FairPointsDetailFor(inst.Difficulty, stats.Combo, score, server, kids)
		if f := payload.PointsFactor; f > 0 && f != 1 { // family: persons in play
			res.BasePoints = int(math.Round(float64(res.BasePoints) * f))
			res.SpeedBonus = int(math.Round(float64(res.SpeedBonus) * f))
			res.PointsFactor = f
		}
		if inst.IsQotd {
			res.QotDBonus = QotDBonus
		}
		stats.Combo++
		if stats.Combo > stats.BestCombo {
			stats.BestCombo = stats.Combo
		}
		stats.Answered++
		stats.Correct++
		stats.CreditProgress++
		if stats.CreditProgress >= store.CreditsNeeded(stats.CreditsEarned) {
			stats.CreditProgress = 0
			stats.Credits++
			stats.CreditsEarned++
			res.CreditEarned = true
		}
	default:
		result = "wrong"
		if !res.TimedOut { // a timeout earned nothing either way: only its penalty counts as lost
			missed = MissedPointsFor(inst.Difficulty, stats.Combo, score, server, payload.PointsFactor, inst.IsQotd, kids)
		}
		stats.Combo = 0
		stats.Answered++
	}
	if result != "skipped" {
		start := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, tenant.Location())
		n, err := store.CountAnsweredSince(ctx, tx, userID, start)
		if err != nil {
			return nil, err
		}
		res.AnsweredToday = n + 1
		if !BonusClaimed(stats.DailyBonusDate, today) && res.AnsweredToday >= DailyBonusQuestions && DailyBonus(streak) > 0 {
			res.DailyBonus = DailyBonus(streak)
			stats.DailyBonusDate = &day
		}
	}
	res.Points = res.BasePoints + res.SpeedBonus + res.DailyBonus + res.QotDBonus
	stats.Points += int64(res.Points)
	if result == "wrong" && !kids { // kids mode: no deduction for wrong answers or timeouts
		if res.Penalty = WrongPenalty(oldLevel, stats.Points,
			FastPoints(inst.Difficulty, oldCombo, payload.PointsFactor)); res.Penalty > 0 {
			had, err := store.HasPointsReason(ctx, tx, userID, "wrong_penalty")
			if err != nil {
				return nil, err
			}
			res.FirstPenalty = !had
			stats.Points -= int64(res.Penalty) // points only, not XP (no level loss)
		}
	}
	stats.XP += int64(res.Points)
	lvl := LevelFromXP(stats.XP)
	stats.Level = lvl.Level
	res.Level, res.LevelUp = lvl, lvl.Level > oldLevel
	if res.LevelUp { // "Now it's time to ask some questions": new threshold reached, but too few own questions
		if g, err := e.QuestionGate(ctx, tx, userID, lvl.Level); err == nil && g.Locked {
			res.Gate = &g
		}
	}
	res.Combo, res.StreakDays, res.Credits, res.CreditProgress = stats.Combo, stats.StreakDays, stats.Credits, stats.CreditProgress
	res.CreditNeeded = store.CreditsNeeded(stats.CreditsEarned)
	res.TotalPoints = stats.Points
	res.CorrectTotal = stats.Correct
	if res.CreditEarned {
		if c, err := store.GetCreatorCounts(ctx, tx, userID); err == nil {
			res.OwnQuestions = c.Total
			res.CreateBlocked = len(c.Open) >= MaxOpenQuestions
		}
	}
	res.CorrectIndex, res.ChosenIndex = inst.CorrectIndex, choice
	res.Reveal = e.revealCode(ctx, tx, tenant, payload.Reveal)
	res.Chosen = e.chosenPerson(ctx, tx, tenant, userID, payload, choice, res.Correct)
	e.personalizeFamily(ctx, tx, tenant, userID, payload.Template, inst.SubjectID, &res)

	if err := store.SaveStats(ctx, tx, stats); err != nil {
		return nil, err
	}
	if err := store.CloseInstance(ctx, tx, inst.ID, result, choice, res.Points, now, timing, missed, res.Penalty); err != nil {
		return nil, err
	}
	reason := "answer"
	if inst.IsQotd {
		reason = "qotd"
	}
	if err := store.AddPoints(ctx, tx, tenant.ID, userID, res.Points, reason); err != nil {
		return nil, err
	}
	if err := store.AddPoints(ctx, tx, tenant.ID, userID, -res.Penalty, "wrong_penalty"); err != nil {
		return nil, err
	}

	// Question stats + rules (rate < 20 %, skip rate > 50 %)
	if inst.QuestionID != nil {
		q, err := store.RecordQuestionResult(ctx, tx, *inst.QuestionID, result)
		if err != nil {
			return nil, err
		}
		qs := QuestionStats{Plays: q.Plays, Correct: q.Correct, Skips: q.Skips}
		if err := store.SetRankScore(ctx, tx, q.ID, RankScore(qs)); err != nil {
			return nil, err
		}
		if q.CreatorID != uuid.Nil { // Company questions have no creator to notify
			post.qev = &questionEvent{creator: q.CreatorID, questionID: q.ID, stats: qs, textDe: deref(q.TextDe), textEn: deref(q.TextEn)}
		}
		// Company questions are never deactivated automatically (admins manage them manually)
		if r := CheckRules(qs); r != "" && q.Status == "active" && q.Category != CategoryCompany {
			if err := store.SetQuestionStatus(ctx, tx, q.ID, "deactivated", &r); err != nil {
				return nil, err
			}
			if post.qev != nil {
				post.qev.deactivate = r
			}
		}
	} else if inst.Template != nil && inst.SubjectID != nil {
		post.autoStats = &autogenResult{*inst.Template, *inst.SubjectID, result}
		if post.kup, err = e.recordKnowledge(ctx, tx, tenant, userID, *inst.Template, *inst.SubjectID, result); err != nil {
			return nil, err
		}
	}
	return post, nil
}

// afterAnswer: stats, caches and realtime events after the commit.
func (e *Engine) afterAnswer(ctx context.Context, tenant store.Tenant, userID uuid.UUID, post *answerPost) {
	res, qev := post.res, post.qev
	if post.rtt != nil {
		e.recordRTT(ctx, userID, *post.rtt)
	}
	if post.autoStats != nil {
		e.recordAutogen(ctx, tenant.ID, *post.autoStats)
	}
	if post.kup != nil {
		e.trainer.update(userID, post.kup.subject, post.kup.facet, post.kup.item)
	}
	// After the commit: leaderboard + realtime events
	e.Board.Add(ctx, tenant, userID, res.Points-res.Penalty)
	if res.Points > 0 {
		e.Hub.ToTenant(ctx, tenant.ID, realtime.Event{Type: "leaderboard", Data: map[string]any{"userId": userID, "points": res.Points}})
	}
	if res.LevelUp {
		e.Hub.ToUser(ctx, userID, realtime.Event{Type: "level_up", Data: res.Level})
	}
	if res.CreditEarned {
		e.Hub.ToUser(ctx, userID, realtime.Event{Type: "credit_earned", Data: map[string]any{"credits": res.Credits}})
	}
	if qev != nil {
		e.Hub.ToUser(ctx, qev.creator, realtime.Event{Type: "question_played", Data: map[string]any{
			"questionId": qev.questionID, "plays": qev.stats.Plays, "accuracy": qev.stats.Accuracy(),
			"skipRate": qev.stats.SkipRate(), "correct": res.Correct, "skipped": res.Skipped, "textDe": qev.textDe, "textEn": qev.textEn}})
		if qev.deactivate != "" {
			e.Hub.ToUser(ctx, qev.creator, realtime.Event{Type: "question_status", Data: map[string]any{
				"questionId": qev.questionID, "status": "deactivated", "reason": qev.deactivate}})
		}
	}
}

// ---- Question of the day ----

type QotDState struct {
	Available bool          `json:"available"`
	Played    bool          `json:"played"`
	Correct   bool          `json:"correct"`
	Question  *QuestionView `json:"question,omitempty"`
	Bonus     int           `json:"bonus"`
	// Personal: the player's own question of the day (frozen per player and day) – family visibility filter on, or a
	// replacement because the player is the subject/creator/answer of the tenant-wide one
	Personal bool `json:"personal,omitempty"`
}

func dayStart(tenant store.Tenant, now time.Time) (local time.Time, day time.Time) {
	t := now.In(tenant.Location())
	local = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, tenant.Location())
	return local, time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// revealCode: short code on the business card only if the tenant enabled it (otherwise don't send it at all);
// if missing in the stored payload (older questions, switch enabled later), fill it in from the directory.
// chosenPerson: business card of the person behind a wrong answer option (people refs are stored server-side
// per instance); nil for correct/skipped answers, text options and older instances without refs.
// The card is built from the player's directory (family visibility filter: no names of invisible relatives).
func (e *Engine) chosenPerson(ctx context.Context, tx pgx.Tx, tenant store.Tenant, userID uuid.UUID, p store.StoredPayload, choice *int, correct bool) *store.Reveal {
	if correct || choice == nil || *choice < 0 || *choice >= len(p.OptionRefs) || p.OptionRefs[*choice] == uuid.Nil {
		return nil
	}
	dir, _, err := e.ViewerDirectory(ctx, tx, tenant, userID)
	if err != nil {
		return nil
	}
	u := dir.Any(p.OptionRefs[*choice])
	if u == nil || dir.hiddenByView(u.ID) {
		return nil
	}
	rv := revealOf(dir, u)
	if u.ManagerID != nil {
		if m := dir.Any(*u.ManagerID); m != nil {
			rv.Manager = m.Name
		}
	}
	for _, x := range dir.Users { // direct reports (manager questions: "leads A, B and 2 more")
		if x.ManagerID != nil && *x.ManagerID == u.ID {
			if rv.ReportsCount++; len(rv.Reports) < 3 {
				rv.Reports = append(rv.Reports, x.Name)
			}
		}
	}
	return e.revealCode(ctx, tx, tenant, rv)
}

func (e *Engine) revealCode(ctx context.Context, tx pgx.Tx, tenant store.Tenant, rv *store.Reveal) *store.Reveal {
	if rv == nil {
		return nil
	}
	out := *rv
	if !tenant.Settings.Shortcodes {
		out.Code = ""
		return &out
	}
	if out.Code == "" && out.UserID != nil {
		if dir, err := e.Directory(ctx, tx, tenant.ID); err == nil {
			if u := dir.Any(*out.UserID); u != nil {
				out.Code = u.Code
			}
		}
	}
	return &out
}

// personalizeFamily (family tenants): kinship of the revealed and the chosen person relative to the player;
// the chosen person additionally gets their relation to the question's subject ("Tante von Lena Weber").
func (e *Engine) personalizeFamily(ctx context.Context, tx pgx.Tx, tenant store.Tenant, userID uuid.UUID, template string, subject *uuid.UUID, res *AnswerResult) {
	if (res.Reveal == nil || res.Reveal.PersonID == nil) && (res.Chosen == nil || res.Chosen.PersonID == nil) {
		return
	}
	dir, _, err := e.ViewerDirectory(ctx, tx, tenant, userID) // visibility filter: explanations name visible persons only
	if err != nil || !dir.IsFamily() {
		return
	}
	res.Reveal = personalizeReveal(dir, res.Reveal, userID)
	res.Chosen = personalizeReveal(dir, res.Chosen, userID)
	if res.Reveal != nil && subject != nil {
		subj := dir.PlayerID(*subject)
		if e := dir.byID[subj]; e != nil {
			res.Reveal.SubjectID, res.Reveal.SubjectName = &subj, e.Name
		}
	}
	if res.Chosen != nil && res.Chosen.PersonID != nil && subject != nil {
		subj := dir.PlayerID(*subject) // a subject stored as login id → the linked person
		res.Chosen.Relation, res.Chosen.RelationEn = dir.relation(subj, *res.Chosen.PersonID)
		res.Chosen.Path, res.Chosen.PathEn = dir.kinPath(subj, *res.Chosen.PersonID)
		res.Chosen.ExplainDe, res.Chosen.ExplainEn = famExplain(dir, template, subj, *res.Chosen.PersonID)
		if res.Chosen.ExplainDe == "" { // last resort: never an empty "your pick" card
			res.Chosen.ExplainDe, res.Chosen.ExplainEn = "Das ist "+res.Chosen.Name+".", "This is "+res.Chosen.Name+"."
		}
		// "Das ist Lutz Lehmann." says nothing new: add who the picked person is for the player
		if res.Chosen.ExplainDe == "Das ist "+res.Chosen.Name+"." && res.Chosen.Kinship != "" {
			res.Chosen.ExplainDe = "Das ist " + res.Chosen.Name + " – " + res.Chosen.Kinship + "."
			res.Chosen.ExplainEn = "This is " + res.Chosen.Name + " – " + res.Chosen.KinshipEn + "."
		}
	}
}
