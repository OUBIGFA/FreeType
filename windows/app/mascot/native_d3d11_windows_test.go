//go:build windows

package mascot

import (
	"image"
	"math"
	"runtime"
	"testing"
	"time"
)

func renderCPUForCompare(scene *NativeScene, w, h, pad int, outline float64) (*image.RGBA, [5][4]float64) {
	tris := scene.model(w*nativeSamples, h*nativeSamples)
	var r nativeRenderer
	job := &nativeJob{
		triangles: tris,
		strokes:   scene.strokes,
		texture:   scene.texture,
		w:         w,
		h:         h,
		pad:       pad,
		samples:   nativeSamples,
		outline:   outline,
	}
	r.render(job)
	return job.out, scene.regions
}

func TestNativeD3D11MatchesCPUVisuals(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	gpu, err := newD3D11Renderer()
	if err != nil {
		t.Skipf("hardware D3D11 unavailable: %v", err)
	}
	defer gpu.release()

	cases := []struct {
		name    string
		coat    string
		layout  string
		outline float64
		action  string
		spin    float64
		left    bool
	}{
		{"tuxedo_65_outline1", "tuxedo", "65", 1.0, "", 0, false},
		{"calico_98_outline4", "calico", "98", 4.0, "typing", 0, false},
		{"white_104_outline0", "white", "104", 0.0, "sleep", 0, true},
		{"tabby_65_back", "orange_tabby", "65", 1.5, "", math.Pi, false},
	}

	w, h := 396, 288
	start := time.Unix(100, 0)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			settings := DefaultSettings()
			settings.Coat = tc.coat
			settings.KeyboardLayout = tc.layout
			settings.OutlineWidth = tc.outline
			settings.LeftMouse = tc.left
			settings.IdleActions = false

			sceneCPU := NewNativeScene(settings, nil, start)
			sceneGPU := NewNativeScene(settings, nil, start)
			if tc.action != "" {
				sceneCPU.Action(tc.action, start)
				sceneGPU.Action(tc.action, start)
			}
			now := start.Add(250 * time.Millisecond)
			sceneCPU.Advance(now)
			sceneGPU.Advance(now)
			sceneCPU.spin = tc.spin
			sceneGPU.spin = tc.spin

			pad := int(math.Ceil(tc.outline)) + 2
			if tc.outline == 0 {
				pad = 0
			}
			cpuImg, cpuRegions := renderCPUForCompare(sceneCPU, w, h, pad, tc.outline)

			job := &nativeJob{w: w, h: h, pad: pad, samples: nativeSamples, outline: tc.outline, useGPU: true}
			sceneGPU.buildGPUFrame(w, h, &job.gpu)
			if err := gpu.render(job); err != nil {
				t.Fatalf("d3d11 render failed: %v", err)
			}
			gpuImg := job.out
			if gpuImg.Rect != cpuImg.Rect {
				t.Fatalf("size mismatch: gpu %v vs cpu %v", gpuImg.Rect, cpuImg.Rect)
			}

			var sumDiff float64
			totalPixels := gpuImg.Rect.Dx() * gpuImg.Rect.Dy()
			closePixels := 0
			opaqueCPU, opaqueGPU := 0, 0
			for i := 0; i < len(cpuImg.Pix); i += 4 {
				dr := absInt(int(cpuImg.Pix[i]) - int(gpuImg.Pix[i]))
				dg := absInt(int(cpuImg.Pix[i+1]) - int(gpuImg.Pix[i+1]))
				db := absInt(int(cpuImg.Pix[i+2]) - int(gpuImg.Pix[i+2]))
				da := absInt(int(cpuImg.Pix[i+3]) - int(gpuImg.Pix[i+3]))
				sumDiff += float64(dr+dg+db+da) / 4.0
				if dr <= 32 && dg <= 32 && db <= 32 && da <= 48 {
					closePixels++
				}
				if cpuImg.Pix[i+3] > 200 {
					opaqueCPU++
				}
				if gpuImg.Pix[i+3] > 200 {
					opaqueGPU++
				}
			}
			meanDiff := sumDiff / float64(totalPixels)
			closeRatio := float64(closePixels) / float64(totalPixels)
			t.Logf("%s: meanDiff=%.2f/255 close=%.2f%% opaqueCPU=%d opaqueGPU=%d", tc.name, meanDiff, closeRatio*100, opaqueCPU, opaqueGPU)
			if opaqueGPU == 0 {
				t.Fatalf("gpu rendered an empty image")
			}
			if meanDiff > 4.0 {
				t.Fatalf("mean pixel difference too large: %.2f/255 (want <= 4.0)", meanDiff)
			}
			if closeRatio < 0.95 {
				t.Fatalf("too many mismatched pixels: %.2f%% close (want >= 95%%)", closeRatio*100)
			}
			// Verify hit regions stay well aligned (especially head region 0).
			for g := 0; g < 5; g++ {
				for k := 0; k < 4; k++ {
					if diff := math.Abs(sceneGPU.regions[g][k] - cpuRegions[g][k]); diff > 0.06 {
						t.Errorf("region[%d][%d] gpu=%.3f cpu=%.3f (diff %.3f > 0.06)", g, k, sceneGPU.regions[g][k], cpuRegions[g][k], diff)
					}
				}
			}
		})
	}
}

