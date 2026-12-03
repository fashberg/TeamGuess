package api

import (
	"archive/zip"
	"bytes"
	"mime/multipart"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/brand"
	"github.com/teamguess/backend/internal/store"
)

func TestResolveSkins(t *testing.T) {
	cases := []struct {
		name                     string
		ts                       store.TenantSettings
		platform, choice         string
		allowed                  []string
		tenantDefault, effective string
		noBrand                  bool
	}{
		{"implicit all excludes private", store.TenantSettings{}, "default", "", []string{"default", "arcade", "notebook", "glass", "rocket", "slate"}, "default", "default", false},
		{"user choice wins", store.TenantSettings{Skin: "arcade"}, "default", "glass", []string{"default", "arcade", "notebook", "glass", "rocket", "slate"}, "arcade", "glass", false},
		{"private default is offered", store.TenantSettings{Skin: "company"}, "default", "", []string{"default", "company", "arcade", "notebook", "glass", "rocket", "slate"}, "company", "company", false},
		{"private choice not allowed", store.TenantSettings{}, "default", "company", []string{"default", "arcade", "notebook", "glass", "rocket", "slate"}, "default", "default", false},
		{"platform default applies", store.TenantSettings{}, "notebook", "", []string{"default", "arcade", "notebook", "glass", "rocket", "slate"}, "notebook", "notebook", false},
		{"explicit list", store.TenantSettings{Skin: "glass", AllowedSkins: []string{"glass", "company"}}, "default", "arcade", []string{"company", "glass"}, "glass", "glass", false},
		{"list without default falls back to first", store.TenantSettings{AllowedSkins: []string{"notebook", "arcade"}}, "default", "", []string{"arcade", "notebook"}, "arcade", "arcade", false},
		{"unknown ids ignored", store.TenantSettings{Skin: "bogus", AllowedSkins: []string{"bogus"}}, "nope", "bogus", []string{"default", "arcade", "notebook", "glass", "rocket", "slate"}, "default", "default", false},
		// company skin without a brand package: dropped everywhere, the default falls back
		{"company default without brand", store.TenantSettings{Skin: "company"}, "notebook", "company", []string{"default", "arcade", "notebook", "glass", "rocket", "slate"}, "notebook", "notebook", true},
		{"company in list without brand", store.TenantSettings{Skin: "company", AllowedSkins: []string{"company", "glass"}}, "default", "company", []string{"glass"}, "glass", "glass", true},
	}
	for _, c := range cases {
		got := resolveSkins(c.ts, c.platform, c.choice, !c.noBrand)
		if !slices.Equal(got.Allowed, c.allowed) || got.TenantDefault != c.tenantDefault || got.Effective != c.effective {
			t.Errorf("%s: got %+v", c.name, got)
		}
	}
}

func TestValidateTenantSkins(t *testing.T) {
	for _, c := range []struct {
		ts   store.TenantSettings
		want string
	}{
		{store.TenantSettings{}, ""},
		{store.TenantSettings{Skin: "notebook"}, ""},
		{store.TenantSettings{Skin: "nope"}, "invalid_skin"},
		{store.TenantSettings{AllowedSkins: []string{"glass", "nope"}}, "invalid_skin"},
		{store.TenantSettings{Skin: "arcade", AllowedSkins: []string{"glass"}}, "skin_not_allowed"},
		{store.TenantSettings{Skin: "glass", AllowedSkins: []string{"glass", "arcade", "glass"}}, ""},
	} {
		ts := c.ts
		if got := validateTenantSkins(&ts); got != c.want {
			t.Errorf("%+v: got %q want %q", c.ts, got, c.want)
		}
	}
	ts := store.TenantSettings{AllowedSkins: []string{"glass", "arcade", "glass"}}
	validateTenantSkins(&ts)
	if !slices.Equal(ts.AllowedSkins, []string{"arcade", "glass"}) {
		t.Fatalf("not normalized: %v", ts.AllowedSkins)
	}
}

func TestNewPrivateSkins(t *testing.T) {
	q := store.TenantSettings{Skin: "company", AllowedSkins: []string{"company", "glass"}}
	if newPrivateSkins(q, store.TenantSettings{Skin: "glass", AllowedSkins: []string{"company", "glass"}}) {
		t.Fatal("keeping an existing private skin is fine")
	}
	if !newPrivateSkins(store.TenantSettings{}, store.TenantSettings{AllowedSkins: []string{"company"}}) {
		t.Fatal("adding a private skin must be detected")
	}
	if !newPrivateSkins(store.TenantSettings{}, store.TenantSettings{Skin: "company"}) {
		t.Fatal("assigning a private default must be detected")
	}
}

