package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"image"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The user's notes on a plan: each is about a paragraph of its text or a step
// of its flowchart. They go to the agent together, as one message, with what
// the user decided.

type note struct {
	Key   string `json:"key"`   // the stop it's about
	About string `json:"about"` // the same in words, for the agent
	Text  string `json:"text"`
}

type review struct {
	Plan  string `json:"plan"` // the plan the notes are on: its file and title
	Notes []note `json:"notes,omitempty"`
	Sent  string `json:"sent,omitempty"` // which version of the plan was last decided on
}

func reviewPath(name string) string { return filepath.Join(stateDir(), name+".review.json") }

// sentPath is the last message that went to the agent.
func sentPath(name string) string { return filepath.Join(stateDir(), name+".review.md") }

func loadReview(name string) (rv review) {
	if data, err := os.ReadFile(reviewPath(name)); err == nil {
		json.Unmarshal(data, &rv)
	}
	return rv
}

func saveReview(name string, rv review) error {
	data, err := json.MarshalIndent(rv, "", "  ")
	if err != nil {
		return err
	}
	return writeState(reviewPath(name), append(data, '\n'))
}

// planVersion tells one version of a plan from another.
func planVersion(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	h := fnv.New64a()
	h.Write(data)
	return strconv.FormatUint(h.Sum64(), 16)
}

// at is which note is about key, from 0, or -1.
func (rv *review) at(key string) int {
	return slices.IndexFunc(rv.Notes, func(n note) bool { return n.Key == key })
}

// put writes the note about key, replacing the one there. With no text it
// removes it.
func (rv *review) put(n note) {
	n.Text = strings.TrimSpace(n.Text)
	i := rv.at(n.Key)
	switch {
	case i < 0 && n.Text != "":
		rv.Notes = append(rv.Notes, n)
	case i >= 0 && n.Text == "":
		rv.Notes = slices.Delete(rv.Notes, i, i+1)
	case i >= 0:
		rv.Notes[i] = n
	}
}

// waits says whether the plan is waiting for the user's decision: work hasn't
// started, and they haven't decided on this version of it.
func (rv *review) waits(l *List) bool {
	if l.Plan == "" || len(l.Steps) > 0 {
		return false
	}
	for _, g := range l.Groups {
		if slices.ContainsFunc(g.Items, func(it Item) bool { return it.Status != StatusPending }) {
			return false
		}
	}
	return rv.Sent != planVersion(l.Plan)
}

type decision int

const (
	approve decision = iota
	change
	remark // notes while the work is under way
)

