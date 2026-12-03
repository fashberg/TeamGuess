package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/store"
)

// reportedByA: player a reports a personalized question; returns the report id.
func (r *reportEnv) reportedByA() uuid.UUID {
	r.t.Helper()
	q := r.question()
	ia := r.instance(r.a, &q, "", uuid.Nil, true, store.StoredPayload{})
	if res := r.report(r.aC, ia, "wrong", "Stimmt nicht mehr"); res.code != 200 {
		r.t.Fatalf("report: %d %v", res.code, res.body)
	}
	var id uuid.UUID
	if err := r.s.DB.Sys.QueryRow(context.Background(), `SELECT id FROM question_reports WHERE reporter_id=$1 AND question_id=$2`,
		r.a, q).Scan(&id); err != nil {
		r.t.Fatal(err)
	}
	return id
}

// myThreads: GET /api/me/report-messages (JSON array).
func (r *reportEnv) myThreads(t *testing.T, c *http.Cookie) []map[string]any {
	t.Helper()
	rec := r.raw("GET", "/api/me/report-messages", "", nil, c)
	if rec.Code != 200 {
		t.Fatalf("my threads: %d %s", rec.Code, rec.Body.String())
	}
	var out []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func meReportMessages(t *testing.T, r *reportEnv, c *http.Cookie) float64 {
	t.Helper()
	me := r.do("GET", "/api/me", nil, c)
	if me.code != 200 {
		t.Fatalf("me: %d %v", me.code, me.body)
	}
	n, _ := me.body["reportMessages"].(float64)
	return n
}

// Staff writes → the reporter sees one unread thread; replies "still broken" → staff sees it (unread count in the
// list, thread); staff answers again → reporter confirms "resolved" → thread closed.
func TestReportConversation(t *testing.T) {
	r := newReportEnv(t)
	rid := r.reportedByA()
	r.mail.wait(t, 2) // report mails to admin + moderator
	base := "/api/admin/reports/" + rid.String() + "/messages"

	if n := meReportMessages(t, r, r.aC); n != 0 {
		t.Fatalf("before: %v", n)
	}
	if res := r.do("POST", base, map[string]any{"body": "  "}, r.modC); res.code != 400 || res.body["error"] != "body_required" {
		t.Fatalf("empty body: %d %v", res.code, res.body)
	}
	if res := r.do("POST", base, map[string]any{"body": strings.Repeat("x", 2001)}, r.modC); res.code != 400 || res.body["error"] != "body_too_long" {
		t.Fatalf("long body: %d %v", res.code, res.body)
	}
	// the reporter can't start a conversation
	if res := r.do("POST", "/api/me/report-messages/"+rid.String(), map[string]any{"body": "Hallo?"}, r.aC); res.code != 404 {
		t.Fatalf("player first: %d %v", res.code, res.body)
	}
	res := r.do("POST", base, map[string]any{"body": "Danke! Ist es jetzt korrigiert?"}, r.modC)
	if res.code != 200 {
		t.Fatalf("staff post: %d %v", res.code, res.body)
	}
	if n := meReportMessages(t, r, r.aC); n != 1 {
		t.Fatalf("me count: %v", n)
	}
	if n := meReportMessages(t, r, r.bC); n != 0 {
		t.Fatalf("other player count: %v", n)
	}
	th := r.myThreads(t, r.aC)
	if len(th) != 1 || th[0]["reportId"] != rid.String() || th[0]["reason"] != "wrong" {
		t.Fatalf("threads: %v", th)
	}
	q := th[0]["question"].(map[string]any)
	msgs := th[0]["messages"].([]any)
	m0 := msgs[0].(map[string]any)
	if q["text"] != "Wer ist das?" || q["kind"] != "personalized" || len(msgs) != 1 || m0["authorRole"] != "staff" ||
		m0["body"] != "Danke! Ist es jetzt korrigiert?" || m0["kind"] != "message" || m0["authorName"] != nil {
		t.Fatalf("thread: %v", th[0])
	}
	if len(r.myThreads(t, r.bC)) != 0 {
		t.Fatal("other player sees the thread")
	}

	// other players can neither answer nor dismiss someone else's thread
	if res := r.do("POST", "/api/me/report-messages/"+rid.String(), map[string]any{"body": "Ich auch"}, r.bC); res.code != 404 {
		t.Fatalf("foreign reply: %d %v", res.code, res.body)
	}
	if res := r.do("POST", "/api/me/report-messages/"+rid.String()+"/read", nil, r.bC); res.code != 404 {
		t.Fatalf("foreign read: %d %v", res.code, res.body)
	}
	if res := r.do("POST", "/api/me/report-messages/"+rid.String(), map[string]any{"outcome": "maybe"}, r.aC); res.code != 400 {
		t.Fatalf("bad outcome: %d %v", res.code, res.body)
	}

	// reporter: still broken, with text
	res = r.do("POST", "/api/me/report-messages/"+rid.String(), map[string]any{"body": "Nein, immer noch falsch", "outcome": "still_broken"}, r.aC)
	if res.code != 200 || res.body["state"] != "still_broken" {
		t.Fatalf("player reply: %d %v", res.code, res.body)
	}
	if n := meReportMessages(t, r, r.aC); n != 0 {
		t.Fatalf("after reply: %v", n)
	}
	// staff get an email about the reply
	if m := r.mail.wait(t, 3); !strings.Contains(m.Text, "Nein, immer noch falsch") || !strings.Contains(m.Subject, "Problem besteht weiterhin") {
		t.Fatalf("reply mail: %s\n%s", m.Subject, m.Text)
	}

	// admin list: thread summary with one unread player message
	lr := r.do("GET", "/api/admin/reports", nil, r.adminC)
	rep := lr.body["groups"].([]any)[0].(map[string]any)["reports"].([]any)[0].(map[string]any)
	thread, _ := rep["thread"].(map[string]any)
	if thread == nil || thread["messages"] != float64(2) || thread["unreadFromPlayer"] != float64(1) || thread["state"] != "still_broken" ||
		thread["last"].(map[string]any)["body"] != "Nein, immer noch falsch" {
		t.Fatalf("list thread: %v", rep)
	}
	// staff thread: both messages; reading marks the player message read
	tr := r.do("GET", base, nil, r.modC)
	tmsgs, _ := tr.body["messages"].([]any)
	if tr.code != 200 || len(tmsgs) != 2 || tmsgs[1].(map[string]any)["kind"] != "still_broken" ||
		tmsgs[1].(map[string]any)["authorRole"] != "player" || tmsgs[0].(map[string]any)["authorName"] == nil {
		t.Fatalf("staff thread: %d %v", tr.code, tr.body)
	}
	if n := r.count(`SELECT count(*) FROM report_messages WHERE report_id=$1 AND author_role='player' AND read_at IS NULL`, rid); n != 0 {
		t.Fatalf("player message unread after staff read: %d", n)
	}

	// second round: staff writes, reporter confirms → closed
	if res := r.do("POST", base, map[string]any{"body": "Jetzt aber!"}, r.adminC); res.code != 200 {
		t.Fatalf("staff post 2: %d %v", res.code, res.body)
	}
	if res := r.do("POST", "/api/me/report-messages/"+rid.String(), map[string]any{"outcome": "resolved"}, r.aC); res.code != 200 || res.body["state"] != "resolved" {
		t.Fatalf("resolved: %d %v", res.code, res.body)
	}
	if res := r.do("POST", "/api/me/report-messages/"+rid.String(), map[string]any{"body": "Noch was"}, r.aC); res.code != 409 || res.body["error"] != "thread_closed" {
		t.Fatalf("after resolved: %d %v", res.code, res.body)
	}
	if tr := r.do("GET", base, nil, r.adminC); tr.body["state"] != "resolved" {
		t.Fatalf("state: %v", tr.body)
	}
}

// Dismiss without replying; role checks on the staff endpoints; purge deletes the conversation.
func TestReportConversationReadRolesAndPurge(t *testing.T) {
	r := newReportEnv(t)
	rid := r.reportedByA()
	base := "/api/admin/reports/" + rid.String() + "/messages"

	// players are not staff
	if res := r.do("POST", base, map[string]any{"body": "Hi"}, r.bC); res.code != 403 {
		t.Fatalf("player post: %d %v", res.code, res.body)
	}
	if res := r.do("GET", base, nil, r.aC); res.code != 403 {
		t.Fatalf("player get: %d %v", res.code, res.body)
	}
	if res := r.do("GET", "/api/admin/reports/"+uuid.NewString()+"/messages", nil, r.modC); res.code != 404 {
		t.Fatalf("unknown report: %d %v", res.code, res.body)
	}
	if res := r.do("POST", base, map[string]any{"body": "Kurze Rückfrage"}, r.modC); res.code != 200 {
		t.Fatalf("mod post: %d %v", res.code, res.body)
	}
	if n := meReportMessages(t, r, r.aC); n != 1 {
		t.Fatalf("count: %v", n)
	}
	res := r.do("POST", "/api/me/report-messages/"+rid.String()+"/read", nil, r.aC)
	if res.code != 200 || res.body["marked"] != float64(1) {
		t.Fatalf("read: %d %v", res.code, res.body)
	}
	if n := meReportMessages(t, r, r.aC); n != 0 {
		t.Fatalf("count after read: %v", n)
	}
	if len(r.myThreads(t, r.aC)) != 0 {
		t.Fatal("dismissed thread still listed")
	}

	// a staff message to another reporter, written by a: purging a removes it too (author)
	ctx := context.Background()
	if _, err := r.s.DB.Sys.Exec(ctx, `INSERT INTO report_messages (tenant_id, report_id, author_id, author_role, body)
		VALUES ($1,$2,$3,'player','Antwort')`, r.tn.ID, rid, r.a); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.Engine.PurgeGameData(ctx, r.tn.ID, r.a); err != nil {
		t.Fatal(err)
	}
	if n := r.count(`SELECT count(*) FROM report_messages WHERE report_id=$1 OR author_id=$2`, rid, r.a); n != 0 {
		t.Fatalf("messages after purge: %d", n)
	}
}

// Messages authored by a purged staff member disappear, the reporter's thread stays.
func TestReportConversationPurgeStaffAuthor(t *testing.T) {
	r := newReportEnv(t)
	rid := r.reportedByA()
	if res := r.do("POST", "/api/admin/reports/"+rid.String()+"/messages", map[string]any{"body": "Von der Moderation"}, r.modC); res.code != 200 {
		t.Fatalf("post: %d %v", res.code, res.body)
	}
	if _, err := r.s.Engine.PurgeGameData(context.Background(), r.tn.ID, r.mod); err != nil {
		t.Fatal(err)
	}
	if n := r.count(`SELECT count(*) FROM report_messages WHERE author_id=$1`, r.mod); n != 0 {
		t.Fatalf("staff messages after purge: %d", n)
	}
	if n := r.count(`SELECT count(*) FROM question_reports WHERE id=$1`, rid); n != 1 {
		t.Fatal("report deleted with the staff member's data")
	}
}
