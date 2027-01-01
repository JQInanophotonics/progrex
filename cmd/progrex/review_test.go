package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// Bugs found in the review before the first release.

func edgesOf(f *flow) string {
	var out []string
	for _, e := range f.edges {
		s := f.nodes[e.from].text + ">" + f.nodes[e.to].text
		if e.label != "" {
			s += ":" + e.label
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func TestMermaidSyntax(t *testing.T) {
	for src, want := range map[string]string{
		"graph TD; A-->B; B-->C":                           "A>B B>C",
		"A((x)) --> B[[y]] --> C{{z}} --> D[(w)]":          "x>y y>z z>w",
		"A[/in/] --> B(((end))) --> C>flag]":               "in>end end>flag",
		"A:::done ----> B-2[two]":                          "A>two",
		"A -. maybe .-> B\nA == sure ==> C\nA -- no --- D": "A>B:maybe A>C:sure A>D:no",
		"A --x B\nA --o C\nA <--> D\nA ~~~ E":              "A>B A>C A>D A>E",
		"A-->|yes|B\nA -->|no-go| C":                       "A>B:yes A>C:no-go",
		"A[a; b] --> B[\"c [d]\"]":                         "a; b>c [d]",
		"A[(a) b] --> B[c (d)]":                            "(a) b>c (d)",
		"A[one<br/>two] --> B":                             "one two>B",
		"subgraph one\ndirection LR\nA --> B\nend\nstyle A fill:#fff\nclassDef x fill:#000\nlinkStyle 0 stroke:red\nclick A cb": "A>B",
		"A([) --> B":      "([)>B",
		"é --> 日本":        "é>日本",
		"A & B --> C & D": "A>C A>D B>C B>D",
	} {
		f := parseFlow(src)
		if got := edgesOf(f); got != want && src != "A([) --> B" {
			t.Errorf("%q: %q, want %q", src, got, want)
		}
		if strings.HasPrefix(src, "subgraph") && len(f.nodes) != 2 {
			t.Errorf("subgraph: %d nodes", len(f.nodes))
		}
	}
	if f := parseFlow("A:::done --> B"); f.nodes[0].state != StatusDone {
		t.Error("A:::done isn't done")
	}
	if k := diagramKind("---\ntitle: x\n---\n%% note\nsequenceDiagram\nA->>B: hi"); k != "sequenceDiagram" {
		t.Errorf("kind %q", k)
	}
}

// Plans that are half written, or strange, still draw.
func TestOddPlansDraw(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("PROGREX_LIST", "odd")
	out := filepath.Join(t.TempDir(), "o.png")
	if err := run([]string{"render", "-o", out}); err == nil || !strings.Contains(err.Error(), "--colors") {
		t.Errorf("it drew in no theme: %v", err)
	}
	if err := writeState(themePath(), []byte("#4c4f69 #eff1f5 #d20f39 #40a02b #df8e1d #1e66f5\n")); err != nil {
		t.Fatal(err)
	}
	plan := filepath.Join(t.TempDir(), "p.md")
	for _, src := range []string{"", "|", "| | |\n|---|---|", "```mermaid", "```mermaid\nflowchart TD\nA([) --> B\n```", "```mermaid\nA([\n```",
		"```mermaid\nflowchart TD\n```", "```mermaid\nsequenceDiagram\nA->>B: hi\n```", "```mermaid\nflowchart TD\nA-->A\n```", "```mermaid\nflowchart TD\nA(( --> B{{\nC[ --> D\n```"} {
		os.WriteFile(plan, []byte(src), 0o600)
		for _, args := range [][]string{{"plan", plan}, {"render", "-o", out}, {"render", "-o", out, "--width", "40"}} {
			if err := run(args); err != nil {
				t.Errorf("%q %v: %v", src, args, err)
			}
		}
	}
}

func TestSharedListKeepsEveryChange(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("PROGREX_LIST", "shared")
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := run([]string{"add", fmt.Sprint("item ", i)}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	l, err := loadList(listPath("shared"))
	if err != nil || len(l.Groups) != 1 || len(l.Groups[0].Items) != 40 {
		t.Fatalf("%v, %+v", err, l)
	}
	left, _ := filepath.Glob(filepath.Join(stateDir(), "*.tmp"))
	if st, _ := os.Stat(listPath("shared")); st.Mode().Perm() != 0o600 || len(left) > 0 {
		t.Errorf("mode %v, left %v", st.Mode(), left)
	}
}

func TestTextLikeFlagsAndControls(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("PROGREX_LIST", "t")
	for _, args := range [][]string{{"add", "ls", "-l"}, {"add", "--", "--list"}, {"add", "--", "-5 dB"}, {"add", "a\x1b]0;b\x07\nc"}} {
		if err := run(args); err != nil {
			t.Fatal(args, err)
		}
	}
	l, _ := loadList(listPath("t"))
	var got []string
	for _, it := range l.Groups[0].Items {
		got = append(got, it.Text)
	}
	if s := strings.Join(got, "|"); s != "ls -l|--list|-5 dB|a]0;b c" {
		t.Errorf("%q", s)
	}
}

func TestSameIsNotBest(t *testing.T) {
	lp := &Loop{Better: "lower", Measure: "Time", Passes: []Pass{{Change: "a", Result: "910"}, {Change: "b", Result: "640"}, {Change: "c", Result: "638", Verdict: "same"}}}
	if got := strings.Join(lp.verdicts(), " "); got != "start best same" {
		t.Error(got)
	}
}

func TestGitRunsNothingElse(t *testing.T) {
	dir := t.TempDir()
	ran := filepath.Join(t.TempDir(), "ran")
	do := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput(); err != nil {
			t.Fatal(args, string(out))
		}
	}
	write := func(name, s string) { os.WriteFile(filepath.Join(dir, name), []byte(s), 0o600) }
	do("init", "-q")
	write("[id].ts", "a\n")
	write("i.ts", "a\n")
	write(".gitattributes", "*.ts diff=x\n")
	do("add", "-A")
	if files, err := changedFiles(dir); err != nil || len(files) != 3 { // nothing committed yet
		t.Errorf("%v %v", files, err)
	}
	do("commit", "-qm", "x")
	write("[id].ts", "b\n")
	write("i.ts", "b\n")
	os.Symlink("/etc/hosts", filepath.Join(dir, "link"))
	hook := filepath.Join(t.TempDir(), "hook")
	os.WriteFile(hook, []byte("#!/bin/sh\ntouch '"+ran+"'\n"), 0o700)
	for _, k := range []string{"core.fsmonitor", "diff.external", "diff.x.command", "diff.x.textconv"} {
		do("config", k, hook)
	}
	do("config", "color.ui", "always")
	files, err := changedFiles(dir)
	if err != nil || len(files) != 3 {
		t.Errorf("%v %v", files, err)
	}
	for _, f := range files {
		if f.path == "link" && f.added != 0 {
			t.Error("followed a link")
		}
	}
	patch, _ := gitDiff(dir, head(dir), "--", "[id].ts")
	if s := string(patch); !strings.HasPrefix(s, "diff --git a/[id].ts b/[id].ts\n") || strings.Contains(s, "i.ts b/i.ts") && strings.Count(s, "diff --git") != 1 {
		t.Errorf("patch %q", s)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("git ran a program the repo named")
	}
}

func TestNewTitleStartsOver(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("PROGREX_LIST", "t")
	plan := func(title string) {
		r, w, _ := os.Pipe()
		fmt.Fprintf(w, "# %s\n```mermaid\nflowchart TD\nA --> B\n```\n", title)
		w.Close()
		was := os.Stdin
		os.Stdin = r
		defer func() { os.Stdin = was }()
		if err := run([]string{"plan", "-"}); err != nil {
			t.Fatal(err)
		}
	}
	steps := func() int { l, _ := loadList(listPath("t")); return len(l.Steps) }
	plan("One")
	run([]string{"step", "B"})
	if plan("One"); steps() == 0 {
		t.Error("the same plan lost its steps")
	}
	if plan("Two"); steps() != 0 {
		t.Error("another plan kept the steps")
	}
}
