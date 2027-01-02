package main

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"regexp"
	"slices"
	"strings"
)

// A plan's flowchart, written in Mermaid ("flowchart TD"), laid out in ranks
// from top to bottom and drawn with the list's own colors and font.

type shape int

const (
	shapeBox shape = iota
	shapeDiamond
	shapeRound
)

type flowNode struct {
	id, text string
	shape    shape
	state    Status // pending, active or done
	lines    []string
	w, h     float64
	x, y     float64 // its center
	rank     int
	dummy    bool // only holds a place for a long arrow
	in, out  int  // how many arrows meet its top and its bottom

	key   string // names it for selecting, with its chart
	hint  string // what's under it when it's selected
	tasks []Item // its todo
	// The rounds of the loop it's in.
	rounds []Item
}

type flowEdge struct {
	from, to int
	label    string
	dashed   bool
	back     bool
	via      []int // the dummies it runs through
	lane     float64
	side     float64 // an arrow back runs on the right (1) or the left (-1)
	atStart  bool    // its label is where it starts, not halfway up
}

type flow struct {
	nodes []*flowNode
	edges []*flowEdge
	w, h  float64
	// Where the plan put it: its top left corner from the plan's, and its scale.
	ox, oy, k float64
	// The arrows followed so far, as "A>B"; nil when nobody kept track.
	trail []string
	all   []*flowLoop
	loops []*flowLoop // those with a frame
	round string      // which round its loop is on, if it's known
	// Or else the round of each loop, by the step it goes back to.
	rounds map[string]string
	// What enter shows on a loop's label, by the same step, and what names it.
	cards map[string][]Item
	chart string
}

// activeStep is the step that's running, if there is one.
func activeStep(blocks []block) *flowNode {
	for _, b := range blocks {
		if b.kind != blockFlow {
			continue
		}
		for _, n := range b.flow.nodes {
			if n.state == StatusActive {
				return n
			}
		}
	}
	return nil
}

// flow is a group's items as a flowchart: each leads to the next, and a loop
// goes back to its first unless an arrow already goes back somewhere.
func (g *Group) flow() *flow {
	f := &flow{}
	if g.Loop != nil {
		f.round = g.Loop.of()
	}
	at := map[int]int{}
	var items []Item // those that are steps; what's inside one opens on its card
	for i := 0; i < len(g.Items); i++ {
		it, in := g.Items[i], subs(g.Items, i)
		if openSubs(g.Items, i) && slices.ContainsFunc(g.Items[i+1:i+1+in], func(s Item) bool { return s.Status == StatusActive }) {
			it.Status = StatusActive
		}
		items = append(items, it)
		i += in
	}
	for i, it := range items {
		at[it.ID] = i
		n := &flowNode{id: fmt.Sprint(it.ID), text: it.Text, state: it.Status}
		if strings.HasSuffix(it.Text, "?") {
			n.shape = shapeDiamond
		}
		k := slices.IndexFunc(g.Items, func(o Item) bool { return o.ID == it.ID })
		if in := subs(g.Items, k); in > 0 {
			n.tasks = slices.Clone(g.Items[k+1 : k+1+in])
			for j := range n.tasks {
				n.tasks[j].Depth--
			}
			n.hint = "enter: details"
			if t := (&Group{Items: n.tasks}).count(); t != "0 of 0" {
				n.hint = "enter: " + t + " done"
			}
		}
		f.nodes = append(f.nodes, n)
		if i > 0 {
			f.edges = append(f.edges, &flowEdge{from: i - 1, to: i})
		}
	}
	back := false
	for i, it := range items {
		for _, e := range it.Edges {
			if to, ok := at[e.To]; ok {
				f.edges = append(f.edges, &flowEdge{from: i, to: to, label: e.Label})
				back = back || to <= i
			}
		}
	}
	if n := len(items); g.Loop != nil && !back && n > 0 {
		e := &flowEdge{from: n - 1, to: 0}
		if n > 1 {
			e.label = "next round"
		}
		f.edges = append(f.edges, e)
	}
	return f
}

// setStep makes node id the running one. The step that was running is done,
// and those after id are still to come: a loop that goes back starts over.
func (f *flow) setStep(steps map[string]Status, id string) {
	f.findBacks()
	if len(steps) == 0 { // start from what the plan itself says
		for _, n := range f.nodes {
			steps[n.id] = n.state
		}
	}
	for k, st := range steps {
		if st == StatusActive {
			steps[k] = StatusDone
		}
	}
	var clear func(int)
	seen := map[int]bool{}
	clear = func(i int) {
		if seen[i] {
			return
		}
		seen[i] = true
		steps[f.nodes[i].id] = StatusPending
		for _, e := range f.edges {
			if e.from == i && !e.back {
				clear(e.to)
			}
		}
	}
	for i, n := range f.nodes {
		if n.id == id {
			clear(i)
		}
	}
	steps[id] = StatusActive
}

