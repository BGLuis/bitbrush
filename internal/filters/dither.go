package filters

import (
	"image"
	"math"

	"bitbrush/internal/palette"
)

// Dither applies ordered or error-diffusion dithering to src.
//
// Params:
//
//	mode        string, "levels" (default), "palette", or "ordered"
//	serpentine  bool,   alternate scan direction per row for the diffusion
//	            modes, halves directional streaking (default true)
//
//	-- diffusion modes ("levels", "palette") --
//	kernel      string, error-diffusion stencil: "floyd-steinberg" (default),
//	            "atkinson", "stucki", "jarvis", "sierra", "burkes"
//
//	-- mode "levels" --
//	levels      int,  steps per channel, clamped to 2..16 (default 2)
//	grayscale   bool, dither luma into one channel instead of each RGB
//	            channel independently (default true)
//
//	-- mode "palette" --
//	colors      int,    median-cut palette size, clamped to 2..256 (default 8)
//	space       string, "oklab" (default) or "srgb" nearest-colour metric
//	            (same options as the Colour Quantization filter)
//
//	-- mode "ordered" --
//	matrix      string, Bayer matrix size: "2", "4" (default) or "8"
//	levels      int,  steps per channel, clamped to 2..16 (default 2)
//	grayscale   bool, threshold luma into one channel instead of each RGB
//	            channel independently (default true)
//
// The "floyd-steinberg" kernel with no "ordered" mode reproduces the classic
// error-diffusion result byte for byte.
func Dither(src *image.RGBA, p Params) (*image.RGBA, error) {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := newLike(src)
	if w == 0 || h == 0 {
		return dst, nil
	}

	serpentine := p.Bool("serpentine", true)
	switch p.String("mode", "levels") {
	case "palette":
		return ditherPalette(src, dst, w, h, serpentine, p)
	case "ordered":
		return ditherOrdered(src, dst, w, h, p)
	default:
		return ditherLevels(src, dst, w, h, serpentine, p)
	}
}

func init() { Register("dither", Dither) }

// clampLevels clamps a requested step count to the supported 2..16 range.
func clampLevels(levels int) int {
	switch {
	case levels < 2:
		return 2
	case levels > 16:
		return 16
	}
	return levels
}

func ditherLevels(src, dst *image.RGBA, w, h int, serpentine bool, p Params) (*image.RGBA, error) {
	levels := clampLevels(p.Int("levels", 2))
	quant := levelQuant(levels)
	k := diffKernelFor(p.String("kernel", "floyd-steinberg"))

	if p.Bool("grayscale", true) {
		diffuse1Ring(dst, src, w, h, serpentine, k, quant)
		return dst, nil
	}

	// Each channel is thresholded and diffused independently, which is the
	// classic "colour Floyd–Steinberg" look (levels=2 gives an 8-colour
	// RGB cube: black, the 3 primaries, the 3 secondaries, white).
	diffuse3Ring(dst, src, w, h, serpentine, k, func(v vec3) vec3 {
		return vec3{q32(quant, v[0]), q32(quant, v[1]), q32(quant, v[2])}
	})
	return dst, nil
}

func ditherPalette(src, dst *image.RGBA, w, h int, serpentine bool, p Params) (*image.RGBA, error) {
	n := p.Int("colors", 8)
	switch {
	case n < 2:
		n = 2
	case n > 256:
		n = 256
	}
	space := palette.SpaceOKLab
	if p.String("space", "oklab") == "srgb" {
		space = palette.SpaceSRGB
	}
	k := diffKernelFor(p.String("kernel", "floyd-steinberg"))

	// A named retro palette overrides the median-cut count entirely.
	pal := namedPalette(p.String("palette", "custom"))
	if pal == nil {
		pal = palette.MedianCut(src, n)
	}
	if len(pal) == 0 {
		return cloneRGBA(src), nil // fully transparent source, nothing to dither
	}
	mapper := palette.NewMapper(pal, space)

	// The whole RGB error vector is quantised and diffused together — the
	// nearest palette entry depends on all three channels at once, unlike
	// the independent per-channel case above.
	diffuse3Ring(dst, src, w, h, serpentine, k, func(v vec3) vec3 {
		out := mapper.At(palette.RGB{R: clampU8(float64(v[0])), G: clampU8(float64(v[1])), B: clampU8(float64(v[2]))})
		return vec3{float32(out.R), float32(out.G), float32(out.B)}
	})
	return dst, nil
}

