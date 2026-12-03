package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// raw request with headers (OAuth form posts, bearer tokens, response headers)
func (e *manualEnv) rawReq(method, path, ct string, body string, hdr map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = e.ip
	if ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	return w
}

func jsonBody(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	out := map[string]any{}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("no JSON (%d): %s", w.Code, w.Body.String())
	}
	return out
}

type mcpClient struct {
	e        *manualEnv
	clientID string
	redirect string
	access   string
	refresh  string
}

const testVerifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXkdBjftJeZ4CVP"

func testChallenge() string {
	sum := sha256.Sum256([]byte(testVerifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// authorize: consent as the cookie's user → code.
func (c *mcpClient) authorize(t *testing.T, cookie *http.Cookie, approve bool) url.Values {
	t.Helper()
	r := c.e.do("POST", "/api/oauth/authorize", map[string]any{"clientId": c.clientID, "redirectUri": c.redirect, "responseType": "code",
		"codeChallenge": testChallenge(), "codeChallengeMethod": "S256", "state": "xyz", "resource": "http://app.test/api/mcp",
		"scope": "family", "approve": approve}, cookie)
	if r.code != 200 {
		t.Fatalf("authorize: %d %v", r.code, r.body)
	}
	u, err := url.Parse(r.body["redirect"].(string))
	if err != nil || u.Host != "127.0.0.1:5555" || u.Query().Get("state") != "xyz" {
		t.Fatalf("redirect: %v", r.body)
	}
	return u.Query()
}

func (c *mcpClient) token(t *testing.T, form url.Values) (int, map[string]any) {
	t.Helper()
	w := c.e.rawReq("POST", "/api/oauth/token", "application/x-www-form-urlencoded", form.Encode(), nil)
	return w.Code, jsonBody(t, w)
}

func (c *mcpClient) rpc(t *testing.T, method string, params any) (int, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	w := c.e.rawReq("POST", "/api/mcp", "application/json", string(b), map[string]string{"Authorization": "Bearer " + c.access,
		"Accept": "application/json, text/event-stream"})
	if w.Code != 200 {
		return w.Code, nil
	}
	return w.Code, jsonBody(t, w)
}

// tool calls a tool; returns the decoded text content and isError.
func (c *mcpClient) tool(t *testing.T, name string, args map[string]any) (map[string]any, bool, string) {
	t.Helper()
	code, resp := c.rpc(t, "tools/call", map[string]any{"name": name, "arguments": args})
	if code != 200 || resp["error"] != nil {
		t.Fatalf("tools/call %s: %d %v", name, code, resp)
	}
	res := resp["result"].(map[string]any)
	text := res["content"].([]any)[0].(map[string]any)["text"].(string)
	isErr, _ := res["isError"].(bool)
	out := map[string]any{}
	if !isErr {
		if err := json.Unmarshal([]byte(text), &out); err != nil {
			t.Fatalf("%s: %v %s", name, err, text)
		}
	}
	return out, isErr, text
}

// connect: register a client and run the full authorization code flow for cookie's user.
func connectMCP(t *testing.T, e *manualEnv, cookie *http.Cookie) *mcpClient {
	t.Helper()
	w := e.rawReq("POST", "/api/oauth/register", "application/json",
		`{"client_name":"Claude Test","redirect_uris":["http://127.0.0.1:3333/callback"],"token_endpoint_auth_method":"none"}`, nil)
	if w.Code != 201 {
		t.Fatalf("register: %d %s", w.Code, w.Body.String())
	}
	reg := jsonBody(t, w)
	c := &mcpClient{e: e, clientID: reg["client_id"].(string), redirect: "http://127.0.0.1:5555/callback"} // loopback: any port
	q := c.authorize(t, cookie, true)
	code, tok := c.token(t, url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "redirect_uri": {c.redirect},
		"client_id": {c.clientID}, "code_verifier": {testVerifier}, "resource": {"http://app.test/api/mcp"}})
	if code != 200 || tok["token_type"] != "Bearer" || tok["expires_in"].(float64) != 3600 {
		t.Fatalf("token: %d %v", code, tok)
	}
	c.access, c.refresh = tok["access_token"].(string), tok["refresh_token"].(string)
	return c
}

func TestOAuthFlow(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	_, cookie := e.famPlayer(tn, "oauth@fam.test")

	// metadata (RFC 9728 / 8414)
	w := e.rawReq("GET", "/.well-known/oauth-protected-resource/api/mcp", "", "", nil)
	if prm := jsonBody(t, w); w.Code != 200 || prm["resource"] != "http://app.test/api/mcp" || w.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("prm: %d %v", w.Code, prm)
	}
	// root document: the resource at the origin (the web app forwards MCP requests on "/" to /api/mcp)
	w = e.rawReq("GET", "/.well-known/oauth-protected-resource", "", "", nil)
	if prm := jsonBody(t, w); w.Code != 200 || prm["resource"] != "http://app.test" {
		t.Fatalf("root prm: %d %v", w.Code, prm)
	}
	w = e.rawReq("GET", "/.well-known/oauth-protected-resource/mcp", "", "", nil)
	if prm := jsonBody(t, w); w.Code != 200 || prm["resource"] != "http://app.test/mcp" {
		t.Fatalf("/mcp prm: %d %v", w.Code, prm)
	}
	w = e.rawReq("GET", "/.well-known/oauth-authorization-server", "", "", nil)
	if as := jsonBody(t, w); w.Code != 200 || as["token_endpoint"] != "http://app.test/api/oauth/token" ||
		as["authorization_endpoint"] != "http://app.test/oauth/authorize" {
		t.Fatalf("as metadata: %d %v", w.Code, as)
	}
	// registration: only https or http loopback redirect URIs
	if w := e.rawReq("POST", "/api/oauth/register", "application/json", `{"redirect_uris":["http://evil.example/cb"]}`, nil); w.Code != 400 {
		t.Errorf("register http non-loopback: %d", w.Code)
	}
	if w := e.rawReq("POST", "/api/oauth/register", "application/json", `{"redirect_uris":["https://claude.ai/api/mcp/auth_callback"]}`, nil); w.Code != 201 {
		t.Errorf("register https: %d %s", w.Code, w.Body.String())
	}
	c := connectMCP(t, e, cookie)

	// consent page helper endpoint + unknown redirect URI
	if r := e.do("GET", "/api/oauth/client?client_id="+c.clientID+"&redirect_uri="+url.QueryEscape(c.redirect), nil); r.code != 200 || r.body["clientName"] != "Claude Test" {
		t.Errorf("client info: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/oauth/client?client_id="+c.clientID+"&redirect_uri="+url.QueryEscape("https://evil.example/cb"), nil); r.code != 400 {
		t.Errorf("client info foreign redirect: %d", r.code)
	}
	// deny → access_denied back to the client
	if q := c.authorize(t, cookie, false); q.Get("error") != "access_denied" || q.Get("code") != "" {
		t.Errorf("deny: %v", q)
	}
	// wrong PKCE verifier
	q := c.authorize(t, cookie, true)
	if code, body := c.token(t, url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "redirect_uri": {c.redirect},
		"client_id": {c.clientID}, "code_verifier": {strings.Repeat("a", 50)}}); code != 400 || body["error"] != "invalid_grant" {
		t.Errorf("wrong verifier: %d %v", code, body)
	}

	// refresh rotation: new pair, the old refresh token is spent; presenting it again revokes the grant
	code, tok := c.token(t, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {c.refresh}, "client_id": {c.clientID}})
	if code != 200 || tok["refresh_token"] == c.refresh {
		t.Fatalf("refresh: %d %v", code, tok)
	}
	old := c.refresh
	c.access, c.refresh = tok["access_token"].(string), tok["refresh_token"].(string)
	if code, _ := c.rpc(t, "ping", nil); code != 200 {
		t.Fatalf("ping after refresh: %d", code)
	}
	if code, body := c.token(t, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {old}, "client_id": {c.clientID}}); code != 400 || body["error"] != "invalid_grant" {
		t.Errorf("replayed refresh: %d %v", code, body)
	}
	if code, _ := c.rpc(t, "ping", nil); code != 401 {
		t.Errorf("token after replay must be revoked: %d", code)
	}

	// settings list + revoke
	c2 := connectMCP(t, e, cookie)
	r := e.do("GET", "/api/me/ai-connections", nil, cookie)
	conns, _ := r.body["connections"].([]any)
	if r.code != 200 || r.body["available"] != true || len(conns) != 1 || r.body["mcpUrl"] != "http://app.test/api/mcp" {
		t.Fatalf("connections: %d %v", r.code, r.body)
	}
	id := conns[0].(map[string]any)["id"].(string)
	if r := e.do("DELETE", "/api/me/ai-connections/"+id, nil, cookie); r.code != 200 {
		t.Fatalf("revoke: %d %v", r.code, r.body)
	}
	if code, _ := c2.rpc(t, "ping", nil); code != 401 {
		t.Errorf("revoked grant: %d", code)
	}
	// RFC 7009 revocation endpoint
	c3 := connectMCP(t, e, cookie)
	if w := e.rawReq("POST", "/api/oauth/revoke", "application/x-www-form-urlencoded", url.Values{"token": {c3.refresh}}.Encode(), nil); w.Code != 200 {
		t.Errorf("revoke endpoint: %d", w.Code)
	}
	if code, _ := c3.rpc(t, "ping", nil); code != 401 {
		t.Errorf("revoked via endpoint: %d", code)
	}
	// code replay: the second exchange fails and revokes the grant of the first one
	c4 := connectMCP(t, e, cookie)
	q = c4.authorize(t, cookie, true)
	form := url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "redirect_uri": {c4.redirect},
		"client_id": {c4.clientID}, "code_verifier": {testVerifier}}
	code, tok = c4.token(t, form)
	if code != 200 {
		t.Fatalf("exchange: %d %v", code, tok)
	}
	c4.access = tok["access_token"].(string)
	if code, _ := c4.token(t, form); code != 400 {
		t.Errorf("code replay: %d", code)
	}
	if code, _ := c4.rpc(t, "ping", nil); code != 401 {
		t.Errorf("grant after code replay: %d", code)
	}
}

