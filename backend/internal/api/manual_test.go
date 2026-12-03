package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math/rand/v2"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/config"
	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/directory"
	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/jobs"
	"github.com/teamguess/backend/internal/leaderboard"
	"github.com/teamguess/backend/internal/mailer"
	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/secret"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// captureMailer collects sent messages (sending on /start is asynchronous).
type captureMailer struct {
	mu   sync.Mutex
	msgs []mailer.Message
}

func (c *captureMailer) Configured() bool { return true }
func (c *captureMailer) Send(_ context.Context, m mailer.Message) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.msgs = append(c.msgs, m)
	return nil
}

// wait returns the n-th message (1-based) or fails after a short time.
func (c *captureMailer) wait(t *testing.T, n int) mailer.Message {
	t.Helper()
	for i := 0; i < 100; i++ {
		c.mu.Lock()
		if len(c.msgs) >= n {
			m := c.msgs[n-1]
			c.mu.Unlock()
			return m
		}
		c.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("keine %d. E-Mail", n)
	return mailer.Message{}
}

func (c *captureMailer) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.msgs)
}

var mtPinRe = regexp.MustCompile(`\b(\d{6})\b`)
var mtTokenRe = regexp.MustCompile(`token=([A-Za-z0-9_-]+)`)

type manualEnv struct {
	t    *testing.T
	s    *Server
	h    http.Handler
	mail *captureMailer
	ip   string
}

func newManualEnv(t *testing.T) *manualEnv {
	t.Helper()
	if os.Getenv("SKIP_DB_TESTS") != "" {
		t.Skip("SKIP_DB_TESTS gesetzt")
	}
	cfg := config.Load()
	ctx := context.Background()
	d, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabaseApp)
	if err != nil {
		t.Skipf("keine Datenbank: %v", err)
	}
	t.Cleanup(d.Close)
	opt, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		t.Skipf("redis url: %v", err)
	}
	rdb := redis.NewClient(opt)
	t.Cleanup(func() { _ = rdb.Close() })
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Skipf("kein Redis: %v", err)
	}
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	box, _ := secret.New("test-key")
	st, err := storage.NewFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hub := realtime.NewHub(rdb, nil)
	board := leaderboard.New(rdb, d)
	eng := game.NewEngine(d, hub, board, st, box)
	cfg.EncryptionKey = "test-key"
	cfg.PublicURL = "http://app.test"
	mail := &captureMailer{}
	s := &Server{AdminModeDefault: true, Cfg: cfg, DB: d, RDB: rdb, Sessions: auth.NewSessions(rdb, false), Engine: eng, Hub: hub, Board: board,
		Storage: st, Box: box, Queue: jobs.NewQueue(d), Mailer: mail}
	// random private IP per test env: per-IP rate limits (demo enter, signup) must not collide across runs within an hour
	return &manualEnv{t: t, s: s, h: s.Router(), mail: mail, ip: fmt.Sprintf("10.%d.%d.%d:%d", rand.IntN(250)+1, rand.IntN(250)+1, rand.IntN(250)+1, rand.IntN(60000)+1000)}
}

func (e *manualEnv) tenant(status string, allowNew bool, domains ...string) store.Tenant {
	e.t.Helper()
	slug := "mt-" + uuid.NewString()[:8]
	tn, err := store.CreateTenant(context.Background(), e.s.DB.Sys, store.TenantInput{Name: "Manual " + slug, Slug: slug, Status: status,
		EmailDomains: domains, Settings: store.TenantSettings{AuthMode: store.AuthManual, AllowNewUsers: allowNew}}, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _, _ = e.s.DB.Sys.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, tn.ID) })
	return tn
}

func (e *manualEnv) user(tn store.Tenant, email, role string) uuid.UUID {
	e.t.Helper()
	var id uuid.UUID
	if err := e.s.DB.InTenant(context.Background(), tn.ID, func(tx pgx.Tx) error {
		var err error
		id, err = store.CreateUser(context.Background(), tx, tn.ID, nil, email, email, role)
		return err
	}); err != nil {
		e.t.Fatal(err)
	}
	return id
}

