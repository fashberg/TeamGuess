package game

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/photocolor"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// Gesichts-Match: a maintenance job analyzes the displayed (square-cropped) photo of every eligible person
// locally with an age/gender model (internal/face, wired in cmd/server as Engine.Face) and stores the coarse traits (age
// bracket, apparent gender + probability) in photo_traits. Nothing leaves the server.
//
//   - Mode: platform setting (GameSettings.FaceMatch, default local) overridden per tenant (TenantSettings.FaceMatch);
//     without the model/runtime on the server the effective mode is off (traits are kept, nothing new is computed).
//   - Batches: the scheduler enqueues one run per open tenant every 5 minutes; a run analyzes at most
//     PhotoTraitsBatch photos with a short pause between them, so existing photos are worked off in the background
//     and new/changed photos (upload, Graph sync, import, demo seed, re-crop → new key) are picked up within minutes.
//   - Cache: unchanged photo key + model → skipped without download; new key with the same bytes (sha256) → only the
//     key is updated; same bytes analyzed with the same model elsewhere in the tenant → copied.
//   - Off (platform or tenant): all traits of the affected tenants are deleted and gender prefills withdrawn.
//   - Family: a confident photo gender prefills persons whose gender is unset (store.ApplyPhotoGender).
//   - Colours: every run first computes the 4×4 colour grid (photo_colors, internal/photocolor) of new/changed
//     photos – no face model, so this runs regardless of the face match setting.

// face match modes
const (
	FaceOff   = "off"
	FaceLocal = "local"
)

// ValidFaceMode: allowed setting values ("" = inherit/default).
func ValidFaceMode(m string) bool { return m == "" || m == FaceOff || m == FaceLocal }

// PhotoTraitsBatch: photos analyzed per tenant and run (every 5 minutes; ~2 ms inference each, so a run takes seconds).
var PhotoTraitsBatch = 150

// PhotoTraitsPause between two analyses of a run (CPU throttling).
var PhotoTraitsPause = 50 * time.Millisecond

// ErrFaceUnavailable: the analyzer couldn't start (runtime/model broken) – the run stops without storing anything.
var ErrFaceUnavailable = errors.New("face analyzer unavailable")

// FaceAnalyzer: local photo analysis (adapter around internal/face in cmd/server; fake in tests).
type FaceAnalyzer interface {
	AnalyzeFace(ctx context.Context, img []byte) (store.PhotoTraits, error)
	// DetectFaces: faces in an image (pixels of that image) for the automatic crop.
	DetectFaces(ctx context.Context, img []byte) ([]storage.FaceBox, error)
	ModelID() string
}

// ConfiguredFaceMode: the configured mode – tenant override, else platform setting, else local (default).
func ConfiguredFaceMode(global GameSettings, t store.Tenant) string {
	if t.Settings.FaceMatch == FaceOff || t.Settings.FaceMatch == FaceLocal {
		return t.Settings.FaceMatch
	}
	if global.FaceMatch == FaceOff {
		return FaceOff
	}
	return FaceLocal
}

// FaceAvailable: model + runtime loaded on this server.
func (e *Engine) FaceAvailable() bool { return e.Face != nil }

// FaceMode: effective mode of a tenant (off without model/runtime).
func (e *Engine) FaceMode(ctx context.Context, t store.Tenant) string {
	if !e.FaceAvailable() {
		return FaceOff
	}
	return ConfiguredFaceMode(e.LoadGameSettings(ctx), t)
}

// TraitsReport: result of one run.
type TraitsReport struct {
	Analyzed, Cached, Touched, Stale, Failed int
	Colors, ColorsFailed                     int  // colour grids computed (regardless of the face setting)
	Cropped, NoFace, CropFailed              int  // automatic crops of imported photos
	Disabled                                 bool // mode off: traits deleted
}

