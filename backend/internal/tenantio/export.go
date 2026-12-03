package tenantio

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// Export streams the tenant's archive to w (e.g. the HTTP response). All tables are read in one repeatable-read
// snapshot; media files referenced by the exported rows (plus photo sidecars) follow after the snapshot is
// released. On error the archive is incomplete – the caller must abort the response.
func Export(ctx context.Context, d *db.DB, st storage.Store, t store.Tenant, w io.Writer) (Manifest, error) {
	m := Manifest{Format: Format, Version: FormatVersion, App: AppBuild(), CreatedAt: time.Now().UTC(),
		Tenant: SourceTenant{ID: t.ID, Slug: t.Slug, Name: t.Name, Edition: t.Edition}, Counts: map[string]int{}}
	if m.Tenant.Edition == "" {
		m.Tenant.Edition = store.EditionCompany
	}
	zw := zip.NewWriter(w)
	keys := map[string]bool{} // referenced storage keys
	kre := keyRe(t.ID)

	tx, err := d.Sys.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return m, err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	if err := tx.QueryRow(ctx, `SELECT coalesce(max(version_id), 0) FROM goose_db_version WHERE is_applied`).Scan(&m.SchemaVersion); err != nil {
		return m, err
	}
	for _, tb := range tables {
		n, err := exportTable(ctx, tx, zw, tb, t, func(line []byte) {
			for _, k := range kre.FindAll(line, -1) {
				keys[string(k)] = true
			}
		})
		if err != nil {
			return m, fmt.Errorf("export %s: %w", tb.name, err)
		}
		m.Counts[tb.name] = n
	}
	td, err := tenantData(ctx, tx, t)
	if err != nil {
		return m, err
	}
	if err := writeJSONEntry(zw, "tenant.json", td); err != nil {
		return m, err
	}
	_ = tx.Rollback(ctx) // read-only snapshot no longer needed while media is streamed

	// Media: only keys the app itself creates; photo sidecars (originals for re-cropping) along with their photo
	prefix := t.ID.String() + "/"
	var rels []string
	for k := range keys {
		rel := strings.TrimPrefix(k, prefix)
		if !validMediaRel(rel) {
			continue
		}
		rels = append(rels, rel)
		if strings.HasPrefix(rel, "photos/") && !storage.IsPhotoSidecar(k) {
			rels = append(rels, strings.TrimPrefix(storage.OriginalKey(k), prefix), strings.TrimPrefix(storage.CropKey(k), prefix))
		}
	}
	slices.Sort(rels)
	rels = slices.Compact(rels)
	for _, rel := range rels {
		n, err := copyMedia(ctx, st, zw, prefix+rel, "media/"+rel)
		if err != nil {
			return m, err
		}
		if n < 0 {
			if !strings.HasSuffix(rel, ".orig.jpg") && !strings.HasSuffix(rel, ".crop.json") { // sidecars are optional
				m.MissingMedia++
			}
			continue
		}
		m.Media++
		m.MediaBytes += n
	}
	if err := writeJSONEntry(zw, "manifest.json", m); err != nil {
		return m, err
	}
	return m, zw.Close()
}

// exportTable writes tables/<name>.ndjson (one row_to_json line per row) and reports the row count.
func exportTable(ctx context.Context, tx pgx.Tx, zw *zip.Writer, tb table, t store.Tenant, onLine func([]byte)) (int, error) {
	fw, err := zw.CreateHeader(&zip.FileHeader{Name: "tables/" + tb.name + ".ndjson", Method: zip.Deflate, Modified: time.Now()})
	if err != nil {
		return 0, err
	}
	bw := bufio.NewWriterSize(fw, 64<<10)
	// the table name comes from the fixed list above, never from input
	q := `SELECT row_to_json(x)::text FROM ` + pgx.Identifier{tb.name}.Sanitize() + ` x WHERE x.tenant_id = $1`
	if tb.exportSQL != "" {
		q = tb.exportSQL
	}
	rows, err := tx.Query(ctx, q, t.ID)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var line []byte
		if err := rows.Scan(&line); err != nil {
			return n, err
		}
		onLine(line)
		if _, err := bw.Write(line); err != nil {
			return n, err
		}
		if err := bw.WriteByte('\n'); err != nil {
			return n, err
		}
		n++
	}
	if err := rows.Err(); err != nil {
		return n, err
	}
	return n, bw.Flush()
}

func tenantData(ctx context.Context, tx pgx.Tx, t store.Tenant) (TenantData, error) {
	var raw []byte
	td := TenantData{Settings: map[string]json.RawMessage{}}
	if err := tx.QueryRow(ctx, `SELECT settings, special_hash, special_generated_at FROM tenants WHERE id=$1`, t.ID).
		Scan(&raw, &td.SpecialHash, &td.SpecialGeneratedAt); err != nil {
		return td, err
	}
	all := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &all); err != nil {
		return td, err
	}
	for _, k := range transferSettings {
		if v, ok := all[k]; ok {
			td.Settings[k] = v
		}
	}
	return td, nil
}

func writeJSONEntry(zw *zip.Writer, name string, v any) error {
	fw, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Now()})
	if err != nil {
		return err
	}
	enc := json.NewEncoder(fw)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// copyMedia stores one file (JPEGs are already compressed → zip.Store). Returns -1 if the key doesn't exist.
func copyMedia(ctx context.Context, st storage.Store, zw *zip.Writer, key, name string) (int64, error) {
	rc, _, _, err := st.Get(ctx, key)
	if err != nil {
		return -1, nil
	}
	defer rc.Close()
	method := zip.Store
	if strings.HasSuffix(name, ".json") {
		method = zip.Deflate
	}
	fw, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: method, Modified: time.Now()})
	if err != nil {
		return 0, err
	}
	return io.Copy(fw, rc)
}
