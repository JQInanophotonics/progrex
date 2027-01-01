package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

// Where a note is, for the agent: the line of the plan's file, its section, and
// the text around what's selected with that marked, so words that are there
// more than once can't be mistaken for each other.

const (
	markOpen, markClose = "⟦", "⟧"
	aroundMax           = 90 // letters to show on each side
)

// srcLine says that the text from a number of letters on, without spaces, comes
// from a line of the file, from 1.
type srcLine struct{ from, line int }

// count is how many letters that aren't spaces the runs have.
func count(runs []textRun) (n int) {
	for _, ru := range runs {
		for _, c := range ru.s {
			if !unicode.IsSpace(c) {
				n++
			}
		}
	}
	return n
}

// lineOf is the line of the file letter i of the block is on.
func (b *block) lineOf(i int) int {
	n, row := 0, 0
	for k := range b.words {
		w := &b.words[k]
		if w.off > i {
			break
		}
		row = w.row
		n += min(len(w.r), i-w.off)
	}
	if b.kind == blockTable && row < len(b.src) {
		return b.src[row].line
	}
	line := 0
	for _, s := range b.src {
		if s.from <= n {
			line = s.line
		}
	}
	return line
}

// marked is the block's text with the letters from a to b marked. Of a table,
// it's the rows they're in.
func (b *block) marked(from, to int) string {
	ws := b.words
	if b.kind == blockTable {
		first, last := -1, 0
		for i := range ws {
			if ws[i].end() > from && ws[i].off < to {
				if first < 0 {
					first = ws[i].row
				}
				last = ws[i].row
			}
		}
		var in []planWord
		for _, w := range ws {
			if w.row >= first && w.row <= last {
				in = append(in, w)
			}
		}
		ws = in
	}
	var before, sel, after []rune
	put := func(at int, c ...rune) {
		switch {
		case at < from:
			before = append(before, c...)
		case at < to:
			sel = append(sel, c...)
		default:
			after = append(after, c...)
		}
	}
	for i := range ws {
		w := &ws[i]
		for k, c := range w.r {
			put(w.off+k, c)
		}
		if i+1 == len(ws) {
			break
		}
		switch {
		case ws[i+1].row != w.row:
			put(w.end(), []rune(" / ")...)
		case w.cell:
			put(w.end(), []rune(" | ")...)
		case w.space:
			put(w.end(), ' ')
		}
	}
	if len(before) > aroundMax {
		before = append([]rune("…"), before[len(before)-aroundMax:]...)
	}
	if len(after) > aroundMax {
		after = append(after[:aroundMax:aroundMax], '…')
	}
	return string(before) + markOpen + string(sel) + markClose + string(after)
}

// nodeLine is the line of the file a step of a flowchart is written on.
func (b *block) nodeLine(plan []string, id string) int {
	if len(b.src) == 0 {
		return 0
	}
	word := `(^|[^\w])` + regexp.QuoteMeta(id)
	for _, re := range []*regexp.Regexp{regexp.MustCompile(word + `\s*[\[({>]`), regexp.MustCompile(word + `([^\w]|$)`)} {
		for i := b.src[0].line; i <= len(plan) && !strings.HasPrefix(strings.TrimSpace(plan[i-1]), "```"); i++ {
			if re.MatchString(plan[i-1]) {
				return i
			}
		}
	}
	return 0
}

// where says where a note is, and shows the text there if it's about some. l has
// nothing folded, and is wrapped for rows that end at right.
func (r *renderer) where(l *List, right float64, n note) (place, text string) {
	all := stops(l)
	file := filepath.Base(l.Plan)
	st, ok := findStop(all, n.Key)
	if !ok {
		return n.About + " (no longer in the plan)", ""
	}
	if st.step != nil {
		name := fmt.Sprintf("step %s %q of the flowchart", st.step.id, st.step.text)
		if st.step.text == "" {
			name = fmt.Sprintf("the loop back to step %s of the flowchart", st.step.id)
		}
		data, _ := os.ReadFile(l.Plan)
		for i := range st.item.blocks {
			b := &st.item.blocks[i]
			if b.flow == nil {
				continue
			}
			for _, nd := range b.flow.nodes {
				if nd == st.step {
					if at := b.nodeLine(strings.Split(string(data), "\n"), nd.id); at > 0 {
						name += fmt.Sprintf(" (%s:%d)", file, at)
					}
				}
			}
		}
		_, letters, inCard := splitCard(n.Key)
		if !inCard {
			return name, ""
		}
		q := *r
		q.edit = &noteEdit{key: n.Key}
		c, _ := q.openCard(l, right, 1e6)
		d := q.cardDoc(c)
		a, b, ok := d.find(letters)
		if !ok {
			return name, markOpen + st.quote + markClose + " (no longer there)"
		}
		var in, parts []string
		for _, bl := range d.blocks {
			if s := bl.part(a, b); s != "" {
				parts = append(parts, s)
				if bl.item == nil {
					in = append(in, "the title")
				} else {
					in = append(in, fmt.Sprintf("todo {#%d}", bl.item.ID))
				}
			}
		}
		return strings.Join(in, " and ") + " of " + name, strings.Join(parts, " / ")
	}
	d := docOf(all)
	a, b, ok := d.find(n.Key)
	if !ok { // all of a block
		for _, bl := range d.blocks {
			if bl.key == n.Key {
				a, b = bl.off, bl.off+bl.block.words[len(bl.block.words)-1].end()
			}
		}
	}
	var kind, head string
	var parts []string
	from, to := 0, 0
	for _, bl := range d.blocks {
		s := bl.part(a, b)
		if s == "" {
			if bl.off < a && bl.block.kind == blockHead {
				head = blockText(bl.block)
			}
			continue
		}
		if len(parts) == 0 {
			from = bl.block.lineOf(max(0, a-bl.off))
			kind = map[blockKind]string{blockHead: "heading", blockItem: "list item", blockTable: "table"}[bl.block.kind]
		}
		to = bl.block.lineOf(min(b-bl.off, bl.block.words[len(bl.block.words)-1].end()) - 1)
		parts = append(parts, s)
	}
	place = fmt.Sprintf("%s:%d", file, from)
	if to > from {
		place += fmt.Sprintf("-%d", to)
	}
	if kind != "" && len(parts) == 1 {
		place += ", " + kind
	}
	if head != "" {
		place += fmt.Sprintf(", under %q", head)
	}
	return place, strings.Join(parts, " / ")
}

// part is the block's text with what's between a and b of the document marked,
// or "" when that's somewhere else.
func (bl docBlock) part(a, b int) string {
	end := bl.block.words[len(bl.block.words)-1].end()
	a, b = max(0, a-bl.off), min(end, b-bl.off)
	if a >= end || b <= 0 || a >= b {
		return ""
	}
	return bl.block.marked(a, b)
}
