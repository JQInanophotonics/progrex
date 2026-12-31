# Progrex

See what your coding agent is doing, live, in a [Rex](https://superlogical.com) pane beside it.

<p align="center">
  <img src="docs/progrex-light.png" width="380" alt="Progrex in Catppuccin Latte. From top to bottom: the plan folded to one line, its flowchart with the running step in blue inside a box that says round 4 of 10 and a red arrow going back to it, the results of each round, a todo with a part for each step, and the changed files.">
  <img src="docs/progrex-dark.png" width="380" alt="The same pane in Catppuccin Frappe, a dark theme.">
</p>

<p align="center"><em>Progrex takes its colors from your Rex theme and changes with it. Shown here in Catppuccin Latte
and Catppuccin Frappe.</em></p>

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
| **Plan** | The agent's plan, a Markdown file. Press `enter` to read all of it. |
| **Graph** | The plan's flowchart: the running step, the path taken so far, and a box around each loop, one inside the other when they nest. |
| **Loop** | One line per round, as soon as a loop in the graph starts. If the agent said what number it's improving: what changed, the result, and whether it was better or worse. |
| **Todo** | What there is to do, with a part for each step of the graph. The parts start folded; press `enter` on a step to see its own right there in the graph. |
| **Changed files** | Files that differ from the last commit. Click one to see its diff. |

A section appears only when there is something in it, and you can fold any of
them. The pane is named after the plan.

The colors are your theme's own:

- **Blue** is where the agent is: the running step, the loop it's in, and the
  arrows it could take next.
- **Green** is done or better. The path taken so far is green.
- **Red** is worse, or an arrow that sent the agent back to try again. It turns
  gray once that question is passed.
- **Gray** is everything else.

## Install

You need [Rex](https://superlogical.com) on macOS or Linux. To see diffs and the
full plan nicely you also need [leaf](https://github.com/DeepanshuMishraa/leaf).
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
| `enter` | on a step, show its todo, and again to close it; on Plan, open the whole plan; on a file, open its diff; elsewhere, fold |
| `za`, `zo`, `zc`, `zR`, `zM` | fold or unfold, open, close, open all, close all |
| `gg` / `G`, `ctrl-d` / `ctrl-u` | top / bottom, half a page down / up |
| `/`, then `n` / `N` | search, next / previous match |
| `f` | follow the running item again |
| `q` | close the step's todo, or else the pane |

You can also click a section to fold it, a step to see its todo, and a file to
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
progrex step B                  # the agent is on this step now

progrex set <<'EOF'             # each step's todo, and a loop with its goal
# Profile the page {step A}
- [x] Record a trace

# Change one thing {step B}
- [~] Split the gallery script
- [ ] Load the images when they show

# Page speed {loop 1/10 | Page load time | ms | lower | below 300}
EOF
progrex round "Baseline" 910    # a round ended, with this result
progrex show
````

`progrex help` lists every command. The numbers in the screenshots are made up.

| Setting | |
| --- | --- |
| `--list NAME`, `$PROGREX_LIST` | Which list to use. Each agent pane has its own; give several agents one name to share a list. |
| `--theme light`, `--theme dark` | Fixed colors instead of your Rex theme. |
| `--ratio PCT`, `--below` | The pane's share of the split (30%), and where it goes. |
| `$PROGREX_FONT`, `$PROGREX_FONT_BOLD` | Other font files. By default: SF Pro if you installed it, otherwise the bundled Inter. |
| `$PROGREX_SCALE` | Device pixels per point, if the text comes out the wrong size. |

Lists are stored in `~/.local/state/progrex`. Nothing is sent anywhere.

### Limits

- Only Mermaid flowcharts are drawn, without subgraphs or styles.
- Chinese, Japanese, Korean and emoji come out blank unless `$PROGREX_FONT` has
  them.
- The pane runs `git diff` in the repo every few seconds. It turns off the
  settings that make git run other programs, except content filters
  (`filter.*.clean`), so think before you point it at a folder you don't trust.

## License

[MIT](LICENSE). The bundled fonts, Inter and JetBrains Mono, are
under the SIL Open Font License: see [Inter](fonts/Inter-OFL.txt) and
[JetBrains Mono](fonts/JetBrainsMono-OFL.txt).

Progrex is not affiliated with Rex or Superlogical.
