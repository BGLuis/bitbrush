package filters

import (
	"image"
	"image/color"
	"math"

	"bitbrush/internal/palette"
)

// Lego rebuilds src as a grid of studded plastic bricks: each cell is
// posterised to a shared palette, then a raised circular stud is shaded
// with a top-left highlight and a bottom-right shadow.
//
// Params:
//
//	cell          int,   brick size px, default 16 (clamped >= 2)
//	colors        int,   posterise palette size, 2..256 (default 16)
//	studContrast  float, 0..1 strength of the stud's 3-D shading (default 0.35)
//	outline       bool,  1px darker seam around each brick (default true)
func Lego(src *image.RGBA, p Params) (*image.RGBA, error) {
	cell := clampInt(p.Int("cell", 16), 2, 1<<20)
	colors := clampInt(p.Int("colors", 16), 2, 256)
	studContrast := clampF(p.Float("studContrast", 0.35), 0, 1)
	outline := p.Bool("outline", true)

	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := newLike(src)
	if w == 0 || h == 0 {
		return dst, nil
	}

	pal := palette.MedianCut(src, colors)
	var mapper *palette.Mapper
	if len(pal) > 0 {
		mapper = palette.NewMapper(pal, palette.SpaceOKLab)
	}

	studR := 0.31 * float64(cell)
	invStudR := 1.0 / studR
	studK := studContrast / math.Sqrt2

	// Precompute the cell x cell shade template once for all full bricks,
	// avoiding W*H calls to math.Sqrt across the image.
	var tmpl []float64
	if cell <= w && cell <= h {
		tmpl = make([]float64, cell*cell)
		halfCell := float64(cell) * 0.5
		for ly := 0; ly < cell; ly++ {
			ny := (float64(ly) + 0.5 - halfCell) * invStudR
			ny2 := ny * ny
			row := ly * cell
			for lx := 0; lx < cell; lx++ {
				shade := 1.0
				if outline && (lx == 0 || ly == 0 || lx == cell-1 || ly == cell-1) {
					shade = 0.62
				} else {
					nx := (float64(lx) + 0.5 - halfCell) * invStudR
					if d2 := nx*nx + ny2; d2 <= 1 {
						shade = 1 + studK*(-(nx + ny))*math.Sqrt(1-d2)
					}
				}
				tmpl[row+lx] = shade
			}
		}
	}

	for cy := 0; cy < h; cy += cell {
		y1 := min(cy+cell, h)
		ch := y1 - cy
		for cx := 0; cx < w; cx += cell {
			x1 := min(cx+cell, w)
			cw := x1 - cx
			avg := blockAverage(src, b.Min.X+cx, b.Min.Y+cy, cw, ch)
			tile := color.RGBA{R: avg.R, G: avg.G, B: avg.B, A: 255}
			if mapper != nil {
				m := mapper.At(palette.RGB{R: tile.R, G: tile.G, B: tile.B})
				tile = color.RGBA{R: m.R, G: m.G, B: m.B, A: 255}
			}
			tr, tg, tb := float64(tile.R), float64(tile.G), float64(tile.B)

			if tmpl != nil && cw == cell && ch == cell {
				for ly := 0; ly < cell; ly++ {
					di := dst.PixOffset(cx, cy+ly)
					si := src.PixOffset(b.Min.X+cx, b.Min.Y+cy+ly)
					trow := tmpl[ly*cell : ly*cell+cell]
					for lx := 0; lx < cell; lx++ {
						shade := trow[lx]
						dst.Pix[di] = clampU8(tr * shade)
						dst.Pix[di+1] = clampU8(tg * shade)
						dst.Pix[di+2] = clampU8(tb * shade)
						dst.Pix[di+3] = src.Pix[si+3]
						di += 4
						si += 4
					}
				}
				continue
			}

			fcx := float64(cx+x1) / 2
			fcy := float64(cy+y1) / 2
			for y := cy; y < y1; y++ {
				di := dst.PixOffset(cx, y)
				si := src.PixOffset(b.Min.X+cx, b.Min.Y+y)
				ny := (float64(y) + 0.5 - fcy) * invStudR
				ny2 := ny * ny
				for x := cx; x < x1; x++ {
					shade := 1.0
					if outline && (x == cx || y == cy || x == x1-1 || y == y1-1) {
						shade = 0.62
					} else {
						nx := (float64(x) + 0.5 - fcx) * invStudR
						if d2 := nx*nx + ny2; d2 <= 1 {
							shade = 1 + studK*(-(nx + ny))*math.Sqrt(1-d2)
						}
					}
					dst.Pix[di] = clampU8(tr * shade)
					dst.Pix[di+1] = clampU8(tg * shade)
					dst.Pix[di+2] = clampU8(tb * shade)
					dst.Pix[di+3] = src.Pix[si+3]
					di += 4
					si += 4
				}
			}
		}
	}
	return dst, nil
}

func init() { Register("lego", Lego) }
