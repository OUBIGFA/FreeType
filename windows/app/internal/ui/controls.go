package ui

import (
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

// Clear transient attributes when a retained element no longer sets them.
const (
	flagDisabled uint16 = 1 << iota
	flagDraw
	flagDrawOver
	flagTooltip
	flagLabel
	flagDescription
)

type controls struct {
	frameFlags, prevFlags uint16
	container             bool
	draw, over            func(*Painter, Rect)
	field                 *n.TextInputElement
	area                  *n.TextAreaElement
	textKey               func(TextKey) bool
	list                  *listBinding
	scroll                *ScrollState
	layer                 func(*node)
	place                 n.Placement
}

func Box(c *Context) Element    { return c.add("box", n.Box) }
func Column(c *Context) Element { return c.add("column", n.Column) }
func Row(c *Context) Element    { return c.add("row", n.Row) }

func ButtonBase(c *Context) Element { return c.add("button", n.ButtonBase) }
func Button(c *Context, label string) Element {
	e := c.add("button-label", nil)
	e.text.Set(label)
	e.makeElement = func() n.Element { return n.Button(&e.text) }
	return e
}

func PrimaryButton(c *Context, label string) Element {
	e := c.add("primary", nil)
	e.text.Set(label)
	e.makeElement = func() n.Element { return n.PrimaryButton(&e.text) }
	return e
}

func Text(c *Context, label string) Element {
	e := c.add("text", nil)
	if e.text.Peek() != label {
		e.text.Set(label)
	}
	e.makeElement = func() n.Element { return n.Text(&e.text) }
	return e
}

func Icon(c *Context, svg *SVG) Element {
	e := c.add("icon", nil)
	if e.icon.Peek() != svg {
		e.icon.Set(svg)
	}
	e.makeElement = func() n.Element { return n.Icon(&e.icon) }
	return e
}

func Themed(c *Context, t *Theme) Element {
	e := c.add("theme", nil)
	e.theme = t
	e.themed.Set(t)
	e.makeElement = func() n.Element { return n.Themed(&e.themed) }
	return e
}

func Image(c *Context, src ImageSource) Element {
	e := c.add("image", nil)
	e.picture.Set(src)
	e.makeElement = func() n.Element { return n.Image(&e.picture).Element }
	return e
}

// MyGo captures these inputs at mount time. Preserve the caller's key
// and remount only the affected control when its source or limits change.
func (c *Context) configured(config any) *Context {
	return c.Key(struct{ key, config any }{c.nextKey, config})
}

func Progress(c *Context, v float64) Element {
	e := c.add("progress", nil)
	value := Local(e, "progress", func() *n.Signal[float64] { return n.NewSignal(v) })
	(*value).Set(v)
	e.makeElement = func() n.Element { return n.ProgressBar(*value) }
	return e
}

// Each control owns its signal. In particular, an edit is applied to the
// current draft, not a pointer captured when the field was first mounted.
type binding[T comparable] struct {
	state   *n.Signal[T]
	written T
	target  *T
}

func bind[T comparable](e Element, key string, target *T) *n.Signal[T] {
	b := Local(e, key, func() binding[T] { return binding[T]{state: n.NewSignal(*target), written: *target} })
	b.target = target
	b.read(e)
	if *target != b.written {
		b.state.Set(*target)
		b.written = *target
	}
	e.once(func(x n.Element) {
		n.Watch(b.state.Get, func(v, old T) {
			if v != b.written {
				e.c.request()
			}
		})
	})
	return b.state
}

func (b *binding[T]) read(e Element) {
	if value := b.state.Peek(); value != b.written {
		*b.target, b.written = value, value
		e.changed = true
		e.c.request()
	}
}

func inputField(c *Context, kind string, v *string, makeInput func(*n.Signal[string]) *n.TextInputElement) Element {
	e := c.add(kind, nil)
	sig := bind(e, "value", v)
	e.makeElement = func() n.Element { e.field = makeInput(sig); return e.field.Element }
	return e
}

func areaField(c *Context, kind string, v *string, makeArea func(*n.Signal[string]) *n.TextAreaElement) Element {
	e := c.add(kind, nil)
	sig := bind(e, "value", v)
	e.makeElement = func() n.Element { e.area = makeArea(sig); return e.area.Element }
	return e
}

func TextInput(c *Context, v *string) Element { return inputField(c, "input", v, n.TextInput) }

func TextArea(c *Context, v *string) Element { return areaField(c, "area", v, n.TextArea) }

func SearchField(c *Context, v *string) Element {
	// The native editor reserves both ends for the magnifier and clear button.
	return inputField(c, "search", v, n.SearchField).style(s.PaddingY(0))
}
func (e Element) Changed() bool { return e.changed }
func (e Element) Submitted() bool {
	e.listen(onSubmit, func(x n.Element) {
		f := func() { e.submitted = true; e.c.request() }
		if e.field != nil {
			e.field.OnSubmit(f)
		} else if e.area != nil {
			e.area.OnSubmit(f)
		}
	})
	return e.submitted
}

func (e Element) Placeholder(v string) Element {
	return e.apply(func(x n.Element) {
		if e.field != nil {
			e.field.Placeholder(v)
		} else if e.area != nil {
			e.area.Placeholder(v)
		} else {
			x.Placeholder(v)
		}
	})
}

func (e Element) Password() Element { return e.once(func(x n.Element) { e.field.Password(true) }) }

func (e Element) OnTextKey(f func(TextKey) bool) Element {
	e.textKey = f
	return e.once(func(x n.Element) {
		cb := func(k TextKey) bool { e.c.request(); return e.textKey(k) }
		if e.field != nil {
			e.field.OnTextKey(cb)
		} else {
			e.area.OnTextKey(cb)
		}
	})
}

func Switch(c *Context, value *bool) Element {
	e := c.add("switch", nil)
	sig := bind(e, "value", value)
	e.makeElement = func() n.Element { return n.Switch(sig, "") }
	return e
}

func Checkbox(c *Context, value *bool, label string) Element {
	e := c.add("checkbox:"+label, nil)
	sig := bind(e, "value", value)
	e.makeElement = func() n.Element { return n.Checkbox(sig, label) }
	return e
}

func NumberInput(c *Context, v *float64, lo, hi, step float64) Element {
	e := c.configured([3]float64{lo, hi, step}).add("number", nil)
	sig := bind(e, "value", v)
	e.makeElement = func() n.Element {
		field := n.NumberInput(sig, lo, hi, step)
		e.field = field.Input()
		return field.Element
	}
	return e
}

func Slider(c *Context, v *float64, lo, hi float64) Element {
	e := c.configured([2]float64{lo, hi}).add("slider", nil)
	sig := bind(e, "value", v)
	e.makeElement = func() n.Element { return n.Slider(sig, lo, hi) }
	return e
}

func Segmented(c *Context, v *int, labels ...string) Element {
	p := SegmentedBase(c, v, len(labels))
	t := c.Theme()
	inset := t.Space(0.5)
	p.Track.Row().Padding(inset).Gap(inset).Radius(t.Radius).Border(1, t.Border).Background(t.Surface).AlignItems(Stretch).Children(func() {
		for i, label := range labels {
			seg := p.Segment(i).Padding(t.Space(1), t.Space(3)).Center().Radius(t.Radius - inset)
			if i == *v {
				seg.Background(t.Background)
				if t.Dark {
					seg.Background(t.SurfacePressed)
				}
			} else if seg.Pressed() {
				seg.Background(t.SurfacePressed)
			} else if seg.Hovered() {
				seg.Background(t.SurfaceHover)
			}
			seg.Children(func() { Text(c, label).SingleLine() })
		}
	})
	return p.Track
}

type SegmentedParts struct {
	Track Element
	parts *n.SegmentedParts
}

func SegmentedBase(c *Context, v *int, count int) SegmentedParts {
	e := c.add("segments", nil)
	sig := bind(e, "value", v)
	p := Local(e, "segments", func() SegmentedParts { return SegmentedParts{Track: e} })
	e.makeElement = func() n.Element { p.parts = n.SegmentedBase(sig); return p.parts.Group }
	return *p
}

func (p SegmentedParts) Segment(i int) Element {
	ptr := p.Track.locals["segments"].(*SegmentedParts)
	return p.Track.c.add("segment", func() n.Element { return ptr.parts.Segment() })
}

func (e Element) Tooltip(text string) Element {
	e.frameFlags |= flagTooltip
	value := Local(e, "tooltip", func() *n.Signal[string] { return n.NewSignal(text) })
	(*value).Set(text)
	if e.prevFlags&flagTooltip == 0 {
		e.apply(func(x n.Element) { x.Tooltip(*value) })
	}
	return e
}

func (e Element) Highlighted() bool {
	focus := e.Focused()
	if focus {
		e.ScrollIntoView()
	}
	return focus || e.Hovered()
}

func Scroll(c *Context) Element { return c.add("scroll", n.ScrollView).Shrink(1) }
func ScrollHorizontal(c *Context) Element {
	return c.add("scroll-x", n.ScrollView).style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX))
}

