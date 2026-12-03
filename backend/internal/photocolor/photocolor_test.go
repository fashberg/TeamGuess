package photocolor

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

// photo: background colour around a centre block (face) of another colour; w×h may be non-square.
func photo(t *testing.T, w, h int, bg, fg color.RGBA) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := bg
			if x > w/3 && x < 2*w/3 && y > h/4 && y < 3*h/4 {
				c = fg
			}
			im.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSimilarity(t *testing.T) {
	blue, grey, skin := color.RGBA{40, 80, 200, 255}, color.RGBA{128, 128, 128, 255}, color.RGBA{220, 180, 150, 255}
	sig := func(b []byte) []byte {
		s, err := Signature(b)
		if err != nil || len(s) != Size {
			t.Fatalf("signature: %v %d", err, len(s))
		}
		return s
	}
	a, a2, c := sig(photo(t, 200, 200, blue, skin)), sig(photo(t, 300, 300, blue, skin)), sig(photo(t, 200, 200, grey, skin))
	if s := Similarity(a, a2); s < 0.95 {
		t.Fatalf("same colours at another size: %.2f", s)
	}
	if s := Similarity(a, c); s > 0.6 {
		t.Fatalf("different background too similar: %.2f", s)
	}
	if Similarity(a, nil) != 0 || Similarity(nil, nil) != 0 {
		t.Fatal("missing signature must score 0")
	}
	// non-square: only the centred square counts (wide grey margins left/right are cut off like in the app)
	if _, err := Signature(photo(t, 400, 200, blue, skin)); err != nil {
		t.Fatal(err)
	}
	if _, err := Signature([]byte("nope")); err == nil {
		t.Fatal("garbage decoded")
	}
}
