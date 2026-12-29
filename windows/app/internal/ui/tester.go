package ui

import (
	"time"

	n "github.com/egoist/mygo/ui"
)

type Tester struct {
	*n.Tester
	c         *Context
	last      Point
	clicks    int
	lastPress time.Time
	now       time.Time
}

func NewTester(view func(*Context), w, h int) *Tester {
	return NewTesterWith(view, w, h, TesterOptions{})
}

func NewTesterWith(view func(*Context), w, h int, o TesterOptions) *Tester {
	t := &Tester{now: o.Now}
	if t.now.IsZero() {
		t.now = time.Unix(1_000_000, 0)
	}
	t.Tester = n.NewTesterWith(func() { t.c = mount(view); windows.Delete(t.c.Context); t.c.clock = t.Now }, float32(w), float32(h), o)
	return t
}

// Keep application timers independent of the native test driver's 16 ms
// per input. Explicit Advance moves the application clock and the animations.
func (t *Tester) Now() time.Time { return t.now }
func (t *Tester) settle() {
	for i := 0; i < 4 && t.c.loop.Running() && (t.c.dirty || !t.c.again); i++ {
		t.Tester.Frame()
	}
	if !t.c.loop.Running() && t.FrameRequested() {
		t.Tester.Frame()
	}
}

func (t *Tester) Click(s string) error {
	err := t.Tester.Click(s)
	t.settle()
	return err
}

func (t *Tester) Key(m Modifiers, k Key) { t.Tester.Key(m, k); t.settle() }

func (t *Tester) Type(s string)   { t.Tester.Type(s); t.settle() }
func (t *Tester) SetDark(on bool) { t.c.request(); t.Tester.SetDark(on); t.settle() }

func (t *Tester) Frame() { t.c.request(); t.Tester.Frame(); t.settle() }
func (t *Tester) Advance(d time.Duration) {
	end := t.now.Add(max(0, d))
	for t.now.Before(end) {
		step := end.Sub(t.now)
		if a := t.c.after; a > 0 && a < step {
			step = a
		}
		if delay, scheduled := t.NextTimer(); scheduled {
			step = min(step, max(time.Millisecond, delay))
		}
		if t.c.loop.Running() || t.FrameRequested() {
			step = min(step, 16*time.Millisecond)
		}
		t.now = t.now.Add(step)
		if t.c.after > 0 {
			t.c.request()
		}
		t.Tester.Advance(max(0, step-16*time.Millisecond))
	}
	t.settle()
}

func (t *Tester) SetSize(w, h int) { t.c.request(); t.Resize(float32(w), float32(h)); t.settle() }

func (t *Tester) FramePending() bool {
	_, scheduled := t.NextTimer()
	return t.FrameRequested() || scheduled
}

func (t *Tester) Move(x, y float32)    { t.MoveTo(Point{X: x, Y: y}); t.settle() }
func (t *Tester) Press(x, y float32)   { t.PressButton(0, x, y) }
func (t *Tester) Release(x, y float32) { t.Tester.Release(Point{X: x, Y: y}); t.settle() }
func (t *Tester) PressButton(b int, x, y float32) {
	p := Point{X: x, Y: y}
	if b == 0 && t.last == p && t.Now().Sub(t.lastPress) < 500*time.Millisecond {
		t.clicks = t.clicks%3 + 1
	} else {
		t.clicks = 1
	}
	t.last = p
	t.lastPress = t.Now()
	t.Tester.PressButton(p, b, t.clicks)
}

func (t *Tester) ClickAt(x, y float32) {
	if t.last == (Point{X: x, Y: y}) && t.Now().Sub(t.lastPress) < 500*time.Millisecond {
		t.Press(x, y)
		t.Release(x, y)
		return
	}
	t.last, t.lastPress, t.clicks = Point{X: x, Y: y}, t.Now(), 1
	t.Tester.ClickAt(t.last)
	t.settle()
}

func (t *Tester) Scroll(x, y, dx, dy float32) { t.Tester.Scroll(Point{X: x, Y: y}, dx, dy); t.settle() }
func (t *Tester) Wheel(x, y, dx, dy float32) {
	t.SendScroll(Point{X: x, Y: y}, n.ScrollEvent{DX: dx, DY: dy})
	t.settle()
}

func (t *Tester) SetPreferences(p Preferences) { t.c.request(); t.Tester.SetPreferences(p); t.settle() }
