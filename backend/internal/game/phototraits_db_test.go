package game_test

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/photocolor"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// fakeFace: deterministic local analyzer – gender by the first byte of the photo, counts its calls.
type fakeFace struct{ calls atomic.Int32 }

func (f *fakeFace) AnalyzeFace(_ context.Context, img []byte) (store.PhotoTraits, error) {
	f.calls.Add(1)
	if len(img) > 0 && img[0] == 'F' {
		return store.PhotoTraits{AgeBracket: "30-39", Gender: "f", GenderConf: 0.97}, nil
	}
	return store.PhotoTraits{AgeBracket: "40-49", Gender: "m", GenderConf: 0.91}, nil
}
func (f *fakeFace) ModelID() string { return "fake-face-1" }

// DetectFaces: one face in the upper left quarter of every decodable image.
func (f *fakeFace) DetectFaces(_ context.Context, img []byte) ([]storage.FaceBox, error) {
	c, _, err := image.DecodeConfig(bytes.NewReader(img))
	if err != nil {
		return nil, err
	}
	w, h := float64(c.Width), float64(c.Height)
	return []storage.FaceBox{{X: w * 0.1, Y: h * 0.1, W: w * 0.2, H: h * 0.2, EyeX: w * 0.2, EyeY: h * 0.17}}, nil
}

func traitsEnv(t *testing.T, n int) (*trainerEnv, *fakeFace, storage.Store) {
	env := newTrainerEnv(t, n)
	st, err := storage.NewFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	env.eng.Storage = st
	ff := &fakeFace{}
	env.eng.Face = ff
	game.PhotoTraitsPause = 0
	for i, id := range env.users {
		_ = id
		if err := st.Put(env.ctx, fmt.Sprintf("t/p%d.jpg", i), []byte(fmt.Sprintf("M-photo-%d", i)), "image/jpeg"); err != nil {
			t.Fatal(err)
		}
	}
	return env, ff, st
}

