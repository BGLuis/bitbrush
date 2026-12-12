package filters

import (
	"image"
	"math"
)

// Halftone reproduces an AM (amplitude-modulated) halftone screen — the
// "newspaper print" look. Tone is rendered as a grid of variable-sized dots
// sitting on a rotated screen; darker input grows the dot, lighter shrinks it.
// It is fully analytic and deterministic: identical params yield identical Pix.
//
// Params:
//
//	cellSize  int,    dot pitch in pixels, clamped to 2..64 (default 6)
//	angleDeg  float,  screen rotation in degrees (default 45) — "mono" only;
//	          "cmyk" / "rgb" use the classic per-channel screen angles
//	shape     string, "circle" (default) | "square" | "diamond" | "line"
//	channels  string, "mono" (default) | "cmyk" | "rgb"
//	gamma     float,  tone curve applied to dot coverage, clamped 0.2..3
//	          (default 1)
//	ink       string, hex ink colour, "mono" only (default "#000000")
//	paper     string, hex paper colour, "mono" only (default "#ffffff")
//	invert    bool,   swap which end of the tone range grows the dot
//	          (default false)
//
// Every output pixel is supersampled 3x3 for smooth dot edges. Source alpha
// is copied through untouched.
func Halftone(src *image.RGBA, p Params) (*image.RGBA, error) {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := newLike(src)
	if w == 0 || h == 0 {
		return dst, nil
	}

	cell := clampInt(p.Int("cellSize", 6), 2, 64)
	angle := p.Float("angleDeg", 45)
	shape := p.String("shape", "circle")
	channels := p.String("channels", "mono")
	gamma := p.Float("gamma", 1.0)
	switch {
	case gamma < 0.2:
		gamma = 0.2
	case gamma > 3:
		gamma = 3
	}
	invert := p.Bool("invert", false)

	switch channels {
	case "cmyk":
		halftoneCMYK(src, dst, w, h, cell, gamma, invert, shape)
	case "rgb":
		halftoneRGB(src, dst, w, h, cell, gamma, invert, shape)
	default:
		halftoneMono(src, dst, w, h, cell, angle, gamma, invert, shape, p)
	}
	return dst, nil
}

func init() { Register("halftone", Halftone) }

// halftoneMono screens the source luma with a single rotated dot grid and
// composites ink over paper.
func halftoneMono(src, dst *image.RGBA, w, h, cell int, angle, gamma float64, invert bool, shape string, p Params) {
	b := src.Bounds()
	lp := make([]float32, w*h)
	w4 := w * 4
	for y := 0; y < h; y++ {
		si := src.PixOffset(b.Min.X, b.Min.Y+y)
		srow := src.Pix[si : si+w4 : si+w4]
		lrow := lp[y*w : y*w+w : y*w+w]
		for x := 0; x < w; x++ {
			o := x * 4
			lrow[x] = float32(0.2126*float64(srow[o]) + 0.7152*float64(srow[o+1]) + 0.0722*float64(srow[o+2]))
		}
	}

	ink, ok := parseHexColor(p.String("ink", "#000000"))
	if !ok {
		ink, _ = parseHexColor("#000000")
	}
	paper, ok := parseHexColor(p.String("paper", "#ffffff"))
	if !ok {
		paper, _ = parseHexColor("#ffffff")
	}
	var lut [10][3]uint8
	for c := 0; c < 10; c++ {
		f := float64(c) / 9
		lut[c][0] = clampU8(float64(paper.R)*(1-f) + float64(ink.R)*f)
		lut[c][1] = clampU8(float64(paper.G)*(1-f) + float64(ink.G)*f)
		lut[c][2] = clampU8(float64(paper.B)*(1-f) + float64(ink.B)*f)
	}

	// darkIsInk: low luma -> large dot.
	halftoneScreenRows(lp, w, h, angle, cell, gamma, 255, true, invert, shape, func(y int, counts []uint8) {
		si := src.PixOffset(b.Min.X, b.Min.Y+y)
		srow := src.Pix[si : si+w4 : si+w4]
		di := y * dst.Stride
		drow := dst.Pix[di : di+w4 : di+w4]
		for x := 0; x < w; x++ {
			rgb := lut[counts[x]]
			o := x * 4
			drow[o] = rgb[0]
			drow[o+1] = rgb[1]
			drow[o+2] = rgb[2]
			drow[o+3] = srow[o+3]
		}
	})
}

