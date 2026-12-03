package avatar

import (
	"bytes"
	"hash/fnv"
	"image"
	"image/color"
	"image/jpeg"
	"math"

	"golang.org/x/image/vector"
)

var bgPalette = []string{"#cfe3f0", "#f3d9c6", "#d8ead2", "#e6dcf2", "#f6e7b8", "#d6e4e5", "#f2d0d6", "#dfe7c4", "#d9dcef", "#f0dcc8"}

// geo: head geometry in unit space.
type geo struct {
	cx, cy, rx, ry float64
	eyeY, ex, er   float64 // eye centre line, half distance, eye size
	mouthY         float64
	cartoon        bool
}

func (g geo) at(t, k float64) pt { return pt{g.cx + g.rx*k*math.Cos(t), g.cy + g.ry*k*math.Sin(t)} }
func (g geo) p(x, y float64) pt  { return pt{g.cx + g.rx*x, g.cy + g.ry*y} }

// look: resolved colours of a spec.
type look struct {
	s                            Spec
	skin, skinD, hair, beard     color.RGBA
	top, shirt, ink, line, brows color.RGBA
	rng                          uint64
}

func hash(s string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(s))
	return h.Sum64()
}

// rnd: deterministic pseudo random number in [0,1) for index i.
func (l *look) rnd(i int) float64 {
	x := l.rng + uint64(i)*0x9E3779B97F4A7C15
	x ^= x >> 31
	x *= 0xBF58476D1CE4E5B9
	x ^= x >> 29
	return float64(x%10000) / 10000
}

// Render draws the avatar described by s as a size×size image.
func Render(s Spec, size int) *image.RGBA {
	if size < 16 {
		size = 16
	}
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	cart := s.Style == StyleCartoon
	p := &painter{img: img, ras: vector.NewRasterizer(size, size), n: float64(size), z: 1}
	l := &look{s: s, rng: hash(s.Seed + s.Hair + s.Top)}
	if cart {
		p.ol = 0.0055
		p.olc = color.RGBA{0x1e, 0x1a, 0x17, 255}
		l.skin = hexColor(s.Skin, "#f3cfb3")
	} else {
		l.skin = hexColor(s.Skin, "#e9b48f")
	}
	l.skinD = shade(l.skin, 0.86)
	l.hair = hexColor(s.HairC, "#3b2a20")
	l.beard = hexColor(s.BeardC, "#"+hexOf(l.hair))
	if cart && s.BeardC == "" && s.Beard == "five" {
		l.beard = hexColor("", "#d1b271")
	}
	l.top = hexColor(s.TopC, "#3f5f8a")
	l.shirt = hexColor(s.ShirtC, "#f7f7f5")
	l.ink = color.RGBA{0x2a, 0x22, 0x1f, 255}
	if cart {
		l.ink = color.RGBA{0x1e, 0x1a, 0x17, 255}
	}
	l.line = shade(l.skin, 0.62)
	l.brows = shade(l.hair, 0.85)
	if s.Hair == "bald" || luma(l.hair) > 200 {
		l.brows = shade(l.hair, 0.7)
	}

	// background
	bgDef := bgPalette[hash(s.Seed)%uint64(len(bgPalette))]
	bg := hexColor(s.Bg, bgDef)
	p.fill(bg, rrect(-0.01, -0.01, 1.01, 1.01, 0.001))
	p.fill(shade(bg, 1.18), circle(0.5, 0.47, 0.43))

	if s.Animal != "" {
		drawAnimal(p, l, s)
		return img
	}

	// zoom out for tall hair/hats
	switch {
	case s.Hair == "beehive":
		p.z = 0.74
	case s.Hat == "chef":
		p.z = 0.86
	case s.Hair == "afro" || s.Hair == "poodle" || s.Hat == "police":
		p.z = 0.92
	case s.Hair == "spikes" || s.Hair == "updo" || s.Hair == "bun" || s.Hat == "hardhat":
		p.z = 0.95
	}

	if s.Baby { // small child: the whole figure smaller in the frame
		p.z *= 0.86
	}

	g := faceGeo(s)
	face := facePoly(g, s.Face)

	drawHair(p, l, g, "back")
	drawNeck(p, l, g)
	drawTop(p, l, g)
	drawHair(p, l, g, "locks")
	drawEars(p, l, g)
	p.shape(l.skin, face)
	drawSkinDetails(p, l, g)
	if !cart {
		drawBeard(p, l, g)
	}
	drawNose(p, l, g)
	drawEyes(p, l, g)
	drawBrows(p, l, g)
	drawMouth(p, l, g)
	if cart {
		drawBeard(p, l, g) // cartoon mustaches sit on top of the mouth line
	}
	if s.Baby {
		drawPacifier(p, l, g)
	}
	drawHair(p, l, g, "front")
	drawGlasses(p, l, g)
	drawHat(p, l, g)
	drawJewels(p, l, g)
	return img
}

