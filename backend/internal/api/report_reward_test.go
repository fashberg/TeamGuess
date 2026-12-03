package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/store"
)

// ---- Rewards for justified reports (game/report_reward.go) ----

// openInstance stores an unanswered personalized instance (correct option 0) for user.
func (r *reportEnv) openInstance(user uuid.UUID, qid uuid.UUID, difficulty int) uuid.UUID {
	r.t.Helper()
	ctx := context.Background()
	p := store.StoredPayload{}
	p.TextDe, p.TextEn = "Wer ist das?", "Who is this?"
	for len(p.Options) < 4 {
		p.Options = append(p.Options, store.PayloadOption{De: "Option", En: "Option"})
	}
	var id uuid.UUID
	if err := r.s.DB.InTenant(ctx, r.tn.ID, func(tx pgx.Tx) error {
		var err error
		id, err = store.InsertInstance(ctx, tx, store.NewInstance{TenantID: r.tn.ID, UserID: user, Kind: "personalized",
			QuestionID: &qid, Payload: p, Difficulty: difficulty})
		return err
	}); err != nil {
		r.t.Fatal(err)
	}
	return id
}

// setStats: points/XP/combo of a player (XP high enough for the wrong-answer penalty).
func (r *reportEnv) setStats(user uuid.UUID, points, combo int) {
	r.t.Helper()
	if _, err := r.s.DB.Sys.Exec(context.Background(), `INSERT INTO player_stats (user_id, tenant_id, xp, level, points, combo)
		VALUES ($1,$2,100000,10,$3,$4) ON CONFLICT (user_id) DO UPDATE SET xp=100000, level=10, points=$3, combo=$4`,
		user, r.tn.ID, points, combo); err != nil {
		r.t.Fatal(err)
	}
}

func (r *reportEnv) points(user uuid.UUID) int {
	r.t.Helper()
	return r.count(`SELECT coalesce((SELECT points FROM player_stats WHERE user_id=$1), 0)`, user)
}

func (r *reportEnv) ledger(user uuid.UUID, reason string) int {
	r.t.Helper()
	return r.count(`SELECT coalesce(sum(points), 0) FROM points_ledger WHERE user_id=$1 AND reason=$2`, user, reason)
}

func (r *reportEnv) resolve(key, action string, justified *bool) mtResp {
	r.t.Helper()
	body := map[string]any{"key": key, "action": action}
	if justified != nil {
		body["justified"] = *justified
	}
	return r.do("POST", "/api/admin/reports/resolve", body, r.modC)
}

