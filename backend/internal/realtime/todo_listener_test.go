package realtime

import (
	"context"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/config"
	"github.com/teamguess/backend/internal/db"
)

func staffClient(t, u uuid.UUID, a Audience) *client {
	c := newClient(u, t, "")
	c.audience = a
	return c
}

// ToStaffLocal reaches staff of the tenant and super admins only – never players or other tenants' staff.
func TestToStaffLocal(t *testing.T) {
	h := NewHub(nil, nil)
	ten, other := uuid.New(), uuid.New()
	staff, player := staffClient(ten, uuid.New(), AudienceStaff), staffClient(ten, uuid.New(), AudiencePlayer)
	foreign, super := staffClient(other, uuid.New(), AudienceStaff), staffClient(other, uuid.New(), AudiencePlatform)
	for _, c := range []*client{staff, player, foreign, super} {
		h.register(c)
	}
	h.ToStaffLocal(ten, Event{Type: TodoEvent})
	if len(staff.send) != 1 || len(super.send) != 1 || len(player.send) != 0 || len(foreign.send) != 0 {
		t.Fatalf("staff=%d super=%d player=%d foreign=%d", len(staff.send), len(super.send), len(player.send), len(foreign.send))
	}
}

// Notifications of one tenant within the window are merged; different tenants fire separately.
func TestTodoDebouncer(t *testing.T) {
	var n atomic.Int32
	d := newTodoDebouncer(50*time.Millisecond, func(uuid.UUID) { n.Add(1) })
	a, b := uuid.New(), uuid.New()
	for range 5 {
		d.add(a)
	}
	d.add(b)
	time.Sleep(150 * time.Millisecond)
	if n.Load() != 2 {
		t.Fatalf("fired %d, want 2", n.Load())
	}
	d.add(a) // after the window: fires again
	time.Sleep(150 * time.Millisecond)
	if n.Load() != 3 {
		t.Fatalf("fired %d, want 3", n.Load())
	}
}