// ditherOrdered thresholds each pixel against a fixed position-dependent
// map — a Bayer matrix, a clustered-dot / radial / line matrix, or a
// white- or blue-noise tile. Purely point-wise: runs in a single pass
// directly from src to dst with zero intermediate plane allocations.
func ditherOrdered(src, dst *image.RGBA, w, h int, p Params) (*image.RGBA, error) {
	levels := clampLevels(p.Int("levels", 2))
	quant := levelQuant(levels)
	thresh := orderedThreshold(p.String("pattern", "bayer"), p.String("matrix", "4"), p.Int("seed", 0))
	// Spread one quantisation step across the map's [-0.5, 0.5) range.
	amp := 255.0 / float64(levels-1)
	b := src.Bounds()
	w4 := w * 4

	if p.Bool("grayscale", true) {
		for y := 0; y < h; y++ {
			si := src.PixOffset(b.Min.X, b.Min.Y+y)
			srow := src.Pix[si : si+w4 : si+w4]
			di := y * dst.Stride
			drow := dst.Pix[di : di+w4 : di+w4]
			for x := 0; x < w; x++ {
				o := x * 4
				lm := luma(srow[o], srow[o+1], srow[o+2])
				v := clampU8(quant(lm + (thresh(x, y)-0.5)*amp))
				drow[o], drow[o+1], drow[o+2], drow[o+3] = v, v, v, srow[o+3]
			}
		}
		return dst, nil
	}

	for y := 0; y < h; y++ {
		si := src.PixOffset(b.Min.X, b.Min.Y+y)
		srow := src.Pix[si : si+w4 : si+w4]
		di := y * dst.Stride
		drow := dst.Pix[di : di+w4 : di+w4]
		for x := 0; x < w; x++ {
			o := x * 4
			t := (thresh(x, y) - 0.5) * amp
			drow[o] = clampU8(quant(float64(srow[o]) + t))
			drow[o+1] = clampU8(quant(float64(srow[o+1]) + t))
			drow[o+2] = clampU8(quant(float64(srow[o+2]) + t))
			drow[o+3] = srow[o+3]
		}
	}
	return dst, nil
}

// Precomputed ordered-dither tables so orderedThreshold allocates nothing
// and avoids per-pixel math.Hypot.
var (
	clusteredDot8Table = buildClusteredDot8()
	radial8Table       = buildRadial8()
	bayer2Table        = buildBayerMatrix(2)
	bayer4Table        = buildBayerMatrix(4)
	bayer8Table        = buildBayerMatrix(8)
	bayer16Table       = buildBayerMatrix(16)
)

func buildRadial8() [64]float64 {
	const n = 8
	var out [64]float64
	invMax := 1.0 / math.Hypot((n-1)/2.0, (n-1)/2.0)
	for y := 0; y < n; y++ {
		dy := float64(y) - (n-1)/2.0
		for x := 0; x < n; x++ {
			dx := float64(x) - (n-1)/2.0
			d := math.Hypot(dx, dy) * invMax
			if d > 1 {
				d = 1
			}
			out[y*n+x] = 0.03125 + d*0.9375
		}
	}
	return out
}

// orderedThreshold returns a position -> [0,1) threshold function for the
// named ordered-dither pattern. `matrix` sizes the tiled matrices ("2".."16",
// Bayer only); `seed` feeds the white-noise pattern.
func orderedThreshold(pattern, matrix string, seed int) func(x, y int) float64 {
	switch pattern {
	case "white-noise":
		return func(x, y int) float64 { return hashNoise(x, y, seed) }
	case "blue-noise":
		ensureBlueNoise()
		return blueNoiseAtReady
	case "cluster":
		m := clusteredDot8Table
		return func(x, y int) float64 { return m[(y&7)*8+(x&7)] }
	case "radial":
		m := radial8Table
		return func(x, y int) float64 { return m[(y&7)*8+(x&7)] }
	case "lines-h":
		return func(_, y int) float64 { return (float64(y&3) + 0.5) * 0.25 }
	case "lines-v":
		return func(x, _ int) float64 { return (float64(x&3) + 0.5) * 0.25 }
	case "lines-d":
		return func(x, y int) float64 { return (float64((x+y)&3) + 0.5) * 0.25 }
	default: // "bayer"
		n := bayerSize(matrix)
		m := bayerMatrix(n)
		mask := n - 1 // n is a power of two
		return func(x, y int) float64 { return m[(y&mask)*n+(x&mask)] }
	}
}

