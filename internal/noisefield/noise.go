package noisefield

import "math"

// This file ports the noise primitives the Gradient Studio shader relies
// on: Ashima Arts' 2D simplex noise, a 3-octave fBm on top of it, and the
// classic sin-dot hash. Everything is float64 (the GPU shader is float32);
// results therefore track the shader closely but are not bit-identical to
// it — that is expected and acceptable for the CPU core.

// Precomputed permutation and normalised gradient tables for Ashima Arts'
// mod-289 simplex noise. Because simplex lattice corners (ix, iy) are exact
// integers, all mod289/permute/fract/norm operations depend only on integers
// in [0, 288] — replacing 14 math.Floor calls per snoise with table lookups
// while producing bit-identical gradients.
type snoiseGrad struct{ a, h float64 }

var (
	perm289 [580]int
	grad289 [289]snoiseGrad
)

func init() {
	const cw = 0.024390243902439 // 1/41
	for i := 0; i < len(perm289); i++ {
		m := i % 289
		perm289[i] = ((m*34 + 1) * m) % 289
	}
	for p := 0; p < 289; p++ {
		t := 2.0*fract(float64(p)*cw) - 1.0
		h := math.Abs(t) - 0.5
		ox := math.Floor(t + 0.5)
		a := t - ox
		norm := 1.79284291400159 - 0.85373472095314*(a*a+h*h)
		grad289[p] = snoiseGrad{a: a * norm * 130.0, h: h * norm * 130.0}
	}
}

func fastFloorInt(x float64) int {
	i := int(x)
	if float64(i) > x {
		return i - 1
	}
	return i
}

// snoise is Ashima Arts' 2D simplex noise ("webgl-noise", noise2D.glsl),
// matching the GLSL scalar-for-scalar with table-accelerated permutations.
func snoise(vx, vy float64) float64 {
	const cx = 0.211324865405187 // (3-sqrt(3))/6
	const cy = 0.366025403784439 // 0.5*(sqrt(3)-1)
	const cz = -0.577350269189626

	// First corner.
	dv := (vx + vy) * cy
	ixi := fastFloorInt(vx + dv)
	iyi := fastFloorInt(vy + dv)

	di := float64(ixi+iyi) * cx
	x0x := vx - float64(ixi) + di
	x0y := vy - float64(iyi) + di

	// Other corners.
	var i1x, i1y int
	var x12x, x12y float64
	if x0x > x0y {
		i1x, i1y = 1, 0
		x12x = x0x + cx - 1.0
		x12y = x0y + cx
	} else {
		i1x, i1y = 0, 1
		x12x = x0x + cx
		x12y = x0y + cx - 1.0
	}
	x12z := x0x + cz
	x12w := x0y + cz

	ix := ixi % 289
	if ix < 0 {
		ix += 289
	}
	iy := iyi % 289
	if iy < 0 {
		iy += 289
	}

	var res float64
	if m0 := 0.5 - (x0x*x0x + x0y*x0y); m0 > 0 {
		m0 *= m0
		g := grad289[perm289[perm289[iy]+ix]]
		res += (m0 * m0) * (g.a*x0x + g.h*x0y)
	}
	if m1 := 0.5 - (x12x*x12x + x12y*x12y); m1 > 0 {
		m1 *= m1
		g := grad289[perm289[perm289[iy+i1y]+ix+i1x]]
		res += (m1 * m1) * (g.a*x12x + g.h*x12y)
	}
	if m2 := 0.5 - (x12z*x12z + x12w*x12w); m2 > 0 {
		m2 *= m2
		g := grad289[perm289[perm289[iy+1]+ix+1]]
		res += (m2 * m2) * (g.a*x12z + g.h*x12w)
	}
	return res
}

// fbm is the shader's fractal Brownian motion: 3 octaves of snoise, each
// octave at 2.03x frequency (plus a (1.7, 9.2) offset to decorrelate the
// lattice) and half amplitude, remapped from [-1,1]-ish to [0,1].
func fbm(px, py float64) float64 {
	v := 0.0
	amp := 0.5
	for i := 0; i < 3; i++ {
		v += amp * snoise(px, py)
		px = px*2.03 + 1.7
		py = py*2.03 + 9.2
		amp *= 0.5
	}
	return v*0.5 + 0.5
}

// hash is the shader's fract(sin(dot(p, (12.9898, 78.233))) * 43758.5453).
func hash(x, y float64) float64 {
	return fract(math.Sin(x*12.9898+y*78.233) * 43758.5453)
}
