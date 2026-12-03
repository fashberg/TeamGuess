package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"math"
	"strings"

	"github.com/google/uuid"
	"golang.org/x/image/draw"
)

// ProfilePhotoSide: edge length of uploaded profile photos (square).
const ProfilePhotoSide = 512

// OriginalMaxSide: the kept original of a profile photo is scaled down to at most this many pixels on its long side.
const OriginalMaxSide = 2000

// MinCropSide: smallest crop square (original pixels) accepted by Clamp – prevents absurd zoom levels.
const MinCropSide = 32

// MaxCropFactor: the crop square may be larger than the image (zoomed out beyond its edges, e.g. a tight portrait
// that should show the whole head) – up to this factor of the image's long side. The area outside the image is
// filled with a blurred, darkened enlargement of the photo (renderSquare).
const MaxCropFactor = 1.5

// maxPixels protects against decompression bombs (e.g. a 20000×20000 PNG of a few KB).
const maxPixels = 40_000_000

var (
	ErrImageTooLarge    = errors.New("bild zu groß")
	ErrImagePlaceholder = errors.New("kein Foto (Platzhalter/Grafik)")
	// ErrNoOriginal: the photo has no stored original (uploaded before originals were kept, or synced photo).
	ErrNoOriginal = errors.New("no original photo")
)

// VersionedPhotoKey: new key per upload so browser caches (media proxy: max-age 1 day) show the new photo.
func VersionedPhotoKey(tenant, user uuid.UUID) string {
	return fmt.Sprintf("%s/photos/%s-%s.jpg", tenant, user, uuid.NewString()[:8])
}

// OriginalKey / CropKey: the original image and its crop sidecar (JSON) are stored next to the square photo under
// keys derived from the photo key – every place that knows the photo key can find (and delete) them.
func OriginalKey(photoKey string) string { return strings.TrimSuffix(photoKey, ".jpg") + ".orig.jpg" }
func CropKey(photoKey string) string     { return strings.TrimSuffix(photoKey, ".jpg") + ".crop.json" }

// IsPhotoSidecar: key of an original or crop sidecar – never served by the media proxy (the original may show
// more than the chosen crop).
func IsPhotoSidecar(key string) bool {
	return strings.HasSuffix(key, ".orig.jpg") || strings.HasSuffix(key, ".crop.json") || strings.HasSuffix(key, ".edit.json")
}

// PhotoCrop: the square cut out of the original, in original pixels.
type PhotoCrop struct {
	X    int `json:"x"`
	Y    int `json:"y"`
	Size int `json:"size"`
}

// PhotoMeta: crop sidecar content (crop + dimensions of the original).
type PhotoMeta struct {
	Crop   PhotoCrop `json:"crop"`
	Width  int       `json:"width"`
	Height int       `json:"height"`
}

// CenterCrop: the largest centered square of a w×h image.
func CenterCrop(w, h int) PhotoCrop {
	n := min(w, h)
	return PhotoCrop{X: (w - n) / 2, Y: (h - n) / 2, Size: n}
}

// Clamp fits the crop to a w×h image: size between MinCropSide and MaxCropFactor × the long side; on each axis
// either the square lies inside the image or the image lies inside the square (padding only where the image is
// too small, never an arbitrary empty area).
func (c PhotoCrop) Clamp(w, h int) PhotoCrop {
	c.Size = max(min(c.Size, int(MaxCropFactor*float64(max(w, h)))), min(MinCropSide, w, h))
	axis := func(pos, dim int) int {
		if c.Size <= dim {
			return max(0, min(pos, dim-c.Size))
		}
		return max(dim-c.Size, min(pos, 0))
	}
	c.X, c.Y = axis(c.X, w), axis(c.Y, h)
	return c
}

// Padded: the crop reaches beyond the image (renderSquare fills the rest).
func (c PhotoCrop) Padded(w, h int) bool {
	return c.X < 0 || c.Y < 0 || c.X+c.Size > w || c.Y+c.Size > h
}

