package avatar

import (
	"bytes"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

var allTops = []string{"suit", "shirt", "polo", "sweater", "cardigan", "tshirt", "blouse", "dress", "vest", "turtleneck", "labcoat", "uniform", ""}
var allGlasses = []string{"", "round", "square", "rect", "cateye", "sun", "thick"}
var allBeards = []string{"", "stubble", "full", "goatee", "mustache", "chin", "five"}
var allHats = []string{"", "cap", "beanie", "hardhat", "chef", "police"}
var allFaces = []string{"oval", "round", "long", "square", "heart"}

func TestRenderAllOptions(t *testing.T) {
	for _, style := range []string{StyleFlat, StyleCartoon} {
		for i, h := range append(HairStyles, "", "short") {
			s := Spec{Style: style, Seed: h, Hair: h,
				Top: allTops[i%len(allTops)], Glasses: allGlasses[i%len(allGlasses)], Beard: allBeards[i%len(allBeards)],
				Hat: allHats[i%len(allHats)], Face: allFaces[i%len(allFaces)], Tie: "#223344", Necklace: "#ffffff",
				Earrings: "#ddaa33", Blush: i%2 == 0, Freck: i%3 == 0, Mole: i%4 == 0, Age: 40 + i*3,
				Eyes: []string{"", "narrow", "big", "sleepy", "wide"}[i%5], Mouth: []string{"", "grin", "flat", "smirk", "open", "frown"}[i%6],
				Brows: []string{"", "thick", "thin", "angry", "raised"}[i%5], Nose: []string{"", "big", "small", "long"}[i%4], Lips: "#aa3344"}
			img := Render(s, 120)
			if img.Bounds().Dx() != 120 {
				t.Fatalf("size %v", img.Bounds())
			}
		}
		for _, top := range allTops {
			Render(Spec{Style: style, Top: top, Bow: true}, 64)
		}
	}
}

func TestDeterministicAndJPEG(t *testing.T) {
	s := Spec{Seed: "det", Hair: "side_part", Top: "suit", Tie: "#7a1f2b", TopC: "#2d3a55"}
	a, b := Render(s, 200), Render(s, 200)
	if !bytes.Equal(a.Pix, b.Pix) {
		t.Fatal("not deterministic")
	}
	data, err := JPEG(s, 400)
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() != 400 || img.Bounds().Dy() != 400 {
		t.Fatalf("jpeg size %v", img.Bounds())
	}
}

// SampleFlat / SampleCartoon: reference specs (also used for the contact sheets).
var SampleFlat = []Spec{
	{Seed: "a", Hair: "side_part", HairC: "#2b1d16", Top: "suit", TopC: "#2d3a55", Tie: "#7a1f2b", Mouth: "grin", Face: "oval"},
	{Seed: "b", Hair: "bald", Skin: "#e3a987", Top: "shirt", TopC: "#c9d6e8", Tie: "#2f3b4c", Glasses: "rect", Face: "round", Brows: "thick", BeardC: "#6b5a4a", Age: 50},
	{Seed: "c", Hair: "long", HairC: "#9a4a25", Top: "cardigan", TopC: "#6f8f6a", ShirtC: "#f2efe6", Face: "heart", Lips: "#c0606a", Blush: true},
	{Seed: "d", Hair: "bun", HairC: "#e2c483", Top: "blouse", TopC: "#e8e2f0", Necklace: "#f4f1e8", Face: "long", Lips: "#b5485a", Brows: "thin", Mouth: "flat"},
	{Seed: "e", Hair: "receding", HairC: "#5a4632", Glasses: "square", Top: "shirt", TopC: "#d6b04a", Tie: "#6b4a2b", Face: "long", Mouth: "smirk"},
	{Seed: "f", Hair: "short", HairC: "#3a2a1e", Beard: "full", Hat: "cap", HatC: "#2f4f8f", Top: "vest", Face: "square", Skin: "#d9a07a"},
	{Seed: "g", Hair: "buzz", HairC: "#1a1a1a", Skin: "#7b4f35", Glasses: "rect", Top: "suit", TopC: "#3b3f45", Tie: "#284a7a", Face: "oval"},
	{Seed: "h", Hair: "long_straight", HairC: "#15110f", Skin: "#b9805c", Top: "blouse", TopC: "#d24d57", Earrings: "#e6c35c", Lips: "#9e3b4a", Face: "oval"},
	{Seed: "i", Hair: "curly", HairC: "#4a2e1f", Top: "sweater", TopC: "#c7663f", Freck: true, Face: "round"},
	{Seed: "j", Hair: "slick", HairC: "#222222", Top: "turtleneck", TopC: "#1f1f24", Face: "square", Brows: "angry", Mouth: "flat"},
	{Seed: "k", Hair: "bob", HairC: "#3b2a20", Top: "dress", TopC: "#2f6d8f", Necklace: "#e6c35c", Lips: "#c0606a"},
	{Seed: "l", Hair: "afro", HairC: "#1d1411", Skin: "#6a4330", Top: "polo", TopC: "#e3a33b", Mouth: "grin"},
	{Seed: "m", Hair: "bald_sides", HairC: "#9a9a9a", Glasses: "round", Beard: "mustache", BeardC: "#9a9a9a", Top: "cardigan", TopC: "#8a6a4a", ShirtC: "#e8e4d8", Age: 72},
	{Seed: "n", Hair: "messy", HairC: "#6b4a2a", Beard: "stubble", Top: "tshirt", TopC: "#5d7a8c", Eyes: "sleepy"},
	{Seed: "o", Hair: "ponytail", HairC: "#c08a3e", Top: "polo", TopC: "#3d7a5a", Glasses: "cateye", Lips: "#b5485a"},
	{Seed: "p", Hair: "flattop", HairC: "#2b2b2b", Hat: "", Top: "uniform", Beard: "goatee", Skin: "#c68a63"},
	{Seed: "q", Hair: "wavy", HairC: "#6a3b22", Top: "labcoat", Glasses: "thick"},
	{Seed: "r", Hair: "updo", HairC: "#b0b0b0", Top: "blouse", TopC: "#7a5a8a", Necklace: "#f4f1e8", Age: 68, Glasses: "cateye"},
	{Seed: "s", Hair: "spiky", HairC: "#d8b04a", Top: "tshirt", TopC: "#222831", Mouth: "open"},
	{Seed: "t", Hair: "pixie", HairC: "#2b1d16", Top: "sweater", TopC: "#9bb7d4", ShirtC: "#ffffff", Earrings: "#cccccc"},
	{Seed: "u", Hair: "combover", HairC: "#5a4632", Top: "suit", TopC: "#5a4a3a", Bow: true, Tie: "#a33", Beard: "chin"},
	{Seed: "v", Hair: "medium", HairC: "#8a6a4a", Hat: "beanie", Top: "tshirt", TopC: "#556b2f"},
	{Seed: "w", Hair: "curly_short", HairC: "#2a1a12", Skin: "#8d5a3b", Hat: "hardhat", Top: "vest", TopC: "#ff8a1f"},
	{Seed: "x", Hair: "mohawk", HairC: "#7a2f8f", Top: "tshirt", TopC: "#111", Glasses: "sun"},
}

var SampleCartoon = []Spec{
	{Style: StyleCartoon, Seed: "c1", Hair: "messy", HairC: "#5e4028", Beard: "stubble", Top: "uniform", TopC: "#3a6a4a", Hat: "cap", HatC: "#3a6a4a", Nose: "big", Mouth: "grin"},
	{Style: StyleCartoon, Seed: "c2", Hair: "beehive", HairC: "#8a4526", Top: "dress", TopC: "#5a8ad8", Necklace: "#f4f1e8", Bg: "#f6e7b8"},
	{Style: StyleCartoon, Seed: "c3", Hair: "spiky", HairC: "#5e4028", Top: "tshirt", TopC: "#e05a3a", Mouth: "open", Eyes: "big"},
	{Style: StyleCartoon, Seed: "c4", Hair: "spikes", HairC: "#d9b56e", Top: "dress", TopC: "#f07c2a"},
	{Style: StyleCartoon, Seed: "c5", Hair: "bald_sides", HairC: "#e6e6e6", Beard: "full", BeardC: "#e6e6e6", Top: "sweater", TopC: "#2f4f7f", Age: 80, Mouth: "grin"},
	{Style: StyleCartoon, Seed: "c6", Hair: "poodle", HairC: "#d86a8a", Top: "blouse", TopC: "#6a4aa0", Earrings: "#f2c230", Mouth: "grin"},
	{Style: StyleCartoon, Seed: "c7", Hair: "afro", HairC: "#5e4028", Glasses: "thick", Top: "labcoat", ShirtC: "#c86a2a", Mouth: "open", Brows: "raised"},
	{Style: StyleCartoon, Seed: "c8", Hair: "combover", HairC: "#3a2719", Top: "suit", TopC: "#2a2a3a", Tie: "#c03030", Age: 60, Mouth: "grin"},
	{Style: StyleCartoon, Seed: "c9", Hair: "side_part", HairC: "#8a6a45", Glasses: "thick", Top: "shirt", TopC: "#e8e8e8", Bow: true, Tie: "#c03030", Mouth: "flat"},
	{Style: StyleCartoon, Seed: "c10", Hair: "flattop", HairC: "#9b9a98", Beard: "mustache", Top: "shirt", TopC: "#d8d0b8", Brows: "thick", Mouth: "frown", Face: "square"},
	{Style: StyleCartoon, Seed: "c11", Hair: "short", HairC: "#3b3fa0", Hat: "police", Top: "uniform", Beard: "five", Face: "round"},
	{Style: StyleCartoon, Seed: "c12", Hair: "curly", HairC: "#3fae4f", Skin: "#ffffff", Nose: "big", Top: "shirt", TopC: "#b4dcf0", Bow: true, Tie: "#e8452c", Mouth: "grin", Lips: "#e8452c"},
	{Style: StyleCartoon, Seed: "c13", Hair: "slick", HairC: "#1a1a1a", Skin: "#b9805c", Beard: "goatee", Top: "suit", TopC: "#5a2a6a", Bow: true, Tie: "#e0b030", Mouth: "smirk"},
	{Style: StyleCartoon, Seed: "c14", Hair: "updo", HairC: "#6b4a2a", Top: "blouse", TopC: "#5f8f4a", Lips: "#c0392b", Eyes: "sleepy", Mouth: "smirk"},
	{Style: StyleCartoon, Seed: "c15", Hair: "curly_short", HairC: "#8a4526", Top: "tshirt", TopC: "#f2c0d0", Eyes: "big", Baby: true},
	{Style: StyleCartoon, Seed: "c16", Hair: "buzz", HairC: "#1a1a1a", Skin: "#6e4429", Beard: "chin", BeardC: "#1a1a1a", Top: "uniform", TopC: "#3a6a4a"},
}

func TestContactSheets(t *testing.T) {
	dir := os.Getenv("AVATAR_SHEET_DIR")
	if dir == "" {
		t.Skip("AVATAR_SHEET_DIR not set")
	}
	write := func(name string, specs []Spec) {
		const cell, cols = 260, 6
		rows := (len(specs) + cols - 1) / cols
		sheet := image.NewRGBA(image.Rect(0, 0, cols*cell, rows*cell))
		for i, s := range specs {
			img := Render(s, cell-6)
			x, y := (i%cols)*cell+3, (i/cols)*cell+3
			draw.Draw(sheet, image.Rect(x, y, x+cell-6, y+cell-6), img, image.Point{}, draw.Src)
		}
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, sheet); err != nil {
			t.Fatal(err)
		}
	}
	write("avatars-flat.png", SampleFlat)
	write("avatars-cartoon.png", SampleCartoon)
	var misc []Spec
	for i, h := range HairStyles {
		misc = append(misc, Spec{Seed: h, Hair: h, HairC: []string{"#3b2a20", "#9a4a25", "#e2c483", "#1a1a1a"}[i%4],
			Top: allTops[i%len(allTops)], Hat: []string{"", "chef", "", "police", "", "", ""}[i%7], Beard: allBeards[i%len(allBeards)],
			Glasses: allGlasses[(i+2)%len(allGlasses)], Face: allFaces[i%len(allFaces)], Tie: []string{"", "#7a1f2b"}[i%2]})
	}
	write("avatars-misc.png", misc)
}
