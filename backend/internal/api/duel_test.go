package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/store"
)

// duelEnv: a company tenant with enough varied players for duel questions; timers off (deadlines are resolved
// lazily by the requests).
type duelEnv struct {
	*manualEnv
	tn      store.Tenant
	ids     []uuid.UUID
	cookies map[uuid.UUID]*http.Cookie
}

func newDuelEnv(t *testing.T) *duelEnv {
	e := newManualEnv(t)
	e.s.Engine.DuelTimersOff = true
	ctx := context.Background()
	tn := e.tenant(store.TenantActive, false)
	de := &duelEnv{manualEnv: e, tn: tn, cookies: map[uuid.UUID]*http.Cookie{}}
	depts := []string{"Sales", "R&D", "HR", "Finance"}
	titles := []string{"Dev", "Lead", "Analyst", "Designer", "Manager", "Consultant", "Recruiter", "Tester"}
	surnames := []string{"Albers", "Brandt", "Claasen", "Dietz", "Ebert", "Fuchs", "Gruber", "Hahn"}
	for i, n := range []string{"Anna", "Ben", "Carla", "Dirk", "Eva", "Finn", "Greta", "Hugo"} {
		id := e.sdUser(tn, n, store.RolePlayer, 100)
		if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
			return store.SaveProfile(ctx, tx, tn.ID, id, store.Profile{GivenName: n, Surname: surnames[i], JobTitle: titles[i],
				Departments: []string{depts[i%len(depts)]}, Location: []string{"Köln", "Berlin", "Hamburg"}[i%3]})
		}); err != nil {
			t.Fatal(err)
		}
		de.ids = append(de.ids, id)
		de.cookies[id] = e.sessionFor(tn, id, store.RolePlayer).cookies[0]
	}
	e.s.Engine.InvalidateDirectory(tn.ID)
	return de
}

func (de *duelEnv) req(method, path string, user uuid.UUID, body any) mtResp {
	de.t.Helper()
	return de.do(method, path, body, de.cookies[user])
}

func (de *duelEnv) exec(sql string, args ...any) {
	de.t.Helper()
	if _, err := de.s.DB.Sys.Exec(context.Background(), sql, args...); err != nil {
		de.t.Fatal(err)
	}
}

func (de *duelEnv) duelRow(id string) store.Duel {
	de.t.Helper()
	var d store.Duel
	if err := de.s.DB.InTenant(context.Background(), de.tn.ID, func(tx pgx.Tx) error {
		var err error
		d, err = store.GetDuel(context.Background(), tx, uuid.MustParse(id), false)
		return err
	}); err != nil {
		de.t.Fatal(err)
	}
	return d
}

func (de *duelEnv) points(user uuid.UUID) int {
	return de.count(`SELECT coalesce((SELECT points FROM player_stats WHERE user_id=$1), 0)`, user)
}

func duelOf(t *testing.T, r mtResp) map[string]any {
	t.Helper()
	if r.code != 200 {
		t.Fatalf("status %d: %v", r.code, r.body)
	}
	d, _ := r.body["duel"].(map[string]any)
	if d == nil {
		t.Fatalf("no duel: %v", r.body)
	}
	return d
}

// startDuel: a and b join the list, a challenges b; returns the duel id.
func (de *duelEnv) startDuel(a, b uuid.UUID) string {
	de.t.Helper()
	for _, u := range []uuid.UUID{a, b} {
		if r := de.req("POST", "/api/duel/queue", u, nil); r.code != 200 || r.body["queue"].(map[string]any)["joined"] != true {
			de.t.Fatalf("join: %d %v", r.code, r.body)
		}
	}
	d := duelOf(de.t, de.req("POST", "/api/duel/challenge", a, map[string]any{"userId": b}))
	if d["status"] != "pending" || d["phase"] != "ready" || d["readyDeadline"] == nil {
		de.t.Fatalf("new duel: %v", d)
	}
	return d["id"].(string)
}

