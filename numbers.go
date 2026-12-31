package main

import (
	"errors"
	"fmt"
	"image"
	"math"
	"slices"
	"strings"
)

// The numbers of the plan's own loops: what each improves, and the result of
// each round, which progrex step asks for when a round ends.

// ended is what the agent says about the round that a step ends.
type ended struct {
	result, note, verdict string
}

// chartLoop finds a loop of the plan's flowcharts by the step it goes back to.
func (l *List) chartLoop(step string) (*flow, *flowLoop) {
	for _, b := range l.charts() {
		b.flow.findBacks()
		for _, lp := range b.flow.findLoops() {
			if n := b.flow.nodes[lp.head]; n.id == step || strings.EqualFold(n.text, step) {
				return b.flow, lp
			}
		}
	}
	return nil, nil
}

// unexplained are the loops whose number the agent said nothing about, by the
// step each goes back to.
func (l *List) unexplained() (out []*flowNode) {
	for _, b := range l.charts() {
		b.flow.findBacks()
		for _, lp := range b.flow.findLoops() {
			if n := b.flow.nodes[lp.head]; l.Numbers[n.id] == nil {
				out = append(out, n)
			}
		}
	}
	return out
}

const howToMeasure = "progrex loop %s --measure WHAT --unit UNIT --lower (or --higher) --goal GOAL"

// record keeps the result of the round that ends by going to step id, if one
// does: it went back, or out of a loop that has a number. It has to be given,
// so that the user sees whether each round helped.
func (f *flow) record(l *List, id string, e ended) error {
	given := e.result != "" || e.verdict != ""
	if l.hasLoop() {
		if given {
			return errors.New("this loop's results go with: progrex round CHANGE RESULT")
		}
		return nil
	}
	f.findBacks()
	loops := f.findLoops()
	slices.SortStableFunc(loops, func(a, b *flowLoop) int { return len(a.in) - len(b.in) })
	from, to := -1, -1
	for i, n := range f.nodes {
		if l.Steps[n.id] == StatusActive {
			from = i
		}
		if n.id == id {
			to = i
		}
	}
	var lp *flowLoop
	left := false
	if from >= 0 && from != to {
		for _, o := range loops {
			if o.in[from] && o.head == to {
				lp = o
			}
		}
		for _, o := range loops {
			if num := l.Numbers[f.nodes[o.head].id]; lp == nil && o.in[from] && !o.in[to] && num != nil && num.Measure != "" {
				lp, left = o, true
			}
		}
	}
	if lp == nil {
		if given {
			return fmt.Errorf("going to %s doesn't end a round, so it has no result", id)
		}
		return nil
	}
	head := f.nodes[lp.head]
	n := len(l.Rounds[head.id]) + 1
	num := l.Numbers[head.id]
	_, isNumber := number(e.result)
	switch {
	case (num == nil || num.Measure == "") && isNumber:
		return fmt.Errorf("say what %q is first: "+howToMeasure, e.result, head.id)
	case num == nil && !given:
		return fmt.Errorf("round %d of the loop at %s (%s) ends here, and the user wants to see its result. Say what number the loop improves: "+
			howToMeasure+", then: progrex step %s --result NUMBER --note \"what changed\". If its rounds give no number: progrex loop %s --no-number",
			n, head.id, head.text, head.id, id, head.id)
	case num != nil && num.Measure != "" && !given:
		return fmt.Errorf("round %d of the loop at %s (%s) ends here: what was its %s? progrex step %s --result NUMBER --note \"what changed\" (--result none if it gave none)",
			n, head.id, head.text, num.Measure, id)
	}
	if num == nil {
		num = &Loop{}
	}
	if e.result == "none" {
		e.result = ""
	}
	if l.Numbers == nil {
		l.Numbers = map[string]*Loop{}
	}
	l.Numbers[head.id] = num
	num.Passes = append(num.Passes, Pass{N: n, Change: e.note, Result: e.result, Verdict: e.verdict, Left: left})
	if left { // going back is noted by endRound
		how := f.nodes[from].text
		for _, a := range f.edges {
			if a.from == from && a.to == to && a.label != "" {
				how = a.label
			}
		}
		if l.Rounds == nil {
			l.Rounds = map[string][]string{}
		}
		l.Rounds[head.id] = append(l.Rounds[head.id], how)
	}
	return nil
}

