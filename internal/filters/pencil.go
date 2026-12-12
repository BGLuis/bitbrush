package filters

import (
	"image"
	"image/color"
	"math"
)

// Pencil renders src as a black-graphite pencil drawing. It is the classic
// dodge sketch: grey the image, blur an inverted copy, then colour-dodge the
// grey by that blur so flat areas burn out to paper white and only the
// tonal edges survive as strokes. Optional diagonal graphite hatching fills
// the mid and shadow tones, and the line art is laid onto a paper colour.
//
// Params:
//
//	blur      float,  1..40 dodge blur radius — larger = softer, broader
//	          strokes (default 8)
//	strength  float,  0..1 mix between the flat grey and the full sketch
//	          (default 1)
//	darkness  float,  0.3..4 gamma on the stroke tone; >1 deepens lines
//	          (default 1)
//	hatch     float,  0..1 diagonal graphite hatching in the darker tones
//	          (default 0.3)
//	seed      int,    hatching grain seed (default 0)
//	graphite  string, hex darkest pencil tone (default "#1b1b1b")
//	paper     string, hex paper colour (default "#f6f3ea")
//
// Deterministic: no rand, no time. Alpha is carried through; src is not
// mutated.
func Pencil(src *image.RGBA, p Params) (*image.RGBA, error) {
	blur := clampF(p.Float("blur", 8), 0, 40)
	strength := clampF(p.Float("strength", 1), 0, 1)
	darkness := clampF(p.Float("darkness", 1), 0.3, 4)
	hatch := clampF(p.Float("hatch", 0.3), 0, 1)
	seed := p.Int("seed", 0)
	graphite := hexOr(p.String("graphite", "#1b1b1b"), color.RGBA{27, 27, 27, 255})
	paper := hexOr(p.String("paper", "#f6f3ea"), color.RGBA{246, 243, 234, 255})

	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := newLike(src)
	if w == 0 || h == 0 {
		return dst, nil
	}

	// Since a normalised blur is linear with unit sum, 1 - blur(1 - g) == blur(g),
	// so we blur gray directly with a 3-pass O(1)/px row-major box blur in float32
	// (2 float32 planes = 16 MB at 1080p vs 4 float64 planes = 66 MB).
	gray := make([]float32, w*h)
	w4 := w * 4
	inv255 := 1.0 / 255.0
	for y := 0; y < h; y++ {
		si := src.PixOffset(b.Min.X, b.Min.Y+y)
		srow := src.Pix[si : si+w4 : si+w4]
		grow := gray[y*w : y*w+w : y*w+w]
		for x := 0; x < w; x++ {
			o := x * 4
			grow[x] = float32((0.2126*float64(srow[o]) + 0.7152*float64(srow[o+1]) + 0.0722*float64(srow[o+2])) * inv255)
		}
	}
	blurred := fastBlurPlaneF32(gray, w, h, blur/2)

	gr, gg, gb := float64(graphite.R), float64(graphite.G), float64(graphite.B)
	drC, dgC, dbC := float64(paper.R)-gr, float64(paper.G)-gg, float64(paper.B)-gb

	// 1024-entry cosine LUT for diagonal hatching strokes.
	const cosLUTSize = 1024
	const cosLUTScale = cosLUTSize / (2 * math.Pi)
	var cosLUT [cosLUTSize]float64
	if hatch > 0 {
		for i := 0; i < cosLUTSize; i++ {
			cosLUT[i] = 0.5 + 0.5*math.Cos(float64(i)*(2*math.Pi/cosLUTSize))
		}
	}
	const bigK = 1 << 20

	// 1024-entry gamma LUT when darkness != 1.0.
	const darkLUTSize = 1024
	var darkLUT [darkLUTSize + 1]float64
	useDarkLUT := darkness != 1.0
	if useDarkLUT {
		for i := 0; i <= darkLUTSize; i++ {
			darkLUT[i] = math.Pow(float64(i)/darkLUTSize, darkness)
		}
	}

	for y := 0; y < h; y++ {
		si := src.PixOffset(b.Min.X, b.Min.Y+y)
		srow := src.Pix[si : si+w4 : si+w4]
		di := y * dst.Stride
		drow := dst.Pix[di : di+w4 : di+w4]
		grow := gray[y*w : y*w+w : y*w+w]
		brow := blurred[y*w : y*w+w : y*w+w]
		var hatchNoise rowValueNoise
		if hatch > 0 {
			hatchNoise = newRowValueNoise(float64(y)/40, 1.0/40, seed+5)
		}
		for x := 0; x < w; x++ {
			g := float64(grow[x])

			// Colour-dodge: grey / blur(grey) (identical to grey / (1 - blur(1-grey))).
			d := 1.0
			if den := float64(brow[x]); den > 1e-4 {
				d = g / den
			}
			d = clamp01(d)
			if useDarkLUT {
				d = darkLUT[int(d*darkLUTSize+0.5)]
			}
			d = 1 - strength*(1-d)

			// Diagonal graphite hatching in the darker tones.
			if hatch > 0 {
				if shade := 1 - g; shade > 0.15 {
					n := hatchNoise.at(x)
					a1 := (float64(x+y) + 12*n) * (0.7 * cosLUTScale)
					a2 := (float64(x-y) + 12*n) * (0.5 * cosLUTScale)
					l1 := cosLUT[(int(a1+bigK)-bigK)&(cosLUTSize-1)]
					l2 := cosLUT[(int(a2+bigK)-bigK)&(cosLUTSize-1)]
					line := l1
					if l2 < line {
						line = l2
					}
					grit := 0.85 + 0.15*hashNoise(x, y, seed+31)
					d = clamp01(d - hatch*(shade-0.15)*1.15*(1-line)*grit)
				}
			}

			o := x * 4
			drow[o] = clampU8(gr + d*drC)
			drow[o+1] = clampU8(gg + d*dgC)
			drow[o+2] = clampU8(gb + d*dbC)
			drow[o+3] = srow[o+3]
		}
	}
	return dst, nil
}

