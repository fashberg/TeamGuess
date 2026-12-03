package storage

import (
	"image"
	"image/color"
	"math/rand/v2"
	"testing"
)

func TestPlaceholderDetection(t *testing.T) {
	// initials image: single color + some "text"
	ph := image.NewRGBA(image.Rect(0, 0, 200, 200))
	for x := 0; x < 200; x++ {
		for y := 0; y < 200; y++ {
			c := color.RGBA{240, 210, 220, 255}
			if x > 60 && x < 140 && y > 80 && y < 120 && (x/8)%2 == 0 {
				c = color.RGBA{110, 30, 60, 255}
			}
			ph.Set(x, y, c)
		}
	}
	if !IsPlaceholderPhoto(ph) {
		t.Fatal("placeholder not detected")
	}
	// "photo": gradient + noise → many colors
	photo := image.NewRGBA(image.Rect(0, 0, 200, 200))
	rng := rand.New(rand.NewPCG(1, 2))
	for x := 0; x < 200; x++ {
		for y := 0; y < 200; y++ {
			photo.Set(x, y, color.RGBA{uint8(x + rng.IntN(30)), uint8(y + rng.IntN(30)), uint8((x+y)/2 + rng.IntN(30)), 255})
		}
	}
	if IsPlaceholderPhoto(photo) {
		t.Fatal("photo misdetected as placeholder")
	}
}