type mtResp struct {
	code    int
	body    map[string]any
	cookies []*http.Cookie
}

func (e *manualEnv) do(method, path string, body any, cookies ...*http.Cookie) mtResp {
	e.t.Helper()
	var rd io.Reader
	ct := "application/json"
	switch b := body.(type) {
	case nil:
	case *bytes.Buffer:
		rd = b
	case mtMultipart:
		rd, ct = b.buf, b.ct
	default:
		raw, _ := json.Marshal(b)
		rd = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, rd)
	req.RemoteAddr = e.ip
	req.Header.Set("Content-Type", ct)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	out := mtResp{code: w.Code, cookies: w.Result().Cookies(), body: map[string]any{}}
	_ = json.Unmarshal(w.Body.Bytes(), &out.body)
	return out
}

func mtSession(t *testing.T, r mtResp) *http.Cookie {
	t.Helper()
	for _, c := range r.cookies {
		if c.Name == auth.CookieName && c.Value != "" {
			return c
		}
	}
	t.Fatalf("keine Session (status %d, %v)", r.code, r.body)
	return nil
}

func (e *manualEnv) role(tn store.Tenant, id uuid.UUID) string {
	var u store.User
	_ = e.s.DB.InTenant(context.Background(), tn.ID, func(tx pgx.Tx) error {
		var err error
		u, err = store.GetUser(context.Background(), tx, id)
		return err
	})
	return u.Role
}

func TestEmailFlowListedUser(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false)
	email := "anna." + uuid.NewString()[:6] + "@corp.test"
	uid := e.user(tn, email, store.RoleEmployee)

	if r := e.do("POST", "/api/auth/email/start", map[string]string{"tenant": tn.Slug, "email": strings.ToUpper(email)}); r.code != 200 || r.body["ok"] != true {
		t.Fatalf("start: %d %v", r.code, r.body)
	}
	msg := e.mail.wait(t, 1)
	pin := mtPinRe.FindStringSubmatch(msg.Text)[1]
	if msg.To != email || !strings.Contains(msg.Text, "/login/verify?token=") {
		t.Fatalf("mail: %+v", msg)
	}
	wrong := "000000"
	if pin == wrong {
		wrong = "111111"
	}
	if r := e.do("POST", "/api/auth/email/verify", map[string]string{"tenant": tn.Slug, "email": email, "pin": wrong}); r.code != 401 ||
		r.body["error"] != "invalid_code" || r.body["attemptsLeft"] != float64(4) {
		t.Fatalf("wrong pin: %d %v", r.code, r.body)
	}
	// copy-paste with spaces
	r := e.do("POST", "/api/auth/email/verify", map[string]string{"tenant": tn.Slug, "email": email, "pin": pin[:3] + " " + pin[3:]})
	if r.code != 200 || r.body["hasPassword"] != false {
		t.Fatalf("verify: %d %v", r.code, r.body)
	}
	setup := r.body["setup"].(string)
	// PIN is used up
	if r := e.do("POST", "/api/auth/email/verify", map[string]string{"tenant": tn.Slug, "email": email, "pin": pin}); r.code != 410 {
		t.Errorf("reuse: %d", r.code)
	}
	if r := e.do("POST", "/api/auth/email/password", map[string]string{"setup": setup, "password": "kurz"}); r.body["error"] != "password_too_short" {
		t.Errorf("short: %v", r.body)
	}
	r = e.do("POST", "/api/auth/email/password", map[string]string{"setup": setup, "password": "ein-sicheres-passwort"})
	sess := mtSession(t, r)
	if e.role(tn, uid) != store.RolePlayer {
		t.Errorf("active mode: employee should be promoted, role=%s", e.role(tn, uid))
	}
	if r := e.do("GET", "/api/me", nil, sess); r.code != 200 || r.body["authMode"] != "manual" || r.body["profileEditable"] != true ||
		r.body["profileEditUrl"] != "" || r.body["photoUpload"] != true {
		t.Errorf("me: %d %v", r.code, r.body)
	}
	// Login with password (no TOTP for non-admins)
	r = e.do("POST", "/api/auth/local/login", map[string]string{"login": email, "password": "ein-sicheres-passwort", "tenant": tn.Slug})
	if r.body["ok"] != true {
		t.Fatalf("password login: %d %v", r.code, r.body)
	}
	mtSession(t, r)
	if r := e.do("POST", "/api/auth/local/login", map[string]string{"login": email, "password": "falsch-falsch", "tenant": tn.Slug}); r.code != 401 {
		t.Errorf("wrong password: %d", r.code)
	}

	// Forgot password: link instead of PIN, afterwards old sessions are invalid
	e.do("POST", "/api/auth/email/start", map[string]string{"tenant": tn.Slug, "email": email})
	msg = e.mail.wait(t, 2)
	if !strings.Contains(msg.Subject, "zurücksetzen") {
		t.Errorf("reset subject: %s", msg.Subject)
	}
	token := mtTokenRe.FindStringSubmatch(msg.Text)[1]
	r = e.do("POST", "/api/auth/email/verify", map[string]string{"token": token})
	if r.code != 200 || r.body["hasPassword"] != true || r.body["totpRequired"] != false {
		t.Fatalf("token verify: %d %v", r.code, r.body)
	}
	if r2 := e.do("POST", "/api/auth/email/verify", map[string]string{"token": token}); r2.code != 410 {
		t.Errorf("link reuse: %d", r2.code)
	}
	r = e.do("POST", "/api/auth/email/password", map[string]string{"setup": r.body["setup"].(string), "password": "noch-ein-passwort"})
	mtSession(t, r)
	if r := e.do("GET", "/api/me", nil, sess); r.code != 401 {
		t.Errorf("old session still valid after reset: %d", r.code)
	}
}

