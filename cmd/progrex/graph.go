package main

import (
	"cmp"
	"fmt"
	"hash/fnv"
	"image"
	"image/color"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// What the viewer shows around the agent's list: the plan (plan.go), groups
// that are loops or have extra arrows as flowcharts (flow.go), each loop's
// rounds (rounds.go), and the files changed in the repo. They're rows the
// viewer makes up, and are never saved.

type Edge struct {
	To    int    `json:"to"`
	Label string `json:"label,omitempty"`
}

type itemKind int

const (
	kindTask   itemKind = iota
	kindPass            // a round of a loop
	kindFile            // a changed file
	kindNote            // a line of explanation
	kindBar             // a block for each round of a loop
	kindGap             // a line across a card
	kindPlan            // text and flowcharts
	kindRemark          // the user's note on the plan
)

const rowPad = -6.0 // rounds and files sit closer than tasks

// isGraph says whether the group is drawn as a flowchart.
func (g *Group) isGraph() bool {
	if g.Loop != nil {
		return true
	}
	for i := range g.Items {
		if len(g.Items[i].Edges) > 0 {
			return true
		}
	}
	return false
}

// The keys of the sections. The plan's text has its own when there's a graph,
// which starts folded so it doesn't bury it; so do the todos of the graph's
// steps.
const (
	graphKey      = "graph"
	planKey       = "plan"
	planFoldedKey = "plan text"
	todoKey       = "todo"
	partKey       = "todo\x00" // these two start a part's key
	stepTodoKey   = "step\x00" // under a graph, so it starts folded
)

func isPlanKey(key string) bool { return key == planKey || key == planFoldedKey }

// isTodoTitle says whether a group's items go right under the Todo title.
func isTodoTitle(s string) bool {
	return s == "" || strings.EqualFold(s, "todo") || strings.EqualFold(s, "to do")
}

// setKeys names the chart's steps for selecting them.
func (f *flow) setKeys(chart string) {
	f.chart = chart
	for _, n := range f.nodes {
		n.key = "step " + chart + " " + n.id
	}
}

// stepOf is the step a group is the todo of: the one it names, or else the
// one whose text its title is, or starts ("2 MEASURE" for "2 MEASURE: twice").
func (g *Group) stepOf(blocks []block) *flowNode {
	starts := func(s, with string) bool {
		if with == "" || len(s) < len(with) || !strings.EqualFold(s[:len(with)], with) {
			return false
		}
		next, _ := utf8.DecodeRuneInString(s[len(with):])
		return len(s) == len(with) || !unicode.IsLetter(next) && !unicode.IsDigit(next)
	}
	tests := []func(n *flowNode) bool{
		func(n *flowNode) bool { return n.id == g.Title || strings.EqualFold(n.text, g.Title) },
		func(n *flowNode) bool { return starts(n.text, g.Title) },
		func(n *flowNode) bool { return starts(g.Title, n.text) },
	}
	if g.Step != "" {
		tests = []func(n *flowNode) bool{func(n *flowNode) bool { return n.id == g.Step || strings.EqualFold(n.text, g.Step) }}
	}
	for _, is := range tests {
		for _, b := range blocks {
			if b.kind != blockFlow {
				continue
			}
			for _, n := range b.flow.nodes {
				if !n.dummy && is(n) {
					return n
				}
			}
		}
	}
	return nil
}

// count is how many of the group's items are done, as "1 of 3".
func (g *Group) count() string {
	if len(g.Items) == 0 {
		return ""
	}
	done, n := 0, 0
	for i := range g.Items {
		if g.Items[i].Note {
			continue
		}
		n++
		if g.Items[i].Status == StatusDone {
			done++
		}
	}
	return fmt.Sprintf("%d of %d", done, n)
}

// withExtras is l as the viewer shows it, without what's inside folded
// groups. With no folds, everything is open.
func withExtras(l *List, files []changedFile, folds map[string]bool) *List {
	out := &List{NextID: l.NextID, Repo: l.Repo, Plan: l.Plan, active: activeID(l)}
	zero := 0.0
	add := func(g Group, key, note, short string) {
		if g.Title == "" {
			out.Groups = append(out.Groups, g) // no title to fold it by
			return
		}
		g.key = key
		if isFolded(folds, key) {
			p := g.progress()
			g.Progress, g.folded, g.note, g.short = &p, true, note, short
			for i := range g.Items {
				it := &g.Items[i]
				if it.Status == StatusActive {
					g.hidesActive = true
					if g.part {
						g.sub = it.Text // so it still shows what's going on
					}
				}
				g.hidesActive = g.hidesActive || it.kind == kindPlan && activeStep(it.blocks) != nil
			}
			g.Items = nil
		}
		out.Groups = append(out.Groups, g)
	}
	drawn := false     // the plan has a flowchart, which shows the loop too
	var blocks []block // its flowcharts
	if l.Plan != "" {
		title, all := readPlan(l.Plan)
		var text []block
		for _, b := range all {
			if b.kind != blockFlow {
				text = append(text, b)
				continue
			}
			b.flow.setKeys(fmt.Sprint("p", len(blocks)))
			blocks = append(blocks, b)
			drawn = true
			b.flow.round = planRound(l)
			b.flow.trail = l.Trail
			for _, n := range b.flow.nodes {
				n.hint = "no todo"
				if st, ok := l.Steps[n.id]; ok {
					n.state = st
				}
			}
		}
		if n := activeStep(blocks); n != nil {
			h := fnv.New32a()
			h.Write([]byte(n.id))
			out.active += int(h.Sum32()) << 20 // the view follows the plan's steps too
		}
		note := ""
		if n := activeStep(blocks); n != nil {
			note = n.text
		}
		key := planKey
		if drawn || slices.ContainsFunc(l.Groups, func(g Group) bool { return g.isGraph() }) {
			key = planFoldedKey
		}
		add(Group{Title: "Plan", sub: title, Progress: &zero, Items: []Item{{ID: -2, Status: StatusPending, Text: title, kind: kindPlan, blocks: text}}}, key, "", "")
		if drawn {
			add(Group{Title: "Graph", Progress: &zero, Items: []Item{{ID: -1, Status: StatusPending, Text: title, kind: kindPlan, blocks: blocks}}}, graphKey, note, "")
		}
	}

	// Tasks go in one Todo section, with a part for each group: first those
	// that belong to no step of the graph. Without a plan's graph, a loop's
	// items, or ones with arrows, are a graph of their own above it.
	keys := groupKeys(l)
	todo := Group{Title: "Todo"}
	var parts, steps, loops []Group
	n := 0
	for _, b := range blocks {
		b.flow.cards = map[string][]Item{}
		for _, g := range b.flow.counted(l) {
			n++
			b.flow.cards[g.key] = g.roundRows(-700000 - 1000*n)
		}
	}
	own := l.ownLoops(blocks)
	every := Group{} // all of the section's items
	for gi := range l.Groups {
		g := l.Groups[gi]
		key := keys[&l.Groups[gi]]
		var step *flowNode
		if drawn {
			step = g.stepOf(blocks)
		}
		chart := g.isGraph() && !drawn
		if g.Loop != nil {
			of := g.Loop.of()
			rounds := Group{Title: "Rounds", Progress: &zero, Items: g.roundRows(-1000 * (gi + 1)), note: "round " + of, short: of}
			if drawn {
				rounds.Title, rounds.sub = "Loop", g.Title
			}
			rounds.key = "rounds\x00" + key
			if at := own[gi]; at.f != nil { // its rounds open in the graph
				at.f.cards[at.id] = g.roundRows(-800000 - 1000*gi)
				delete(at.f.rounds, at.id)
				if at.f.running(at.id) || len(g.Loop.Passes) > 0 {
					at.f.rounds[at.id] = of
				}
			}
			if chart {
				g.note = "round " + of
				g.chart(gi)
				add(g, key, g.note, of)
				add(rounds, rounds.key, "round "+of+g.Loop.bestSoFar(), of)
				continue
			}
			if own[gi].f == nil {
				loops = append(loops, rounds)
			}
			if step == nil {
				continue // the plan's graph shows its steps
			}
		} else if chart {
			g.note = g.count()
			g.chart(gi)
			add(g, key, g.note, g.note)
			continue
		}
		every.Items = append(every.Items, g.Items...)
		if step == nil && isTodoTitle(g.Title) {
			todo.Items = append(todo.Items, g.Items...)
			continue
		}
		g.note, g.part = g.count(), true
		g.Items = slices.Clone(g.Items)
		for i := range g.Items {
			g.Items[i].in = indent
		}
		if step == nil {
			if g.key = partKey + key; drawn {
				g.key = stepTodoKey + key
			}
			parts = append(parts, g)
			continue
		}
		g.key = stepTodoKey + key
		if g.Title == "" {
			g.Title = step.text
		}
		if len(g.Items) > 0 {
			step.tasks = append(step.tasks, g.Items...)
			t := Group{Items: step.tasks}
			step.hint = "enter: " + t.count() + " done"
		}
		steps = append(steps, g)
	}
	for _, g := range loops {
		of := g.short
		best := ""
		for gi := range l.Groups {
			if g.key == "rounds\x00"+keys[&l.Groups[gi]] {
				best = l.Groups[gi].Loop.bestSoFar()
			}
		}
		add(g, g.key, g.note+best, of)
	}
	parts = append(parts, steps...)
	if len(todo.Items)+len(parts) > 0 {
		todo.note = every.count()
		add(todo, todoKey, todo.note, todo.note)
		if t := &out.Groups[len(out.Groups)-1]; !t.folded {
			for _, g := range parts {
				add(g, g.key, g.note, g.note)
			}
		} else {
			p := every.progress()
			t.Progress = &p
			t.hidesActive = slices.ContainsFunc(every.Items, func(it Item) bool { return it.Status == StatusActive })
		}
	}
	if len(files) > 0 {
		plus, minus, bin := 0, 0, 0
		fg := Group{Title: "Changed files", Progress: &zero}
		for i, f := range files {
			if f.binary {
				bin++ // there's no diff to show: only count them
				continue
			}
			plus, minus = plus+f.added, minus+f.removed
			fg.Items = append(fg.Items, Item{ID: -1000000 - i, Status: StatusPending, Text: f.path, kind: kindFile, pad: rowPad, file: f})
		}
		fg.short = fmt.Sprintf("+%d −%d", plus, minus)
		fg.note = fg.short
		if bin > 0 {
			fg.note += fmt.Sprintf(", %d binary", bin)
		}
		add(fg, "files", fmt.Sprintf("%d changed, %s", len(files), fg.short), fg.short)
	}
	return out
}

// chart turns the group's items into their flowchart.
func (g *Group) chart(gi int) {
	if len(g.Items) == 0 {
		return
	}
	p := g.progress()
	g.Progress = &p
	f := g.flow()
	f.setKeys(fmt.Sprint("g", gi))
	g.Items = []Item{{ID: -10 - gi, Status: StatusPending, Text: g.Title, kind: kindPlan, blocks: []block{{kind: blockFlow, flow: f}}}}
}

// stop is something the user can select: a title, a changed file, or a step
// of a flowchart.
type stop struct {
	row
	key  string
	step *flowNode
	x, y float64 // its center; only steps have an x
	half float64 // half of a step's height
	mid  float64 // the middle of a step's chart
	// A block of the plan's text.
	block *block
	quote string // only these words of it, when that's what is selected
	spans bool   // and they go on into the next blocks
}

// stops are what can be selected, from top to bottom and left to right.
func stops(l *List) (out []stop) {
	rows, _ := layout(l)
	for _, rw := range rows {
		if k := rowKey(rw); k != "" {
			out = append(out, stop{row: rw, key: k, y: rw.center})
		}
		if rw.kind != rowItem || rw.item.kind != kindPlan {
			continue
		}
		for bi := range rw.item.blocks {
			b := &rw.item.blocks[bi]
			if b.kind != blockFlow {
				if t := blockText(b); t != "" {
					out = append(out, stop{row: rw, key: "text " + t, y: rw.center - itemPitch/2 + b.top + b.tall/2, half: b.tall / 2, block: b})
				}
				continue
			}
			f := b.flow
			var in []stop
			nodes := slices.Clone(f.nodes)
			for _, l := range f.loops {
				if l.tag != nil {
					nodes = append(nodes, l.tag)
				}
			}
			for _, n := range nodes {
				if n.dummy {
					continue
				}
				x0, y0 := marginLeft+indent+f.ox, rw.center-itemPitch/2+f.oy
				in = append(in, stop{row: rw, key: n.key, step: n, x: x0 + n.x*f.k, y: y0 + n.y*f.k, half: n.h / 2 * f.k, mid: x0 + f.w/2*f.k})
			}
			slices.SortStableFunc(in, func(a, b stop) int {
				if math.Abs(a.y-b.y) >= 1 {
					return cmp.Compare(a.y, b.y)
				}
				return cmp.Compare(a.x, b.x)
			})
			out = append(out, in...)
		}
	}
	return out
}

// firstStop is where to start when nothing is selected: the running step, or
// else the top.
func firstStop(all []stop) int {
	return max(0, slices.IndexFunc(all, func(s stop) bool { return s.step != nil && s.step.state == StatusActive }))
}

// beside says whether two stops are steps side by side in a chart.
func (s stop) beside(o stop) bool {
	return s.step != nil && o.step != nil && s.item == o.item && math.Abs(s.y-o.y) < 1
}

// nextStop is where going down (1) or up (-1) from all[i] leads: in a chart,
// to the nearest step of the next row.
func nextStop(all []stop, i, d int) int {
	j := i + d
	for j >= 0 && j < len(all) && all[j].beside(all[i]) {
		j += d
	}
	if j < 0 || j >= len(all) {
		return i
	}
	if all[j].step == nil {
		return j
	}
	x := all[i].x
	if all[i].step == nil {
		x = all[j].mid
	}
	best := j
	for k := j; k >= 0 && k < len(all) && all[k].beside(all[j]); k += d {
		if math.Abs(all[k].x-x) < math.Abs(all[best].x-x)-0.5 {
			best = k
		}
	}
	return best
}

func (p palette) good() color.RGBA { return p.green }
func (p palette) bad() color.RGBA  { return p.red }

// ask is the color of a question still to answer.
func (p palette) ask() color.RGBA { return p.yellow }

func (p palette) verdict(v string) color.RGBA {
	switch v {
	case "better", "best":
		return p.good()
	case "worse":
		return p.bad()
	}
	return p.doneText
}

// stroke draws a line through pts, half points wide each side.
func (r *renderer) stroke(img *image.RGBA, col color.RGBA, half float64, pts ...[2]float64) {
	p := r.path(img)
	p.poly2(strokeShape(half, pts))
	p.fill(col)
}

// strokeShape is the outline of a line through pts.
func strokeShape(half float64, pts [][2]float64) [][2]float64 {
	var l, rr [][2]float64
	for i := range pts {
		a, b := pts[max(0, i-1)], pts[min(len(pts)-1, i+1)]
		d := math.Hypot(b[0]-a[0], b[1]-a[1])
		if d == 0 {
			continue
		}
		nx, ny := -(b[1]-a[1])/d*half, (b[0]-a[0])/d*half
		l = append(l, [2]float64{pts[i][0] + nx, pts[i][1] + ny})
		rr = append(rr, [2]float64{pts[i][0] - nx, pts[i][1] - ny})
	}
	if len(l) < 2 {
		return nil
	}
	return append(l, reversed(rr)...)
}

// arrowShape is an arrow's head with its tip at (x, y), pointing along (dx, dy).
func arrowShape(x, y, dx, dy float64) [][2]float64 {
	const long, wide = 5.0, 3.2
	return [][2]float64{{x, y}, {x - dx*long - dy*wide, y - dy*long + dx*wide}, {x - dx*long + dy*wide, y - dy*long - dx*wide}}
}

// poly2 adds a shape wound clockwise, so shapes in one path that overlap
// merge instead of adding up or canceling out.
func (p *pathBuilder) poly2(pts [][2]float64) {
	if len(pts) < 3 {
		return
	}
	area := 0.0
	for i, a := range pts {
		b := pts[(i+1)%len(pts)]
		area += a[0]*b[1] - b[0]*a[1]
	}
	if area < 0 {
		pts = reversed(pts)
	}
	p.poly(pts)
}

// headerExtras draws what sits at the right end of a group's title, which
// starts at tx, and returns how much room it took.
func (r *renderer) headerExtras(img *image.RGBA, g *Group, tx, right, cy float64) float64 {
	for _, note := range []string{g.note, g.short} {
		w := r.textWidth(note, false, 0)
		if note == "" || tx+r.textWidth(g.Title, true, 0)+10+w > right {
			continue // the title matters more
		}
		col := r.pal.doneText
		if strings.HasPrefix(note, "round ") {
			col = r.pal.ink()
		}
		r.text(img, note, right-w, cy+baselineOffset, false, col, 0)
		return w + 10
	}
	return 0
}

// chevron points down at an open group and right at a folded one.
func (r *renderer) chevron(img *image.RGBA, cx, cy float64, folded bool) {
	pts := [][2]float64{{cx - 3.2, cy - 1.6}, {cx, cy + 1.6}, {cx + 3.2, cy - 1.6}}
	if folded {
		pts = [][2]float64{{cx - 1.7, cy - 3.4}, {cx + 1.7, cy}, {cx - 1.7, cy + 3.4}}
	}
	r.stroke(img, r.pal.doneText, 0.75, pts...)
}

// highlight marks the selected row.
func (r *renderer) highlight(img *image.RGBA, left, right, cy, half float64) {
	r.fillRoundRect(img, left-activeInset, cy-half, right+activeInset, cy+half, 5, r.gray(0.08))
}

func (r *renderer) fileRow(img *image.RGBA, it *Item, left, right, cy float64, marks []span) {
	x := right
	put := func(s string, col color.RGBA) {
		x -= r.textWidth(s, false, 0)
		r.text(img, s, x, cy+baselineOffset, false, col, 0)
		x -= 7
	}
	if it.file.removed > 0 {
		put(fmt.Sprintf("−%d", it.file.removed), r.pal.bad())
	}
	if it.file.added > 0 {
		put(fmt.Sprintf("+%d", it.file.added), r.pal.good())
	}
	// The name first, then its folder as far as there's room.
	name, dir := filepath.Base(it.Text), filepath.Dir(it.Text)
	var nm, dm []span
	cut := strings.LastIndexByte(it.Text, '/') + 1
	for _, m := range marks {
		if m.end > cut {
			nm = append(nm, span{max(0, m.start-cut), m.end - cut, m.current})
		}
		if m.start < cut-1 {
			dm = append(dm, span{m.start, min(m.end, cut-1), m.current})
		}
	}
	tx := left + 2
	adv, _ := r.textMarked(img, name, tx, cy+baselineOffset, false, r.pal.text, x-tx, nm)
	if room := x - tx - adv - 7; dir != "." && room > 30 {
		r.textMarked(img, dir, tx+adv+7, cy+baselineOffset, false, r.pal.doneText, room, dm)
	}
}
