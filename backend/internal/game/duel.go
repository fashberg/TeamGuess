package game

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/store"
)

// ---- Live 1:1 duel ----
//
// Players on the duel page stand on a waiting list (duel_queue, heartbeat every 20 s, stale after DuelQueueTTL).
// Either of two waiting players can challenge the other: a pending duel with DuelQuestions questions is created
// (both leave the list). It starts when both pressed "ready" (DuelReadyTimeout, otherwise cancelled – whoever was
// ready goes back to the list), then: DuelCountdown → question 1 (one shared clock of DuelQuestionTime) → reveal
// (DuelRevealTime) → question 2 … A question closes when both answered or its deadline passed (missing answer =
// timeout = wrong). Giving up a running duel (cancel) is a forfeit: the opponent wins. Merely leaving the duel page
// (DuelLeaveMatch: running duel or result screen) is not – it only tells the opponent ("<name> has left the duel",
// no rematch offer); the leaver's open questions time out as before.
//
// Points: correct answers earn the normal points on the duel clock (DuelPoints), credited when the question is
// revealed (not earlier – the tenant's leaderboard event would give the answer away); no deduction, no combo, no
// daily-limit count. The winner (more correct answers, tie → more points) gets DuelWinBonus; a full tie gets none.
//
// State lives in Postgres (duels, duel_answers): every transition runs under the duel's row lock and is resolved
// lazily on every read/answer (deadline passed → close the round …) and by an in-process timer on the instance that
// made the last transition. Both paths use the same locked transition, so double firing is harmless.
//
// Questions are generated when the match is created (generator of the lobby screen, lobby.go: anonymous texts, no
// second person) in the directory both players may see (family visibility filter: intersection of both views),
// never about or with the duelists themselves or people hidden from the leaderboards; see duelQuestions for the
// closeness balance between the two players.

const (
	DuelQuestions    = 5
	DuelQuestionTime = 30 * time.Second
	DuelCountdown    = 3 * time.Second
	DuelRevealTime   = 10 * time.Second // both press "Ready" → the next question starts earlier
	DuelReadyTimeout = 60 * time.Second
	DuelQueueTTL     = 45 * time.Second
	DuelWinBonus     = 250
	// DuelShowEnded: a finished/cancelled duel stays in GET /api/duel this long (result screen) unless the player
	// joined the waiting list again afterwards.
	DuelShowEnded = 10 * time.Minute
	// duelAnswerGrace: network tolerance for answers right at the deadline (the round is closed after it).
	duelAnswerGrace = time.Second
	// duelPoolSize: candidate questions generated for the closeness balance.
	duelPoolSize = 30
	duelGeneral  = 8 // of which at most this many general questions (company/family questions, specials)
	// duel speed factor (SpeedFactor): ≤ 3 s ×2, linear to ×1 at 10 s, then linear to ×0.1 at the deadline
	ReasonDuel    = "duel"
	ReasonDuelWin = "duel_win"
)

var (
	ErrDuelUnavailable     = errors.New("duel_unavailable")
	ErrDuelNoQuestions     = errors.New("duel_no_questions")
	ErrDuelAlreadyAnswered = errors.New("duel_already_answered")
	ErrDuelClosed          = errors.New("duel_closed")
)

// ---- Scoring ----

// DuelTimeFactor: the normal speed factor (TimeFactor) on the 30 s duel clock.
func DuelTimeFactor(elapsed time.Duration) float64 {
	return SpeedFactor(elapsed, DuelQuestionTime, false)
}

// DuelPoints: points of a correct duel answer – 10 × difficulty × speed factor × family points factor, at least 1.
func DuelPoints(difficulty int, pointsFactor float64, elapsed time.Duration) int {
	return DuelPointsFor(difficulty, pointsFactor, elapsed, DuelQuestionTime, false)
}

// DuelPointsFor is DuelPoints on a clock of deadline (kids duels: 60 s); kids = the player is in kids mode (speed
// factor never below ×1).
func DuelPointsFor(difficulty int, pointsFactor float64, elapsed, deadline time.Duration, kids bool) int {
	if difficulty < 1 {
		difficulty = 1
	}
	if pointsFactor <= 0 {
		pointsFactor = 1
	}
	return max(1, int(math.Round(float64(10*difficulty)*SpeedFactor(elapsed, deadline, kids)*pointsFactor)))
}

// duelQuestionTime: the duel's shared clock per question (DuelQuestionTime unless stored otherwise, kids duels).
func duelQuestionTime(d store.Duel) time.Duration {
	if d.QuestionMs != nil && *d.QuestionMs > 0 {
		return time.Duration(*d.QuestionMs) * time.Millisecond
	}
	return DuelQuestionTime
}

// duelTally: correct answers and points of one player.
type duelTally struct{ correct, points int }

// DuelWinner: more correct answers wins, a tie is decided by points; 0 = full tie (no winner), 1 = a, 2 = b.
func DuelWinner(a, b duelTally) int {
	switch {
	case a.correct != b.correct:
		if a.correct > b.correct {
			return 1
		}
		return 2
	case a.points != b.points:
		if a.points > b.points {
			return 1
		}
		return 2
	}
	return 0
}

// ---- Closeness balance ----
//
// Neither player may have a home advantage: per question, share_A = closeness(A) / (closeness(A) + closeness(B)),
// closeness from the game distances (company: org chart incl. same department/location; family: kinship steps,
// > 5 steps or unrelated = far) – mainly to the subject/correct person, secondarily to the person options.
// Over the five questions: Q1 ≈ 0.5, Q2 and Q3 a random skew in [0.2, 0.8], Q4 and Q5 compensate so the shares sum
// up to ≈ 2.5 (50:50). From a larger candidate pool the candidate closest to each slot's target is taken.

const (
	duelFarDistance  = 12.0
	duelFamilyMaxGap = 5.0
	duelSubjectShare = 0.7 // weight of the subject in the closeness (rest: the person options)
)

// duelCloseness: 1/(1+d) for a known distance, "far" for unknown or (family) more than 5 steps.
func duelCloseness(d float64, ok, fam bool) float64 {
	if !ok || (fam && d > duelFamilyMaxGap) || d > duelFarDistance {
		d = duelFarDistance
	}
	return 1 / (1 + d)
}

// duelShare: closeness share of player A for one question (0.5 without people).
func duelShare(subject *uuid.UUID, refs []uuid.UUID, closeA, closeB func(uuid.UUID) float64) float64 {
	score := func(close func(uuid.UUID) float64) (float64, bool) {
		var subj, opt float64
		n := 0
		for _, r := range refs {
			opt += close(r)
			n++
		}
		has := subject != nil || n > 0
		if n > 0 {
			opt /= float64(n)
		}
		switch {
		case subject != nil && n > 0:
			subj = close(*subject)
			return duelSubjectShare*subj + (1-duelSubjectShare)*opt, has
		case subject != nil:
			return close(*subject), has
		default:
			return opt, has
		}
	}
	a, ok := score(closeA)
	b, _ := score(closeB)
	if !ok || a+b <= 0 {
		return 0.5
	}
	return a / (a + b)
}