func TestNativeD3D11WhiskersStayStableAcrossBreathingFrames(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	gpu, err := newD3D11Renderer()
	if err != nil {
		t.Skipf("hardware D3D11 unavailable: %v", err)
	}
	defer gpu.release()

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
			pad := int(math.Ceil(tc.outline*1.5)) + 2
			var frames []*image.RGBA
			whiskerBox := image.Rectangle{}
			for f := 0; f < 24; f++ {
				now := start.Add(time.Duration(f) * 67 * time.Millisecond)
				scene.Advance(now)
				job := &nativeJob{w: tc.w, h: tc.h, pad: pad, samples: nativeSamples, outline: tc.outline, useGPU: true}
				scene.buildGPUFrame(tc.w, tc.h, &job.gpu)
				for _, st := range job.gpu.strokes {
					for _, pt := range st.Points {
						px := int(pt.X) + pad
						py := int(pt.Y) + pad
						whiskerBox = whiskerBox.Union(image.Rect(px-2, py-2, px+3, py+3))
					}
				}
				if err := gpu.render(job); err != nil {
					t.Fatalf("d3d11 render failed: %v", err)
				}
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
				t.Fatalf("GPU whisker outline alpha flickered on %d pixels inside %v", oscAlpha, whiskerBox)
			}
			// Hardware 4x MSAA uses a rotated sample grid (±6/16, ±2/16) rather than
			// CPU's regular 2x2 grid (±4/16), so a few cheek-neck silhouette pixels
			// inside the combined whisker bounding box step across distinct Y rows
			// during breathing (7 pixels on tuxedo_default, vs 30+ if whiskers flicker).
			if oscLuma > 8 {
				t.Fatalf("GPU whisker luminance flickered on %d pixels inside %v", oscLuma, whiskerBox)
			}
		})
	}
}

func TestNativeD3D11WhiskersOccludedBehindHead(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	gpu, err := newD3D11Renderer()
	if err != nil {
		t.Skipf("hardware D3D11 unavailable: %v", err)
	}
	defer gpu.release()

	start := time.Unix(100, 0)
	settings := DefaultSettings()
	settings.Coat = "tuxedo"
	settings.OutlineWidth = 0
	scene := NewNativeScene(settings, nil, start)
	scene.Advance(start)
	scene.spin = math.Pi
	w, h := 396, 288
	job := &nativeJob{w: w, h: h, pad: 2, samples: nativeSamples, useGPU: true}
	scene.buildGPUFrame(w, h, &job.gpu)
	if err := gpu.render(job); err != nil {
		t.Fatalf("d3d11 render failed: %v", err)
	}
	for _, st := range job.gpu.strokes {
		pt := st.Points[0]
		px := int(pt.X) + 2
		py := int(pt.Y) + 2
		got := job.out.RGBAAt(px, py)
		if got.R > 60 || got.G > 60 || got.B > 60 {
			t.Fatalf("GPU back-facing whisker root leaked through head at (%d,%d): %v", px, py, got)
		}
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
