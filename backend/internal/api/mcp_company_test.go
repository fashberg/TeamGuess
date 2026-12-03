package api

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

// TestMCPCompany: company tenants – staff can connect, see only company + edition-neutral tools, the user data tools
// need admin mode and admin rights, set_user_overrides round trip; players can't connect.
func TestMCPCompany(t *testing.T) {
	u := newUDEnv(t)
	e := u.e
	if r := e.do("GET", "/api/me", nil, u.admin); r.code != 200 || r.body["mcpAvailable"] != true {
		t.Fatalf("admin me.mcpAvailable: %d %v", r.code, r.body["mcpAvailable"])
	}
	if r := e.do("GET", "/api/me/ai-connections", nil, u.admin); r.body["available"] != true {
		t.Fatalf("admin ai-connections: %v", r.body)
	}
	c := connectMCP(t, e, u.admin)

	_, init := c.rpc(t, "initialize", map[string]any{"protocolVersion": "2025-06-18"})
	res := init["result"].(map[string]any)
	if res["serverInfo"].(map[string]any)["name"] != "teamguess-company" || strings.Contains(strings.ToLower(res["instructions"].(string)), "family") {
		t.Errorf("initialize: %v", res)
	}
	_, list := c.rpc(t, "tools/list", nil)
	names := map[string]bool{}
	for _, x := range list["result"].(map[string]any)["tools"].([]any) {
		tool := x.(map[string]any)
		names[tool["name"].(string)] = true
		if d := strings.ToLower(tool["description"].(string)); strings.Contains(d, "family") {
			t.Errorf("family wording in company tool %s: %s", tool["name"], d)
		}
	}
	for _, n := range []string{"admin_mode", "search_users", "get_user_data", "set_user_overrides", "moderation_overview",
		"list_questions_to_review", "list_company_questions", "list_reports", "delete_question"} {
		if !names[n] {
			t.Errorf("company tool %s missing", n)
		}
	}
	for _, n := range []string{"search_people", "create_person", "family_tree", "set_photo", "list_family_questions",
		"family_moderation_queue", "merge_persons", "reconvert_family_question"} {
		if names[n] {
			t.Errorf("family tool %s listed in a company tenant", n)
		}
	}
	if _, resp := c.rpc(t, "tools/call", map[string]any{"name": "search_people", "arguments": map[string]any{}}); resp["error"] == nil {
		t.Errorf("family tool callable in a company tenant: %v", resp)
	}

	// admin mode off: clear hint
	if _, isErr, text := c.tool(t, "search_users", map[string]any{"query": "anna"}); !isErr || !strings.Contains(text, "admin_mode_off") {
		t.Fatalf("admin mode off: %v %s", isErr, text)
	}
	if _, isErr, text := c.tool(t, "admin_mode", map[string]any{"on": true}); isErr {
		t.Fatal(text)
	}
	out, isErr, text := c.tool(t, "search_users", map[string]any{"query": "SALES"})
	if isErr || out["total"] != float64(1) || out["users"].([]any)[0].(map[string]any)["id"] != u.anna.String() {
		t.Fatalf("search_users: %v %s", out, text)
	}
	// override title, location to empty, manager by email
	out, isErr, text = c.tool(t, "set_user_overrides", map[string]any{"userId": u.anna.String(),
		"fields": map[string]any{"jobTitle": "Lead", "location": nil, "managerId": u.boss2Email}})
	if isErr || out["ok"] != true {
		t.Fatalf("set_user_overrides: %s", text)
	}
	a := ovUser(t, e, u.tn, u.anna)
	if *a.JobTitle != "Lead" || a.Location != nil || a.ManagerID == nil || *a.ManagerID != u.boss2 {
		t.Fatalf("after set: %v %v %v", *a.JobTitle, a.Location, a.ManagerID)
	}
	out, isErr, text = c.tool(t, "get_user_data", map[string]any{"userId": u.anna.String()})
	if isErr || out["imported"].(map[string]any)["jobTitle"] != "Dev" || out["imported"].(map[string]any)["location"] != "Berlin" ||
		strings.Join(mtStrings(out["overridden"]), ",") != "jobTitle,location,managerId" {
		t.Fatalf("get_user_data: %s", text)
	}
	// clear the title only: back to the directory value, the other overrides stay
	if _, isErr, text = c.tool(t, "set_user_overrides", map[string]any{"userId": u.anna.String(), "clear": []string{"jobTitle"}}); isErr {
		t.Fatal(text)
	}
	a = ovUser(t, e, u.tn, u.anna)
	if _, ov := a.Overrides[store.OvJobTitle]; ov || *a.JobTitle != "Dev" || a.Location != nil || *a.ManagerID != u.boss2 {
		t.Fatalf("after clear: %v %v %v %v", a.Overrides, *a.JobTitle, a.Location, a.ManagerID)
	}
	if _, isErr, text = c.tool(t, "set_user_overrides", map[string]any{"userId": u.anna.String(), "fields": map[string]any{"displayName": ""}}); !isErr ||
		!strings.Contains(text, "display_name_required") {
		t.Errorf("empty display name: %s", text)
	}

	// moderators: may connect (moderation), but the user data tools need admin rights
	mod := e.user(u.tn, "mod."+uuid.NewString()[:6]+"@corp.test", store.RoleModerator)
	mc := connectMCP(t, e, e.sessionFor(u.tn, mod, store.RoleModerator).cookies[0])
	if _, isErr, text := mc.tool(t, "admin_mode", map[string]any{"on": true}); isErr {
		t.Fatal(text)
	}
	if _, isErr, text := mc.tool(t, "search_users", map[string]any{}); !isErr || !strings.Contains(text, "forbidden") {
		t.Errorf("moderator search_users: %s", text)
	}
	if _, isErr, text := mc.tool(t, "moderation_overview", map[string]any{}); isErr {
		t.Errorf("moderator overview: %s", text)
	}

	// a player can't authorize; a staff member demoted later loses the connection
	player := e.user(u.tn, "pl."+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)
	pc := e.sessionFor(u.tn, player, store.RolePlayer).cookies[0]
	if r := e.do("GET", "/api/me", nil, pc); r.body["mcpAvailable"] != false {
		t.Errorf("player me.mcpAvailable: %v", r.body["mcpAvailable"])
	}
	w := e.rawReq("POST", "/api/oauth/register", "application/json", `{"redirect_uris":["http://localhost:1/cb"]}`, nil)
	r := e.do("POST", "/api/oauth/authorize", map[string]any{"clientId": jsonBody(t, w)["client_id"], "redirectUri": "http://localhost:1/cb",
		"responseType": "code", "codeChallenge": testChallenge(), "codeChallengeMethod": "S256", "approve": true}, pc)
	if r.code != 403 || r.body["error"] != errMCPStaffOnly {
		t.Errorf("player authorize: %d %v", r.code, r.body)
	}
	if err := e.s.DB.InTenant(context.Background(), u.tn.ID, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), `UPDATE users SET role='player' WHERE id=$1`, mod)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if code, _ := mc.rpc(t, "ping", nil); code != 403 {
		t.Errorf("demoted moderator: %d", code)
	}
}