func init() { Register("pencil", Pencil) }

// fastBlurPlaneF32 approximates a Gaussian of standard deviation sigma on a
// float32 plane using 3 separable O(1)/px row-major box passes (Kovesi radii).
func fastBlurPlaneF32(src []float32, w, h int, sigma float64) []float32 {
	out := make([]float32, len(src))
	if sigma <= 0 || w == 0 || h == 0 {
		copy(out, src)
		return out
	}

	// Kovesi's 3-box Gaussian radii.
	wIdeal := math.Sqrt(4*sigma*sigma + 1)
	wl := int(math.Floor(wIdeal))
	if wl%2 == 0 {
		wl--
	}
	if wl < 1 {
		wl = 1
	}
	wu := wl + 2
	mIdeal := (12*sigma*sigma - float64(3*wl*wl) - float64(12*wl) - 9) / float64(-4*wl-4)
	m := int(math.Round(mIdeal))
	if m < 0 {
		m = 0
	} else if m > 3 {
		m = 3
	}
	var radii [3]int
	for i := 0; i < 3; i++ {
		if i < m {
			radii[i] = (wl - 1) / 2
		} else {
			radii[i] = (wu - 1) / 2
		}
	}

	tmp := make([]float32, w*h)
	sums := make([]float64, w)
	in := src
	for _, r := range radii {
		if r <= 0 {
			if &in[0] != &out[0] {
				copy(out, in)
			}
			in = out
			continue
		}
		boxBlurPlaneF32Into(out, in, tmp, sums, w, h, r)
		in = out
	}
	return out
}