func traitCount(t *testing.T, env *trainerEnv) int {
	var n int
	if err := env.d.Sys.QueryRow(env.ctx, `SELECT count(*) FROM photo_traits WHERE tenant_id=$1`, env.tenant.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Batches analyze unanalyzed photos, skip cached ones, re-analyze changed crops only, and keep traits on a
// re-import with identical bytes.
func TestPhotoTraitsBatchAndCache(t *testing.T) {
	env, ff, st := traitsEnv(t, 5)
	old := game.PhotoTraitsBatch
	game.PhotoTraitsBatch = 3
	t.Cleanup(func() { game.PhotoTraitsBatch = old })

	rep, err := env.eng.RunPhotoTraits(env.ctx, env.tenant.ID)
	if err != nil || rep.Analyzed != 3 || traitCount(t, env) != 3 {
		t.Fatalf("first batch: %+v %v (rows %d)", rep, err, traitCount(t, env))
	}
	status, err := env.eng.FaceStatusOf(env.ctx, env.tenant)
	if err != nil || status.Total != 5 || status.Analyzed != 3 || status.Mode != game.FaceLocal {
		t.Fatalf("progress: %+v %v", status, err)
	}
	if rep, err = env.eng.RunPhotoTraits(env.ctx, env.tenant.ID); err != nil || rep.Analyzed != 2 {
		t.Fatalf("second batch: %+v %v", rep, err)
	}
	calls := ff.calls.Load()
	if rep, _ = env.eng.RunPhotoTraits(env.ctx, env.tenant.ID); rep.Analyzed != 0 || ff.calls.Load() != calls {
		t.Fatalf("unchanged photos must be skipped: %+v", rep)
	}
	// re-import: new key, identical bytes → only the key moves
	if err := st.Put(env.ctx, "t/p0-v2.jpg", []byte("M-photo-0"), "image/jpeg"); err != nil {
		t.Fatal(err)
	}
	env.exec(t, `UPDATE users SET photo_key='t/p0-v2.jpg' WHERE id=$1`, env.users[0])
	if rep, _ = env.eng.RunPhotoTraits(env.ctx, env.tenant.ID); rep.Touched != 1 || rep.Analyzed != 0 || ff.calls.Load() != calls {
		t.Fatalf("same bytes: %+v", rep)
	}
	// re-crop: new key, new bytes → analyzed again
	if err := st.Put(env.ctx, "t/p1-v2.jpg", []byte("F-recropped"), "image/jpeg"); err != nil {
		t.Fatal(err)
	}
	env.exec(t, `UPDATE users SET photo_key='t/p1-v2.jpg' WHERE id=$1`, env.users[1])
	if rep, _ = env.eng.RunPhotoTraits(env.ctx, env.tenant.ID); rep.Analyzed != 1 {
		t.Fatalf("re-crop: %+v", rep)
	}
	// another person with the same bytes as an analyzed photo → copied from the cache
	env.exec(t, `UPDATE users SET photo_key='t/p1-v2.jpg' WHERE id=$1`, env.users[2])
	calls = ff.calls.Load()
	if rep, _ = env.eng.RunPhotoTraits(env.ctx, env.tenant.ID); rep.Cached != 1 || ff.calls.Load() != calls {
		t.Fatalf("hash cache: %+v", rep)
	}
	// photo removed → stale traits deleted
	env.exec(t, `UPDATE users SET photo_key=NULL WHERE id=$1`, env.users[3])
	if rep, _ = env.eng.RunPhotoTraits(env.ctx, env.tenant.ID); rep.Stale != 1 || traitCount(t, env) != 4 {
		t.Fatalf("stale: %+v rows %d", rep, traitCount(t, env))
	}
	// confident photo gender ranks above the first name in the directory and in the admin views
	env.eng.InvalidateDirectory(env.tenant.ID)
	_ = env.d.InTenant(env.ctx, env.tenant.ID, func(tx pgx.Tx) error {
		dir, err := env.eng.Directory(env.ctx, tx, env.tenant.ID)
		if err != nil {
			t.Fatal(err)
		}
		if e := dir.Any(env.users[1]); e == nil || e.Gender != "f" || e.Traits == nil || e.Traits.AgeBracket != "30-39" {
			t.Fatalf("directory entry: %+v", e)
		}
		infos, err := store.GenderInfos(env.ctx, tx)
		if err != nil {
			t.Fatal(err)
		}
		if gi := infos[env.users[1]]; gi.Gender != "f" || gi.Source != store.GenderSrcPhoto {
			t.Fatalf("gender info: %+v", gi)
		}
		return nil
	})
}

// Mode off (tenant or platform) deletes all traits; without a model nothing is computed (effective off).
func TestPhotoTraitsModeOff(t *testing.T) {
	env, ff, _ := traitsEnv(t, 3)
	if _, err := env.eng.RunPhotoTraits(env.ctx, env.tenant.ID); err != nil || traitCount(t, env) != 3 {
		t.Fatalf("analyze: %v rows %d", err, traitCount(t, env))
	}
	env.exec(t, `UPDATE tenants SET settings = settings || '{"faceMatch":"off"}' WHERE id=$1`, env.tenant.ID)
	rep, err := env.eng.RunPhotoTraits(env.ctx, env.tenant.ID)
	if err != nil || !rep.Disabled || traitCount(t, env) != 0 {
		t.Fatalf("off: %+v %v rows %d", rep, err, traitCount(t, env))
	}
	// default (absent setting) = local
	env.exec(t, `UPDATE tenants SET settings = settings - 'faceMatch' WHERE id=$1`, env.tenant.ID)
	tn, _ := store.GetTenant(env.ctx, env.d.Sys, env.tenant.ID)
	if game.ConfiguredFaceMode(game.GameSettings{}, tn) != game.FaceLocal ||
		game.ConfiguredFaceMode(game.GameSettings{FaceMatch: "off"}, tn) != game.FaceOff {
		t.Fatal("default/global mode")
	}
	tn.Settings.FaceMatch = "local"
	if game.ConfiguredFaceMode(game.GameSettings{FaceMatch: "off"}, tn) != game.FaceLocal {
		t.Fatal("tenant override")
	}
	// no model on the server: effective off, nothing computed, nothing deleted
	env.eng.Face = nil
	if m := env.eng.FaceMode(env.ctx, tn); m != game.FaceOff {
		t.Fatalf("unavailable mode %q", m)
	}
	calls := ff.calls.Load()
	if _, err := env.eng.RunPhotoTraits(env.ctx, env.tenant.ID); err != nil || traitCount(t, env) != 0 || ff.calls.Load() != calls {
		t.Fatalf("unavailable: %v", err)
	}
}

// Privacy: purging a person's game data removes their traits.
func TestPhotoTraitsPurged(t *testing.T) {
	env, _, _ := traitsEnv(t, 2)
	if _, err := env.eng.RunPhotoTraits(env.ctx, env.tenant.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.eng.PurgeGameData(env.ctx, env.tenant.ID, env.users[0]); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = env.d.Sys.QueryRow(env.ctx, `SELECT count(*) FROM photo_traits WHERE subject_id=$1`, env.users[0]).Scan(&n)
	if n != 0 || traitCount(t, env) != 1 {
		t.Fatalf("purge: %d rows left for the person, %d total", n, traitCount(t, env))
	}
}

// Family: a confident photo gender prefills unset genders only, never explicit ones; a confirmation/explicit
// change makes it explicit; purging a person removes their traits; switching off withdraws prefills.
func TestFamilyPhotoGenderPrefill(t *testing.T) {
	env, _, st := traitsEnv(t, 0)
	env.exec(t, `UPDATE tenants SET edition='family' WHERE id=$1`, env.tenant.ID)
	var unset, explicit store.FamilyPerson
	err := env.d.InTenant(env.ctx, env.tenant.ID, func(tx pgx.Tx) error {
		k1, k2 := "f/a.jpg", "f/b.jpg"
		var err error
		if unset, err = store.InsertFamilyPerson(env.ctx, tx, env.tenant.ID, store.FamilyPerson{GivenName: "Alex", Surname: "A", PhotoKey: &k1, Source: store.FamilySourceAdmin}); err != nil {
			return err
		}
		explicit, err = store.InsertFamilyPerson(env.ctx, tx, env.tenant.ID, store.FamilyPerson{GivenName: "Kim", Surname: "B", Gender: family.GenderMale, PhotoKey: &k2, Source: store.FamilySourceAdmin})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Put(env.ctx, "f/a.jpg", []byte("F-a"), "image/jpeg")
	_ = st.Put(env.ctx, "f/b.jpg", []byte("F-b"), "image/jpeg")
	env.eng = game.NewEngine(env.d, env.eng.Hub, env.eng.Board, st, nil) // fresh edition cache
	env.eng.Face = &fakeFace{}
	if _, err := env.eng.RunPhotoTraits(env.ctx, env.tenant.ID); err != nil {
		t.Fatal(err)
	}
	get := func(id uuid.UUID) store.FamilyPerson {
		var p store.FamilyPerson
		_ = env.d.InTenant(env.ctx, env.tenant.ID, func(tx pgx.Tx) error {
			var e error
			p, e = store.GetFamilyPerson(env.ctx, tx, id)
			return e
		})
		return p
	}
	if p := get(unset.ID); p.Gender != "f" || p.GenderSource == nil || *p.GenderSource != store.GenderSrcPhoto {
		t.Fatalf("prefill: %q %v", p.Gender, p.GenderSource)
	}
	if p := get(explicit.ID); p.Gender != "m" || p.GenderSource != nil {
		t.Fatalf("explicit gender overwritten: %q", p.Gender)
	}
	// confirming the suggestion makes it explicit; switching off then keeps it
	_ = env.d.InTenant(env.ctx, env.tenant.ID, func(tx pgx.Tx) error {
		p := get(unset.ID)
		p.GenderConfirm = true
		_, err := store.UpdateFamilyPerson(env.ctx, tx, p)
		return err
	})
	if p := get(unset.ID); p.Gender != "f" || p.GenderSource != nil {
		t.Fatalf("confirm: %q %v", p.Gender, p.GenderSource)
	}
	// a second unconfirmed prefill is withdrawn when switching off
	env.exec(t, `UPDATE family_persons SET gender='x', gender_source=NULL WHERE id=$1`, explicit.ID)
	env.exec(t, `DELETE FROM photo_traits WHERE subject_id=$1`, explicit.ID)
	if _, err := env.eng.RunPhotoTraits(env.ctx, env.tenant.ID); err != nil {
		t.Fatal(err)
	}
	if p := get(explicit.ID); p.Gender != "f" || p.GenderSource == nil {
		t.Fatalf("second prefill: %q", p.Gender)
	}
	if _, err := env.eng.DisableFaceMatch(env.ctx, env.tenant.ID); err != nil {
		t.Fatal(err)
	}
	if p := get(explicit.ID); p.Gender != "x" || p.GenderSource != nil {
		t.Fatalf("withdraw: %q", p.Gender)
	}
	if p := get(unset.ID); p.Gender != "f" {
		t.Fatalf("confirmed gender lost: %q", p.Gender)
	}
	// purge of a person removes the traits
	if _, err := env.eng.RunPhotoTraits(env.ctx, env.tenant.ID); err != nil {
		t.Fatal(err)
	}
	_ = env.d.InTenant(env.ctx, env.tenant.ID, func(tx pgx.Tx) error { return store.PurgeFamilyPerson(env.ctx, tx, unset.ID) })
	var n int
	_ = env.d.Sys.QueryRow(env.ctx, `SELECT count(*) FROM photo_traits WHERE subject_id=$1`, unset.ID).Scan(&n)
	if n != 0 {
		t.Fatal("family purge left traits")
	}
}

// Inferred genders are stored and only recomputed for changed names.
func TestRefreshInferredGenders(t *testing.T) {
	env := newTrainerEnv(t, 0)
	err := env.d.InTenant(env.ctx, env.tenant.ID, func(tx pgx.Tx) error {
		for _, n := range []string{"Peter", "Anna", "Kim"} {
			id, err := store.CreateUser(env.ctx, tx, env.tenant.ID, nil, n+"@x.test", n+" Test", "player")
			if err != nil {
				return err
			}
			if _, err := tx.Exec(env.ctx, `UPDATE users SET given_name=$2 WHERE id=$1`, id, n); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := env.eng.RefreshGenders(env.ctx, env.tenant.ID); err != nil || n != 3 {
		t.Fatalf("first refresh: %d %v", n, err)
	}
	if n, _ := env.eng.RefreshGenders(env.ctx, env.tenant.ID); n != 0 {
		t.Fatalf("unchanged names recomputed: %d", n)
	}
	env.exec(t, `UPDATE users SET given_name='Julia' WHERE given_name='Peter' AND tenant_id=$1`, env.tenant.ID)
	if n, _ := env.eng.RefreshGenders(env.ctx, env.tenant.ID); n != 1 {
		t.Fatalf("changed name: %d", n)
	}
	got := map[string]string{}
	rows, _ := env.d.Sys.Query(env.ctx, `SELECT given_name, gender_inferred FROM users WHERE tenant_id=$1`, env.tenant.ID)
	for rows.Next() {
		var a, b string
		_ = rows.Scan(&a, &b)
		got[a] = b
	}
	rows.Close()
	if got["Julia"] != "f" || got["Anna"] != "f" || got["Kim"] != "x" {
		t.Fatalf("stored: %v", got)
	}
}

// Colour grids are computed by the same job even with Gesichts-Match off; unreadable photos are stored empty
// (not retried), unchanged photos are skipped, purging the person removes them.
func TestPhotoColorsWithoutFaceMatch(t *testing.T) {
	env, ff, st := traitsEnv(t, 3)
	im := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for i := range im.Pix {
		im.Pix[i] = 200
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	if err := st.Put(env.ctx, "t/p0.jpg", buf.Bytes(), "image/png"); err != nil {
		t.Fatal(err)
	}
	env.exec(t, `UPDATE tenants SET settings = settings || '{"faceMatch":"off"}' WHERE id=$1`, env.tenant.ID)
	rep, err := env.eng.RunPhotoTraits(env.ctx, env.tenant.ID)
	if err != nil || rep.Colors != 3 || rep.ColorsFailed != 2 || ff.calls.Load() != 0 {
		t.Fatalf("colors with face match off: %+v %v (face calls %d)", rep, err, ff.calls.Load())
	}
	var n int
	if err := env.d.Sys.QueryRow(env.ctx, `SELECT count(*) FROM photo_colors WHERE tenant_id=$1 AND length(colors)=$2`, env.tenant.ID, photocolor.Size).Scan(&n); err != nil || n != 1 {
		t.Fatalf("valid colour grids: %d %v", n, err)
	}
	if rep, _ = env.eng.RunPhotoTraits(env.ctx, env.tenant.ID); rep.Colors != 0 {
		t.Fatalf("unchanged photos recomputed: %+v", rep)
	}
	if _, err := env.eng.PurgeGameData(env.ctx, env.tenant.ID, env.users[0]); err != nil {
		t.Fatal(err)
	}
	if err := env.d.Sys.QueryRow(env.ctx, `SELECT count(*) FROM photo_colors WHERE subject_id=$1`, env.users[0]).Scan(&n); err != nil || n != 0 {
		t.Fatalf("colours not purged: %d %v", n, err)
	}
}

// Imported photos without crop state are cropped around the detected face once (original kept for re-cropping);
// manual crops are never touched.
func TestAutoCropImportedPhotos(t *testing.T) {
	env, _, st := traitsEnv(t, 2)
	im := image.NewRGBA(image.Rect(0, 0, 800, 600))
	for i := range im.Pix {
		im.Pix[i] = byte(i % 251)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"t/p0.jpg", "t/p1.jpg"} {
		if err := st.Put(env.ctx, k, buf.Bytes(), "image/png"); err != nil {
			t.Fatal(err)
		}
	}
	env.exec(t, `INSERT INTO photo_crops (tenant_id, photo_key, state) VALUES ($1, 't/p1.jpg', 'manual')`, env.tenant.ID)
	rep, err := env.eng.RunPhotoTraits(env.ctx, env.tenant.ID)
	if err != nil || rep.Cropped != 1 || rep.NoFace != 0 {
		t.Fatalf("auto crop: %+v %v", rep, err)
	}
	var key, state string
	if err := env.d.Sys.QueryRow(env.ctx, `SELECT u.photo_key, c.state FROM users u JOIN photo_crops c ON c.photo_key = u.photo_key WHERE u.id=$1`,
		env.users[0]).Scan(&key, &state); err != nil || key == "t/p0.jpg" || state != "auto" {
		t.Fatalf("cropped photo: %q %q %v", key, state, err)
	}
	orig, meta, err := storage.LoadOriginal(env.ctx, st, key)
	if err != nil || len(orig) == 0 || meta.Width != 800 {
		t.Fatalf("original kept: %v %+v", err, meta)
	}
	// face box height 120 px → square 240 px, eyes at 42 %: x = 160-120 = 40, y = 102-100.8 ≈ 1
	if c := meta.Crop; c.Size != 240 || c.X != 40 || c.Y != 1 {
		t.Fatalf("crop geometry: %+v", c)
	}
	var p1 string
	_ = env.d.Sys.QueryRow(env.ctx, `SELECT photo_key FROM users WHERE id=$1`, env.users[1]).Scan(&p1)
	if p1 != "t/p1.jpg" {
		t.Fatalf("manual crop changed: %q", p1)
	}
	if rep, _ = env.eng.RunPhotoTraits(env.ctx, env.tenant.ID); rep.Cropped != 0 || rep.NoFace != 0 {
		t.Fatalf("processed twice: %+v", rep)
	}
	// a photo whose original was re-cropped by hand earlier (crop ≠ centred square, no state) is kept as manual
	if err := storage.PutPhoto(env.ctx, st, "t/p1-orig.jpg", mustPrepare(t, buf.Bytes(), &storage.PhotoCrop{X: 0, Y: 0, Size: 300}), true); err != nil {
		t.Fatal(err)
	}
	env.exec(t, `UPDATE users SET photo_key='t/p1-orig.jpg' WHERE id=$1`, env.users[1])
	if rep, _ = env.eng.RunPhotoTraits(env.ctx, env.tenant.ID); rep.Cropped != 0 {
		t.Fatalf("hand-cropped photo re-cropped: %+v", rep)
	}
	var st1 string
	_ = env.d.Sys.QueryRow(env.ctx, `SELECT state FROM photo_crops WHERE photo_key='t/p1-orig.jpg'`).Scan(&st1)
	if st1 != "manual" {
		t.Fatalf("state %q", st1)
	}
}

func mustPrepare(t *testing.T, img []byte, c *storage.PhotoCrop) storage.PreparedPhoto {
	t.Helper()
	p, err := storage.PreparePhoto(img, c)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