// RunPhotoTraits processes one batch of a tenant's photos (see above).
func (e *Engine) RunPhotoTraits(ctx context.Context, tenantID uuid.UUID) (TraitsReport, error) {
	var rep TraitsReport
	t, err := store.GetTenant(ctx, e.DB.Sys, tenantID)
	if err != nil {
		return rep, err
	}
	// order: crop first (new keys), then colours and traits of the final squares
	if err := e.runAutoCrop(ctx, t, &rep); err != nil {
		return rep, err
	}
	if err := e.runPhotoColors(ctx, t, &rep); err != nil { // no face model involved → independent of the setting
		return rep, err
	}
	if ConfiguredFaceMode(e.LoadGameSettings(ctx), t) == FaceOff {
		rep.Disabled = true
		n, err := e.DisableFaceMatch(ctx, tenantID)
		rep.Stale = int(n)
		return rep, err
	}
	if !e.FaceAvailable() {
		return rep, nil // no model on this server: keep what exists, compute nothing
	}
	family := t.Edition == store.EditionFamily
	model := e.Face.ModelID()
	var subjects []store.TraitSubject
	if err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		n, err := store.DeleteStaleTraits(ctx, tx, family)
		if err != nil {
			return err
		}
		rep.Stale = int(n)
		subjects, err = store.TraitSubjects(ctx, tx, family)
		return err
	}); err != nil {
		return rep, err
	}
	changed := rep.Stale > 0
	for _, s := range subjects {
		if rep.Analyzed+rep.Failed >= PhotoTraitsBatch || ctx.Err() != nil {
			break
		}
		if s.OldKey != nil && *s.OldKey == s.PhotoKey && s.OldModel != nil && *s.OldModel == model {
			continue // unchanged photo, same model
		}
		img, err := e.loadPhoto(ctx, s.PhotoKey)
		if err != nil {
			slog.Warn("photo traits: load", "tenant", t.Slug, "subject", s.ID, "err", err)
			rep.Failed++
			continue
		}
		sum := sha256.Sum256(img)
		hash := hex.EncodeToString(sum[:])
		if s.OldHash != nil && *s.OldHash == hash && s.OldModel != nil && *s.OldModel == model {
			// re-import with identical bytes under a new key: keep the traits
			if err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error { return store.TouchTraitsKey(ctx, tx, s.ID, s.PhotoKey) }); err != nil {
				return rep, err
			}
			rep.Touched++
			continue
		}
		var traits store.PhotoTraits
		var cached bool
		if err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
			var e error
			traits, cached, e = store.TraitsByHash(ctx, tx, hash, model)
			return e
		}); err != nil {
			return rep, err
		}
		if cached {
			rep.Cached++
		} else {
			traits, err = e.Face.AnalyzeFace(ctx, img)
			if err != nil {
				if ctx.Err() != nil {
					return rep, ctx.Err()
				}
				if errors.Is(err, ErrFaceUnavailable) {
					slog.Warn("photo traits: analyzer unavailable", "tenant", t.Slug, "err", err)
					return rep, nil // no retry storm; the next slot tries again
				}
				// undecodable image etc.: store empty traits so the photo isn't retried every run
				slog.Warn("photo traits: analyze", "tenant", t.Slug, "subject", s.ID, "err", err)
				traits = store.PhotoTraits{}
			}
			rep.Analyzed++
		}
		traits = adjustTraits(traits, s.BirthDate, time.Now())
		if err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
			if err := store.SavePhotoTraits(ctx, tx, tenantID, s.ID, s.PhotoKey, hash, model, traits); err != nil {
				return err
			}
			if family {
				_, err := store.ApplyPhotoGender(ctx, tx, s.ID, traits.ConfidentGender())
				return err
			}
			return nil
		}); err != nil {
			return rep, err
		}
		changed = true
		if !cached && PhotoTraitsPause > 0 {
			select {
			case <-ctx.Done():
				return rep, ctx.Err()
			case <-time.After(PhotoTraitsPause):
			}
		}
	}
	if changed {
		e.InvalidateDirectory(tenantID)
	}
	return rep, nil
}

// AutoCropBatch: imported photos cropped per tenant and run (detection ~0.05 s + re-render each).
var AutoCropBatch = 150

