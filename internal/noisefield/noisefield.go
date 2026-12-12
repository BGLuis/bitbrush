// Package noisefield is a deterministic, pure-Go port of the WebGL
// fragment shader behind gurade.netlify.app's "Gradient Studio": a
// generative gradient renderer with noise-warped organic fields, per-style
// colour grades, and surface textures.
//
// It has no GPU, no cgo and no syscall/js dependency; it is the algorithm
// core that the WASM adapter calls and that a GLSL shader mirrors on the
// GPU backend. Render is a pure function of its Params: the same Params
// (Seed and Time included) always produce a byte-identical *image.RGBA.
//
// # Conventions
//
// Pixel/GL-origin: the renderer works in a top-left pixel origin. For pixel
// (x, y) it uses uv = ((x+0.5)/w, (y+0.5)/h) and the shader's p =
// (uv.x, 1-uv.y). The Grain/Frosted/Wrinkle/Paper textures read GL's
// gl_FragCoord, which is bottom-left; that is reconstructed explicitly as
// fragCoord = (x+0.5, h-0.5-y) so the hash and row maths match the shader
// exactly.
//
// Seed reduction: the shader wants a float u_seed. It is derived as
//
//	u_seed = float64(((Seed % 100000) + 100000) % 100000) + 7.3
//
// The non-negative modular reduction keeps huge or negative Seed values in
// a range where snoise stays well-conditioned; the +7.3 baseline offsets
// Seed == 0 from the noise lattice origin so it still yields a varied field.
package noisefield

import (
	"image"
	"math"
)

// Field selects the gradient geometry. The order is the shader's u_type
// and must not be reordered.
type Field int

const (
	FieldLinear    Field = iota // 0
	FieldRadial                 // 1
	FieldConic                  // 2
	FieldReflected              // 3
	FieldDiamond                // 4
	FieldMesh                   // 5
	FieldFreeform               // 6
	FieldFlow                   // 7
)

// Style selects the per-field colour grade. The order is the shader's
// u_genre.
type Style int

const (
	StyleMetallic    Style = iota // 0
	StyleChrome                   // 1
	StyleIridescent               // 2
	StyleHolographic              // 3
	StyleNeon                     // 4
	StylePastel                   // 5
	StyleDuotone                  // 6 -- passthrough: the shader has no u_genre==6 branch
	StyleRainbow                  // 7
)

// Texture selects the surface texture pass. The order is the shader's
// u_texture.
type Texture int

const (
	TextureSmooth  Texture = iota // 0
	TextureGrain                  // 1
	TextureFrosted                // 2
	TextureWave                   // 3
	TextureWrinkle                // 4
	TexturePaper                  // 5
)

// RGB is an 8-bit opaque colour.
type RGB struct{ R, G, B uint8 }

// Spot is a colour placed at (X, Y) in [0,1] canvas coordinates, used by
// the organic fields (Mesh / Freeform / Flow). X and Y are in the shader's
// p-space, i.e. Y increases upward.
type Spot struct {
	Color RGB
	X, Y  float64
}

// Params fully describes a frame. Every field is URL-encodable so a result
// is shareable and reproducible.
type Params struct {
	Field      Field
	Style      Style
	Texture    Texture
	Stops      []RGB  // ramp for the geometric fields (>=1; a single stop => flat)
	Spots      []Spot // colour spots for the organic fields (>=1); capped at 8
	AngleDeg   float64
	Scale      float64 // 0..100 UI slider -> noise frequency
	Distortion float64 // 0..100 UI slider -> warp amount
	Seed       int64
	Time       float64 // animation clock in seconds; 0 == static frame
}

type preppedSpot struct {
	x, y    float64
	r, g, b float64
}

