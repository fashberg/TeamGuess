package game_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/store"
)

// seedBotAnswers creates n answered questions: all correct, difficulty 4, exact cadence, 400 ms, without display confirmation.
func (env *trainerEnv) seedBotAnswers(t *testing.T, user uuid.UUID, n int, start time.Time) {
	t.Helper()
	if err := env.d.InTenant(env.ctx, env.tenant.ID, func(tx pgx.Tx) error {
		for i := 0; i < n; i++ {
			at := start.Add(time.Duration(i) * 2 * time.Second)
			if _, err := tx.Exec(env.ctx, `INSERT INTO question_instances (tenant_id, user_id, kind, template, payload, correct_index,
				difficulty, issued_at, answered_at, chosen_index, result, points, score_ms, ack_missing)
				VALUES ($1,$2,'auto','face','{}',0,4,$3,$4,0,'correct',10,400,true)`,
				env.tenant.ID, user, at, at.Add(400*time.Millisecond)); err != nil {
				return err
			}
		}
		if err := store.AddPoints(env.ctx, tx, env.tenant.ID, user, 500, "answer"); err != nil {
			return err
		}
		_, err := tx.Exec(env.ctx, `INSERT INTO player_stats (user_id, tenant_id, points) VALUES ($1,$2,500)
			ON CONFLICT (user_id) DO UPDATE SET points = player_stats.points + 500`, user, env.tenant.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	env.eng.Board.Reset(env.ctx, env.tenant.ID)
}

func TestDetectBots(t *testing.T) {
	env := newTrainerEnv(t, 6)
	bot, human := env.users[0], env.users[1]
	now := time.Now()
	env.seedBotAnswers(t, bot, 60, now.Add(-2*time.Hour))
	// old answers (outside 7 days) don't count
	env.seedBotAnswers(t, human, 60, now.Add(-8*24*time.Hour))
	env.play(t, human, 3) // real points via engine/leaderboard

	// build leaderboard beforehand: bot is on it
	if !env.onBoard(t, bot) {
		t.Fatal("Bot sollte vor der Erkennung in der Rangliste stehen")
	}

	rep, err := env.eng.DetectBots(env.ctx, env.tenant.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Players != 1 || rep.Flags != 4 || rep.Hidden != 1 {
		t.Fatalf("report %+v", rep)
	}
	if n := env.count(t, `SELECT count(*) FROM player_flags WHERE user_id=$1 AND resolved_at IS NULL`, bot); n != 4 {
		t.Fatalf("offene Flags %d", n)
	}
	if n := env.count(t, `SELECT count(*) FROM users WHERE id=$1 AND leaderboard_hidden`, bot); n != 1 {
		t.Fatal("Bot nicht ausgeblendet")
	}
	if env.onBoard(t, bot) {
		t.Fatal("Bot steht noch in der Rangliste")
	}
	// New points don't bring him back (Board.Add checks the hidden set)
	env.eng.Board.Add(env.ctx, env.tenant, bot, 50)
	if env.onBoard(t, bot) {
		t.Fatal("Board.Add hat ausgeblendete Person wieder aufgenommen")
	}
	// Rebuild from Postgres without hidden people
	env.eng.Board.Reset(env.ctx, env.tenant.ID)
	if env.onBoard(t, bot) || !env.onBoard(t, human) {
		t.Fatal("Neuaufbau: falsche Rangliste")
	}
	if err := env.d.InTenant(env.ctx, env.tenant.ID, func(tx pgx.Tx) error {
		pts, err := store.PointsSince(env.ctx, tx, now.Add(-time.Hour))
		if err != nil {
			return err
		}
		if _, ok := pts[bot]; ok {
			t.Error("PointsSince enthält ausgeblendete Person")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Second run: no duplicates, metrics updated
	rep, err = env.eng.DetectBots(env.ctx, env.tenant.ID, now)
	if err != nil || rep.Flags != 0 || rep.Hidden != 0 {
		t.Fatalf("zweiter Lauf %+v err %v", rep, err)
	}
	if n := env.count(t, `SELECT count(*) FROM player_flags WHERE user_id=$1`, bot); n != 4 {
		t.Fatalf("Duplikate: %d", n)
	}

	// Admin resolves all flags and unhides → next run (same data) creates nothing new
	if err := env.d.InTenant(env.ctx, env.tenant.ID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(env.ctx, `UPDATE player_flags SET resolved_at=now() WHERE user_id=$1`, bot); err != nil {
			return err
		}
		return store.SetLeaderboardHidden(env.ctx, tx, bot, false)
	}); err != nil {
		t.Fatal(err)
	}
	env.eng.Board.SetHidden(env.ctx, env.tenant.ID, false, bot)
	rep, err = env.eng.DetectBots(env.ctx, env.tenant.ID, now)
	if err != nil || rep.Flags != 0 || rep.Hidden != 0 {
		t.Fatalf("nach Erledigung %+v err %v", rep, err)
	}
	if !env.onBoard(t, bot) {
		t.Fatal("wieder eingeblendet, aber nicht in der Rangliste")
	}

	// Opt-out/deletion removes the flags
	if _, err := env.eng.PurgeGameData(env.ctx, env.tenant.ID, bot); err != nil {
		t.Fatal(err)
	}
	if n := env.count(t, `SELECT count(*) FROM player_flags WHERE user_id=$1`, bot); n != 0 {
		t.Fatalf("Flags nach Purge: %d", n)
	}
	_ = game.BotWindow
}
