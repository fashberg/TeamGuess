package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/jobs"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// Re-cropping profile photos: uploads keep the original (storage.PutPhoto) next to the square photo, so the person
// (own photo), admins/moderators (manual-tenant user photos) and everyone allowed to change a family person's photo
// (canPhoto) can zoom/move the crop again later:
//   GET …/photo/crop     → {crop: {x, y, size}, width, height} (404 no_original for photos without original)
//   GET …/photo/original → the original JPEG (never via the media proxy)
//   PUT …/photo/crop     {x, y, size} → re-renders the square under a new versioned key (caches refresh)
//   GET …/photo/autocrop → the crop around the detected face ("Auto" button)

// photoTarget: the photo being cropped and how to replace its key.
type photoTarget struct {
	tenantID uuid.UUID
	owner    uuid.UUID // key owner (user or family person id)
	key      *string   // current photo key
	// set stores the new key and returns the previous one (deleted afterwards)
	set   func(ctx context.Context, key string) (*string, error)
	after func() // cache invalidation after a successful change
}

type photoResolver func(w http.ResponseWriter, r *http.Request) (photoTarget, bool)

// photoOriginalHandler / photoCropHandler / photoRecropHandler bind a resolver (own, admin user, family person).
func (s *Server) photoOriginalHandler(res photoResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tg, ok := res(w, r)
		if !ok {
			return
		}
		orig, _, ok := s.loadOriginal(w, r, tg)
		if !ok {
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Content-Length", strconv.Itoa(len(orig)))
		w.Header().Set("Cache-Control", "private, no-store")
		_, _ = w.Write(orig)
	}
}

func (s *Server) photoCropHandler(res photoResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tg, ok := res(w, r)
		if !ok {
			return
		}
		_, m, ok := s.loadOriginal(w, r, tg)
		if !ok {
			return
		}
		// state: "" (not processed) | auto | noface | manual – tools re-cropping old photos skip manual crops
		var info store.PhotoCropInfo
		if err := s.DB.InTenant(r.Context(), tg.tenantID, func(tx pgx.Tx) error {
			var err error
			info, err = store.GetPhotoCrop(r.Context(), tx, *tg.key)
			return err
		}); err != nil {
			s.fail(w, r, err)
			return
		}
		writeJSON(w, 200, map[string]any{"crop": m.Crop, "width": m.Width, "height": m.Height, "state": info.State})
	}
}

func (s *Server) photoRecropHandler(res photoResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in storage.PhotoCrop
		if err := decode(r, &in); err != nil || in.Size <= 0 {
			writeErr(w, 400, "bad_crop")
			return
		}
		tg, ok := res(w, r)
		if !ok {
			return
		}
		orig, _, ok := s.loadOriginal(w, r, tg)
		if !ok {
			return
		}
		sq, m, err := storage.Recrop(orig, in)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		key := storage.VersionedPhotoKey(tg.tenantID, tg.owner)
		if err := storage.PutPhoto(r.Context(), s.Storage, key, storage.PreparedPhoto{Original: orig, Square: sq, Meta: m}, true); err != nil {
			s.fail(w, r, err)
			return
		}
		old, err := tg.set(r.Context(), key)
		if err != nil {
			_ = storage.DeletePhoto(r.Context(), s.Storage, key)
			s.fail(w, r, err)
			return
		}
		s.deleteOldPhoto(r.Context(), tg.tenantID, old, key)
		s.photoConfirmed(r.Context(), tg.tenantID, key, tg.key)
		if tg.after != nil {
			tg.after()
		}
		writeJSON(w, 200, map[string]any{"photo": key, "crop": m.Crop})
	}
}

// photoAutoCropHandler: GET …/photo/autocrop → the crop the automatic crop computes for the kept original
// ({crop, width, height, face}; centred square without detector/face) – the "Auto" button of the crop dialog.
func (s *Server) photoAutoCropHandler(res photoResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tg, ok := res(w, r)
		if !ok {
			return
		}
		orig, m, ok := s.loadOriginal(w, r, tg)
		if !ok {
			return
		}
		t, err := s.tenant(r.Context(), tg.tenantID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		crop, face, err := s.autoCropOf(r.Context(), t, *tg.key, orig, m.Width, m.Height)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		writeJSON(w, 200, map[string]any{"crop": crop, "width": m.Width, "height": m.Height, "face": face})
	}
}