// duelTarget: the target share of slot i (0-based) of n, given the sum of the shares picked so far.
func duelTarget(i, n int, sum float64, rng *rand.Rand) float64 {
	switch {
	case i == 0:
		return 0.5
	case i < 3 && i < n-2:
		return 0.2 + 0.6*rng.Float64()
	default:
		return min(0.8, max(0.2, (float64(n)/2-sum)/float64(n-i)))
	}
}

// pickBalanced picks n of the candidates (by their share_A) slot by slot, closest to each slot's target; the last
// two slots are chosen as a pair whose sum brings the total closest to n/2 (each near its clamped target). The
// result holds candidate indices in question order (fewer if the pool is smaller). Ties keep the pool order.
func pickBalanced(shares []float64, n int, rng *rand.Rand) []int {
	used := make([]bool, len(shares))
	var out []int
	sum := 0.0
	take := func(k int) {
		used[k] = true
		sum += shares[k]
		out = append(out, k)
	}
	for i := 0; i < n && len(out) < len(shares); i++ {
		target := duelTarget(i, n, sum, rng)
		if i == n-2 && n >= 3 && len(shares)-len(out) >= 2 {
			best, bestJ, cost := -1, -1, math.Inf(1)
			for k := range shares {
				for j := k + 1; j < len(shares); j++ {
					if used[k] || used[j] {
						continue
					}
					c := math.Abs(sum+shares[k]+shares[j]-float64(n)/2) + 0.1*(math.Abs(shares[k]-target)+math.Abs(shares[j]-target))
					if c < cost {
						best, bestJ, cost = k, j, c
					}
				}
			}
			take(best)
			take(bestJ)
			break
		}
		best := -1
		for k, s := range shares {
			if !used[k] && (best < 0 || math.Abs(s-target) < math.Abs(shares[best]-target)) {
				best = k
			}
		}
		take(best)
	}
	return out
}

// ---- Question generation ----

// duelDirectory: the directory as both players may see it (family visibility filter: intersection of both views).
func (e *Engine) duelDirectory(ctx context.Context, tx pgx.Tx, tenant store.Tenant, dir *Directory, a, b uuid.UUID) (*Directory, error) {
	va, err := e.View(ctx, tx, tenant, dir, a)
	if err != nil {
		return nil, err
	}
	vb, err := e.View(ctx, tx, tenant, dir, b)
	if err != nil {
		return nil, err
	}
	return dir.forView(family.Intersect(va, vb)), nil
}

// duelQuestions generates the questions of a new duel between a and b (ErrDuelNoQuestions with too little
// material).
func (e *Engine) duelQuestions(ctx context.Context, tx pgx.Tx, tenant store.Tenant, a, b uuid.UUID, rng *rand.Rand) ([]store.DuelQuestion, error) {
	dir, err := e.Directory(ctx, tx, tenant.ID)
	if err != nil {
		return nil, err
	}
	if len(dir.Users) < MinPeopleToPlay {
		return nil, ErrDuelNoQuestions
	}
	ddir, err := e.duelDirectory(ctx, tx, tenant, dir, a, b)
	if err != nil {
		return nil, err
	}
	if len(ddir.Users) < MinPeopleToPlay {
		return nil, ErrDuelNoQuestions
	}
	disabled, err := store.DisabledAutogen(ctx, tx)
	if err != nil {
		return nil, err
	}
	hidden, err := store.LeaderboardHiddenUsers(ctx, tx)
	if err != nil {
		return nil, err
	}
	for id := range hidden { // family: the linked persons too
		hidden[dir.PlayerID(id)] = true
	}
	for _, id := range []uuid.UUID{a, b} { // the duelists know the answers about themselves
		hidden[id], hidden[dir.PlayerID(id)] = true, true
	}
	players, err := store.DuelPlayers(ctx, tx, a, b)
	if err != nil {
		return nil, err
	}
	level := max(1, min(players[a].Level, players[b].Level))
	used := map[uuid.UUID]bool{}
	for id := range hidden {
		used[id] = true
	}

	// mature questions only if both players are 14+ (mature.go)
	allowMature := true
	for _, id := range []uuid.UUID{a, b} {
		minor, err := IsUnder14(ctx, tx, tenant, id)
		if err != nil {
			return nil, err
		}
		allowMature = allowMature && !minor
	}
	pool, err := e.lobbyGeneral(ctx, tx, tenant, ddir, duelGeneral, rng, disabled, used, hidden, allowMature)
	if err != nil {
		return nil, err
	}
	// no question either player still has in their history (normal game instances, earlier duels)
	seen, err := store.DuelSeenQuestions(ctx, tx, []uuid.UUID{a, b})
	if err != nil {
		return nil, err
	}
	seenGame, seenDuel := map[string]bool{}, map[string]bool{}
	for _, sq := range seen {
		k := duelQuestionKey(sq.TextDe, sq.Image, sq.CorrectDe)
		if sq.Duel {
			seenDuel[k] = true
		} else {
			seenGame[k] = true
		}
	}
	fresh := func(q LobbyQuestion) bool { k := lobbyQuestionKey(q); return !seenGame[k] && !seenDuel[k] }
	nFresh := 0
	for _, q := range pool {
		if fresh(q) {
			nFresh++
		}
	}
	skip := func(key string) bool { return disabled[key] }
	for try, fails := 0, 0; nFresh < duelPoolSize && try < 4*duelPoolSize && fails < 6; try++ {
		persp := a // perspective alternates, so the subject picker's distance bands favour nobody
		if try%2 == 1 {
			persp = b
		}
		g := e.anonymousQuestion(ctx, tenant, ddir, persp, level, rng, skip, used, hidden)
		if g == nil {
			fails++
			continue
		}
		fails = 0
		lq := lobbyFromGenerated(LobbyPerspective, g, nil)
		if fresh(lq) {
			nFresh++
		}
		pool = append(pool, lq)
	}
	// candidates: questions neither player has seen; only when there are too few, fall back to questions from the
	// normal game history, and last of all to questions of earlier duels
	cands := duelCandidates(pool, seenGame, seenDuel, DuelQuestions)
	if len(cands) < DuelQuestions {
		return nil, ErrDuelNoQuestions
	}
	rng.Shuffle(len(cands), func(i, j int) { cands[i], cands[j] = cands[j], cands[i] })

	// closeness on the full directory (distances may run through people outside the shared view)
	fam := dir.IsFamily()
	closer := func(player uuid.UUID) func(uuid.UUID) float64 {
		ds := e.Distances(ctx, tenant.ID, dir, player)
		return func(id uuid.UUID) float64 {
			d, ok := ds.Of(dir.PlayerID(id))
			return duelCloseness(d, ok, fam)
		}
	}
	closeA, closeB := closer(a), closer(b)
	shares := make([]float64, len(cands))
	for i, q := range cands {
		var refs []uuid.UUID
		for _, o := range q.Options {
			if o.Ref != nil {
				refs = append(refs, *o.Ref)
			}
		}
		subject := q.SubjectID
		if subject == nil && q.Correct < len(q.Options) {
			subject = q.Options[q.Correct].Ref
		}
		shares[i] = duelShare(subject, refs, closeA, closeB)
	}
	factor := 0.0
	if ddir.IsFamily() {
		factor = PeopleFactor(len(ddir.Users))
	}
	out := make([]store.DuelQuestion, 0, DuelQuestions)
	for _, k := range pickBalanced(shares, DuelQuestions, rng) {
		out = append(out, duelQuestionOf(cands[k], factor))
	}
	return out, nil
}

