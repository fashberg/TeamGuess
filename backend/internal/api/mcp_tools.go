package api

// MCP tools (mcp.go): thin adapters onto the /api/family/… endpoints (moderation tools: /api/admin/…,
// mcp_moderation.go) – arguments in the API's own (camelCase) vocabulary, results trimmed to what an assistant needs.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/url"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

type mcpTool struct {
	Name        string
	Title       string
	Description string
	Schema      map[string]any
	ReadOnly    bool
	Destructive bool
	OpenWorld   bool
	Staff       bool // only listed/callable for admins and moderators
	// Edition: "" = every tenant, store.EditionFamily / store.EditionCompany = only listed/callable there
	Edition string
	// CompanyDescription / CompanySchema: replace Description / Schema in company tenants (edition-neutral tools
	// without family wording); empty = the same as in family tenants
	CompanyDescription string
	CompanySchema      map[string]any
	run                func(m *mcpSession, args json.RawMessage) (any, error)
}

// availableIn: the tool exists in tenant t.
func (t mcpTool) availableIn(tn store.Tenant) bool {
	return t.Edition == "" || t.Edition == tn.Edition || (t.Edition == store.EditionCompany && tn.Edition == "")
}

// ---- JSON schema helpers ----

func jsStr(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func jsBool(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}
func jsID(desc string) map[string]any {
	return map[string]any{"type": "string", "format": "uuid", "description": desc}
}
func jsDate(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc + " (YYYY-MM-DD; empty string clears it)"}
}

// jsPersonDate: a partial person date (birth/death): full, day+month or year only.
func jsPersonDate(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc + ` in one of three forms: "YYYY-MM-DD" (full date), ` +
		`"--MM-DD" (day and month, year unknown, e.g. "--03-14") or "YYYY" (year only, e.g. "1952"); empty string clears it. ` +
		`Use the partial forms when only part of the date is known – never invent the missing parts. ` +
		`Responses carry the same form plus birthPrecision/deathPrecision (full | day_month | year).`}
}

func jsEnum(desc string, values ...string) map[string]any {
	return map[string]any{"type": "string", "enum": values, "description": desc}
}
func jsInt(desc string, min, max int) map[string]any {
	return map[string]any{"type": "integer", "minimum": min, "maximum": max, "description": desc}
}
func jsObj(props map[string]any, required ...string) map[string]any {
	o := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		o["required"] = required
	}
	return o
}

// relationKinds: the UI vocabulary of POST /api/family/relations ("personId is <kind> of otherId").
var relationKinds = []string{"mother", "father", "parent", "child", "son", "daughter", "sister", "brother", "sibling", "half_sibling",
	"married", "wife", "husband", "spouse", "was_married", "ex_spouse", "partner", "was_partner", "ex_partner",
	"godmother", "godfather", "godparent", "godchild", "pet", "owner", "friend", "colleague", "neighbor", "boss", "employee"}

const relationKindDoc = `Relationship kind, read as "<personId> is <kind> of <otherId>": mother/father/parent, child/son/daughter, ` +
	`sister/brother/sibling/half_sibling, married/wife/husband/spouse (current marriage), was_married/ex_spouse, ` +
	`partner (unmarried, current), was_partner/ex_partner, godmother/godfather/godparent, godchild, pet (person is the ` +
	`pet of other), owner, friend, colleague, neighbor, boss (person is the boss of other), employee.`

// personProps: editable person fields (POST/PUT /api/family/persons).
func personProps() map[string]any {
	return map[string]any{
		"givenName":      jsStr("First name"),
		"middleName":     jsStr("Middle name(s)"),
		"showMiddleName": jsBool("Show the middle name as part of the display name"),
		"surname":        jsStr("Current surname"),
		"maidenName":     jsStr("Birth name / maiden name"),
		"nickname":       jsStr("Nickname the person is called by, e.g. Willi (max 40 characters, empty clears)"),
		"showNickname":   jsBool("Show the nickname instead of the first name in the display name (needs a nickname)"),
		"gender":         jsEnum("f = female, m = male, x = unknown/diverse", "f", "m", "x"),
		"birthDate":      jsPersonDate("Date of birth"),
		"deathDate":      jsPersonDate("Date of death (moderators/admins only, never for oneself)"),
		"deceased":       jsBool("Deceased without known date (moderators/admins only)"),
		"residence":      jsStr("Place of residence (town)"),
		"profession":     jsStr("Profession"),
		"species":        jsStr("Pets only: species, e.g. dog"),
	}
}

