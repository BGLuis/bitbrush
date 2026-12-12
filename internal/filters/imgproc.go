package filters

import (
	"image"
	"image/color"
)

// blockAverage returns the mean RGBA of the rectangle
// [x0, x0+w) x [y0, y0+h) in src, clipped to src.Bounds().
// Averaging is done in straight (gamma-encoded) sRGB space, which is
// what the "8-bit" look wants and is cheap.
func blockAverage(src *image.RGBA, x0, y0, w, h int) color.RGBA {
	b := src.Bounds()
	x1, y1 := x0+w, y0+h
	if x0 < b.Min.X {
		x0 = b.Min.X
	}
	if y0 < b.Min.Y {
		y0 = b.Min.Y
	}
	if x1 > b.Max.X {
		x1 = b.Max.X
	}
	if y1 > b.Max.Y {
		y1 = b.Max.Y
	}
	if x1 <= x0 || y1 <= y0 {
		return color.RGBA{}
	}

	var sr, sg, sb, sa uint64
	for y := y0; y < y1; y++ {
		i := src.PixOffset(x0, y)
		for x := x0; x < x1; x++ {
			sr += uint64(src.Pix[i])
			sg += uint64(src.Pix[i+1])
			sb += uint64(src.Pix[i+2])
			sa += uint64(src.Pix[i+3])
			i += 4
		}
	}
	n := uint64((x1 - x0) * (y1 - y0))
	return color.RGBA{
		R: uint8(sr / n),
		G: uint8(sg / n),
		B: uint8(sb / n),
		A: uint8(sa / n),
	}
}

// smoothstep is the Hermite S-curve: 0 for e<=lo, 1 for e>=hi, a smooth
// ramp in between.
func smoothstep(lo, hi, e float64) float64 {
	if hi == lo {
		if e < lo {
			return 0
		}
		return 1
	}
	t := clampF((e-lo)/(hi-lo), 0, 1)
	return t * t * (3 - 2*t)
}

// clampF saturates v into [lo,hi].
func clampF(v, lo, hi float64) float64 {
	switch {
	case v < lo:
		return lo
	case v > hi:
		return hi
	default:
		return v
	}
}

// clampInt saturates v into [lo,hi].
func clampInt(v, lo, hi int) int {
	switch {
	case v < lo:
		return lo
	case v > hi:
		return hi
	default:
		return v
	}
}

// luma is the Rec.709 luminance of a gamma-encoded sRGB pixel, in [0,255].
// It is the conventional grayscale for edge detection and dithering; it is
// not linear-light luminance.
func luma(r, g, b uint8) float64 {
	return 0.2126*float64(r) + 0.7152*float64(g) + 0.0722*float64(b)
}

// clampU8 rounds v to the nearest byte, saturating outside [0,255].
func clampU8(v float64) uint8 {
	switch {
	case v <= 0:
		return 0
	case v >= 255:
		return 255
	default:
		return uint8(v + 0.5)
	}
}

// lumaPlane returns a row-major w*h plane of luma values for src, indexed
// [y*w+x] with the origin normalised to (0,0).
func lumaPlane(src *image.RGBA) (plane []float64, w, h int) {
	b := src.Bounds()
	w, h = b.Dx(), b.Dy()
	plane = make([]float64, w*h)
	for y := 0; y < h; y++ {
		si := src.PixOffset(b.Min.X, b.Min.Y+y)
		for x := 0; x < w; x++ {
			plane[y*w+x] = luma(src.Pix[si], src.Pix[si+1], src.Pix[si+2])
			si += 4
		}
	}
	return plane, w, h
}

// bilinearSample reads src at the fractional position (fx, fy) with
// bilinear interpolation, clamping the four taps to the image edge so an
// out-of-range coordinate returns the nearest border pixel. Coordinates
// are in the normalised (0,0)-origin space, i.e. pixel centres sit at
// integer+0.5 is NOT assumed — (fx,fy)=(0,0) is the top-left pixel.
func bilinearSample(src *image.RGBA, fx, fy float64) color.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w == 0 || h == 0 {
		return color.RGBA{}
	}
	baseOff := src.PixOffset(b.Min.X, b.Min.Y)
	r, g, bl, a := bilinearRGBAFloat(src.Pix, src.Stride, baseOff, w, h, fx, fy)
	return color.RGBA{
		R: clampU8(r),
		G: clampU8(g),
		B: clampU8(bl),
		A: clampU8(a),
	}
}