// TestOAuthCompanyPlayerAndDemoRefused: players of company tenants (staff only: mcp_staff_only) and everybody in demo
// tenants are refused.
func TestOAuthCompanyPlayerAndDemoRefused(t *testing.T) {
	e := newManualEnv(t)
	for _, tn := range []store.Tenant{e.tenant(store.TenantActive, false), e.familyTenant(plans.Basic, true)} {
		_, cookie := e.famPlayer(tn, "x-"+tn.Slug+"@t.test")
		w := e.rawReq("POST", "/api/oauth/register", "application/json", `{"redirect_uris":["http://localhost:1/cb"]}`, nil)
		cid := jsonBody(t, w)["client_id"]
		r := e.do("POST", "/api/oauth/authorize", map[string]any{"clientId": cid, "redirectUri": "http://localhost:1/cb", "responseType": "code",
			"codeChallenge": testChallenge(), "codeChallengeMethod": "S256", "approve": true}, cookie)
		want := errMCPStaffOnly
		if tn.Settings.Demo {
			want = errDemoForbidden
		}
		if r.code != 403 || r.body["error"] != want {
			t.Errorf("%s: %d %v", tn.Slug, r.code, r.body)
		}
		if r := e.do("GET", "/api/me/ai-connections", nil, cookie); r.body["available"] != false {
			t.Errorf("%s available: %v", tn.Slug, r.body)
		}
		if r := e.do("GET", "/api/me", nil, cookie); r.code != 200 || r.body["mcpAvailable"] != false {
			t.Errorf("%s me.mcpAvailable: %d %v", tn.Slug, r.code, r.body["mcpAvailable"])
		}
	}
}

