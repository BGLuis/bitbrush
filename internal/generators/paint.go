package generators

import (
	"image"
	"image/color"
	"math"
)

// Small shared drawing helpers for the generator packages. Nothing here is
// clever — just the handful of operations (fill, alpha splat, additive
// accumulation) every generator needs, in one place.

// ParseHex reads "#rgb", "#rrggbb" or "#rrggbbaa" (leading '#' optional),
// returning def on anything it can't parse.
func ParseHex(s string, def color.RGBA) color.RGBA {
	if len(s) > 0 && s[0] == '#' {
		s = s[1:]
	}
	hx := func(b byte) (int, bool) {
		switch {
		case b >= '0' && b <= '9':
			return int(b - '0'), true
		case b >= 'a' && b <= 'f':
			return int(b-'a') + 10, true
		case b >= 'A' && b <= 'F':
			return int(b-'A') + 10, true
		}
		return 0, false
	}
	get := func(hi, lo byte) (uint8, bool) {
		a, ok1 := hx(hi)
		b, ok2 := hx(lo)
		if !ok1 || !ok2 {
			return 0, false
		}
		return uint8(a<<4 | b), true
	}
	switch len(s) {
	case 3:
		r, ok1 := hx(s[0])
		g, ok2 := hx(s[1])
		b, ok3 := hx(s[2])
		if !ok1 || !ok2 || !ok3 {
			return def
		}
		return color.RGBA{uint8(r * 17), uint8(g * 17), uint8(b * 17), 255}
	case 6, 8:
		r, ok1 := get(s[0], s[1])
		g, ok2 := get(s[2], s[3])
		b, ok3 := get(s[4], s[5])
		if !ok1 || !ok2 || !ok3 {
			return def
		}
		a := uint8(255)
		if len(s) == 8 {
			av, ok := get(s[6], s[7])
			if !ok {
				return def
			}
			a = av
		}
		return color.RGBA{r, g, b, a}
	}
	return def
}

// NewCanvas returns an opaque w x h image flat-filled with bg.
func NewCanvas(w, h int, bg color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	Fill(img, bg)
	return img
}

// Fill paints every pixel of img with c.
func Fill(img *image.RGBA, c color.RGBA) {
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
	}
}

func clampU8f(v float64) uint8 {
	switch {
	case v <= 0:
		return 0
	case v >= 255:
		return 255
	}
	return uint8(v + 0.5)
}

// SplatAA alpha-blends c onto img at fractional (x, y) with weight a in
// [0,1], spread bilinearly over the four surrounding pixels. Out-of-range
// coordinates are clipped. The alpha channel is left opaque.
func SplatAA(img *image.RGBA, x, y, a float64, c color.RGBA) {
	if a <= 0 {
		return
	}
	if a > 1 {
		a = 1
	}
	x0 := int(x)
	if float64(x0) > x {
		x0--
	}
	y0 := int(y)
	if float64(y0) > y {
		y0--
	}
	w := img.Rect.Dx()
	h := img.Rect.Dy()
	if x0+1 < 0 || y0+1 < 0 || x0 >= w || y0 >= h {
		return
	}
	fx := x - float64(x0)
	fy := y - float64(y0)
	omx := 1 - fx
	omy := 1 - fy

	pix := img.Pix
	stride := img.Stride
	cr, cg, cb := float64(c.R), float64(c.G), float64(c.B)

	if y0 >= 0 {
		row := y0 * stride
		if x0 >= 0 {
			if k := a * omx * omy; k > 0 {
				o := row + x0*4
				ik := 1 - k
				pix[o] = clampU8f(float64(pix[o])*ik + cr*k)
				pix[o+1] = clampU8f(float64(pix[o+1])*ik + cg*k)
				pix[o+2] = clampU8f(float64(pix[o+2])*ik + cb*k)
			}
		}
		if x1 := x0 + 1; x1 < w {
			if k := a * fx * omy; k > 0 {
				o := row + x1*4
				ik := 1 - k
				pix[o] = clampU8f(float64(pix[o])*ik + cr*k)
				pix[o+1] = clampU8f(float64(pix[o+1])*ik + cg*k)
				pix[o+2] = clampU8f(float64(pix[o+2])*ik + cb*k)
			}
		}
	}
	if y1 := y0 + 1; y1 < h {
		row := y1 * stride
		if x0 >= 0 {
			if k := a * omx * fy; k > 0 {
				o := row + x0*4
				ik := 1 - k
				pix[o] = clampU8f(float64(pix[o])*ik + cr*k)
				pix[o+1] = clampU8f(float64(pix[o+1])*ik + cg*k)
				pix[o+2] = clampU8f(float64(pix[o+2])*ik + cb*k)
			}
		}
		if x1 := x0 + 1; x1 < w {
			if k := a * fx * fy; k > 0 {
				o := row + x1*4
				ik := 1 - k
				pix[o] = clampU8f(float64(pix[o])*ik + cr*k)
				pix[o+1] = clampU8f(float64(pix[o+1])*ik + cg*k)
				pix[o+2] = clampU8f(float64(pix[o+2])*ik + cb*k)
			}
		}
	}
}

