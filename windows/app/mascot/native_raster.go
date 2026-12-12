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

// nativeStrokePoint is one sample along a projected 3D thin curve such as a
// whisker. Coordinates and Radius are in sample-grid pixels.
type nativeStrokePoint struct {
	X, Y, Z, Radius, T float32
}

// nativeStroke renders sub-pixel 3D curves with analytic distance coverage
// against the rasterized depth buffer so thin whiskers stay smooth and stable
// across breathing frames instead of flickering on a 2鑴? sample grid.
type nativeStroke struct {
	Points     []nativeStrokePoint
	InnerColor color.NRGBA
	OuterColor color.NRGBA
	SplitT     float32
}

func edge(ax, ay, bx, by, x, y float32) float32 { return (x-ax)*(by-ay) - (y-ay)*(bx-ax) }

// edgeTolerance is the least barycentric weight of a covered pixel centre. Slightly
// negative, so a centre on an edge two triangles share passes for both.
const edgeTolerance = -0.00001

// rasterInto draws triangles with one sample at each pixel centre. Only
// stale, the area the previous call drew, is cleared: the model covers a
// small part of the frame. It returns the area drawn now.
func rasterInto(frame *image.NRGBA, depth []float32, triangles []nativeTriangle, texture *image.NRGBA, stale image.Rectangle) image.Rectangle {
	w, h := frame.Rect.Dx(), frame.Rect.Dy()
	stale = stale.Intersect(frame.Rect)
	for y := stale.Min.Y; y < stale.Max.Y; y++ {
		clear(frame.Pix[y*frame.Stride+stale.Min.X*4 : y*frame.Stride+stale.Max.X*4])
		clear(depth[y*w+stale.Min.X : y*w+stale.Max.X])
	}
	textureWidth, textureHeight := 0, 0
	if texture != nil {
		textureWidth, textureHeight = texture.Rect.Dx(), texture.Rect.Dy()
	}
	// Bounds of the pixels written, as ints: image.Rectangle.Union per
	// span cost more than the spans of the many tiny triangles.
	minX, minY, maxX, maxY := w, h, -1, -1
	for _, t := range triangles {
		a, b, c := t.V[0], t.V[1], t.V[2]
		// Most of the 30k triangles are smaller than a pixel. Reject those
		// that cover no pixel centre before any per-triangle division.
		y0 := max(0, int(math.Ceil(float64(min(a.Y, b.Y, c.Y)-.5))))
		y1 := min(h-1, int(math.Floor(float64(max(a.Y, b.Y, c.Y)-.5))))
		if y0 > y1 {
			continue
		}
		x0 := max(0, int(math.Ceil(float64(min(a.X, b.X, c.X)-.5))))
		x1 := min(w-1, int(math.Floor(float64(max(a.X, b.X, c.X)-.5))))
		if x0 > x1 {
			continue
		}
		area := edge(a.X, a.Y, b.X, b.Y, c.X, c.Y)
		if area > -0.00001 && area < 0.00001 {
			continue
		}
		// Barycentric weights step by constants across the bounding box,
		// so a pixel costs a few additions and no division. Pixel centres
		// on a shared edge pass for both triangles (the depth test picks
		// one), never for neither, which would leave a hole in the mesh.
		inv := 1 / area
		ax, ay := (c.Y-b.Y)*inv, (b.X-c.X)*inv
		bx, by := (a.Y-c.Y)*inv, (c.X-a.X)*inv
		px, py := float32(x0)+.5, float32(y0)+.5
		row0, row1 := edge(b.X, b.Y, c.X, c.Y, px, py)*inv, edge(c.X, c.Y, a.X, a.Y, px, py)*inv
		za, zb := a.Z-c.Z, b.Z-c.Z
		last := x1 - x0
		for y := y0; y <= y1; y, row0, row1 = y+1, row0+ay, row1+by {
			// A thin or slanted triangle covers a small part of its
			// bounding box: scan only the pixels each weight can pass
			// (spanClip), so the exact test below decides fewer pixels.
			// Boxes a few pixels wide skip the clip, which costs more.
			lo, hi := 0, last
			if last > 5 {
				lo, hi = spanClip(row0, ax, lo, hi)
				lo, hi = spanClip(row1, bx, lo, hi)
				lo, hi = spanClip(1-row0-row1, -ax-bx, lo, hi)
			}
			if lo > hi {
				continue
			}
			k := float32(lo)
			l0, l1 := row0+k*ax, row1+k*bx
			depthRow := depth[y*w : y*w+w]
			pixRow := frame.Pix[y*frame.Stride : y*frame.Stride+w*4]
			first, end := -1, -1
			for x := x0 + lo; x <= x0+hi; x, l0, l1 = x+1, l0+ax, l1+bx {
				l2 := 1 - l0 - l1
				if l0 < edgeTolerance || l1 < edgeTolerance || l2 < edgeTolerance {
					continue
				}
				z := c.Z + l0*za + l1*zb
				if z <= depthRow[x] {
					continue
				}
				tint := t.Color
				if t.Texture && texture != nil {
					u := (l0*a.U*a.Z + l1*b.U*b.Z + l2*c.U*c.Z) / z
					v := (l0*a.V*a.Z + l1*b.V*b.Z + l2*c.V*c.Z) / z
					tx, ty := max(0, min(textureWidth-1, int(u*float32(textureWidth)))), max(0, min(textureHeight-1, int(v*float32(textureHeight))))
					j := ty*texture.Stride + tx*4
					tint = color.NRGBA{uint8(uint32(tint.R) * uint32(texture.Pix[j]) / 255), uint8(uint32(tint.G) * uint32(texture.Pix[j+1]) / 255), uint8(uint32(tint.B) * uint32(texture.Pix[j+2]) / 255), texture.Pix[j+3]}
				}
				if tint.A == 0 {
					continue
				}
				depthRow[x] = z
				pixel := pixRow[x*4 : x*4+4 : x*4+4]
				pixel[0], pixel[1], pixel[2], pixel[3] = tint.R, tint.G, tint.B, tint.A
				if first < 0 {
					first = x
				}
				end = x
			}
			if first >= 0 {
				minX, minY, maxX, maxY = min(minX, first), min(minY, y), max(maxX, end), max(maxY, y)
			}
		}
	}
	drawn := image.Rectangle{}
	if maxX >= minX {
		drawn = image.Rect(minX, minY, maxX+1, maxY+1)
	}
	return drawn
}

// spanClip narrows [lo, hi], pixel offsets along a row, to the offsets k
// where the weight r+k*a can reach edgeTolerance. It keeps one pixel
// of slack on each side, as r+k*a is computed with rounding, and returns an
// empty span (lo > hi) when no offset can pass.
func spanClip(r, a float32, lo, hi int) (int, int) {
	switch {
	case a > 0: // the weight grows along the row: it passes from k on
		k := (edgeTolerance - r) / a
		if k > float32(hi) {
			return lo, lo - 1
		}
		if k > float32(lo+1) {
			lo = int(k) - 1
		}
	case a < 0: // the weight shrinks along the row: it passes up to k
		k := (edgeTolerance - r) / a
		if k < float32(lo) {
			return lo, lo - 1
		}
		if k < float32(hi-1) {
			hi = int(k) + 1
		}
	case r < edgeTolerance: // constant along the row and outside
		return lo, lo - 1
	}
	return lo, hi
}
