package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/jobs"
	"github.com/teamguess/backend/internal/seed"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// demoGuest enters a demo tenant as a new guest (fresh client IP: the per-IP enter limit is not under test here).
func (e *manualEnv) demoGuest(tn store.Tenant) (uuid.UUID, *http.Cookie) {
	e.t.Helper()
	ip := e.ip
	e.ip = "10.99." + uuid.NewString()[:2] + ".1:1234"
	defer func() { e.ip = ip }()
	r := e.do("POST", "/api/auth/demo/enter", map[string]string{"tenant": tn.Slug})
	c := mtSession(e.t, r)
	p, _ := e.storedSession(c)
	return p.UserID, c
}

// uploadForm: multipart body with one file part of n bytes (a real PNG for small sizes, random bytes otherwise).
func uploadForm(t *testing.T, n int) mtMultipart {
	t.Helper()
	var data []byte
	if n <= 0 {
		var b bytes.Buffer
		_ = png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 64, 64)))
		data = b.Bytes()
	} else {
		data = make([]byte, n)
		_, _ = rand.Read(data)
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "photo.png")
	_, _ = fw.Write(data)
	_ = mw.Close()
	return mtMultipart{buf: &buf, ct: mw.FormDataContentType()}
}

// TestDemoGuestSessionCap: guest sessions end auth.DemoSessionAge after the login and are never extended.
func TestDemoGuestSessionCap(t *testing.T) {
	e := newManualEnv(t)
	demo := e.demoTenant(true)
	_, c := e.demoGuest(demo)
	p, ttl := e.storedSession(c)
	if !p.Demo || p.ExpiresAt-p.LoginAt != int64(auth.DemoSessionAge/time.Second) || ttl > auth.DemoSessionAge || ttl < auth.DemoSessionAge-time.Minute {
		t.Fatalf("guest session: %+v ttl %v", p, ttl)
	}
	me := e.do("GET", "/api/me", nil, c)
	lim, _ := me.body["demoLimits"].(map[string]any)
	if lim["uploadMaxBytes"] != float64(DemoUploadMaxBytes) || lim["sessionEndsAt"] == nil {
		t.Errorf("me.demoLimits: %v", me.body["demoLimits"])
	}
	// a non-demo tenant has no demo limits
	normal := e.demoTenant(false)
	uid := e.user(normal, "p."+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)
	if r := e.do("GET", "/api/me", nil, e.sessionFor(normal, uid, store.RolePlayer).cookies...); r.body["demoLimits"] != nil {
		t.Errorf("normal tenant demoLimits: %v", r.body["demoLimits"])
	}
}

