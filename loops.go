package main

import (
	"fmt"
	"image"
	"math"
	"slices"
)

// The loops of a flowchart: each has a frame around the steps that repeat,
// with what round it's on, so that it's plain what goes around.

type flowLoop struct {
	head  int          // the step it goes back to
	in    map[int]bool // the steps that repeat
	pad   float64
	label string
	frame [][2]float64 // empty when it would take in a step from outside
	x, y  float64      // where the label starts, and its center line
	last  int          // its last rank
}

const (
	loopPad   = 12.0
	loopLabel = 22.0 // the label's row, over the first step
	loopSize  = 12.5
	loopIcon  = 18.0 // the arrow that goes around, before the label
)

// findLoops collects the steps between each arrow that goes back and where
// it goes. findBacks has to have run.
func (f *flow) findLoops() (loops []*flowLoop) {
	walk := func(from, stop int, next func(e *flowEdge) (at, to int)) map[int]bool {
		seen := map[int]bool{from: true}
		for todo := []int{from}; len(todo) > 0; {
			i := todo[0]
			if todo = todo[1:]; i == stop {
				continue
			}
			for _, e := range f.edges {
				if at, to := next(e); !e.back && at == i && !seen[to] {
					seen[to] = true
					todo = append(todo, to)
				}
			}
		}
		return seen
	}
	for _, e := range f.edges {
		if !e.back {
			continue
		}
		i := slices.IndexFunc(loops, func(l *flowLoop) bool { return l.head == e.to })
		if i < 0 {
			i = len(loops)
			loops = append(loops, &flowLoop{head: e.to, in: map[int]bool{}, label: "Loop"})
		}
		down := walk(e.to, -1, func(e *flowEdge) (int, int) { return e.from, e.to })
		for n := range walk(e.from, e.to, func(e *flowEdge) (int, int) { return e.to, e.from }) {
			if down[n] {
				loops[i].in[n] = true
			}
		}
	}
	for _, l := range loops {
		l.pad = loopPad
		for _, o := range loops {
			if o != l && l.in[o.head] && len(o.in) < len(l.in) {
				l.pad += 8 // it goes around another one
			}
		}
	}
	if len(loops) == 1 && f.round != "" {
		loops[0].label = "Loop, round " + f.round
	}
	for _, l := range loops {
		if n := f.rounds[f.nodes[l.head].id]; n > 0 {
			l.label = fmt.Sprint("Loop, round ", n)
		}
	}
	return loops
}

// frameLoop works out l's frame from where its steps are. It may reach
// further left than the chart did.
func (f *flow) frameLoop(r *renderer, l *flowLoop) {
	head := f.nodes[l.head]
	left := head.x - 12 - r.widthAt(l.label, loopSize, weightBold) - loopIcon - l.pad
	right, bottom := math.Inf(-1), math.Inf(-1)
	rowLeft := map[int]float64{}
	for i := range l.in {
		n := f.nodes[i]
		left, right = math.Min(left, n.x-n.w/2-l.pad), math.Max(right, n.x+n.w/2+l.pad)
		bottom = math.Max(bottom, n.y+n.h/2+l.pad)
		if x, ok := rowLeft[n.rank]; !ok || n.x-n.w/2 < x {
			rowLeft[n.rank] = n.x - n.w/2
		}
		l.last = max(l.last, n.rank)
	}
	for _, e := range f.edges {
		if e.back && l.in[e.from] && l.in[e.to] {
			right = math.Max(right, e.lane+math.Max(l.pad, r.widthAt(e.label, 12, weightRegular)/2+5+l.pad*0.6))
		}
	}
	top := head.y - head.h/2 - l.pad - loopLabel
	l.x, l.y = left+l.pad, top+l.pad*0.6+loopLabel/2
	// Its left edge steps in where a step from outside is beside it.
	edge := map[int]float64{}
	for k := head.rank; k <= l.last; k++ {
		edge[k] = left
	}
	for i, n := range f.nodes {
		if l.in[i] || n.dummy || n.rank < head.rank || n.rank > l.last || n.x+n.w/2 < left || n.x-n.w/2 > right {
			continue
		}
		x, ok := rowLeft[n.rank]
		if ok && n.x > x {
			l.frame = nil
			return
		}
		if !ok {
			x = right
		}
		edge[n.rank] = math.Max(edge[n.rank], (n.x+n.w/2+x)/2)
	}
	row := func(k int) (y float64) { // the middle of the gap under rank k
		a, b := math.Inf(-1), math.Inf(1)
		for _, n := range f.nodes {
			if !n.dummy && n.rank == k {
				a = math.Max(a, n.y+n.h/2)
			}
			if !n.dummy && n.rank == k+1 {
				b = math.Min(b, n.y-n.h/2)
			}
		}
		return (a + b) / 2
	}
	l.frame = [][2]float64{{edge[head.rank], top}, {right, top}, {right, bottom}, {edge[l.last], bottom}}
	for k := l.last - 1; k >= head.rank; k-- {
		if edge[k] != edge[k+1] {
			l.frame = append(l.frame, [2]float64{edge[k+1], row(k)}, [2]float64{edge[k], row(k)})
		}
	}
}

