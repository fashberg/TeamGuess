package api

// MCP server (Model Context Protocol, Streamable HTTP transport without SSE streams): POST /api/mcp takes JSON-RPC
// 2.0 messages (initialize, notifications/initialized, ping, tools/list, tools/call) and answers with
// application/json. It lets an AI assistant manage the family of the signed-in user – persons, relations, photos –
// in family edition tenants, and lets staff of company tenants maintain user data (search, view and override
// directory values) and moderate questions/reports – never play the game.
//
// Auth: OAuth 2.1 bearer access tokens (oauth.go), bound to this host's MCP URL. The tools act exactly as the user:
// every tool call is dispatched in-process to the regular /api/family/… (moderation and user data: /api/admin/…) handlers through the API router with the
// token's principal in the context (requireAuth accepts it instead of a session cookie), so permissions,
// visibility filter, moderation, points, rate limits and logging are the same as in the web app.
// Family tenants: every account; company tenants: staff only (oauth.go mcpUserAllowed); never demo tenants or guests
// (other hosts answer 404). Tools are filtered by edition (mcpTool.Edition): family tools (persons, relations, family
// moderation) don't exist in company tenants, the user data tools (mcp_userdata.go) don't exist in family tenants.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/logs"
	"github.com/teamguess/backend/internal/store"
)

// mcpProtocolVersions: supported MCP revisions, newest first (the newest is offered when the client asks for an
// unknown one).
var mcpProtocolVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

const (
	mcpCallsPerMinute = 120 // per grant (all JSON-RPC messages)
	mcpMaxBody        = 12 << 20
)

// internalPrincipalKey: principal of an in-process call from the MCP server (never settable from outside).
type internalPrincipalKey struct{}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// mcpSession: one authenticated MCP request.
type mcpSession struct {
	s     *Server
	r     *http.Request
	p     auth.Principal
	t     store.Tenant
	grant string
}

// mcpUnauthorized: 401 with the pointer to the protected resource metadata (RFC 9728 §5.1).
func (s *Server) mcpUnauthorized(w http.ResponseWriter, r *http.Request, invalid bool) {
	// reached via the host root (the web app forwards MCP requests on "/" here as /api/mcp?via=root): point at the
	// root metadata, whose resource is the origin – clients compare it with the URL they were given
	meta := "/.well-known/oauth-protected-resource/api/mcp"
	switch r.URL.Query().Get("via") {
	case "root":
		meta = "/.well-known/oauth-protected-resource"
	case "mcp": // short alias /mcp
		meta = "/.well-known/oauth-protected-resource/mcp"
	}
	v := `Bearer resource_metadata="` + s.requestOrigin(r) + meta + `", scope="` + oauthScope + `"`
	if invalid {
		v += `, error="invalid_token"`
	}
	w.Header().Set("WWW-Authenticate", v)
	writeErr(w, http.StatusUnauthorized, "unauthorized")
}

// mcpAuth validates the bearer token and builds the principal of its user.
func (s *Server) mcpAuth(w http.ResponseWriter, r *http.Request) (*mcpSession, bool) {
	hostT, ok := s.mcpHostTenant(r)
	if !ok {
		writeErr(w, http.StatusNotFound, "not_found")
		return nil, false
	}
	h := r.Header.Get("Authorization")
	if len(h) < 8 || !strings.EqualFold(h[:7], "bearer ") {
		s.mcpUnauthorized(w, r, false)
		return nil, false
	}
	ctx := r.Context()
	tok, err := store.GetOAuthToken(ctx, s.DB.Sys, hashSecret(strings.TrimSpace(h[7:])))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return nil, false
	}
	if err != nil || tok.Kind != store.OAuthAccess || time.Now().After(tok.ExpiresAt) || tok.Resource != s.mcpResource(r) ||
		(hostT != nil && hostT.ID != tok.TenantID) {
		s.mcpUnauthorized(w, r, true)
		return nil, false
	}
	t, err := s.tenant(ctx, tok.TenantID)
	if err != nil {
		s.fail(w, r, err)
		return nil, false
	}
	if !mcpTenantAllowed(t) {
		writeErr(w, http.StatusNotFound, "not_found")
		return nil, false
	}
	var u store.User
	err = s.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		var e error
		u, e = store.GetUser(ctx, tx, tok.UserID)
		return e
	})
	if errors.Is(err, store.ErrNotFound) || (err == nil && (!u.AccountEnabled || u.DeletedAt != nil)) {
		s.mcpUnauthorized(w, r, true)
		return nil, false
	} else if err != nil {
		s.fail(w, r, err)
		return nil, false
	}
	if u.Guest || loginBlocked(t, u.Role) {
		writeErr(w, http.StatusForbidden, "forbidden")
		return nil, false
	}
	logs.FromContext(ctx).SetTenant(t.ID, t.Slug)
	logs.FromContext(ctx).SetUser(u.ID)
	if s.limit(ctx, "mcp:"+tok.GrantID.String(), mcpCallsPerMinute, time.Minute) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return nil, false
	}
	// last use for the settings list (at most every 5 minutes)
	if ok, _ := s.RDB.SetNX(ctx, "mcpused:"+tok.GrantID.String(), 1, 5*time.Minute).Result(); ok {
		_ = s.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error { return store.TouchOAuthGrant(ctx, tx, tok.GrantID) })
	}
	role, elevated := s.elevatedRole(ctx, u.ID, u.Role) // SUPER_ADMIN_EMAILS only with a proven address (elevation.go)
	// company tenants: staff only (oauth.go) – e.g. demoted after connecting
	if !mcpUserAllowed(t, role) {
		writeErr(w, http.StatusForbidden, errMCPStaffOnly)
		return nil, false
	}
	p := auth.Principal{UserID: u.ID, TenantID: t.ID, Role: role, Email: u.Email, SuperAdmin: elevated}
	p.Elevated = store.IsStaffRole(p.Role) && s.mcpAdminMode(ctx, tok.GrantID.String()) // mcp_admin.go
	return &mcpSession{s: s, r: r, p: p, t: t, grant: tok.GrantID.String()}, true
}