// advance makes node id the running one, and keeps the arrows followed to get
// there: those out of the steps that are done, and the one into id. A jump
// without an arrow leaves none. The one that went back to start a round stays
// until that round passes the step it came from.
func (f *flow) advance(l *List, id string) {
	if l.Steps == nil {
		l.Steps = map[string]Status{}
	}
	if len(l.Steps) == 0 {
		for _, n := range f.nodes {
			l.Steps[n.id] = n.state
		}
	}
	for _, n := range f.nodes {
		n.state = l.Steps[n.id]
	}
	f.trail = l.Trail
	from := ""
	for _, n := range f.nodes {
		if n.state == StatusActive {
			from = n.id
		}
	}
	if from == id {
		return
	}
	f.endRound(l, from, id)
	f.setStep(l.Steps, id)
	states := f.edgeStates() // as it was
	loops := f.findLoops()
	l.Trail = nil
	for i, e := range f.edges {
		a, b := f.nodes[e.from].id, f.nodes[e.to].id
		kept := l.Steps[a] == StatusDone
		if e.back {
			kept = !kept && slices.ContainsFunc(loops, func(lp *flowLoop) bool {
				return lp.head == e.to && b != id && slices.ContainsFunc(f.nodes, func(n *flowNode) bool { return n.id == id && lp.in[slices.Index(f.nodes, n)] })
			})
		}
		if states[i] == edgeFollowed && kept || a == from && b == id {
			if t := a + ">" + b; !slices.Contains(l.Trail, t) {
				l.Trail = append(l.Trail, t)
			}
		}
	}
}

// endRound notes that a round of a loop ended, when going from one of its
// steps back to its first, and which way it went.
func (f *flow) endRound(l *List, from, id string) {
	f.findBacks()
	for _, lp := range f.findLoops() {
		if f.nodes[lp.head].id != id {
			continue
		}
		for i := range lp.in {
			if f.nodes[i].id != from {
				continue
			}
			how := f.nodes[i].text
			for _, e := range f.edges {
				if e.from == i && e.to == lp.head && e.label != "" {
					how = e.label
				}
			}
			if l.Rounds == nil {
				l.Rounds = map[string][]string{}
			}
			l.Rounds[id] = append(l.Rounds[id], how)
		}
	}
}

// counted are the chart's loops that have started, with the rounds counted
// from the steps and what the agent said about each.
func (f *flow) counted(l *List) (out []Group) {
	f.findBacks()
	f.rounds = map[string]string{}
	for _, lp := range f.findLoops() {
		head := f.nodes[lp.head]
		ends := l.Rounds[head.id]
		g := Group{Title: head.text, Loop: &Loop{Pass: len(ends) + 1, chart: true, counted: true}}
		running := false
		for i, n := range f.nodes {
			if lp.in[i] {
				g.Items = append(g.Items, Item{Text: n.text, Status: n.state})
				running = running || n.state == StatusActive
			}
		}
		if !running && len(ends) == 0 {
			continue
		}
		for i, how := range ends {
			g.Loop.Passes = append(g.Loop.Passes, Pass{N: i + 1, Change: how})
		}
		g.Loop.running = running
		g.Loop.withNumbers(l.Numbers[head.id], running)
		f.rounds[head.id] = g.Loop.of()
		g.key = head.id
		out = append(out, g)
	}
	return out
}

type edgeState int

const (
	edgeAhead    edgeState = iota // still to come
	edgeNext                      // out of the running step
	edgeFollowed                  // the way here
)

// edgeStates is how far the work is along each arrow. Without a trail it goes
// by the steps: an arrow down from a finished step to one that has started.
func (f *flow) edgeStates() []edgeState {
	f.findBacks()
	out := make([]edgeState, len(f.edges))
	for i, e := range f.edges {
		a, b := f.nodes[e.from], f.nodes[e.to]
		switch {
		case f.trail != nil && slices.Contains(f.trail, a.id+">"+b.id),
			f.trail == nil && !e.back && a.state == StatusDone && (b.state == StatusDone || b.state == StatusActive):
			out[i] = edgeFollowed
		case a.state == StatusActive:
			out[i] = edgeNext
		}
	}
	return out
}

// The part of Mermaid's flowchart syntax that's read: nodes of any shape, all
// the arrows, and labels. Subgraphs and styles are skipped, not drawn.
var (
	flowNodeRE = regexp.MustCompile(`^([\p{L}\p{N}_]+(?:-[\p{L}\p{N}_]+)*)\s*(` + strings.Join([]string{
		`\["[^"]*"\]`, `\("[^"]*"\)`, `\{"[^"]*"\}`,
		`\(\(\([^)]*\)\)\)`, `\(\([^)]*\)\)`, `\(\[[^\]]*\]\)`, `\[\[[^\]]*\]\]`, `\[\([^\]]*\)\]`, `\{\{[^}]*\}\}`,
		`\[[/\\][^\]]*[/\\]\]`, `\[.*?\]`, `\{.*?\}`, `\(.*?\)`, `>[^\]]*\]`}, "|") + `)?(?::::([\w-]+))?`)
	flowLinkRE = regexp.MustCompile(`^\s*(?:` + strings.Join([]string{
		`[<xo]?--\s+([^|>]+?)\s+-{2,}[->xo]?`,
		`[<xo]?-\.\s*([^-.>|][^|>]*?)\s*\.-+>?`,
		`[<xo]?==\s*([^=>|][^|>]*?)\s*={2,}>?`,
		`<?-{2,}>`, `<?-{2,}[xo]\s`, `-{3,}`, `<?-\.+->?`, `<?={2,}>`, `<?={2,}[xo]\s`, `={3,}`, `~{3,}`}, "|") +
		`)\s*(?:\|([^|]*)\|)?\s*`)
	flowBreakRE = regexp.MustCompile(`(?i)<br\s*/?>`)
)

