package avatar

import (
	"image/color"
	"math"
)

const shoulderY = 0.79

// bodyPoly: torso outline; neck = neckline points from left to right (nil = closed straight neckline).
func bodyPoly(cx float64, neck []pt) []pt {
	var b path
	b.to(pt{0.02, 1.05}, pt{0.045, 0.94})
	b.cub(pt{0.06, 0.85}, pt{0.16, shoulderY + 0.012}, pt{0.3, shoulderY})
	if len(neck) == 0 {
		b.to(pt{cx, shoulderY - 0.004})
	} else {
		b.to(neck...)
	}
	b.to(pt{0.7, shoulderY})
	b.cub(pt{0.84, shoulderY + 0.012}, pt{0.94, 0.85}, pt{0.955, 0.94})
	b.to(pt{0.98, 1.05})
	return b
}

// neckline shapes (left → right)
func uNeck(cx, w, depth float64) []pt {
	return cubic(pt{cx - w, shoulderY - 0.004}, pt{cx - w*0.9, shoulderY + depth*1.3}, pt{cx + w*0.9, shoulderY + depth*1.3}, pt{cx + w, shoulderY - 0.004}, 24)
}

func vNeck(cx, w, depth float64) []pt {
	var v path
	v.to(pt{cx - w, shoulderY - 0.004})
	v.qd(pt{cx - w*0.4, shoulderY + depth*0.5}, pt{cx, shoulderY + depth})
	v.qd(pt{cx + w*0.4, shoulderY + depth*0.5}, pt{cx + w, shoulderY - 0.004})
	return v
}

func collarWing(cx float64, spread bool) []pt {
	if spread {
		return []pt{{cx - 0.088, shoulderY - 0.012}, {cx - 0.066, shoulderY - 0.042}, {cx - 0.022, shoulderY + 0.035}, {cx - 0.095, shoulderY + 0.06}}
	}
	return []pt{{cx - 0.088, shoulderY - 0.012}, {cx - 0.068, shoulderY - 0.044}, {cx - 0.004, shoulderY + 0.045}, {cx - 0.058, shoulderY + 0.075}}
}

func (l *look) wings(p *painter, cx float64, c color.RGBA, spread bool) {
	w := collarWing(cx, spread)
	edge := shade(c, 0.78)
	if l.s.Style == StyleCartoon {
		p.shape(c, w)
		p.shape(c, mirror(w, cx))
		return
	}
	p.fill(edge, strokePolys(w, 0.006, true)...)
	p.fill(edge, strokePolys(mirror(w, cx), 0.006, true)...)
	p.fill(c, w, mirror(w, cx))
}

func (l *look) tie(p *painter, cx float64) {
	if l.s.Tie == "" && !l.s.Bow {
		return
	}
	tc := hexColor(l.s.Tie, "#8c1c24")
	y := shoulderY
	if l.s.Bow {
		p.shape(tc, []pt{{cx, y + 0.012}, {cx - 0.045, y - 0.008}, {cx - 0.045, y + 0.036}})
		p.shape(tc, []pt{{cx, y + 0.012}, {cx + 0.045, y - 0.008}, {cx + 0.045, y + 0.036}})
		p.shape(shade(tc, 0.85), rrect(cx-0.012, y, cx+0.012, y+0.024, 0.005))
		return
	}
	blade := []pt{{cx - 0.016, y + 0.035}, {cx + 0.016, y + 0.035}, {cx + 0.034, y + 0.19}, {cx, y + 0.225}, {cx - 0.034, y + 0.19}}
	p.shape(tc, blade)
	if l.s.Style != StyleCartoon {
		p.fill(shade(tc, 0.82), []pt{{cx + 0.002, y + 0.035}, {cx + 0.016, y + 0.035}, {cx + 0.034, y + 0.19}, {cx + 0.004, y + 0.222}})
	}
	p.shape(shade(tc, 0.9), []pt{{cx - 0.022, y - 0.004}, {cx + 0.022, y - 0.004}, {cx + 0.015, y + 0.038}, {cx - 0.015, y + 0.038}})
}