func buildClusteredDot8() [64]float64 {
	order := [64]int{
		24, 10, 12, 26, 35, 47, 49, 37,
		8, 0, 2, 14, 45, 59, 61, 51,
		22, 6, 4, 16, 43, 57, 63, 53,
		30, 20, 18, 28, 33, 41, 55, 39,
		34, 46, 48, 36, 25, 11, 13, 27,
		44, 58, 60, 50, 9, 1, 3, 15,
		42, 56, 62, 52, 23, 7, 5, 17,
		32, 40, 54, 38, 31, 21, 19, 29,
	}
	var out [64]float64
	for i, v := range order {
		out[i] = (float64(v) + 0.5) / 64
	}
	return out
}

// q32 applies a float64 quantiser to a float32 sample.
func q32(quant func(float64) float64, v float32) float32 {
	return float32(quant(float64(v)))
}

// bayerSize maps the matrix param to an edge length, defaulting to 4.
func bayerSize(s string) int {
	switch s {
	case "2":
		return 2
	case "8":
		return 8
	case "16":
		return 16
	default:
		return 4
	}
}

// bayerMatrix returns a cached n x n Bayer threshold matrix (flattened
// row-major, length n*n) with entries in [0,1). n must be 2, 4, 8 or 16.
func bayerMatrix(n int) []float64 {
	switch n {
	case 2:
		return bayer2Table
	case 4:
		return bayer4Table
	case 8:
		return bayer8Table
	case 16:
		return bayer16Table
	default:
		return buildBayerMatrix(n)
	}
}

func buildBayerMatrix(n int) []float64 {
	cur := [][]int{{0, 2}, {3, 1}}
	for size := 2; size < n; size *= 2 {
		next := make([][]int, size*2)
		for i := range next {
			next[i] = make([]int, size*2)
		}
		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				v := cur[y][x]
				next[y][x] = 4 * v
				next[y][x+size] = 4*v + 2
				next[y+size][x] = 4*v + 3
				next[y+size][x+size] = 4*v + 1
			}
		}
		cur = next
	}
	denom := float64(n * n)
	out := make([]float64, n*n)
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			out[y*n+x] = (float64(cur[y][x]) + 0.5) / denom
		}
	}
	return out
}

// levelQuant returns a function mapping a channel value to the nearest of
// `levels` evenly spaced steps across [0,255]. levels must be >= 2.
func levelQuant(levels int) func(float64) float64 {
	steps := float64(levels - 1)
	invStep := steps / 255.0
	stepSize := 255.0 / steps
	return func(v float64) float64 {
		switch {
		case v <= 0:
			return 0
		case v >= 255:
			return 255
		}
		return math.Round(v*invStep) * stepSize
	}
}

// vec3 is a working-precision RGB triple used while diffusing error. float32
// halves the working footprint and is enough precision for an 8-bit result;
// the grayscale error-diffusion path keeps float64.
type vec3 = [3]float32

// diffCoef places a fraction w of the residual error at pixel offset
// (dx, dy) — dx is mirrored with the scan direction, dy always runs forward.
// w is already divided by the kernel's normalising factor.
type diffCoef struct {
	dx, dy int
	w      float64
	w32    float32
}

