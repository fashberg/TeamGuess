package storage

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
)

// Sepia re-encodes a JPEG/PNG image in sepia tones (old-photo look for the deceased great-grandparents of
// the demo family). The input must already be normalized (NormalizeImage) – no size checks here.
func Sepia(data []byte) ([]byte, error) {
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("bild nicht lesbar: %w", err)
	}
	b := src.Bounds()
	dst := image.NewRGBA(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := src.At(x, y).RGBA()
			grey := (299*float64(r>>8) + 587*float64(g>>8) + 114*float64(bl>>8)) / 1000
			dst.Set(x, y, color.RGBA{clamp8(grey * 1.07), clamp8(grey * 0.87), clamp8(grey * 0.68), 255})
		}
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 85}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func clamp8(v float64) uint8 {
	if v > 255 {
		return 255
	}
	if v < 0 {
		return 0
	}
	return uint8(v)
}
