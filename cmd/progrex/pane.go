package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// The viewer pane's block ID is kept beside the list so `show` is idempotent
// and `hide` can close it.
func viewerPath(name string) string { return filepath.Join(stateDir(), name+".viewer") }

func viewerOpen(name string) (string, bool) {
	data, err := os.ReadFile(viewerPath(name))
	if err != nil {
		return "", false
	}
	id := strings.TrimSpace(string(data))
	if id == "" {
		return "", false
	}
	if err := exec.Command("rex", "block", "inspect", id).Run(); err != nil {
		return id, false
	}
	return id, true
}

// The Rex server starts the viewer in its own environment, not the caller's,
// so the settings that change how the viewer draws or where it finds the
// list go on its command line.
var viewerSettings = []string{"PROGREX_FONT", "PROGREX_FONT_BOLD", "PROGREX_SCALE", "XDG_STATE_HOME"}

func viewerCommand(self, name string) []string {
	view := []string{self, "view", "--list", name, "--name-pane"}
	var settings []string
	for _, key := range viewerSettings {
		if value := os.Getenv(key); value != "" {
			settings = append(settings, key+"="+value)
		}
	}
	if len(settings) == 0 {
		return view
	}
	return slices.Concat([]string{"/usr/bin/env"}, settings, view)
}

// paneName is what the pane is called: the plan's title.
func paneName(l *List) string {
	if data, err := os.ReadFile(l.Plan); err == nil && l.Plan != "" {
		title, _ := parsePlan(string(data))
		name := ""
		for _, run := range inline(title) {
			name += run.s
		}
		if name = strings.TrimSpace(plain(name)); name != "" {
			return name
		}
		return strings.TrimSuffix(filepath.Base(l.Plan), filepath.Ext(l.Plan))
	}
	return "Todo"
}

func namePane(id, name string) {
	if id != "" {
		_ = exec.Command(tool("rex"), "block", "rename", "--", id, name).Run()
	}
}

type showOptions struct {
	split string
	ratio int
	label string // the pane's name
}

func showPane(name string, opt showOptions) error {
	if id, ok := viewerOpen(name); ok {
		fmt.Println(id)
		return nil
	}
	// Rex sets $REX_BLOCK in every pane, but $REX_SERVER only on a Mac.
	if _, err := exec.LookPath("rex"); err != nil || os.Getenv("REX_BLOCK") == "" && os.Getenv("REX_SERVER") == "" {
		return errors.New("not running inside Rex; run `progrex view` in a terminal that supports the kitty graphics protocol")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	args := []string{"split", "--focus=false", "--split", opt.split, "--ratio", strconv.Itoa(opt.ratio),
		"--shell=none", "--label", opt.label}
	if b := os.Getenv("REX_BLOCK"); b != "" {
		args = append(args, "-b", b)
	}
	args = append(args, "--")
	args = append(args, viewerCommand(self, name)...)
	if b := os.Getenv("REX_BLOCK"); b != "" {
		args = append(args, "--agent", b) // where the user's notes go
	}
	cmd := exec.Command("rex", args...)
	cmd.Stderr = os.Stderr
	outBytes, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("rex split: %w", err)
	}
	lines := strings.Fields(strings.TrimSpace(string(outBytes)))
	if len(lines) == 0 {
		return errors.New("rex split printed no block ID")
	}
	id := lines[len(lines)-1]
	// rex split doesn't apply --ratio yet (the split lands at 50/50), but a
	// move does, so re-place the new pane beside its anchor at the ratio.
	if b := os.Getenv("REX_BLOCK"); b != "" {
		_ = exec.Command("rex", "block", "move", id, opt.split, b, "--ratio", strconv.Itoa(opt.ratio)).Run()
	}
	if err := writeState(viewerPath(name), []byte(id+"\n")); err != nil {
		return err
	}
	fmt.Println(id)
	return nil
}

func hidePane(name string) error {
	id, ok := viewerOpen(name)
	os.Remove(viewerPath(name))
	if !ok {
		return nil
	}
	return exec.Command("rex", "block", "close", id).Run()
}
