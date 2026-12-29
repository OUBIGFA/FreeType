package ui

import (
	n "github.com/egoist/mygo/ui"
)

type SelectParts[T comparable] struct {
	Trigger Element
	native  *n.SelectParts[T]
	options func(Element)
}

func SelectBase[T comparable](c *Context, v *T) *SelectParts[T] {
	e := c.add("select", nil)
	sig := bind(e, "value", v)
	parts := Local(e, "select", func() SelectParts[T] { return SelectParts[T]{Trigger: e} })
	e.makeElement = func() n.Element {
		parts.native = n.SelectBase(sig)
		n.Watch(parts.native.Open, func(_, _ bool) { c.request() })
		return parts.native.Trigger
	}
	return parts
}

func (p *SelectParts[T]) Item(v T) Element {
	return p.Trigger.c.Key(v).add("option", func() n.Element { return p.native.Item(v) })
}

// A picker needs its options during the native open callback, before
// MyGo looks up the selected item and moves keyboard focus to it.
func (w *node) openPanel(panel n.Element, fn func(Element)) {
	if len(w.children) == 0 {
		w.begin()
		el := Element{w}
		el.Children(func() { fn(el) })
		w.finish()
	}
	w.el = panel
	w.bind()
}

func (p *SelectParts[T]) Popup(fn func(Element)) Element {
	p.options = fn
	e := p.Trigger.c.add("options", nil)
	e.place.Offset = 6
	e.container = true
	e.layer = func(w *node) { p.native.Popup(func(panel n.Element) { w.openPanel(panel, p.options) }, w.place) }
	if p.native != nil && p.native.Open() {
		e.Children(func() { fn(e) })
	}
	return e
}
