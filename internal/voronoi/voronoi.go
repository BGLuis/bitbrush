// Package voronoi provides weighted Lloyd relaxation over a raster density
// field. It is pure Go, stdlib only, and deterministic: the same sites,
// weights and iteration count always return the same result.
//
// It backs the "stipple" filter today (weighted Voronoi stippling, Secord
// 2002) and is written generally enough to also drive a cell-fill mosaic
// generator later.
package voronoi

import "math"

// Site is a generator point in pixel coordinates. X and Y may be
// fractional; callers place the raster origin at (0,0).
type Site struct{ X, Y float64 }

// Relax moves each site toward the weighted centroid of its Voronoi cell,
// repeated `iterations` times, and returns the new positions. The input
// slice is not modified.
//
//   - weight is a w*h row-major, non-negative density field; negative
//     entries are treated as 0.
//   - Nearest-site assignment uses jump flooding (JFA+1): O(pixels·log(max(w,h)))
//     per iteration, with a brute-force fallback only for pixels JFA leaves
//     unassigned (possible when sites are heavily clustered).
//   - A tiny uniform bias is added to every pixel weight so a cell that
//     covers only zero-weight pixels still has a well-defined centroid. A
//     site that ends up owning no pixel at all is left where it is — this
//     keeps the result deterministic without a random reseed.
type siteAccum struct{ w, x, y float64 }

func Relax(sites []Site, weight []float64, w, h, iterations int) []Site {
	out := append([]Site(nil), sites...)
	if iterations <= 0 || w <= 0 || h <= 0 || len(out) == 0 || len(weight) < w*h {
		return out
	}
	n := len(out)
	// Interleaved AoS accumulators: 1 cache-line write per pixel instead of 3.
	acc := make([]siteAccum, n)

	// Reusable int32 buffers for JFA: halves memory bandwidth vs []int.
	bufA := make([]int32, w*h)
	bufB := make([]int32, w*h)

	for it := 0; it < iterations; it++ {
		owner := nearestSitesBuf(out, w, h, bufA, bufB)
		clear(acc)
		for y := 0; y < h; y++ {
			fy := float64(y) + 0.5
			row := y * w
			orow := owner[row : row+w : row+w]
			wrow := weight[row : row+w : row+w]
			for x := 0; x < w; x++ {
				o := orow[x]
				if o < 0 {
					continue
				}
				wt := wrow[x]
				if wt < 0 {
					wt = 0
				}
				wt += 1e-6
				a := &acc[o]
				a.w += wt
				a.x += wt * (float64(x) + 0.5)
				a.y += wt * fy
			}
		}
		for i := 0; i < n; i++ {
			if acc[i].w <= 0 {
				continue
			}
			inv := 1.0 / acc[i].w
			out[i].X = acc[i].x * inv
			out[i].Y = acc[i].y * inv
		}
	}
	return out
}

func nearestSitesBuf(sites []Site, w, h int, curr, next []int32) []int32 {
	for i := range curr {
		curr[i] = -1
	}
	for i, s := range sites {
		x := clampi(int(s.X), 0, w-1)
		y := clampi(int(s.Y), 0, h-1)
		curr[y*w+x] = int32(i) // fixed iteration order => deterministic on collision
	}

	step := 1
	for step < w || step < h {
		step <<= 1
	}
	for step >>= 1; step >= 1; step >>= 1 {
		jfaPassBuf(curr, next, sites, w, h, step)
		curr, next = next, curr
	}
	jfaPassBuf(curr, next, sites, w, h, 1) // JFA+1 refinement
	curr, next = next, curr

	// Fallback for any pixel still unassigned.
	for idx := 0; idx < len(curr); idx++ {
		if curr[idx] >= 0 {
			continue
		}
		x, y := idx%w, idx/w
		fx, fy := float64(x), float64(y)
		best, bestD := int32(-1), math.MaxFloat64
		for i, s := range sites {
			dx, dy := s.X-fx, s.Y-fy
			if d := dx*dx + dy*dy; d < bestD {
				bestD, best = d, int32(i)
			}
		}
		curr[idx] = best
	}
	return curr
}

func jfaPassBuf(src, dst []int32, sites []Site, w, h, step int) {
	for y := 0; y < h; y++ {
		py := float64(y) + 0.5
		row0 := y * w
		drow := dst[row0 : row0+w : row0+w]
		srow0 := src[row0 : row0+w : row0+w]

		// Precompute valid neighbor rows for dy in {-1, 0, +1}.
		var nRows [3][]int32
		var nDy [3]int
		nRowCount := 0
		for dy := -1; dy <= 1; dy++ {
			ny := y + dy*step
			if ny >= 0 && ny < h {
				nRows[nRowCount] = src[ny*w : ny*w+w : ny*w+w]
				nDy[nRowCount] = dy
				nRowCount++
			}
		}

		for x := 0; x < w; x++ {
			best := srow0[x]
			bestD := math.MaxFloat64
			px := float64(x) + 0.5
			if best >= 0 {
				s := sites[best]
				dx, dy := s.X-px, s.Y-py
				bestD = dx*dx + dy*dy
			}
			for ri := 0; ri < nRowCount; ri++ {
				nrow := nRows[ri]
				isCenterRow := nDy[ri] == 0
				for dx := -1; dx <= 1; dx++ {
					if isCenterRow && dx == 0 {
						continue // (0,0) already evaluated as initial best
					}
					nx := x + dx*step
					if nx < 0 || nx >= w {
						continue
					}
					o := nrow[nx]
					if o < 0 || o == best {
						continue
					}
					s := sites[o]
					dxs, dys := s.X-px, s.Y-py
					if d := dxs*dxs + dys*dys; d < bestD {
						bestD, best = d, o
					}
				}
			}
			drow[x] = best
		}
	}
}

func dist2(s Site, x, y int) float64 {
	dx := s.X - (float64(x) + 0.5)
	dy := s.Y - (float64(y) + 0.5)
	return dx*dx + dy*dy
}

func clampi(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
