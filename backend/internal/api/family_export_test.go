package api

import (
	"archive/zip"
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// gedcomGet: GET /api/family/export.zip (raw body, the file is no JSON).
func (e *manualEnv) gedcomGet(c *http.Cookie) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest("GET", "/api/family/export.zip", nil)
	req.RemoteAddr = e.ip
	req.AddCookie(c)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	return w
}

// gedcomZip: the export archive of the viewer – the GEDCOM text and the other files (path → content).
func (e *manualEnv) gedcomZip(c *http.Cookie) (string, map[string][]byte) {
	e.t.Helper()
	w := e.gedcomGet(c)
	if w.Code != 200 {
		e.t.Fatalf("export: %d %s", w.Code, w.Body.String())
	}
	zr, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		e.t.Fatalf("zip: %v", err)
	}
	ged, files := "", map[string][]byte{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			e.t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		if strings.HasSuffix(f.Name, ".ged") && !strings.Contains(f.Name, "/") {
			if ged != "" {
				e.t.Errorf("two GEDCOM files")
			}
			ged = string(b)
			continue
		}
		files[f.Name] = b
	}
	if ged == "" {
		e.t.Fatalf("no .ged at the archive root")
	}
	return ged, files
}

// testJPEG: a tiny JPEG.
func testJPEG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 4)), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestFamilyExportGEDCOM: a player exports exactly the persons of their range (visibility filter on) without the
// private fields of others; their own private data is included; admins export everything only in admin mode;
// company tenants get 403; the rate limit applies.
func TestFamilyExportGEDCOM(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	_, ca := e.famPlayer(tn, "anna-ged@fam.test")
	_, cb := e.famPlayer(tn, "bruno-ged@fam.test")
	adminID := e.user(tn, "admin-ged@fam.test", store.RoleTenantAdmin)
	cadm := e.sessionFor(tn, adminID, store.RoleTenantAdmin).cookies[0]

	anna := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "middleName": "Annamaria",
		"surname": "Arndt", "gender": "f", "birthDate": "1990-04-03", "privateFields": []string{"birth_date", "middle_name"}}, ca), "person")
	bruno := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Bruno", "surname": "Zander", "gender": "m",
		"residence": "Zwickau"}, cb), "person")
	add := func(given, surname, kind, other string, extra map[string]any) string {
		t.Helper()
		body := map[string]any{"givenName": given, "surname": surname, "relation": map[string]any{"kind": kind, "otherId": other}}
		for k, v := range extra {
			body[k] = v
		}
		r := e.do("POST", "/api/admin/family/persons", body, cadm)
		if r.code != 201 {
			t.Fatalf("add %s: %d %v", given, r.code, r.body)
		}
		return famID(t, r, "person")
	}
	rel := func(kind, a, b string) {
		t.Helper()
		if r := e.do("POST", "/api/admin/family/relations", map[string]any{"kind": kind, "personId": a, "otherId": b}, cadm); r.code != 201 {
			t.Fatalf("relation %s: %d %v", kind, r.code, r.body)
		}
	}
	martha := add("Martha", "Arndt", "mother", anna, map[string]any{"gender": "f", "maidenName": "Mertens", "birthDate": "1961",
		"residence": "Geheimdorf", "profession": "Lehrerin", "privateFields": []string{"residence"}})
	andreas := add("Andreas", "Arndt", "brother", martha, map[string]any{"gender": "m", "birthDate": "--02-11"})
	bea := add("Bea", "Arndt", "daughter", bruno, map[string]any{"gender": "f"})
	berta := add("Berta", "Zander", "wife", bruno, map[string]any{"gender": "f", "profession": "Zahnärztin"})
	rel("mother", berta, bea)
	rel("wife", bea, andreas)
	bernd := add("Bernd", "Zander", "son", bruno, nil)
	add("Rex", "", "pet", bernd, map[string]any{"kind": "pet", "species": "Hund"})
	e.enableFamilyVisibility(tn, cadm, map[string]any{"enabled": true, "default": 5, "max": 5})

	// photos: Anna (own, private), Martha (public), Andreas (private), Bea (file missing), Bruno (outside the range)
	ctx := context.Background()
	jpg := testJPEG(t)
	photo := func(id string, private, file bool) {
		t.Helper()
		key := storage.PhotoKey(tn.ID, uuid.MustParse(id))
		if file {
			if err := e.s.Storage.Put(ctx, key, jpg, "image/jpeg"); err != nil {
				t.Fatal(err)
			}
		}
		q := `UPDATE family_persons SET photo_key=$1 WHERE id=$2`
		if private {
			q = `UPDATE family_persons SET photo_key=$1, private_fields = array_append(private_fields, 'photo') WHERE id=$2`
		}
		if _, err := e.s.DB.Sys.Exec(ctx, q, key, id); err != nil {
			t.Fatal(err)
		}
	}
	photo(anna, true, true)
	photo(martha, false, true)
	photo(andreas, true, true)
	photo(bea, false, false)
	photo(bruno, false, true)

	w := e.gedcomGet(ca)
	if ct := w.Header().Get("Content-Type"); ct != "application/zip" {
		t.Errorf("content type %q", ct)
	}
	if cd := w.Header().Get("Content-Disposition"); !strings.Contains(cd, `filename="`+tn.Slug+`-stammbaum-`) || !strings.HasSuffix(cd, `.zip"`) {
		t.Errorf("content disposition %q", cd)
	}
	ged, files := e.gedcomZip(ca)
	x := func(id string) string { return family.GEDCOMXref(uuid.MustParse(id)) }
	mp := func(id string) string { return family.GEDCOMMediaPath(uuid.MustParse(id)) }
	if len(files) != 2 || !bytes.Equal(files[mp(anna)], jpg) || !bytes.Equal(files[mp(martha)], jpg) {
		t.Errorf("photos in Anna's archive: %v (want own + Martha's)", keysOf(files))
	}
	for _, id := range []string{anna, martha} {
		if !strings.Contains(ged, "1 OBJE\r\n2 FILE "+mp(id)+"\r\n3 FORM jpg\r\n2 TITL ") {
			t.Errorf("OBJE of %s missing:\n%s", id, ged)
		}
	}
	for _, id := range []string{andreas, bea, bruno} {
		if strings.Contains(ged, mp(id)) {
			t.Errorf("photo of %s referenced", id)
		}
	}
	for _, id := range []string{anna, martha, andreas, bea} {
		if !strings.Contains(ged, "0 "+x(id)+" INDI") {
			t.Errorf("visible person %s missing", id)
		}
	}
	// Bruno's family is outside Anna's range; pets and emails are never exported
	for _, leak := range []string{x(bruno), x(berta), x(bernd), "Zander", "Zwickau", "Zahnärztin", "Rex", "@fam.test", "Geheimdorf", anna, martha} {
		if strings.Contains(ged, leak) {
			t.Errorf("export leaks %q", leak)
		}
	}
	// own private data is visible to oneself; others' public data is exported
	for _, want := range []string{"1 NAME Anna Annamaria /Arndt/", "2 DATE 3 APR 1990", "1 NAME Martha /Mertens/", "2 _MARNM Arndt",
		"1 OCCU Lehrerin", "2 DATE 1961", "0 @U1@ SUBM\r\n1 NAME Anna", "2 NOTE Tag und Monat bekannt, Jahr unbekannt: 11 FEB"} {
		if !strings.Contains(ged, want) {
			t.Errorf("missing %q in\n%s", want, ged)
		}
	}
	if !strings.Contains(ged, "1 WIFE "+x(martha)) || !strings.Contains(ged, "1 CHIL "+x(anna)) {
		t.Errorf("Martha's family missing:\n%s", ged)
	}

	// Bruno sees his side only: Anna's private birth date and middle name never reach anybody else
	if g, f := e.gedcomZip(cb); strings.Contains(g, "1990") || strings.Contains(g, "Annamaria") || f[mp(anna)] != nil || f[mp(bruno)] == nil {
		t.Errorf("Bruno's export (private fields/photo of Anna, own photo %v):\n%s", keysOf(f), g)
	}

	// admins: whole family in admin mode only
	if r := e.do("PUT", "/api/me/admin-mode", map[string]any{"on": false}, cadm); r.code != 200 {
		t.Fatalf("admin mode off: %d", r.code)
	}
	if g, _ := e.gedcomZip(cadm); strings.Contains(g, "Zander") && strings.Contains(g, "Arndt") {
		t.Errorf("admin without admin mode exports everything")
	}
	e.do("PUT", "/api/me/admin-mode", map[string]any{"on": true}, cadm)
	g, f := e.gedcomZip(cadm)
	if !strings.Contains(g, x(bruno)) || !strings.Contains(g, x(anna)) || !strings.Contains(g, "1990") || strings.Contains(g, "Rex") || len(f) != 4 {
		t.Errorf("admin mode export:\n%s", g)
	}

	// company tenant: 403 edition
	company := e.tenant(store.TenantActive, false)
	cu := e.user(company, "player-ged@company.test", store.RolePlayer)
	if w := e.gedcomGet(e.sessionFor(company, cu, store.RolePlayer).cookies[0]); w.Code != 403 {
		t.Errorf("company tenant: %d", w.Code)
	}

	// rate limit: 10 per hour (two of Anna's exports used above)
	code := 0
	for i := 0; i < familyExportsPerHour; i++ {
		code = e.gedcomGet(ca).Code
	}
	if code != 429 {
		t.Errorf("rate limit: %d", code)
	}
}

func keysOf(m map[string][]byte) []string {
	out := []string{}
	for k := range m {
		out = append(out, k)
	}
	return out
}
