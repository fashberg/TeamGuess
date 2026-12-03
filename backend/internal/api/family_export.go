package api

import (
	"archive/zip"
	"bufio"
	"context"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/storage"
)

// GEDCOM export of the family tree (family edition, family.WriteGEDCOM) as a ZIP archive (GEDZIP style):
// "<tenant>-stammbaum-YYYY-MM-DD.ged" at the root plus "media/I<xref>.jpg" with the persons' (cropped) photos,
// referenced from the GEDCOM file as OBJE/FILE.
//
// Every user exports exactly what they see: the persons of their visibility filter (their range "Reichweite",
// the same set as GET /api/family/persons and /api/family/tree), private fields – the photo included – removed like
// in personJSON (canSeePrivate), the relations among those persons. Staff export the whole family only in admin
// mode (the visibility filter is off for admins there, see famview.For); without admin mode they export like
// players. Never exported: emails, logins, photo originals, internal ids (only the stable xref derived from the
// person id), pets.
//
// The archive is streamed: the tenant transaction only collects the graph and the photo keys; afterwards the photos
// are copied one by one from the storage into the response (missing or non-JPEG files are skipped), and the GEDCOM
// file comes last so that it references exactly the photos in the archive.
//
// Demo tenants: allowed for everybody, guests included – the export is read-only, contains only the seeded fictional
// family the guest sees anyway, and the per-user rate limit applies (no demo guard rule).

// familyExportsPerHour: GEDCOM exports per user and hour.
const familyExportsPerHour = 10

// familyExportGEDCOM: GET /api/family/export.zip – ZIP archive (GEDCOM 5.5.1 file + photos) as attachment.
func (s *Server) familyExportGEDCOM(w http.ResponseWriter, r *http.Request) {
	t, ok := s.familyTenant(w, r, false)
	if !ok {
		return
	}
	p := principal(r)
	if s.limit(r.Context(), "family:gedcom:"+p.UserID.String(), familyExportsPerHour, time.Hour) {
		w.Header().Set("Retry-After", "3600")
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	now := time.Now().In(t.Location())
	base := t.Slug + "-stammbaum-" + now.Format("2006-01-02")
	var g *family.Graph
	var photos map[uuid.UUID]string
	submitter := ""
	if !s.withFamily(w, r, false, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		g, photos = c.exportGraph()
		submitter = c.exportSubmitter()
		return nil
	}) {
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+base+`.zip"`)
	w.Header().Set("Cache-Control", "no-store")
	zw := zip.NewWriter(w)
	media := s.zipPhotos(r.Context(), zw, t.ID, photos, now)
	fw, err := zw.CreateHeader(&zip.FileHeader{Name: base + ".ged", Method: zip.Deflate, Modified: now})
	n := 0
	if err == nil {
		n, err = family.WriteGEDCOM(fw, g, family.GEDCOMHeader{Submitter: submitter, FileName: base + ".ged", Lang: langOf(r), Date: now, Media: media})
	}
	if err == nil {
		err = zw.Close()
	}
	if err != nil { // headers are sent already: the download breaks off
		slog.WarnContext(r.Context(), "family GEDCOM export failed", "err", err)
		return
	}
	slog.InfoContext(r.Context(), "audit: family exported as GEDCOM", "tenant", t.Slug, "by", p.UserID, "persons", n, "photos", len(media))
}

// zipPhotos copies the photos (person id → storage key) into the archive as media/I<xref>.jpg, sorted by path;
// returns person id → archive path of the photos actually written. Keys outside the tenant, missing files and
// files that are no JPEG are skipped.
func (s *Server) zipPhotos(ctx context.Context, zw *zip.Writer, tenantID uuid.UUID, photos map[uuid.UUID]string, now time.Time) map[uuid.UUID]string {
	ids := make([]uuid.UUID, 0, len(photos))
	for id := range photos {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return family.GEDCOMMediaPath(ids[i]) < family.GEDCOMMediaPath(ids[j]) })
	out := map[uuid.UUID]string{}
	for _, id := range ids {
		key := photos[id]
		if !strings.HasPrefix(key, tenantID.String()+"/") || !strings.HasSuffix(key, ".jpg") || strings.Contains(key, "..") || storage.IsPhotoSidecar(key) {
			continue
		}
		if err := ctx.Err(); err != nil {
			break // client gone
		}
		rc, _, _, err := s.Storage.Get(ctx, key)
		if err != nil {
			continue // missing file: the person is exported without photo
		}
		br := bufio.NewReader(rc)
		if magic, err := br.Peek(3); err != nil || magic[0] != 0xFF || magic[1] != 0xD8 || magic[2] != 0xFF {
			rc.Close()
			continue
		}
		path := family.GEDCOMMediaPath(id)
		fw, err := zw.CreateHeader(&zip.FileHeader{Name: path, Method: zip.Store, Modified: now}) // JPEG: no recompression
		if err == nil {
			_, err = io.Copy(fw, br)
		}
		rc.Close()
		if err != nil {
			slog.WarnContext(ctx, "family GEDCOM export: photo not copied", "err", err)
			break // the response is broken; the GEDCOM file still lists only the photos written so far
		}
		out[id] = path
	}
	return out
}

// exportGraph: a graph of the persons the viewer sees (pets included – the writer skips them), private fields
// removed where the viewer may not see them, and the relations among those persons; plus the storage keys of the
// (cropped) photos the viewer may see (person id → key; no pets).
func (c *famCtx) exportGraph() (*family.Graph, map[uuid.UUID]string) {
	var persons []family.Person
	photos := map[uuid.UUID]string{}
	seen := map[uuid.UUID]bool{}
	for id, p := range c.g.Persons {
		if !c.sees(id) {
			continue
		}
		cp := *p
		if !c.canSeePrivate(p) {
			cp = cp.WithoutPrivate() // clears a private photo as well
		}
		if c.isMe(id) { // the own death date is never shown (deathDateFor)
			cp.Death = nil
		}
		if cp.PhotoKey != "" && !cp.IsPet() {
			photos[id] = cp.PhotoKey
		}
		cp.PhotoKey, cp.UserID, cp.CreatedBy = "", nil, nil
		persons = append(persons, cp)
		seen[id] = true
	}
	var rels []family.Relation
	for _, rel := range c.g.Relations() {
		if seen[rel.A] && seen[rel.B] {
			rels = append(rels, rel)
		}
	}
	return family.New(persons, rels), photos
}

// exportSubmitter: the exporting user's name for the GEDCOM header (own person's display name, else the account's).
func (c *famCtx) exportSubmitter() string {
	if c.me != nil {
		if n := strings.TrimSpace(c.me.DisplayName()); n != "" {
			return n
		}
	}
	return strings.TrimSpace(c.user.DisplayName)
}