// diffKernelFor returns the named error-diffusion stencil, falling back to
// Floyd–Steinberg for an unknown name. Weights are pre-divided so the
// Floyd–Steinberg path stays byte-identical to the original 7/3/5/1 code.
func diffKernelFor(name string) []diffCoef {
	mk := func(dx, dy int, w float64) diffCoef { return diffCoef{dx, dy, w, float32(w)} }
	switch name {
	case "atkinson":
		return []diffCoef{
			mk(1, 0, 1.0/8), mk(2, 0, 1.0/8),
			mk(-1, 1, 1.0/8), mk(0, 1, 1.0/8), mk(1, 1, 1.0/8),
			mk(0, 2, 1.0/8),
		}
	case "burkes":
		return []diffCoef{
			mk(1, 0, 8.0/32), mk(2, 0, 4.0/32),
			mk(-2, 1, 2.0/32), mk(-1, 1, 4.0/32), mk(0, 1, 8.0/32), mk(1, 1, 4.0/32), mk(2, 1, 2.0/32),
		}
	case "stucki":
		return []diffCoef{
			mk(1, 0, 8.0/42), mk(2, 0, 4.0/42),
			mk(-2, 1, 2.0/42), mk(-1, 1, 4.0/42), mk(0, 1, 8.0/42), mk(1, 1, 4.0/42), mk(2, 1, 2.0/42),
			mk(-2, 2, 1.0/42), mk(-1, 2, 2.0/42), mk(0, 2, 4.0/42), mk(1, 2, 2.0/42), mk(2, 2, 1.0/42),
		}
	case "jarvis":
		return []diffCoef{
			mk(1, 0, 7.0/48), mk(2, 0, 5.0/48),
			mk(-2, 1, 3.0/48), mk(-1, 1, 5.0/48), mk(0, 1, 7.0/48), mk(1, 1, 5.0/48), mk(2, 1, 3.0/48),
			mk(-2, 2, 1.0/48), mk(-1, 2, 3.0/48), mk(0, 2, 5.0/48), mk(1, 2, 3.0/48), mk(2, 2, 1.0/48),
		}
	case "sierra":
		return []diffCoef{
			mk(1, 0, 5.0/32), mk(2, 0, 3.0/32),
			mk(-2, 1, 2.0/32), mk(-1, 1, 4.0/32), mk(0, 1, 5.0/32), mk(1, 1, 4.0/32), mk(2, 1, 2.0/32),
			mk(-1, 2, 2.0/32), mk(0, 2, 3.0/32), mk(1, 2, 2.0/32),
		}
	case "sierra-lite":
		return []diffCoef{
			mk(1, 0, 2.0/4),
			mk(-1, 1, 1.0/4), mk(0, 1, 1.0/4),
		}
	default: // floyd-steinberg
		return []diffCoef{
			mk(1, 0, 7.0/16),
			mk(-1, 1, 3.0/16), mk(0, 1, 5.0/16), mk(1, 1, 1.0/16),
		}
	}
}

// diffuse1Ring streams single-channel error diffusion through a 3-row ring
// buffer (46 KB at 1080p vs 16.6 MB full plane), staying L1/L2 cache resident
// while remaining byte-identical to full-plane diffusion (all kernels have dy <= 2).
func diffuse1Ring(dst, src *image.RGBA, w, h int, serpentine bool, k []diffCoef, quant func(float64) float64) {
	b := src.Bounds()
	w4 := w * 4
	var rows [3][]float64
	buf := make([]float64, 3*w)
	rows[0], rows[1], rows[2] = buf[:w], buf[w:2*w], buf[2*w:3*w]

	loadRow := func(y int, out []float64) {
		si := src.PixOffset(b.Min.X, b.Min.Y+y)
		srow := src.Pix[si : si+w4 : si+w4]
		for x := 0; x < w; x++ {
			o := x * 4
			out[x] = luma(srow[o], srow[o+1], srow[o+2])
		}
	}

	preload := 3
	if h < preload {
		preload = h
	}
	for y := 0; y < preload; y++ {
		loadRow(y, rows[y])
	}

	for y := 0; y < h; y++ {
		if y >= 1 && y+2 < h {
			loadRow(y+2, rows[(y+2)%3])
		}
		r0 := rows[y%3]
		r1 := rows[(y+1)%3]
		r2 := rows[(y+2)%3]
		ring := [3][]float64{r0, r1, r2}

		ltr := !serpentine || y&1 == 0
		x, end, step := 0, w, 1
		if !ltr {
			x, end, step = w-1, -1, -1
		}
		interiorRow := y < h-2
		for ; x != end; x += step {
			old := r0[x]
			q := quant(old)
			r0[x] = q
			e := old - q
			if e == 0 {
				continue
			}
			if interiorRow && x >= 2 && x < w-2 {
				for _, c := range k {
					ring[c.dy][x+c.dx*step] += e * c.w
				}
				continue
			}
			for _, c := range k {
				nx := x + c.dx*step
				if nx < 0 || nx >= w || y+c.dy >= h {
					continue
				}
				ring[c.dy][nx] += e * c.w
			}
		}

		si := src.PixOffset(b.Min.X, b.Min.Y+y)
		srow := src.Pix[si : si+w4 : si+w4]
		di := y * dst.Stride
		drow := dst.Pix[di : di+w4 : di+w4]
		for x := 0; x < w; x++ {
			v := clampU8(r0[x])
			o := x * 4
			drow[o], drow[o+1], drow[o+2], drow[o+3] = v, v, v, srow[o+3]
		}
	}
}

