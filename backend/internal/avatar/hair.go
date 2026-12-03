package avatar

import (
	"image/color"
	"math"
)

// capFrame: hair cap = outer outline (left side at depth, arc over the top, right side at depth) followed by
// the hairline from right to left.
func capFrame(g geo, kx, ky, depth float64, hairline []pt) []pt {
	out := []pt{g.p(-kx*0.99, depth)}
	out = append(out, arc(g.cx, g.cy, g.rx*kx, g.ry*ky, math.Pi, 2*math.Pi, 40)...)
	out = append(out, g.p(kx*0.99, depth))
	return append(out, hairline...)
}

// sideX: x factor of the head edge at height y (factor of ry), slightly inside.
func sideX(y float64) float64 {
	if y < 0 {
		return 0.97
	}
	return 0.97 * math.Sqrt(math.Max(0, 1-y*y))
}

// stdLine: symmetric hairline (sideburns down to depth, forehead line at hy).
func stdLine(g geo, depth, hy float64) []pt {
	var r path
	r.to(g.p(sideX(depth), depth))
	r.cub(g.p(0.99, (depth+hy)/2), g.p(0.9, hy), g.p(0.8, hy))
	r.cub(g.p(0.5, hy-0.06), g.p(0.2, hy-0.08), g.p(0, hy-0.08))
	return symm(g, r)
}

// symm completes a right half (right edge → centre) with its mirror image (centre → left edge).
func symm(g geo, right []pt) []pt {
	return append(right, mirror(right, g.cx)[1:]...)
}

func centerPart(g geo, depth, py float64) []pt {
	var r path
	r.to(g.p(sideX(depth)*0.98, depth))
	r.qd(g.p(0.99, depth*0.45), g.p(0.95, -0.15))
	r.cub(g.p(0.8, -0.6), g.p(0.3, py+0.02), g.p(0, py))
	return symm(g, r)
}

func sidePart(g geo, depth float64, low bool) []pt {
	var r path
	r.to(g.p(sideX(depth), depth))
	if low { // long fringe swept over the forehead
		r.cub(g.p(0.99, 0.0), g.p(0.9, -0.2), g.p(0.75, -0.25))
		r.cub(g.p(0.3, -0.32), g.p(-0.05, -0.55), g.p(-0.35, -0.8))
	} else {
		r.cub(g.p(0.99, (depth-0.4)/2), g.p(0.92, -0.42), g.p(0.8, -0.44))
		r.cub(g.p(0.4, -0.5), g.p(0.0, -0.62), g.p(-0.38, -0.82))
	}
	r.cub(g.p(-0.6, -0.62), g.p(-0.82, -0.55), g.p(-0.9, -0.45))
	r.qd(g.p(-0.99, (depth-0.45)/2), g.p(-sideX(depth), depth))
	return r
}

func bangsLine(g geo, depth, hy float64) []pt {
	var r path
	r.to(g.p(sideX(depth)*0.98, depth))
	r.qd(g.p(0.99, hy*0.4), g.p(0.9, hy))
	r.qd(g.p(0.45, hy-0.04), g.p(0, hy-0.03))
	return symm(g, r)
}

// bumps: polygon plus circles along its outline (curly textures); only points above maxY get bumps.
func bumps(poly []pt, r float64, every int, maxY float64) [][]pt {
	out := [][]pt{poly}
	for i := 0; i < len(poly); i += every {
		if poly[i].Y <= maxY {
			out = append(out, circle(poly[i].X, poly[i].Y, r))
		}
	}
	return out
}

func longBack(g geo, wavy bool, bottom float64) []pt {
	var b path
	b.to(arc(g.cx, g.cy, g.rx*1.1, g.ry*1.1, math.Pi, 2*math.Pi, 40)...)
	right := cubic(g.p(1.1, 0), g.p(1.18, 0.7), pt{g.cx + g.rx*1.32, bottom - 0.12}, pt{g.cx + g.rx*1.3, bottom}, 24)
	if wavy {
		for i := range right {
			right[i].X += 0.012 * math.Sin(float64(i)*0.8)
		}
	}
	b.to(right...)
	b.qd(pt{g.cx, bottom + 0.04}, pt{g.cx - g.rx*1.3, bottom})
	b.to(reversed(mirror(right, g.cx))[1:]...)
	return b
}

