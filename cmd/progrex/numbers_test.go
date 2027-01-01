package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// loopRows is what opens in the graph for the loop back to a step.
func loopRows(t *testing.T, name, head string) (note string, items []Item) {
	t.Helper()
	l, err := loadList(listPath(name))
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range withExtras(l, nil, map[string]bool{}).Groups {
		if g.Title == "Loop" {
			t.Errorf("a section repeats the rounds: %+v", g)
		}
		if g.Title == "Graph" {
			f := g.Items[0].blocks[0].flow
			if note = f.rounds[head]; note != "" {
				note = "round " + note
			}
			items = f.cards[head]
		}
	}
	return note, items
}

// Each round of the plan's own loops has a result: a step that ends a round
// without one is refused, and the rounds are shown with a bar.
func TestLoopNumbers(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	plan := filepath.Join(t.TempDir(), "p.md")
	if err := os.WriteFile(plan, []byte("# Shorten it\n\n```mermaid\nflowchart TD\n"+nestedLoops+"\n```\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	do := func(args ...string) error { return run(append([]string{"--list", "l"}, args...)) }
	ok := func(args ...string) {
		t.Helper()
		if err := do(args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	refused := func(why string, args ...string) {
		t.Helper()
		before, _ := os.ReadFile(listPath("l"))
		if err := do(args...); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%v: %v, want %q", args, err, why)
		}
		if after, _ := os.ReadFile(listPath("l")); string(after) != string(before) {
			t.Errorf("%v changed the list", args)
		}
	}
	show := func(head string) (note string, rows []string, bar []string) {
		note, items := loopRows(t, "l", head)
		for _, it := range items {
			if it.kind == kindBar {
				for _, b := range it.bar {
					bar = append(bar, b.word)
				}
			} else {
				rows = append(rows, it.Text+"|"+it.right+"|"+it.verdict)
			}
		}
		return note, rows, bar
	}
	const edit = "M"

	ok("plan", plan)
	ok("loop", "Q", "--no-number")
	for _, s := range []string{"A", "Q", "B", "Q", "M", "S"} {
		ok("step", s)
	}
	refused("--no-number", "step", "M")
	refused("say what", "step", "M", "--result", "900")
	refused("which way", "loop", "M", "--measure", "Length")
	refused("no loop", "loop", "W", "--no-number")
	refused("say what number", "loop", "M", "--goal", "x")
	ok("loop", "M", "--measure", "Length", "--unit", "words", "--lower", "--goal", "below 500")
	refused("what was its Length", "step", "M")
	refused("doesn't end a round", "step", "L", "--result", "3")
	ok("step", "M", "--result", "900", "--note", "First cut")
	ok("step", "S")
	ok("step", "M", "--result", "950 words", "--note", "Added an example")
	ok("step", "S")
	ok("step", "M", "--result", "none")
	note, rows, bar := show(edit)
	if note != "round 4" || !slices.Equal(bar, []string{"best", "worse", "no result", "running"}) {
		t.Errorf("%s, bar %q", note, bar)
	}
	if want := []string{"Length (words)||", "Goal: below 500 words, lower is better||", "Edit it, twice||running", "no: cut a third||", "Added an example|950 words|worse", "First cut|900 words|best"}; !slices.Equal(rows, want) {
		t.Errorf("rows %q", rows)
	}

	// Its rounds open in the graph, on its label and on each of its steps.
	fonts, err := loadFonts()
	if err != nil {
		t.Fatal(err)
	}
	r := &renderer{fonts: fonts, scale: 2, pal: lightPalette, peek: true}
	l, _ := loadList(listPath("l"))
	v := withExtras(l, nil, map[string]bool{})
	r.wrapList(v, 420-marginRight)
	_, h := layout(v)
	for key, want := range map[string]int{"step p0 loop M": 7, "step p0 loop A": 2, "step p0 Q": 3, "step p0 S": 7, "step p0 M": 7, "step p0 G": 1} {
		r.sel = key
		r.Render(v, 840, 1600, 0)
		if c, ok := r.openCard(v, 420-marginRight, h); !ok || len(c.items) != want || c.x0 < marginLeft || c.x1 > 420-marginRight+0.5 {
			t.Errorf("%s: card %v, %d rows, from %v to %v", key, ok, len(c.items), c.x0, c.x1)
		}
	}

	// Its last round has a result too, when the work goes on.
	for _, s := range []string{"S", "L", "W", "C"} {
		ok("step", s)
	}
	refused("what was its Length", "step", "G")
	ok("step", "G", "--result", "480", "--note", "Cut the intro")
	if note, rows, bar = show(edit); note != "round 4" || !slices.Equal(bar, []string{"start", "worse", "no result", "best"}) || rows[2] != "Cut the intro|480 words|best" {
		t.Errorf("at the end: %s, bar %q, rows %q", note, bar, rows)
	}

	// Starting over keeps what the number is, and so does a new list.
	ok("step", "reset")
	ok("step", "M")
	if note, rows, bar = show(edit); note != "round 1" || !slices.Equal(bar, []string{"running"}) || rows[0] != "Length (words)||" {
		t.Errorf("starting over: %s, bar %q, rows %q", note, bar, rows)
	}

	// One with no number isn't asked about, but can say how it went.
	ok("loop", "A", "1/3", "--no-number")
	for _, s := range []string{"S", "L"} {
		ok("step", s)
	}
	ok("step", "A", "--worse", "--note", "Lost the thread")
	if note, rows, bar = show("A"); note != "round 2 of 3" || !slices.Equal(bar, []string{"worse", "running", ""}) || rows[1] != "Lost the thread||worse" {
		t.Errorf("no number: %s, bar %q, rows %q", note, bar, rows)
	}
}
