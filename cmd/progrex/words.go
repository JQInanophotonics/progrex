package main

import (
	"fmt"
	"image"
	"math"
	"slices"
	"strings"
	"unicode"
)

// Selecting in the plan's text the way a text editor does, to comment on only
// that: dragging takes letters, a double click a word, and a triple click a
// whole paragraph.

// planWord is a word of a block: where it is, from the block's top left corner
// (y is its line's center), and whether a space follows it.
type planWord struct {
	r     []rune
	off   int       // where it starts in the block's text
	edges []float64 // the left edge of each letter, and the right one of the last
	y     float64
	space bool
	row   int  // of a table
	cell  bool // the last of its cell
}

func (w *planWord) x0() float64 { return w.edges[0] }
func (w *planWord) x1() float64 { return w.edges[len(w.edges)-1] }
func (w *planWord) end() int    { return w.off + len(w.r) }

// planDoc is all of the plan's text in the pane, as one run of letters, with a
// line break after each block.
type planDoc struct {
	r      []rune
	blocks []docBlock
}

type docBlock struct {
	stop
	off int
}

func docOf(all []stop) (d planDoc) {
	for _, st := range all {
		if st.block == nil || len(st.block.words) == 0 {
			continue
		}
		b := docBlock{st, len(d.r)}
		for i := range st.block.words {
			w := &st.block.words[i]
			w.off = len(d.r) - b.off
			d.r = append(d.r, w.r...)
			if w.space && i+1 < len(st.block.words) {
				d.r = append(d.r, ' ')
			}
		}
		d.r = append(d.r, '\n')
		d.blocks = append(d.blocks, b)
	}
	return d
}

// at is the gap between letters nearest to (x, y), which letter is there, and
// whether that's in a block of text.
func (d *planDoc) at(x, y float64) (gap, letter int, in bool) {
	best := math.Inf(1)
	x -= marginLeft + indent
	for _, b := range d.blocks {
		far := math.Abs(y-b.y) - b.half
		in = in || far <= 3
		for i := range b.block.words {
			w := &b.block.words[i]
			dy := math.Max(0, math.Abs(y-(b.y-b.half+w.y))-bodyLine/2)
			dx := math.Max(0, math.Max(w.x0()-x, x-w.x1()))
			if s := dx + 1000*dy; s < best {
				best = s
				gap, letter = 0, 0
				for k, e := range w.edges {
					if math.Abs(e-x) < math.Abs(w.edges[gap]-x) {
						gap = k
					}
					if e <= x && k < len(w.r) {
						letter = k
					}
				}
				gap += b.off + w.off
				letter += b.off + w.off
			}
		}
	}
	return gap, letter, in
}

// wordOf is the word letter i is in, or only the letter when it isn't in one.
func (d *planDoc) wordOf(i int) (a, b int) {
	in := func(i int) bool {
		return i >= 0 && i < len(d.r) && (unicode.IsLetter(d.r[i]) || unicode.IsDigit(d.r[i]) || d.r[i] == '_')
	}
	a, b = i, min(i+1, len(d.r))
	if in(i) {
		for in(a - 1) {
			a--
		}
		for in(b) {
			b++
		}
	}
	return a, b
}

// blockOf is the block letter i is in.
func (d *planDoc) blockOf(i int) (a, b int) {
	for k, bl := range d.blocks {
		b = len(d.r)
		if k+1 < len(d.blocks) {
			b = d.blocks[k+1].off
		}
		if a = bl.off; i < b {
			return a, b - 1
		}
	}
	return 0, 0
}

// key is the key of the letters from a to b, without the spaces around them, or
// "" when that leaves none. It has the letters too, to find them again when the
// plan changes.
func (d *planDoc) key(a, b int) string {
	a, b = max(0, min(a, b)), min(len(d.r), max(a, b))
	for a < b && unicode.IsSpace(d.r[a]) {
		a++
	}
	for a < b && unicode.IsSpace(d.r[b-1]) {
		b--
	}
	if a >= b {
		return ""
	}
	return fmt.Sprintf("letters %d %d %s", a, b, string(d.r[a:b]))
}

func isLetters(key string) bool { return strings.HasPrefix(key, "letters ") }

// find is where the letters of a key are now.
func (d *planDoc) find(key string) (a, b int, ok bool) {
	f := strings.SplitN(key, " ", 4)
	if len(f) != 4 || f[0] != "letters" {
		return 0, 0, false
	}
	if n, _ := fmt.Sscan(f[1]+" "+f[2], &a, &b); n != 2 {
		return 0, 0, false
	}
	if a >= 0 && a < b && b <= len(d.r) && string(d.r[a:b]) == f[3] {
		return a, b, true
	}
	all := string(d.r)
	i := strings.Index(all, f[3])
	if i < 0 || i != strings.LastIndex(all, f[3]) {
		return 0, 0, false
	}
	a = len([]rune(all[:i]))
	return a, a + len([]rune(f[3])), true
}

