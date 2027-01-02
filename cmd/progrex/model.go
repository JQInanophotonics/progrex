package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/sys/unix"
)

type Status string

const (
	StatusPending Status = "pending"
	StatusActive  Status = "active"
	StatusDone    Status = "done"
)

type Item struct {
	ID     int    `json:"id"`
	Text   string `json:"text"`
	Status Status `json:"status"`
	Edges  []Edge `json:"edges,omitempty"` // extra arrows, in a graph
	Depth  int    `json:"depth,omitempty"` // how many items it's inside of
	Note   bool   `json:"note,omitempty"`  // a detail of the one it's in, with nothing to check off

	// lines are where Text's wrapped lines start, as byte offsets, for the
	// width the list was last wrapped at (see renderer.wrapList); nil is
	// one line.
	lines []int

	// How it's drawn, and for the rows the viewer makes up, what they show.
	kind    itemKind
	pad     float64  // more (or less) room than a task's row
	in      float64  // how much further in than its section's items
	room    float64  // how wide its text could be if it weren't inside another
	num     int      // a round's number
	right   string   // a round's result, or the plan's name
	verdict string   // a word for how the round went
	bar     []block1 // the loop's rounds
	file    changedFile
	blocks  []block // the plan's
	tall    float64 // and how tall they are
	key     string  // what a note is about
}

// extra is how much taller than a one-line task the item's row is, in points.
func (it *Item) extra() float64 { return it.textExtra() + it.pad }

// textExtra is how much its wrapped lines add, in points.
func (it *Item) textExtra() float64 {
	if it.kind == kindPlan {
		return it.tall - itemPitch
	}
	if len(it.lines) < 2 {
		return 0
	}
	return float64(len(it.lines)-1) * lineH
}

type Group struct {
	Title string `json:"title"`
	// Progress overrides the ring's fill (0 to 1). Unset, it's the share of done items.
	Progress *float64 `json:"progress,omitempty"`
	Items    []Item   `json:"items"`
	Loop     *Loop    `json:"loop,omitempty"`
	Step     string   `json:"step,omitempty"` // the step of the plan's flowchart it's the todo of

	// What the viewer adds to its header.
	sub         string // after its title, dimmed
	key         string // names it for folding; "" can't be folded
	folded      bool
	part        bool   // it's a part of the Todo section
	hidesActive bool   // it's folded, with the active item in it
	note        string // shown at the right of its title
	short       string // the same, for when there's less room
}

type List struct {
	Groups []Group `json:"groups"`
	NextID int     `json:"next_id"`
	Repo   string  `json:"repo,omitempty"`    // whose changed files to show; "off" for none
	Plan   string  `json:"plan,omitempty"`    // the full plan, a Markdown file
	NoPlan bool    `json:"no_plan,omitempty"` // the agent said there is none
	// Steps is where the work is in the plan's flowchart, by node.
	Steps map[string]Status `json:"steps,omitempty"`
	// Trail is the arrows followed to get there, as "A>B".
	Trail []string `json:"trail,omitempty"`
	// Rounds is how each finished round of the flowchart's loops ended, by the
	// step the loop goes back to.
	Rounds map[string][]string `json:"rounds,omitempty"`
	// Numbers is what those loops improve and their results, by the same step.
	Numbers map[string]*Loop `json:"numbers,omitempty"`

	active int // the active item, when it may be folded away

	wrapKey string // the width and scale its items are wrapped for
}

