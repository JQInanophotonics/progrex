package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// changedFile is a file that differs from HEAD in the list's repo.
type changedFile struct {
	path           string // from the repo's root
	added, removed int
	binary, isNew  bool
}

// tool finds a program: Rex starts the viewer with a short PATH, so look in
// the usual places too.
func tool(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	for _, d := range []string{os.Getenv("REX_BIN_DIR"), filepath.Join(home, ".local/bin"), "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin"} {
		if p := filepath.Join(d, name); d != "" {
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
	}
	return name
}

func git(dir string, args ...string) ([]byte, error) {
	// The repo's own settings can name programs to run, and this runs on its
	// own every few seconds: don't let them. File names aren't patterns.
	safe := []string{"--no-optional-locks", "--literal-pathspecs", "-c", "core.fsmonitor=false", "-C", dir}
	return exec.Command(tool("git"), append(safe, args...)...).Output()
}

// gitDiff is git diff without the user's or the repo's own diff programs, so
// it's always a plain patch.
func gitDiff(dir string, args ...string) ([]byte, error) {
	return git(dir, append([]string{"diff", "--no-ext-diff", "--no-textconv", "--no-color", "--src-prefix=a/", "--dst-prefix=b/"}, args...)...)
}

func gitRoot(dir string) (string, error) {
	out, err := git(dir, "rev-parse", "--show-toplevel")
	return strings.TrimSpace(string(out)), err
}

// head is what the working tree is compared with: HEAD, or nothing at all in
// a repo with no commits yet.
func head(root string) string {
	if _, err := git(root, "rev-parse", "--verify", "-q", "HEAD"); err != nil {
		if empty, err := git(root, "hash-object", "-t", "tree", os.DevNull); err == nil {
			return strings.TrimSpace(string(empty))
		}
	}
	return "HEAD"
}

const maxFiles = 200

func changedFiles(root string) ([]changedFile, error) {
	out, err := gitDiff(root, "--numstat", "-z", "--no-renames", head(root))
	if err != nil {
		return nil, err
	}
	var files []changedFile
	for _, rec := range strings.Split(string(out), "\x00") {
		f := strings.SplitN(rec, "\t", 3)
		if len(f) != 3 {
			continue
		}
		c := changedFile{path: f[2], binary: f[0] == "-"}
		c.added, _ = strconv.Atoi(f[0])
		c.removed, _ = strconv.Atoi(f[1])
		files = append(files, c)
	}
	out, err = git(root, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return files, nil
	}
	for _, p := range strings.Split(string(out), "\x00") {
		if p == "" || len(files) >= maxFiles {
			continue
		}
		c := changedFile{path: p, isNew: true}
		if st, err := os.Lstat(filepath.Join(root, p)); err != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
			c.binary = true
		} else if data, err := os.ReadFile(filepath.Join(root, p)); err != nil || bytes.IndexByte(data, 0) >= 0 {
			c.binary = true
		} else {
			c.added = bytes.Count(data, []byte("\n"))
			if len(data) > 0 && data[len(data)-1] != '\n' {
				c.added++
			}
		}
		files = append(files, c)
	}
	return files[:min(len(files), maxFiles)], nil
}

// watchFiles sends the repo's changed files whenever they change. repo says
// which folder to look in, and may change.
func watchFiles(repo <-chan string, out chan<- []changedFile) {
	root, last := "", ""
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case r, ok := <-repo:
			if !ok {
				return
			}
			root = r
		case <-tick.C:
		}
		var files []changedFile
		if root != "" {
			var err error
			if files, err = changedFiles(root); err != nil {
				files = nil
			}
		}
		if s := fmt.Sprint(files); s != last {
			last = s
			out <- files
		}
	}
}

// openDiff shows one file's diff in leaf.
func openDiff(root string, f changedFile) error {
	args := []string{head(root), "--", f.path}
	if f.isNew {
		args = []string{"--no-index", "--", "/dev/null", f.path}
	}
	patch, err := gitDiff(root, args...) // --no-index exits 1 when they differ
	if len(patch) == 0 {
		if err != nil {
			return err
		}
		return errors.New("no changes")
	}
	tmp, err := os.CreateTemp("", "progrex-*.patch")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	tmp.Write(patch)
	tmp.Close()
	// The patch has to outlive leaf reading it.
	return openLeaf(root, filepath.Base(f.path), "diff", "--patch", tmp.Name())
}

// focused is the block with the focus in the session's active window.
func focused(rex, session string) string {
	out, err := exec.Command(rex, "api", "call", "-s", session, "session.view").Output()
	if err != nil {
		return ""
	}
	var view struct {
		Active  string `json:"active_window_id"`
		Windows []struct {
			ID      string `json:"window_id"`
			Focused string `json:"focused_block_id"`
		} `json:"windows"`
	}
	json.Unmarshal(out, &view)
	for _, w := range view.Windows {
		if w.ID == view.Active {
			return w.Focused
		}
	}
	return ""
}

// openLeaf runs leaf in a floating pane over the window, waits for it to
// quit, and comes back to the viewer's pane. Without leaf it's less, on the
// file that comes last in args.
func openLeaf(dir, label string, args ...string) error {
	rex, me := tool("rex"), os.Getenv("REX_BLOCK")
	if me == "" {
		return errors.New("not in Rex")
	}
	split := []string{"split", "-b", me, "--label", label, "--json", "-c", dir, "--"}
	if leaf := tool("leaf"); filepath.IsAbs(leaf) {
		split = append(split, leaf)
	} else {
		split, args = append(split, tool("less")), args[len(args)-1:]
	}
	out, err := exec.Command(rex, append(split, args...)...).Output()
	if err != nil {
		return err
	}
	var made struct {
		BlockIDs []string `json:"block_ids"`
	}
	if err := json.Unmarshal(out, &made); err != nil || len(made.BlockIDs) == 0 {
		return errors.New("rex split printed no block")
	}
	pane := made.BlockIDs[0]
	var self struct {
		SessionID string `json:"session_id"`
	}
	if out, err := exec.Command(rex, "whoami", "--json").Output(); err == nil {
		json.Unmarshal(out, &self)
	}
	session := self.SessionID
	if session == "" {
		session = os.Getenv("REX_SESSION")
	}
	req, _ := json.Marshal(map[string]any{"session_id": session, "block_id": pane, "bounds": []float64{0.06, 0.05, 0.88, 0.9}})
	exec.Command(rex, "api", "call", "session.float_block", string(req)).Run()
	// Rex may still be focusing the viewer for the click that got here, and
	// keys have to go to leaf. Going by way of the viewer makes it a change
	// even for an app that lags behind the server.
	time.Sleep(150 * time.Millisecond)
	exec.Command(rex, "focus", me).Run()
	exec.Command(rex, "focus", pane).Run()
	for until := time.Now().Add(1500 * time.Millisecond); time.Now().Before(until); time.Sleep(150 * time.Millisecond) {
		if focused(rex, session) == me {
			exec.Command(rex, "focus", pane).Run()
		}
	}
	for exec.Command(rex, "block", "inspect", "-s", session, pane).Run() == nil {
		time.Sleep(300 * time.Millisecond)
	}
	return exec.Command(rex, "focus", me).Run()
}
