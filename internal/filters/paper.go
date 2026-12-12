package filters

import (
	"image"
	"image/color"
)

// Paper re-prints src onto a sheet of textured, optionally aged paper: the
// image is toned toward sepia, multiplied through a warm paper colour, then
// modulated by procedural fibre grain, large-scale mottling, directional
// fibres, sparse dark specks and a soft edge vignette.
//
// The texture is pure value noise keyed on (x, y, seed) — no rand, no time —
// so a given seed + params reproduce the same sheet exactly.
//
// Params:
//
//	seed      int,    texture seed (default 0)
//	paper     string, hex paper colour (default "#f3ecd8", a warm cream)
//	age       float,  0..1 sepia toning + ink fade (default 0.5)
//	grain     float,  0..1 fine fibre grain strength (default 0.35)
//	mottle    float,  0..1 large soft blotchiness (default 0.3)
//	fibers    float,  0..1 vertical fibre streaking (default 0.2)
//	scale     float,  0.5..8 texture feature-size multiplier (default 2)
//	vignette  float,  0..1 edge darkening (default 0.25)
//
// Alpha is carried through per pixel; src is not mutated.
func Paper(src *image.RGBA, p Params) (*image.RGBA, error) {
	seed := p.Int("seed", 0)
	paper := hexOr(p.String("paper", "#f3ecd8"), color.RGBA{243, 236, 216, 255})
	age := clampF(p.Float("age", 0.5), 0, 1)
	grain := clampF(p.Float("grain", 0.35), 0, 1)
	mottle := clampF(p.Float("mottle", 0.30), 0, 1)
	fibers := clampF(p.Float("fibers", 0.20), 0, 1)
	scale := clampF(p.Float("scale", 2), 0.5, 8)
	vignette := clampF(p.Float("vignette", 0.25), 0, 1)

	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := newLike(src)
	if w == 0 || h == 0 {
		return dst, nil
	}

	pr, pg, pb := float64(paper.R)/255, float64(paper.G)/255, float64(paper.B)/255
	fade := age * 0.08
	oneMinusFade := 1 - fade
	fadeR, fadeG, fadeB := fade*pr, fade*pg, fade*pb
	prF, pgF, pbF := pr*oneMinusFade, pg*oneMinusFade, pb*oneMinusFade
	inv255 := 1.0 / 255.0
	invW := 1.0 / float64(w)
	invH := 1.0 / float64(h)

	motScale := 0.60 * mottle
	grnScale := 0.24 * grain
	fibScale := 0.30 * fibers
	speckDrop := 0.45 * grain

	stepMot := 1.0 / (90 * scale)
	stepGrn := 1.0 / 1.7
	stepFibX := 1.0 / (2.5 * scale)
	stepFibY := 1.0 / (70 * scale)
	const motNorm = 1.0 / (1.0 + 0.5 + 0.25 + 0.125)
	w4 := w * 4

	for y := 0; y < h; y++ {
		si := src.PixOffset(b.Min.X, b.Min.Y+y)
		srow := src.Pix[si : si+w4 : si+w4]
		di := y * dst.Stride
		drow := dst.Pix[di : di+w4 : di+w4]
		fy := float64(y)
		ndy := (fy+0.5)*invH - 0.5
		ndy2 := ndy * ndy

		var mot0, mot1, mot2, mot3 rowValueNoise
		if mottle > 0 {
			ym := fy * stepMot
			mot0 = newRowValueNoise(ym, stepMot, seed)
			mot1 = newRowValueNoise(ym*2, stepMot*2, seed+101)
			mot2 = newRowValueNoise(ym*4, stepMot*4, seed+202)
			mot3 = newRowValueNoise(ym*8, stepMot*8, seed+303)
		}
		var grnRow rowValueNoise
		if grain > 0 {
			grnRow = newRowValueNoise(fy*stepGrn, stepGrn, seed+7)
		}
		var fibRow rowValueNoise
		if fibers > 0 {
			fibRow = newRowValueNoise(fy*stepFibY, stepFibX, seed+13)
		}

		for x := 0; x < w; x++ {
			o := x * 4
			r, g, bl := float64(srow[o]), float64(srow[o+1]), float64(srow[o+2])

			// Sepia toning, mixed in by `age`.
			sr := 0.393*r + 0.769*g + 0.189*bl
			sg := 0.349*r + 0.686*g + 0.168*bl
			sb := 0.272*r + 0.534*g + 0.131*bl
			cr := clamp01((r + age*(sr-r)) * inv255)
			cg := clamp01((g + age*(sg-g)) * inv255)
			cb := clamp01((bl + age*(sb-bl)) * inv255)

			// Paper texture multiplier.
			tex := 1.0
			if mottle > 0 {
				mot := (mot0.at(x) + 0.5*mot1.at(x) + 0.25*mot2.at(x) + 0.125*mot3.at(x)) * motNorm
				tex += motScale * (mot - 0.5)
			}
			if grain > 0 {
				tex += grnScale * (grnRow.at(x) - 0.5)
				if hashNoise(x, y, seed+99) > 0.9975 {
					tex -= speckDrop
				}
			}
			if fibers > 0 {
				tex += fibScale * (fibRow.at(x) - 0.5)
			}
			tex = clampF(tex, 0.25, 1.15)

			// Radial vignette: (Hypot(ndx,ndy)/Hypot(0.5,0.5))^2 == 2*(ndx^2+ndy^2).
			k := tex
			if vignette > 0 {
				ndx := (float64(x)+0.5)*invW - 0.5
				d2 := 2 * (ndx*ndx + ndy2)
				k = tex * (1 - vignette*clampF(d2*1.15-0.12, 0, 1))
			}

			or := cr*prF*k + fadeR
			og := cg*pgF*k + fadeG
			ob := cb*pbF*k + fadeB

			drow[o] = clampU8(or * 255)
			drow[o+1] = clampU8(og * 255)
			drow[o+2] = clampU8(ob * 255)
			drow[o+3] = srow[o+3]
		}
	}
	return dst, nil
}

func init() { Register("paper", Paper) }