// decodePhoto decodes JPEG/PNG/WebP with the bomb check, scales it down to at most maxSide pixels on the long side
// (0 = keep) and applies the EXIF orientation afterwards (phones store portrait photos as rotated landscape images
// plus an orientation tag; Go's decoder ignores the tag). Returns the image and the scale factor applied.
func decodePhoto(data []byte, maxSide int) (image.Image, float64, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, 0, fmt.Errorf("bild nicht lesbar: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > maxPixels {
		return nil, 0, ErrImageTooLarge
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, 0, fmt.Errorf("bild nicht lesbar: %w", err)
	}
	f := 1.0
	b := src.Bounds()
	if w, h := b.Dx(), b.Dy(); maxSide > 0 && max(w, h) > maxSide {
		nw, nh := maxSide, h*maxSide/w
		if h > w {
			nw, nh = w*maxSide/h, maxSide
		}
		dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
		f = float64(maxSide) / float64(max(w, h))
		src = dst
	}
	return applyOrientation(src, exifOrientation(data)), f, nil
}

// renderSquare scales the crop of src to side×side (never up) and encodes it as JPEG. A crop beyond the image gets
// a blurred, darkened enlargement of the photo as background around the sharp image.
func renderSquare(src image.Image, c PhotoCrop, side int) ([]byte, error) {
	b := src.Bounds()
	out := min(side, c.Size)
	dst := image.NewRGBA(image.Rect(0, 0, out, out))
	if c.Padded(b.Dx(), b.Dy()) {
		drawBlurredBackground(dst, src)
		k := float64(out) / float64(c.Size)
		at := image.Rect(int(math.Round(float64(-c.X)*k)), int(math.Round(float64(-c.Y)*k)),
			int(math.Round(float64(b.Dx()-c.X)*k)), int(math.Round(float64(b.Dy()-c.Y)*k)))
		draw.CatmullRom.Scale(dst, at, src, b, draw.Over, nil)
	} else {
		r := image.Rect(b.Min.X+c.X, b.Min.Y+c.Y, b.Min.X+c.X+c.Size, b.Min.Y+c.Y+c.Size)
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, r, draw.Src, nil)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 85}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// drawBlurredBackground fills dst with src scaled to cover it, blurred (scaled down to a few pixels and up again)
// and darkened a little so the sharp photo stands out.
func drawBlurredBackground(dst *image.RGBA, src image.Image) {
	b := src.Bounds()
	const tiny = 12
	sw, sh := tiny, max(1, tiny*b.Dy()/max(1, b.Dx()))
	if b.Dy() > b.Dx() {
		sw, sh = max(1, tiny*b.Dx()/max(1, b.Dy())), tiny
	}
	small := image.NewRGBA(image.Rect(0, 0, sw, sh))
	draw.ApproxBiLinear.Scale(small, small.Bounds(), src, b, draw.Src, nil)
	// cover: the small image scaled so that it fills dst completely (centred)
	d := dst.Bounds()
	f := max(float64(d.Dx())/float64(sw), float64(d.Dy())/float64(sh))
	cw, ch := int(math.Ceil(float64(sw)*f)), int(math.Ceil(float64(sh)*f))
	at := image.Rect((d.Dx()-cw)/2, (d.Dy()-ch)/2, (d.Dx()-cw)/2+cw, (d.Dy()-ch)/2+ch)
	draw.BiLinear.Scale(dst, at, small, small.Bounds(), draw.Src, nil)
	for i := 0; i+3 < len(dst.Pix); i += 4 {
		dst.Pix[i], dst.Pix[i+1], dst.Pix[i+2] = dst.Pix[i]*4/5, dst.Pix[i+1]*4/5, dst.Pix[i+2]*4/5
	}
}

// SquarePhoto decodes JPEG/PNG/WebP, center-crops to a square, scales down to side×side (never up)
// and re-encodes as JPEG – EXIF/GPS metadata is dropped in the process.
func SquarePhoto(data []byte, side int) ([]byte, error) {
	p, err := PreparePhoto(data, nil)
	if err != nil {
		return nil, err
	}
	if side == ProfilePhotoSide {
		return p.Square, nil
	}
	src, _, err := decodePhoto(p.Original, 0)
	if err != nil {
		return nil, err
	}
	return renderSquare(src, p.Meta.Crop, side)
}