// A wrong answer records what it cost (missed points + penalty), the report copies it; confirm rewards every open
// reporter once (refund + finder's fee), tells them in the report conversation and never pays twice.
func TestReportRewardConfirm(t *testing.T) {
	r := newReportEnv(t)
	ctx := context.Background()
	q := r.question()
	key := "q:" + q.String()

	// anna: wrong answer with combo 3 at difficulty 2 → missed = round(20 × 1.3) = 26 (no speed bonus this fast),
	// penalty 3 % of 1000 = 30
	r.setStats(r.a, 1000, 3)
	ia := r.openInstance(r.a, q, 2)
	wrong := 1
	res, err := r.s.Engine.Answer(ctx, r.tn, r.a, ia, &wrong)
	if err != nil {
		t.Fatal(err)
	}
	if res.Correct || res.Penalty != 30 {
		t.Fatalf("answer: %+v", res)
	}
	if n := r.count(`SELECT missed_points FROM question_instances WHERE id=$1`, ia); n != 26 {
		t.Fatalf("missed points: %d", n)
	}
	if n := r.count(`SELECT penalty FROM question_instances WHERE id=$1`, ia); n != 30 {
		t.Fatalf("penalty: %d", n)
	}
	if res := r.report(r.aC, ia, "wrong", "Falsch"); res.code != 200 {
		t.Fatalf("report a: %d %v", res.code, res.body)
	}
	if n := r.count(`SELECT lost_points FROM question_reports WHERE reporter_id=$1`, r.a); n != 56 {
		t.Fatalf("lost points: %d", n)
	}
	// ben answered correctly → nothing lost, finder's fee only
	ib := r.instance(r.b, &q, "", uuid.Nil, true, store.StoredPayload{})
	if res := r.report(r.bC, ib, "wrong", ""); res.code != 200 {
		t.Fatalf("report b: %d %v", res.code, res.body)
	}
	lr := r.do("GET", "/api/admin/reports", nil, r.modC)
	reports := lr.body["groups"].([]any)[0].(map[string]any)["reports"].([]any)
	lost := map[string]float64{}
	for _, x := range reports {
		m := x.(map[string]any)
		lost[m["reporterId"].(string)] = m["lostPoints"].(float64)
	}
	if lost[r.a.String()] != 56 || lost[r.b.String()] != 0 {
		t.Fatalf("list lost points: %v", lost)
	}

	before := r.points(r.a)
	yes := true
	cr := r.resolve(key, "confirm", &yes)
	if cr.code != 200 || cr.body["justified"] != true || cr.body["rewarded"] != float64(2) || cr.body["rewardPoints"] != float64(556) {
		t.Fatalf("confirm: %d %v", cr.code, cr.body)
	}
	if r.ledger(r.a, game.ReasonReportRefund) != 56 || r.ledger(r.a, game.ReasonReportFinder) != 250 ||
		r.ledger(r.b, game.ReasonReportRefund) != 0 || r.ledger(r.b, game.ReasonReportFinder) != 250 {
		t.Fatal("ledger rows")
	}
	if p := r.points(r.a); p != before+306 {
		t.Fatalf("stats points: %d → %d", before, p)
	}
	if n := r.count(`SELECT reward_points FROM question_reports WHERE reporter_id=$1`, r.a); n != 306 {
		t.Fatalf("reward points: %d", n)
	}

	// the reporter sees the credit in the report conversation
	threads := r.myThreads(t, r.aC)
	if len(threads) != 1 {
		t.Fatalf("threads: %v", threads)
	}
	rw, _ := threads[0]["reward"].(map[string]any)
	if rw == nil || rw["points"] != float64(306) || rw["refund"] != float64(56) || rw["finder"] != float64(250) {
		t.Fatalf("thread reward: %v", threads[0])
	}
	msgs := threads[0]["messages"].([]any)
	m := msgs[len(msgs)-1].(map[string]any)
	if m["kind"] != "reward" || m["authorRole"] != "staff" || !strings.Contains(m["body"].(string), "306 Punkte") ||
		!strings.Contains(m["body"].(string), "56 verlorene Punkte") {
		t.Fatalf("reward message: %v", m)
	}
	// resolved list shows the reward
	lr = r.do("GET", "/api/admin/reports?status=resolved", nil, r.modC)
	for _, x := range lr.body["groups"].([]any)[0].(map[string]any)["reports"].([]any) {
		m := x.(map[string]any)
		if m["reporterId"] == r.a.String() && (m["rewardPoints"] != float64(306) || m["rewardRefund"] != float64(56)) {
			t.Fatalf("resolved row: %v", m)
		}
	}

	// idempotent: nothing open any more, and the guard refuses a second credit
	if res := r.resolve(key, "confirm", nil); res.code != 404 {
		t.Fatalf("second resolve: %d %v", res.code, res.body)
	}
	var again bool
	if err := r.s.DB.InTenant(ctx, r.tn.ID, func(tx pgx.Tx) error {
		var id uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT id FROM question_reports WHERE reporter_id=$1`, r.a).Scan(&id); err != nil {
			return err
		}
		var err error
		again, err = store.MarkReportRewarded(ctx, tx, id, 1, 0)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if again || r.ledger(r.a, game.ReasonReportFinder) != 250 {
		t.Fatal("rewarded twice")
	}
}

// Points only on purpose: dismiss and confirm reward only with justified = true (dismiss: a bug that has been fixed).
func TestReportRewardDismissJustified(t *testing.T) {
	r := newReportEnv(t)
	yes := true

	q1 := r.question()
	i1 := r.instance(r.a, &q1, "", uuid.Nil, true, store.StoredPayload{})
	if res := r.report(r.aC, i1, "wrong", ""); res.code != 200 {
		t.Fatal(res.body)
	}
	if res := r.resolve("q:"+q1.String(), "dismiss", nil); res.code != 200 || res.body["rewarded"] != float64(0) {
		t.Fatalf("plain dismiss: %d %v", res.code, res.body)
	}
	if r.ledger(r.a, game.ReasonReportFinder) != 0 {
		t.Fatal("plain dismiss rewarded")
	}

	q2 := r.question()
	i2 := r.instance(r.a, &q2, "", uuid.Nil, true, store.StoredPayload{})
	if res := r.report(r.aC, i2, "wrong", ""); res.code != 200 {
		t.Fatal(res.body)
	}
	if res := r.resolve("q:"+q2.String(), "dismiss", &yes); res.code != 200 || res.body["rewarded"] != float64(1) {
		t.Fatalf("justified dismiss: %d %v", res.code, res.body)
	}
	if r.ledger(r.a, game.ReasonReportFinder) != 250 {
		t.Fatal("justified dismiss: no finder's fee")
	}
	if st, _ := r.questionStatus(q2); st != "active" {
		t.Fatalf("justified dismiss keeps the question online: %s", st)
	}

	q3 := r.question()
	i3 := r.instance(r.b, &q3, "", uuid.Nil, true, store.StoredPayload{})
	if res := r.report(r.bC, i3, "wrong", ""); res.code != 200 {
		t.Fatal(res.body)
	}
	if res := r.resolve("q:"+q3.String(), "confirm", nil); res.code != 200 || res.body["rewarded"] != float64(0) {
		t.Fatalf("confirm without justified (default: no credit): %d %v", res.code, res.body)
	}
	if r.ledger(r.b, game.ReasonReportFinder) != 0 {
		t.Fatal("confirm justified=false rewarded")
	}
}

// Reports from before lost points were recorded: estimate from the instance (base points, × factor, + QotD bonus),
// 0 once the instance is gone. Opted-out reporters get nothing, their report is resolved anyway.
func TestReportRewardFallbackAndOptOut(t *testing.T) {
	r := newReportEnv(t)
	ctx := context.Background()
	q := r.question()
	ia := r.instance(r.a, &q, "", uuid.Nil, true, store.StoredPayload{})
	ib := r.instance(r.b, &q, "", uuid.Nil, true, store.StoredPayload{})
	ic := r.instance(r.c, &q, "", uuid.Nil, true, store.StoredPayload{})
	// anna: old wrong answer (difficulty 3, question of the day, nothing recorded)
	if _, err := r.s.DB.Sys.Exec(ctx, `UPDATE question_instances SET result='wrong', chosen_index=2, difficulty=3, is_qotd=true
		WHERE id=$1`, ia); err != nil {
		t.Fatal(err)
	}
	if res := r.report(r.aC, ia, "wrong", ""); res.code != 200 {
		t.Fatal(res.body)
	}
	if res := r.report(r.bC, ib, "wrong", ""); res.code != 200 {
		t.Fatal(res.body)
	}
	if res := r.report(r.cC, ic, "wrong", ""); res.code != 200 {
		t.Fatal(res.body)
	}
	// a fresh report of an old answer already stores the estimate: 30 base + 100 QotD
	if n := r.count(`SELECT lost_points FROM question_reports WHERE reporter_id=$1`, r.a); n != 130 {
		t.Fatalf("estimate stored: %d", n)
	}
	// simulate reports from before the release: no lost_points; ben's instance is gone; cora opted out
	if _, err := r.s.DB.Sys.Exec(ctx, `UPDATE question_reports SET lost_points=NULL WHERE question_key=$1`, "q:"+q.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.DB.Sys.Exec(ctx, `DELETE FROM question_instances WHERE id=$1`, ib); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.DB.Sys.Exec(ctx, `UPDATE users SET user_opt_out=true WHERE id=$1`, r.c); err != nil {
		t.Fatal(err)
	}
	lr := r.do("GET", "/api/admin/reports", nil, r.modC)
	for _, x := range lr.body["groups"].([]any)[0].(map[string]any)["reports"].([]any) {
		m := x.(map[string]any)
		if m["reporterId"] == r.a.String() && (m["lostPoints"] != float64(130) || m["lostEstimated"] != true) {
			t.Fatalf("fallback row: %v", m)
		}
	}
	yes := true
	if res := r.resolve("q:"+q.String(), "confirm", &yes); res.code != 200 || res.body["rewarded"] != float64(2) {
		t.Fatalf("confirm: %d %v", res.code, res.body)
	}
	if r.ledger(r.a, game.ReasonReportRefund) != 130 || r.ledger(r.a, game.ReasonReportFinder) != 250 {
		t.Fatal("fallback refund")
	}
	if r.ledger(r.b, game.ReasonReportRefund) != 0 || r.ledger(r.b, game.ReasonReportFinder) != 250 {
		t.Fatal("instance gone: finder's fee only")
	}
	if r.ledger(r.c, game.ReasonReportFinder) != 0 || r.count(`SELECT count(*) FROM question_reports WHERE reporter_id=$1
		AND status='confirmed' AND reward_points IS NULL`, r.c) != 1 {
		t.Fatal("opted-out reporter")
	}
}

// MCP clients with a stale tool schema send justified as a string.
func TestFlexBool(t *testing.T) {
	for in, want := range map[string]bool{`true`: true, `"true"`: true, `"false"`: false, `false`: false, `"1"`: true, `""`: false} {
		var b flexBool
		if err := json.Unmarshal([]byte(in), &b); err != nil || bool(b) != want {
			t.Errorf("%s → %v %v", in, b, err)
		}
	}
	var b flexBool
	if err := json.Unmarshal([]byte(`"vielleicht"`), &b); err == nil {
		t.Error("invalid string accepted")
	}
}
