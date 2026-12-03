package api

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// photoCropForm: 900×600 noisy PNG plus an optional crop field.
func photoCropForm(t *testing.T, crop string) mtMultipart {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 900, 600))
	r := rand.New(rand.NewPCG(5, 6))
	for y := 0; y < 600; y++ {
		for x := 0; x < 900; x++ {
			img.Set(x, y, color.RGBA{uint8(r.IntN(256)), uint8(x % 256), uint8(y % 256), 255})
		}
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if crop != "" {
		_ = mw.WriteField("crop", crop)
	}
	fw, _ := mw.CreateFormFile("file", "me.png")
	_ = png.Encode(fw, img)
	_ = mw.Close()
	return mtMultipart{buf: &buf, ct: mw.FormDataContentType()}
}

// rawGet: request returning status, content type and body bytes (for image endpoints).
func (e *manualEnv) rawGet(method, path string, cookies ...*http.Cookie) (int, string, []byte) {
	e.t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.RemoteAddr = e.ip
	for _, c := range cookies {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	return w.Code, w.Header().Get("Content-Type"), w.Body.Bytes()
}

func (e *manualEnv) exists(key string) bool {
	rc, _, _, err := e.s.Storage.Get(context.Background(), key)
	if err == nil {
		rc.Close()
	}
	return err == nil
}

func (e *manualEnv) photoKey(userID uuid.UUID) string {
	e.t.Helper()
	var k *string
	if err := e.s.DB.Sys.QueryRow(context.Background(), `SELECT photo_key FROM users WHERE id=$1`, userID).Scan(&k); err != nil {
		e.t.Fatal(err)
	}
	if k == nil {
		return ""
	}
	return *k
}

func cropOf(t *testing.T, r mtResp) storage.PhotoCrop {
	t.Helper()
	raw, _ := json.Marshal(r.body["crop"])
	var c storage.PhotoCrop
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestPhotoOriginalAndRecrop(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false)
	me := e.user(tn, "crop@corp.test", store.RolePlayer)
	other := e.user(tn, "other@corp.test", store.RolePlayer)
	admin := e.user(tn, "admin@corp.test", store.RoleTenantAdmin)
	c := e.sessionFor(tn, me, store.RolePlayer).cookies
	oc := e.sessionFor(tn, other, store.RolePlayer).cookies
	ac := e.sessionFor(tn, admin, store.RoleTenantAdmin).cookies

	// no photo yet
	if r := e.do("GET", "/api/me/photo/crop", nil, c...); r.code != 404 || r.body["error"] != "no_photo" {
		t.Errorf("no photo: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/me/photo", photoCropForm(t, `{"x":`), c...); r.code != 400 || r.body["error"] != "bad_crop" {
		t.Errorf("bad crop: %d %v", r.code, r.body)
	}
	// upload with crop: original + sidecar stored next to the square
	if r := e.do("POST", "/api/me/photo", photoCropForm(t, `{"x":100,"y":50,"size":400}`), c...); r.code != 200 {
		t.Fatalf("upload: %d %v", r.code, r.body)
	}
	key := e.photoKey(me)
	if !e.exists(key) || !e.exists(storage.OriginalKey(key)) || !e.exists(storage.CropKey(key)) {
		t.Fatalf("files missing for %s", key)
	}
	r := e.do("GET", "/api/me/photo/crop", nil, c...)
	if r.code != 200 || cropOf(t, r) != (storage.PhotoCrop{X: 100, Y: 50, Size: 400}) || r.body["width"].(float64) != 900 || r.body["height"].(float64) != 600 {
		t.Fatalf("crop: %d %v", r.code, r.body)
	}
	code, ct, body := e.rawGet("GET", "/api/me/photo/original", c...)
	if code != 200 || ct != "image/jpeg" {
		t.Fatalf("original: %d %s", code, ct)
	}
	if img, err := jpeg.Decode(bytes.NewReader(body)); err != nil || img.Bounds().Dx() != 900 {
		t.Errorf("original image: %v", err)
	}
	// the media proxy never serves originals/sidecars (not even to the owner); the square is served
	if code, _, _ := e.rawGet("GET", "/api/media/"+storage.OriginalKey(key), c...); code != 404 {
		t.Errorf("media proxy served the original: %d", code)
	}
	if code, _, _ := e.rawGet("GET", "/api/media/"+storage.CropKey(key), ac...); code != 404 {
		t.Errorf("media proxy served the sidecar: %d", code)
	}
	if code, _, _ := e.rawGet("GET", "/api/media/"+key, oc...); code != 200 {
		t.Errorf("square photo: %d", code)
	}

	// re-crop: new key, old files (incl. original) removed, original carried over; an oversized crop is capped at
	// MaxCropFactor × the long side (900 → 1350) with the image inside the padded square
	r = e.do("PUT", "/api/me/photo/crop", map[string]any{"x": 500, "y": 0, "size": 9999}, c...)
	if r.code != 200 || r.body["photo"] == key || cropOf(t, r) != (storage.PhotoCrop{X: 0, Y: 0, Size: 1350}) {
		t.Fatalf("recrop: %d %v", r.code, r.body)
	}
	key2 := e.photoKey(me)
	if key2 != r.body["photo"] || e.exists(key) || e.exists(storage.OriginalKey(key)) || e.exists(storage.CropKey(key)) {
		t.Errorf("old files not replaced: %s → %s", key, key2)
	}
	if !e.exists(storage.OriginalKey(key2)) {
		t.Error("original not carried over")
	}
	if sq, _, _ := e.rawGet("GET", "/api/media/"+key2, c...); sq != 200 {
		t.Errorf("new square: %d", sq)
	}
	if r := e.do("PUT", "/api/me/photo/crop", map[string]any{"x": 1}, c...); r.code != 400 {
		t.Errorf("missing size: %d", r.code)
	}

	// admin endpoints: admins only
	path := "/api/admin/users/" + me.String() + "/photo/crop"
	if r := e.do("GET", path, nil, oc...); r.code != 403 {
		t.Errorf("player on admin crop: %d", r.code)
	}
	if r := e.do("GET", path, nil, ac...); r.code != 200 {
		t.Errorf("admin crop: %d %v", r.code, r.body)
	}
	if code, _, _ := e.rawGet("GET", "/api/admin/users/"+me.String()+"/photo/original", ac...); code != 200 {
		t.Errorf("admin original: %d", code)
	}
	if r := e.do("PUT", path, map[string]any{"x": 0, "y": 0, "size": 300}, ac...); r.code != 200 || cropOf(t, r).Size != 300 {
		t.Errorf("admin recrop: %d %v", r.code, r.body)
	}
	key3 := e.photoKey(me)

	// photo without original (e.g. uploaded before originals were kept): 404 no_original
	legacy := storage.VersionedPhotoKey(tn.ID, other)
	_ = e.s.Storage.Put(context.Background(), legacy, []byte("x"), "image/jpeg")
	_, _ = e.s.DB.Sys.Exec(context.Background(), `UPDATE users SET photo_key=$2 WHERE id=$1`, other, legacy)
	if r := e.do("GET", "/api/me/photo/crop", nil, oc...); r.code != 404 || r.body["error"] != "no_original" {
		t.Errorf("legacy: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", "/api/me/photo/crop", map[string]any{"x": 0, "y": 0, "size": 100}, oc...); r.code != 404 {
		t.Errorf("legacy recrop: %d", r.code)
	}

	// deleting the photo deletes the original too
	if r := e.do("DELETE", "/api/me/photo", nil, c...); r.code != 200 {
		t.Fatalf("delete: %d", r.code)
	}
	if e.exists(key3) || e.exists(storage.OriginalKey(key3)) || e.exists(storage.CropKey(key3)) {
		t.Error("original survived photo deletion")
	}
}

func TestFamilyPhotoRecrop(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	_, c := e.famPlayer(tn, "anna@crop.test")
	_, c2 := e.famPlayer(tn, "bob@crop.test")
	admin := e.user(tn, "admin@crop.test", store.RoleTenantAdmin)
	ac := e.sessionFor(tn, admin, store.RoleTenantAdmin).cookies
	r := e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Crop", "gender": "f"}, c)
	anna := famID(t, r, "person")
	r = e.do("POST", "/api/family/persons", map[string]any{"givenName": "Kim", "surname": "Crop", "birthDate": "1950-01-01",
		"relation": map[string]any{"kind": "mother", "otherId": anna}}, c)
	kim := famID(t, r, "person")
	if r := e.do("PUT", "/api/family/persons/"+kim+"/photo", photoCropForm(t, ""), c); r.code != 200 {
		t.Fatalf("upload: %d %v", r.code, r.body)
	}
	var key string
	if err := e.s.DB.Sys.QueryRow(context.Background(), `SELECT photo_key FROM family_persons WHERE id=$1`, kim).Scan(&key); err != nil {
		t.Fatal(err)
	}
	// no crop given → centered square
	r = e.do("GET", "/api/family/persons/"+kim+"/photo/crop", nil, c)
	if r.code != 200 || cropOf(t, r) != (storage.PhotoCrop{X: 150, Y: 0, Size: 600}) {
		t.Fatalf("crop: %d %v", r.code, r.body)
	}
	// unrelated player (not a direct relative): forbidden like the upload
	if r := e.do("GET", "/api/family/persons/"+kim+"/photo/crop", nil, c2); r.code != 403 {
		t.Errorf("stranger crop: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", "/api/family/persons/"+kim+"/photo/crop", map[string]any{"x": 0, "y": 0, "size": 200}, c2); r.code != 403 {
		t.Errorf("stranger recrop: %d", r.code)
	}
	if code, _, _ := e.rawGet("GET", "/api/family/persons/"+kim+"/photo/original", c2); code != 403 {
		t.Errorf("stranger original: %d", code)
	}
	r = e.do("PUT", "/api/family/persons/"+kim+"/photo/crop", map[string]any{"x": 0, "y": 0, "size": 200}, c)
	if r.code != 200 || r.body["photo"] == key {
		t.Fatalf("recrop: %d %v", r.code, r.body)
	}
	key2 := r.body["photo"].(string)
	if e.exists(key) || e.exists(storage.OriginalKey(key)) {
		t.Error("old photo files not deleted")
	}
	// admin variant
	r = e.do("PUT", "/api/admin/family/persons/"+kim+"/photo/crop", map[string]any{"x": 10, "y": 10, "size": 300}, ac...)
	if r.code != 200 {
		t.Fatalf("admin recrop: %d %v", r.code, r.body)
	}
	key3 := r.body["photo"].(string)
	if e.exists(key2) || !e.exists(storage.OriginalKey(key3)) {
		t.Error("admin recrop files")
	}
	// deleting the person is a soft delete (photo kept for a restore); the final purge removes photo + original
	if r := e.do("DELETE", "/api/admin/family/persons/"+kim, nil, ac...); r.code != 200 {
		t.Fatalf("delete person: %d %v", r.code, r.body)
	}
	if !e.exists(key3) {
		t.Error("soft delete removed the photo")
	}
	if r := e.do("POST", "/api/admin/family/persons/"+kim+"/purge", map[string]any{"confirm": true}, ac...); r.code != 200 {
		t.Fatalf("purge person: %d %v", r.code, r.body)
	}
	for _, k := range []string{key3, storage.OriginalKey(key3), storage.CropKey(key3)} {
		if e.exists(k) {
			t.Errorf("%s survived person purge", k)
		}
	}
}

// Crop state: uploads and re-crops are "manual" (the auto crop leaves them alone) and keep the imported source hash;
// the suggest endpoint returns a crop in original pixels (centred square without detector); people in SSO tenants
// may re-crop their own (imported) photo but not upload a new one.
func TestPhotoCropStateAndSuggest(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false)
	me := e.user(tn, "state@corp.test", store.RolePlayer)
	c := e.sessionFor(tn, me, store.RolePlayer).cookies
	state := func(key string) (string, string) {
		var s, h *string
		_ = e.s.DB.Sys.QueryRow(context.Background(), `SELECT state, source_hash FROM photo_crops WHERE photo_key=$1`, key).Scan(&s, &h)
		deref := func(p *string) string {
			if p == nil {
				return ""
			}
			return *p
		}
		return deref(s), deref(h)
	}
	r := e.do("POST", "/api/photo/suggest-crop", photoCropForm(t, ""), c...)
	if r.code != 200 || r.body["width"] == nil || r.body["face"] != false {
		t.Fatalf("suggest: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/me/photo", photoCropForm(t, `{"x":0,"y":0,"size":400}`), c...); r.code != 200 {
		t.Fatalf("upload: %d %v", r.code, r.body)
	}
	key := e.photoKey(me)
	if s, _ := state(key); s != store.CropManual {
		t.Fatalf("upload state %q", s)
	}
	// pretend it came from the Graph sync: the source hash travels with the re-crop
	if _, err := e.s.DB.Sys.Exec(context.Background(), `UPDATE photo_crops SET source_hash='abc' WHERE photo_key=$1`, key); err != nil {
		t.Fatal(err)
	}
	r = e.do("PUT", "/api/me/photo/crop", map[string]any{"x": 10, "y": 10, "size": 300}, c...)
	if r.code != 200 {
		t.Fatalf("recrop: %d %v", r.code, r.body)
	}
	if s, h := state(r.body["photo"].(string)); s != store.CropManual || h != "abc" {
		t.Fatalf("recrop state %q hash %q", s, h)
	}
	// "Auto" button: centred square of the kept original without detector
	if r := e.do("GET", "/api/me/photo/autocrop", nil, c...); r.code != 200 || r.body["face"] != false || r.body["crop"] == nil {
		t.Fatalf("autocrop: %d %v", r.code, r.body)
	}
	// SSO tenant: re-crop allowed, upload not
	sso := e.tenant(store.TenantActive, false, "sso.test")
	if _, err := e.s.DB.Sys.Exec(context.Background(), `UPDATE tenants SET settings = settings - 'authMode' || '{"authMode":"sso"}' WHERE id=$1`, sso.ID); err != nil {
		t.Fatal(err)
	}
	u := e.user(sso, "sso.user@sso.test", store.RolePlayer)
	sc := e.sessionFor(sso, u, store.RolePlayer).cookies
	if r := e.do("POST", "/api/me/photo", photoCropForm(t, ""), sc...); r.code != 403 {
		t.Fatalf("sso upload: %d", r.code)
	}
	if r := e.do("GET", "/api/me/photo/crop", nil, sc...); r.code != 404 || r.body["error"] != "no_photo" {
		t.Fatalf("sso crop access: %d %v", r.code, r.body)
	}
}
