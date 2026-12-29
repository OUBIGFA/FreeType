package mascot

import (
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/oubigfa/freetype/windows/app/internal/ui"
)

// testView mounts a view in a Tester. It waits for each frame, so frame
// counts follow the Tester's clock; the worker's own timing is covered by
// TestNativeViewWorkerDrawsOffTheCallingThread and the real-window tests.
func testView(width, height int, settings func(*Settings)) (*ui.Tester, *NativeView) {
	var view *NativeView
	tt := ui.NewTester(func(c *ui.Context) {
		if view == nil {
			s := DefaultSettings()
			if settings != nil {
				settings(&s)
			}
			view = NewNativeView(s, nil, "", c.Now())
			view.inline = true
		}
		view.View(c)
	}, width, height)
	return tt, view
}

func TestNativeViewInputBurstRespectsFrameBudget(t *testing.T) {
	tt, view := testView(132, 96, nil)
	start := view.Frames
	for i := 0; i < 100; i++ {
		tt.Advance(time.Millisecond)
		view.Input(CatInput{Kind: "mouseMoved", NX: float64(i) / 100, NY: .5}, tt.Now())
		tt.Frame()
	}
	if frames := view.Frames - start; frames > 8 || frames < 5 {
		t.Fatalf("100 mouse events in 100 ms drew %d frames; want 5..8 at 60 FPS", frames)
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
// A state-name-only check misses transitions that still draw quiet keyframes.
func TestNativeViewWakeAndIdleActionsStaySmooth(t *testing.T) {
	for _, action := range []string{"wake", "lookL", "lookR", "tilt", "ear", "lick", "groom", "loaf", "curl", "stretch", "yawn", "tail"} {
		t.Run(action, func(t *testing.T) {
			tt, view := testView(132, 96, func(s *Settings) { s.Scale, s.IdleActions = .2, false })
			if action == "wake" {
				view.Action("sleep", tt.Now())
				tt.Frame()
				tt.Advance(3 * time.Second)
			}
			view.Action(action, tt.Now())
			tt.Frame()
			start := view.Frames
			tt.Advance(500 * time.Millisecond)
			if frames := view.Frames - start; frames < 27 || frames > 32 {
				t.Errorf("%s drew %d frames in 500 ms; busy motion needs 27..32 at 60 FPS", action, frames)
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
	tt, view := testView(132, 96, func(s *Settings) { s.Scale = .2 })
	// The first idle action is due 6..11 s after start, chosen on a quiet keyframe.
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
	if count := view.Frames - before; count < 27 || count > 32 {
		t.Fatalf("return from curl drew %d frames in 500 ms", count)
	}
	// Once settled, no action or interaction should keep a 60 FPS loop alive.
	settings := view.Scene.settings
	settings.IdleActions = false
	view.Apply(settings, nil)
	tt.Frame()
	tt.Advance(4 * time.Second)
	view.Scene.blinkAt = view.Scene.now + 10000
	before = view.Frames
	tt.Advance(time.Second)
	if count := view.Frames - before; count < 13 || count > 16 {
		t.Fatalf("settled pose drew %d frames/s; want 15", count)
	}
}

func TestNativeSceneWakeDoesNotApplySleepingIntervalToNewPose(t *testing.T) {
	start := time.Unix(100, 0)
	settings := DefaultSettings()
	settings.IdleActions = false
	s := NewNativeScene(settings, nil, start)
	s.Action("sleep", start)
	// Settle at a slow sleeping rate, then wake just before the next frame.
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
			view.Preview, view.inline = true, true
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

// The border dilates the model's coverage by a disc: it reaches exactly its
// width along the axes, rounds diagonals and keeps anti-aliased coverage
// instead of cutting a square around corners.
func TestNativeOutlineIsRoundAndAntialiased(t *testing.T) {
	var r nativeRenderer
	render := func(radius float64, alpha uint8, out *image.RGBA) *nativeJob {
		picture := image.NewNRGBA(image.Rect(0, 0, 9, 9))
		if alpha > 0 {
			picture.SetNRGBA(4, 4, color.NRGBA{R: 100, G: 60, B: 20, A: alpha})
		}
		job := &nativeJob{picture: picture, w: 9, h: 9, pad: 4, samples: 1, outline: radius, out: out}
		r.render(job)
		return job
	}
	coverage := func(job *nativeJob, dx, dy int) uint8 { return job.out.RGBAAt(8+dx, 8+dy).A }
	job := render(3, 255, nil)
	if coverage(job, 3, 0) != 255 || coverage(job, 0, -3) != 255 || coverage(job, 4, 0) != 0 {
		t.Fatalf("a 3 px border must reach exactly 3 px along the axes: %d %d %d", coverage(job, 3, 0), coverage(job, 0, -3), coverage(job, 4, 0))
	}
	if coverage(job, 2, 2) != 255 || coverage(job, 3, 3) != 0 {
		t.Fatalf("border corners must be round: (2,2)=%d (3,3)=%d", coverage(job, 2, 2), coverage(job, 3, 3))
	}
	if got := job.out.RGBAAt(8, 8); got != (color.RGBA{100, 60, 20, 255}) {
		t.Fatalf("the model must cover its border: %v", got)
	}
	if got := job.out.RGBAAt(9, 8); got != (color.RGBA{241, 238, 226, 255}) {
		t.Fatalf("border colour = %v", got)
	}
	if a := coverage(render(2.5, 255, nil), 3, 0); a < 120 || a > 135 {
		t.Fatalf("half a pixel of border must cover half a pixel: %d", a)
	}
	if a := coverage(render(2, 128, nil), 2, 0); a != 128 {
		t.Fatalf("the border must keep the model's partial coverage: %d", a)
	}
	empty := render(3, 0, job.out)
	for _, value := range empty.out.Pix {
		if value != 0 {
			t.Fatal("an empty frame kept pixels of the previous one")
		}
	}
	if got := render(0, 128, nil).out.RGBAAt(8, 8); got != (color.RGBA{50, 30, 10, 128}) {
		t.Fatalf("disabled outline changed premultiplied pixels: %v", got)
	}
	// Each row takes the border of every dot within reach, also where its
	// own coverage, or that of the dot's row, ends far from the other dot.
	picture := image.NewNRGBA(image.Rect(0, 0, 16, 9))
	picture.SetNRGBA(2, 2, color.NRGBA{A: 255})
	picture.SetNRGBA(13, 6, color.NRGBA{A: 255})
	two := &nativeJob{picture: picture, w: 16, h: 9, pad: 4, samples: 1, outline: 3}
	r.render(two)
	for _, tc := range []struct {
		x, y int
		want uint8
	}{{2, 5, 255}, {5, 2, 255}, {13, 3, 255}, {10, 6, 255}, {13, 2, 0}, {6, 2, 0}, {9, 6, 0}} {
		if got := two.out.RGBAAt(4+tc.x, 4+tc.y).A; got != tc.want {
			t.Errorf("border of two dots at (%d,%d) = %d, want %d", tc.x, tc.y, got, tc.want)
		}
	}
}

// Thin slices of a disc share their edges: span clipping must leave no
// pixel centre inside the disc uncovered and cover none outside it.
func TestNativeRasterThinSlicesStayWatertight(t *testing.T) {
	const slices, radius = 97, 40.0
	cx, cy := float32(50.37), float32(49.81)
	white := color.NRGBA{255, 255, 255, 255}
	var fan []nativeTriangle
	corner := func(i int) nativeVertex {
		a := 2 * math.Pi * float64(i) / slices
		return nativeVertex{X: cx + float32(radius*math.Cos(a)), Y: cy + float32(radius*math.Sin(a)), Z: 1}
	}
	for i := 0; i < slices; i++ {
		fan = append(fan, nativeTriangle{V: [3]nativeVertex{{X: cx, Y: cy, Z: 1}, corner(i), corner(i + 1)}, Color: white})
	}
	frame := rasterNative(image.Pt(100, 100), fan, nil)
	// The polygon's edges lie within radius*(1-cos(π/slices)) of the circle.
	inner, outer := radius*math.Cos(math.Pi/slices)-.01, radius+.01
	for y := 0; y < 100; y++ {
		for x := 0; x < 100; x++ {
			d := math.Hypot(float64(float32(x)+.5-cx), float64(float32(y)+.5-cy))
			covered := frame.NRGBAAt(x, y).A != 0
			if d < inner && !covered || d > outer && covered {
				t.Fatalf("pixel (%d,%d) at %.2f px from the centre: covered %v", x, y, d, covered)
			}
		}
	}
}

// Edges average 2×2 samples: a half-covered pixel is half transparent, so
// silhouettes are smooth and sub-pixel motion changes coverage gradually.
func TestNativeResolveAntialiasesEdges(t *testing.T) {
	white := color.NRGBA{255, 255, 255, 255}
	edgeAt := func(x float32) uint8 {
		var r nativeRenderer
		// Two triangles cover the samples left of x in a 4×4 sample frame.
		quad := []nativeTriangle{
			{V: [3]nativeVertex{{X: 0, Y: 0, Z: 1}, {X: x, Y: 0, Z: 1}, {X: 0, Y: 4, Z: 1}}, Color: white},
			{V: [3]nativeVertex{{X: x, Y: 0, Z: 1}, {X: x, Y: 4, Z: 1}, {X: 0, Y: 4, Z: 1}}, Color: white},
		}
		job := &nativeJob{triangles: quad, w: 2, h: 2, samples: 2}
		r.render(job)
		if got := job.out.RGBAAt(0, 0); got != (color.RGBA{255, 255, 255, 255}) {
			t.Fatalf("covered pixel = %v", got)
		}
		return job.out.RGBAAt(1, 0).A
	}
	if a := edgeAt(3); a != 128 {
		t.Fatalf("a pixel with half of its samples covered has alpha %d", a)
	}
	if edgeAt(2) != 0 || edgeAt(4) != 255 {
		t.Fatal("edge coverage must follow the edge position")
	}
}

// Breathing and sleep draw at the upstream 15 and 12 FPS; busy motion at 60.
func TestNativeViewKeyframeRates(t *testing.T) {
	for _, tc := range []struct {
		name     string
		action   string
		min, max uint64
	}{{"idle", "", 14, 16}, {"sleeping", "sleep", 11, 13}, {"typing", "typing", 57, 61}} {
		t.Run(tc.name, func(t *testing.T) {
			tt, view := testView(132, 96, func(s *Settings) { s.Scale, s.IdleActions = .2, false })
			tt.Advance(4 * time.Second)
			if tc.action != "" {
				// Lying down takes about three seconds to settle.
				view.Action(tc.action, tt.Now())
				tt.Frame()
				tt.Advance(3 * time.Second)
			}
			if tc.action == "typing" {
				view.Action("typing", tt.Now())
				tt.Frame()
			}
			view.Scene.blinkAt = view.Scene.now + 1e6
			tt.Advance(100 * time.Millisecond)
			before := view.Frames
			tt.Advance(time.Second)
			if count := view.Frames - before; count < tc.min || count > tc.max {
				t.Fatalf("%s drew %d frames in a second; want %d..%d", tc.name, count, tc.min, tc.max)
			}
			if !tt.FramePending() {
				t.Fatal("a shown view must keep painting its motion")
			}
		})
	}
}

// The worker draws while the UI thread keeps painting; a paint waits only
// for the first frame and for changes.
func TestNativeViewWorkerDrawsOffTheCallingThread(t *testing.T) {
	var view *NativeView
	tt := ui.NewTester(func(c *ui.Context) {
		if view == nil {
			s := DefaultSettings()
			s.Scale, s.IdleActions = .2, false
			view = NewNativeView(s, nil, "", c.Now())
		}
		view.View(c)
	}, 132, 96)
	if view.Frames != 1 || view.job != nil {
		t.Fatalf("the first frame must show at once: frames %d, in flight %v", view.Frames, view.job != nil)
	}
	view.Action("typing", tt.Now())
	tt.Advance(time.Second / 60)
	if view.job == nil && view.Frames < 2 {
		t.Fatal("a busy frame did not go to the worker")
	}
	deadline := time.Now().Add(time.Minute)
	for view.Frames < 6 && time.Now().Before(deadline) {
		tt.Advance(time.Second / 60)
		time.Sleep(time.Millisecond)
	}
	if view.Frames < 6 {
		t.Fatal("worker frames never reached the view")
	}
	view.SetVisible(false, tt.Now())
	if view.worker != nil || view.job != nil || view.spare != nil {
		t.Fatal("a hidden view kept its worker or buffers")
	}
	view.Destroy()
}

func BenchmarkNativeViewFrame(b *testing.B) {
	for _, tc := range []struct {
		name  string
		scale float64
	}{{"default", .6}, {"maximum", 1.5}} {
		b.Run(tc.name, func(b *testing.B) {
			tt, view := testView(int(660*tc.scale), int(480*tc.scale), func(s *Settings) { s.Scale, s.IdleActions = tc.scale, false })
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				view.Input(CatInput{Kind: "mouseMoved", NX: .5, NY: .5}, tt.Now())
				tt.Advance(time.Second / busyFrameRate)
			}
		})
	}
}
