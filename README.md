# Progrex

See what your coding agent is doing, live, in a [Rex](https://superlogical.com) pane beside it.

<p align="center">
  <img src="docs/progrex-light.png" width="380" alt="Progrex in Catppuccin Latte. From top to bottom: the plan folded to one line, its flowchart with the running step in blue inside a box that says round 4 of 10 and a red arrow going back to it, a todo with a part for each step, and the changed files.">
  <img src="docs/progrex-dark.png" width="380" alt="The same pane in Catppuccin Frappe, a dark theme, after pressing enter on the running step. A card shows its todo, then the page load time after each round: 910, 640 and 655 ms, and the fourth round running.">
</p>

<p align="center"><em>Progrex takes its colors from your Rex theme and changes with it. Shown here in Catppuccin Latte
and Catppuccin Frappe. On the right, <code>enter</code> on the running step shows its todo and the
result of each round.</em></p>

You give an agent a long job. Progrex shows its plan, which step it is on, how
many times it has gone around the loop and whether that helped, and which files
it changed. You don't have to scroll back through the transcript to find out.

> [!WARNING]
> **This is 100% vibe coded.** Progrex was built by an AI (Claude), with a human
> saying what they wanted and whether it looked right. No human has checked the
> code line by line. It has automated tests and it works for us, but expect
> rough edges, read it before you rely on it, and use it at your own risk.

## What's in the pane

| Section | What it shows |
| --- | --- |
| **Plan** | The agent's plan, a Markdown file. Click it to fold or unfold its text. |
| **Graph** | The plan's flowchart: the running step, the path taken so far, and a box around each loop, one inside the other when they nest. |
| **Todo** | What there is to do, with a part for each step of the graph. The parts start folded. |
| **Changed files** | Files that differ from the last commit. Click one to see its diff. |

Press `enter` on a step of the graph to see its todo right there. If the step is
in a loop, you also see how the loop is going: what number it's improving and the
goal, a bar with the result of each round, and what changed in each one. In the
bar, gray is the first round, green is better, red is worse, blue is running now,
and the empty blocks are the rounds left.

A section appears only when there is something in it, and you can fold any of
them. The pane is named after the plan.

Every color is your theme's own. Progrex has none built in: it asks Rex for the
theme's text, background, red, green, yellow and blue, and uses those and mixes of
them. When you switch themes, the pane follows.

- **Blue** is the loops, the running step, and the arrows it could take next. The
  loop it's in has the strongest border.
- **Green** is done or better. The path taken so far is green.
- **Yellow** is a question still to answer.
- **Red** is worse, or an arrow that sent the agent back to try again. It turns
  gray once that question is passed.
- **Gray**, between the theme's text and its background, is everything still to come.

## Review the plan before the work starts

Ask the agent to show you its plan before it starts. Until the first step starts,
the pane waits for your approval, and you can comment on anything in it:

<p align="center">
  <img src="docs/progrex-review.png" width="480" alt="A plan waiting for approval. Two words of its text are highlighted and numbered 1. A click on the step Profile the page opened a card with its title and its todo, where two words are selected and a comment is being written. At the bottom are the buttons Request changes and Approve.">
</p>

- **The plan's text:** select it as in a text editor, then type your comment and
  press `enter`. Drag over it, double-click a word, or triple-click a paragraph.
- **A step of the graph:** click it to see its title and its todo. Select some of
  that text to comment on it, or only type to comment on the whole step.
- **Your notes** are numbered and listed under the graph. Click one to change it,
  there or on the highlighted text, and empty it to remove it.

Then click **Approve** or **Request changes**. All your notes go to the agent in one
message, as if you had typed it, each with exactly where it is:

```text
1. plan.md:5, list item
   Text: Measure ⟦three times⟧, and take the middle one
   Comment: twice is enough

2. todo {#2} of step A "Profile the page" of the flowchart (plan.md:15)
   Text: List the ⟦slowest requests⟧
   Comment: only the top five
```

When the agent changes the plan, the pane asks for your approval again. Once the
work is under way you can still comment, and send with **Send notes**.

If the agent is asking you a question, the message waits until you have answered.
Send before you start typing in the agent's own prompt: the message goes in after
what is already there. `progrex review` prints the last message again.

## Install

You need [Rex](https://superlogical.com) on macOS or Linux. To see diffs
nicely you also need [leaf](https://github.com/DeepanshuMishraa/leaf).
Without it they open as plain text in `less`.

```bash
mkdir -p ~/.local/bin
curl -fL -o ~/.local/bin/progrex \
  "https://github.com/JQInanophotonics/progrex/releases/latest/download/progrex-$(uname -s)-$(uname -m)"
chmod +x ~/.local/bin/progrex
progrex skill install
```

That's one program in `~/.local/bin`, which has to be on your `PATH`, and one
skill in `~/.claude/skills/progrex`, which teaches Claude Code when and how to use
it and gives you the `/progrex` command. For another agent, give its skills
folder: `progrex skill install --dir ~/.codex/skills`.

To build it yourself, clone the repo and run `make install`. It needs
[Go](https://go.dev/dl/) 1.27 or later, and keeps what Go downloads inside the
clone.

## Use

Start a new agent session in Rex and give it a job with several steps. It opens
the pane by itself. You can also type `/progrex`, or ask "where are you at?"

To try it without an agent:

```bash
progrex set <<'EOF'
# Try Progrex
- [x] Install it
- [~] Open the pane
- [ ] Give an agent a real job
EOF
progrex show --no-plan
progrex next      # finish this item, start the next one
```

### Keys

Click the pane first, or move to it. The keys are Neovim's.

| Keys | |
| --- | --- |
| `]]` / `[[` | next / previous section |
| `j` / `k` | down / up: sections, the graph's steps, files |
| `h` / `l` | the step to the left / right, in the graph |
| `enter` | on a step, show its todo and its loop's results, and again to close it; on a file, open its diff; elsewhere, fold |
| `za`, `zo`, `zc`, `zR`, `zM` | fold or unfold, open, close, open all, close all |
| `gg` / `G`, `ctrl-d` / `ctrl-u` | top / bottom, half a page down / up |
| `/`, then `n` / `N` | search, next / previous match |
| `c` | comment on the selected step |
| `S`, then `a` / `r` / `s` | send: approve, request changes, or only the notes |
| `f` | follow the running item again |
| `q` | close the step's todo, or else the pane |

You can also click a section to fold it, a step to see its todo and comment on it, and a file to
open its diff. `q` in the diff brings you back.

## How the agent drives it

The skill covers all of this, so you only need it to script Progrex yourself.

````bash
progrex plan - <<'EOF'          # the plan, with a Mermaid flowchart
# Make the page load faster

```mermaid
flowchart TD
  A[Profile the page] --> B[Change one thing]
  B --> C{Below 300 ms?}
  C -->|no, next round| B
  C -->|yes| D[Write it up]
```
EOF
progrex loop B 1/10 --measure "Page load time" --unit ms --lower --goal "below 300"

progrex set <<'EOF'             # each step's todo
# Profile the page {step A}
- [x] Record a trace

# Change one thing {step B}
- [~] Split the gallery script
- [ ] Load the images when they show
EOF
progrex step B                  # the agent is on this step now
progrex show
progrex step C
progrex step B --result 910 --note "Baseline"   # back around: how the round went
````

`progrex help` lists every command. The numbers in the screenshots are made up.

| Setting | |
| --- | --- |
| `--list NAME`, `$PROGREX_LIST` | Which list to use. Each agent pane has its own; give several agents one name to share a list. |
| `--ratio PCT`, `--below` | The pane's share of the split (30%), and where it goes. |
| `$PROGREX_FONT`, `$PROGREX_FONT_BOLD` | Other font files. By default: SF Pro if you installed it, otherwise the bundled Inter. |
| `$PROGREX_SCALE` | Device pixels per point, if the text comes out the wrong size. |

Lists are stored in `~/.local/state/progrex`. Nothing is sent anywhere.

### Limits

- The terminal has to tell its theme's colors when asked, as Rex does. Until it
  does, the pane only says it's waiting for them.
- Only Mermaid flowcharts are drawn, without subgraphs or styles.
- Chinese, Japanese, Korean and emoji come out blank unless `$PROGREX_FONT` has
  them.
- The pane runs `git diff` in the repo every few seconds. It turns off the
  settings that make git run other programs, except content filters
  (`filter.*.clean`), so think before you point it at a folder you don't trust.

## License

[MIT](LICENSE). The bundled fonts, Inter and JetBrains Mono, are
under the SIL Open Font License: see [Inter](cmd/progrex/fonts/Inter-OFL.txt) and
[JetBrains Mono](cmd/progrex/fonts/JetBrainsMono-OFL.txt).

Progrex is not affiliated with Rex or Superlogical.
