package compositor

import (
	"image"
	"math"
)

// Transform places a layer's already-fitted (canvas-sized) content within
// the canvas: move (as a fraction of canvas width/height, 0 = centred),
// scale and rotate (degrees, positive = clockwise), all about the canvas
// centre. It runs after Fit and before the layer's filter Chain, so Fit
// decides the base framing and Transform nudges it.
type Transform struct {
	OffsetX  float64 `json:"offsetX,omitempty"`  // fraction of canvas width
	OffsetY  float64 `json:"offsetY,omitempty"`  // fraction of canvas height
	Scale    float64 `json:"scale,omitempty"`    // >0, default 1 (0 is treated as 1)
	Rotation float64 `json:"rotation,omitempty"` // degrees, default 0
}

// IsIdentity reports whether t has no visible effect. A zero Scale (e.g. an
// omitted field decoding to its Go zero value) is treated as the default 1.
func (t Transform) IsIdentity() bool {
	s := t.Scale
	if s == 0 {
		s = 1
	}
	return t.OffsetX == 0 && t.OffsetY == 0 && s == 1 && mod360(t.Rotation) == 0
}

func mod360(deg float64) float64 {
	m := math.Mod(deg, 360)
	if m < 0 {
		m += 360
	}
	return m
}

// ApplyTransform returns a new w x h straight-alpha RGBA: src (already w x h)
// moved/scaled/rotated about the canvas centre. src is not mutated. Content
// that maps outside src's bounds is fully transparent — never clamped or
// smeared from the border — so a moved/rotated layer correctly reveals
// whatever is beneath it in the stack.
func ApplyTransform(src *image.RGBA, t Transform, w, h int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	if w <= 0 || h <= 0 {
		return dst
	}

	cx, cy := float64(w)/2, float64(h)/2
	theta := t.Rotation * math.Pi / 180
	sinT, cosT := math.Sincos(theta)

	scale := t.Scale
	if scale == 0 {
		scale = 1
	}
	if math.Abs(scale) < 1e-6 {
		scale = 1e-6
	}
	invScale := 1.0 / scale

	offX := t.OffsetX * float64(w)
	offY := t.OffsetY * float64(h)

	// Precompute affine scanline deltas so the inner dx loop uses additions
	// instead of divisions and multiplications.
	dFxDx := cosT * invScale
	dFyDx := -sinT * invScale
	pxStart := 0.5 - cx - offX

	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	fsw, fsh := float64(sw), float64(sh)
	sBase := src.PixOffset(sb.Min.X, sb.Min.Y)
	sPix, sStride := src.Pix, src.Stride
	w4 := w * 4

	for dy := 0; dy < h; dy++ {
		py0 := float64(dy) + 0.5 - cy - offY
		fx := (pxStart*cosT+py0*sinT)*invScale + cx - 0.5
		fy := (-pxStart*sinT+py0*cosT)*invScale + cy - 0.5
		di := dy * dst.Stride
		drow := dst.Pix[di : di+w4 : di+w4]
		for dx := 0; dx < w; dx++ {
			if fx > -1 && fx < fsw && fy > -1 && fy < fsh {
				r, g, b, a := bilinearSampleTransparentFast(sPix, sStride, sBase, sw, sh, fx, fy)
				o := dx * 4
				drow[o], drow[o+1], drow[o+2], drow[o+3] = r, g, b, a
			}
			fx += dFxDx
			fy += dFyDx
		}
	}
	return dst
}

func bilinearSampleTransparentFast(pix []uint8, stride, base, sw, sh int, fx, fy float64) (r, g, b, a uint8) {
	x0 := math.Floor(fx)
	y0 := math.Floor(fy)
	tx := fx - x0
	ty := fy - y0
	ix0, iy0 := int(x0), int(y0)

	const inv255 = 1.0 / 255.0
	var r00, g00, b00, a00 float64
	var r10, g10, b10, a10 float64
	var r01, g01, b01, a01 float64
	var r11, g11, b11, a11 float64

	if iy0 >= 0 && iy0 < sh {
		row0 := base + iy0*stride
		if ix0 >= 0 && ix0 < sw {
			o := row0 + ix0*4
			a00 = float64(pix[o+3]) * inv255
			f := inv255 * a00
			r00 = float64(pix[o]) * f
			g00 = float64(pix[o+1]) * f
			b00 = float64(pix[o+2]) * f
		}
		if ix1 := ix0 + 1; ix1 >= 0 && ix1 < sw {
			o := row0 + ix1*4
			a10 = float64(pix[o+3]) * inv255
			f := inv255 * a10
			r10 = float64(pix[o]) * f
			g10 = float64(pix[o+1]) * f
			b10 = float64(pix[o+2]) * f
		}
	}
	if iy1 := iy0 + 1; iy1 >= 0 && iy1 < sh {
		row1 := base + iy1*stride
		if ix0 >= 0 && ix0 < sw {
			o := row1 + ix0*4
			a01 = float64(pix[o+3]) * inv255
			f := inv255 * a01
			r01 = float64(pix[o]) * f
			g01 = float64(pix[o+1]) * f
			b01 = float64(pix[o+2]) * f
		}
		if ix1 := ix0 + 1; ix1 >= 0 && ix1 < sw {
			o := row1 + ix1*4
			a11 = float64(pix[o+3]) * inv255
			f := inv255 * a11
			r11 = float64(pix[o]) * f
			g11 = float64(pix[o+1]) * f
			b11 = float64(pix[o+2]) * f
		}
	}

	ap := bilerp(a00, a10, a01, a11, tx, ty)
	if ap <= 1e-6 {
		return 0, 0, 0, 0
	}
	invAp := 1.0 / ap
	rp := bilerp(r00, r10, r01, r11, tx, ty)
	gp := bilerp(g00, g10, g01, g11, tx, ty)
	bp := bilerp(b00, b10, b01, b11, tx, ty)
	return to8(rp * invAp), to8(gp * invAp), to8(bp * invAp), to8(ap)
}

func bilerp(v00, v10, v01, v11, tx, ty float64) float64 {
	top := v00 + (v10-v00)*tx
	bottom := v01 + (v11-v01)*tx
	return top + (bottom-top)*ty
}
