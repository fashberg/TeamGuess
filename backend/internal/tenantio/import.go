package tenantio

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// Limits protect the import against oversized or malicious archives (zip bombs, huge lines).
type Limits struct {
	MaxEntries    int   // files in the archive
	MaxTableBytes int64 // uncompressed size of one tables/*.ndjson
	MaxMediaBytes int64 // uncompressed size of one media file
	MaxTotalBytes int64 // uncompressed size of all entries together
	MaxLineBytes  int   // one NDJSON row
	// CanDecrypt: can the target decrypt a secret of the archive (TOTP, same ENCRYPTION_KEY)? Undecryptable TOTP
	// secrets are dropped (TOTP off, the user sets it up again); nil = drop all.
	CanDecrypt func(enc string) bool
}

var DefaultLimits = Limits{MaxEntries: 500_000, MaxTableBytes: 8 << 30, MaxMediaBytes: 40 << 20, MaxTotalBytes: 32 << 30,
	MaxLineBytes: 32 << 20}

const maxJSONEntry = 4 << 20 // manifest.json / tenant.json

// Result of a successful import (JSON for the admin UI; the ID lists are for the caller's cache/session cleanup).
type Result struct {
	Source     SourceTenant   `json:"source"`
	Counts     map[string]int `json:"counts"`
	Media      int            `json:"media"`
	Remapped   int            `json:"remapped"`  // row UUIDs that existed in another tenant and got new ones
	KeptUsers  int            `json:"keptUsers"` // super admin accounts of the target that were kept
	OldUserIDs []uuid.UUID    `json:"-"`         // users of the target before the import
	NewUserIDs []uuid.UUID    `json:"-"`         // imported users
	KeptIDs    []uuid.UUID    `json:"-"`
}

type archive struct {
	zr       *zip.ReadCloser
	manifest Manifest
	tenant   TenantData
	tables   map[string]*zip.File
	media    []*zip.File
	lim      Limits
	firstRow map[string][]string // column names of each table's first row
}

// openArchive validates the archive's structure and manifest without touching any data.
func openArchive(path string, lim Limits) (*archive, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, Error{Code: "bad_archive", Detail: err.Error()}
	}
	a := &archive{zr: zr, tables: map[string]*zip.File{}, lim: lim, firstRow: map[string][]string{}}
	ok := false
	defer func() {
		if !ok {
			zr.Close()
		}
	}()
	if len(zr.File) > lim.MaxEntries {
		return nil, errf("too_many_entries", "%d", len(zr.File))
	}
	var total uint64
	seen := map[string]bool{}
	var manifest, tenant *zip.File
	for _, f := range zr.File {
		name := f.Name
		if !safeName(strings.TrimSuffix(name, "/")) {
			return nil, errf("unsafe_path", "%q", name)
		}
		if seen[name] {
			return nil, errf("duplicate_entry", "%q", name)
		}
		seen[name] = true
		if strings.HasSuffix(name, "/") { // directory entries of repacked archives
			switch strings.TrimSuffix(name, "/") {
			case "tables", "media", "media/photos", "media/uploads":
				continue
			}
			return nil, errf("unexpected_file", "%q", name)
		}
		if !f.Mode().IsRegular() { // symlinks etc.
			return nil, errf("unsafe_path", "%q", name)
		}
		total += f.UncompressedSize64
		if total > uint64(lim.MaxTotalBytes) {
			return nil, errf("entry_too_large", "total size")
		}
		switch {
		case name == "manifest.json":
			manifest = f
		case name == "tenant.json":
			tenant = f
		case strings.HasPrefix(name, "tables/") && strings.HasSuffix(name, ".ndjson"):
			tn := strings.TrimSuffix(strings.TrimPrefix(name, "tables/"), ".ndjson")
			if _, known := tableByName(tn); !known {
				return nil, errf("unexpected_file", "%q", name)
			}
			if f.UncompressedSize64 > uint64(lim.MaxTableBytes) {
				return nil, errf("entry_too_large", "%q", name)
			}
			a.tables[tn] = f
		case strings.HasPrefix(name, "media/"):
			if !validMediaRel(strings.TrimPrefix(name, "media/")) {
				return nil, errf("unexpected_file", "%q", name)
			}
			if f.UncompressedSize64 > uint64(lim.MaxMediaBytes) {
				return nil, errf("entry_too_large", "%q", name)
			}
			a.media = append(a.media, f)
		default:
			return nil, errf("unexpected_file", "%q", name)
		}
	}
	if manifest == nil {
		return nil, Error{Code: "bad_manifest", Detail: "manifest.json missing"}
	}
	if err := readJSONEntry(manifest, &a.manifest); err != nil {
		return nil, Error{Code: "bad_manifest", Detail: err.Error()}
	}
	m := a.manifest
	switch {
	case m.Format != Format:
		return nil, errf("bad_manifest", "format %q", m.Format)
	case m.Version != FormatVersion:
		return nil, errf("unsupported_version", "version %d", m.Version)
	case m.Tenant.ID == uuid.Nil || (m.Tenant.Edition != store.EditionCompany && m.Tenant.Edition != store.EditionFamily):
		return nil, errf("bad_manifest", "tenant")
	}
	for tn := range a.tables {
		if _, ok := m.Counts[tn]; !ok {
			return nil, errf("bad_manifest", "no count for %s", tn)
		}
	}
	if tenant != nil {
		if err := readJSONEntry(tenant, &a.tenant); err != nil {
			return nil, Error{Code: "bad_archive", Detail: "tenant.json: " + err.Error()}
		}
	}
	ok = true
	return a, nil
}

