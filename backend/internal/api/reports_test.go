package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/store"
)

// reportEnv: tenant with an admin, a moderator, three players and a question creator.
type reportEnv struct {
	*manualEnv
	tn                      store.Tenant
	admin, mod, a, b, c, cr uuid.UUID
	adminC, modC            *http.Cookie
	aC, bC, cC              *http.Cookie
}

func newReportEnv(t *testing.T) *reportEnv {
	e := newManualEnv(t)
	dom := "rp-" + uuid.NewString()[:6] + ".test"
	tn := e.tenant(store.TenantActive, false, dom)
	r := &reportEnv{manualEnv: e, tn: tn}
	mk := func(name, role string) (uuid.UUID, *http.Cookie) {
		email := name + "@" + dom
		id := e.user(tn, email, role)
		return id, e.session(tn, id, role, email)
	}
	r.admin, r.adminC = mk("admin", store.RoleTenantAdmin)
	r.mod, r.modC = mk("mod", store.RoleModerator)
	r.a, r.aC = mk("anna", store.RolePlayer)
	r.b, r.bC = mk("ben", store.RolePlayer)
	r.c, r.cC = mk("cora", store.RolePlayer)
	r.cr, _ = mk("creator", store.RolePlayer)
	return r
}

// question creates an active personalized question of the creator (options: self + the given people).
func (r *reportEnv) question(refs ...uuid.UUID) uuid.UUID {
	r.t.Helper()
	ctx := context.Background()
	opts := []store.Option{{Kind: "self"}}
	for _, id := range refs {
		id := id
		opts = append(opts, store.Option{Kind: "user", Ref: &id})
	}
	for len(opts) < 4 {
		opts = append(opts, store.Option{Kind: "random"})
	}
	var id uuid.UUID
	if err := r.s.DB.InTenant(ctx, r.tn.ID, func(tx pgx.Tx) error {
		de, en := "Wer fährt Einrad?", "Who rides a unicycle?"
		var err error
		if id, err = store.CreateQuestion(ctx, tx, store.NewQuestion{TenantID: r.tn.ID, CreatorID: r.cr, Category: "personal",
			Target: "person", SourceLang: "de", TextDe: &de, TextEn: &en, Options: opts}); err != nil {
			return err
		}
		return store.SetQuestionStatus(ctx, tx, id, "active", nil)
	}); err != nil {
		r.t.Fatal(err)
	}
	return id
}

