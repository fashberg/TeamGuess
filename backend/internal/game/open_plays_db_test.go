package game_test

import (
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

// Warm-up phase of own questions: 20 % of the players who logged in within 4 weeks (creator, employees, guests and
// inactive accounts not counted), at least 1 play.
func TestOpenPlaysRequiredFollowsActivePlayers(t *testing.T) {
	env := newTrainerEnv(t, 12)
	creator := env.users[0]
	required := func() int {
		t.Helper()
		var n int
		if err := env.d.InTenant(env.ctx, env.tenant.ID, func(tx pgx.Tx) error {
			var err error
			n, err = store.OpenPlaysRequired(env.ctx, tx, creator)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if err := env.d.InTenant(env.ctx, env.tenant.ID, func(tx pgx.Tx) error { _, err := tx.Exec(env.ctx, sql, args...); return err }); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE users SET last_active_at = NULL`)
	if n := required(); n != 1 {
		t.Fatalf("nobody active: %d, want 1", n)
	}
	// creator + 11 others active → 11 × 20 % = 2.2 → 3
	exec(`UPDATE users SET last_active_at = now() - interval '3 days'`)
	if n := required(); n != 3 {
		t.Fatalf("11 active: %d, want 3", n)
	}
	// 6 of them last logged in 5 weeks ago, 1 is an employee → 4 active → 1
	exec(`UPDATE users SET last_active_at = now() - interval '35 days' WHERE id = ANY($1)`, env.users[1:7])
	exec(`UPDATE users SET role = 'employee' WHERE id = $1`, env.users[7])
	if n := required(); n != 1 {
		t.Fatalf("4 active: %d, want 1", n)
	}
}
