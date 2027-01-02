package main

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"regexp"
	"strings"

	"golang.org/x/image/math/fixed"
)

// The plan, a Markdown file, drawn in the pane: text, lists, tables, and its
// Mermaid flowchart.

type weight int

const (
	weightRegular weight = iota
	weightBold
	weightMono
)

func (r *renderer) track(size float64, w weight) float64 {
	if w == weightMono {
		return 0
	}
	return tracking * size * r.scale
}

func (r *renderer) widthAt(s string, size float64, w weight) float64 {
	return r.measure(r.fonts.weighted(w, size*r.scale), s, r.track(size, w)) / r.scale
}

// str draws s with its baseline at (x, y) and returns how wide it was.
func (r *renderer) str(img *image.RGBA, s string, x, y, size float64, w weight, col color.RGBA) float64 {
	face, track := r.fonts.weighted(w, size*r.scale), r.track(size, w)
	src := image.NewUniform(col)
	dot := fixed.Point26_6{X: fixed.Int26_6(x * r.scale * 64), Y: fixed.Int26_6(math.Round(y*r.scale) * 64)}
	start, prev := dot.X, rune(-1)
	for _, c := range s {
		if prev >= 0 {
			dot.X += face.Kern(prev, c)
		}
		if dr, mask, mp, adv, ok := face.Glyph(dot, c); ok {
			draw.DrawMask(img, dr, src, image.Point{}, mask, mp, draw.Over)
			dot.X += adv
		}
		dot.X += fixed.Int26_6(track * 64)
		prev = c
	}
	return float64(dot.X-start) / 64 / r.scale
}

func (r *renderer) wrapPlain(s string, size, maxW float64) []string {
	var out []string
	for _, w := range strings.Fields(s) {
		if n := len(out); n > 0 && r.widthAt(out[n-1]+" "+w, size, weightRegular) <= maxW {
			out[n-1] += " " + w
		} else {
			out = append(out, w)
		}
	}
	if len(out) == 0 {
		out = []string{""}
	}
	return out
}

// --- Markdown ---------------------------------------------------------------

type textRun struct {
	s string
	w weight
}

type blockKind int

const (
	blockPara blockKind = iota
	blockHead
	blockItem
	blockTable
	blockFlow
)

type block struct {
	kind  blockKind
	mark  string // a list item's number or bullet
	depth int    // how many lists that item's is inside of
	runs  []textRun
	table [][][]textRun
	flow  *flow
	// Where it was last put: its top from the plan's, and its height.
	top, tall float64
	words     []planWord
	src       []srcLine // where it is in the file: its lines, a table's rows, or a flowchart's first line
}

var inlineRE = regexp.MustCompile("\\*\\*(.+?)\\*\\*|`(.+?)`")

func inline(s string) (out []textRun) {
	for {
		m := inlineRE.FindStringSubmatchIndex(s)
		if m == nil {
			break
		}
		if m[0] > 0 {
			out = append(out, textRun{s[:m[0]], weightRegular})
		}
		if m[2] >= 0 {
			out = append(out, textRun{s[m[2]:m[3]], weightBold})
		} else {
			out = append(out, textRun{s[m[4]:m[5]], weightMono})
		}
		s = s[m[1]:]
	}
	if s != "" {
		out = append(out, textRun{s, weightRegular})
	}
	return out
}

var (
	olRE    = regexp.MustCompile(`^(\d+)[.)]\s+(.*)$`)
	ulRE    = regexp.MustCompile(`^[-*+]\s+(.*)$`)
	ruleRE  = regexp.MustCompile(`^\|?[\s:|-]+\|?$`)
	planHRE = regexp.MustCompile(`^(#{1,6})\s+(.*)$`)
)

