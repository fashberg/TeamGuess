// Package brand validates and normalizes company skin packages ("brand packages"): a ZIP archive with a
// skin.json manifest plus the asset files it references (logos, favicon, app icon, font). A super admin uploads
// one per tenant; the web app builds the private "company" skin from it at runtime (see api/brand.go and
// web/src/lib/brand.ts). Format documentation: examples/company-skin/README.md.
//
// Everything is validated strictly: unknown manifest keys, unknown file types, files whose content does not
// match their extension, colours other than hex/rgb(a) and SVGs with scripts, event handlers or external
// references are rejected. The stored archive is rebuilt from the validated parts (only referenced files,
// re-encoded manifest, fixed timestamps), so its content hash doubles as a cache-busting version.
package brand

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	ManifestName     = "skin.json"
	FormatVersion    = 1
	MaxUploadBytes   = 4 << 20  // compressed archive as uploaded
	MaxTotalBytes    = 3 << 20  // all files together, uncompressed
	MaxFileBytes     = 2 << 20  // one file, uncompressed
	MaxManifestBytes = 64 << 10 // skin.json
	MaxEntries       = 64       // entries in the uploaded archive (incl. ignored ones)
	MaxNameLen       = 100      // file name length
	maxSVGDepth      = 64       // element nesting in an SVG
	maxGradientStops = 6        // colours in a gradient
)

// Colors: palette and component colours for one mode. All optional; missing values fall back to the
// TeamGuess default skin (web app).
type Colors struct {
	Primary       string   `json:"primary,omitempty"`
	PrimaryText   string   `json:"primaryText,omitempty"` // text on primary buttons
	Secondary     string   `json:"secondary,omitempty"`
	Success       string   `json:"success,omitempty"`
	Error         string   `json:"error,omitempty"`
	Warning       string   `json:"warning,omitempty"`
	Info          string   `json:"info,omitempty"`
	Background    string   `json:"background,omitempty"` // page background
	Paper         string   `json:"paper,omitempty"`      // cards, bars
	Text          string   `json:"text,omitempty"`
	TextSecondary string   `json:"textSecondary,omitempty"`
	Divider       string   `json:"divider,omitempty"`
	TextGradient  []string `json:"textGradient,omitempty"` // gradient headline text (2–6 colours)
	HeroBg        string   `json:"heroBg,omitempty"`       // hero card on the start page
	HeroFg        string   `json:"heroFg,omitempty"`
	HeroButtonBg  string   `json:"heroButtonBg,omitempty"`
	HeroButtonFg  string   `json:"heroButtonFg,omitempty"`
	HeroChip      string   `json:"heroChip,omitempty"` // chips inside the hero card
	ChipBg        string   `json:"chipBg,omitempty"`   // highlighted chips (points, level)
	ChipFg        string   `json:"chipFg,omitempty"`
	PanelBg       string   `json:"panelBg,omitempty"` // highlighted panels (results, rewards)
	PanelFg       string   `json:"panelFg,omitempty"`
}

// Logo: file names for light and dark mode (one of them is enough, it is then used for both).
type Logo struct {
	Light string `json:"light,omitempty"`
	Dark  string `json:"dark,omitempty"`
}

// Font: house font loaded via @font-face (variable fonts welcome: weight range 100–900).
type Font struct {
	Family string `json:"family"`
	File   string `json:"file"`
}

// Manifest is skin.json.
type Manifest struct {
	Version   int      `json:"version,omitempty"` // format version, 1 (optional)
	Name      string   `json:"name"`              // brand name: skin picker label, logo alt text
	Logo      *Logo    `json:"logo,omitempty"`
	Favicon   string   `json:"favicon,omitempty"` // SVG or PNG
	Icon      string   `json:"icon,omitempty"`    // square PNG (≥ 192 px) for the installed app
	Font      *Font    `json:"font,omitempty"`
	Radius    *int     `json:"radius,omitempty"`    // corner radius in px (0–24), default 12
	HeroStyle string   `json:"heroStyle,omitempty"` // "band" (card with a gradient band on top) | "gradient" (default)
	Gradient  []string `json:"gradient,omitempty"`  // brand gradient (2–6 colours): bands, switches, charts
	Light     *Colors  `json:"light,omitempty"`
	Dark      *Colors  `json:"dark,omitempty"`
}

// Package is a validated brand package.
type Package struct {
	Manifest Manifest
	Files    map[string][]byte // referenced files by name
	Version  string            // content hash (12 hex chars)
	Zip      []byte            // normalized archive (skin.json + referenced files)
}

// Error is a validation error: Code for the UI (translated), Detail in English for the admin.
type Error struct {
	Code   string
	Detail string
}

