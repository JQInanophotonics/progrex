package main

import (
	"fmt"
	"image"
	"strings"
)

// The text of a step's card, its title and its todo, can be selected like the
// plan's, to comment on only that.

// cardSep is between a step's key and the letters that are selected in its card.
const cardSep = "\x1f"

// splitCard takes apart the key of letters in a step's card.
func splitCard(key string) (step, letters string, ok bool) {
	return strings.Cut(key, cardSep)
}

// stepKey is key, or its step's when it's letters in a card.
func stepKey(key string) string {
	step, _, _ := splitCard(key)
	return step
}

// doc is the card's text: a block for the title and one for each todo.
func (r *renderer) cardDoc(c card) planDoc {
	var all []stop
	add := func(it *Item, lines []string, x, y float64, bold bool) {
		b := &block{}
		for i, line := range lines {
			at := 0
			for _, s := range strings.SplitAfter(line, " ") {
				if bare := strings.TrimRight(s, " "); bare != "" {
					w := planWord{r: []rune(bare), y: (float64(i) + 0.5) * lineH, space: true}
					for k := range bare {
						w.edges = append(w.edges, x-marginLeft-indent+r.textWidth(line[:at+k], bold, 0))
					}
					w.edges = append(w.edges, x-marginLeft-indent+r.textWidth(line[:at+len(bare)], bold, 0))
					b.words = append(b.words, w)
				}
				at += len(s)
			}
		}
		half := float64(len(lines)) * lineH / 2
		all = append(all, stop{row: row{item: it}, block: b, y: y - lineH/2 + half, half: half})
	}
	add(nil, c.title, c.x0+cardPad, c.y0+cardPad+lineH/2-2, true)
	for i := range c.items {
		if it := &c.items[i]; it.kind == kindTask {
			lines, _ := itemLines(it)
			add(it, lines, c.x0+cardPad+nestedBy(it.Depth, it.room)+textX, c.rows[i], it.Status == StatusActive)
		}
	}
	return docOf(all)
}

// cardMarks draws what's selected in the card, and what has a note: tags says
// whether to draw the notes' numbers, which go over the text, or what goes
// under it. The card is moved down by dy.
func (r *renderer) cardMarks(img *image.RGBA, c card, dy float64, tags bool) {
	keys := map[string]float64{}
	for k := range r.notes {
		keys[k] = 0.16
	}
	if r.edit != nil {
		keys[r.edit.key] = 0.34
	}
	var d *planDoc
	for _, strong := range []bool{false, true} {
		for k, strength := range keys {
			step, letters, ok := splitCard(k)
			if !ok || step != c.key || strength > 0.3 != strong {
				continue
			}
			if d == nil {
				doc := r.cardDoc(c)
				d = &doc
			}
			a, b, ok := d.find(letters)
			if !ok {
				continue
			}
			for _, bl := range d.blocks {
				ws := bl.block.words
				for i := range ws {
					w := &ws[i]
					from, to := a-bl.off-w.off, b-bl.off-w.off
					if from >= len(w.r) || to <= 0 {
						continue
					}
					x := marginLeft + indent
					x0, x1 := x+w.edges[max(0, from)], x+w.edges[min(len(w.r), to)]
					y := bl.y - bl.half + w.y + dy
					if tags {
						if n := r.notes[k]; n > 0 && to <= len(w.r) {
							r.smallBadge(img, n, x1+3, y-8)
						}
						continue
					}
					if to > len(w.r) && i+1 < len(ws) && ws[i+1].y == w.y {
						x1 = x + ws[i+1].x0()
					}
					r.fillRect(img, x0, y-lineH/2+0.5, x1, y+lineH/2-0.5, r.tint(strength))
				}
			}
		}
	}
}

// smallBadge is the number of a note on some text.
func (r *renderer) smallBadge(img *image.RGBA, n int, cx, cy float64) {
	s := fmt.Sprint(n)
	r.fillCircle(img, cx, cy, 6.6, r.pal.bg)
	r.fillCircle(img, cx, cy, 5.8, r.pal.accent)
	r.str(img, s, cx-r.widthAt(s, 8.5, weightBold)/2, cy+3, 8.5, weightBold, r.pal.check)
}

// number says which note is about what. A step also gets the number of a note on
// its card's text, when it has none itself.
func (r *renderer) number(notes []note) {
	r.notes = map[string]int{}
	for i, n := range notes {
		r.notes[n.Key] = i + 1
	}
	for i, n := range notes {
		if step, _, ok := splitCard(n.Key); ok && r.notes[step] == 0 {
			r.notes[step] = i + 1
		}
	}
}