// duelCandidates: the usable questions of pool (valid, no duplicates) that neither player has seen; only when there
// are fewer than need, questions from the normal game history are added, and last of all questions of earlier duels.
func duelCandidates(pool []LobbyQuestion, seenGame, seenDuel map[string]bool, need int) []LobbyQuestion {
	var cands []LobbyQuestion
	dup := map[string]bool{}
	for tier := 0; tier < 3 && len(cands) < need; tier++ {
		for _, q := range pool {
			k := lobbyQuestionKey(q)
			ok := len(q.Options) >= 2 && q.Correct >= 0 && q.Correct < len(q.Options) && !dup[k]
			switch tier {
			case 0:
				ok = ok && !seenGame[k] && !seenDuel[k]
			case 1:
				ok = ok && !seenDuel[k]
			}
			if ok {
				dup[k] = true
				cands = append(cands, q)
			}
		}
	}
	return cands
}

// duelQuestionKey identifies a question as the players see it: text, image and the correct answer (the same
// automatic question renders identically, a photo question differs by its image).
func duelQuestionKey(textDe, image, correctDe string) string {
	return strings.ToLower(strings.TrimSpace(textDe)) + "|" + image + "|" + strings.ToLower(strings.TrimSpace(correctDe))
}

func lobbyQuestionKey(q LobbyQuestion) string {
	correct := ""
	if q.Correct >= 0 && q.Correct < len(q.Options) {
		correct = q.Options[q.Correct].De
	}
	return duelQuestionKey(q.TextDe, q.Image, correct)
}

func duelQuestionOf(q LobbyQuestion, factor float64) store.DuelQuestion {
	dq := store.DuelQuestion{Template: q.Template, Category: q.Category, TextDe: q.TextDe, TextEn: q.TextEn, Image: q.Image,
		Correct: q.Correct, Difficulty: max(q.Difficulty, 1), PhotoOnly: q.PhotoOnly, PointsFactor: factor, Subject: q.SubjectID,
		Reveal: q.Reveal, Mature: q.Mature}
	for _, o := range q.Options {
		dq.Options = append(dq.Options, store.DuelOption{De: o.De, En: o.En, Image: o.Image, Ref: o.Ref, Person: o.Person || o.Ref != nil})
	}
	return dq
}

// ---- Points ----

// BookPoints credits bonus-like points like game points: player_stats (points, XP, level) + points_ledger. No
// combo, streak or daily-limit effect. Returns the new level and whether it went up.
func BookPoints(ctx context.Context, tx pgx.Tx, tenantID, userID uuid.UUID, points int, reason string) (LevelInfo, bool, error) {
	st, err := store.GetStatsForUpdate(ctx, tx, userID, tenantID)
	if err != nil {
		return LevelInfo{}, false, err
	}
	old := LevelFromXP(st.XP).Level
	st.Points += int64(points)
	st.XP += int64(points)
	lvl := LevelFromXP(st.XP)
	st.Level = lvl.Level
	if err := store.SaveStats(ctx, tx, st); err != nil {
		return lvl, false, err
	}
	return lvl, lvl.Level > old, store.AddPoints(ctx, tx, tenantID, userID, points, reason)
}

// ---- State machine ----

type duelCredit struct {
	user    uuid.UUID
	points  int
	lvl     LevelInfo
	levelUp bool
}

// duelRun: one locked duel within a transaction and the effects to publish after the commit.
type duelRun struct {
	tenant  store.Tenant
	now     time.Time
	d       store.Duel
	answers []store.DuelAnswer
	players map[uuid.UUID]store.DuelPlayer

	notify       bool // state changed → push the personalized state to both players
	queueChanged bool // waiting list changed → hint to the whole tenant
	credits      []duelCredit
	views        map[uuid.UUID]*DuelView // built before the commit (notify)
	chat         *bool                   // finished: the players may chat now (loaded with the players)
	chatMinor    bool                    // finished: a player under 14 takes part (chat only in the result screen)
	notifyOnly   *uuid.UUID              // push the state only to this player (e.g. the opponent of a player who left)
}

func (run *duelRun) answer(idx int, user uuid.UUID) *store.DuelAnswer {
	for i := range run.answers {
		if run.answers[i].Idx == idx && run.answers[i].UserID == user {
			return &run.answers[i]
		}
	}
	return nil
}

func (run *duelRun) tally(user uuid.UUID) duelTally {
	var t duelTally
	for _, a := range run.answers {
		if a.UserID == user && run.closed(a.Idx) {
			if a.Correct {
				t.correct++
			}
			t.points += a.Points
		}
	}
	return t
}

// closed: round idx is over (both answers exist – a round is closed in the same transaction as its last answer).
func (run *duelRun) closed(idx int) bool {
	return run.answer(idx, run.d.PlayerA) != nil && run.answer(idx, run.d.PlayerB) != nil
}