func bilinearRGBAFloat(pix []uint8, stride, baseOff, w, h int, fx, fy float64) (r, g, bl, a float64) {
	maxX, maxY := float64(w-1), float64(h-1)
	if fx < 0 {
		fx = 0
	} else if fx > maxX {
		fx = maxX
	}
	if fy < 0 {
		fy = 0
	} else if fy > maxY {
		fy = maxY
	}
	x0 := int(fx)
	y0 := int(fy)
	x1, y1 := x0+1, y0+1
	if x1 >= w {
		x1 = w - 1
	}
	if y1 >= h {
		y1 = h - 1
	}
	tx := fx - float64(x0)
	ty := fy - float64(y0)

	row0 := baseOff + y0*stride
	row1 := baseOff + y1*stride
	i00 := row0 + x0*4
	i10 := row0 + x1*4
	i01 := row1 + x0*4
	i11 := row1 + x1*4

	r0 := float64(pix[i00]) + (float64(pix[i10])-float64(pix[i00]))*tx
	r1 := float64(pix[i01]) + (float64(pix[i11])-float64(pix[i01]))*tx
	r = r0 + (r1-r0)*ty

	g0 := float64(pix[i00+1]) + (float64(pix[i10+1])-float64(pix[i00+1]))*tx
	g1 := float64(pix[i01+1]) + (float64(pix[i11+1])-float64(pix[i01+1]))*tx
	g = g0 + (g1-g0)*ty

	b0 := float64(pix[i00+2]) + (float64(pix[i10+2])-float64(pix[i00+2]))*tx
	b1 := float64(pix[i01+2]) + (float64(pix[i11+2])-float64(pix[i01+2]))*tx
	bl = b0 + (b1-b0)*ty

	a0 := float64(pix[i00+3]) + (float64(pix[i10+3])-float64(pix[i00+3]))*tx
	a1 := float64(pix[i01+3]) + (float64(pix[i11+3])-float64(pix[i01+3]))*tx
	a = a0 + (a1-a0)*ty
	return
}

func bilinearRGBFloat(pix []uint8, stride, baseOff, w, h int, fx, fy float64) (r, g, bl float64) {
	maxX, maxY := float64(w-1), float64(h-1)
	if fx < 0 {
		fx = 0
	} else if fx > maxX {
		fx = maxX
	}
	if fy < 0 {
		fy = 0
	} else if fy > maxY {
		fy = maxY
	}
	x0 := int(fx)
	y0 := int(fy)
	x1, y1 := x0+1, y0+1
	if x1 >= w {
		x1 = w - 1
	}
	if y1 >= h {
		y1 = h - 1
	}
	tx := fx - float64(x0)
	ty := fy - float64(y0)

	row0 := baseOff + y0*stride
	row1 := baseOff + y1*stride
	i00 := row0 + x0*4
	i10 := row0 + x1*4
	i01 := row1 + x0*4
	i11 := row1 + x1*4

	r0 := float64(pix[i00]) + (float64(pix[i10])-float64(pix[i00]))*tx
	r1 := float64(pix[i01]) + (float64(pix[i11])-float64(pix[i01]))*tx
	r = r0 + (r1-r0)*ty

	g0 := float64(pix[i00+1]) + (float64(pix[i10+1])-float64(pix[i00+1]))*tx
	g1 := float64(pix[i01+1]) + (float64(pix[i11+1])-float64(pix[i01+1]))*tx
	g = g0 + (g1-g0)*ty

	b0 := float64(pix[i00+2]) + (float64(pix[i10+2])-float64(pix[i00+2]))*tx
	b1 := float64(pix[i01+2]) + (float64(pix[i11+2])-float64(pix[i01+2]))*tx
	bl = b0 + (b1-b0)*ty
	return
}

func bilinearChannel(pix []uint8, stride, baseOff, w, h int, fx, fy float64, ch int) uint8 {
	maxX, maxY := float64(w-1), float64(h-1)
	if fx < 0 {
		fx = 0
	} else if fx > maxX {
		fx = maxX
	}
	if fy < 0 {
		fy = 0
	} else if fy > maxY {
		fy = maxY
	}
	x0 := int(fx)
	y0 := int(fy)
	x1, y1 := x0+1, y0+1
	if x1 >= w {
		x1 = w - 1
	}
	if y1 >= h {
		y1 = h - 1
	}
	tx := fx - float64(x0)
	ty := fy - float64(y0)

	row0 := baseOff + y0*stride + ch
	row1 := baseOff + y1*stride + ch
	v00 := float64(pix[row0+x0*4])
	v10 := float64(pix[row0+x1*4])
	v01 := float64(pix[row1+x0*4])
	v11 := float64(pix[row1+x1*4])
	top := v00 + (v10-v00)*tx
	bot := v01 + (v11-v01)*tx
	return clampU8(top + (bot-top)*ty)
}

