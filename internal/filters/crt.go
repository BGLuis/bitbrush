package filters

import (
	"image"
	"math"
)

// CRT wraps src onto a curved cathode-ray tube: barrel distortion, an RGB
// phosphor mask, scanlines and an edge vignette. Pixels that curve off the
// tube are black.
//
// Params:
//
//	curvature  float, 0..0.5 barrel amount (default 0.15)
//	zoom       float, 0.5..1.5 scale before warp, <1 shows the bezel (default 1.0)
//	scanline   float, 0..1 scanline darkening (default 0.4)
//	mask       float, 0..1 RGB phosphor-stripe strength (default 0.2)
//	vignette   float, 0..1 corner darkening (default 0.3)
func CRT(src *image.RGBA, p Params) (*image.RGBA, error) {
	curvature := clampF(p.Float("curvature", 0.15), 0, 0.5)
	zoom := clampF(p.Float("zoom", 1.0), 0.5, 1.5)
	scan := clampF(p.Float("scanline", 0.4), 0, 1)
	mask := clampF(p.Float("mask", 0.2), 0, 1)
	vig := clampF(p.Float("vignette", 0.3), 0, 1)

	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := newLike(src)
	if w == 0 || h == 0 {
		return dst, nil
	}

	baseOff := src.PixOffset(b.Min.X, b.Min.Y)
	sPix, sStride := src.Pix, src.Stride
	w4 := w * 4
	invZoom := 1.0 / zoom
	invW2 := 2.0 / float64(w)
	invH2 := 2.0 / float64(h)
	wScale := 0.5 * float64(w-1)
	hScale := 0.5 * float64(h-1)
	oneMinusMask := 1.0 - mask

	// 1024-entry cosine LUT over [0, 2*pi) for scanlines (cos(fy*pi) has period 2).
	const cosLUTSize = 1024
	var cosLUT [cosLUTSize]float64
	if scan > 0 {
		for i := 0; i < cosLUTSize; i++ {
			cosLUT[i] = 1.0 - scan*(0.5+0.5*math.Cos(float64(i)*(2*math.Pi/cosLUTSize)))
		}
	}

	for y := 0; y < h; y++ {
		di := y * dst.Stride
		drow := dst.Pix[di : di+w4 : di+w4]
		si := baseOff + y*sStride
		srow := sPix[si : si+w4 : si+w4]
		// Normalised [-1,1] coords.
		vv := ((float64(y)+0.5)*invH2 - 1) * invZoom
		vv2 := vv * vv
		colMod := 0
		for x := 0; x < w; x++ {
			o := x * 4
			uu := ((float64(x)+0.5)*invW2 - 1) * invZoom
			r2 := uu*uu + vv2
			warp := 1 + curvature*r2
			wu := uu * warp
			wv := vv * warp

			drow[o+3] = srow[o+3]
			if wu < -1 || wu > 1 || wv < -1 || wv > 1 {
				drow[o], drow[o+1], drow[o+2] = 0, 0, 0
				colMod++
				if colMod == 3 {
					colMod = 0
				}
				continue
			}

			fx := (wu + 1) * wScale
			fy := (wv + 1) * hScale
			cr, cg, cb := bilinearRGBFloat(sPix, sStride, baseOff, w, h, fx, fy)

			// Scanlines from the sampled row.
			if scan > 0 {
				idx := int(fy*(cosLUTSize/2)+0.5) & (cosLUTSize - 1)
				m := cosLUT[idx]
				cr, cg, cb = cr*m, cg*m, cb*m
			}
			// RGB phosphor stripes across x.
			if mask > 0 {
				switch colMod {
				case 0:
					cg, cb = cg*oneMinusMask, cb*oneMinusMask
				case 1:
					cr, cb = cr*oneMinusMask, cb*oneMinusMask
				default:
					cr, cg = cr*oneMinusMask, cg*oneMinusMask
				}
			}
			// Edge vignette on the warped radius.
			if vig > 0 {
				f := 1 - vig*smoothstep(0.5, 1.6, r2)
				cr, cg, cb = cr*f, cg*f, cb*f
			}

			drow[o] = clampU8(cr)
			drow[o+1] = clampU8(cg)
			drow[o+2] = clampU8(cb)
			colMod++
			if colMod == 3 {
				colMod = 0
			}
		}
	}
	return dst, nil
}

func init() { Register("crt", CRT) }
