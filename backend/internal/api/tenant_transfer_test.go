package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
	"github.com/teamguess/backend/internal/tenantio"
)

func (e *manualEnv) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.s.DB.Sys.Exec(context.Background(), sql, args...); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
}

func (e *manualEnv) put(key, content string) {
	e.t.Helper()
	if err := e.s.Storage.Put(context.Background(), key, []byte(content), "image/jpeg"); err != nil {
		e.t.Fatal(err)
	}
}

func (e *manualEnv) str(sql string, args ...any) string {
	e.t.Helper()
	var s string
	if err := e.s.DB.Sys.QueryRow(context.Background(), sql, args...).Scan(&s); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
	return s
}

// superSession: super admin living in its own host tenant.
func (e *manualEnv) superSession() []*http.Cookie {
	host := e.tenant(store.TenantActive, false)
	sa := e.user(host, "sa-"+uuid.NewString()[:6]+"@x.test", store.RoleSuperAdmin)
	return e.sessionFor(host, sa, store.RoleSuperAdmin).cookies
}

func (e *manualEnv) exportZip(tn store.Tenant, sess []*http.Cookie) []byte {
	e.t.Helper()
	w := e.raw("GET", "/api/admin/tenants/"+tn.ID.String()+"/backup", "", nil, sess...)
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/zip" {
		e.t.Fatalf("export: %d %s", w.Code, w.Body.String())
	}
	return w.Body.Bytes()
}

func importForm(confirm string, zipData []byte) mtMultipart {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("confirm", confirm)
	fw, _ := mw.CreateFormFile("file", "export.zip")
	_, _ = fw.Write(zipData)
	_ = mw.Close()
	return mtMultipart{buf: &buf, ct: mw.FormDataContentType()}
}

func (e *manualEnv) importZip(tn store.Tenant, zipData []byte, sess []*http.Cookie) mtResp {
	e.t.Helper()
	return e.do("POST", "/api/admin/tenants/"+tn.ID.String()+"/restore", importForm(tn.Slug, zipData), sess...)
}

// buildZip: archive from name → content (for malformed-archive tests).
func buildZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		fw, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(fw, content)
	}
	_ = zw.Close()
	return buf.Bytes()
}

func zipEntries(t *testing.T, data []byte) map[string][]byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		out[f.Name] = b
	}
	return out
}