// safeName rejects zip-slip paths: absolute, backslashes, empty/"."/".." elements, non-canonical names.
func safeName(n string) bool {
	if n == "" || len(n) > 512 || strings.HasPrefix(n, "/") || strings.ContainsAny(n, "\\\x00:") {
		return false
	}
	for _, el := range strings.Split(n, "/") {
		if el == "" || el == "." || el == ".." {
			return false
		}
	}
	return true
}

func readJSONEntry(f *zip.File, v any) error {
	if f.UncompressedSize64 > maxJSONEntry {
		return fmt.Errorf("%s too large", f.Name)
	}
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	return json.NewDecoder(io.LimitReader(rc, maxJSONEntry)).Decode(v)
}

// scan calls fn for every non-empty line of a table file (missing file = no rows).
func (a *archive) scan(name string, fn func(line []byte) error) error {
	f := a.tables[name]
	if f == nil {
		return nil
	}
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	sc := bufio.NewScanner(io.LimitReader(rc, a.lim.MaxTableBytes+1))
	sc.Buffer(make([]byte, 0, 64<<10), a.lim.MaxLineBytes)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		if err := fn(line); err != nil {
			return err
		}
	}
	if err := sc.Err(); err != nil {
		return Error{Code: "bad_data", Detail: name + ": " + err.Error()}
	}
	return nil
}

// sourceInfo: what the first pass learns from the table files.
type sourceInfo struct {
	ids    map[string][]uuid.UUID // uuid id column per table
	emails map[string]bool        // lower-case emails of imported users
	oids   map[string]bool        // entra OIDs of imported users
	users  []uuid.UUID
}