// runAutoCrop crops imported photos without a crop state around the detected face (storage.AutoCropWith with the
// tenant's geometry, TenantSettings.AutoCropParams) and keeps the original next to the new square, so people can
// still adjust the crop. No face → centred square (state noface).
// Runs regardless of the Gesichts-Match setting (it only locates the face, nothing is estimated or stored about it);
// needs the local detector.
func (e *Engine) runAutoCrop(ctx context.Context, t store.Tenant, rep *TraitsReport) error {
	if e.Face == nil || e.Storage == nil {
		return nil
	}
	family := t.Edition == store.EditionFamily
	var subjects []store.CropSubject
	if err := e.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		if _, err := store.DeleteStaleCrops(ctx, tx); err != nil {
			return err
		}
		var err error
		subjects, err = store.CropSubjects(ctx, tx, family, AutoCropBatch)
		return err
	}); err != nil {
		return err
	}
	var old []string
	for _, s := range subjects {
		if ctx.Err() != nil {
			break
		}
		key, state, face, err := e.autoCropOne(ctx, t, s)
		if errors.Is(err, ErrFaceUnavailable) {
			slog.Warn("auto crop: detector unavailable", "tenant", t.Slug, "err", err)
			break // no retry storm; the next slot tries again
		}
		if err != nil {
			slog.Warn("auto crop", "tenant", t.Slug, "subject", s.ID, "err", err)
			rep.CropFailed++
			key, state = s.PhotoKey, store.CropNoFace // unreadable: keep the photo, don't retry every run
		}
		if err := e.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
			if err := store.SetPhotoCrop(ctx, tx, t.ID, key, state, s.SourceHash); err != nil {
				return err
			}
			if face != nil && key != s.PhotoKey {
				if err := store.SetPhotoFace(ctx, tx, t.ID, key, *face); err != nil {
					return err
				}
			}
			if key == s.PhotoKey {
				return nil
			}
			if family {
				return store.SetFamilyPersonPhoto(ctx, tx, s.ID, &key)
			}
			return store.SetPhotoKey(ctx, tx, s.ID, &key)
		}); err != nil {
			return err
		}
		if key != s.PhotoKey {
			old = append(old, s.PhotoKey)
		}
		if state == store.CropAuto {
			rep.Cropped++
		} else {
			rep.NoFace++
		}
	}
	if len(old) > 0 {
		var gone []string
		if err := e.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
			var err error
			gone, err = unreferencedPhotos(ctx, tx, t.ID, old)
			return err
		}); err != nil {
			return err
		}
		e.deletePhotos(ctx, gone)
		e.InvalidateDirectory(t.ID)
	}
	return nil
}

// RecropAuto recalculates up to AutoCropBatch auto-cropped photos (state auto, last checked before `before`) with
// the tenant's current auto crop geometry: a changed crop is rendered under a new key, an unchanged one only marked as
// checked. Manually chosen crops are never touched. Returns the photos re-cropped and whether more are left.
func (e *Engine) RecropAuto(ctx context.Context, tenantID uuid.UUID, before time.Time) (int, bool, error) {
	if e.Face == nil || e.Storage == nil {
		return 0, false, nil
	}
	t, err := store.GetTenant(ctx, e.DB.Sys, tenantID)
	if err != nil {
		return 0, false, err
	}
	family := t.Edition == store.EditionFamily
	params := t.Settings.AutoCropParams()
	var subjects []store.CropSubject
	if err := e.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		var err error
		subjects, err = store.AutoCropSubjects(ctx, tx, family, before, AutoCropBatch)
		return err
	}); err != nil {
		return 0, false, err
	}
	changed := 0
	var old []string
	for _, s := range subjects {
		if ctx.Err() != nil {
			return changed, true, ctx.Err()
		}
		key := s.PhotoKey
		var pf store.PhotoFace
		orig, meta, err := storage.LoadOriginal(ctx, e.Storage, s.PhotoKey)
		if err == nil {
			if pf, err = e.PhotoFaceOf(ctx, t.ID, s.PhotoKey, orig, meta.Width, meta.Height); err != nil && errors.Is(err, ErrFaceUnavailable) {
				return changed, true, err // no detector right now: try again later
			}
			if err == nil && pf.Face != nil {
				if crop := storage.AutoCropWith(meta.Width, meta.Height, *pf.Face, params); crop != meta.Crop {
					var sq []byte
					var m storage.PhotoMeta
					if sq, m, err = storage.Recrop(orig, crop); err == nil {
						key = storage.VersionedPhotoKey(t.ID, s.ID)
						err = storage.PutPhoto(ctx, e.Storage, key, storage.PreparedPhoto{Original: orig, Square: sq, Meta: m}, true)
					}
				}
			}
		}
		if err != nil {
			slog.Warn("recrop auto", "tenant", t.Slug, "subject", s.ID, "err", err)
			key = s.PhotoKey // keep the photo; marked as checked below so it isn't retried forever
		}
		if err := e.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
			if key == s.PhotoKey {
				return store.TouchPhotoCrop(ctx, tx, key)
			}
			if err := store.SetPhotoCrop(ctx, tx, t.ID, key, store.CropAuto, s.SourceHash); err != nil {
				return err
			}
			if err := store.SetPhotoFace(ctx, tx, t.ID, key, pf); err != nil {
				return err
			}
			if family {
				return store.SetFamilyPersonPhoto(ctx, tx, s.ID, &key)
			}
			return store.SetPhotoKey(ctx, tx, s.ID, &key)
		}); err != nil {
			return changed, true, err
		}
		if key != s.PhotoKey {
			changed++
			old = append(old, s.PhotoKey)
		}
	}
	if len(old) > 0 {
		var gone []string
		if err := e.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
			var err error
			gone, err = unreferencedPhotos(ctx, tx, t.ID, old)
			return err
		}); err != nil {
			return changed, true, err
		}
		e.deletePhotos(ctx, gone)
		e.InvalidateDirectory(t.ID)
	}
	return changed, len(subjects) == AutoCropBatch, nil
}