// halftoneCMYK runs four screens (C 15°, M 75°, Y 0°, K 45°) and
// multiply-composites the ink layers over white, reusing a single float32
// input scratch plane and storing intermediate 0..9 dot counts inside dst.Pix.
func halftoneCMYK(src, dst *image.RGBA, w, h, cell int, gamma float64, invert bool, shape string) {
	b := src.Bounds()
	plane := make([]float32, w*h)
	w4 := w * 4
	inv255 := 1.0 / 255.0

	fillChannel := func(ch int) {
		for y := 0; y < h; y++ {
			si := src.PixOffset(b.Min.X, b.Min.Y+y)
			srow := src.Pix[si : si+w4 : si+w4]
			prow := plane[y*w : y*w+w : y*w+w]
			for x := 0; x < w; x++ {
				o := x * 4
				r, g, bl := srow[o], srow[o+1], srow[o+2]
				mx := r
				if g > mx {
					mx = g
				}
				if bl > mx {
					mx = bl
				}
				if ch == 3 {
					prow[x] = float32(1.0 - float64(mx)*inv255)
				} else if mx == 0 {
					prow[x] = 0
				} else {
					var v uint8
					switch ch {
					case 0:
						v = r
					case 1:
						v = g
					default:
						v = bl
					}
					prow[x] = float32(float64(mx-v) / float64(mx))
				}
			}
		}
	}

	// Store C, M, Y hit counts (0..9) temporarily in dst.Pix[o+0..2].
	angles := [3]float64{15, 75, 0}
	for ch := 0; ch < 3; ch++ {
		fillChannel(ch)
		halftoneScreenRows(plane, w, h, angles[ch], cell, gamma, 1, false, invert, shape, func(y int, counts []uint8) {
			di := y * dst.Stride
			drow := dst.Pix[di : di+w4 : di+w4]
			for x := 0; x < w; x++ {
				drow[x*4+ch] = counts[x]
			}
		})
	}

	// Precompute (1 - c/9)*(1 - k/9)*255 for all 10x10 count pairs.
	var cmykLUT [10][10]uint8
	for c := 0; c < 10; c++ {
		fc := 1.0 - float64(c)/9
		for k := 0; k < 10; k++ {
			fk := 1.0 - float64(k)/9
			cmykLUT[c][k] = clampU8(fc * fk * 255)
		}
	}

	// K pass finalises RGB and copies alpha from src.
	fillChannel(3)
	halftoneScreenRows(plane, w, h, 45, cell, gamma, 1, false, invert, shape, func(y int, counts []uint8) {
		si := src.PixOffset(b.Min.X, b.Min.Y+y)
		srow := src.Pix[si : si+w4 : si+w4]
		di := y * dst.Stride
		drow := dst.Pix[di : di+w4 : di+w4]
		for x := 0; x < w; x++ {
			o := x * 4
			k := counts[x]
			drow[o] = cmykLUT[drow[o]][k]
			drow[o+1] = cmykLUT[drow[o+1]][k]
			drow[o+2] = cmykLUT[drow[o+2]][k]
			drow[o+3] = srow[o+3]
		}
	})
}