func (e *Engine) lockDuel(ctx context.Context, tx pgx.Tx, tenant store.Tenant, id uuid.UUID, now time.Time) (*duelRun, error) {
	d, err := store.GetDuel(ctx, tx, id, true)
	if err != nil {
		return nil, err
	}
	answers, err := store.DuelAnswers(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	run := &duelRun{tenant: tenant, now: now, d: d, answers: answers}
	return run, e.advance(ctx, tx, run)
}

// advance applies every transition that is due at run.now (ready timeout, end of a reveal, passed deadline).
func (e *Engine) advance(ctx context.Context, tx pgx.Tx, run *duelRun) error {
	d := &run.d
	for {
		switch d.Status {
		case store.DuelPending:
			if !run.now.After(d.ReadyDeadline) {
				return nil
			}
			at := d.ReadyDeadline
			d.Status, d.FinishedAt = store.DuelCancelled, &at
			for _, p := range []struct {
				id    uuid.UUID
				ready bool
			}{{d.PlayerA, d.ReadyA}, {d.PlayerB, d.ReadyB}} {
				if p.ready { // whoever was ready goes back to the waiting list
					if err := store.JoinDuelQueue(ctx, tx, d.TenantID, p.id, run.now, run.now.Add(-DuelQueueTTL)); err != nil {
						return err
					}
					run.queueChanged = true
				}
			}
			run.notify = true
			return store.SaveDuel(ctx, tx, *d)
		case store.DuelRunning:
			if d.RevealUntil != nil {
				if run.now.Before(*d.RevealUntil) {
					return nil
				}
				start := *d.RevealUntil
				deadline := start.Add(duelQuestionTime(*d))
				d.Idx++
				d.StartsAt, d.Deadline, d.RevealUntil = &start, &deadline, nil
				run.notify = true
				if err := store.SaveDuel(ctx, tx, *d); err != nil {
					return err
				}
				continue
			}
			if d.Deadline == nil || !run.now.After(d.Deadline.Add(duelAnswerGrace)) {
				return nil
			}
			if err := e.closeRound(ctx, tx, run, *d.Deadline); err != nil {
				return err
			}
			if err := store.SaveDuel(ctx, tx, *d); err != nil {
				return err
			}
		default:
			return nil
		}
	}
}

// closeRound: missing answers become timeouts, the round's points are credited; the last round finishes the duel,
// otherwise the reveal phase starts.
func (e *Engine) closeRound(ctx context.Context, tx pgx.Tx, run *duelRun, at time.Time) error {
	d := &run.d
	if err := e.settleRound(ctx, tx, run, at); err != nil {
		return err
	}
	run.notify = true
	if d.Idx >= len(d.Questions)-1 {
		return e.finishDuel(ctx, tx, run, at, nil)
	}
	until := at.Add(DuelRevealTime)
	d.RevealUntil = &until
	d.ReadyA, d.ReadyB = false, false // "ready for the next question" during the reveal (DuelReady)
	return nil
}

// settleRound: missing answers of the current round become timeouts (answered at at), its points are credited.
func (e *Engine) settleRound(ctx context.Context, tx pgx.Tx, run *duelRun, at time.Time) error {
	d := &run.d
	for _, p := range []uuid.UUID{d.PlayerA, d.PlayerB} {
		if run.answer(d.Idx, p) != nil {
			continue
		}
		a := store.DuelAnswer{Idx: d.Idx, UserID: p, AnsweredAt: at}
		if _, err := store.InsertDuelAnswer(ctx, tx, d.TenantID, d.ID, a); err != nil {
			return err
		}
		run.answers = append(run.answers, a)
	}
	for _, p := range []uuid.UUID{d.PlayerA, d.PlayerB} {
		if a := run.answer(d.Idx, p); a.Points > 0 {
			if err := e.credit(ctx, tx, run, p, a.Points, ReasonDuel); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e *Engine) credit(ctx context.Context, tx pgx.Tx, run *duelRun, user uuid.UUID, points int, reason string) error {
	lvl, up, err := BookPoints(ctx, tx, run.d.TenantID, user, points, reason)
	if err != nil {
		return err
	}
	run.credits = append(run.credits, duelCredit{user: user, points: points, lvl: lvl, levelUp: up})
	return nil
}

// finishDuel: winner (forfeit: the opponent of forfeitBy) + bonus.
func (e *Engine) finishDuel(ctx context.Context, tx pgx.Tx, run *duelRun, at time.Time, forfeitBy *uuid.UUID) error {
	d := &run.d
	var winner *uuid.UUID
	if forfeitBy != nil {
		w := d.Other(*forfeitBy)
		winner = &w
	} else {
		switch DuelWinner(run.tally(d.PlayerA), run.tally(d.PlayerB)) {
		case 1:
			winner = &d.PlayerA
		case 2:
			winner = &d.PlayerB
		}
	}
	d.Status, d.FinishedAt, d.Winner, d.ForfeitBy, d.RevealUntil = store.DuelFinished, &at, winner, forfeitBy, nil
	if winner != nil {
		d.Bonus = DuelWinBonus
		if err := e.credit(ctx, tx, run, *winner, DuelWinBonus, ReasonDuelWin); err != nil {
			return err
		}
	}
	run.notify = true
	slog.InfoContext(ctx, "duel finished", "tenant", d.TenantID.String(), "duel", d.ID.String(), "winner", winner, "forfeit", forfeitBy != nil)
	return nil
}

// ---- Views ----

// DuelState: what GET /api/duel returns.
type DuelState struct {
	ServerNow time.Time      `json:"serverNow"`
	Queue     DuelQueueState `json:"queue"`
	Duel      *DuelView      `json:"duel"`
}

type DuelQueueState struct {
	Joined  bool              `json:"joined"`
	Players []DuelQueuePlayer `json:"players"`
}

type DuelQueuePlayer struct {
	UserID uuid.UUID `json:"userId"`
	Name   string    `json:"name"`
	Photo  *string   `json:"photo"`
	Level  int       `json:"level"`
	Kids   bool      `json:"kids,omitempty"` // kids mode (teddy next to the name)
}

type DuelSide struct {
	UserID  uuid.UUID `json:"userId"`
	Name    string    `json:"name"`
	Photo   *string   `json:"photo"`
	Ready   bool      `json:"ready"`
	Correct int       `json:"correct"`
	Points  int       `json:"points"`
	Kids    bool      `json:"kids,omitempty"` // kids mode at match creation (teddy next to the name, no slowness reduction)
}

type DuelOptionView struct {
	De     string `json:"de"`
	En     string `json:"en"`
	Image  string `json:"image"`
	Person bool   `json:"person"`
}

type DuelQuestionView struct {
	TextDe     string           `json:"textDe"`
	TextEn     string           `json:"textEn"`
	Image      string           `json:"image"`
	PhotoOnly  bool             `json:"photoOnly"`
	Difficulty int              `json:"difficulty"`
	Options    []DuelOptionView `json:"options"`
	Mature     bool             `json:"mature,omitempty"` // only for players aged 14+ ("E" badge)
}

type DuelAnswered struct {
	Me       bool `json:"me"`
	Opponent bool `json:"opponent"`
}

type DuelRoundSide struct {
	Choice   *int `json:"choice"`
	Correct  bool `json:"correct"`
	Points   int  `json:"points"`
	TimedOut bool `json:"timedOut"`
}

type DuelRound struct {
	Index        int           `json:"index"`
	CorrectIndex int           `json:"correctIndex"`
	Me           DuelRoundSide `json:"me"`
	Opponent     DuelRoundSide `json:"opponent"`
	Reveal       *store.Reveal `json:"reveal,omitempty"`
}

type DuelView struct {
	ID            uuid.UUID         `json:"id"`
	Status        string            `json:"status"`
	Phase         string            `json:"phase"` // ready | countdown | question | reveal | done
	Me            DuelSide          `json:"me"`
	Opponent      DuelSide          `json:"opponent"`
	Total         int               `json:"total"`
	Index         int               `json:"index"`
	QuestionSec   int               `json:"questionSeconds"` // shared clock per question: 30, or 60 with a kid
	ReadyDeadline *time.Time        `json:"readyDeadline"`
	StartsAt      *time.Time        `json:"startsAt"`
	Deadline      *time.Time        `json:"deadline"`
	RevealUntil   *time.Time        `json:"revealUntil"`
	Question      *DuelQuestionView `json:"question"`
	Answered      DuelAnswered      `json:"answered"`
	MyChoice      *int              `json:"myChoice"`
	Rounds        []DuelRound       `json:"rounds"`
	Winner        *uuid.UUID        `json:"winner"`
	Bonus         int               `json:"bonus"`
	ForfeitBy     *uuid.UUID        `json:"forfeitBy"`
	CancelledBy   *uuid.UUID        `json:"cancelledBy"`
	// ChatAllowed: finished duel whose players may chat now (result screen chat panel; with a player under 14 only
	// within ChatMinorWindow after the duel – game/chat.go)
	ChatAllowed bool `json:"chatAllowed"`
	// ChatMinor: a player under 14 takes part – the chat exists only in the result screen (no "open in chat")
	ChatMinor bool `json:"chatMinor,omitempty"`
	// OpponentLeft / MeLeft: the player left the duel page (running duel or result screen) – the result screen offers
	// no rematch with someone who left (DuelLeaveMatch)
	OpponentLeft bool `json:"opponentLeft"`
	MeLeft       bool `json:"meLeft"`
}

// duelPhase of a duel at now (after advance).
func duelPhase(d store.Duel, now time.Time) string {
	switch d.Status {
	case store.DuelPending:
		return "ready"
	case store.DuelRunning:
		switch {
		case d.RevealUntil != nil:
			return "reveal"
		case d.StartsAt != nil && now.Before(*d.StartsAt):
			return "countdown"
		}
		return "question"
	}
	return "done"
}

// DuelMediaURL: the per-duel image handle (n = 0 question image, 1..4 options, 5 reveal image, 6+ reveal people).
func DuelMediaURL(duelID uuid.UUID, q, n int) string {
	return "/api/duel/" + duelID.String() + "/media/" + strconv.Itoa(q) + "/" + strconv.Itoa(n)
}

func photoURL(key *string) *string {
	if key == nil || *key == "" {
		return nil
	}
	u := "/api/media/" + *key
	return &u
}

// view: the duel as user sees it.
func (run *duelRun) view(user uuid.UUID) *DuelView {
	d := run.d
	other := d.Other(user)
	lang := run.tenant.Settings.QuestionLang()
	side := func(id uuid.UUID, ready bool) DuelSide {
		p := run.players[id]
		t := run.tally(id)
		return DuelSide{UserID: id, Name: p.Name, Photo: photoURL(p.PhotoKey), Ready: ready, Correct: t.correct, Points: t.points,
			Kids: d.Kids(id)}
	}
	readyMe, readyOther := d.ReadyA, d.ReadyB
	if user == d.PlayerB {
		readyMe, readyOther = d.ReadyB, d.ReadyA
	}
	v := &DuelView{ID: d.ID, Status: d.Status, Phase: duelPhase(d, run.now), Me: side(user, readyMe), Opponent: side(other, readyOther),
		Total: len(d.Questions), Index: d.Idx, QuestionSec: int(duelQuestionTime(d) / time.Second), Winner: d.Winner, Bonus: d.Bonus, ForfeitBy: d.ForfeitBy, CancelledBy: d.CancelledBy,
		Rounds: []DuelRound{}, ChatAllowed: run.chat != nil && *run.chat, ChatMinor: run.chatMinor,
		OpponentLeft: d.Left(other) != nil, MeLeft: d.Left(user) != nil}
	switch v.Phase {
	case "ready":
		rd := d.ReadyDeadline
		v.ReadyDeadline = &rd
	case "countdown", "question", "reveal":
		v.StartsAt, v.Deadline = d.StartsAt, d.Deadline
		if v.Phase == "reveal" {
			v.RevealUntil = d.RevealUntil
		}
	}
	if v.Phase == "question" || v.Phase == "reveal" {
		q := d.Questions[d.Idx]
		de, en := q.TextDe, q.TextEn
		qv := &DuelQuestionView{Difficulty: q.Difficulty, PhotoOnly: q.PhotoOnly, Mature: q.Mature}
		p := store.LocalizePayload(store.InstancePayload{TextDe: de, TextEn: en, Options: payloadOptions(q.Options)}, lang)
		qv.TextDe, qv.TextEn = p.TextDe, p.TextEn
		if q.Image != "" {
			qv.Image = DuelMediaURL(d.ID, d.Idx, 0)
		}
		for i, o := range p.Options {
			ov := DuelOptionView{De: o.De, En: o.En, Person: q.Options[i].Person || q.Options[i].Ref != nil}
			if o.Image != "" {
				ov.Image = DuelMediaURL(d.ID, d.Idx, i+1)
			}
			qv.Options = append(qv.Options, ov)
		}
		v.Question = qv
		if a := run.answer(d.Idx, user); a != nil {
			v.Answered.Me, v.MyChoice = true, a.Choice
		}
		v.Answered.Opponent = run.answer(d.Idx, other) != nil
	}
	for i := range d.Questions {
		if !run.closed(i) {
			continue
		}
		q := d.Questions[i]
		r := DuelRound{Index: i, CorrectIndex: q.Correct, Me: roundSide(run.answer(i, user)), Opponent: roundSide(run.answer(i, other)),
			Reveal: store.LocalizeReveal(duelReveal(d.ID, i, q.Reveal), lang)}
		v.Rounds = append(v.Rounds, r)
	}
	return v
}

func payloadOptions(opts []store.DuelOption) []store.PayloadOption {
	out := make([]store.PayloadOption, len(opts))
	for i, o := range opts {
		out[i] = store.PayloadOption{De: o.De, En: o.En, Image: o.Image}
	}
	return out
}

func roundSide(a *store.DuelAnswer) DuelRoundSide {
	if a == nil {
		return DuelRoundSide{TimedOut: true}
	}
	return DuelRoundSide{Choice: a.Choice, Correct: a.Correct, Points: a.Points, TimedOut: a.Choice == nil}
}

// duelReveal: the reveal card without internal ids and viewer-relative texts (like the lobby screen), images as
// per-duel handles.
func duelReveal(duelID uuid.UUID, q int, rv *store.Reveal) *store.Reveal {
	if rv == nil {
		return nil
	}
	c := *rv
	c.UserID, c.PersonID, c.SubjectID, c.ManagerID, c.Code = nil, nil, nil, nil, ""
	c.ManagerImage = "" // the duel shows no card
	c.Kinship, c.KinshipEn, c.ExplainDe, c.ExplainEn = "", "", "", ""
	if c.Image != "" {
		c.Image = DuelMediaURL(duelID, q, 5)
	}
	if len(rv.People) > 0 {
		c.People = make([]store.RevealPerson, len(rv.People))
		for i, p := range rv.People {
			p.ID = uuid.Nil
			if p.Image != "" {
				p.Image = DuelMediaURL(duelID, q, 6+i)
			}
			c.People[i] = p
		}
	}
	return &c
}

// prepare builds what is published after the commit (personalized views, waiting list members).
func (e *Engine) prepare(ctx context.Context, tx pgx.Tx, run *duelRun) error {
	if run.notify {
		if err := run.loadPlayers(ctx, tx); err != nil {
			return err
		}
		run.views = map[uuid.UUID]*DuelView{}
		for _, p := range []uuid.UUID{run.d.PlayerA, run.d.PlayerB} {
			if run.notifyOnly == nil || *run.notifyOnly == p {
				run.views[p] = run.view(p)
			}
		}
	}
	return nil
}

func (run *duelRun) loadPlayers(ctx context.Context, tx pgx.Tx) error {
	if run.players == nil {
		var err error
		if run.players, err = store.DuelPlayers(ctx, tx, run.d.PlayerA, run.d.PlayerB); err != nil {
			return err
		}
	}
	if run.chat == nil && run.d.Status == store.DuelFinished {
		ok, minor, err := duelChatAllowed(ctx, tx, run.tenant, run.d, run.now)
		if err != nil {
			return err
		}
		run.chat, run.chatMinor = &ok, minor
	}
	return nil
}

// publish: after the commit – leaderboards, realtime events, timer.
func (e *Engine) publish(ctx context.Context, run *duelRun) {
	if run == nil {
		return
	}
	for _, c := range run.credits {
		e.Board.Add(ctx, run.tenant, c.user, c.points)
		e.Hub.ToTenant(ctx, run.tenant.ID, realtime.Event{Type: "leaderboard", Data: map[string]any{"userId": c.user, "points": c.points}})
		if c.levelUp {
			e.Hub.ToUser(ctx, c.user, realtime.Event{Type: "level_up", Data: c.lvl})
		}
	}
	for user, v := range run.views {
		e.Hub.ToUser(ctx, user, realtime.Event{Type: "duel", Data: v})
	}
	if run.queueChanged {
		e.notifyQueue(ctx, run.tenant.ID)
	}
	e.scheduleDuel(run.tenant.ID, run.d, run.now)
}

// notifyQueue: refresh hint (type only, no data – safe for private family tenants) to the whole tenant whenever the
// waiting list changes; the home page shows who is waiting, clients refetch GET /api/duel (filtered per viewer).
func (e *Engine) notifyQueue(ctx context.Context, tenantID uuid.UUID) {
	e.Hub.ToTenant(ctx, tenantID, realtime.Event{Type: "duel_queue"})
}

// ---- Timers ----

// duelWake: the next moment the duel changes by itself (zero: never).
func duelWake(d store.Duel, now time.Time) time.Time {
	switch d.Status {
	case store.DuelPending:
		return d.ReadyDeadline
	case store.DuelRunning:
		switch {
		case d.RevealUntil != nil:
			return *d.RevealUntil
		case d.StartsAt != nil && now.Before(*d.StartsAt):
			return *d.StartsAt // the question goes out to both players
		case d.Deadline != nil:
			return d.Deadline.Add(duelAnswerGrace)
		}
	}
	return time.Time{}
}

// scheduleDuel (re)arms the in-process timer of a duel.
func (e *Engine) scheduleDuel(tenantID uuid.UUID, d store.Duel, now time.Time) {
	wake := duelWake(d, now)
	e.duelMu.Lock()
	defer e.duelMu.Unlock()
	if t := e.duelTimers[d.ID]; t != nil {
		t.Stop()
		delete(e.duelTimers, d.ID)
	}
	if wake.IsZero() || e.DuelTimersOff {
		return
	}
	if e.duelTimers == nil {
		e.duelTimers = map[uuid.UUID]*time.Timer{}
	}
	id := d.ID
	e.duelTimers[id] = time.AfterFunc(max(wake.Sub(now), 0)+20*time.Millisecond, func() {
		e.duelMu.Lock()
		delete(e.duelTimers, id)
		e.duelMu.Unlock()
		e.DuelTick(context.Background(), tenantID, id)
	})
}

// DuelTick resolves a duel's due transitions and pushes its state (timer callback; also usable by tests).
func (e *Engine) DuelTick(ctx context.Context, tenantID, duelID uuid.UUID) {
	tenant, err := store.GetTenant(ctx, e.DB.Sys, tenantID)
	if err != nil {
		return // tenant deleted
	}
	var run *duelRun
	err = e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		var err error
		if run, err = e.lockDuel(ctx, tx, tenant, duelID, time.Now()); err != nil {
			return err
		}
		if run.d.Active() {
			run.notify = true // e.g. the countdown ended: the question goes out
		}
		return e.prepare(ctx, tx, run)
	})
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			slog.WarnContext(ctx, "duel tick", "duel", duelID.String(), "err", err)
		}
		return
	}
	e.publish(ctx, run)
}