var personFields = []string{"givenName", "middleName", "showMiddleName", "surname", "maidenName", "nickname", "showNickname", "gender", "birthDate", "deathDate",
	"deceased", "residence", "profession", "species"}

func relationOptProps(props map[string]any) map[string]any {
	props["half"] = jsBool("Siblings: half siblings (one shared parent)")
	props["married"] = jsBool("Partners: married")
	props["status"] = jsEnum("Partners: current or former relationship", "current", "former")
	props["civilDate"] = jsDate("Partners: date of the civil wedding")
	props["churchDate"] = jsDate("Partners: date of the church wedding")
	props["force"] = jsBool("Save even if the plausibility check warns (e.g. unusual age gaps) – only after the user confirmed")
	return props
}

var relationOptFields = []string{"half", "married", "status", "civilDate", "churchDate", "force"}

var mcpTools []mcpTool

func init() {
	createProps := personProps()
	createProps["kind"] = jsEnum("person (default) or pet", "person", "pet")
	createProps["relation"] = jsObj(map[string]any{
		"kind":       jsEnum("The NEW person is <kind> of otherId. "+relationKindDoc, relationKinds...),
		"otherId":    jsID("Existing person the new one is related to"),
		"half":       jsBool("Siblings: half siblings"),
		"married":    jsBool("Partners: married"),
		"status":     jsEnum("Partners: current or former", "current", "former"),
		"civilDate":  jsDate("Partners: civil wedding date"),
		"churchDate": jsDate("Partners: church wedding date"),
	}, "kind", "otherId")
	createProps["force"] = jsBool("Save even if the plausibility check of the relation warns – only after the user confirmed")
	updateProps := personProps()
	updateProps["personId"] = jsID("Person to update")

	mcpTools = []mcpTool{
		{Name: "search_people", Edition: store.EditionFamily, Title: "Search people", ReadOnly: true, run: toolSearchPeople,
			Description: "Search the family members the user can see by name (also matches maiden names). Returns ids, " +
				"names, birth/death years and how each person is related to the user – by kinship (relationToMe) and socially " +
				"(socialToMe: friend, godparent/godchild, wedding witness, colleague, neighbor, boss/employee). Use it to find ids before other " +
				"calls and to check whether a person already exists before creating one. An empty query lists everyone.",
			Schema: jsObj(map[string]any{"query": jsStr("Part of a name, e.g. \"Maria\" or \"Müller\""),
				"limit": jsInt("Maximum number of results (default 50)", 1, 500)})},
		{Name: "get_person", Edition: store.EditionFamily, Title: "Get person", ReadOnly: true, run: toolGetPerson,
			Description: "Full details of one person: fields, relations (with relation ids, kinds and wedding dates), " +
				"relatives grouped by kinship, social links to the user (socialToMe: friend, godparent, witness …), what the user may change, and relation suggestions (likely missing " +
				"parent/child relations to confirm or reject with answer_suggestion). Without personId: the user's own person.",
			Schema: jsObj(map[string]any{"personId": jsID("Person id (omit for the user's own person)")})},
		{Name: "family_tree", Edition: store.EditionFamily, Title: "Family tree", ReadOnly: true, run: toolFamilyTree,
			Description: "The family tree as nodes and edges. Edge kinds: parent (a = parent, b = child), partner " +
				"(status current/former, married), sibling (explicit sibling edge, half), owner (a = owner, b = pet). " +
				"socialEdges: godparent (a = godparent, b = godchild), friend/colleague/neighbor, boss (a = boss), witness " +
				"(a = wedding witness, b = spouse). Optionally limited to the persons within `radius` family edges of a root person.",
			Schema: jsObj(map[string]any{"rootPersonId": jsID("Centre of the tree (default: the user's own person)"),
				"radius":        jsInt("Only persons at most this many family edges away from the root", 1, 20),
				"includeSocial": jsBool("Include social edges (default true)")})},
		{Name: "my_family_todos", Edition: store.EditionFamily, Title: "My family to-dos", ReadOnly: true, run: toolTodos,
			Description: "The user's open family to-dos (missing parents, birthdays, photos, unconfirmed facts, relation " +
				"suggestions …) with the points they are worth. Kind relation_suggestion: \"personId is preset.kind of " +
				"otherId?\" – answer with answer_suggestion.",
			Schema: jsObj(map[string]any{})},
		{Name: "create_person", Edition: store.EditionFamily, Title: "Create person", run: toolCreatePerson,
			Description: "Add a new person (or pet) to the family, connected by a first relation to an existing person " +
				"(required for players). Always search_people first – a duplicate (same name and birth date) is refused " +
				"with the existing id. The relation kind presets the gender (mother → f). New entries by players may " +
				"need moderation and earn the user points.",
			Schema: jsObj(createProps, "givenName")},
		{Name: "update_person", Edition: store.EditionFamily, Title: "Update person", run: toolUpdatePerson,
			Description: "Change fields of a person; only the given fields change, an empty string clears a text or date " +
				"field. Dates of death can only be set by moderators/admins.",
			Schema: jsObj(updateProps, "personId")},
		{Name: "add_relation", Edition: store.EditionFamily, Title: "Add relation", run: toolAddRelation,
			Description: "Connect two existing persons: \"personId is <kind> of otherId\". Siblings are attached to the " +
				"other's parents automatically when only one side has parents recorded.",
			Schema: jsObj(relationOptProps(map[string]any{
				"personId": jsID("First person"),
				"kind":     jsEnum(relationKindDoc, relationKinds...),
				"otherId":  jsID("Second person"),
			}), "personId", "kind", "otherId")},
		{Name: "change_relation", Edition: store.EditionFamily, Title: "Change relation", run: toolChangeRelation,
			Description: "Change an existing relation (id from get_person): partners' status/married/wedding dates, wedding " +
				"witnesses, half " +
				"siblings – or, with kind + personId + otherId (the same two persons), its type (e.g. wife → was_married, " +
				"or fix a mother/father mix-up).",
			Schema: jsObj(relationOptProps(map[string]any{
				"relationId": jsID("Relation to change"),
				"kind":       jsEnum("New type: \"personId is <kind> of otherId\". "+relationKindDoc, relationKinds...),
				"personId":   jsID("With kind: one of the two persons of the relation"),
				"otherId":    jsID("With kind: the other person of the relation"),
				"witnesses": map[string]any{"type": "array", "items": jsID("Person id"),
					"description": "Married partners: the wedding witnesses (Trauzeugen) – replaces the set (of the persons the user can see); [] removes all"},
			}), "relationId")},
		{Name: "delete_relation", Edition: store.EditionFamily, Title: "Delete relation", Destructive: true, run: toolDeleteRelation,
			Description: "Delete a relation (id from get_person). Only for relations the user may delete (e.g. their own " +
				"entries). Ask the user before deleting.",
			Schema: jsObj(map[string]any{"relationId": jsID("Relation to delete")}, "relationId")},
		{Name: "answer_suggestion", Edition: store.EditionFamily, Title: "Answer relation suggestion", run: toolAnswerSuggestion,
			Description: "Answer a relation suggestion (from get_person suggestions or my_family_todos): accept creates the " +
				"relation \"personId is kind of otherId\", reject hides the guess. Both earn points once.",
			Schema: jsObj(map[string]any{
				"personId": jsID("personId of the suggestion"),
				"kind":     jsEnum("kind of the suggestion", "mother", "father", "parent", "child"),
				"otherId":  jsID("otherId of the suggestion"),
				"answer":   jsEnum("accept = correct, reject = wrong", "accept", "reject"),
			}, "personId", "kind", "otherId", "answer")},
		{Name: "set_photo", Edition: store.EditionFamily, Title: "Set photo", OpenWorld: true, run: toolSetPhoto,
			Description: "Set a person's photo from a public https image URL (fetched by the server; JPEG/PNG/WebP/GIF, " +
				"max 8 MB) or from base64 image data. The photo is cropped around the face automatically.",
			Schema: jsObj(map[string]any{
				"personId":    jsID("Person whose photo is set"),
				"url":         jsStr("Public http(s) URL of the image"),
				"imageBase64": jsStr("Alternatively: the image as base64 (no data: prefix needed)"),
			}, "personId")},
		{Name: "admin_mode", Title: "Admin mode", Staff: true, run: toolAdminMode,
			CompanyDescription: "Admins and moderators only: switch admin mode of this connection on or off (default off; " +
				"it switches off by itself after 12 hours). Off, the user acts like every player and the moderation and " +
				"user data tools answer admin_mode_off. On, the tools use the user's admin/moderator rights – ask the user " +
				"before switching it on. Without `on`: only reports the current state.",
			Description: "Admins and moderators only: switch admin mode of this connection on or off (default off; it " +
				"switches off by itself after 12 hours). Off, the user acts like every player (visibility filter, player " +
				"rights). On, the tools see the whole family and use the user's admin/moderator rights – ask the user before " +
				"switching it on. Without `on`: only reports the current state.",
			Schema: jsObj(map[string]any{"on": jsBool("true = on, false = off; omit to query")})},
	}
	mcpTools = append(mcpTools, mcpModerationTools()...) // mcp_moderation.go
	mcpTools = append(mcpTools, mcpUserDataTools()...)   // mcp_userdata.go (company tenants)
}

