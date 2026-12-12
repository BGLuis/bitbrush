package filters

import (
	"image"
	"math"
)

// Chromatic simulates lens chromatic aberration: the red and blue channels
// are sampled with a small opposing offset, growing toward the frame edge
// in the radial mode.
//
// Params:
//
//	strength  float, px offset between the R and B samples (default 3)
//	radial    bool,  offset along the centre->pixel direction, scaled by
//	          distance, vs a flat horizontal offset (default true)
func Chromatic(src *image.RGBA, p Params) (*image.RGBA, error) {
	strength := clampF(p.Float("strength", 3), 0, 256)
	radial := p.Bool("radial", true)

	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := newLike(src)
	if w == 0 || h == 0 {
		return dst, nil
	}
	cx, cy := float64(w-1)/2, float64(h-1)/2
	maxD := math.Hypot(cx, cy)
	if maxD == 0 {
		maxD = 1
	}
	// In radial mode dx/d * strength*(d/maxD) cancels d identically, so no
	// per-pixel Hypot/Sqrt is needed.
	radialFactor := strength / maxD
	baseOff := src.PixOffset(b.Min.X, b.Min.Y)
	sPix, sStride := src.Pix, src.Stride
	w4 := w * 4

	if radial {
		for y := 0; y < h; y++ {
			fy := float64(y)
			oy := (fy - cy) * radialFactor
			si := baseOff + y*sStride
			srow := sPix[si : si+w4 : si+w4]
			di := y * dst.Stride
			drow := dst.Pix[di : di+w4 : di+w4]
			for x := 0; x < w; x++ {
				fx := float64(x)
				ox := (fx - cx) * radialFactor
				o := x * 4
				drow[o] = bilinearChannel(sPix, sStride, baseOff, w, h, fx+ox, fy+oy, 0)
				drow[o+1] = srow[o+1]
				drow[o+2] = bilinearChannel(sPix, sStride, baseOff, w, h, fx-ox, fy-oy, 2)
				drow[o+3] = srow[o+3]
			}
		}
	} else {
		for y := 0; y < h; y++ {
			fy := float64(y)
			si := baseOff + y*sStride
			srow := sPix[si : si+w4 : si+w4]
			di := y * dst.Stride
			drow := dst.Pix[di : di+w4 : di+w4]
			for x := 0; x < w; x++ {
				fx := float64(x)
				o := x * 4
				drow[o] = bilinearChannel(sPix, sStride, baseOff, w, h, fx+strength, fy, 0)
				drow[o+1] = srow[o+1]
				drow[o+2] = bilinearChannel(sPix, sStride, baseOff, w, h, fx-strength, fy, 2)
				drow[o+3] = srow[o+3]
			}
		}
	}
	return dst, nil
}

func init() { Register("chromatic", Chromatic) }