type ScrollState struct {
	X, Y, MaxX, MaxY float32
	state            *n.ScrollState
	x, y             float32
}

func (v *ScrollState) native() *n.ScrollState {
	if v.state == nil {
		v.state = n.NewScrollState()
	}
	return v.state
}

func (e Element) TrackScroll(v *ScrollState) Element {
	state := v.native()
	if e.scroll != v {
		e.scroll = v
		e.apply(func(x n.Element) {
			restore := v.X != 0 || v.Y != 0
			x.TrackScroll(state)
			n.Effect(func() {
				x, y := state.X(), state.Y()
				mx, my := state.MaxX(), state.MaxY()
				if v.state != state || e.scroll != v {
					return
				}
				if !e.el.Valid() || e.el.LayoutBounds().H <= 0 || e.el.LayoutBounds().W <= 0 {
					return
				}
				if restore {
					restore = false
					if x != v.X || y != v.Y {
						state.ScrollTo(v.X, v.Y)
						e.c.request()
						return
					}
				}
				if v.X == v.x {
					v.X = x
				}
				if v.Y == v.y {
					v.Y = y
				}
				if v.x != x || v.y != y || v.MaxX != mx || v.MaxY != my {
					e.c.request()
				}
				v.x, v.y, v.MaxX, v.MaxY = x, y, mx, my
			})
		})
	}
	if v.X != v.x || v.Y != v.y {
		v.x, v.y = v.X, v.Y
		state.ScrollTo(v.X, v.Y)
	}
	return e
}