// PreparedPhoto: an upload turned into the kept original (oriented, ≤ OriginalMaxSide, JPEG without metadata),
// its crop and the rendered square profile photo.
type PreparedPhoto struct {
	Original []byte
	Square   []byte
	Meta     PhotoMeta
}

// PreparePhoto normalizes an upload. crop is in pixels of the (orientation-corrected) uploaded image; nil = centered
// square. Placeholder images (initials graphics) are rejected.
func PreparePhoto(data []byte, crop *PhotoCrop) (PreparedPhoto, error) {
	var p PreparedPhoto
	src, f, err := decodePhoto(data, OriginalMaxSide)
	if err != nil {
		return p, err
	}
	if IsPlaceholderPhoto(src) {
		return p, ErrImagePlaceholder
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	c := CenterCrop(w, h)
	if crop != nil { // crop is in pixels of the upload: follow the downscale
		c = PhotoCrop{X: int(float64(crop.X) * f), Y: int(float64(crop.Y) * f), Size: int(float64(crop.Size)*f + 0.5)}.Clamp(w, h)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, src, &jpeg.Options{Quality: 88}); err != nil {
		return p, err
	}
	sq, err := renderSquare(src, c, ProfilePhotoSide)
	if err != nil {
		return p, err
	}
	return PreparedPhoto{Original: buf.Bytes(), Square: sq, Meta: PhotoMeta{Crop: c, Width: w, Height: h}}, nil
}

// Recrop renders a new square from a stored original (see PreparePhoto) with the given crop (clamped).
func Recrop(original []byte, crop PhotoCrop) ([]byte, PhotoMeta, error) {
	src, _, err := decodePhoto(original, 0)
	if err != nil {
		return nil, PhotoMeta{}, err
	}
	b := src.Bounds()
	m := PhotoMeta{Crop: crop.Clamp(b.Dx(), b.Dy()), Width: b.Dx(), Height: b.Dy()}
	sq, err := renderSquare(src, m.Crop, ProfilePhotoSide)
	return sq, m, err
}

// PutPhoto stores a prepared photo under key: original + crop sidecar first, the square last. withOriginal=false
// stores only the square (e.g. admin override photos, which have no crop editor). On error, written files are removed.
func PutPhoto(ctx context.Context, st Store, key string, p PreparedPhoto, withOriginal bool) error {
	if withOriginal && len(p.Original) > 0 {
		meta, _ := json.Marshal(p.Meta)
		if err := st.Put(ctx, OriginalKey(key), p.Original, "image/jpeg"); err != nil {
			return err
		}
		if err := st.Put(ctx, CropKey(key), meta, "application/json"); err != nil {
			DeletePhoto(ctx, st, key)
			return err
		}
	}
	if err := st.Put(ctx, key, p.Square, "image/jpeg"); err != nil {
		DeletePhoto(ctx, st, key)
		return err
	}
	return nil
}

// DeletePhoto removes a photo together with its original and crop sidecar (missing files are fine).
func DeletePhoto(ctx context.Context, st Store, key string) error {
	err := st.Delete(ctx, key)
	_ = st.Delete(ctx, OriginalKey(key))
	_ = st.Delete(ctx, CropKey(key))
	return err
}

// LoadOriginal reads the original and crop of a photo; ErrNoOriginal if the photo has none.
func LoadOriginal(ctx context.Context, st Store, key string) ([]byte, PhotoMeta, error) {
	var m PhotoMeta
	read := func(k string, limit int64) ([]byte, error) {
		rc, _, _, err := st.Get(ctx, k)
		if err != nil {
			return nil, ErrNoOriginal
		}
		defer rc.Close()
		return io.ReadAll(io.LimitReader(rc, limit))
	}
	raw, err := read(CropKey(key), 1<<16)
	if err != nil {
		return nil, m, err
	}
	if err := json.Unmarshal(raw, &m); err != nil || m.Width <= 0 || m.Height <= 0 {
		return nil, m, ErrNoOriginal
	}
	orig, err := read(OriginalKey(key), 32<<20)
	if err != nil {
		return nil, m, err
	}
	return orig, m, nil
}

// ---- EXIF orientation ----

// exifOrientation returns the EXIF orientation tag (1–8) of a JPEG, 1 if absent or not a JPEG.
func exifOrientation(data []byte) int {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 1
	}
	i := 2
	for i+4 <= len(data) {
		if data[i] != 0xFF {
			return 1
		}
		marker := data[i+1]
		if marker == 0xDA || marker == 0xD9 { // start of scan / end: no EXIF before the image data
			return 1
		}
		n := int(data[i+2])<<8 | int(data[i+3])
		if n < 2 || i+2+n > len(data) {
			return 1
		}
		seg := data[i+4 : i+2+n]
		if marker == 0xE1 && len(seg) > 14 && string(seg[:6]) == "Exif\x00\x00" {
			return tiffOrientation(seg[6:])
		}
		i += 2 + n
	}
	return 1
}