// mcpToolList: the tools of tenant tn (edition) for the user (staff tools only for admins/moderators).
func mcpToolList(tn store.Tenant, staff bool) []map[string]any {
	out := make([]map[string]any, 0, len(mcpTools))
	for _, t := range mcpTools {
		if (t.Staff && !staff) || !t.availableIn(tn) {
			continue
		}
		desc, schema := t.Description, t.Schema
		if !tn.IsFamily() {
			if t.CompanyDescription != "" {
				desc = t.CompanyDescription
			}
			if t.CompanySchema != nil {
				schema = t.CompanySchema
			}
		}
		out = append(out, map[string]any{"name": t.Name, "title": t.Title, "description": desc, "inputSchema": schema,
			"annotations": map[string]any{"title": t.Title, "readOnlyHint": t.ReadOnly, "destructiveHint": t.Destructive,
				"idempotentHint": t.ReadOnly, "openWorldHint": t.OpenWorld}})
	}
	return out
}

// mcpToolByName: a tool of tenant tn's edition.
func mcpToolByName(tn store.Tenant, name string) (mcpTool, bool) {
	for _, t := range mcpTools {
		if t.Name == name && t.availableIn(tn) {
			return t, true
		}
	}
	return mcpTool{}, false
}

// ---- argument helpers ----

