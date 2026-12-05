package mascot

import (
	"image"
	"image/color"
	"math"
)

// Vertices store reciprocal camera depth. Interpolating it gives correct
// visibility and perspective-correct texture coordinates at crossing limbs.
type nativeVertex struct{ X, Y, Z, U, V float32 }
type nativeTriangle struct {
	V       [3]nativeVertex
	Color   color.NRGBA
	Texture bool
}

func edge(ax, ay, bx, by, x, y float32) float32 { return (x-ax)*(by-ay) - (y-ay)*(bx-ax) }

func rasterInto(frame *image.NRGBA, depth []float32, triangles []nativeTriangle, texture *image.NRGBA) {
	clear(frame.Pix)
	clear(depth)
	w, h := frame.Rect.Dx(), frame.Rect.Dy()
	for _, t := range triangles {
		a, b, c := t.V[0], t.V[1], t.V[2]
		area := edge(a.X, a.Y, b.X, b.Y, c.X, c.Y)
		if math.Abs(float64(area)) < 0.00001 {
			continue
		}

		y0 := max(0, int(math.Ceil(float64(min(a.Y, b.Y, c.Y)-.5))))
		y1 := min(h-1, int(math.Floor(float64(max(a.Y, b.Y, c.Y)-.5))))
		inv := 1 / area
		dx0, dx1 := (c.Y-b.Y)*inv, (a.Y-c.Y)*inv
		dz := dx0*(a.Z-c.Z) + dx1*(b.Z-c.Z)
		textureWidth, textureHeight := 0, 0
		if texture != nil {
			textureWidth, textureHeight = texture.Rect.Dx(), texture.Rect.Dy()
		}
		for y := y0; y <= y1; y++ {
			py := float32(y) + .5
			left, right := float32(math.Inf(1)), float32(math.Inf(-1))
			for i := 0; i < 3; i++ {
				v0, v1 := t.V[i], t.V[(i+1)%3]
				if v0.Y == v1.Y || py < min(v0.Y, v1.Y) || py > max(v0.Y, v1.Y) {
					continue
				}
				x := v0.X + (py-v0.Y)*(v1.X-v0.X)/(v1.Y-v0.Y)
				left, right = min(left, x), max(right, x)
			}
			if left > right {
				continue
			}
			x0, x1 := max(0, int(math.Ceil(float64(left-.50001)))), min(w-1, int(math.Floor(float64(right-.49999))))
			px := float32(x0) + .5
			l0, l1 := edge(b.X, b.Y, c.X, c.Y, px, py)*inv, edge(c.X, c.Y, a.X, a.Y, px, py)*inv
			z := c.Z + l0*(a.Z-c.Z) + l1*(b.Z-c.Z)
			for x := x0; x <= x1; x++ {
				i := y*w + x
				if z > depth[i] {
					tint := t.Color
					if t.Texture && texture != nil {
						l2 := 1 - l0 - l1
						u := (l0*a.U*a.Z + l1*b.U*b.Z + l2*c.U*c.Z) / z
						v := (l0*a.V*a.Z + l1*b.V*b.Z + l2*c.V*c.Z) / z
						tx, ty := max(0, min(textureWidth-1, int(u*float32(textureWidth)))), max(0, min(textureHeight-1, int(v*float32(textureHeight))))
						j := ty*texture.Stride + tx*4
						tint = color.NRGBA{uint8(uint32(tint.R) * uint32(texture.Pix[j]) / 255), uint8(uint32(tint.G) * uint32(texture.Pix[j+1]) / 255), uint8(uint32(tint.B) * uint32(texture.Pix[j+2]) / 255), texture.Pix[j+3]}
					}
					if tint.A != 0 {
						depth[i] = z
						j := y*frame.Stride + x*4
						frame.Pix[j], frame.Pix[j+1], frame.Pix[j+2], frame.Pix[j+3] = tint.R, tint.G, tint.B, tint.A
					}
				}
				l0 += dx0
				l1 += dx1
				z += dz
			}
		}
	}
}
