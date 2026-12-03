package api

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// aboutFix: a family tenant with the fake AI provider – Anna (player, the asker), her brother Bob (player), her
// nephew Jonas (no login), Carl (player opted out by an admin), Erik (excluded person) and a tenant admin.
type aboutFix struct {
	e                         *manualEnv
	tn                        store.Tenant
	anna, bob, carl, admin    uuid.UUID
	ca, cb, cadm              *http.Cookie
	annaP, bobP, jonas, carlP string
	erik                      string
}

func newAboutFix(t *testing.T) *aboutFix {
	e := newManualEnv(t)
	ctx := context.Background()
	f := &aboutFix{e: e, tn: e.familyTenant(plans.Basic, false)}
	if err := store.SetTenantAISettings(ctx, e.s.DB.Sys, f.tn.ID, []byte(`{"version":2,"override":true,"enabled":true,"provider":"fake"}`)); err != nil {
		t.Fatal(err)
	}
	f.anna, f.ca = e.famPlayer(f.tn, "anna-about@fam.test")
	f.bob, f.cb = e.famPlayer(f.tn, "bob-about@fam.test")
	var cc *http.Cookie
	f.carl, cc = e.famPlayer(f.tn, "carl-about@fam.test")
	f.admin = e.user(f.tn, "admin-about@fam.test", store.RoleTenantAdmin)
	f.cadm = e.sessionFor(f.tn, f.admin, store.RoleTenantAdmin).cookies[0]
	f.annaP = famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Kern", "gender": "f",
		"birthDate": "1990-02-02"}, f.ca), "person")
	f.bobP = famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Bob", "surname": "Kern", "gender": "m",
		"birthDate": "1988-03-03"}, f.cb), "person")
	f.jonas = famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Jonas", "surname": "Kern", "gender": "m",
		"birthDate": "2015-04-04", "relation": map[string]any{"kind": "son", "otherId": f.bobP}}, f.ca), "person")
	f.carlP = famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Carl", "surname": "Kern", "gender": "m",
		"birthDate": "1960-05-05"}, cc), "person")
	f.erik = famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Erik", "surname": "Kern", "gender": "m",
		"birthDate": "1950-06-06", "relation": map[string]any{"kind": "father", "otherId": f.annaP}}, f.ca), "person")
	f.exec(t, `UPDATE users SET admin_opt_out=true WHERE id=$1`, f.carl)
	f.exec(t, `UPDATE family_persons SET excluded=true WHERE id=$1`, f.erik)
	f.exec(t, `INSERT INTO player_stats (user_id, tenant_id, credits) VALUES ($1,$2,3) ON CONFLICT (user_id) DO UPDATE SET credits=3`, f.anna, f.tn.ID)
	e.s.Engine.InvalidateDirectory(f.tn.ID)
	return f
}

func (f *aboutFix) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := f.e.s.DB.Sys.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (f *aboutFix) str(t *testing.T, sql string, args ...any) string {
	t.Helper()
	var s *string
	if err := f.e.s.DB.Sys.QueryRow(context.Background(), sql, args...).Scan(&s); err != nil {
		t.Fatal(err)
	}
	if s == nil {
		return ""
	}
	return *s
}

func (f *aboutFix) credits(t *testing.T, uid uuid.UUID) int {
	return f.e.count(`SELECT credits FROM player_stats WHERE user_id=$1`, uid)
}

func otherQ(subject any, text string) map[string]any {
	return map[string]any{"category": "other", "target": "person", "subjectPersonId": subject, "lang": "de", "text": text,
		"distractors": []map[string]any{{"mode": "random"}, {"mode": "random"}, {"mode": "random"}}}
}

// process runs the moderation job of a question (fake AI) and returns its status.
func (f *aboutFix) process(t *testing.T, id string) string {
	t.Helper()
	if err := f.e.s.Engine.ProcessQuestion(context.Background(), f.tn.ID, uuid.MustParse(id), true); err != nil {
		t.Fatal(err)
	}
	return f.str(t, `SELECT status FROM questions WHERE id=$1`, id)
}

