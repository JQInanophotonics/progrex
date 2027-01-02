package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const nested = `# Fix
- [x] Find it
- [ ] Repair it
  - [x] Write the test
  - [~] Change the code
    - only the parser
    1. Keep the IDs
  - [ ] Run everything
- [ ] Ship it
	- [ ] Tag it
`

func depths(items []Item) (out []string) {
	for _, it := range items {
		s := fmt.Sprint(it.Depth, " ", it.Text)
		if it.Note {
			s += " (note)"
		}
		out = append(out, s)
	}
	return out
}

// What's under an item is kept, as far in as it was written, and is the same
// after printing the list and reading it back.
func TestNestedTodo(t *testing.T) {
	l, err := parseMarkdown(nested)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"0 Find it", "0 Repair it", "1 Write the test", "1 Change the code", "2 only the parser (note)", "2 1. Keep the IDs (note)", "1 Run everything", "0 Ship it", "1 Tag it"}
	if got := depths(l.Groups[0].Items); !slices.Equal(got, want) {
		t.Errorf("items %q", got)
	}
	again, err := parseMarkdown(l.markdown(true))
	if err != nil || again.markdown(true) != l.markdown(true) {
		t.Errorf("round trip (%v):\n%s\nvs\n%s", err, l.markdown(true), again.markdown(true))
	}
	if got := l.Groups[0].count(); got != "2 of 7" { // notes don't count
		t.Errorf("count = %s", got)
	}
	if got := l.Groups[0].progress(); got != 2.5/7 {
		t.Errorf("progress = %v", got)
	}
	// JSON can't put an item further in than one inside the last.
	j := &List{Groups: []Group{{Items: []Item{{Text: "a", Depth: 3, Note: true}, {Text: "b", Depth: 9}, {Text: "c", Depth: -1}}}}}
	j.normalize()
	if got := depths(j.Groups[0].Items); !slices.Equal(got, []string{"0 a", "1 b", "0 c"}) {
		t.Errorf("normalized %q", got)
	}
}

func TestNestedCommands(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("PROGREX_LIST", "n")
	l, _ := parseMarkdown(nested)
	if err := saveList(listPath("n"), l); err != nil {
		t.Fatal(err)
	}
	active := func() string {
		l, _ := loadList(listPath("n"))
		var out []string
		for _, it := range l.Groups[0].Items {
			if it.Status == StatusActive {
				out = append(out, it.Text)
			}
		}
		return strings.Join(out, ", ")
	}
	// What's inside an item comes before the item itself.
	for _, want := range []string{"Run everything", "Repair it", "Tag it", "Ship it", ""} {
		if err := run([]string{"next"}); err != nil || active() != want {
			t.Errorf("next: %q (%v), want %q", active(), err, want)
		}
	}
	for _, args := range [][]string{{"done", "5"}, {"start", "5"}, {"edge", "4", "1"}} {
		if run(args) == nil {
			t.Errorf("%v was accepted", args)
		}
	}
	// An item goes with what's inside it, named or not.
	if err := run([]string{"rm", "2", "3"}); err != nil {
		t.Fatal(err)
	}
	l, _ = loadList(listPath("n"))
	if got := depths(l.Groups[0].Items); !slices.Equal(got, []string{"0 Find it", "0 Ship it", "1 Tag it"}) {
		t.Errorf("after rm: %q", got)
	}
}

// A list drawn as a graph has a step for each item, with what's inside it on
// its card.
func TestNestedGraph(t *testing.T) {
	l, _ := parseMarkdown(strings.Replace(nested, "# Fix", "# Fix {loop 1/3}", 1))
	f := l.Groups[0].flow()
	if len(f.nodes) != 3 || len(f.edges) != 3 {
		t.Fatalf("%d steps, %d arrows", len(f.nodes), len(f.edges))
	}
	if n := f.nodes[1]; n.state != StatusActive || n.hint != "enter: 1 of 3 done" || len(n.tasks) != 5 || n.tasks[0].Depth != 0 || n.tasks[2].Depth != 1 {
		t.Errorf("step %+v", n)
	}
	if l.Groups[0].Items[2].Depth != 1 {
		t.Error("drawing the graph changed the list")
	}
}

func TestNestedPlan(t *testing.T) {
	_, blocks := parsePlan("# P\n\n- a\n  - b\n    - c\n- d:\n    - e\n\t- f\n\n1. g\n   - h\n     goes on\n   1. i\n - j\n\nText\n\n  - k\n  - l\n")
	var got []string
	for _, b := range blocks {
		if b.kind == blockItem {
			got = append(got, fmt.Sprint(b.depth, b.mark, blockText(&b)))
		}
	}
	if want := []string{"0•a", "1•b", "2•c", "0•d:", "1•e", "1•f", "01g", "1•h goes on", "11i", "0•j", "0•k", "0•l"}; !slices.Equal(got, want) {
		t.Errorf("items %q", got)
	}
}

// Every depth fits in every width, in the list and on a step's card, and each
// is further in than the last.
func TestNestedFits(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	fonts, err := loadFonts()
	if err != nil {
		t.Fatal(err)
	}
	plan := filepath.Join(t.TempDir(), "p.md")
	src := "# P\n\n- one\n  - two words here\n    - three words here now\n\n```mermaid\nflowchart TD\nA[Start] --> B[End]\n```\n"
	if err := os.WriteFile(plan, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	deep := "# Start {step A}\n"
	for i := range 9 {
		deep += strings.Repeat("  ", i) + "- [~] some words that have to wrap\n"
	}
	l, err := parseMarkdown(deep)
	if err != nil {
		t.Fatal(err)
	}
	l.Plan = plan
	for _, w := range []float64{150, 300, 700} {
		v := withExtras(l, nil, nil)
		r := &renderer{fonts: fonts, scale: 2, pal: lightPalette, sel: "step p0 A", peek: true}
		r.wrapList(v, w-marginRight)
		check := func(where string, items []Item, right float64) {
			last := -1.0
			for i := range items {
				it := &items[i]
				if it.kind != kindTask {
					continue
				}
				lines, _ := itemLines(it)
				x := marginLeft + indent + it.in + nestedBy(it.Depth, it.room) + textX
				if i < 3 && w >= 300 && x <= last { // a narrow one runs out of room
					t.Errorf("%s, %v wide: item %d isn't further in", where, w, i)
				}
				last = x
				for _, s := range lines {
					if x+r.textWidth(s, true, 0) > right+0.5 {
						t.Errorf("%s, %v wide: item %d sticks out: %q", where, w, i, s)
					}
				}
			}
		}
		for _, g := range v.Groups {
			check(g.Title, g.Items, w-marginRight)
		}
		_, h := layout(v)
		c, ok := r.openCard(v, w-marginRight, h)
		if !ok || len(c.items) != 9 {
			t.Fatalf("card %v, %d rows", ok, len(c.items))
		}
		check("card", c.items, c.x1)
		r.Render(v, int(w*2), 1600, 0)
	}
}
