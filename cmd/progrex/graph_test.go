package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestLoopRoundTrip(t *testing.T) {
	src := "# Noise {loop 4/10 below -140}\n- [x] One {#1}\n- [~] Two {#2}\n"
	l, err := parseMarkdown(src)
	if err != nil {
		t.Fatal(err)
	}
	g := l.Groups[0]
	if g.Title != "Noise" || g.Loop == nil || g.Loop.Pass != 4 || g.Loop.Max != 10 || g.Loop.Goal != "below -140" {
		t.Fatalf("group = %+v, loop %+v", g, g.Loop)
	}
	if got := l.markdown(true); got != src {
		t.Errorf("markdown = %q", got)
	}
}

func TestGroupFlow(t *testing.T) {
	g := Group{Loop: &Loop{Pass: 1}, Items: []Item{{ID: 1, Text: "a"}, {ID: 2, Text: "b"}, {ID: 3, Text: "ok?"}}}
	f := g.flow()
	f.findBacks()
	if len(f.edges) != 3 || !f.edges[2].back || f.edges[2].to != 0 || f.nodes[2].shape != shapeDiamond {
		t.Errorf("a loop with no arrow back: %+v", f.edges)
	}
	g.Items[2].Edges = []Edge{{To: 2, Label: "no"}, {To: 99}}
	if f := g.flow(); len(f.edges) != 3 || f.edges[2].to != 1 || f.edges[2].label != "no" {
		t.Errorf("with its own arrow back: %+v", f.edges)
	}
}

func TestExtrasAreNotSaved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "l.json")
	l := &List{Groups: []Group{{Title: "A", Loop: &Loop{Pass: 2, Passes: []Pass{{Change: "x"}}}, Items: []Item{{Text: "s"}}}}}
	if err := saveList(path, l); err != nil {
		t.Fatal(err)
	}
	l, _ = loadList(path)
	if v := withExtras(l, []changedFile{{path: "a.go", added: 1}, {path: "b.bin", binary: true}}, nil); len(v.Groups) != 3 || len(v.Groups[2].Items) != 1 {
		t.Errorf("groups = %+v", v.Groups)
	}
	if len(l.Groups) != 1 || len(l.Groups[0].Loop.Passes) != 1 {
		t.Errorf("the list itself changed: %+v", l)
	}
}

func TestChangedFiles(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	write := func(name, s string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q")
	write("a file.txt", "1\n2\n")
	if f, err := changedFiles(dir); err != nil || len(f) != 1 || !f[0].isNew {
		t.Fatalf("before the first commit: %+v, %v", f, err)
	}
	run("add", ".")
	run("commit", "-qm", "x")
	write("a file.txt", "1\n3\n4\n")
	write("new.txt", "x\ny")
	f, err := changedFiles(dir)
	if err != nil || len(f) != 2 || f[0].path != "a file.txt" || f[0].added != 2 || f[0].removed != 1 || f[1].added != 2 {
		t.Errorf("changed = %+v, %v", f, err)
	}
}

func TestClickDecodes(t *testing.T) {
	var got []termEvent
	(&keyDecoder{}).feed([]byte("\x1b[<0;12;7M\x1b[<0;12;7m\x1b[<64;1;1M"), func(e termEvent) { got = append(got, e) })
	if len(got) != 3 || got[0].mouse != mouseDown || !got[1].click || got[1].col != 12 || got[1].row != 7 || got[2].scroll != wheelUp {
		t.Errorf("events = %+v", got)
	}
}