// seedCompany fills a company tenant: department, three users (manager chain), photo with sidecars, a question
// with an uploaded image, an answered instance, points, stats and trainer data.
func (e *manualEnv) seedCompany(tn store.Tenant) (anna, carl uuid.UUID) {
	e.t.Helper()
	tid := tn.ID
	dept := uuid.New()
	e.exec(`INSERT INTO departments (id, tenant_id, name) VALUES ($1,$2,'Sales')`, dept, tid)
	anna = e.user(tn, "anna@corp.test", store.RolePlayer)
	bob := e.user(tn, "bob@corp.test", store.RolePlayer)
	carl = e.user(tn, "carl@corp.test", store.RoleTenantAdmin)
	e.exec(`UPDATE users SET department_id=$2, manager_id=$3 WHERE id=$1`, carl, dept, anna)
	photo := storage.VersionedPhotoKey(tid, anna)
	e.put(photo, "anna-photo")
	e.put(storage.OriginalKey(photo), "anna-original")
	e.put(storage.CropKey(photo), `{"x":0}`)
	e.exec(`UPDATE users SET photo_key=$2 WHERE id=$1`, anna, photo)
	img := storage.UploadKey(tid)
	e.put(img, "question-image")
	q := uuid.New()
	e.exec(`INSERT INTO questions (id, tenant_id, creator_id, category, target, source_lang, text_en, image_key, options, status)
		VALUES ($1,$2,$3,'fun','self','en','Which?',$4,'[{"en":"A"},{"en":"B"}]','active')`, q, tid, bob, img)
	inst := uuid.New()
	e.exec(`INSERT INTO question_instances (id, tenant_id, user_id, kind, question_id, subject_id, payload, correct_index, answered_at, chosen_index, result, points)
		VALUES ($1,$2,$3,'personalized',$4,$5,jsonb_build_object('image',$6::text,'optionRefs',jsonb_build_array($7::text)),1,now(),1,'correct',30)`,
		inst, tid, bob, q, anna, photo, anna.String())
	e.exec(`INSERT INTO points_ledger (tenant_id, user_id, points, reason) VALUES ($1,$2,30,'answer'),($1,$3,5,'bonus')`, tid, bob, anna)
	e.exec(`INSERT INTO player_stats (user_id, tenant_id, xp, level, points, answered, correct) VALUES ($1,$2,300,3,30,1,1)`, bob, tid)
	e.exec(`INSERT INTO player_knowledge (tenant_id, user_id, subject_id, facet, correct) VALUES ($1,$2,$3,'face',2)`, tid, bob, anna)
	e.exec(`INSERT INTO autogen_stats (tenant_id, template, subject_id, plays) VALUES ($1,'face',$2,4)`, tid, anna)
	e.exec(`INSERT INTO question_seen (tenant_id, user_id, question_id) VALUES ($1,$2,$3)`, tid, bob, q)
	e.exec(`INSERT INTO question_reports (tenant_id, reporter_id, instance_id, kind, question_id, question_key, reason)
		VALUES ($1,$2,$3,'personalized',$4,$5,'wrong')`, tid, bob, inst, q, "q:"+q.String())
	e.exec(`INSERT INTO user_settings (user_id, tenant_id, locale) VALUES ($1,$2,'de')`, bob, tid)
	e.exec(`INSERT INTO local_credentials (user_id, password_hash, totp_secret_enc, totp_enabled, failed_attempts) VALUES ($1,'secret-hash','not-decryptable',true,3)`, bob)
	e.exec(`UPDATE users SET entra_oid='oid-bob-`+tid.String()[:8]+`' WHERE id=$1`, bob)
	e.exec(`UPDATE tenants SET settings = settings || '{"timezone":"America/New_York","shortcodes":true}'::jsonb WHERE id=$1`, tid)
	return anna, carl
}

