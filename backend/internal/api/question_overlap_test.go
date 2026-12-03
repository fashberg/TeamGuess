package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// Own questions that duplicate an automatic question type: the editor preflight names the overlap, creating such a
// question is refused with a structured 422 auto_overlap; story questions on the same topic pass.
func TestOwnQuestionAutoOverlap(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	uid, cp := e.famPlayer(tn, "sina-overlap@fam.test")
	if r := e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Sina", "surname": "Overlap", "gender": "f",
		"birthDate": "1990-09-13"}, cp); r.code != 200 && r.code != 201 {
		t.Fatalf("self person: %d %v", r.code, r.body)
	}
	if _, err := e.s.DB.Sys.Exec(context.Background(), `INSERT INTO player_stats (user_id, tenant_id, credits) VALUES ($1,$2,5)
		ON CONFLICT (user_id) DO UPDATE SET credits=5`, uid, tn.ID); err != nil {
		t.Fatal(err)
	}
	text := "Wer hat am 13.09 Geburtstag?"
	r := e.do("POST", "/api/questions/overlap", map[string]any{"category": "personal", "target": "person", "text": text}, cp)
	ov, _ := r.body["overlap"].(map[string]any)
	if r.code != 200 || ov == nil || ov["hard"] != true || ov["source"] != "family_tree" || ov["exampleDe"] != "In welchem Monat hat Sina Overlap Geburtstag?" {
		t.Fatalf("preflight: %d %v", r.code, r.body)
	}
	q := map[string]any{"category": "personal", "target": "person", "lang": "de", "text": text,
		"distractors": []map[string]any{{"mode": "random"}, {"mode": "random"}, {"mode": "random"}}}
	r = e.do("POST", "/api/questions", q, cp)
	ov, _ = r.body["overlap"].(map[string]any)
	if r.code != 422 || r.body["error"] != "auto_overlap" || ov == nil || ov["template"] != "fam_birthday_month" {
		t.Fatalf("create: %d %v", r.code, r.body)
	}
	// confirming doesn't lift a hard refusal
	q["confirmOverlap"] = true
	if r = e.do("POST", "/api/questions", q, cp); r.code != 422 {
		t.Fatalf("confirmed hard overlap: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT count(*) FROM questions WHERE creator_id=$1`, uid); n != 0 {
		t.Fatalf("%d questions stored", n)
	}
	// a story on the same topic is fine
	story := "Wer hat an seinem 18. Geburtstag eine Weltreise gemacht?"
	if r = e.do("POST", "/api/questions/overlap", map[string]any{"category": "personal", "target": "person", "text": story}, cp); r.code != 200 || r.body["overlap"] != nil {
		t.Fatalf("story preflight: %d %v", r.code, r.body)
	}
	q["text"], q["confirmOverlap"] = story, false
	if r = e.do("POST", "/api/questions", q, cp); r.code != 201 {
		t.Fatalf("story create: %d %v", r.code, r.body)
	}
}

