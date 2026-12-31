package main

import (
	"image"
	"image/draw"
	"math"
	"slices"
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
