// Package photocolor computes a tiny colour signature of a profile photo and compares two of them. Used as the
// colour part (33 %) of the look-alike score for distractors – same background, similar hair colour – independent
// of Gesichts-Match (no face model, no biometrics: 16 average colours of the displayed square).
//
// Signature: the centred square of the photo (what the app shows) averaged onto a 4×4 grid, each cell as CIELAB
// (L 0..100 → 0..255, a/b −128..127 → 0..255): Size bytes.
package photocolor

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	stddraw "image/draw"
	_ "image/jpeg" // decoders
	_ "image/png"
	"math"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	Grid = 4
	Size = Grid * Grid * 3 // bytes of a signature
	work = 32              // intermediate side (8×8 pixels per cell)
)

// Signature of an encoded photo (JPEG/PNG/WebP).
func Signature(img []byte) ([]byte, error) {
	src, _, err := image.Decode(bytes.NewReader(img))
	if err != nil {
		return nil, fmt.Errorf("photocolor: decode: %w", err)
	}
	b := src.Bounds()
	n := min(b.Dx(), b.Dy())
	if n < 1 {
		return nil, errors.New("photocolor: empty image")
	}
	sq := image.Rect(b.Min.X+(b.Dx()-n)/2, b.Min.Y+(b.Dy()-n)/2, 0, 0)
	sq.Max = sq.Min.Add(image.Pt(n, n))
	dst := image.NewRGBA(image.Rect(0, 0, work, work))
	stddraw.Draw(dst, dst.Bounds(), &image.Uniform{C: color.White}, image.Point{}, stddraw.Src)
	draw.BiLinear.Scale(dst, dst.Bounds(), src, sq, draw.Over, nil)
	out := make([]byte, Size)
	cell := work / Grid
	for gy := 0; gy < Grid; gy++ {
		for gx := 0; gx < Grid; gx++ {
			var r, g, bl float64
			for y := gy * cell; y < (gy+1)*cell; y++ {
				for x := gx * cell; x < (gx+1)*cell; x++ {
					p := dst.Pix[y*dst.Stride+x*4:]
					r, g, bl = r+float64(p[0]), g+float64(p[1]), bl+float64(p[2])
				}
			}
			k := float64(cell * cell)
			l, a, bb := lab(r/k, g/k, bl/k)
			i := (gy*Grid + gx) * 3
			out[i], out[i+1], out[i+2] = clamp(l*2.55), clamp(a+128), clamp(bb+128)
		}
	}
	return out, nil
}

// region weights of the grid cells: background (outer columns of the upper three rows), hair (top middle),
// face (centre), clothes (bottom row)
var weights = func() [Grid * Grid]float64 {
	var w [Grid * Grid]float64
	set := func(share float64, cells ...int) {
		for _, c := range cells {
			w[c] = share / float64(len(cells))
		}
	}
	set(0.4, 0, 3, 4, 7, 8, 11) // background
	set(0.3, 1, 2)              // hair
	set(0.15, 5, 6, 9, 10)      // face / skin
	set(0.15, 12, 13, 14, 15)   // clothes
	return w
}()

// maxDelta: colour distance (CIE76 ΔE) at which a cell counts as completely different.
const maxDelta = 50.0

// Similarity of two signatures, 0 (different) .. 1 (same colours); 0 when one is missing/invalid.
func Similarity(a, b []byte) float64 {
	if len(a) != Size || len(b) != Size {
		return 0
	}
	s := 0.0
	for c := 0; c < Grid*Grid; c++ {
		i := c * 3
		dl := (float64(a[i]) - float64(b[i])) / 2.55
		da := float64(a[i+1]) - float64(b[i+1])
		db := float64(a[i+2]) - float64(b[i+2])
		s += weights[c] * math.Max(0, 1-math.Sqrt(dl*dl+da*da+db*db)/maxDelta)
	}
	return s
}

// lab converts sRGB (0..255) to CIELAB (D65).
func lab(r, g, b float64) (l, a, bb float64) {
	lin := func(c float64) float64 {
		c /= 255
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	R, G, B := lin(r), lin(g), lin(b)
	x := (0.4124*R + 0.3576*G + 0.1805*B) / 0.95047
	y := 0.2126*R + 0.7152*G + 0.0722*B
	z := (0.0193*R + 0.1192*G + 0.9505*B) / 1.08883
	f := func(t float64) float64 {
		if t > 0.008856 {
			return math.Cbrt(t)
		}
		return 7.787*t + 16.0/116
	}
	fx, fy, fz := f(x), f(y), f(z)
	return 116*fy - 16, 500 * (fx - fy), 200 * (fy - fz)
}

func clamp(v float64) byte {
	return byte(math.Max(0, math.Min(255, math.Round(v))))
}