// flowShapes are the brackets around a node's text, longest first.
var flowShapes = []struct {
	open, close string
	shape       shape
}{
	{"(((", ")))", shapeRound}, {"((", "))", shapeRound}, {"([", "])", shapeRound}, {"[[", "]]", shapeBox},
	{"[(", ")]", shapeBox}, {"{{", "}}", shapeBox}, {"[/", "/]", shapeBox}, {"[/", "\\]", shapeBox},
	{"[\\", "\\]", shapeBox}, {"[\\", "/]", shapeBox}, {"{", "}", shapeDiamond}, {"(", ")", shapeRound},
	{"[", "]", shapeBox}, {">", "]", shapeBox},
}

// flowLines splits Mermaid into statements: by line, and by the semicolons
// that aren't inside a node's text. Comments and front matter are left out.
func flowLines(src string) (out []string) {
	src = strings.TrimSpace(src)
	if front, ok := strings.CutPrefix(src, "---\n"); ok {
		if _, rest, ok := strings.Cut(front, "\n---"); ok {
			src = rest
		}
	}
	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "%%") {
			continue
		}
		depth, start, quoted := 0, 0, false
		for i, c := range line {
			switch {
			case c == '"':
				quoted = !quoted
			case quoted:
			case strings.ContainsRune("[({", c):
				depth++
			case strings.ContainsRune("])}", c):
				depth--
			case c == ';' && depth <= 0:
				out = append(out, strings.TrimSpace(line[start:i]))
				start = i + 1
			}
		}
		out = append(out, strings.TrimSpace(line[start:]))
	}
	return slices.DeleteFunc(out, func(s string) bool { return s == "" })
}

// diagramKind is the word a Mermaid diagram starts with, such as flowchart.
func diagramKind(src string) string {
	lines := flowLines(src)
	if len(lines) == 0 {
		return ""
	}
	return strings.Split(strings.Fields(lines[0])[0], "-")[0]
}

// flowSkip says whether a statement is one that isn't drawn.
func flowSkip(line string) bool {
	w := strings.Fields(line)
	switch w[0] {
	case "end":
		return len(w) == 1
	case "flowchart", "flowchart-elk", "graph", "subgraph", "direction", "style", "classDef", "linkStyle", "click", "accTitle:", "accDescr:":
		return len(w) == 1 || !strings.ContainsAny(w[1][:1], "-=<&~") // else it's a node with that name
	}
	return false
}

func parseFlow(src string) *flow {
	f := &flow{}
	at := map[string]int{}
	state := func(i int, class string) {
		if st := Status(class); st == StatusPending || st == StatusActive || st == StatusDone {
			f.nodes[i].state = st
		}
	}
	node := func(id, body, class string) int {
		i, ok := at[id]
		if !ok {
			i = len(f.nodes)
			at[id] = i
			f.nodes = append(f.nodes, &flowNode{id: id, text: id, state: StatusPending})
		}
		for _, s := range flowShapes {
			if len(body) >= len(s.open)+len(s.close) && strings.HasPrefix(body, s.open) && strings.HasSuffix(body, s.close) {
				n := f.nodes[i]
				n.shape = s.shape
				text := strings.TrimSpace(flowBreakRE.ReplaceAllString(body[len(s.open):len(body)-len(s.close)], " "))
				n.text = strings.Trim(text, `"`+"`")
				break
			}
		}
		state(i, class)
		return i
	}
	for _, line := range flowLines(src) {
		if flowSkip(line) {
			continue
		}
		if c, ok := strings.CutPrefix(line, "class "); ok { // class A,B done
			if p := strings.Fields(c); len(p) == 2 {
				for _, id := range strings.Split(p[0], ",") {
					if i, ok := at[id]; ok {
						state(i, p[1])
					}
				}
			}
			continue
		}
		group := func() (out []int) {
			for {
				m := flowNodeRE.FindStringSubmatch(line)
				if m == nil {
					return
				}
				out = append(out, node(m[1], m[2], m[3]))
				line = strings.TrimSpace(line[len(m[0]):])
				if !strings.HasPrefix(line, "&") {
					return
				}
				line = strings.TrimSpace(line[1:])
			}
		}
		from := group()
		for len(from) > 0 {
			m := flowLinkRE.FindStringSubmatch(line)
			if m == nil {
				break
			}
			line = line[len(m[0]):]
			label := strings.Trim(strings.TrimSpace(flowBreakRE.ReplaceAllString(m[1]+m[2]+m[3]+m[4], " ")), `"`)
			dashed := strings.HasPrefix(strings.TrimLeft(m[0], " <xo"), "-.")
			to := group()
			for _, a := range from {
				for _, b := range to {
					f.edges = append(f.edges, &flowEdge{from: a, to: b, label: label, dashed: dashed})
				}
			}
			from = to
		}
	}
	return f
}