func (e *Error) Error() string { return e.Code + ": " + e.Detail }

func fail(code, format string, args ...any) error {
	return &Error{Code: code, Detail: fmt.Sprintf(format, args...)}
}

// Error codes
const (
	ErrTooLarge        = "brand_too_large"
	ErrInvalidZip      = "brand_invalid_zip"
	ErrMissingManifest = "brand_missing_manifest"
	ErrInvalidManifest = "brand_invalid_manifest"
	ErrInvalidFile     = "brand_invalid_file"
)

// file kinds by extension
type kind int

const (
	kindSVG kind = iota + 1
	kindPNG
	kindJPEG
	kindWEBP
	kindWOFF2
	kindWOFF
	kindTTF
	kindOTF
)

var extKinds = map[string]kind{".svg": kindSVG, ".png": kindPNG, ".jpg": kindJPEG, ".jpeg": kindJPEG, ".webp": kindWEBP,
	".woff2": kindWOFF2, ".woff": kindWOFF, ".ttf": kindTTF, ".otf": kindOTF}

var contentTypes = map[kind]string{kindSVG: "image/svg+xml", kindPNG: "image/png", kindJPEG: "image/jpeg", kindWEBP: "image/webp",
	kindWOFF2: "font/woff2", kindWOFF: "font/woff", kindTTF: "font/ttf", kindOTF: "font/otf"}

var fontFormats = map[kind]string{kindWOFF2: "woff2", kindWOFF: "woff", kindTTF: "truetype", kindOTF: "opentype"}

func kindOf(name string) kind { return extKinds[strings.ToLower(path.Ext(name))] }

// ContentType of an accepted file name ("" = not an accepted type).
func ContentType(name string) string { return contentTypes[kindOf(name)] }

// FontFormat: the @font-face format() hint for a font file name.
func FontFormat(name string) string { return fontFormats[kindOf(name)] }