// halftoneRGB runs three screens (R 15°, G 75°, B 0°) and adds the ink
// layers over black, reusing a single float32 scratch plane.
func halftoneRGB(src, dst *image.RGBA, w, h, cell int, gamma float64, invert bool, shape string) {
	b := src.Bounds()
	plane := make([]float32, w*h)
	w4 := w * 4
	var lut [10]uint8
	for c := 0; c < 10; c++ {
		lut[c] = clampU8(float64(c) / 9 * 255)
	}

	angles := [3]float64{15, 75, 0}
	for ch := 0; ch < 3; ch++ {
		for y := 0; y < h; y++ {
			si := src.PixOffset(b.Min.X, b.Min.Y+y)
			srow := src.Pix[si : si+w4 : si+w4]
			prow := plane[y*w : y*w+w : y*w+w]
			for x := 0; x < w; x++ {
				prow[x] = float32(srow[x*4+ch])
			}
		}
		halftoneScreenRows(plane, w, h, angles[ch], cell, gamma, 255, false, invert, shape, func(y int, counts []uint8) {
			di := y * dst.Stride
			drow := dst.Pix[di : di+w4 : di+w4]
			if ch < 2 {
				for x := 0; x < w; x++ {
					drow[x*4+ch] = lut[counts[x]]
				}
			} else {
				si := src.PixOffset(b.Min.X, b.Min.Y+y)
				srow := src.Pix[si : si+w4 : si+w4]
				for x := 0; x < w; x++ {
					o := x * 4
					drow[o+2] = lut[counts[x]]
					drow[o+3] = srow[o+3]
				}
			}
		})
	}
}

// halftone shape kinds, resolved from the string once per screen.
const (
	htCircle = iota
	htSquare
	htDiamond
	htLine
)

func htShapeKind(shape string) int {
	switch shape {
	case "square":
		return htSquare
	case "diamond":
		return htDiamond
	case "line":
		return htLine
	default:
		return htCircle
	}
}