const (
	flowSize   = 13.0
	flowLine   = 17.0
	flowPadX   = 14.0
	flowBoxH   = 32.0
	flowMaxTxt = 150.0
	flowGapX   = 26.0
	flowGapY   = 26.0
	flowGapLbl = 46.0 // between ranks with a labeled arrow
	flowLane   = 22.0
)

func (f *flow) layout(r *renderer) {
	for _, n := range f.nodes {
		n.lines = r.wrapPlain(n.text, flowSize, flowMaxTxt)
		tw := 0.0
		for _, l := range n.lines {
			tw = math.Max(tw, r.widthAt(l, flowSize, weightBold)) // as when it's running
		}
		extra := float64(len(n.lines)-1) * flowLine
		switch n.shape {
		case shapeDiamond:
			n.h = 56 + extra*1.7
			n.w = 2 * (tw/2/(1-(8+extra/2)/(n.h/2)) + 3)
		default:
			n.w, n.h = tw+2*flowPadX, flowBoxH+extra
			switch n.state {
			case StatusDone:
				n.w += 17 // its check
			case StatusActive:
				n.w += dotsGap + dotsW
			}
			n.w = math.Max(n.w, 84)
		}
	}
	f.findBacks()
	f.all = f.findLoops()
	f.arrange(r)
}

// findBacks marks the arrows that close a loop: they go around the side,
// and the rest go down.
func (f *flow) findBacks() {
	seen := make([]int, len(f.nodes))
	var walk func(int)
	walk = func(i int) {
		seen[i] = 1
		for _, e := range f.edges {
			if e.from != i {
				continue
			}
			if seen[e.to] == 1 {
				e.back = true
			} else if seen[e.to] == 0 {
				walk(e.to)
			}
		}
		seen[i] = 2
	}
	for i := range f.nodes {
		if seen[i] == 0 {
			walk(i)
		}
	}
}

