package api

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// cropFace: fake detector – one face left of the centre of every decodable image; counts the detections.
type cropFace struct{ calls atomic.Int32 }

func (f *cropFace) AnalyzeFace(context.Context, []byte) (store.PhotoTraits, error) {
	return store.PhotoTraits{}, nil
}
func (f *cropFace) ModelID() string { return "fake-crop-1" }
func (f *cropFace) DetectFaces(_ context.Context, img []byte) ([]storage.FaceBox, error) {
	f.calls.Add(1)
	c, _, err := image.DecodeConfig(bytes.NewReader(img))
	if err != nil {
		return nil, err
	}
	w, h := float64(c.Width), float64(c.Height)
	return []storage.FaceBox{{X: w * 0.3, Y: h * 0.2, W: w * 0.15, H: h * 0.3, EyeX: w * 0.37, EyeY: h * 0.3}}, nil
}

func (e *manualEnv) cropState(key string) string {
	e.t.Helper()
	var s *string
	_ = e.s.DB.Sys.QueryRow(context.Background(), `SELECT state FROM photo_crops WHERE photo_key=$1`, key).Scan(&s)
	if s == nil {
		return ""
	}
	return *s
}

func autoCropPhotos(t *testing.T, r mtResp) map[string]map[string]any {
	t.Helper()
	list, ok := r.body["photos"].([]any)
	if !ok {
		t.Fatalf("no photos: %d %v", r.code, r.body)
	}
	out := map[string]map[string]any{}
	for _, p := range list {
		m := p.(map[string]any)
		out[m["id"].(string)] = m
	}
	return out
}