func drawTop(p *painter, l *look, g geo) {
	s := l.s
	cx := g.cx
	top := l.top
	shirt := l.shirt
	cart := g.cartoon
	switch s.Top {
	case "tshirt":
		n := uNeck(cx, 0.075, 0.035)
		p.shape(top, bodyPoly(cx, n))
		p.line(shade(top, 0.82), 0.012, n)
		p.edge(n)
	case "sweater":
		n := uNeck(cx, 0.08, 0.038)
		if s.ShirtC != "" {
			// shirt collar peeking out
			w := []pt{{cx - 0.082, shoulderY - 0.012}, {cx - 0.06, shoulderY - 0.03}, {cx - 0.008, shoulderY + 0.03}, {cx - 0.05, shoulderY + 0.045}}
			p.shape(shirt, w)
			p.shape(shirt, mirror(w, cx))
		}
		p.shape(top, bodyPoly(cx, n))
		if s.ShirtC != "" {
			// collar tips over the sweater rim
			tip := []pt{{cx - 0.045, shoulderY + 0.01}, {cx - 0.008, shoulderY + 0.03}, {cx - 0.05, shoulderY + 0.05}}
			p.shape(shirt, tip)
			p.shape(shirt, mirror(tip, cx))
		}
		p.line(shade(top, 0.8), 0.02, n)
		p.edge(n)
		if !cart {
			for _, x := range []float64{0.2, 0.8} {
				p.line(alpha(shade(top, 0.85), 120), 0.006, quad(pt{x, 0.86}, pt{x + (0.5-x)*0.05, 0.95}, pt{x, 1.02}, 10))
			}
		}
	case "turtleneck":
		p.shape(top, bodyPoly(cx, nil))
		w := g.rx * 0.52
		col := rrect(cx-w, g.cy+g.ry*0.74, cx+w, shoulderY+0.02, 0.02)
		p.shape(shade(top, 0.94), col)
		for i := -3; i <= 3; i++ {
			x := cx + float64(i)*w/4
			p.line(alpha(shade(top, 0.75), 140), 0.004, []pt{{x, g.cy + g.ry*0.8}, {x, shoulderY + 0.01}})
		}
	case "polo":
		n := vNeck(cx, 0.055, 0.05)
		p.shape(top, bodyPoly(cx, n))
		pl := rrect(cx-0.012, shoulderY+0.04, cx+0.012, shoulderY+0.11, 0.004)
		p.shape(shade(top, 0.9), pl)
		for _, y := range []float64{0.06, 0.09} {
			p.fill(shade(top, 1.3), circle(cx, shoulderY+y, 0.005))
		}
		l.wings(p, cx, shade(top, 1.08), true)
	case "blouse":
		n := vNeck(cx, 0.085, 0.085)
		p.shape(top, bodyPoly(cx, n))
		p.line(shade(top, 1.15), 0.012, n)
		p.edge(n)
	case "cardigan":
		p.shape(top, bodyPoly(cx, nil))
		inner := []pt{{cx - 0.1, shoulderY - 0.006}, {cx + 0.1, shoulderY - 0.006}, {cx + 0.03, 1.05}, {cx - 0.03, 1.05}}
		p.shape(shirt, inner)
		skin := shade(l.skin, 0.9)
		if cart {
			skin = l.skin
		}
		u := uNeck(cx, 0.066, 0.03)
		p.fill(skin, append([]pt{{cx - 0.066, shoulderY - 0.03}, {cx + 0.066, shoulderY - 0.03}}, reversed(u)...))
		p.line(shade(shirt, 0.85), 0.006, u)
		band := shade(top, 0.85)
		p.line(band, 0.02, []pt{{cx - 0.1, shoulderY - 0.004}, {cx - 0.03, 1.05}})
		p.line(band, 0.02, []pt{{cx + 0.1, shoulderY - 0.004}, {cx + 0.03, 1.05}})
		p.edge([]pt{{cx - 0.09, shoulderY}, {cx - 0.02, 1.05}})
		p.edge([]pt{{cx + 0.09, shoulderY}, {cx + 0.02, 1.05}})
		for _, t := range []float64{0.45, 0.75} {
			x := cx - 0.1 + (0.07)*t
			y := shoulderY + (1.05-shoulderY)*t
			p.fill(shade(top, 1.35), circle(x+0.005, y, 0.0065))
		}
	case "dress":
		skin := shade(l.skin, 0.95)
		if cart {
			skin = l.skin
		}
		p.shape(skin, bodyPoly(cx, nil))
		var d path
		d.to(pt{0.02, 1.05}, pt{0.05, 0.93})
		d.cub(pt{0.1, 0.88}, pt{0.2, 0.875}, pt{0.3, 0.875})
		d.cub(pt{0.4, 0.875}, pt{0.45, 0.9}, pt{cx, 0.905})
		d.cub(pt{0.55, 0.9}, pt{0.6, 0.875}, pt{0.7, 0.875})
		d.cub(pt{0.8, 0.875}, pt{0.9, 0.88}, pt{0.95, 0.93})
		d.to(pt{0.98, 1.05})
		p.shape(top, d)
	case "vest":
		under := hexColor(s.ShirtC, "#50565e")
		n := uNeck(cx, 0.075, 0.035)
		p.shape(under, bodyPoly(cx, n))
		p.line(shade(under, 0.8), 0.01, n)
		vc := hexColor(s.TopC, "#f2d20c")
		left := []pt{{0.02, 1.05}, {0.045, 0.94}, {0.07, 0.86}, {0.16, shoulderY + 0.012}, {0.3, shoulderY}, {cx - 0.085, shoulderY}, {cx - 0.025, 1.05}}
		p.shape(vc, left)
		p.shape(vc, mirror(left, cx))
		stripe := color.RGBA{0xdf, 0xe3, 0xe6, 255}
		for _, y := range []float64{0.9, 0.975} {
			ix := cx - 0.085 + (y-shoulderY)/(1.05-shoulderY)*0.06
			sL := []pt{{0.04, y - 0.014}, {ix - 0.004, y - 0.014}, {ix, y + 0.014}, {0.035, y + 0.014}}
			p.fill(stripe, sL, mirror(sL, cx))
		}
	case "labcoat", "suit":
		jacket := top
		inner := shirt
		if s.Top == "labcoat" {
			jacket = hexColor(s.TopC, "#f4f4f1")
			inner = hexColor(s.ShirtC, "#9db7d6")
		}
		p.shape(jacket, bodyPoly(cx, nil))
		v := []pt{{cx - 0.088, shoulderY - 0.008}, {cx + 0.088, shoulderY - 0.008}, {cx + 0.006, 1.0}, {cx - 0.006, 1.0}}
		p.shape(inner, v)
		if s.Tie == "" && !s.Bow {
			skin := shade(l.skin, 0.9)
			if cart {
				skin = l.skin
			}
			p.fill(skin, vNeck(cx, 0.045, 0.045))
		}
		l.tie(p, cx)
		l.wings(p, cx, inner, false)
		lap := shade(jacket, 0.82)
		if s.Top == "labcoat" {
			lap = shade(jacket, 0.9)
		}
		lp := []pt{{cx - 0.086, shoulderY - 0.01}, {cx - 0.135, shoulderY + 0.002}, {cx - 0.112, shoulderY + 0.085}, {cx - 0.132, shoulderY + 0.1}, {cx - 0.03, 1.03}, {cx - 0.004, 1.0}}
		p.shape(lap, lp)
		p.shape(lap, mirror(lp, cx))
		if !cart {
			p.line(shade(jacket, 0.7), 0.004, []pt{{cx - 0.112, shoulderY + 0.085}, {cx - 0.132, shoulderY + 0.1}})
			p.line(shade(jacket, 0.7), 0.004, []pt{{cx + 0.112, shoulderY + 0.085}, {cx + 0.132, shoulderY + 0.1}})
		}
		if s.Top == "labcoat" {
			p.shape(shade(jacket, 0.92), rrect(0.6, 0.9, 0.7, 0.95, 0.006)) // breast pocket
			p.line(color.RGBA{0x2d, 0x5b, 0xa8, 255}, 0.006, []pt{{0.62, 0.885}, {0.62, 0.925}})
		}
	case "uniform":
		uc := hexColor(s.TopC, "#2e3f66")
		p.shape(uc, bodyPoly(cx, nil))
		l.tie(p, cx)
		if s.Tie == "" {
			p.fill(shade(l.skin, 0.9), vNeck(cx, 0.04, 0.04))
		}
		l.wings(p, cx, shade(uc, 1.12), false)
		for _, side := range []float64{-1, 1} {
			ep := []pt{{cx + side*0.13, shoulderY + 0.004}, {cx + side*0.3, shoulderY + 0.012}, {cx + side*0.3, shoulderY + 0.04}, {cx + side*0.13, shoulderY + 0.03}}
			p.shape(shade(uc, 0.75), ep)
		}
		p.shape(color.RGBA{0xe0, 0xb3, 0x3a, 255}, star(cx-0.15, 0.885, 0.03))
		p.shape(shade(uc, 0.88), rrect(cx+0.11, 0.87, cx+0.2, 0.9, 0.006))
	default: // "shirt" and unknown
		if s.Tie != "" || s.Bow {
			p.shape(top, bodyPoly(cx, nil))
			l.tie(p, cx)
		} else {
			n := vNeck(cx, 0.06, 0.06)
			p.shape(top, bodyPoly(cx, n))
		}
		pl := shade(top, 0.85)
		if s.Tie == "" {
			p.line(pl, 0.004, []pt{{cx, shoulderY + 0.07}, {cx, 1.05}})
			for _, y := range []float64{0.09, 0.15} {
				p.fill(pl, circle(cx+0.006, shoulderY+y, 0.0045))
			}
		}
		l.wings(p, cx, shade(top, 1.04), false)
		if !cart {
			p.shape(shade(top, 0.93), rrect(0.6, 0.9, 0.69, 0.95, 0.006)) // pocket
		}
	}
}

