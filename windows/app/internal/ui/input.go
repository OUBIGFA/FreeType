package ui

import (
	n "github.com/egoist/mygo/ui"
)

type InputEvent = n.InputEvent

const InputKeyDown = n.InputKeyDown

const (
	onClick uint64 = 1 << iota
	onHover
	onPress
	onMove
	onKey
	onFocus
	onSubmit
)

type input struct {
	hover, pressed, wantsFocus bool
	events
	flags     uint64
	shortcuts map[chord]*shortcutBinding
	handler   func(InputEvent) bool
}

type events struct{ click, submitted, changed, dismissed bool }

func (w *node) resetEvents() {
	w.events = events{}
	for _, binding := range w.shortcuts {
		if binding.fired {
			w.c.request()
			binding.fired = false
		}
		if binding.enabled != nil {
			binding.enabled.Set(binding.frame == w.c.generation)
		}
	}
}

func (e Element) listen(flag uint64, bind func(n.Element)) {
	if e.flags&flag == 0 {
		e.flags |= flag
		e.apply(bind)
	}
}

func (e Element) Clicked() bool {
	e.listen(onClick, func(x n.Element) {
		if e.field != nil || e.area != nil {
			x.OnPointer(func(p n.PointerEvent) {
				if p.Button != 0 {
					return
				}
				if p.Kind == n.PointerRelease {
					if r := x.LayoutBounds(); p.X >= 0 && p.Y >= 0 && p.X < r.W && p.Y < r.H {
						e.click = true
						e.c.request()
					}
				}
			})
		} else {
			x.OnClick(func() { e.click = true; e.c.request() })
		}
	})
	return e.click
}

func (e Element) Hovered() bool {
	e.listen(onHover, func(x n.Element) { x.OnHover(func(on bool) { e.hover = on; e.c.request() }) })
	return e.hover
}

func (e Element) Pressed() bool {
	e.listen(onPress, func(x n.Element) { x.OnPress(func(on bool) { e.pressed = on; e.c.request() }) })
	return e.pressed
}

func (e Element) PointerPosition() (float32, float32, bool) {
	if e.node == e.c.root {
		return e.c.pointer.X, e.c.pointer.Y, e.c.inside
	}
	e.Hovered()
	e.listen(onMove, func(el n.Element) { el.OnPointerMove(func(x, y float32) { e.c.movePointer(el.LocalToWindow(x, y)) }) })
	x, y, ok := e.el.WindowToLocal(e.c.pointer.X, e.c.pointer.Y)
	r := e.LayoutBounds()
	return x, y, ok && e.c.inside && x >= 0 && y >= 0 && x < r.W && y < r.H
}

// The shortcut recorder only handles key presses. Let mygo handle text and pointer input.
func (e Element) HandleInput(f func(InputEvent) bool) Element {
	e.handler = f
	e.listen(onKey, func(x n.Element) {
		x.OnKey(func(k n.KeyEvent) bool {
			e.c.request()
			return e.handler(InputEvent{Kind: InputKeyDown, Key: k.Key, Code: k.Code, Mods: k.Mods, Repeat: k.Repeat})
		})
	})
	return e
}

// Only shortcuts registered by the current view may consume a key.
type shortcutBinding struct {
	frame   uint64
	fired   bool
	enabled *n.Signal[bool]
}

func (e Element) Shortcut(m Modifiers, k Key) bool {
	if e.shortcuts == nil {
		e.shortcuts = map[chord]*shortcutBinding{}
	}
	key := chord{m, k}
	b := e.shortcuts[key]
	if b == nil {
		b = &shortcutBinding{}
		e.shortcuts[key] = b
		e.apply(func(x n.Element) {
			fn := func() { b.fired = true; e.c.request() }
			if e.node == e.c.root {
				b.enabled = n.NewSignal(true)
				n.Watch(b.enabled.Get, func(on, _ bool) {
					if !on {
						return
					}
					x.Children(func() { n.Shortcut(m, k, fn) })
				})
				return
			}
			// As in MyGo's OnShortcut, leave character keys to a nested
			// text field. A function or navigation key can still bubble up.
			typing := m & ^n.Shift == 0 || n.Cmd == n.Super && m & ^n.Shift == n.Alt
			typing = typing && (k == n.KeyUnknown || k == n.KeySpace || k >= n.KeyMinus && k <= n.KeyBackquote ||
				k >= n.Key0 && k <= n.Key9 || k >= n.KeyA && k <= n.KeyZ)
			x.OnKey(func(ev n.KeyEvent) bool {
				if ev.Key != k || ev.Mods != m || b.frame != e.c.generation {
					return false
				}
				if typing && !x.Focused() && e.c.FocusTakesText() {
					return false
				}
				fn()
				return true
			})
		})
	}
	b.frame = e.c.generation
	return b.fired
}

func (e Element) focusEvents() {
	e.listen(onFocus, func(x n.Element) { x.OnFocus(func(bool) { e.c.request() }) })
}

func (e Element) Focused() bool {
	if e.node == nil {
		return false
	}
	e.focusEvents()
	return e.wantsFocus || e.el.Focused()
}

func (e Element) FocusWithin() bool {
	if e.node == nil {
		return false
	}
	e.focusEvents()
	return e.el.FocusWithin()
}

func (e Element) Focus(opts ...FocusOptions) Element {
	e.wantsFocus = true
	return e.apply(func(x n.Element) {
		e.wantsFocus = false
		if !x.Focused() {
			x.Focus(opts...)
		}
	})
}

func (e Element) AutoFocus(opts ...FocusOptions) Element {
	return e.once(func(x n.Element) { x.AutoFocus(opts...) })
}

func (e Element) Bounds() Rect {
	if e.node == nil {
		return Rect{}
	}
	return e.el.Bounds()
}

func (e Element) LayoutBounds() Rect {
	if e.node == nil {
		return Rect{}
	}
	return e.el.LayoutBounds()
}

func (e Element) Truncated() bool {
	if !e.el.Valid() {
		return false
	}
	if e.id.kind == "text" || e.id.kind == "rich" || e.id.kind == "paragraph" || len(e.children) == 0 {
		return e.el.Truncated().Peek()
	}
	for _, ch := range e.children {
		if (Element{ch}).Truncated() {
			return true
		}
	}
	return false
}

func (e Element) Dismissed() bool { return e.dismissed }
func (e Element) ScrollIntoView(o ...ScrollIntoViewOptions) Element {
	var v ScrollIntoViewOptions
	if len(o) > 0 {
		v = o[0]
	}
	return e.apply(func(x n.Element) {
		x.ScrollIntoView(v)
		if !e.c.running {
			e.c.request()
		}
	})
}
