package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// TestMCPAdminMode: an admin's MCP connection acts as a player (visibility filter) until the admin_mode tool switches
// it on – per connection, not for the app; players neither see nor may call the tool.
func TestMCPAdminMode(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	adminID := e.user(tn, "admin-mcpmode@fam.test", store.RoleTenantAdmin)
	cadm := e.sessionFor(tn, adminID, store.RoleTenantAdmin).cookies[0]
	_, cp := e.famPlayer(tn, "player-mcpmode@fam.test")
	famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Ada", "surname": "Mode", "gender": "f"}, cadm), "person")
	// a stranger without any relation (admin panel entry: no "created by" anchor)
	zora := famID(t, e.do("POST", "/api/admin/family/persons", map[string]any{"givenName": "Zora", "surname": "Fremd", "gender": "f"}, cadm), "person")
	if _, err := e.s.DB.Sys.Exec(context.Background(), `UPDATE tenants SET settings = settings || '{"familyVisibility":{"enabled":true,"default":5,"max":5}}'::jsonb
		WHERE id=$1`, tn.ID); err != nil {
		t.Fatal(err)
	}
	e.s.invalidateTenant(tn.ID)

	c := connectMCP(t, e, cadm)
	hasTool := func(c *mcpClient) bool {
		_, list := c.rpc(t, "tools/list", nil)
		for _, x := range list["result"].(map[string]any)["tools"].([]any) {
			if x.(map[string]any)["name"] == "admin_mode" {
				return true
			}
		}
		return false
	}
	if !hasTool(c) {
		t.Fatal("admin: admin_mode tool missing")
	}
	if _, isErr, _ := c.tool(t, "get_person", map[string]any{"personId": zora}); !isErr {
		t.Fatal("admin mode off: stranger visible")
	}
	if out, isErr, text := c.tool(t, "admin_mode", map[string]any{}); isErr || out["adminMode"] != false {
		t.Fatalf("query: %v %s", out, text)
	}
	if out, isErr, text := c.tool(t, "admin_mode", map[string]any{"on": true}); isErr || out["adminMode"] != true {
		t.Fatalf("on: %v %s", out, text)
	}
	if out, isErr, text := c.tool(t, "get_person", map[string]any{"personId": zora}); isErr || out["person"].(map[string]any)["id"] != zora {
		t.Fatalf("admin mode on: %v %s", out, text)
	}
	// per connection: a second connection of the same admin stays off
	if _, isErr, _ := connectMCP(t, e, cadm).tool(t, "get_person", map[string]any{"personId": zora}); !isErr {
		t.Error("admin mode leaked to another connection")
	}
	if out, _, _ := c.tool(t, "admin_mode", map[string]any{"on": false}); out["adminMode"] != false {
		t.Fatalf("off: %v", out)
	}
	if _, isErr, _ := c.tool(t, "get_person", map[string]any{"personId": zora}); !isErr {
		t.Error("admin mode off again: stranger visible")
	}
	// players: no tool
	p := connectMCP(t, e, cp)
	if hasTool(p) {
		t.Error("player sees admin_mode")
	}
	if _, resp := p.rpc(t, "tools/call", map[string]any{"name": "admin_mode", "arguments": map[string]any{"on": true}}); resp["error"] == nil {
		t.Errorf("player may call admin_mode: %v", resp)
	}
}

