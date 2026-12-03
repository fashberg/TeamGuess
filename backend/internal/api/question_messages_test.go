package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/store"
)

func (r *reportEnv) creatorCookie() *http.Cookie {
	return r.session(r.tn, r.cr, store.RolePlayer, "creator@"+r.tn.Slug+".test")
}

func (r *reportEnv) myQuestionThreads(t *testing.T, c *http.Cookie) []map[string]any {
	t.Helper()
	rec := r.raw("GET", "/api/me/question-messages", "", nil, c)
	if rec.Code != 200 {
		t.Fatalf("question threads: %d %s", rec.Code, rec.Body.String())
	}
	var out []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func meQuestionMessages(t *testing.T, r *reportEnv, c *http.Cookie) float64 {
	t.Helper()
	me := r.do("GET", "/api/me", nil, c)
	if me.code != 200 {
		t.Fatalf("me: %d %v", me.code, me.body)
	}
	n, _ := me.body["questionMessages"].(float64)
	return n
}

func (r *reportEnv) setPending(id uuid.UUID) {
	r.t.Helper()
	if _, err := r.s.DB.Sys.Exec(context.Background(), `UPDATE questions SET status='review', status_reason='ai_flag' WHERE id=$1`, id); err != nil {
		r.t.Fatal(err)
	}
}

// Reject with a message → creator sees it (count, list); replies; staff see the reply; approve with a message;
// comment without a state change; the creator edits → "edited" message + re-moderation; deactivates.
func TestQuestionModerationConversation(t *testing.T) {
	r := newReportEnv(t)
	crC := r.creatorCookie()
	q := r.question()
	r.setPending(q)
	base := "/api/admin/questions/" + q.String() + "/messages"

	if res := r.do("POST", base, map[string]any{"action": "comment"}, r.modC); res.code != 400 || res.body["error"] != "body_required" {
		t.Fatalf("empty comment: %d %v", res.code, res.body)
	}
	if res := r.do("POST", base, map[string]any{"body": "x", "action": "delete"}, r.modC); res.code != 400 {
		t.Fatalf("bad action: %d %v", res.code, res.body)
	}
	// creators can't start a thread
	if res := r.do("POST", "/api/me/question-messages/"+q.String(), map[string]any{"body": "Hallo"}, crC); res.code != 404 {
		t.Fatalf("creator first: %d %v", res.code, res.body)
	}
	res := r.do("POST", base, map[string]any{"body": "Bitte ohne Spitznamen formulieren.", "action": "reject"}, r.modC)
	if res.code != 200 || res.body["status"] != "rejected" {
		t.Fatalf("reject: %d %v", res.code, res.body)
	}
	if st, rs := r.questionStatus(q); st != "rejected" || rs != "admin" {
		t.Fatalf("status after reject: %s %s", st, rs)
	}
	if n := meQuestionMessages(t, r, crC); n != 1 {
		t.Fatalf("creator count: %v", n)
	}
	if n := meQuestionMessages(t, r, r.aC); n != 0 {
		t.Fatalf("other count: %v", n)
	}
	th := r.myQuestionThreads(t, crC)
	if len(th) != 1 || th[0]["questionId"] != q.String() {
		t.Fatalf("threads: %v", th)
	}
	qq := th[0]["question"].(map[string]any)
	m0 := th[0]["messages"].([]any)[0].(map[string]any)
	if qq["text"] != "Wer fährt Einrad?" || qq["status"] != "rejected" || m0["kind"] != "rejected" || m0["authorRole"] != "staff" ||
		m0["body"] != "Bitte ohne Spitznamen formulieren." || m0["authorName"] != nil {
		t.Fatalf("thread: %v", th[0])
	}
	if len(r.myQuestionThreads(t, r.aC)) != 0 {
		t.Fatal("foreign thread visible")
	}
	// others can't answer or dismiss
	if res := r.do("POST", "/api/me/question-messages/"+q.String(), map[string]any{"body": "Ich"}, r.aC); res.code != 404 {
		t.Fatalf("foreign reply: %d %v", res.code, res.body)
	}
	if res := r.do("POST", "/api/me/question-messages/"+q.String()+"/read", nil, r.aC); res.code != 404 {
		t.Fatalf("foreign read: %d %v", res.code, res.body)
	}

	// creator replies
	res = r.do("POST", "/api/me/question-messages/"+q.String(), map[string]any{"body": "Ok, ändere ich."}, crC)
	if res.code != 200 || res.body["state"] != "waiting_staff" {
		t.Fatalf("creator reply: %d %v", res.code, res.body)
	}
	if n := meQuestionMessages(t, r, crC); n != 0 {
		t.Fatalf("after reply: %v", n)
	}
	// admin list + detail carry the thread
	lr := r.do("GET", "/api/admin/questions?status=rejected", nil, r.adminC)
	var found map[string]any
	for _, x := range lr.body["questions"].([]any) {
		if m := x.(map[string]any); m["id"] == q.String() {
			found = m
		}
	}
	th2, _ := found["thread"].(map[string]any)
	if th2 == nil || th2["messages"] != float64(2) || th2["unreadFromPlayer"] != float64(1) || th2["state"] != "waiting_staff" {
		t.Fatalf("list thread: %v", found)
	}
	if d := r.do("GET", "/api/admin/questions/"+q.String(), nil, r.modC); len(d.body["messages"].([]any)) != 2 || d.body["threadState"] != "waiting_staff" {
		t.Fatalf("detail: %v", d.body)
	}
	tr := r.do("GET", base, nil, r.modC)
	if tr.code != 200 || len(tr.body["messages"].([]any)) != 2 || tr.body["state"] != "waiting_staff" {
		t.Fatalf("staff thread: %d %v", tr.code, tr.body)
	}
	if n := r.count(`SELECT count(*) FROM question_messages WHERE question_id=$1 AND author_role='player' AND read_at IS NULL`, q); n != 0 {
		t.Fatalf("creator message unread after staff read: %d", n)
	}

	// the creator edits the question → "edited" message, back to moderation
	ed := r.do("PUT", "/api/questions/"+q.String(), map[string]any{"lang": "de", "text": "Wer fährt gern Einrad im Büro?",
		"distractors": []map[string]any{{"mode": "random"}, {"mode": "random"}, {"mode": "random"}}}, crC)
	if ed.code != 200 {
		t.Fatalf("edit: %d %v", ed.code, ed.body)
	}
	if n := r.count(`SELECT count(*) FROM question_messages WHERE question_id=$1 AND kind='edited' AND author_role='player'`, q); n != 1 {
		t.Fatalf("edited messages: %d", n)
	}
	if st, _ := r.questionStatus(q); st != "pending" {
		t.Fatalf("status after edit: %s", st)
	}

	// approve with a message, then a plain comment (no state change)
	if res := r.do("POST", base, map[string]any{"body": "Passt jetzt!", "action": "approve"}, r.adminC); res.code != 200 || res.body["status"] != "active" {
		t.Fatalf("approve: %d %v", res.code, res.body)
	}
	if res := r.do("POST", base, map[string]any{"body": "Noch ein Hinweis"}, r.modC); res.code != 200 || res.body["status"] != "active" {
		t.Fatalf("comment: %d %v", res.code, res.body)
	}
	if st, _ := r.questionStatus(q); st != "active" {
		t.Fatalf("status after comment: %s", st)
	}
	th = r.myQuestionThreads(t, crC)
	if len(th) != 1 || len(th[0]["messages"].([]any)) != 5 {
		t.Fatalf("thread after approve: %v", th)
	}
	// creator deactivates the question
	res = r.do("POST", "/api/me/question-messages/"+q.String(), map[string]any{"action": "deactivate"}, crC)
	if res.code != 200 || res.body["status"] != "deactivated" || res.body["state"] != "deactivated" {
		t.Fatalf("deactivate: %d %v", res.code, res.body)
	}
	if st, rs := r.questionStatus(q); st != "deactivated" || rs != "creator" {
		t.Fatalf("status after deactivate: %s %s", st, rs)
	}
}

// Read endpoint, role checks, company questions without creator, purge.
func TestQuestionModerationReadRolesAndPurge(t *testing.T) {
	r := newReportEnv(t)
	crC := r.creatorCookie()
	q := r.question()
	base := "/api/admin/questions/" + q.String() + "/messages"

	if res := r.do("POST", base, map[string]any{"body": "Hi"}, r.aC); res.code != 403 {
		t.Fatalf("player post: %d %v", res.code, res.body)
	}
	if res := r.do("GET", base, nil, r.aC); res.code != 403 {
		t.Fatalf("player get: %d %v", res.code, res.body)
	}
	if res := r.do("POST", "/api/admin/questions/"+uuid.NewString()+"/messages", map[string]any{"body": "Hi"}, r.modC); res.code != 404 {
		t.Fatalf("unknown question: %d %v", res.code, res.body)
	}
	// company question (no creator): nothing to write to, and approve is rolled back
	var cq uuid.UUID
	if err := r.s.DB.Sys.QueryRow(context.Background(), `INSERT INTO questions (tenant_id, category, target, source_lang, text_de, options, status)
		VALUES ($1,'company','person','de','Firmenfrage?','[]','pending') RETURNING id`, r.tn.ID).Scan(&cq); err != nil {
		t.Fatal(err)
	}
	if res := r.do("POST", "/api/admin/questions/"+cq.String()+"/messages", map[string]any{"body": "x", "action": "approve"}, r.adminC); res.code != 409 || res.body["error"] != "no_creator" {
		t.Fatalf("company: %d %v", res.code, res.body)
	}
	if st, _ := r.questionStatus(cq); st != "pending" {
		t.Fatalf("company status changed: %s", st)
	}

	if res := r.do("POST", base, map[string]any{"body": "Kurze Rückfrage"}, r.modC); res.code != 200 {
		t.Fatalf("mod comment: %d %v", res.code, res.body)
	}
	res := r.do("POST", "/api/me/question-messages/"+q.String()+"/read", nil, crC)
	if res.code != 200 || res.body["marked"] != float64(1) {
		t.Fatalf("read: %d %v", res.code, res.body)
	}
	if n := meQuestionMessages(t, r, crC); n != 0 || len(r.myQuestionThreads(t, crC)) != 0 {
		t.Fatalf("after read: %v", n)
	}

	// purge of the creator removes the thread; purge of a staff author removes their messages
	if res := r.do("POST", base, map[string]any{"body": "Noch was"}, r.adminC); res.code != 200 {
		t.Fatal(res.body)
	}
	if _, err := r.s.Engine.PurgeGameData(context.Background(), r.tn.ID, r.admin); err != nil {
		t.Fatal(err)
	}
	if n := r.count(`SELECT count(*) FROM question_messages WHERE author_id=$1`, r.admin); n != 0 {
		t.Fatalf("staff messages after purge: %d", n)
	}
	if n := r.count(`SELECT count(*) FROM question_messages WHERE question_id=$1`, q); n != 1 {
		t.Fatalf("thread after staff purge: %d", n)
	}
	if _, err := r.s.Engine.PurgeGameData(context.Background(), r.tn.ID, r.cr); err != nil {
		t.Fatal(err)
	}
	if n := r.count(`SELECT count(*) FROM question_messages WHERE question_id=$1`, q); n != 0 {
		t.Fatalf("thread after creator purge: %d", n)
	}
}

// Admin question list: counts per status, status filter, sort by plays (both directions); the detail resolves the
// answer options to names.
func TestAdminQuestionListSortAndCounts(t *testing.T) {
	r := newReportEnv(t)
	q1, q2, q3 := r.question(r.a), r.question(), r.question()
	r.setPending(q3)
	if _, err := r.s.DB.Sys.Exec(context.Background(), `UPDATE questions SET plays = CASE id WHEN $1 THEN 7 WHEN $2 THEN 3 ELSE 0 END
		WHERE id IN ($1, $2, $3)`, q1, q2, q3); err != nil {
		t.Fatal(err)
	}
	lr := r.do("GET", "/api/admin/questions?sort=plays&dir=desc", nil, r.adminC)
	counts, _ := lr.body["counts"].(map[string]any)
	if lr.code != 200 || counts["all"] != float64(3) || counts["active"] != float64(2) || counts["review"] != float64(1) {
		t.Fatalf("counts: %d %v", lr.code, lr.body["counts"])
	}
	ids := func(res mtResp) []string {
		var out []string
		for _, x := range res.body["questions"].([]any) {
			out = append(out, x.(map[string]any)["id"].(string))
		}
		return out
	}
	if got := ids(lr); len(got) != 3 || got[0] != q1.String() || got[1] != q2.String() {
		t.Fatalf("plays desc: %v", got)
	}
	if got := ids(r.do("GET", "/api/admin/questions?sort=plays&dir=asc", nil, r.adminC)); got[0] != q3.String() {
		t.Fatalf("plays asc: %v", got)
	}
	rv := r.do("GET", "/api/admin/questions?status=review", nil, r.adminC)
	if got := ids(rv); len(got) != 1 || got[0] != q3.String() || rv.body["total"] != float64(1) {
		t.Fatalf("review filter: %v", got)
	}
	d := r.do("GET", "/api/admin/questions/"+q1.String(), nil, r.adminC)
	labels, _ := d.body["optionLabels"].([]any)
	if len(labels) != 4 || labels[0] == "" || labels[1] == "" || labels[2] != "" {
		t.Fatalf("option labels: %v", d.body["optionLabels"])
	}
}
