package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const notedPlan = "# Make it fast\n\nChange **one thing** per round.\n\n- measure first\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n```mermaid\nflowchart TD\nA[Profile] --> B[Change]\nB --> C{Faster?}\nC -->|no| B\nC -->|yes| D[Write it up]\n```\n"

func notedList(t *testing.T) *List {
	t.Helper()
	p := filepath.Join(t.TempDir(), "p.md")
	if err := os.WriteFile(p, []byte(notedPlan), 0o600); err != nil {
		t.Fatal(err)
	}
	return &List{NextID: 1, Plan: p}
}

func shownList(t *testing.T, l *List, rv review) (*List, []stop, *renderer) {
	t.Helper()
	fonts, err := loadFonts()
	if err != nil {
		t.Fatal(err)
	}
	r := &renderer{fonts: fonts, scale: 2}
	folds := map[string]bool{waitingKey: rv.waits(l)}
	out := withExtras(l, nil, folds)
	withNotes(out, rv, folds)
	r.wrapList(out, 400)
	return out, stops(out), r
}

func TestNotesPutAndMessage(t *testing.T) {
	var rv review
	rv.put(note{"a", "Step A", " first "})
	rv.put(note{"b", "Step B", "second\nline"})
	rv.put(note{"a", "Step A", "changed"})
	here := func(n note) (string, string) { return "at " + n.Key, "" }
	first, notes := rv.message(change, "/p.md", here)
	if !strings.HasPrefix(notes, "Notes on /p.md") || !strings.HasSuffix(notes, "\n\n1. at a\n   Comment: changed\n\n2. at b\n   Comment: second line") || !strings.Contains(first, "wait for me to approve") {
		t.Errorf("%q %q", first, notes)
	}
	rv.put(note{"a", "Step A", "  "})
	if len(rv.Notes) != 1 || rv.at("a") >= 0 {
		t.Errorf("an emptied note stays: %+v", rv.Notes)
	}
	if first, _ := (&review{}).message(approve, "", here); !strings.Contains(first, "approved") {
		t.Error(first)
	}
}

func TestPlanWaitsUntilDecidedOrStarted(t *testing.T) {
	l := notedList(t)
	rv := review{}
	if !rv.waits(l) {
		t.Error("a new plan doesn't wait")
	}
	rv.Sent = planVersion(l.Plan)
	if rv.waits(l) {
		t.Error("it waits after the decision")
	}
	os.WriteFile(l.Plan, []byte(notedPlan+"\nmore\n"), 0o600)
	if !rv.waits(l) {
		t.Error("a changed plan doesn't wait again")
	}
	l.Steps = map[string]Status{"A": StatusActive}
	if rv.waits(l) {
		t.Error("it waits while work is under way")
	}
	l.Steps, l.Groups = nil, []Group{{Items: []Item{{ID: 1, Status: StatusActive}}}}
	if rv.waits(l) {
		t.Error("it waits with a task running")
	}
}

func TestEverythingInThePlanCanHaveANote(t *testing.T) {
	_, all, _ := shownList(t, notedList(t), review{})
	var got []string
	for _, s := range all {
		if s.notable() {
			got = append(got, s.about())
		}
	}
	want := `Text "Change one thing per round."|Text "measure first"|Table "a b 1 2"|Step A (Profile)|Step B (Change)|Step C (Faster?)|Step D (Write it up)`
	if s := strings.Join(got, "|"); s != want {
		t.Errorf("%s\nwant %s", s, want)
	}
}

func TestNotesAreListedUnderTheGraph(t *testing.T) {
	l := notedList(t)
	out, all, _ := shownList(t, l, review{Notes: []note{{"step p0 C", "Step C (Faster?)", "three runs"}}})
	if s := strings.Join(titles(out), "|"); !strings.HasPrefix(s, "Plan|Graph|Your notes") {
		t.Error(s)
	}
	found := false
	for _, s := range all {
		found = found || s.key == "note step p0 C"
	}
	if !found {
		t.Error("the note can't be selected")
	}
}

func TestNoteCardFits(t *testing.T) {
	l := notedList(t)
	out, all, r := shownList(t, l, review{})
	_, h := layout(out)
	for _, s := range all {
		if !s.notable() {
			continue
		}
		r.edit = &noteEdit{key: s.key}
		r.edit.field.insert(strings.Repeat("compare three runs ", 8), editNone)
		c, ok := r.noteCard(out, 400, h)
		if !ok || c.x0 < marginLeft-0.1 || c.x1 > 400.1 || c.covers(c.x0+20, s.y, -1) && s.step != nil {
			t.Errorf("%s: %v %+v", s.key, ok, c)
		}
	}
}

func TestButtons(t *testing.T) {
	fonts, _ := loadFonts()
	r := &renderer{fonts: fonts, scale: 2}
	for _, c := range []struct {
		b    reviewBar
		want string
	}{
		{reviewBar{waits: true}, "Request changes off|Approve"},
		{reviewBar{waits: true, notes: 1}, "Request changes|Approve"},
		{reviewBar{notes: 1}, "Send notes"},
		{reviewBar{notes: 1, msg: "Sending"}, ""},
	} {
		var got []string
		for _, b := range r.buttons(c.b, 300) {
			s := b.label
			if b.off {
				s += " off"
			}
			got = append(got, s)
			if b.x0 < 0 || b.x1 > 300 {
				t.Errorf("%s at %v to %v", b.label, b.x0, b.x1)
			}
		}
		if s := strings.Join(got, "|"); s != c.want {
			t.Errorf("%q, want %q", s, c.want)
		}
	}
}

func TestAgentAndStatus(t *testing.T) {
	if a := agentBlock("", "block-01a2"); a != "block:01a2" {
		t.Error(a)
	}
	if a := agentBlock("", "shared"); a != "" {
		t.Error(a)
	}
	if !blocked([]byte(`{"records":[{"state":"blocked"}]}`)) || blocked([]byte(`{"records":[{"state":"working"}]}`)) || blocked(nil) {
		t.Error("status misread")
	}
}

func TestWaitingIsntSaved(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if err := saveFolds("x", map[string]bool{waitingKey: true, "a": true}); err != nil {
		t.Fatal(err)
	}
	if f := loadFolds("x"); len(f) != 1 || !f["a"] {
		t.Errorf("%v", f)
	}
}
