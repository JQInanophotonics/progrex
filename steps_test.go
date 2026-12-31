package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const stepsPlan = "# Make **it** `fast`\n\nWhy.\n\n```mermaid\nflowchart TD\n  A[1 FIND: four sweeps] --> Q{seen?}\n  Q -->|no| B[2 SLOWER: again]\n  Q -->|yes| C[2 MEASURE: both ways]\n  B --> A\n  C --> D([GATE: you])\n```\n"

func stepsList(t *testing.T) *List {
	t.Helper()
	plan := filepath.Join(t.TempDir(), "plan.md")
	if err := os.WriteFile(plan, []byte(stepsPlan), 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := parseMarkdown("# Before\n- [x] a\n# 2 MEASURE\n- [ ] b\n- [x] c\n# 1 FIND\n- [~] d\n# Else {step B}\n- [ ] e\n# Gate\n- [ ] f\n# Todo\n- [ ] g\n# Ready to go\n- [ ] h\n")
	if err != nil {
		t.Fatal(err)
	}
	l.Plan, l.Steps = plan, map[string]Status{"A": StatusActive}
	return l
}

func titles(l *List) (out []string) {
	for _, g := range l.Groups {
		out = append(out, g.Title)
	}
	return out
}

// Everything to do is in one section, with a part for each step.
func TestTodoParts(t *testing.T) {
	l := stepsList(t)
	if got := l.markdown(false); !strings.Contains(got, "# Else {step B}\n") {
		t.Errorf("the step was lost: %q", got)
	}
	v := withExtras(l, nil, map[string]bool{})
	if got, want := titles(v), []string{"Plan", "Graph", "Todo", "Before", "Ready to go", "2 MEASURE", "1 FIND", "Else", "Gate"}; !slices.Equal(got, want) {
		t.Fatalf("sections = %q", got)
	}
	for _, g := range v.Groups[3:] {
		if !g.part || !g.folded {
			t.Errorf("%s: part %v, folded %v", g.Title, g.part, g.folded)
		}
	}
	if v.Groups[2].note != "2 of 8" || len(v.Groups[2].Items) != 1 || v.Groups[6].sub != "d" {
		t.Errorf("Todo = %+v, 1 FIND = %+v", v.Groups[2], v.Groups[6])
	}
	hints := map[string]string{}
	for _, n := range v.Groups[1].Items[0].blocks[0].flow.nodes {
		hints[n.id] = n.hint
	}
	if hints["A"] != "enter: 0 of 1 done" || hints["B"] != hints["A"] || hints["C"] != "enter: 1 of 2 done" || hints["Q"] != "no todo" || hints["D"] != hints["A"] {
		t.Errorf("hints = %q", hints)
	}
	if v := withExtras(l, nil, map[string]bool{todoKey: true}); len(v.Groups) != 3 || !v.Groups[2].hidesActive {
		t.Errorf("Todo folded: %q", titles(v))
	}

	// With no graph the parts are open.
	l.Plan = ""
	v = withExtras(l, nil, map[string]bool{})
	if got, want := titles(v), []string{"Todo", "Before", "2 MEASURE", "1 FIND", "Else", "Gate", "Ready to go"}; !slices.Equal(got, want) {
		t.Fatalf("sections = %q", got)
	}
	if g := v.Groups[1]; g.folded || len(g.Items) != 1 || g.Items[0].in != indent {
		t.Errorf("Before = %+v", g)
	}
	if l.Groups[0].Items[0].in != 0 {
		t.Error("the list itself changed")
	}
}

// Going down the graph takes a step from each row, and steps side by side are
// beside each other.
func TestStops(t *testing.T) {
	fonts, err := loadFonts()
	if err != nil {
		t.Fatal(err)
	}
	v := withExtras(stepsList(t), nil, map[string]bool{})
	r := &renderer{fonts: fonts, scale: 2, pal: lightPalette}
	r.wrapList(v, 420-marginRight)
	all := stops(v)
	at := func(key string) int {
		return slices.IndexFunc(all, func(s stop) bool { return s.key == key })
	}
	var path []string
	for i := at("group graph"); len(path) < 6; {
		i = nextStop(all, i, 1)
		path = append(path, strings.TrimPrefix(all[i].key, "step p0 "))
	}
	if path[0] != "loop A" || path[1] != "A" || path[2] != "Q" || path[3] != "B" && path[3] != "C" || path[4] != "D" || !strings.HasPrefix(path[5], "group todo") {
		t.Errorf("down the graph: %q", path)
	}
	if up := all[nextStop(all, at(path[5]), -1)].key; up != "step p0 D" {
		t.Errorf("up from the graph's end: %q", up)
	}
	b, c := all[at("step p0 B")], all[at("step p0 C")]
	if !b.beside(c) || b.beside(all[at("step p0 D")]) || b.x == c.x {
		t.Errorf("B at (%v, %v), C at (%v, %v)", b.x, b.y, c.x, c.y)
	}
	if all[firstStop(all)].key != "step p0 A" || firstStop(all[:1]) != 0 {
		t.Error("it doesn't start at the running step")
	}
	if nextStop(all, len(all)-1, 1) != len(all)-1 || nextStop(all, 0, -1) != 0 {
		t.Error("it went past the ends")
	}
	_, h := layout(v)
	for _, s := range all { // each draws when it's selected, and with its todo open
		r.sel, r.peek = s.key, true
		r.Render(v, 840, 1600, 0)
		c, ok := r.openCard(v, 420-marginRight, h)
		if want := s.step != nil; ok != want {
			t.Errorf("%s: card %v", s.key, ok)
		} else if ok && (c.x0 < marginLeft || c.x1 > 420-marginRight+0.5 || c.covers(s.x, s.y, 0) || c.rows[len(c.rows)-1] > c.y1) {
			t.Errorf("%s at (%v, %v): card %+v", s.key, s.x, s.y, c)
		}
	}
}

func TestPaneNeedsPlan(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("REX_BLOCK", "")
	t.Setenv("REX_SERVER", "")
	l := stepsList(t)
	if got := paneName(l); got != "Make it fast" {
		t.Errorf("pane name = %q", got)
	}
	if got := paneName(&List{}); got != "Todo" {
		t.Errorf("with no plan = %q", got)
	}
	do := func(args ...string) error { return run(append([]string{"--list", "l"}, args...)) }
	do("add", "x")
	if err := do("show"); err == nil || !strings.Contains(err.Error(), "no plan yet") {
		t.Errorf("show with no plan: %v", err)
	}
	if err := do("show", "--no-plan"); err == nil || strings.Contains(err.Error(), "no plan yet") { // it isn't in Rex
		t.Errorf("show --no-plan: %v", err)
	}
	if err := do("plan", l.Plan); err != nil {
		t.Fatal(err)
	}
	l, _ = loadList(listPath("l"))
	if l.NoPlan || l.needsPlan() != "" || len(l.stepsWithoutTodo()) != 3 {
		t.Errorf("list = %+v, without a todo %q", l, l.stepsWithoutTodo())
	}
	os.Remove(l.Plan)
	if err := do("show"); err == nil || !strings.Contains(err.Error(), "is gone") {
		t.Errorf("show with a lost plan: %v", err)
	}
	l.Plan, l.Groups = stepsList(t).Plan, []Group{{Title: "x", Step: "Z"}}
	if got := l.unknownSteps(); !slices.Equal(got, []string{"Z"}) {
		t.Errorf("unknown steps = %q", got)
	}
}

// The rounds of a loop the agent never mentioned are counted from its steps.
func TestCountedRounds(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	src := stepsList(t)
	do := func(args ...string) {
		t.Helper()
		if err := run(append([]string{"--list", "l"}, args...)); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	loop := func() (string, []Item) { return loopRows(t, "l", "A") }
	do("plan", src.Plan)
	do("loop", "A", "--no-number")
	if note, items := loop(); note != "" || items != nil {
		t.Errorf("before it starts: %s, %+v", note, items)
	}
	do("step", "A")
	if note, it := loop(); note != "round 1" || len(it) != 2 || it[1].verdict != "running" || it[1].Text != "1 FIND: four sweeps" {
		t.Fatalf("round 1: %s, %+v", note, it)
	}
	for _, s := range []string{"Q", "B", "A", "Q"} {
		do("step", s)
	}
	if note, it := loop(); note != "round 2" || len(it) != 3 || it[1].Text != "seen?" || it[2].Text != "2 SLOWER: again" || it[2].verdict != "" {
		t.Errorf("round 2: %s, %+v", note, it)
	}
	do("step", "C")
	if note, it := loop(); note != "round 2" || it[1].Text != "Done" {
		t.Errorf("after it: %s, %+v", note, it)
	}
	l, _ := loadList(listPath("l")) // the agent's own loop is the plan's one
	l.Groups = append(l.Groups, Group{Title: "x", Loop: &Loop{Pass: 7}})
	v := withExtras(l, nil, nil)
	if slices.Contains(titles(v), "Loop") || len(v.Groups[1].Items[0].blocks[0].flow.cards["A"]) == 0 {
		t.Errorf("the agent's own loop: %q", titles(v))
	}
}

// On Linux, Rex sets only $REX_BLOCK in its panes.
func TestShowKnowsRexByItsBlock(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "rex"), []byte("#!/bin/sh\necho block-1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("REX_SERVER", "")
	t.Setenv("REX_BLOCK", "block:1")
	if err := showPane("l", showOptions{split: "right", ratio: 30, theme: "dark", label: "x"}); err != nil {
		t.Error(err)
	}
	t.Setenv("REX_BLOCK", "")
	if err := showPane("m", showOptions{split: "right", ratio: 30, theme: "dark", label: "x"}); err == nil {
		t.Error("it opened a pane outside Rex")
	}
}
