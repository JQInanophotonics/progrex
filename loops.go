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
	frame [][2]float64
	left  float64     // how far left the frame goes
	x, y  float64     // where the label starts, and its center line
	last  int         // its last rank
	inner []*flowLoop // the framed ones inside it
	depth int         // how many go around it
	tag   *flowNode   // its label, to select it by; nil before it starts
}

const (
	loopPad   = 12.0
	loopIn    = 8.0  // between its frame and one inside it
	loopLabel = 22.0 // the label's row, over the first step
	loopSize  = 12.5
	loopIcon  = 18.0 // the arrow that goes around, before the label
)

// findLoops collects the steps between each arrow that goes back and where
// it goes, with the loops that start among them. findBacks has to have run.
func (f *flow) findLoops() (loops []*flowLoop) {
	walk := func(from, stop int, next func(e *flowEdge) (at, to int)) map[int]bool {
		seen := map[int]bool{from: true}
		for todo := []int{from}; len(todo) > 0; {
			i := todo[0]
			if todo = todo[1:]; i == stop {
				continue
			}
			for _, e := range f.edges {
				if at, to := next(e); at == i && !seen[to] {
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
	if len(loops) == 1 && f.round != "" {
		loops[0].label = "Loop, round " + f.round
	}
	for _, l := range loops {
		if n := f.rounds[f.nodes[l.head].id]; n != "" {
			l.label = "Loop, round " + n
		}
	}
	return loops
}

// bySize are the loops, the inner ones first.
func (f *flow) bySize() []*flowLoop {
	all := slices.Clone(f.all)
	slices.SortStableFunc(all, func(a, b *flowLoop) int { return len(a.in) - len(b.in) })
	return all
}

// current is the innermost loop the work is in.
func (f *flow) current() *flowLoop {
	for _, l := range f.bySize() {
		for i := range l.in {
			if f.nodes[i].state == StatusActive {
				return l
			}
		}
	}
	return nil
}

// framed picks the loops that get a frame, the inner ones first. Those that
// have a step from outside on their right, or cross another, still have their
// arrow.
func (f *flow) framed() (out []*flowLoop) {
	for _, l := range f.bySize() {
		if f.blocked(l) || slices.ContainsFunc(out, l.crosses) {
			continue
		}
		l.pad = loopPad
		for _, o := range out {
			if l.in[o.head] {
				l.pad = math.Max(l.pad, o.pad+loopIn)
				l.inner = append(l.inner, o)
				o.depth++
			}
		}
		out = append(out, l)
	}
	return out
}

// blocked says whether a step from outside is to the right of one of l's.
func (f *flow) blocked(l *flowLoop) bool {
	for i := range l.in {
		for j, n := range f.nodes {
			if !l.in[j] && !n.dummy && n.rank == f.nodes[i].rank && n.x > f.nodes[i].x {
				return true
			}
		}
	}
	return false
}

// crosses says whether l and o share steps without one being all in the other.
func (l *flowLoop) crosses(o *flowLoop) bool {
	both := 0
	for i := range l.in {
		if o.in[i] {
			both++
		}
	}
	return both > 0 && both < len(l.in) && both < len(o.in)
}

// tagLoop makes l's label something to select, once there's a round to show.
func (f *flow) tagLoop(r *renderer, l *flowLoop) {
	id := f.nodes[l.head].id
	if items := f.cards[id]; len(items) > 0 && f.chart != "" {
		w := loopIcon + r.widthAt(l.label, loopSize, weightBold)
		l.tag = &flowNode{id: id, key: "step " + f.chart + " loop " + id, hint: "enter: rounds", tasks: items, x: l.x + w/2, y: l.y, w: w + 10, h: 17}
	}
}

// labelLeft is how far left l's frame has to go for its label to end before
// the arrow into its first step.
func (f *flow) labelLeft(r *renderer, l *flowLoop) float64 {
	return f.nodes[l.head].x - 12 - r.widthAt(l.label, loopSize, weightBold) - loopIcon - l.pad
}

// frameLoop works out l's frame from where its steps are. It may reach
// further left than the chart did.
func (f *flow) frameLoop(r *renderer, l *flowLoop) {
	head := f.nodes[l.head]
	left := f.labelLeft(r, l)
	right, bottom := math.Inf(-1), math.Inf(-1)
	for i := range l.in {
		n := f.nodes[i]
		left, right = math.Min(left, n.x-n.w/2-l.pad), math.Max(right, n.x+n.w/2+l.pad)
		bottom = math.Max(bottom, n.y+n.h/2+l.pad)
		l.last = max(l.last, n.rank)
	}
	for _, e := range f.edges {
		for _, i := range e.via { // a long arrow from inside, with its label
			if n := f.nodes[i]; l.in[e.from] && n.rank <= l.last {
				left, right = math.Min(left, n.x-n.w/2-loopIn), math.Max(right, n.x+n.w/2+loopIn)
			}
		}
		if !e.back || !l.in[e.from] {
			continue
		}
		reach := math.Inf(-1)
		if l.in[e.to] {
			reach = e.side*e.lane + loopPad
			if !e.atStart {
				reach = math.Max(reach, e.side*e.lane+r.pillWidth(e.label)/2+loopPad*0.6)
			}
		}
		if e.from != e.to && e.label != "" && (e.atStart || !l.in[e.to]) {
			n := f.nodes[e.from]
			reach = math.Max(reach, e.side*n.x+n.w/2+labelStub+r.pillWidth(e.label)+loopIn)
		}
		if e.side < 0 {
			left = math.Min(left, -reach)
		} else {
			right = math.Max(right, reach)
		}
	}
	top := head.y - head.h/2 - l.pad - loopLabel
	for _, o := range l.inner {
		left, right = math.Min(left, o.left-loopIn), math.Max(right, o.frame[1][0]+loopIn)
		bottom = math.Max(bottom, o.frame[2][1]+loopIn)
	}
	// Its left edge steps in where a step from outside is beside it.
	l.left = left
	edge := map[int]float64{}
	for k := head.rank; k <= l.last; k++ {
		edge[k] = left
		in := right
		for i := range l.in {
			if n := f.nodes[i]; n.rank == k {
				in = math.Min(in, n.x-n.w/2)
			}
		}
		for i, n := range f.nodes {
			if !l.in[i] && !n.dummy && n.rank == k && n.x < in && n.x+n.w/2+loopIn > left {
				edge[k] = math.Max(edge[k], (n.x+n.w/2+in)/2)
			}
		}
	}
	under := func(k int) float64 { // just below what's in rank k
		y := math.Inf(-1)
		for _, n := range f.nodes {
			if !n.dummy && n.rank == k {
				y = math.Max(y, n.y+n.h/2)
			}
		}
		return y + flowGapY/2
	}
	l.x, l.y = edge[head.rank]+math.Min(loopPad, math.Max(6, head.x-12-r.widthAt(l.label, loopSize, weightBold)-loopIcon-edge[head.rank])), top+l.pad*0.6+loopLabel/2
	l.frame = [][2]float64{{edge[head.rank], top}, {right, top}, {right, bottom}, {edge[l.last], bottom}}
	for k := l.last - 1; k >= head.rank; k-- {
		if edge[k] != edge[k+1] {
			l.frame = append(l.frame, [2]float64{edge[k+1], under(k)}, [2]float64{edge[k], under(k)})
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

// loopPanel paints what's behind l.
func (r *renderer) loopPanel(img *image.RGBA, f *flow, l *flowLoop, x0, y0 float64) {
	p := r.path(img)
	p.poly(l.outline(x0, y0))
	if l == f.current() {
		p.fill(r.tint(0.05))
	} else {
		p.fill(r.gray(0.04 + 0.03*float64(l.depth)))
	}
}

// drawLoop draws l's frame and label, stronger while the work is inside it.
func (r *renderer) drawLoop(img *image.RGBA, f *flow, l *flowLoop, x0, y0 float64) {
	line, text := r.gray(0.3), r.gray(0.65)
	if l == f.current() {
		line, text = r.tint(0.45), r.pal.ink()
	}
	pts := l.outline(x0, y0)
	r.stroke(img, line, 0.3, append(pts, pts[0], pts[1])...)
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
