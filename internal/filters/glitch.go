package filters

import (
	"image"
	"math/rand"
)

// Glitch simulates analogue signal corruption: horizontal "slice" bands
// wrap-displaced by a random offset, then a per-channel horizontal shift
// splits red and blue apart, with optional scanline darkening on top.
//
// All randomness is drawn from a single generator seeded from `seed`, so a
// given seed+params combination always reproduces the exact same image —
// that is what makes a glitch result shareable as a link.
//
// Params:
//
//	seed              int,   RNG seed (default 0)
//	rgbShift          int,   px offset between the R and B samples (default 4)
//	sliceCount        int,   number of horizontal bands, 0 disables slicing (default 8)
//	maxSliceShift     int,   max px wrap-offset per band (default 20)
//	sliceProbability  float, chance in [0,1] a given band is displaced at all (default 0.5)
//	scanlines         bool,  darken every other row (default false)
func Glitch(src *image.RGBA, p Params) (*image.RGBA, error) {
	seed := int64(p.Int("seed", 0))
	rgbShift := p.Int("rgbShift", 4)
	sliceCount := p.Int("sliceCount", 8)
	maxSliceShift := p.Int("maxSliceShift", 20)
	sliceProbability := p.Float("sliceProbability", 0.5)
	scanlines := p.Bool("scanlines", false)

	if sliceCount < 0 {
		sliceCount = 0
	}
	if maxSliceShift < 0 {
		maxSliceShift = 0
	}
	switch {
	case sliceProbability < 0:
		sliceProbability = 0
	case sliceProbability > 1:
		sliceProbability = 1
	}

	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := newLike(src)
	if w == 0 || h == 0 {
		return dst, nil
	}

	rng := rand.New(rand.NewSource(seed))
	rowShift := glitchBandShifts(h, sliceCount, maxSliceShift, sliceProbability, rng)

	var darkenLUT [256]uint8
	if scanlines {
		for i := 0; i < 256; i++ {
			darkenLUT[i] = uint8(float64(i) * 0.82)
		}
	}

	// Process one row at a time using a single w*4 scratch row instead of
	// allocating a full intermediate image, and wrap-shift via two copy()s
	// (zero per-pixel modulo).
	w4 := w * 4
	rowBuf := make([]byte, w4)
	for y := 0; y < h; y++ {
		si := src.PixOffset(b.Min.X, b.Min.Y+y)
		srow := src.Pix[si : si+w4 : si+w4]
		di := y * dst.Stride
		drow := dst.Pix[di : di+w4 : di+w4]

		// Normalize wrap shift to [0, w): dst[x] = src[(x - dx) mod w].
		dx := rowShift[y] % w
		if dx < 0 {
			dx += w
		}
		var mid []byte
		if dx == 0 {
			mid = srow
		} else {
			split := (w - dx) * 4
			copy(rowBuf[dx*4:], srow[:split])
			copy(rowBuf[:dx*4], srow[split:])
			mid = rowBuf
		}

		darken := scanlines && y&1 == 1
		if !darken {
			for x := 0; x < w; x++ {
				rx := x - rgbShift
				if rx < 0 {
					rx = 0
				} else if rx >= w {
					rx = w - 1
				}
				bx := x + rgbShift
				if bx < 0 {
					bx = 0
				} else if bx >= w {
					bx = w - 1
				}
				d := x * 4
				drow[d] = mid[rx*4]
				drow[d+1] = mid[d+1]
				drow[d+2] = mid[bx*4+2]
				drow[d+3] = mid[d+3]
			}
		} else {
			for x := 0; x < w; x++ {
				rx := x - rgbShift
				if rx < 0 {
					rx = 0
				} else if rx >= w {
					rx = w - 1
				}
				bx := x + rgbShift
				if bx < 0 {
					bx = 0
				} else if bx >= w {
					bx = w - 1
				}
				d := x * 4
				drow[d] = darkenLUT[mid[rx*4]]
				drow[d+1] = darkenLUT[mid[d+1]]
				drow[d+2] = darkenLUT[mid[bx*4+2]]
				drow[d+3] = mid[d+3]
			}
		}
	}

	return dst, nil
}

func init() { Register("glitch", Glitch) }

// glitchBandShifts splits h rows into sliceCount bands and draws one
// horizontal wrap-shift per band: with probability sliceProbability the
// band's shift is uniform in [-maxShift, maxShift], otherwise 0. Every row
// in a band gets that band's shift. All rows are 0 when sliceCount <= 0 or
// maxShift <= 0.
func glitchBandShifts(h, sliceCount, maxShift int, sliceProbability float64, rng *rand.Rand) []int {
	shifts := make([]int, h)
	if h == 0 || sliceCount <= 0 || maxShift <= 0 {
		return shifts
	}
	bandHeight := (h + sliceCount - 1) / sliceCount
	for band := 0; band < sliceCount; band++ {
		dx := 0
		if rng.Float64() < sliceProbability {
			dx = rng.Intn(2*maxShift+1) - maxShift
		}
		start, end := band*bandHeight, (band+1)*bandHeight
		if end > h {
			end = h
		}
		for y := start; y < end; y++ {
			shifts[y] = dx
		}
	}
	return shifts
}