// outline is the loop's frame with its corners rounded, moved by (x0, y0).
func (l *flowLoop) outline(x0, y0 float64) [][2]float64 {
	pts := make([][2]float64, len(l.frame))
	for i, p := range l.frame {
		pts[i] = [2]float64{x0 + p[0], y0 + p[1]}
	}
	return soft(pts, 11)
}

// running says whether the work is inside l.
func (l *flowLoop) running(f *flow) bool {
	for i := range l.in {
		if f.nodes[i].state == StatusActive {
			return true
		}
	}
	return false
}

// loopPanel paints what's behind l.
func (r *renderer) loopPanel(img *image.RGBA, f *flow, l *flowLoop, x0, y0 float64) {
	if len(l.frame) > 0 {
		p := r.path(img)
		p.poly(l.outline(x0, y0))
		if l.running(f) {
			p.fill(r.tint(0.05))
		} else {
			p.fill(r.gray(0.04))
		}
	}
}

// drawLoop draws l's frame and label, stronger while the work is inside it.
func (r *renderer) drawLoop(img *image.RGBA, f *flow, l *flowLoop, x0, y0 float64) {
	line, text := r.gray(0.3), r.gray(0.65)
	if l.running(f) {
		line, text = r.tint(0.45), r.pal.ink()
	}
	if len(l.frame) > 0 {
		pts := l.outline(x0, y0)
		r.stroke(img, line, 0.6, append(pts, pts[0], pts[1])...)
	}
	// An arrow that goes around.
	const rad = 5.0
	cx, cy := x0+l.x+rad, y0+l.y
	p := r.path(img)
	p.poly2(strokeShape(0.85, arc(nil, cx, cy, rad, -math.Pi*0.15, math.Pi*1.5)))
	p.poly2(arrowShape(cx+4.6, cy-rad, 1, 0))
	p.fill(text)
	r.str(img, l.label, x0+l.x+loopIcon, cy+4.4, loopSize, weightBold, text)
}

// soft is a shape with its corners rounded by rad.
func soft(c [][2]float64, rad float64) (out [][2]float64) {
	for i, p := range c {
		a, b := c[(i+len(c)-1)%len(c)], c[(i+1)%len(c)]
		toward := func(q [2]float64) [2]float64 {
			d := math.Hypot(q[0]-p[0], q[1]-p[1])
			t := math.Min(rad, d/2) / math.Max(d, 0.001)
			return [2]float64{p[0] + (q[0]-p[0])*t, p[1] + (q[1]-p[1])*t}
		}
		s, e := toward(a), toward(b)
		out = append(out, bezier(s, [2]float64{(s[0] + 2*p[0]) / 3, (s[1] + 2*p[1]) / 3}, [2]float64{(e[0] + 2*p[0]) / 3, (e[1] + 2*p[1]) / 3}, e)...)
	}
	return out
}

// hasLoop says whether the agent declared a loop.
func (l *List) hasLoop() bool {
	return slices.ContainsFunc(l.Groups, func(g Group) bool { return g.Loop != nil })
}

// planRound says which round the list's loop is on, when it has just one.
func planRound(l *List) (round string) {
	n := 0
	for _, g := range l.Groups {
		if g.Loop != nil {
			n++
			round = fmt.Sprint(g.Loop.of())
		}
	}
	if n != 1 {
		return ""
	}
	return round
}
