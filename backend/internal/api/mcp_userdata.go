package api

// MCP user data tools (company tenants, admins with admin mode on; mcp.go): thin adapters onto the admin user data
// endpoints (userdata.go) – GET /api/admin/tenants/{id}/userdata, GET/PUT /api/admin/users/{id}/overrides. The
// endpoints' own checks apply (requireAdmin, tenant admins can't change super admins, parseOverrides validation,
// audit log "audit: user overrides changed" with via=mcp).

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/store"
)

// userDataFields: the API field names set_user_overrides accepts (PUT …/overrides; photo has its own endpoints).
var userDataFields = []string{"displayName", "givenName", "surname", "departments", "jobTitle", "managerId", "location",
	"hireDate", "shortCode", "gender"}

const userDataFieldDoc = `Fields: displayName (never empty), givenName, surname, departments (array of names, primary ` +
	`first; unknown names are created), jobTitle, managerId (person id from search_users – an email address works too), ` +
	`location, hireDate (YYYY-MM-DD), shortCode (letters/digits, e.g. MS – only shown when the organization uses short ` +
	`codes), gender (m | f | x = explicitly unknown).`

// mcpAdminCheck: the user data endpoints need admin rights (requireAdmin) – answer clearly instead of a bare 403.
func (m *mcpSession) mcpAdminCheck() error {
	if store.IsStaffRole(m.p.Role) && !m.p.Elevated {
		return mcpCallError{status: 403, code: "admin_mode_off"}
	}
	if !store.IsAdminRole(m.p.Role) {
		return mcpCallError{status: 403, code: "forbidden", body: map[string]any{"hint": "user data needs tenant admin rights"}}
	}
	return nil
}

// trimPhotoKeys replaces storage keys ("photo") by a hasPhoto flag.
func trimPhotoKeys(v map[string]any) map[string]any {
	if v == nil {
		return nil
	}
	out := map[string]any{}
	for k, x := range v {
		if k == "photo" {
			out["hasPhoto"] = x != nil && x != ""
			continue
		}
		out[k] = x
	}
	return out
}

func toolSearchUsers(m *mcpSession, args json.RawMessage) (any, error) {
	var in struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	if err := parseArgs(args, &in); err != nil {
		return nil, err
	}
	if err := m.mcpAdminCheck(); err != nil {
		return nil, err
	}
	var resp struct {
		Users []map[string]any `json:"users"`
	}
	if err := m.call("GET", "/api/admin/tenants/"+m.t.ID.String()+"/userdata", nil, &resp); err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(in.Query))
	limit := clampLimit(in.Limit, 25, 200)
	str := func(v any) string { s, _ := v.(string); return s }
	matches := []map[string]any{}
	for _, u := range resp.Users {
		hay := []string{str(u["displayName"]), str(u["givenName"]), str(u["surname"]), str(u["email"]), str(u["upn"]),
			str(u["jobTitle"]), str(u["location"]), str(u["shortCode"])}
		if ds, ok := u["departments"].([]any); ok {
			for _, d := range ds {
				hay = append(hay, str(d))
			}
		}
		if q != "" && !strings.Contains(strings.ToLower(strings.Join(hay, "\x00")), q) {
			continue
		}
		matches = append(matches, map[string]any{"id": u["id"], "name": u["displayName"], "email": u["email"],
			"departments": u["departments"], "jobTitle": u["jobTitle"], "location": u["location"], "manager": u["managerName"],
			"role": u["role"], "accountEnabled": u["accountEnabled"], "overridden": u["overridden"]})
	}
	out := map[string]any{"total": len(matches), "truncated": len(matches) > limit}
	if len(matches) > limit {
		matches = matches[:limit]
	}
	out["users"] = matches
	return out, nil
}

// userOverrides: GET /api/admin/users/{id}/overrides (raw answer).
func (m *mcpSession) userOverrides(id uuid.UUID) (map[string]any, error) {
	var out map[string]any
	err := m.call("GET", "/api/admin/users/"+id.String()+"/overrides", nil, &out)
	return out, err
}

