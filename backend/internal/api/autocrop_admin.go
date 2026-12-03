package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// Admin page "Auto-Zuschnitt" (tenant_admin+, ?tenant= for super admins; company and family editions):
//   GET  /api/admin/autocrop                 → {params, defaults, ranges, photos: [{kind, id, name, photo, state, hasOriginal}]}
//   GET  /api/admin/autocrop/face/{kind}/{id} → {width, height, face: {x, y, w, h, eyeX, eyeY} | null} (cached detection)
//   PUT  /api/admin/autocrop                 {faceShare, eyeLine, maxPad} → tenant default geometry (TenantSettings.AutoCrop)
//   POST /api/admin/autocrop/apply           {targets: [{kind, id}], params?} → auto crop of the selected photos
// kind: "user" (company tenants: the users' own photos, never an admin override photo) | "person" (family tenants:
// the persons' photos, also those of persons with a login). The original image comes from the existing
// /api/admin/users/{id}/photo/original and /api/admin/family/persons/{id}/photo/original endpoints.

// AutoCropApplyMax: photos per apply request (each one is decoded, rendered and stored).
const AutoCropApplyMax = 20

const (
	cropKindUser   = "user"
	cropKindPerson = "person"
)

type autoCropPhoto struct {
	Kind        string    `json:"kind"`
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Photo       string    `json:"photo"`
	State       string    `json:"state"`
	HasOriginal bool      `json:"hasOriginal"`
}

func (s *Server) adminGetAutoCrop(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	family := t.IsFamily()
	kind := cropKindUser
	if family {
		kind = cropKindPerson
	}
	photos := []autoCropPhoto{}
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		rows, err := store.CropPhotos(r.Context(), tx, family)
		if err != nil {
			return err
		}
		names := map[uuid.UUID]string{}
		if family {
			persons, err := store.ListFamilyPersons(r.Context(), tx)
			if err != nil {
				return err
			}
			for _, p := range persons {
				names[p.ID] = p.DisplayName()
			}
		}
		for _, c := range rows {
			name := c.Name
			if family {
				name = names[c.ID]
			}
			state := ""
			if c.State != nil {
				state = *c.State
			}
			// hasOriginal: checking the sidecar of every photo would cost one storage request each (S3) – the face
			// endpoint reports no_original for the few photos without one
			photos = append(photos, autoCropPhoto{Kind: kind, ID: c.ID, Name: name, Photo: c.PhotoKey, State: state, HasOriginal: true})
		}
		return nil
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	sort.SliceStable(photos, func(i, j int) bool {
		a, b := strings.ToLower(photos[i].Name), strings.ToLower(photos[j].Name)
		if a != b {
			return a < b
		}
		return photos[i].ID.String() < photos[j].ID.String()
	})
	writeJSON(w, 200, map[string]any{"params": t.Settings.AutoCropParams(), "defaults": storage.DefaultAutoCrop,
		"ranges": storage.AutoCropRanges, "photos": photos})
}

func (s *Server) adminPutAutoCrop(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	var in storage.AutoCropParams
	if err := decode(r, &in); err != nil || !in.Valid() {
		writeErr(w, 400, "bad_params")
		return
	}
	if err := store.SetTenantSettingsKeys(r.Context(), s.DB.Sys, t.ID, map[string]any{"autoCrop": in}); err != nil {
		s.fail(w, r, err)
		return
	}
	s.invalidateTenant(t.ID)
	slog.InfoContext(r.Context(), "audit: auto crop defaults", "tenant", t.ID.String(), "by", principal(r).UserID,
		"faceShare", in.FaceShare, "eyeLine", in.EyeLine, "maxPad", in.MaxPad)
	writeJSON(w, 200, map[string]any{"params": in})
}

// autoCropTarget resolves {kind, id} of the admin page to its photo (kind must match the tenant's edition).
func (s *Server) autoCropTarget(ctx context.Context, t store.Tenant, kind string, id uuid.UUID) (photoTarget, error) {
	switch {
	case kind == cropKindUser && !t.IsFamily():
		var u store.User
		if err := s.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
			var err error
			u, err = store.GetUser(ctx, tx, id)
			return err
		}); err != nil {
			return photoTarget{}, err
		}
		if u.DeletedAt != nil {
			return photoTarget{}, store.ErrNotFound
		}
		return s.userPhotoTarget(t, u), nil
	case kind == cropKindPerson && t.IsFamily():
		var p store.FamilyPerson
		if err := s.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
			var err error
			p, err = store.GetFamilyPerson(ctx, tx, id)
			return err
		}); err != nil {
			return photoTarget{}, err
		}
		tg := photoTarget{tenantID: t.ID, owner: id, key: p.PhotoKey}
		if p.UserID != nil {
			tg.owner = *p.UserID
		}
		tg.set = func(ctx context.Context, key string) (*string, error) {
			var old *string
			err := s.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
				cur, err := store.GetFamilyPerson(ctx, tx, id)
				if err != nil {
					return err
				}
				old = cur.PhotoKey
				return store.SetFamilyPersonPhoto(ctx, tx, id, &key)
			})
			return old, err
		}
		tg.after = func() {
			s.invalidatePhotoCache(tg.owner)
			s.Engine.InvalidateDirectory(t.ID)
		}
		return tg, nil
	}
	return photoTarget{}, errStatus(400, "bad_kind")
}