// autoCropOne renders the auto crop (tenant geometry) of one photo under a new versioned key (with original +
// sidecar) and returns the key to use, the state and the face detection of the original (for the face cache of a
// new key). The photo keeps its key when nothing changes (no face, original already there).
func (e *Engine) autoCropOne(ctx context.Context, t store.Tenant, s store.CropSubject) (string, string, *store.PhotoFace, error) {
	orig, meta, err := storage.LoadOriginal(ctx, e.Storage, s.PhotoKey)
	hasOrig := err == nil
	if errors.Is(err, storage.ErrNoOriginal) { // imported square/raw photo: it becomes the original
		img, lerr := e.loadPhoto(ctx, s.PhotoKey)
		if lerr != nil {
			return "", "", nil, lerr
		}
		p, perr := storage.PreparePhoto(img, nil)
		if perr != nil {
			return "", "", nil, perr
		}
		orig, meta = p.Original, p.Meta
	} else if err != nil {
		return "", "", nil, err
	}
	if hasOrig && meta.Crop != storage.CenterCrop(meta.Width, meta.Height) {
		return s.PhotoKey, store.CropManual, nil, nil // re-cropped by hand before crop states existed: keep it
	}
	cacheKey := ""
	if hasOrig { // the cache belongs to the kept original; a freshly prepared one is detected anew
		cacheKey = s.PhotoKey
	}
	pf, err := e.PhotoFaceOf(ctx, t.ID, cacheKey, orig, meta.Width, meta.Height)
	if err != nil {
		return "", "", nil, err
	}
	crop, state := storage.CenterCrop(meta.Width, meta.Height), store.CropNoFace
	if pf.Face != nil {
		crop, state = storage.AutoCropWith(meta.Width, meta.Height, *pf.Face, t.Settings.AutoCropParams()), store.CropAuto
	}
	if hasOrig && state == store.CropNoFace {
		return s.PhotoKey, state, &pf, nil // keep the existing crop
	}
	sq, m, err := storage.Recrop(orig, crop)
	if err != nil {
		return "", "", nil, err
	}
	owner := s.ID
	key := storage.VersionedPhotoKey(t.ID, owner)
	if err := storage.PutPhoto(ctx, e.Storage, key, storage.PreparedPhoto{Original: orig, Square: sq, Meta: m}, true); err != nil {
		return "", "", nil, err
	}
	return key, state, &pf, nil
}

// PhotoFaceOf: the main face of a photo's original (w×h): the cached detection of key (photo_crops.face) when it
// matches the dimensions, else the detector's result, which is cached for key. ErrFaceUnavailable without detector.
func (e *Engine) PhotoFaceOf(ctx context.Context, tenantID uuid.UUID, key string, orig []byte, w, h int) (store.PhotoFace, error) {
	var cached *store.PhotoFace
	if key != "" {
		if err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
			var err error
			cached, err = store.GetPhotoFace(ctx, tx, key)
			return err
		}); err != nil {
			return store.PhotoFace{}, err
		}
		if cached != nil && cached.Width == w && cached.Height == h {
			return *cached, nil
		}
	}
	if e.Face == nil {
		return store.PhotoFace{}, ErrFaceUnavailable
	}
	faces, err := e.Face.DetectFaces(ctx, orig)
	if err != nil {
		return store.PhotoFace{}, err
	}
	pf := store.PhotoFace{Width: w, Height: h}
	if f, ok := storage.MainFace(faces); ok {
		pf.Face = &f
	}
	if key != "" {
		if err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error { return store.SetPhotoFace(ctx, tx, tenantID, key, pf) }); err != nil {
			slog.Warn("photo face cache", "tenant", tenantID, "err", err)
		}
	}
	return pf, nil
}