// mcpEndpoint: POST /api/mcp (GET/DELETE: 405 – no server-initiated streams, no sessions).
func (s *Server) mcpEndpoint(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeErr(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	sess, ok := s.mcpAuth(w, r)
	if !ok {
		return
	}
	if v := r.Header.Get("Mcp-Protocol-Version"); v != "" && !contains(mcpProtocolVersions, v) {
		writeErr(w, http.StatusBadRequest, "unsupported_protocol_version")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, mcpMaxBody+1))
	if err != nil || len(raw) > mcpMaxBody {
		writeJSON(w, http.StatusRequestEntityTooLarge, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"),
			Error: &rpcError{Code: -32600, Message: "request too large"}})
		return
	}
	raw = bytes.TrimSpace(raw)
	parseErr := func() {
		writeJSON(w, http.StatusBadRequest, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{Code: -32700, Message: "parse error"}})
	}
	if len(raw) > 0 && raw[0] == '[' { // JSON-RPC batch (protocol revision 2025-03-26)
		var batch []rpcRequest
		if err := json.Unmarshal(raw, &batch); err != nil || len(batch) == 0 || len(batch) > 20 {
			parseErr()
			return
		}
		var out []rpcResponse
		for _, m := range batch {
			if resp, ok := sess.handle(m); ok {
				out = append(out, resp)
			}
		}
		if len(out) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeJSON(w, 200, out)
		return
	}
	var m rpcRequest
	if err := json.Unmarshal(raw, &m); err != nil {
		parseErr()
		return
	}
	resp, ok := sess.handle(m)
	if !ok { // notification or response from the client
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeJSON(w, 200, resp)
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// handle processes one message; ok=false for notifications (no response).
func (m *mcpSession) handle(req rpcRequest) (rpcResponse, bool) {
	if len(req.ID) == 0 || string(req.ID) == "null" {
		return rpcResponse{}, false // notifications/initialized, notifications/cancelled … and client responses
	}
	resp := rpcResponse{JSONRPC: "2.0", ID: req.ID}
	if req.JSONRPC != "2.0" || req.Method == "" {
		resp.Error = &rpcError{Code: -32600, Message: "invalid request"}
		return resp, true
	}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		v := mcpProtocolVersions[0]
		if contains(mcpProtocolVersions, p.ProtocolVersion) {
			v = p.ProtocolVersion
		}
		resp.Result = map[string]any{
			"protocolVersion": v,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": mcpServerName(m.t), "title": "TeamGuess – " + m.t.Name, "version": "1.0.0"},
			"instructions":    mcpInstructionsFor(m.t),
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		resp.Result = map[string]any{"tools": mcpToolList(m.t, store.IsStaffRole(m.p.Role))}
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			resp.Error = &rpcError{Code: -32602, Message: "invalid params"}
			return resp, true
		}
		tool, ok := mcpToolByName(m.t, p.Name)
		if !ok || (tool.Staff && !store.IsStaffRole(m.p.Role)) {
			resp.Error = &rpcError{Code: -32602, Message: "unknown tool: " + p.Name}
			return resp, true
		}
		resp.Result = m.callTool(tool, p.Arguments)
	default:
		resp.Error = &rpcError{Code: -32601, Message: "method not found: " + req.Method}
	}
	return resp, true
}

