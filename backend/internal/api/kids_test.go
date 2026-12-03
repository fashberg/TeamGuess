package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/seed"
	"github.com/teamguess/backend/internal/store"
)

// kidsEnv: a family tenant with the demo family; the three demo logins (Sabine, Markus, Thomas) with sessions.
type kidsEnv struct {
	*manualEnv
	tn      store.Tenant
	ids     map[string]uuid.UUID
	cookies map[string]*http.Cookie
}

func newKidsEnv(t *testing.T) *kidsEnv {
	e := newManualEnv(t)
	e.s.Engine.DuelTimersOff = true
	tn := e.familyTenant(plans.Basic, false)
	if _, err := seed.GenerateDemoFamily(context.Background(), e.s.DB, e.s.Storage, tn); err != nil {
		t.Fatal(err)
	}
	ke := &kidsEnv{manualEnv: e, tn: tn, ids: map[string]uuid.UUID{}, cookies: map[string]*http.Cookie{}}
	rows, err := e.s.DB.Sys.Query(context.Background(), `SELECT u.id, fp.given_name FROM users u
		JOIN family_persons fp ON fp.user_id = u.id WHERE u.tenant_id=$1`, tn.ID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id uuid.UUID
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			t.Fatal(err)
		}
		ke.ids[name] = id
		ke.cookies[name] = e.sessionFor(tn, id, store.RolePlayer).cookies[0]
	}
	rows.Close()
	if len(ke.ids) != 3 {
		t.Fatalf("demo logins: %v", ke.ids)
	}
	e.s.Engine.InvalidateDirectory(tn.ID)
	return ke
}

func (ke *kidsEnv) exec(sql string, args ...any) {
	ke.t.Helper()
	if _, err := ke.s.DB.Sys.Exec(context.Background(), sql, args...); err != nil {
		ke.t.Fatal(err)
	}
	ke.s.Engine.InvalidateKids(ke.tn.ID)
}

// setBirth sets the birth date of the person linked to name: "YYYY-MM-DD" or "YYYY".
func (ke *kidsEnv) setBirth(name, birth string) {
	ke.t.Helper()
	if len(birth) == 4 {
		ke.exec(`UPDATE family_persons SET birth_date=NULL, birth_year=$2::int, birth_month=NULL, birth_day=NULL WHERE user_id=$1`,
			ke.ids[name], birth)
		return
	}
	ke.exec(`UPDATE family_persons SET birth_date=$2::date, birth_year=NULL, birth_month=NULL, birth_day=NULL WHERE user_id=$1`,
		ke.ids[name], birth)
}

func (ke *kidsEnv) req(method, path, name string, body any) mtResp {
	ke.t.Helper()
	return ke.do(method, path, body, ke.cookies[name])
}

// book credits points like game points in the player's current score mode.
func (ke *kidsEnv) book(user uuid.UUID, points int) {
	ke.t.Helper()
	if err := ke.s.DB.InTenant(context.Background(), ke.tn.ID, func(tx pgx.Tx) error {
		_, _, err := game.BookPoints(context.Background(), tx, ke.tn.ID, user, points, "test")
		return err
	}); err != nil {
		ke.t.Fatal(err)
	}
	ke.s.Board.Add(context.Background(), ke.tn, user, points)
}

func (ke *kidsEnv) statsPoints(name string) int {
	ke.t.Helper()
	return ke.count(`SELECT coalesce((SELECT points FROM player_stats WHERE user_id=$1), 0)`, ke.ids[name])
}

// boardScore: the player's points on the leaderboard of a period as Markus sees it (0 = not listed).
func (ke *kidsEnv) boardScore(period string, user uuid.UUID) float64 {
	ke.t.Helper()
	lb := ke.req("GET", "/api/leaderboard?period="+period, "Markus", nil)
	if lb.code != 200 {
		ke.t.Fatalf("leaderboard: %d %v", lb.code, lb.body)
	}
	for _, x := range lb.body["rows"].([]any) {
		if row := x.(map[string]any); row["userId"] == user.String() {
			return row["points"].(float64)
		}
	}
	return 0
}