func parseArgs(args json.RawMessage, v any) error {
	if err := json.Unmarshal(args, v); err != nil {
		return fmt.Errorf("invalid arguments: %v", err)
	}
	return nil
}

// pick copies the allowed keys of the raw arguments into a request body.
func pick(src map[string]json.RawMessage, keys []string) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	for _, k := range keys {
		if v, ok := src[k]; ok {
			out[k] = v
		}
	}
	return out
}

func needID(raw map[string]json.RawMessage, key string) (uuid.UUID, error) {
	var s string
	if v, ok := raw[key]; ok {
		_ = json.Unmarshal(v, &s)
	}
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil, fmt.Errorf("invalid arguments: %s must be a person/relation id (uuid)", key)
	}
	return id, nil
}

// myPersonID: the user's own family person (nil if not linked yet).
func (m *mcpSession) myPersonID() *uuid.UUID {
	var id *uuid.UUID
	_ = m.s.DB.InTenant(m.r.Context(), m.t.ID, func(tx pgx.Tx) error {
		p, err := store.GetFamilyPersonByUser(m.r.Context(), tx, m.p.UserID)
		if err == nil {
			id = &p.ID
		}
		return nil
	})
	return id
}

// stripPhoto replaces storage keys by a flag (keys are useless to the assistant).
func stripPhoto(p map[string]any) {
	if p == nil {
		return
	}
	if _, ok := p["photo"]; ok {
		p["hasPhoto"] = p["photo"] != nil
		delete(p, "photo")
	}
}

func kinshipLabels(k any) (en, de any) {
	if m, ok := k.(map[string]any); ok {
		return m["labelEn"], m["label"]
	}
	return nil, nil
}

// ---- tools ----