// Line draws an anti-aliased line from (x0,y0) to (x1,y1) by splatting
// along it. width scales the per-sample alpha, not the geometry.
func Line(img *image.RGBA, x0, y0, x1, y1, alpha float64, c color.RGBA) {
	dx := x1 - x0
	dy := y1 - y0
	n := int(math.Sqrt(dx*dx+dy*dy)) + 1
	invN := 1.0 / float64(n)
	sx := dx * invN
	sy := dy * invN
	px, py := x0, y0
	for i := 0; i <= n; i++ {
		SplatAA(img, px, py, alpha, c)
		px += sx
		py += sy
	}
}

type accumCell struct {
	r, g, b float32
	n       uint32
}

// Accumulator is a compact AoS RGB+count buffer for density plots (strange
// attractors, fractal flames): hits are summed with 1 cache-line touch per
// random hit (vs 4 separate float64 slices), then ToImage tone-maps once.
type Accumulator struct {
	W, H  int
	cells []accumCell
}

func NewAccumulator(w, h int) *Accumulator {
	return &Accumulator{W: w, H: h, cells: make([]accumCell, w*h)}
}

// Add deposits colour (r,g,b in [0,1]) at integer pixel (x,y).
func (a *Accumulator) Add(x, y int, r, g, b float64) {
	if uint(x) >= uint(a.W) || uint(y) >= uint(a.H) {
		return
	}
	c := &a.cells[y*a.W+x]
	c.r += float32(r)
	c.g += float32(g)
	c.b += float32(b)
	c.n++
}

// AddHit increments only the hit count at integer pixel (x,y) for monochrome
// density plots, skipping three RGB float additions per hit.
func (a *Accumulator) AddHit(x, y int) {
	if uint(x) >= uint(a.W) || uint(y) >= uint(a.H) {
		return
	}
	a.cells[y*a.W+x].n++
}

// ToImage tone-maps the accumulator with a log density curve (the standard
// fractal-flame mapping) over bg. gamma > 0 lifts the shadows; vibrancy in
// [0,1] blends per-hit colour (1) against a flat ink density (0).
func (a *Accumulator) ToImage(bg, ink color.RGBA, gamma, vibrancy float64) *image.RGBA {
	img := NewCanvas(a.W, a.H, bg)
	var maxN uint32
	for i := range a.cells {
		if n := a.cells[i].n; n > maxN {
			maxN = n
		}
	}
	if maxN == 0 {
		return img
	}
	invLogMax := 1.0 / math.Log(float64(maxN)+1)
	invGamma := 1.0
	if gamma > 0 {
		invGamma = 1.0 / gamma
	}

	// Precompute tone-curve values for the most frequent small integer counts.
	const lutSize = 256
	var densityLUT [lutSize]float64
	for n := 1; n < lutSize; n++ {
		d := math.Log(float64(n)+1) * invLogMax
		densityLUT[n] = math.Pow(d, invGamma)
	}

	bgR, bgG, bgB := float64(bg.R), float64(bg.G), float64(bg.B)
	inkBaseR := (1 - vibrancy) * float64(ink.R)
	inkBaseG := (1 - vibrancy) * float64(ink.G)
	inkBaseB := (1 - vibrancy) * float64(ink.B)
	vib255 := vibrancy * 255.0

	pix := img.Pix
	for i := range a.cells {
		c := a.cells[i]
		if c.n == 0 {
			continue
		}
		var d float64
		if c.n < lutSize {
			d = densityLUT[c.n]
		} else {
			d = math.Pow(math.Log(float64(c.n)+1)*invLogMax, invGamma)
		}
		fr, fg, fb := inkBaseR, inkBaseG, inkBaseB
		if c.r+c.g+c.b > 0 {
			invN := vib255 / float64(c.n)
			fr += float64(c.r) * invN
			fg += float64(c.g) * invN
			fb += float64(c.b) * invN
		}
		o := i * 4
		invD := 1 - d
		pix[o] = clampU8f(bgR*invD + fr*d)
		pix[o+1] = clampU8f(bgG*invD + fg*d)
		pix[o+2] = clampU8f(bgB*invD + fb*d)
	}
	return img
}
