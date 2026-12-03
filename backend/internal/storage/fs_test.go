package storage

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestFSStore(t *testing.T) {
	st, err := NewFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := st.Put(ctx, "tenant/photos/a.jpg", []byte("jpeg"), "image/jpeg"); err != nil {
		t.Fatal(err)
	}
	rc, size, ct, err := st.Get(ctx, "tenant/photos/a.jpg")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if string(b) != "jpeg" || size != 4 || ct != "image/jpeg" {
		t.Fatalf("got %q %d %q", b, size, ct)
	}
	for _, bad := range []string{"../etc/passwd", "/etc/passwd", "a/../../x", ""} {
		if err := st.Put(ctx, bad, []byte("x"), ""); err == nil {
			t.Errorf("key %q must be rejected", bad)
		}
	}
	if err := st.Delete(ctx, "tenant/photos/a.jpg"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := st.Get(ctx, "tenant/photos/a.jpg"); err == nil {
		t.Fatal("deleted file still readable")
	}
}

func TestFSList(t *testing.T) {
	dir := t.TempDir()
	st, err := NewFS(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, k := range []string{"t1/uploads/a.jpg", "t1/uploads/sub/b.jpg", "t1/photos/c.jpg", "t2/uploads/d.jpg"} {
		if err := st.Put(ctx, k, []byte("x"), ""); err != nil {
			t.Fatal(err)
		}
	}
	// Symlink in the upload directory is not followed/listed
	_ = os.Symlink(filepath.Join(dir, "t1", "photos"), filepath.Join(dir, "t1", "uploads", "link"))
	objs, err := st.(Lister).List(ctx, "t1/uploads/")
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, o := range objs {
		keys = append(keys, o.Key)
		if o.Size != 1 || o.ModTime.IsZero() {
			t.Errorf("%+v", o)
		}
	}
	sort.Strings(keys)
	if strings.Join(keys, ",") != "t1/uploads/a.jpg,t1/uploads/sub/b.jpg" {
		t.Fatalf("keys: %v", keys)
	}
	if objs, err := st.(Lister).List(ctx, "t3/uploads/"); err != nil || len(objs) != 0 {
		t.Fatalf("fehlendes Verzeichnis: %v %v", objs, err)
	}
	for _, bad := range []string{"../", "/etc/", "t1/../../", ""} {
		if _, err := st.(Lister).List(ctx, bad); err == nil {
			t.Errorf("prefix %q must be rejected", bad)
		}
	}
}