// JPEG renders the avatar as JPEG (quality 90).
func JPEG(s Spec, size int) ([]byte, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, Render(s, size), &jpeg.Options{Quality: 90}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func hexOf(c color.RGBA) string {
	const d = "0123456789abcdef"
	b := []byte{d[c.R>>4], d[c.R&15], d[c.G>>4], d[c.G&15], d[c.B>>4], d[c.B&15]}
	return string(b)
}

func faceGeo(s Spec) geo {
	g := geo{cx: 0.5, cy: 0.445, rx: 0.185, ry: 0.23}
	switch s.Face {
	case "round":
		g.rx, g.ry = 0.2, 0.215
	case "long":
		g.rx, g.ry = 0.168, 0.248
	case "square":
		g.rx, g.ry = 0.19, 0.225
	case "heart":
		g.rx, g.ry = 0.193, 0.228
	}
	if s.Style == StyleCartoon {
		g.cartoon = true
		g.rx *= 0.95
		g.ry *= 1.06
		g.cy = 0.43
		g.eyeY = g.cy - g.ry*0.1
		g.er = 0.05
		switch s.Eyes {
		case "big", "wide":
			g.er = 0.056
		case "narrow":
			g.er = 0.042
		}
		g.ex = g.er * 1.02
		g.mouthY = g.cy + g.ry*0.6
	} else {
		g.eyeY = g.cy + g.ry*0.02
		g.ex = g.rx * 0.42
		g.er = 0.03
		g.mouthY = g.cy + g.ry*0.6
	}
	if s.Baby { // toddler: head sits low on the shoulders (short neck)
		const d = 0.09
		g.cy, g.eyeY, g.mouthY = g.cy+d, g.eyeY+d, g.mouthY+d
	}
	return g
}

// facePoly: upper half an ellipse, lower half shaped by the face type.
func facePoly(g geo, shape string) []pt {
	sq, taper := 2.0, 0.14
	switch shape {
	case "square":
		sq, taper = 3.2, 0.06
	case "round":
		sq, taper = 2.15, 0.04
	case "heart":
		sq, taper = 2.0, 0.36
	case "long":
		sq, taper = 2.2, 0.18
	}
	if g.cartoon {
		sq, taper = 2.6, 0.06
		if shape == "square" {
			sq = 3.4
		}
	}
	var out []pt
	n := 96
	for i := 0; i < n; i++ {
		t := -math.Pi + 2*math.Pi*float64(i)/float64(n)
		c, s := math.Cos(t), math.Sin(t)
		if s <= 0 {
			out = append(out, pt{g.cx + g.rx*c, g.cy + g.ry*s})
			continue
		}
		x := math.Copysign(math.Pow(math.Abs(c), 2/sq), c)
		y := math.Pow(s, 2/sq)
		x *= 1 - taper*y*y
		out = append(out, pt{g.cx + g.rx*x, g.cy + g.ry*y})
	}
	return out
}

func drawNeck(p *painter, l *look, g geo) {
	w := g.rx * 0.42
	if g.cartoon {
		w = g.rx * 0.46
	}
	var n path
	n.to(pt{g.cx - w, g.cy + g.ry*0.3})
	n.to(pt{g.cx + w, g.cy + g.ry*0.3})
	n.cub(pt{g.cx + w, 0.74}, pt{g.cx + w*1.05, 0.78}, pt{g.cx + w*1.25, 0.84})
	n.to(pt{g.cx + w*1.25, 0.95}, pt{g.cx - w*1.25, 0.95}, pt{g.cx - w*1.25, 0.84})
	n.cub(pt{g.cx - w*1.05, 0.78}, pt{g.cx - w, 0.74}, pt{g.cx - w, g.cy + g.ry*0.3})
	col := shade(l.skin, 0.9)
	if g.cartoon {
		col = l.skin
	}
	p.shape(col, n)
}

func drawEars(p *painter, l *look, g geo) {
	erx, ery := 0.03, 0.05
	if l.s.Ears == "big" {
		erx, ery = 0.042, 0.064
	}
	if g.cartoon {
		erx, ery = erx*1.05, ery*1.0
	}
	for _, side := range []float64{-1, 1} {
		x := g.cx + side*g.rx*0.97
		y := g.cy + g.ry*0.08
		p.shape(l.skin, ellipse(x, y, erx, ery, 40))
		if g.cartoon {
			p.line(p.olc, p.ol*1.6, arc(x+side*erx*0.05, y, erx*0.5, ery*0.55, math.Pi*0.6, math.Pi*1.4, 12))
			if side > 0 {
				p.line(p.olc, p.ol*1.6, arc(x, y, erx*0.5, ery*0.55, -math.Pi*0.4, math.Pi*0.4, 12))
			}
		} else {
			p.fill(l.skinD, ellipse(x+side*erx*0.1, y, erx*0.5, ery*0.6, 24))
		}
	}
}

func drawSkinDetails(p *painter, l *look, g geo) {
	s := l.s
	if s.Blush {
		c := color.NRGBA{235, 110, 110, 70}
		if g.cartoon {
			c.A = 60
		}
		for _, side := range []float64{-1, 1} {
			p.fill(c, ellipse(g.cx+side*g.rx*0.55, g.cy+g.ry*0.33, 0.035, 0.022, 30))
		}
	}
	if s.Freck {
		c := alpha(shade(l.skin, 0.65), 170)
		for side := -1.0; side <= 1; side += 2 {
			for i := 0; i < 6; i++ {
				x := g.cx + side*(g.rx*0.25+l.rnd(i)*g.rx*0.4)
				y := g.cy + g.ry*(0.18+l.rnd(i+20)*0.22)
				p.fill(c, circle(x, y, 0.0042))
			}
		}
	}
	if s.Mole {
		p.fill(shade(l.skin, 0.45), circle(g.cx+g.rx*0.42, g.cy+g.ry*0.45, 0.0065))
	}
	if s.Age > 55 {
		c := alpha(l.line, 110)
		if g.cartoon {
			c = alpha(color.RGBA{0x1e, 0x1a, 0x17, 255}, 200)
		}
		w := 0.0035
		// forehead lines
		p.line(c, w, quad(g.p(-0.35, -0.62), g.p(0, -0.68), g.p(0.35, -0.62), 12))
		if s.Age > 70 {
			p.line(c, w, quad(g.p(-0.28, -0.52), g.p(0, -0.57), g.p(0.28, -0.52), 12))
		}
		// smile lines
		for _, side := range []float64{-1, 1} {
			p.line(c, w, quad(g.p(side*0.28, 0.28), g.p(side*0.38, 0.45), g.p(side*0.33, 0.62), 12))
			if s.Age > 70 {
				// crow's feet
				ex := g.cx + side*(g.ex+g.er*1.25)
				p.line(c, w*0.8, []pt{{ex, g.eyeY - 0.005}, {ex + side*0.018, g.eyeY - 0.014}})
				p.line(c, w*0.8, []pt{{ex, g.eyeY + 0.004}, {ex + side*0.019, g.eyeY + 0.01}})
			}
		}
	}
}

func drawEyes(p *painter, l *look, g geo) {
	s := l.s
	if g.cartoon {
		for _, side := range []float64{-1, 1} {
			x := g.cx + side*g.ex
			p.shape(color.RGBA{255, 255, 255, 255}, circle(x, g.eyeY, g.er))
			px := x - side*g.er*0.08
			p.fill(l.ink, circle(px, g.eyeY+g.er*0.05, g.er*0.17))
			if s.Eyes == "sleepy" {
				// upper lid
				lid := arc(x, g.eyeY, g.er+p.ol, g.er+p.ol, math.Pi, 2*math.Pi, 20)
				lid = append(lid, pt{x + g.er, g.eyeY - g.er*0.05}, pt{x - g.er, g.eyeY - g.er*0.05})
				p.fill(l.skin, lid)
				p.line(p.olc, p.ol*2, []pt{{x - g.er, g.eyeY - g.er*0.05}, {x + g.er, g.eyeY - g.er*0.05}})
				p.ring(p.olc, p.ol*2, circle(x, g.eyeY, g.er))
			}
		}
		return
	}
	iris := hexColor("", "#3b2b22")
	for _, side := range []float64{-1, 1} {
		x := g.cx + side*g.ex
		y := g.eyeY
		switch s.Eyes {
		case "narrow":
			p.line(l.ink, 0.0075, quad(pt{x - 0.022, y + 0.002}, pt{x, y - 0.01}, pt{x + 0.022, y + 0.002}, 12))
			continue
		}
		rx, ry, ir := 0.026, 0.017, 0.0125
		switch s.Eyes {
		case "big":
			rx, ry, ir = 0.03, 0.022, 0.0145
		case "wide":
			rx, ry, ir = 0.028, 0.021, 0.01
		}
		eye := eyeShape(x, y, rx, ry)
		p.fill(color.RGBA{252, 250, 247, 255}, eye)
		p.fill(iris, circle(x, y+ry*0.05, ir))
		p.fill(color.RGBA{20, 16, 14, 255}, circle(x, y+ry*0.05, ir*0.5))
		p.fill(color.RGBA{255, 255, 255, 255}, circle(x+ir*0.35, y-ir*0.35, ir*0.28))
		if s.Eyes == "sleepy" {
			lid := []pt{{x - rx*1.1, y + ry*0.05}}
			lid = append(lid, quad(pt{x - rx*1.1, y - ry*1.4}, pt{x, y - ry*2}, pt{x + rx*1.1, y - ry*1.4}, 1)[1:]...)
			lid = append(lid, pt{x + rx*1.1, y + ry*0.05})
			p.fill(shade(l.skin, 0.93), lid)
			p.line(l.ink, 0.0045, []pt{{x - rx, y + ry*0.05}, {x + rx, y + ry*0.05}})
		} else {
			// upper lash line
			p.line(l.ink, 0.0045, upperEdge(x, y, rx, ry))
		}
	}
}

func eyeShape(x, y, rx, ry float64) []pt {
	var e path
	e.to(pt{x - rx, y})
	e.cub(pt{x - rx*0.5, y - ry*1.35}, pt{x + rx*0.5, y - ry*1.35}, pt{x + rx, y})
	e.cub(pt{x + rx*0.5, y + ry*1.1}, pt{x - rx*0.5, y + ry*1.1}, pt{x - rx, y})
	return e
}

func upperEdge(x, y, rx, ry float64) []pt {
	return cubic(pt{x - rx*1.05, y + ry*0.05}, pt{x - rx*0.5, y - ry*1.4}, pt{x + rx*0.5, y - ry*1.4}, pt{x + rx*1.05, y + ry*0.05}, 16)
}

func drawBrows(p *painter, l *look, g geo) {
	s := l.s
	w := 0.011
	switch s.Brows {
	case "thick":
		w = 0.017
	case "thin":
		w = 0.0055
	}
	col := l.brows
	if g.cartoon {
		col = l.ink
		w *= 0.7
	}
	for _, side := range []float64{-1, 1} {
		x := g.cx + side*g.ex
		y := g.eyeY - g.er*1.7
		if g.cartoon {
			y = g.eyeY - g.er*1.35
		}
		inner := pt{x - side*0.024, y + 0.003}
		outer := pt{x + side*0.026, y + 0.004}
		mid := pt{x, y - 0.009}
		switch s.Brows {
		case "angry":
			inner.Y += 0.014
			outer.Y -= 0.004
			mid.Y += 0.004
		case "raised":
			inner.Y -= 0.008
			mid.Y -= 0.01
			outer.Y -= 0.002
		}
		if g.cartoon && s.Brows == "" {
			continue // classic cartoon faces have no brows unless asked for
		}
		p.line(col, w, quad(inner, mid, outer, 12))
	}
}

func drawNose(p *painter, l *look, g geo) {
	s := l.s
	if g.cartoon {
		rx, ry := 0.026, 0.042
		switch s.Nose {
		case "big":
			rx, ry = 0.034, 0.055
		case "long":
			rx, ry = 0.026, 0.07
		case "small":
			rx, ry = 0.02, 0.032
		}
		y := g.eyeY + g.er*0.4 + ry*0.8
		p.shape(l.skin, ellipse(g.cx, y, rx, ry, 40))
		return
	}
	y := g.cy + g.ry*0.32
	w, h := 0.022, 0.012
	switch s.Nose {
	case "big":
		w, h = 0.032, 0.017
		y += 0.004
	case "long":
		w, h = 0.022, 0.012
		y += 0.016
	case "small":
		w, h = 0.016, 0.009
	}
	// soft nose tip shadow + bridge line
	p.fill(alpha(shade(l.skin, 0.8), 120), ellipse(g.cx, y, w, h, 30))
	p.line(alpha(l.line, 160), 0.0045, quad(pt{g.cx - w*0.9, y + h*0.2}, pt{g.cx, y + h*1.4}, pt{g.cx + w*0.9, y + h*0.2}, 12))
	p.line(alpha(shade(l.skin, 0.78), 110), 0.004, quad(pt{g.cx + 0.006, g.eyeY + 0.01}, pt{g.cx + w*0.6, y - h*1.5}, pt{g.cx + w*0.5, y - h*0.3}, 10))
}

func drawMouth(p *painter, l *look, g geo) {
	s := l.s
	y := g.mouthY
	cx := g.cx
	if g.cartoon {
		muzzle := s.Beard == "five" || s.Beard == "full"
		if muzzle {
			col := l.beard
			if s.Beard == "full" {
				col = l.beard
			}
			m := ellipse(cx, g.cy+g.ry*0.62, g.rx*0.62, g.ry*0.3, 60)
			p.shape(col, m)
			y = g.cy + g.ry*0.58
		}
		w := 0.055
		switch s.Mouth {
		case "flat":
			p.line(l.ink, p.ol*2, []pt{{cx - w, y}, {cx + w, y}})
		case "frown":
			p.line(l.ink, p.ol*2, quad(pt{cx - w, y + 0.01}, pt{cx, y - 0.014}, pt{cx + w, y + 0.01}, 14))
		case "open", "grin":
			var m path
			m.to(pt{cx - w, y - 0.004})
			m.qd(pt{cx, y + 0.012}, pt{cx + w, y - 0.004})
			m.qd(pt{cx, y + 0.07}, pt{cx - w, y - 0.004})
			p.shape(color.RGBA{0x5a, 0x1e, 0x1e, 255}, m)
			if s.Mouth == "grin" {
				p.fill(color.RGBA{255, 255, 255, 255}, []pt{{cx - w*0.8, y + 0.002}, {cx + w*0.8, y + 0.002}, {cx + w*0.7, y + 0.016}, {cx - w*0.7, y + 0.016}})
			} else {
				p.fill(color.RGBA{0xd9, 0x6b, 0x6b, 255}, ellipse(cx, y+0.04, w*0.45, 0.013, 24))
			}
		case "smirk":
			p.line(l.ink, p.ol*2, cubic(pt{cx - w, y + 0.002}, pt{cx - w*0.3, y + 0.012}, pt{cx + w*0.4, y + 0.004}, pt{cx + w, y - 0.016}, 16))
		default:
			p.line(l.ink, p.ol*2, quad(pt{cx - w, y - 0.006}, pt{cx, y + 0.022}, pt{cx + w, y - 0.006}, 16))
			if !muzzle {
				// small lip line below
				p.line(l.ink, p.ol*1.6, quad(pt{cx - w*0.3, y + 0.03}, pt{cx, y + 0.036}, pt{cx + w*0.3, y + 0.03}, 10))
			}
		}
		if s.Lips != "" && !muzzle {
			p.line(hexColor(s.Lips, "#c0392b"), p.ol*2.6, quad(pt{cx - w*0.8, y}, pt{cx, y + 0.02}, pt{cx + w*0.8, y}, 14))
		}
		return
	}
	lineC := color.RGBA{0x8a, 0x48, 0x3c, 255}
	w := 0.046
	if s.Lips != "" {
		lc := hexColor(s.Lips, "#b5485a")
		up := cubic(pt{cx - w, y}, pt{cx - w*0.5, y - 0.016}, pt{cx + w*0.5, y - 0.016}, pt{cx + w, y}, 14)
		lo := cubic(pt{cx + w, y}, pt{cx + w*0.5, y + 0.022}, pt{cx - w*0.5, y + 0.022}, pt{cx - w, y}, 14)
		if s.Mouth == "smile" || s.Mouth == "" || s.Mouth == "grin" {
			up = cubic(pt{cx - w, y - 0.005}, pt{cx - w*0.5, y - 0.014}, pt{cx + w*0.5, y - 0.014}, pt{cx + w, y - 0.005}, 14)
			lo = cubic(pt{cx + w, y - 0.005}, pt{cx + w*0.5, y + 0.026}, pt{cx - w*0.5, y + 0.026}, pt{cx - w, y - 0.005}, 14)
		}
		p.fill(lc, append(up, lo...))
		lineC = shade(lc, 0.6)
	}
	switch s.Mouth {
	case "flat":
		p.line(lineC, 0.0075, []pt{{cx - w*0.8, y}, {cx + w*0.8, y}})
	case "frown":
		p.line(lineC, 0.0075, quad(pt{cx - w*0.8, y + 0.008}, pt{cx, y - 0.01}, pt{cx + w*0.8, y + 0.008}, 14))
	case "smirk":
		p.line(lineC, 0.0075, cubic(pt{cx - w*0.8, y + 0.002}, pt{cx - w*0.2, y + 0.01}, pt{cx + w*0.4, y + 0.004}, pt{cx + w*0.9, y - 0.012}, 16))
	case "open":
		p.fill(color.RGBA{0x5e, 0x24, 0x22, 255}, ellipse(cx, y+0.008, 0.024, 0.018, 30))
	case "grin":
		var m path
		m.to(pt{cx - w, y - 0.006})
		m.qd(pt{cx, y + 0.004}, pt{cx + w, y - 0.006})
		m.qd(pt{cx, y + 0.06}, pt{cx - w, y - 0.006})
		p.fill(color.RGBA{0x5e, 0x24, 0x22, 255}, m)
		var t path
		t.to(pt{cx - w*0.9, y - 0.004})
		t.qd(pt{cx, y + 0.006}, pt{cx + w*0.9, y - 0.004})
		t.to(pt{cx + w*0.75, y + 0.012})
		t.qd(pt{cx, y + 0.02}, pt{cx - w*0.75, y + 0.012})
		p.fill(color.RGBA{255, 255, 255, 255}, t)
	default: // smile
		p.line(lineC, 0.0075, quad(pt{cx - w*0.85, y - 0.006}, pt{cx, y + 0.02}, pt{cx + w*0.85, y - 0.006}, 16))
	}
}

func drawBeard(p *painter, l *look, g geo) {
	s := l.s
	if s.Beard == "" {
		return
	}
	if g.cartoon && (s.Beard == "five" || s.Beard == "full") {
		return // drawn as muzzle with the mouth
	}
	bc := l.beard
	jaw := func(top float64) []pt {
		var out []pt
		for _, q := range facePoly(geo{cx: g.cx, cy: g.cy, rx: g.rx * 1.02, ry: g.ry * 1.03, cartoon: g.cartoon}, s.Face) {
			if q.Y > g.cy+g.ry*top {
				out = append(out, q)
			}
		}
		return out
	}
	mouthY := g.mouthY
	switch s.Beard {
	case "stubble", "five":
		poly := jaw(0.05)
		inner := []pt{g.p(0.9, 0.05), g.p(0.55, 0.35), g.p(0.25, 0.42), g.p(-0.25, 0.42), g.p(-0.55, 0.35), g.p(-0.9, 0.05)}
		poly = append(sortRight(poly, g.cx), reversed(inner)...)
		p.fill(alpha(bc, 70), poly)
	case "full":
		poly := sortRight(jaw(0.0), g.cx)
		var top path
		top.to(g.p(0.97, 0.0))
		top.cub(g.p(0.8, 0.3), g.p(0.5, 0.36), g.p(0.25, 0.42))
		top.qd(g.p(0, 0.36), g.p(-0.25, 0.42))
		top.cub(g.p(-0.5, 0.36), g.p(-0.8, 0.3), g.p(-0.97, 0.0))
		poly = append(poly, reversed(top)...)
		p.shape(bc, poly)
		// mouth gap
		p.fill(shade(bc, 0.75), ellipse(g.cx, mouthY+0.004, 0.04, 0.012, 24))
	case "goatee":
		var gt path
		gt.to(pt{g.cx - 0.03, mouthY + 0.018})
		gt.qd(pt{g.cx, mouthY + 0.012}, pt{g.cx + 0.03, mouthY + 0.018})
		gt.cub(pt{g.cx + 0.035, mouthY + 0.06}, pt{g.cx + 0.02, g.cy + g.ry*0.98}, pt{g.cx, g.cy + g.ry*1.0})
		gt.cub(pt{g.cx - 0.02, g.cy + g.ry*0.98}, pt{g.cx - 0.035, mouthY + 0.06}, pt{g.cx - 0.03, mouthY + 0.018})
		p.shape(bc, gt)
		p.shape(bc, mustache(g, mouthY, 0.85))
	case "mustache":
		p.shape(bc, mustache(g, mouthY, 1))
	case "chin":
		outer := sortRight(jaw(0.0), g.cx)
		var inner []pt
		for _, q := range facePoly(geo{cx: g.cx, cy: g.cy - g.ry*0.02, rx: g.rx * 0.9, ry: g.ry * 0.9, cartoon: g.cartoon}, s.Face) {
			if q.Y > g.cy {
				inner = append(inner, q)
			}
		}
		inner = sortRight(inner, g.cx)
		poly := append(outer, reversed(inner)...)
		p.shape(bc, poly)
	}
}

func mustache(g geo, mouthY, scale float64) []pt {
	w := 0.052 * scale
	var m path
	m.to(pt{g.cx, mouthY - 0.026})
	m.cub(pt{g.cx + w*0.5, mouthY - 0.034}, pt{g.cx + w, mouthY - 0.02}, pt{g.cx + w*1.1, mouthY + 0.004})
	m.cub(pt{g.cx + w*0.7, mouthY - 0.006}, pt{g.cx + w*0.3, mouthY - 0.006}, pt{g.cx, mouthY - 0.008})
	m.cub(pt{g.cx - w*0.3, mouthY - 0.006}, pt{g.cx - w*0.7, mouthY - 0.006}, pt{g.cx - w*1.1, mouthY + 0.004})
	m.cub(pt{g.cx - w, mouthY - 0.02}, pt{g.cx - w*0.5, mouthY - 0.034}, pt{g.cx, mouthY - 0.026})
	return m
}

// sortRight orders the lower-face points from right to left (clockwise along the jaw).
func sortRight(pts []pt, cx float64) []pt {
	// facePoly samples from the left (t = -π) over the top to the right and back along the bottom; the lower
	// half comes as right → left already, except that the wrap-around splits the list – rotate it.
	for i := 1; i < len(pts); i++ {
		if math.Abs(pts[i].X-pts[i-1].X) > 0.1 {
			return append(append([]pt{}, pts[i:]...), pts[:i]...)
		}
	}
	return pts
}

// drawPacifier: shield over the mouth with a ring hanging below (Spec.Baby).
func drawPacifier(p *painter, l *look, g geo) {
	c := hexColor(l.s.PacC, "#e8413b")
	y := g.mouthY
	p.shape(c, circle(g.cx, y+0.05, 0.034))
	p.shape(l.skin, circle(g.cx, y+0.05, 0.019))
	p.shape(c, ellipse(g.cx, y, 0.078, 0.036, 48))
	p.shape(shade(c, 0.8), circle(g.cx, y, 0.017))
}