// ---- Actions ----

// duelAction: lock the duel, resolve due transitions, apply fn, then publish.
func (e *Engine) duelAction(ctx context.Context, tenant store.Tenant, userID, duelID uuid.UUID, fn func(tx pgx.Tx, run *duelRun) error) error {
	var run *duelRun
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		var err error
		if run, err = e.lockDuel(ctx, tx, tenant, duelID, time.Now()); err != nil {
			return err
		}
		if run.d.PlayerA != userID && run.d.PlayerB != userID {
			return store.ErrNotFound
		}
		if err := fn(tx, run); err != nil {
			return err
		}
		return e.prepare(ctx, tx, run)
	})
	if err != nil {
		return err
	}
	e.publish(ctx, run)
	return nil
}

// DuelReady: the player is ready; both ready → the countdown to question 1 starts. During a reveal it means "ready
// for the next question": both ready → the next question starts right away instead of at the end of the reveal.
func (e *Engine) DuelReady(ctx context.Context, tenant store.Tenant, userID, duelID uuid.UUID) error {
	return e.duelAction(ctx, tenant, userID, duelID, func(tx pgx.Tx, run *duelRun) error {
		d := &run.d
		if err := e.duelBack(ctx, tx, run, userID); err != nil {
			return err
		}
		if d.Status == store.DuelRunning && d.RevealUntil != nil {
			if userID == d.PlayerA {
				d.ReadyA = true
			} else {
				d.ReadyB = true
			}
			if d.ReadyA && d.ReadyB && run.now.Before(*d.RevealUntil) {
				now := run.now
				d.RevealUntil = &now
				if err := e.advance(ctx, tx, run); err != nil {
					return err
				}
			}
			run.notify = true
			return store.SaveDuel(ctx, tx, *d)
		}
		if d.Status != store.DuelPending {
			if d.Status == store.DuelRunning {
				return nil // double click
			}
			return ErrDuelClosed
		}
		if userID == d.PlayerA {
			d.ReadyA = true
		} else {
			d.ReadyB = true
		}
		if d.ReadyA && d.ReadyB {
			now := run.now
			start := now.Add(DuelCountdown)
			deadline := start.Add(duelQuestionTime(*d))
			d.Status, d.StartedAt, d.Idx, d.StartsAt, d.Deadline = store.DuelRunning, &now, 0, &start, &deadline
		}
		run.notify = true
		return store.SaveDuel(ctx, tx, *d)
	})
}

