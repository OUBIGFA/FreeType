package mascot

import (
	"github.com/egoist/mygo/ui"
	"testing"
	"time"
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