const mcpInstructions = `TeamGuess family edition: manage the family tree of the signed-in user – people (with birth/death dates, ` +
	`residence, profession, photos) and their relationships. Every action runs with the user's own permissions and ` +
	`visibility; additions by players may need moderation and earn the user points like in the app. ` +
	`Typical flow: search_people to find ids (always check for an existing person before create_person), get_person ` +
	`for details and relation ids, then create_person / add_relation / change_relation. Dates are YYYY-MM-DD; ` +
	`birth and death dates may also be partial: "--MM-DD" (day and month only) or "YYYY" (year only). ` +
	`Relationship kinds read "personId is <kind> of otherId". Ask the user before deleting anything. ` +
	`Admins and moderators act as players until they ask for admin mode (tool admin_mode); switch it off when done. ` +
	`With admin mode on they can also moderate: moderation_overview shows what is open; list_questions_to_review / ` +
	`list_family_questions / get_question / moderate_question for new questions and suggestions, list_reports / ` +
	`get_report / handle_report for reports on wrong questions or facts, family_moderation_queue / ` +
	`moderate_family_entry for new family entries, merge_persons (admins) for duplicate persons, list_converted_family_questions / preview_reconvert_family_question / reconvert_family_question to repair family questions converted into own questions by the old rules. delete_question / restore_question soft-delete a question (restorable for 30 days). Every rejection needs a reason (questions: sent to the creator; ` +
	`family entries: kept in the staff list of rejected entries) – agree on it with the user and confirm rejections first.`

const mcpCompanyInstructions = `TeamGuess company edition, for admins and moderators: maintain the user data of the ` +
	`organization and moderate questions. All tools act with the user's own rights and need admin mode (tool ` +
	`admin_mode) – ask the user before switching it on and switch it off when done. User data (admins only): ` +
	`search_users finds people by name, email, department or job title; get_user_data shows one person's effective ` +
	`values, the values imported from the directory (Microsoft/Entra sync or XLSX import) and which fields are ` +
	`overridden; set_user_overrides sets manual values that win over the directory, or removes overrides (back to the ` +
	`directory value). Confirm changes with the user first. Moderation (moderators and admins): moderation_overview ` +
	`shows what is open; list_questions_to_review / list_company_questions / get_question / moderate_question for new ` +
	`questions and suggestions, list_reports / get_report / handle_report for reports on wrong questions or facts. ` +
	`delete_question / restore_question soft-delete a question (restorable for 30 days). Every rejection needs a reason ` +
	`(sent to the creator) – agree on it with the user and confirm rejections first.`

// mcpInstructionsFor / mcpServerName: edition-specific texts of the initialize answer.
func mcpInstructionsFor(t store.Tenant) string {
	if t.IsFamily() {
		return mcpInstructions
	}
	return mcpCompanyInstructions
}

func mcpServerName(t store.Tenant) string {
	if t.IsFamily() {
		return "teamguess-family"
	}
	return "teamguess-company"
}

// callTool runs a tool; tool failures (validation, permissions, HTTP errors of the family API) become isError results.
func (m *mcpSession) callTool(tool mcpTool, args json.RawMessage) map[string]any {
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage("{}")
	}
	out, err := tool.run(m, args)
	if err != nil {
		slog.InfoContext(m.r.Context(), "mcp tool failed", "tool", tool.Name, "err", err.Error())
		return map[string]any{"content": []map[string]any{{"type": "text", "text": err.Error()}}, "isError": true}
	}
	b, _ := json.Marshal(out)
	slog.InfoContext(m.r.Context(), "mcp tool", "tool", tool.Name)
	return map[string]any{"content": []map[string]any{{"type": "text", "text": string(b)}}}
}

// ---- in-process dispatch to the family API ----

// mcpCallError: a non-2xx answer of an internal call.
type mcpCallError struct {
	status int
	code   string
	body   map[string]any
}

func (e mcpCallError) Error() string {
	msg := "request failed (HTTP " + http.StatusText(e.status) + "): " + e.code
	if hint := mcpErrorHints[e.code]; hint != "" {
		msg += " – " + hint
	}
	extra := map[string]any{}
	for k, v := range e.body {
		if k != "error" {
			extra[k] = v
		}
	}
	if len(extra) > 0 {
		b, _ := json.Marshal(extra)
		msg += " " + string(b)
	}
	return msg
}

