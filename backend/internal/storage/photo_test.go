package storage

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// noisy creates a "photo-like" image (many colors, no dominant color).
func noisy(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewPCG(1, 2))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(r.IntN(256)), uint8(x * 255 / w), uint8(y * 255 / h), 255})
		}
	}
	return img
}

func TestSquarePhotoCropsAndDownscales(t *testing.T) {
	var in bytes.Buffer
	if err := png.Encode(&in, noisy(1200, 800)); err != nil {
		t.Fatal(err)
	}
	out, err := SquarePhoto(in.Bytes(), ProfilePhotoSide)
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 512 || b.Dy() != 512 {
		t.Errorf("size %v", b)
	}
}

func TestSquarePhotoNoUpscale(t *testing.T) {
	var in bytes.Buffer
	_ = jpeg.Encode(&in, noisy(300, 200), nil)
	out, err := SquarePhoto(in.Bytes(), ProfilePhotoSide)
	if err != nil {
		t.Fatal(err)
	}
	img, _ := jpeg.Decode(bytes.NewReader(out))
	if b := img.Bounds(); b.Dx() != 200 || b.Dy() != 200 {
		t.Errorf("size %v", b)
	}
}

func TestSquarePhotoRejects(t *testing.T) {
	if _, err := SquarePhoto([]byte("kein bild"), 512); err == nil {
		t.Error("Müll akzeptiert")
	}
	flat := image.NewRGBA(image.Rect(0, 0, 400, 400))
	for i := range flat.Pix {
		flat.Pix[i] = 200
	}
	var in bytes.Buffer
	_ = png.Encode(&in, flat)
	if _, err := SquarePhoto(in.Bytes(), 512); err != ErrImagePlaceholder {
		t.Errorf("einfarbig: %v", err)
	}
}

func TestVersionedPhotoKey(t *testing.T) {
	tn, u := uuid.New(), uuid.New()
	a, b := VersionedPhotoKey(tn, u), VersionedPhotoKey(tn, u)
	if a == b || !strings.HasPrefix(a, tn.String()+"/photos/"+u.String()+"-") {
		t.Errorf("%s / %s", a, b)
	}
}

// bombPNG: valid PNG header with huge dimensions (IHDR patched, CRC recomputed) – pixel data missing.
func bombPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	_ = png.Encode(&buf, image.NewGray(image.Rect(0, 0, 1, 1)))
	b := buf.Bytes()
	// signature (8) + length (4) + "IHDR" (4) → width/height at offset 16
	binary.BigEndian.PutUint32(b[16:], 30000)
	binary.BigEndian.PutUint32(b[20:], 30000)
	binary.BigEndian.PutUint32(b[29:], crc32.ChecksumIEEE(b[12:29]))
	return b
}

func TestImageBombRejected(t *testing.T) {
	data := bombPNG(t)
	if _, err := NormalizeImage(data, 1200); err != ErrImageTooLarge {
		t.Errorf("NormalizeImage: %v", err)
	}
	if _, err := SquarePhoto(data, 512); err != ErrImageTooLarge {
		t.Errorf("SquarePhoto: %v", err)
	}
}

// marked: noisy image with a solid red block at (bx, by) of size bs – lets tests see which region was cropped.
func marked(w, h, bx, by, bs int) image.Image {
	img := noisy(w, h).(*image.RGBA)
	for y := by; y < by+bs; y++ {
		for x := bx; x < bx+bs; x++ {
			img.Set(x, y, color.RGBA{255, 0, 0, 255})
		}
	}
	return img
}

func isRed(c color.Color) bool {
	r, g, b, _ := c.RGBA()
	return r>>8 > 200 && g>>8 < 60 && b>>8 < 60
}