func TestEmailStartNoEnumeration(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false, "corp.test")
	known := "known." + uuid.NewString()[:6] + "@corp.test"
	e.user(tn, known, store.RoleEmployee)
	unknown := "ghost." + uuid.NewString()[:6] + "@corp.test"

	a := e.do("POST", "/api/auth/email/start", map[string]string{"tenant": tn.Slug, "email": known})
	b := e.do("POST", "/api/auth/email/start", map[string]string{"tenant": tn.Slug, "email": unknown})
	if a.code != b.code || fmt.Sprint(a.body) != fmt.Sprint(b.body) {
		t.Fatalf("antworten unterscheiden sich: %v / %v", a.body, b.body)
	}
	e.mail.wait(t, 1)
	time.Sleep(100 * time.Millisecond)
	if n := e.mail.count(); n != 1 {
		t.Fatalf("mails = %d (unbekannte Adresse darf keine Mail bekommen)", n)
	}
	// Verify behaves identically for unknown addresses, incl. attempt counter
	for i := 1; i <= 5; i++ {
		r := e.do("POST", "/api/auth/email/verify", map[string]string{"tenant": tn.Slug, "email": unknown, "pin": "123456"})
		if r.code != 401 || r.body["attemptsLeft"] != float64(5-i) {
			t.Fatalf("try %d: %d %v", i, r.code, r.body)
		}
	}
	if r := e.do("POST", "/api/auth/email/verify", map[string]string{"tenant": tn.Slug, "email": unknown, "pin": "123456"}); r.code != 410 {
		t.Errorf("after 5: %d %v", r.code, r.body)
	}
	// Non-manual tenant
	if r := e.do("POST", "/api/auth/email/start", map[string]string{"tenant": "demo", "email": known}); r.code != 400 && r.code != 404 {
		t.Errorf("entra tenant: %d", r.code)
	}
	if r := e.do("POST", "/api/auth/email/start", map[string]string{"tenant": tn.Slug, "email": "kaputt"}); r.body["error"] != "invalid_email" {
		t.Errorf("invalid: %v", r.body)
	}
}

