package filters

import (
	"fmt"
	"image"
	"math"
	"strconv"
)

// chromaKey zeros the alpha channel of pixels whose color is within
// `tolerance` of `color` (in sRGB Euclidean distance, 0..1 per channel).
// An optional `feather` (0..1) softens the edge by blending partial alpha.
//
// Params:
//
//	color      string  "#rrggbb" target chroma color (default "#00ff00")
//	tolerance  float   0..1 matching radius in sRGB (default 0.3)
//	feather    float   0..1 softening zone outside tolerance (default 0.05)
//	invert     bool    keep matched pixels instead of removing them (default false)
func chromaKey(src *image.RGBA, p Params) (*image.RGBA, error) {
	colorHex := p.String("color", "#00ff00")
	tolerance := clampF(p.Float("tolerance", 0.3), 0, 1)
	feather := clampF(p.Float("feather", 0.05), 0, 1)
	invert := p.Bool("invert", false)

	tr, tg, tb, err := parseHex(colorHex)
	if err != nil {
		return nil, fmt.Errorf("chroma-key: %w", err)
	}

	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := newLike(src)

	inner := tolerance
	outer := tolerance + feather
	maxDist := 255.0 * math.Sqrt(3)
	invMaxDist := 1.0 / maxDist
	innerScaled := inner * maxDist
	outerScaled := outer * maxDist
	inner2 := innerScaled * innerScaled
	outer2 := outerScaled * outerScaled
	hasFeather := outer > inner
	var invFeather float64
	if hasFeather {
		invFeather = 1.0 / (outer - inner)
	}
	itr, itg, itb := int(tr), int(tg), int(tb)
	w4 := w * 4

	for y := 0; y < h; y++ {
		si := src.PixOffset(b.Min.X, b.Min.Y+y)
		srow := src.Pix[si : si+w4 : si+w4]
		di := y * dst.Stride
		drow := dst.Pix[di : di+w4 : di+w4]
		for x := 0; x < w4; x += 4 {
			r, g, bl, a := srow[x], srow[x+1], srow[x+2], srow[x+3]

			dr := int(r) - itr
			dg := int(g) - itg
			db := int(bl) - itb
			d2 := float64(dr*dr + dg*dg + db*db)

			var newAlpha uint8
			if d2 <= inner2 {
				if invert {
					newAlpha = a
				} else {
					newAlpha = 0
				}
			} else if hasFeather && d2 <= outer2 {
				dist := math.Sqrt(d2) * invMaxDist
				t := (dist - inner) * invFeather
				if invert {
					newAlpha = uint8(float64(a) * (1 - t))
				} else {
					newAlpha = uint8(float64(a) * t)
				}
			} else {
				if invert {
					newAlpha = 0
				} else {
					newAlpha = a
				}
			}

			drow[x] = r
			drow[x+1] = g
			drow[x+2] = bl
			drow[x+3] = newAlpha
		}
	}
	return dst, nil
}

// lumaKey zeros the alpha of pixels whose luminance (Rec.709) is below
// `threshold`. Useful for removing black or white backgrounds from images
// that already have a solid-tone bg.
//
// Params:
//
//	threshold  float   0..1 luminance cut-off (default 0.1)
//	feather    float   0..1 softening zone above threshold (default 0.05)
//	invert     bool    keep dark pixels, remove bright ones (default false)
func lumaKey(src *image.RGBA, p Params) (*image.RGBA, error) {
	threshold := clampF(p.Float("threshold", 0.1), 0, 1)
	feather := clampF(p.Float("feather", 0.05), 0, 1)
	invert := p.Bool("invert", false)

	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := newLike(src)

	inner := threshold * 255.0
	outer := (threshold + feather) * 255.0
	hasFeather := outer > inner
	var invFeather float64
	if hasFeather {
		invFeather = 1.0 / (outer - inner)
	}
	w4 := w * 4

	for y := 0; y < h; y++ {
		si := src.PixOffset(b.Min.X, b.Min.Y+y)
		srow := src.Pix[si : si+w4 : si+w4]
		di := y * dst.Stride
		drow := dst.Pix[di : di+w4 : di+w4]
		for x := 0; x < w4; x += 4 {
			r, g, bl, a := srow[x], srow[x+1], srow[x+2], srow[x+3]

			lum255 := 0.2126*float64(r) + 0.7152*float64(g) + 0.0722*float64(bl)

			var newAlpha uint8
			if lum255 <= inner {
				if invert {
					newAlpha = a
				} else {
					newAlpha = 0
				}
			} else if hasFeather && lum255 <= outer {
				t := (lum255 - inner) * invFeather
				if invert {
					newAlpha = uint8(float64(a) * (1 - t))
				} else {
					newAlpha = uint8(float64(a) * t)
				}
			} else {
				if invert {
					newAlpha = 0
				} else {
					newAlpha = a
				}
			}

			drow[x] = r
			drow[x+1] = g
			drow[x+2] = bl
			drow[x+3] = newAlpha
		}
	}
	return dst, nil
}

// parseHex decodes "#rrggbb" or "rrggbb" into r, g, b uint8.
func parseHex(s string) (uint8, uint8, uint8, error) {
	if len(s) > 0 && s[0] == '#' {
		s = s[1:]
	}
	if len(s) != 6 {
		return 0, 0, 0, fmt.Errorf("bad hex color %q", "#"+s)
	}
	rv, err := strconv.ParseUint(s[0:2], 16, 8)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("bad hex color %q: %w", "#"+s, err)
	}
	gv, err := strconv.ParseUint(s[2:4], 16, 8)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("bad hex color %q: %w", "#"+s, err)
	}
	bv, err := strconv.ParseUint(s[4:6], 16, 8)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("bad hex color %q: %w", "#"+s, err)
	}
	return uint8(rv), uint8(gv), uint8(bv), nil
}

func init() {
	Register("chroma-key", chromaKey)
	Register("luma-key", lumaKey)
}