func toolSearchPeople(m *mcpSession, args json.RawMessage) (any, error) {
	var in struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	if err := parseArgs(args, &in); err != nil {
		return nil, err
	}
	if in.Limit <= 0 {
		in.Limit = 50
	}
	var resp struct {
		Persons []map[string]any `json:"persons"`
	}
	if err := m.call("GET", "/api/family/persons?q="+url.QueryEscape(in.Query), nil, &resp); err != nil {
		return nil, err
	}
	me := m.myPersonID()
	social := m.socialToMe(me)
	out := []map[string]any{}
	for _, p := range resp.Persons {
		if len(out) >= in.Limit {
			break
		}
		en, de := kinshipLabels(p["kinship"])
		row := map[string]any{"id": p["id"], "name": p["displayName"], "kind": p["kind"], "birthYear": p["birthYear"],
			"deceased": p["deceased"], "hasLogin": p["hasLogin"], "relationToMe": en, "relationToMeDe": de}
		if p["deathYear"] != nil {
			row["deathYear"] = p["deathYear"]
		}
		if me != nil && p["id"] == me.String() {
			row["isMe"] = true
		}
		if id, _ := p["id"].(string); len(social[id]) > 0 {
			row["socialToMe"] = social[id]
		}
		out = append(out, row)
	}
	return map[string]any{"total": len(resp.Persons), "persons": out, "truncated": len(resp.Persons) > len(out)}, nil
}

// socialToMe: the social links of every visible person to the user's own person, from the tree's social edges –
// e.g. "friend", "godparent" (they are my godparent), "godchild", "witness" (they were a witness at my wedding),
// "witnessOf" (I was a witness at theirs), "boss"/"employee", "colleague", "neighbor". Empty without own person.
func (m *mcpSession) socialToMe(me *uuid.UUID) map[string][]string {
	out := map[string][]string{}
	if me == nil {
		return out
	}
	var tree struct {
		Social []map[string]any `json:"socialEdges"`
	}
	if err := m.call("GET", "/api/family/tree", nil, &tree); err != nil {
		return out
	}
	my := me.String()
	add := func(id, kind string) {
		for _, k := range out[id] {
			if k == kind {
				return
			}
		}
		out[id] = append(out[id], kind)
	}
	for _, e := range tree.Social {
		a, _ := e["a"].(string)
		b, _ := e["b"].(string)
		kind, _ := e["kind"].(string)
		switch {
		case a != my && b != my:
		case kind == "godparent" && b == my:
			add(a, "godparent")
		case kind == "godparent":
			add(b, "godchild")
		case kind == "boss" && b == my:
			add(a, "boss")
		case kind == "boss":
			add(b, "employee")
		case kind == "witness" && b == my:
			add(a, "witness")
		case kind == "witness":
			add(b, "witnessOf")
		case a == my:
			add(b, kind)
		default:
			add(a, kind)
		}
	}
	return out
}

func toolGetPerson(m *mcpSession, args json.RawMessage) (any, error) {
	var in struct {
		PersonID string `json:"personId"`
	}
	if err := parseArgs(args, &in); err != nil {
		return nil, err
	}
	var id uuid.UUID
	if in.PersonID == "" {
		me := m.myPersonID()
		if me == nil {
			return nil, errors.New("the user has no own person in the family tree yet (they pick or create it in the app)")
		}
		id = *me
	} else {
		var err error
		if id, err = uuid.Parse(in.PersonID); err != nil {
			return nil, errors.New("invalid arguments: personId must be a uuid")
		}
	}
	var out map[string]any
	if err := m.call("GET", "/api/family/persons/"+id.String(), nil, &out); err != nil {
		return nil, err
	}
	if p, ok := out["person"].(map[string]any); ok {
		stripPhoto(p)
	}
	if soc := m.socialToMe(m.myPersonID())[id.String()]; len(soc) > 0 {
		out["socialToMe"] = soc // e.g. friend, godparent, witness – links that are not kinship
	}
	var sg struct {
		Suggestions []map[string]any `json:"suggestions"`
	}
	if err := m.call("GET", "/api/family/persons/"+id.String()+"/suggestions", nil, &sg); err == nil {
		for _, s := range sg.Suggestions {
			for _, k := range []string{"person", "other"} {
				if r, ok := s[k].(map[string]any); ok {
					stripPhoto(r)
				}
			}
		}
		out["suggestions"] = sg.Suggestions
	}
	return out, nil
}

