// Package game contains the game logic: levels, points, ranking, lifecycle, question generation.
package game

import (
	"math"
	"time"
)

// ---- Levels ----

// XPForNext returns the XP needed in level n to reach level n+1 (100·n^1.5).
func XPForNext(level int) int64 {
	return int64(math.Round(100 * math.Pow(float64(level), 1.5)))
}

// LevelInfo describes the progress within the current level.
type LevelInfo struct {
	Level   int   `json:"level"`
	XPIn    int64 `json:"xpInLevel"`
	XPNeeds int64 `json:"xpForNext"`
}

// LevelFromXP computes the level (1..∞) from total XP.
func LevelFromXP(xp int64) LevelInfo {
	level := 1
	for {
		need := XPForNext(level)
		if xp < need {
			return LevelInfo{Level: level, XPIn: xp, XPNeeds: need}
		}
		xp -= need
		level++
	}
}

// Tier (1..5) controls the difficulty of auto-generated questions.
func Tier(level int) int {
	t := 1 + (level-1)/3
	if t > 5 {
		return 5
	}
	return t
}

// ---- Points ----

const (
	answerTTL           = 60 * time.Second // time per question; after that it counts as answered wrong
	answerGrace         = 5 * time.Second  // network tolerance for answers shortly before expiry
	speedFull           = 3 * time.Second  // double points up to here
	speedWindow         = 10 * time.Second // then full base points …
	slowMinFactor       = 0.10             // … which drop to 10 % by the timeout (in 60 s you can google)
	QotDBonus           = 100
	DailyBonusStep      = 100 // daily bonus: 100 × streak day (from day 2) …
	DailyBonusMax       = 500 // … capped from day 5
	DailyBonusQuestions = 5   // credited after this many answered questions per day
	CreditEvery         = 10  // first credit; rising afterwards (store.CreditsNeeded)
)

// Points computes the points for a correct answer.
// Base 10 × difficulty, combo multiplier up to ×2, time factor see TimeFactor.
func Points(difficulty, combo int, elapsed time.Duration) int {
	base, speed := PointsDetail(difficulty, combo, elapsed)
	return base + speed
}

// TimeFactor: up to 3 s ×2, up to 10 s linear to ×1, then linear until the timeout (60 s) to ×0.1.
func TimeFactor(elapsed time.Duration) float64 { return SpeedFactor(elapsed, answerTTL, false) }

// SpeedFactor: the speed curve on a clock of deadline – up to 3 s ×2, up to 10 s linear to ×1, then linear until the
// deadline to ×0.1. kids (kids mode): never below ×1 (no slowness reduction, the fast bonus stays).
func SpeedFactor(elapsed, deadline time.Duration, kids bool) float64 {
	var f float64
	switch {
	case elapsed <= speedFull:
		f = 2
	case elapsed < speedWindow:
		f = 2 - float64(elapsed-speedFull)/float64(speedWindow-speedFull)
	case elapsed >= deadline:
		f = slowMinFactor
	default:
		f = 1 - (1-slowMinFactor)*float64(elapsed-speedWindow)/float64(deadline-speedWindow)
	}
	if kids {
		return max(f, 1)
	}
	return f
}

// PointsDetail separates base points (incl. combo) and time component: positive = speed bonus (first 10 s),
// negative = time penalty for slow answers. A correct answer yields at least 1 point.
func PointsDetail(difficulty, combo int, elapsed time.Duration) (base, speedBonus int) {
	return PointsDetailFor(difficulty, combo, elapsed, false)
}

// PointsDetailFor is PointsDetail with the kids flag (kids mode: no time penalty).
func PointsDetailFor(difficulty, combo int, elapsed time.Duration, kids bool) (base, speedBonus int) {
	if difficulty < 1 {
		difficulty = 1
	}
	c := min(combo, 10)
	b := float64(10*difficulty) * (1 + float64(c)*0.1)
	base = int(math.Round(b))
	total := max(1, int(math.Round(b*SpeedFactor(elapsed, answerTTL, kids))))
	return base, total - base
}

// ---- Fair timing ----
// The clock starts at display (client confirms via /game/shown as soon as question and images are loaded).
// The client time (display → click) is only accepted within the server's view:
//   score = clamp(client, server − rtt − clientSlack, server); without client time = server.

const (
	ShownMaxDelay    = 5 * time.Second         // shown_at at most issued_at + 5 s (loading longer than 5 s counts again)
	RTTMax           = 1500 * time.Millisecond // reported network round-trip time is capped to this
	clientSlack      = 300 * time.Millisecond  // downward tolerance of the client time (in addition to the RTT)
	minDoubleScore   = 400 * time.Millisecond  // ×2 (speed bonus) only from 400 ms answer time
	minServerElapsed = 300 * time.Millisecond  // faster than 300 ms after display → base points only
)

// ClampRTT caps a reported round-trip time to [0, RTTMax].
func ClampRTT(ms int) time.Duration {
	return min(max(time.Duration(ms)*time.Millisecond, 0), RTTMax)
}

// ScoreElapsed: answer time used for scoring. server = server time since display (or issue), client = time measured
// by the client (nil = not reported), rtt = estimated round-trip time of the session.
func ScoreElapsed(server time.Duration, client *time.Duration, rtt time.Duration) time.Duration {
	server = max(server, 0)
	if client == nil {
		return server
	}
	lo := max(server-rtt-clientSlack, 0)
	return min(max(*client, lo), server)
}

// SpeedBonusAllowed: speed bonus only for humanly possible times (≥ 400 ms answer time and
// ≥ 300 ms server time since display); otherwise only base points.
func SpeedBonusAllowed(score, server time.Duration) bool {
	return score >= minDoubleScore && server >= minServerElapsed
}