func (f *flow) arrange(r *renderer) {
	for range f.nodes {
		for _, e := range f.edges {
			if !e.back {
				f.nodes[e.to].rank = max(f.nodes[e.to].rank, f.nodes[e.from].rank+1)
			}
		}
	}
	type link struct{ a, b int }
	var links []link
	for _, e := range f.edges {
		if e.back {
			continue
		}
		f.nodes[e.from].out++
		f.nodes[e.to].in++
		prev := e.from
		for k := f.nodes[e.from].rank + 1; k < f.nodes[e.to].rank; k++ {
			f.nodes = append(f.nodes, &flowNode{dummy: true, rank: k, w: 6})
			if len(e.via) == 0 { // its label goes here, clear of the steps beside it
				f.nodes[len(f.nodes)-1].w = math.Max(6, r.pillWidth(e.label))
			}
			e.via = append(e.via, len(f.nodes)-1)
			links = append(links, link{prev, len(f.nodes) - 1})
			prev = len(f.nodes) - 1
		}
		links = append(links, link{prev, e.to})
	}
	var ranks [][]int
	for i, n := range f.nodes {
		for len(ranks) <= n.rank {
			ranks = append(ranks, nil)
		}
		ranks[n.rank] = append(ranks[n.rank], i)
	}
	near := make([][]int, len(f.nodes))
	for _, l := range links {
		near[l.a] = append(near[l.a], l.b)
		near[l.b] = append(near[l.b], l.a)
	}
	place := func(rank []int) { // side by side, centered on 0
		w := -flowGapX
		for _, i := range rank {
			w += f.nodes[i].w + flowGapX
		}
		x := -w / 2
		for _, i := range rank {
			f.nodes[i].x = x + f.nodes[i].w/2
			x += f.nodes[i].w + flowGapX
		}
	}
	for _, rk := range ranks {
		place(rk)
	}
	want := func(i int) float64 {
		if len(near[i]) == 0 {
			return f.nodes[i].x
		}
		s := 0.0
		for _, j := range near[i] {
			s += f.nodes[j].x
		}
		return s / float64(len(near[i]))
	}
	round := make([]int, len(f.nodes))
	for _, e := range f.edges {
		if e.back {
			round[e.from], round[e.to] = 1, 1
		}
	}
	for sweep := 0; sweep < 12; sweep++ { // order each rank by where its neighbors are
		for _, rk := range ranks {
			slices.SortStableFunc(rk, func(a, b int) int {
				if round[a] != round[b] { // next to where the arrow back runs
					return round[a] - round[b]
				}
				if d := want(a) - want(b); math.Abs(d) > 0.01 {
					return int(math.Copysign(1, d))
				}
				return 0
			})
			place(rk)
		}
	}
	for it := 0; it < 200; it++ { // then pull everything straight, keeping the gaps
		for k := range ranks {
			rk := ranks[k]
			if it%2 == 1 {
				rk = ranks[len(ranks)-1-k]
			}
			// Isotonic regression: the closest positions that don't overlap.
			type block struct {
				sum, n float64
				steps  int
			}
			var bl []block
			off := make([]float64, len(rk))
			for q := range rk {
				if q > 0 {
					off[q] = off[q-1] + (f.nodes[rk[q-1]].w+f.nodes[rk[q]].w)/2 + flowGapX
				}
				bl = append(bl, block{(want(rk[q]) - off[q]) * float64(max(1, len(near[rk[q]]))), float64(max(1, len(near[rk[q]]))), 1})
				for len(bl) > 1 && bl[len(bl)-2].sum/bl[len(bl)-2].n > bl[len(bl)-1].sum/bl[len(bl)-1].n {
					l := bl[len(bl)-1]
					bl = bl[:len(bl)-1]
					bl[len(bl)-1].sum += l.sum
					bl[len(bl)-1].n += l.n
					bl[len(bl)-1].steps += l.steps
				}
			}
			q := 0
			for _, b := range bl {
				for c := 0; c < b.steps; c++ {
					f.nodes[rk[q]].x = b.sum/b.n + off[q]
					q++
				}
			}
		}
	}
	for _, e := range f.edges {
		e.side = f.backSide(e)
	}
	f.loops = f.framed()
	f.makeRoom(r, ranks)
	y := 0.0
	for _, l := range f.loops {
		if f.nodes[l.head].rank == 0 {
			y = l.pad + loopLabel
		}
	}
	for k, rk := range ranks {
		h, gap := 0.0, flowGapY
		for _, i := range rk {
			h = math.Max(h, f.nodes[i].h)
		}
		for _, e := range f.edges {
			if !e.back && e.label != "" && f.nodes[e.from].rank == k {
				gap = flowGapLbl
			}
		}
		for _, l := range f.loops {
			if f.nodes[l.head].rank == k+1 {
				gap += l.pad + loopLabel - 8
			}
			last := 0
			for i := range l.in {
				last = max(last, f.nodes[i].rank)
			}
			if last == k {
				gap += l.pad - 4
			}
		}
		for _, i := range rk {
			f.nodes[i].y = y + h/2
		}
		y += h
		if k < len(ranks)-1 {
			y += gap
		}
	}
	f.h = y
	// Lanes for the arrows that go back, the inner loops' first: each clear of
	// the steps, labels, lanes and frames it passes. They're worked out as if
	// they were all on the right.
	var backs []*flowEdge
	for _, e := range f.edges {
		if e.back {
			backs = append(backs, e)
		}
	}
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, n := range f.nodes {
		lo, hi = math.Min(lo, n.x-n.w/2), math.Max(hi, n.x+n.w/2)
	}
	var laid []*flowEdge
	for _, l := range f.bySize() {
		var own []*flowEdge
		for _, e := range backs {
			if e.to == l.head {
				own = append(own, e)
			}
		}
		slices.SortStableFunc(own, func(a, b *flowEdge) int { return f.nodes[a.from].rank - f.nodes[b.from].rank })
		for _, e := range own {
			e.atStart = len(backs) > 1 && e.from != e.to && e.label != ""
			a, b := f.nodes[e.to].rank, f.nodes[e.from].rank
			lane := math.Inf(-1)
			for _, n := range f.nodes {
				if n.rank >= a && n.rank <= b {
					lane = math.Max(lane, e.side*n.x+n.w/2+flowLane)
				}
			}
			for _, o := range backs {
				if from := f.nodes[o.from]; o.side == e.side && from.rank >= a && from.rank <= b && len(backs) > 1 && o.from != o.to {
					lane = math.Max(lane, e.side*from.x+from.w/2+labelStub+r.pillWidth(o.label)+flowLane*0.7)
				}
			}
			for _, o := range laid {
				if o.side == e.side && f.nodes[o.to].rank <= b && f.nodes[o.from].rank >= a {
					lane = math.Max(lane, e.side*o.lane+flowLane*0.8)
				}
			}
			for _, o := range f.loops {
				if len(o.frame) > 0 && f.nodes[o.head].rank <= b && o.last >= a {
					edge := o.frame[1][0]
					if e.side < 0 {
						edge = -o.left
					}
					lane = math.Max(lane, edge+loopIn+2)
				}
			}
			e.lane = e.side * lane
			reach := lane + 4
			if !e.atStart {
				reach = lane + r.pillWidth(e.label)/2 + 3
			}
			lo, hi = math.Min(lo, e.side*reach), math.Max(hi, e.side*reach)
			laid = append(laid, e)
		}
		if slices.Contains(f.loops, l) {
			f.frameLoop(r, l)
			lo, hi, f.h = math.Min(lo, l.left), math.Max(hi, l.frame[1][0]), math.Max(f.h, l.frame[2][1])
		}
	}
	for _, n := range f.nodes {
		n.x -= lo
	}
	for _, l := range f.loops {
		l.x -= lo
		f.tagLoop(r, l)
		for i := range l.frame {
			l.frame[i][0] -= lo
		}
	}
	for _, e := range backs {
		e.lane -= lo
	}
	loops := f.bySize()
	for i, n := range f.nodes { // each step shows the rounds of the loop it's in
		if at := slices.IndexFunc(loops, func(l *flowLoop) bool { return l.in[i] }); at >= 0 {
			n.rounds = f.cards[f.nodes[loops[at].head].id]
		}
		if len(n.rounds) > 0 && len(n.tasks) == 0 && n.hint != "" {
			n.hint = "enter: rounds"
		}
	}
	f.w = hi - lo
}

