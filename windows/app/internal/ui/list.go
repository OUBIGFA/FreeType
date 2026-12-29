package ui

import (
	"slices"

	n "github.com/egoist/mygo/ui"
)

type listBinding struct {
	data  *n.Signal[[]int]
	count int
	row   func(int)
	live  map[*node]n.ListRow
}

// Keep the same native list and scroll offset while a filter or import changes the rows.
func List(c *Context, count int, row func(int)) Element {
	e := c.add("list", nil)
	if e.list == nil {
		e.list = &listBinding{live: map[*node]n.ListRow{}}
	}
	b := e.list
	b.count, b.row = count, row
	e.makeElement = func() n.Element {
		b.data = n.NewSignalFunc(b.indices(), slices.Equal[[]int])
		l := n.List(b.data, func(i int) int { return i }, func(_ int, r n.ListRow) {
			item := &node{c: c, el: r.Element(), container: true}
			b.live[item] = r
			n.OnCleanup(func() { delete(b.live, item) })
			b.render(item, r)
			item.mountChildren()
		})
		return l.Element
	}
	if b.data != nil {
		if count != len(b.data.Peek()) {
			b.data.Set(b.indices())
			c.request()
		} else {
			for item, r := range b.live {
				if item.el.Valid() {
					b.render(item, r)
				}
			}
		}
	}
	return e
}

func (b *listBinding) indices() []int {
	v := make([]int, b.count)
	for i := range v {
		v[i] = i
	}
	return v
}

func (b *listBinding) render(w *node, r n.ListRow) {
	i := r.Index()
	if i < 0 || i >= b.count {
		return
	}
	c := w.c
	parent, key := c.parent, c.nextKey
	c.parent = w
	c.nextKey = nil
	defer func() { c.parent, c.nextKey = parent, key }()
	w.begin()
	b.row(i)
	w.finish()
}