// DuelAnswer: the player's answer to question index (choice 0..n-1).
func (e *Engine) DuelAnswer(ctx context.Context, tenant store.Tenant, userID, duelID uuid.UUID, index, choice int) error {
	return e.duelAction(ctx, tenant, userID, duelID, func(tx pgx.Tx, run *duelRun) error {
		d := &run.d
		if d.Status != store.DuelRunning || index != d.Idx || d.RevealUntil != nil || d.StartsAt == nil || run.now.Before(*d.StartsAt) {
			if run.answer(index, userID) != nil {
				return ErrDuelAlreadyAnswered
			}
			return ErrDuelClosed
		}
		if run.answer(index, userID) != nil {
			return ErrDuelAlreadyAnswered
		}
		if err := e.duelBack(ctx, tx, run, userID); err != nil {
			return err
		}
		q := d.Questions[index]
		if choice < 0 || choice >= len(q.Options) {
			return ValidationError{Code: "bad_request"}
		}
		clock := duelQuestionTime(*d)
		elapsed := min(max(run.now.Sub(*d.StartsAt), 0), clock)
		ms := int(elapsed / time.Millisecond)
		a := store.DuelAnswer{Idx: index, UserID: userID, Choice: &choice, Correct: choice == q.Correct, ElapsedMs: &ms, AnsweredAt: run.now}
		if a.Correct {
			a.Points = DuelPointsFor(q.Difficulty, q.PointsFactor, elapsed, clock, d.Kids(userID))
		}
		ok, err := store.InsertDuelAnswer(ctx, tx, d.TenantID, d.ID, a)
		if err != nil {
			return err
		}
		if !ok {
			return ErrDuelAlreadyAnswered
		}
		run.answers = append(run.answers, a)
		run.notify = true // "Klaus has answered"
		if run.answer(index, d.Other(userID)) != nil {
			if err := e.closeRound(ctx, tx, run, run.now); err != nil {
				return err
			}
		}
		return store.SaveDuel(ctx, tx, *d)
	})
}