func settingsBody(kids bool, extra ...map[string]any) map[string]any {
	b := map[string]any{"locale": "auto", "theme": "dark", "notifications": true, "audio": "all", "kidsMode": kids}
	for _, x := range extra {
		for k, v := range x {
			b[k] = v
		}
	}
	return b
}

func kidsMe(t *testing.T, r mtResp) map[string]any {
	t.Helper()
	km, ok := r.body["kidsMode"].(map[string]any)
	if r.code != 200 || !ok {
		t.Fatalf("me: %d %v", r.code, r.body["kidsMode"])
	}
	return km
}

// TestKidsModeSettings: eligibility (under 14 by the birth date, year-only dates count from 31 December), the switch
// in /me and the settings, no-op resends, kids flags in leaderboard/profile, the answer clock of 120 s with no time
// penalty and no wrong-answer deduction, the two scores (switching off with confirmation, on again), the merge at
// 14 (idempotent), company tenants.
func TestKidsModeSettings(t *testing.T) {
	ke := newKidsEnv(t)
	now := time.Now()
	ke.setBirth("Sabine", now.AddDate(-10, 0, 0).Format("2006-01-02"))  // 10 years old
	ke.setBirth("Thomas", now.AddDate(-14, 0, 0).Format("2006"))        // year-only: latest day 31 Dec → still 13
	ke.setBirth("Markus", now.AddDate(-14, 0, -1).Format("2006-01-02")) // turned 14 yesterday

	if km := kidsMe(t, ke.req("GET", "/api/me", "Sabine", nil)); km["enabled"] != false || km["eligible"] != true || km["active"] != false {
		t.Fatalf("Sabine before: %v", km)
	}
	if km := kidsMe(t, ke.req("GET", "/api/me", "Thomas", nil)); km["eligible"] != true {
		t.Fatalf("Thomas (year-only, 13 until 31 Dec): %v", km)
	}
	if km := kidsMe(t, ke.req("GET", "/api/me", "Markus", nil)); km["eligible"] != false {
		t.Fatalf("Markus (14): %v", km)
	}
	if r := ke.req("PUT", "/api/settings", "Markus", settingsBody(true)); r.code != 400 || r.body["error"] != "kids_mode_unavailable" {
		t.Fatalf("Markus switches on: %d %v", r.code, r.body)
	}
	// unchanged false → no forfeit check
	if r := ke.req("PUT", "/api/settings", "Markus", settingsBody(false)); r.code != 200 || r.body["kidsMode"] != false {
		t.Fatalf("Markus saves settings: %d %v", r.code, r.body)
	}
	// Sabine has a normal score of 500 before kids mode
	sabine := ke.ids["Sabine"]
	ke.book(sabine, 500)
	if pts := ke.statsPoints("Sabine"); pts != 500 {
		t.Fatalf("normal score: %d", pts)
	}
	r := ke.req("PUT", "/api/settings", "Sabine", settingsBody(true))
	if r.code != 200 || r.body["kidsMode"] != true || r.body["theme"] != "dark" {
		t.Fatalf("Sabine switches on: %d %v", r.code, r.body)
	}
	if r := ke.req("GET", "/api/settings", "Sabine", nil); r.code != 200 || r.body["kidsMode"] != true {
		t.Fatalf("GET settings: %d %v", r.code, r.body)
	}
	me := ke.req("GET", "/api/me", "Sabine", nil)
	if km := kidsMe(t, me); km["enabled"] != true || km["active"] != true || me.body["settings"].(map[string]any)["kidsMode"] != true {
		t.Fatalf("Sabine after: %v / %v", km, me.body["settings"])
	}
	if pts := me.body["stats"].(map[string]any)["points"]; pts != float64(0) { // the kids score counts now
		t.Fatalf("kids score at the start: %v", pts)
	}
	if v := ke.boardScore("all", sabine); v != 0 {
		t.Fatalf("all-time board still shows the normal score: %v", v)
	}
	if r := ke.req("PUT", "/api/settings", "Sabine", settingsBody(true, map[string]any{"theme": "light"})); r.code != 200 || r.body["kidsMode"] != true {
		t.Fatalf("resend: %d %v", r.code, r.body)
	}

	// normal game: the question is served with 120 s
	q := ke.req("GET", "/api/game/next", "Sabine", nil)
	if q.code != 200 {
		t.Fatalf("next: %d %v", q.code, q.body)
	}
	if q.body["answerSeconds"] != float64(120) || q.body["kids"] != true || q.body["remainingMs"].(float64) <= 60000 {
		t.Fatalf("kids question: %v", q.body)
	}
	qid := q.body["id"].(string)
	if n := ke.count(`SELECT count(*) FROM question_instances WHERE id=$1 AND answer_ttl_ms=120000`, qid); n != 1 {
		t.Fatal("answer_ttl_ms not stored")
	}
	// 90 s later the question is still open (no abandoned-question timeout) and reloads with the remaining time
	ke.exec(`UPDATE question_instances SET issued_at=now()-interval '90 seconds', shown_at=now()-interval '89 seconds' WHERE id=$1`, qid)
	var open store.Instance
	if err := ke.s.DB.InTenant(context.Background(), ke.tn.ID, func(tx pgx.Tx) error {
		var err error
		open, err = store.GetOpenInstance(context.Background(), tx, sabine, false, time.Now())
		return err
	}); err != nil || open.ID.String() != qid {
		t.Fatalf("open instance after 90 s: %v %v", open.ID, err)
	}
	if n, err := ke.s.Engine.RunLifecycle(context.Background(), ke.tn.ID); err != nil || n.TimedOut != 0 {
		t.Fatalf("lifecycle timed out a kids question after 90 s: %+v %v", n, err)
	}
	correct := ke.count(`SELECT correct_index FROM question_instances WHERE id=$1`, qid)
	a := ke.req("POST", "/api/game/answer", "Sabine", map[string]any{"id": qid, "choice": correct})
	if a.code != 200 || a.body["correct"] != true || a.body["timedOut"] != false || a.body["speedBonus"].(float64) != 0 {
		t.Fatalf("slow kids answer: %d %v", a.code, a.body)
	}

	// wrong answer from level 3 with points: no deduction in kids mode
	ke.exec(`UPDATE player_stats SET xp=400, level=3 WHERE user_id=$1`, sabine)
	ins := func(user uuid.UUID, ttl *int) string {
		t.Helper()
		var id uuid.UUID
		if err := ke.s.DB.InTenant(context.Background(), ke.tn.ID, func(tx pgx.Tx) error {
			var err error
			id, err = store.InsertInstance(context.Background(), tx, store.NewInstance{TenantID: ke.tn.ID, UserID: user, Kind: "personalized",
				Payload: store.StoredPayload{InstancePayload: store.InstancePayload{Kind: "personalized", TextDe: "Wer?",
					Options: []store.PayloadOption{{De: "A"}, {De: "B"}, {De: "C"}, {De: "D"}}}}, CorrectIndex: 0, Difficulty: 1,
				AnswerTTLMs: ttl})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return id.String()
	}
	kidsTTL := 120000
	w := ke.req("POST", "/api/game/answer", "Sabine", map[string]any{"id": ins(sabine, &kidsTTL), "choice": 2})
	if w.code != 200 || w.body["correct"] != false || w.body["penalty"] != float64(0) || w.body["firstPenalty"] != false {
		t.Fatalf("kids wrong answer: %d %v", w.code, w.body)
	}
	w = ke.req("POST", "/api/game/answer", "Sabine", map[string]any{"id": ins(sabine, &kidsTTL), "choice": -1})
	if w.code != 200 || w.body["timedOut"] != true || w.body["penalty"] != float64(0) {
		t.Fatalf("kids timeout: %d %v", w.code, w.body)
	}
	// the kids clock ends at 120 s (+ network grace): later answers are timeouts
	late := ins(sabine, &kidsTTL)
	ke.exec(`UPDATE question_instances SET issued_at=now()-interval '126 seconds' WHERE id=$1`, late)
	if w := ke.req("POST", "/api/game/answer", "Sabine", map[string]any{"id": late, "choice": 0}); w.code != 200 || w.body["timedOut"] != true {
		t.Fatalf("kids answer after 126 s: %d %v", w.code, w.body)
	}
	// … whereas a normal instance of an adult at level 3 is deducted
	thomas := ke.ids["Thomas"]
	ke.exec(`INSERT INTO player_stats (user_id, tenant_id, xp, level, points) VALUES ($1,$2,400,3,1000)
		ON CONFLICT (user_id) DO UPDATE SET xp=400, level=3, points=1000`, thomas, ke.tn.ID)
	if w := ke.req("POST", "/api/game/answer", "Thomas", map[string]any{"id": ins(thomas, nil), "choice": 2}); w.code != 200 ||
		w.body["penalty"].(float64) <= 0 {
		t.Fatalf("adult wrong answer: %d %v", w.code, w.body)
	}

	// teddy flags: leaderboard row, own row, public profile, family person
	lb := ke.req("GET", "/api/leaderboard?period=all", "Markus", nil)
	found := false
	for _, x := range lb.body["rows"].([]any) {
		row := x.(map[string]any)
		if row["userId"] == sabine.String() {
			found = row["kids"] == true
		} else if row["kids"] != nil {
			t.Fatalf("kids flag on %v", row)
		}
	}
	if !found {
		t.Fatalf("leaderboard without Sabine's teddy: %v", lb.body)
	}
	if lb := ke.req("GET", "/api/leaderboard?period=all", "Sabine", nil); lb.body["me"].(map[string]any)["kids"] != true {
		t.Fatalf("own row: %v", lb.body["me"])
	}
	if p := ke.req("GET", "/api/people/"+sabine.String(), "Markus", nil); p.code != 200 || p.body["user"].(map[string]any)["kids"] != true {
		t.Fatalf("profile: %d %v", p.code, p.body)
	}
	if p := ke.req("GET", "/api/people/"+ke.ids["Markus"].String(), "Sabine", nil); p.body["user"].(map[string]any)["kids"] != nil {
		t.Fatalf("adult profile with teddy: %v", p.body)
	}

	// two scores: the kids score counts, the normal score stays untouched by kids play
	kidsScore := ke.statsPoints("Sabine")
	xp := ke.count(`SELECT xp FROM player_stats WHERE user_id=$1`, sabine)
	if kidsScore <= 0 || ke.count(`SELECT parked_points FROM player_stats WHERE user_id=$1`, sabine) != 500 {
		t.Fatalf("scores: kids %d", kidsScore)
	}
	if n := ke.count(`SELECT count(*) FROM points_ledger WHERE user_id=$1 AND kids`, sabine); n == 0 {
		t.Fatal("kids play booked without the kids flag")
	}
	if v := ke.boardScore("all", sabine); v != float64(kidsScore) {
		t.Fatalf("board %v, kids score %d", v, kidsScore)
	}
	// switching off needs a confirmation: 409 with the kids score
	off := ke.req("PUT", "/api/settings", "Sabine", settingsBody(false))
	if off.code != 409 || off.body["error"] != "kids_mode_forfeit_required" || off.body["points"] != float64(kidsScore) {
		t.Fatalf("off without confirmation: %d %v", off.code, off.body)
	}
	if km := kidsMe(t, ke.req("GET", "/api/me", "Sabine", nil)); km["active"] != true {
		t.Fatalf("still on after 409: %v", km)
	}
	ledger := ke.count(`SELECT count(*) FROM points_ledger WHERE user_id=$1`, sabine)
	off = ke.req("PUT", "/api/settings", "Sabine", settingsBody(false, map[string]any{"forfeitPoints": true}))
	if off.code != 200 || off.body["kidsMode"] != false {
		t.Fatalf("off with confirmation: %d %v", off.code, off.body)
	}
	if pts := ke.statsPoints("Sabine"); pts != 500 {
		t.Fatalf("normal score after switching off: %d", pts)
	}
	if x := ke.count(`SELECT xp FROM player_stats WHERE user_id=$1`, sabine); x != xp {
		t.Fatalf("xp changed: %d → %d", xp, x)
	}
	if n := ke.count(`SELECT count(*) FROM points_ledger WHERE user_id=$1`, sabine); n != ledger {
		t.Fatalf("ledger rows deleted: %d → %d", ledger, n)
	}
	if v := ke.boardScore("all", sabine); v != 500 {
		t.Fatalf("all-time board after switching off: %v", v)
	}
	if v := ke.boardScore("week", sabine); v != 500 {
		t.Fatalf("week board after switching off: %v", v)
	}
	// on again: the kids points are back
	if r := ke.req("PUT", "/api/settings", "Sabine", settingsBody(true)); r.code != 200 {
		t.Fatalf("on again: %d %v", r.code, r.body)
	}
	if pts := ke.statsPoints("Sabine"); pts != kidsScore {
		t.Fatalf("kids score after switching on again: %d, want %d", pts, kidsScore)
	}
	if v := ke.boardScore("week", sabine); v != float64(kidsScore) {
		t.Fatalf("week board in kids mode: %v", v)
	}
	// no birth date any more: not eligible → the normal score counts again (no merge), the stored switch stays and
	// resending it is a no-op
	ke.exec(`UPDATE family_persons SET birth_date=NULL, birth_year=NULL WHERE user_id=$1`, sabine)
	me = ke.req("GET", "/api/me", "Sabine", nil)
	if km := kidsMe(t, me); km["enabled"] != true || km["active"] != false || me.body["stats"].(map[string]any)["points"] != float64(500) {
		t.Fatalf("without birth date: %v %v", km, me.body["stats"])
	}
	if r := ke.req("PUT", "/api/settings", "Sabine", settingsBody(true)); r.code != 200 || r.body["kidsMode"] != false {
		t.Fatalf("stale resend: %d %v", r.code, r.body)
	}

	// 14th birthday: the kids score is merged into the normal score, the switch goes off (lazily on /me)
	if r := ke.req("PUT", "/api/settings", "Thomas", settingsBody(true)); r.code != 200 || r.body["kidsMode"] != true {
		t.Fatalf("Thomas switches on: %d %v", r.code, r.body)
	}
	normal := ke.count(`SELECT parked_points FROM player_stats WHERE user_id=$1`, thomas)
	ke.book(thomas, 70) // kids points
	if pts := ke.statsPoints("Thomas"); pts != 70 {
		t.Fatalf("Thomas' kids score: %d", pts)
	}
	ke.setBirth("Thomas", now.AddDate(-15, 0, 0).Format("2006"))
	me = ke.req("GET", "/api/me", "Thomas", nil)
	if km := kidsMe(t, me); km["enabled"] != false || km["eligible"] != false || km["active"] != false || km["endedAt14"] != true {
		t.Fatalf("Thomas at 14: %v", km)
	}
	if pts := me.body["stats"].(map[string]any)["points"]; pts != float64(normal+70) {
		t.Fatalf("merged score %v, want %d", pts, normal+70)
	}
	if n := ke.count(`SELECT count(*) FROM points_ledger WHERE user_id=$1 AND kids`, thomas); n != 0 {
		t.Fatalf("kids ledger rows after the merge: %d", n)
	}
	if n := ke.count(`SELECT count(*) FROM user_settings WHERE user_id=$1 AND NOT kids_mode AND kids_mode_ended_at IS NOT NULL`, thomas); n != 1 {
		t.Fatal("switch not ended by the 14 rule")
	}
	if v := ke.boardScore("all", thomas); v != float64(normal+70) {
		t.Fatalf("board after the merge: %v", v)
	}
	// idempotent: the daily job changes nothing
	if n, err := ke.s.Engine.RunKidsSync(context.Background(), ke.tn); err != nil || n != 0 {
		t.Fatalf("kids sync after the merge: %d %v", n, err)
	}
	if pts := ke.statsPoints("Thomas"); pts != normal+70 {
		t.Fatalf("score after the second sync: %d", pts)
	}
	if r := ke.req("PUT", "/api/settings", "Thomas", settingsBody(false)); r.code != 200 {
		t.Fatalf("settings after 14: %d %v", r.code, r.body)
	}

	// company tenant: unavailable, no kidsMode in /me
	ct := ke.tenant(store.TenantActive, false)
	cu := ke.user(ct, "kid-"+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)
	cc := ke.sessionFor(ct, cu, store.RolePlayer).cookies[0]
	if r := ke.do("PUT", "/api/settings", settingsBody(true), cc); r.code != 400 || r.body["error"] != "kids_mode_unavailable" {
		t.Fatalf("company: %d %v", r.code, r.body)
	}
	if r := ke.do("GET", "/api/me", nil, cc); r.code != 200 || r.body["kidsMode"] != nil {
		t.Fatalf("company me: %d %v", r.code, r.body["kidsMode"])
	}
}

// TestKidsModeDuel: a duel with a kid runs on the 60 s clock; the kid scores with factor ≥ ×1, the adult on the
// normal curve stretched to 60 s; kids flags in the waiting list, the duel sides and the 1:1 leaderboard.
func TestKidsModeDuel(t *testing.T) {
	ke := newKidsEnv(t)
	ke.setBirth("Sabine", time.Now().AddDate(-9, 0, 0).Format("2006-01-02"))
	if r := ke.req("PUT", "/api/settings", "Sabine", settingsBody(true)); r.code != 200 {
		t.Fatalf("kids on: %d %v", r.code, r.body)
	}
	sabine, markus := ke.ids["Sabine"], ke.ids["Markus"]
	ke.req("POST", "/api/duel/queue", "Sabine", nil)
	r := ke.req("POST", "/api/duel/queue", "Markus", nil)
	players := r.body["queue"].(map[string]any)["players"].([]any)
	if len(players) != 1 || players[0].(map[string]any)["userId"] != sabine.String() || players[0].(map[string]any)["kids"] != true {
		t.Fatalf("waiting list: %v", players)
	}
	r = ke.req("POST", "/api/duel/challenge", "Markus", map[string]any{"userId": sabine})
	if r.code != 200 {
		t.Fatalf("challenge: %d %v", r.code, r.body)
	}
	d := r.body["duel"].(map[string]any)
	id := d["id"].(string)
	if d["questionSeconds"] != float64(60) || d["opponent"].(map[string]any)["kids"] != true || d["me"].(map[string]any)["kids"] != nil {
		t.Fatalf("Markus' view: %v", d)
	}
	ke.req("POST", "/api/duel/"+id+"/ready", "Markus", nil)
	ds := ke.req("POST", "/api/duel/"+id+"/ready", "Sabine", nil).body["duel"].(map[string]any)
	if ds["me"].(map[string]any)["kids"] != true || ds["status"] != "running" {
		t.Fatalf("Sabine's view: %v", ds)
	}
	var row store.Duel
	load := func() {
		t.Helper()
		if err := ke.s.DB.InTenant(context.Background(), ke.tn.ID, func(tx pgx.Tx) error {
			var err error
			row, err = store.GetDuel(context.Background(), tx, uuid.MustParse(id), false)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	load()
	if row.Deadline.Sub(*row.StartsAt) != game.KidsDuelQuestionTime || !row.KidsB || row.KidsA {
		t.Fatalf("duel clock: %v, kids %v/%v", row.Deadline.Sub(*row.StartsAt), row.KidsA, row.KidsB)
	}
	// both answer right after 40 s
	ke.exec(`UPDATE duels SET starts_at=now()-interval '40 seconds', deadline=now()+interval '20 seconds' WHERE id=$1`, id)
	q := row.Questions[0]
	for _, n := range []string{"Sabine", "Markus"} {
		if r := ke.req("POST", "/api/duel/"+id+"/answer", n, map[string]any{"index": 0, "choice": q.Correct}); r.code != 200 {
			t.Fatalf("answer %s: %d %v", n, r.code, r.body)
		}
	}
	pts := map[uuid.UUID][2]int{}
	rows, err := ke.s.DB.Sys.Query(context.Background(), `SELECT user_id, points, elapsed_ms FROM duel_answers WHERE duel_id=$1`, id)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var u uuid.UUID
		var p, ms int
		if err := rows.Scan(&u, &p, &ms); err != nil {
			t.Fatal(err)
		}
		pts[u] = [2]int{p, ms}
	}
	rows.Close()
	el := func(u uuid.UUID) time.Duration { return time.Duration(pts[u][1]) * time.Millisecond }
	if want := game.DuelPointsFor(q.Difficulty, q.PointsFactor, el(sabine), game.KidsDuelQuestionTime, true); pts[sabine][0] != want {
		t.Fatalf("kid points %d, want %d", pts[sabine][0], want)
	}
	if want := game.DuelPointsFor(q.Difficulty, q.PointsFactor, el(markus), game.KidsDuelQuestionTime, false); pts[markus][0] != want {
		t.Fatalf("adult points %d, want %d", pts[markus][0], want)
	}
	if pts[sabine][0] <= pts[markus][0] || el(markus) < 39*time.Second {
		t.Fatalf("kid %v vs adult %v", pts[sabine], pts[markus])
	}
	// Markus forfeits → finished; the 1:1 leaderboard shows Sabine's teddy
	ke.req("POST", "/api/duel/"+id+"/cancel", "Markus", nil)
	lb := ke.req("GET", "/api/leaderboard/duels?period=week", "Markus", nil)
	seen := false
	for _, x := range lb.body["rows"].([]any) {
		row := x.(map[string]any)
		switch row["userId"] {
		case sabine.String():
			seen = row["kids"] == true
		case markus.String():
			if row["kids"] != nil {
				t.Fatalf("adult with teddy: %v", row)
			}
		}
	}
	if !seen {
		t.Fatalf("duel board: %v", lb.body)
	}
}

// TestKidsModeOnJoin: a player under 14 who claims their family person starts in kids mode; adults don't.
func TestKidsModeOnJoin(t *testing.T) {
	ke := newKidsEnv(t)
	now := time.Now()
	claim := func(name string, birth time.Time) {
		t.Helper()
		var pid uuid.UUID
		if err := ke.s.DB.Sys.QueryRow(context.Background(), `SELECT id FROM family_persons WHERE user_id=$1`, ke.ids[name]).Scan(&pid); err != nil {
			t.Fatal(err)
		}
		ke.exec(`UPDATE family_persons SET user_id=NULL, birth_date=$2::date, birth_year=NULL, birth_month=NULL, birth_day=NULL WHERE id=$1`,
			pid, birth.Format("2006-01-02"))
		ke.s.Engine.InvalidateDirectory(ke.tn.ID)
		if r := ke.req("POST", "/api/family/persons/"+pid.String()+"/claim", name, nil); r.code != 200 {
			t.Fatalf("claim %s: %d %v", name, r.code, r.body)
		}
	}
	claim("Sabine", now.AddDate(-10, 0, 0))
	if km := kidsMe(t, ke.req("GET", "/api/me", "Sabine", nil)); km["enabled"] != true || km["active"] != true {
		t.Fatalf("child after claim: %v", km)
	}
	claim("Markus", now.AddDate(-30, 0, 0))
	if km := kidsMe(t, ke.req("GET", "/api/me", "Markus", nil)); km["enabled"] != false || km["active"] != false {
		t.Fatalf("adult after claim: %v", km)
	}
}

// TestKidsSkinOnJoin: a child who starts in kids mode on join gets the kids skin as their choice – never over an
// explicit choice, not for adults, and not when the tenant's allowed-skins list excludes it.
func TestKidsSkinOnJoin(t *testing.T) {
	ke := newKidsEnv(t)
	child := time.Now().AddDate(-10, 0, 0)
	claim := func(name string, birth time.Time) {
		t.Helper()
		var pid uuid.UUID
		if err := ke.s.DB.Sys.QueryRow(context.Background(), `SELECT id FROM family_persons WHERE user_id=$1`, ke.ids[name]).Scan(&pid); err != nil {
			t.Fatal(err)
		}
		ke.exec(`UPDATE family_persons SET user_id=NULL, birth_date=$2::date, birth_year=NULL, birth_month=NULL, birth_day=NULL WHERE id=$1`,
			pid, birth.Format("2006-01-02"))
		ke.s.Engine.InvalidateDirectory(ke.tn.ID)
		if r := ke.req("POST", "/api/family/persons/"+pid.String()+"/claim", name, nil); r.code != 200 {
			t.Fatalf("claim %s: %d %v", name, r.code, r.body)
		}
	}
	skins := func(name string) map[string]any {
		t.Helper()
		r := ke.req("GET", "/api/me", name, nil)
		sk, ok := r.body["skins"].(map[string]any)
		if r.code != 200 || !ok {
			t.Fatalf("me %s: %d %v", name, r.code, r.body["skins"])
		}
		return sk
	}

	// child without an own choice → rocket
	claim("Sabine", child)
	if sk := skins("Sabine"); sk["choice"] != game.KidsSkin || sk["effective"] != game.KidsSkin {
		t.Fatalf("child skins: %v", sk)
	}
	// child with an explicit choice keeps it
	ke.exec(`INSERT INTO user_settings (user_id, tenant_id, skin) VALUES ($1, $2, 'slate')
		ON CONFLICT (user_id) DO UPDATE SET skin='slate'`, ke.ids["Thomas"], ke.tn.ID)
	claim("Thomas", child)
	if km := kidsMe(t, ke.req("GET", "/api/me", "Thomas", nil)); km["active"] != true {
		t.Fatalf("Thomas not in kids mode: %v", km)
	}
	if sk := skins("Thomas"); sk["choice"] != "slate" {
		t.Fatalf("explicit choice overridden: %v", sk)
	}
	// adults keep the tenant default
	claim("Markus", time.Now().AddDate(-30, 0, 0))
	if sk := skins("Markus"); sk["choice"] != "" {
		t.Fatalf("adult skins: %v", sk)
	}

	// tenant restricts the skins without rocket → a new child keeps the tenant default (fresh kids-mode start)
	ke.exec(`UPDATE tenants SET settings = settings || '{"allowedSkins":["default","glass"]}'::jsonb WHERE id=$1`, ke.tn.ID)
	ke.s.invalidateTenant(ke.tn.ID)
	ke.exec(`UPDATE user_settings SET kids_mode=false, kids_mode_ended_at=NULL, skin='' WHERE user_id=$1`, ke.ids["Sabine"])
	claim("Sabine", child)
	if km := kidsMe(t, ke.req("GET", "/api/me", "Sabine", nil)); km["active"] != true {
		t.Fatalf("Sabine not in kids mode again: %v", km)
	}
	if sk := skins("Sabine"); sk["choice"] != "" || sk["effective"] != "default" {
		t.Fatalf("restricted tenant: %v", sk)
	}
}