// autoCropOf: the crop around the main face of an original (w×h) with the tenant's geometry
// (TenantSettings.AutoCropParams); the centred square without detector or face. key: the stored photo whose face
// detection is cached (photo_crops.face), "" for an upload that isn't stored yet.
func (s *Server) autoCropOf(ctx context.Context, t store.Tenant, key string, orig []byte, w, h int) (storage.PhotoCrop, bool, error) {
	pf, err := s.Engine.PhotoFaceOf(ctx, t.ID, key, orig, w, h)
	if err != nil && !errors.Is(err, game.ErrFaceUnavailable) {
		return storage.PhotoCrop{}, false, err
	}
	if err == nil && pf.Face != nil {
		return storage.AutoCropWith(w, h, *pf.Face, t.Settings.AutoCropParams()), true, nil
	}
	return storage.CenterCrop(w, h), false, nil
}

// photoConfirmed: a person chose/confirmed the crop of key (upload dialog, re-crop) → crop state manual (the auto
// crop never touches it; the imported source hash of prev is carried over so the Graph sync keeps it), and the photo
// is analysed right away (colours, Gesichts-Match) instead of at the next 5-minute slot.
func (s *Server) photoConfirmed(ctx context.Context, tenantID uuid.UUID, key string, prev *string) {
	s.photoStored(ctx, tenantID, key, prev, store.CropManual)
}

// applyAutoCrop: an upload without "crop" (MCP, scripts, older clients) is cropped around the main face by the server
// right away instead of the centred square; reports whether it did so (crop state auto: the recrop job may refine it).
func (s *Server) applyAutoCrop(r *http.Request, t store.Tenant, img *storage.PreparedPhoto) bool {
	if r.FormValue("crop") != "" {
		return false
	}
	crop, _, err := s.autoCropOf(r.Context(), t, "", img.Original, img.Meta.Width, img.Meta.Height)
	if err != nil {
		slog.WarnContext(r.Context(), "auto crop of upload", "err", err)
		return false
	}
	sq, meta, err := storage.Recrop(img.Original, crop)
	if err != nil {
		slog.WarnContext(r.Context(), "auto crop of upload", "err", err)
		return false
	}
	img.Square, img.Meta = sq, meta
	return true
}

// photoUploaded: crop state after an upload – auto when the server chose the crop, else confirmed by the person.
func (s *Server) photoUploaded(ctx context.Context, tenantID uuid.UUID, key string, auto bool) {
	if auto {
		s.photoStored(ctx, tenantID, key, nil, store.CropAuto)
		return
	}
	s.photoConfirmed(ctx, tenantID, key, nil)
}

// photoStored records the crop state of key (see photoConfirmed) and queues the photo analysis; a re-crop (prev set)
// also carries over the cached face detection of the (same) original.
func (s *Server) photoStored(ctx context.Context, tenantID uuid.UUID, key string, prev *string, state string) {
	if err := s.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		var hash *string
		if prev != nil {
			info, err := store.GetPhotoCrop(ctx, tx, *prev)
			if err != nil {
				return err
			}
			hash = info.SourceHash
		}
		if err := store.SetPhotoCrop(ctx, tx, tenantID, key, state, hash); err != nil {
			return err
		}
		if prev != nil {
			return store.CopyPhotoFace(ctx, tx, *prev, key)
		}
		return nil
	}); err != nil {
		slog.WarnContext(ctx, "photo crop state", "key", key, "err", err)
	}
	if s.Queue != nil {
		jobs.EnqueuePhotoTraits(ctx, s.Queue, tenantID)
	}
}

// suggestPhotoCrop: POST /api/photo/suggest-crop (multipart "file", like an upload) → the crop the automatic crop
// would choose, in pixels of the normalised original ({crop, width, height, face}); the client scales it to its image.
// Without the local detector (or no face found): the centred square.
func (s *Server) suggestPhotoCrop(w http.ResponseWriter, r *http.Request) {
	img, ok := readPhotoUpload(w, r)
	if !ok {
		return
	}
	m := img.Meta
	crop, face, err := s.autoCropOf(r.Context(), tenantFrom(r.Context()), "", img.Original, m.Width, m.Height)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"crop": crop, "width": m.Width, "height": m.Height, "face": face})
}

