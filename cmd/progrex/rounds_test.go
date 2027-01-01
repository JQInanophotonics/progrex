package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func noiseLoop() *Loop {
	return &Loop{Pass: 4, Max: 10, Measure: "Hiss level", Unit: "dB", Better: "lower", Goal: "below −40", Passes: []Pass{
		{N: 1, Change: "Baseline", Result: "−21.0"},
		{N: 2, Change: "Lower the gain", Result: "−24.5 dB"},
		{N: 3, Change: "Longer averaging", Result: "-24.3"}}}
}

func TestLoopDescription(t *testing.T) {
	src := "# Noise {loop 4/10 | Hiss level | dB | lower | below −40}\n- [ ] One {#1}\n"
	l, err := parseMarkdown(src)
	if err != nil {
		t.Fatal(err)
	}
	if lp := l.Groups[0].Loop; lp.Measure != "Hiss level" || lp.Unit != "dB" || lp.Better != "lower" || lp.Goal != "below −40" {
		t.Errorf("loop = %+v", lp)
	}
	if got := l.markdown(true); got != src {
		t.Errorf("markdown = %q", got)
	}
	if _, err := parseMarkdown("# Noise {loop 1/10 | Hiss level | dB | smaller}\n"); err == nil {
		t.Error("a direction that's neither lower nor higher was accepted")
	}
	if l, _ := parseMarkdown("# Noise {loop 1/10 goal: below 3}\n"); l.Groups[0].Loop.Goal != "below 3" {
		t.Errorf("goal = %q", l.Groups[0].Loop.Goal)
	}
}

func TestVerdicts(t *testing.T) {
	lp := noiseLoop()
	if v := lp.verdicts(); !slices.Equal(v, []string{"start", "best", "worse"}) {
		t.Errorf("lower is better: %q", v)
	}
	if s := lp.bestSoFar(); s != ", best −24.5 dB" {
		t.Errorf("best = %q", s)
	}
	lp.Better = "higher"
	if v := lp.verdicts(); !slices.Equal(v, []string{"best", "worse", "worse"}) {
		t.Errorf("higher is better: %q", v)
	}
	lp.Better = "lower"
	lp.Passes[2].Verdict = "same" // the agent knows it's within the noise
	if v := lp.verdicts(); v[2] != "same" {
		t.Errorf("the agent's word was dropped: %q", v)
	}
	lp.Passes = append(lp.Passes, Pass{Result: "−130"}, Pass{Result: "−131"})
	if v := lp.verdicts(); !slices.Equal(v, []string{"start", "better", "same", "better", "best"}) {
		t.Errorf("improving: %q", v)
	}
	words := &Loop{Passes: []Pass{{Change: "a", Result: "crashed"}, {Change: "b", Result: "ran", Verdict: "better"}}}
	if v := words.verdicts(); !slices.Equal(v, []string{"start", "better"}) || words.best() != -1 {
		t.Errorf("results with no number: %q", v)
	}
}

func TestRoundRows(t *testing.T) {
	g := Group{Title: "Noise", Loop: noiseLoop(), Items: []Item{{ID: 1, Text: "Measure", Status: StatusDone}, {ID: 2, Text: "Fit", Status: StatusActive}}}
	var got []string
	ids := map[int]bool{}
	for _, it := range g.roundRows(-1000) {
		got = append(got, strings.Join([]string{it.Text, it.right, it.verdict}, "|"))
		ids[it.ID] = true
	}
	want := []string{"Hiss level (dB)||", "Goal: below −40 dB, lower is better||", "||", "Fit||running",
		"Longer averaging|-24.3 dB|worse", "Lower the gain|−24.5 dB|best", "Baseline|−21.0 dB|start"}
	if !slices.Equal(got, want) || len(ids) != len(want) {
		t.Errorf("rows = %q, ids %v", got, ids)
	}
	g.Loop.Pass = 3 // round 3 was the last
	if n := len(g.roundRows(-1000)); n != 6 {
		t.Errorf("a finished loop has %d rows, want 6", n)
	}
}

