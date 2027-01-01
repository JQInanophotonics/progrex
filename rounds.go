package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Loop is a group whose items repeat. Every round of it ends with a result:
// a value of Measure, in Unit, which should go lower or higher.
type Loop struct {
	Pass    int    `json:"pass"` // the round it's on
	Max     int    `json:"max,omitempty"`
	Measure string `json:"measure,omitempty"`
	Unit    string `json:"unit,omitempty"`
	Better  string `json:"better,omitempty"` // lower or higher
	Goal    string `json:"goal,omitempty"`
	Passes  []Pass `json:"passes,omitempty"` // the finished rounds

	chart   bool // one of the plan's flowchart, whose rounds are counted
	counted bool // and it has no number
	running bool // the work is in it
}

// Pass is a finished round.
type Pass struct {
	N       int    `json:"n,omitempty"`
	Change  string `json:"change"`
	Result  string `json:"result,omitempty"`
	Verdict string `json:"verdict,omitempty"` // better, worse, or same; "" to go by the results
	Left    bool   `json:"left,omitempty"`    // it was the last one: the work went on
}

// describe reads what follows the round in a heading: either just the goal,
// or "| measure | unit | lower | goal".
func (lp *Loop) describe(s string) error {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "|") {
		lp.Goal = trimGoal(s)
		return nil
	}
	f := strings.Split(s[1:], "|")
	for i := range f {
		f[i] = strings.TrimSpace(f[i])
	}
	if len(f) < 3 || len(f) > 4 || f[0] == "" || f[2] != "lower" && f[2] != "higher" {
		return errors.New("a loop's number is described as {loop 1/10 | what it is | unit | lower or higher | goal}")
	}
	lp.Measure, lp.Unit, lp.Better = f[0], f[1], f[2]
	if len(f) == 4 {
		lp.Goal = trimGoal(f[3])
	}
	return nil
}

func (lp *Loop) description() string {
	if lp.Measure == "" {
		return lp.Goal
	}
	s := "| " + lp.Measure + " | " + lp.Unit + " | " + lp.Better
	if lp.Goal != "" {
		s += " | " + lp.Goal
	}
	return s
}

// trimGoal drops a "goal:" the viewer writes itself.
func trimGoal(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 5 && strings.EqualFold(s[:5], "goal:") {
		s = strings.TrimSpace(s[5:])
	}
	return s
}

// of is which round it's on: "4 of 10".
func (lp *Loop) of() string {
	if lp.Max > 0 {
		return fmt.Sprintf("%d of %d", lp.Pass, lp.Max)
	}
	return fmt.Sprint(lp.Pass)
}

var numberRE = regexp.MustCompile(`^[-+]?(\d+\.?\d*|\.\d+)([eE][-+]?\d+)?`)

// number is the number a result starts with.
func number(s string) (float64, bool) {
	s = strings.ReplaceAll(strings.TrimSpace(s), "−", "-")
	v, err := strconv.ParseFloat(numberRE.FindString(s), 64)
	return v, err == nil
}

// value is a round's result without the unit, which is given once above.
func (lp *Loop) value(p Pass) string {
	s := strings.TrimSpace(p.Result)
	if lp.Unit != "" {
		s = strings.TrimSpace(strings.TrimSuffix(s, lp.Unit))
	}
	return s
}

// withUnit is a number with the loop's unit after it.
func (lp *Loop) withUnit(s string) string {
	if last := strings.TrimSpace(s); last == "" || lp.Unit == "" || strings.HasSuffix(last, lp.Unit) || !unicode.IsDigit(rune(last[len(last)-1])) {
		return s
	}
	return s + " " + lp.Unit
}

// best is which finished round has the best number, or -1 if there's no
// telling.
func (lp *Loop) best() int {
	at, top := -1, 0.0
	for i, p := range lp.Passes {
		v, ok := number(p.Result)
		if !ok || lp.Better == "" || p.Verdict == "same" || p.Verdict == "worse" {
			continue // the agent says it isn't
		}
		if at < 0 || lp.Better == "lower" && v < top || lp.Better == "higher" && v > top {
			at, top = i, v
		}
	}
	return at
}

func (lp *Loop) bestSoFar() string {
	i := lp.best()
	if i < 0 {
		return ""
	}
	return strings.TrimSpace(", best " + lp.value(lp.Passes[i]) + " " + lp.Unit)
}

// verdicts is a word for how each finished round went: what the agent said,
// or else how its number compares with the best one before it.
func (lp *Loop) verdicts() []string {
	out := make([]string, len(lp.Passes))
	best := lp.best()
	top, have := 0.0, false
	for i, p := range lp.Passes {
		v, ok := number(p.Result)
		switch {
		case i == best && len(lp.Passes) > 1:
			out[i] = "best"
		case lp.counted: // there's no number to judge by
			out[i] = p.Verdict
		case i == 0:
			out[i] = "start"
		case p.Verdict != "":
			out[i] = p.Verdict
		case ok && have && lp.Better != "" && v == top:
			out[i] = "same"
		case ok && have && lp.Better != "":
			out[i] = "worse"
			if (v < top) == (lp.Better == "lower") {
				out[i] = "better"
			}
		}
		if ok && p.Verdict != "same" && p.Verdict != "worse" && (!have || (v < top) == (lp.Better == "lower")) {
			top, have = v, true
		}
	}
	return out
}

