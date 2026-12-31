package main

import (
	"image"
	"math"
	"slices"
)

// A step's todo opens as a card at the step, over the graph, so that looking
// at it doesn't leave the graph.
type card struct {
	x0, y0, x1, y1 float64
	items          []Item
	rows           []float64 // each item's first center line
}

const (
	cardPad   = 12.0
	cardGap   = 9.0 // from the step
	cardPitch = 24.0
)

// opens says whether the step has a card: it's in the plan's flowchart.
func (n *flowNode) opens() bool { return n.hint != "" }

// openCard is the card of the selected step, in points from the top of the
// list, whose rows end at right and which is height tall.
func (r *renderer) openCard(l *List, right, height float64) (c card, ok bool) {
	if !r.peek {
		return c, false
	}
	all := stops(l)
	i := slices.IndexFunc(all, func(s stop) bool { return s.key == r.sel })
	if i < 0 || all[i].step == nil || !all[i].step.opens() {
		return c, false
	}
	st := all[i]
	const around = 2*cardPad + textX + dotsGap + dotsW
	most, w := right-marginLeft-around, 120.0
	c.items = slices.Clone(st.step.tasks)
	if len(c.items) == 0 {
		c.items = []Item{{Text: "No todo for this step", kind: kindNote}}
	}
	tall := cardPad - 2
	for i := range c.items {
		it := &c.items[i]
		it.lines = r.wrapText(it.Text, most, true)
		lines, _ := itemLines(it)
		for _, line := range lines {
			w = math.Max(w, r.textWidth(line, true, 0))
		}
		c.rows = append(c.rows, tall+cardPitch/2)
		tall += cardPitch + it.textExtra()
	}
	tall += cardPad
	w = math.Min(w, most) + around
	c.x0 = math.Max(marginLeft, math.Min(st.x-w/2, right-w))
	c.x1 = c.x0 + w
	// Under the step, or over it when that's past the end of the list.
	c.y0 = st.y + st.half + cardGap
	if over := st.y - st.half - cardGap - tall; c.y0+tall+cardGap > height && over > 0 {
		c.y0 = over
	}
	c.y1 = c.y0 + tall
	for i := range c.rows {
		c.rows[i] += c.y0
		c.items[i].in = c.x0 + cardPad - marginLeft - indent
	}
	return c, true
}

// drawCard draws the card, moved down by dy.
func (r *renderer) drawCard(img *image.RGBA, c card, dy float64) {
	fill := r.pal.bg
	fill.A = 255
	r.fillRoundRect(img, c.x0, c.y0+dy, c.x1, c.y1+dy, 9, fill)
	r.fillRing(img, roundRect(c.x0, c.y0+dy, c.x1, c.y1+dy, 9), roundRect(c.x0+1.8, c.y0+dy+1.8, c.x1-1.8, c.y1+dy-1.8, 7.2), r.pal.accent)
	for i := range c.items {
		if c.items[i].kind == kindNote {
			r.noteRow(img, &c.items[i], c.x0+cardPad, c.x1-cardPad, c.rows[i]+dy, nil)
			continue
		}
		r.item(img, &c.items[i], c.x0+cardPad, c.x1-cardPad, c.rows[i]+dy, nil)
	}
	r.hint(img, "enter: close", (c.x0+c.x1)/2, c.y1+dy+2)
}

// covers says whether a point is on the card, or within near of it.
func (c card) covers(x, y, near float64) bool {
	return x > c.x0-near && x < c.x1+near && y > c.y0-near && y < c.y1+near
}
