package main

import (
	"image"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const planSrc = "# Lower the floor\n\nChange **one** setting, keep `cache`\nthe same.\n\n1. First\n2. Second\n\n| A | B |\n|---|---|\n| x | **y** |\n\n" +
	"```mermaid\nflowchart TD\n  A[Load] --> B[Change]\n  B --> C{Lower?}\n  C -->|yes| D[Keep]\n  C -- no --> E[Undo]\n  D & E --> F{Goal?}\n  F -->|no| B\n  F -->|yes| G([Write up])\n  A -.-> G\n```\n"

func planFlow(t *testing.T) *flow {
	t.Helper()
	_, blocks := parsePlan(planSrc)
	for _, b := range blocks {
		if b.kind == blockFlow {
			return b.flow
		}
	}
	t.Fatal("no flowchart")
	return nil
}

func TestParsePlan(t *testing.T) {
	title, b := parsePlan(planSrc)
	if title != "Lower the floor" || len(b) != 5 || b[0].kind != blockPara || b[1].mark != "1" || len(b[3].table) != 2 || b[4].kind != blockFlow {
		t.Fatalf("title %q, blocks %+v", title, b)
	}
	if b[0].runs[1] != (textRun{"one", weightBold}) || b[0].runs[3] != (textRun{"cache", weightMono}) {
		t.Errorf("runs = %+v", b[0].runs)
	}
	f := b[4].flow
	if len(f.nodes) != 7 || len(f.edges) != 9 {
		t.Fatalf("%d nodes, %d arrows", len(f.nodes), len(f.edges))
	}
	if f.nodes[2].shape != shapeDiamond || f.nodes[6].shape != shapeRound && f.nodes[5].shape != shapeRound {
		t.Error("shapes are wrong")
	}
	if e := f.edges[3]; e.label != "no" {
		t.Errorf("label = %q", e.label)
	}
}

// Nothing may overlap, and every arrow but the loop's goes down.
func TestFlowLayout(t *testing.T) {
	fonts, err := loadFonts()
	if err != nil {
		t.Fatal(err)
	}
	f := planFlow(t)
	f.layout(&renderer{fonts: fonts, scale: 2, pal: lightPalette})
	backs := 0
	for _, e := range f.edges {
		if e.back {
			backs++
		} else if f.nodes[e.to].y <= f.nodes[e.from].y {
			t.Errorf("%s to %s goes up", f.nodes[e.from].id, f.nodes[e.to].id)
		}
	}
	if backs != 1 {
		t.Errorf("%d arrows go back, want 1", backs)
	}
	for i, a := range f.nodes {
		if a.x-a.w/2 < -0.5 || a.x+a.w/2 > f.w+0.5 {
			t.Errorf("%s sticks out", a.id)
		}
		for _, b := range f.nodes[i+1:] {
			if math.Abs(a.x-b.x) < (a.w+b.w)/2 && math.Abs(a.y-b.y) < (a.h+b.h)/2 {
				t.Errorf("%s and %s overlap", a.id, b.id)
			}
		}
	}
}

func TestSteps(t *testing.T) {
	steps := map[string]Status{}
	do := func(id string) { planFlow(t).setStep(steps, id) }
	for _, id := range []string{"A", "B", "C", "E", "F"} {
		do(id)
	}
	if steps["A"] != StatusDone || steps["E"] != StatusDone || steps["D"] != StatusPending || steps["F"] != StatusActive {
		t.Errorf("after one round: %v", steps)
	}
	do("B") // the next round
	if steps["A"] != StatusDone || steps["B"] != StatusActive || steps["C"] != StatusPending || steps["F"] != StatusPending {
		t.Errorf("going back: %v", steps)
	}
}

// The way here is marked arrow by arrow, a loop going back included.
func TestTrail(t *testing.T) {
	l := &List{}
	do := func(id string) { planFlow(t).advance(l, id) }
	for _, id := range []string{"A", "B", "C", "E", "F"} {
		do(id)
	}
	if got := strings.Join(l.Trail, " "); got != "A>B B>C C>E E>F" {
		t.Errorf("after one round: %s", got)
	}
	do("B")
	if got := strings.Join(l.Trail, " "); got != "A>B F>B" {
		t.Errorf("going back: %s", got)
	}
	do("C")
	if got := strings.Join(l.Trail, " "); got != "A>B B>C F>B" {
		t.Errorf("after going back: %s", got)
	}
	do("C") // again changes nothing
	f := planFlow(t)
	f.trail = l.Trail
	for _, n := range f.nodes {
		n.state = l.Steps[n.id]
	}
	for i, st := range f.edgeStates() {
		a, b := f.nodes[f.edges[i].from].id, f.nodes[f.edges[i].to].id
		want := edgeAhead
		switch {
		case a+b == "AB" || a+b == "BC" || a+b == "FB":
			want = edgeFollowed
		case a == "C":
			want = edgeNext
		}
		if st != want {
			t.Errorf("%s to %s is %v, want %v", a, b, st, want)
		}
	}
	if f.trail = nil; f.edgeStates()[0] != edgeFollowed {
		t.Error("without a trail, the steps should tell")
	}
}

func TestStepCommandAndPlanInView(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	plan := filepath.Join(t.TempDir(), "p.md")
	os.WriteFile(plan, []byte(planSrc), 0o644)
	do := func(args ...string) error { return run(append([]string{"--list", "l"}, args...)) }
	if err := do("step", "B"); err == nil {
		t.Error("a step with no plan was accepted")
	}
	for _, args := range [][]string{{"add", "todo"}, {"plan", plan}, {"step", "load"}, {"step", "B"}} {
		if err := do(args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	if err := do("step", "Z"); err == nil {
		t.Error("a step that isn't there was accepted")
	}
	l, _ := loadList(listPath("l"))
	v := withExtras(l, nil, map[string]bool{})
	v = withExtras(l, nil, nil)
	n := activeStep(v.Groups[1].Items[0].blocks)
	if v.Groups[1].Title != "Graph" || v.Groups[0].Title != "Plan" || planHas(v.Groups[1].Items[0].blocks, "one") || n == nil || n.id != "B" {
		t.Fatalf("groups %+v, step %+v", v.Groups, n)
	}
	before := activeID(v)
	do("step", "C")
	l, _ = loadList(listPath("l"))
	if activeID(withExtras(l, nil, nil)) == before {
		t.Error("the view wouldn't follow a new step")
	}
	if f := withExtras(l, nil, map[string]bool{"graph": true}); len(f.Groups[1].Items) != 0 || f.Groups[1].note != "Lower?" {
		t.Errorf("folded plan = %+v", f.Groups[1])
	}
	for q, want := range map[string]bool{"write up": true, "cache setting": true, "undo": true, "zebra": false} {
		if (planHas(v.Groups[1].Items[0].blocks, q) || planHas(v.Groups[0].Items[0].blocks, q)) != want {
			t.Errorf("finding %q in the plan: want %v", q, want)
		}
	}
	// Every width and both modes draw without trouble.
	fonts, _ := loadFonts()
	for _, w := range []int{120, 400, 1000} {
		for _, clear := range []bool{false, true} {
			r := &renderer{fonts: fonts, scale: 1.75, pal: lightPalette, clear: clear, words: []string{"load"}}
			r.Render(withExtras(l, nil, nil), w, 1500, 0)
		}
	}
}

// On a theme's background, a see-through plan looks like a painted one, so
// the pane's own background can show through.
func TestPlanIsSeeThrough(t *testing.T) {
	fonts, _ := loadFonts()
	_, blocks := parsePlan(planSrc)
	l := &List{Groups: []Group{{Title: "Plan", key: "plan", Items: []Item{{ID: -1, kind: kindPlan, blocks: blocks}}}}}
	pal := themedPalette(rgb(30, 32, 36), rgb(250, 247, 240), rgb(60, 110, 200))
	r := &renderer{fonts: fonts, scale: 2, pal: pal, clear: true}
	img := r.Render(l, 900, 1600, 0)
	for i := 3; i < len(img.Pix); i += 4 {
		if p := img.Pix[i-3 : i+1]; p[3] == 255 && p[0] == pal.bg.R && p[1] == pal.bg.G && p[2] == pal.bg.B {
			t.Fatal("it painted a background")
		}
	}
	r.clear, r.pal = false, pal
	painted := r.Render(l, 900, 1600, 0)
	over := image.NewRGBA(img.Bounds())
	draw.Draw(over, over.Bounds(), image.NewUniform(pal.bg), image.Point{}, draw.Src)
	draw.Draw(over, over.Bounds(), img, image.Point{}, draw.Over)
	diff, at := 0, 0
	for i := range over.Pix {
		d := int(over.Pix[i]) - int(painted.Pix[i])
		if d = max(d, -d); d > diff {
			diff, at = d, i/4
		}
	}
	// An arrow adds to the edge of the box it leaves, for a pixel.
	if diff > 40 {
		t.Errorf("see-through differs from painted by up to %d, at (%d, %d)", diff, at%900, at/900)
	}
}

func TestPlanTextAndFilesStartFolded(t *testing.T) {
	folds := map[string]bool{}
	if !isFolded(folds, "files") || !isFolded(folds, planFoldedKey) || isFolded(folds, "rounds\x00x") || isFolded(folds, "graph") || isFolded(folds, "plan") || isFolded(nil, "files") {
		t.Error("wrong groups start folded")
	}
	folds["files"] = false
	if isFolded(folds, "files") {
		t.Error("unfolding didn't stick")
	}
}

// The steps that repeat are framed, and those before and after aren't.
func TestLoopFrame(t *testing.T) {
	fonts, _ := loadFonts()
	r := &renderer{fonts: fonts, scale: 2, pal: lightPalette}
	check := func(f *flow, inside string) {
		t.Helper()
		f.round = "4 of 10"
		f.layout(r)
		if len(f.loops) != 1 {
			t.Fatalf("%d loops", len(f.loops))
		}
		l := f.loops[0]
		if l.label != "Loop, round 4 of 10" || len(l.frame) == 0 {
			t.Fatalf("label %q, frame %v", l.label, l.frame)
		}
		for _, n := range f.nodes {
			if n.dummy {
				continue
			}
			in := false // even-odd
			for i, a := range l.frame {
				b := l.frame[(i+1)%len(l.frame)]
				if (a[1] > n.y) != (b[1] > n.y) && n.x < a[0]+(n.y-a[1])/(b[1]-a[1])*(b[0]-a[0]) {
					in = !in
				}
			}
			if in != strings.Contains(inside, n.id) {
				t.Errorf("step %s: in the frame %v", n.id, in)
			}
		}
	}
	check(planFlow(t), "BCDEF")
	// A way out beside a step that repeats.
	check(parseFlow("A[Start] --> B[Try it]\nB --> C{Works?}\nC -->|yes| D[Ship it]\nC -->|no| E[Fix it]\nE --> B\nD --> F[Done]"), "BCE")
	// One that starts right away.
	f := parseFlow("A[Start] --> B[Try it]\nB --> C{Works?}\nC -->|yes| D[Ship it]\nC -->|no| E[Fix it]\nE --> B\nD --> F[Done]")
	if f.layout(r); f.w > 420 {
		t.Errorf("the arrow back makes it %v wide", f.w)
	}
	one := Group{Title: "Fit", Loop: &Loop{Pass: 4, Max: 10}, Items: []Item{{ID: 1, Text: "Fit"}}}
	check(one.flow(), "1")
	check(parseFlow("A[Try it] --> B{Works?}\nB -->|no| A"), "AB")
}
