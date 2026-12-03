package game_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/teamguess/backend/internal/config"
	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/leaderboard"
	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/store"
)

type trainerEnv struct {
	ctx    context.Context
	d      *db.DB
	rdb    *redis.Client
	eng    *game.Engine
	tenant store.Tenant
	users  []uuid.UUID
}

// newTrainerEnv: tenant with n people (photo, department, title) – enough for auto-generated questions.
func newTrainerEnv(t *testing.T, n int) *trainerEnv {
	t.Helper()
	if os.Getenv("SKIP_DB_TESTS") != "" {
		t.Skip("SKIP_DB_TESTS gesetzt")
	}
	cfg := config.Load()
	ctx := context.Background()
	d, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabaseApp)
	if err != nil {
		t.Skipf("keine Datenbank: %v", err)
	}
	t.Cleanup(d.Close)
	opt, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		t.Skipf("redis url: %v", err)
	}
	rdb := redis.NewClient(opt)
	t.Cleanup(func() { _ = rdb.Close() })
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Skipf("kein Redis: %v", err)
	}
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	env := &trainerEnv{ctx: ctx, d: d, rdb: rdb}
	env.eng = game.NewEngine(d, realtime.NewHub(rdb, nil), leaderboard.New(rdb, d), nil, nil)
	slug := "lt-" + uuid.NewString()[:8]
	if env.tenant, err = store.CreateTenant(ctx, d.Sys, store.TenantInput{Name: slug, Slug: slug}, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		env.eng.Board.Reset(ctx, env.tenant.ID)
		_, _ = d.Sys.Exec(ctx, `DELETE FROM tenants WHERE id=$1`, env.tenant.ID)
	})
	depts := []string{"Vertrieb", "Marketing", "IT", "Finanzen", "Personal"}
	titles := []string{"Manager", "Engineer", "Analyst", "Designer", "Lead"}
	err = d.InTenant(ctx, env.tenant.ID, func(tx pgx.Tx) error {
		for i := 0; i < n; i++ {
			id, err := store.CreateUser(ctx, tx, env.tenant.ID, nil, fmt.Sprintf("u%d@%s.test", i, slug), fmt.Sprintf("Person %02d", i), "player")
			if err != nil {
				return err
			}
			dep, err := store.UpsertDepartment(ctx, tx, env.tenant.ID, depts[i%len(depts)])
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE users SET photo_key=$2, department_id=$3, job_title=$4, given_name=$5, surname='Test' WHERE id=$1`,
				id, fmt.Sprintf("t/p%d.jpg", i), dep, titles[i%len(titles)], fmt.Sprintf("Person%02d", i)); err != nil {
				return err
			}
			env.users = append(env.users, id)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return env
}

// play answers n questions for user (alternating correct/wrong); returns the templates of the auto-generated ones.
func (env *trainerEnv) play(t *testing.T, user uuid.UUID, n int) map[string]int {
	t.Helper()
	out := map[string]int{}
	for i := 0; i < n; i++ {
		q, err := env.eng.Next(env.ctx, env.tenant, user)
		if err != nil {
			t.Fatal(err)
		}
		var correct int
		if err := env.d.Sys.QueryRow(env.ctx, `SELECT correct_index FROM question_instances WHERE id=$1`, q.ID).Scan(&correct); err != nil {
			t.Fatal(err)
		}
		choice := correct
		if i%3 == 2 {
			choice = (correct + 1) % 4
		}
		if _, err := env.eng.Answer(env.ctx, env.tenant, user, q.ID, &choice); err != nil {
			t.Fatal(err)
		}
		if q.Template != "" {
			out[q.Template]++
		}
	}
	return out
}

func (env *trainerEnv) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := env.d.Sys.QueryRow(env.ctx, sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestRecordKnowledgeMatchesApply: SQL rule (store.RecordKnowledge) == Go rule (KnowItem.Apply).
func TestRecordKnowledgeMatchesApply(t *testing.T) {
	env := newTrainerEnv(t, 2)
	player, subject := env.users[0], env.users[1]
	var it game.KnowItem
	for _, res := range []string{"correct", "correct", "correct", "wrong", "skipped", "correct", "correct", "wrong", "correct"} {
		it = it.Apply(res, time.Now())
		var row store.KnowledgeRow
		if err := env.d.InTenant(env.ctx, env.tenant.ID, func(tx pgx.Tx) error {
			var e error
			row, e = store.RecordKnowledge(env.ctx, tx, env.tenant.ID, player, subject, "face", res, game.MasteryStreak)
			return e
		}); err != nil {
			t.Fatal(err)
		}
		if row.Correct != it.Correct || row.Wrong != it.Wrong || row.Streak != it.Streak || (row.MasteredAt == nil) != (it.MasteredAt == nil) {
			t.Fatalf("after %s: sql %+v, go %+v", res, row, it)
		}
	}
}

// TestTrainerRecordsAnswers: answers to auto-generated questions end up per facet in player_knowledge;
// when turned off (player or tenant) nothing is recorded, turning off deletes the data.
func TestTrainerRecordsAnswers(t *testing.T) {
	env := newTrainerEnv(t, 12)
	player := env.users[0]
	auto := env.play(t, player, 12)
	rows := env.count(t, `SELECT count(*) FROM player_knowledge WHERE user_id=$1`, player)
	answers := env.count(t, `SELECT coalesce(sum(correct+wrong),0) FROM player_knowledge WHERE user_id=$1`, player)
	tracked := 0
	for tmpl, n := range auto {
		if game.FacetOf(tmpl) != game.FacetNone {
			tracked += n
		}
	}
	if tracked == 0 || rows == 0 || answers != tracked {
		t.Fatalf("tracked %d auto answers, knowledge rows %d with %d answers (%v)", tracked, rows, answers, auto)
	}
	// facet matches the template
	if bad := env.count(t, `SELECT count(*) FROM player_knowledge WHERE user_id=$1 AND facet NOT IN ('face','department','title','manager','tenure','code','spelling')`, player); bad != 0 {
		t.Fatalf("%d rows with unknown facet", bad)
	}

	// player turns it off → data gone, no new recording
	if err := env.d.InTenant(env.ctx, env.tenant.ID, func(tx pgx.Tx) error {
		st, err := store.GetSettings(env.ctx, tx, player, env.tenant.ID)
		if err != nil {
			return err
		}
		st.LearnTrainer = false
		if err := store.SaveSettings(env.ctx, tx, st); err != nil {
			return err
		}
		_, err = store.DeleteKnowledge(env.ctx, tx, player)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	env.eng.InvalidateTrainer(player)
	env.play(t, player, 6)
	if n := env.count(t, `SELECT count(*) FROM player_knowledge WHERE user_id=$1`, player); n != 0 {
		t.Fatalf("player disabled: %d rows recorded", n)
	}

	// tenant disabled → the person's switch doesn't matter, nothing is recorded
	other := env.users[1]
	off := false
	env.tenant.Settings.LearnTrainer = &off
	env.play(t, other, 6)
	if n := env.count(t, `SELECT count(*) FROM player_knowledge WHERE user_id=$1`, other); n != 0 {
		t.Fatalf("tenant disabled: %d rows recorded", n)
	}
	sum, err := env.eng.KnowledgeSummary(env.ctx, env.tenant, other)
	if err != nil || sum.Active || sum.TenantEnabled || !sum.Enabled {
		t.Fatalf("summary %+v err %v", sum, err)
	}
	env.tenant.Settings.LearnTrainer = nil
	sum, err = env.eng.KnowledgeSummary(env.ctx, env.tenant, other)
	if err != nil || !sum.Active || sum.People != 11 || sum.Facets["face"].Total != 11 {
		t.Fatalf("summary %+v err %v", sum, err)
	}
}

// seedGameData: stats, answers, points, learning progress and leaderboard for user.
func (env *trainerEnv) seedGameData(t *testing.T, user uuid.UUID) {
	t.Helper()
	env.play(t, user, 3)
	if err := env.d.InTenant(env.ctx, env.tenant.ID, func(tx pgx.Tx) error {
		for _, other := range env.users {
			if other != user {
				if _, err := store.RecordKnowledge(env.ctx, tx, env.tenant.ID, user, other, "title", "correct", game.MasteryStreak); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

const userDataSQL = `SELECT (SELECT count(*) FROM question_instances WHERE user_id=$1) + (SELECT count(*) FROM points_ledger WHERE user_id=$1)
	+ (SELECT count(*) FROM player_stats WHERE user_id=$1) + (SELECT count(*) FROM player_knowledge WHERE user_id=$1 OR subject_id=$1)
	+ (SELECT count(*) FROM referrals WHERE inviter_id=$1 OR invitee_id=$1) + (SELECT count(*) FROM referral_codes WHERE user_id=$1)`

func (env *trainerEnv) onBoard(t *testing.T, user uuid.UUID) bool {
	t.Helper()
	res, err := env.eng.Board.Top(env.ctx, env.tenant, "all", 50, user)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res.Rows {
		if r.UserID == user {
			return true
		}
	}
	return false
}

// TestPurgeGameData: deletes exactly the person's game data – nothing of others (except their knowledge about them).
func TestPurgeGameData(t *testing.T) {
	env := newTrainerEnv(t, 8)
	a, b := env.users[0], env.users[1]
	env.seedGameData(t, a)
	env.seedGameData(t, b)
	if err := env.d.InTenant(env.ctx, env.tenant.ID, func(tx pgx.Tx) error {
		if _, err := store.GetOrCreateReferralCode(env.ctx, tx, a, env.tenant.ID, func() string { return "R" + uuid.NewString()[:7] }); err != nil {
			return err
		}
		if _, err := store.CreateReferral(env.ctx, tx, env.tenant.ID, a, b, 50); err != nil {
			return err
		}
		return store.AddPoints(env.ctx, tx, env.tenant.ID, a, 50, "referral")
	}); err != nil {
		t.Fatal(err)
	}
	env.eng.Board.Add(env.ctx, env.tenant, a, 50)
	if !env.onBoard(t, a) || !env.onBoard(t, b) {
		t.Fatal("both should be on the leaderboard")
	}
	bBefore := env.count(t, `SELECT count(*) FROM question_instances WHERE user_id=$1`, b) +
		env.count(t, `SELECT count(*) FROM points_ledger WHERE user_id=$1`, b)
	bKnowsOthers := env.count(t, `SELECT count(*) FROM player_knowledge WHERE user_id=$1 AND subject_id<>$2`, b, a)

	for i := 0; i < 2; i++ { // idempotent
		if _, err := env.eng.PurgeGameData(env.ctx, env.tenant.ID, a); err != nil {
			t.Fatal(err)
		}
	}
	if n := env.count(t, userDataSQL, a); n != 0 {
		t.Fatalf("%d rows of purged user left", n)
	}
	if n := env.count(t, `SELECT count(*) FROM question_instances WHERE user_id=$1`, b) +
		env.count(t, `SELECT count(*) FROM points_ledger WHERE user_id=$1`, b); n != bBefore {
		t.Fatalf("other user's data changed: %d → %d", bBefore, n)
	}
	if n := env.count(t, `SELECT count(*) FROM player_knowledge WHERE user_id=$1`, b); n != bKnowsOthers {
		t.Fatalf("other user's knowledge: %d, want %d (only rows about the purged person removed)", n, bKnowsOthers)
	}
	if n := env.count(t, `SELECT count(*) FROM player_stats WHERE user_id=$1`, b); n != 1 {
		t.Fatal("other user's stats must stay")
	}
	if env.onBoard(t, a) || !env.onBoard(t, b) {
		t.Fatal("leaderboard must drop the purged user only")
	}
	// even after a rebuild from Postgres (Redis flushed) the person doesn't reappear
	env.eng.Board.Reset(env.ctx, env.tenant.ID)
	if env.onBoard(t, a) || !env.onBoard(t, b) {
		t.Fatal("rebuilt leaderboard must not contain the purged user")
	}
}

// TestCleanupInactive: only deactivated accounts with last activity > 4 weeks ago (plus opt-out leftovers).
func TestCleanupInactive(t *testing.T) {
	env := newTrainerEnv(t, 8)
	old, recent, active, optedOut, keep := env.users[0], env.users[1], env.users[2], env.users[3], env.users[4]
	for _, u := range []uuid.UUID{old, recent, active, optedOut, keep} {
		env.seedGameData(t, u)
	}
	now := time.Now()
	set := func(sql string, args ...any) {
		if _, err := env.d.Sys.Exec(env.ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	set(`UPDATE users SET account_enabled=false, last_active_at=$2 WHERE id=$1`, old, now.Add(-40*24*time.Hour))
	set(`UPDATE users SET account_enabled=false, last_active_at=$2 WHERE id=$1`, recent, now.Add(-10*24*time.Hour))
	set(`UPDATE users SET last_active_at=$2 WHERE id=$1`, active, now.Add(-90*24*time.Hour)) // active, just away for a long time
	set(`UPDATE users SET user_opt_out=true WHERE id=$1`, optedOut)

	users, rows, err := env.eng.CleanupInactive(env.ctx, env.tenant.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if users != 2 || rows == 0 {
		t.Fatalf("purged %d users / %d rows, want 2 users", users, rows)
	}
	for _, u := range []uuid.UUID{old, optedOut} {
		if n := env.count(t, userDataSQL, u); n != 0 {
			t.Fatalf("user %s still has %d rows", u, n)
		}
	}
	for _, u := range []uuid.UUID{recent, active, keep} {
		if n := env.count(t, `SELECT count(*) FROM player_stats WHERE user_id=$1`, u); n != 1 {
			t.Fatalf("user %s lost data", u)
		}
	}
	if env.onBoard(t, old) || !env.onBoard(t, keep) {
		t.Fatal("leaderboard not cleaned up")
	}
	// second run: nothing left to do; the users row stays
	if users, _, err := env.eng.CleanupInactive(env.ctx, env.tenant.ID, now); err != nil || users != 0 {
		t.Fatalf("second run purged %d (err %v)", users, err)
	}
	if n := env.count(t, `SELECT count(*) FROM users WHERE id=$1`, old); n != 1 {
		t.Fatal("user row must stay")
	}
	// boundary: 29 days old is deleted on the next run
	set(`UPDATE users SET last_active_at=$2 WHERE id=$1`, recent, now.Add(-29*24*time.Hour))
	if users, _, err := env.eng.CleanupInactive(env.ctx, env.tenant.ID, now); err != nil || users != 1 {
		t.Fatalf("threshold run purged %d (err %v)", users, err)
	}
}

// TestCleanupAnswers: answers older than 30 days are deleted, old point entries aggregated per reason –
// the points total stays the same, new entries stay untouched.
func TestCleanupAnswers(t *testing.T) {
	env := newTrainerEnv(t, 12)
	user := env.users[0]
	env.play(t, user, 9)
	sumSQL := `SELECT coalesce(sum(points),0) FROM points_ledger WHERE user_id=$1`
	before := env.count(t, sumSQL, user)
	if _, err := env.d.Sys.Exec(env.ctx, `UPDATE question_instances SET issued_at=issued_at-interval '40 days',
		answered_at=answered_at-interval '40 days' WHERE user_id=$1`, user); err != nil {
		t.Fatal(err)
	}
	if _, err := env.d.Sys.Exec(env.ctx, `UPDATE points_ledger SET created_at=created_at-interval '40 days' WHERE user_id=$1`, user); err != nil {
		t.Fatal(err)
	}
	env.play(t, user, 2) // fresh: stays
	recent := env.count(t, `SELECT count(*) FROM question_instances WHERE user_id=$1 AND issued_at > now()-interval '1 day'`, user)
	total := env.count(t, sumSQL, user)

	inst, _, err := env.eng.CleanupAnswers(env.ctx, env.tenant.ID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if inst != 9 {
		t.Errorf("gelöschte Instanzen = %d, erwartet 9", inst)
	}
	if n := env.count(t, `SELECT count(*) FROM question_instances WHERE user_id=$1`, user); n != recent {
		t.Errorf("verbliebene Instanzen = %d, erwartet %d", n, recent)
	}
	if got := env.count(t, sumSQL, user); got != total {
		t.Errorf("Punktesumme %d → %d (vorher alt %d)", total, got, before)
	}
	if n := env.count(t, `SELECT count(*) FROM (SELECT reason FROM points_ledger WHERE user_id=$1 AND created_at < now()-interval '30 days'
		GROUP BY reason HAVING count(*) > 1) x`, user); n != 0 {
		t.Errorf("%d Gründe mit mehreren alten Einträgen", n)
	}
	// second run: nothing left to do
	if inst, ledger, err := env.eng.CleanupAnswers(env.ctx, env.tenant.ID, time.Now()); err != nil || inst != 0 || ledger != 0 {
		t.Errorf("zweiter Lauf: %d/%d %v", inst, ledger, err)
	}
}