// loadOriginal reads the target's original; 404 no_photo / no_original otherwise (already responded).
func (s *Server) loadOriginal(w http.ResponseWriter, r *http.Request, tg photoTarget) ([]byte, storage.PhotoMeta, bool) {
	if tg.key == nil {
		writeErr(w, http.StatusNotFound, "no_photo")
		return nil, storage.PhotoMeta{}, false
	}
	orig, m, err := storage.LoadOriginal(r.Context(), s.Storage, *tg.key)
	if errors.Is(err, storage.ErrNoOriginal) {
		writeErr(w, http.StatusNotFound, "no_original")
		return nil, m, false
	}
	if err != nil {
		s.fail(w, r, err)
		return nil, m, false
	}
	return orig, m, true
}

// userPhotoTarget: a user's own photo (never the admin's override photo).
func (s *Server) userPhotoTarget(t store.Tenant, u store.User) photoTarget {
	return photoTarget{
		tenantID: t.ID, owner: u.ID, key: u.SourcePhotoKey(),
		set: func(ctx context.Context, key string) (*string, error) { return s.swapPhotoKey(ctx, t.ID, u.ID, &key) },
		after: func() {
			s.Engine.InvalidateDirectory(t.ID)
			s.invalidatePhotoCache(u.ID)
		},
	}
}

// myPhotoTarget: GET/PUT /api/me/photo/… – the own photo's crop, also for imported (Graph) photos once the auto crop
// has kept their original; uploading a new photo stays limited to manual tenants (putMyPhoto).
func (s *Server) myPhotoTarget(w http.ResponseWriter, r *http.Request) (photoTarget, bool) {
	p, t := principal(r), tenantFrom(r.Context())
	if t.Settings.Demo { // everyone else may adjust the crop of their photo, also an imported one (no new upload)
		writeErr(w, http.StatusForbidden, "photo_not_allowed")
		return photoTarget{}, false
	}
	var u store.User
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		u, e = store.GetUser(r.Context(), tx, p.UserID)
		return e
	}); err != nil {
		s.fail(w, r, err)
		return photoTarget{}, false
	}
	return s.userPhotoTarget(t, u), true
}

// adminUserPhotoTarget: /api/admin/users/{id}/photo/… (manual tenants, like the admin photo upload).
func (s *Server) adminUserPhotoTarget(w http.ResponseWriter, r *http.Request) (photoTarget, bool) {
	t, u, ok := s.adminManualUser(w, r)
	if !ok {
		return photoTarget{}, false
	}
	return s.userPhotoTarget(t, u), true
}

// adminAnyUserPhotoTarget: a user's own photo in any company tenant (also SSO-imported photos) – read-only use
// (the original for the admin page "Auto-Zuschnitt"); changing the crop stays with adminUserPhotoTarget.
func (s *Server) adminAnyUserPhotoTarget(w http.ResponseWriter, r *http.Request) (photoTarget, bool) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return photoTarget{}, false
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return photoTarget{}, false
	}
	var u store.User
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		u, e = store.GetUser(r.Context(), tx, id)
		return e
	}); err != nil {
		s.fail(w, r, err)
		return photoTarget{}, false
	}
	return s.userPhotoTarget(t, u), true
}

// familyPhotoTarget: /api/(admin/)family/persons/{id}/photo/… – permission as for uploading (canPhoto).
func (s *Server) familyPhotoTarget(admin bool) photoResolver {
	return func(w http.ResponseWriter, r *http.Request) (photoTarget, bool) {
		id, err := uuid.Parse(chi.URLParam(r, "id"))
		if err != nil {
			writeErr(w, 400, "bad_id")
			return photoTarget{}, false
		}
		t, ok := s.familyTenant(w, r, admin)
		if !ok {
			return photoTarget{}, false
		}
		tg := photoTarget{tenantID: t.ID}
		if !s.withFamily(w, r, admin, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
			p := c.person(id)
			if p == nil {
				return store.ErrNotFound
			}
			if !c.canPhoto(p) {
				return errStatus(403, "forbidden")
			}
			cur, err := store.GetFamilyPerson(ctx, tx, id)
			if err != nil {
				return err
			}
			tg.key, tg.owner = cur.PhotoKey, id
			if cur.UserID != nil {
				tg.owner = *cur.UserID
			}
			return nil
		}) {
			return tg, false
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
			s.afterFamilyWrite(r, familyWriteResult{changed: true})
		}
		return tg, true
	}
}