// message is what the agent gets: what the user decided, and their notes on the
// plan, each with where it is.
func (rv *review) message(d decision, plan string, where func(note) (place, text string)) (first, notes string) {
	switch d {
	case approve:
		first = "I reviewed the plan in progrex: approved, go ahead."
		if len(rv.Notes) > 0 {
			first = "I reviewed the plan in progrex: approved with these notes. Update the plan, then go ahead."
		}
	case change:
		first = "I reviewed the plan in progrex: please change it as in my notes, and wait for me to approve it before you start."
	case remark:
		first = "My notes on the plan, from progrex:"
	}
	if len(rv.Notes) == 0 {
		return first, ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Notes on %s (%s %s marks the text I selected):\n", plan, markOpen, markClose)
	for i, n := range rv.Notes {
		place, text := where(n)
		fmt.Fprintf(&b, "\n%d. %s\n", i+1, place)
		if text != "" {
			fmt.Fprintf(&b, "   Text: %s\n", text)
		}
		fmt.Fprintf(&b, "   Comment: %s\n", plain(n.Text))
	}
	return first, strings.TrimRight(b.String(), "\n")
}

// --- sending ----------------------------------------------------------------

// agentBlock is the agent's pane: the one that opened the viewer, or else the
// one the list is named after.
func agentBlock(flag, name string) string {
	if flag != "" {
		return flag
	}
	if id, ok := strings.CutPrefix(name, "block-"); ok {
		return "block:" + id
	}
	return ""
}

// asking says whether the program in a pane has a question open, by the
// status it reports: what's typed then would answer it.
func asking(block string) bool {
	out, err := exec.Command(tool("rex"), "do", "-b", block, "com.superlogical.terminal.program_status", "--json").Output()
	return err == nil && blocked(out)
}

func blocked(status []byte) bool {
	var s struct {
		Records []struct {
			State string `json:"state"`
		} `json:"records"`
	}
	json.Unmarshal(status, &s)
	for _, r := range s.Records {
		if r.State == "blocked" {
			return true
		}
	}
	return false
}

// typeMessage writes a message in the agent's pane and presses enter. Its first
// line is typed; the notes are pasted, so their line breaks don't send it.
func typeMessage(block, first, notes string) error {
	rex := tool("rex")
	do := func(args ...string) error {
		if out, err := exec.Command(rex, args...).CombinedOutput(); err != nil {
			if s := strings.TrimSpace(string(out)); s != "" {
				return errors.New(strings.SplitN(s, "\n", 2)[0])
			}
			return err
		}
		return nil
	}
	if err := do("block", "inspect", block); err != nil {
		return errors.New("the agent's pane is gone")
	}
	if notes != "" {
		first += " "
	}
	if err := do("send", "-b", block, "--", first); err != nil {
		return err
	}
	if notes != "" {
		time.Sleep(200 * time.Millisecond)
		if err := do("send", "-b", block, "--", "\x1b[200~"+notes+"\x1b[201~"); err != nil {
			return err
		}
	}
	time.Sleep(400 * time.Millisecond) // for the program to take the paste in
	return do("send-key", "-b", block, "enter")
}

// --- showing ----------------------------------------------------------------

const notesKey = "notes"

// blockText is a block's words on one line.
func blockText(b *block) string {
	s := ""
	for _, r := range b.runs {
		s += r.s
	}
	for _, row := range b.table {
		for _, cell := range row {
			for _, r := range cell {
				s += r.s + " "
			}
		}
	}
	return strings.Join(strings.Fields(s), " ")
}

// about says what a stop is, for the agent.
func (s stop) about() string {
	if s.step != nil && s.quote != "" {
		whole := s
		whole.quote = ""
		return fmt.Sprintf("%q, in %s", s.quote, strings.ToLower(whole.about()[:1])+whole.about()[1:])
	}
	switch {
	case s.step != nil && s.step.text == "":
		return "The loop back to step " + s.step.id
	case s.step != nil:
		return fmt.Sprintf("Step %s (%s)", s.step.id, s.step.text)
	case s.block != nil:
		t := []rune(blockText(s.block))
		if len(t) > 70 {
			t = append([]rune(strings.TrimSpace(string(t[:70]))), '…')
		}
		kind := "Text"
		if s.block.kind == blockTable {
			kind = "Table"
		}
		if s.spans {
			return fmt.Sprintf("%q", s.quote)
		}
		if s.quote != "" {
			return fmt.Sprintf("%q, in the %s %q", s.quote, strings.ToLower(kind), string(t))
		}
		return fmt.Sprintf("%s %q", kind, string(t))
	}
	return ""
}

// notable says whether the stop can have a note.
func (s stop) notable() bool {
	return s.step != nil && strings.HasPrefix(s.key, "step p") || s.block != nil
}

// withNotes adds the notes to what the viewer shows, under the plan.
func withNotes(l *List, rv review, folds map[string]bool) {
	if len(rv.Notes) == 0 {
		return
	}
	zero := 0.0
	g := Group{Title: "Your notes", Progress: &zero, key: notesKey, note: fmt.Sprint(len(rv.Notes))}
	if g.folded = isFolded(folds, notesKey); !g.folded {
		for i, n := range rv.Notes {
			g.Items = append(g.Items, Item{ID: -600000 - i, Status: StatusPending, Text: n.Text, kind: kindRemark, pad: lineH, num: i + 1, right: n.About, key: n.Key})
		}
	}
	at := 0
	for i := range l.Groups {
		if k := l.Groups[i].key; isPlanKey(k) || k == graphKey {
			at = i + 1
		}
	}
	l.Groups = slices.Insert(l.Groups, at, g)
}

// badge is the number of a note, in a filled circle.
func (r *renderer) badge(img *image.RGBA, n int, cx, cy float64) {
	s := strconv.Itoa(n)
	r.fillCircle(img, cx, cy, 9.2, r.pal.bg) // apart from what's under it
	r.fillCircle(img, cx, cy, 7.8, r.pal.accent)
	r.str(img, s, cx-r.widthAt(s, 10.5, weightBold)/2, cy+3.8, 10.5, weightBold, r.pal.check)
}

// remarkRow is a note in the list: what it's about, and under it the note.
func (r *renderer) remarkRow(img *image.RGBA, it *Item, left, right, cy float64, marks []span) {
	r.badge(img, it.num, left+boxCenter, cy)
	r.text(img, it.right, left+textX, cy+baselineOffset, false, r.gray(0.55), right-left-textX)
	lines, starts := itemLines(it)
	for i, line := range lines {
		var lm []span
		for _, m := range marks {
			if s, e := max(m.start, starts[i]), min(m.end, starts[i]+len(line)); s < e {
				lm = append(lm, span{s - starts[i], e - starts[i], m.current})
			}
		}
		r.textMarked(img, line, left+textX, cy+lineH+baselineOffset+float64(i)*lineH, false, r.pal.text, 0, lm)
	}
}

// noteEdit is the note being written.
type noteEdit struct {
	key, about string
	field      textField
	inList     bool // it's changed where it is in the list of notes
}

// stop is the key of the stop it's written at.
func (e *noteEdit) stop() string {
	if e.inList {
		return "note " + e.key
	}
	return e.key
}

const noteEmpty = "Write a comment"

// noteCard is where the note being written goes: under what it's about, or
// over it when that's past the end of the list.
func (r *renderer) noteCard(l *List, right, height float64) (c card, ok bool) {
	if r.edit == nil {
		return c, false
	}
	st, ok := findStop(stops(l), r.edit.stop())
	if !ok {
		return c, false
	}
	if r.edit.inList { // over the note itself, under what it's about
		c.x0 = marginLeft + indent + textX - cardPad
		c.x1 = math.Min(right, c.x0+480)
		c.y0 = st.y + lineH/2
		c.y1 = c.y0 + 2*cardPad + float64(len(r.wrapText(r.edit.field.text, c.x1-c.x0-2*cardPad-4, false)))*lineH + 4
		return c, true
	}
	if st.step != nil { // in its card, under its todo
		return r.openCard(l, right, height)
	}
	w := math.Min(right-marginLeft, 360)
	lines := r.wrapText(r.edit.field.text, w-2*cardPad-4, false)
	tall := 2*cardPad + float64(len(lines))*lineH + 4
	x := st.x
	if st.quote == "" {
		x = marginLeft + indent + w/2
	}
	c.x0 = math.Max(marginLeft, math.Min(x-w/2, right-w))
	c.x1 = c.x0 + w
	c.y0 = st.y + st.half + cardGap
	if over := st.y - st.half - cardGap - tall; c.y0+tall+cardGap > height && over > 0 {
		c.y0 = over
	}
	c.y1 = c.y0 + tall
	return c, true
}

// drawNote draws the note being written, moved down by dy.
func (r *renderer) drawNote(img *image.RGBA, c card, dy float64) {
	fill := r.pal.bg
	fill.A = 255
	r.fillRoundRect(img, c.x0, c.y0+dy, c.x1, c.y1+dy, 9, fill)
	r.fillRing(img, roundRect(c.x0, c.y0+dy, c.x1, c.y1+dy, 9), roundRect(c.x0+1.8, c.y0+dy+1.8, c.x1-1.8, c.y1+dy-1.8, 7.2), r.pal.accent)
	r.noteText(img, c.x0+cardPad, c.x1-cardPad, c.y0+dy+cardPad)
	r.hint(img, "enter: save, esc: cancel", (c.x0+c.x1)/2, c.y1+dy+2)
}

const fieldPad = 8.0

// fieldTall is how tall the field for a note is in a step's card.
func (r *renderer) fieldTall(w float64) float64 {
	return 2*fieldPad + float64(len(r.wrapText(r.edit.field.text, w-2*fieldPad-4, false)))*lineH
}

// drawField draws that field from x0 to x1, with its top at y.
func (r *renderer) drawField(img *image.RGBA, x0, x1, y float64) {
	r.fillRoundRect(img, x0, y, x1, y+r.fieldTall(x1-x0), 6, r.gray(0.07))
	r.noteText(img, x0+fieldPad, x1-fieldPad, y+fieldPad+1)
}

// noteText draws the note being written, with its cursor.
func (r *renderer) noteText(img *image.RGBA, x0, x1, y0 float64) {
	f := &r.edit.field
	x, y := x0, y0+lineH/2-2
	text := strings.ReplaceAll(f.text, "\t", " ")
	starts := r.wrapText(text, x1-x0-4, false)
	a, b := f.sel()
	face, track := r.fonts.face(false, r.px()), tracking*r.px()
	wide := func(s string) float64 { return r.measure(face, s, track) / r.scale }
	if text == "" {
		say := noteEmpty
		if _, _, ok := splitCard(r.edit.key); ok || isLetters(r.edit.key) {
			say = "Comment on the selected text"
		} else if strings.HasPrefix(r.edit.key, "step ") {
			say = "Select text above, or comment on the step"
		}
		r.text(img, say, x, y+baselineOffset, false, r.pal.doneText, 0)
	}
	for i, from := range starts {
		to := len(text)
		if i+1 < len(starts) {
			to = starts[i+1]
		}
		line, ly := text[from:to], y+float64(i)*lineH
		if s, e := max(a, from), min(b, to); s < e {
			r.fillRoundRect(img, x+wide(text[from:s])-1, ly-9, x+wide(text[from:e])+1, ly+9, 3, r.tint(0.38))
		}
		r.text(img, line, x, ly+baselineOffset, false, r.pal.text, 0)
		if f.cur >= from && (f.cur < to || i+1 == len(starts)) {
			cx := x + wide(text[from:f.cur])
			r.fillRect(img, cx, ly-8.5, cx+1.5, ly+8.5, r.pal.ink())
		}
	}
}

// --- the buttons ------------------------------------------------------------

// reviewBar is what the bottom of the pane shows for a review.
type reviewBar struct {
	show   bool
	notes  int
	waits  bool   // the plan is waiting for a decision
	picked bool   // S was pressed: a letter picks the button
	msg    string // instead of the buttons
}

const reviewBarPt = 44.0

type button struct {
	label  string
	d      decision
	x0, x1 float64
	strong bool
	off    bool // it needs a note first
}

// buttons lays them out from the right edge.
func (r *renderer) buttons(b reviewBar, right float64) (out []button) {
	if b.msg != "" {
		return nil
	}
	if b.waits {
		out = []button{{label: "Request changes", d: change, off: b.notes == 0}, {label: "Approve", d: approve, strong: true}}
	} else {
		out = []button{{label: "Send notes", d: remark, strong: true, off: b.notes == 0}}
	}
	if b.picked {
		for i := range out {
			out[i].label = map[decision]string{change: "r: ", approve: "a: ", remark: "s: "}[out[i].d] + out[i].label
		}
	}
	for i := len(out) - 1; i >= 0; i-- {
		out[i].x1 = right
		out[i].x0 = right - r.widthAt(out[i].label, 13, weightBold) - 24
		right = out[i].x0 - 8
	}
	return out
}

func (r *renderer) drawReviewBar(b reviewBar, widthPx, heightPx int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, widthPx, heightPx))
	right := float64(widthPx)/r.scale - marginRight + activeInset
	cy := float64(heightPx)/r.scale/2 + 1
	px := math.Max(1, math.Round(r.scale*0.6)) / r.scale
	r.fillRect(img, 0, 0, float64(widthPx)/r.scale, px, r.gray(0.17))
	if b.msg != "" {
		r.text(img, b.msg, marginLeft, cy+baselineOffset, false, r.gray(0.7), right-marginLeft)
		return img
	}
	all := r.buttons(b, right)
	for _, bt := range all {
		fill, text := r.gray(0.1), r.pal.text
		if bt.strong {
			fill, text = r.pal.accent, r.pal.check
		}
		if bt.off {
			fill, text = r.gray(0.05), r.gray(0.4)
		}
		r.fillRoundRect(img, bt.x0, cy-13, bt.x1, cy+13, 7, fill)
		r.str(img, bt.label, bt.x0+12, cy+4.6, 13, weightBold, text)
	}
	say := "Select text or click a step to comment"
	switch {
	case b.notes == 1:
		say = "1 note"
	case b.notes > 1:
		say = fmt.Sprint(b.notes, " notes")
	}
	if room := all[0].x0 - marginLeft - 8; r.textWidth(say, false, 0) <= room {
		r.text(img, say, marginLeft, cy+baselineOffset, false, r.gray(0.55), 0)
	}
	return img
}
