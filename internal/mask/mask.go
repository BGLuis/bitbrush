package mask

import (
	"image"
	"math"
)

// Kind identifies the geometric or luminance shape of a mask.
type Kind string

const (
	KindRect    Kind = "rect"
	KindEllipse Kind = "ellipse"
	KindLuma    Kind = "luma"
	KindPolygon Kind = "polygon"
)

// Point is one KindPolygon vertex, in normalized [0, 1] canvas coordinates
// (same convention as Mask.X/Y).
type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// Mask describes a region of interest in normalized coordinates [0, 1]
// or luminance threshold, used to restrict filter application.
type Mask struct {
	Kind      Kind    `json:"kind"`
	X         float64 `json:"x,omitempty"`         // [0, 1] Left anchor
	Y         float64 `json:"y,omitempty"`         // [0, 1] Top anchor
	W         float64 `json:"w,omitempty"`         // [0, 1] Width
	H         float64 `json:"h,omitempty"`         // [0, 1] Height
	Feather   float64 `json:"feather,omitempty"`   // [0, 1] Edge transition softness
	Threshold float64 `json:"threshold,omitempty"` // [0, 1] Luminance threshold for luma
	Invert    bool    `json:"invert,omitempty"`    // Invert mask selection
	// Points is the KindPolygon vertex list, normalized [0, 1]. Fewer than 3
	// points is treated as an empty selection (Alpha returns 0, before
	// Invert). Self-intersecting polygons are not special-cased: the
	// even-odd ray-casting rule below handles them the standard way (a
	// bowtie shape's "waist" ends up outside the selection).
	Points []Point `json:"points,omitempty"`
}

// Alpha computes the blending weight [0.0..1.0] for pixel (px, py)
// with original RGB values (origR, origG, origB) on a canvas of size w x h.
// 0.0 means original pixel, 1.0 means fully filtered pixel.
func (m *Mask) Alpha(px, py, w, h int, origR, origG, origB uint8) float64 {
	if m == nil {
		return 1.0
	}

	var alpha float64
	fw := float64(w)
	fh := float64(h)

	switch m.Kind {
	case KindRect:
		x0 := m.X * fw
		y0 := m.Y * fh
		x1 := (m.X + m.W) * fw
		y1 := (m.Y + m.H) * fh

		dxLeft := float64(px) - x0
		dxRight := x1 - float64(px)
		dyTop := float64(py) - y0
		dyBottom := y1 - float64(py)

		d := math.Min(math.Min(dxLeft, dxRight), math.Min(dyTop, dyBottom))
		featherPx := m.Feather * math.Min(fw, fh) * 0.5

		if featherPx <= 0 {
			if d >= 0 {
				alpha = 1.0
			} else {
				alpha = 0.0
			}
		} else {
			if d <= 0 {
				alpha = 0.0
			} else if d < featherPx {
				alpha = d / featherPx
			} else {
				alpha = 1.0
			}
		}

	case KindEllipse:
		cx := (m.X + m.W*0.5) * fw
		cy := (m.Y + m.H*0.5) * fh
		rx := (m.W * 0.5) * fw
		ry := (m.H * 0.5) * fh

		if rx <= 0 || ry <= 0 {
			alpha = 0.0
			break
		}

		nx := (float64(px) - cx) / rx
		ny := (float64(py) - cy) / ry
		d2 := nx*nx + ny*ny

		featherNorm := m.Feather
		if featherNorm >= 1.0 {
			featherNorm = 0.999
		}

		if featherNorm <= 0 {
			if d2 <= 1.0 {
				alpha = 1.0
			} else {
				alpha = 0.0
			}
		} else if d2 >= 1.0 {
			alpha = 0.0
		} else {
			inner := 1.0 - featherNorm
			if d2 <= inner*inner {
				alpha = 1.0
			} else {
				alpha = (1.0 - math.Sqrt(d2)) / featherNorm
			}
		}

	case KindPolygon:
		n := len(m.Points)
		if n < 3 {
			alpha = 0.0
			break
		}

		fpx, fpy := float64(px), float64(py)
		featherPx := m.Feather * math.Min(fw, fh) * 0.5
		inside := false
		for i, j := 0, n-1; i < n; j, i = i, i+1 {
			xi, yi := m.Points[i].X*fw, m.Points[i].Y*fh
			xj, yj := m.Points[j].X*fw, m.Points[j].Y*fh
			if (yi > fpy) != (yj > fpy) {
				xCross := (xj-xi)*(fpy-yi)/(yj-yi) + xi
				if fpx < xCross {
					inside = !inside
				}
			}
		}

		if !inside {
			alpha = 0.0
		} else if featherPx <= 0 {
			alpha = 1.0
		} else {
			featherSq := featherPx * featherPx
			minDistSq := math.MaxFloat64
			for i, j := 0, n-1; i < n; j, i = i, i+1 {
				xi, yi := m.Points[i].X*fw, m.Points[i].Y*fh
				xj, yj := m.Points[j].X*fw, m.Points[j].Y*fh
				if d2 := pointSegDistSq(fpx, fpy, xi, yi, xj, yj); d2 < minDistSq {
					minDistSq = d2
				}
			}
			if minDistSq >= featherSq {
				alpha = 1.0
			} else {
				alpha = math.Sqrt(minDistSq) / featherPx
			}
		}

	case KindLuma:
		lum := (0.2126*float64(origR) + 0.7152*float64(origG) + 0.0722*float64(origB)) / 255.0
		threshold := m.Threshold
		feather := m.Feather

		if feather <= 0 {
			if lum >= threshold {
				alpha = 1.0
			} else {
				alpha = 0.0
			}
		} else {
			if lum <= threshold {
				alpha = 0.0
			} else if lum >= threshold+feather {
				alpha = 1.0
			} else {
				alpha = (lum - threshold) / feather
			}
		}

	default:
		alpha = 1.0
	}

	if m.Invert {
		alpha = 1.0 - alpha
	}

	if alpha < 0 {
		return 0
	}
	if alpha > 1 {
		return 1
	}
	return alpha
}

