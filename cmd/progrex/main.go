// progrex shows an agent's plan and progress in a Rex pane, drawn with the kitty
// graphics protocol. Agents drive it with short commands; the viewer pane
// redraws whenever the list changes.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const usage = `progrex: see what your coding agent is doing, live in a Rex pane

Usage: progrex [--list NAME] COMMAND [ARGS]

Showing the list
  show [--below] [--ratio PCT]               open the viewer beside your pane (30% by default, no focus change); idempotent.
                                             It needs a plan first, or --no-plan for a simple list of tasks
  hide                                       close the viewer pane
  review                                     print the last notes the user sent from the pane
  view [--scale N]
                                             run the viewer in this terminal (/ finds, q quits)
  render -o FILE.png [--width PT] [--height PT] [--scale N] [--colors "TEXT BACKGROUND RED GREEN YELLOW BLUE"]
                                             write a PNG of the list

Writing the whole list
  set [--json]        replace the list from stdin: a Markdown checklist (default) or JSON
  get [--json]        print the list; items end with {#ID}
  clear               empty the list

Changing items
  group TITLE                   add a group (no-op if it exists); later adds go to it
  add [-g GROUP] TEXT           add an item (to the last group unless -g); prints its ID
  start ID                      mark ID active (others active become pending; --also keeps them)
  done [ID...]                  mark done (no ID: the active items)
  next                          finish the active item and start the next open one
  undo ID...                    mark pending
  edit ID TEXT                  change an item's text
  rm ID...                      delete items

Graphs and loops
  loop GROUP ROUND/MAX [--measure WHAT --unit UNIT --lower|--higher] [--goal GOAL]
                                draw a group's items as a loop, and say what number it's improving;
                                off goes back to a checklist
  round [--better|--worse|--same] [--last] CHANGE [RESULT]
                                record the round that just ended and start the next one
  edge FROM TO [LABEL]          draw an extra arrow between two items; TO none removes FROM's
  files DIR|off                 list the changed files of the git repo DIR is in (by default, the
                                one set ran in)
  plan FILE|-|off               show the full plan, a Markdown file (or - to read it from stdin):
                                text, lists, tables, and Mermaid flowcharts
  step ID|TEXT|done|reset       where the work is in the plan's flowchart. When that ends a round of
                                a loop, give its result: --result NUMBER|none [--note CHANGE]
                                [--better|--worse|--same]
  loop STEP --measure WHAT --unit UNIT --lower|--higher [--goal GOAL]
  loop STEP --no-number         what the flowchart's loop back to STEP improves, if it has a number

In the pane
  ]] [[        the next or previous title          j k    the next or previous title, step or file
  za           fold or unfold (zo opens, zc closes, zR opens all, zM closes all)
  gg G         the top or the bottom               ^d ^u  half a page down or up
  h l          the step to the left or right, in the graph
  c            comment on the selected step or text of the plan (enter saves, esc cancels)
  S            send your notes: then a approves the plan, r asks for changes
  enter        on a step, shows its todo (again, esc or q closes it);
               on a file, opens its diff; else folds
  /  n N       search, next, previous              q      close
  A click on a title folds it, drag over the plan's text to comment on it (or
  double-click for a word, triple-click for a paragraph), on a step shows its todo
  with room for a comment, and on a file opens its diff.

Markdown checklist for set:
  # Group title
  # Group title {step B}        the todo of step B in the plan's flowchart
  # Loop title {loop 1/10 | Hiss level | dB | lower | below -40}
  - [ ] pending item
  - [~] active item
  - [x] done item

Agent skill
  skill install [--dir DIR]     install the skill for Claude Code (~/.claude/skills), or into DIR
  skill show                    print the skill

The list defaults to one per agent pane ($REX_BLOCK). Override with --list or $PROGREX_LIST.
Put -- before text that starts with a dash: progrex add -- "-5 dB of gain".
Settings: $PROGREX_FONT and $PROGREX_FONT_BOLD (font files), $PROGREX_SCALE, $XDG_STATE_HOME.
show passes them to the viewer pane.
`

var version = "0.1.10"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "progrex:", err)
		os.Exit(1)
	}
}

// needsPlan is what to tell an agent that has no plan to show, or "".
func (l *List) needsPlan() string {
	if l.NoPlan {
		return ""
	}
	const how = "progrex plan FILE (or - to write it on stdin). If you only agreed on it in the chat, write it down first. For a simple list of tasks with no plan: progrex show --no-plan"
	if l.Plan == "" {
		return "no plan yet, and the user wants to see it: " + how
	}
	if _, err := os.Stat(l.Plan); err != nil {
		return "the plan " + l.Plan + " is gone: " + how
	}
	return ""
}

// remind tells the agent what the pane is missing.
func remind(l *List) {
	if msg := l.needsPlan(); msg != "" {
		fmt.Fprintln(os.Stderr, "progrex:", msg)
		return
	}
	if missing := l.stepsWithoutTodo(); len(missing) > 0 {
		fmt.Fprintln(os.Stderr, "progrex: no todo for step", strings.Join(missing, ", ")+
			". To add one, give its group the step's ID: # Title {step ID}")
	}
	if loops := l.unexplained(); !l.hasLoop() && len(loops) > 0 {
		var at []string
		for _, n := range loops {
			at = append(at, n.id+" ("+n.text+")")
		}
		fmt.Fprintf(os.Stderr, "progrex: the user wants to see the result of each round, and nothing says yet what number the loop back to %s improves. For each: "+howToMeasure+
			", or progrex loop %s --no-number. Then progrex step asks for the result when a round ends: --result NUMBER --note \"what changed\"\n", strings.Join(at, ", "), loops[0].id, loops[0].id)
	}
	if unknown := l.unknownSteps(); len(unknown) > 0 {
		fmt.Fprintln(os.Stderr, "progrex: the plan's flowchart has no step", strings.Join(unknown, ", "))
	}
}

// charts are the plan's flowcharts.
func (l *List) charts() (out []block) {
	if l.Plan != "" {
		_, blocks := readPlan(l.Plan)
		for _, b := range blocks {
			if b.kind == blockFlow {
				out = append(out, b)
			}
		}
	}
	return out
}

// stepsWithoutTodo are the plan's steps with no group of tasks, but for the
// questions, and the rounded ones where it starts and ends.
func (l *List) stepsWithoutTodo() (out []string) {
	charts := l.charts()
	has := map[*flowNode]bool{}
	for i := range l.Groups {
		if n := l.Groups[i].stepOf(charts); n != nil && len(l.Groups[i].Items) > 0 {
			has[n] = true
		}
	}
	for _, b := range charts {
		for _, n := range b.flow.nodes {
			if n.shape == shapeBox && !has[n] {
				out = append(out, n.id+" ("+n.text+")")
			}
		}
	}
	return out
}

// unknownSteps are the steps that groups name and the plan doesn't have.
func (l *List) unknownSteps() (out []string) {
	charts := l.charts()
	for i := range l.Groups {
		if g := &l.Groups[i]; g.Step != "" && len(charts) > 0 && g.stepOf(charts) == nil {
			out = append(out, g.Step)
		}
	}
	return out
}

func run(args []string) error {
	listFlag := ""
	// --list may come before or after the command.
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--": // the rest is text, whatever it looks like
			rest = append(rest, args[i:]...)
			i = len(args)
		case a == "--list" || a == "-l" && len(rest) == 0:
			if i+1 >= len(args) {
				return errors.New("--list needs a name")
			}
			listFlag = args[i+1]
			i++
		case strings.HasPrefix(a, "--list="):
			listFlag = strings.TrimPrefix(a, "--list=")
		default:
			rest = append(rest, a)
		}
	}
	if len(rest) == 0 || rest[0] == "help" || rest[0] == "-h" || rest[0] == "--help" {
		fmt.Print(usage)
		return nil
	}
	if rest[0] == "skill" {
		return runSkill(rest[1:])
	}
	if rest[0] == "version" || rest[0] == "--version" {
		fmt.Println("progrex", version)
		return nil
	}
	name := listName(listFlag)
	path := listPath(name)
	cmd, args := rest[0], rest[1:]

	// mutate loads the list, applies f, saves, and prints the result.
	mutate := func(f func(l *List) error) error {
		return locked(path, func() error {
			l, err := loadList(path)
			if err != nil {
				return err
			}
			if err := f(l); err != nil {
				return err
			}
			return saveList(path, l)
		})
	}
	ids := func(args []string) ([]int, error) {
		var out []int
		for _, a := range args {
			n, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSuffix(strings.TrimPrefix(a, "{#"), "}"), "#"))
			if err != nil {
				return nil, fmt.Errorf("not an item ID: %q", a)
			}
			out = append(out, n)
		}
		return out, nil
	}
	setStatus := func(args []string, st Status) error {
		ns, err := ids(args)
		if err != nil {
			return err
		}
		return mutate(func(l *List) error {
			for _, n := range ns {
				it, err := l.task(n)
				if err != nil {
					return err
				}
				it.Status = st
			}
			return nil
		})
	}

	switch cmd {
	case "show":
		fs := flag.NewFlagSet("show", flag.ContinueOnError)
		below := fs.Bool("below", false, "split below instead of right")
		ratio := fs.Int("ratio", 30, "pane share of the split, percent")
		noPlan := fs.Bool("no-plan", false, "it's a simple list of tasks, with no plan")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if *noPlan {
			if err := mutate(func(l *List) error { l.NoPlan = true; return nil }); err != nil {
				return err
			}
		}
		l, err := loadList(path)
		if err != nil {
			return err
		}
		if msg := l.needsPlan(); msg != "" {
			return errors.New(msg)
		}
		split := "right"
		if *below {
			split = "below"
		}
		return showPane(name, showOptions{split: split, ratio: *ratio, label: paneName(l)})

	case "review":
		data, err := os.ReadFile(sentPath(name))
		if err != nil {
			return errors.New("the user hasn't sent any notes yet")
		}
		fmt.Print(string(data))
		return nil

	case "hide":
		return hidePane(name)

	case "view":
		fs := flag.NewFlagSet("view", flag.ContinueOnError)
		scale := fs.Float64("scale", 0, "device pixels per point (0: from the cell size)")
		agent := fs.String("agent", "", "the agent's pane, where the user's notes go")
		namePane := fs.Bool("name-pane", false, "name the pane after the plan")
		if err := fs.Parse(args); err != nil {
			return err
		}
		return runView(name, viewOptions{scale: *scale, name: *namePane, agent: *agent})

	case "render":
		fs := flag.NewFlagSet("render", flag.ContinueOnError)
		out := fs.String("o", "", "output PNG")
		width := fs.Float64("width", 520, "width in points")
		height := fs.Float64("height", 0, "height in points (0: fit the content)")
		scale := fs.Float64("scale", 2, "device pixels per point")
		colors := fs.String("colors", "", "a theme's text, background, red, green, yellow and blue, like \"#4c4f69 #eff1f5 ...\" (default: the one the pane was last drawn in)")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if *out == "" {
			return errors.New("render needs -o FILE.png")
		}
		l, err := loadList(path)
		if err != nil {
			return err
		}
		var files []changedFile
		if l.Repo != "" && l.Repo != "off" {
			files, _ = changedFiles(l.Repo)
		}
		rv, folds := loadReview(name), loadFolds(name)
		if rv.Plan != l.Plan+"\n"+paneName(l) {
			rv = review{}
		}
		waits := rv.waits(l)
		folds[waitingKey] = waits
		l = withExtras(l, files, folds)
		withNotes(l, rv, folds)
		fonts, err := loadFonts()
		if err != nil {
			return err
		}
		th, err := lastTheme()
		if *colors != "" {
			th, err = parseTheme(*colors)
		}
		if err != nil {
			return err
		}
		r := &renderer{fonts: fonts, scale: *scale, pal: th.palette(), dots: true, waits: waits}
		r.number(rv.Notes)
		r.wrapList(l, float64(int(*width**scale))/(*scale)-marginRight) // before measuring its height
		h := *height
		if h == 0 {
			_, h = layout(l)
			if h == 0 {
				h = 60
			}
		}
		off, _ := followOffset(l, h)
		if waits {
			off = 0
		}
		img := r.Render(l, int(*width**scale), int(h**scale), off)
		f, err := os.Create(*out)
		if err != nil {
			return err
		}
		defer f.Close()
		return png.Encode(f, img)

	case "set":
		fs := flag.NewFlagSet("set", flag.ContinueOnError)
		asJSON := fs.Bool("json", false, "stdin is JSON")
		if err := fs.Parse(args); err != nil {
			return err
		}
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
		var l *List
		trimmed := strings.TrimSpace(string(data))
		if *asJSON || strings.HasPrefix(trimmed, "{") {
			l = &List{}
			if err := json.Unmarshal(data, l); err != nil {
				return fmt.Errorf("parse JSON: %w", err)
			}
		} else if l, err = parseMarkdown(string(data)); err != nil {
			return err
		}
		if err := locked(path, func() error {
			if old, err := loadList(path); err == nil {
				l.keepFrom(old)
			}
			return saveList(path, l)
		}); err != nil {
			return err
		}
		fmt.Print(l.markdown(true))
		remind(l)
		return nil

	case "loop":
		if len(args) < 2 {
			return errors.New("loop needs GROUP and ROUND/MAX (or off), then what it's improving")
		}
		fs := flag.NewFlagSet("loop", flag.ContinueOnError)
		measure := fs.String("measure", "", "what the number is, such as \"Hiss level\"")
		unit := fs.String("unit", "", "its unit")
		lower := fs.Bool("lower", false, "lower is better")
		higher := fs.Bool("higher", false, "higher is better")
		goal := fs.String("goal", "", "when to stop, such as \"below -40\"")
		none := fs.Bool("no-number", false, "its rounds give no number (a loop of the plan's flowchart)")
		at, rest := args[1], args[2:]
		if strings.HasPrefix(at, "-") { // no round: the plan's own loop counts them
			at, rest = "", args[1:]
		}
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if *goal == "" {
			*goal = strings.Join(fs.Args(), " ")
		}
		if *measure != "" && *lower == *higher {
			return errors.New("say which way is better: --lower or --higher")
		}
		return mutate(func(l *List) error {
			g := l.group(args[0])
			if g != nil && at == "off" {
				g.Loop = nil
				return nil
			}
			pass, most := 0, 0
			if at != "" {
				p, m, _ := strings.Cut(at, "/")
				var err error
				pass, err = strconv.Atoi(p)
				if err == nil && m != "" {
					most, err = strconv.Atoi(m)
				}
				if err != nil {
					return fmt.Errorf("not a round number: %q", at)
				}
			}
			if g == nil || at == "" {
				if *none == (*measure != "") {
					return fmt.Errorf("say what number it improves ("+howToMeasure+"), or --no-number", args[0])
				}
				num := Loop{Max: most, Measure: *measure, Unit: *unit, Goal: trimGoal(*goal)}
				if *lower {
					num.Better = "lower"
				} else if *higher {
					num.Better = "higher"
				}
				return l.explain(args[0], num)
			}
			if g.Loop == nil {
				g.Loop = &Loop{}
			}
			g.Loop.Pass, g.Loop.Max = pass, most
			if *goal != "" {
				g.Loop.Goal = trimGoal(*goal)
			}
			if *measure != "" {
				g.Loop.Measure, g.Loop.Unit, g.Loop.Better = *measure, *unit, "lower"
				if *higher {
					g.Loop.Better = "higher"
				}
			}
			return nil
		})

	case "round", "pass":
		fs := flag.NewFlagSet("round", flag.ContinueOnError)
		group := fs.String("g", "", "the loop's group (default: the first loop)")
		better := fs.Bool("better", false, "it helped")
		worse := fs.Bool("worse", false, "it made things worse")
		same := fs.Bool("same", false, "it made no real difference")
		last := fs.Bool("last", false, "the loop is over: don't start another round")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() < 1 || fs.NArg() > 2 {
			return errors.New("round needs what changed, then an optional result, each quoted")
		}
		return mutate(func(l *List) error {
			var g *Group
			if *group != "" {
				g = l.group(*group)
			} else {
				for i := range l.Groups {
					if l.Groups[i].Loop != nil {
						g = &l.Groups[i]
						break
					}
				}
			}
			if g == nil || g.Loop == nil {
				return errors.New("no loop (start one with progrex loop)")
			}
			p := Pass{N: g.Loop.Pass, Change: fs.Arg(0), Result: fs.Arg(1)}
			if _, ok := number(p.Result); ok && g.Loop.Measure == "" {
				at := strings.ReplaceAll(g.Loop.of(), " of ", "/")
				return fmt.Errorf("say what %q is first: progrex loop %q %s --measure WHAT --unit UNIT --lower (or --higher) --goal GOAL",
					p.Result, g.Title, at)
			}
			switch {
			case *better:
				p.Verdict = "better"
			case *worse:
				p.Verdict = "worse"
			case *same:
				p.Verdict = "same"
			}
			g.Loop.Passes = append(g.Loop.Passes, p)
			for i := range g.Items {
				g.Items[i].Status = StatusDone
				if !*last {
					g.Items[i].Status = StatusPending
				}
			}
			if !*last {
				g.Loop.Pass++
				if len(g.Items) > 0 {
					g.Items[0].Status = StatusActive
				}
			}
			return nil
		})

	case "edge":
		if len(args) < 2 {
			return errors.New("edge needs FROM and TO (item IDs, or TO none), then an optional label")
		}
		from, err := ids(args[:1])
		if err != nil {
			return err
		}
		return mutate(func(l *List) error {
			it := l.find(from[0])
			if it == nil {
				return fmt.Errorf("no item %d", from[0])
			}
			if args[1] == "none" {
				it.Edges = nil
				return nil
			}
			to, err := ids(args[1:2])
			if err != nil {
				return err
			}
			if l.find(to[0]) == nil {
				return fmt.Errorf("no item %d", to[0])
			}
			if it.Depth > 0 || l.find(to[0]).Depth > 0 {
				return errors.New("an arrow goes between items that aren't inside another")
			}
			it.Edges = append(it.Edges, Edge{To: to[0], Label: strings.Join(args[2:], " ")})
			return nil
		})

	case "files":
		if len(args) != 1 {
			return errors.New("files needs a folder in a git repo, or off")
		}
		return mutate(func(l *List) error {
			if args[0] == "off" {
				l.Repo = "off"
				return nil
			}
			root, err := gitRoot(args[0])
			if err != nil || root == "" {
				return fmt.Errorf("%s isn't in a git repo", args[0])
			}
			l.Repo = root
			return nil
		})

	case "plan":
		if len(args) != 1 {
			return errors.New("plan needs a Markdown file, - to read one from stdin, or off")
		}
		file := ""
		var typed []byte
		switch args[0] {
		case "off":
		case "-":
			var err error
			if typed, err = io.ReadAll(os.Stdin); err != nil {
				return err
			}
			file = filepath.Join(stateDir(), name+".plan.md")
		default:
			var err error
			if file, err = filepath.Abs(args[0]); err != nil {
				return err
			}
			if st, err := os.Stat(file); err != nil {
				return err
			} else if st.IsDir() {
				return fmt.Errorf("%s is a folder", args[0])
			}
		}
		var now *List
		err := mutate(func(l *List) error {
			now, l.NoPlan = l, false
			another := l.Plan != file
			if args[0] == "-" {
				was, _ := readPlan(file)
				if err := writeState(file, typed); err != nil {
					return err
				}
				now, _ := readPlan(file)
				another = another || was != now // a rewrite of the same plan keeps its steps
			}
			if another {
				l.Plan, l.Steps, l.Trail, l.Rounds, l.Numbers = file, nil, nil, nil, nil
			}
			return nil
		})
		if err == nil && file != "" && len(now.Groups) > 0 {
			remind(now)
		}
		return err

	case "step":
		if len(args) == 0 {
			return errors.New("step needs a step of the plan's flowchart, by its ID or text; or done, or reset")
		}
		var e ended
		fs := flag.NewFlagSet("step", flag.ContinueOnError)
		fs.StringVar(&e.result, "result", "", "the result of the round that ends here, or none")
		fs.StringVar(&e.note, "note", "", "what changed in that round")
		for _, v := range []string{"better", "worse", "same"} {
			fs.BoolFunc(v, "how that round went", func(string) error { e.verdict = v; return nil })
		}
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() > 0 {
			return fmt.Errorf("step takes one step, and %q is left over (quote a step's text)", fs.Arg(0))
		}
		return mutate(func(l *List) error {
			switch args[0] {
			case "reset":
				l.Steps, l.Trail, l.Rounds = nil, nil, nil
				for _, num := range l.Numbers {
					num.Passes = nil
				}
				return nil
			case "done":
				for k, st := range l.Steps {
					if st == StatusActive {
						l.Steps[k] = StatusDone
					}
				}
				return nil
			}
			_, blocks := readPlan(l.Plan)
			var ids []string
			for _, b := range blocks {
				if b.kind != blockFlow {
					continue
				}
				for _, n := range b.flow.nodes {
					if n.id == args[0] || strings.EqualFold(n.text, args[0]) {
						if err := b.flow.record(l, n.id, e); err != nil {
							return err
						}
						b.flow.advance(l, n.id)
						return nil
					}
					ids = append(ids, n.id+" ("+n.text+")")
				}
			}
			if len(ids) == 0 {
				return errors.New("the plan has no flowchart (link one with progrex plan FILE)")
			}
			return fmt.Errorf("no step %q; the plan has %s", args[0], strings.Join(ids, ", "))
		})

	case "get", "list", "ls":
		fs := flag.NewFlagSet("get", flag.ContinueOnError)
		asJSON := fs.Bool("json", false, "print JSON")
		if err := fs.Parse(args); err != nil {
			return err
		}
		l, err := loadList(path)
		if err != nil {
			return err
		}
		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(l)
		}
		fmt.Print(l.markdown(true))
		return nil

	case "clear":
		return locked(path, func() error { return saveList(path, &List{NextID: 1}) })

	case "path":
		fmt.Println(path)
		return nil

	case "group":
		title := strings.Join(args, " ")
		if title == "" {
			return errors.New("group needs a title")
		}
		return mutate(func(l *List) error {
			for i, g := range l.Groups {
				if strings.EqualFold(g.Title, title) {
					// Move it last so the next add lands in it.
					l.Groups = append(append(l.Groups[:i:i], l.Groups[i+1:]...), g)
					return nil
				}
			}
			l.Groups = append(l.Groups, Group{Title: title})
			return nil
		})

	case "add":
		fs := flag.NewFlagSet("add", flag.ContinueOnError)
		group := fs.String("g", "", "group title (prefix) or 1-based index")
		active := fs.Bool("start", false, "add it as the active item")
		if err := fs.Parse(args); err != nil {
			return err
		}
		text := strings.Join(fs.Args(), " ")
		if text == "" {
			return errors.New("add needs text")
		}
		var id int
		err := mutate(func(l *List) error {
			var g *Group
			if *group != "" {
				if g = l.group(*group); g == nil {
					l.Groups = append(l.Groups, Group{Title: *group})
					g = &l.Groups[len(l.Groups)-1]
				}
			} else if len(l.Groups) > 0 {
				g = &l.Groups[len(l.Groups)-1]
			} else {
				l.Groups = append(l.Groups, Group{})
				g = &l.Groups[0]
			}
			l.normalize()
			id = l.NextID
			l.NextID++
			st := StatusPending
			if *active {
				st = StatusActive
			}
			g.Items = append(g.Items, Item{ID: id, Text: text, Status: st})
			return nil
		})
		if err == nil {
			fmt.Println(id)
		}
		return err

	case "start":
		fs := flag.NewFlagSet("start", flag.ContinueOnError)
		also := fs.Bool("also", false, "keep other active items active")
		if err := fs.Parse(args); err != nil {
			return err
		}
		ns, err := ids(fs.Args())
		if err != nil {
			return err
		}
		if len(ns) == 0 {
			return errors.New("start needs an item ID")
		}
		return mutate(func(l *List) error {
			for _, n := range ns {
				if _, err := l.task(n); err != nil {
					return err
				}
			}
			if !*also {
				for gi := range l.Groups {
					for ii := range l.Groups[gi].Items {
						if it := &l.Groups[gi].Items[ii]; it.Status == StatusActive {
							it.Status = StatusPending
						}
					}
				}
			}
			for _, n := range ns {
				l.find(n).Status = StatusActive
			}
			return nil
		})

	case "done", "check":
		if len(args) > 0 {
			return setStatus(args, StatusDone)
		}
		return mutate(func(l *List) error {
			for gi := range l.Groups {
				for ii := range l.Groups[gi].Items {
					if it := &l.Groups[gi].Items[ii]; it.Status == StatusActive {
						it.Status = StatusDone
					}
				}
			}
			return nil
		})

	case "next":
		var started *Item
		err := mutate(func(l *List) error {
			for gi := range l.Groups {
				for ii := range l.Groups[gi].Items {
					if it := &l.Groups[gi].Items[ii]; it.Status == StatusActive {
						it.Status = StatusDone
						if openSubs(l.Groups[gi].Items, ii) {
							it.Status = StatusPending // what's inside it comes first
						}
					}
				}
			}
			for gi := range l.Groups {
				for ii := range l.Groups[gi].Items {
					if it := &l.Groups[gi].Items[ii]; it.Status == StatusPending && !it.Note && started == nil && !openSubs(l.Groups[gi].Items, ii) {
						it.Status = StatusActive
						started = it
					}
				}
			}
			return nil
		})
		if err == nil {
			if started != nil {
				fmt.Printf("%s {#%d}\n", started.Text, started.ID)
			} else {
				fmt.Println("all done")
			}
		}
		return err

	case "undo", "uncheck":
		return setStatus(args, StatusPending)

	case "edit":
		if len(args) < 2 {
			return errors.New("edit needs an ID and text")
		}
		ns, err := ids(args[:1])
		if err != nil {
			return err
		}
		return mutate(func(l *List) error {
			it := l.find(ns[0])
			if it == nil {
				return fmt.Errorf("no item %d", ns[0])
			}
			it.Text = strings.Join(args[1:], " ")
			return nil
		})

	case "rm", "remove", "delete":
		ns, err := ids(args)
		if err != nil {
			return err
		}
		return mutate(func(l *List) error {
			for _, n := range ns {
				if l.find(n) == nil {
					return fmt.Errorf("no item %d", n)
				}
			}
			for _, n := range ns {
				l.remove(n) // or it went with the one it was in
			}
			return nil
		})

	case "progress":
		if len(args) != 2 {
			return errors.New("progress needs GROUP and PCT (or auto)")
		}
		return mutate(func(l *List) error {
			g := l.group(args[0])
			if g == nil {
				return fmt.Errorf("no group %q", args[0])
			}
			if args[1] == "auto" {
				g.Progress = nil
				return nil
			}
			pct, err := strconv.ParseFloat(strings.TrimSuffix(args[1], "%"), 64)
			if err != nil {
				return fmt.Errorf("not a percentage: %q", args[1])
			}
			v := clamp01(pct / 100)
			g.Progress = &v
			return nil
		})
	}
	return fmt.Errorf("unknown command %q (try progrex help)", cmd)
}
