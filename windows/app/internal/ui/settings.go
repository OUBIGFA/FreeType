package ui

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
)

type CheckState = n.CheckState

const (
	CheckOff          = n.CheckOff
	CheckOn           = n.CheckOn
	CheckMixed        = n.CheckMixed
	CodeNumpadDivide  = n.CodeNumpadDivide
	CodeNumpadDecimal = n.CodeNumpadDecimal
)

var DecodeImage = n.DecodeImage

// Update applies an asynchronous result and wakes just the affected window.
func Update(win *mygo.Window, fn func()) {
	win.Update(func() {
		// A posted update may run after the window has detached its content.
		if win.IsDestroyed() {
			return
		}
		if fn != nil {
			fn()
		}
		refresh()
	})
}

// Invalidate repaints state changed outside mygo event handlers.
func Invalidate(win *mygo.Window) { Update(win, nil) }

func (c *Context) ToastAction(message, label string, action func()) {
	c.Context.ToastAction(message, label, func() {
		action()
		c.request()
	})
}

func Textf(c *Context, format string, args ...any) Element {
	return Text(c, fmt.Sprintf(format, args...))
}

func (e Element) Sticky() Element        { return e.style(s.Position(s.Sticky)) }
func (e Element) GapX(v float32) Element { return e.style(s.GapX(v)) }
func (e Element) GapY(v float32) Element { return e.style(s.GapY(v)) }
func (e Element) Shadow(x, y, blur, spread float32, color Color) Element {
	return e.style(s.Shadow(s.BoxShadow{X: x, Y: y, Blur: blur, Spread: spread, Color: color}))
}

func (e Element) Dividers(width float32, color Color) Element {
	return e.apply(func(x n.Element) { x.Dividers(s.Rule{Width: width, Color: color}) })
}

func (e Element) KeyShortcuts(m Modifiers, k Key) Element {
	return e.once(func(x n.Element) { x.KeyShortcuts(m, k) })
}

func (e Element) OnSubmit(fn func()) Element {
	if e.Submitted() {
		fn()
	}
	return e
}

func (e Element) OnShortcut(m Modifiers, k Key, fn func()) Element {
	if e.Shortcut(m, k) {
		fn()
	}
	return e
}

func (c *Context) OnWindowShortcut(m Modifiers, k Key, fn func()) {
	if c.Root().Shortcut(m, k) {
		fn()
	}
}

func (h Handle) SelectAll(c *Context) {
	if h.elem.Valid() && h.elem.field != nil {
		h.elem.field.Focus()
		h.elem.field.SetTextSelection(0, int(^uint(0)>>1))
	}
}

func ColorWell(c *Context, v *Color) Element {
	e := c.add("well", nil)
	sig := bind(e, "value", v)
	e.makeElement = func() n.Element { return n.ColorWell(sig) }
	return e
}

func CheckboxState(c *Context, v *CheckState, label string) Element {
	e := c.add("check-state:"+label, nil)
	sig := bind(e, "value", v)
	e.makeElement = func() n.Element { return n.CheckboxState(sig, label) }
	return e
}

func Combobox(c *Context, v *string, options []string) Element {
	e := c.add("combo", nil)
	sig := bind(e, "value", v)
	items := Local(e, "items", func() *n.Signal[[]string] { return n.NewSignalFunc(options, slices.Equal[[]string]) })
	(*items).Set(options)
	e.makeElement = func() n.Element { e.field = n.Combobox(sig, *items); return e.field.Element }
	return e
}

func Field(c *Context, label string, fn func()) Element {
	e := c.add("field:"+label, nil)
	e.Children(fn)
	e.layer = func(w *node) {
		// Native Field captions use a fixed 12 DIP. Keep their accessibility
		// relations while scaling the text with the rest of the form.
		size := s.FontSize(func() float32 { return c.Context.Theme().Rem(13.0 / 14) })
		var description, problem n.Element
		msg, _ := w.locals["error"].(**n.Signal[string])
		field := n.Field(label, func() {
			w.mountRows()
			if w.frameFlags&flagDescription != 0 {
				description = n.Text(&w.description).Style(size, s.TextColor(s.Palette.TextMuted)).
					Hidden(func() bool { return w.description.Get() == "" })
			}
			if msg != nil {
				problem = n.Text(*msg).Style(size, s.TextColor(s.Palette.Danger)).
					Hidden(func() bool { return (*msg).Get() == "" })
			}
		})
		w.el = field.Element
		if description.Valid() {
			field.DescribedBy(description)
		}
		if problem.Valid() {
			field.ErrorMessage(problem).Invalid(func() bool { return (*msg).Get() != "" })
		}
		w.bind()
	}
	return e
}

func Modal(c *Context, open *bool, fn func()) Element {
	return popup(c, Element{}, open, fn)
}

func Popover(c *Context, anchor Element, open *bool, fn func()) Element {
	return popup(c, anchor, open, fn)
}

func popup(c *Context, anchor Element, open *bool, fn func()) Element {
	e := c.Key(open).add("dialog", nil)
	sig := bind(e, "open", open)
	e.dismissed = e.changed && !*open
	if *open {
		e.Children(fn)
	}
	e.layer = func(w *node) {
		mount := func(panel n.Element) { w.el = panel; w.bind() }
		if anchor.node == nil {
			n.Dialog(sig, mount)
		} else {
			n.Popover(anchor.el, sig, mount)
		}
	}
	return e
}

func ChartRect(c *Context, x, y chart.Span) Element {
	return Box(c).style(chart.RectStyle(x, y))
}

func (e Element) Error(message string) Element {
	value := Local(e, "error", func() *n.Signal[string] { return n.NewSignal(message) })
	(*value).Set(message)
	return e
}
