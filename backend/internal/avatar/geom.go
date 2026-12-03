package avatar

import (
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"

	"golang.org/x/image/vector"
)

// pt is a point in unit space (0..1 = canvas width/height).
type pt struct{ X, Y float64 }

// painter fills polygons (unit space) onto an RGBA image with anti-aliasing.
type painter struct {
	img *image.RGBA
	ras *vector.Rasterizer
	n   float64     // canvas size in pixels
	z   float64     // zoom around the bottom centre (0.5, 1) – tall hair styles/hats shrink the figure
	ol  float64     // outline width (unit space, 0 = none)
	olc color.Color // outline colour
}

func (p *painter) tr(q pt) (float32, float32) {
	x := 0.5 + (q.X-0.5)*p.z
	y := 1 + (q.Y-1)*p.z
	return float32(x * p.n), float32(y * p.n)
}

func area(poly []pt) float64 {
	a := 0.0
	for i := range poly {
		j := (i + 1) % len(poly)
		a += poly[i].X*poly[j].Y - poly[j].X*poly[i].Y
	}
	return a / 2
}

func (p *painter) add(poly []pt, orient bool) {
	if len(poly) < 3 {
		return
	}
	rev := orient && area(poly) < 0
	at := func(i int) pt {
		if rev {
			return poly[len(poly)-1-i]
		}
		return poly[i]
	}
	x, y := p.tr(at(0))
	p.ras.MoveTo(x, y)
	for i := 1; i < len(poly); i++ {
		x, y = p.tr(at(i))
		p.ras.LineTo(x, y)
	}
	p.ras.ClosePath()
}

// fill paints the union of the polygons (all oriented the same way → overlaps never cancel).
func (p *painter) fill(c color.Color, polys ...[]pt) {
	b := p.img.Bounds()
	p.ras.Reset(b.Dx(), b.Dy())
	for _, q := range polys {
		p.add(q, true)
	}
	p.ras.Draw(p.img, b, image.NewUniform(c), image.Point{})
}

// shape fills polygons with the outline (cartoon style) drawn first around the union.
func (p *painter) shape(c color.Color, polys ...[]pt) {
	if p.ol > 0 {
		var st [][]pt
		for _, q := range polys {
			st = append(st, strokePolys(q, p.ol*2, true)...)
		}
		p.fill(p.olc, st...)
	}
	p.fill(c, polys...)
}

// line strokes an open polyline with round joins/caps.
func (p *painter) line(c color.Color, w float64, pts []pt) { p.fill(c, strokePolys(pts, w, false)...) }

// ring strokes a closed polyline.
func (p *painter) ring(c color.Color, w float64, pts []pt) { p.fill(c, strokePolys(pts, w, true)...) }

// edge outlines an open polyline in the outline colour (cartoon only).
func (p *painter) edge(pts []pt) {
	if p.ol > 0 {
		p.line(p.olc, p.ol*2, pts)
	}
}

func strokePolys(pts []pt, w float64, closed bool) [][]pt {
	r := w / 2
	var out [][]pt
	n := len(pts)
	segs := n - 1
	if closed {
		segs = n
	}
	for i := 0; i < segs; i++ {
		a, b := pts[i], pts[(i+1)%n]
		dx, dy := b.X-a.X, b.Y-a.Y
		l := math.Hypot(dx, dy)
		if l == 0 {
			continue
		}
		nx, ny := -dy/l*r, dx/l*r
		out = append(out, []pt{{a.X + nx, a.Y + ny}, {b.X + nx, b.Y + ny}, {b.X - nx, b.Y - ny}, {a.X - nx, a.Y - ny}})
	}
	seg := 10
	if r*400 > 3 {
		seg = 16
	}
	for _, q := range pts {
		out = append(out, ellipse(q.X, q.Y, r, r, seg))
	}
	return out
}

func ellipse(cx, cy, rx, ry float64, n int) []pt {
	out := make([]pt, n)
	for i := range out {
		t := 2 * math.Pi * float64(i) / float64(n)
		out[i] = pt{cx + rx*math.Cos(t), cy + ry*math.Sin(t)}
	}
	return out
}

func circle(cx, cy, r float64) []pt { return ellipse(cx, cy, r, r, 48) }