// withNumbers adds to a counted loop what the agent said about its rounds.
func (lp *Loop) withNumbers(num *Loop, running bool) {
	if num == nil {
		return
	}
	lp.Max, lp.Measure, lp.Unit, lp.Better, lp.Goal = num.Max, num.Measure, num.Unit, num.Better, num.Goal
	lp.counted = num.Measure == ""
	for _, p := range num.Passes {
		if p.N < 1 || p.N > len(lp.Passes) {
			continue
		}
		at := &lp.Passes[p.N-1]
		if p.Change != "" {
			at.Change = p.Change
		}
		at.Result, at.Verdict = p.Result, p.Verdict
		if p.Left && p.N == len(lp.Passes) && !running {
			lp.Pass = p.N // it ended there
		}
	}
}

// --- the bar ----------------------------------------------------------------

// block1 is a round in the bar: its result, and a word for how it went,
// "running", or "" for one still to come.
type block1 struct{ value, word string }

func (lp *Loop) blocks(running bool) (out []block1) {
	for i, word := range lp.verdicts() {
		if word == "" {
			word = "no result"
		}
		out = append(out, block1{lp.value(lp.Passes[i]), word})
	}
	if len(out) < lp.Pass && running {
		out = append(out, block1{"now", "running"})
	} else if len(out) < lp.Pass && lp.chart {
		out = append(out, block1{"", "no result"}) // it's over
	}
	for len(out) < lp.Max {
		out = append(out, block1{})
	}
	return out
}

const (
	barH    = 19.0
	barGap  = 3.0
	barMost = 60.0 // how wide a block gets
	barText = 11.5
)

// barRow draws a block for each round with its result on it, when they fit.
func (r *renderer) barRow(img *image.RGBA, it *Item, left, right, cy float64) {
	left += noteX
	n := float64(len(it.bar))
	gap := barGap
	if n > 40 {
		gap = 1
	}
	w := math.Min(barMost, (right-left-gap*(n-1))/n)
	fits := true
	for _, b := range it.bar {
		fits = fits && r.widthAt(b.value, barText, weightBold) <= w-4
	}
	for i, b := range it.bar {
		col, text := r.gray(0.2), r.pal.text // no result to judge, or the first one
		switch b.word {
		case "":
			col = r.gray(0.07)
		case "running":
			col, text = r.pal.accent, r.pal.check
		case "better", "best", "worse":
			col = r.pal.verdict(b.word)
			if text = r.pal.bg; contrast(r.pal.text, col) > contrast(r.pal.bg, col) {
				text = r.pal.text
			}
		}
		x := left + float64(i)*(w+gap)
		r.fillRoundRect(img, x, cy-barH/2, x+w, cy+barH/2, math.Min(4, w/2), col)
		if fits && b.value != "" {
			r.str(img, b.value, x+w/2-r.widthAt(b.value, barText, weightBold)/2, cy+4.1, barText, weightBold, text)
		}
	}
}

// explain says what number the loop back to step improves, if any.
func (l *List) explain(step string, num Loop) error {
	f, lp := l.chartLoop(step)
	if lp == nil {
		return fmt.Errorf("no loop of the plan's flowchart goes back to %q, and no group has that name", step)
	}
	id := f.nodes[lp.head].id
	if old := l.Numbers[id]; old != nil {
		num.Passes = old.Passes
	}
	if l.Numbers == nil {
		l.Numbers = map[string]*Loop{}
	}
	l.Numbers[id] = &num
	return nil
}