// firstPass validates every row (JSON object, tenant_id = source tenant, row count = manifest) and collects ids.
func (a *archive) firstPass() (sourceInfo, error) {
	si := sourceInfo{ids: map[string][]uuid.UUID{}, emails: map[string]bool{}, oids: map[string]bool{}}
	src := a.manifest.Tenant.ID
	for _, tb := range tables {
		n := 0
		err := a.scan(tb.name, func(line []byte) error {
			var row struct {
				TenantID *uuid.UUID `json:"tenant_id"`
				ID       any        `json:"id"`
				Email    string     `json:"email"`
				EntraOID *string    `json:"entra_oid"`
			}
			if err := json.Unmarshal(line, &row); err != nil {
				return errf("bad_data", "%s row %d: %v", tb.name, n+1, err)
			}
			if row.TenantID == nil || *row.TenantID != src {
				return errf("bad_data", "%s row %d: foreign tenant_id", tb.name, n+1)
			}
			if n == 0 {
				var cols map[string]json.RawMessage
				_ = json.Unmarshal(line, &cols)
				for c := range cols {
					a.firstRow[tb.name] = append(a.firstRow[tb.name], c)
				}
			}
			if tb.uuidID {
				s, _ := row.ID.(string)
				id, err := uuid.Parse(s)
				if err != nil {
					return errf("bad_data", "%s row %d: id", tb.name, n+1)
				}
				si.ids[tb.name] = append(si.ids[tb.name], id)
				if tb.name == "users" {
					si.users = append(si.users, id)
					si.emails[strings.ToLower(row.Email)] = true
					if row.EntraOID != nil && *row.EntraOID != "" {
						si.oids[*row.EntraOID] = true
					}
				}
			}
			n++
			return nil
		})
		if err != nil {
			return si, err
		}
		if _, has := a.tables[tb.name]; has && n != a.manifest.Counts[tb.name] {
			return si, errf("bad_data", "%s: %d rows, manifest says %d", tb.name, n, a.manifest.Counts[tb.name])
		}
	}
	return si, nil
}