func (g *Group) progress() float64 {
	if g.Progress != nil {
		return clamp01(*g.Progress)
	}
	done, n := 0.0, 0
	for _, it := range g.Items {
		if it.Note {
			continue
		}
		n++
		switch it.Status {
		case StatusDone:
			done++
		case StatusActive:
			done += 0.5
		}
	}
	if n == 0 {
		return 0
	}
	return done / float64(n)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// --- storage ------------------------------------------------------------

func stateDir() string {
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "progrex")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "progrex")
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// listName picks the list: --list, then $PROGREX_LIST, then the agent's
// pane ($REX_BLOCK) so each agent gets its own list, then "default".
func listName(flag string) string {
	for _, v := range []string{flag, os.Getenv("PROGREX_LIST"), os.Getenv("REX_BLOCK")} {
		if v != "" {
			return strings.Trim(unsafeName.ReplaceAllString(v, "-"), "-")
		}
	}
	return "default"
}

func listPath(name string) string { return filepath.Join(stateDir(), name+".json") }

func loadList(path string) (*List, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &List{NextID: 1}, nil
	}
	if err != nil {
		return nil, err
	}
	var l List
	if err := json.Unmarshal(data, &l); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	l.normalize()
	return &l, nil
}

func saveList(path string, l *List) error {
	l.normalize()
	data, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	return writeState(path, append(data, '\n'))
}