func boxBlurPlaneF32Into(dst, src, tmp []float32, sums []float64, w, h, radius int) {
	invWin := 1.0 / float64(2*radius+1)
	maxX := w - 1
	maxY := h - 1

	// Horizontal pass: src -> tmp.
	for y := 0; y < h; y++ {
		srow := src[y*w : y*w+w : y*w+w]
		trow := tmp[y*w : y*w+w : y*w+w]
		v0 := float64(srow[0])
		acc := v0 * float64(radius+1)
		for k := 1; k <= radius; k++ {
			kx := k
			if kx > maxX {
				kx = maxX
			}
			acc += float64(srow[kx])
		}
		leftEnd := radius
		if leftEnd > w {
			leftEnd = w
		}
		for x := 0; x < leftEnd; x++ {
			trow[x] = float32(acc * invWin)
			ax := x + radius + 1
			if ax > maxX {
				ax = maxX
			}
			acc += float64(srow[ax]) - v0
		}
		midEnd := w - radius - 1
		for x := leftEnd; x < midEnd; x++ {
			trow[x] = float32(acc * invWin)
			acc += float64(srow[x+radius+1]) - float64(srow[x-radius])
		}
		rightStart := midEnd
		if rightStart < leftEnd {
			rightStart = leftEnd
		}
		for x := rightStart; x < w; x++ {
			trow[x] = float32(acc * invWin)
			ax := x + radius + 1
			if ax > maxX {
				ax = maxX
			}
			rx := x - radius
			if rx < 0 {
				rx = 0
			}
			acc += float64(srow[ax]) - float64(srow[rx])
		}
	}

	// Row-major vertical pass: tmp -> dst.
	row0 := tmp[:w:w]
	initScale := float64(radius + 1)
	for x := 0; x < w; x++ {
		sums[x] = float64(row0[x]) * initScale
	}
	for k := 1; k <= radius; k++ {
		ky := k
		if ky > maxY {
			ky = maxY
		}
		krow := tmp[ky*w : ky*w+w : ky*w+w]
		for x := 0; x < w; x++ {
			sums[x] += float64(krow[x])
		}
	}
	for y := 0; y < h; y++ {
		drow := dst[y*w : y*w+w : y*w+w]
		for x := 0; x < w; x++ {
			drow[x] = float32(sums[x] * invWin)
		}
		if y+1 < h {
			ay := y + radius + 1
			if ay > maxY {
				ay = maxY
			}
			ry := y - radius
			if ry < 0 {
				ry = 0
			}
			if ay != ry {
				addRow := tmp[ay*w : ay*w+w : ay*w+w]
				remRow := tmp[ry*w : ry*w+w : ry*w+w]
				for x := 0; x < w; x++ {
					sums[x] += float64(addRow[x]) - float64(remRow[x])
				}
			}
		}
	}
}

// gaussianBlurPlane returns src (a row-major w*h plane) convolved with a
// separable Gaussian of the given sigma, replicating the border. sigma <= 0
// returns a copy unchanged.
func gaussianBlurPlane(src []float64, w, h int, sigma float64) []float64 {
	out := make([]float64, len(src))
	if sigma <= 0 || w == 0 || h == 0 {
		copy(out, src)
		return out
	}

	radius := int(math.Ceil(sigma * 3))
	if radius < 1 {
		radius = 1
	}
	k := make([]float64, radius+1) // k[0] is the centre tap; symmetric
	var sum float64
	for i := 0; i <= radius; i++ {
		v := math.Exp(-float64(i*i) / (2 * sigma * sigma))
		k[i] = v
		if i == 0 {
			sum += v
		} else {
			sum += 2 * v
		}
	}
	for i := range k {
		k[i] /= sum
	}

	tmp := make([]float64, w*h)
	for y := 0; y < h; y++ {
		row := y * w
		for x := 0; x < w; x++ {
			acc := src[row+x] * k[0]
			for i := 1; i <= radius; i++ {
				xl := x - i
				if xl < 0 {
					xl = 0
				}
				xr := x + i
				if xr >= w {
					xr = w - 1
				}
				acc += (src[row+xl] + src[row+xr]) * k[i]
			}
			tmp[row+x] = acc
		}
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			acc := tmp[y*w+x] * k[0]
			for i := 1; i <= radius; i++ {
				yl := y - i
				if yl < 0 {
					yl = 0
				}
				yr := y + i
				if yr >= h {
					yr = h - 1
				}
				acc += (tmp[yl*w+x] + tmp[yr*w+x]) * k[i]
			}
			out[y*w+x] = acc
		}
	}
	return out
}