// pointSegDistSq returns the squared shortest distance from (px, py) to the
// segment a-b, via a clamped projection onto the segment.
func pointSegDistSq(px, py, ax, ay, bx, by float64) float64 {
	dx, dy := bx-ax, by-ay
	lenSq := dx*dx + dy*dy
	if lenSq == 0 {
		ex, ey := px-ax, py-ay
		return ex*ex + ey*ey
	}
	t := ((px-ax)*dx + (py-ay)*dy) / lenSq
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	ex := px - (ax + t*dx)
	ey := py - (ay + t*dy)
	return ex*ex + ey*ey
}

type polyEdge struct {
	xi, yi, xj, yj float64
	dx, dy, invL2  float64
	invDy          float64
}

// Compose blends original and filtered images according to mask m.
// If m is nil, filtered is returned directly.
func Compose(original, filtered *image.RGBA, m *Mask) *image.RGBA {
	if m == nil {
		return filtered
	}

	b := original.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewRGBA(b)
	if w == 0 || h == 0 {
		return dst
	}

	fw, fh := float64(w), float64(h)
	w4 := w * 4

	// Precompute per-mask constants once per frame instead of per pixel.
	var (
		rectX0, rectY0, rectX1, rectY1 float64
		featherPx, invFeatherPx        float64
		ellCX, ellCY, invRX, invRY     float64
		ellFeather, ellInner2          float64
		ellValid                       bool
		edges                          []polyEdge
		polyMinX, polyMaxX             float64
		polyMinY, polyMaxY             float64
		polyFeatherSq                  float64
		lumaThresh255, lumaEnd255      float64
		invLumaFeather255              float64
	)

	switch m.Kind {
	case KindRect:
		rectX0 = m.X * fw
		rectY0 = m.Y * fh
		rectX1 = (m.X + m.W) * fw
		rectY1 = (m.Y + m.H) * fh
		featherPx = m.Feather * math.Min(fw, fh) * 0.5
		if featherPx > 0 {
			invFeatherPx = 1.0 / featherPx
		}
	case KindEllipse:
		ellCX = (m.X + m.W*0.5) * fw
		ellCY = (m.Y + m.H*0.5) * fh
		rx := (m.W * 0.5) * fw
		ry := (m.H * 0.5) * fh
		if rx > 0 && ry > 0 {
			ellValid = true
			invRX = 1.0 / rx
			invRY = 1.0 / ry
		}
		ellFeather = m.Feather
		if ellFeather >= 1.0 {
			ellFeather = 0.999
		}
		if ellFeather > 0 {
			inner := 1.0 - ellFeather
			ellInner2 = inner * inner
		}
	case KindPolygon:
		featherPx = m.Feather * math.Min(fw, fh) * 0.5
		if featherPx > 0 {
			invFeatherPx = 1.0 / featherPx
			polyFeatherSq = featherPx * featherPx
		}
		n := len(m.Points)
		if n >= 3 {
			edges = make([]polyEdge, n)
			polyMinX, polyMaxX = math.Inf(1), math.Inf(-1)
			polyMinY, polyMaxY = math.Inf(1), math.Inf(-1)
			for i, j := 0, n-1; i < n; j, i = i, i+1 {
				xi, yi := m.Points[i].X*fw, m.Points[i].Y*fh
				xj, yj := m.Points[j].X*fw, m.Points[j].Y*fh
				if xi < polyMinX {
					polyMinX = xi
				}
				if xi > polyMaxX {
					polyMaxX = xi
				}
				if yi < polyMinY {
					polyMinY = yi
				}
				if yi > polyMaxY {
					polyMaxY = yi
				}
				dx, dy := xj-xi, yj-yi
				l2 := dx*dx + dy*dy
				var invL2, invDy float64
				if l2 > 0 {
					invL2 = 1.0 / l2
				}
				if dy != 0 {
					invDy = 1.0 / dy
				}
				edges[i] = polyEdge{xi, yi, xj, yj, dx, dy, invL2, invDy}
			}
		}
	case KindLuma:
		lumaThresh255 = m.Threshold * 255.0
		lumaEnd255 = (m.Threshold + m.Feather) * 255.0
		if m.Feather > 0 {
			invLumaFeather255 = 1.0 / (m.Feather * 255.0)
		}
	}

	invert := m.Invert
	kind := m.Kind

	for y := 0; y < h; y++ {
		so := original.PixOffset(b.Min.X, b.Min.Y+y)
		orow := original.Pix[so : so+w4 : so+w4]
		sf := filtered.PixOffset(b.Min.X, b.Min.Y+y)
		frow := filtered.Pix[sf : sf+w4 : sf+w4]
		sd := dst.PixOffset(b.Min.X, b.Min.Y+y)
		drow := dst.Pix[sd : sd+w4 : sd+w4]
		fy := float64(y)
		var ellNy2 float64
		if kind == KindEllipse && ellValid {
			ny := (fy - ellCY) * invRY
			ellNy2 = ny * ny
		}
		polyYOutside := kind == KindPolygon && (len(edges) == 0 || fy < polyMinY || fy > polyMaxY)

		for x := 0; x < w; x++ {
			o := x * 4
			fx := float64(x)
			var t float64

			switch kind {
			case KindRect:
				dxLeft := fx - rectX0
				dxRight := rectX1 - fx
				dyTop := fy - rectY0
				dyBottom := rectY1 - fy
				d := dxLeft
				if dxRight < d {
					d = dxRight
				}
				if dyTop < d {
					d = dyTop
				}
				if dyBottom < d {
					d = dyBottom
				}
				if featherPx <= 0 {
					if d >= 0 {
						t = 1.0
					}
				} else if d > 0 {
					if d < featherPx {
						t = d * invFeatherPx
					} else {
						t = 1.0
					}
				}
			case KindEllipse:
				if ellValid {
					nx := (fx - ellCX) * invRX
					d2 := nx*nx + ellNy2
					if ellFeather <= 0 {
						if d2 <= 1.0 {
							t = 1.0
						}
					} else if d2 < 1.0 {
						if d2 <= ellInner2 {
							t = 1.0
						} else {
							t = (1.0 - math.Sqrt(d2)) / ellFeather
						}
					}
				}
			case KindPolygon:
				if !polyYOutside && fx >= polyMinX && fx <= polyMaxX {
					inside := false
					for _, e := range edges {
						if (e.yi > fy) != (e.yj > fy) {
							xCross := e.dx*(fy-e.yi)*e.invDy + e.xi
							if fx < xCross {
								inside = !inside
							}
						}
					}
					if inside {
						if featherPx <= 0 {
							t = 1.0
						} else {
							minDistSq := math.MaxFloat64
							for _, e := range edges {
								var d2 float64
								if e.invL2 == 0 {
									ex, ey := fx-e.xi, fy-e.yi
									d2 = ex*ex + ey*ey
								} else {
									u := ((fx-e.xi)*e.dx + (fy-e.yi)*e.dy) * e.invL2
									if u < 0 {
										u = 0
									} else if u > 1 {
										u = 1
									}
									ex := fx - (e.xi + u*e.dx)
									ey := fy - (e.yi + u*e.dy)
									d2 = ex*ex + ey*ey
								}
								if d2 < minDistSq {
									minDistSq = d2
								}
							}
							if minDistSq >= polyFeatherSq {
								t = 1.0
							} else {
								t = math.Sqrt(minDistSq) * invFeatherPx
							}
						}
					}
				}
			case KindLuma:
				lum := 0.2126*float64(orow[o]) + 0.7152*float64(orow[o+1]) + 0.0722*float64(orow[o+2])
				if invLumaFeather255 == 0 {
					if lum >= lumaThresh255 {
						t = 1.0
					}
				} else if lum >= lumaEnd255 {
					t = 1.0
				} else if lum > lumaThresh255 {
					t = (lum - lumaThresh255) * invLumaFeather255
				}
			default:
				t = 1.0
			}

			if invert {
				t = 1.0 - t
			}
			if t <= 0 {
				drow[o], drow[o+1], drow[o+2], drow[o+3] = orow[o], orow[o+1], orow[o+2], orow[o+3]
			} else if t >= 1 {
				drow[o], drow[o+1], drow[o+2], drow[o+3] = frow[o], frow[o+1], frow[o+2], frow[o+3]
			} else {
				invT := 1.0 - t
				drow[o] = uint8(math.Round(float64(orow[o])*invT + float64(frow[o])*t))
				drow[o+1] = uint8(math.Round(float64(orow[o+1])*invT + float64(frow[o+1])*t))
				drow[o+2] = uint8(math.Round(float64(orow[o+2])*invT + float64(frow[o+2])*t))
				drow[o+3] = uint8(math.Round(float64(orow[o+3])*invT + float64(frow[o+3])*t))
			}
		}
	}

	return dst
}