func (s *Server) adminAutoCropFace(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	tg, err := s.autoCropTarget(r.Context(), t, chi.URLParam(r, "kind"), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	orig, m, ok := s.loadOriginal(w, r, tg)
	if !ok {
		return
	}
	pf, err := s.Engine.PhotoFaceOf(r.Context(), t.ID, *tg.key, orig, m.Width, m.Height)
	if errors.Is(err, game.ErrFaceUnavailable) {
		writeErr(w, http.StatusServiceUnavailable, "face_unavailable")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, pf)
}

type autoCropRef struct {
	Kind string    `json:"kind"`
	ID   uuid.UUID `json:"id"`
}

type autoCropResult struct {
	Kind   string    `json:"kind"`
	ID     uuid.UUID `json:"id"`
	Status string    `json:"status"` // cropped | unchanged | noface | no_original | error
	Photo  string    `json:"photo"`  // new or current photo key ("" without photo)
}

func (s *Server) adminApplyAutoCrop(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	var in struct {
		Targets []autoCropRef           `json:"targets"`
		Params  *storage.AutoCropParams `json:"params"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	if len(in.Targets) > AutoCropApplyMax {
		writeErr(w, 400, "too_many")
		return
	}
	params := t.Settings.AutoCropParams()
	if in.Params != nil {
		if !in.Params.Valid() {
			writeErr(w, 400, "bad_params")
			return
		}
		params = *in.Params
	}
	results := make([]autoCropResult, 0, len(in.Targets))
	cropped := 0
	for _, ref := range in.Targets {
		res := s.applyAutoCropTo(r, t, ref, params)
		if res.Status == "cropped" {
			cropped++
		}
		results = append(results, res)
	}
	slog.InfoContext(r.Context(), "audit: auto crop applied", "tenant", t.ID.String(), "by", principal(r).UserID,
		"count", len(in.Targets), "cropped", cropped, "faceShare", params.FaceShare, "eyeLine", params.EyeLine, "maxPad", params.MaxPad)
	writeJSON(w, 200, map[string]any{"results": results})
}

// applyAutoCropTo crops one photo around its (cached) main face with params – like a re-crop (new versioned key,
// old files deleted) but with crop state auto, also for photos a person cropped by hand (the admin selected them).
func (s *Server) applyAutoCropTo(r *http.Request, t store.Tenant, ref autoCropRef, params storage.AutoCropParams) autoCropResult {
	ctx := r.Context()
	res := autoCropResult{Kind: ref.Kind, ID: ref.ID, Status: "error"}
	fail := func(err error) autoCropResult {
		slog.WarnContext(ctx, "auto crop apply", "kind", ref.Kind, "subject", ref.ID, "err", err)
		return res
	}
	tg, err := s.autoCropTarget(ctx, t, ref.Kind, ref.ID)
	if err != nil {
		return fail(err)
	}
	if tg.key == nil {
		res.Status = "no_original"
		return res
	}
	res.Photo = *tg.key
	orig, m, err := storage.LoadOriginal(ctx, s.Storage, *tg.key)
	if errors.Is(err, storage.ErrNoOriginal) {
		res.Status = "no_original"
		return res
	}
	if err != nil {
		return fail(err)
	}
	pf, err := s.Engine.PhotoFaceOf(ctx, t.ID, *tg.key, orig, m.Width, m.Height)
	if err != nil {
		return fail(err)
	}
	if pf.Face == nil {
		res.Status = "noface"
		return res
	}
	crop := storage.AutoCropWith(m.Width, m.Height, *pf.Face, params)
	if crop == m.Crop {
		// already the auto crop: only the state (a manual crop that equals it counts as auto from now on)
		if err := s.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
			return store.SetPhotoCrop(ctx, tx, t.ID, *tg.key, store.CropAuto, nil)
		}); err != nil {
			return fail(err)
		}
		res.Status = "unchanged"
		return res
	}
	sq, meta, err := storage.Recrop(orig, crop)
	if err != nil {
		return fail(err)
	}
	key := storage.VersionedPhotoKey(t.ID, tg.owner)
	if err := storage.PutPhoto(ctx, s.Storage, key, storage.PreparedPhoto{Original: orig, Square: sq, Meta: meta}, true); err != nil {
		return fail(err)
	}
	old, err := tg.set(ctx, key)
	if err != nil {
		_ = storage.DeletePhoto(ctx, s.Storage, key)
		return fail(err)
	}
	s.deleteOldPhoto(ctx, t.ID, old, key)
	s.photoStored(ctx, t.ID, key, tg.key, store.CropAuto) // keeps the imported source hash and the face cache
	if err := s.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error { return store.SetPhotoFace(ctx, tx, t.ID, key, pf) }); err != nil {
		slog.WarnContext(ctx, "photo face cache", "key", key, "err", err)
	}
	if tg.after != nil {
		tg.after()
	}
	res.Status, res.Photo = "cropped", key
	return res
}