// Import replaces all people and game data of target with the archive at path (see package doc). Media files
// are written first under fresh keys; the database changes run in one transaction; the target's previous media
// files are deleted only after the commit (on failure the new files are removed again).
func Import(ctx context.Context, d *db.DB, st storage.Store, target store.Tenant, path string, lim Limits) (Result, error) {
	res := Result{Counts: map[string]int{}}
	a, err := openArchive(path, lim)
	if err != nil {
		return res, err
	}
	defer a.zr.Close()
	res.Source = a.manifest.Tenant
	targetEdition := target.Edition
	if targetEdition == "" {
		targetEdition = store.EditionCompany
	}
	if a.manifest.Tenant.Edition != targetEdition {
		return res, errf("edition_mismatch", "%s → %s", a.manifest.Tenant.Edition, targetEdition)
	}
	si, err := a.firstPass()
	if err != nil {
		return res, err
	}
	res.NewUserIDs = si.users

	// Kept users: super admin accounts of the target that the archive doesn't bring along (no lock-out)
	rows, _ := d.Sys.Query(ctx, `SELECT id, lower(email), coalesce(entra_oid, '') FROM users WHERE tenant_id=$1 AND role=$2`,
		target.ID, store.RoleSuperAdmin)
	type kept struct {
		ID    uuid.UUID
		Email string
		OID   string
	}
	candidates, err := pgx.CollectRows(rows, pgx.RowToStructByPos[kept])
	if err != nil {
		return res, err
	}
	keptSet := map[uuid.UUID]bool{}
	for _, k := range candidates {
		if !si.emails[k.Email] && (k.OID == "" || !si.oids[k.OID]) {
			res.KeptIDs = append(res.KeptIDs, k.ID)
			keptSet[k.ID] = true
		}
	}
	res.KeptUsers = len(res.KeptIDs)

	// UUID remap: source tenant → target; row ids that exist in another tenant (or are a kept user) → new ids
	remap := map[string][]byte{}
	if a.manifest.Tenant.ID != target.ID {
		remap[a.manifest.Tenant.ID.String()] = []byte(target.ID.String())
	}
	for tn, ids := range si.ids {
		for chunk := range slices.Chunk(ids, 5000) {
			rows, _ := d.Sys.Query(ctx, `SELECT id FROM `+pgx.Identifier{tn}.Sanitize()+` WHERE id = ANY($1) AND tenant_id <> $2`, chunk, target.ID)
			taken, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
			if err != nil {
				return res, err
			}
			for _, id := range taken {
				remap[id.String()] = []byte(uuid.NewString())
			}
		}
		if tn == "users" {
			for _, id := range ids {
				if keptSet[id] {
					remap[id.String()] = []byte(uuid.NewString())
				}
			}
		}
	}
	res.Remapped = len(remap)
	if _, ok := remap[a.manifest.Tenant.ID.String()]; ok {
		res.Remapped--
	}
	for i, id := range res.NewUserIDs {
		if v, ok := remap[id.String()]; ok {
			res.NewUserIDs[i] = uuid.MustParse(string(v))
		}
	}
	remapUUIDs := func(b []byte) []byte {
		if len(remap) == 0 {
			return b
		}
		return uuidRe.ReplaceAllFunc(b, func(m []byte) []byte {
			if v, ok := remap[string(m)]; ok {
				return v
			}
			return m
		})
	}

	// Old media of the target (listed before anything new is written); kept users' photos stay
	prefix := target.ID.String() + "/"
	var oldMedia []string
	if l, ok := st.(storage.Lister); ok {
		for _, dir := range []string{"photos/", "uploads/"} {
			objs, err := l.List(ctx, prefix+dir)
			if err != nil {
				return res, err
			}
			for _, o := range objs {
				keep := false
				for id := range keptSet {
					keep = keep || strings.HasPrefix(o.Key, prefix+"photos/"+id.String())
				}
				if !keep {
					oldMedia = append(oldMedia, o.Key)
				}
			}
		}
	}

	// New media under fresh keys (photos keep their owner prefix, see api.photoAllowed)
	keyMap := map[string]string{}
	var written []string
	cleanup := func() {
		for _, k := range written {
			_ = st.Delete(context.WithoutCancel(ctx), k)
		}
	}
	versions := map[string]string{} // photo base → new version suffix (photo, original and crop share it)
	for _, f := range a.media {
		rel := string(remapUUIDs([]byte(strings.TrimPrefix(f.Name, "media/"))))
		var newRel string
		if name, ok := strings.CutPrefix(rel, "photos/"); ok {
			m := photoNameRe.FindStringSubmatch(name)
			base := m[1] + m[2]
			v, ok := versions[base]
			if !ok {
				v = uuid.NewString()[:8]
				versions[base] = v
			}
			newRel = "photos/" + m[1] + "-" + v + m[3]
		} else {
			newRel = "uploads/" + uuid.NewString() + ".jpg"
		}
		data, err := readEntry(f, lim.MaxMediaBytes)
		if err != nil {
			cleanup()
			return res, err
		}
		ct := "image/jpeg"
		if strings.HasSuffix(newRel, ".json") {
			ct = "application/json"
		}
		if err := st.Put(ctx, prefix+newRel, data, ct); err != nil {
			cleanup()
			return res, err
		}
		written = append(written, prefix+newRel)
		keyMap[prefix+rel] = prefix + newRel
	}
	res.Media = len(written)
	kre := keyRe(target.ID)
	transform := func(line []byte) []byte {
		line = remapUUIDs(line)
		if len(keyMap) == 0 {
			return line
		}
		return kre.ReplaceAllFunc(line, func(m []byte) []byte {
			if v, ok := keyMap[string(m)]; ok {
				return []byte(v)
			}
			return m
		})
	}

	err = d.InSys(ctx, func(tx pgx.Tx) error {
		return a.replace(ctx, tx, target, res.KeptIDs, transform, &res)
	})
	if err != nil {
		cleanup()
		return res, err
	}
	for _, k := range oldMedia {
		if err := st.Delete(context.WithoutCancel(ctx), k); err != nil {
			slog.Warn("tenant import: old media not deleted", "key", k, "err", err)
		}
	}
	return res, nil
}