// TestMCPModeration: the staff moderation tools – hidden for players, a helpful error while admin mode is off,
// question approve / reject (reason required, delivered to the creator), report reply + dismiss, family queue reject
// (reason required) + restore.
func TestMCPModeration(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	r := &reportEnv{manualEnv: e, tn: tn}
	r.cr, _ = e.famPlayer(tn, "creator-mcpmod@fam.test")
	var ca *http.Cookie
	r.a, ca = e.famPlayer(tn, "anna-mcpmod@fam.test")
	r.aC = ca
	modID := e.user(tn, "mod-mcpmod@fam.test", store.RoleModerator)
	cm := e.sessionFor(tn, modID, store.RoleModerator).cookies[0]

	modTools := []string{"moderation_overview", "list_questions_to_review", "list_family_questions", "get_question",
		"moderate_question", "list_reports", "get_report", "handle_report", "family_moderation_queue", "moderate_family_entry",
		"list_converted_family_questions", "preview_reconvert_family_question", "reconvert_family_question",
		"delete_question", "restore_question"}
	toolNames := func(c *mcpClient) map[string]bool {
		_, list := c.rpc(t, "tools/list", nil)
		out := map[string]bool{}
		for _, x := range list["result"].(map[string]any)["tools"].([]any) {
			out[x.(map[string]any)["name"].(string)] = true
		}
		return out
	}

	// players neither see nor call the moderation tools
	p := connectMCP(t, e, ca)
	names := toolNames(p)
	for _, n := range modTools {
		if names[n] {
			t.Errorf("player sees %s", n)
		}
	}
	if _, resp := p.rpc(t, "tools/call", map[string]any{"name": "moderation_overview", "arguments": map[string]any{}}); resp["error"] == nil {
		t.Errorf("player may call moderation_overview: %v", resp)
	}

	c := connectMCP(t, e, cm)
	names = toolNames(c)
	for _, n := range modTools {
		if !names[n] {
			t.Errorf("moderator misses %s", n)
		}
	}
	// admin mode off → the error tells the assistant what to do
	if _, isErr, text := c.tool(t, "moderation_overview", map[string]any{}); !isErr || !strings.Contains(text, "admin_mode_off") ||
		!strings.Contains(text, "admin_mode with on=true") {
		t.Fatalf("admin mode off: %v %s", isErr, text)
	}
	if _, isErr, text := c.tool(t, "admin_mode", map[string]any{"on": true}); isErr {
		t.Fatal(text)
	}

	// ---- questions ----
	q1, q2 := r.question(), r.question()
	r.setPending(q1)
	r.setPending(q2)
	if out, isErr, text := c.tool(t, "moderation_overview", map[string]any{}); isErr || out["questionsToReview"] != float64(2) ||
		out["familyQueue"] != float64(0) {
		t.Fatalf("overview: %v %s", out, text)
	}
	out, isErr, text := c.tool(t, "list_questions_to_review", map[string]any{})
	if isErr || out["total"] != float64(2) {
		t.Fatalf("list: %v %s", out, text)
	}
	if qs := out["questions"].([]any); qs[0].(map[string]any)["textDe"] != "Wer fährt Einrad?" {
		t.Fatalf("list item: %v", qs[0])
	}
	if out, isErr, text := c.tool(t, "get_question", map[string]any{"questionId": q1.String()}); isErr ||
		out["question"].(map[string]any)["status"] != "review" || len(out["question"].(map[string]any)["options"].([]any)) != 4 {
		t.Fatalf("get: %v %s", out, text)
	}
	if out, isErr, text := c.tool(t, "moderate_question", map[string]any{"questionId": q1.String(), "action": "approve"}); isErr || out["status"] != "active" {
		t.Fatalf("approve: %v %s", out, text)
	}
	// soft delete + restore (comes back deactivated)
	if out, isErr, text := c.tool(t, "delete_question", map[string]any{"questionId": q1.String()}); isErr || out["purgeAt"] == nil {
		t.Fatalf("delete_question: %v %s", out, text)
	}
	if n := e.count(`SELECT count(*) FROM questions WHERE id=$1 AND status='deleted'`, q1); n != 1 {
		t.Error("question not soft-deleted")
	}
	if out, isErr, text := c.tool(t, "restore_question", map[string]any{"questionId": q1.String()}); isErr || out["ok"] != true {
		t.Fatalf("restore_question: %v %s", out, text)
	}
	if n := e.count(`SELECT count(*) FROM questions WHERE id=$1 AND status='deactivated'`, q1); n != 1 {
		t.Error("restored question not deactivated")
	}
	if _, err := e.s.DB.Sys.Exec(context.Background(), `UPDATE questions SET status='active' WHERE id=$1`, q1); err != nil {
		t.Fatal(err)
	}
	if st, _ := r.questionStatus(q1); st != "active" {
		t.Fatalf("after approve: %s", st)
	}
	if _, isErr, text := c.tool(t, "moderate_question", map[string]any{"questionId": q2.String(), "action": "reject"}); !isErr ||
		!strings.Contains(text, "reason_required") {
		t.Fatalf("reject without reason: %v %s", isErr, text)
	}
	if st, _ := r.questionStatus(q2); st != "review" {
		t.Fatalf("rejected without reason: %s", st)
	}
	if _, isErr, text := c.tool(t, "moderate_question", map[string]any{"questionId": q2.String(), "action": "reject",
		"reason": "Bitte ohne Spitznamen."}); isErr {
		t.Fatalf("reject: %s", text)
	}
	if st, rs := r.questionStatus(q2); st != "rejected" || rs != "admin" {
		t.Fatalf("after reject: %s %s", st, rs)
	}
	out, _, _ = c.tool(t, "get_question", map[string]any{"questionId": q2.String()})
	if msgs, _ := out["messages"].([]any); len(msgs) != 1 || msgs[0].(map[string]any)["body"] != "Bitte ohne Spitznamen." {
		t.Fatalf("rejection message: %v", out)
	}

	// family question suggestion by a player: listed under moderate, no deactivate, approve accepts it
	var sg uuid.UUID
	if err := e.s.DB.Sys.QueryRow(context.Background(), `INSERT INTO questions (tenant_id, category, target, source_lang, text_de, options, status,
		suggested_by, suggestion_status, answer_type) VALUES ($1,'company','freetext','de','Wie heißt Omas Hund?',
		'[{"kind":"text","de":"Bello"},{"kind":"text","de":"Rex"},{"kind":"text","de":"Fiffi"},{"kind":"text","de":"Hasso"}]','review',$2,'pending','text') RETURNING id`,
		tn.ID, r.a).Scan(&sg); err != nil {
		t.Fatal(err)
	}
	out, isErr, text = c.tool(t, "list_family_questions", map[string]any{})
	if isErr || out["total"] != float64(1) || out["questions"].([]any)[0].(map[string]any)["suggestedBy"] == nil {
		t.Fatalf("family questions: %v %s", out, text)
	}
	if _, isErr, text := c.tool(t, "moderate_question", map[string]any{"questionId": sg.String(), "action": "deactivate"}); !isErr ||
		!strings.Contains(text, "reject") {
		t.Fatalf("deactivate suggestion: %v %s", isErr, text)
	}
	if _, isErr, text := c.tool(t, "moderate_question", map[string]any{"questionId": sg.String(), "action": "approve"}); isErr {
		t.Fatalf("approve suggestion: %s", text)
	}
	if n := e.count(`SELECT count(*) FROM questions WHERE id=$1 AND status='active' AND suggestion_status='accepted'`, sg); n != 1 {
		t.Fatal("suggestion not accepted")
	}

	// ---- reports ----
	q3 := r.question()
	ia := r.instance(r.a, &q3, "", uuid.Nil, true, store.StoredPayload{})
	if res := r.report(ca, ia, "wrong", "Stimmt nicht mehr"); res.code != 200 {
		t.Fatalf("report: %d %v", res.code, res.body)
	}
	out, isErr, text = c.tool(t, "list_reports", map[string]any{})
	if isErr || out["total"] != float64(1) {
		t.Fatalf("reports: %v %s", out, text)
	}
	grp := out["groups"].([]any)[0].(map[string]any)
	rid := grp["reports"].([]any)[0].(map[string]any)["id"].(string)
	if out, isErr, text := c.tool(t, "get_report", map[string]any{"reportId": rid}); isErr ||
		out["report"].(map[string]any)["comment"] != "Stimmt nicht mehr" || out["question"].(map[string]any)["key"] != grp["key"] {
		t.Fatalf("get report: %v %s", out, text)
	}
	if _, isErr, text := c.tool(t, "handle_report", map[string]any{"action": "reply", "reportId": rid, "message": "Danke, wir prüfen das."}); isErr {
		t.Fatalf("reply: %s", text)
	}
	if n := e.count(`SELECT count(*) FROM report_messages WHERE report_id=$1`, rid); n != 1 {
		t.Fatalf("report messages: %d", n)
	}
	if rp := grp["reports"].([]any)[0].(map[string]any); rp["lostPoints"] != float64(0) || rp["rewardPoints"] != nil {
		t.Fatalf("report loss fields: %v", rp)
	}
	// a bug that is fixed now: dismiss with justified → finder's fee for the reporter
	if out, isErr, text := c.tool(t, "handle_report", map[string]any{"action": "dismiss", "reportId": rid, "justified": true}); isErr ||
		out["questionOffline"] != false || out["justified"] != true || out["rewardedReporters"] != float64(1) || out["rewardPoints"] != float64(250) {
		t.Fatalf("dismiss: %v %s", out, text)
	}
	if n := e.count(`SELECT count(*) FROM question_reports WHERE id=$1 AND status='dismissed' AND reward_points=250`, rid); n != 1 {
		t.Fatal("report not dismissed/rewarded")
	}

	// ---- family moderation queue ----
	annaP := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Weber", "gender": "f"}, ca), "person")
	klaus := famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Klaus", "surname": "Weber", "gender": "m",
		"relation": map[string]any{"kind": "father", "otherId": annaP}}, ca), "person")
	out, isErr, text = c.tool(t, "family_moderation_queue", map[string]any{})
	if isErr || out["count"].(float64) < 1 {
		t.Fatalf("queue: %v %s", out, text)
	}
	inQueue := func(out map[string]any) bool {
		for _, it := range out["items"].([]any) {
			if m := it.(map[string]any); m["type"] == "person" && m["id"] == klaus {
				return true
			}
		}
		return false
	}
	if !inQueue(out) {
		t.Fatalf("klaus not queued: %v", out)
	}
	if _, isErr, text := c.tool(t, "moderate_family_entry", map[string]any{"action": "reject", "type": "person", "id": klaus}); !isErr ||
		!strings.Contains(text, "reason_required") {
		t.Fatalf("reject without reason: %v %s", isErr, text)
	}
	if _, isErr, text := c.tool(t, "moderate_family_entry", map[string]any{"action": "reject", "type": "person", "id": klaus,
		"reason": "Doppelt eingetragen"}); isErr {
		t.Fatalf("reject: %s", text)
	}
	if out, _, _ := c.tool(t, "family_moderation_queue", map[string]any{}); inQueue(out) {
		t.Fatal("rejected person still queued")
	}
	out, isErr, text = c.tool(t, "family_moderation_queue", map[string]any{"view": "rejected"})
	if isErr || len(out["items"].([]any)) != 1 {
		t.Fatalf("rejected: %v %s", out, text)
	}
	rj := out["items"].([]any)[0].(map[string]any)
	if rj["reason"] != "Doppelt eingetragen" || rj["targetId"] != klaus || rj["restorable"] != true {
		t.Fatalf("rejection: %v", rj)
	}
	if _, isErr, text := c.tool(t, "moderate_family_entry", map[string]any{"action": "restore", "id": rj["id"]}); isErr {
		t.Fatalf("restore: %s", text)
	}
	if out, _, _ := c.tool(t, "family_moderation_queue", map[string]any{}); !inQueue(out) {
		t.Fatalf("restored person not queued: %v", out)
	}

	// ---- merge a duplicate ----
	dup := famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Klaus", "surname": "Weber", "gender": "m",
		"profession": "Vertriebler", "relation": map[string]any{"kind": "friend", "otherId": annaP}}, ca), "person")
	if _, isErr, text := c.tool(t, "merge_persons", map[string]any{"duplicateId": dup, "intoId": dup}); !isErr || !strings.Contains(text, "must differ") {
		t.Fatalf("merge into itself: %s", text)
	}
	if _, isErr, text := c.tool(t, "merge_persons", map[string]any{"duplicateId": dup, "intoId": klaus}); !isErr || !strings.Contains(text, "forbidden") {
		t.Fatalf("merge as moderator: %s", text) // admins only
	}
	admID := e.user(tn, "adm-mcpmod@fam.test", store.RoleTenantAdmin)
	ac := connectMCP(t, e, e.sessionFor(tn, admID, store.RoleTenantAdmin).cookies[0])
	if _, isErr, text := ac.tool(t, "admin_mode", map[string]any{"on": true}); isErr {
		t.Fatalf("admin mode: %s", text)
	}
	if _, isErr, text := ac.tool(t, "merge_persons", map[string]any{"duplicateId": dup, "intoId": klaus}); isErr {
		t.Fatalf("merge: %s", text)
	}
	if n := e.count(`SELECT count(*) FROM family_persons WHERE id=$1 AND deleted_at IS NULL`, dup); n != 0 {
		t.Fatal("duplicate still there")
	}
	if n := e.count(`SELECT count(*) FROM family_persons WHERE id=$1 AND profession='Vertriebler'`, klaus); n != 1 {
		t.Fatal("empty field not filled from the duplicate")
	}
	if n := e.count(`SELECT count(*) FROM family_relations WHERE kind='friend' AND deleted_at IS NULL AND $1 IN (a_id, b_id)`, klaus); n != 1 {
		t.Fatal("relation not moved")
	}
}