// TestDemoGuardRefusals: invites, referral links, push, credentials, AI connections, chat writes and destructive
// family edits are refused for guests and players of demo tenants – not for staff, not in other tenants.
func TestDemoGuardRefusals(t *testing.T) {
	e := newManualEnv(t)
	demo := e.familyTenant("unlimited", true)
	_, guest := e.demoGuest(demo)
	player, playerSess := e.famPlayer(demo, "pl."+uuid.NewString()[:6]+"@example.com")
	_ = player
	pid := uuid.NewString()
	refused := []struct{ method, path string }{
		{"POST", "/api/family/persons/" + pid + "/invite"},
		{"GET", "/api/me/referral"},
		{"GET", "/api/me/referrals"},
		{"POST", "/api/push/subscriptions"},
		{"POST", "/api/me/password"},
		{"POST", "/api/me/passkeys/register/start"},
		{"POST", "/api/me/totp/setup"},
		{"POST", "/api/me/reauth/start"},
		{"POST", "/api/oauth/authorize"},
		{"POST", "/api/chat/direct"},
		{"POST", "/api/chat/upload"},
		{"POST", "/api/chat/" + pid + "/messages"},
		{"POST", "/api/chat/groups"},
		{"PUT", "/api/family/persons/" + pid},
		{"DELETE", "/api/family/persons/" + pid},
		{"POST", "/api/family/persons/" + pid + "/photo"},
		{"DELETE", "/api/family/relations/" + pid},
	}
	for _, sess := range []*http.Cookie{guest, playerSess} {
		for _, rq := range refused {
			if r := e.do(rq.method, rq.path, map[string]any{}, sess); r.code != 403 || r.body["error"] != errDemoForbidden {
				t.Errorf("%s %s: %d %v", rq.method, rq.path, r.code, r.body)
			}
		}
	}
	// staff of the demo tenant and players of normal tenants are not affected
	admin := e.user(demo, "adm."+uuid.NewString()[:6]+"@example.com", store.RoleTenantAdmin)
	adminSess := e.sessionFor(demo, admin, store.RoleTenantAdmin).cookies[0]
	normal := e.familyTenant("unlimited", false)
	_, normalSess := e.famPlayer(normal, "n."+uuid.NewString()[:6]+"@corp.test")
	for _, sess := range []*http.Cookie{adminSess, normalSess} {
		for _, rq := range refused {
			if r := e.do(rq.method, rq.path, map[string]any{}, sess); r.body["error"] == errDemoForbidden {
				t.Errorf("not restricted: %s %s: %d %v", rq.method, rq.path, r.code, r.body)
			}
		}
	}
	// the invitable list is empty in demo tenants
	if code, _, body := e.rawGet("GET", "/api/family/invitable", playerSess); code != 200 || string(bytes.TrimSpace(body)) != "[]" {
		t.Errorf("invitable: %d %s", code, body)
	}
	// content creation is rate-limited per account and hour
	limited := false
	for i := 0; i < 12; i++ {
		if r := e.do("POST", "/api/game/instance/"+uuid.NewString()+"/report", map[string]any{}, guest); r.code == 429 {
			limited = i == 10
			break
		}
	}
	if !limited {
		t.Error("report rate limit not after 10 requests")
	}
}

// TestDemoInviteLinksRefused: join links and lobby links can't be created in demo tenants, and family invites
// (mail or copied link) are refused even for staff.
func TestDemoInviteLinksRefused(t *testing.T) {
	e := newManualEnv(t)
	demo := e.familyTenant("unlimited", true)
	admin := e.user(demo, "adm."+uuid.NewString()[:6]+"@example.com", store.RoleTenantAdmin)
	sess := e.sessionFor(demo, admin, store.RoleTenantAdmin).cookies
	for _, path := range []string{"/invite-link", "/lobby-link"} {
		if r := e.do("POST", "/api/admin/tenants/"+demo.ID.String()+path, nil, sess...); r.code != 403 || r.body["error"] != errDemoForbidden {
			t.Errorf("%s: %d %v", path, r.code, r.body)
		}
	}
	if n := e.count(`SELECT count(*) FROM tenant_invite_codes WHERE tenant_id=$1`, demo.ID); n != 0 {
		t.Errorf("invite codes: %d", n)
	}
	pid := e.famInsert(demo, store.FamilyPerson{Kind: "person", GivenName: "Opa", Surname: "Demo"})
	for _, copyLink := range []bool{false, true} {
		r := e.do("POST", "/api/family/persons/"+pid.String()+"/invite",
			map[string]any{"email": "opa." + uuid.NewString()[:6] + "@corp.test", "copyLink": copyLink}, sess...)
		if r.body["error"] != errDemoNoMail {
			t.Errorf("admin family invite (copyLink %v): %d %v", copyLink, r.code, r.body)
		}
	}
	if n := e.count(`SELECT count(*) FROM invitations WHERE tenant_id=$1`, demo.ID); n != 0 {
		t.Errorf("invitations: %d", n)
	}
	if n := e.mail.count(); n != 0 {
		t.Errorf("mails sent: %d", n)
	}
}

