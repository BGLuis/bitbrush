package filters

import (
	"image"
	"image/color"
	"math"
)

// ColorOverlay blends a single flat colour over the whole image with a
// chosen blend mode and opacity — the classic photo "colour wash".
//
// Params:
//
//	color    string, hex overlay colour (default "#ff8800")
//	mode     string, "normal" (default), "multiply", "screen", "overlay" or "color"
//	opacity  float,  0..1 mix of the blended result over the original (default 0.3)
func ColorOverlay(src *image.RGBA, p Params) (*image.RGBA, error) {
	ov := hexOr(p.String("color", "#ff8800"), color.RGBA{R: 255, G: 136, A: 255})
	mode := p.String("mode", "normal")
	opacity := clampF(p.Float("opacity", 0.3), 0, 1)

	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := newLike(src)
	if w == 0 || h == 0 {
		return dst, nil
	}

	or, og, ob := float64(ov.R)/255, float64(ov.G)/255, float64(ov.B)/255
	w4 := w * 4

	if mode != "color" {
		// Channel-independent modes reduce to three 256-entry LUTs.
		blend := func(base, over float64) float64 {
			switch mode {
			case "multiply":
				return base * over
			case "screen":
				return 1 - (1-base)*(1-over)
			case "overlay":
				if base < 0.5 {
					return 2 * base * over
				}
				return 1 - 2*(1-base)*(1-over)
			default: // "normal"
				return over
			}
		}
		var lutR, lutG, lutB [256]uint8
		for i := 0; i < 256; i++ {
			v := float64(i) / 255
			lutR[i] = clampU8(math.Round((v + (blend(v, or)-v)*opacity) * 255))
			lutG[i] = clampU8(math.Round((v + (blend(v, og)-v)*opacity) * 255))
			lutB[i] = clampU8(math.Round((v + (blend(v, ob)-v)*opacity) * 255))
		}
		for y := 0; y < h; y++ {
			si := src.PixOffset(b.Min.X, b.Min.Y+y)
			srow := src.Pix[si : si+w4 : si+w4]
			di := y * dst.Stride
			drow := dst.Pix[di : di+w4 : di+w4]
			for x := 0; x < w4; x += 4 {
				drow[x] = lutR[srow[x]]
				drow[x+1] = lutG[srow[x+1]]
				drow[x+2] = lutB[srow[x+2]]
				drow[x+3] = srow[x+3]
			}
		}
		return dst, nil
	}

	ovLuma := 0.2126*or + 0.7152*og + 0.0722*ob
	invOvLuma := 0.0
	if ovLuma > 1e-6 {
		invOvLuma = 1.0 / ovLuma
	}
	inv255 := 1.0 / 255.0

	for y := 0; y < h; y++ {
		si := src.PixOffset(b.Min.X, b.Min.Y+y)
		srow := src.Pix[si : si+w4 : si+w4]
		di := y * dst.Stride
		drow := dst.Pix[di : di+w4 : di+w4]
		for x := 0; x < w4; x += 4 {
			br := float64(srow[x]) * inv255
			bg := float64(srow[x+1]) * inv255
			bb := float64(srow[x+2]) * inv255

			// Keep the base luma, take the overlay's hue: scale the
			// overlay so its luma matches this pixel's.
			k := (0.2126*br + 0.7152*bg + 0.0722*bb) * invOvLuma
			rr, rg, rb := or*k, og*k, ob*k

			drow[x] = clampU8(math.Round((br + (rr-br)*opacity) * 255))
			drow[x+1] = clampU8(math.Round((bg + (rg-bg)*opacity) * 255))
			drow[x+2] = clampU8(math.Round((bb + (rb-bb)*opacity) * 255))
			drow[x+3] = srow[x+3]
		}
	}
	return dst, nil
}

func init() { Register("coloroverlay", ColorOverlay) }