func TestEmailPINAttemptsLimit(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false)
	email := "b." + uuid.NewString()[:6] + "@corp.test"
	e.user(tn, email, store.RoleEmployee)
	e.do("POST", "/api/auth/email/start", map[string]string{"tenant": tn.Slug, "email": email})
	pin := mtPinRe.FindStringSubmatch(e.mail.wait(t, 1).Text)[1]
	wrong := fmt.Sprintf("%06d", (int(pin[0]-'0')+1)%10*100000)
	for i := 0; i < 5; i++ {
		e.do("POST", "/api/auth/email/verify", map[string]string{"tenant": tn.Slug, "email": email, "pin": wrong})
	}
	// After 5 failed attempts even the correct code is burned
	if r := e.do("POST", "/api/auth/email/verify", map[string]string{"tenant": tn.Slug, "email": email, "pin": pin}); r.code == 200 {
		t.Fatal("PIN nach 5 Fehlversuchen noch gültig")
	}
}

func TestEmailAllowNewUsers(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, true, "corp.test")
	// foreign domain → no mail
	e.do("POST", "/api/auth/email/start", map[string]string{"tenant": tn.Slug, "email": "x@other.test"})
	// matching domain → mail, account is only created on verify
	email := "neu." + uuid.NewString()[:6] + "@corp.test"
	e.do("POST", "/api/auth/email/start", map[string]string{"tenant": tn.Slug, "email": email})
	msg := e.mail.wait(t, 1)
	if msg.To != email {
		t.Fatalf("mail an %s", msg.To)
	}
	r := e.do("POST", "/api/auth/email/verify", map[string]string{"tenant": tn.Slug, "email": email, "pin": mtPinRe.FindStringSubmatch(msg.Text)[1]})
	if r.code != 200 {
		t.Fatalf("verify: %d %v", r.code, r.body)
	}
	r = e.do("POST", "/api/auth/email/password", map[string]string{"setup": r.body["setup"].(string), "password": "passwort-neu-123"})
	sess := mtSession(t, r)
	me := e.do("GET", "/api/me", nil, sess)
	if me.body["profileEditable"] != true || me.body["profileComplete"] != false {
		t.Errorf("me: %v", me.body)
	}
	// Complete profile: required fields
	if r := e.do("PUT", "/api/me/profile", map[string]string{"givenName": "Nina"}, sess); r.code != 400 || r.body["error"] != "invalid_profile" {
		t.Errorf("incomplete: %d %v", r.code, r.body)
	}
	r = e.do("PUT", "/api/me/profile", map[string]any{"givenName": "Nina", "surname": "Neu", "jobTitle": "Entwicklerin",
		"department": "IT", "location": "Berlin", "hireDate": "2024-03-01", "managerId": ""}, sess)
	if r.code != 200 || r.body["profile"].(map[string]any)["complete"] != true {
		t.Fatalf("profile: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/me/profile/options", nil, sess); !slices.Contains(mtStrings(r.body["departments"]), "IT") {
		t.Errorf("options: %v", r.body)
	}
	if r := e.do("GET", "/api/me", nil, sess); r.body["profileComplete"] != true || r.body["user"].(map[string]any)["displayName"] != "Nina Neu" {
		t.Errorf("me after: %v", r.body["user"])
	}
	// Upload photo
	if r := e.do("POST", "/api/me/photo", mtPhotoForm(t), sess); r.code != 200 || r.body["photo"] == nil {
		t.Errorf("photo: %d %v", r.code, r.body)
	}
	if e.mail.count() != 1 {
		t.Errorf("mails = %d", e.mail.count())
	}
}