func tiffOrientation(t []byte) int {
	if len(t) < 8 {
		return 1
	}
	var u16 func([]byte) int
	var u32 func([]byte) int
	switch string(t[:2]) {
	case "II":
		u16 = func(b []byte) int { return int(b[0]) | int(b[1])<<8 }
		u32 = func(b []byte) int { return u16(b) | u16(b[2:])<<16 }
	case "MM":
		u16 = func(b []byte) int { return int(b[0])<<8 | int(b[1]) }
		u32 = func(b []byte) int { return u16(b)<<16 | u16(b[2:]) }
	default:
		return 1
	}
	off := u32(t[4:])
	if off < 8 || off+2 > len(t) {
		return 1
	}
	count := u16(t[off:])
	for k := 0; k < count; k++ {
		e := off + 2 + k*12
		if e+12 > len(t) {
			return 1
		}
		if u16(t[e:]) == 0x0112 {
			if o := u16(t[e+8:]); o >= 1 && o <= 8 {
				return o
			}
			return 1
		}
	}
	return 1
}

// applyOrientation transforms img so it is displayed upright (EXIF orientation 2–8).
func applyOrientation(img image.Image, o int) image.Image {
	if o <= 1 || o > 8 {
		return img
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var dx, dy int
			switch o {
			case 2: // mirrored horizontally
				dx, dy = w-1-x, y
			case 3: // rotated 180°
				dx, dy = w-1-x, h-1-y
			case 4: // mirrored vertically
				dx, dy = x, h-1-y
			case 5: // transposed
				dx, dy = y, x
			case 6: // rotate 90° clockwise to display
				dx, dy = h-1-y, x
			case 7: // transverse
				dx, dy = h-1-y, w-1-x
			case 8: // rotate 90° counter-clockwise to display
				dx, dy = y, w-1-x
			}
			dst.Set(dx, dy, img.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return dst
}

// ---- automatic crop from the detected face ----

// FaceBox: a detected face in pixels of the original (box + centre between the eyes).
type FaceBox struct {
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	W    float64 `json:"w"`
	H    float64 `json:"h"`
	EyeX float64 `json:"eyeX"`
	EyeY float64 `json:"eyeY"`
}

// auto crop geometry: the face box takes AutoCropFaceShare of the square's height, the eyes sit at AutoCropEyeLine
// of its height – so all auto-cropped photos show the face at about the same size and position.
const (
	AutoCropFaceShare = 0.5
	AutoCropEyeLine   = 0.42
	// AutoCropMaxPad: a tight portrait (face too large for the share) is padded at most this factor beyond the
	// image's short side – a little air around the head instead of a wide blurred frame
	AutoCropMaxPad = 1.15
)

// AutoCropParams: tunable auto crop geometry (per tenant: TenantSettings.AutoCrop, admin page "Auto-Zuschnitt").
//   - FaceShare: share of the square's height taken by the face box (larger = zoomed in closer)
//   - EyeLine: height of the eyes in the square, from the top (smaller = eyes higher up, more body below)
//   - MaxPad: a tight portrait is padded at most this factor beyond the image's short side
type AutoCropParams struct {
	FaceShare float64 `json:"faceShare"`
	EyeLine   float64 `json:"eyeLine"`
	MaxPad    float64 `json:"maxPad"`
}

// DefaultAutoCrop: the built-in geometry (tenants without their own setting).
var DefaultAutoCrop = AutoCropParams{FaceShare: AutoCropFaceShare, EyeLine: AutoCropEyeLine, MaxPad: AutoCropMaxPad}

// AutoCropRange: allowed [min, max] of one parameter.
type AutoCropRange [2]float64

// AutoCropRangeSet: allowed ranges of all parameters (JSON like AutoCropParams).
type AutoCropRangeSet struct {
	FaceShare AutoCropRange `json:"faceShare"`
	EyeLine   AutoCropRange `json:"eyeLine"`
	MaxPad    AutoCropRange `json:"maxPad"`
}

// AutoCropRanges: allowed parameter ranges (the admin sliders use the same limits).
var AutoCropRanges = AutoCropRangeSet{
	FaceShare: AutoCropRange{0.2, 0.9},
	EyeLine:   AutoCropRange{0.25, 0.6},
	MaxPad:    AutoCropRange{1.0, 1.5},
}

func (r AutoCropRange) has(v float64) bool { return !math.IsNaN(v) && v >= r[0] && v <= r[1] }
func (r AutoCropRange) clamp(v float64) float64 {
	if math.IsNaN(v) {
		return r[0]
	}
	return max(r[0], min(v, r[1]))
}

// Valid: every parameter within AutoCropRanges.
func (p AutoCropParams) Valid() bool {
	return AutoCropRanges.FaceShare.has(p.FaceShare) && AutoCropRanges.EyeLine.has(p.EyeLine) && AutoCropRanges.MaxPad.has(p.MaxPad)
}

// Clamp fits every parameter into AutoCropRanges.
func (p AutoCropParams) Clamp() AutoCropParams {
	return AutoCropParams{
		FaceShare: AutoCropRanges.FaceShare.clamp(p.FaceShare),
		EyeLine:   AutoCropRanges.EyeLine.clamp(p.EyeLine),
		MaxPad:    AutoCropRanges.MaxPad.clamp(p.MaxPad),
	}
}

// AutoCrop: the square crop of a w×h original around the face with the default geometry (AutoCropWith).
func AutoCrop(w, h int, f FaceBox) PhotoCrop { return AutoCropWith(w, h, f, DefaultAutoCrop) }

// AutoCropWith: the square crop of a w×h original around the face; a tight portrait is padded a little (at most
// p.MaxPad × the short side, never less than the face) instead of cutting the head off. Parameters outside
// AutoCropRanges are clamped.
func AutoCropWith(w, h int, f FaceBox, p AutoCropParams) PhotoCrop {
	p = p.Clamp()
	size := min(f.H/p.FaceShare, max(p.MaxPad*float64(min(w, h)), f.H))
	x := f.EyeX - size/2
	y := f.EyeY - p.EyeLine*size
	c := PhotoCrop{X: int(math.Round(x)), Y: int(math.Round(y)), Size: int(math.Round(size))}.Clamp(w, h)
	// padded axis: the image in the middle (even margins) rather than wherever the face pushed it to
	if c.Size > w {
		c.X = (w - c.Size) / 2
	}
	if c.Size > h {
		c.Y = (h - c.Size) / 2
	}
	return c
}

// MainFace picks the face to crop to: the largest one (group photos: the person in front).
func MainFace(faces []FaceBox) (FaceBox, bool) {
	best, ok := FaceBox{}, false
	for _, f := range faces {
		if !ok || f.W*f.H > best.W*best.H {
			best, ok = f, true
		}
	}
	return best, ok
}