// Family question suggestions: the overlap check refuses them on submit (preflight with category "company"), the
// moderation job rejects older ones without an AI call and tells the suggester why; moderators must give a reason
// for every rejection, which reaches the suggester as a message.
func TestSuggestionAutoOverlapAndRejectionReasons(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.familyTenant(plans.Basic, false)
	uid, cp := e.famPlayer(tn, "sina-suggest@fam.test")
	admin := e.user(tn, "admin-suggest@fam.test", store.RoleTenantAdmin)
	ca := e.sessionFor(tn, admin, store.RoleTenantAdmin).cookies[0]
	self := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Sina", "surname": "Hartmann", "gender": "f",
		"birthDate": "1992-03-03"}, cp), "person")
	stefan := famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Stefan", "surname": "Hartmann", "gender": "m",
		"birthDate": "1960-05-05", "relation": map[string]any{"kind": "father", "otherId": self}}, cp), "person")
	famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Clara", "surname": "Hartmann", "gender": "f",
		"birthDate": "1962-07-07", "relation": map[string]any{"kind": "married", "otherId": stefan}}, cp), "person")
	if _, err := e.s.DB.Sys.Exec(ctx, `UPDATE family_relations SET civil_date='1988-06-01' WHERE tenant_id=$1 AND kind='partner'`, tn.ID); err != nil {
		t.Fatal(err)
	}
	e.s.Engine.InvalidateDirectory(tn.ID)

	suggestion := func(text string) map[string]any {
		return map[string]any{"lang": "de", "text": text, "answerType": "text", "correctIndex": 0, "answers": []map[string]any{
			{"mode": "fixed", "de": "64"}, {"mode": "fixed", "de": "58"}, {"mode": "fixed", "de": "70"}, {"mode": "fixed", "de": "61"}}}
	}
	// preflight + submit refused
	r := e.do("POST", "/api/questions/overlap", map[string]any{"category": "company", "text": "Wie alt ist Stefan Hartmann?"}, cp)
	if ov, _ := r.body["overlap"].(map[string]any); r.code != 200 || ov == nil || ov["hard"] != true || ov["template"] != "fam_age" {
		t.Fatalf("suggestion preflight: %d %v", r.code, r.body)
	}
	if r = e.do("POST", "/api/company-questions/suggest", suggestion("Wie alt ist Stefan Hartmann?"), cp); r.code != 422 || r.body["error"] != "auto_overlap" {
		t.Fatalf("suggest: %d %v", r.code, r.body)
	}

	// an older suggestion (before the check): the moderation job rejects it without AI and tells the suggester
	var old uuid.UUID
	if err := e.s.DB.Sys.QueryRow(ctx, `INSERT INTO questions (tenant_id, category, target, source_lang, text_de, options, status,
		suggested_by, suggestion_status, answer_type) VALUES ($1,'company','freetext','de','Wieviele Jahre sind Clara und Stefan verheiratet?',
		'[{"kind":"text","de":"38"},{"kind":"text","de":"30"},{"kind":"text","de":"25"},{"kind":"text","de":"40"}]','pending',$2,'pending','text') RETURNING id`,
		tn.ID, uid).Scan(&old); err != nil {
		t.Fatal(err)
	}
	if err := e.s.Engine.ProcessQuestion(ctx, tn.ID, old, true); err != nil {
		t.Fatal(err)
	}
	var st, reason, sst string
	if err := e.s.DB.Sys.QueryRow(ctx, `SELECT status, coalesce(status_reason,''), coalesce(suggestion_status,'') FROM questions WHERE id=$1`, old).
		Scan(&st, &reason, &sst); err != nil {
		t.Fatal(err)
	}
	if st != "rejected" || sst != "rejected" || !strings.Contains(reason, "automatisch gefragt") {
		t.Fatalf("old suggestion: %s %s %q", st, sst, reason)
	}
	if n := e.count(`SELECT count(*) FROM moderation_log WHERE question_id=$1`, old); n != 0 {
		t.Fatalf("AI was asked: %d log entries", n)
	}
	threads := func() []any {
		rec := e.raw("GET", "/api/me/question-messages", "", nil, cp)
		var out []any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); rec.Code != 200 || err != nil {
			t.Fatalf("threads: %d %s", rec.Code, rec.Body.String())
		}
		return out
	}
	th := threads()
	if len(th) != 1 {
		t.Fatalf("suggester threads: %v", th)
	}
	t0 := th[0].(map[string]any)
	m0 := t0["messages"].([]any)[0].(map[string]any)
	if t0["suggestion"] != true || m0["kind"] != "rejected" || !strings.Contains(m0["body"].(string), "automatisch gefragt") || m0["authorRole"] != "staff" {
		t.Fatalf("suggester thread: %v", t0)
	}
	// suggestions can't be deactivated by the suggester
	if r = e.do("POST", "/api/me/question-messages/"+old.String(), map[string]any{"action": "deactivate"}, cp); r.code != 409 {
		t.Fatalf("deactivate suggestion: %d %v", r.code, r.body)
	}
	// moderation lists carry the overlap
	r = e.do("GET", "/api/admin/company-questions", nil, ca)
	found := false
	for _, x := range r.body["questions"].([]any) {
		if m := x.(map[string]any); m["id"] == old.String() && m["autoOverlap"] != nil {
			found = true
		}
	}
	if !found {
		t.Fatalf("company list without autoOverlap: %v", r.body)
	}

	// moderators: no rejection without a reason
	r = e.do("POST", "/api/company-questions/suggest", suggestion("Wer hat das erste Familienfest organisiert?"), cp)
	if r.code != 201 {
		t.Fatalf("clean suggestion: %d %v", r.code, r.body)
	}
	id := r.body["id"].(string)
	if _, err := e.s.DB.Sys.Exec(ctx, `UPDATE questions SET status='review', status_reason='company_suggestion' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if r = e.do("POST", "/api/admin/questions/"+id+"/status", map[string]any{"status": "rejected"}, ca); r.code != 400 || r.body["error"] != "reason_required" {
		t.Fatalf("reject without reason: %d %v", r.code, r.body)
	}
	if r = e.do("POST", "/api/admin/questions/"+id+"/messages", map[string]any{"action": "reject"}, ca); r.code != 400 || r.body["error"] != "reason_required" {
		t.Fatalf("reject message without reason: %d %v", r.code, r.body)
	}
	if r = e.do("POST", "/api/admin/questions/"+id+"/messages", map[string]any{"action": "reject", "body": "Das wissen nur zwei Leute."}, ca); r.code != 200 {
		t.Fatalf("reject with reason: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT count(*) FROM questions WHERE id=$1 AND status='rejected' AND suggestion_status='rejected'`, id); n != 1 {
		t.Fatal("suggestion not rejected")
	}
	if th = threads(); len(th) != 2 {
		t.Fatalf("suggester threads after the moderator rejection: %v", th)
	}

	// 14+ flag: moderators change it alone (no status) or together with a status; admin views expose it
	if r = e.do("POST", "/api/admin/questions/"+id+"/status", map[string]any{"mature": true}, ca); r.code != 200 || r.body["mature"] != true {
		t.Fatalf("mature only: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT count(*) FROM questions WHERE id=$1 AND mature AND status='rejected'`, id); n != 1 {
		t.Fatal("mature flag not set or status changed")
	}
	if r = e.do("GET", "/api/admin/questions/"+id, nil, ca); r.code != 200 || r.body["question"].(map[string]any)["mature"] != true {
		t.Fatalf("admin question without mature: %d %v", r.code, r.body)
	}
	if r = e.do("POST", "/api/admin/questions/"+id+"/status", map[string]any{"status": "active", "mature": false}, ca); r.code != 200 {
		t.Fatalf("status + mature: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT count(*) FROM questions WHERE id=$1 AND NOT mature AND status='active'`, id); n != 1 {
		t.Fatal("status + mature not applied")
	}
	if r = e.do("POST", "/api/admin/questions/"+id+"/status", map[string]any{}, ca); r.code != 400 {
		t.Fatalf("empty status body: %d %v", r.code, r.body)
	}
}