// roundRows explains the loop's number, then lists its rounds, newest first,
// with the one that's running on top. Their IDs count down from id.
func (g *Group) roundRows(id int) []Item {
	lp := g.Loop
	var out []Item
	row := func(it Item) {
		it.Status = StatusPending
		out = append(out, it)
	}
	if lp.Measure != "" {
		s := lp.Measure
		if lp.Unit != "" {
			s += " (" + lp.Unit + ")"
		}
		row(Item{ID: id - 1, Text: s, kind: kindNote, pad: rowPad - 2})
	}
	var how []string
	if lp.Goal != "" {
		how = append(how, "Goal: "+lp.withUnit(lp.Goal))
	}
	if lp.Better != "" {
		how = append(how, lp.Better+" is better")
	}
	if len(how) > 0 {
		s := strings.Join(how, ", ")
		row(Item{ID: id - 2, Text: strings.ToUpper(s[:1]) + s[1:], kind: kindNote, pad: rowPad - 2})
	}
	if len(out) > 0 {
		out[len(out)-1].pad = rowPad + 3 // the bar is taller than a line
	}
	bar := len(out)
	row(Item{ID: id - 4, kind: kindBar, pad: 8})
	n, running := len(lp.Passes), false
	num := func(i int) int {
		if lp.Passes[i].N > 0 {
			return lp.Passes[i].N
		}
		return i + 1
	}
	if n == 0 || num(n-1) < lp.Pass {
		now := "Not started"
		for i := range g.Items {
			if g.Items[i].Status == StatusActive {
				now = g.Items[i].Text
			}
		}
		word := "running"
		if now == "Not started" {
			word = ""
			if n > 0 || g.progress() > 0 {
				now = "Between steps"
				if lp.chart {
					now = "Done" // it went on to a step outside
				}
			}
		}
		running = word != ""
		row(Item{ID: id - 3, Text: now, kind: kindPass, pad: rowPad, num: lp.Pass, verdict: word})
	}
	out[bar].bar = lp.blocks(running)
	words := lp.verdicts()
	for i := n - 1; i >= 0; i-- {
		row(Item{ID: id - 10 - i, Text: lp.Passes[i].Change, kind: kindPass, pad: rowPad, num: num(i), right: lp.withUnit(lp.value(lp.Passes[i])), verdict: words[i]})
	}
	return out
}

// readPlan is a plan file's title and what's in it.
func readPlan(path string) (string, []block) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "file not found", nil
	}
	title, blocks := parsePlan(string(data))
	if title == "" {
		title = filepath.Base(path)
	}
	return title, blocks
}

// --- folding ----------------------------------------------------------------

// Which groups are folded is the user's, not the agent's: it's kept beside
// the list, so rewriting the list doesn't unfold anything.
func foldsPath(name string) string { return filepath.Join(stateDir(), name+".folds") }

// It has only the groups the user folded or unfolded.
func loadFolds(name string) map[string]bool {
	out := map[string]bool{}
	if data, err := os.ReadFile(foldsPath(name)); err == nil {
		json.Unmarshal(data, &out)
	}
	return out
}

// waitingKey is set while the plan is waiting for the user to review it: its
// text starts open then. It isn't saved.
const waitingKey = "\x00waiting"

// isFolded says whether a group is folded. The changed files start that way,
// and so do the plan's text and the steps' todos when there's a graph.
func isFolded(folds map[string]bool, key string) bool {
	if folds == nil {
		return false
	}
	if on, ok := folds[key]; ok {
		return on
	}
	return key == "files" || key == planFoldedKey && !folds[waitingKey] || strings.HasPrefix(key, stepTodoKey)
}

func saveFolds(name string, folds map[string]bool) error {
	folds = maps.Clone(folds)
	delete(folds, waitingKey)
	data, err := json.Marshal(folds)
	if err != nil {
		return err
	}
	return writeState(foldsPath(name), data)
}

// rowKey names a row the user can select, or is "" for one they can't.
func rowKey(rw row) string {
	switch {
	case rw.kind == rowHeader && rw.group.key != "":
		return "group " + rw.group.key
	case rw.kind == rowItem && rw.item.kind == kindFile:
		return "file " + rw.item.file.path
	case rw.kind == rowItem && rw.item.kind == kindRemark:
		return "note " + rw.item.key
	}
	return ""
}

// --- drawing ----------------------------------------------------------------

const (
	noteX = 2.0  // notes and round numbers start here
	wordW = 52.0 // the column of words after the results
)

func (r *renderer) passRow(img *image.RGBA, it *Item, left, right, cy float64, marks []span) {
	y := cy + baselineOffset
	r.text(img, fmt.Sprint(it.num), left+noteX, y, false, r.gray(0.7), 0)
	col := r.gray(0.8)
	if v := r.pal.verdict(it.verdict); v != r.pal.doneText {
		col = v
	}
	if it.verdict == "running" {
		col = r.pal.ink()
	}
	w := r.textWidth(it.verdict, false, 0)
	r.text(img, it.verdict, right-w, y, false, col, 0)
	x := right - wordW
	if it.right != "" {
		most := (right - left) * 0.4
		x -= r.textWidth(it.right, true, most)
		r.text(img, it.right, x, y, true, col, most)
	}
	r.textMarked(img, it.Text, left+textX, y, false, r.pal.text, x-10-left-textX, marks)
}

func (r *renderer) noteRow(img *image.RGBA, it *Item, left, right, cy float64, marks []span) {
	lines, starts := itemLines(it)
	for i, line := range lines {
		a := starts[i]
		var lm []span
		for _, m := range marks {
			if s, e := max(m.start, a), min(m.end, a+len(line)); s < e {
				lm = append(lm, span{s - a, e - a, m.current})
			}
		}
		r.textMarked(img, line, left+noteX, cy+baselineOffset+float64(i)*lineH, false, r.gray(0.8), 0, lm)
	}
}