// DuelCancel: before the start the duel is cancelled (the opponent goes back to the waiting list); a running duel
// is forfeited (the opponent wins). Ended duels stay as they are.
func (e *Engine) DuelCancel(ctx context.Context, tenant store.Tenant, userID, duelID uuid.UUID) error {
	return e.duelAction(ctx, tenant, userID, duelID, func(tx pgx.Tx, run *duelRun) error {
		d := &run.d
		now := run.now
		switch d.Status {
		case store.DuelPending:
			d.Status, d.FinishedAt, d.CancelledBy = store.DuelCancelled, &now, &userID
			if err := store.JoinDuelQueue(ctx, tx, d.TenantID, d.Other(userID), now, now.Add(-DuelQueueTTL)); err != nil {
				return err
			}
			run.queueChanged = true
			slog.InfoContext(ctx, "duel cancelled", "tenant", d.TenantID.String(), "duel", d.ID.String(), "by", userID.String())
		case store.DuelRunning:
			// an open round (question phase) is closed first, so answers already given count
			if d.RevealUntil == nil && d.StartsAt != nil && !now.Before(*d.StartsAt) && !run.closed(d.Idx) {
				if err := e.settleRound(ctx, tx, run, now); err != nil {
					return err
				}
			}
			if err := e.finishDuel(ctx, tx, run, now, &userID); err != nil {
				return err
			}
		default:
			return nil
		}
		run.notify = true
		return store.SaveDuel(ctx, tx, *d)
	})
}

// DuelLeaveMatch: the player left the duel page (running duel or result screen) – the opponent is told (realtime
// push, DuelView.OpponentLeft) and the result screen offers no rematch. Not a forfeit: a running duel goes on and the
// leaver's questions time out. Idempotent (the first time counts); participants only (ErrNotFound otherwise).
func (e *Engine) DuelLeaveMatch(ctx context.Context, tenant store.Tenant, userID, duelID uuid.UUID) error {
	return e.duelAction(ctx, tenant, userID, duelID, func(tx pgx.Tx, run *duelRun) error {
		d := &run.d
		if d.Left(userID) != nil || d.Status == store.DuelPending || d.Status == store.DuelCancelled {
			return nil // already left; before the start / cancelled there is nothing to tell (ready timeout, cancel)
		}
		now := run.now
		if err := store.SetDuelLeft(ctx, tx, d.ID, userID == d.PlayerA, &now); err != nil {
			return err
		}
		if userID == d.PlayerA {
			d.LeftA = &now
		} else {
			d.LeftB = &now
		}
		other := d.Other(userID)
		run.notify, run.notifyOnly = true, &other
		slog.InfoContext(ctx, "duel left", "tenant", d.TenantID.String(), "duel", d.ID.String(), "by", userID.String(), "status", d.Status)
		return nil
	})
}

// duelBack: a player who had left a running duel acts in it again (answer, ready) → the left mark is cleared.
func (e *Engine) duelBack(ctx context.Context, tx pgx.Tx, run *duelRun, userID uuid.UUID) error {
	d := &run.d
	if d.Status != store.DuelRunning || d.Left(userID) == nil {
		return nil
	}
	if err := store.SetDuelLeft(ctx, tx, d.ID, userID == d.PlayerA, nil); err != nil {
		return err
	}
	if userID == d.PlayerA {
		d.LeftA = nil
	} else {
		d.LeftB = nil
	}
	run.notify = true
	return nil
}

// DuelJoin: join the waiting list / heartbeat (ignored while in an active duel).
func (e *Engine) DuelJoin(ctx context.Context, tenant store.Tenant, userID uuid.UUID) error {
	changed := false
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		if _, err := store.ActiveDuelID(ctx, tx, userID); err == nil {
			return nil
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		now := time.Now()
		stale := now.Add(-DuelQueueTTL)
		was, err := store.DuelQueueJoinedAt(ctx, tx, userID, stale)
		if err != nil {
			return err
		}
		if err := store.JoinDuelQueue(ctx, tx, tenant.ID, userID, now, stale); err != nil {
			return err
		}
		changed = was == nil // not on a heartbeat
		return nil
	})
	if err == nil && changed {
		e.notifyQueue(ctx, tenant.ID)
	}
	return err
}

// DuelLeave: leave the waiting list.
func (e *Engine) DuelLeave(ctx context.Context, tenant store.Tenant, userID uuid.UUID) error {
	var fresh bool
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		var err error
		fresh, err = store.LeaveDuelQueue(ctx, tx, userID, time.Now().Add(-DuelQueueTTL))
		return err
	})
	if err == nil && fresh {
		e.notifyQueue(ctx, tenant.ID)
	}
	return err
}

// duelVisible: a and b may see each other (family visibility filter; always true otherwise).
func (e *Engine) duelVisible(ctx context.Context, tx pgx.Tx, tenant store.Tenant, a, b uuid.UUID) (bool, error) {
	for _, p := range [][2]uuid.UUID{{a, b}, {b, a}} {
		keep, err := e.userFilterTx(ctx, tx, tenant, p[0])
		if err != nil {
			return false, err
		}
		if keep != nil && !keep(p[1]) {
			return false, nil
		}
	}
	return true, nil
}