// findStop finds a stop by its key, which can also be some of the plan's text.
func findStop(all []stop, key string) (stop, bool) {
	if step, letters, ok := splitCard(key); ok && !strings.HasPrefix(key, "note ") {
		st, ok := findStop(all, step)
		if f := strings.SplitN(letters, " ", 4); ok && len(f) == 4 {
			st.key, st.quote = key, strings.ReplaceAll(f[3], "\n", " ")
		}
		return st, ok
	}
	if !isLetters(key) {
		i := slices.IndexFunc(all, func(s stop) bool { return s.key == key })
		if i < 0 {
			return stop{}, false
		}
		return all[i], true
	}
	d := docOf(all)
	a, b, ok := d.find(key)
	if !ok {
		return stop{}, false
	}
	var st stop
	var top, bottom, left, right float64
	first := true
	for _, bl := range d.blocks {
		for i := range bl.block.words {
			w := &bl.block.words[i]
			if bl.off+w.end() <= a || bl.off+w.off >= b {
				continue
			}
			y := bl.y - bl.half + w.y
			if first {
				st, first = bl.stop, false
				top, left = y-bodyLine/2, w.edges[max(0, a-bl.off-w.off)]
			} else if bl.block != st.block {
				st.spans = true
			}
			bottom, right = y+bodyLine/2, w.edges[min(len(w.r), b-bl.off-w.off)]
		}
	}
	if first {
		return stop{}, false
	}
	st.key, st.quote = key, strings.ReplaceAll(string(d.r[a:b]), "\n", " ")
	st.y, st.half, st.x = (top+bottom)/2, (bottom-top)/2, marginLeft+indent+(left+right)/2
	return st, true
}

func hasStop(all []stop, key string) bool {
	_, ok := findStop(all, key)
	return ok
}

// litRange is letters to highlight in a block.
type litRange struct {
	a, b     int
	strength float64
}

// textMarks is what to draw on the plan's text: the letters that are selected
// or have a note, and the notes' numbers, where they end.
type textMarks struct {
	lit  map[*block][]litRange
	tags map[*block][]textTag
}

type textTag struct {
	n    int
	x, y float64
}

func (r *renderer) markText(l *List) {
	r.on = textMarks{map[*block][]litRange{}, map[*block][]textTag{}}
	keys := map[string]float64{}
	for k := range r.notes {
		keys[k] = 0.16
	}
	keys[r.sel] = 0.34
	var d *planDoc
	for k, strength := range keys {
		if !isLetters(k) {
			continue
		}
		if d == nil {
			doc := docOf(stops(l))
			d = &doc
		}
		a, b, ok := d.find(k)
		if !ok {
			continue
		}
		for _, bl := range d.blocks {
			r.on.lit[bl.block] = append(r.on.lit[bl.block], litRange{a - bl.off, b - bl.off, strength})
			for i := range bl.block.words {
				if w := &bl.block.words[i]; r.notes[k] > 0 && b > bl.off+w.off && b <= bl.off+w.end() {
					r.on.tags[bl.block] = append(r.on.tags[bl.block], textTag{r.notes[k], w.edges[b-bl.off-w.off], w.y})
				}
			}
		}
	}
}

// word is called for each word as it's laid out at x, with the next one at
// next: it notes where the letters are, or highlights them before they're
// drawn. y is its line's center.
func (r *renderer) word(img *image.RGBA, s string, x, next, y, size float64, w weight) {
	if r.rec != nil {
		pw := planWord{r: []rune(s), y: y}
		for i := range s {
			pw.edges = append(pw.edges, x+r.widthAt(s[:i], size, w))
		}
		pw.edges = append(pw.edges, x+r.widthAt(s, size, w))
		pw.space = next > pw.x1()+0.01
		*r.rec = append(*r.rec, pw)
		return
	}
	if img == nil || r.now == nil || r.nth >= len(r.now.words) {
		return
	}
	pw := &r.now.words[r.nth]
	r.nth++
	for _, pass := range []bool{false, true} { // the selection goes over the notes
		for _, l := range r.on.lit[r.now] {
			if l.a >= pw.end()+1 || l.b <= pw.off || (l.strength > 0.3) != pass {
				continue
			}
			from, to := pw.edges[min(len(pw.r), max(0, l.a-pw.off))], pw.edges[min(len(pw.r), l.b-pw.off)]
			x0, x1 := x+from-pw.x0(), x+to-pw.x0()
			if l.b > pw.end() && pw.space {
				x1 = math.Max(x1, next)
			}
			if x1 > x0 {
				r.fillRect(img, x0, y-bodyLine/2+0.5, x1, y+bodyLine/2-0.5, r.tint(l.strength))
			}
		}
	}
}

// textTags numbers the notes on the text of a block whose top left corner is at
// (x, y): each where its letters end, a little over them.
func (r *renderer) textTags(img *image.RGBA, b *block, x, y float64) {
	for _, t := range r.on.tags[b] {
		r.smallBadge(img, t.n, x+t.x+3, y+t.y-8)
	}
}