// labelStub is how much of an arrow shows before a label at its start.
const labelStub = 10.0

// pillWidth is how wide an arrow's label is with what's around it.
func (r *renderer) pillWidth(label string) float64 {
	if label == "" {
		return 0
	}
	return r.widthAt(label, 12, weightRegular) + 10
}

// makeRoom moves the steps to the left of a loop a little further out, when
// that lets its frame be a plain box.
func (f *flow) makeRoom(r *renderer, ranks [][]int) {
	for _, l := range f.loops {
		left := f.labelLeft(r, l)
		for i, n := range f.nodes {
			if l.holds(i) {
				left = math.Min(left, n.x-n.w/2-l.pad)
			}
		}
		for _, rk := range ranks {
			first := slices.IndexFunc(rk, l.holds)
			if first < 1 {
				continue
			}
			n := f.nodes[rk[first-1]]
			if by := n.x + n.w/2 + loopPad - left; by > 0 && by < 120 {
				for _, i := range rk[:first] {
					f.nodes[i].x -= by
				}
			}
		}
	}
}

// backSide is the side an arrow back runs on: the right, unless it would go
// through a step beside the ones it joins and the left is free.
func (f *flow) backSide(e *flowEdge) float64 {
	free := func(side float64) bool {
		for _, i := range []int{e.from, e.to} {
			for j, n := range f.nodes {
				if j != i && !n.dummy && n.rank == f.nodes[i].rank && (n.x-f.nodes[i].x)*side > 0 {
					return false
				}
			}
		}
		return true
	}
	if !free(1) && free(-1) {
		return -1
	}
	return 1
}

// sidePort is where an arrow back meets n's side, dy above its middle.
func (n *flowNode) sidePort(side, dy float64) (float64, float64) {
	w := n.w / 2
	if n.shape == shapeDiamond {
		w *= 1 - dy/(n.h/2)
	}
	return n.x + side*w, n.y - dy
}

// port is where an arrow meets n's bottom (or top) edge when it's headed for x.
func (n *flowNode) port(x float64, bottom bool) (float64, float64) {
	dir := -1.0
	if bottom {
		dir = 1
	}
	if n.dummy {
		return n.x, n.y
	}
	px := n.x
	if bottom && n.out > 1 || !bottom && n.in > 1 { // apart, so they don't pile up
		px += math.Max(-n.w*0.2, math.Min(n.w*0.2, (x-n.x)*0.35))
	}
	h := n.h / 2
	if n.shape == shapeDiamond {
		h *= 1 - math.Abs(px-n.x)/(n.w/2)
	}
	return px, n.y + dir*h
}

func bezier(p0, p1, p2, p3 [2]float64) (out [][2]float64) {
	const steps = 28
	for i := 0; i <= steps; i++ {
		t := float64(i) / steps
		u := 1 - t
		a, b, c, d := u*u*u, 3*u*u*t, 3*u*t*t, t*t*t
		out = append(out, [2]float64{a*p0[0] + b*p1[0] + c*p2[0] + d*p3[0], a*p0[1] + b*p1[1] + c*p2[1] + d*p3[1]})
	}
	return out
}

func (r *renderer) gray(t float64) color.RGBA {
	return mix(r.pal.bg, r.pal.text, t)
}