// TestDuelFlow: waiting list → challenge → ready → answers → reveal → timeout → … → finished with the winner's bonus;
// questions never involve the duelists; nothing is deducted; media only for participants.
func TestDuelFlow(t *testing.T) {
	de := newDuelEnv(t)
	a, b, c := de.ids[0], de.ids[1], de.ids[2]
	startA, startB := de.points(a), de.points(b)

	r := de.req("GET", "/api/duel", a, nil)
	if r.code != 200 || r.body["duel"] != nil || r.body["serverNow"] == nil || r.body["queue"].(map[string]any)["joined"] != false {
		t.Fatalf("initial state: %d %v", r.code, r.body)
	}
	if r := de.req("POST", "/api/duel/challenge", a, map[string]any{"userId": b}); r.code != 409 || r.body["error"] != "duel_unavailable" {
		t.Fatalf("challenge without list: %d %v", r.code, r.body)
	}
	// B has a profile photo: the waiting list and the duel show it as a URL A may load
	photoKey := de.tn.ID.String() + "/photos/" + b.String() + ".jpg"
	if err := de.s.Storage.Put(context.Background(), photoKey, []byte("jpeg"), "image/jpeg"); err != nil {
		t.Fatal(err)
	}
	de.exec(`UPDATE users SET photo_key=$2 WHERE id=$1`, b, photoKey)
	de.req("POST", "/api/duel/queue", a, nil)
	de.req("POST", "/api/duel/queue", b, nil)
	r = de.req("GET", "/api/duel", a, nil)
	players := r.body["queue"].(map[string]any)["players"].([]any)
	if len(players) != 1 || players[0].(map[string]any)["userId"] != b.String() || players[0].(map[string]any)["name"] != "Ben Brandt" ||
		players[0].(map[string]any)["photo"] != "/api/media/"+photoKey || players[0].(map[string]any)["level"] == nil {
		t.Fatalf("waiting list of A: %v", players)
	}
	if w := de.rawReq("GET", "/api/media/"+photoKey, "", "", nil, de.cookies[a]); w.Code != 200 {
		t.Fatalf("A can't load B's photo: %d", w.Code)
	}
	if r := de.req("DELETE", "/api/duel/queue", b, nil); r.code != 200 || r.body["queue"].(map[string]any)["joined"] != false {
		t.Fatalf("leave: %d %v", r.code, r.body)
	}
	if r := de.req("POST", "/api/duel/challenge", a, map[string]any{"userId": b}); r.code != 409 {
		t.Fatalf("challenge after leaving: %d %v", r.code, r.body)
	}
	id := de.startDuel(a, b)
	d := de.duelRow(id)
	if len(d.Questions) != game.DuelQuestions {
		t.Fatalf("%d questions", len(d.Questions))
	}
	for _, q := range d.Questions {
		raw, _ := json.Marshal(q)
		for _, x := range []uuid.UUID{a, b} {
			if q.Subject != nil && *q.Subject == x {
				t.Fatalf("duelist as subject: %s", raw)
			}
			for _, o := range q.Options {
				if o.Ref != nil && *o.Ref == x {
					t.Fatalf("duelist as option: %s", raw)
				}
			}
		}
	}
	// both left the list; C can't challenge them
	de.req("POST", "/api/duel/queue", c, nil)
	if r := de.req("POST", "/api/duel/challenge", c, map[string]any{"userId": a}); r.code != 409 || r.body["error"] != "duel_unavailable" {
		t.Fatalf("challenge a duelist: %d %v", r.code, r.body)
	}
	if r := de.req("GET", "/api/duel", c, nil); len(r.body["queue"].(map[string]any)["players"].([]any)) != 0 {
		t.Fatalf("duelists still listed: %v", r.body)
	}
	// B sees the same duel from the other side; A sees B's name and photo, A has no photo (null)
	db := duelOf(t, de.req("GET", "/api/duel", b, nil))
	if db["me"].(map[string]any)["userId"] != b.String() || db["opponent"].(map[string]any)["userId"] != a.String() ||
		db["opponent"].(map[string]any)["photo"] != nil || db["me"].(map[string]any)["photo"] != "/api/media/"+photoKey {
		t.Fatalf("B's view: %v", db)
	}
	if op := duelOf(t, de.req("GET", "/api/duel", a, nil))["opponent"].(map[string]any); op["name"] != "Ben Brandt" ||
		op["photo"] != "/api/media/"+photoKey {
		t.Fatalf("A's opponent: %v", op)
	}

	d1 := duelOf(t, de.req("POST", "/api/duel/"+id+"/ready", a, nil))
	if d1["me"].(map[string]any)["ready"] != true || d1["status"] != "pending" {
		t.Fatalf("A ready: %v", d1)
	}
	d1 = duelOf(t, de.req("POST", "/api/duel/"+id+"/ready", b, nil))
	if d1["status"] != "running" || d1["phase"] != "countdown" || d1["question"] != nil || d1["deadline"] == nil {
		t.Fatalf("both ready: %v", d1)
	}
	if r := de.req("POST", "/api/duel/"+id+"/answer", a, map[string]any{"index": 0, "choice": 0}); r.code != 409 || r.body["error"] != "duel_closed" {
		t.Fatalf("answer in the countdown: %d %v", r.code, r.body)
	}

	begin := func() map[string]any { // the current question starts now
		t.Helper()
		de.exec(`UPDATE duels SET starts_at=now()-interval '1 second', deadline=now()+interval '29 seconds' WHERE id=$1`, id)
		dd := duelOf(t, de.req("GET", "/api/duel", a, nil))
		if dd["phase"] != "question" || dd["question"] == nil {
			t.Fatalf("question phase: %v", dd)
		}
		return dd
	}
	endReveal := func() {
		de.exec(`UPDATE duels SET reveal_until=now()-interval '10 milliseconds' WHERE id=$1`, id)
	}
	correct := func(idx int) int { return de.duelRow(id).Questions[idx].Correct }

	// round 1: A right, B wrong
	q := begin()["question"].(map[string]any)
	if q["textDe"] == "" || len(q["options"].([]any)) < 2 {
		t.Fatalf("question: %v", q)
	}
	if _, leaks := q["correct"]; leaks {
		t.Fatal("correct index sent before the reveal")
	}
	r = de.req("POST", "/api/duel/"+id+"/answer", a, map[string]any{"index": 0, "choice": correct(0)})
	da := duelOf(t, r)
	if da["myChoice"] != float64(correct(0)) || da["answered"].(map[string]any)["me"] != true || len(da["rounds"].([]any)) != 0 {
		t.Fatalf("after A's answer: %v", da)
	}
	db = duelOf(t, de.req("GET", "/api/duel", b, nil))
	if db["answered"].(map[string]any)["opponent"] != true || db["myChoice"] != nil || db["opponent"].(map[string]any)["points"] != float64(0) {
		t.Fatalf("B sees A answered (without what): %v", db)
	}
	if r := de.req("POST", "/api/duel/"+id+"/answer", a, map[string]any{"index": 0, "choice": 1}); r.code != 409 || r.body["error"] != "duel_already_answered" {
		t.Fatalf("second answer: %d %v", r.code, r.body)
	}
	db = duelOf(t, de.req("POST", "/api/duel/"+id+"/answer", b, map[string]any{"index": 0, "choice": (correct(0) + 1) % 2}))
	rounds := db["rounds"].([]any)
	if db["phase"] != "reveal" || db["revealUntil"] == nil || len(rounds) != 1 {
		t.Fatalf("reveal: %v", db)
	}
	r0 := rounds[0].(map[string]any)
	if r0["correctIndex"] != float64(correct(0)) || r0["me"].(map[string]any)["correct"] != false ||
		r0["opponent"].(map[string]any)["correct"] != true || r0["opponent"].(map[string]any)["points"].(float64) < 1 {
		t.Fatalf("round 1 for B: %v", r0)
	}
	if de.points(a) <= startA || de.points(b) != startB {
		t.Fatalf("points after round 1: A %d→%d, B %d→%d", startA, de.points(a), startB, de.points(b))
	}

	// media: participants only, started questions only
	if r := de.req("GET", "/api/duel/"+id+"/media/0/1", c, nil); r.code != 404 {
		t.Fatalf("media for a stranger: %d", r.code)
	}
	if r := de.req("GET", "/api/duel/"+id+"/media/3/1", a, nil); r.code != 404 {
		t.Fatalf("media of a future question: %d", r.code)
	}

	// "ready" during the reveal: one player waits, both → the next question starts right away
	if r := duelOf(t, de.req("POST", "/api/duel/"+id+"/ready", a, nil)); r["phase"] != "reveal" || r["me"].(map[string]any)["ready"] != true ||
		r["opponent"].(map[string]any)["ready"] != false {
		t.Fatalf("A ready for the next question: %v", r)
	}
	if r := duelOf(t, de.req("POST", "/api/duel/"+id+"/ready", b, nil)); r["phase"] != "question" || r["index"] != float64(1) {
		t.Fatalf("both ready → next question: %v", r)
	}

	// round 2: nobody answers → timeout
	begin()
	de.exec(`UPDATE duels SET deadline=now()-interval '2 seconds' WHERE id=$1`, id)
	da = duelOf(t, de.req("GET", "/api/duel", a, nil))
	rounds = da["rounds"].([]any)
	if da["phase"] != "reveal" || len(rounds) != 2 || rounds[1].(map[string]any)["me"].(map[string]any)["timedOut"] != true ||
		rounds[1].(map[string]any)["opponent"].(map[string]any)["timedOut"] != true {
		t.Fatalf("timeout round: %v", da)
	}
	if r := de.req("POST", "/api/duel/"+id+"/answer", a, map[string]any{"index": 1, "choice": 0}); r.code != 409 {
		t.Fatalf("answer after the deadline: %d %v", r.code, r.body)
	}

	// rounds 3–5: A right, B wrong
	for idx := 2; idx < game.DuelQuestions; idx++ {
		endReveal()
		if dd := begin(); dd["index"] != float64(idx) {
			t.Fatalf("index %v, want %d", dd["index"], idx)
		}
		de.req("POST", "/api/duel/"+id+"/answer", a, map[string]any{"index": idx, "choice": correct(idx)})
		de.req("POST", "/api/duel/"+id+"/answer", b, map[string]any{"index": idx, "choice": (correct(idx) + 1) % 2})
	}
	da = duelOf(t, de.req("GET", "/api/duel", a, nil))
	if da["status"] != "finished" || da["phase"] != "done" || da["winner"] != a.String() || da["bonus"] != float64(game.DuelWinBonus) ||
		len(da["rounds"].([]any)) != game.DuelQuestions || da["me"].(map[string]any)["correct"] != float64(4) {
		t.Fatalf("finished: %v", da)
	}
	if n := de.count(`SELECT count(*) FROM points_ledger WHERE user_id=$1 AND reason='duel_win' AND points=$2`, a, game.DuelWinBonus); n != 1 {
		t.Fatalf("win bonus entries: %d", n)
	}
	if n := de.count(`SELECT count(*) FROM points_ledger WHERE user_id=$1 AND reason='duel'`, a); n != 4 {
		t.Fatalf("duel point entries: %d", n)
	}
	if de.points(b) != startB {
		t.Fatalf("loser lost points: %d → %d", startB, de.points(b))
	}
	if n := de.count(`SELECT count(*) FROM question_instances WHERE user_id = ANY($1)`, []uuid.UUID{a, b}); n != 0 {
		t.Fatalf("duel created question instances: %d", n)
	}
	h := de.req("GET", "/api/duel/history", b, nil)
	if rows := h.body["duels"].([]any); h.code != 200 || len(rows) != 1 || rows[0].(map[string]any)["result"] != "lost" ||
		rows[0].(map[string]any)["opponentCorrect"] != float64(4) {
		t.Fatalf("history: %d %v", h.code, h.body)
	}
	// 1:1 leaderboard: A won the only duel, B played it
	lb := de.req("GET", "/api/leaderboard/duels?period=week", b, nil)
	if lb.code != 200 {
		t.Fatalf("duel board: %d %v", lb.code, lb.body)
	}
	board := map[string]map[string]any{}
	for _, r := range lb.body["rows"].([]any) {
		row := r.(map[string]any)
		board[row["userId"].(string)] = row
	}
	if ra, rb := board[a.String()], board[b.String()]; ra == nil || rb == nil || ra["wins"] != float64(1) || ra["played"] != float64(1) ||
		ra["rank"] != float64(1) || rb["wins"] != float64(0) || rb["played"] != float64(1) || rb["rank"] != float64(2) ||
		lb.body["me"].(map[string]any)["userId"] != b.String() {
		t.Fatalf("duel board: %v", lb.body)
	}
	// joining again hides the ended duel
	if r := de.req("POST", "/api/duel/queue", a, nil); r.body["duel"] != nil || r.body["queue"].(map[string]any)["joined"] != true {
		t.Fatalf("rejoin: %v", r.body)
	}

	// privacy: purging A's game data removes the duel (B's history too)
	if err := de.s.DB.InTenant(context.Background(), de.tn.ID, func(tx pgx.Tx) error {
		_, err := store.PurgeGameData(context.Background(), tx, a)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if n := de.count(`SELECT count(*) FROM duels WHERE player_a=$1 OR player_b=$1`, a); n != 0 {
		t.Fatalf("duels after purge: %d", n)
	}
	if n := de.count(`SELECT count(*) FROM duel_results WHERE player_a=$1 OR player_b=$1`, a); n != 0 {
		t.Fatalf("duel results after purge: %d", n)
	}
	if n := de.count(`SELECT count(*) FROM duel_queue WHERE user_id=$1`, a); n != 0 {
		t.Fatalf("queue after purge: %d", n)
	}
}

// TestDuelReadyTimeoutAndForfeit: ready timeout cancels (the ready player goes back to the list), cancelling a pending
// duel puts the opponent back, leaving a running duel is a forfeit (the opponent gets the bonus).
func TestDuelReadyTimeoutAndForfeit(t *testing.T) {
	de := newDuelEnv(t)
	a, b := de.ids[3], de.ids[4]

	id := de.startDuel(a, b)
	de.req("POST", "/api/duel/"+id+"/ready", a, nil)
	de.exec(`UPDATE duels SET ready_deadline=now()-interval '1 second' WHERE id=$1`, id)
	de.s.Engine.DuelTick(context.Background(), de.tn.ID, uuid.MustParse(id)) // the timer path resolves it too
	if st := de.duelRow(id).Status; st != store.DuelCancelled {
		t.Fatalf("tick after the ready deadline: %s", st)
	}
	r := de.req("GET", "/api/duel", b, nil)
	if d := duelOf(t, r); d["status"] != "cancelled" || d["phase"] != "done" || r.body["queue"].(map[string]any)["joined"] != false {
		t.Fatalf("B after the timeout: %v", r.body)
	}
	if r := de.req("GET", "/api/duel", a, nil); r.body["queue"].(map[string]any)["joined"] != true || r.body["duel"] != nil {
		t.Fatalf("A (was ready) back on the list: %v", r.body)
	}
	if r := de.req("POST", "/api/duel/"+id+"/ready", b, nil); r.code != 409 || r.body["error"] != "duel_closed" {
		t.Fatalf("ready after cancel: %d %v", r.code, r.body)
	}

	// pending cancel by B: A goes back to the list
	id = de.startDuel(a, b)
	d := duelOf(t, de.req("POST", "/api/duel/"+id+"/cancel", b, nil))
	if d["status"] != "cancelled" || d["cancelledBy"] != b.String() {
		t.Fatalf("cancel: %v", d)
	}
	if r := de.req("GET", "/api/duel", a, nil); r.body["queue"].(map[string]any)["joined"] != true {
		t.Fatalf("A back on the list after B's cancel: %v", r.body)
	}

	// forfeit in a running duel
	id = de.startDuel(a, b)
	if r := de.req("POST", "/api/duel/"+id+"/ready", de.ids[5], nil); r.code != 404 {
		t.Fatalf("stranger ready: %d", r.code)
	}
	de.req("POST", "/api/duel/"+id+"/ready", a, nil)
	de.req("POST", "/api/duel/"+id+"/ready", b, nil)
	de.exec(`UPDATE duels SET starts_at=now()-interval '1 second', deadline=now()+interval '29 seconds' WHERE id=$1`, id)
	correct := de.duelRow(id).Questions[0].Correct
	de.req("POST", "/api/duel/"+id+"/answer", b, map[string]any{"index": 0, "choice": correct})
	startA, startB := de.points(a), de.points(b)
	d = duelOf(t, de.req("POST", "/api/duel/"+id+"/cancel", a, nil))
	if d["status"] != "finished" || d["forfeitBy"] != a.String() || d["winner"] != b.String() || len(d["rounds"].([]any)) != 1 {
		t.Fatalf("forfeit: %v", d)
	}
	gain := de.points(b) - startB
	if gain <= game.DuelWinBonus || de.points(a) != startA {
		t.Fatalf("forfeit points: B +%d, A %d → %d", gain, startA, de.points(a))
	}
	if r := de.req("POST", "/api/duel/"+id+"/cancel", a, nil); r.code != 200 || duelOf(t, r)["forfeitBy"] != a.String() {
		t.Fatalf("cancel twice: %d %v", r.code, r.body)
	}
}

// TestDuelQueueHint: every change of the waiting list (join, leave, expiry, match) sends a type-only duel_queue
// event to the whole tenant; heartbeats don't. The list itself stays filtered per viewer.
func TestDuelQueueHint(t *testing.T) {
	de := newDuelEnv(t)
	a, b, c := de.ids[5], de.ids[6], de.ids[7]
	ctx := context.Background()
	sub := de.s.RDB.Subscribe(ctx, "rt:t:"+de.tn.ID.String())
	defer sub.Close()
	if _, err := sub.Receive(ctx); err != nil { // subscription confirmed
		t.Fatal(err)
	}
	ch := sub.Channel()
	expect := func(what string, want bool) {
		t.Helper()
		select {
		case m := <-ch:
			if !want {
				t.Fatalf("%s: unexpected event %s", what, m.Payload)
			}
			var ev map[string]any
			_ = json.Unmarshal([]byte(m.Payload), &ev)
			if ev["type"] != "duel_queue" || ev["data"] != nil {
				t.Fatalf("%s: event %s", what, m.Payload)
			}
		case <-time.After(300 * time.Millisecond):
			if want {
				t.Fatalf("%s: no duel_queue event", what)
			}
		}
	}
	de.req("POST", "/api/duel/queue", a, nil)
	expect("join", true)
	de.req("POST", "/api/duel/queue", a, nil)
	expect("heartbeat", false)
	de.req("POST", "/api/duel/queue", b, nil)
	expect("join B", true)
	if r := de.req("GET", "/api/duel", c, nil); len(r.body["queue"].(map[string]any)["players"].([]any)) != 2 {
		t.Fatalf("C sees both waiting: %v", r.body)
	}
	if r := de.req("GET", "/api/duel", a, nil); len(r.body["queue"].(map[string]any)["players"].([]any)) != 1 {
		t.Fatalf("A doesn't see herself: %v", r.body)
	}
	de.req("DELETE", "/api/duel/queue", b, nil)
	expect("leave", true)
	de.exec(`UPDATE duel_queue SET last_seen=now()-interval '1 minute' WHERE user_id=$1`, a)
	if r := de.req("GET", "/api/duel", c, nil); len(r.body["queue"].(map[string]any)["players"].([]any)) != 0 {
		t.Fatalf("stale entry listed: %v", r.body)
	}
	expect("expiry", true)
	de.req("GET", "/api/duel", c, nil)
	expect("nothing expired", false)
	de.startDuel(a, b)
	for i := 0; i < 3; i++ { // join A, join B, match
		expect("start", true)
	}
}

// TestDuelLeaveMatch: POST /api/duel/{id}/leave marks that a player left the duel page – participants only,
// idempotent, a realtime push to the opponent only, not a forfeit (a running duel goes on); acting again in the
// running duel clears the mark; leaving the result screen shows up in the opponent's finished duel.
func TestDuelLeaveMatch(t *testing.T) {
	de := newDuelEnv(t)
	a, b, c := de.ids[0], de.ids[1], de.ids[2]
	ctx := context.Background()

	id := de.startDuel(a, b)
	de.req("POST", "/api/duel/"+id+"/ready", a, nil)
	de.req("POST", "/api/duel/"+id+"/ready", b, nil)
	de.exec(`UPDATE duels SET starts_at=now()-interval '1 second', deadline=now()+interval '29 seconds' WHERE id=$1`, id)

	if r := de.req("POST", "/api/duel/"+id+"/leave", c, nil); r.code != 404 {
		t.Fatalf("stranger leave: %d %v", r.code, r.body)
	}
	if r := de.req("POST", "/api/duel/not-a-uuid/leave", a, nil); r.code != 404 {
		t.Fatalf("bad id: %d", r.code)
	}

	subscribe := func(user uuid.UUID) <-chan string {
		sub := de.s.RDB.Subscribe(ctx, "rt:u:"+user.String())
		t.Cleanup(func() { _ = sub.Close() })
		if _, err := sub.Receive(ctx); err != nil {
			t.Fatal(err)
		}
		out := make(chan string, 16)
		go func() {
			for m := range sub.Channel() {
				out <- m.Payload
			}
		}()
		return out
	}
	evA, evB := subscribe(a), subscribe(b)
	duelEvent := func(ch <-chan string, what string) map[string]any {
		t.Helper()
		select {
		case p := <-ch:
			var ev struct {
				Type string         `json:"type"`
				Data map[string]any `json:"data"`
			}
			_ = json.Unmarshal([]byte(p), &ev)
			if ev.Type != "duel" {
				t.Fatalf("%s: event %s", what, p)
			}
			return ev.Data
		case <-time.After(500 * time.Millisecond):
			t.Fatalf("%s: no duel event", what)
		}
		return nil
	}
	noEvent := func(ch <-chan string, what string) {
		t.Helper()
		select {
		case p := <-ch:
			t.Fatalf("%s: unexpected event %s", what, p)
		case <-time.After(300 * time.Millisecond):
		}
	}

	// A leaves the running duel: not a forfeit, B is told
	d := duelOf(t, de.req("POST", "/api/duel/"+id+"/leave", a, nil))
	if d["status"] != "running" || d["meLeft"] != true || d["opponentLeft"] != false || d["forfeitBy"] != nil || d["winner"] != nil {
		t.Fatalf("A after leaving: %v", d)
	}
	if ev := duelEvent(evB, "push to B"); ev["opponentLeft"] != true || ev["meLeft"] != false || ev["status"] != "running" {
		t.Fatalf("push to B: %v", ev)
	}
	noEvent(evA, "no push to the leaver")
	row := de.duelRow(id)
	if row.LeftA == nil || row.LeftB != nil || row.Status != store.DuelRunning || row.ForfeitBy != nil {
		t.Fatalf("row after leave: %+v", row)
	}
	if d := duelOf(t, de.req("GET", "/api/duel", b, nil)); d["opponentLeft"] != true || d["meLeft"] != false {
		t.Fatalf("B's view: %v", d)
	}

	// idempotent: the first time counts, no second push
	first := *row.LeftA
	if d := duelOf(t, de.req("POST", "/api/duel/"+id+"/leave", a, nil)); d["meLeft"] != true || d["status"] != "running" {
		t.Fatalf("leave twice: %v", d)
	}
	noEvent(evB, "second leave")
	if row := de.duelRow(id); row.LeftA == nil || !row.LeftA.Equal(first) {
		t.Fatalf("left_a changed: %v → %v", first, row.LeftA)
	}

	// A comes back and answers: the mark is cleared
	de.req("POST", "/api/duel/"+id+"/answer", a, map[string]any{"index": 0, "choice": 0})
	if d := duelOf(t, de.req("GET", "/api/duel", b, nil)); d["opponentLeft"] != false {
		t.Fatalf("B after A answered again: %v", d)
	}
	if row := de.duelRow(id); row.LeftA != nil {
		t.Fatalf("left_a after answering: %v", row.LeftA)
	}

	// finished duel (B gives up): B leaves the result screen → A's result shows it, no forfeit change
	duelOf(t, de.req("POST", "/api/duel/"+id+"/cancel", b, nil))
	d = duelOf(t, de.req("POST", "/api/duel/"+id+"/leave", b, nil))
	if d["status"] != "finished" || d["meLeft"] != true || d["forfeitBy"] != b.String() || d["winner"] != a.String() {
		t.Fatalf("B leaves the result: %v", d)
	}
	// A also got the pushes of the answer and the forfeit (delivered asynchronously): wait for the one with the mark
	for ev := duelEvent(evA, "push to A"); ev["opponentLeft"] != true; ev = duelEvent(evA, "push to A") {
		if ev["meLeft"] != false {
			t.Fatalf("push to A: %v", ev)
		}
	}
	if d := duelOf(t, de.req("GET", "/api/duel", a, nil)); d["opponentLeft"] != true || d["status"] != "finished" {
		t.Fatalf("A's result: %v", d)
	}
}