func readEntry(f *zip.File, max int64) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, Error{Code: "bad_archive", Detail: err.Error()}
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, max+1))
	if err != nil {
		return nil, Error{Code: "bad_archive", Detail: f.Name + ": " + err.Error()}
	}
	if int64(len(data)) > max {
		return nil, errf("entry_too_large", "%q", f.Name)
	}
	return data, nil
}

// replace runs inside the import transaction: delete the target's data, insert the archive's rows, apply
// tenant.json, demote imported super admins, check the plan.
func (a *archive) replace(ctx context.Context, tx pgx.Tx, target store.Tenant, keptIDs []uuid.UUID, transform func([]byte) []byte, res *Result) error {
	var edition string
	if err := tx.QueryRow(ctx, `SELECT edition FROM tenants WHERE id=$1 FOR UPDATE`, target.ID).Scan(&edition); err != nil {
		return err
	}
	if edition != a.manifest.Tenant.Edition {
		return errf("edition_mismatch", "%s → %s", a.manifest.Tenant.Edition, edition)
	}
	if keptIDs == nil {
		keptIDs = []uuid.UUID{}
	}
	old, err := deleteTenantRows(ctx, tx, target, keptIDs)
	if err != nil {
		return err
	}
	res.OldUserIDs = old

	for _, tb := range tables {
		cols, err := a.insertColumns(ctx, tx, tb)
		if err != nil {
			return err
		}
		n, err := a.insertRows(ctx, tx, tb, cols, transform)
		if err != nil {
			return fmt.Errorf("import %s: %w", tb.name, err)
		}
		res.Counts[tb.name] = n
		if len(tb.deferCols) > 0 {
			if err := a.applyDeferred(ctx, tx, tb, target, transform); err != nil {
				return fmt.Errorf("import %s: %w", tb.name, err)
			}
		}
	}

	// TOTP secrets the target can't decrypt (other ENCRYPTION_KEY): TOTP off, password stays
	if err := a.dropUnreadableTOTP(ctx, tx, target); err != nil {
		return err
	}

	// Super admin rights are installation config (SUPER_ADMIN_EMAILS), never imported: an archive must not
	// grant platform rights on the target installation. Listed emails get the role back at their next login.
	if _, err := tx.Exec(ctx, `UPDATE users SET role=$3 WHERE tenant_id=$1 AND role=$4 AND NOT (id = ANY($2))`,
		target.ID, keptIDs, store.RoleTenantAdmin, store.RoleSuperAdmin); err != nil {
		return err
	}

	// tenant.json: replace the transferable settings keys (absent in the archive = default)
	sub := map[string]json.RawMessage{}
	for _, k := range transferSettings {
		if v, ok := a.tenant.Settings[k]; ok {
			sub[k] = v
		}
	}
	subJSON, _ := json.Marshal(sub)
	if _, err := tx.Exec(ctx, `UPDATE tenants SET settings = (settings - $2::text[]) || $3::jsonb, special_hash=$4,
		special_generated_at=$5 WHERE id=$1`, target.ID, transferSettings, subJSON, a.tenant.SpecialHash, a.tenant.SpecialGeneratedAt); err != nil {
		return err
	}
	return checkPlan(ctx, tx, target)
}

// checkPlan: the imported people must fit the target's plan (plans.Effective); otherwise the import is
// rolled back with a plan_limit error – raise the plan first.
func checkPlan(ctx context.Context, tx pgx.Tx, target store.Tenant) error {
	lim := plans.Effective(target)
	u, err := store.CountPlanUsage(ctx, tx, target.ID)
	if err != nil {
		return err
	}
	for _, c := range []struct {
		name string
		max  *int
		used int
	}{
		{plans.LimitObjects, lim.Objects, u.Objects},
		{plans.LimitPlayers, lim.Players, u.Players},
		{plans.LimitModerators, lim.Moderators, u.Moderators},
		{plans.LimitAdmins, lim.Admins, u.Admins},
	} {
		if c.max != nil && c.used > *c.max {
			return plans.LimitError{Limit: c.name, Max: *c.max}
		}
	}
	return nil
}

