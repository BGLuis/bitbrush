package compositor

import (
	"fmt"
	"image"
)

// Composite returns a new image the size of base with over blended on top
// using mode and a layer opacity in [0,1]. Both inputs are treated as
// straight-alpha 8-bit RGBA (the browser ImageData convention); neither is
// mutated. over must already match base's dimensions — call Fit first.
//
// An unrecognised mode is treated as Normal. The result is straight-alpha;
// a fully transparent output pixel is transparent black.
func Composite(base, over *image.RGBA, mode BlendMode, opacity float64) (*image.RGBA, error) {
	bb, ob := base.Bounds(), over.Bounds()
	if bb.Dx() != ob.Dx() || bb.Dy() != ob.Dy() {
		return nil, fmt.Errorf("compositor: size mismatch, base %dx%d vs over %dx%d",
			bb.Dx(), bb.Dy(), ob.Dx(), ob.Dy())
	}
	blend, ok := blendFn(mode)
	if !ok {
		blend, _ = blendFn(BlendNormal)
	}
	opacity = clamp01(opacity)
	w, h := bb.Dx(), bb.Dy()
	if opacity == 0 {
		return cloneRGBA(base), nil
	}

	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	w4 := w * 4
	const inv255 = 1.0 / 255.0
	isNormal := !ok || mode == BlendNormal || mode == ""

	if isNormal {
		opaqueLayer := opacity == 1
		for y := 0; y < h; y++ {
			bi := base.PixOffset(bb.Min.X, bb.Min.Y+y)
			brow := base.Pix[bi : bi+w4 : bi+w4]
			oi := over.PixOffset(ob.Min.X, ob.Min.Y+y)
			orow := over.Pix[oi : oi+w4 : oi+w4]
			di := y * dst.Stride
			drow := dst.Pix[di : di+w4 : di+w4]
			for x := 0; x < w4; x += 4 {
				oa := orow[x+3]
				if oa == 0 {
					drow[x], drow[x+1], drow[x+2], drow[x+3] = brow[x], brow[x+1], brow[x+2], brow[x+3]
					continue
				}
				if opaqueLayer && oa == 255 {
					drow[x], drow[x+1], drow[x+2], drow[x+3] = orow[x], orow[x+1], orow[x+2], 255
					continue
				}
				baByte := brow[x+3]
				if baByte == 0 {
					drow[x], drow[x+1], drow[x+2] = orow[x], orow[x+1], orow[x+2]
					drow[x+3] = to8(float64(oa) * inv255 * opacity)
					continue
				}
				ba := float64(baByte) * inv255
				sa := float64(oa) * inv255 * opacity
				ao := sa + ba*(1-sa)
				invAo := 1.0 / ao
				wBase := (1 - sa) * ba * invAo
				wSrc := sa * invAo
				drow[x] = to8(float64(orow[x])*inv255*wSrc + float64(brow[x])*inv255*wBase)
				drow[x+1] = to8(float64(orow[x+1])*inv255*wSrc + float64(brow[x+1])*inv255*wBase)
				drow[x+2] = to8(float64(orow[x+2])*inv255*wSrc + float64(brow[x+2])*inv255*wBase)
				drow[x+3] = to8(ao)
			}
		}
		return dst, nil
	}

	for y := 0; y < h; y++ {
		bi := base.PixOffset(bb.Min.X, bb.Min.Y+y)
		brow := base.Pix[bi : bi+w4 : bi+w4]
		oi := over.PixOffset(ob.Min.X, ob.Min.Y+y)
		orow := over.Pix[oi : oi+w4 : oi+w4]
		di := y * dst.Stride
		drow := dst.Pix[di : di+w4 : di+w4]
		for x := 0; x < w4; x += 4 {
			oa := orow[x+3]
			if oa == 0 {
				drow[x], drow[x+1], drow[x+2], drow[x+3] = brow[x], brow[x+1], brow[x+2], brow[x+3]
				continue
			}
			baByte := brow[x+3]
			if baByte == 0 {
				drow[x], drow[x+1], drow[x+2] = orow[x], orow[x+1], orow[x+2]
				drow[x+3] = to8(float64(oa) * inv255 * opacity)
				continue
			}

			br := float64(brow[x]) * inv255
			bg := float64(brow[x+1]) * inv255
			bl := float64(brow[x+2]) * inv255
			ba := float64(baByte) * inv255

			sr := float64(orow[x]) * inv255
			sg := float64(orow[x+1]) * inv255
			sl := float64(orow[x+2]) * inv255
			sa := float64(oa) * inv255 * opacity

			ao := sa + ba*(1-sa)
			invAo := 1.0 / ao
			as1ab := sa * (1 - ba)
			asab := sa * ba
			bTerm := (1 - sa) * ba

			drow[x] = to8((as1ab*sr + asab*blend(br, sr) + bTerm*br) * invAo)
			drow[x+1] = to8((as1ab*sg + asab*blend(bg, sg) + bTerm*bg) * invAo)
			drow[x+2] = to8((as1ab*sl + asab*blend(bl, sl) + bTerm*bl) * invAo)
			drow[x+3] = to8(ao)
		}
	}
	return dst, nil
}

// cloneRGBA returns a deep copy of src normalised to origin (0,0).
func cloneRGBA(src *image.RGBA) *image.RGBA {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		si := src.PixOffset(b.Min.X, b.Min.Y+y)
		di := dst.PixOffset(0, y)
		copy(dst.Pix[di:di+b.Dx()*4], src.Pix[si:si+b.Dx()*4])
	}
	return dst
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func to8(v float64) uint8 {
	return uint8(clamp01(v)*255 + 0.5)
}