func TestFolding(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	l := &List{Groups: []Group{
		{Title: "Fix", Items: []Item{{ID: 1, Text: "a", Status: StatusDone}, {ID: 2, Text: "b", Status: StatusActive}}},
		{Title: "Fix", Items: []Item{{ID: 3, Text: "c"}}},
		{Title: "Noise", Loop: noiseLoop(), Items: []Item{{ID: 4, Text: "d"}}}}}
	l.normalize()
	files := []changedFile{{path: "a.go", added: 3, removed: 1}}
	open := withExtras(l, files, nil)
	rows, all := layout(open)
	folds := map[string]bool{}
	var keys []string
	for _, rw := range rows {
		if k := rowKey(rw); k != "" {
			keys = append(keys, k)
			if rw.kind == rowHeader {
				folds[rw.group.key] = true
			}
		}
	}
	if len(keys) != 7 || len(folds) != 6 { // and the chart's step has no row of its own
		t.Fatalf("selectable = %q, groups %v", keys, folds)
	}
	if err := saveFolds("l", folds); err != nil {
		t.Fatal(err)
	}
	v := withExtras(l, files, loadFolds("l"))
	rows, h := layout(v)
	if len(rows) != 4 || h >= all {
		t.Errorf("everything folded: %d rows, %v tall (%v open)", len(rows), h, all)
	}
	var notes []string
	for _, g := range v.Groups {
		notes = append(notes, g.note)
	}
	want := []string{"round 4 of 10", "round 4 of 10, best −24.5 dB", "1 of 3", "1 changed, +3 −1"}
	if !slices.Equal(notes, want) {
		t.Errorf("notes = %q", notes)
	}
	if v.Groups[2].progress() != 0.5 {
		t.Errorf("folding changed a group's ring: %v", v.Groups[2].progress())
	}
	if activeID(v) != 2 {
		t.Errorf("the active item was lost: %d", activeID(v))
	}
	if off, _ := followOffset(v, 100); rows[2].center < off || rows[2].center > off+100 {
		t.Errorf("following the folded active item scrolls to %v", off)
	}
	if len(l.Groups[0].Items) != 2 {
		t.Error("folding changed the list itself")
	}
}

func TestPlanAndRoundCommands(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("REX_BLOCK", "")
	dir := t.TempDir()
	plan := filepath.Join(dir, "plan.md")
	if err := os.WriteFile(plan, []byte("intro\n\n# Lower the floor\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	do := func(args ...string) error { return run(append([]string{"--list", "l"}, args...)) }
	for _, args := range [][]string{{"add", "-g", "Noise", "Measure"}, {"loop", "Noise", "1/10"}, {"plan", plan}} {
		if err := do(args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	if err := do("round", "Baseline", "−121"); err == nil {
		t.Error("a number nobody explained was accepted")
	}
	if err := do("round", "Baseline", "it crashed"); err != nil {
		t.Errorf("a result in words: %v", err)
	}
	if err := do("loop", "Noise", "2/10", "--measure", "Hiss level", "--unit", "dB"); err == nil {
		t.Error("a measure with no direction was accepted")
	}
	if err := do("loop", "Noise", "2/10", "--measure", "Hiss level", "--unit", "dB", "--lower", "--goal", "below −40"); err != nil {
		t.Fatal(err)
	}
	if err := do("round", "Lower gain", "−124"); err != nil {
		t.Fatal(err)
	}
	l, _ := loadList(listPath("l"))
	if lp := l.Groups[0].Loop; lp.Pass != 3 || len(lp.Passes) != 2 || lp.Passes[1].N != 2 || lp.Goal != "below −40" {
		t.Errorf("loop = %+v", lp)
	}
	if title, _ := readPlan(l.Plan); l.Plan != plan || title != "Lower the floor" {
		t.Errorf("plan = %q, %q", l.Plan, title)
	}
	if err := do("plan", filepath.Join(dir, "missing.md")); err == nil {
		t.Error("a missing plan was accepted")
	}
}