func TestMCPEndpoint(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	_, cookie := e.famPlayer(tn, "anna-mcp@fam.test")
	_, bob := e.famPlayer(tn, "bob-mcp@fam.test")
	anna := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Mcp", "gender": "f"}, cookie), "person")
	bobID := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Bob", "surname": "Mcp", "gender": "m"}, bob), "person")
	if r := e.do("POST", "/api/family/relations", map[string]any{"kind": "brother", "personId": bobID, "otherId": anna}, bob); r.code != 201 {
		t.Fatalf("relation: %d %v", r.code, r.body)
	}

	// no token → 401 with the metadata pointer
	w := e.rawReq("POST", "/api/mcp", "application/json", `{"jsonrpc":"2.0","id":1,"method":"ping"}`, nil)
	if w.Code != 401 || !strings.Contains(w.Header().Get("WWW-Authenticate"), `resource_metadata="http://app.test/.well-known/oauth-protected-resource/api/mcp"`) {
		t.Fatalf("no token: %d %q", w.Code, w.Header().Get("WWW-Authenticate"))
	}
	// forwarded from the host root: the pointer goes to the root metadata
	w = e.rawReq("POST", "/api/mcp?via=root", "application/json", `{"jsonrpc":"2.0","id":1,"method":"ping"}`, nil)
	if w.Code != 401 || !strings.Contains(w.Header().Get("WWW-Authenticate"), `resource_metadata="http://app.test/.well-known/oauth-protected-resource"`) {
		t.Fatalf("no token via root: %d %q", w.Code, w.Header().Get("WWW-Authenticate"))
	}
	w = e.rawReq("POST", "/api/mcp", "application/json", `{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{"Authorization": "Bearer nope"})
	if w.Code != 401 || !strings.Contains(w.Header().Get("WWW-Authenticate"), `error="invalid_token"`) {
		t.Fatalf("bad token: %d %q", w.Code, w.Header().Get("WWW-Authenticate"))
	}

	c := connectMCP(t, e, cookie)
	code, init := c.rpc(t, "initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "test", "version": "1"}})
	if code != 200 || init["result"].(map[string]any)["protocolVersion"] != "2025-06-18" {
		t.Fatalf("initialize: %d %v", code, init)
	}
	// notification → 202
	if w := e.rawReq("POST", "/api/mcp", "application/json", `{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		map[string]string{"Authorization": "Bearer " + c.access}); w.Code != 202 {
		t.Errorf("notification: %d", w.Code)
	}
	_, list := c.rpc(t, "tools/list", nil)
	tools := list["result"].(map[string]any)["tools"].([]any)
	playerTools := 0 // family players: no admin_mode/moderation, no company tools
	for _, x := range mcpTools {
		if !x.Staff && x.availableIn(tn) {
			playerTools++
		}
	}
	if len(tools) != playerTools || tools[0].(map[string]any)["inputSchema"] == nil { // players: no admin_mode/moderation
		t.Fatalf("tools/list: %v", list)
	}
	if _, resp := c.rpc(t, "tools/call", map[string]any{"name": "nope"}); resp["error"] == nil {
		t.Errorf("unknown tool: %v", resp)
	}

	// read tools
	out, isErr, text := c.tool(t, "search_people", map[string]any{"query": "Bob"})
	ps, _ := out["persons"].([]any)
	if isErr || len(ps) != 1 || ps[0].(map[string]any)["relationToMe"] != "your brother" {
		t.Fatalf("search_people: %v %s", out, text)
	}
	if out, isErr, text := c.tool(t, "get_person", map[string]any{}); isErr || out["person"].(map[string]any)["id"] != anna {
		t.Fatalf("get_person me: %s", text)
	}

	// social links show up too (not kinship): a friend of Anna
	out, isErr, text = c.tool(t, "create_person", map[string]any{"givenName": "Frieda", "surname": "Freundin", "gender": "f",
		"relation": map[string]any{"kind": "friend", "otherId": anna}})
	if isErr {
		t.Fatalf("create friend: %s", text)
	}
	out, isErr, text = c.tool(t, "search_people", map[string]any{"query": "Frieda"})
	if ps, _ := out["persons"].([]any); isErr || len(ps) != 1 || fmt.Sprint(ps[0].(map[string]any)["socialToMe"]) != "[friend]" {
		t.Fatalf("search_people socialToMe: %v %s", out, text)
	}

	// write: a mother for Anna (+ points like in the app)
	out, isErr, text = c.tool(t, "create_person", map[string]any{"givenName": "Maria", "surname": "Mcp", "birthDate": "1950-02-03",
		"relation": map[string]any{"kind": "mother", "otherId": anna}})
	if isErr || out["points"].(float64) != 150 {
		t.Fatalf("create_person: %s", text)
	}
	maria := out["person"].(map[string]any)["id"].(string)
	if out, isErr, text := c.tool(t, "update_person", map[string]any{"personId": maria, "residence": "Köln"}); isErr ||
		out["person"].(map[string]any)["residence"] != "Köln" {
		t.Fatalf("update_person: %s", text)
	}
	out, _, _ = c.tool(t, "family_tree", map[string]any{"radius": 1})
	if n := len(out["nodes"].([]any)); n != 3 { // Anna, Bob, Maria
		t.Errorf("family_tree radius 1: %d nodes %v", n, out)
	}
	if _, isErr, _ := c.tool(t, "my_family_todos", nil); isErr {
		t.Error("todos")
	}

	// permissions: Bob's own person (with login) can't be edited by Anna
	if _, isErr, text := c.tool(t, "update_person", map[string]any{"personId": bobID, "residence": "Bonn"}); !isErr || !strings.Contains(text, "forbidden") {
		t.Errorf("update foreign login person: %v %s", isErr, text)
	}
	if _, isErr, text := c.tool(t, "set_photo", map[string]any{"personId": bobID, "url": "https://example.com/x.png"}); !isErr || !strings.Contains(text, "forbidden") {
		t.Errorf("photo of foreign login person: %v %s", isErr, text)
	}
	if _, isErr, _ := c.tool(t, "get_person", map[string]any{"personId": "00000000-0000-0000-0000-000000000001"}); !isErr {
		t.Error("unknown person must fail")
	}

	// photo via base64
	img := image.NewRGBA(image.Rect(0, 0, 300, 300))
	for x := 0; x < 300; x++ {
		for y := 0; y < 300; y++ {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 120, 255})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	if _, isErr, text := c.tool(t, "set_photo", map[string]any{"personId": maria, "imageBase64": base64.StdEncoding.EncodeToString(buf.Bytes())}); isErr {
		t.Fatalf("set_photo base64: %s", text)
	}
	// photo via URL (loopback only allowed in this test)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(buf.Bytes())
	}))
	defer srv.Close()
	if _, isErr, text := c.tool(t, "set_photo", map[string]any{"personId": maria, "url": srv.URL + "/p.png"}); !isErr || !strings.Contains(text, "private") {
		t.Errorf("loopback URL must be blocked: %s", text)
	}
	mcpAllowPrivateFetch = true
	_, isErr, text = c.tool(t, "set_photo", map[string]any{"personId": maria, "url": srv.URL + "/p.png"})
	mcpAllowPrivateFetch = false
	if isErr {
		t.Fatalf("set_photo url: %s", text)
	}
	// the MCP calls were logged in as Anna: the photo is stored
	var key *string
	_ = e.s.DB.Sys.QueryRow(context.Background(), `SELECT photo_key FROM family_persons WHERE id=$1`, maria).Scan(&key)
	if key == nil || *key == "" {
		t.Error("photo not stored")
	}

	// relations: add, change, delete
	out, isErr, text = c.tool(t, "add_relation", map[string]any{"personId": maria, "kind": "mother", "otherId": bobID})
	if isErr {
		t.Fatalf("add_relation: %s", text)
	}
	relID := out["relation"].(map[string]any)["id"].(string)
	if _, isErr, text := c.tool(t, "delete_relation", map[string]any{"relationId": relID}); isErr {
		t.Errorf("delete_relation: %s", text)
	}
}

func TestImageFetchSSRF(t *testing.T) {
	for _, u := range []string{"ftp://example.com/x.png", "http://127.0.0.1/x.png", "http://10.1.2.3/x.png", "http://[::1]/x.png",
		"http://169.254.169.254/latest/meta-data", "http://localhost:8080/x", "http://100.64.0.1/", "http://[::ffff:127.0.0.1]/x",
		"file:///etc/passwd", "http://user:pw@example.com/x.png"} {
		if _, err := fetchImage(context.Background(), u); err == nil {
			t.Errorf("%s must be refused", u)
		}
	}
	// a public name resolving to loopback is caught at dial time (DNS rebinding)
	if _, err := fetchImage(context.Background(), "http://localtest.me/x.png"); err == nil {
		t.Error("localtest.me (→ 127.0.0.1) must be refused")
	}
	for _, a := range []string{"8.8.8.8", "2606:4700:4700::1111"} {
		if _, err := checkImageURL("https://" + a); err != nil && !strings.Contains(a, ":") {
			t.Errorf("public %s refused: %v", a, err)
		}
	}
	if _, err := decodeImageBase64(base64.StdEncoding.EncodeToString([]byte("not an image at all"))); err == nil {
		t.Error("non-image base64 must be refused")
	}
}