func TestEmailClosedModeNeedsInvite(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantInvite, true, "corp.test")
	inviter := e.user(tn, "inv."+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)
	var code string
	_ = e.s.DB.InTenant(context.Background(), tn.ID, func(tx pgx.Tx) error {
		var err error
		code, err = store.GetOrCreateReferralCode(context.Background(), tx, inviter, tn.ID, game.NewReferralCode)
		return err
	})
	email := "gast." + uuid.NewString()[:6] + "@corp.test"
	e.do("POST", "/api/auth/email/start", map[string]string{"tenant": tn.Slug, "email": email})
	time.Sleep(150 * time.Millisecond)
	if e.mail.count() != 0 {
		t.Fatal("geschlossener Modus ohne Einladung darf keine Mail senden")
	}
	ref := &http.Cookie{Name: refCookie, Value: code}
	e.do("POST", "/api/auth/email/start", map[string]string{"tenant": tn.Slug, "email": email}, ref)
	msg := e.mail.wait(t, 1)
	// Link in another browser (without cookie): invite was remembered at start
	r := e.do("POST", "/api/auth/email/verify", map[string]string{"token": mtTokenRe.FindStringSubmatch(msg.Text)[1]})
	if r.code != 200 {
		t.Fatalf("verify: %d %v", r.code, r.body)
	}
	mtSession(t, e.do("POST", "/api/auth/email/password", map[string]string{"setup": r.body["setup"].(string), "password": "passwort-gast-1"}))
	var u store.User
	_ = e.s.DB.InTenant(context.Background(), tn.ID, func(tx pgx.Tx) error {
		var err error
		u, err = store.GetUserByEmail(context.Background(), tx, tn.ID, email)
		return err
	})
	if u.Role != store.RolePlayer {
		t.Errorf("eingeladene Person nicht freigeschaltet: %s", u.Role)
	}
}

