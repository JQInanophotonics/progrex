package main

import (
	"fmt"
	"image"
	"image/draw"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Loops inside a loop, one with a step beside it, and arrows back out of both.
const nestedLoops = `A[Write a draft] --> Q{All there?}
Q -->|no: write more| A
Q -->|source missing| B[Look for a source for it]
B --> Q
Q -->|yes| M[Edit it, twice]
M --> S{Short enough?}
S -->|no: cut a third| M
S -->|yes| L{Clear to someone new?}
L -->|no: start over| A
L -->|yes| W[Check the facts]
W --> C{All of them right?}
C -->|no: fix them| M
C -->|yes| G[Send it]`

func TestNestedLoops(t *testing.T) {
	fonts, err := loadFonts()
	if err != nil {
		t.Fatal(err)
	}
	r := &renderer{fonts: fonts, scale: 2, pal: lightPalette}
	f := parseFlow(nestedLoops)
	f.rounds = map[string]string{"M": "10 of 12"}
	f.layout(r)
	at := func(id string) *flowNode {
		return f.nodes[slices.IndexFunc(f.nodes, func(n *flowNode) bool { return n.id == id })]
	}

	// One frame inside the other, both plain boxes, with the right steps.
	if len(f.all) != 3 || len(f.loops) != 2 {
		t.Fatalf("%d loops, %d framed", len(f.all), len(f.loops))
	}
	for k, inside := range []string{"MSLWC", "AQBMSLWC"} {
		l := f.loops[k]
		if len(l.frame) != 4 {
			t.Errorf("loop %d isn't a box: %v", k, l.frame)
		}
		for _, n := range f.nodes {
			if n.dummy {
				continue
			}
			clear := n.x+n.w/2 < l.frame[0][0] || n.x-n.w/2 > l.frame[1][0] || n.y-n.h/2 > l.frame[2][1] || n.y+n.h/2 < l.frame[0][1]
			in := n.x-n.w/2 > l.frame[0][0] && n.x+n.w/2 < l.frame[1][0] && n.y+n.h/2 < l.frame[2][1] && n.y-n.h/2 > l.frame[0][1]
			if want := slices.Contains([]rune(inside), []rune(n.id)[0]); in != want || clear == want {
				t.Errorf("loop %d: %s inside %v, clear of it %v", k, n.id, in, clear)
			}
		}
	}
	in, out := f.loops[0].frame, f.loops[1].frame
	if in[0][0] <= out[0][0] || in[0][1] <= out[0][1] || in[2][0] >= out[2][0] || in[2][1] >= out[2][1] {
		t.Errorf("%v isn't inside %v", in, out)
	}

	for _, l := range f.loops {
		if end := l.x + loopIcon + r.widthAt(l.label, loopSize, weightBold); end > f.nodes[l.head].x-5 {
			t.Errorf("the arrow into the loop runs through %q", l.label)
		}
	}

	// What follows in one line is under each other.
	for _, id := range []string{"S", "L", "W", "C", "G"} {
		if math.Abs(at(id).x-at("M").x) > 0.5 {
			t.Errorf("%s is at %v, not under M at %v", id, at(id).x, at("M").x)
		}
	}
	if math.Abs(at("Q").x-at("A").x) > 0.5 {
		t.Errorf("Q is at %v, not under A at %v", at("Q").x, at("A").x)
	}

	// No arrow back goes through a step or a label.
	type box struct{ x0, y0, x1, y1 float64 }
	var boxes []box
	for _, n := range f.nodes {
		if !n.dummy {
			boxes = append(boxes, box{n.x - n.w/2, n.y - n.h/2, n.x + n.w/2, n.y + n.h/2})
		}
	}
	for _, e := range f.edges {
		if e.back && e.label != "" {
			a := f.nodes[e.from]
			x := a.x + e.side*(a.w/2+labelStub+r.pillWidth(e.label)/2)
			w := r.pillWidth(e.label) / 2
			b := box{x - w, a.y - 7.5, x + w, a.y + 7.5}
			for _, o := range boxes {
				if b.x0 < o.x1 && b.x1 > o.x0 && b.y0 < o.y1 && b.y1 > o.y0 {
					t.Errorf("%q covers something", e.label)
				}
			}
			boxes = append(boxes, b)
		}
	}
	for _, e := range f.edges {
		if !e.back {
			continue
		}
		a, b := f.nodes[e.from], f.nodes[e.to]
		for _, o := range boxes {
			if e.lane > o.x0-2 && e.lane < o.x1+2 && b.y < o.y1 && a.y > o.y0 {
				t.Errorf("%s to %s runs through %+v", a.id, b.id, o)
			}
			for _, n := range []*flowNode{a, b} {
				from, to := n.x+e.side*(n.w/2+1), e.lane
				own := e.label != "" && n == a && o.y0 == a.y-7.5 // its label
				if lo, hi := min(from, to), max(from, to); !own && lo < o.x1 && hi > o.x0 && n.y > o.y0 && n.y < o.y1 && !(n == b && o.y1-o.y0 == 15) {
					t.Errorf("%s to %s runs through %+v", a.id, b.id, o)
				}
			}
		}
	}
}

// An arrow back is red once it was taken, until its question is passed.
func TestArrowBackIsRed(t *testing.T) {
	fonts, err := loadFonts()
	if err != nil {
		t.Fatal(err)
	}
	pal := themedPalette(rgb(0x4c, 0x4f, 0x69), rgb(0xef, 0xf1, 0xf5), rgb(0x1e, 0x66, 0xf5))
	pal.red, pal.green = rgb(0xd2, 0x0f, 0x39), rgb(0x40, 0xa0, 0x2b)
	r := &renderer{fonts: fonts, scale: 2, pal: pal}
	l := &List{}
	for _, step := range []struct {
		id  string
		red bool
	}{{"A", false}, {"Q", false}, {"M", false}, {"S", false}, {"M", true}, {"S", true}, {"L", false}, {"A", true}, {"Q", true}, {"M", true}} {
		parseFlow(nestedLoops).advance(l, step.id)
		f := parseFlow(nestedLoops)
		f.trail = l.Trail
		for _, n := range f.nodes {
			n.state = l.Steps[n.id]
		}
		f.layout(r)
		img := image.NewRGBA(image.Rect(0, 0, int(f.w*2)+8, int(f.h*2)+8))
		draw.Draw(img, img.Bounds(), image.NewUniform(pal.bg), image.Point{}, draw.Src)
		r.drawFlow(img, f, 2, 2)
		red := 0
		for i := 0; i < len(img.Pix); i += 4 {
			if img.Pix[i] == 0xd2 && img.Pix[i+1] == 0x0f && img.Pix[i+2] == 0x39 {
				red++
			}
		}
		if red > 50 != step.red {
			t.Errorf("at %s with %v: %d red pixels", step.id, l.Trail, red)
		}
	}
}

// An essay with three loops, one inside the other, and a way out beside them.
const wayOut = `flowchart TD
A[Pick a topic] --> B[Collect sources]
B --> C[Read the ones that disagree]
C --> Q{Do they answer it?}
Q -->|no: look further, 3 rounds at most| C
Q -->|yes| W[Choose the best angle]
W --> T[Write a draft with the same angle]
T --> K{Does the draft hold up when read aloud?}
K -->|no: next angle, 5 at most| W
K -->|none of the 5| X([STOP: ask for help])
K -->|yes| S[Shorten it]
S --> M{All points still there?}
M -->|no: write it again| T
M -->|yes| R{Short enough?}
R -->|no: cut more| S
R -->|yes| G[Send it]`

// A step where the work stops is inside the loops it's beside, so that they're
// plain boxes, and the loops the agent marked open in the graph.
func TestStopBesideALoop(t *testing.T) {
	fonts, err := loadFonts()
	if err != nil {
		t.Fatal(err)
	}
	r := &renderer{fonts: fonts, scale: 2, pal: lightPalette}
	f := parseFlow(wayOut)
	f.layout(r)
	if len(f.loops) != 4 {
		t.Fatalf("%d loops framed", len(f.loops))
	}
	x := slices.IndexFunc(f.nodes, func(n *flowNode) bool { return n.id == "X" })
	for _, l := range f.loops {
		head := f.nodes[l.head].id
		if len(l.frame) != 4 {
			t.Errorf("the loop at %s isn't a box: %v", head, l.frame)
		}
		if want := head == "W" || head == "T"; l.holds(x) != want {
			t.Errorf("STOP inside the loop at %s: %v", head, !want)
		}
	}

	plan := filepath.Join(t.TempDir(), "p.md")
	if err := os.WriteFile(plan, []byte("# Essay\n\n```mermaid\n"+wayOut+"\n```\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := parseMarkdown("# Sources {step B} {loop 1/3 | Open questions | | lower | 0}\n- [ ] a\n# Angle {step W} {loop 1/5}\n- [ ] b\n# Draft {step T} {loop 2/3}\n- [ ] c\n")
	if err != nil {
		t.Fatal(err)
	}
	l.Plan, l.Steps = plan, map[string]Status{"T": StatusActive}
	v := withExtras(l, nil, nil)
	if slices.Contains(titles(v), "Loop") {
		t.Errorf("sections repeat the loops: %q", titles(v))
	}
	got := v.Groups[1].Items[0].blocks[0].flow
	if len(got.cards["C"]) != 4 || len(got.cards["W"]) == 0 || len(got.cards["T"]) == 0 || got.rounds["C"] != "" || got.rounds["W"] != "1 of 5" || got.rounds["T"] != "2 of 3" {
		t.Errorf("rounds %q, cards %d %d %d", got.rounds, len(got.cards["C"]), len(got.cards["W"]), len(got.cards["T"]))
	}
}

// In any chart, a frame goes around the ones inside it, and around no step
// that isn't its own.
func TestFramesDontCross(t *testing.T) {
	fonts, err := loadFonts()
	if err != nil {
		t.Fatal(err)
	}
	r := &renderer{fonts: fonts, scale: 2, pal: lightPalette}
	rnd := rand.New(rand.NewPCG(1, 2))
	for range 1500 {
		n := 4 + rnd.IntN(8)
		src := "flowchart TD\n"
		for i := 1; i < n; i++ {
			src += fmt.Sprintf("N%d[step %s] --> N%d\n", rnd.IntN(i), strings.Repeat("word ", rnd.IntN(4)), i)
		}
		for range 1 + rnd.IntN(4) {
			src += fmt.Sprintf("N%d -->|no: again| N%d\n", rnd.IntN(n), rnd.IntN(n))
		}
		f := parseFlow(src)
		f.layout(r)
		for _, l := range f.loops {
			for _, o := range l.inner {
				for k := f.nodes[o.head].rank; k <= o.last; k++ {
					if l.edge[k] > o.edge[k] {
						t.Fatalf("frames cross at rank %d: %v > %v\n%s", k, l.edge[k], o.edge[k], src)
					}
				}
			}
			for i, s := range f.nodes {
				if s.dummy || s.rank < f.nodes[l.head].rank || s.rank > l.last {
					continue
				}
				// Where the frame is in this rank, before everything moved over.
				shift := l.frame[0][0] - l.edge[f.nodes[l.head].rank]
				left, right := l.edge[s.rank]+shift, l.frame[1][0]
				if in := s.x-s.w/2 >= left && s.x+s.w/2 <= right; l.holds(i) && !in {
					t.Fatalf("%s sticks out of its loop\n%s", s.id, src)
				} else if out := s.x+s.w/2 <= left || s.x-s.w/2 >= right; !l.holds(i) && !out {
					t.Fatalf("%s is on a loop's frame\n%s", s.id, src)
				}
			}
		}
	}
}
