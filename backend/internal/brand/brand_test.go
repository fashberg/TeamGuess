package brand

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const exampleDir = "../../../examples/company-skin"

// zipDir zips the files of a directory (flat), optionally below a folder prefix.
func zipDir(t *testing.T, dir, prefix string, override map[string]string) []byte {
	t.Helper()
	files := map[string][]byte{}
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if e.IsDir() || e.Name() == "README.md" {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[e.Name()] = b
	}
	for k, v := range override {
		if v == "" {
			delete(files, k)
		} else {
			files[k] = []byte(v)
		}
	}
	return zipFiles(t, prefix, files)
}

func zipFiles(t *testing.T, prefix string, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for n, b := range files {
		w, err := zw.Create(prefix + n)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(b)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestExamplePackage(t *testing.T) {
	p, err := Parse(zipDir(t, exampleDir, "", nil))
	if err != nil {
		t.Fatalf("example package rejected: %v", err)
	}
	if p.Manifest.Name != "Acme" || p.Manifest.HeroStyle != "band" || len(p.Manifest.Gradient) != 3 || len(p.Version) != 12 {
		t.Fatalf("unexpected manifest: %+v", p.Manifest)
	}
	for _, n := range []string{"logo-light.svg", "logo-dark.svg", "favicon.svg", "icon-256.png"} {
		if _, ok := p.Files[n]; !ok {
			t.Errorf("%s missing", n)
		}
	}
	// normalized archive round-trips to the same version; a folder prefix (zipped folder) is accepted
	again, err := Parse(p.Zip)
	if err != nil || again.Version != p.Version {
		t.Fatalf("normalized archive: %v %v/%v", err, again, p.Version)
	}
	if q, err := Parse(zipDir(t, exampleDir, "company-skin/", nil)); err != nil || q.Version != p.Version {
		t.Fatalf("folder prefix: %v", err)
	}
	// unreferenced files are dropped
	q, err := Parse(zipDir(t, exampleDir, "", map[string]string{"extra.png": "\x89PNG\r\n\x1a\nxx"}))
	if err != nil || q.Files["extra.png"] != nil || q.Version != p.Version {
		t.Fatalf("unreferenced file: %v", err)
	}
	files, err := Open(p.Zip)
	if err != nil || len(files) != 4 {
		t.Fatalf("open: %v %d", err, len(files))
	}
}

// The operator's own package (not in the repo): validated when present.
func TestOperatorPackageIfPresent(t *testing.T) {
	path := os.Getenv("BRAND_PACKAGE")
	if path == "" {
		matches, _ := filepath.Glob("../../../.secrets/skins/*-skin.zip")
		if len(matches) == 0 {
			t.Skip("no package in .secrets/skins")
		}
		path = matches[0]
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	p, err := Parse(b)
	if err != nil {
		t.Fatalf("%s rejected: %v", path, err)
	}
	t.Logf("%s: %q version %s, %d files", path, p.Manifest.Name, p.Version, len(p.Files))
}

func TestRejects(t *testing.T) {
	manifest := func(s string) map[string]string { return map[string]string{"skin.json": s} }
	cases := []struct {
		name     string
		override map[string]string
		code     string
	}{
		{"unknown key", manifest(`{"name":"X","colour":"#fff"}`), ErrInvalidManifest},
		{"no name", manifest(`{"logo":{"light":"logo-light.svg"}}`), ErrInvalidManifest},
		{"css injection", manifest(`{"name":"X","light":{"primary":"red;}body{display:none"}}`), ErrInvalidManifest},
		{"named colour", manifest(`{"name":"X","light":{"primary":"red"}}`), ErrInvalidManifest},
		{"rgb out of range", manifest(`{"name":"X","gradient":["rgb(300,0,0)","#fff"]}`), ErrInvalidManifest},
		{"missing file", manifest(`{"name":"X","favicon":"nope.svg"}`), ErrInvalidManifest},
		{"wrong role type", manifest(`{"name":"X","icon":"favicon.svg"}`), ErrInvalidManifest},
		{"bad hero style", manifest(`{"name":"X","heroStyle":"neon"}`), ErrInvalidManifest},
		{"radius", manifest(`{"name":"X","radius":99}`), ErrInvalidManifest},
		{"font family injection", manifest(`{"name":"X","font":{"family":"A\"; } * {","file":"icon-256.png"}}`), ErrInvalidManifest},
		{"no manifest", map[string]string{"skin.json": ""}, ErrMissingManifest},
		{"unknown file type", map[string]string{"run.js": "alert(1)"}, ErrInvalidFile},
		{"html file", map[string]string{"index.html": "<script>"}, ErrInvalidFile},
		{"png magic", map[string]string{"icon-256.png": "<svg></svg>"}, ErrInvalidFile},
		{"svg script", map[string]string{"favicon.svg": `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`}, ErrInvalidFile},
		{"svg handler", map[string]string{"favicon.svg": `<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`}, ErrInvalidFile},
		{"svg external href", map[string]string{"favicon.svg": `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><image xlink:href="https://evil.example/x.png"/></svg>`}, ErrInvalidFile},
		{"svg foreignObject", map[string]string{"favicon.svg": `<svg xmlns="http://www.w3.org/2000/svg"><foreignObject><div/></foreignObject></svg>`}, ErrInvalidFile},
		{"svg css import", map[string]string{"favicon.svg": `<svg xmlns="http://www.w3.org/2000/svg"><style>@import url(https://x)</style></svg>`}, ErrInvalidFile},
		{"svg css url", map[string]string{"favicon.svg": `<svg xmlns="http://www.w3.org/2000/svg"><rect style="fill:url(https://x/y)"/></svg>`}, ErrInvalidFile},
		{"svg entity", map[string]string{"favicon.svg": `<!DOCTYPE svg [<!ENTITY x "y">]><svg xmlns="http://www.w3.org/2000/svg">&x;</svg>`}, ErrInvalidFile},
		{"svg javascript link", map[string]string{"favicon.svg": `<svg xmlns="http://www.w3.org/2000/svg"><a href="javascript:alert(1)"><rect/></a></svg>`}, ErrInvalidFile},
		{"not svg root", map[string]string{"favicon.svg": `<html><svg/></html>`}, ErrInvalidFile},
	}
	for _, c := range cases {
		_, err := Parse(zipDir(t, exampleDir, "", c.override))
		e, ok := ErrorOf(err)
		if !ok || e.Code != c.code {
			t.Errorf("%s: got %v, want %s", c.name, err, c.code)
		}
	}
	// path traversal and subfolders
	for _, n := range []string{"../skin.json", "a/b/skin.json"} {
		if _, err := Parse(zipFiles(t, "", map[string][]byte{n: []byte(`{"name":"X"}`)})); err == nil {
			t.Errorf("%s accepted", n)
		}
	}
	if _, err := Parse([]byte("not a zip")); err == nil {
		t.Error("garbage accepted")
	}
	big := strings.Repeat("x", MaxFileBytes+1)
	if _, err := Parse(zipDir(t, exampleDir, "", map[string]string{"favicon.svg": big})); err == nil {
		t.Error("oversized file accepted")
	}
}

func TestValidColor(t *testing.T) {
	for _, c := range []string{"#fff", "#ffff", "#00141c", "#00141cff", "rgb(1, 2, 3)", "rgba(255,255,255,.12)", "rgba(0,0,0,1)", "rgba(0,0,0,0.5)"} {
		if !ValidColor(c) {
			t.Errorf("%q rejected", c)
		}
	}
	for _, c := range []string{"red", "#ggg", "#12345", "rgb(1,2)", "rgba(0,0,0,2)", "var(--x)", "#fff;", "url(x)", "rgb(256,0,0)"} {
		if ValidColor(c) {
			t.Errorf("%q accepted", c)
		}
	}
}
