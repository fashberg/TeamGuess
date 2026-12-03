package seed

import (
	"bytes"
	"image/jpeg"
	"math/rand/v2"
	"testing"
)

// The embedded portrait set is complete (manifest ↔ files, both genders, adults only) and the picker hands out
// every face once, preferring fitting ages.
func TestPortraits(t *testing.T) {
	list := loadPortraits()
	count := map[string]int{}
	for _, p := range list {
		count[p.Gender]++
		if p.Age < 18 {
			t.Errorf("%s: age %d", p.File, p.Age)
		}
		data, err := portraitFS.ReadFile("portraits/" + p.File)
		if err != nil {
			t.Fatalf("%s: %v", p.File, err)
		}
		img, err := jpeg.Decode(bytes.NewReader(data))
		if err != nil || img.Bounds().Dx() != img.Bounds().Dy() {
			t.Fatalf("%s: %v %v", p.File, err, img.Bounds())
		}
	}
	if count["f"] < 50 || count["m"] < 50 {
		t.Fatalf("portraits per gender: %v", count)
	}
	pp := newPortraitPicker(rand.New(rand.NewPCG(1, 2)))
	seen := map[string]bool{}
	if _, ok := pp.pick(true, 75); !ok {
		t.Fatal("no portrait")
	}
	for f := range pp.used {
		for _, p := range list {
			if p.File == f && p.Age < 60 {
				t.Errorf("75-year-old got a %d-year-old face", p.Age)
			}
		}
	}
	n := 1
	for {
		data, ok := pp.pick(true, 0)
		if !ok {
			break
		}
		if seen[string(data)] {
			t.Fatal("portrait handed out twice")
		}
		seen[string(data)] = true
		n++
	}
	if n != count["f"] {
		t.Fatalf("handed out %d of %d", n, count["f"])
	}
}
