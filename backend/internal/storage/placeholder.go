package storage

import "image"

// PhotoStats returns the share of the most frequent (coarsely quantized) color and the number
// of distinct colors. Generated initials images (Microsoft placeholders) consist of
// a background color plus text → high dominance share, very few colors.
func PhotoStats(img image.Image) (dominant float64, colors int) {
	b := img.Bounds()
	counts := map[uint32]int{}
	total := 0
	step := 1
	if b.Dx() > 120 {
		step = b.Dx() / 120
	}
	for y := b.Min.Y; y < b.Max.Y; y += step {
		for x := b.Min.X; x < b.Max.X; x += step {
			r, g, bl, _ := img.At(x, y).RGBA()
			// 4 bits per channel → drops JPEG noise
			key := (r>>12)<<8 | (g>>12)<<4 | (bl >> 12)
			counts[key]++
			total++
		}
	}
	max := 0
	for _, c := range counts {
		if c > max {
			max = c
		}
		if c*500 >= total { // only count colors with ≥0.2% share
			colors++
		}
	}
	if total == 0 {
		return 0, 0
	}
	return float64(max) / float64(total), colors
}

// IsPlaceholderPhoto detects generated initials/default images.
// Calibrated on real Entra photos: placeholders ~85% dominance / ~10 colors,
// real photos ≤ 37% / ≥ 20 colors → threshold with safety margin.
func IsPlaceholderPhoto(img image.Image) bool {
	dom, colors := PhotoStats(img)
	return dom >= 0.6 && colors <= 16
}