func TestAdminProfileAndImport(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false, "corp.test")
	admin := e.user(tn, "admin."+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	emp := e.user(tn, "old."+uuid.NewString()[:6]+"@corp.test", store.RoleEmployee)
	ctx := context.Background()

	rows := []directory.ImportRow{
		{Row: 2, Surname: "Alt", GivenName: "Anna", JobTitle: "CEO", Department: "Leitung", Location: "Berlin", Email: "anna@corp.test", HireDate: mtDate(2019, 4, 1)},
		{Row: 3, Surname: "Bau", GivenName: "Bob", JobTitle: "Dev", Department: "IT", Location: "Hamburg", Email: "bob@corp.test", ManagerEmail: "anna@corp.test", HireDate: mtDate(2021, 1, 15)},
		{Row: 4, Email: "kaputt@corp.test", Errors: []string{"missing_surname"}},
	}
	_, sum, err := e.s.applyImport(ctx, tn, rows, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Created != 2 || sum.Errors != 1 || sum.Deactivated != 1 { // emp gets disabled, admin never
		t.Fatalf("dry run: %+v", sum)
	}
	var n int
	_ = e.s.DB.Sys.QueryRow(ctx, `SELECT count(*) FROM users WHERE tenant_id=$1`, tn.ID).Scan(&n)
	if n != 2 {
		t.Fatalf("dry run hat geschrieben: %d users", n)
	}
	if _, sum, err = e.s.applyImport(ctx, tn, rows, false, false); err != nil || sum.Created != 2 {
		t.Fatalf("apply: %+v %v", sum, err)
	}
	if _, sum, _ = e.s.applyImport(ctx, tn, rows, false, false); sum.Unchanged != 2 || sum.Created != 0 {
		t.Errorf("re-import: %+v", sum)
	}
	var bob store.User
	_ = e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		bob, err = store.GetUserByEmail(ctx, tx, tn.ID, "bob@corp.test")
		return err
	})
	if bob.ManagerName == nil || *bob.ManagerName != "Anna Alt" || bob.Role != store.RoleEmployee || !bob.ProfileComplete() {
		t.Errorf("bob: %+v", bob)
	}

	// Admin session (dev login not needed: create session directly)
	w := httptest.NewRecorder()
	_ = e.s.Sessions.Create(ctx, w, auth.Principal{UserID: admin, TenantID: tn.ID, Role: store.RoleTenantAdmin})
	sess := w.Result().Cookies()[0]
	r := e.do("PUT", "/api/admin/users/"+emp.String()+"/profile", map[string]any{"givenName": "Olga", "surname": "Old", "jobTitle": "HR",
		"department": "HR", "location": "Köln", "hireDate": "01.02.2015", "managerEmail": "anna@corp.test", "email": "olga@corp.test"}, sess)
	if r.code != 200 || r.body["profile"].(map[string]any)["managerName"] != "Anna Alt" || r.body["profile"].(map[string]any)["email"] != "olga@corp.test" {
		t.Fatalf("admin profile: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", "/api/admin/users/"+emp.String()+"/profile", map[string]any{"givenName": "Olga", "surname": "Old", "jobTitle": "HR",
		"department": "HR", "location": "Köln", "hireDate": "2015-02-01", "email": "bob@corp.test"}, sess); r.code != 400 ||
		!slices.Contains(mtStrings(r.body["fields"]), "email_exists") {
		t.Errorf("email clash: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/admin/users/"+emp.String()+"/photo", mtPhotoForm(t), sess); r.code != 200 {
		t.Errorf("admin photo: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/admin/users/"+emp.String()+"/send-reset", nil, sess); r.code != 200 || e.mail.count() != 1 {
		t.Errorf("send-reset: %d %v", r.code, r.body)
	}
	// Without SSO people may always edit their own profile (validation still applies)
	w = httptest.NewRecorder()
	_ = e.s.Sessions.Create(ctx, w, auth.Principal{UserID: emp, TenantID: tn.ID, Role: store.RoleEmployee})
	if r := e.do("PUT", "/api/me/profile", map[string]any{"givenName": "X"}, w.Result().Cookies()[0]); r.code != 400 || r.body["error"] != "invalid_profile" {
		t.Errorf("self edit: %d %v", r.code, r.body)
	}
	// Tenant admin may not change the sign-in method
	r = e.do("PUT", "/api/admin/tenants/"+tn.ID.String(), map[string]any{"name": tn.Name, "settings": map[string]any{"authMode": "entra", "allowNewUsers": true}}, sess)
	if r.code != 200 || r.body["settings"].(map[string]any)["authMode"] != "manual" || r.body["settings"].(map[string]any)["allowNewUsers"] != true {
		t.Errorf("tenant update: %d %v", r.code, r.body)
	}
	// Template
	req := httptest.NewRequest("GET", "/api/admin/import/template.xlsx", nil)
	req.RemoteAddr = e.ip
	req.AddCookie(sess)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rows, err := directory.ParseXLSX(rec.Body); rec.Code != 200 || err != nil || len(rows) != 0 {
		t.Errorf("template: %d %v", rec.Code, err)
	}
}

func TestResolveProfileValidation(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, true)
	self := e.user(tn, "s."+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)
	ctx := context.Background()
	_ = e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		_, err := resolveProfile(ctx, tx, tn.ID, self, "", profileInput{HireDate: "gestern", ManagerID: mtPtr(self.String())})
		fe, ok := err.(fieldErrors)
		if !ok {
			t.Fatalf("err = %v", err)
		}
		for _, c := range []string{"missing_given_name", "missing_surname", "missing_job_title", "missing_department", "missing_location",
			"invalid_hire_date", "invalid_manager"} {
			if !slices.Contains(fe.codes, c) {
				t.Errorf("fehlt %s in %v", c, fe.codes)
			}
		}
		p, err := resolveProfile(ctx, tx, tn.ID, self, "", profileInput{GivenName: " A ", Surname: "B", JobTitle: "C", Department: "D",
			Location: "E", HireDate: "2020-05"})
		if err != nil || p.GivenName != "A" || p.SetManager || p.HireDate.Format("2006-01-02") != "2020-05-01" {
			t.Errorf("ok case: %+v %v", p, err)
		}
		return nil
	})
}