// TestQuestionAboutOther: creating "about someone else" questions (validation, credit), going live after the AI check,
// the subject's accept/reject flow (deactivation, refund, message), who gets the question, opt-out/opt-in.
func TestQuestionAboutOther(t *testing.T) {
	f := newAboutFix(t)
	e := f.e
	ctx := context.Background()
	for name, c := range map[string]struct {
		subject any
		code    string
	}{
		"missing":   {nil, "subject_required"},
		"self":      {f.annaP, "subject_self"},
		"self user": {f.anna.String(), "subject_self"},
		"unknown":   {uuid.NewString(), "subject_not_visible"},
		"opted out": {f.carlP, "subject_opted_out"},
		"excluded":  {f.erik, "subject_excluded"},
	} {
		if r := e.do("POST", "/api/questions", otherQ(c.subject, "Wer ist schon einmal Fallschirm gesprungen?"), f.ca); r.code != 400 || r.body["error"] != c.code {
			t.Errorf("%s: %d %v", name, r.code, r.body)
		}
	}
	if n := f.credits(t, f.anna); n != 3 {
		t.Fatalf("credits after refusals: %d", n)
	}
	if r := e.do("GET", "/api/questions/eligibility", nil, f.ca); r.body["otherAllowed"] != true {
		t.Errorf("eligibility: %v", r.body)
	}
	// the person picker leaves out opted-out logins
	r := e.do("GET", "/api/directory/persons?q=kern", nil, f.ca)
	for _, p := range r.body["persons"].([]any) {
		if id := p.(map[string]any)["id"]; id == f.carlP || id == f.erik {
			t.Errorf("picker offers %v", p)
		}
	}

	// about Bob (player): created with a credit, live after the AI approves it
	r = e.do("POST", "/api/questions", otherQ(f.bobP, "Wer ist schon einmal Fallschirm gesprungen?"), f.ca)
	if r.code != 201 {
		t.Fatalf("create: %d %v", r.code, r.body)
	}
	q1 := r.body["id"].(string)
	if n := f.credits(t, f.anna); n != 2 {
		t.Fatalf("credit not charged: %d", n)
	}
	if st := f.str(t, `SELECT subject_status FROM questions WHERE id=$1`, q1); st != "open" {
		t.Fatalf("subject status %q", st)
	}
	if st := f.process(t, q1); st != "active" {
		t.Fatalf("after AI: %s", st)
	}
	// own list: category + resolved subject; Bob's open count and list
	r = e.do("GET", "/api/questions/mine", nil, f.ca)
	mine := r.body["questions"].([]any)[0].(map[string]any)
	if sub, _ := mine["subject"].(map[string]any); mine["category"] != "other" || sub == nil || sub["name"] != "Bob Kern" || mine["subjectStatus"] != "open" {
		t.Fatalf("mine: %v", mine)
	}
	if r = e.do("GET", "/api/me", nil, f.cb); r.body["questionsAboutMe"] != float64(1) {
		t.Fatalf("me.questionsAboutMe: %v", r.body["questionsAboutMe"])
	}
	r = e.do("GET", "/api/me/questions-about-me", nil, f.cb)
	list := r.body["questions"].([]any)
	if len(list) != 1 {
		t.Fatalf("about me: %v", r.body)
	}
	item := list[0].(map[string]any)
	if cr := item["creator"].(map[string]any); item["status"] != "open" || cr["name"] != "Anna Kern" || item["textDe"] == nil {
		t.Fatalf("about-me item: %v", item)
	}
	if opts := item["options"].([]any); len(opts) != 4 || opts[0].(map[string]any)["correct"] != true || opts[0].(map[string]any)["personId"] != f.bobP {
		t.Fatalf("about-me options: %v", opts)
	}
	// nobody else can decide; the asker and the subject never get the question
	if r = e.do("POST", "/api/me/questions-about-me/"+q1, map[string]any{"action": "accept"}, f.ca); r.code != 404 {
		t.Fatalf("asker decides: %d", r.code)
	}
	for who, uid := range map[string]uuid.UUID{"asker": f.anna, "subject": f.bob} {
		var cands []store.Question
		if err := e.s.DB.InTenant(ctx, f.tn.ID, func(tx pgx.Tx) error {
			var err error
			cands, err = store.CandidateQuestions(ctx, tx, uid, 50)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		for _, c := range cands {
			if c.ID.String() == q1 {
				t.Errorf("%s gets the question", who)
			}
		}
	}

	// Bob rejects with a reason: deactivated, credit back, message to Anna, staff can't reactivate it
	if r = e.do("POST", "/api/me/questions-about-me/"+q1, map[string]any{"action": "reject", "reason": "Lieber nicht"}, f.cb); r.code != 200 || r.body["status"] != "rejected" {
		t.Fatalf("reject: %d %v", r.code, r.body)
	}
	if st, reason := f.str(t, `SELECT status FROM questions WHERE id=$1`, q1), f.str(t, `SELECT status_reason FROM questions WHERE id=$1`, q1); st != "deactivated" || reason != "subject_rejected" {
		t.Fatalf("after reject: %s %s", st, reason)
	}
	if n := f.credits(t, f.anna); n != 3 {
		t.Fatalf("credit not refunded: %d", n)
	}
	if n := e.count(`SELECT count(*) FROM question_messages WHERE question_id=$1 AND kind='subject_rejected' AND body LIKE '%Lieber nicht%'`, q1); n != 1 {
		t.Fatalf("messages: %d", n)
	}
	if r = e.do("GET", "/api/me", nil, f.cb); r.body["questionsAboutMe"] != float64(0) {
		t.Fatalf("open after reject: %v", r.body["questionsAboutMe"])
	}
	if r = e.do("POST", "/api/me/questions-about-me/"+q1, map[string]any{"action": "accept"}, f.cb); r.code != 400 || r.body["error"] != "already_decided" {
		t.Fatalf("accept after reject: %d %v", r.code, r.body)
	}
	if r = e.do("POST", "/api/admin/questions/"+q1+"/status", map[string]any{"status": "active"}, f.cadm); r.code != 409 || r.body["error"] != "subject_rejected" {
		t.Fatalf("staff reactivation: %d %v", r.code, r.body)
	}
	if r = e.do("PUT", "/api/questions/"+q1, otherQ(nil, "Wer ist schon einmal Bungee gesprungen?"), f.ca); r.code != 409 {
		t.Fatalf("edit after reject: %d %v", r.code, r.body)
	}
	if r = e.do("DELETE", "/api/questions/"+q1, nil, f.ca); r.code != 200 || f.credits(t, f.anna) != 3 {
		t.Fatalf("delete refunded twice: %d credits %d", r.code, f.credits(t, f.anna))
	}

	// about Jonas (no login): no decision needed
	r = e.do("POST", "/api/questions", otherQ(f.jonas, "Wer hat beim Sackhüpfen gewonnen?"), f.ca)
	if r.code != 201 {
		t.Fatalf("create (no login): %d %v", r.code, r.body)
	}
	if q := r.body["id"].(string); f.process(t, q) != "active" || f.str(t, `SELECT subject_status FROM questions WHERE id=$1`, q) != "" {
		t.Fatal("no-login subject: not active or has a subject status")
	}

	// about Bob again: accepted; Bob's opt-out switches it off, opting in brings it back
	r = e.do("POST", "/api/questions", otherQ(f.bobP, "Wer kann am besten jonglieren?"), f.ca)
	if r.code != 201 {
		t.Fatalf("create 3: %d %v", r.code, r.body)
	}
	q3 := r.body["id"].(string)
	f.process(t, q3)
	if r = e.do("POST", "/api/me/questions-about-me/"+q3, map[string]any{"action": "accept"}, f.cb); r.code != 200 {
		t.Fatalf("accept: %d %v", r.code, r.body)
	}
	if st := f.str(t, `SELECT subject_status FROM questions WHERE id=$1`, q3); st != "accepted" {
		t.Fatalf("accepted: %s", st)
	}
	if r = e.do("PUT", "/api/settings", map[string]any{"locale": "de", "theme": "system", "userOptOut": true}, f.cb); r.code != 200 {
		t.Fatalf("opt out: %d %v", r.code, r.body)
	}
	if st, reason := f.str(t, `SELECT status FROM questions WHERE id=$1`, q3), f.str(t, `SELECT status_reason FROM questions WHERE id=$1`, q3); st != "deactivated" || reason != "subject_opted_out" {
		t.Fatalf("after opt-out: %s %s", st, reason)
	}
	if r = e.do("PUT", "/api/settings", map[string]any{"locale": "de", "theme": "system", "userOptOut": false}, f.cb); r.code != 200 {
		t.Fatalf("opt in: %d %v", r.code, r.body)
	}
	if st := f.str(t, `SELECT status FROM questions WHERE id=$1`, q3); st != "active" {
		t.Fatalf("after opt-in: %s", st)
	}
}

// TestDetectSubject: the editor preflight maps the AI's answer to a visible person (fake provider: name/alias match);
// opted-out and excluded persons never match; company tenants are refused.
func TestDetectSubject(t *testing.T) {
	f := newAboutFix(t)
	e := f.e
	r := e.do("POST", "/api/questions/detect-subject", map[string]any{"text": "Welche Farbe hat das Auto von Jonas?"}, f.ca)
	if r.code != 200 || r.body["aboutPerson"] != true || r.body["personId"] != f.jonas || r.body["personName"] != "Jonas Kern" {
		t.Fatalf("detect: %d %v", r.code, r.body)
	}
	for _, text := range []string{"Wer von uns war schon in Japan?", "Wo hat Carl studiert?", "Wo hat Erik gearbeitet?"} {
		if r = e.do("POST", "/api/questions/detect-subject", map[string]any{"text": text, "options": []string{"a", "b"}}, f.ca); r.code != 200 || r.body["aboutPerson"] != false {
			t.Errorf("%q: %d %v", text, r.code, r.body)
		}
	}
	if r = e.do("POST", "/api/questions/detect-subject", map[string]any{"text": ""}, f.ca); r.code != 400 {
		t.Errorf("empty text: %d", r.code)
	}
	co := e.tenant(store.TenantActive, false)
	coUser := e.user(co, "co-detect@x.test", store.RolePlayer)
	cc := e.sessionFor(co, coUser, store.RolePlayer).cookies[0]
	if r = e.do("POST", "/api/questions/detect-subject", map[string]any{"text": "Wo hat Jonas studiert?"}, cc); r.code != 403 || r.body["error"] != "edition" {
		t.Errorf("company tenant: %d %v", r.code, r.body)
	}
}

func suggestionBody(text string) map[string]any {
	return map[string]any{"lang": "de", "text": text, "answerType": "text", "correctIndex": 0, "answers": []map[string]any{
		{"mode": "fixed", "de": "Rot"}, {"mode": "fixed", "de": "Blau"}, {"mode": "fixed", "de": "Grün"}, {"mode": "fixed", "de": "Gelb"}}}
}

// TestSuggestionEditAndConvert: the suggester lists and edits family question suggestions (re-moderated, points paid
// once); staff convert a family question into an own question ("other" about a person, or "personal"); a converted
// question is never reactivated or edited.
func TestSuggestionEditAndConvert(t *testing.T) {
	f := newAboutFix(t)
	e := f.e
	r := e.do("POST", "/api/company-questions/suggest", suggestionBody("Welche Farbe hatte das erste Familienauto?"), f.ca)
	if r.code != 201 {
		t.Fatalf("suggest: %d %v", r.code, r.body)
	}
	sg := r.body["id"].(string)
	if st := f.process(t, sg); st != "active" {
		t.Fatalf("suggestion after AI: %s", st)
	}
	points := e.count(`SELECT points FROM player_stats WHERE user_id=$1`, f.anna)
	r = e.do("GET", "/api/company-questions/mine", nil, f.ca)
	qs, _ := r.body["questions"].([]any)
	if len(qs) != 1 || qs[0].(map[string]any)["suggestionStatus"] != "accepted" || len(qs[0].(map[string]any)["options"].([]any)) != 4 || r.body["accepted"] != float64(1) {
		t.Fatalf("mine: %v", r.body)
	}
	// edit the accepted suggestion: back to pending, AI approves again, no second payout
	if r = e.do("PUT", "/api/company-questions/mine/"+sg, suggestionBody("Welche Farbe hatte das allererste Familienauto?"), f.cb); r.code != 404 {
		t.Fatalf("someone else edits: %d", r.code)
	}
	if r = e.do("PUT", "/api/company-questions/mine/"+sg, suggestionBody("Welche Farbe hatte das allererste Familienauto?"), f.ca); r.code != 200 {
		t.Fatalf("edit: %d %v", r.code, r.body)
	}
	if st := f.str(t, `SELECT status FROM questions WHERE id=$1`, sg); st != "pending" {
		t.Fatalf("after edit: %s", st)
	}
	if st := f.process(t, sg); st != "active" || f.str(t, `SELECT suggestion_status FROM questions WHERE id=$1`, sg) != "accepted" {
		t.Fatalf("re-moderation: %s", st)
	}
	if p := e.count(`SELECT points FROM player_stats WHERE user_id=$1`, f.anna); p != points {
		t.Fatalf("points paid twice: %d → %d", points, p)
	}
	if f.str(t, `SELECT text_de FROM questions WHERE id=$1`, sg) != "Welche Farbe hatte das allererste Familienauto?" {
		t.Fatal("text not updated")
	}

	// preview first (nothing written), then convert: text answers + the person it is about → "about someone else"
	// mode 2 (target freetext) of the suggester Anna with the same answers, the correct one first
	if r = e.do("POST", "/api/admin/company-questions/"+sg+"/convert?preview=1", map[string]any{"subjectPersonId": f.carlP}, f.cadm); r.code != 400 || r.body["error"] != "subject_opted_out" {
		t.Fatalf("convert to opted out: %d %v", r.code, r.body)
	}
	before := e.count(`SELECT count(*) FROM questions`)
	r = e.do("POST", "/api/admin/company-questions/"+sg+"/convert?preview=1", map[string]any{"subjectPersonId": f.bobP}, f.cadm)
	if r.code != 200 || r.body["category"] != "other" || r.body["target"] != "freetext" || r.body["ownerName"] != "Anna Kern" ||
		r.body["subjectName"] != "Bob Kern" {
		t.Fatalf("preview: %d %v", r.code, r.body)
	}
	if ans := r.body["answers"].([]any); len(ans) != 4 || ans[0].(map[string]any)["de"] != "Rot" || ans[0].(map[string]any)["correct"] != true {
		t.Fatalf("preview answers: %v", ans)
	}
	if e.count(`SELECT count(*) FROM questions`) != before || f.str(t, `SELECT status FROM questions WHERE id=$1`, sg) != "active" {
		t.Fatal("preview wrote something")
	}
	credits := f.credits(t, f.anna)
	r = e.do("POST", "/api/admin/company-questions/"+sg+"/convert", map[string]any{"subjectPersonId": f.bobP}, f.cadm)
	if r.code != 200 || r.body["category"] != "other" || r.body["ownerId"] != f.anna.String() {
		t.Fatalf("convert: %d %v", r.code, r.body)
	}
	nq := r.body["questionId"].(string)
	if st, sub := f.str(t, `SELECT status FROM questions WHERE id=$1`, nq), f.str(t, `SELECT subject_status FROM questions WHERE id=$1`, nq); st != "active" || sub != "open" {
		t.Fatalf("new question: %s %s", st, sub)
	}
	if f.str(t, `SELECT target FROM questions WHERE id=$1`, nq) != "freetext" || f.str(t, `SELECT options->0->>'de' FROM questions WHERE id=$1`, nq) != "Rot" ||
		f.str(t, `SELECT options->3->>'de' FROM questions WHERE id=$1`, nq) != "Gelb" {
		t.Fatal("answers not kept")
	}
	if f.str(t, `SELECT creator_id::text FROM questions WHERE id=$1`, nq) != f.anna.String() || f.credits(t, f.anna) != credits {
		t.Fatal("owner/credits")
	}
	if st, to := f.str(t, `SELECT status FROM questions WHERE id=$1`, sg), f.str(t, `SELECT converted_to::text FROM questions WHERE id=$1`, sg); st != "converted" || to != nq {
		t.Fatalf("old question: %s → %s", st, to)
	}
	if n := e.count(`SELECT count(*) FROM question_messages WHERE question_id=$1 AND body LIKE '%Bob Kern%'`, sg); n != 1 {
		t.Fatalf("message to the suggester: %d", n)
	}
	if r = e.do("GET", "/api/me", nil, f.cb); r.body["questionsAboutMe"] != float64(1) {
		t.Fatalf("subject not asked: %v", r.body["questionsAboutMe"])
	}
	r = e.do("GET", "/api/me/questions-about-me", nil, f.cb)
	if item := r.body["questions"].([]any)[0].(map[string]any); item["target"] != "freetext" ||
		item["options"].([]any)[0].(map[string]any)["de"] != "Rot" || item["options"].([]any)[0].(map[string]any)["kind"] != "text" {
		t.Fatalf("about-me item: %v", item)
	}
	// converted: never reactivated or edited
	for name, rr := range map[string]mtResp{
		"patch active": e.do("PATCH", "/api/admin/company-questions/"+sg, map[string]any{"active": true}, f.cadm),
		"admin status": e.do("POST", "/api/admin/questions/"+sg+"/status", map[string]any{"status": "active"}, f.cadm),
		"admin edit":   e.do("PUT", "/api/admin/company-questions/"+sg, suggestionBody("Welche Farbe hatte das Auto von Oma?"), f.cadm),
		"suggester":    e.do("PUT", "/api/company-questions/mine/"+sg, suggestionBody("Welche Farbe hatte das Auto von Oma?"), f.ca),
		"convert":      e.do("POST", "/api/admin/company-questions/"+sg+"/convert", map[string]any{"subjectPersonId": f.bobP}, f.cadm),
	} {
		if rr.code != 409 || rr.body["error"] != "question_converted" {
			t.Errorf("%s: %d %v", name, rr.code, rr.body)
		}
	}
	r = e.do("GET", "/api/company-questions/mine", nil, f.ca)
	if q := r.body["questions"].([]any)[0].(map[string]any); q["status"] != "converted" || q["convertedTo"] != nq {
		t.Fatalf("mine after convert: %v", q)
	}
	// soft delete + restore keeps it converted
	if r = e.do("DELETE", "/api/admin/company-questions/"+sg, nil, f.cadm); r.code != 200 {
		t.Fatalf("delete: %d %v", r.code, r.body)
	}
	if r = e.do("POST", "/api/admin/company-questions/"+sg+"/restore", nil, f.cadm); r.code != 200 || f.str(t, `SELECT status FROM questions WHERE id=$1`, sg) != "converted" {
		t.Fatalf("restore: %d %v", r.code, r.body)
	}

	// text answers without a subject (or about the owner herself) → a general question of Anna, same answers
	for i, body := range []map[string]any{{}, {"subjectPersonId": f.annaP}} {
		r = e.do("POST", "/api/company-questions/suggest", suggestionBody(fmt.Sprintf("Welche Farbe hatte das Fahrrad im Sommer 200%d?", i)), f.ca)
		sg2 := r.body["id"].(string)
		f.process(t, sg2)
		r = e.do("POST", "/api/admin/company-questions/"+sg2+"/convert", body, f.cadm)
		if r.code != 200 || r.body["category"] != "general" || r.body["subjectPersonId"] != nil {
			t.Fatalf("convert general %d: %d %v", i, r.code, r.body)
		}
		g := r.body["questionId"]
		if f.str(t, `SELECT target FROM questions WHERE id=$1`, g) != "freetext" || f.str(t, `SELECT options->0->>'de' FROM questions WHERE id=$1`, g) != "Rot" ||
			f.str(t, `SELECT subject_person_id::text FROM questions WHERE id=$1`, g) != "" || f.str(t, `SELECT creator_id::text FROM questions WHERE id=$1`, g) != f.anna.String() {
			t.Fatal("general: answers/owner/subject")
		}
	}
}

// personFamilyQuestion: a staff family question with person answers (correct first) – active right away.
func (f *aboutFix) personFamilyQuestion(t *testing.T, text string, correct string, others ...string) string {
	t.Helper()
	answers := []map[string]any{{"mode": "fixed", "ref": correct}}
	for _, o := range others {
		answers = append(answers, map[string]any{"mode": "fixed", "ref": o})
	}
	for len(answers) < 4 {
		answers = append(answers, map[string]any{"mode": "random"})
	}
	r := f.e.do("POST", "/api/admin/company-questions", map[string]any{"lang": "de", "text": text, "answerType": "person_name",
		"correctIndex": 0, "answers": answers}, f.cadm)
	if r.code != 201 && r.code != 200 {
		t.Fatalf("create family question: %d %v", r.code, r.body)
	}
	id := r.body["id"].(string)
	f.exec(t, `UPDATE questions SET status='active', suggested_by=$2 WHERE id=$1`, id, f.anna) // as if Anna suggested it
	return id
}

// TestConvertPersonAnswers: person answers keep working as before – the correct person is the subject ("other",
// options kept) or, when it is the owner's own person, a personal question; a staff-picked subject is ignored.
func TestConvertPersonAnswers(t *testing.T) {
	f := newAboutFix(t)
	e := f.e
	q := f.personFamilyQuestion(t, "Wer ist am liebsten im Garten?", f.bobP, f.jonas)
	r := e.do("POST", "/api/admin/company-questions/"+q+"/convert", map[string]any{"subjectPersonId": f.jonas}, f.cadm)
	if r.code != 200 || r.body["category"] != "other" || r.body["subjectPersonId"] != f.bobP {
		t.Fatalf("convert other: %d %v", r.code, r.body)
	}
	nq := r.body["questionId"]
	if f.str(t, `SELECT target FROM questions WHERE id=$1`, nq) != "person" || f.str(t, `SELECT options->0->>'ref' FROM questions WHERE id=$1`, nq) != f.bobP ||
		f.str(t, `SELECT options->1->>'ref' FROM questions WHERE id=$1`, nq) != f.jonas {
		t.Fatal("other: options not kept")
	}
	q2 := f.personFamilyQuestion(t, "Wer backt den besten Kuchen?", f.annaP, f.bobP)
	if r = e.do("POST", "/api/admin/company-questions/"+q2+"/convert", nil, f.cadm); r.code != 200 || r.body["category"] != "personal" {
		t.Fatalf("convert personal: %d %v", r.code, r.body)
	}
	if f.str(t, `SELECT options->0->>'kind' FROM questions WHERE id=$1`, r.body["questionId"]) != "self" {
		t.Fatal("personal: correct answer is not self")
	}
}

// TestReconvertFamilyQuestion: questions converted by the old rules (the picked person became the only correct answer,
// the text answers were dropped) are repaired in place – mode 2 when the old subject isn't the owner, general
// otherwise; the preview writes nothing, a second run reports unchanged; the MCP tools do the same.
func TestReconvertFamilyQuestion(t *testing.T) {
	f := newAboutFix(t)
	e := f.e
	broken := func(text string, subject string, category string) (string, string) {
		r := e.do("POST", "/api/company-questions/suggest", suggestionBody(text), f.ca)
		sg := r.body["id"].(string)
		f.process(t, sg)
		r = e.do("POST", "/api/admin/company-questions/"+sg+"/convert", nil, f.cadm)
		if r.code != 200 {
			t.Fatalf("convert: %d %v", r.code, r.body)
		}
		nq := r.body["questionId"].(string)
		// the old broken state
		if category == "other" {
			f.exec(t, `UPDATE questions SET category='other', target='person', subject_person_id=$2, subject_status='accepted',
				options=jsonb_build_array(jsonb_build_object('kind','person','ref',$3::text), '{"kind":"random"}'::jsonb,
				'{"kind":"random"}'::jsonb, '{"kind":"random"}'::jsonb) WHERE id=$1`, nq, subject, subject)
		} else {
			f.exec(t, `UPDATE questions SET category='personal', target='person', options='[{"kind":"self"},{"kind":"random"},
				{"kind":"random"},{"kind":"random"}]'::jsonb WHERE id=$1`, nq)
		}
		return sg, nq
	}
	sgOther, nqOther := broken("Welche Farbe hatte das erste Auto von Bob?", f.bobP, "other")
	sgSelf, nqSelf := broken("Welche Farbe hatte mein erstes Fahrrad?", "", "personal")

	r := e.do("GET", "/api/admin/company-questions/converted", nil, f.cadm)
	if list := r.body["questions"].([]any); r.code != 200 || len(list) != 2 || list[0].(map[string]any)["matchesNewRules"] != false {
		t.Fatalf("list: %d %v", r.code, r.body)
	}
	// preview: nothing written
	r = e.do("POST", "/api/admin/company-questions/"+sgOther+"/reconvert", map[string]any{"preview": true}, f.cadm)
	if r.code != 200 || r.body["category"] != "other" || r.body["target"] != "freetext" || r.body["unchanged"] != false ||
		r.body["subjectPersonId"] != f.bobP || r.body["answers"].([]any)[0].(map[string]any)["de"] != "Rot" {
		t.Fatalf("preview: %d %v", r.code, r.body)
	}
	if sug, _ := r.body["suggestedSubject"].(map[string]any); sug == nil || sug["personId"] != f.bobP {
		t.Fatalf("suggested subject: %v", r.body["suggestedSubject"])
	}
	if f.str(t, `SELECT target FROM questions WHERE id=$1`, nqOther) != "person" {
		t.Fatal("preview wrote")
	}
	r = e.do("POST", "/api/admin/company-questions/"+sgOther+"/reconvert", nil, f.cadm)
	if r.code != 200 || r.body["unchanged"] != false || r.body["questionId"] != nqOther {
		t.Fatalf("reconvert: %d %v", r.code, r.body)
	}
	if f.str(t, `SELECT target FROM questions WHERE id=$1`, nqOther) != "freetext" || f.str(t, `SELECT options->0->>'de' FROM questions WHERE id=$1`, nqOther) != "Rot" ||
		f.str(t, `SELECT subject_status FROM questions WHERE id=$1`, nqOther) != "accepted" || f.str(t, `SELECT category FROM questions WHERE id=$1`, nqOther) != "other" {
		t.Fatal("reconvert other: not repaired")
	}
	if r = e.do("POST", "/api/admin/company-questions/"+sgOther+"/reconvert", nil, f.cadm); r.code != 200 || r.body["unchanged"] != true {
		t.Fatalf("idempotent: %d %v", r.code, r.body)
	}

	// the owner as old subject → general; via MCP (admin mode required)
	c := connectMCP(t, e, f.cadm)
	if _, isErr, _ := c.tool(t, "list_converted_family_questions", map[string]any{}); !isErr {
		t.Fatal("admin mode off: list allowed")
	}
	c.tool(t, "admin_mode", map[string]any{"on": true})
	out, isErr, text := c.tool(t, "list_converted_family_questions", map[string]any{})
	if isErr || len(out["questions"].([]any)) != 2 {
		t.Fatalf("mcp list: %v %s", out, text)
	}
	out, isErr, text = c.tool(t, "preview_reconvert_family_question", map[string]any{"questionId": sgSelf})
	if isErr || out["category"] != "general" || out["unchanged"] != false || out["currentCategory"] != "personal" {
		t.Fatalf("mcp preview: %v %s", out, text)
	}
	if f.str(t, `SELECT category FROM questions WHERE id=$1`, nqSelf) != "personal" {
		t.Fatal("mcp preview wrote")
	}
	out, isErr, text = c.tool(t, "reconvert_family_question", map[string]any{"questionId": sgSelf})
	if isErr || out["category"] != "general" {
		t.Fatalf("mcp reconvert: %v %s", out, text)
	}
	if f.str(t, `SELECT category FROM questions WHERE id=$1`, nqSelf) != "general" || f.str(t, `SELECT target FROM questions WHERE id=$1`, nqSelf) != "freetext" ||
		f.str(t, `SELECT options->1->>'de' FROM questions WHERE id=$1`, nqSelf) != "Blau" || f.str(t, `SELECT status FROM questions WHERE id=$1`, nqSelf) != "active" {
		t.Fatal("mcp reconvert: not repaired")
	}
	if out, _, _ = c.tool(t, "reconvert_family_question", map[string]any{"questionId": sgSelf}); out["unchanged"] != true {
		t.Fatalf("mcp idempotent: %v", out)
	}
	out, _, _ = c.tool(t, "list_converted_family_questions", map[string]any{})
	for _, x := range out["questions"].([]any) {
		if x.(map[string]any)["matchesNewRules"] != true {
			t.Errorf("still mismatched: %v", x)
		}
	}
	// a family question that isn't converted can't be re-converted
	r = e.do("POST", "/api/company-questions/suggest", suggestionBody("Welche Farbe hatte das Boot von Opa?"), f.ca)
	if rr := e.do("POST", "/api/admin/company-questions/"+r.body["id"].(string)+"/reconvert", nil, f.cadm); rr.code != 400 || rr.body["error"] != "not_converted" {
		t.Fatalf("not converted: %d %v", rr.code, rr.body)
	}
}

// TestQuestionAboutOtherTextMode: creating a mode 2 question ("question about the person", text answers) – credit,
// live after the AI check, the subject is asked and sees the text answers, accept/reject, editing keeps the mode.
func TestQuestionAboutOtherTextMode(t *testing.T) {
	f := newAboutFix(t)
	e := f.e
	body := func(subject any, text string) map[string]any {
		return map[string]any{"category": "other", "target": "freetext", "subjectPersonId": subject, "lang": "de", "text": text,
			"answers": []string{"Karl", "Paul", "Max", "Otto"}, "correctIndex": 1}
	}
	if r := e.do("POST", "/api/questions", body(f.annaP, "Welche Farbe hatte mein erstes Fahrrad?"), f.ca); r.code != 400 || r.body["error"] != "subject_self" {
		t.Fatalf("self: %d %v", r.code, r.body)
	}
	r := e.do("POST", "/api/questions", body(f.bobP, "Welche Farbe hatte das erste Fahrrad von Bob?"), f.ca)
	if r.code != 201 {
		t.Fatalf("create: %d %v", r.code, r.body)
	}
	q := r.body["id"].(string)
	if f.credits(t, f.anna) != 2 || f.str(t, `SELECT target FROM questions WHERE id=$1`, q) != "freetext" ||
		f.str(t, `SELECT options->0->>'de' FROM questions WHERE id=$1`, q) != "Paul" || f.str(t, `SELECT subject_status FROM questions WHERE id=$1`, q) != "open" {
		t.Fatal("stored question")
	}
	if st := f.process(t, q); st != "active" {
		t.Fatalf("after AI: %s", st)
	}
	r = e.do("GET", "/api/me/questions-about-me", nil, f.cb)
	item := r.body["questions"].([]any)[0].(map[string]any)
	if opts := item["options"].([]any); item["target"] != "freetext" || len(opts) != 4 || opts[0].(map[string]any)["de"] != "Paul" || opts[0].(map[string]any)["correct"] != true {
		t.Fatalf("about-me: %v", item)
	}
	// editing keeps mode and subject
	edit := body(nil, "Welche Farbe hatte das allererste Fahrrad von Bob?")
	edit["category"], edit["target"] = "personal", "person"
	if r = e.do("PUT", "/api/questions/"+q, edit, f.ca); r.code != 200 {
		t.Fatalf("edit: %d %v", r.code, r.body)
	}
	if f.str(t, `SELECT target FROM questions WHERE id=$1`, q) != "freetext" || f.str(t, `SELECT category FROM questions WHERE id=$1`, q) != "other" ||
		f.str(t, `SELECT subject_person_id::text FROM questions WHERE id=$1`, q) != f.bobP {
		t.Fatal("edit changed mode/subject")
	}
	f.process(t, q)
	if r = e.do("POST", "/api/me/questions-about-me/"+q, map[string]any{"action": "reject"}, f.cb); r.code != 200 {
		t.Fatalf("reject: %d %v", r.code, r.body)
	}
	if st := f.str(t, `SELECT status FROM questions WHERE id=$1`, q); st != "deactivated" || f.credits(t, f.anna) != 3 {
		t.Fatalf("after reject: %s credits %d", st, f.credits(t, f.anna))
	}
}
