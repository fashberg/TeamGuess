// Package hygiene guards the public repository: names of private installations, customers, private family
// tenants and real directory credentials must never end up in tracked files, file names or commit messages.
package hygiene

import (
	"bytes"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// forbidden terms, base64-encoded so this file doesn't trip its own check. Matched case-insensitively as
// substrings. Add new ones with: printf %s 'term' | base64
var forbiddenB64 = []string{
	"cXBsaXg=",         // private customer installation
	"cXB4",             // its host prefix
	"YzF2MQ==",         // its cluster node
	"aGVpbnJpY2hz",     // private family tenant
	"d29pa24uZGU=",     // private hosting domain (cluster node, registry)
	"Y2xvdWQxLndvaWtu", // private cluster node
}

// guidAssign finds a GUID assigned to a client/tenant/app id ("ENTRA_CLIENT_ID=…", `"tenantId": "…"`); only
// trivial placeholders such as 00000000-0000-0000-0000-000000000001 are allowed.
var guidAssign = regexp.MustCompile(`(?i)(client|tenant|app|directory|object)[_-]?id["']?\s*[:=]\s*["']?([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})`)

func forbidden(t *testing.T) []string {
	var out []string
	for _, b := range forbiddenB64 {
		s, err := base64.StdEncoding.DecodeString(b)
		if err != nil {
			t.Fatalf("bad entry %q: %v", b, err)
		}
		out = append(out, strings.ToLower(string(s)))
	}
	return out
}

func placeholderGUID(g string) bool {
	seen := map[rune]bool{}
	for _, r := range strings.ReplaceAll(strings.ToLower(g), "-", "") {
		seen[r] = true
	}
	return len(seen) <= 2
}

// check returns the problems found in a text.
func check(terms []string, text string) []string {
	var hits []string
	low := strings.ToLower(text)
	for _, term := range terms {
		if strings.Contains(low, term) {
			hits = append(hits, "forbidden term "+mask(term))
		}
	}
	for _, m := range guidAssign.FindAllStringSubmatch(text, -1) {
		if !placeholderGUID(m[2]) {
			hits = append(hits, "real-looking directory id "+m[2][:8]+"…")
		}
	}
	return hits
}

// mask keeps test output from re-publishing the term in CI logs.
func mask(s string) string { return s[:1] + strings.Repeat("*", len(s)-1) }

func repoRoot(t *testing.T) string {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		t.Skip("not inside a git checkout")
	}
	return strings.TrimSpace(string(out))
}

func TestCheckFindsTerms(t *testing.T) {
	terms := forbidden(t)
	if len(check(terms, "see https://teamguess."+strings.ToUpper(terms[0])+".com")) == 0 {
		t.Error("term not found case-insensitively")
	}
	if len(check(terms, "ENTRA_CLIENT_ID="+"3f2a9c1e-7b4d-4e8a-9c2f-1a2b3c4d5e6f")) == 0 {
		t.Error("real-looking client id not found")
	}
	if hits := check(terms, `{"tenantId": "00000000-0000-0000-0000-000000000001"}`); len(hits) != 0 {
		t.Errorf("placeholder flagged: %v", hits)
	}
}

// TestTrackedFiles: no tracked text file (content or path) contains a forbidden term or a real directory id.
// Binary files (NUL byte in the first 8 KiB) are skipped – random bytes would match short terms by chance.
func TestTrackedFiles(t *testing.T) {
	root := repoRoot(t)
	terms := forbidden(t)
	out, err := exec.Command("git", "-C", root, "ls-files", "-z", "--cached", "--others", "--exclude-standard").Output()
	if err != nil {
		t.Fatalf("git ls-files: %v", err)
	}
	for _, p := range strings.Split(strings.TrimRight(string(out), "\x00"), "\x00") {
		if p == "" {
			continue
		}
		for _, h := range check(terms, p) {
			t.Errorf("%s: %s in the path", p, h)
		}
		data, err := os.ReadFile(filepath.Join(root, p))
		if err != nil {
			continue // deleted in the working tree
		}
		head := data
		if len(head) > 8192 {
			head = head[:8192]
		}
		if bytes.IndexByte(head, 0) >= 0 {
			continue
		}
		for _, h := range check(terms, string(data)) {
			t.Errorf("%s: %s", p, h)
		}
	}
}

// TestCommitMessages: no commit reachable from HEAD has a forbidden term in its subject or body (or author).
func TestCommitMessages(t *testing.T) {
	root := repoRoot(t)
	terms := forbidden(t)
	out, err := exec.Command("git", "-C", root, "log", "--format=%H%x00%an <%ae>%x00%B%x1e", "HEAD").Output()
	if err != nil {
		t.Skipf("git log: %v", err)
	}
	for _, rec := range strings.Split(string(out), "\x1e") {
		parts := strings.SplitN(strings.TrimSpace(rec), "\x00", 3)
		if len(parts) < 3 {
			continue
		}
		for _, h := range check(terms, parts[1]+"\n"+parts[2]) {
			t.Errorf("commit %.10s: %s", parts[0], h)
		}
	}
}
