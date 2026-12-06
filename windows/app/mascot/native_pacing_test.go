package mascot

import (
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestNativeViewInputBurstRespectsFrameBudget(t *testing.T) {
	var view *NativeView
	tt := ui.NewTester(func(c *ui.Context) {
		if view == nil {
			view = NewNativeView(DefaultSettings(), nil, "", c.Now())
		}
		view.View(c)
	}, 132, 96)
	start := view.Frames
	for i := 0; i < 100; i++ {
		tt.Advance(time.Millisecond)
		view.Input(CatInput{Kind: "mouseMoved", NX: float64(i) / 100, NY: .5}, tt.Now())
		tt.Frame()
	}
	if frames := view.Frames - start; frames > 4 || frames < 2 {
		t.Fatalf("100 mouse events in 100 ms drew %d frames; want 2..4", frames)
	}
}

func TestNativeMouseButtonsReleaseIndependently(t *testing.T) {
	start := time.Unix(100, 0)
	scene := NewNativeScene(DefaultSettings(), nil, start)
	scene.Input(CatInput{Kind: "mouseDown", Button: "left"}, start)
	scene.Input(CatInput{Kind: "mouseDown", Button: "right"}, start.Add(time.Millisecond))
	scene.Input(CatInput{Kind: "mouseUp", Button: "left"}, start.Add(2*time.Millisecond))
	if !scene.mouseDown {
		t.Fatal("releasing left mouse also released the held right button")
	}
	scene.Input(CatInput{Kind: "mouseUp", Button: "right"}, start.Add(3*time.Millisecond))
	if scene.mouseDown {
		t.Fatal("both buttons were released but the mouse stayed pressed")
	}
}

// These cases exercise the same scheduled paint path used by both hosts.
// A state-name-only check misses transitions that are still drawing at 6 FPS.
func TestNativeViewWakeAndIdleActionsStaySmooth(t *testing.T) {
	for _, action := range []string{"wake", "lookL", "lookR", "tilt", "ear", "lick", "groom", "loaf", "curl", "stretch", "yawn", "tail"} {
		t.Run(action, func(t *testing.T) {
			var view *NativeView
			tt := ui.NewTester(func(c *ui.Context) {
				if view == nil {
					settings := DefaultSettings()
					settings.Scale, settings.IdleActions = .2, false
					view = NewNativeView(settings, nil, "", c.Now())
				}
				view.View(c)
			}, 132, 96)
			if action == "wake" {
				view.Action("sleep", tt.Now())
				tt.Frame()
				tt.Advance(3 * time.Second)
			}
			view.Action(action, tt.Now())
			tt.Frame()
			start := view.Frames
			tt.Advance(500 * time.Millisecond)
			if frames := view.Frames - start; frames < 10 || frames > 16 {
				t.Errorf("%s drew %d frames in 500 ms; visible motion needs 10..16", action, frames)
			}
			if action != "wake" && view.Scene.act != action {
				t.Errorf("requested action %s disappeared before its duration elapsed", action)
			}
			if action == "wake" && (view.Scene.lid > .1 || math.Abs(view.Scene.nod) > .05) {
				t.Errorf("wake pose still lagged after 500 ms: lid %.3f nod %.3f", view.Scene.lid, view.Scene.nod)
			}
		})
	}
}

func TestNativeSceneLowFrameRateKeepsElapsedTime(t *testing.T) {
	start := time.Unix(100, 0)
	settings := DefaultSettings()
	settings.IdleActions = false
	slow := NewNativeScene(settings, nil, start)
	fast := NewNativeScene(settings, nil, start)
	slow.Action("sleep", start)
	fast.Action("sleep", start)
	for i := 1; i <= 60; i++ {
		fast.Advance(start.Add(time.Duration(i) * time.Second / 60))
	}
	for i := 1; i <= 2; i++ {
		slow.Advance(start.Add(time.Duration(i) * time.Second / 2))
	}
	if math.Abs(slow.phase-fast.phase) > .001 || math.Abs(slow.tailDown-fast.tailDown) > .001 || math.Abs(slow.nod-fast.nod) > .001 {
		t.Fatalf("sleep ran in slow motion at 2 FPS: phase %.3f/%.3f tail %.3f/%.3f nod %.3f/%.3f", slow.phase, fast.phase, slow.tailDown, fast.tailDown, slow.nod, fast.nod)
	}
}

func TestNativeViewRandomIdleActionAndReturnKeepFrameBudget(t *testing.T) {
	var view *NativeView
	tt := ui.NewTester(func(c *ui.Context) {
		if view == nil {
			s := DefaultSettings()
			s.Scale = .2
			view = NewNativeView(s, nil, "", c.Now())
		}
		view.View(c)
	}, 132, 96)
	// The first idle action is due 6..11 s after start, chosen on a 6 FPS frame.
	for i := 0; i < 120 && view.Scene.act == ""; i++ {
		tt.Advance(100 * time.Millisecond)
	}
	if view.Scene.act == "" || !view.Scene.busy {
		t.Fatal("automatically selected idle action did not request smooth frames")
	}
	view.Action("curl", tt.Now())
	tt.Frame()
	tt.Advance(3210 * time.Millisecond)
	before := view.Frames
	tt.Advance(500 * time.Millisecond)
	if count := view.Frames - before; count < 10 || count > 16 {
		t.Fatalf("return from curl drew %d frames in 500 ms", count)
	}
	// Once settled, no action or interaction should keep a 30 FPS loop alive.
	settings := view.Scene.settings
	settings.IdleActions = false
	view.Apply(settings, nil)
	tt.Frame()
	tt.Advance(4 * time.Second)
	view.Scene.blinkAt = view.Scene.now + 10000
	before = view.Frames
	tt.Advance(time.Second)
	if count := view.Frames - before; count > 7 {
		t.Fatalf("settled pose retained high frame rate: %d frames/s", count)
	}
}

func TestNativeSceneWakeDoesNotApplySleepingIntervalToNewPose(t *testing.T) {
	start := time.Unix(100, 0)
	settings := DefaultSettings()
	settings.IdleActions = false
	s := NewNativeScene(settings, nil, start)
	s.Action("sleep", start)
	// Settle at the 2 FPS sleeping rate, then wake just before the next frame.
	for i := 1; i <= 12; i++ {
		s.Advance(start.Add(time.Duration(i) * 500 * time.Millisecond))
	}
	if !s.quiet {
		t.Fatal("settled sleep still requested smooth frames")
	}
	before := s.nod
	now := start.Add(6480 * time.Millisecond)
	s.Action("wake", now)
	s.Advance(now)
	if math.Abs(s.nod-before) > .01 {
		t.Fatalf("waking snapped the head by %.3f before animation time elapsed", s.nod-before)
	}
	s.Advance(now.Add(time.Second / 30))
	if step := math.Abs(s.nod - before); step < .01 || step > .15 {
		t.Fatalf("first 33 ms of waking moved the head by %.3f; want one smooth step", step)
	}
}

func TestNativeViewHiddenReleasesPetting(t *testing.T) {
	start := time.Unix(100, 0)
	view := NewNativeView(DefaultSettings(), nil, "", start)
	view.Scene.Pet(true, 1, start)
	view.SetVisible(false, start.Add(time.Second))
	view.SetVisible(true, start.Add(2*time.Second))
	view.Scene.Advance(start.Add(2 * time.Second))
	if view.Scene.State() == "petting" || view.Scene.pet {
		t.Fatal("hidden view retained an unreleasable petting pose and sound")
	}
}

func TestNativeViewPreviewPointerUsesContentCoordinates(t *testing.T) {
	var view *NativeView
	tt := ui.NewTester(func(c *ui.Context) {
		if view == nil {
			view = NewNativeView(DefaultSettings(), nil, "", c.Now())
			view.Preview = true
		}
		ui.Box(c).Fill().Padding(40).Children(func() { view.View(c) })
	}, 480, 240)
	x, y := view.content.X+view.content.W*.6, view.content.Y+view.content.H*.33
	tt.Move(x, y)
	tt.Frame()
	if math.Abs(view.Scene.px-.2) > .002 || math.Abs(view.Scene.py) > .002 {
		t.Fatalf("preview pointer included panel padding: %.3f, %.3f", view.Scene.px, view.Scene.py)
	}
	px, py := view.Scene.px, view.Scene.py
	tt.Press(x, y)
	tt.Frame()
	if math.Abs(view.Scene.px-px) > .002 || math.Abs(view.Scene.py-py) > .002 {
		t.Fatal("pressing changed gaze coordinates without moving the pointer")
	}
}

func TestNativeViewOutlinePixelsAndReuse(t *testing.T) {
	view := &NativeView{pixels: image.NewNRGBA(image.Rect(0, 0, 5, 5))}
	view.pixels.SetNRGBA(2, 2, color.NRGBA{R: 100, G: 60, B: 20, A: 128})
	view.outline(1.5, 4)
	for _, tc := range []struct {
		x, y int
		want color.RGBA
	}{{6, 6, color.RGBA{109, 89, 66, 191}}, {7, 6, color.RGBA{120, 119, 113, 128}}, {8, 6, color.RGBA{60, 59, 56, 64}}, {8, 8, color.RGBA{30, 29, 28, 32}}, {9, 6, color.RGBA{}}} {
		if got := view.outlined.RGBAAt(tc.x, tc.y); got != tc.want {
			t.Errorf("outline at %d,%d = %v, want %v", tc.x, tc.y, got, tc.want)
		}
	}
	clear(view.pixels.Pix)
	view.outline(1.5, 4)
	for _, value := range view.outlined.Pix {
		if value != 0 {
			t.Fatal("empty frame retained outline pixels from the previous pose")
		}
	}
	view.pixels.SetNRGBA(0, 0, color.NRGBA{R: 100, G: 60, B: 20, A: 128})
	view.outline(0, 0)
	if got := view.outlined.RGBAAt(0, 0); got != (color.RGBA{50, 30, 10, 128}) {
		t.Fatalf("disabled outline changed premultiplied pixels: %v", got)
	}
}

func BenchmarkNativeViewFrame(b *testing.B) {
	for _, tc := range []struct {
		name  string
		scale float64
	}{{"default", .6}, {"maximum", 1.5}} {
		b.Run(tc.name, func(b *testing.B) {
			var view *NativeView
			tt := ui.NewTester(func(c *ui.Context) {
				if view == nil {
					settings := DefaultSettings()
					settings.Scale, settings.IdleActions = tc.scale, false
					view = NewNativeView(settings, nil, "", c.Now())
				}
				view.View(c)
			}, int(660*tc.scale), int(480*tc.scale))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				view.Input(CatInput{Kind: "mouseMoved", NX: .5, NY: .5}, tt.Now())
				tt.Advance(time.Second / 30)
			}
		})
	}
}