// trimOverrideResponse: the override dialog's answer for an assistant.
func trimOverrideResponse(r map[string]any) map[string]any {
	user, _ := r["user"].(map[string]any)
	imported, _ := r["imported"].(map[string]any)
	overrides, _ := r["overrides"].(map[string]any)
	out := map[string]any{"user": trimPhotoKeys(user), "imported": trimPhotoKeys(imported), "overrides": trimPhotoKeys(overrides),
		"overridden": r["overridden"], "genderAuto": r["genderAuto"], "shortcodes": r["shortcodes"]}
	if ov, _ := out["overrides"].(map[string]any); ov != nil {
		if gi, ok := user["genderInfo"].(map[string]any); ok && gi["genderOverride"] != "" && gi["genderOverride"] != nil {
			ov["gender"] = gi["genderOverride"]
		}
	}
	return out
}

func toolGetUserData(m *mcpSession, args json.RawMessage) (any, error) {
	var raw map[string]json.RawMessage
	if err := parseArgs(args, &raw); err != nil {
		return nil, err
	}
	id, err := needID(raw, "userId")
	if err != nil {
		return nil, err
	}
	if err := m.mcpAdminCheck(); err != nil {
		return nil, err
	}
	r, err := m.userOverrides(id)
	if err != nil {
		return nil, err
	}
	return trimOverrideResponse(r), nil
}

func toolSetUserOverrides(m *mcpSession, args json.RawMessage) (any, error) {
	var raw map[string]json.RawMessage
	if err := parseArgs(args, &raw); err != nil {
		return nil, err
	}
	id, err := needID(raw, "userId")
	if err != nil {
		return nil, err
	}
	var in struct {
		Fields map[string]json.RawMessage `json:"fields"`
		Clear  []string                   `json:"clear"`
	}
	if err := parseArgs(args, &in); err != nil {
		return nil, err
	}
	if len(in.Fields) == 0 && len(in.Clear) == 0 {
		return nil, errors.New("invalid arguments: give fields to override and/or clear (fields back to the directory value)")
	}
	for _, f := range in.Clear {
		if !contains(userDataFields, f) {
			return nil, errors.New("invalid arguments: unknown field in clear: " + f + " (allowed: " + strings.Join(userDataFields, ", ") + ")")
		}
		if _, both := in.Fields[f]; both {
			return nil, errors.New("invalid arguments: " + f + " is in fields and clear")
		}
	}
	for f := range in.Fields {
		if !contains(userDataFields, f) {
			return nil, errors.New("invalid arguments: unknown field " + f + " (allowed: " + strings.Join(userDataFields, ", ") + ")")
		}
	}
	if err := m.mcpAdminCheck(); err != nil {
		return nil, err
	}
	cur, err := m.userOverrides(id)
	if err != nil {
		return nil, err
	}
	// PUT replaces the whole set (sent keys = overridden): start from the current overrides
	next := map[string]any{}
	ovVals, _ := cur["overrides"].(map[string]any)
	user, _ := cur["user"].(map[string]any)
	overridden, _ := cur["overridden"].([]any)
	for _, x := range overridden {
		f, _ := x.(string)
		switch {
		case !contains(userDataFields, f): // photo (own endpoints), age (gender review) – kept by the server
		case f == "gender":
			if gi, ok := user["genderInfo"].(map[string]any); ok {
				next[f] = gi["genderOverride"]
			}
		case f == "departments":
			if v, ok := ovVals[f]; ok {
				next[f] = v
			} else {
				next[f] = []string{}
			}
		default:
			next[f] = ovVals[f] // absent = overridden to empty → null
		}
	}
	for _, f := range in.Clear {
		delete(next, f)
	}
	for f, v := range in.Fields {
		if f == "managerId" { // an email address instead of the id
			var s string
			if json.Unmarshal(v, &s) == nil && strings.Contains(s, "@") {
				mid, err := m.userIDByEmail(s)
				if err != nil {
					return nil, err
				}
				next[f] = mid
				continue
			}
		}
		next[f] = v
	}
	var resp map[string]any
	if err := m.call("PUT", "/api/admin/users/"+id.String()+"/overrides", map[string]any{"fields": next}, &resp); err != nil {
		return nil, err
	}
	out := trimOverrideResponse(resp)
	changed := []string{}
	for f := range in.Fields {
		changed = append(changed, f)
	}
	changed = append(changed, in.Clear...)
	sort.Strings(changed)
	out["ok"], out["changed"] = true, changed
	return out, nil
}