func TestCenterCropGeometry(t *testing.T) {
	for _, tc := range []struct {
		w, h int
		want PhotoCrop
	}{
		{1200, 800, PhotoCrop{200, 0, 800}},
		{800, 1200, PhotoCrop{0, 200, 800}}, // portrait: centered, not top-aligned
		{500, 500, PhotoCrop{0, 0, 500}},
	} {
		if got := CenterCrop(tc.w, tc.h); got != tc.want {
			t.Errorf("%dx%d: %+v, want %+v", tc.w, tc.h, got, tc.want)
		}
	}
	if got := (PhotoCrop{X: 5, Y: 900, Size: 700}).Clamp(800, 1200); got != (PhotoCrop{5, 500, 700}) {
		t.Errorf("clamp inside: %+v", got)
	}
	// zoomed out beyond the image: at most MaxCropFactor × the long side, the image stays inside on padded axes
	if got := (PhotoCrop{X: -5, Y: 900, Size: 5000}).Clamp(800, 1200); got != (PhotoCrop{-5, 0, 1800}) {
		t.Errorf("clamp padded: %+v", got)
	}
	if got := (PhotoCrop{X: 300, Y: 100, Size: 1000}).Clamp(800, 1200); got != (PhotoCrop{0, 100, 1000}) {
		t.Errorf("clamp padded x only: %+v", got)
	}
	if got := (PhotoCrop{X: 10, Y: 10, Size: 1}).Clamp(800, 1200); got.Size != MinCropSide {
		t.Errorf("min size: %+v", got)
	}
}