// instance stores an answered instance for user (personalized: qid; auto: template + subject).
func (r *reportEnv) instance(user uuid.UUID, qid *uuid.UUID, template string, subject uuid.UUID, answered bool, p store.StoredPayload) uuid.UUID {
	r.t.Helper()
	ctx := context.Background()
	n := store.NewInstance{TenantID: r.tn.ID, UserID: user, Kind: "personalized", QuestionID: qid, Payload: p}
	if qid == nil {
		n.Kind, n.Template, n.SubjectID = "auto", &template, &subject
	}
	if n.Payload.TextDe == "" {
		n.Payload.TextDe, n.Payload.TextEn = "Wer ist das?", "Who is this?"
	}
	for len(n.Payload.Options) < 4 {
		n.Payload.Options = append(n.Payload.Options, store.PayloadOption{De: "Option", En: "Option"})
	}
	var id uuid.UUID
	if err := r.s.DB.InTenant(ctx, r.tn.ID, func(tx pgx.Tx) error {
		var err error
		if id, err = store.InsertInstance(ctx, tx, n); err != nil || !answered {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE question_instances SET result='correct', answered_at=now(), chosen_index=0 WHERE id=$1`, id)
		return err
	}); err != nil {
		r.t.Fatal(err)
	}
	return id
}

func (r *reportEnv) report(c *http.Cookie, inst uuid.UUID, reason, comment string) mtResp {
	r.t.Helper()
	return r.do("POST", "/api/game/instance/"+inst.String()+"/report", map[string]any{"reason": reason, "comment": comment}, c)
}

func (r *reportEnv) questionStatus(id uuid.UUID) (status, reason string) {
	r.t.Helper()
	var rs *string
	if err := r.s.DB.Sys.QueryRow(context.Background(), `SELECT status, status_reason FROM questions WHERE id=$1`, id).Scan(&status, &rs); err != nil {
		r.t.Fatal(err)
	}
	if rs != nil {
		reason = *rs
	}
	return
}

// One report keeps the question online; a duplicate is rejected; the second person within 28 days takes it
// offline. Staff get an email (throttled per question), the reporter sees nothing about other people.
func TestReportSecondReporterTakesOffline(t *testing.T) {
	r := newReportEnv(t)
	q := r.question()
	ia := r.instance(r.a, &q, "", uuid.Nil, true, store.StoredPayload{})
	ib := r.instance(r.b, &q, "", uuid.Nil, true, store.StoredPayload{})

	res := r.report(r.aC, ia, "wrong", "Stimmt nicht mehr")
	if res.code != 200 || res.body["offline"] != false {
		t.Fatalf("first report: %d %v", res.code, res.body)
	}
	if st, _ := r.questionStatus(q); st != "active" {
		t.Fatalf("after one report: %s", st)
	}
	// email to admin + moderator (German, no user_settings → locale auto)
	m1, m2 := r.mail.wait(t, 1), r.mail.wait(t, 2)
	tos := m1.To + "," + m2.To
	if !strings.Contains(tos, "admin@") || !strings.Contains(tos, "mod@") {
		t.Fatalf("recipients: %s", tos)
	}
	if !strings.Contains(m1.Subject, "Frage gemeldet") || !strings.Contains(m1.Text, "Wer ist das?") ||
		!strings.Contains(m1.Text, "Stimmt nicht mehr") || !strings.Contains(m1.Text, "anna@") ||
		!strings.Contains(m1.Text, "http://app.test/admin/reports") {
		t.Fatalf("mail: %s\n%s", m1.Subject, m1.Text)
	}

	if res := r.report(r.aC, ia, "offensive", ""); res.code != 409 || res.body["error"] != "already_reported" {
		t.Fatalf("duplicate: %d %v", res.code, res.body)
	}
	res = r.report(r.bC, ib, "offensive", "")
	if res.code != 200 || res.body["offline"] != true {
		t.Fatalf("second report: %d %v", res.code, res.body)
	}
	if st, rs := r.questionStatus(q); st != "deactivated" || rs != "reported" {
		t.Fatalf("after second report: %s %s", st, rs)
	}
	time.Sleep(100 * time.Millisecond)
	if n := r.mail.count(); n != 2 {
		t.Fatalf("mail throttle: %d mails", n)
	}

	// admin list: one group with two reports, offline
	lr := r.do("GET", "/api/admin/reports", nil, r.modC)
	if lr.code != 200 || lr.body["openCount"] != float64(1) {
		t.Fatalf("list: %d %v", lr.code, lr.body)
	}
	g := lr.body["groups"].([]any)[0].(map[string]any)
	if g["key"] != "q:"+q.String() || g["kind"] != "personalized" || g["offline"] != true || len(g["reports"].([]any)) != 2 ||
		g["textDe"] != "Wer fährt Einrad?" {
		t.Fatalf("group: %v", g)
	}
	// each report carries the question as the reporter saw it: options, the correct and the chosen one, result
	asked, _ := g["reports"].([]any)[0].(map[string]any)["asked"].(map[string]any)
	if asked == nil || asked["textDe"] != "Wer ist das?" || asked["result"] != "correct" {
		t.Fatalf("asked: %v", asked)
	}
	if opts := asked["options"].([]any); len(opts) != 4 || opts[0].(map[string]any)["correct"] != true ||
		opts[0].(map[string]any)["chosen"] != true || opts[1].(map[string]any)["chosen"] != false {
		t.Fatalf("asked options: %v", opts)
	}
	// overview badge
	ov := r.do("GET", "/api/admin/overview", nil, r.adminC)
	found := false
	for _, x := range ov.body["tenants"].([]any) {
		c := x.(map[string]any)
		if c["tenantId"] == r.tn.ID.String() {
			found = c["openReports"] == float64(1)
		}
	}
	if !found {
		t.Fatalf("overview: %v", ov.body)
	}
}

// Reports 30 days apart don't add up.
func TestReportOutsideWindowStaysOnline(t *testing.T) {
	r := newReportEnv(t)
	q := r.question()
	ia := r.instance(r.a, &q, "", uuid.Nil, true, store.StoredPayload{})
	ib := r.instance(r.b, &q, "", uuid.Nil, true, store.StoredPayload{})
	if res := r.report(r.aC, ia, "wrong", ""); res.code != 200 {
		t.Fatalf("first: %d %v", res.code, res.body)
	}
	if _, err := r.s.DB.Sys.Exec(context.Background(), `UPDATE question_reports SET created_at=now() - interval '30 days' WHERE reporter_id=$1`, r.a); err != nil {
		t.Fatal(err)
	}
	if res := r.report(r.bC, ib, "wrong", ""); res.code != 200 || res.body["offline"] != false {
		t.Fatalf("second: %d %v", res.code, res.body)
	}
	if st, _ := r.questionStatus(q); st != "active" {
		t.Fatalf("status %s", st)
	}
}

// The reporter appears in the answer → offline immediately (option ref of a personalized question,
// subject of an auto-generated question, person in the proof list).
func TestReportReporterInAnswerTakesOfflineImmediately(t *testing.T) {
	r := newReportEnv(t)
	ctx := context.Background()
	// personalized question that names the reporter as an answer option
	q := r.question(r.a)
	ia := r.instance(r.a, &q, "", uuid.Nil, true, store.StoredPayload{})
	if res := r.report(r.aC, ia, "offensive", ""); res.code != 200 || res.body["offline"] != true {
		t.Fatalf("personalized: %d %v", res.code, res.body)
	}
	if st, rs := r.questionStatus(q); st != "deactivated" || rs != "reported" {
		t.Fatalf("status %s %s", st, rs)
	}
	if n := r.count(`SELECT count(*) FROM question_reports WHERE question_id=$1 AND reporter_in_answer AND took_offline`, q); n != 1 {
		t.Fatalf("report flags: %d", n)
	}

	// auto-generated question about the reporter (template photo_who, subject = reporter)
	ib := r.instance(r.b, nil, "photo_who", r.b, true, store.StoredPayload{})
	if res := r.report(r.bC, ib, "other", "Altes Foto"); res.code != 200 || res.body["offline"] != true {
		t.Fatalf("auto: %d %v", res.code, res.body)
	}
	if n := r.count(`SELECT count(*) FROM autogen_stats WHERE tenant_id=$1 AND template='photo_who' AND subject_id=$2
		AND disabled AND disabled_reason='reported'`, r.tn.ID, r.b); n != 1 {
		t.Fatal("autogen combination not disabled")
	}
	var disabled map[string]bool
	if err := r.s.DB.InTenant(ctx, r.tn.ID, func(tx pgx.Tx) error {
		var err error
		disabled, err = store.DisabledAutogen(ctx, tx)
		return err
	}); err != nil || !disabled["photo_who|"+r.b.String()] {
		t.Fatalf("DisabledAutogen: %v %v", disabled, err)
	}

	// person in an option (ref stored server-side by InsertInstance), other subject
	id := r.c
	ic := r.instance(r.c, nil, "name_photo", r.a, true, store.StoredPayload{InstancePayload: store.InstancePayload{
		Options: []store.PayloadOption{{De: "X", En: "X", Ref: &id}}}})
	if res := r.report(r.cC, ic, "wrong", ""); res.code != 200 || res.body["offline"] != true {
		t.Fatalf("option ref: %d %v", res.code, res.body)
	}
}

// Special questions: two reporters disable the special template; a moderator dismisses → enabled again.
// A single report on an auto-generated question can be confirmed (taken offline by the moderator).
func TestReportSpecialAndModeratorResolution(t *testing.T) {
	r := newReportEnv(t)
	ctx := context.Background()
	var sid uuid.UUID
	if err := r.s.DB.InTenant(ctx, r.tn.ID, func(tx pgx.Tx) error {
		var err error
		sid, err = store.InsertSpecial(ctx, tx, store.SpecialTemplate{TenantID: r.tn.ID, Kind: "count", Field: "given_name", Op: "equals",
			ValueMode: "sample", MinCount: 3, MinLevel: 1, TextDe: "Wie viele {value}?", TextEn: "How many {value}?", Source: "admin", Enabled: true})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	tmpl := game.SpecialPrefix + sid.String()
	key := "a:" + tmpl + "|" + sid.String()
	ia := r.instance(r.a, nil, tmpl, sid, true, store.StoredPayload{})
	ib := r.instance(r.b, nil, tmpl, sid, true, store.StoredPayload{})
	if res := r.report(r.aC, ia, "wrong", ""); res.code != 200 || res.body["offline"] != false {
		t.Fatalf("special 1: %d %v", res.code, res.body)
	}
	if res := r.report(r.bC, ib, "wrong", ""); res.code != 200 || res.body["offline"] != true {
		t.Fatalf("special 2: %d %v", res.code, res.body)
	}
	if n := r.count(`SELECT count(*) FROM special_templates WHERE id=$1 AND NOT enabled`, sid); n != 1 {
		t.Fatal("special not disabled")
	}
	// players may not see/handle reports
	if res := r.do("GET", "/api/admin/reports", nil, r.aC); res.code != 403 {
		t.Fatalf("player list: %d", res.code)
	}
	if res := r.do("POST", "/api/admin/reports/resolve", map[string]any{"key": key, "action": "dismiss"}, r.aC); res.code != 403 {
		t.Fatalf("player resolve: %d", res.code)
	}
	// moderator dismisses → template active again, reports dismissed
	if res := r.do("POST", "/api/admin/reports/resolve", map[string]any{"key": key, "action": "dismiss"}, r.modC); res.code != 200 || res.body["offline"] != false {
		t.Fatalf("dismiss: %d %v", res.code, res.body)
	}
	if n := r.count(`SELECT count(*) FROM special_templates WHERE id=$1 AND enabled`, sid); n != 1 {
		t.Fatal("special not re-enabled")
	}
	if n := r.count(`SELECT count(*) FROM question_reports WHERE question_key=$1 AND status='dismissed' AND resolved_by=$2`, key, r.mod); n != 2 {
		t.Fatalf("dismissed: %d", n)
	}
	if res := r.do("POST", "/api/admin/reports/resolve", map[string]any{"key": key, "action": "dismiss"}, r.modC); res.code != 404 {
		t.Fatalf("nothing open: %d", res.code)
	}
	if lr := r.do("GET", "/api/admin/reports?status=resolved", nil, r.modC); len(lr.body["groups"].([]any)) != 1 {
		t.Fatalf("resolved list: %v", lr.body)
	}

	// single report on an auto question → moderator confirms → disabled
	ic := r.instance(r.c, nil, "name_title", r.cr, true, store.StoredPayload{})
	if res := r.report(r.cC, ic, "wrong", "Titel veraltet"); res.code != 200 || res.body["offline"] != false {
		t.Fatalf("auto report: %d %v", res.code, res.body)
	}
	akey := "a:name_title|" + r.cr.String()
	if res := r.do("POST", "/api/admin/reports/resolve", map[string]any{"key": akey, "action": "confirm"}, r.modC); res.code != 200 || res.body["offline"] != true {
		t.Fatalf("confirm: %d %v", res.code, res.body)
	}
	if n := r.count(`SELECT count(*) FROM autogen_stats WHERE template='name_title' AND subject_id=$1 AND disabled AND disabled_reason='reported'`, r.cr); n != 1 {
		t.Fatal("confirm did not disable")
	}
}

// Dismissing reports of a personalized question reactivates it (only if reports took it offline).
func TestReportDismissReactivatesQuestion(t *testing.T) {
	r := newReportEnv(t)
	q := r.question()
	for _, u := range []struct {
		id uuid.UUID
		c  *http.Cookie
	}{{r.a, r.aC}, {r.b, r.bC}} {
		inst := r.instance(u.id, &q, "", uuid.Nil, true, store.StoredPayload{})
		if res := r.report(u.c, inst, "wrong", ""); res.code != 200 {
			t.Fatalf("report: %d %v", res.code, res.body)
		}
	}
	if st, _ := r.questionStatus(q); st != "deactivated" {
		t.Fatalf("status %s", st)
	}
	if res := r.do("POST", "/api/admin/reports/resolve", map[string]any{"key": "q:" + q.String(), "action": "dismiss"}, r.adminC); res.code != 200 {
		t.Fatalf("dismiss: %d %v", res.code, res.body)
	}
	if st, rs := r.questionStatus(q); st != "active" || rs != "" {
		t.Fatalf("after dismiss: %s %s", st, rs)
	}
	// a new single report after the dismissal doesn't count the dismissed ones
	ic := r.instance(r.c, &q, "", uuid.Nil, true, store.StoredPayload{})
	if res := r.report(r.cC, ic, "wrong", ""); res.code != 200 || res.body["offline"] != false {
		t.Fatalf("report after dismissal: %d %v", res.code, res.body)
	}
}

// Validation, foreign and unanswered instances.
func TestReportValidation(t *testing.T) {
	r := newReportEnv(t)
	q := r.question()
	ia := r.instance(r.a, &q, "", uuid.Nil, true, store.StoredPayload{})
	open := r.instance(r.a, &q, "", uuid.Nil, false, store.StoredPayload{})
	if res := r.report(r.bC, ia, "wrong", ""); res.code != 404 {
		t.Fatalf("foreign instance: %d %v", res.code, res.body)
	}
	if res := r.report(r.aC, uuid.New(), "wrong", ""); res.code != 404 {
		t.Fatalf("unknown instance: %d", res.code)
	}
	if res := r.report(r.aC, open, "wrong", ""); res.code != 409 || res.body["error"] != "not_answered" {
		t.Fatalf("unanswered: %d %v", res.code, res.body)
	}
	if res := r.report(r.aC, ia, "boring", ""); res.code != 400 || res.body["error"] != "bad_reason" {
		t.Fatalf("bad reason: %d %v", res.code, res.body)
	}
	if res := r.report(r.aC, ia, "other", "  "); res.code != 400 || res.body["error"] != "comment_required" {
		t.Fatalf("other without comment: %d %v", res.code, res.body)
	}
	if res := r.report(r.aC, ia, "wrong", strings.Repeat("ä", 501)); res.code != 400 || res.body["error"] != "comment_too_long" {
		t.Fatalf("long comment: %d %v", res.code, res.body)
	}
	if n := r.count(`SELECT count(*) FROM question_reports WHERE tenant_id=$1`, r.tn.ID); n != 0 {
		t.Fatalf("stored %d reports", n)
	}
}

// Privacy: purging a person's game data deletes their reports; resolved reports expire after the retention.
func TestReportPrivacy(t *testing.T) {
	r := newReportEnv(t)
	ctx := context.Background()
	q := r.question()
	ia := r.instance(r.a, &q, "", uuid.Nil, true, store.StoredPayload{})
	ib := r.instance(r.b, nil, "photo_who", r.cr, true, store.StoredPayload{})
	if res := r.report(r.aC, ia, "wrong", "x"); res.code != 200 {
		t.Fatal(res.body)
	}
	if res := r.report(r.bC, ib, "wrong", "y"); res.code != 200 {
		t.Fatal(res.body)
	}
	if _, err := r.s.Engine.PurgeGameData(ctx, r.tn.ID, r.a); err != nil {
		t.Fatal(err)
	}
	if n := r.count(`SELECT count(*) FROM question_reports WHERE reporter_id=$1`, r.a); n != 0 {
		t.Fatalf("reports after purge: %d", n)
	}
	// resolved more than 30 days ago → deleted by the nightly cleanup; open reports stay
	if res := r.do("POST", "/api/admin/reports/resolve", map[string]any{"key": "a:photo_who|" + r.cr.String(), "action": "dismiss"}, r.adminC); res.code != 200 {
		t.Fatal(res.body)
	}
	if _, err := r.s.DB.Sys.Exec(ctx, `UPDATE question_reports SET resolved_at=now() - interval '31 days' WHERE reporter_id=$1`, r.b); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.s.Engine.CleanupAnswers(ctx, r.tn.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	if n := r.count(`SELECT count(*) FROM question_reports WHERE tenant_id=$1`, r.tn.ID); n != 0 {
		t.Fatalf("reports after retention: %d", n)
	}
}

// ReporterInAnswer (unit): fallback for older instances via name/photo, creator of a personal question.
func TestReporterInAnswerFallbacks(t *testing.T) {
	photo := "photos/me.jpg"
	me := store.User{ID: uuid.New(), DisplayName: "Anna Alt", PhotoKey: &photo}
	inst := store.Instance{Kind: "auto"}
	byName := store.StoredPayload{InstancePayload: store.InstancePayload{Options: []store.PayloadOption{{De: "anna alt"}}}}
	byPhoto := store.StoredPayload{InstancePayload: store.InstancePayload{Options: []store.PayloadOption{{Image: photo}}}}
	proof := store.StoredPayload{Reveal: &store.Reveal{People: []store.RevealPerson{{ID: me.ID}}}}
	none := store.StoredPayload{InstancePayload: store.InstancePayload{Options: []store.PayloadOption{{De: "Ben"}}}}
	for name, p := range map[string]store.StoredPayload{"name": byName, "photo": byPhoto, "proof": proof} {
		if !game.ReporterInAnswer(me, inst, p, nil) {
			t.Errorf("%s: not detected", name)
		}
	}
	if game.ReporterInAnswer(me, inst, none, nil) {
		t.Error("false positive")
	}
	if !game.ReporterInAnswer(me, store.Instance{Kind: "personalized"}, none, &store.Question{CreatorID: me.ID, Category: "personal"}) {
		t.Error("creator not detected")
	}
}