var (
	nameRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	familyRe = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} _-]{0,63}$`)
	hexRe    = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)
	rgbRe    = regexp.MustCompile(`^rgba?\(\s*(\d{1,3})\s*,\s*(\d{1,3})\s*,\s*(\d{1,3})\s*(?:,\s*(0|1|0?\.\d{1,4}|1\.0+)\s*)?\)$`)
)

// ValidName: a flat file name as referenced from skin.json.
func ValidName(n string) bool {
	return len(n) <= MaxNameLen && nameRe.MatchString(n) && !strings.Contains(n, "..") && kindOf(n) != 0
}

// ValidColor: #rgb, #rgba, #rrggbb, #rrggbbaa, rgb(r,g,b) or rgba(r,g,b,a) – nothing else reaches CSS.
func ValidColor(c string) bool {
	if hexRe.MatchString(c) {
		return true
	}
	m := rgbRe.FindStringSubmatch(c)
	if m == nil {
		return false
	}
	for _, v := range m[1:4] {
		var n int
		fmt.Sscanf(v, "%d", &n)
		if n > 255 {
			return false
		}
	}
	return true
}

// Parse reads, validates and normalizes an uploaded archive.
func Parse(data []byte) (*Package, error) {
	if len(data) > MaxUploadBytes {
		return nil, fail(ErrTooLarge, "archive larger than %d bytes", MaxUploadBytes)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fail(ErrInvalidZip, "not a ZIP archive")
	}
	if len(zr.File) > MaxEntries {
		return nil, fail(ErrInvalidZip, "more than %d entries", MaxEntries)
	}
	// Collect entries; zipping a folder puts everything under one top-level directory → strip it.
	type entry struct {
		name string
		f    *zip.File
	}
	var entries []entry
	for _, f := range zr.File {
		n := f.Name
		if strings.HasSuffix(n, "/") || strings.HasPrefix(n, "__MACOSX/") || strings.HasPrefix(path.Base(n), ".") {
			continue // directories, macOS resource forks, .DS_Store & co.
		}
		if strings.Contains(n, `\`) || strings.HasPrefix(n, "/") || slices.Contains(strings.Split(n, "/"), "..") {
			return nil, fail(ErrInvalidZip, "unsafe path %q", n)
		}
		entries = append(entries, entry{n, f})
	}
	prefix := ""
	if !slices.ContainsFunc(entries, func(e entry) bool { return e.name == ManifestName }) {
		for _, e := range entries {
			if dir, base := path.Split(e.name); base == ManifestName && strings.Count(dir, "/") == 1 {
				prefix = dir
				break
			}
		}
		if prefix == "" {
			return nil, fail(ErrMissingManifest, "skin.json not found at the top level of the archive")
		}
	}
	files := map[string][]byte{}
	var manifestRaw []byte
	var total int64
	for _, e := range entries {
		if !strings.HasPrefix(e.name, prefix) {
			return nil, fail(ErrInvalidZip, "%q is outside the package folder", e.name)
		}
		n := strings.TrimPrefix(e.name, prefix)
		if strings.Contains(n, "/") {
			return nil, fail(ErrInvalidZip, "subfolders are not supported (%q)", e.name)
		}
		limit := int64(MaxFileBytes)
		if n == ManifestName {
			limit = MaxManifestBytes
		} else if !ValidName(n) {
			return nil, fail(ErrInvalidFile, "%q: unsupported file name or type (allowed: svg, png, jpg, webp, woff2, woff, ttf, otf)", n)
		}
		b, err := readEntry(e.f, limit)
		if err != nil {
			return nil, err
		}
		total += int64(len(b))
		if total > MaxTotalBytes {
			return nil, fail(ErrTooLarge, "files larger than %d bytes in total", MaxTotalBytes)
		}
		if n == ManifestName {
			manifestRaw = b
		} else {
			if _, dup := files[n]; dup {
				return nil, fail(ErrInvalidZip, "duplicate file %q", n)
			}
			files[n] = b
		}
	}
	m, err := parseManifest(manifestRaw)
	if err != nil {
		return nil, err
	}
	// referenced files: must exist, match their role and their content
	used := map[string]bool{}
	ref := func(field, name string, allowed ...kind) error {
		if name == "" {
			return nil
		}
		if !ValidName(name) {
			return fail(ErrInvalidManifest, "%s: invalid file name %q", field, name)
		}
		b, ok := files[name]
		if !ok {
			return fail(ErrInvalidManifest, "%s: file %q is missing in the archive", field, name)
		}
		k := kindOf(name)
		if !slices.Contains(allowed, k) {
			return fail(ErrInvalidManifest, "%s: %q has the wrong type", field, name)
		}
		if !used[name] {
			if err := checkContent(name, k, b); err != nil {
				return err
			}
		}
		used[name] = true
		return nil
	}
	images := []kind{kindSVG, kindPNG, kindJPEG, kindWEBP}
	if m.Logo != nil {
		if err := ref("logo.light", m.Logo.Light, images...); err != nil {
			return nil, err
		}
		if err := ref("logo.dark", m.Logo.Dark, images...); err != nil {
			return nil, err
		}
	}
	if err := ref("favicon", m.Favicon, kindSVG, kindPNG); err != nil {
		return nil, err
	}
	if err := ref("icon", m.Icon, kindPNG); err != nil {
		return nil, err
	}
	if m.Font != nil {
		if err := ref("font.file", m.Font.File, kindWOFF2, kindWOFF, kindTTF, kindOTF); err != nil {
			return nil, err
		}
	}
	for n := range files {
		if !used[n] {
			delete(files, n) // unreferenced files are not stored
		}
	}
	return build(m, files)
}

func readEntry(f *zip.File, limit int64) ([]byte, error) {
	if f.UncompressedSize64 > uint64(limit) {
		return nil, fail(ErrTooLarge, "%q is larger than %d bytes", f.Name, limit)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, fail(ErrInvalidZip, "%q: %v", f.Name, err)
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, fail(ErrInvalidZip, "%q: %v", f.Name, err)
	}
	if int64(len(b)) > limit {
		return nil, fail(ErrTooLarge, "%q is larger than %d bytes", f.Name, limit)
	}
	return b, nil
}

func parseManifest(raw []byte) (Manifest, error) {
	var m Manifest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return m, fail(ErrInvalidManifest, "skin.json: %v", err)
	}
	if dec.More() {
		return m, fail(ErrInvalidManifest, "skin.json: trailing data")
	}
	if m.Version != 0 && m.Version != FormatVersion {
		return m, fail(ErrInvalidManifest, "version: unsupported format version %d", m.Version)
	}
	m.Version = FormatVersion
	m.Name = strings.TrimSpace(m.Name)
	if m.Name == "" || len([]rune(m.Name)) > 60 || strings.ContainsAny(m.Name, "<>\"\n\r\t") {
		return m, fail(ErrInvalidManifest, "name: required, at most 60 characters, no <>\" or line breaks")
	}
	if m.Logo != nil && m.Logo.Light == "" && m.Logo.Dark == "" {
		m.Logo = nil
	}
	if m.Font != nil {
		m.Font.Family = strings.TrimSpace(m.Font.Family)
		if !familyRe.MatchString(m.Font.Family) || m.Font.File == "" {
			return m, fail(ErrInvalidManifest, "font: family (letters, digits, spaces, - and _) and file are required")
		}
	}
	if m.Radius != nil && (*m.Radius < 0 || *m.Radius > 24) {
		return m, fail(ErrInvalidManifest, "radius: must be between 0 and 24")
	}
	switch m.HeroStyle {
	case "", "gradient", "band":
	default:
		return m, fail(ErrInvalidManifest, `heroStyle: must be "band" or "gradient"`)
	}
	if err := checkGradient("gradient", m.Gradient); err != nil {
		return m, err
	}
	for mode, c := range map[string]*Colors{"light": m.Light, "dark": m.Dark} {
		if c == nil {
			continue
		}
		if err := checkColors(mode, c); err != nil {
			return m, err
		}
	}
	return m, nil
}

func checkGradient(field string, g []string) error {
	if g == nil {
		return nil
	}
	if len(g) < 2 || len(g) > maxGradientStops {
		return fail(ErrInvalidManifest, "%s: 2–%d colours", field, maxGradientStops)
	}
	for i, c := range g {
		if !ValidColor(c) {
			return fail(ErrInvalidManifest, "%s[%d]: invalid colour %q (use #hex or rgb()/rgba())", field, i, c)
		}
	}
	return nil
}

func checkColors(mode string, c *Colors) error {
	fields := map[string]string{"primary": c.Primary, "primaryText": c.PrimaryText, "secondary": c.Secondary, "success": c.Success,
		"error": c.Error, "warning": c.Warning, "info": c.Info, "background": c.Background, "paper": c.Paper, "text": c.Text,
		"textSecondary": c.TextSecondary, "divider": c.Divider, "heroBg": c.HeroBg, "heroFg": c.HeroFg, "heroButtonBg": c.HeroButtonBg,
		"heroButtonFg": c.HeroButtonFg, "heroChip": c.HeroChip, "chipBg": c.ChipBg, "chipFg": c.ChipFg, "panelBg": c.PanelBg, "panelFg": c.PanelFg}
	for k, v := range fields {
		if v != "" && !ValidColor(v) {
			return fail(ErrInvalidManifest, "%s.%s: invalid colour %q (use #hex or rgb()/rgba())", mode, k, v)
		}
	}
	return checkGradient(mode+".textGradient", c.TextGradient)
}

// checkContent: magic bytes must match the extension; SVGs are checked for active content.
func checkContent(name string, k kind, b []byte) error {
	ok := false
	switch k {
	case kindPNG:
		ok = bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n"))
	case kindJPEG:
		ok = bytes.HasPrefix(b, []byte{0xff, 0xd8, 0xff})
	case kindWEBP:
		ok = len(b) > 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP"
	case kindWOFF2:
		ok = bytes.HasPrefix(b, []byte("wOF2"))
	case kindWOFF:
		ok = bytes.HasPrefix(b, []byte("wOFF"))
	case kindTTF:
		ok = bytes.HasPrefix(b, []byte{0, 1, 0, 0}) || bytes.HasPrefix(b, []byte("true"))
	case kindOTF:
		ok = bytes.HasPrefix(b, []byte("OTTO"))
	case kindSVG:
		if err := CheckSVG(b); err != nil {
			return fail(ErrInvalidFile, "%s: %v", name, err)
		}
		return nil
	}
	if !ok {
		return fail(ErrInvalidFile, "%s: content does not match the file type", name)
	}
	return nil
}

// build writes the normalized archive and computes the version hash.
func build(m Manifest, files map[string][]byte) (*Package, error) {
	mj, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	slices.Sort(names)
	h := sha256.New()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	stamp := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	add := func(n string, b []byte) error {
		fmt.Fprintf(h, "%s\x00%d\x00", n, len(b))
		h.Write(b)
		w, err := zw.CreateHeader(&zip.FileHeader{Name: n, Method: zip.Deflate, Modified: stamp})
		if err != nil {
			return err
		}
		_, err = w.Write(b)
		return err
	}
	if err := add(ManifestName, mj); err != nil {
		return nil, err
	}
	for _, n := range names {
		if err := add(n, files[n]); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return &Package{Manifest: m, Files: files, Version: hex.EncodeToString(h.Sum(nil))[:12], Zip: buf.Bytes()}, nil
}

// Open reads a stored (already normalized) archive without re-validating the content – used to serve files.
func Open(data []byte) (map[string][]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	for _, f := range zr.File {
		if f.Name == ManifestName || !ValidName(f.Name) {
			continue
		}
		b, err := readEntry(f, MaxFileBytes)
		if err != nil {
			return nil, err
		}
		out[f.Name] = b
	}
	return out, nil
}

// ErrorOf extracts a validation error.
func ErrorOf(err error) (*Error, bool) {
	var e *Error
	ok := errors.As(err, &e)
	return e, ok
}