// TestTodoTriggers: the triggers of migration 00038 notify on entering/leaving counted states only, and the
// listener forwards them to the tenant's staff (local DB, otherwise skip).
func TestTodoTriggers(t *testing.T) {
	if os.Getenv("SKIP_DB_TESTS") != "" {
		t.Skip("SKIP_DB_TESTS set")
	}
	cfg := config.Load()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabaseApp)
	if err != nil {
		t.Skipf("no database: %v", err)
	}
	t.Cleanup(d.Close)
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	slug := "rt-" + uuid.NewString()[:8]
	var ten, user uuid.UUID
	if err := d.Sys.QueryRow(ctx, `INSERT INTO tenants (name, slug) VALUES ($1, $1) RETURNING id`, slug).Scan(&ten); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Sys.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, ten) })
	if err := d.Sys.QueryRow(ctx, `INSERT INTO users (tenant_id, email, display_name, role) VALUES ($1, $2, 'Rt', 'player') RETURNING id`,
		ten, slug+"@example.com").Scan(&user); err != nil {
		t.Fatal(err)
	}

	h := NewHub(nil, nil)
	staff := staffClient(ten, uuid.New(), AudienceStaff)
	h.register(staff)
	go h.ListenTodos(ctx, func(ctx context.Context) (*pgx.Conn, error) {
		return pgx.ConnectConfig(ctx, d.Sys.Config().ConnConfig.Copy())
	})
	// wait until the listener is subscribed
	deadline := time.Now().Add(5 * time.Second)
	for {
		var n int
		_ = d.Sys.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE query = 'LISTEN admin_todo'`).Scan(&n)
		if n > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	expect := func(what string, want bool) {
		t.Helper()
		timeout := time.After(1500 * time.Millisecond)
	next:
		select {
		case b := <-staff.send:
			if strings.Contains(string(b), `"type":"online"`) { // presence broadcast of the test connection – not a to-do event
				goto next
			}
			if !want {
				t.Fatalf("%s: unexpected event %s", what, b)
			}
			if !strings.Contains(string(b), TodoEvent) || !strings.Contains(string(b), ten.String()) {
				t.Fatalf("%s: event %s", what, b)
			}
		case <-timeout:
			if want {
				t.Fatalf("%s: no event", what)
			}
		}
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := d.Sys.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}

	// anomalies: new open flag → event; details update → none; resolve → event
	var flag uuid.UUID
	if err := d.Sys.QueryRow(ctx, `INSERT INTO player_flags (tenant_id, user_id, rule) VALUES ($1,$2,'perfect_streak') RETURNING id`,
		ten, user).Scan(&flag); err != nil {
		t.Fatal(err)
	}
	expect("flag insert", true)
	exec(`UPDATE player_flags SET details='{"x":1}' WHERE id=$1`, flag)
	expect("flag details", false)
	exec(`UPDATE player_flags SET resolved_at=now() WHERE id=$1`, flag)
	expect("flag resolve", true)

	// moderation: active question → none; review → event; ai_quota pending ↔ review stays counted → none
	var q uuid.UUID
	if err := d.Sys.QueryRow(ctx, `INSERT INTO questions (tenant_id, creator_id, category, target, source_lang, text_de, options, status)
		VALUES ($1,$2,'personal','person','de','Frage?','[]','active') RETURNING id`, ten, user).Scan(&q); err != nil {
		t.Fatal(err)
	}
	expect("active question", false)
	exec(`UPDATE questions SET status='review' WHERE id=$1`, q)
	expect("to review", true)
	exec(`UPDATE questions SET status='pending', status_reason='ai_quota' WHERE id=$1`, q)
	expect("review → ai_quota", false)
	exec(`UPDATE questions SET status='rejected', status_reason=NULL WHERE id=$1`, q)
	expect("rejected", true)
	exec(`DELETE FROM questions WHERE id=$1`, q)
	expect("delete rejected", false)

	// family moderation queue (00042): pending person/relation, dispute, soft delete of a person with a queued relation
	var p1, p2, rel uuid.UUID
	if err := d.Sys.QueryRow(ctx, `INSERT INTO family_persons (tenant_id, given_name, created_by) VALUES ($1,'Klaus',$2) RETURNING id`,
		ten, user).Scan(&p1); err != nil {
		t.Fatal(err)
	}
	expect("person not pending", false)
	if err := d.Sys.QueryRow(ctx, `INSERT INTO family_persons (tenant_id, given_name, created_by, mod_pending) VALUES ($1,'Jana',$2,true) RETURNING id`,
		ten, user).Scan(&p2); err != nil {
		t.Fatal(err)
	}
	expect("pending person", true)
	exec(`UPDATE family_persons SET residence='Köln' WHERE id=$1`, p2)
	expect("person edit", false)
	exec(`UPDATE family_persons SET mod_pending=false WHERE id=$1`, p2)
	expect("person approved", true)
	if err := d.Sys.QueryRow(ctx, `INSERT INTO family_relations (tenant_id, kind, a_id, b_id, created_by, mod_pending) VALUES ($1,'parent',$2,$3,$4,true) RETURNING id`,
		ten, p1, p2, user).Scan(&rel); err != nil {
		t.Fatal(err)
	}
	expect("pending relation", true)
	exec(`UPDATE family_relations SET disputed_by=$2, disputed_at=now() WHERE id=$1`, rel, user)
	expect("pending → disputed (still queued)", false)
	exec(`UPDATE family_persons SET deleted_at=now() WHERE id=$1`, p1)
	expect("person with queued relation deleted", true)
	exec(`UPDATE family_persons SET deleted_at=NULL WHERE id=$1`, p1)
	expect("person restored", true)
	exec(`UPDATE family_relations SET mod_pending=false, disputed_by=NULL, confirmed_at=now() WHERE id=$1`, rel)
	expect("relation approved", true)
	exec(`UPDATE family_persons SET deleted_at=now() WHERE id=$1`, p1)
	expect("person without queued relation deleted", false)
}
