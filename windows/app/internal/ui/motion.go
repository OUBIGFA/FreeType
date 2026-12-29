package ui

import (
	"time"

	n "github.com/egoist/mygo/ui"
)

type floatKey struct{ k any }

func (e Element) AnimateTo(key any, v float32, a Animation) float32 {
	x := *Local(e, floatKey{key}, func() *n.Animated { return n.NewAnimated(v, a) })
	if x.Target() != v {
		x.Animate(v, a)
	}
	if !x.Settled() {
		e.c.AnimationFrame()
	}
	return x.Peek()
}

func (e Element) Jump(key any, v float32) float32 {
	x := *Local(e, floatKey{key}, func() *n.Animated { return n.NewAnimated(v, n.Smooth) })
	x.Jump(v)
	return v
}

func (e Element) Animate(key any, v float32, d time.Duration) float32 {
	if d <= 0 {
		return e.Jump(key, v)
	}
	return e.AnimateTo(key, v, Animation{Duration: d})
}