// Render draws the field into a new opaque RGBA of size w x h with origin
// (0, 0). w or h <= 0 yields an empty image.
func Render(p Params, w, h int) *image.RGBA {
	if w <= 0 || h <= 0 {
		return image.NewRGBA(image.Rect(0, 0, 0, 0))
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))

	lin := linearizeStops(p.Stops)
	rawSpots := prepSpots(&p)

	fw, fh := float64(w), float64(h)
	invW, invH := 1.0/fw, 1.0/fh
	minDim := math.Min(fw, fh)
	aspect := fw * invH
	halfAspect := aspect * 0.5

	spots := make([]preppedSpot, len(rawSpots))
	const inv255 = 1.0 / 255.0
	for i, s := range rawSpots {
		spots[i] = preppedSpot{
			x: s.X * aspect,
			y: s.Y,
			r: float64(s.Color.R) * inv255,
			g: float64(s.Color.G) * inv255,
			b: float64(s.Color.B) * inv255,
		}
	}

	uAngle := p.AngleDeg * math.Pi / 180.0
	sinA, cosA := math.Sincos(uAngle)
	dirX := sinA
	dirY := -cosA

	uFreq := 3.2 + (0.7-3.2)*(p.Scale/100.0)
	warpFactor := 0.6
	pw, eps := 2.0, 0.002
	switch p.Field {
	case FieldMesh:
		warpFactor = 0.35
		pw, eps = 2.4, 0.006
	case FieldFreeform:
		pw, eps = 3.6, 0.002
	case FieldFlow:
		warpFactor = 1.1
		pw, eps = 2.0, 0.012
	}
	uWarp := (p.Distortion / 100.0) * warpFactor
	uWarpFlow := uWarp * 0.55

	uSeed := seedReduce(p.Seed)
	t := p.Time
	dirTX := dirX * t * 0.03
	dirTY := dirY * t * 0.03
	freq075 := uFreq * 0.75
	freq115 := uFreq * 1.15
	freq08 := uFreq * 0.8
	nSeedOff := uSeed*0.37 + t*0.02
	t05 := t * 0.05
	t04 := t * 0.04
	t03 := t * 0.03
	t02 := t * 0.02

	// Geometric field invariants.
	invLinearLn := 0.5 / (math.Abs(dirX)*fw*0.5 + math.Abs(dirY)*fh*0.5)
	invRadialMax := 1.0 / (math.Hypot(fw, fh) * 0.5)
	const invTwoPi = 1.0 / (2.0 * math.Pi)
	invHalfW := 1.0 / (fw * 0.5)
	invHalfH := 1.0 / (fh * 0.5)

	// Texture pre-warp and post-pass invariants.
	waveAmp := math.Max(6.0, minDim*0.016) * invW
	waveFreq := 2.0 * math.Pi / math.Max(180.0*invH, 0.34)
	wrinkleAmp := math.Max(4.0, minDim*0.011) * invW
	wrinkleFreq := 2.0 * math.Pi / math.Max(140.0*invH, 0.28)
	wrinkleSt := math.Max(54.0, fw/14.0)

	isGeo := p.Field <= FieldDiamond
	isFlow := p.Field == FieldFlow
	needsStyleN := p.Style != StylePastel && p.Style != StyleDuotone
	w4 := w * 4

	for y := 0; y < h; y++ {
		uvy := (float64(y) + 0.5) * invH
		pY := 1.0 - uvy
		pxY := (pY - 0.5) * fh
		fcy := fh - 0.5 - float64(y)

		var preWarpX float64
		switch p.Texture {
		case TextureWave:
			preWarpX = math.Sin(pY*waveFreq)*waveAmp + math.Sin(pY*waveFreq*0.46)*waveAmp*0.45
		case TextureWrinkle:
			preWarpX = math.Sin(pY*wrinkleFreq)*wrinkleAmp + math.Sin(pY*wrinkleFreq*1.9)*wrinkleAmp*0.35
		}
		var wrinkleRowOff float64
		if p.Texture == TextureWrinkle {
			wrinkleRowOff = (fh-fcy)*0.85 + math.Sin(fcy*0.02)*7.0
		}
		var paperRowDelta float64
		if p.Texture == TexturePaper {
			row := modx(math.Floor(fcy), 4.0)
			if row < 0.5 {
				paperRowDelta = 0.016
			} else if math.Abs(row-2.0) < 0.5 {
				paperRowDelta = -0.012
			}
		}

		npY := (pY+dirTY)*freq075 + uSeed
		sYTerm := (pY - 0.5) * dirY
		nYTerm := pY*freq08 + nSeedOff
		rowOff := y * img.Stride
		drow := img.Pix[rowOff : rowOff+w4 : rowOff+w4]

		for x := 0; x < w; x++ {
			pX := (float64(x)+0.5)*invW + preWarpX
			var col vec3

			if isGeo {
				pxX := (pX - 0.5) * fw
				var tt float64
				switch p.Field {
				case FieldLinear, FieldReflected:
					tt = (pxX*dirX+pxY*dirY)*invLinearLn + 0.5
				case FieldRadial:
					tt = math.Sqrt(pxX*pxX+pxY*pxY) * invRadialMax
				case FieldConic:
					a := math.Atan2(pxX, -pxY)
					tt = fract((a - uAngle) * invTwoPi)
				case FieldDiamond:
					tt = (math.Abs(pxX)*invHalfW + math.Abs(pxY)*invHalfH) * 0.5
				}
				col = paletteSRGB(lin, clampf(tt, 0.0, 1.0))
			} else {
				paX := pX * aspect
				qX, qY := paX, pY

				npX := (qX+dirTX)*freq075 + uSeed
				w1x := fbm(npX+t05, npY+t05)
				w1y := fbm(npX+5.2-t04, npY+1.3-t04)
				qX += (w1x - 0.5) * uWarp
				qY += (w1y - 0.5) * uWarp

				if isFlow {
					w2x := fbm(qX*freq115+3.1+t03, qY*freq115+3.1+t03)
					w2y := fbm(qX*freq115+7.7-t02, qY*freq115+7.7-t02)
					qX += (w2x - 0.5) * uWarpFlow
					qY += (w2y - 0.5) * uWarpFlow
				}

				var accX, accY, accZ, ws float64
				if isFlow {
					// pw == 2.0: d^2 == dx*dx + dy*dy (zero Sqrt, zero Pow).
					for i := range spots {
						sp := spots[i]
						dx := qX - sp.x
						dy := qY - sp.y
						wgt := 1.0 / (dx*dx + dy*dy + eps)
						accX += sp.r * wgt
						accY += sp.g * wgt
						accZ += sp.b * wgt
						ws += wgt
					}
				} else {
					halfPw := pw * 0.5
					for i := range spots {
						sp := spots[i]
						dx := qX - sp.x
						dy := qY - sp.y
						wgt := 1.0 / (math.Pow(dx*dx+dy*dy, halfPw) + eps)
						accX += sp.r * wgt
						accY += sp.g * wgt
						accZ += sp.b * wgt
						ws += wgt
					}
				}
				inv := 1.0 / math.Max(ws, 1e-6)
				col = vec3{accX * inv, accY * inv, accZ * inv}

				if needsStyleN {
					n := fbm(paX*freq08+nSeedOff, nYTerm)
					s := (paX-halfAspect)*dirX + sYTerm

					switch p.Style {
					case StyleMetallic:
						band := math.Sin((s*1.6 + n*0.6) * math.Pi)
						col = col.mulf(0.88 + 0.12*band)
						if band > 0 {
							col = col.addf(band * band * band * 0.12)
						}
					case StyleChrome:
						col = mixv(grey(lum(col)), col, 0.6)
						band := math.Sin((s*1.8 + n*0.8) * math.Pi)
						col = col.mulf(0.76 + 0.24*band)
						if band > 0 {
							b2 := band * band
							col = col.addf(b2 * b2 * 0.26)
						}
					case StyleIridescent:
						col = hueShift(col, (n-0.5)*2.2)
					case StyleHolographic:
						rb := hsv2rgb(fract(s*1.4+n*0.7+t02), 0.55, 1.0)
						col = mixv(col, rb, 0.4).addf(0.06)
					case StyleNeon:
						col = mixv(grey(lum(col)), col, 1.4)
						col = vec3{(col.x-0.5)*1.15 + 0.5, (col.y-0.5)*1.15 + 0.5, (col.z-0.5)*1.15 + 0.5}
						col = col.add(col.mulf(n * n * n * 0.25))
					case StyleRainbow:
						rb := hsv2rgb(fract(n*1.5+s*0.8), 0.75, 1.0)
						col = mixv(col, rb, 0.65)
					}
				} else if p.Style == StylePastel {
					col = mixv(col, grey(1.0), 0.42)
				}
			}

			// Texture post-pass.
			if p.Texture != TextureSmooth {
				fcx := float64(x) + 0.5
				switch p.Texture {
				case TextureGrain:
					col = col.addf((hash(fcx, fcy) - 0.5) * 0.086)
				case TextureFrosted:
					col = mixv(col, grey(1.0), 0.22).addf((hash(fcx, fcy) - 0.5) * 0.039)
				case TextureWave:
					col = mixv(col, grey(1.0), 0.10)
				case TextureWrinkle:
					m := modx(fcx+wrinkleRowOff, wrinkleSt)
					lt := 1.0 - smoothstep(0.0, 1.4, math.Abs(m-0.7))
					dk := 1.0 - smoothstep(0.0, 1.2, math.Abs(m-3.5))
					col = col.addf(lt*0.06 - dk*0.045)
				case TexturePaper:
					col = col.addf((hash(fcx, fcy)-0.5)*0.047 + paperRowDelta)
				}
			}

			o := x * 4
			drow[o] = uint8(clampf(col.x, 0.0, 1.0)*255.0 + 0.5)
			drow[o+1] = uint8(clampf(col.y, 0.0, 1.0)*255.0 + 0.5)
			drow[o+2] = uint8(clampf(col.z, 0.0, 1.0)*255.0 + 0.5)
			drow[o+3] = 255
		}
	}
	return img
}

// seedReduce maps an arbitrary Seed to the shader's float u_seed. See the
// package doc for the rationale.
func seedReduce(seed int64) float64 {
	m := seed % 100000
	if m < 0 {
		m += 100000
	}
	return float64(m) + 7.3
}

// prepSpots returns the spot list the organic fields should use: nil for a
// geometric field, a single centre white spot when none were supplied, and
// at most the first 8 otherwise.
func prepSpots(p *Params) []Spot {
	if p.Field <= FieldDiamond {
		return nil
	}
	sp := p.Spots
	if len(sp) == 0 {
		return []Spot{{Color: RGB{255, 255, 255}, X: 0.5, Y: 0.5}}
	}
	if len(sp) > 8 {
		sp = sp[:8]
	}
	return sp
}