// insertColumns: columns present in the archive's rows AND in the target table (exports of other app versions:
// unknown columns are dropped, missing ones get their default), minus skipped/deferred columns.
func (a *archive) insertColumns(ctx context.Context, tx pgx.Tx, tb table) ([]string, error) {
	rows, _ := tx.Query(ctx, `SELECT column_name::text FROM information_schema.columns WHERE table_schema = current_schema()
		AND table_name = $1`, tb.name)
	existing, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	var cols []string
	for _, c := range a.firstRow[tb.name] {
		if slices.Contains(existing, c) && !slices.Contains(tb.skipCols, c) && !slices.Contains(tb.deferCols, c) {
			cols = append(cols, c)
		}
	}
	slices.Sort(cols)
	return cols, nil
}

const batchRows, batchBytes = 1000, 4 << 20

// batches feeds the transformed rows of a table to fn as JSON arrays.
func (a *archive) batches(name string, transform func([]byte) []byte, fn func(arr []byte, n int) error) (int, error) {
	var buf bytes.Buffer
	n, total := 0, 0
	flush := func() error {
		if n == 0 {
			return nil
		}
		buf.WriteByte(']')
		err := fn(buf.Bytes(), n)
		buf.Reset()
		total += n
		n = 0
		return err
	}
	err := a.scan(name, func(line []byte) error {
		if n == 0 {
			buf.WriteByte('[')
		} else {
			buf.WriteByte(',')
		}
		buf.Write(transform(line))
		n++
		if n >= batchRows || buf.Len() >= batchBytes {
			return flush()
		}
		return nil
	})
	if err != nil {
		return total, err
	}
	err = flush()
	return total, err
}

func (a *archive) insertRows(ctx context.Context, tx pgx.Tx, tb table, cols []string, transform func([]byte) []byte) (int, error) {
	if len(cols) == 0 {
		return 0, nil
	}
	ident := pgx.Identifier{tb.name}.Sanitize()
	quoted := make([]string, len(cols))
	for i, c := range cols {
		quoted[i] = pgx.Identifier{c}.Sanitize()
	}
	list := strings.Join(quoted, ", ")
	sql := `INSERT INTO ` + ident + ` (` + list + `) SELECT ` + list + ` FROM jsonb_populate_recordset(NULL::` + ident + `, $1::jsonb) ` + tb.conflict
	return a.batches(tb.name, transform, func(arr []byte, _ int) error {
		_, err := tx.Exec(ctx, sql, string(arr))
		return err
	})
}