func toolFamilyTree(m *mcpSession, args json.RawMessage) (any, error) {
	var in struct {
		Root          string `json:"rootPersonId"`
		Radius        int    `json:"radius"`
		IncludeSocial *bool  `json:"includeSocial"`
	}
	if err := parseArgs(args, &in); err != nil {
		return nil, err
	}
	path := "/api/family/tree"
	if in.Root != "" {
		if _, err := uuid.Parse(in.Root); err != nil {
			return nil, errors.New("invalid arguments: rootPersonId must be a uuid")
		}
		path += "?root=" + in.Root
	}
	var tree struct {
		Root        any              `json:"root"`
		Nodes       []map[string]any `json:"nodes"`
		Edges       []map[string]any `json:"edges"`
		Social      []map[string]any `json:"socialEdges"`
		HiddenCount int              `json:"hiddenCount"`
	}
	if err := m.call("GET", path, nil, &tree); err != nil {
		return nil, err
	}
	root, _ := tree.Root.(string)
	var keep map[string]bool
	if in.Radius > 0 && root != "" {
		keep = treeRadius(root, tree.Edges, in.Radius)
	}
	in2 := func(e map[string]any) bool {
		a, _ := e["a"].(string)
		b, _ := e["b"].(string)
		return keep == nil || keep[a] && keep[b]
	}
	nodes := []map[string]any{}
	for _, n := range tree.Nodes {
		id, _ := n["id"].(string)
		if keep != nil && !keep[id] {
			continue
		}
		en, de := kinshipLabels(n["kinship"])
		row := map[string]any{"id": id, "name": n["name"], "kind": n["kind"], "gender": n["gender"], "birthYear": n["birthYear"],
			"deceased": n["deceased"], "generation": n["generation"], "relationToMe": en, "relationToMeDe": de}
		if n["deathYear"] != nil {
			row["deathYear"] = n["deathYear"]
		}
		nodes = append(nodes, row)
	}
	edges := []map[string]any{}
	for _, e := range tree.Edges {
		if in2(e) {
			row := map[string]any{"kind": e["kind"], "a": e["a"], "b": e["b"]}
			switch e["kind"] {
			case "partner":
				row["status"], row["married"] = e["status"], e["married"]
			case "sibling":
				row["half"] = e["half"]
			}
			edges = append(edges, row)
		}
	}
	out := map[string]any{"root": tree.Root, "nodes": nodes, "edges": edges, "hiddenByVisibilityFilter": tree.HiddenCount}
	if in.IncludeSocial == nil || *in.IncludeSocial {
		social := []map[string]any{}
		for _, e := range tree.Social {
			if in2(e) {
				social = append(social, e)
			}
		}
		out["socialEdges"] = social
	}
	return out, nil
}

// treeRadius: ids within radius family edges (parent, partner, sibling, owner) of root (BFS, undirected).
func treeRadius(root string, edges []map[string]any, radius int) map[string]bool {
	adj := map[string][]string{}
	for _, e := range edges {
		a, _ := e["a"].(string)
		b, _ := e["b"].(string)
		adj[a] = append(adj[a], b)
		adj[b] = append(adj[b], a)
	}
	dist := map[string]int{root: 0}
	queue := []string{root}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if dist[cur] >= radius {
			continue
		}
		for _, n := range adj[cur] {
			if _, seen := dist[n]; !seen {
				dist[n] = dist[cur] + 1
				queue = append(queue, n)
			}
		}
	}
	keep := make(map[string]bool, len(dist))
	for id := range dist {
		keep[id] = true
	}
	return keep
}

func toolTodos(m *mcpSession, _ json.RawMessage) (any, error) {
	var out map[string]any
	err := m.call("GET", "/api/family/todos", nil, &out)
	return out, err
}

func toolCreatePerson(m *mcpSession, args json.RawMessage) (any, error) {
	var raw map[string]json.RawMessage
	if err := parseArgs(args, &raw); err != nil {
		return nil, err
	}
	body := pick(raw, append(personFields, "kind", "force"))
	if rel, ok := raw["relation"]; ok {
		var r map[string]json.RawMessage
		if err := json.Unmarshal(rel, &r); err != nil {
			return nil, errors.New("invalid arguments: relation must be an object")
		}
		sub := pick(r, []string{"kind", "otherId", "half", "married", "status", "civilDate", "churchDate"})
		b, _ := json.Marshal(sub)
		body["relation"] = b
	}
	var out map[string]any
	if err := m.call("POST", "/api/family/persons", body, &out); err != nil {
		return nil, err
	}
	if p, ok := out["person"].(map[string]any); ok {
		stripPhoto(p)
	}
	return out, nil
}

