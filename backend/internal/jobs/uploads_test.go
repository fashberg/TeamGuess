package jobs

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/config"
	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// Orphaned question images: only unreferenced files under <tenant>/uploads/ older than 24 h are deleted.
func TestCleanupUploads(t *testing.T) {
	if os.Getenv("SKIP_DB_TESTS") != "" {
		t.Skip("SKIP_DB_TESTS gesetzt")
	}
	cfg := config.Load()
	ctx := context.Background()
	d, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabaseApp)
	if err != nil {
		t.Skipf("keine Datenbank: %v", err)
	}
	t.Cleanup(d.Close)
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	slug := "up-" + uuid.NewString()[:8]
	tn, err := store.CreateTenant(ctx, d.Sys, store.TenantInput{Name: "Uploads " + slug, Slug: slug, Status: store.TenantActive}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Sys.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, tn.ID) })

	dir := t.TempDir()
	st, err := storage.NewFS(dir)
	if err != nil {
		t.Fatal(err)
	}
	up := func(name string) string { return storage.UploadPrefix(tn.ID) + name }
	keys := map[string]string{
		"orphanOld":   up("orphan-old.jpg"),
		"orphanNew":   up("orphan-new.jpg"),
		"imageKey":    up("image-key.jpg"),
		"optionImg":   up("option.jpg"),
		"qotdImg":     up("qotd.jpg"),
		"photo":       storage.PhotoKey(tn.ID, uuid.New()),
		"otherTenant": storage.UploadPrefix(uuid.New()) + "foreign.jpg",
		// image editor sidecars: kept with a referenced image, deleted with an orphan
		"imageOrig":  storage.UploadOriginalKey(up("image-key.jpg")),
		"imageEdit":  storage.UploadEditKey(up("image-key.jpg")),
		"orphanOrig": storage.UploadOriginalKey(up("orphan-old.jpg")),
	}
	old := time.Now().Add(-25 * time.Hour)
	for name, k := range keys {
		if err := st.Put(ctx, k, []byte("jpeg"), "image/jpeg"); err != nil {
			t.Fatal(err)
		}
		if name != "orphanNew" {
			_ = os.Chtimes(filepath.Join(dir, filepath.FromSlash(k)), old, old)
		}
	}
	err = d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		admin, err := store.CreateUser(ctx, tx, tn.ID, nil, "admin@up.test", "Admin", store.RoleTenantAdmin)
		if err != nil {
			return err
		}
		txt := "Frage"
		img := keys["imageKey"]
		if _, err := store.CreateCompanyQuestion(ctx, tx, store.NewQuestion{TenantID: tn.ID, Target: "freetext", SourceLang: "de",
			TextDe: &txt, ImageKey: &img, Options: []store.Option{{Kind: "text", De: "a"}}}, admin); err != nil {
			return err
		}
		if _, err := store.CreateCompanyQuestion(ctx, tx, store.NewQuestion{TenantID: tn.ID, Target: "freetext", SourceLang: "de",
			TextDe: &txt, Options: []store.Option{{Kind: "image", Media: keys["optionImg"]}, {Kind: "text", De: "b"}}}, admin); err != nil {
			return err
		}
		c := 0
		return store.SetQotD(ctx, tx, store.QotD{TenantID: tn.ID, Day: time.Now().UTC().Truncate(24 * time.Hour),
			Payload: []byte(`{"image":"` + keys["qotdImg"] + `"}`), CorrectIndex: &c, Difficulty: 3}, false)
	})
	if err != nil {
		t.Fatal(err)
	}

	rep, err := CleanupUploads(ctx, d.Sys, st, tn.ID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Files != 8 || rep.Deleted != 2 || rep.Failed != 0 {
		t.Fatalf("report: %+v", rep)
	}
	for name, k := range keys {
		_, err := os.Stat(filepath.Join(dir, filepath.FromSlash(k)))
		if gone := os.IsNotExist(err); gone != (name == "orphanOld" || name == "orphanOrig") {
			t.Errorf("%s (%s): gelöscht=%v", name, k, gone)
		}
	}
	// second run: nothing left to do
	if rep, err := CleanupUploads(ctx, d.Sys, st, tn.ID, time.Now()); err != nil || rep.Deleted != 0 {
		t.Fatalf("zweiter Lauf: %+v %v", rep, err)
	}
}

// Orphaned chat photos: unreferenced files under <tenant>/chat/ older than 24 h are deleted; photos attached to a
// message, fresh uploads and other prefixes stay.
func TestCleanupChatMedia(t *testing.T) {
	if os.Getenv("SKIP_DB_TESTS") != "" {
		t.Skip("SKIP_DB_TESTS gesetzt")
	}
	cfg := config.Load()
	ctx := context.Background()
	d, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabaseApp)
	if err != nil {
		t.Skipf("keine Datenbank: %v", err)
	}
	t.Cleanup(d.Close)
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	slug := "chm-" + uuid.NewString()[:8]
	tn, err := store.CreateTenant(ctx, d.Sys, store.TenantInput{Name: "Chat " + slug, Slug: slug, Status: store.TenantActive}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Sys.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, tn.ID) })
	dir := t.TempDir()
	st, err := storage.NewFS(dir)
	if err != nil {
		t.Fatal(err)
	}
	var a, b uuid.UUID
	if err := d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		if a, err = store.CreateUser(ctx, tx, tn.ID, nil, "a@chm.test", "A", store.RolePlayer); err != nil {
			return err
		}
		b, err = store.CreateUser(ctx, tx, tn.ID, nil, "b@chm.test", "B", store.RolePlayer)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	keys := map[string]string{
		"sent":     storage.ChatKey(tn.ID, a),
		"orphan":   storage.ChatKey(tn.ID, a),
		"fresh":    storage.ChatKey(tn.ID, b),
		"upload":   storage.UploadPrefix(tn.ID) + "q.jpg",
		"foreignT": storage.ChatKey(uuid.New(), a),
	}
	old := time.Now().Add(-25 * time.Hour)
	for name, k := range keys {
		if err := st.Put(ctx, k, []byte("jpeg"), "image/jpeg"); err != nil {
			t.Fatal(err)
		}
		if name != "fresh" {
			_ = os.Chtimes(filepath.Join(dir, filepath.FromSlash(k)), old, old)
		}
	}
	if err := d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		conv, _, err := store.EnsureDirectChat(ctx, tx, tn.ID, a, b, a)
		if err != nil {
			return err
		}
		sent := keys["sent"]
		_, err = store.InsertChatMessage(ctx, tx, tn.ID, conv, a, nil, &sent)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	rep, err := CleanupChatMedia(ctx, d.Sys, st, tn.ID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Files != 3 || rep.Deleted != 1 || rep.Failed != 0 {
		t.Fatalf("report: %+v", rep)
	}
	for name, k := range keys {
		_, err := os.Stat(filepath.Join(dir, filepath.FromSlash(k)))
		if gone := os.IsNotExist(err); gone != (name == "orphan") {
			t.Errorf("%s (%s): deleted=%v", name, k, gone)
		}
	}
}
