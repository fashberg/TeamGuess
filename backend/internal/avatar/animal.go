package avatar

import "image/color"

// drawAnimal: simple pet portrait (head + shoulders) in the same flat/cartoon style as the people.
func drawAnimal(p *painter, l *look, s Spec) {
	fur := hexColor(s.Fur, "#b07a45")
	furB := hexColor(s.FurB, "#"+hexOf(shade(fur, 0.7)))
	ink := l.ink
	white := color.RGBA{0xff, 0xff, 0xff, 255}
	switch s.Animal {
	case "cat":
		// body, pointed ears, round head, lighter muzzle, whiskers
		p.shape(fur, ellipse(0.5, 1.02, 0.3, 0.26, 60))
		p.fill(fur, rrect(0.4, 0.6, 0.6, 0.85, 0.05)) // neck
		for _, side := range []float64{-1, 1} {
			ear := []pt{{0.5 + side*0.08, 0.36}, {0.5 + side*0.2, 0.17}, {0.5 + side*0.23, 0.42}}
			p.shape(fur, ear)
			p.fill(shade(furB, 1.15), []pt{{0.5 + side*0.12, 0.36}, {0.5 + side*0.195, 0.24}, {0.5 + side*0.205, 0.39}})
		}
		p.shape(fur, ellipse(0.5, 0.5, 0.22, 0.19, 60))
		p.shape(furB, ellipse(0.5, 0.585, 0.09, 0.06, 40))
		drawAnimalEyes(p, l, s, 0.47, 0.075, white)
		p.shape(color.RGBA{0xe8, 0x7f, 0x95, 255}, []pt{{0.48, 0.555}, {0.52, 0.555}, {0.5, 0.58}})
		p.line(ink, 0.006, quad(pt{0.5, 0.58}, pt{0.49, 0.61}, pt{0.47, 0.6}, 10))
		p.line(ink, 0.006, quad(pt{0.5, 0.58}, pt{0.51, 0.61}, pt{0.53, 0.6}, 10))
		whisker := shade(white, 0.92)
		if luma(fur) > 160 {
			whisker = shade(ink, 1.6)
		}
		for _, side := range []float64{-1, 1} {
			for i, dy := range []float64{-0.015, 0.01, 0.035} {
				_ = i
				p.line(whisker, 0.004, []pt{{0.5 + side*0.08, 0.585 + dy*0.4}, {0.5 + side*0.27, 0.565 + dy}})
			}
		}
	default: // dog: long snout, floppy ears, collar
		p.shape(fur, ellipse(0.5, 1.02, 0.3, 0.26, 60))
		p.fill(fur, rrect(0.41, 0.55, 0.59, 0.85, 0.05)) // neck
		p.shape(color.RGBA{0xd2, 0x3a, 0x2f, 255}, rrect(0.32, 0.74, 0.68, 0.79, 0.02))
		p.shape(color.RGBA{0xf2, 0xc2, 0x3a, 255}, circle(0.5, 0.81, 0.025))
		p.shape(fur, ellipse(0.5, 0.45, 0.17, 0.18, 60))
		p.shape(fur, ellipse(0.5, 0.6, 0.11, 0.12, 50)) // snout
		for _, side := range []float64{-1, 1} {
			var ear path
			ear.to(pt{0.5 + side*0.12, 0.31})
			ear.qd(pt{0.5 + side*0.3, 0.3}, pt{0.5 + side*0.25, 0.56})
			ear.qd(pt{0.5 + side*0.17, 0.5}, pt{0.5 + side*0.14, 0.36})
			p.shape(furB, ear)
		}
		drawAnimalEyes(p, l, s, 0.42, 0.065, white)
		p.shape(ink, ellipse(0.5, 0.63, 0.04, 0.028, 30)) // nose
		p.line(ink, 0.006, quad(pt{0.5, 0.66}, pt{0.47, 0.7}, pt{0.44, 0.68}, 10))
		p.line(ink, 0.006, quad(pt{0.5, 0.66}, pt{0.53, 0.7}, pt{0.56, 0.68}, 10))
	}
}

// drawAnimalEyes: two eyes at height y, distance dx from the centre (cartoon: big white eyes with dot pupils).
func drawAnimalEyes(p *painter, l *look, s Spec, y, dx float64, white color.RGBA) {
	r := 0.036
	if s.Style == StyleCartoon {
		r = 0.048
	}
	for _, side := range []float64{-1, 1} {
		x := 0.5 + side*dx
		p.shape(white, circle(x, y, r))
		p.fill(l.ink, circle(x+side*0.004, y+0.004, r*0.32))
	}
}