// parsePlan reads the plan's title and its blocks.
func parsePlan(src string) (title string, out []block) {
	lines := strings.Split(src, "\n")
	open := false // the last block is a paragraph or item that can go on
	var nest nesting
	for i := 0; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		had, at := len(out), i+1
		if t != "" && !open && !isIndented(lines[i]) && !olRE.MatchString(t) && !ulRE.MatchString(t) {
			nest = nil // this ends the list
		}
		switch {
		case t == "":
			open = false
		case strings.HasPrefix(t, "```"):
			var body []string
			for i++; i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), "```"); i++ {
				body = append(body, lines[i])
			}
			if strings.HasPrefix(t, "```mermaid") {
				src := strings.Join(body, "\n")
				if kind := diagramKind(src); kind == "flowchart" || kind == "graph" {
					out = append(out, block{kind: blockFlow, flow: parseFlow(src)})
				} else if kind != "" {
					out = append(out, block{kind: blockPara, runs: inline("(A " + kind + ": only flowcharts are drawn here.)")})
				}
			} else {
				for _, l := range body {
					out = append(out, block{kind: blockPara, runs: []textRun{{l, weightMono}}})
				}
			}
			open = false
		case planHRE.MatchString(t):
			m := planHRE.FindStringSubmatch(t)
			if len(m[1]) == 1 && title == "" {
				title = m[2]
			} else {
				out = append(out, block{kind: blockHead, runs: []textRun{{m[2], weightBold}}})
			}
			open = false
		case strings.HasPrefix(t, "|"):
			b := block{kind: blockTable}
			for ; i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), "|"); i++ {
				l := strings.TrimSpace(lines[i])
				if ruleRE.MatchString(l) {
					continue
				}
				var row [][]textRun
				for _, c := range strings.Split(strings.Trim(l, "|"), "|") {
					row = append(row, inline(strings.TrimSpace(c)))
				}
				b.table = append(b.table, row)
				b.src = append(b.src, srcLine{0, i + 1})
			}
			i--
			out = append(out, b)
			open = false
		case olRE.MatchString(t):
			m := olRE.FindStringSubmatch(t)
			out, open = append(out, block{kind: blockItem, mark: m[1], depth: nest.at(lines[i]), runs: inline(m[2])}), true
		case ulRE.MatchString(t):
			out, open = append(out, block{kind: blockItem, mark: "•", depth: nest.at(lines[i]), runs: inline(ulRE.FindStringSubmatch(t)[1])}), true
		case open:
			b := &out[len(out)-1]
			b.src = append(b.src, srcLine{count(b.runs), i + 1})
			b.runs = append(b.runs, inline(" "+t)...)
		default:
			out, open = append(out, block{kind: blockPara, runs: inline(t)}), true
		}
		for k := had; k < len(out); k++ {
			if b := &out[k]; b.src == nil {
				b.src = []srcLine{{0, at}}
				if strings.HasPrefix(t, "```") { // after the fence, a line each
					b.src[0].line += 1 + k - had
				}
			}
		}
	}
	return title, out
}

// --- drawing ----------------------------------------------------------------

const (
	bodySize  = 13.5
	bodyLine  = 20.0
	monoScale = 0.9
)

func runSize(size float64, w weight) float64 {
	if w == weightMono {
		return size * monoScale
	}
	return size
}

// flowText lays runs out in lines maxW wide, drawing them if img isn't nil,
// and returns how many lines there were. y is the first line's center.
func (r *renderer) flowText(img *image.RGBA, runs []textRun, x, y, maxW, size float64, col color.RGBA) int {
	cx, n := 0.0, 1
	for _, ru := range runs {
		sz := runSize(size, ru.w)
		c := col
		if ru.w == weightBold {
			c = r.pal.title
		}
		words := strings.SplitAfter(ru.s, " ")
		for _, w := range words {
			if w == "" {
				continue
			}
			bare := strings.TrimRight(w, " ")
			if cx > 0 && cx+r.widthAt(bare, sz, ru.w) > maxW {
				cx = 0
				n++
			}
			if cx == 0 && bare == "" {
				continue
			}
			ly := y + float64(n-1)*bodyLine
			if bare != "" {
				r.word(img, bare, x+cx, x+cx+r.widthAt(w, sz, ru.w), ly, sz, ru.w)
			} else if r.rec != nil && len(*r.rec) > 0 {
				(*r.rec)[len(*r.rec)-1].space = true
			}
			if img != nil {
				if ru.w == weightMono {
					c = mix(r.pal.accent, r.pal.text, 0.25)
				}
				r.found(img, bare, x+cx, ly+4.7, sz, ru.w)
				r.str(img, bare, x+cx, ly+4.7, sz, ru.w, c)
			}
			cx += r.widthAt(w, sz, ru.w)
		}
	}
	return n
}

// drawPlan draws the blocks in a column w wide with its top at y, and
// returns how tall they are. With no img it only measures.
func (r *renderer) drawPlan(img *image.RGBA, blocks []block, x, y, w float64) float64 {
	top := y
	y += 4
	body := r.gray(0.86)
	for i := range blocks {
		b := &blocks[i]
		if i > 0 {
			y += 12
			if b.kind == blockItem && blocks[i-1].kind == blockItem {
				y -= 8
			}
			if b.kind == blockFlow || blocks[i-1].kind == blockFlow {
				y += 8
			}
		}
		b.top = y - top
		if img == nil {
			b.words = nil
			r.rec = &b.words
		}
		key := ""
		if b.kind != blockFlow && img != nil {
			key = "text " + blockText(b)
			r.now, r.nth = b, 0
		}
		if key != "" && key == r.sel {
			r.fillRoundRect(img, x-activeInset, y-2, x+w+activeInset, y+b.tall+2, 5, r.gray(0.08))
		}
		switch b.kind {
		case blockPara, blockHead:
			n := r.flowText(img, b.runs, x, y+bodyLine/2, w, bodySize, body)
			y += float64(n) * bodyLine
		case blockItem:
			in := nestedBy(b.depth, w)
			if img != nil {
				mw := r.widthAt(b.mark, bodySize, weightRegular)
				r.str(img, b.mark, x+in+11-mw, y+bodyLine/2+4.7, bodySize, weightRegular, r.gray(0.5))
			}
			n := r.flowText(img, b.runs, x+in+22, y+bodyLine/2, w-in-22, bodySize, body)
			y += float64(n) * bodyLine
		case blockTable:
			y += r.planTable(img, b.table, x, y, w, body)
		case blockFlow:
			f := b.flow
			if f.w == 0 {
				f.layout(r)
			}
			f.k = math.Min(1, w/f.w)
			f.ox, f.oy = math.Max(0, (w-f.w*f.k)/2), y-top
			if img != nil {
				q := *r
				q.scale *= f.k // a chart too wide for the pane is drawn smaller
				q.drawFlow(img, f, (x+f.ox)/f.k, y/f.k)
			}
			y += f.h * f.k
		}
		b.tall = y - top - b.top
		if r.rec = nil; img == nil {
			for i := range b.words {
				w := &b.words[i]
				for k := range w.edges {
					w.edges[k] -= x
				}
				w.y -= top + b.top
			}
		} else if key != "" {
			r.textTags(img, b, x, top+b.top)
			r.now = nil
		}
		if n := r.notes[key]; n > 0 {
			r.badge(img, n, x-indent/2, y-b.tall+bodyLine/2)
		}
	}
	return y - top
}