// arc samples an elliptic arc from t0 to t1 (radians, y down: π/2 = bottom).
func arc(cx, cy, rx, ry, t0, t1 float64, n int) []pt {
	out := make([]pt, n+1)
	for i := 0; i <= n; i++ {
		t := t0 + (t1-t0)*float64(i)/float64(n)
		out[i] = pt{cx + rx*math.Cos(t), cy + ry*math.Sin(t)}
	}
	return out
}

func cubic(a, b, c, d pt, n int) []pt {
	out := make([]pt, n+1)
	for i := 0; i <= n; i++ {
		t := float64(i) / float64(n)
		u := 1 - t
		out[i] = pt{
			u*u*u*a.X + 3*u*u*t*b.X + 3*u*t*t*c.X + t*t*t*d.X,
			u*u*u*a.Y + 3*u*u*t*b.Y + 3*u*t*t*c.Y + t*t*t*d.Y,
		}
	}
	return out
}

func quad(a, b, c pt, n int) []pt {
	out := make([]pt, n+1)
	for i := 0; i <= n; i++ {
		t := float64(i) / float64(n)
		u := 1 - t
		out[i] = pt{u*u*a.X + 2*u*t*b.X + t*t*c.X, u*u*a.Y + 2*u*t*b.Y + t*t*c.Y}
	}
	return out
}

// path is a polyline builder.
type path []pt

func (p *path) to(q ...pt) { *p = append(*p, q...) }
func (p *path) cub(b, c, d pt) {
	s := (*p)[len(*p)-1]
	*p = append(*p, cubic(s, b, c, d, 18)[1:]...)
}
func (p *path) qd(b, c pt) {
	s := (*p)[len(*p)-1]
	*p = append(*p, quad(s, b, c, 14)[1:]...)
}

func rrect(x0, y0, x1, y1, r float64) []pt {
	var p path
	p.to(arc(x1-r, y0+r, r, r, -math.Pi/2, 0, 6)...)
	p.to(arc(x1-r, y1-r, r, r, 0, math.Pi/2, 6)...)
	p.to(arc(x0+r, y1-r, r, r, math.Pi/2, math.Pi, 6)...)
	p.to(arc(x0+r, y0+r, r, r, math.Pi, 1.5*math.Pi, 6)...)
	return p
}

func mirror(poly []pt, cx float64) []pt {
	out := make([]pt, len(poly))
	for i, q := range poly {
		out[len(poly)-1-i] = pt{2*cx - q.X, q.Y}
	}
	return out
}

func reversed(poly []pt) []pt {
	out := make([]pt, len(poly))
	for i, q := range poly {
		out[len(poly)-1-i] = q
	}
	return out
}

func star(cx, cy, r float64) []pt {
	var out []pt
	for i := 0; i < 10; i++ {
		rr := r
		if i%2 == 1 {
			rr = r * 0.45
		}
		t := -math.Pi/2 + float64(i)*math.Pi/5
		out = append(out, pt{cx + rr*math.Cos(t), cy + rr*math.Sin(t)})
	}
	return out
}

// ---- colours ----

func hexColor(s string, def string) color.RGBA {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(s) != 6 {
		s = strings.TrimPrefix(def, "#")
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return color.RGBA{128, 128, 128, 255}
	}
	return color.RGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255}
}

// shade darkens (f < 1) or lightens towards white (f > 1).
func shade(c color.RGBA, f float64) color.RGBA {
	ch := func(v uint8) uint8 {
		x := float64(v)
		if f <= 1 {
			x *= f
		} else {
			x += (255 - x) * (f - 1)
		}
		return uint8(math.Max(0, math.Min(255, math.Round(x))))
	}
	return color.RGBA{ch(c.R), ch(c.G), ch(c.B), 255}
}

func mix(a, b color.RGBA, t float64) color.RGBA {
	m := func(x, y uint8) uint8 { return uint8(math.Round(float64(x)*(1-t) + float64(y)*t)) }
	return color.RGBA{m(a.R, b.R), m(a.G, b.G), m(a.B, b.B), 255}
}

func alpha(c color.RGBA, a uint8) color.NRGBA { return color.NRGBA{c.R, c.G, c.B, a} }

func luma(c color.RGBA) float64 {
	return 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
}