func toolUpdatePerson(m *mcpSession, args json.RawMessage) (any, error) {
	var raw map[string]json.RawMessage
	if err := parseArgs(args, &raw); err != nil {
		return nil, err
	}
	id, err := needID(raw, "personId")
	if err != nil {
		return nil, err
	}
	body := pick(raw, personFields)
	if len(body) == 0 {
		return nil, errors.New("invalid arguments: no field to change")
	}
	var out map[string]any
	if err := m.call("PUT", "/api/family/persons/"+id.String(), body, &out); err != nil {
		return nil, err
	}
	if p, ok := out["person"].(map[string]any); ok {
		stripPhoto(p)
	}
	return out, nil
}

func toolAddRelation(m *mcpSession, args json.RawMessage) (any, error) {
	var raw map[string]json.RawMessage
	if err := parseArgs(args, &raw); err != nil {
		return nil, err
	}
	for _, k := range []string{"personId", "otherId"} {
		if _, err := needID(raw, k); err != nil {
			return nil, err
		}
	}
	var out map[string]any
	err := m.call("POST", "/api/family/relations", pick(raw, append([]string{"personId", "kind", "otherId"}, relationOptFields...)), &out)
	return out, err
}

func toolChangeRelation(m *mcpSession, args json.RawMessage) (any, error) {
	var raw map[string]json.RawMessage
	if err := parseArgs(args, &raw); err != nil {
		return nil, err
	}
	id, err := needID(raw, "relationId")
	if err != nil {
		return nil, err
	}
	body := pick(raw, append([]string{"personId", "kind", "otherId", "witnesses"}, relationOptFields...))
	if len(body) == 0 {
		return nil, errors.New("invalid arguments: nothing to change")
	}
	var out map[string]any
	err = m.call("PUT", "/api/family/relations/"+id.String(), body, &out)
	return out, err
}

func toolDeleteRelation(m *mcpSession, args json.RawMessage) (any, error) {
	var raw map[string]json.RawMessage
	if err := parseArgs(args, &raw); err != nil {
		return nil, err
	}
	id, err := needID(raw, "relationId")
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	if err := m.call("DELETE", "/api/family/relations/"+id.String(), nil, &out); err != nil {
		return nil, err
	}
	out["deleted"] = true
	return out, nil
}

func toolAnswerSuggestion(m *mcpSession, args json.RawMessage) (any, error) {
	var in struct {
		PersonID uuid.UUID `json:"personId"`
		Kind     string    `json:"kind"`
		OtherID  uuid.UUID `json:"otherId"`
		Answer   string    `json:"answer"`
	}
	if err := parseArgs(args, &in); err != nil {
		return nil, err
	}
	if in.Answer != "accept" && in.Answer != "reject" {
		return nil, errors.New("invalid arguments: answer must be accept or reject")
	}
	var out map[string]any
	err := m.call("POST", "/api/family/persons/"+in.PersonID.String()+"/suggestions/"+in.Answer,
		map[string]any{"kind": in.Kind, "personId": in.PersonID, "otherId": in.OtherID}, &out)
	return out, err
}

func toolSetPhoto(m *mcpSession, args json.RawMessage) (any, error) {
	var in struct {
		PersonID    uuid.UUID `json:"personId"`
		URL         string    `json:"url"`
		ImageBase64 string    `json:"imageBase64"`
	}
	if err := parseArgs(args, &in); err != nil {
		return nil, err
	}
	if (in.URL == "") == (in.ImageBase64 == "") {
		return nil, errors.New("invalid arguments: give either url or imageBase64")
	}
	// permission first – no download for a person the user can't change
	var person struct {
		CanPhoto bool `json:"canPhoto"`
	}
	if err := m.call("GET", "/api/family/persons/"+in.PersonID.String(), nil, &person); err != nil {
		return nil, err
	}
	if !person.CanPhoto {
		return nil, mcpCallError{status: 403, code: "forbidden"}
	}
	var data []byte
	var err error
	if in.URL != "" {
		data, err = fetchImage(m.r.Context(), in.URL)
	} else {
		data, err = decodeImageBase64(in.ImageBase64)
	}
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "photo")
	_, _ = fw.Write(data)
	_ = mw.Close()
	var out map[string]any
	if err := decodeAPI(m.do("POST", "/api/family/persons/"+in.PersonID.String()+"/photo", &buf, mw.FormDataContentType()))(&out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]any{}
	}
	stripPhoto(out)
	out["ok"], out["bytes"] = true, len(data)
	return out, nil
}