// FairPointsDetail is like PointsDetail with score as answer time; without SpeedBonusAllowed no positive time component.
func FairPointsDetail(difficulty, combo int, score, server time.Duration) (base, speedBonus int) {
	return FairPointsDetailFor(difficulty, combo, score, server, false)
}

// FairPointsDetailFor is FairPointsDetail with the kids flag (kids mode: no time penalty).
func FairPointsDetailFor(difficulty, combo int, score, server time.Duration, kids bool) (base, speedBonus int) {
	base, speedBonus = PointsDetailFor(difficulty, combo, score, kids)
	if speedBonus > 0 && !SpeedBonusAllowed(score, server) {
		speedBonus = 0
	}
	return base, speedBonus
}

// DailyBonus: day 2 → 200, day 3 → 300, day 4 → 400, from day 5 → 500 (day 1: no bonus).
func DailyBonus(streakDays int) int {
	if streakDays < 2 {
		return 0
	}
	return min(DailyBonusStep*streakDays, DailyBonusMax)
}

// DailyBonusOffer: what is (still) on offer today – for the hint when opening the app.
// streak = streak incl. today if played today; answeredToday = questions answered today.
func DailyBonusOffer(last *time.Time, today time.Time, current int, bonusDate *time.Time) (streak, bonus int, claimed bool) {
	streak, _ = NextStreak(last, today, current)
	return streak, DailyBonus(streak), BonusClaimed(bonusDate, today)
}

// BonusClaimed: daily bonus for today's calendar day (tenant's local time) already credited?
// bonusDate comes from a DATE column (midnight UTC) – therefore only the date is compared.
func BonusClaimed(bonusDate *time.Time, today time.Time) bool {
	if bonusDate == nil {
		return false
	}
	y, m, d := today.Date()
	by, bm, bd := bonusDate.Date()
	return y == by && m == bm && d == bd
}

// NextStreak computes the daily streak on the first game of the day.
func NextStreak(last *time.Time, today time.Time, current int) (streak int, firstToday bool) {
	if last == nil {
		return 1, true
	}
	ly, lm, ld := last.Date()
	ty, tm, td := today.Date()
	lastDay := time.Date(ly, lm, ld, 0, 0, 0, 0, time.UTC)
	thisDay := time.Date(ty, tm, td, 0, 0, 0, 0, time.UTC)
	switch days := int(thisDay.Sub(lastDay).Hours() / 24); {
	case days <= 0:
		return current, false
	case days == 1:
		return current + 1, true
	default:
		return 1, true
	}
}

// ---- Ranking & lifecycle ----

// QuestionStats are the counters of a question (personalized or autogen).
type QuestionStats struct {
	Plays   int
	Correct int
	Skips   int
}

func (s QuestionStats) Accuracy() float64 {
	if s.Plays == 0 {
		return 0
	}
	return float64(s.Correct) / float64(s.Plays)
}

func (s QuestionStats) SkipRate() float64 {
	if s.Plays+s.Skips == 0 {
		return 0
	}
	return float64(s.Skips) / float64(s.Plays+s.Skips)
}

// RankScore: popular questions with a "healthy" hit rate rise, often skipped ones fall.
// New questions (< 10 plays) get a freshness bonus so they collect data quickly.
func RankScore(s QuestionStats) float64 {
	popularity := 1 + 0.3*math.Log1p(float64(s.Plays))
	quality := 1.0
	if s.Plays >= 5 {
		switch acc := s.Accuracy(); {
		case acc >= 0.3 && acc <= 0.85:
			quality = 1.3
		case acc < 0.3:
			quality = 0.7
		default: // too easy
			quality = 0.9
		}
	}
	fresh := 1.0
	if s.Plays < 10 {
		fresh = 1.5
	}
	return popularity * quality * (1 - s.SkipRate()) * fresh
}

const (
	MinPlaysForRules = 10
	MinAccuracy      = 0.20
	MaxSkipRate      = 0.50
	StaleAfter       = 8 * 7 * 24 * time.Hour
	ActiveWindow     = 30 * 24 * time.Hour
)

// Deactivation reasons (also translated in the UI).
const (
	ReasonLowAccuracy = "low_accuracy"
	ReasonSkipRate    = "high_skip_rate"
	ReasonStale       = "stale"
	ReasonExhausted   = "exhausted"
)

// CheckRules checks the rules that apply right after an answer.
func CheckRules(s QuestionStats) string {
	if s.Plays > MinPlaysForRules && s.Accuracy() < MinAccuracy {
		return ReasonLowAccuracy
	}
	if s.Plays+s.Skips > MinPlaysForRules && s.SkipRate() > MaxSkipRate {
		return ReasonSkipRate
	}
	return ""
}

// CheckStale: not served for 8 weeks (reference: last display or activation).
func CheckStale(lastShown, activated *time.Time, now time.Time) bool {
	ref := lastShown
	if ref == nil {
		ref = activated
	}
	return ref != nil && now.Sub(*ref) > StaleAfter
}

// BirthYearAgeHintMaxLevel: up to this level the options of "In which year was X born?" also show the age today.
const BirthYearAgeHintMaxLevel = 12

// Onboarding of new players: the first PersonalizedAfter questions are automatic only (they learn names and faces
// first); company/family questions come after CompanyQuestionsAfter questions. From then on, with the learning
// trainer active, a person's own questions appear only after an automatic question about that person.
const (
	CompanyQuestionsAfter = 10
	PersonalizedAfter     = 20
)
