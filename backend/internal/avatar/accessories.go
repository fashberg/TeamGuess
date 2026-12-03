package avatar

import (
	"image/color"
	"math"
)

func lensPoly(kind string, x, y, sc, side float64) []pt {
	switch kind {
	case "round":
		return circle(x, y, 0.043*sc)
	case "rect":
		return rrect(x-0.05*sc, y-0.028*sc, x+0.05*sc, y+0.028*sc, 0.01*sc)
	case "thick":
		return rrect(x-0.05*sc, y-0.034*sc, x+0.05*sc, y+0.032*sc, 0.012*sc)
	case "sun":
		return rrect(x-0.052*sc, y-0.034*sc, x+0.052*sc, y+0.04*sc, 0.022*sc)
	case "cateye":
		e := ellipse(x, y, 0.05*sc, 0.034*sc, 48)
		for i := range e {
			dx, dy := (e[i].X-x)*side, e[i].Y-y
			if dx > 0 && dy < 0 { // outer upper quadrant swept up
				f := (dx / (0.05 * sc)) * (-dy / (0.034 * sc))
				e[i].Y -= 0.022 * sc * f
				e[i].X += side * 0.008 * sc * f
			}
		}
		return e
	}
	return rrect(x-0.046*sc, y-0.035*sc, x+0.046*sc, y+0.035*sc, 0.016*sc) // square
}

func drawGlasses(p *painter, l *look, g geo) {
	s := l.s
	if s.Glasses == "" {
		return
	}
	fc := hexColor(s.GlassC, "#2b2b2b")
	w := 0.0065
	if s.Glasses == "thick" {
		w = 0.014
	}
	sc := 1.0
	if g.cartoon {
		sc = g.er / 0.036
		w = math.Max(w, p.ol*1.8)
	}
	y := g.eyeY
	var inner, outer [2]pt
	for i, side := range []float64{-1, 1} {
		x := g.cx + side*g.ex
		lens := lensPoly(s.Glasses, x, y, sc, side)
		minX, maxX := lens[0].X, lens[0].X
		for _, q := range lens {
			minX, maxX = math.Min(minX, q.X), math.Max(maxX, q.X)
		}
		if s.Glasses == "sun" {
			p.fill(color.NRGBA{0x1d, 0x1f, 0x24, 235}, lens)
			p.fill(color.NRGBA{255, 255, 255, 40}, ellipse(x-0.015*sc, y-0.012*sc, 0.018*sc, 0.008*sc, 20))
		} else {
			p.fill(color.NRGBA{255, 255, 255, 40}, lens)
		}
		p.ring(fc, w, lens)
		if side < 0 {
			inner[i], outer[i] = pt{maxX, y - 0.006*sc}, pt{minX, y - 0.008*sc}
		} else {
			inner[i], outer[i] = pt{minX, y - 0.006*sc}, pt{maxX, y - 0.008*sc}
		}
	}
	p.line(fc, w, quad(inner[0], pt{g.cx, y - 0.016*sc}, inner[1], 10))
	if !g.cartoon {
		p.line(fc, w*0.8, []pt{outer[0], {g.cx - g.rx*0.98, y - 0.004}})
		p.line(fc, w*0.8, []pt{outer[1], {g.cx + g.rx*0.98, y - 0.004}})
	}
}

func drawHat(p *painter, l *look, g geo) {
	s := l.s
	if s.Hat == "" {
		return
	}
	def := map[string]string{"cap": "#2f4f8f", "beanie": "#8a3b3b", "hardhat": "#f2c40c", "chef": "#ffffff", "police": "#1f2b4a"}[s.Hat]
	hc := hexColor(s.HatC, def)
	switch s.Hat {
	case "cap":
		crown := append(arc(g.cx, g.cy-g.ry*0.45, g.rx*1.1, g.ry*0.75, math.Pi, 2*math.Pi, 40), g.p(1.1, -0.42), g.p(-1.1, -0.42))
		p.shape(hc, crown)
		p.line(alpha(shade(hc, 0.75), 200), 0.004, []pt{g.p(0, -1.18), g.p(0, -0.48)})
		visor := []pt{g.p(-1.05, -0.48), g.p(1.05, -0.48)}
		visor = append(visor, quad(g.p(1.25, -0.3), g.p(0, -0.12), g.p(-1.25, -0.3), 20)...)
		p.shape(shade(hc, 0.82), visor)
		p.shape(shade(hc, 0.9), circle(g.cx, g.cy-g.ry*1.19, 0.012))
	case "beanie":
		dome := append(arc(g.cx, g.cy-g.ry*0.4, g.rx*1.1, g.ry*0.85, math.Pi, 2*math.Pi, 40), g.p(1.1, -0.38))
		p.shape(hc, dome)
		band := rrect(g.cx-g.rx*1.14, g.cy-g.ry*0.62, g.cx+g.rx*1.14, g.cy-g.ry*0.3, 0.015)
		p.shape(shade(hc, 0.85), band)
		for i := -6; i <= 6; i++ {
			x := g.cx + float64(i)*g.rx*0.17
			p.line(alpha(shade(hc, 0.7), 150), 0.004, []pt{{x, g.cy - g.ry*0.58}, {x, g.cy - g.ry*0.34}})
		}
	case "hardhat":
		dome := append(arc(g.cx, g.cy-g.ry*0.5, g.rx*1.05, g.ry*0.8, math.Pi, 2*math.Pi, 40), g.p(1.05, -0.5))
		p.shape(hc, dome)
		p.shape(shade(hc, 0.9), rrect(g.cx-0.02, g.cy-g.ry*1.28, g.cx+0.02, g.cy-g.ry*0.5, 0.01))
		p.shape(shade(hc, 0.85), ellipse(g.cx, g.cy-g.ry*0.5, g.rx*1.32, g.ry*0.1, 40))
	case "chef":
		band := rrect(g.cx-g.rx*1.0, g.cy-g.ry*0.95, g.cx+g.rx*1.0, g.cy-g.ry*0.5, 0.01)
		puffs := [][]pt{circle(g.cx-g.rx*0.6, g.cy-g.ry*1.25, g.rx*0.5), circle(g.cx+g.rx*0.6, g.cy-g.ry*1.25, g.rx*0.5),
			circle(g.cx, g.cy-g.ry*1.55, g.rx*0.62), rrect(g.cx-g.rx*0.9, g.cy-g.ry*1.3, g.cx+g.rx*0.9, g.cy-g.ry*0.8, 0.01)}
		edge := shade(hc, 0.85)
		if p.ol == 0 {
			for _, q := range puffs {
				p.fill(edge, strokePolys(q, 0.006, true)...)
			}
		}
		p.shape(hc, puffs...)
		p.shape(shade(hc, 0.95), band)
	case "police":
		top := []pt{g.p(-1.3, -1.2), g.p(1.3, -1.2), g.p(1.05, -0.65), g.p(-1.05, -0.65)}
		p.shape(hc, top)
		p.shape(shade(hc, 0.8), rrect(g.cx-g.rx*1.06, g.cy-g.ry*0.8, g.cx+g.rx*1.06, g.cy-g.ry*0.6, 0.008))
		visor := []pt{g.p(-1.05, -0.62), g.p(1.05, -0.62)}
		visor = append(visor, quad(g.p(1.1, -0.48), g.p(0, -0.36), g.p(-1.1, -0.48), 16)...)
		p.shape(color.RGBA{0x14, 0x14, 0x16, 255}, visor)
		p.shape(color.RGBA{0xe0, 0xb3, 0x3a, 255}, star(g.cx, g.cy-g.ry*0.95, 0.028))
	}
}
