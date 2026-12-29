package ui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

func (e Element) style(a ...s.Attr) Element { e.attrs = append(e.attrs, a...); return e }
func length(v float32) s.Length {
	if v == Auto {
		return s.Auto
	}
	return s.Px(v)
}

func (e Element) AlignItems(a Align) Element { return e.style(s.Align(a)) }
func (e Element) AlignSelf(a Align) Element  { return e.style(s.AlignSelf(a)) }

func (e Element) Background(c Color) Element { return e.style(s.Background(c)) }
func (e Element) Basis(v float32) Element    { return e.style(s.Basis(length(v))) }

func (e Element) Border(width float32, c Color) Element {
	return e.style(s.BorderWidth(width), s.BorderColor(c))
}

func (e Element) BorderColor(c Color) Element      { return e.style(s.BorderColor(c)) }
func (e Element) BorderWidth(v ...float32) Element { return e.style(s.BorderWidth(v[0], v[1:]...)) }

func (e Element) Center() Element { return e.style(s.Justify(s.Center), s.Align(s.Center)) }

func (e Element) Clip() Element { return e.style(s.Overflow(s.Clip)) }

func (e Element) Cursor(c Cursor) Element { return e.style(s.Cursor(c)) }
func (e Element) Description(s string) Element {
	e.frameFlags |= flagDescription
	e.description.Set(s)
	return e
}

func (e Element) Disabled(d bool) Element {
	e.frameFlags |= flagDisabled
	return e.apply(func(x n.Element) { x.Disabled(d) })
}

func (e Element) DragWindow() Element { return e.once(func(x n.Element) { x.DragWindow() }) }

func (e Element) Fill() Element       { return e.style(s.Width(s.Fill), s.Height(s.Fill)) }
func (e Element) FillHeight() Element { return e.style(s.Height(s.Fill)) }
func (e Element) FillWidth() Element  { return e.style(s.Width(s.Fill)) }

func (e Element) Focusable() Element         { return e.once(func(x n.Element) { x.Focusable() }) }
func (e Element) Font(family string) Element { return e.style(s.Font(family)) }
func (e Element) FontFeatures(features ...string) Element {
	return e.style(s.FontFeatures(strings.Join(features, ",")))
}

func (e Element) FontSize(v float32) Element { return e.style(s.FontSize(v)) }
func (e Element) FontWeight(w int) Element   { return e.style(s.FontWeight(s.Weight(w))) }
func (e Element) Gap(v float32) Element      { return e.style(s.Gap(v)) }
func (e Element) Grow(f float32) Element     { return e.style(s.Grow(f)) }
func (e Element) Height(v float32) Element   { return e.style(s.Height(length(v))) }

func (e Element) Justify(a Align) Element { return e.style(s.Justify(a)) }

func (e Element) Label(s string) Element {
	e.frameFlags |= flagLabel
	return e.apply(func(x n.Element) { x.Label(s) })
}

func (e Element) LineHeight(m float32) Element { return e.style(s.LineHeight(m)) }
func (e Element) Margin(v ...float32) Element  { return e.style(s.Margin(v[0], v[1:]...)) }

func (e Element) MaxHeight(v float32) Element { return e.style(s.MaxHeight(length(v))) }

func (e Element) MaxWidth(v float32) Element        { return e.style(s.MaxWidth(length(v))) }
func (e Element) MaxWidthPercent(p float32) Element { return e.style(s.MaxWidth(s.Percent(p))) }
func (e Element) MinHeight(v float32) Element       { return e.style(s.MinHeight(length(v))) }

func (e Element) MinWidth(v float32) Element { return e.style(s.MinWidth(length(v))) }

func (e Element) NoWrap() Element              { return e.style(s.NoWrap(true)) }
func (e Element) Opacity(o float32) Element    { return e.style(s.Opacity(o)) }
func (e Element) Padding(v ...float32) Element { return e.style(s.Padding(v[0], v[1:]...)) }

func (e Element) Radius(r ...float32) Element { return e.style(s.Radius(r[0], r[1:]...)) }

func (e Element) Row() Element { return e.style(s.Direction(s.Horizontal)) }

func (e Element) Shrink(f float32) Element { return e.style(s.Shrink(f)) }
func (e Element) SingleLine() Element      { return e.style(s.SingleLine(true)) }
func (e Element) Size(w float32, h float32) Element {
	return e.style(s.Width(length(w)), s.Height(length(h)))
}

func (e Element) TextAlign(a Align) Element { return e.style(s.TextAlign(a)) }
func (e Element) TextColor(c Color) Element { return e.style(s.TextColor(c)) }
func (e Element) Top(v float32) Element     { return e.style(s.Top(length(v))) }

func (e Element) Width(v float32) Element        { return e.style(s.Width(length(v))) }
func (e Element) WidthPercent(p float32) Element { return e.style(s.Width(s.Percent(p))) }
func (e Element) Wrap() Element                  { return e.style(s.Wrap(true)) }