func TestNormalizePIN(t *testing.T) {
	for in, want := range map[string]string{"123456": "123456", " 123 456 ": "123456", "123-456": "123456", "12345": "", "12345a": "", "1234567": ""} {
		if got := normalizePIN(in); got != want {
			t.Errorf("%q → %q", in, got)
		}
	}
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		p := NewPIN()
		if len(p) != 6 {
			t.Fatal(p)
		}
		seen[p] = true
	}
	if len(seen) < 45 {
		t.Error("PINs nicht zufällig")
	}
}

// ---- Helpers ----

type mtMultipart struct {
	buf *bytes.Buffer
	ct  string
}

func mtPhotoForm(t *testing.T) mtMultipart {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 640, 480))
	r := rand.New(rand.NewPCG(3, 4))
	for y := 0; y < 480; y++ {
		for x := 0; x < 640; x++ {
			img.Set(x, y, color.RGBA{uint8(r.IntN(256)), uint8(x % 256), uint8(y % 256), 255})
		}
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "me.png")
	_ = png.Encode(fw, img)
	_ = mw.Close()
	return mtMultipart{buf: &buf, ct: mw.FormDataContentType()}
}

func mtStrings(v any) []string {
	arr, _ := v.([]any)
	out := []string{}
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func mtPtr[T any](v T) *T { return &v }

func mtDate(y, m, d int) *time.Time {
	t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
	return &t
}

// TestDemoTenantSendsNoMail: demo tenants never send mail – no login code, whatever the address.
func TestDemoTenantSendsNoMail(t *testing.T) {
	e := newManualEnv(t)
	slug := "md-" + uuid.NewString()[:8]
	tn, err := store.CreateTenant(context.Background(), e.s.DB.Sys, store.TenantInput{Name: "Demo " + slug, Slug: slug, Status: store.TenantActive,
		Settings: store.TenantSettings{AuthMode: store.AuthManual, AllowNewUsers: true, Demo: true}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = e.s.DB.Sys.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, tn.ID) })
	email := "demo." + uuid.NewString()[:6] + "@corp.test"
	e.user(tn, email, store.RoleEmployee)
	if r := e.do("POST", "/api/auth/email/start", map[string]string{"tenant": tn.Slug, "email": email}); r.code != 403 || r.body["error"] != errDemoNoMail {
		t.Fatalf("demo tenant email start: %d %v", r.code, r.body)
	}
}

// Closed beta: a player's personal invite code no longer unlocks new people (no mail sent); the admin invite link
// still does.
func TestEmailClosedBetaOnlyAdminInvites(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantBeta, true, "corp.test")
	inviter := e.user(tn, "inv."+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)
	var code string
	_ = e.s.DB.InTenant(context.Background(), tn.ID, func(tx pgx.Tx) error {
		var err error
		code, err = store.GetOrCreateReferralCode(context.Background(), tx, inviter, tn.ID, game.NewReferralCode)
		return err
	})
	email := "beta." + uuid.NewString()[:6] + "@corp.test"
	e.do("POST", "/api/auth/email/start", map[string]string{"tenant": tn.Slug, "email": email}, &http.Cookie{Name: refCookie, Value: code})
	time.Sleep(150 * time.Millisecond)
	if e.mail.count() != 0 {
		t.Fatal("closed beta: a player's invite must not unlock sign-up")
	}
	admin := uuid.New()
	if _, err := e.s.DB.Sys.Exec(context.Background(), `INSERT INTO users (id, tenant_id, email, display_name, role, account_enabled)
		VALUES ($1, $2, $3, 'Admin', 'tenant_admin', true)`, admin, tn.ID, "adm."+uuid.NewString()[:6]+"@corp.test"); err != nil {
		t.Fatal(err)
	}
	if err := e.s.DB.InTenant(context.Background(), tn.ID, func(tx pgx.Tx) error {
		return store.SetTenantInviteCode(context.Background(), tx, tn.ID, "betalink123", admin)
	}); err != nil {
		t.Fatal(err)
	}
	e.do("POST", "/api/auth/email/start", map[string]string{"tenant": tn.Slug, "email": email}, &http.Cookie{Name: refCookie, Value: "betalink123"})
	e.mail.wait(t, 1) // the admin invite link works
}