// userIDByEmail: person id of an email address (user data list).
func (m *mcpSession) userIDByEmail(email string) (string, error) {
	var resp struct {
		Users []map[string]any `json:"users"`
	}
	if err := m.call("GET", "/api/admin/tenants/"+m.t.ID.String()+"/userdata", nil, &resp); err != nil {
		return "", err
	}
	for _, u := range resp.Users {
		if e, _ := u["email"].(string); strings.EqualFold(e, strings.TrimSpace(email)) {
			id, _ := u["id"].(string)
			return id, nil
		}
	}
	return "", mcpCallError{status: 400, code: "invalid_manager", body: map[string]any{"email": email}}
}

func mcpUserDataTools() []mcpTool {
	return []mcpTool{
		{Name: "search_users", Edition: store.EditionCompany, Title: "Search users", ReadOnly: true, Staff: true, run: toolSearchUsers,
			Description: "Admins (admin mode on), company tenants: search the people of the organization by name, email, " +
				"department, job title, location or short code (case-insensitive substring; empty query lists everybody). " +
				"Returns {total, truncated, users: [{id, name, email, departments, jobTitle, location, manager, role, " +
				"accountEnabled, overridden}]} – overridden lists the fields an admin has overridden. Use the id for " +
				"get_user_data / set_user_overrides.",
			Schema: jsObj(map[string]any{"query": jsStr("Part of a name, email, department, job title …"),
				"limit": jsInt("Maximum number of results (default 25)", 1, 200)})},
		{Name: "get_user_data", Edition: store.EditionCompany, Title: "Get user data", ReadOnly: true, Staff: true, run: toolGetUserData,
			Description: "Admins (admin mode on), company tenants: one person's data – user (effective values in use, " +
				"source entra|seed|xlsx|manual, role, genderInfo), imported (the values from the directory: Microsoft/Entra " +
				"sync or XLSX import – for overridden fields the last value the directory delivered), overrides (the manual " +
				"values of overridden fields; a field listed in overridden but missing here is overridden to empty) and " +
				"overridden (field names). Overrides win over every directory sync until they are removed.",
			Schema: jsObj(map[string]any{"userId": jsID("Person id from search_users")}, "userId")},
		{Name: "set_user_overrides", Edition: store.EditionCompany, Title: "Set user overrides", Destructive: true, Staff: true,
			run: toolSetUserOverrides,
			Description: "Admins (admin mode on), company tenants: override a person's directory data or remove overrides. " +
				"`fields`: field → value; the value becomes a manual override that wins over the directory (Microsoft/Entra " +
				"sync, XLSX import); null or \"\" overrides the field to empty (not for displayName and gender). `clear`: " +
				"field names whose override is removed – the directory value applies again. Other overridden fields stay " +
				"as they are. " + userDataFieldDoc + " The photo can't be changed here. Show the change to the user and " +
				"confirm it first; every change is audit-logged. Returns the person like get_user_data plus changed.",
			Schema: jsObj(map[string]any{
				"userId": jsID("Person id from search_users"),
				"fields": map[string]any{"type": "object", "description": "Field → override value (null/\"\" = empty). " + userDataFieldDoc,
					"properties": map[string]any{
						"displayName": jsStr("Display name"), "givenName": jsStr("First name"), "surname": jsStr("Last name"),
						"departments": map[string]any{"type": "array", "items": map[string]any{"type": "string"},
							"description": "Department names, primary first ([] = none)"},
						"jobTitle": jsStr("Job title"), "managerId": jsStr("Manager: person id or email address"),
						"location": jsStr("Location"), "hireDate": jsStr("Hire date YYYY-MM-DD"),
						"shortCode": jsStr("Short code, e.g. MS"), "gender": jsEnum("m, f or x (explicitly unknown)", "m", "f", "x"),
					}, "additionalProperties": false},
				"clear": map[string]any{"type": "array", "items": jsEnum("Field", userDataFields...),
					"description": "Fields whose override is removed (back to the directory value)"},
			}, "userId")},
	}
}