// applyDeferred sets self-referencing columns (users.manager_id) once all rows exist.
func (a *archive) applyDeferred(ctx context.Context, tx pgx.Tx, tb table, target store.Tenant, transform func([]byte) []byte) error {
	ident := pgx.Identifier{tb.name}.Sanitize()
	for _, c := range tb.deferCols {
		if !slices.Contains(a.firstRow[tb.name], c) {
			continue
		}
		col := pgx.Identifier{c}.Sanitize()
		sql := `UPDATE ` + ident + ` t SET ` + col + ` = x.` + col + ` FROM jsonb_populate_recordset(NULL::` + ident + `, $1::jsonb) x
			WHERE t.id = x.id AND t.tenant_id = $2 AND x.` + col + ` IS NOT NULL`
		if _, err := a.batches(tb.name, transform, func(arr []byte, _ int) error {
			_, err := tx.Exec(ctx, sql, string(arr), target.ID)
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

// dropUnreadableTOTP clears imported TOTP secrets that Limits.CanDecrypt rejects (or all without CanDecrypt).
func (a *archive) dropUnreadableTOTP(ctx context.Context, tx pgx.Tx, target store.Tenant) error {
	rows, _ := tx.Query(ctx, `SELECT c.user_id, c.totp_secret_enc FROM local_credentials c JOIN users u ON u.id = c.user_id
		WHERE u.tenant_id = $1 AND c.totp_secret_enc IS NOT NULL`, target.ID)
	type sec struct {
		ID  uuid.UUID
		Enc string
	}
	secs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[sec])
	if err != nil {
		return err
	}
	var drop []uuid.UUID
	for _, x := range secs {
		if a.lim.CanDecrypt == nil || !a.lim.CanDecrypt(x.Enc) {
			drop = append(drop, x.ID)
		}
	}
	if len(drop) == 0 {
		return nil
	}
	_, err = tx.Exec(ctx, `UPDATE local_credentials SET totp_secret_enc = NULL, totp_enabled = false WHERE user_id = ANY($1)`, drop)
	return err
}

// deleteTenantRows deletes the target's rows of all exported tables (reverse insert order; rows of kept users stay)
// and returns the deleted users.
func deleteTenantRows(ctx context.Context, tx pgx.Tx, target store.Tenant, keptIDs []uuid.UUID) ([]uuid.UUID, error) {
	rows, _ := tx.Query(ctx, `SELECT id FROM users WHERE tenant_id=$1 AND NOT (id = ANY($2))`, target.ID, keptIDs)
	old, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, err
	}
	for i := len(tables) - 1; i >= 0; i-- {
		tb := tables[i]
		if tb.exportSQL != "" {
			continue // no tenant_id: removed by ON DELETE CASCADE with the target's users
		}
		q := `DELETE FROM ` + pgx.Identifier{tb.name}.Sanitize() + ` WHERE tenant_id = $1`
		args := []any{target.ID}
		if tb.keepCol != "" {
			q += ` AND NOT (` + pgx.Identifier{tb.keepCol}.Sanitize() + ` = ANY($2))`
			args = append(args, keptIDs)
		}
		if _, err := tx.Exec(ctx, q, args...); err != nil {
			return nil, fmt.Errorf("delete %s: %w", tb.name, err)
		}
	}
	return old, nil
}

// Wipe deletes all people and game data of target – everything an import would replace – and its photos and
// question images; super admin accounts stay (like an import's kept users). Used by the nightly demo tenant reset
// before the demo data is generated again. Result.OldUserIDs/KeptIDs as for Import.
func Wipe(ctx context.Context, d *db.DB, st storage.Store, target store.Tenant) (Result, error) {
	res := Result{Counts: map[string]int{}}
	rows, _ := d.Sys.Query(ctx, `SELECT id FROM users WHERE tenant_id=$1 AND role=$2`, target.ID, store.RoleSuperAdmin)
	kept, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return res, err
	}
	if kept == nil {
		kept = []uuid.UUID{}
	}
	res.KeptIDs, res.KeptUsers = kept, len(kept)
	err = d.InSys(ctx, func(tx pgx.Tx) error {
		var err error
		res.OldUserIDs, err = deleteTenantRows(ctx, tx, target, kept)
		return err
	})
	if err != nil {
		return res, err
	}
	l, ok := st.(storage.Lister)
	if !ok {
		return res, nil
	}
	prefix := target.ID.String() + "/"
	for _, dir := range []string{"photos/", "uploads/"} {
		objs, err := l.List(ctx, prefix+dir)
		if err != nil {
			return res, err
		}
		for _, o := range objs {
			keep := false
			for _, id := range kept {
				keep = keep || strings.HasPrefix(o.Key, prefix+"photos/"+id.String())
			}
			if !keep {
				_ = st.Delete(context.WithoutCancel(ctx), o.Key)
			}
		}
	}
	return res, nil
}

// ReadManifest validates the archive at path and returns its manifest (no data is touched).
func ReadManifest(path string) (Manifest, error) {
	a, err := openArchive(path, DefaultLimits)
	if err != nil {
		return Manifest{}, err
	}
	defer a.zr.Close()
	return a.manifest, nil
}