var mcpErrorHints = map[string]string{
	"not_found":             "it doesn't exist (anymore) or is outside the user's visible family",
	"admin_mode_off":        "moderation needs admin mode, which is off for this connection – ask the user, then call admin_mode with on=true",
	"edition":               "only available in family edition tenants",
	"reason_required":       "a rejection needs a reason – ask the user for one",
	"reason_too_long":       "the reason is too long (max 500 characters)",
	"body_required":         "the message is empty",
	"body_too_long":         "the message is too long",
	"no_creator":            "the question was written by staff – there is nobody to write to",
	"not_pending":           "the entry is no longer in the moderation queue (handled meanwhile)",
	"has_login":             "a person with a login can't be rejected here (that is an account matter for an admin)",
	"not_restorable":        "this rejection can't be undone anymore",
	"already_linked":        "the login claimed another person meanwhile",
	"bad_status":            "invalid status",
	"forbidden":             "the user is not allowed to do this",
	"guest":                 "guest accounts can't change the family",
	"not_released":          "the user's account can't make changes yet (not activated or opted out)",
	"relation_required":     "a new person needs a relation to an existing person (relation.kind + relation.otherId)",
	"duplicate_person":      "this person already exists (existingId) – use it instead of creating a new one",
	"too_many_writes":       "rate limit for changes reached, try again later",
	"rate_limited":          "too many requests, try again later",
	"plan_limit":            "the family's plan limit for people is reached",
	"invalid_person":        "invalid fields",
	"invalid_date":          "dates must be YYYY-MM-DD and not in the future",
	"invalid_relation_kind": "unknown relationship kind",
	"other_persons":         "change_relation can only change the type between the same two persons",
	"kind_immutable":        "a person with relations can't be turned into a pet or vice versa",
	// user data (company tenants, mcp_userdata.go)
	"role_not_allowed":      "tenant admins can't change the data of super admins",
	"unknown_field":         "unknown field – see the field list of set_user_overrides",
	"display_name_required": "the display name can't be empty",
	"too_long":              "a value is too long (max 200 characters)",
	"invalid_gender":        "gender must be m, f or x",
	"invalid_manager":       "the manager must be another person of this organization (use search_users for the id)",
	"invalid_short_code":    "a short code consists of letters/digits only, e.g. MS",
}

// mcpRecorder: minimal in-memory http.ResponseWriter for internal calls.
type mcpRecorder struct {
	h    http.Header
	code int
	buf  bytes.Buffer
}

func (w *mcpRecorder) Header() http.Header { return w.h }
func (w *mcpRecorder) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
}
func (w *mcpRecorder) Write(b []byte) (int, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	return w.buf.Write(b)
}

// do dispatches method+path (e.g. "/api/family/persons?q=x") with a JSON body (or raw body with content type)
// through the API router as the token's user.
func (m *mcpSession) do(method, path string, body io.Reader, contentType string) (int, []byte) {
	// a fresh routing context: chi would otherwise continue routing with the MCP request's context
	ctx := context.WithValue(m.r.Context(), chi.RouteCtxKey, (*chi.Context)(nil))
	ctx = context.WithValue(ctx, internalPrincipalKey{}, m.p)
	req, err := http.NewRequestWithContext(ctx, method, path, body)
	if err != nil {
		return 500, []byte(`{"error":"internal"}`)
	}
	req.Host = m.r.Host
	req.RemoteAddr = m.r.RemoteAddr
	for _, h := range []string{"X-Forwarded-Host", "X-Forwarded-Proto", "Accept-Language"} {
		if v := m.r.Header.Get(h); v != "" {
			req.Header.Set(h, v)
		}
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := &mcpRecorder{h: http.Header{}}
	m.s.root.ServeHTTP(rec, req)
	if rec.code == 0 {
		rec.code = http.StatusOK
	}
	return rec.code, rec.buf.Bytes()
}

// call: JSON in, JSON out; non-2xx → mcpCallError.
func (m *mcpSession) call(method, path string, in any, out any) error {
	var body io.Reader
	ct := ""
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body, ct = bytes.NewReader(b), "application/json"
	}
	return decodeAPI(m.do(method, path, body, ct))(out)
}

func decodeAPI(status int, raw []byte) func(out any) error {
	return func(out any) error {
		if status >= 300 {
			e := mcpCallError{status: status, body: map[string]any{}}
			_ = json.Unmarshal(raw, &e.body)
			e.code, _ = e.body["error"].(string)
			if e.code == "" {
				e.code = strings.ToLower(strings.ReplaceAll(http.StatusText(status), " ", "_"))
			}
			return e
		}
		if out == nil || len(raw) == 0 {
			return nil
		}
		return json.Unmarshal(raw, out)
	}
}
