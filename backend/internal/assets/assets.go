// Package assets embeds files that only signed-in people may fetch (music/sounds, SBOM).
// They used to be public in web/public; now the API serves them behind requireAuth.
package assets

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"path"
	"sync"
)

//go:embed audio/*.mp3 sbom.json
var files embed.FS

// File returns the content + ETag (hash) of an embedded file, e.g. "audio/correct.mp3".
func File(name string) (data []byte, etag string, ok bool) {
	if name != path.Clean(name) || !fs.ValidPath(name) {
		return nil, "", false
	}
	b, err := files.ReadFile(name)
	if err != nil {
		return nil, "", false
	}
	return b, etagOf(name, b), true
}

var (
	etagMu sync.Mutex
	etags  = map[string]string{}
)

func etagOf(name string, b []byte) string {
	etagMu.Lock()
	defer etagMu.Unlock()
	if e, ok := etags[name]; ok {
		return e
	}
	sum := sha256.Sum256(b)
	e := `"` + hex.EncodeToString(sum[:8]) + `"`
	etags[name] = e
	return e
}
