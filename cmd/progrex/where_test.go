package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWhereNotesAre(t *testing.T) {
	src := "# Plan\n\n## First\n\nRun the test, fix it,\nthen run the test again.\n\n## Second\n\n- run the test\n- run the test\n\n| Run | Time |\n|---|---|\n| one | the test |\n| two | the test |\n\n```mermaid\nflowchart TD\n  A[Run the test] --> B{Good?}\n  B -->|no| A\n  B -->|yes| AB[Stop]\n```\n"
	p := filepath.Join(t.TempDir(), "p.md")
	if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	l := &List{NextID: 9, Plan: p, Groups: []Group{{Title: "Run", Step: "A", Items: []Item{{ID: 4, Text: "run the test", Status: StatusPending}, {ID: 5, Text: "run the test", Status: StatusPending}}}}}
	fonts, err := loadFonts()
	if err != nil {
		t.Fatal(err)
	}
	r := &renderer{fonts: fonts, scale: 2}
	out := withExtras(l, nil, nil)
	r.wrapList(out, 400)
	d := docOf(stops(out))
	text := string(d.r)
	// nth is the key of the nth place s is in.
	nth := func(d planDoc, s string, n int) string {
		for i := 0; i+len(s) <= len(d.r); i++ {
			if string(d.r[i:i+len(s)]) == s {
				if n--; n == 0 {
					return d.key(i, i+len(s))
				}
			}
		}
		t.Fatalf("no %q in %q", s, text)
		return ""
	}
	r.edit = &noteEdit{key: "step p0 A"}
	c, ok := r.openCard(out, 400, 900)
	if !ok {
		t.Fatal("no card")
	}
	card := r.cardDoc(c)
	for _, w := range []struct{ key, place, text string }{
		{nth(d, "the test", 1), `p.md:5, under "First"`, "Run ⟦the test⟧, fix it, then run the test again."},
		{nth(d, "the test", 2), `p.md:6, under "First"`, "Run the test, fix it, then run ⟦the test⟧ again."},
		{nth(d, "fix it, then", 1), `p.md:5-6, under "First"`, "Run the test, ⟦fix it, then⟧ run the test again."},
		{nth(d, "the test", 3), `p.md:10, list item, under "Second"`, "run ⟦the test⟧"},
		{nth(d, "the test", 4), `p.md:11, list item, under "Second"`, "run ⟦the test⟧"},
		{nth(d, "the test", 5), `p.md:15, table, under "Second"`, "one | ⟦the test⟧"},
		{nth(d, "the test", 6), `p.md:16, table, under "Second"`, "two | ⟦the test⟧"},
		{nth(d, "test\nrun", 1), `p.md:10-11, under "Second"`, "run the ⟦test⟧ / ⟦run⟧ the test"},
		{"step p0 A", `step A "Run the test" of the flowchart (p.md:20)`, ""},
		{"step p0 AB", `step AB "Stop" of the flowchart (p.md:22)`, ""},
		{"step p0 A" + cardSep + nth(card, "the test", 1), `the title of step A "Run the test" of the flowchart (p.md:20)`, "Run ⟦the test⟧"},
		{"step p0 A" + cardSep + nth(card, "the test", 2), `todo {#4} of step A "Run the test" of the flowchart (p.md:20)`, "run ⟦the test⟧"},
		{"step p0 A" + cardSep + nth(card, "the test", 3), `todo {#5} of step A "Run the test" of the flowchart (p.md:20)`, "run ⟦the test⟧"},
	} {
		if place, text := r.where(out, 400, note{Key: w.key}); place != w.place || text != w.text {
			t.Errorf("%q:\n got %s: %s\nwant %s: %s", w.key, place, text, w.place, w.text)
		}
	}
}