func TestNewBrandSkin(t *testing.T) {
	if !newBrandSkin(store.TenantSettings{}, store.TenantSettings{Skin: "company"}) || !newBrandSkin(store.TenantSettings{}, store.TenantSettings{AllowedSkins: []string{"company"}}) {
		t.Fatal("newly using the company skin must be detected")
	}
	if newBrandSkin(store.TenantSettings{Skin: "company"}, store.TenantSettings{Skin: "glass", AllowedSkins: []string{"company", "glass"}}) {
		t.Fatal("keeping it is fine")
	}
}

// Players store their skin (validated against the tenant's allowed list); tenant admins may restrict skins but
// not assign private ones; /api/me reports the effective skin.
func TestSkinSettingsAPI(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false, "skin.test")
	pl := e.user(tn, "p."+uuid.NewString()[:6]+"@skin.test", store.RolePlayer)
	adm := e.user(tn, "a."+uuid.NewString()[:6]+"@skin.test", store.RoleTenantAdmin)
	sup := e.user(tn, "s."+uuid.NewString()[:6]+"@skin.test", store.RoleSuperAdmin)
	cp := mtSession(t, *e.sessionFor(tn, pl, store.RolePlayer))
	ca := mtSession(t, *e.sessionFor(tn, adm, store.RoleTenantAdmin))
	cs := mtSession(t, *e.sessionFor(tn, sup, store.RoleSuperAdmin))
	settings := func(skin any) map[string]any {
		m := map[string]any{"locale": "auto", "theme": "system", "notifications": true, "audio": "all"}
		if skin != nil {
			m["skin"] = skin
		}
		return m
	}
	skins := func() map[string]any {
		r := e.do("GET", "/api/me", nil, cp)
		if r.code != 200 {
			t.Fatalf("me: %d %v", r.code, r.body)
		}
		return r.body["skins"].(map[string]any)
	}

	if r := e.do("PUT", "/api/settings", settings("arcade"), cp); r.code != 200 || r.body["skin"] != "arcade" {
		t.Fatalf("put skin: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", "/api/settings", settings(nil), cp); r.code != 200 || r.body["skin"] != "arcade" {
		t.Fatalf("skin must stay when omitted: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", "/api/settings", settings("company"), cp); r.code != 400 || r.body["error"] != "skin_not_allowed" {
		t.Fatalf("private skin must be rejected: %d %v", r.code, r.body)
	}
	if sk := skins(); sk["effective"] != "arcade" || sk["choice"] != "arcade" {
		t.Fatalf("me skins: %v", sk)
	}

	// tenant admin restricts to notebook + glass (default glass) → arcade no longer effective
	if r := e.do("PUT", "/api/admin/tenants/"+tn.ID.String(), map[string]any{"name": tn.Name, "slug": tn.Slug, "status": tn.Status,
		"settings": map[string]any{"skin": "glass", "allowedSkins": []string{"notebook", "glass"}}}, ca); r.code != 200 {
		t.Fatalf("restrict: %d %v", r.code, r.body)
	}
	if sk := skins(); sk["effective"] != "glass" || len(sk["allowed"].([]any)) != 2 {
		t.Fatalf("restricted skins: %v", sk)
	}
	if r := e.do("PUT", "/api/settings", settings("default"), cp); r.code != 400 {
		t.Fatalf("disallowed skin: %d %v", r.code, r.body)
	}
	// resending the stored (now disallowed) choice with other settings must still work
	if r := e.do("PUT", "/api/settings", settings("arcade"), cp); r.code != 200 {
		t.Fatalf("resend stored skin: %d %v", r.code, r.body)
	}
	// default outside the list
	if r := e.do("PUT", "/api/admin/tenants/"+tn.ID.String(), map[string]any{"name": tn.Name, "slug": tn.Slug, "status": tn.Status,
		"settings": map[string]any{"skin": "arcade"}}, ca); r.code != 400 || r.body["error"] != "skin_not_allowed" {
		t.Fatalf("default not in list: %d %v", r.code, r.body)
	}
	// private skin: tenant admin can't, super admin can
	priv := map[string]any{"name": tn.Name, "slug": tn.Slug, "status": tn.Status,
		"settings": map[string]any{"skin": "company", "allowedSkins": []string{"company", "glass"}}}
	if r := e.do("PUT", "/api/admin/tenants/"+tn.ID.String(), priv, ca); r.code != 403 || r.body["error"] != "private_skin" {
		t.Fatalf("tenant admin private skin: %d %v", r.code, r.body)
	}
	// the company skin needs a brand package first
	if r := e.do("PUT", "/api/admin/tenants/"+tn.ID.String(), priv, cs); r.code != 400 || r.body["error"] != "brand_missing" {
		t.Fatalf("company skin without brand: %d %v", r.code, r.body)
	}
	brandURL := "/api/admin/tenants/" + tn.ID.String() + "/brand"
	if r := e.do("PUT", brandURL, exampleBrandForm(t, nil), ca); r.code != 403 {
		t.Fatalf("tenant admin brand upload: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", brandURL, exampleBrandForm(t, map[string]string{"skin.json": `{"name":"X","light":{"primary":"red"}}`}), cs); r.code != 400 ||
		r.body["error"] != "brand_invalid_manifest" || r.body["detail"] == "" {
		t.Fatalf("invalid package: %d %v", r.code, r.body)
	}
	r := e.do("PUT", brandURL, exampleBrandForm(t, nil), cs)
	b, _ := r.body["brand"].(map[string]any)
	if r.code != 200 || b["name"] != "Acme" || b["heroStyle"] != "band" {
		t.Fatalf("brand upload: %d %v", r.code, r.body)
	}
	logo := b["logo"].(map[string]any)["light"].(string)
	if r := e.raw("GET", logo, "", nil); r.Code != 200 || r.Header().Get("Content-Type") != "image/svg+xml" ||
		!strings.Contains(r.Header().Get("Cache-Control"), "immutable") || !strings.Contains(r.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("brand asset: %d %v", r.Code, r.Header())
	}
	if r := e.raw("GET", strings.Replace(logo, b["version"].(string), "000000000000", 1), "", nil); r.Code != 200 || r.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("stale version: %d %v", r.Code, r.Header())
	}
	if r := e.raw("GET", "/api/brand/"+tn.Slug+"/x/run.js", "", nil); r.Code != 404 {
		t.Fatalf("unknown file type: %d", r.Code)
	}
	if r := e.raw("GET", brandURL, "", nil, cs); r.Code != 200 || r.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("brand download: %d", r.Code)
	} else if _, err := brand.Parse(r.Body.Bytes()); err != nil {
		t.Fatalf("downloaded package invalid: %v", err)
	}
	if r := e.do("PUT", "/api/admin/tenants/"+tn.ID.String(), priv, cs); r.code != 200 {
		t.Fatalf("super admin private skin: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/me", nil, cp); r.code != 200 || r.body["tenant"].(map[string]any)["skin"] != "company" ||
		r.body["tenant"].(map[string]any)["brand"].(map[string]any)["name"] != "Acme" {
		t.Fatalf("me tenant brand: %d %v", r.code, r.body["tenant"])
	}
	// the tenant admin may keep the private skin while changing the default
	if r := e.do("PUT", "/api/admin/tenants/"+tn.ID.String(), map[string]any{"name": tn.Name, "slug": tn.Slug, "status": tn.Status,
		"settings": map[string]any{"skin": "glass", "allowedSkins": []string{"company", "glass"}}}, ca); r.code != 200 {
		t.Fatalf("keep private skin: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", "/api/settings", settings("company"), cp); r.code != 200 {
		t.Fatalf("allowed private skin: %d %v", r.code, r.body)
	}
	if sk := skins(); sk["effective"] != "company" || sk["tenantDefault"] != "glass" {
		t.Fatalf("skins: %v", sk)
	}
	// back to all skins: company (private, not the default) drops out → tenant default
	if r := e.do("PUT", "/api/admin/tenants/"+tn.ID.String(), map[string]any{"name": tn.Name, "slug": tn.Slug, "status": tn.Status,
		"settings": map[string]any{"allowedSkins": []string{}}}, ca); r.code != 200 {
		t.Fatalf("all skins: %d %v", r.code, r.body)
	}
	if sk := skins(); sk["effective"] != "glass" || len(sk["allowed"].([]any)) != 6 {
		t.Fatalf("skins after reset: %v", sk)
	}
	// removing the package: the company skin disappears even where it is listed
	if r := e.do("PUT", "/api/admin/tenants/"+tn.ID.String(), priv, cs); r.code != 200 {
		t.Fatalf("company default again: %d %v", r.code, r.body)
	}
	if r := e.do("DELETE", brandURL, nil, cs); r.code != 200 {
		t.Fatalf("brand delete: %d %v", r.code, r.body)
	}
	if sk := skins(); sk["effective"] != "glass" || sk["tenantDefault"] != "glass" || len(sk["allowed"].([]any)) != 1 {
		t.Fatalf("skins without brand: %v", sk)
	}
	if r := e.do("GET", "/api/me", nil, cp); r.body["tenant"].(map[string]any)["brand"] != nil {
		t.Fatalf("brand still exposed: %v", r.body["tenant"])
	}
	if r := e.raw("GET", logo, "", nil); r.Code != 404 {
		t.Fatalf("asset after delete: %d", r.Code)
	}
}

// exampleBrandForm: the example package (examples/company-skin) as a multipart upload, files optionally replaced.
func exampleBrandForm(t *testing.T, override map[string]string) mtMultipart {
	t.Helper()
	dir := "../../../examples/company-skin"
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, en := range ents {
		if en.Name() == "README.md" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, en.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if v, ok := override[en.Name()]; ok {
			data = []byte(v)
		}
		w, _ := zw.Create(en.Name())
		w.Write(data)
	}
	zw.Close()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "skin.zip")
	fw.Write(zbuf.Bytes())
	mw.Close()
	return mtMultipart{buf: &buf, ct: mw.FormDataContentType()}
}