// diffuse3Ring streams RGB error diffusion through a 3-row ring buffer
// (69 KB at 1080p vs 24.9 MB full plane).
func diffuse3Ring(dst, src *image.RGBA, w, h int, serpentine bool, k []diffCoef, quant func(vec3) vec3) {
	b := src.Bounds()
	w4 := w * 4
	var rows [3][]vec3
	buf := make([]vec3, 3*w)
	rows[0], rows[1], rows[2] = buf[:w], buf[w:2*w], buf[2*w:3*w]

	loadRow := func(y int, out []vec3) {
		si := src.PixOffset(b.Min.X, b.Min.Y+y)
		srow := src.Pix[si : si+w4 : si+w4]
		for x := 0; x < w; x++ {
			o := x * 4
			out[x] = vec3{float32(srow[o]), float32(srow[o+1]), float32(srow[o+2])}
		}
	}

	preload := 3
	if h < preload {
		preload = h
	}
	for y := 0; y < preload; y++ {
		loadRow(y, rows[y])
	}

	for y := 0; y < h; y++ {
		if y >= 1 && y+2 < h {
			loadRow(y+2, rows[(y+2)%3])
		}
		r0 := rows[y%3]
		r1 := rows[(y+1)%3]
		r2 := rows[(y+2)%3]
		ring := [3][]vec3{r0, r1, r2}

		ltr := !serpentine || y&1 == 0
		x, end, step := 0, w, 1
		if !ltr {
			x, end, step = w-1, -1, -1
		}
		interiorRow := y < h-2
		for ; x != end; x += step {
			old := r0[x]
			q := quant(old)
			r0[x] = q
			e0, e1, e2 := old[0]-q[0], old[1]-q[1], old[2]-q[2]
			if e0 == 0 && e1 == 0 && e2 == 0 {
				continue
			}
			if interiorRow && x >= 2 && x < w-2 {
				for _, c := range k {
					p := &ring[c.dy][x+c.dx*step]
					f := c.w32
					p[0] += e0 * f
					p[1] += e1 * f
					p[2] += e2 * f
				}
				continue
			}
			for _, c := range k {
				nx := x + c.dx*step
				if nx < 0 || nx >= w || y+c.dy >= h {
					continue
				}
				p := &ring[c.dy][nx]
				f := c.w32
				p[0] += e0 * f
				p[1] += e1 * f
				p[2] += e2 * f
			}
		}

		si := src.PixOffset(b.Min.X, b.Min.Y+y)
		srow := src.Pix[si : si+w4 : si+w4]
		di := y * dst.Stride
		drow := dst.Pix[di : di+w4 : di+w4]
		for x := 0; x < w; x++ {
			v := r0[x]
			o := x * 4
			drow[o] = clampU8(float64(v[0]))
			drow[o+1] = clampU8(float64(v[1]))
			drow[o+2] = clampU8(float64(v[2]))
			drow[o+3] = srow[o+3]
		}
	}
}

func writeGrayPlane(dst, src *image.RGBA, plane []float64, w, h int) {
	b := src.Bounds()
	for y := 0; y < h; y++ {
		si := src.PixOffset(b.Min.X, b.Min.Y+y)
		di := dst.PixOffset(0, y)
		for x := 0; x < w; x++ {
			v := clampU8(plane[y*w+x])
			dst.Pix[di], dst.Pix[di+1], dst.Pix[di+2] = v, v, v
			dst.Pix[di+3] = src.Pix[si+3]
			si += 4
			di += 4
		}
	}
}
