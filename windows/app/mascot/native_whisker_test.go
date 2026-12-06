package mascot

import (
	"image"
	"math"
	"testing"
	"time"
)

// Thin 3D whiskers are narrower than one output pixel at default scales.
// Analytic distance-filtered strokes keep both inner cheek whiskers and outer
// outline tips smooth across breathing frames instead of oscillating as
// sub-pixel triangles slip between 2×2 sample centers.
func TestNativeWhiskersStayStableAcrossBreathingFrames(t *testing.T) {
	for _, tc := range []struct {
		name    string
		w, h    int
		outline float64
		coat    string
	}{
		{"tuxedo_default", 396, 288, 1.0, "tuxedo"},
		{"tuxedo_thick_outline", 396, 288, 4.0, "tuxedo"},
		{"tuxedo_small", 200, 145, 1.0, "tuxedo"},
		{"white_default", 396, 288, 1.0, "white"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Unix(100, 0)
			settings := DefaultSettings()
			settings.Coat = tc.coat
			settings.OutlineWidth = tc.outline
			scene := NewNativeScene(settings, nil, start)
			var renderer nativeRenderer
			pad := int(math.Ceil(tc.outline*1.5)) + 2
			var frames []*image.RGBA
			whiskerBox := image.Rectangle{}
			for f := 0; f < 24; f++ {
				now := start.Add(time.Duration(f) * 67 * time.Millisecond)
				scene.Advance(now)
				tris := scene.model(tc.w*nativeSamples, tc.h*nativeSamples)
				for _, st := range scene.strokes {
					for _, pt := range st.Points {
						px := int(pt.X/nativeSamples) + pad
						py := int(pt.Y/nativeSamples) + pad
						whiskerBox = whiskerBox.Union(image.Rect(px-2, py-2, px+3, py+3))
					}
				}
				job := &nativeJob{
					triangles: tris,
					strokes:   scene.strokes,
					texture:   scene.texture,
					w:         tc.w,
					h:         tc.h,
					pad:       pad,
					samples:   nativeSamples,
					outline:   tc.outline,
				}
				renderer.render(job)
				frames = append(frames, job.out)
			}
			whiskerBox = whiskerBox.Intersect(frames[0].Rect)
			if whiskerBox.Empty() {
				t.Fatal("expected projected whisker bounds")
			}
			oscAlpha, oscLuma := 0, 0
			for y := whiskerBox.Min.Y; y < whiskerBox.Max.Y; y++ {
				for x := whiskerBox.Min.X; x < whiskerBox.Max.X; x++ {
					revA, revL := 0, 0
					prevA, prevL := 0, 0
					for f := 1; f < len(frames); f++ {
						c0 := frames[f-1].RGBAAt(x, y)
						c1 := frames[f].RGBAAt(x, y)
						da := int(c1.A) - int(c0.A)
						l0 := (int(c0.R)*299 + int(c0.G)*587 + int(c0.B)*114) / 1000
						l1 := (int(c1.R)*299 + int(c1.G)*587 + int(c1.B)*114) / 1000
						dl := l1 - l0
						if da > 16 {
							if prevA < 0 {
								revA++
							}
							prevA = 1
						} else if da < -16 {
							if prevA > 0 {
								revA++
							}
							prevA = -1
						}
						if dl > 16 {
							if prevL < 0 {
								revL++
							}
							prevL = 1
						} else if dl < -16 {
							if prevL > 0 {
								revL++
							}
							prevL = -1
						}
					}
					if revA >= 2 {
						oscAlpha++
					}
					if revL >= 2 {
						oscLuma++
					}
				}
			}
			if oscAlpha > 2 {
				t.Fatalf("whisker outline alpha flickered on %d pixels inside %v", oscAlpha, whiskerBox)
			}
			if oscLuma > 6 {
				t.Fatalf("whisker luminance flickered on %d pixels inside %v", oscLuma, whiskerBox)
			}
		})
	}
}

// Whiskers must still respect the 3D depth buffer when the head turns away.
func TestNativeWhiskersOccludedBehindHead(t *testing.T) {
	start := time.Unix(100, 0)
	settings := DefaultSettings()
	settings.Coat = "tuxedo"
	settings.OutlineWidth = 0
	scene := NewNativeScene(settings, nil, start)
	scene.Advance(start)
	scene.spin = math.Pi // viewed from the back of the head
	w, h := 396, 288
	tris := scene.model(w*nativeSamples, h*nativeSamples)
	var renderer nativeRenderer
	job := &nativeJob{
		triangles: tris,
		strokes:   scene.strokes,
		texture:   scene.texture,
		w:         w,
		h:         h,
		pad:       2,
		samples:   nativeSamples,
	}
	renderer.render(job)
	// Inner whisker root (t=0) is on the front of the cheek and must be hidden
	// behind the black back of the head when viewed from behind.
	for _, st := range scene.strokes {
		pt := st.Points[0]
		px := int(pt.X/nativeSamples) + 2
		py := int(pt.Y/nativeSamples) + 2
		got := job.out.RGBAAt(px, py)
		if got.R > 60 || got.G > 60 || got.B > 60 {
			t.Fatalf("back-facing whisker root leaked through head at (%d,%d): %v", px, py, got)
		}
	}
}
