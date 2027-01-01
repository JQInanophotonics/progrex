package main

import "testing"

func TestSelectWords(t *testing.T) {
	l := notedList(t)
	out, all, r := shownList(t, l, review{})
	find := func(text string) stop {
		st, ok := findStop(all, "text "+text)
		if !ok {
			t.Fatalf("no block %q", text)
		}
		return st
	}
	para := find("Change one thing per round.")
	for i, w := range []string{"Change", "one", "thing", "per", "round."} {
		if got := para.block.words[i]; got.s != w {
			t.Fatalf("word %d is %q, not %q", i, got.s, w)
		}
		pw := para.block.words[i]
		if at, on := para.wordAt(marginLeft+indent+(pw.x0+pw.x1)/2, para.y-para.half+pw.y); at != i || !on {
			t.Errorf("at %q it finds word %d", w, at)
		}
	}
	for _, c := range []struct {
		block string
		a, b  int
		about string
	}{
		{para.key, 1, 1, `"one", in the text "Change one thing per round."`},
		{para.key, 3, 1, `"one thing per", in the text "Change one thing per round."`},
		{find("a b 1 2").key, 3, 3, `"2", in the table "a b 1 2"`},
		{find("measure first").key, 1, 1, `"first", in the text "measure first"`},
	} {
		key := wordsKey(c.block, c.a, c.b)
		st, ok := findStop(all, key)
		if !ok || st.about() != c.about || !st.notable() {
			t.Errorf("%q: %v %s", key, ok, st.about())
		}
		r.edit = &noteEdit{key: key}
		if card, ok := r.noteCard(out, 400, 900); !ok || card.y0 < st.y+st.half {
			t.Errorf("%q: the note covers the words", key)
		}
	}
	if _, ok := findStop(all, wordsKey(para.key, 2, 99)); ok {
		t.Error("found words past the end")
	}
}

func TestDragEvents(t *testing.T) {
	var got []termEvent
	(&keyDecoder{}).feed([]byte("\x1b[<0;3;4M\x1b[<32;9;4M\x1b[<32;9;5M\x1b[<0;9;5m"), func(e termEvent) { got = append(got, e) })
	if len(got) != 4 || got[0].mouse != mouseDown || got[1].mouse != mouseDrag || got[2].row != 5 || got[3].mouse != mouseUp || got[3].click {
		t.Errorf("%+v", got)
	}
}
