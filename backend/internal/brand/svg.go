package brand

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// SVG check (allow-list of safe constructs rather than a rewrite): the logo must be a plain drawing. Rejected are
// scripts, foreign content, event handler attributes, entity declarations, links to anything but local
// fragments (#id) or embedded raster images, and CSS that imports or loads external resources. On top of that
// the API serves brand SVGs with a sandboxing Content-Security-Policy, and the web app shows them via <img>.

var forbiddenElements = map[string]bool{"script": true, "foreignobject": true, "iframe": true, "embed": true, "object": true,
	"audio": true, "video": true, "handler": true, "listener": true, "a": true}

var (
	cssURLRe     = regexp.MustCompile(`(?i)url\(\s*(['"]?)([^'")]*)`)
	safeDataURL  = regexp.MustCompile(`(?i)^data:image/(png|jpeg|gif|webp);base64,`)
	dangerousCSS = []string{"@import", "javascript:", "expression(", "behavior:", "-moz-binding", "</"}
)

// CheckSVG returns an error describing the first unsafe construct (nil = safe).
func CheckSVG(b []byte) error {
	if !bytes.Contains(b, []byte("<svg")) {
		return errors.New("not an SVG file")
	}
	dec := xml.NewDecoder(bytes.NewReader(b))
	dec.Strict = true
	dec.Entity = map[string]string{} // only the predefined XML entities
	depth, root := 0, false
	inStyle := false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("invalid XML: %v", err)
		}
		switch t := tok.(type) {
		case xml.Directive:
			d := string(t)
			if strings.Contains(d, "[") || strings.Contains(strings.ToUpper(d), "ENTITY") {
				return errors.New("DOCTYPE with internal declarations is not allowed")
			}
		case xml.ProcInst:
			if t.Target != "xml" {
				return fmt.Errorf("processing instruction <?%s?> is not allowed", t.Target)
			}
		case xml.StartElement:
			depth++
			if depth > maxSVGDepth {
				return errors.New("nested too deeply")
			}
			name := strings.ToLower(t.Name.Local)
			if depth == 1 {
				if name != "svg" {
					return errors.New("root element must be <svg>")
				}
				root = true
			}
			if forbiddenElements[name] {
				return fmt.Errorf("element <%s> is not allowed", t.Name.Local)
			}
			inStyle = name == "style"
			for _, a := range t.Attr {
				if err := checkAttr(a); err != nil {
					return err
				}
			}
		case xml.EndElement:
			depth--
			inStyle = false
		case xml.CharData:
			if inStyle {
				if err := checkCSS(string(t)); err != nil {
					return err
				}
			}
		}
	}
	if !root {
		return errors.New("root element must be <svg>")
	}
	return nil
}

func checkAttr(a xml.Attr) error {
	n := strings.ToLower(a.Name.Local)
	v := strings.TrimSpace(a.Value)
	lv := strings.ToLower(v)
	switch {
	case strings.HasPrefix(n, "on"):
		return fmt.Errorf("event handler attribute %q is not allowed", a.Name.Local)
	case n == "href" || n == "src":
		if !strings.HasPrefix(v, "#") && !safeDataURL.MatchString(v) {
			return fmt.Errorf("link %q is not allowed (only #fragments and embedded PNG/JPEG/GIF/WebP images)", truncate(v))
		}
	case n == "style":
		return checkCSS(v)
	case n == "attributename" && (lv == "href" || strings.HasSuffix(lv, ":href")):
		return errors.New("animating links is not allowed")
	}
	if strings.Contains(lv, "javascript:") {
		return fmt.Errorf("attribute %q contains javascript:", a.Name.Local)
	}
	// presentation attributes like fill="url(#grad)" / clip-path="url(#c)": local references only
	if strings.Contains(lv, "url(") {
		return checkCSS(v)
	}
	return nil
}

func checkCSS(css string) error {
	l := strings.ToLower(css)
	for _, d := range dangerousCSS {
		if strings.Contains(l, d) {
			return fmt.Errorf("CSS containing %q is not allowed", d)
		}
	}
	for _, m := range cssURLRe.FindAllStringSubmatch(css, -1) {
		u := strings.TrimSpace(m[2])
		if !strings.HasPrefix(u, "#") && !safeDataURL.MatchString(u) {
			return fmt.Errorf("CSS url(%s) is not allowed (only #fragments)", truncate(u))
		}
	}
	return nil
}

func truncate(s string) string {
	if len(s) > 40 {
		return s[:40] + "…"
	}
	return s
}