// TestTenantTransferCompany: export → import into another company tenant (all UUIDs collide → remapped),
// restore into the source itself (UUIDs kept), identity and secrets stay, photos are copied/cleaned up.
func TestTenantTransferCompany(t *testing.T) {
	e := newManualEnv(t)
	sa := e.superSession()
	src := e.tenant(store.TenantActive, false, "corp.test")
	anna, carl := e.seedCompany(src)
	dst := e.tenant(store.TenantInvite, false, "other.test")
	e.setPlan(dst, plans.Unlimited)
	oldUser := e.user(dst, "old@other.test", store.RolePlayer)
	oldPhoto := storage.VersionedPhotoKey(dst.ID, oldUser)
	e.put(oldPhoto, "old")
	e.exec(`UPDATE users SET photo_key=$2 WHERE id=$1`, oldUser, oldPhoto)
	// kept: the target's super admin account (not in the archive) survives the import
	keptSA := e.user(dst, "root@other.test", store.RoleSuperAdmin)
	oldSess := e.sessionFor(dst, oldUser, store.RolePlayer).cookies

	// company skin package travels with the archive (bytea column in tenant_brands)
	if r := e.do("PUT", "/api/admin/tenants/"+src.ID.String()+"/brand", exampleBrandForm(t, nil), sa...); r.code != 200 {
		t.Fatalf("brand upload: %d %v", r.code, r.body)
	}
	srcBrand := e.str(`SELECT version FROM tenant_brands WHERE tenant_id=$1`, src.ID)
	data := e.exportZip(src, sa)
	files := zipEntries(t, data)
	var m struct {
		Format  string         `json:"format"`
		Version int            `json:"version"`
		Counts  map[string]int `json:"counts"`
		Media   int            `json:"media"`
		Tenant  struct{ Slug, Edition string }
	}
	if err := json.Unmarshal(files["manifest.json"], &m); err != nil {
		t.Fatal(err)
	}
	if m.Format != "teamguess-tenant-export" || m.Version != 1 || m.Tenant.Slug != src.Slug || m.Tenant.Edition != "company" ||
		m.Counts["users"] != 3 || m.Counts["points_ledger"] != 2 || m.Media != 4 {
		t.Fatalf("manifest: %+v", m)
	}
	// password hashes are part of the backup (accounts keep their password), lockout state is not
	if c := string(files["tables/local_credentials.ndjson"]); !strings.Contains(c, "secret-hash") || strings.Contains(c, "failed_attempts") {
		t.Errorf("credentials in backup: %q", c)
	}

	r := e.importZip(dst, data, sa)
	if r.code != 200 {
		t.Fatalf("import: %d %v", r.code, r.body)
	}
	counts, _ := r.body["counts"].(map[string]any)
	if counts["users"] != float64(3) || counts["questions"] != float64(1) || r.body["media"] != float64(4) ||
		r.body["keptUsers"] != float64(1) || r.body["remapped"].(float64) < 5 {
		t.Fatalf("result: %v", r.body)
	}
	// identity of the target unchanged, game settings taken over
	got, _ := store.GetTenant(context.Background(), e.s.DB.Sys, dst.ID)
	if got.Slug != dst.Slug || got.Name != dst.Name || got.Status != store.TenantInvite || got.EmailDomains[0] != "other.test" ||
		got.Settings.Timezone != "America/New_York" || !got.Settings.Shortcodes || got.Settings.AuthMode != store.AuthManual {
		t.Errorf("tenant after import: %+v", got)
	}
	if n := e.count(`SELECT count(*) FROM users WHERE tenant_id=$1`, dst.ID); n != 4 { // 3 imported + kept super admin
		t.Errorf("users: %d", n)
	}
	if n := e.count(`SELECT count(*) FROM users WHERE id=$1`, oldUser); n != 0 {
		t.Error("old user still there")
	}
	if n := e.count(`SELECT count(*) FROM users WHERE id=$1 AND tenant_id=$2`, keptSA, dst.ID); n != 1 {
		t.Error("kept super admin gone")
	}
	if e.exists(oldPhoto) {
		t.Error("old photo not deleted")
	}
	if r := e.do("GET", "/api/me", nil, oldSess...); r.code != 401 {
		t.Errorf("old session still valid: %d", r.code)
	}
	// source untouched; target got new ids (source still exists)
	if n := e.count(`SELECT count(*) FROM users WHERE tenant_id=$1`, src.ID); n != 3 {
		t.Errorf("source users: %d", n)
	}
	newAnna := e.str(`SELECT id::text FROM users WHERE tenant_id=$1 AND email='anna@corp.test'`, dst.ID)
	if newAnna == anna.String() {
		t.Error("colliding id not remapped")
	}
	if mgr := e.str(`SELECT coalesce(manager_id::text,'') FROM users WHERE tenant_id=$1 AND email='carl@corp.test'`, dst.ID); mgr != newAnna {
		t.Errorf("manager: %q want %q", mgr, newAnna)
	}
	if dep := e.str(`SELECT d.name FROM users u JOIN departments d ON d.id=u.department_id WHERE u.tenant_id=$1 AND u.email='carl@corp.test'`, dst.ID); dep != "Sales" {
		t.Errorf("department: %q", dep)
	}
	if role := e.str(`SELECT role FROM users WHERE tenant_id=$1 AND email='carl@corp.test'`, dst.ID); role != store.RoleTenantAdmin {
		t.Errorf("role: %s", role)
	}
	photo := e.str(`SELECT photo_key FROM users WHERE id=$1`, newAnna)
	if !strings.HasPrefix(photo, dst.ID.String()+"/photos/"+newAnna+"-") || !e.exists(photo) ||
		!e.exists(storage.OriginalKey(photo)) || !e.exists(storage.CropKey(photo)) {
		t.Errorf("photo: %s", photo)
	}
	img := e.str(`SELECT image_key FROM questions WHERE tenant_id=$1`, dst.ID)
	if !strings.HasPrefix(img, dst.ID.String()+"/uploads/") || !e.exists(img) {
		t.Errorf("image: %s", img)
	}
	// references inside JSON payloads follow the remap (subject ids, media keys)
	payload := e.str(`SELECT payload::text FROM question_instances WHERE tenant_id=$1`, dst.ID)
	if !strings.Contains(payload, newAnna) || !strings.Contains(payload, photo) || strings.Contains(payload, src.ID.String()) {
		t.Errorf("payload: %s", payload)
	}
	if n := e.count(`SELECT coalesce(sum(points),0) FROM points_ledger WHERE tenant_id=$1`, dst.ID); n != 35 {
		t.Errorf("points: %d", n)
	}
	for _, tbl := range []string{"player_stats", "player_knowledge", "autogen_stats", "question_seen", "question_reports", "user_settings"} {
		if n := e.count(`SELECT count(*) FROM `+tbl+` WHERE tenant_id=$1`, dst.ID); n != 1 {
			t.Errorf("%s: %d", tbl, n)
		}
	}
	// password hash and SSO id restored; the TOTP secret of another ENCRYPTION_KEY is dropped (TOTP off)
	if n := e.count(`SELECT count(*) FROM local_credentials c JOIN users u ON u.id=c.user_id WHERE u.tenant_id=$1
		AND u.email='bob@corp.test' AND c.password_hash='secret-hash' AND c.totp_secret_enc IS NULL AND NOT c.totp_enabled AND c.failed_attempts=0`, dst.ID); n != 1 {
		t.Errorf("credentials restored: %d", n)
	}
	if n := e.count(`SELECT count(*) FROM users WHERE tenant_id=$1 AND email='bob@corp.test' AND entra_oid LIKE 'oid-bob-%'`, dst.ID); n != 1 {
		t.Errorf("SSO id restored: %d", n)
	}
	if v := e.str(`SELECT version FROM tenant_brands WHERE tenant_id=$1 AND octet_length(package) > 0`, dst.ID); v != srcBrand {
		t.Errorf("brand package: %q, want %q", v, srcBrand)
	}
	// leaderboard rebuilt from points_ledger
	bobSess := e.sessionFor(dst, uuid.MustParse(e.str(`SELECT id::text FROM users WHERE tenant_id=$1 AND email='bob@corp.test'`, dst.ID)), store.RolePlayer).cookies
	if lb := e.do("GET", "/api/leaderboard?period=all", nil, bobSess...); lb.code != 200 || !strings.Contains(jsonString(lb.body["rows"]), "bob@corp.test") {
		t.Errorf("leaderboard: %d %v", lb.code, lb.body)
	}

	// restore into the source itself: ids are kept, photos replaced by fresh keys
	oldSrcPhoto := e.str(`SELECT photo_key FROM users WHERE id=$1`, anna)
	if r := e.importZip(src, data, sa); r.code != 200 || r.body["remapped"] != float64(0) {
		t.Fatalf("restore: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT count(*) FROM users WHERE id=ANY($1) AND tenant_id=$2`, []uuid.UUID{anna, carl}, src.ID); n != 2 {
		t.Errorf("restore kept ids: %d", n)
	}
	restored := e.str(`SELECT photo_key FROM users WHERE id=$1`, anna)
	if restored == oldSrcPhoto || !e.exists(restored) || e.exists(oldSrcPhoto) {
		t.Errorf("restore photo: %s (old %s, exists %v)", restored, oldSrcPhoto, e.exists(oldSrcPhoto))
	}
}

// TestTenantTransferCoversSchema: every table with a tenant_id is either exported or explicitly skipped.
func TestTenantTransferCoversSchema(t *testing.T) {
	e := newManualEnv(t)
	rows, err := e.s.DB.Sys.Query(context.Background(), `SELECT table_name::text FROM information_schema.columns
		WHERE table_schema = current_schema() AND column_name = 'tenant_id' AND table_name <> 'tenants'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	exported := map[string]bool{}
	for _, n := range tenantio.TableNames() {
		exported[n] = true
	}
	for rows.Next() {
		var name string
		_ = rows.Scan(&name)
		if _, skipped := tenantio.SkippedTables[name]; !exported[name] && !skipped {
			t.Errorf("table %s has a tenant_id but is neither exported nor in tenantio.SkippedTables", name)
		}
	}
}

func jsonString(v any) string { b, _ := json.Marshal(v); return string(b) }

// TestTenantTransferFamily: persons, relations, contributions, "not recorded" and person photos survive a
// round trip into another family tenant.
func TestTenantTransferFamily(t *testing.T) {
	e := newManualEnv(t)
	sa := e.superSession()
	src := e.familyTenant(plans.Unlimited, false)
	dst := e.familyTenant(plans.Unlimited, false)
	member := e.user(src, "mia@fam.test", store.RolePlayer)
	mother := e.famInsert(src, store.FamilyPerson{GivenName: "Maria", Surname: "Muster", Gender: "f"})
	child := e.famInsert(src, store.FamilyPerson{GivenName: "Mia", Surname: "Muster", Gender: "f", UserID: &member})
	key := storage.VersionedPhotoKey(src.ID, mother)
	e.put(key, "maria")
	e.exec(`UPDATE family_persons SET photo_key=$2 WHERE id=$1`, mother, key)
	rel := uuid.New()
	e.exec(`INSERT INTO family_relations (id, tenant_id, kind, a_id, b_id, created_by) VALUES ($1,$2,'parent',$3,$4,$5)`, rel, src.ID, mother, child, member)
	e.exec(`INSERT INTO family_contributions (tenant_id, user_id, kind, ref_id, fingerprint, points) VALUES ($1,$2,'relation',$3,'fp1',10)`, src.ID, member, rel)
	e.exec(`INSERT INTO family_not_recorded (tenant_id, person_id, aspect) VALUES ($1,$2,'father')`, src.ID, child)

	data := e.exportZip(src, sa)
	r := e.importZip(dst, data, sa)
	if r.code != 200 {
		t.Fatalf("import: %d %v", r.code, r.body)
	}
	for tbl, want := range map[string]int{"family_persons": 2, "family_relations": 1, "family_contributions": 1, "family_not_recorded": 1, "users": 1} {
		if n := e.count(`SELECT count(*) FROM `+tbl+` WHERE tenant_id=$1`, dst.ID); n != want {
			t.Errorf("%s: %d want %d", tbl, n, want)
		}
	}
	// relation points to the imported persons, the linked person to the imported user
	if n := e.count(`SELECT count(*) FROM family_relations r JOIN family_persons a ON a.id=r.a_id JOIN family_persons b ON b.id=r.b_id
		JOIN users u ON u.id=b.user_id WHERE r.tenant_id=$1 AND a.given_name='Maria' AND u.email='mia@fam.test' AND u.tenant_id=$1`, dst.ID); n != 1 {
		t.Error("relation/link not remapped")
	}
	if ref := e.str(`SELECT c.ref_id::text FROM family_contributions c WHERE c.tenant_id=$1`, dst.ID); ref != e.str(`SELECT id::text FROM family_relations WHERE tenant_id=$1`, dst.ID) {
		t.Errorf("contribution ref: %s", ref)
	}
	photo := e.str(`SELECT photo_key FROM family_persons WHERE tenant_id=$1 AND given_name='Maria'`, dst.ID)
	if !strings.HasPrefix(photo, dst.ID.String()+"/photos/") || !e.exists(photo) {
		t.Errorf("person photo: %s", photo)
	}
}

// TestTenantTransferRefusals: only super admins; edition mismatch, bad manifests, zip-slip, unexpected files and a
// wrong confirmation are refused before any data is touched.
func TestTenantTransferRefusals(t *testing.T) {
	e := newManualEnv(t)
	sa := e.superSession()
	company := e.tenant(store.TenantActive, false)
	admin := e.user(company, "admin@corp.test", store.RoleTenantAdmin)
	adminSess := e.sessionFor(company, admin, store.RoleTenantAdmin).cookies
	family := e.familyTenant(plans.Unlimited, false)
	marker := e.user(family, "keep@fam.test", store.RolePlayer)

	if w := e.raw("GET", "/api/admin/tenants/"+company.ID.String()+"/backup", "", nil, adminSess...); w.Code != 403 {
		t.Errorf("tenant admin export: %d", w.Code)
	}
	data := e.exportZip(company, sa)
	if r := e.importZip(company, data, adminSess); r.code != 403 {
		t.Errorf("tenant admin import: %d %v", r.code, r.body)
	}
	if r := e.importZip(family, data, sa); r.code != 400 || r.body["error"] != "edition_mismatch" {
		t.Errorf("edition mismatch: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/admin/tenants/"+company.ID.String()+"/restore", importForm("wrong-slug", data), sa...); r.code != 400 || r.body["error"] != "confirm_mismatch" {
		t.Errorf("confirm: %d %v", r.code, r.body)
	}
	famData := e.exportZip(family, sa)
	manifest := string(zipEntries(t, famData)["manifest.json"])
	cases := map[string]map[string]string{
		"bad_manifest":        {"tables/users.ndjson": ""},
		"unsupported_version": {"manifest.json": strings.Replace(manifest, `"version": 1`, `"version": 99`, 1)},
		"unsafe_path":         {"manifest.json": manifest, "../evil.txt": "x"},
		"unexpected_file":     {"manifest.json": manifest, "notes.txt": "x"},
		"bad_data":            {"manifest.json": manifest, "tables/users.ndjson": `{"tenant_id":"` + uuid.NewString() + `","id":"` + uuid.NewString() + `"}` + "\n"},
	}
	cases["unsafe_path "] = map[string]string{"manifest.json": manifest, "media/photos/../../../x.jpg": "x"}
	cases["unexpected_file "] = map[string]string{"manifest.json": manifest, "tables/jobs.ndjson": ""}
	for want, files := range cases {
		r := e.importZip(family, buildZip(t, files), sa)
		if r.code != 400 || r.body["error"] != strings.TrimSpace(want) {
			t.Errorf("%s: %d %v", want, r.code, r.body)
		}
	}
	if r := e.importZip(family, []byte("not a zip"), sa); r.code != 400 || r.body["error"] != "bad_archive" {
		t.Errorf("garbage: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT count(*) FROM users WHERE id=$1`, marker); n != 1 {
		t.Error("refused import touched data")
	}
}

// TestTenantImportPlanLimit: an archive that doesn't fit the target's plan is rolled back completely.
func TestTenantImportPlanLimit(t *testing.T) {
	e := newManualEnv(t)
	sa := e.superSession()
	src := e.tenant(store.TenantActive, false)
	e.users(src, store.RolePlayer, 7)
	dst := e.tenant(store.TenantActive, false)
	e.setPlan(dst, plans.Free) // 5 players
	marker := e.user(dst, "marker@x.test", store.RolePlayer)
	r := e.importZip(dst, e.exportZip(src, sa), sa)
	if r.code != 403 || r.body["error"] != "plan_limit" {
		t.Fatalf("plan limit: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT count(*) FROM users WHERE tenant_id=$1`, dst.ID); n != 1 || e.count(`SELECT count(*) FROM users WHERE id=$1`, marker) != 1 {
		t.Errorf("rolled back: %d users", n)
	}
}
