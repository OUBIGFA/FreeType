package ui

import (
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

type Span struct {
	Text   string
	Size   float32
	Weight int
	Color  Color
}

func runs(in []Span) []n.Span {
	out := make([]n.Span, len(in))
	for i, v := range in {
		var a []s.Attr
		if v.Size != 0 {
			a = append(a, s.FontSize(v.Size))
		}
		if v.Weight != 0 {
			a = append(a, s.FontWeight(s.Weight(v.Weight)))
		}
		if v.Color.IsSet() {
			a = append(a, s.TextColor(v.Color))
		}
		out[i] = n.Span{Text: v.Text, Style: s.Of(a...)}
	}
	return out
}

func (c *Context) MeasureText(width float32, spans ...Span) (float32, float32) {
	l := c.Context.ShapeRichText(runs(spans), s.Of(), width)
	return l.Width, l.Height
}

type Painter struct {
	*n.Painter
	c *Context
}

func (p *Painter) Stroke(r Rect, c Color, radius, width float32) { p.Border(r, c, width, radius) }

func (p *Painter) Now() time.Time {
	if p.c != nil && p.c.clock != nil {
		return p.c.Now()
	}
	return p.Painter.Now()
}

func (p *Painter) Text(x, y float32, text string, size float32, color Color) {
	l := p.ShapeText(text, s.FontSize(size), 0)
	p.Painter.Text(l, x, y, color)
}

func (p *Painter) RichText(x, y, w float32, spans ...Span) (float32, float32) {
	return p.Painter.RichText(x, y, w, runs(spans)...)
}

func (p *Painter) MeasureText(width float32, spans ...Span) (float32, float32) {
	l := p.ShapeRichText(runs(spans), s.Of(), width)
	return l.Width, l.Height
}

func (e Element) Draw(f func(*Painter, Rect)) Element {
	e.frameFlags |= flagDraw
	e.draw = f
	if e.el.Valid() && e.prevFlags&flagDraw != 0 {
		e.el.Repaint()
		return e
	}
	return e.apply(func(x n.Element) {
		x.Draw(func(p *n.Painter, r Rect) {
			if e.draw != nil {
				e.draw(&Painter{p, e.c}, r)
			}
		})
	})
}

func (e Element) DrawOver(f func(*Painter, Rect)) Element {
	e.frameFlags |= flagDrawOver
	e.over = f
	if e.el.Valid() && e.prevFlags&flagDrawOver != 0 {
		e.el.Repaint()
		return e
	}
	return e.apply(func(x n.Element) {
		x.DrawOver(func(p *n.Painter, r Rect) {
			if e.over != nil {
				e.over(&Painter{p, e.c}, r)
			}
		})
	})
}
