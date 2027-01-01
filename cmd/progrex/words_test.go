package main

import (
	"bufio"
	"io"
	"testing"
)

func TestSelectText(t *testing.T) {
	l := notedList(t)
	out, all, r := shownList(t, l, review{})
	d := docOf(all)
	if s := string(d.r); s != "Change one thing per round.\nmeasure first\na b 1 2\n" {
		t.Fatalf("%q", s)
	}
	// Each letter's left edge finds the gap before it, and its middle the letter.
	for _, b := range d.blocks {
		for _, w := range b.block.words {
			for k := range w.r {
				x, y := marginLeft+indent+w.edges[k], b.y-b.half+w.y
				gap, _, in := d.at(x+0.1, y)
				_, letter, _ := d.at(x+(w.edges[k+1]-w.edges[k])/2, y)
				if want := b.off + w.off + k; gap != want || letter != want || !in {
					t.Errorf("%q letter %d: gap %d, letter %d, want %d", string(w.r), k, gap, letter, want)
				}
			}
		}
	}
	for _, c := range []struct {
		a, b  int
		about string
	}{
		{7, 10, `"one", in the text "Change one thing per round."`},
		{9, 13, `"e th", in the text "Change one thing per round."`},
		{17, 6, `"one thing", in the text "Change one thing per round."`}, // without the spaces
		{21, 35, `"round. measure"`},                                      // over two paragraphs
		{48, 49, `"2", in the table "a b 1 2"`},
	} {
		key := d.key(c.a, c.b)
		st, ok := findStop(all, key)
		if !ok || st.about() != c.about || !st.notable() {
			t.Errorf("%q: %v %s", key, ok, st.about())
			continue
		}
		r.edit = &noteEdit{key: key}
		if card, ok := r.noteCard(out, 400, 900); !ok || card.y0 < st.y+st.half {
			t.Errorf("%q: the note covers the text", key)
		}
	}
	if d.key(6, 7) != "" || d.key(9, 9) != "" {
		t.Error("a space, or nothing, is selected")
	}
	if a, b := d.wordOf(22); string(d.r[a:b]) != "round" {
		t.Errorf("the word is %q", string(d.r[a:b]))
	}
	if a, b := d.blockOf(30); string(d.r[a:b]) != "measure first" {
		t.Errorf("the block is %q", string(d.r[a:b]))
	}
	// It finds the letters again after the plan changes, if there's one place.
	if a, _, ok := d.find("letters 2 5 one"); !ok || a != 7 {
		t.Error("lost moved text")
	}
	if _, _, ok := d.find("letters 2 5 gone"); ok {
		t.Error("found text that isn't there")
	}
}

func TestDragEvents(t *testing.T) {
	var got []termEvent
	(&keyDecoder{}).feed([]byte("\x1b[<0;3;4M\x1b[<32;9;4M\x1b[<32;9;5M\x1b[<0;9;5m"), func(e termEvent) { got = append(got, e) })
	if len(got) != 4 || got[0].mouse != mouseDown || got[1].mouse != mouseDrag || got[2].row != 5 || got[3].mouse != mouseUp || got[3].click {
		t.Errorf("%+v", got)
	}
}

func TestPixelMouse(t *testing.T) {
	ws := winSize{rows: 50, cols: 60, xpix: 960, ypix: 1700}
	w := bufio.NewWriter(io.Discard)
	for _, c := range []struct {
		name      string
		next      termEvent // what comes after a press in cell 20, 3
		state     int
		col, row  int
		wantClick bool
	}{
		{"pixels", termEvent{mouse: mouseUp, col: 310, row: 80}, 2, 20, 3, true},
		{"still cells", termEvent{click: true, col: 20, row: 3}, 1, 20, 3, true},
		{"some other unit", termEvent{mouse: mouseUp, col: 620, row: 160}, 3, 20, 3, true},
	} {
		var p pixelMouse
		p.place(termEvent{mouse: mouseDown, col: 20, row: 3}, ws, w)
		if ev := p.place(c.next, ws, w); p.state != c.state || ev.col != c.col || ev.row != c.row || ev.click != c.wantClick {
			t.Errorf("%s: state %d, %+v", c.name, p.state, ev)
		}
	}
}

func TestPixelMouseAfterAQuickClick(t *testing.T) {
	ws := winSize{rows: 50, cols: 60, xpix: 960, ypix: 1700}
	w := bufio.NewWriter(io.Discard)
	var p pixelMouse
	p.place(termEvent{mouse: mouseDown, col: 20, row: 3}, ws, w)
	p.place(termEvent{click: true, col: 20, row: 3}, ws, w)
	if ev := p.place(termEvent{mouse: mouseDown, col: 500, row: 900}, ws, w); p.state != 2 || ev.x != 500 || ev.col != 32 || ev.row != 27 {
		t.Errorf("state %d, %+v", p.state, ev)
	}
}

func TestPixelMouseNearTheTopLeft(t *testing.T) {
	ws := winSize{rows: 50, cols: 120, xpix: 1920, ypix: 1700}
	w := bufio.NewWriter(io.Discard)
	said := false
	(&keyDecoder{}).feed([]byte("\x1b[?1016;1$y"), func(e termEvent) { said = e.pixels })
	p := pixelMouse{sure: said}
	p.place(termEvent{mouse: mouseDown, col: 20, row: 3}, ws, w)
	p.place(termEvent{click: true, col: 20, row: 3}, ws, w)
	if ev := p.place(termEvent{mouse: mouseDown, col: 80, row: 32}, ws, w); ev.x != 80 || ev.col != 6 || ev.row != 1 {
		t.Errorf("state %d, %+v", p.state, ev)
	}
}

func TestSelectTextInCard(t *testing.T) {
	l := notedList(t)
	l.Groups = []Group{{Title: "Profile", Step: "A", Items: []Item{{ID: 1, Text: "Record a trace", Status: StatusPending}, {ID: 2, Text: "List the slowest requests", Status: StatusPending}}}}
	out, all, r := shownList(t, l, review{})
	r.edit = &noteEdit{key: "step p0 A"}
	c, ok := r.openCard(out, 400, 900)
	if !ok || c.field == 0 {
		t.Fatalf("no card to write in: %+v", c)
	}
	d := r.cardDoc(c)
	if s := string(d.r); s != "Profile\nRecord a trace\nList the slowest requests\n" {
		t.Fatalf("%q", s)
	}
	w := d.blocks[2].block.words[2]
	_, letter, in := d.at(marginLeft+indent+(w.x0()+w.x1())/2, c.rows[1])
	a, b := d.wordOf(letter)
	if !in || string(d.r[a:b]) != "slowest" {
		t.Errorf("it finds %q", string(d.r[a:b]))
	}
	key := c.key + cardSep + d.key(a, b)
	st, ok := findStop(all, key)
	if want := `"slowest", in step A (Profile)`; !ok || st.about() != want || !st.notable() {
		t.Errorf("about %q", st.about())
	}
	r.edit = &noteEdit{key: key}
	if c2, ok := r.noteCard(out, 400, 900); !ok || !c2.step || c2.y0 != c.y0 {
		t.Error("the card moves or goes when its text is selected")
	}
	r.number([]note{{key, "", "x"}})
	if r.notes["step p0 A"] != 1 {
		t.Error("the step doesn't show the note's number")
	}
}