// writeState replaces a file in one step, readable only by the user: a plan
// or a list can say anything.
func writeState(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// locked runs f while no other command is changing the list at path: agents
// that share a list would otherwise overwrite each other's changes.
func locked(path string, f func() error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close() // unlocks
	for {
		if err = unix.Flock(int(lock.Fd()), unix.LOCK_EX); err != unix.EINTR {
			break
		}
	}
	if err != nil {
		return err
	}
	return f()
}

// plain drops control characters, which would act on the terminal when the
// list is printed.
func plain(s string) string {
	return strings.Map(func(c rune) rune {
		if c == '\t' || c == '\n' || c == '\r' {
			return ' '
		}
		if unicode.IsControl(c) {
			return -1
		}
		return c
	}, s)
}

// normalize fills in IDs and statuses so hand-written JSON works.
func (l *List) normalize() {
	max := 0
	for _, g := range l.Groups {
		for _, it := range g.Items {
			if it.ID > max {
				max = it.ID
			}
		}
	}
	if l.NextID <= max {
		l.NextID = max + 1
	}
	for gi := range l.Groups {
		g := &l.Groups[gi]
		g.Title, g.Step = plain(g.Title), plain(g.Step)
		if lp := g.Loop; lp != nil {
			lp.Measure, lp.Unit, lp.Goal = plain(lp.Measure), plain(lp.Unit), plain(lp.Goal)
			for i := range lp.Passes {
				lp.Passes[i].Change, lp.Passes[i].Result = plain(lp.Passes[i].Change), plain(lp.Passes[i].Result)
			}
		}
		for ii := range g.Items {
			it := &g.Items[ii]
			it.Text = plain(it.Text)
			if ii == 0 || it.Depth < 0 {
				it.Depth = 0
			} else {
				it.Depth = min(it.Depth, g.Items[ii-1].Depth+1)
			}
			if it.Note = it.Note && it.Depth > 0; it.Note {
				it.Status = StatusPending
			}
			if it.ID == 0 {
				it.ID = l.NextID
				l.NextID++
			}
			switch it.Status {
			case StatusPending, StatusActive, StatusDone:
			case "in_progress", "in-progress", "doing", "working":
				it.Status = StatusActive
			case "completed", "complete", "checked":
				it.Status = StatusDone
			default:
				it.Status = StatusPending
			}
		}
	}
}

func (l *List) find(id int) *Item {
	for gi := range l.Groups {
		for ii := range l.Groups[gi].Items {
			if l.Groups[gi].Items[ii].ID == id {
				return &l.Groups[gi].Items[ii]
			}
		}
	}
	return nil
}

// task is an item that can be checked off.
func (l *List) task(id int) (*Item, error) {
	it := l.find(id)
	if it == nil {
		return nil, fmt.Errorf("no item %d", id)
	}
	if it.Note {
		return nil, fmt.Errorf("item %d is a note, with nothing to check off", id)
	}
	return it, nil
}

// remove deletes an item and what's inside it.
func (l *List) remove(id int) bool {
	for gi := range l.Groups {
		items := l.Groups[gi].Items
		for ii := range items {
			if items[ii].ID == id {
				l.Groups[gi].Items = append(items[:ii], items[ii+1+subs(items, ii):]...)
				return true
			}
		}
	}
	return false
}

// group finds a group by case-insensitive title prefix, or by 1-based index.
func (l *List) group(ref string) *Group {
	if n, err := strconv.Atoi(ref); err == nil && n >= 1 && n <= len(l.Groups) {
		return &l.Groups[n-1]
	}
	lr := strings.ToLower(ref)
	for i := range l.Groups {
		if strings.ToLower(l.Groups[i].Title) == lr {
			return &l.Groups[i]
		}
	}
	for i := range l.Groups {
		if strings.HasPrefix(strings.ToLower(l.Groups[i].Title), lr) {
			return &l.Groups[i]
		}
	}
	return nil
}

// --- markdown -----------------------------------------------------------

var (
	headingRE = regexp.MustCompile(`^#{1,6}\s+(.*?)\s*$`)
	itemRE    = regexp.MustCompile(`^[-*+]\s+\[(.)\]\s+(.*?)\s*$`)
	bulletRE  = regexp.MustCompile(`^[-*+]\s+(.*?)\s*$`)
	idRE      = regexp.MustCompile(`\s*\{#(\d+)\}$`)
	stepRE    = regexp.MustCompile(`\s*\{step\s+([^}]*?)\s*\}`)
	loopRE    = regexp.MustCompile(`\s*\{loop (\d+)(?:/(\d+))?(?:\s+([^}]*))?\}$`)
)

// parseMarkdown reads a checklist:
//
//	# Group title
//	- [ ] pending item
//	- [~] active item        ([>] and [/] also mean active)
//	- [x] done item
//
// A heading can end with {step ID}, and then {loop ...}.
// An item further in than the one above it is inside that one. There, a bullet
// with no box is a note. Other indented lines under an item are skipped.
func parseMarkdown(src string) (*List, error) {
	l := &List{NextID: 1}
	var cur *Group
	var last *Item
	var nest nesting
	for n, line := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(line)
		indented := isIndented(line)
		switch {
		case trimmed == "":
			continue
		case headingRE.MatchString(trimmed) && !indented:
			g := Group{Title: headingRE.FindStringSubmatch(trimmed)[1]}
			if m := stepRE.FindStringSubmatch(g.Title); m != nil {
				g.Title, g.Step = strings.TrimSpace(strings.Replace(g.Title, m[0], "", 1)), m[1]
			}
			if m := loopRE.FindStringSubmatch(g.Title); m != nil {
				g.Title = strings.TrimSpace(strings.TrimSuffix(g.Title, m[0]))
				g.Loop = &Loop{}
				if err := g.Loop.describe(m[3]); err != nil {
					return nil, fmt.Errorf("line %d: %w", n+1, err)
				}
				g.Loop.Pass, _ = strconv.Atoi(m[1])
				g.Loop.Max, _ = strconv.Atoi(m[2])
			}
			l.Groups = append(l.Groups, g)
			cur, last, nest = &l.Groups[len(l.Groups)-1], nil, nil
		case indented && last != nil && !bulletRE.MatchString(trimmed) && !olRE.MatchString(trimmed):
			continue // other text under an item isn't kept
		default:
			depth := nest.at(line)
			text, status, isNote := "", StatusPending, false
			if m := itemRE.FindStringSubmatch(trimmed); m != nil {
				text = m[2]
				switch strings.ToLower(m[1]) {
				case "x":
					status = StatusDone
				case "~", ">", "/", "-", "*":
					status = StatusActive
				}
			} else if m := bulletRE.FindStringSubmatch(trimmed); m != nil {
				text, isNote = m[1], depth > 0
			} else if depth > 0 && olRE.MatchString(trimmed) {
				text, isNote = trimmed, true
			} else {
				return nil, fmt.Errorf("line %d: expected \"# Group\" or \"- [ ] item\", got %q", n+1, line)
			}
			if cur == nil {
				l.Groups = append(l.Groups, Group{})
				cur = &l.Groups[len(l.Groups)-1]
			}
			id := 0
			if m := idRE.FindStringSubmatch(text); m != nil {
				id, _ = strconv.Atoi(m[1])
				text = strings.TrimSpace(idRE.ReplaceAllString(text, ""))
			}
			cur.Items = append(cur.Items, Item{ID: id, Text: text, Status: status, Depth: depth, Note: isNote})
			last = &cur.Items[len(cur.Items)-1]
		}
	}
	l.normalize()
	return l, nil
}