// halftoneScreenRows renders one AM screen row-by-row, passing each row's
// 0..9 supersample hit counts to onRow. Coordinates are stepped in cell units
// (pre-divided by cellSize) and the inner loop is specialised per dot shape,
// eliminating per-subpixel clamping, switches, divisions and full-image output
// allocations.
func halftoneScreenRows(plane []float32, w, h int, angleDeg float64, cellSize int, gamma, toneNorm float64, darkIsInk, invert bool, shape string, onRow func(y int, counts []uint8)) {
	cs := float64(cellSize)
	theta := angleDeg * math.Pi / 180
	sin, cos := math.Sincos(theta)
	kind := htShapeKind(shape)

	// Screen-space bbox of the image in cell units, padded by 2 cells so the
	// sub-pixel supersample loop never needs per-sample bounds clamping.
	cxMin, cyMin := math.MaxInt, math.MaxInt
	cxMax, cyMax := math.MinInt, math.MinInt
	for _, c := range [4][2]float64{{0, 0}, {float64(w), 0}, {0, float64(h)}, {float64(w), float64(h)}} {
		cx := int(math.Floor((c[0]*cos + c[1]*sin) / cs))
		cy := int(math.Floor((-c[0]*sin + c[1]*cos) / cs))
		if cx < cxMin {
			cxMin = cx
		}
		if cx > cxMax {
			cxMax = cx
		}
		if cy < cyMin {
			cyMin = cy
		}
		if cy > cyMax {
			cyMax = cy
		}
	}
	cxMin -= 2
	cyMin -= 2
	cxMax += 2
	cyMax += 2
	gw := cxMax - cxMin + 1
	gh := cyMax - cyMin + 1

	// thr[cell] is the shape test threshold in cell-normalised units; a
	// negative value means "empty cell, never inked".
	thr := make([]float64, gw*gh)
	invNorm := 1.0 / toneNorm
	const circleNormK = 0.72 * 0.72
	for cy := cyMin; cy <= cyMax; cy++ {
		scy := (float64(cy) + 0.5) * cs
		rowOff := (cy - cyMin) * gw
		for cx := cxMin; cx <= cxMax; cx++ {
			scx := (float64(cx) + 0.5) * cs
			icx := scx*cos - scy*sin
			icy := scx*sin + scy*cos
			tone := avgPlaneF32(plane, w, h,
				int(math.Round(icx-cs/2)), int(math.Round(icy-cs/2)), cellSize) * invNorm

			base := tone
			if darkIsInk {
				base = 1 - base
			}
			if invert {
				base = 1 - base
			}
			if base < 0 {
				base = 0
			} else if base > 1 {
				base = 1
			}
			cov := base
			if gamma != 1.0 {
				cov = math.Pow(base, gamma)
			}

			var t float64
			switch {
			case cov <= 0:
				t = -1
			case kind == htSquare:
				t = math.Sqrt(cov) * 0.51
			case kind == htDiamond:
				t = math.Sqrt(cov) * 0.9
			case kind == htLine:
				t = cov * 0.5
			default: // circle — store normalised radius squared
				t = cov * circleNormK
			}
			thr[rowOff+(cx-cxMin)] = t
		}
	}

	invCs := 1 / cs
	cosInv := cos * invCs
	sinInv := sin * invCs
	const bigK = 1 << 20

	counts := make([]uint8, w)
	for y := 0; y < h; y++ {
		clear(counts)
		for sy := 0; sy < 3; sy++ {
			py := float64(y) + (float64(sy)+0.5)/3
			pySin := py * sinInv
			pyCos := py * cosInv
			for sx := 0; sx < 3; sx++ {
				px0 := (float64(sx) + 0.5) / 3
				ux := px0*cosInv + pySin
				uy := -px0*sinInv + pyCos
				switch kind {
				case htCircle:
					for x := 0; x < w; x++ {
						cx := int(ux+bigK) - bigK
						cy := int(uy+bigK) - bigK
						if t := thr[(cy-cyMin)*gw+(cx-cxMin)]; t >= 0 {
							dx := ux - float64(cx) - 0.5
							dy := uy - float64(cy) - 0.5
							if dx*dx+dy*dy <= t {
								counts[x]++
							}
						}
						ux += cosInv
						uy -= sinInv
					}
				case htSquare:
					for x := 0; x < w; x++ {
						cx := int(ux+bigK) - bigK
						cy := int(uy+bigK) - bigK
						if t := thr[(cy-cyMin)*gw+(cx-cxMin)]; t >= 0 {
							dx := ux - float64(cx) - 0.5
							if dx < 0 {
								dx = -dx
							}
							dy := uy - float64(cy) - 0.5
							if dy < 0 {
								dy = -dy
							}
							if dx <= t && dy <= t {
								counts[x]++
							}
						}
						ux += cosInv
						uy -= sinInv
					}
				case htDiamond:
					for x := 0; x < w; x++ {
						cx := int(ux+bigK) - bigK
						cy := int(uy+bigK) - bigK
						if t := thr[(cy-cyMin)*gw+(cx-cxMin)]; t >= 0 {
							dx := ux - float64(cx) - 0.5
							if dx < 0 {
								dx = -dx
							}
							dy := uy - float64(cy) - 0.5
							if dy < 0 {
								dy = -dy
							}
							if dx+dy <= t {
								counts[x]++
							}
						}
						ux += cosInv
						uy -= sinInv
					}
				default: // htLine
					for x := 0; x < w; x++ {
						cx := int(ux+bigK) - bigK
						cy := int(uy+bigK) - bigK
						if t := thr[(cy-cyMin)*gw+(cx-cxMin)]; t >= 0 {
							dy := uy - float64(cy) - 0.5
							if dy < 0 {
								dy = -dy
							}
							if dy <= t {
								counts[x]++
							}
						}
						ux += cosInv
						uy -= sinInv
					}
				}
			}
		}
		onRow(y, counts)
	}
}

// avgPlaneF32 returns the mean of plane over [x0,x0+size) x [y0,y0+size),
// clipped to the w*h grid. An empty rectangle averages to 0.
func avgPlaneF32(plane []float32, w, h, x0, y0, size int) float64 {
	x1, y1 := x0+size, y0+size
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 > w {
		x1 = w
	}
	if y1 > h {
		y1 = h
	}
	if x1 <= x0 || y1 <= y0 {
		return 0
	}
	var sum float64
	for y := y0; y < y1; y++ {
		row := plane[y*w+x0 : y*w+x1]
		for _, v := range row {
			sum += float64(v)
		}
	}
	return sum / float64((x1-x0)*(y1-y0))
}