// boxBlur returns a new RGBA that is src blurred by a separable box filter
// of the given radius (window edge 2*radius+1). RGB channels are averaged;
// alpha is carried through from src unchanged, matching the package's
// "the effect never changes opacity" convention. radius <= 0 clones src.
func boxBlur(src *image.RGBA, radius int) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if radius <= 0 || w == 0 || h == 0 {
		return cloneRGBA(src)
	}
	tmp := image.NewRGBA(image.Rect(0, 0, w, h))
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	boxBlurInto(dst, src, tmp, radius, src)
	return dst
}

// boxBlurInto blurs src into dst using tmp as horizontal scratch. dst may
// alias src (horizontal reads src -> tmp, vertical reads tmp -> dst). Both
// dst and tmp must have (0,0)-(w,h) bounds matching src.Bounds().Dx()/Dy().
// If alphaSrc != nil, its alpha channel is copied into dst; otherwise dst
// alpha is left as 255.
func boxBlurInto(dst, src, tmp *image.RGBA, radius int, alphaSrc *image.RGBA) {
	sb := src.Bounds()
	w, h := sb.Dx(), sb.Dy()
	if w == 0 || h == 0 {
		return
	}
	if radius <= 0 {
		if dst != src {
			for y := 0; y < h; y++ {
				si := src.PixOffset(sb.Min.X, sb.Min.Y+y)
				di := dst.PixOffset(0, y)
				copy(dst.Pix[di:di+w*4], src.Pix[si:si+w*4])
			}
		}
		if alphaSrc != nil && alphaSrc != src {
			ab := alphaSrc.Bounds()
			for y := 0; y < h; y++ {
				ai := alphaSrc.PixOffset(ab.Min.X, ab.Min.Y+y)
				di := dst.PixOffset(0, y)
				for x := 0; x < w; x++ {
					dst.Pix[di+x*4+3] = alphaSrc.Pix[ai+x*4+3]
				}
			}
		}
		return
	}

	invWin := 1.0 / float64(2*radius+1)
	w4 := w * 4
	maxX := w - 1

	// Horizontal pass: src -> tmp (row-major, split interior/border).
	for y := 0; y < h; y++ {
		si := src.PixOffset(sb.Min.X, sb.Min.Y+y)
		srow := src.Pix[si : si+w4 : si+w4]
		ti := tmp.PixOffset(0, y)
		trow := tmp.Pix[ti : ti+w4 : ti+w4]

		// Initial window [-radius .. radius] for x = 0.
		r0, g0, b0 := int(srow[0]), int(srow[1]), int(srow[2])
		sr := r0 * (radius + 1)
		sg := g0 * (radius + 1)
		sbSum := b0 * (radius + 1)
		for k := 1; k <= radius; k++ {
			kx := k
			if kx > maxX {
				kx = maxX
			}
			o := kx * 4
			sr += int(srow[o])
			sg += int(srow[o+1])
			sbSum += int(srow[o+2])
		}

		// Left border: x < radius (remove index clamps to 0).
		leftEnd := radius
		if leftEnd > w {
			leftEnd = w
		}
		for x := 0; x < leftEnd; x++ {
			o := x * 4
			trow[o] = uint8(float64(sr)*invWin + 0.5)
			trow[o+1] = uint8(float64(sg)*invWin + 0.5)
			trow[o+2] = uint8(float64(sbSum)*invWin + 0.5)
			trow[o+3] = 255

			ax := x + radius + 1
			if ax > maxX {
				ax = maxX
			}
			ao := ax * 4
			sr += int(srow[ao]) - r0
			sg += int(srow[ao+1]) - g0
			sbSum += int(srow[ao+2]) - b0
		}

		// Fast interior: x in [radius, w-radius-1), no clamping.
		midEnd := w - radius - 1
		for x := leftEnd; x < midEnd; x++ {
			o := x * 4
			trow[o] = uint8(float64(sr)*invWin + 0.5)
			trow[o+1] = uint8(float64(sg)*invWin + 0.5)
			trow[o+2] = uint8(float64(sbSum)*invWin + 0.5)
			trow[o+3] = 255

			ao := (x + radius + 1) * 4
			ro := (x - radius) * 4
			sr += int(srow[ao]) - int(srow[ro])
			sg += int(srow[ao+1]) - int(srow[ro+1])
			sbSum += int(srow[ao+2]) - int(srow[ro+2])
		}

		// Right border: x >= max(leftEnd, midEnd).
		rightStart := midEnd
		if rightStart < leftEnd {
			rightStart = leftEnd
		}
		for x := rightStart; x < w; x++ {
			o := x * 4
			trow[o] = uint8(float64(sr)*invWin + 0.5)
			trow[o+1] = uint8(float64(sg)*invWin + 0.5)
			trow[o+2] = uint8(float64(sbSum)*invWin + 0.5)
			trow[o+3] = 255

			ax := x + radius + 1
			if ax > maxX {
				ax = maxX
			}
			rx := x - radius
			if rx < 0 {
				rx = 0
			}
			ao := ax * 4
			ro := rx * 4
			sr += int(srow[ao]) - int(srow[ro])
			sg += int(srow[ao+1]) - int(srow[ro+1])
			sbSum += int(srow[ao+2]) - int(srow[ro+2])
		}
	}

	// Vertical pass: tmp -> dst, traversed row-major with a running column-sum
	// buffer so every memory read/write is cache-friendly sequential access.
	sums := make([]int, w*3)
	row0 := tmp.Pix[:w4:w4]
	initScale := radius + 1
	for x, s := 0, 0; x < w4; x, s = x+4, s+3 {
		sums[s] = int(row0[x]) * initScale
		sums[s+1] = int(row0[x+1]) * initScale
		sums[s+2] = int(row0[x+2]) * initScale
	}
	maxY := h - 1
	for k := 1; k <= radius; k++ {
		ky := k
		if ky > maxY {
			ky = maxY
		}
		ki := ky * tmp.Stride
		krow := tmp.Pix[ki : ki+w4 : ki+w4]
		for x, s := 0, 0; x < w4; x, s = x+4, s+3 {
			sums[s] += int(krow[x])
			sums[s+1] += int(krow[x+1])
			sums[s+2] += int(krow[x+2])
		}
	}

	var ab image.Rectangle
	if alphaSrc != nil {
		ab = alphaSrc.Bounds()
	}

	for y := 0; y < h; y++ {
		di := y * dst.Stride
		drow := dst.Pix[di : di+w4 : di+w4]
		if alphaSrc != nil {
			ai := alphaSrc.PixOffset(ab.Min.X, ab.Min.Y+y)
			arow := alphaSrc.Pix[ai : ai+w4 : ai+w4]
			for x, s := 0, 0; x < w4; x, s = x+4, s+3 {
				drow[x] = uint8(float64(sums[s])*invWin + 0.5)
				drow[x+1] = uint8(float64(sums[s+1])*invWin + 0.5)
				drow[x+2] = uint8(float64(sums[s+2])*invWin + 0.5)
				drow[x+3] = arow[x+3]
			}
		} else {
			for x, s := 0, 0; x < w4; x, s = x+4, s+3 {
				drow[x] = uint8(float64(sums[s])*invWin + 0.5)
				drow[x+1] = uint8(float64(sums[s+1])*invWin + 0.5)
				drow[x+2] = uint8(float64(sums[s+2])*invWin + 0.5)
				drow[x+3] = 255
			}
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
				ai := ay * tmp.Stride
				ri := ry * tmp.Stride
				addRow := tmp.Pix[ai : ai+w4 : ai+w4]
				remRow := tmp.Pix[ri : ri+w4 : ri+w4]
				for x, s := 0, 0; x < w4; x, s = x+4, s+3 {
					sums[s] += int(addRow[x]) - int(remRow[x])
					sums[s+1] += int(addRow[x+1]) - int(remRow[x+1])
					sums[s+2] += int(addRow[x+2]) - int(remRow[x+2])
				}
			}
		}
	}
}

// convolve3x3 applies kernel k (row-major, k[4] is the centre tap) to a
// w*h plane, replicating the border, and returns a new plane.
func convolve3x3(plane []float64, w, h int, k [9]float64) []float64 {
	out := make([]float64, len(plane))
	at := func(x, y int) float64 {
		if x < 0 {
			x = 0
		} else if x >= w {
			x = w - 1
		}
		if y < 0 {
			y = 0
		} else if y >= h {
			y = h - 1
		}
		return plane[y*w+x]
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			out[y*w+x] = k[0]*at(x-1, y-1) + k[1]*at(x, y-1) + k[2]*at(x+1, y-1) +
				k[3]*at(x-1, y) + k[4]*at(x, y) + k[5]*at(x+1, y) +
				k[6]*at(x-1, y+1) + k[7]*at(x, y+1) + k[8]*at(x+1, y+1)
		}
	}
	return out
}