func TestAdminAutoCropCompany(t *testing.T) {
	e := newManualEnv(t)
	ff := &cropFace{}
	e.s.Engine.Face = ff
	tn := e.tenant(store.TenantActive, false)
	manual := e.user(tn, "manual@crop.test", store.RolePlayer)
	auto := e.user(tn, "auto@crop.test", store.RolePlayer)
	admin := e.user(tn, "admin@crop.test", store.RoleTenantAdmin)
	mc := e.sessionFor(tn, manual, store.RolePlayer).cookies
	uc := e.sessionFor(tn, auto, store.RolePlayer).cookies
	ac := e.sessionFor(tn, admin, store.RoleTenantAdmin).cookies

	if r := e.do("POST", "/api/me/photo", photoCropForm(t, `{"x":0,"y":0,"size":400}`), mc...); r.code != 200 {
		t.Fatalf("manual upload: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/me/photo", photoCropForm(t, ""), uc...); r.code != 200 {
		t.Fatalf("auto upload: %d %v", r.code, r.body)
	}
	mKey, aKey := e.photoKey(manual), e.photoKey(auto)

	// non-admins: forbidden
	for _, c := range [][]any{{"GET", "/api/admin/autocrop", nil}, {"PUT", "/api/admin/autocrop", map[string]any{"faceShare": 0.6, "eyeLine": 0.4, "maxPad": 1.1}},
		{"POST", "/api/admin/autocrop/apply", map[string]any{"targets": []any{}}}, {"GET", "/api/admin/autocrop/face/user/" + manual.String(), nil}} {
		if r := e.do(c[0].(string), c[1].(string), c[2], mc...); r.code != 403 {
			t.Errorf("player %s %s: %d", c[0], c[1], r.code)
		}
	}

	r := e.do("GET", "/api/admin/autocrop", nil, ac...)
	if r.code != 200 {
		t.Fatalf("get: %d %v", r.code, r.body)
	}
	raw, _ := json.Marshal(r.body["params"])
	var p storage.AutoCropParams
	_ = json.Unmarshal(raw, &p)
	if p != storage.DefaultAutoCrop {
		t.Errorf("params %+v", p)
	}
	if rg := r.body["ranges"].(map[string]any)["faceShare"].([]any); rg[0].(float64) != 0.2 || rg[1].(float64) != 0.9 {
		t.Errorf("ranges %v", r.body["ranges"])
	}
	ph := autoCropPhotos(t, r)
	if len(ph) != 2 || ph[manual.String()]["state"] != store.CropManual || ph[auto.String()]["state"] != store.CropAuto ||
		ph[manual.String()]["kind"] != "user" || ph[manual.String()]["photo"] != mKey || ph[manual.String()]["hasOriginal"] != true {
		t.Fatalf("photos %v", ph)
	}

	// defaults: validated, saved, returned
	if r := e.do("PUT", "/api/admin/autocrop", map[string]any{"faceShare": 0.95, "eyeLine": 0.4, "maxPad": 1.1}, ac...); r.code != 400 || r.body["error"] != "bad_params" {
		t.Errorf("bad params: %d %v", r.code, r.body)
	}
	want := storage.AutoCropParams{FaceShare: 0.7, EyeLine: 0.35, MaxPad: 1.2}
	if r := e.do("PUT", "/api/admin/autocrop", want, ac...); r.code != 200 {
		t.Fatalf("put: %d %v", r.code, r.body)
	}
	r = e.do("GET", "/api/admin/autocrop", nil, ac...)
	raw, _ = json.Marshal(r.body["params"])
	_ = json.Unmarshal(raw, &p)
	if p != want {
		t.Errorf("saved params %+v", p)
	}

	// face: detected once, then served from the cache
	before := ff.calls.Load()
	r = e.do("GET", "/api/admin/autocrop/face/user/"+manual.String(), nil, ac...)
	if r.code != 200 || r.body["width"].(float64) != 900 || r.body["face"] == nil {
		t.Fatalf("face: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/admin/autocrop/face/user/"+manual.String(), nil, ac...); r.code != 200 || ff.calls.Load() != before+1 {
		t.Errorf("face cache: %d calls %d → %d", r.code, before, ff.calls.Load())
	}
	if r := e.do("GET", "/api/admin/autocrop/face/person/"+manual.String(), nil, ac...); r.code != 400 {
		t.Errorf("wrong kind: %d", r.code)
	}
	// the original is available to the admin (also used by the page)
	if code, _, _ := e.rawGet("GET", "/api/admin/users/"+manual.String()+"/photo/original", ac...); code != 200 {
		t.Errorf("original: %d", code)
	}

	// apply: too many / bad params
	many := make([]map[string]any, AutoCropApplyMax+1)
	for i := range many {
		many[i] = map[string]any{"kind": "user", "id": manual}
	}
	if r := e.do("POST", "/api/admin/autocrop/apply", map[string]any{"targets": many}, ac...); r.code != 400 || r.body["error"] != "too_many" {
		t.Errorf("too many: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/admin/autocrop/apply", map[string]any{"targets": []any{}, "params": map[string]any{"faceShare": 0}}, ac...); r.code != 400 || r.body["error"] != "bad_params" {
		t.Errorf("apply bad params: %d %v", r.code, r.body)
	}
	// apply with the saved defaults: the manual photo gets a new key with the auto crop, state auto
	r = e.do("POST", "/api/admin/autocrop/apply", map[string]any{"targets": []map[string]any{
		{"kind": "user", "id": manual}, {"kind": "person", "id": auto}, {"kind": "user", "id": uuid.New()}}}, ac...)
	if r.code != 200 {
		t.Fatalf("apply: %d %v", r.code, r.body)
	}
	res := r.body["results"].([]any)
	first := res[0].(map[string]any)
	newKey, _ := first["photo"].(string)
	if first["status"] != "cropped" || newKey == mKey || newKey != e.photoKey(manual) {
		t.Fatalf("apply result %v (key %s)", res, e.photoKey(manual))
	}
	if res[1].(map[string]any)["status"] != "error" || res[2].(map[string]any)["status"] != "error" {
		t.Errorf("bad targets: %v", res)
	}
	if e.cropState(newKey) != store.CropAuto || e.exists(mKey) || e.exists(storage.OriginalKey(mKey)) || !e.exists(storage.OriginalKey(newKey)) {
		t.Errorf("after apply: state %q old exists %v", e.cropState(newKey), e.exists(mKey))
	}
	f := storage.FaceBox{X: 270, Y: 120, W: 135, H: 180, EyeX: 333, EyeY: 180}
	cr := e.do("GET", "/api/admin/users/"+manual.String()+"/photo/crop", nil, ac...)
	if got := cropOf(t, cr); got != storage.AutoCropWith(900, 600, f, want) {
		t.Errorf("crop %+v, want %+v", got, storage.AutoCropWith(900, 600, f, want))
	}
	// the face detection moved to the new key: no new detection; applying again leaves the photo unchanged
	before = ff.calls.Load()
	r = e.do("POST", "/api/admin/autocrop/apply", map[string]any{"targets": []map[string]any{{"kind": "user", "id": manual}}}, ac...)
	if st := r.body["results"].([]any)[0].(map[string]any); st["status"] != "unchanged" || st["photo"] != newKey || ff.calls.Load() != before {
		t.Errorf("second apply: %v calls %d → %d", st, before, ff.calls.Load())
	}
	// other params in the request (not saved): cropped again
	r = e.do("POST", "/api/admin/autocrop/apply", map[string]any{"targets": []map[string]any{{"kind": "user", "id": auto}},
		"params": storage.AutoCropParams{FaceShare: 0.3, EyeLine: 0.5, MaxPad: 1.0}}, ac...)
	if st := r.body["results"].([]any)[0].(map[string]any); st["status"] != "cropped" || st["photo"] == aKey {
		t.Errorf("apply with params: %v", st)
	}

	// without detector and without cached face: 503 face_unavailable
	e.s.Engine.Face = nil
	other := e.user(tn, "other@crop.test", store.RolePlayer)
	oc := e.sessionFor(tn, other, store.RolePlayer).cookies
	if r := e.do("POST", "/api/me/photo", photoCropForm(t, `{"x":0,"y":0,"size":500}`), oc...); r.code != 200 {
		t.Fatalf("upload: %d", r.code)
	}
	if r := e.do("GET", "/api/admin/autocrop/face/user/"+other.String(), nil, ac...); r.code != 503 || r.body["error"] != "face_unavailable" {
		t.Errorf("no detector: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/admin/autocrop/face/user/"+admin.String(), nil, ac...); r.code != 404 || r.body["error"] != "no_photo" {
		t.Errorf("no photo: %d %v", r.code, r.body)
	}
}

func TestAdminAutoCropFamily(t *testing.T) {
	e := newManualEnv(t)
	e.s.Engine.Face = &cropFace{}
	tn := e.familyTenant(plans.Basic, false)
	_, c := e.famPlayer(tn, "anna@famcrop.test")
	admin := e.user(tn, "admin@famcrop.test", store.RoleTenantAdmin)
	ac := e.sessionFor(tn, admin, store.RoleTenantAdmin).cookies
	r := e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Crop", "gender": "f"}, c)
	anna := famID(t, r, "person")
	if r := e.do("PUT", "/api/family/persons/"+anna+"/photo", photoCropForm(t, `{"x":0,"y":0,"size":300}`), c); r.code != 200 {
		t.Fatalf("upload: %d %v", r.code, r.body)
	}
	r = e.do("GET", "/api/admin/autocrop", nil, ac...)
	ph := autoCropPhotos(t, r)
	if p := ph[anna]; p == nil || p["kind"] != "person" || p["state"] != store.CropManual || p["name"] != "Anna Crop" {
		t.Fatalf("family photos: %v", r.body)
	}
	r = e.do("POST", "/api/admin/autocrop/apply", map[string]any{"targets": []map[string]any{{"kind": "person", "id": anna}}}, ac...)
	st := r.body["results"].([]any)[0].(map[string]any)
	var key string
	_ = e.s.DB.Sys.QueryRow(context.Background(), `SELECT photo_key FROM family_persons WHERE id=$1`, anna).Scan(&key)
	if st["status"] != "cropped" || st["photo"] != key || e.cropState(key) != store.CropAuto {
		t.Fatalf("family apply: %v key %s state %q", st, key, e.cropState(key))
	}
	if code, _, _ := e.rawGet("GET", "/api/admin/family/persons/"+anna+"/photo/original", ac...); code != 200 {
		t.Errorf("family original: %d", code)
	}
}
