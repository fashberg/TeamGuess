package api

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// lobbyGet: GET /api/lobby/{slug} with the lobby code header ("" = without).
func (e *manualEnv) lobbyGet(slug, code string) mtResp {
	e.t.Helper()
	hdr := map[string]string{}
	if code != "" {
		hdr[lobbyCodeHeader] = code
	}
	w := e.rawReq("GET", "/api/lobby/"+slug, "", "", hdr)
	r := mtResp{code: w.Code}
	if strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		r.body = jsonBody(e.t, w)
	}
	return r
}

// codeOf extracts the authcode from a lobby link and checks the link format.
func codeOf(t *testing.T, link, slug string) string {
	t.Helper()
	u, err := url.Parse(link)
	if err != nil || u.Path != "/"+slug+"/dashboard/" {
		t.Fatalf("lobby link format: %s", link)
	}
	code := u.Query().Get("authcode")
	if len(code) < 32 {
		t.Fatalf("authcode too short: %q", code)
	}
	return code
}

func lobbyNames(rows any) []string {
	var out []string
	list, _ := rows.([]any)
	for _, x := range list {
		out = append(out, x.(map[string]any)["name"].(string))
	}
	return out
}

// TestLobbyScreen: link management (admins only, own tenant), code valid/invalid/rotated/revoked, tenant isolation,
// hidden/opted-out people never on the screen, quiz without writing question instances, token-scoped photos.
func TestLobbyScreen(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.tenant(store.TenantActive, false)
	other := e.tenant(store.TenantActive, false)
	admin := e.user(tn, "admin."+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	sess := ovSession(t, e, tn, admin, store.RoleTenantAdmin)
	path := "/api/admin/tenants/" + tn.ID.String() + "/lobby-link"

	// players with points; one hidden from the leaderboards, one opted out
	var ids []uuid.UUID
	depts := []string{"Sales", "R&D", "HR", "Finance"}
	titles := []string{"Dev", "Lead", "Analyst", "Designer", "Manager", "Consultant", "Recruiter"}
	surnames := []string{"Albers", "Brandt", "Claasen", "Dietz", "Ebert", "Fuchs", "Gruber"}
	for i, n := range []string{"Anna", "Ben", "Carla", "Dirk", "Eva", "Finn", "Greta"} {
		id := e.sdUser(tn, n, store.RolePlayer, 100+10*i)
		ids = append(ids, id)
		if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error { // varied profiles → several question types
			return store.SaveProfile(ctx, tx, tn.ID, id, store.Profile{GivenName: n, Surname: surnames[i], JobTitle: titles[i],
				Departments: []string{depts[i%len(depts)]}, Location: []string{"Köln", "Berlin", "Hamburg"}[i%3]})
		}); err != nil {
			t.Fatal(err)
		}
	}
	hidden := e.sdUser(tn, "Hidden", store.RolePlayer, 1000)
	opted := e.sdUser(tn, "Opted", store.RolePlayer, 900)
	photoKey := tn.ID.String() + "/photos/" + ids[6].String() + ".jpg"
	if err := e.s.Storage.Put(ctx, photoKey, []byte("jpeg"), "image/jpeg"); err != nil {
		t.Fatal(err)
	}
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{`UPDATE users SET leaderboard_hidden=true WHERE id=$1`, []any{hidden}},
			{`UPDATE users SET user_opt_out=true WHERE id=$1`, []any{opted}},
			{`UPDATE users SET photo_key=$2 WHERE id=$1`, []any{ids[6], photoKey}},
			{`UPDATE player_stats SET answered=20, last_played_date=current_date`, nil},
		} {
			if _, err := tx.Exec(ctx, q.sql, q.args...); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.s.Engine.InvalidateDirectoryOnly(tn.ID)
	e.s.Board.Reset(ctx, tn.ID)

	// Moderators/players and admins of another tenant: 403
	for _, role := range []string{store.RoleModerator, store.RolePlayer} {
		id := e.user(tn, role+"."+uuid.NewString()[:6]+"@corp.test", role)
		for _, m := range []string{"GET", "POST", "DELETE"} {
			if r := e.do(m, path, nil, ovSession(t, e, tn, id, role)); r.code != 403 {
				t.Errorf("%s %s: %d", role, m, r.code)
			}
		}
	}
	otherAdmin := e.user(other, "admin."+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	otherSess := ovSession(t, e, other, otherAdmin, store.RoleTenantAdmin)
	if r := e.do("POST", path, nil, otherSess); r.code != 403 {
		t.Errorf("foreign admin: %d", r.code)
	}

	if r := e.do("GET", path, nil, sess); r.code != 200 || r.body["active"] != false {
		t.Fatalf("no link yet: %d %v", r.code, r.body)
	}
	r := e.do("POST", path, nil, sess)
	if r.code != 200 || r.body["active"] != true {
		t.Fatalf("create: %d %v", r.code, r.body)
	}
	code := codeOf(t, r.body["link"].(string), tn.Slug)
	if r := e.do("GET", path, nil, sess); r.body["active"] != true || r.body["link"] != nil {
		t.Errorf("GET must not return the (unstored) code: %v", r.body)
	}

	// invalid: no code, wrong code, code of the right tenant under another slug, unknown slug
	for name, c := range map[string][2]string{"none": {tn.Slug, ""}, "wrong": {tn.Slug, code + "x"},
		"other tenant": {other.Slug, code}, "unknown slug": {"nope-" + uuid.NewString()[:6], code}} {
		if r := e.lobbyGet(c[0], c[1]); r.code != 401 {
			t.Errorf("%s: %d", name, r.code)
		}
	}

	var before int
	countInstances := func() int {
		var n int
		_ = e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT count(*) FROM question_instances`).Scan(&n)
		})
		return n
	}
	before = countInstances()
	// several loops: hidden/opted-out people never appear in any question, answer or reveal
	for range 6 {
		r = e.lobbyGet(tn.Slug, code)
		if r.code != 200 {
			t.Fatalf("lobby: %d %v", r.code, r.body)
		}
		for _, x := range r.body["quiz"].([]any) {
			if s := fmt.Sprint(x); strings.Contains(s, "Hidden") || strings.Contains(s, "Opted") {
				t.Errorf("hidden person in the quiz: %s", s)
			}
			assertAnonymous(t, x.(map[string]any))
		}
	}
	for _, period := range []string{"week", "all"} {
		names := lobbyNames(r.body[period])
		if len(names) != lobbyTopN {
			t.Errorf("%s: %v", period, names)
		}
		for _, n := range names {
			if strings.HasPrefix(n, "Hidden") || strings.HasPrefix(n, "Opted") {
				t.Errorf("%s shows %s", period, n)
			}
		}
	}
	if strings.Contains(r.body["joinUrl"].(string), "/login") || !strings.HasPrefix(r.body["qr"].(string), "data:image/png;base64,") {
		t.Errorf("join: %v", r.body["joinUrl"])
	}
	tenantInfo := r.body["tenant"].(map[string]any)
	if tenantInfo["name"] != tn.Name || tenantInfo["skin"] == "" {
		t.Errorf("tenant: %v", tenantInfo)
	}
	quiz, _ := r.body["quiz"].([]any)
	if len(quiz) < 3 {
		t.Fatalf("too few quiz questions: %d", len(quiz))
	}
	for _, x := range quiz {
		q := x.(map[string]any)
		opts := q["options"].([]any)
		c := int(q["correct"].(float64))
		if len(opts) != 4 || c < 0 || c > 3 {
			t.Errorf("question: %v", q)
		}
		if _, ok := q["perspective"]; ok {
			t.Errorf("the random player must not be shown: %v", q)
		}
		if strings.Contains(strings.ToLower(q["textDe"].(string)+q["textEn"].(string)), "opted") {
			t.Errorf("opted-out person in a question: %v", q)
		}
	}
	if after := countInstances(); after != before {
		t.Errorf("lobby wrote question instances: %d → %d", before, after)
	}

	// photo via handle (no session); unknown handle → 404
	var photo string
	for _, x := range r.body["all"].([]any) {
		if p, _ := x.(map[string]any)["photo"].(string); p != "" {
			photo = p
		}
	}
	if !strings.HasPrefix(photo, "/api/lobby/"+tn.Slug+"/media/") {
		t.Fatalf("photo handle: %q", photo)
	}
	if w := e.rawReq("GET", photo, "", "", nil); w.Code != 200 || w.Body.String() != "jpeg" {
		t.Errorf("photo: %d", w.Code)
	}
	if w := e.rawReq("GET", "/api/lobby/"+tn.Slug+"/media/"+uuid.NewString()+"/0", "", "", nil); w.Code != 404 {
		t.Errorf("unknown loop: %d", w.Code)
	}
	if w := e.rawReq("GET", strings.Replace(photo, "/"+tn.Slug+"/", "/"+other.Slug+"/", 1), "", "", nil); w.Code != 404 {
		t.Errorf("handle under another tenant: %d", w.Code)
	}
	// the handle grants nothing else: the normal media route still needs a session
	if w := e.rawReq("GET", "/api/media/"+photoKey, "", "", nil); w.Code != http.StatusUnauthorized {
		t.Errorf("plain media without session: %d", w.Code)
	}
	if w := e.rawReq("GET", "/api/me", "", "", map[string]string{lobbyCodeHeader: code}); w.Code != http.StatusUnauthorized {
		t.Errorf("lobby code must not authenticate /api/me: %d", w.Code)
	}

	// rotate: old code invalid, new one valid
	r = e.do("POST", path, nil, sess)
	code2 := codeOf(t, r.body["link"].(string), tn.Slug)
	if e.lobbyGet(tn.Slug, code).code != 401 || e.lobbyGet(tn.Slug, code2).code != 200 {
		t.Error("rotation")
	}
	// revoke
	if r := e.do("DELETE", path, nil, sess); r.code != 200 || r.body["active"] != false {
		t.Fatalf("delete: %d %v", r.code, r.body)
	}
	if e.lobbyGet(tn.Slug, code2).code != 401 {
		t.Error("revoked code still valid")
	}
}

// TestLobbyScreenFamily: the lobby works for family tenants – quiz from a family member's perspective.
func TestLobbyScreenFamily(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, true)
	host := e.tenant(store.TenantActive, false)
	sa := e.user(host, "sa-lobby-"+uuid.NewString()[:6]+"@x.test", store.RoleSuperAdmin)
	sess := e.sessionFor(host, sa, store.RoleSuperAdmin).cookies
	if r := e.do("POST", "/api/admin/tenants/"+tn.ID.String()+"/demo-data", nil, sess...); r.code != 200 {
		t.Fatalf("demo data: %d %v", r.code, r.body)
	}
	ctx := context.Background()
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO player_stats (user_id, tenant_id, points, xp, answered, last_played_date)
			SELECT id, tenant_id, 50, 50, 10, current_date FROM users WHERE tenant_id=$1
			ON CONFLICT (user_id) DO UPDATE SET answered=10, last_played_date=current_date`, tn.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// demo tenants refuse lobby links (demo_guard.go) – the demo family is only the test data here
	if r := e.do("POST", "/api/admin/tenants/"+tn.ID.String()+"/lobby-link", nil, sess...); r.code != 403 || r.body["error"] != errDemoForbidden {
		t.Fatalf("demo tenant lobby link: %d %v", r.code, r.body)
	}
	if _, err := e.s.DB.Sys.Exec(ctx, `UPDATE tenants SET settings = settings - 'demo' WHERE id=$1`, tn.ID); err != nil {
		t.Fatal(err)
	}
	e.s.invalidateTenant(tn.ID)
	r := e.do("POST", "/api/admin/tenants/"+tn.ID.String()+"/lobby-link", nil, sess...)
	if r.code != 200 {
		t.Fatalf("create: %d %v", r.code, r.body)
	}
	code := codeOf(t, r.body["link"].(string), tn.Slug)
	r = e.lobbyGet(tn.Slug, code)
	if r.code != 200 || r.body["tenant"].(map[string]any)["edition"] != store.EditionFamily {
		t.Fatalf("lobby: %d %v", r.code, r.body)
	}
	// several loops: family questions are often phrased for the player ("Wer ist deine Tante?") – never here
	for range 5 {
		r = e.lobbyGet(tn.Slug, code)
		quiz, _ := r.body["quiz"].([]any)
		if len(quiz) == 0 {
			t.Fatalf("no quiz in a family tenant: %v", r.body)
		}
		for _, x := range quiz {
			assertAnonymous(t, x.(map[string]any))
		}
	}
}

// secondPersonRe: independent of game.HasSecondPerson – words addressing the reader in German or English.
var secondPersonRe = regexp.MustCompile(`(?i)(^|[^\p{L}])(du|dich|dir|dein|deine|deinen|deinem|deiner|deines|euch|euer|eure|you|your|yours|yourself)($|[^\p{L}])`)

// assertAnonymous: a lobby question (text, answers, reveal) never addresses the reader.
func assertAnonymous(t *testing.T, q map[string]any) {
	t.Helper()
	texts := []any{q["textDe"], q["textEn"]}
	for _, o := range q["options"].([]any) {
		texts = append(texts, o.(map[string]any)["de"], o.(map[string]any)["en"])
	}
	if rv, ok := q["reveal"].(map[string]any); ok {
		for _, k := range []string{"kinship", "kinshipEn", "explainDe", "explainEn"} {
			if rv[k] != nil {
				t.Errorf("viewer-relative reveal field %s: %v", k, rv[k])
			}
		}
		texts = append(texts, rv["relation"], rv["relationEn"])
	}
	for _, x := range texts {
		if s, _ := x.(string); secondPersonRe.MatchString(s) {
			t.Errorf("second person in a lobby question: %q (%v)", s, q["template"])
		}
	}
}

// The link's code is exchanged for an HttpOnly cookie scoped to the tenant's lobby API; the cookie alone then
// authenticates, and a cookie whose link was rotated is cleared.
func TestLobbyCookieExchange(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false)
	admin := e.user(tn, "admin."+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	sess := ovSession(t, e, tn, admin, store.RoleTenantAdmin)
	path := "/api/admin/tenants/" + tn.ID.String() + "/lobby-link"
	code := codeOf(t, e.do("POST", path, nil, sess).body["link"].(string), tn.Slug)
	lobby := "/api/lobby/" + tn.Slug

	if w := e.raw("POST", lobby+"/session", "", map[string]string{lobbyCodeHeader: code + "x"}); w.Code != 401 || len(w.Result().Cookies()) != 0 {
		t.Fatalf("wrong code: %d %v", w.Code, w.Result().Cookies())
	}
	w := e.raw("POST", lobby+"/session", "", map[string]string{lobbyCodeHeader: code})
	var ck *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == lobbyCookie {
			ck = c
		}
	}
	if w.Code != 200 || ck == nil || ck.Value != code || !ck.HttpOnly || ck.Path != lobby || ck.SameSite != http.SameSiteStrictMode {
		t.Fatalf("exchange: %d %+v", w.Code, ck)
	}
	if w := e.raw("GET", lobby, "", nil, ck); w.Code != 200 {
		t.Fatalf("cookie only: %d %s", w.Code, w.Body.String())
	}
	// rotated link: the old cookie is refused and cleared
	if r := e.do("POST", path, nil, sess); r.code != 200 {
		t.Fatalf("rotate: %d", r.code)
	}
	w = e.raw("GET", lobby, "", nil, ck)
	cleared := false
	for _, c := range w.Result().Cookies() {
		cleared = cleared || (c.Name == lobbyCookie && c.MaxAge < 0)
	}
	if w.Code != 401 || !cleared {
		t.Fatalf("rotated: %d cleared=%v", w.Code, cleared)
	}
}

// TestLobbyEmbed: origin validation, admin-only setting (kept by the tenant PUT), public lookup for the web
// middleware, and a SameSite=None + Partitioned lobby cookie while embedding is allowed (HTTPS only).
func TestLobbyEmbed(t *testing.T) {
	e := newManualEnv(t)
	for in, want := range map[string]string{"https://Intranet.Example.com/": "https://intranet.example.com", "": "",
		"https://*.example.com": "https://*.example.com", "https://screen.example.com:8443": "https://screen.example.com:8443"} {
		if got, ok := e.s.normalizeEmbedOrigin(in); !ok || got != want {
			t.Errorf("valid %q → %q %v", in, got, ok)
		}
	}
	for _, in := range []string{"http://example.com", "https://*.com", "https://example.com/path", "https://a.example.com?x=1",
		"https://user@example.com", "https://ex ample.com", "javascript:alert(1)", "https://a.*.example.com", "*"} {
		if got, ok := e.s.normalizeEmbedOrigin(in); ok {
			t.Errorf("invalid %q accepted as %q", in, got)
		}
	}

	tn := e.tenant(store.TenantActive, false)
	admin := e.user(tn, "admin."+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	player := e.user(tn, "p."+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)
	sess := ovSession(t, e, tn, admin, store.RoleTenantAdmin)
	psess := ovSession(t, e, tn, player, store.RolePlayer)
	path := "/api/admin/tenants/" + tn.ID.String() + "/lobby-link"
	embed := func() string {
		w := e.raw("GET", "/api/lobby/"+tn.Slug+"/embed", "", nil)
		return jsonBody(t, w)["origin"].(string)
	}
	if embed() != "" {
		t.Fatal("embedding allowed by default")
	}
	if r := e.do("PUT", path+"/embed", map[string]any{"origin": "https://intranet.example.com"}, psess); r.code != 403 {
		t.Fatalf("player may set: %d", r.code)
	}
	if r := e.do("PUT", path+"/embed", map[string]any{"origin": "http://intranet.example.com"}, sess); r.code != 400 {
		t.Fatalf("http origin: %d", r.code)
	}
	if r := e.do("PUT", path+"/embed", map[string]any{"origin": "https://Intranet.example.com/"}, sess); r.code != 200 || r.body["embedOrigin"] != "https://intranet.example.com" {
		t.Fatalf("set: %d %v", r.code, r.body)
	}
	if got := embed(); got != "https://intranet.example.com" {
		t.Fatalf("lookup: %q", got)
	}
	if r := e.do("GET", path, nil, sess); r.body["embedOrigin"] != "https://intranet.example.com" {
		t.Fatalf("admin view: %v", r.body)
	}
	// the generic tenant PUT neither changes nor drops it
	if r := e.do("PUT", "/api/admin/tenants/"+tn.ID.String(), map[string]any{"name": tn.Name, "slug": tn.Slug, "status": tn.Status, "settings": map[string]any{"lobbyEmbedOrigin": "https://evil.example.com", "timezone": "Europe/Berlin"}}, sess); r.code != 200 {
		t.Fatalf("tenant put: %d %v", r.code, r.body)
	}
	e.s.invalidateTenant(tn.ID)
	if got := embed(); got != "https://intranet.example.com" {
		t.Fatalf("after tenant put: %q", got)
	}

	// HTTPS: partitioned cross-site cookie while embedding is allowed
	code := codeOf(t, e.do("POST", path, nil, sess).body["link"].(string), tn.Slug)
	pub := e.s.Cfg.PublicURL
	e.s.Cfg.PublicURL = "https://teamguess.example.com"
	defer func() { e.s.Cfg.PublicURL = pub }()
	cookie := func() *http.Cookie {
		w := e.raw("POST", "/api/lobby/"+tn.Slug+"/session", "", map[string]string{lobbyCodeHeader: code})
		for _, c := range w.Result().Cookies() {
			if c.Name == lobbyCookie {
				return c
			}
		}
		t.Fatalf("no cookie: %d", w.Code)
		return nil
	}
	if c := cookie(); c.SameSite != http.SameSiteNoneMode || !c.Partitioned || !c.Secure || !c.HttpOnly {
		t.Fatalf("embedded cookie: %+v", c)
	}
	if r := e.do("PUT", path+"/embed", map[string]any{"origin": ""}, sess); r.code != 200 {
		t.Fatalf("clear: %d", r.code)
	}
	if got := embed(); got != "" {
		t.Fatalf("cleared lookup: %q", got)
	}
	if c := cookie(); c.SameSite != http.SameSiteStrictMode || c.Partitioned {
		t.Fatalf("cookie without embedding: %+v", c)
	}
}