func (r *renderer) drawFlow(img *image.RGBA, f *flow, x0, y0 float64) {
	loops := slices.Clone(f.loops)
	slices.Reverse(loops) // the outer ones first
	for _, l := range loops {
		r.loopPanel(img, f, l, x0, y0)
	}
	for _, l := range f.loops {
		r.drawLoop(img, f, l, x0, y0)
	}
	done, again := r.pal.good(), r.pal.bad()
	pill := func(s string, cx, cy float64, at edgeState, back bool) {
		w := r.widthAt(s, 12, weightRegular)
		fill, text := r.gray(0.03), r.gray(0.8)
		switch {
		case back && at == edgeFollowed:
			fill, text = r.solid(again, 0.18), again
		case back && at == edgeNext:
			fill, text = r.solid(r.pal.accent, 0.18), r.pal.ink()
		case at == edgeFollowed:
			fill, text = r.solid(done, 0.2), done
		}
		r.fillRoundRect(img, cx-w/2-5, cy-7.5, cx+w/2+5, cy+7.5, 7.5, fill)
		r.str(img, s, cx-w/2, cy+4.2, 12, weightRegular, text)
	}
	type tag struct {
		s    string
		x, y float64
		at   edgeState
		back bool
	}
	var tags []tag
	// Each kind of arrow is one path, so crossings don't show as spots.
	kinds := []struct {
		half float64
		col  color.RGBA
		path *pathBuilder
	}{
		edgeAhead:    {0.85, r.gray(0.6), r.path(img)},
		edgeNext:     {1.1, r.pal.accent, r.path(img)},
		edgeFollowed: {1.3, done, r.path(img)},
		// The same three for arrows that go back: red once it had to.
		edgeFollowed + 1 + edgeAhead:    {0.85, r.gray(0.6), r.path(img)},
		edgeFollowed + 1 + edgeNext:     {1.1, r.pal.accent, r.path(img)},
		edgeFollowed + 1 + edgeFollowed: {1.3, again, r.path(img)},
	}
	states := f.edgeStates()
	var at edgeState
	var back bool
	var lines *pathBuilder
	// draw adds an arrow's line, broken around its label.
	draw := func(pts [][2]float64, label string, lx, ly float64) {
		half := r.widthAt(label, 12, weightRegular)/2 + 6
		var part [][2]float64
		for _, p := range evenly(pts) {
			if label != "" && math.Abs(p[0]-lx) < half && math.Abs(p[1]-ly) < 9 {
				lines.poly2(strokeShape(kinds[at].half, part))
				part = nil
				continue
			}
			part = append(part, p)
		}
		lines.poly2(strokeShape(kinds[at].half, part))
		if label != "" {
			tags = append(tags, tag{label, lx, ly, at, back})
		}
	}
	for i, e := range f.edges {
		at = states[i]
		back = e.back
		k := at
		if back {
			k += edgeFollowed + 1
		}
		lines = kinds[k].path
		a, b := f.nodes[e.from], f.nodes[e.to]
		if e.back {
			rad, up, s := 12.0, 0.0, e.side
			for _, o := range f.edges { // apart from one that leaves there
				if o.back && o.from == e.to && o.to != o.from && o.side == s && e.from != e.to {
					up = 9
				}
			}
			ax, ay := a.sidePort(s, 0)
			bx, by := b.sidePort(s, up)
			ax, ay, bx, by, lx := x0+ax, y0+ay, x0+bx, y0+by, x0+e.lane
			if e.from == e.to {
				rad, ay, by = 8, ay+8, by-8
			}
			pts := [][2]float64{{ax - s*0.8, ay}}
			pts = append(pts, bezier([2]float64{lx - s*rad, ay}, [2]float64{lx - s*rad*0.4, ay}, [2]float64{lx, ay - rad*0.4}, [2]float64{lx, ay - rad})...)
			pts = append(pts, bezier([2]float64{lx, by + rad}, [2]float64{lx, by + rad*0.4}, [2]float64{lx - s*rad*0.4, by}, [2]float64{lx - s*rad, by})...)
			pts = append(pts, [2]float64{bx + s*6.5, by})
			if e.atStart {
				draw(pts, e.label, ax+s*(labelStub+r.pillWidth(e.label)/2), ay)
			} else {
				draw(pts, e.label, lx, (ay+by)/2)
			}
			lines.poly2(arrowShape(bx+s*1.5, by, -s, 0))
			continue
		}
		stops := append([]int{e.from}, append(slices.Clone(e.via), e.to)...)
		var pts [][2]float64
		var lx, ly float64
		for i := 0; i+1 < len(stops); i++ {
			p, q := f.nodes[stops[i]], f.nodes[stops[i+1]]
			px, py := p.port(q.x, true)
			qx, qy := q.port(p.x, false)
			if math.Abs(px-qx) < 1.5 && !p.dummy {
				px = qx // nearly straight reads as crooked
				_, py = p.port(p.x, true)
			}
			if !q.dummy {
				qy -= 6.5 // where its head starts
			}
			end := qy
			for _, l := range f.loops { // straight down past the loop's label
				if l.head == stops[i+1] && !l.in[e.from] {
					qy = math.Min(qy, l.frame[0][1])
				}
			}
			m := (py + qy) / 2
			pts = append(pts, bezier([2]float64{x0 + px, y0 + py}, [2]float64{x0 + px, y0 + m}, [2]float64{x0 + qx, y0 + m}, [2]float64{x0 + qx, y0 + qy})...)
			if i == 0 {
				lx, ly = x0+(px+qx)/2, y0+m
				if q.dummy {
					lx, ly = x0+qx, y0+qy
				}
			}
			pts = append(pts, [2]float64{x0 + qx, y0 + end})
		}
		draw(pts, e.label, lx, ly)
		end := pts[len(pts)-1]
		lines.poly2(arrowShape(end[0], end[1]+5, 0, 1))
	}
	for _, k := range kinds {
		k.path.fill(k.col)
	}
	for _, n := range f.nodes {
		if !n.dummy {
			r.flowBox(img, n, x0+n.x, y0+n.y)
		}
	}
	for _, n := range f.nodes {
		if at := r.notes[n.key]; at > 0 && !n.dummy {
			dx, dy := n.w/2-4, n.h/2
			if n.shape == shapeDiamond { // on its edge, halfway
				dx, dy = n.w/4, n.h/4
			}
			r.badge(img, at, x0+n.x+dx, y0+n.y-dy)
		}
	}
	for _, t := range tags {
		pill(t.s, t.x, t.y, t.at, t.back)
	}
	for _, l := range f.loops {
		if n := l.tag; n != nil && n.key == r.sel { // its hint goes over it, off the step under it
			cx, cy := x0+n.x, y0+n.y
			r.fillRing(img, n.outline(cx, cy, -1.6), n.outline(cx, cy, 0), r.pal.accent)
			if !r.peek {
				r.hint(img, n.hint, cx, cy-n.h/2-11)
			}
		}
	}
	for _, n := range f.nodes {
		if n.key != "" && n.key == r.sel {
			r.selectedStep(img, n, x0+n.x, y0+n.y)
		}
	}
}

