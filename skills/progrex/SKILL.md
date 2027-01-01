---
name: progrex
description: Show the user your live progress in a Rex pane beside yours - the plan, its flowchart with the running step, the todo list, loop rounds with their results, and the changed files. Use at the start of any multi-step task in a Rex terminal (three or more steps, or when the user says "show your plan", "todo list", "show progress", "what are you working on", "where are you at"), and keep it updated as you work. Drive it with the `progrex` CLI.
---

# progrex: your progress, visible in Rex

`progrex` draws your work as a picture in a split pane next to your own pane:
the plan, its flowchart, the todo list, and the files that changed. The pane
redraws on its own whenever something changes, so the user can glance over and
see what you're doing and what's left.

Each agent pane gets its own list automatically (keyed by `$REX_BLOCK`), so you
don't need to name it.

## Start of a task

The user opens the pane to see the plan, so link the plan first, then write the
todo, then open the pane.

````bash
progrex plan path/to/plan.md    # or write it on stdin: progrex plan - <<'EOT'
progrex set <<'EOF'
# Profile the page {step A}
- [~] Record a trace on the Studio
- [ ] List the slowest requests

# Change one thing {step B}
- [ ] Split the gallery script
EOF
progrex step A
progrex show
````

- `progrex show` refuses to open without a plan. If you and the user agreed on a
  plan in the chat only, write it down as Markdown and link that. If a plan is
  agreed or replaced later, link it right then.
- Keep the plan in the project, where the user can find it again, not in a
  temporary folder.
- `# Heading` starts a part of the todo. Give each step of the plan's flowchart
  its own part, tied to it by the step's ID: `# Title {step ID}`. The user
  presses enter on a step to see its part. Tasks that belong to no step get a
  heading without `{step}`.
- `set` prints the list back with each item's ID as `{#ID}`, and says which
  steps have no todo yet.
- `- [ ]` pending, `- [~]` active (working on it now), `- [x]` done.
- `show` opens the pane without taking focus and is idempotent: calling it
  again when it's already open does nothing. The pane is named after the plan.
- Only for a short list of tasks that never had a plan: `progrex set`, then
  `progrex show --no-plan`.

## When the user reviews the plan first

If the user wants to look at the plan before you start, link the plan, `set` the
todo with every item pending (`- [ ]`), don't call `progrex step`, and run
`progrex show`. Then say the plan is ready in the pane, and stop.

The user comments in the pane on words of the plan and on steps of the graph,
where they also see each step's todo, so give every step one. Then they click
Approve or Request changes. Their decision arrives as a message that starts with
"I reviewed the plan in progrex", with their notes.
Each note says where it is: the line of the plan's file, or the step of the
flowchart and the todo's `{#ID}`, then the text there with what they selected
between `⟦` and `⟧`. Change that place, not other places with the same words.

- Asked for changes: change the plan, link it again with `progrex plan`, and wait
  for the next message.
- Approved with notes: update the plan first, then start.
- `progrex review` prints the last message again.
- Notes can also arrive while you work. Act on them, and keep going.

## When the user types /progrex

Open the pane on the work you're doing now: link its plan, bring the todo and the
running step up to date, and `progrex show`. Then say in one line which step
you're on. If nothing is under way, say so, and don't make up a plan.

## While you work

Keep exactly one item active, and update the list the moment the state
changes, not in a batch at the end.

```bash
progrex next              # finish the active item, start the next open one
progrex start 4           # make item 4 the active one (others drop back to pending)
progrex done 3            # check items off (several IDs work too)
progrex add "Bump the swift-ghostty pin"          # append to the last group, prints the ID
progrex add -g Fix "Handle the empty-tab case"    # append to a group by title prefix or index
progrex edit 4 "Guard the nil session and window"
progrex rm 6
progrex get               # print the list with IDs when you lose track
```

Replanning mid-task is normal: `progrex get`, edit the text, and `set` it
again. Keep the `{#ID}` suffixes to preserve IDs, or drop them to renumber.

## The plan

The plan is a Markdown file. When the work has real structure (branches,
decisions, a loop), put a Mermaid flowchart in it. The pane starts with the plan
(text, lists, tables), folded to one line, and the flowchart gets its own section
under it.

````bash
progrex plan - <<'EOT'          # or: progrex plan path/to/plan.md
# Make the page load faster

Change **one thing per round**, and keep it only if the page got faster.

| Page load time | Value |
|---|---|
| Now | 910 ms |
| Goal | **below 300 ms** |

```mermaid
flowchart TD
  A[Profile the page] --> B[Change one thing]
  B --> C[Time the page]
  C --> D{Faster?}
  D -->|yes| E[Keep the change]
  D -->|no| F[Undo it]
  E --> G{Goal reached?}
  F --> G
  G -->|no, next round| B
  G -->|yes| H[Write it up]
```
EOT
progrex loop B 1/10 --measure "Page load time" --unit ms --lower --goal "below 300"
progrex step A        # you're on this step now; the one before is done
progrex step B
progrex step done     # the last step is finished
````

- Only Mermaid flowcharts are drawn: nodes, arrows, and labels. Subgraphs and
  styles are skipped, and other diagrams show only in the full plan.
- Rewriting the plan keeps its progress as long as the title stays the same.
- Start with a `# Title`. Keep the text to a few lines: the user reads it in a
  narrow pane. Put a question in `{ }` to make it a decision.
