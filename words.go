package main

import (
	"fmt"
	"image"
	"math"
	"strings"
)

// Selecting words in the plan's text, by dragging over them or with a double
// click, to comment on only those.

// planWord is a word of a block: where it is, from the block's top left corner
// (y is its line's center), and whether a space follows it.
type planWord struct {
	s         string
	x0, x1, y float64
	space     bool
}

// wordsKey is the key of words a to b of the block whose own key is block.
func wordsKey(block string, a, b int) string {
	return fmt.Sprintf("part %d %d %s", min(a, b), max(a, b), block)
}

func splitPart(key string) (block string, a, b int, ok bool) {
	f := strings.SplitN(key, " ", 4)
	if len(f) != 4 || f[0] != "part" {
		return "", 0, 0, false
	}
	n, _ := fmt.Sscan(f[1]+" "+f[2], &a, &b)
	return f[3], a, b, n == 2
}

// findStop finds a stop by its key, which can also be some words of a block.
func findStop(all []stop, key string) (stop, bool) {
	block, a, b, part := splitPart(key)
	if !part {
		block = key
	}
	for _, st := range all {
		if st.key != block {
			continue
		}
		if !part || st.block == nil {
			return st, !part
		}
		st.key = key
		ws := st.block.words
		if a < 0 || b >= len(ws) {
			return st, len(ws) == 0 // not laid out yet
		}
		for i, w := range ws[a : b+1] {
			st.quote += w.s
			if w.space && a+i < b {
				st.quote += " "
			}
		}
		top := st.y - st.half
		st.y, st.half = top+(ws[a].y+ws[b].y)/2, (ws[b].y-ws[a].y)/2+bodyLine/2
		st.x = marginLeft + indent + (ws[a].x0+ws[b].x1)/2
		return st, true
	}
	return stop{}, false
}

func hasStop(all []stop, key string) bool {
	_, ok := findStop(all, key)
	return ok
}

// wordAt is the word of a block nearest to (x, y), and whether it's right there.
func (s stop) wordAt(x, y float64) (at int, on bool) {
	x, y = x-marginLeft-indent, y-(s.y-s.half)
	at = -1
	best := math.Inf(1)
	for i, w := range s.block.words {
		dx := math.Max(0, math.Max(w.x0-x, x-w.x1))
		dy := math.Max(0, math.Abs(w.y-y)-bodyLine/2)
		if d := dx + 1000*dy; d < best {
			at, best = i, d
		}
	}
	return at, best <= 2
}

// wordRange is words to highlight in the block being drawn.
type wordRange struct {
	a, b     int
	strength float64
}

// litWords is which words of a block are selected or have a note.
func (r *renderer) litWords(block string) (out []wordRange) {
	for key := range r.notes {
		if of, a, b, ok := splitPart(key); ok && of == block {
			out = append(out, wordRange{a, b, 0.16})
		}
	}
	if of, a, b, ok := splitPart(r.sel); ok && of == block {
		out = append(out, wordRange{a, b, 0.38})
	}
	return out
}

// word is called for each word as it's laid out: it notes where the word is, or
// highlights it before it's drawn. y is its line's center, and next is where
// the word after it starts.
func (r *renderer) word(img *image.RGBA, s string, x, next, y, width float64) {
	if r.rec != nil {
		*r.rec = append(*r.rec, planWord{s: s, x0: x, x1: x + width, y: y, space: next > x+width+0.01})
		return
	}
	if img == nil {
		return
	}
	i, strength, on := r.nth, 0.0, false
	r.nth++
	for _, l := range r.lit {
		if i >= l.a && i <= l.b && l.strength > strength {
			strength, on = l.strength, i < l.b
		}
	}
	if strength == 0 {
		return
	}
	end := x + width + 1
	if on {
		end = math.Max(end, next)
	}
	r.fillRect(img, x-1, y-bodyLine/2+1, end, y+bodyLine/2-1, r.tint(strength))
}

// partBadges numbers the notes on words of a block whose top left corner is at
// (x, y): each at the end of its words, a little over them.
func (r *renderer) partBadges(img *image.RGBA, b *block, key string, x, y float64) {
	for k, n := range r.notes {
		if of, _, last, ok := splitPart(k); ok && of == key && last < len(b.words) {
			w := b.words[last]
			cx, cy, s := x+w.x1+3, y+w.y-8, fmt.Sprint(n)
			r.fillCircle(img, cx, cy, 6.6, r.pal.bg)
			r.fillCircle(img, cx, cy, 5.8, r.pal.accent)
			r.str(img, s, cx-r.widthAt(s, 8.5, weightBold)/2, cy+3, 8.5, weightBold, r.pal.check)
		}
	}
}