func (r *renderer) planTable(img *image.RGBA, rows [][][]textRun, x, y, w float64, body color.RGBA) float64 {
	if len(rows) == 0 {
		return 0
	}
	const padX, padY, size = 12.0, 5.0, 13.0
	cols := 0
	for _, row := range rows {
		cols = max(cols, len(row))
	}
	want := make([]float64, cols)
	for _, row := range rows {
		for c, cell := range row {
			cw := 2*padX + 2
			for _, ru := range cell {
				cw += r.widthAt(ru.s, runSize(size, ru.w), weightBold)
			}
			want[c] = math.Max(want[c], cw)
		}
	}
	total := 0.0
	for _, c := range want {
		total += c
	}
	if total > w { // take from the widest columns
		for total > w+0.1 {
			most := 0
			for c := range want {
				if want[c] > want[most] {
					most = c
				}
			}
			want[most]--
			total--
		}
	}
	y0 := y
	var lines []float64
	rec, had := r.rec, 0
	if rec != nil {
		had = len(*rec)
	}
	for i, row := range rows {
		n := 1
		r.rec = nil // only to count the lines
		for c, cell := range row {
			n = max(n, r.flowText(nil, cell, 0, 0, want[c]-2*padX, size, body))
		}
		r.rec = rec
		h := float64(n)*bodyLine + 2*padY
		if img != nil || rec != nil {
			if i == 0 && img != nil {
				r.fillRoundRect(img, x, y, x+total, y+h, 6, r.gray(0.055))
			}
			cx := x
			for c, cell := range row {
				col := body
				if i == 0 {
					col = r.gray(0.6)
				}
				r.flowText(img, cell, cx+padX, y+padY+bodyLine/2, want[c]-2*padX, size, col)
				if rec != nil && len(*rec) > had {
					last := &(*rec)[len(*rec)-1]
					last.space, last.cell = true, true
					for k := had; k < len(*rec); k++ {
						(*rec)[k].row = i
					}
					had = len(*rec)
				}
				cx += want[c]
			}
		}
		y += h
		lines = append(lines, y)
	}
	if img != nil {
		px := 1 / r.scale * math.Max(1, math.Round(r.scale*0.6))
		edge := r.gray(0.17)
		r.fillRing(img, roundRect(x, y0, x+total, y, 6), roundRect(x+px, y0+px, x+total-px, y-px, 6-px), edge)
		for _, ly := range lines[:len(lines)-1] {
			r.fillRect(img, x, ly, x+total, ly+px, edge)
		}
	}
	return y - y0
}

// --- finding ----------------------------------------------------------------

// planText is all of a plan's words.
func planText(blocks []block) string {
	var b strings.Builder
	add := func(runs []textRun) {
		for _, r := range runs {
			b.WriteString(r.s)
		}
		b.WriteString("\n")
	}
	for _, bl := range blocks {
		add(bl.runs)
		for _, row := range bl.table {
			for _, cell := range row {
				add(cell)
			}
		}
		if bl.flow != nil {
			for _, n := range bl.flow.nodes {
				b.WriteString(n.text + "\n")
			}
		}
	}
	return b.String()
}

// planHas says whether every word of query is in the plan. Matching is
// literal: loose matching would find anything in a text this long.
func planHas(blocks []block, query string) bool {
	text := strings.ToLower(planText(blocks))
	words := strings.Fields(strings.ToLower(query))
	for _, w := range words {
		if !strings.Contains(text, w) {
			return false
		}
	}
	return len(words) > 0
}

// found highlights what's being looked for in s, before it's drawn at (x, y).
func (r *renderer) found(img *image.RGBA, s string, x, y, size float64, w weight) {
	low := strings.ToLower(s)
	if len(low) != len(s) {
		return
	}
	for _, q := range r.words {
		for at := 0; ; {
			i := strings.Index(low[at:], q)
			if i < 0 {
				break
			}
			a := at + i
			x0, x1 := x+r.widthAt(s[:a], size, w), x+r.widthAt(s[:a+len(q)], size, w)
			r.fillRoundRect(img, x0-1, y-13, x1+1, y+4, 3, r.tint(0.38))
			at = a + len(q)
		}
	}
}
