package filters

import "image"

// Bloom extracts the bright parts of src, blurs them and screen-blends the
// halo back — the glow around highlights (and around bright glyphs, the
// "character bloom" look, with a lower threshold).
//
// Params:
//
//	threshold  float, 0..1 luma above which a pixel contributes to the glow (default 0.75)
//	radius     int,   blur radius of the halo px (default 12)
//	intensity  float, 0..2 how strongly the halo is added back (default 0.8)
func Bloom(src *image.RGBA, p Params) (*image.RGBA, error) {
	threshold := clampF(p.Float("threshold", 0.75), 0, 1)
	radius := clampInt(p.Int("radius", 12), 0, 1<<12)
	intensity := clampF(p.Float("intensity", 0.8), 0, 4)

	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := newLike(src)
	if w == 0 || h == 0 {
		return dst, nil
	}

	// Bright pass -> its own opaque image so the blur doesn't bleed
	// transparency in. Reuse dst as scratch during the in-place box blur
	// (2 buffers total instead of 4).
	cut := threshold * 255
	bright := image.NewRGBA(image.Rect(0, 0, w, h))
	w4 := w * 4
	for y := 0; y < h; y++ {
		si := src.PixOffset(b.Min.X, b.Min.Y+y)
		srow := src.Pix[si : si+w4 : si+w4]
		bi := y * bright.Stride
		brow := bright.Pix[bi : bi+w4 : bi+w4]
		for x := 0; x < w4; x += 4 {
			r, g, bl := srow[x], srow[x+1], srow[x+2]
			if 0.2126*float64(r)+0.7152*float64(g)+0.0722*float64(bl) >= cut {
				brow[x], brow[x+1], brow[x+2] = r, g, bl
			}
			brow[x+3] = 255
		}
	}
	if radius > 0 {
		boxBlurInto(bright, bright, dst, radius, nil)
	}
	halo := bright

	// Precompute addFactor LUT for halo*intensity/255 clamped to [0,1].
	var addLUT [256]float64
	inv255 := 1.0 / 255.0
	for i := 0; i < 256; i++ {
		a := float64(i) * inv255 * intensity
		if a > 1 {
			a = 1
		}
		addLUT[i] = a
	}

	// screen(base, halo*intensity), alpha carried from src.
	for y := 0; y < h; y++ {
		si := src.PixOffset(b.Min.X, b.Min.Y+y)
		srow := src.Pix[si : si+w4 : si+w4]
		hi := y * halo.Stride
		hrow := halo.Pix[hi : hi+w4 : hi+w4]
		di := y * dst.Stride
		drow := dst.Pix[di : di+w4 : di+w4]
		for x := 0; x < w4; x += 4 {
			ar := addLUT[hrow[x]]
			ag := addLUT[hrow[x+1]]
			ab := addLUT[hrow[x+2]]
			drow[x] = clampU8((1 - (1-float64(srow[x])*inv255)*(1-ar)) * 255)
			drow[x+1] = clampU8((1 - (1-float64(srow[x+1])*inv255)*(1-ag)) * 255)
			drow[x+2] = clampU8((1 - (1-float64(srow[x+2])*inv255)*(1-ab)) * 255)
			drow[x+3] = srow[x+3]
		}
	}
	return dst, nil
}

func init() { Register("bloom", Bloom) }
