package game_test

import (
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/game"
)

// Rolling window ("3 questions per 2 hours"): blocked once 3 are served, reset = oldest in the window + 2 h;
// once the oldest question has left the window, the next one is served again.
func TestDailyLimitRollingWindow(t *testing.T) {
	env := newTrainerEnv(t, 8)
	user := env.users[0]
	tn := env.tenant
	limit, hours := 3, 2
	tn.Settings.DailyQuestionLimit, tn.Settings.DailyLimitHours = &limit, &hours

	for i := 0; i < limit; i++ {
		q, err := env.eng.Next(env.ctx, tn, user)
		if err != nil {
			t.Fatalf("question %d: %v", i, err)
		}
		if _, err := env.eng.Answer(env.ctx, tn, user, q.ID, nil); err != nil { // skip
			t.Fatal(err)
		}
		// spread the issue times: 90, 60, 30 minutes ago
		env.exec(t, `UPDATE question_instances SET issued_at = now() - make_interval(mins => $2) WHERE id=$1`, q.ID, 90-30*i)
	}
	_, err := env.eng.Next(env.ctx, tn, user)
	var dl game.DailyLimitError
	if !errors.As(err, &dl) {
		t.Fatalf("limit error expected, got %v", err)
	}
	u := dl.Usage
	if u.Used != 3 || u.Limit != 3 || u.Hours != 2 || u.ResetAt == nil {
		t.Fatalf("usage %+v", u)
	}
	// oldest question 90 min ago → free again in ~30 min
	if left := time.Until(*u.ResetAt); left < 29*time.Minute || left > 31*time.Minute {
		t.Fatalf("reset in %v, want ~30m", left)
	}
	// oldest question leaves the window → playable again
	env.exec(t, `UPDATE question_instances SET issued_at = now() - interval '3 hours'
		WHERE id = (SELECT id FROM question_instances WHERE user_id=$1 ORDER BY issued_at LIMIT 1)`, user)
	if _, err := env.eng.Next(env.ctx, tn, user); err != nil {
		t.Fatalf("after the window: %v", err)
	}
}

// Calendar day: reset at the next local midnight of the tenant.
func TestDailyLimitCalendarDayReset(t *testing.T) {
	env := newTrainerEnv(t, 8)
	user := env.users[0]
	tn := env.tenant
	limit := 1
	tn.Settings.DailyQuestionLimit = &limit
	q, err := env.eng.Next(env.ctx, tn, user)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.eng.Answer(env.ctx, tn, user, q.ID, nil); err != nil {
		t.Fatal(err)
	}
	var u game.DailyUsage
	if err := env.d.InTenant(env.ctx, tn.ID, func(tx pgx.Tx) error {
		var err error
		u, err = env.eng.DailyUsage(env.ctx, tx, tn, user)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if !u.Reached() || u.Hours != 0 || u.ResetAt == nil {
		t.Fatalf("usage %+v", u)
	}
	local := u.ResetAt.In(tn.Location())
	if local.Hour() != 0 || local.Minute() != 0 || !u.ResetAt.After(time.Now()) || time.Until(*u.ResetAt) > 25*time.Hour {
		t.Fatalf("reset %v is not the next local midnight", local)
	}
}