// A portrait upload is cropped around its vertical center: a marker in the middle survives, one at the top doesn't.
func TestPreparePhotoCentersPortrait(t *testing.T) {
	var in bytes.Buffer
	_ = png.Encode(&in, marked(600, 1200, 280, 590, 40))
	p, err := PreparePhoto(in.Bytes(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.Meta != (PhotoMeta{Crop: PhotoCrop{0, 300, 600}, Width: 600, Height: 1200}) {
		t.Fatalf("meta %+v", p.Meta)
	}
	sq, _ := jpeg.Decode(bytes.NewReader(p.Square))
	if b := sq.Bounds(); b.Dx() != 512 || !isRed(sq.At(256, 256)) {
		t.Errorf("center marker missing (size %v)", b)
	}
	orig, _ := jpeg.Decode(bytes.NewReader(p.Original))
	if b := orig.Bounds(); b.Dx() != 600 || b.Dy() != 1200 {
		t.Errorf("original size %v", b)
	}
}

func TestPreparePhotoCropAndDownscale(t *testing.T) {
	var in bytes.Buffer
	_ = png.Encode(&in, marked(4000, 2000, 100, 100, 200))
	p, err := PreparePhoto(in.Bytes(), &PhotoCrop{X: 0, Y: 0, Size: 400})
	if err != nil {
		t.Fatal(err)
	}
	// original scaled to 2000 px, crop follows the factor 0.5
	if p.Meta != (PhotoMeta{Crop: PhotoCrop{0, 0, 200}, Width: 2000, Height: 1000}) {
		t.Fatalf("meta %+v", p.Meta)
	}
	sq, _ := jpeg.Decode(bytes.NewReader(p.Square))
	if b := sq.Bounds(); b.Dx() != 200 || !isRed(sq.At(100, 100)) {
		t.Errorf("crop wrong: %v", b)
	}
	// re-crop from the original: top-left corner without the marker
	sq2, m, err := Recrop(p.Original, PhotoCrop{X: 1000, Y: 0, Size: 1000})
	if err != nil || m.Crop != (PhotoCrop{1000, 0, 1000}) {
		t.Fatalf("%v %+v", err, m)
	}
	img2, _ := jpeg.Decode(bytes.NewReader(sq2))
	if b := img2.Bounds(); b.Dx() != 512 || isRed(img2.At(50, 50)) {
		t.Errorf("recrop wrong: %v", b)
	}
}

// jpegWithOrientation inserts an EXIF APP1 segment with the given orientation after the SOI marker.
func jpegWithOrientation(t *testing.T, img image.Image, o uint16, bigEndian bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	var bo binary.AppendByteOrder = binary.LittleEndian
	tiff := []byte("II*\x00")
	if bigEndian {
		bo, tiff = binary.BigEndian, []byte("MM\x00*")
	}
	tiff = bo.AppendUint32(tiff, 8)
	tiff = bo.AppendUint16(tiff, 1)       // one entry
	tiff = bo.AppendUint16(tiff, 0x0112)  // orientation
	tiff = bo.AppendUint16(tiff, 3)       // SHORT
	tiff = bo.AppendUint32(tiff, 1)       // count
	tiff = bo.AppendUint16(tiff, o)       // value
	tiff = append(tiff, 0, 0, 0, 0, 0, 0) // padding + next IFD
	seg := append([]byte("Exif\x00\x00"), tiff...)
	app1 := []byte{0xFF, 0xE1, byte((len(seg) + 2) >> 8), byte(len(seg) + 2)}
	b := buf.Bytes()
	return append(append(append([]byte{}, b[:2]...), append(app1, seg...)...), b[2:]...)
}

func TestExifOrientationApplied(t *testing.T) {
	// stored landscape 1200×600 with the marker on the left; orientation 6 = rotate 90° clockwise → portrait 600×1200,
	// the marker ends up at the top
	src := marked(1200, 600, 20, 280, 40)
	for _, be := range []bool{false, true} {
		data := jpegWithOrientation(t, src, 6, be)
		if o := exifOrientation(data); o != 6 {
			t.Fatalf("orientation %d", o)
		}
		p, err := PreparePhoto(data, nil)
		if err != nil {
			t.Fatal(err)
		}
		if p.Meta.Width != 600 || p.Meta.Height != 1200 {
			t.Fatalf("not rotated: %+v", p.Meta)
		}
		orig, _ := jpeg.Decode(bytes.NewReader(p.Original))
		if !isRed(orig.At(300, 40)) {
			t.Errorf("marker not at the top after rotation (bigEndian=%v)", be)
		}
		if exifOrientation(p.Original) != 1 {
			t.Error("original still has EXIF")
		}
	}
}

func TestPutLoadDeletePhoto(t *testing.T) {
	st, _ := NewFS(t.TempDir())
	ctx := context.Background()
	var in bytes.Buffer
	_ = png.Encode(&in, noisy(800, 600))
	p, err := PreparePhoto(in.Bytes(), nil)
	if err != nil {
		t.Fatal(err)
	}
	key := VersionedPhotoKey(uuid.New(), uuid.New())
	if err := PutPhoto(ctx, st, key, p, true); err != nil {
		t.Fatal(err)
	}
	orig, m, err := LoadOriginal(ctx, st, key)
	if err != nil || len(orig) == 0 || m != p.Meta {
		t.Fatalf("load: %v %+v", err, m)
	}
	if !IsPhotoSidecar(OriginalKey(key)) || !IsPhotoSidecar(CropKey(key)) || IsPhotoSidecar(key) {
		t.Error("sidecar detection")
	}
	if err := DeletePhoto(ctx, st, key); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{key, OriginalKey(key), CropKey(key)} {
		if _, _, _, err := st.Get(ctx, k); err == nil {
			t.Errorf("%s not deleted", k)
		}
	}
	if _, _, err := LoadOriginal(ctx, st, key); err != ErrNoOriginal {
		t.Errorf("want ErrNoOriginal, got %v", err)
	}
	// without original
	key2 := VersionedPhotoKey(uuid.New(), uuid.New())
	_ = PutPhoto(ctx, st, key2, p, false)
	if _, _, err := LoadOriginal(ctx, st, key2); err != ErrNoOriginal {
		t.Errorf("override photo has an original: %v", err)
	}
}

// A crop beyond a portrait's edges keeps the whole photo sharp in the middle and fills the sides with the blurred
// background (no white or black bars).
func TestRenderPaddedCrop(t *testing.T) {
	var in bytes.Buffer
	_ = png.Encode(&in, marked(600, 1200, 280, 590, 40))
	p, err := PreparePhoto(in.Bytes(), &PhotoCrop{X: -300, Y: 0, Size: 1200})
	if err != nil {
		t.Fatal(err)
	}
	if p.Meta.Crop != (PhotoCrop{-300, 0, 1200}) {
		t.Fatalf("crop: %+v", p.Meta.Crop)
	}
	img, err := jpeg.Decode(bytes.NewReader(p.Square))
	if err != nil {
		t.Fatal(err)
	}
	if !isRed(img.At(256, 256)) {
		t.Error("the marker in the middle of the photo must stay visible")
	}
	r, g, b, _ := img.At(10, 256).RGBA()
	if r>>8 > 235 && g>>8 > 235 && b>>8 > 235 || r>>8 < 10 && g>>8 < 10 && b>>8 < 10 {
		t.Errorf("padding must be the blurred photo, got %d %d %d", r>>8, g>>8, b>>8)
	}
}

// A tight portrait (face filling most of the picture) gets only a little air: at most AutoCropMaxPad × the short side.
func TestAutoCropTightPortrait(t *testing.T) {
	c := AutoCrop(722, 895, FaceBox{X: 160, Y: 150, W: 400, H: 560, EyeX: 361, EyeY: 400})
	if c.Size != int(math.Round(AutoCropMaxPad*722)) || c.X != (722-c.Size)/2 {
		t.Errorf("tight portrait: %+v", c)
	}
	// a normal photo with a small face stays inside the image (face = half the square)
	if c := AutoCrop(2000, 1500, FaceBox{X: 900, Y: 500, W: 200, H: 260, EyeX: 1000, EyeY: 600}); c.Size != 520 || c.Padded(2000, 1500) {
		t.Errorf("normal photo: %+v", c)
	}
}

// AutoCropWith: the default parameters reproduce AutoCrop; a larger face share zooms in, a higher eye line moves the
// crop up; out-of-range parameters are clamped (never a division by zero).
func TestAutoCropWithParams(t *testing.T) {
	f := FaceBox{X: 900, Y: 500, W: 200, H: 260, EyeX: 1000, EyeY: 600}
	if AutoCropWith(2000, 1500, f, DefaultAutoCrop) != AutoCrop(2000, 1500, f) {
		t.Fatal("default params differ from AutoCrop")
	}
	close := AutoCropWith(2000, 1500, f, AutoCropParams{FaceShare: 0.8, EyeLine: 0.42, MaxPad: 1.15})
	if close.Size != int(math.Round(260/0.8)) {
		t.Errorf("face share 0.8: %+v", close)
	}
	low := AutoCropWith(2000, 1500, f, AutoCropParams{FaceShare: 0.5, EyeLine: 0.3, MaxPad: 1.15})
	if low.Size != 520 || low.Y != int(math.Round(600-0.3*520)) {
		t.Errorf("eye line 0.3: %+v", low)
	}
	// tight portrait: maxPad 1.0 = no padding beyond the short side
	tight := AutoCropWith(722, 895, FaceBox{X: 160, Y: 150, W: 400, H: 560, EyeX: 361, EyeY: 400}, AutoCropParams{FaceShare: 0.5, EyeLine: 0.42, MaxPad: 1.0})
	if tight.Size != 722 || tight.Padded(722, 895) {
		t.Errorf("max pad 1.0: %+v", tight)
	}
	if z := AutoCropWith(2000, 1500, f, AutoCropParams{}); z.Size <= 0 || z != AutoCropWith(2000, 1500, f, AutoCropParams{}.Clamp()) {
		t.Errorf("zero params: %+v", z)
	}
}

func TestAutoCropParamsValid(t *testing.T) {
	if !DefaultAutoCrop.Valid() {
		t.Fatal("defaults invalid")
	}
	for _, p := range []AutoCropParams{
		{FaceShare: 0.19, EyeLine: 0.42, MaxPad: 1.15},
		{FaceShare: 0.5, EyeLine: 0.61, MaxPad: 1.15},
		{FaceShare: 0.5, EyeLine: 0.42, MaxPad: 0.99},
		{FaceShare: math.NaN(), EyeLine: 0.42, MaxPad: 1.15},
	} {
		if p.Valid() {
			t.Errorf("%+v valid", p)
		}
		if !p.Clamp().Valid() {
			t.Errorf("%+v clamped invalid", p.Clamp())
		}
	}
	if (AutoCropParams{FaceShare: 0.9, EyeLine: 0.25, MaxPad: 1.5}).Clamp() != (AutoCropParams{FaceShare: 0.9, EyeLine: 0.25, MaxPad: 1.5}) {
		t.Error("bounds must be kept")
	}
	if c := (AutoCropParams{FaceShare: 2, EyeLine: 0, MaxPad: 9}).Clamp(); c != (AutoCropParams{FaceShare: 0.9, EyeLine: 0.25, MaxPad: 1.5}) {
		t.Errorf("clamp: %+v", c)
	}
}