// PhotoColorsBatch: colour grids computed per tenant and run (decode + 32×32 scale, well below 1 ms each).
var PhotoColorsBatch = 500

// runPhotoColors computes the colour grid (internal/photocolor) of eligible photos without an up-to-date one.
func (e *Engine) runPhotoColors(ctx context.Context, t store.Tenant, rep *TraitsReport) error {
	family := t.Edition == store.EditionFamily
	var subjects []store.ColorSubject
	var stale int64
	if err := e.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		var err error
		if stale, err = store.DeleteStaleColors(ctx, tx, family); err != nil {
			return err
		}
		subjects, err = store.ColorSubjects(ctx, tx, family)
		return err
	}); err != nil {
		return err
	}
	for i, s := range subjects {
		if i >= PhotoColorsBatch || ctx.Err() != nil {
			break
		}
		img, err := e.loadPhoto(ctx, s.PhotoKey)
		var sig []byte
		if err == nil {
			sig, err = photocolor.Signature(img)
		}
		if err != nil {
			slog.Warn("photo colors", "tenant", t.Slug, "subject", s.ID, "err", err)
			rep.ColorsFailed++
			sig = []byte{} // stored empty so the photo isn't retried every run (scores 0)
		}
		if err := e.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
			return store.SavePhotoColors(ctx, tx, t.ID, s.ID, s.PhotoKey, sig)
		}); err != nil {
			return err
		}
		rep.Colors++
	}
	if rep.Colors > 0 || stale > 0 {
		e.InvalidateDirectory(t.ID)
	}
	return nil
}

func (e *Engine) loadPhoto(ctx context.Context, key string) ([]byte, error) {
	if e.Storage == nil {
		return nil, errors.New("no storage")
	}
	rc, _, _, err := e.Storage.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, 20<<20))
	if err != nil {
		return nil, fmt.Errorf("read photo: %w", err)
	}
	return b, nil
}

// DisableFaceMatch deletes all traits of a tenant and withdraws the family gender prefills (setting off).
func (e *Engine) DisableFaceMatch(ctx context.Context, tenantID uuid.UUID) (int64, error) {
	n, err := store.DeleteTenantTraits(ctx, e.DB.Sys, tenantID)
	if err != nil {
		return n, err
	}
	m, err := store.ResetPhotoGenders(ctx, e.DB.Sys, tenantID)
	if err != nil {
		return n, err
	}
	if n > 0 || m > 0 {
		e.InvalidateDirectory(tenantID)
		slog.Info("face match off: traits deleted", "tenant", tenantID, "traits", n, "genderPrefills", m)
	}
	return n, nil
}

// FaceStatus: admin view of a tenant's Gesichts-Match state.
type FaceStatus struct {
	Mode      string `json:"mode"`      // effective: off | local
	Tenant    string `json:"tenant"`    // tenant setting: "" (inherit) | off | local
	Global    string `json:"global"`    // platform setting: off | local
	Available bool   `json:"available"` // model + runtime present on the server
	Total     int    `json:"total"`     // eligible photos
	Analyzed  int    `json:"analyzed"`  // of which analyzed with the current photo and model
}

// FaceStatusOf: settings + progress ("x of y photos analyzed").
func (e *Engine) FaceStatusOf(ctx context.Context, t store.Tenant) (FaceStatus, error) {
	gs := e.LoadGameSettings(ctx)
	st := FaceStatus{Mode: e.FaceMode(ctx, t), Tenant: t.Settings.FaceMatch, Global: FaceLocal, Available: e.FaceAvailable()}
	if gs.FaceMatch == FaceOff {
		st.Global = FaceOff
	}
	model := ""
	if e.Face != nil {
		model = e.Face.ModelID()
	}
	err := e.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		var err error
		st.Total, st.Analyzed, err = store.TraitsProgress(ctx, tx, t.Edition == store.EditionFamily, model)
		return err
	})
	return st, err
}

// adjustTraits applies the model limits before storing: brackets below 20 collapse to store.AgeYoung; with a known
// birth date the photo age is dropped (the birth date always wins) and minors get the stricter gender threshold.
func adjustTraits(t store.PhotoTraits, birth *time.Time, now time.Time) store.PhotoTraits {
	t.AgeBracket = store.NormalizeAgeBracket(t.AgeBracket)
	t.Minor = false
	if birth != nil {
		t.AgeBracket = ""
		t.Minor = birth.AddDate(18, 0, 0).After(now)
	}
	return t
}