// DuelChallenge: userID challenges a waiting player → pending duel (ErrDuelUnavailable if either is not on the
// waiting list, in another duel or invisible to the other; ErrDuelNoQuestions with too little material).
func (e *Engine) DuelChallenge(ctx context.Context, tenant store.Tenant, userID, target uuid.UUID) error {
	if userID == target {
		return ErrDuelUnavailable
	}
	var run *duelRun
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		now := time.Now()
		stale := now.Add(-DuelQueueTTL)
		waiting, err := store.LockDuelQueue(ctx, tx, []uuid.UUID{userID, target}, stale)
		if err != nil {
			return err
		}
		if !waiting[userID] || !waiting[target] {
			return ErrDuelUnavailable
		}
		for _, p := range []uuid.UUID{userID, target} {
			if _, err := store.ActiveDuelID(ctx, tx, p); err == nil {
				return ErrDuelUnavailable
			} else if !errors.Is(err, store.ErrNotFound) {
				return err
			}
		}
		if hidden, err := store.LeaderboardHiddenUsers(ctx, tx); err != nil {
			return err
		} else if hidden[target] {
			return ErrDuelUnavailable // not on anybody's list
		}
		if ok, err := e.duelVisible(ctx, tx, tenant, userID, target); err != nil {
			return err
		} else if !ok {
			return ErrDuelUnavailable
		}
		qs, err := e.duelQuestions(ctx, tx, tenant, userID, target, rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())))
		if err != nil {
			return err
		}
		for _, p := range []uuid.UUID{userID, target} {
			if _, err := store.LeaveDuelQueue(ctx, tx, p, stale); err != nil {
				return err
			}
		}
		// kids mode: either player a kid → the longer shared clock; the flags are fixed for the whole match
		var clock store.DuelClock
		if clock.KidsA, err = IsKid(ctx, tx, tenant, userID); err != nil {
			return err
		}
		if clock.KidsB, err = IsKid(ctx, tx, tenant, target); err != nil {
			return err
		}
		if clock.KidsA || clock.KidsB {
			ms := int(KidsDuelQuestionTime / time.Millisecond)
			clock.QuestionMs = &ms
		}
		d, err := store.InsertDuel(ctx, tx, tenant.ID, userID, target, now.Add(DuelReadyTimeout), qs, clock)
		if err != nil {
			return err
		}
		run = &duelRun{tenant: tenant, now: now, d: d, notify: true, queueChanged: true}
		slog.InfoContext(ctx, "duel created", "tenant", tenant.ID.String(), "duel", d.ID.String(), "by", userID.String(), "user", target.String())
		return e.prepare(ctx, tx, run)
	})
	if err != nil {
		return err
	}
	e.publish(ctx, run)
	return nil
}

// DuelStateFor: the player's current state – the waiting list and the active (or recently ended) duel; due
// transitions are resolved on the way.
func (e *Engine) DuelStateFor(ctx context.Context, tenant store.Tenant, userID uuid.UUID) (*DuelState, error) {
	st := &DuelState{Queue: DuelQueueState{Players: []DuelQueuePlayer{}}}
	var run *duelRun
	expired := false
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		now := time.Now()
		st.ServerNow = now
		stale := now.Add(-DuelQueueTTL)
		joined, err := store.DuelQueueJoinedAt(ctx, tx, userID, stale)
		if err != nil {
			return err
		}
		if id, err := store.ActiveDuelID(ctx, tx, userID); err == nil {
			if run, err = e.lockDuel(ctx, tx, tenant, id, now); err != nil {
				return err
			}
			if err := e.prepare(ctx, tx, run); err != nil {
				return err
			}
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		} else if id, err := store.LatestDuelID(ctx, tx, userID); err == nil {
			d, err := store.GetDuel(ctx, tx, id, false)
			if err != nil {
				return err
			}
			if d.FinishedAt != nil && now.Sub(*d.FinishedAt) < DuelShowEnded && (joined == nil || joined.Before(*d.FinishedAt)) {
				answers, err := store.DuelAnswers(ctx, tx, id)
				if err != nil {
					return err
				}
				run = &duelRun{tenant: tenant, now: now, d: d, answers: answers}
			}
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if run != nil {
			if err := run.loadPlayers(ctx, tx); err != nil {
				return err
			}
			st.Duel = run.view(userID)
			if run.d.Active() {
				joined = nil
			}
		}
		st.Queue.Joined = joined != nil
		// lazy expiry of stale waiting list entries (the home page learns about it through the hint)
		n, err := store.ExpireDuelQueue(ctx, tx, stale)
		if err != nil {
			return err
		}
		expired = n > 0
		return e.queuePlayers(ctx, tx, tenant, userID, stale, st)
	})
	if err != nil {
		return nil, err
	}
	if expired && (run == nil || !run.queueChanged) {
		e.notifyQueue(ctx, tenant.ID)
	}
	if run != nil && (run.notify || run.queueChanged || len(run.credits) > 0) {
		e.publish(ctx, run)
	} else if run != nil && run.d.Active() {
		e.ensureTimer(tenant.ID, run.d, st.ServerNow)
	}
	return st, nil
}

// ensureTimer arms a duel's timer if this instance has none (e.g. after a restart of the instance that had it).
func (e *Engine) ensureTimer(tenantID uuid.UUID, d store.Duel, now time.Time) {
	e.duelMu.Lock()
	has := e.duelTimers[d.ID] != nil
	e.duelMu.Unlock()
	if !has {
		e.scheduleDuel(tenantID, d, now)
	}
}

// queuePlayers: the other waiting players the user may see (and who may see the user), without people hidden from
// the leaderboards.
func (e *Engine) queuePlayers(ctx context.Context, tx pgx.Tx, tenant store.Tenant, userID uuid.UUID, stale time.Time, st *DuelState) error {
	q, err := store.DuelQueue(ctx, tx, stale)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(q, func(x store.DuelQueueEntry) bool { return x.UserID != userID }) {
		return nil
	}
	hidden, err := store.LeaderboardHiddenUsers(ctx, tx)
	if err != nil {
		return err
	}
	kids, err := e.KidsSet(ctx, tx, tenant)
	if err != nil {
		return err
	}
	for _, x := range q {
		if x.UserID == userID || hidden[x.UserID] {
			continue
		}
		if ok, err := e.duelVisible(ctx, tx, tenant, userID, x.UserID); err != nil {
			return err
		} else if !ok {
			continue
		}
		st.Queue.Players = append(st.Queue.Players, DuelQueuePlayer{UserID: x.UserID, Name: x.Name, Photo: photoURL(x.PhotoKey), Level: x.Level,
			Kids: kids[x.UserID]})
	}
	return nil
}

// DuelMedia resolves a duel image handle: participants only, only for questions already started (reveal images
// only once the round is revealed).
func (e *Engine) DuelMedia(ctx context.Context, tenant store.Tenant, userID, duelID uuid.UUID, q, n int) (string, error) {
	var key string
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		d, err := store.GetDuel(ctx, tx, duelID, false)
		if err != nil {
			return err
		}
		if (d.PlayerA != userID && d.PlayerB != userID) || q < 0 || q >= len(d.Questions) || n < 0 {
			return store.ErrNotFound
		}
		started := q < d.Idx || (q == d.Idx && d.Status != store.DuelPending && d.StartedAt != nil && d.StartsAt != nil &&
			!time.Now().Before(*d.StartsAt))
		revealed := q < d.Idx || (q == d.Idx && (d.RevealUntil != nil || d.Status == store.DuelFinished))
		if !started {
			return store.ErrNotFound
		}
		dq := d.Questions[q]
		switch {
		case n == 0:
			key = dq.Image
		case n <= len(dq.Options):
			key = dq.Options[n-1].Image
		case n == 5 && revealed && dq.Reveal != nil:
			key = dq.Reveal.Image
		case n >= 6 && revealed && dq.Reveal != nil && n-6 < len(dq.Reveal.People):
			key = dq.Reveal.People[n-6].Image
		}
		if key == "" {
			return store.ErrNotFound
		}
		return nil
	})
	return key, err
}

// DuelHistory: the user's last finished duels.
func (e *Engine) DuelHistory(ctx context.Context, tenant store.Tenant, userID uuid.UUID, limit int) ([]store.DuelHistoryRow, error) {
	var out []store.DuelHistoryRow
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		var err error
		out, err = store.DuelHistory(ctx, tx, userID, limit)
		return err
	})
	return out, err
}