// outline is the step's shape around (cx, cy), in points inside its edge.
func (n *flowNode) outline(cx, cy, in float64) [][2]float64 {
	w, h := n.w/2-in, n.h/2-in
	switch n.shape {
	case shapeDiamond:
		w, h = n.w/2-in*1.6, n.h/2-in*1.25
		return softDiamond(cx, cy, w, h, 4)
	case shapeRound:
		return roundRect(cx-w, cy-h, cx+w, cy+h, h)
	}
	return roundRect(cx-w, cy-h, cx+w, cy+h, 7-in)
}

// selectedStep puts a ring around a step, and what enter does under it.
func (r *renderer) selectedStep(img *image.RGBA, n *flowNode, cx, cy float64) {
	r.fillRing(img, n.outline(cx, cy, -4.5), n.outline(cx, cy, -2.7), r.pal.accent)
	if say := n.hint; say != "" && !r.peek && r.edit == nil {
		if r.waits {
			say = "c: comment"
			if len(n.tasks) > 0 {
				say += ", enter: todo"
			}
		}
		r.hint(img, say, cx, cy+n.h/2+4)
	}
}

// hint is a small label centered at (cx, cy), saying what a key does.
func (r *renderer) hint(img *image.RGBA, s string, cx, cy float64) {
	w := r.widthAt(s, 12, weightBold)
	r.fillRoundRect(img, cx-w/2-8, cy-9, cx+w/2+8, cy+9, 9, r.pal.accent)
	r.str(img, s, cx-w/2, cy+4.2, 12, weightBold, r.pal.check)
}

func (r *renderer) flowBox(img *image.RGBA, n *flowNode, cx, cy float64) {
	fill, edge, text, wide, bold := r.gray(0.03), r.gray(0.5), r.pal.text, 1.0, weightRegular
	if n.shape == shapeDiamond {
		fill, edge = r.wash(r.pal.ask(), 0.14), r.pal.ask()
	}
	switch n.state {
	case StatusDone:
		fill, edge = r.wash(r.pal.good(), 0.14), r.pal.good()
	case StatusActive:
		fill, edge, text, bold = r.pal.accent, r.pal.accent, r.pal.check, weightBold
		r.glow(img, n.stepGlow(cx, cy), glowEdge)
	}
	outline := func(in float64) [][2]float64 { return n.outline(cx, cy, in) }
	p := r.path(img)
	p.poly(outline(0))
	p.fill(fill)
	r.fillRing(img, outline(0), outline(wide), edge)
	shift, up := 0.0, 0.0
	if n.shape != shapeDiamond && n.state == StatusDone {
		x := cx - n.w/2 + 13
		r.stroke(img, r.pal.good(), 0.8, [2]float64{x, cy + 0.3}, [2]float64{x + 2.8, cy + 3.1}, [2]float64{x + 8, cy - 3.2})
		shift = 8.5
	}
	if n.state == StatusActive {
		if shift = -(dotsGap + dotsW) / 2; n.shape == shapeDiamond {
			shift, up = 0, 5
		}
		if r.dots {
			dx, dy := r.stepDots(n)
			r.workDots(img, cx+dx, cy+dy, 3, r.pal.check)
		}
	}
	for i, l := range n.lines {
		w := r.widthAt(l, flowSize, bold)
		y := cy - up + 4.6 + (float64(i)-float64(len(n.lines)-1)/2)*flowLine
		marks := *r
		if n.state == StatusActive { // the accent wouldn't show on itself
			marks.pal.accent, marks.pal.bg = r.pal.check, r.pal.accent
		}
		marks.found(img, l, cx-w/2+shift, y, flowSize, bold)
		r.str(img, l, cx-w/2+shift, y, flowSize, bold, text)
	}
}

// evenly is pts with more points between them, about a point apart.
func evenly(pts [][2]float64) (out [][2]float64) {
	for i, p := range pts {
		if i > 0 {
			a := pts[i-1]
			n := int(math.Hypot(p[0]-a[0], p[1]-a[1]))
			for k := 1; k < n; k++ {
				t := float64(k) / float64(n)
				out = append(out, [2]float64{a[0] + (p[0]-a[0])*t, a[1] + (p[1]-a[1])*t})
			}
		}
		out = append(out, p)
	}
	return out
}

// softDiamond is a diamond with its corners rounded by rad.
func softDiamond(cx, cy, w, h, rad float64) [][2]float64 {
	return soft([][2]float64{{cx, cy - h}, {cx + w, cy}, {cx, cy + h}, {cx - w, cy}}, rad)
}
