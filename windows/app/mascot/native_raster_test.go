package mascot

import (
	"image"
	"image/color"
	"testing"
)

// Intersecting geometry must resolve depth per pixel, regardless of submission
// order. Sorting whole faces would fail where these two triangles cross.
func TestNativeRasterDepthAndTransparentBackground(t *testing.T) {
	tri := func(z0, z1 float32, tint color.NRGBA) nativeTriangle {
		return nativeTriangle{V: [3]nativeVertex{{X: 2, Y: 2, Z: z0}, {X: 30, Y: 2, Z: z1}, {X: 2, Y: 30, Z: z0}}, Color: tint}
	}
	red := color.NRGBA{R: 255, A: 255}
	blue := color.NRGBA{B: 255, A: 255}
	frame := rasterNative(image.Pt(32, 32), []nativeTriangle{tri(0.1, 0.9, red), tri(0.5, 0.5, blue)}, nil)
	for _, tc := range []struct {
		p    image.Point
		want color.NRGBA
	}{{image.Pt(4, 4), blue}, {image.Pt(26, 4), red}, {image.Pt(31, 31), color.NRGBA{}}} {
		if got := frame.NRGBAAt(tc.p.X, tc.p.Y); got != tc.want {
			t.Errorf("at %v: got %v, want %v", tc.p, got, tc.want)
		}
	}
}

func TestNativeRasterTextureAndClipping(t *testing.T) {
	texture := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	texture.SetNRGBA(0, 0, color.NRGBA{G: 255, A: 255})
	face := nativeTriangle{V: [3]nativeVertex{{X: -4, Y: -4, Z: 1}, {X: 16, Y: -4, Z: 1}, {X: -4, Y: 16, Z: 1}}, Color: color.NRGBA{R: 255, G: 255, B: 255, A: 255}, Texture: true}
	frame := rasterNative(image.Pt(8, 8), []nativeTriangle{face}, texture)
	if got := frame.NRGBAAt(1, 1); got != (color.NRGBA{G: 255, A: 255}) {
		t.Fatalf("textured triangle crossing frame edge: %v", got)
	}
}

func rasterNative(size image.Point, triangles []nativeTriangle, texture *image.NRGBA) *image.NRGBA {
	frame := image.NewNRGBA(image.Rectangle{Max: size})
	rasterInto(frame, make([]float32, size.X*size.Y), triangles, texture, frame.Rect)
	return frame
}