// markdown prints the list in the format parseMarkdown reads, with each
// item's ID as a trailing {#n} so agents can refer to items.
func (l *List) markdown(withIDs bool) string {
	var b strings.Builder
	for gi, g := range l.Groups {
		if gi > 0 {
			b.WriteString("\n")
		}
		if g.Title != "" {
			fmt.Fprintf(&b, "# %s", g.Title)
			if g.Step != "" {
				fmt.Fprintf(&b, " {step %s}", g.Step)
			}
			if g.Loop != nil {
				fmt.Fprintf(&b, " {loop %d", g.Loop.Pass)
				if g.Loop.Max > 0 {
					fmt.Fprintf(&b, "/%d", g.Loop.Max)
				}
				if d := g.Loop.description(); d != "" {
					fmt.Fprintf(&b, " %s", d)
				}
				b.WriteString("}")
			}
			b.WriteString("\n")
		}
		for _, it := range g.Items {
			mark := " "
			switch it.Status {
			case StatusActive:
				mark = "~"
			case StatusDone:
				mark = "x"
			}
			b.WriteString(strings.Repeat("  ", it.Depth))
			if it.Note {
				fmt.Fprintf(&b, "- %s", it.Text)
			} else {
				fmt.Fprintf(&b, "- [%s] %s", mark, it.Text)
			}
			if withIDs {
				fmt.Fprintf(&b, " {#%d}", it.ID)
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

// keepFrom carries over what a checklist doesn't spell out: the finished
// passes and arrows of the list it replaces, and the repo. A list with no
// repo gets the one the command ran in.
func (l *List) keepFrom(old *List) {
	for gi := range l.Groups {
		g := &l.Groups[gi]
		for oi := range old.Groups {
			o := &old.Groups[oi]
			if o.Title != g.Title {
				continue
			}
			if g.Loop != nil && o.Loop != nil && len(g.Loop.Passes) == 0 {
				g.Loop.Passes = o.Loop.Passes
			}
			if g.Loop != nil && o.Loop != nil && g.Loop.Measure == "" {
				g.Loop.Measure, g.Loop.Unit, g.Loop.Better = o.Loop.Measure, o.Loop.Unit, o.Loop.Better
				if g.Loop.Goal == "" {
					g.Loop.Goal = o.Loop.Goal
				}
			}
			for i := range g.Items {
				for _, it := range o.Items {
					if it.ID == g.Items[i].ID && it.Text == g.Items[i].Text && len(g.Items[i].Edges) == 0 {
						g.Items[i].Edges = it.Edges
					}
				}
			}
		}
	}
	if l.Plan == "" {
		l.Plan, l.Steps, l.Trail, l.Rounds, l.Numbers = old.Plan, old.Steps, old.Trail, old.Rounds, old.Numbers
		l.NoPlan = l.NoPlan || old.NoPlan
	}
	if l.Repo == "" {
		l.Repo = old.Repo
	}
	if l.Repo == "" {
		if wd, err := os.Getwd(); err == nil {
			l.Repo, _ = gitRoot(wd)
		}
	}
}