func drawHair(p *painter, l *look, g geo, layer string) {
	s := l.s
	hc := l.hair
	style := s.Hair
	if style == "" {
		style = "short"
	}
	switch layer {
	case "back":
		switch style {
		case "long", "long_straight", "bangs":
			p.shape(hc, longBack(g, false, 0.88))
		case "wavy":
			p.shape(hc, longBack(g, true, 0.9))
		case "medium":
			p.shape(hc, longBack(g, false, g.cy+g.ry*0.85))
		case "bob":
			b := rrect(g.cx-g.rx*1.22, g.cy-g.ry*1.08, g.cx+g.rx*1.22, g.cy+g.ry*0.82, g.rx*0.7)
			p.shape(hc, b)
		case "curly":
			e := ellipse(g.cx, g.cy+g.ry*0.2, g.rx*1.42, g.ry*1.32, 40)
			p.shape(hc, bumps(e, 0.034, 1, 2)...)
		case "afro":
			e := ellipse(g.cx, g.cy-g.ry*0.3, g.rx*1.55, g.ry*1.12, 44)
			p.shape(hc, bumps(e, 0.032, 1, 2)...)
		case "poodle":
			e := ellipse(g.cx, g.cy-g.ry*0.42, g.rx*1.45, g.ry*0.95, 40)
			p.shape(hc, bumps(e, 0.04, 2, g.cy+g.ry*0.3)...)
		case "ponytail":
			var t path
			t.to(g.p(0.4, -0.9))
			t.cub(g.p(1.5, -0.8), g.p(1.55, 0.3), g.p(1.3, 1.25))
			t.cub(g.p(1.15, 1.0), g.p(1.12, 0.3), g.p(0.9, -0.2))
			p.shape(hc, t)
		case "beehive":
			var c path
			c.to(g.p(-0.8, -0.2))
			c.cub(g.p(-1.0, -1.2), g.p(-0.95, -2.2), g.p(-0.6, -2.75))
			c.cub(g.p(-0.3, -3.05), g.p(0.3, -3.05), g.p(0.6, -2.75))
			c.cub(g.p(0.95, -2.2), g.p(1.0, -1.2), g.p(0.8, -0.2))
			p.shape(hc, c)
			tex := alpha(shade(hc, 0.8), 160)
			if g.cartoon {
				tex = alpha(shade(hc, 0.75), 255)
			}
			for i, y := range []float64{-1.4, -1.9, -2.4} {
				w := 0.55 - 0.08*float64(i)
				p.line(tex, 0.006, quad(g.p(-w, y+0.12), g.p(0, y-0.05), g.p(w, y+0.12), 12))
			}
		}
		return
	case "locks":
		switch style {
		case "long", "long_straight", "wavy", "bangs":
			var lk path
			lk.to(g.p(-1.06, 0.25))
			lk.cub(g.p(-1.16, 0.8), pt{g.cx - g.rx*1.3, 0.84}, pt{g.cx - g.rx*1.32, 0.95})
			if style == "long_straight" || style == "bangs" {
				lk.to(pt{g.cx - g.rx*0.78, 0.96})
			} else {
				lk.qd(pt{g.cx - g.rx*1.05, 1.0}, pt{g.cx - g.rx*0.8, 0.95})
			}
			lk.cub(pt{g.cx - g.rx*0.74, 0.86}, g.p(-0.78, 0.9), g.p(-0.82, 0.55))
			p.shape(hc, lk)
			p.shape(hc, mirror(lk, g.cx))
		}
		return
	}
	// front
	cart := g.cartoon
	switch style {
	case "bald":
		if !cart {
			p.fill(color.NRGBA{255, 255, 255, 45}, ellipse(g.cx-g.rx*0.25, g.cy-g.ry*0.78, g.rx*0.35, g.ry*0.12, 30))
		}
	case "bald_sides", "combover":
		for _, side := range []float64{-1, 1} {
			var t path
			t.to(g.p(side*1.04, -0.42))
			t.qd(g.p(side*1.1, -0.1), g.p(side*1.03, 0.18))
			t.to(g.p(side*0.93, 0.15))
			t.qd(g.p(side*0.92, -0.15), g.p(side*0.82, -0.5))
			p.shape(hc, t)
		}
		if style == "combover" {
			for i := 0; i < 4; i++ {
				y := -0.92 + float64(i)*0.1
				p.line(hc, 0.007, quad(g.p(-0.9, y+0.45), g.p(-0.2, y-0.12), g.p(0.75, y+0.2), 14))
			}
		} else if !cart {
			p.fill(color.NRGBA{255, 255, 255, 45}, ellipse(g.cx-g.rx*0.25, g.cy-g.ry*0.78, g.rx*0.35, g.ry*0.12, 30))
		}
	case "buzz":
		c := mix(hc, l.skin, 0.3)
		p.shape(c, capFrame(g, 1.015, 1.025, 0.08, stdLine(g, 0.08, -0.6)))
	case "short":
		p.shape(hc, capFrame(g, 1.07, 1.12, 0.14, stdLine(g, 0.14, -0.55)))
	case "side_part":
		p.shape(hc, capFrame(g, 1.08, 1.17, 0.14, sidePart(g, 0.14, false)))
		p.line(shade(hc, 0.75), 0.004, quad(g.p(-0.38, -0.84), g.p(-0.41, -0.92), g.p(-0.4, -1.0), 8))
	case "slick":
		p.shape(hc, capFrame(g, 1.05, 1.1, 0.12, stdLine(g, 0.12, -0.62)))
		for i := 0; i < 3; i++ {
			x := -0.35 + float64(i)*0.3
			p.line(alpha(shade(hc, 1.5), 110), 0.005, quad(g.p(x, -0.7), g.p(x+0.05, -0.92), g.p(x+0.2, -1.05), 10))
		}
	case "spiky":
		var o []pt
		n := 13
		for i := 0; i <= 2*n; i++ {
			t := math.Pi + math.Pi*float64(i)/float64(2*n)
			k := 1.06
			if i%2 == 1 && math.Sin(t) < -0.3 {
				k = 1.3
			}
			o = append(o, g.at(t, k))
		}
		poly := append([]pt{g.p(-1.05, 0.12)}, o...)
		poly = append(poly, g.p(1.05, 0.12))
		p.shape(hc, append(poly, stdLine(g, 0.12, -0.5)...))
	case "curly_short":
		c := capFrame(g, 1.08, 1.12, 0.12, stdLine(g, 0.12, -0.5))
		p.shape(hc, bumps(c, 0.028, 3, g.cy-g.ry*0.2)...)
	case "receding":
		var r path
		r.to(g.p(sideX(0.15), 0.15))
		r.cub(g.p(0.99, -0.2), g.p(0.92, -0.45), g.p(0.75, -0.55))
		r.cub(g.p(0.5, -0.92), g.p(0.3, -0.9), g.p(0.2, -0.75))
		r.qd(g.p(0.1, -0.72), g.p(0, -0.76))
		p.shape(hc, capFrame(g, 1.04, 1.07, 0.15, symm(g, r)))
	case "flattop":
		var r path
		r.to(g.p(1.04, 0.12), g.p(1.07, -0.5))
		r.cub(g.p(1.07, -0.85), g.p(0.95, -1.12), g.p(0.75, -1.14))
		r.to(g.p(0, -1.15))
		poly := append(reversed(mirror(r, g.cx))[:len(r)-1], reversed(r)...)
		p.shape(hc, append(poly, stdLine(g, 0.12, -0.55)...))
	case "messy":
		var o []pt
		n := 30
		for i := 0; i <= n; i++ {
			t := math.Pi + math.Pi*float64(i)/float64(n)
			k := 1.08 + 0.06*l.rnd(i)
			if i%5 == 2 && math.Sin(t) < -0.4 {
				k += 0.12
			}
			o = append(o, g.at(t, k))
		}
		poly := append([]pt{g.p(-1.06, 0.14)}, o...)
		poly = append(poly, g.p(1.06, 0.14))
		var r path
		r.to(g.p(sideX(0.14), 0.14))
		r.cub(g.p(0.99, -0.15), g.p(0.9, -0.42), g.p(0.75, -0.4))
		r.to(g.p(0.55, -0.55), g.p(0.4, -0.38), g.p(0.2, -0.55), g.p(0, -0.42))
		p.shape(hc, append(poly, symm(g, r)...))
	case "mohawk":
		p.shape(mix(hc, l.skin, 0.55), capFrame(g, 1.01, 1.02, 0.08, stdLine(g, 0.08, -0.6)))
		var m path
		m.to(g.p(-0.2, -0.7))
		for i := 0; i <= 8; i++ {
			x := -0.2 + 0.05*float64(i)
			y := -1.02 - 0.08*math.Sin(float64(i)/8*math.Pi)
			if i%2 == 1 {
				y -= 0.35
			}
			m.to(g.p(x, y))
		}
		m.to(g.p(0.2, -0.7))
		p.shape(hc, m)
	case "afro":
		c := capFrame(g, 1.06, 1.1, 0.12, stdLine(g, 0.12, -0.5))
		p.shape(hc, bumps(c, 0.025, 3, g.cy-g.ry*0.3)...)
	case "medium":
		p.shape(hc, capFrame(g, 1.1, 1.12, 0.6, sidePart(g, 0.6, true)))
	case "curly":
		c := capFrame(g, 1.12, 1.14, 0.55, centerPart(g, 0.55, -0.85))
		p.shape(hc, bumps(c, 0.028, 3, g.cy+g.ry*0.2)...)
	case "long", "wavy":
		p.shape(hc, capFrame(g, 1.1, 1.12, 0.65, centerPart(g, 0.65, -0.86)))
	case "long_straight":
		p.shape(hc, capFrame(g, 1.1, 1.12, 0.65, sidePart(g, 0.65, true)))
	case "bangs":
		p.shape(hc, capFrame(g, 1.1, 1.12, 0.6, bangsLine(g, 0.6, -0.32)))
	case "bob":
		p.shape(hc, capFrame(g, 1.14, 1.12, 0.62, bangsLine(g, 0.62, -0.36)))
	case "pixie":
		p.shape(hc, capFrame(g, 1.06, 1.1, 0.2, sidePart(g, 0.2, true)))
	case "bun":
		p.shape(hc, circle(g.cx, g.cy-g.ry*1.17, g.rx*0.4))
		p.shape(hc, capFrame(g, 1.04, 1.06, 0.15, stdLine(g, 0.15, -0.58)))
		if !cart {
			p.line(shade(hc, 0.8), 0.005, arc(g.cx, g.cy-g.ry*1.17, g.rx*0.25, g.rx*0.25, 0.3, 4.5, 16))
		}
	case "ponytail":
		p.shape(hc, capFrame(g, 1.04, 1.06, 0.15, stdLine(g, 0.15, -0.6)))
	case "updo":
		p.shape(hc, ellipse(g.cx, g.cy-g.ry*0.98, g.rx*0.82, g.ry*0.36, 40))
		p.shape(hc, capFrame(g, 1.05, 1.08, 0.15, sidePart(g, 0.15, false)))
	case "beehive":
		p.shape(hc, capFrame(g, 1.08, 1.12, 0.1, stdLine(g, 0.1, -0.5)))
	case "poodle":
		var r path
		r.to(g.p(sideX(0.3), 0.3))
		r.qd(g.p(0.99, -0.1), g.p(0.85, -0.42))
		r.qd(g.p(0.6, -0.62), g.p(0.35, -0.48))
		r.qd(g.p(0.15, -0.6), g.p(0, -0.5))
		c := capFrame(g, 1.15, 1.18, 0.3, symm(g, r))
		p.shape(hc, bumps(c, 0.036, 3, g.cy-g.ry*0.1)...)
	case "spikes":
		// star crown: spikes radiating from the upper head, base hidden inside the face
		var o []pt
		n := 9
		base := -0.45
		o = append(o, g.p(-0.98, base+0.25))
		for i := 0; i <= 2*n; i++ {
			t := math.Pi*1.04 + (math.Pi*0.92)*float64(i)/float64(2*n)
			k := 1.0
			if i%2 == 1 {
				k = 1.55
			}
			o = append(o, g.at(t, k))
		}
		o = append(o, g.p(0.98, base+0.25))
		poly := append(append([]pt{}, o...), g.p(0.6, base), g.p(-0.6, base))
		p.edge(o[1 : len(o)-1])
		p.fill(hc, poly)
	}
}