func drawJewels(p *painter, l *look, g geo) {
	s := l.s
	if s.Earrings != "" {
		c := hexColor(s.Earrings, "#e6c35c")
		for _, side := range []float64{-1, 1} {
			p.shape(c, circle(g.cx+side*g.rx*0.98, g.cy+g.ry*0.08+0.05, 0.009))
		}
	}
	if s.Necklace != "" {
		c := hexColor(s.Necklace, "#f4f1e8")
		r := 0.0105
		y0, depth, w := shoulderY-0.004, 0.05, g.rx*0.56
		if s.Top == "dress" {
			y0, depth, w = shoulderY+0.0, 0.05, g.rx*0.6
		}
		if g.cartoon {
			r = 0.014
		}
		curve := cubic(pt{g.cx - w, y0 - 0.01}, pt{g.cx - w*0.8, y0 + depth*1.3}, pt{g.cx + w*0.8, y0 + depth*1.3}, pt{g.cx + w, y0 - 0.01}, 200)
		// beads at equal arc distance
		step := r * 2.05
		acc := 0.0
		for i := 1; i < len(curve); i++ {
			d := dist(curve[i-1], curve[i])
			acc += d
			if acc >= step || i == 1 {
				acc = 0
				p.shape(c, circle(curve[i].X, curve[i].Y, r))
				if !g.cartoon {
					p.fill(color.RGBA{255, 255, 255, 200}, circle(curve[i].X-r*0.3, curve[i].Y-r*0.3, r*0.35))
				}
			}
		}
	}
}

func dist(a, b pt) float64 {
	dx, dy := a.X-b.X, a.Y-b.Y
	return math.Sqrt(dx*dx + dy*dy)
}