- Call `progrex step` each time you move, by the step's ID or its text, decisions
  included: the pane marks the running step and the arrows you took, and a
  skipped step leaves a gap in that path. Going
  back to an earlier step starts the ones after it over.
- The flowchart is the big picture, and a step's todo is what it takes to do that
  step. Don't copy one into the other.
- The plan, its steps, and the repo below stay when you `set` a new list, so
  run `progrex clear` first when you start unrelated work. `progrex plan off`
  removes only the plan.

## Loops and their numbers

The user wants to see whether each round helped. If the plan's flowchart has a
loop, its rounds are counted on their own each time you go back with `progrex step`,
so step through every round. For each loop, right after `progrex plan`, say what
number it improves, by the step it goes back to, or that it gives none:

```bash
progrex loop B 1/10 --measure "Page load time" --unit ms --lower --goal "below 300"
progrex loop A --no-number
```

From then on, the step that ends a round of a loop with a number (going back, or
on to what comes after the loop) is refused without its result:

```bash
progrex step B --result 910 --note "Baseline"
progrex step B --result 640 --note "Lazy-load the images"
progrex step B --result none --note "Crashed"        # the round gave no number
progrex step H --result 280 --note "Inline the CSS"  # the last round: the work goes on
```

- `--measure` says what is measured and where, `--unit` its unit, `--lower` or
  `--higher` which way is better, and `--goal` when to stop. The user sees these
  above the results, so write them for someone who hasn't followed along.
- `--note` says what changed in the round. Give only the number as the result,
  without its unit.
- Best, better and worse are worked out from the numbers. Pass `--same` when the
  difference is within the noise, and `--better` or `--worse` to say how a round
  with no number went.
- Record only results you really got.
- Leave out the `1/10` when there is no maximum.

The user sees the results by pressing enter on any step in the loop, or on the
loop's label in the graph.

### A loop with no flowchart

When the plan has no flowchart, mark the todo's group as a loop, with what it
improves in its heading. Its items are drawn as a graph, with the rounds under it.

```bash
progrex set <<'EOT'
# Todo
- [x] Profile the page

# Make the page load faster {loop 1/10 | Page load time | ms | lower | below 300}
- [~] Change one thing
- [ ] Time the page
- [ ] Goal reached?
EOT
progrex round "Baseline" "910"                  # the round ended: record it, start the next
progrex round "Lazy-load the images" "640"
progrex round --same --last "Inline the CSS" "638"      # no real difference; stop looping
progrex edge 4 2 "no"                           # an extra arrow, from item 4 back to item 2
```

- `progrex round` takes what changed, then the result, and refuses a number the loop doesn't explain. To explain it later:
  `progrex loop GROUP 2/10 --measure "Page load time" --unit ms --lower --goal "below 300"`.
- Leave out the maximum (`{loop 1}`) when there isn't one, and the `|` parts
  when no number comes out: `{loop 1/10 all tests pass}`.

## Changed files

Under the list, the pane shows the files that differ from the last commit in
the git repo where you ran `progrex set`. If the work is in another repo, run `progrex files DIR`; `progrex files off` hides them. It shows
everything changed in the repo, not only your edits.

## What the user can do in the pane

Click a title to fold or unfold that section in place; the changed files start
folded, and so do the plan's text (once it's approved or under way) and the parts of the todo when there's a graph.
`c` comments on the selected step.
Click a step of the graph to see its todo and its loop's rounds, and to comment on it. Click a changed file to see its diff in leaf, and `q` there
comes back. The keys are Neovim's: `]]` and `[[` go to the next and previous
section, `j` / `k` also stop at each step, part and file, `h` / `l` go to the step
beside, `za` / `zo` / `zc` / `zR` / `zM` fold,
`gg` / `G` and `ctrl-d` / `ctrl-u` scroll, and `/` searches. `enter` on
a step shows that step's todo, and the rounds of the loop it's in, on a card in the graph, until `enter`, `esc` or
`q`, and moving to another step shows that one's; on a file it
opens the diff, and on other titles it folds.
Folding is the user's: it survives your updates, and there's no command for it.

## Writing good items

- Short, specific, imperative, on one line: "Add a regression test for
  restore-on-launch", not "Testing". Long items wrap onto more lines.
- Put `--` before text that starts with a dash: `progrex add -- "-5 dB of gain"`.
- Use the user's names for things (files, tickets, people).

## End of a task

Check off the last item so the user sees everything done. Leave the pane open
so they can review it; close it with `progrex hide` only when they ask, or
when you start unrelated work (then `clear` and `set` the new list instead).

## Other details

- Subagents or several agents sharing one list: pass the same `--list NAME`
  (or `PROGREX_LIST=NAME`) to every command, including `show`.
- `progrex show` takes 30% of your pane (a 70/30 split). `--below` splits
  downward; `--ratio PCT` sets another share.
- Every color comes from the Rex theme, and changes when the user switches
  themes. Blue is the loops, what's running and the arrows it could take next,
  green is done, better, or the path taken, yellow is a question still to answer,
  and red is worse or the arrow that sent you back.
- `progrex render -o /path/list.png` writes a PNG of the list, which you can
  read to check what the user sees. It uses the theme the pane was last drawn in.
- `progrex set --json` accepts `{"groups":[{"title":"...","items":[{"text":"...","status":"pending|active|done"}]}]}`.
- Outside Rex (`$REX_BLOCK` unset), `show` fails with a message. The list
  commands still work; skip the pane.
- The pane's process is `progrex view`; pressing `q` in it closes the viewer.
