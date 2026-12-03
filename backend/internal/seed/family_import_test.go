package seed

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math/rand/v2"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/config"
	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

func importTestPhoto(w, h int) string {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewPCG(7, 8))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(r.IntN(256)), uint8(x % 256), uint8(y % 256), 255})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

// Imported photos keep their original (centered crop); photoReplace replaces a photo without original once.
func TestImportFamilyPhotoOriginals(t *testing.T) {
	if os.Getenv("SKIP_DB_TESTS") != "" {
		t.Skip("SKIP_DB_TESTS")
	}
	cfg := config.Load()
	ctx := context.Background()
	d, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabaseApp)
	if err != nil {
		t.Skipf("no database: %v", err)
	}
	t.Cleanup(d.Close)
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	st, err := storage.NewFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	slug := "fi-" + uuid.NewString()[:8]
	tn, err := store.CreateTenant(ctx, d.Sys, store.TenantInput{Name: slug, Slug: slug, Status: store.TenantInvite,
		Edition: store.EditionFamily, Settings: store.TenantSettings{AuthMode: store.AuthManual}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Sys.Exec(ctx, `DELETE FROM tenants WHERE id=$1`, tn.ID) })

	photo := importTestPhoto(400, 800) // portrait
	run := func(persons ...map[string]any) FamilyImportResult {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"persons": persons})
		res, err := ImportFamily(ctx, d, st, slug, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	keyOf := func(given string) string {
		t.Helper()
		var k *string
		if err := d.Sys.QueryRow(ctx, `SELECT photo_key FROM family_persons WHERE tenant_id=$1 AND given_name=$2`, tn.ID, given).Scan(&k); err != nil {
			t.Fatal(err)
		}
		if k == nil {
			return ""
		}
		return *k
	}

	// new person: photo + original, centered crop
	if res := run(map[string]any{"key": "a", "given": "Ada", "surname": "Imp", "photo": photo}); res.Photos != 1 {
		t.Fatalf("%+v", res)
	}
	ka := keyOf("Ada")
	if _, m, err := storage.LoadOriginal(ctx, st, ka); err != nil || m.Crop != (storage.PhotoCrop{X: 0, Y: 200, Size: 400}) {
		t.Fatalf("original: %v %+v", err, m)
	}

	// legacy person: photo without original (as imported before originals were kept)
	run(map[string]any{"key": "b", "given": "Ben", "surname": "Imp"})
	legacy := storage.VersionedPhotoKey(tn.ID, uuid.New())
	_ = st.Put(ctx, legacy, []byte("old"), "image/jpeg")
	if _, err := d.Sys.Exec(ctx, `UPDATE family_persons SET photo_key=$3 WHERE tenant_id=$1 AND given_name=$2`, tn.ID, "Ben", legacy); err != nil {
		t.Fatal(err)
	}
	// without photoReplace: skipped
	if res := run(map[string]any{"key": "b", "given": "Ben", "surname": "Imp", "photo": photo}); res.Photos != 0 || len(res.Skipped) != 1 {
		t.Fatalf("no replace: %+v", res)
	}
	// with photoReplace: replaced, old file deleted, original stored
	res := run(map[string]any{"key": "b", "given": "Ben", "surname": "Imp", "photo": photo, "photoReplace": true},
		map[string]any{"key": "a", "given": "Ada", "surname": "Imp", "photo": photo, "photoReplace": true})
	if res.Photos != 1 || res.PhotosReplaced != 1 || len(res.Skipped) != 1 || !strings.Contains(res.Skipped[0], "Ada") {
		t.Fatalf("replace: %+v", res)
	}
	kb := keyOf("Ben")
	if kb == legacy {
		t.Fatal("photo not replaced")
	}
	if rc, _, _, err := st.Get(ctx, legacy); err == nil {
		rc.Close()
		t.Error("legacy photo not deleted")
	}
	if _, _, err := storage.LoadOriginal(ctx, st, kb); err != nil {
		t.Errorf("replaced photo without original: %v", err)
	}
	// Ada (already with original) is left alone – re-crop in the app instead
	if keyOf("Ada") != ka {
		t.Error("photo with original was replaced")
	}
}