func TestSignupAllowed(t *testing.T) {
	fam := store.Tenant{Edition: store.EditionFamily, Status: store.TenantInvite}
	open := store.Tenant{Edition: store.EditionCompany, Status: store.TenantInvite}
	filtered := store.Tenant{Edition: store.EditionCompany, Status: store.TenantInvite, EmailDomains: []string{"corp.test"}}
	active := store.Tenant{Edition: store.EditionCompany, Status: store.TenantActive, EmailDomains: []string{"corp.test"},
		Settings: store.TenantSettings{AllowNewUsers: true}}
	for _, c := range []struct {
		name   string
		t      store.Tenant
		email  string
		ref    string
		want   bool
		reason string
	}{
		{"family invite, signup off", fam, "x@gmail.test", "tlink", true, ""},
		{"family without invite", fam, "x@gmail.test", "", false, "signup_disabled"},
		{"company without domain filter, invite", open, "x@any.test", "tlink", true, ""},
		{"domain filter, invite, foreign domain", filtered, "x@other.test", "tlink", false, "domain_mismatch"},
		{"domain filter, invite, matching domain", filtered, "x@corp.test", "tlink", true, ""},
		{"active, signup on, matching domain", active, "x@corp.test", "", true, ""},
		{"active, signup on, foreign domain", active, "x@other.test", "", false, "domain_mismatch"},
	} {
		if ok, reason := signupAllowed(c.t, c.email, c.ref); ok != c.want || reason != c.reason {
			t.Errorf("%s: got %v %q", c.name, ok, reason)
		}
	}
}

func TestEmailFamilyInviteWithoutSignupSetting(t *testing.T) {
	e := newManualEnv(t)
	slug := "mt-" + uuid.NewString()[:8]
	tn, err := store.CreateTenant(context.Background(), e.s.DB.Sys, store.TenantInput{Name: "Family " + slug, Slug: slug,
		Status: store.TenantInvite, Edition: store.EditionFamily, Settings: store.TenantSettings{AuthMode: store.AuthManual}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = e.s.DB.Sys.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, tn.ID) })
	admin := e.user(tn, "adm."+uuid.NewString()[:6]+"@family.test", store.RoleTenantAdmin)
	if err := e.s.DB.InTenant(context.Background(), tn.ID, func(tx pgx.Tx) error {
		return store.SetTenantInviteCode(context.Background(), tx, tn.ID, "tfamlink12", admin)
	}); err != nil {
		t.Fatal(err)
	}
	email := "cousin." + uuid.NewString()[:6] + "@gmail.test"
	e.do("POST", "/api/auth/email/start", map[string]string{"tenant": tn.Slug, "email": email})
	time.Sleep(150 * time.Millisecond)
	if e.mail.count() != 0 {
		t.Fatal("without invite no mail")
	}
	e.do("POST", "/api/auth/email/start", map[string]string{"tenant": tn.Slug, "email": email}, &http.Cookie{Name: refCookie, Value: "tfamlink12"})
	msg := e.mail.wait(t, 1)
	r := e.do("POST", "/api/auth/email/verify", map[string]string{"token": mtTokenRe.FindStringSubmatch(msg.Text)[1]})
	if r.code != 200 {
		t.Fatalf("verify: %d %v", r.code, r.body)
	}
}
