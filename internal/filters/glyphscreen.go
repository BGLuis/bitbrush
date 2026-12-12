package filters

import (
	"image"
	"image/color"
	"math"
)

// GlyphScreen replaces each cell of src with a single procedural mark whose
// size or ink density tracks the cell's darkness. It covers the "cross",
// "diagonal", "diamond" and "lines" art styles in one filter, drawn without
// a font (the glyphs — ◆ × ╱ — are outside basicfont's ASCII range).
//
// Params:
//
//	cell        int,    px cell edge, default 10 (clamped >= 1)
//	shape       string, "cross" (default), "diagonal", "backslash",
//	            "vertical", "horizontal", "plus", "diamond" or "dot"
//	colored     bool,   tint the mark by the cell's mean colour (default true)
//	background  string, hex fill behind the mark (default "#000000")
//	weight      float,  stroke width in px for the line shapes, default 2
//	invert      bool,   drive the mark from brightness instead of darkness (default false)
func GlyphScreen(src *image.RGBA, p Params) (*image.RGBA, error) {
	cell := clampInt(p.Int("cell", 10), 1, 1<<20)
	shape := p.String("shape", "cross")
	colored := p.Bool("colored", true)
	invert := p.Bool("invert", false)
	weight := clampF(p.Float("weight", 2), 0.5, 64)
	bg := hexOr(p.String("background", "#000000"), color.RGBA{A: 255})
	flatFG := color.RGBA{R: 224, G: 224, B: 224, A: 255}

	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := newLike(src)
	if w == 0 || h == 0 {
		return dst, nil
	}
	half := weight/2 + 0.5
	half2 := half * half

	for cy := 0; cy < h; cy += cell {
		y1 := min(cy+cell, h)
		for cx := 0; cx < w; cx += cell {
			x1 := min(cx+cell, w)
			cw, chh := x1-cx, y1-cy

			avg := blockAverage(src, b.Min.X+cx, b.Min.Y+cy, cw, chh)
			t := 1 - luma(avg.R, avg.G, avg.B)/255 // ink coverage: darker -> more
			if invert {
				t = 1 - t
			}
			fg := flatFG
			if colored {
				fg = color.RGBA{R: avg.R, G: avg.G, B: avg.B, A: 255}
			}

			fcx := float64(cx) + float64(cw)/2
			fcy := float64(cy) + float64(chh)/2
			rad := t * math.Min(float64(cw), float64(chh)) / 2
			rad2 := rad * rad

			// Precompute the cell's ink colour once instead of lerping per pixel.
			var inkR, inkG, inkB uint8
			if shape == "dot" || shape == "diamond" {
				inkR, inkG, inkB = fg.R, fg.G, fg.B
			} else {
				inkR = lerpByte(bg.R, fg.R, t)
				inkG = lerpByte(bg.G, fg.G, t)
				inkB = lerpByte(bg.B, fg.B, t)
			}

			// Precompute cell diagonal segment constants once per cell.
			dxDiag := float64(cw)
			dyDiag := float64(chh)
			invDiagL2 := 1.0 / (dxDiag*dxDiag + dyDiag*dyDiag)
			fcx0, fcy0, fcy1 := float64(cx), float64(cy), float64(y1)

			for y := cy; y < y1; y++ {
				di := dst.PixOffset(cx, y)
				si := src.PixOffset(b.Min.X+cx, b.Min.Y+y)
				py := float64(y) + 0.5
				adY := math.Abs(py - fcy)
				for x := cx; x < x1; x++ {
					px := float64(x) + 0.5
					var hit bool
					switch shape {
					case "dot":
						ddx, ddy := px-fcx, py-fcy
						hit = ddx*ddx+ddy*ddy <= rad2
					case "diamond":
						hit = math.Abs(px-fcx)+adY <= rad
					case "vertical":
						hit = math.Abs(px-fcx) <= half
					case "horizontal":
						hit = adY <= half
					case "plus":
						hit = math.Abs(px-fcx) <= half || adY <= half
					case "diagonal": // '/' from (cx, y1) to (x1, cy)
						pax, pay := px-fcx0, py-fcy1
						u := clampF((pax*dxDiag-pay*dyDiag)*invDiagL2, 0, 1)
						ex, ey := pax-u*dxDiag, pay+u*dyDiag
						hit = ex*ex+ey*ey <= half2
					case "backslash": // '\' from (cx, cy) to (x1, y1)
						pax, pay := px-fcx0, py-fcy0
						u := clampF((pax*dxDiag+pay*dyDiag)*invDiagL2, 0, 1)
						ex, ey := pax-u*dxDiag, pay-u*dyDiag
						hit = ex*ex+ey*ey <= half2
					default: // "cross" — an X
						pax1, pay1 := px-fcx0, py-fcy0
						u1 := clampF((pax1*dxDiag+pay1*dyDiag)*invDiagL2, 0, 1)
						ex1, ey1 := pax1-u1*dxDiag, pay1-u1*dyDiag
						if ex1*ex1+ey1*ey1 <= half2 {
							hit = true
						} else {
							pay2 := py - fcy1
							u2 := clampF((pax1*dxDiag-pay2*dyDiag)*invDiagL2, 0, 1)
							ex2, ey2 := pax1-u2*dxDiag, pay2+u2*dyDiag
							hit = ex2*ex2+ey2*ey2 <= half2
						}
					}
					if hit {
						dst.Pix[di], dst.Pix[di+1], dst.Pix[di+2] = inkR, inkG, inkB
					} else {
						dst.Pix[di], dst.Pix[di+1], dst.Pix[di+2] = bg.R, bg.G, bg.B
					}
					dst.Pix[di+3] = src.Pix[si+3]
					di += 4
					si += 4
				}
			}
		}
	}
	return dst, nil
}

func init() { Register("glyphscreen", GlyphScreen) }