// TestDemoNoMail: no code path of a demo tenant sends an email (login codes, resets, chat digest, invitations).
func TestDemoNoMail(t *testing.T) {
	e := newManualEnv(t)
	demo := e.demoTenant(true)
	if _, err := e.s.DB.Sys.Exec(context.Background(), `UPDATE tenants SET settings = settings || '{"authMode":"manual"}' WHERE id=$1`, demo.ID); err != nil {
		t.Fatal(err)
	}
	e.s.invalidateTenant(demo.ID)
	email := "p." + uuid.NewString()[:6] + "@corp.test"
	uid := e.user(demo, email, store.RolePlayer)
	if r := e.do("POST", "/api/auth/email/start", map[string]string{"tenant": demo.Slug, "email": email}); r.code != 403 || r.body["error"] != errDemoNoMail {
		t.Errorf("email start: %d %v", r.code, r.body)
	}
	admin := e.user(demo, "adm."+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	sess := e.sessionFor(demo, admin, store.RoleTenantAdmin).cookies
	if r := e.do("POST", "/api/admin/users/"+uid.String()+"/send-reset", nil, sess...); r.code != 403 {
		t.Errorf("send reset: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/me/reauth/start", nil, e.sessionFor(demo, uid, store.RolePlayer).cookies...); r.code != 403 {
		t.Errorf("reauth: %d %v", r.code, r.body)
	}
	tn, _ := e.s.tenant(context.Background(), demo.ID)
	if err := e.s.runChatMailDigest(context.Background(), tn, time.Now()); err != nil {
		t.Error(err)
	}
	time.Sleep(100 * time.Millisecond) // mails go out asynchronously
	if n := e.mail.count(); n != 0 {
		t.Errorf("mails sent from a demo tenant: %d", n)
	}
}

// TestDemoUploadLimit: uploads above 1 MB are refused in demo tenants before decoding (413 demo_upload_too_large);
// other tenants keep their limits.
func TestDemoUploadLimit(t *testing.T) {
	e := newManualEnv(t)
	demo := e.demoTenant(true)
	_, guest := e.demoGuest(demo)
	r := e.do("POST", "/api/uploads", uploadForm(t, DemoUploadMaxBytes+10_000), guest)
	if r.code != 413 || r.body["error"] != errDemoUploadTooLarge || r.body["maxBytes"] != float64(DemoUploadMaxBytes) {
		t.Errorf("too large: %d %v", r.code, r.body)
	}
	// a single file just above the limit inside a body that fits the request cap (two-file editor uploads)
	if r := e.do("POST", "/api/uploads", uploadForm(t, DemoUploadMaxBytes+1), guest); r.code != 413 {
		t.Errorf("file above limit: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/me/photo", uploadForm(t, 3<<20), guest); r.code != 413 || r.body["error"] != errDemoUploadTooLarge {
		t.Errorf("photo too large: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/uploads", uploadForm(t, 0), guest); r.code != 200 {
		t.Errorf("small upload: %d %v", r.code, r.body)
	}
	// normal tenant: the same 1.2 MB is read and decoded (invalid image), not refused for its size
	normal := e.demoTenant(false)
	uid := e.user(normal, "p."+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)
	if r := e.do("POST", "/api/uploads", uploadForm(t, DemoUploadMaxBytes+10_000), e.sessionFor(normal, uid, store.RolePlayer).cookies...); r.code == 413 {
		t.Errorf("normal tenant: %d %v", r.code, r.body)
	}
}

// TestDemoAIQuota: in demo tenants every AI call is charged before the provider is asked – 5 per account and day,
// 25 for the tenant – and refused once exhausted; system work is charged too.
func TestDemoAIQuota(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	demo := e.demoTenant(true)
	if err := store.SetTenantAISettings(ctx, e.s.DB.Sys, demo.ID, []byte(`{"version":2,"override":true,"enabled":true,"provider":"fake"}`)); err != nil {
		t.Fatal(err)
	}
	e.s.Engine.RDB = e.s.RDB // per-account share lives in Redis
	_, guest := e.demoGuest(demo)
	for i := 0; i < game.DemoAIPerAccount; i++ {
		if r := e.do("POST", "/api/questions/translate", map[string]string{"text": "Wer hat einen Hund?"}, guest); r.code != 200 {
			t.Fatalf("translate %d: %d %v", i, r.code, r.body)
		}
	}
	if r := e.do("POST", "/api/questions/translate", map[string]string{"text": "Wer hat eine Katze?"}, guest); r.code != 429 || r.body["error"] != "ai_pool_exhausted" {
		t.Errorf("per-account cap: %d %v", r.code, r.body)
	}
	tn, _ := e.s.tenant(ctx, demo.ID)
	settings := e.s.Engine.AISettings(ctx, tn)
	// other accounts drain the tenant pool; then nobody gets AI any more, system work included
	for i := game.DemoAIPerAccount; i < game.DemoAIPool; i++ {
		if _, err := e.s.Engine.ChargeAI(ctx, tn, settings, uuid.New()); err != nil {
			t.Fatalf("charge %d: %v", i, err)
		}
	}
	if _, err := e.s.Engine.ChargeAI(ctx, tn, settings, uuid.New()); err == nil {
		t.Error("pool not exhausted")
	}
	if _, err := e.s.Engine.ChargeDemoAI(ctx, tn, settings); err == nil {
		t.Error("system AI work bypasses the exhausted pool")
	}
	_, guest2 := e.demoGuest(demo)
	if r := e.do("POST", "/api/questions/translate", map[string]string{"text": "Wer hat ein Pferd?"}, guest2); r.code != 429 {
		t.Errorf("exhausted pool: %d %v", r.code, r.body)
	}
	// other tenants: ChargeDemoAI is a no-op
	normal := e.demoTenant(false)
	if _, err := e.s.Engine.ChargeDemoAI(ctx, normal, settings); err != nil {
		t.Errorf("normal tenant: %v", err)
	}
}

// TestDemoGuestCleanup: guests whose session ended are purged with their questions and uploaded files; younger
// guests, other accounts and non-demo tenants stay.
func TestDemoGuestCleanup(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	demo := e.demoTenant(true)
	old, _ := e.demoGuest(demo)
	young, _ := e.demoGuest(demo)
	player := e.user(demo, "p."+uuid.NewString()[:6]+"@example.com", store.RolePlayer)
	// the old guest's question with an image, a chat photo, and an unreferenced upload older than a session
	img := storage.UploadKey(demo.ID)
	chat := storage.ChatKey(demo.ID, old)
	stale := storage.UploadKey(demo.ID)
	for _, k := range []string{img, storage.UploadOriginalKey(img), chat, stale} {
		if err := e.s.Storage.Put(ctx, k, []byte("x"), "image/jpeg"); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.s.DB.InTenant(ctx, demo.ID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO questions (tenant_id, creator_id, category, target, source_lang, text_de, image_key, options, status)
			VALUES ($1, $2, 'general', 'person', 'de', 'Wer?', $3, '[]', 'active')`, demo.ID, old, img)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.DB.Sys.Exec(ctx, `UPDATE users SET created_at = now() - interval '63 minutes' WHERE id=$1`, old); err != nil {
		t.Fatal(err)
	}
	// a guest of a non-demo tenant (data inconsistency) is never touched by the demo cleanup
	normal := e.demoTenant(false)
	var other uuid.UUID
	if err := e.s.DB.InTenant(ctx, normal.ID, func(tx pgx.Tx) error {
		var err error
		other, err = store.CreateGuest(ctx, tx, normal.ID, "Gast 0001")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	_, _ = e.s.DB.Sys.Exec(ctx, `UPDATE users SET created_at = now() - interval '3 hours' WHERE id=$1`, other)

	for _, tn := range []store.Tenant{demo, normal} {
		if err := jobs.RunDemoGuestCleanup(ctx, e.s.Engine, tn, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if n := e.count(`SELECT count(*) FROM users WHERE id=$1`, old); n != 0 {
		t.Error("expired guest not purged")
	}
	if n := e.count(`SELECT count(*) FROM questions WHERE creator_id=$1`, old); n != 0 {
		t.Error("guest question kept")
	}
	for _, id := range []uuid.UUID{young, player, other} {
		if n := e.count(`SELECT count(*) FROM users WHERE id=$1`, id); n != 1 {
			t.Errorf("account %s purged", id)
		}
	}
	for _, k := range []string{img, storage.UploadOriginalKey(img), chat} {
		if e.exists(k) {
			t.Errorf("file kept: %s", k)
		}
	}
	if !e.exists(stale) {
		t.Error("fresh unreferenced upload deleted (its uploader may still be editing)")
	}
	// an unreferenced upload older than a guest session goes too (the demo job's cutoff; "now" shifted instead of
	// backdating the file)
	if _, err := jobs.CleanupUploadsOlderThan(ctx, e.s.DB.Sys, e.s.Storage, demo.ID, time.Now().Add(2*time.Hour),
		auth.DemoSessionAge+game.DemoGuestGrace); err != nil {
		t.Fatal(err)
	}
	if e.exists(stale) {
		t.Error("stale upload kept")
	}
}

// TestDemoReset: the nightly reset restores the seeded dataset (snapshot taken on the first run), removes guests and
// everything they created, and leaves other tenants untouched.
func TestDemoReset(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	slug := "dr-" + uuid.NewString()[:8]
	e.s.Cfg.DemoTenants = slug + ":company:paper"
	demo, err := store.CreateTenant(ctx, e.s.DB.Sys, store.TenantInput{Name: "Paper " + slug, Slug: slug, Plan: "unlimited",
		Settings: store.TenantSettings{Demo: true, AuthMode: store.AuthManual}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = e.s.DB.Sys.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, demo.ID)
		_ = e.s.Storage.Delete(context.Background(), demoSnapshotKey(demo.ID))
	})
	if _, err := seed.GenerateDemoDataset(ctx, e.s.DB, e.s.Storage, demo, seed.DatasetPaper); err != nil {
		t.Fatal(err)
	}
	people := e.count(`SELECT count(*) FROM users WHERE tenant_id=$1`, demo.ID)
	questions := e.count(`SELECT count(*) FROM questions WHERE tenant_id=$1`, demo.ID)
	// a non-demo tenant with data
	normal := e.demoTenant(false)
	np := e.user(normal, "keep."+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)

	vandalize := func() uuid.UUID {
		guest, _ := e.demoGuest(demo)
		if err := e.s.DB.InTenant(ctx, demo.ID, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `INSERT INTO questions (tenant_id, creator_id, category, target, source_lang, text_de, options, status)
				VALUES ($1, $2, 'general', 'person', 'de', 'Vandalismus?', '[]', 'active')`, demo.ID, guest); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `UPDATE users SET display_name='Vandal' WHERE tenant_id=$1 AND NOT guest`, demo.ID)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		_ = e.s.DB.InTenant(ctx, demo.ID, func(tx pgx.Tx) error {
			return store.SetTenantInviteCode(ctx, tx, demo.ID, "vandal"+uuid.NewString()[:6], guest)
		})
		return guest
	}
	check := func(run string, guest uuid.UUID) {
		t.Helper()
		if n := e.count(`SELECT count(*) FROM users WHERE tenant_id=$1`, demo.ID); n != people {
			t.Errorf("%s: users %d, want %d", run, n, people)
		}
		if n := e.count(`SELECT count(*) FROM users WHERE tenant_id=$1 AND (guest OR display_name='Vandal')`, demo.ID); n != 0 {
			t.Errorf("%s: guest or renamed people left: %d", run, n)
		}
		if n := e.count(`SELECT count(*) FROM users WHERE id=$1`, guest); n != 0 {
			t.Errorf("%s: guest kept", run)
		}
		if n := e.count(`SELECT count(*) FROM questions WHERE tenant_id=$1`, demo.ID); n != questions {
			t.Errorf("%s: questions %d, want %d", run, n, questions)
		}
		if n := e.count(`SELECT count(*) FROM tenant_invite_codes WHERE tenant_id=$1`, demo.ID); n != 0 {
			t.Errorf("%s: invite code kept", run)
		}
		if n := e.count(`SELECT count(*) FROM users WHERE tenant_id=$1 AND photo_key IS NOT NULL`, demo.ID); n == 0 {
			t.Errorf("%s: photos not restored", run)
		}
		if n := e.count(`SELECT count(*) FROM users WHERE id=$1`, np); n != 1 {
			t.Errorf("%s: other tenant touched", run)
		}
	}

	// first run: no snapshot yet → wipe + generate + snapshot
	g := vandalize()
	if err := e.s.ResetDemoTenant(ctx, demo.ID); err != nil {
		t.Fatal(err)
	}
	check("generated", g)
	if path, ok := e.s.loadDemoSnapshot(ctx, demo); !ok {
		t.Fatal("no usable snapshot after the first reset")
	} else {
		_ = os.Remove(path)
	}
	// photos of the dataset are readable files
	var key string
	_ = e.s.DB.Sys.QueryRow(ctx, `SELECT photo_key FROM users WHERE tenant_id=$1 AND photo_key IS NOT NULL LIMIT 1`, demo.ID).Scan(&key)
	if !e.exists(key) {
		t.Errorf("photo file missing: %s", key)
	}

	// second run: from the snapshot
	g = vandalize()
	if err := e.s.ResetDemoTenant(ctx, demo.ID); err != nil {
		t.Fatal(err)
	}
	check("snapshot", g)
	_ = e.s.DB.Sys.QueryRow(ctx, `SELECT photo_key FROM users WHERE tenant_id=$1 AND photo_key IS NOT NULL LIMIT 1`, demo.ID).Scan(&key)
	if !e.exists(key) {
		t.Errorf("restored photo file missing: %s", key)
	}

	// non-demo tenants are never reset
	if err := e.s.ResetDemoTenant(ctx, normal.ID); err != nil {
		t.Fatal(err)
	}
	if n := e.count(`SELECT count(*) FROM users WHERE id=$1`, np); n != 1 {
		t.Error("non-demo tenant reset")
	}
}

// TestGuestNeverStaff: demo guests can't be promoted to staff (API and database constraint).
func TestGuestNeverStaff(t *testing.T) {
	e := newManualEnv(t)
	demo := e.demoTenant(true)
	guest, _ := e.demoGuest(demo)
	home := e.demoTenant(false)
	super := e.user(home, "super."+uuid.NewString()[:6]+"@corp.test", store.RoleSuperAdmin)
	sc := e.sessionFor(home, super, store.RoleSuperAdmin).cookies
	for _, role := range []string{store.RoleModerator, store.RoleTenantAdmin, store.RoleSuperAdmin} {
		r := e.do("PATCH", "/api/admin/users/"+guest.String()+"?tenant="+demo.ID.String(), map[string]any{"role": role}, sc...)
		if r.code == 200 {
			t.Errorf("guest promoted to %s", role)
		}
	}
	if _, err := e.s.DB.Sys.Exec(context.Background(), `UPDATE users SET role='tenant_admin' WHERE id=$1`, guest); err == nil {
		t.Error("database accepts a staff guest")
	}
	if r := e.role(demo, guest); r != store.RolePlayer {
		t.Errorf("guest role: %s", r)
	}
}
