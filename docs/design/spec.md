# telar.app

> This is the design specification for telar.app, translated from the original Spanish design brief.

Design brief · macOS 27 Golden Gate · SwiftUI

**The window onto a process that runs on its own for hours.**

| | |
|---|---|
| Scope | MenuBarExtra + main window |
| Appearance | Dark (canonical) + light sample |
| Status | Specification for implementation |
| Language | Document ES · product EN |

1. [Guiding principle](#01--guiding-principle)
2. [Information architecture](#02--information-architecture)
3. [Visual system](#03--visual-system)
4. [Semantic color](#04--semantic-color)
5. [Iconography](#05--iconography)
6. [The unit of work](#06--the-visual-unit-of-work)
7. [Menu bar](#07--menu-bar)
8. [Main window](#08--main-window)
9. [Detail and log](#09--detail-and-log)
10. [The other views](#10--the-other-views)
11. [Density and scale](#11--density-and-scale)
12. [State catalogue](#12--state-catalogue)
13. [The weight of actions](#13--the-weight-of-actions)
14. [Microcopy](#14--microcopy)
15. [Motion and sound](#15--motion-and-sound)
16. [Accessibility](#16--accessibility)
17. [Out of scope](#17--out-of-scope-deliberately)

## 01 · Guiding principle

**An observatory, not a console.**

telar.app watches a loop that already works without you, and only raises its voice when the loop
has stopped moving and nobody has noticed. It refuses to be a metrics dashboard, a button panel,
or a terminal dressed up as an app.

**Shouts — level 1 · An agent is waiting for you.** `attention` carries something. The loop is
alive, nothing is failing, and all the work has stopped. The only state that changes the menu bar
icon, and the only one that notifies.

**Shouts — level 1 · This branch spent its attempts.** `attempts` or `rounds` hit their ceiling.
Nothing announces it, there is no event, and it can sit there for days. It is painted as
abandonment, not as an error.

**Whispers — level 3 · Everything else.** Phases, verdicts, green CI, ages, models, diffs.
Information, not signals. This app's default state is rest: a screen that asks for nothing.

Operating golden rule: if an element does not help answer "does something need me?" or "why isn't
this moving?", it drops one level of visual weight. Applied three times in a row, it disappears
from the screen and lives in the detail.

## 02 · Information architecture

**Three surfaces, three questions.**

The split is not by data type but by the user's moment. Each surface answers a single question and
renounces the other two.

### A · Icon

dozens of times a day · 0 clicks

"Is everything fine, or does something need me?"

Four shapes and not one more. It carries no PR counters, no CI, no verdicts. The icon is a moral
switch: you can keep doing your thing / you can't.

### B · Panel

several times a day · 1 click · ~8 s of reading

"What is it up to, and what needs me?"

What blocks, what is running right now with its age, and the occupancy. No history, no issue
queue, no logs. Maximum height 560 pt: if it doesn't fit, it is summarized — never a long scroll.

### C · Window

1–2 times a day · deliberate

"Why isn't this moving, and what happened last night?"

All the repos, the board, the queue, the PRs, the spent counters, the history, the logs and the
decision queue. Here there is density — but it is still reading.

### Data inventory allocation

| Datum (§4 of the brief) | Icon | Panel | Window | Note |
|---|---|---|---|---|
| attention (4.9) | ● | ● | ● | The only datum present on all three surfaces |
| Spent ceilings (4.6) | — | ● | ● | In the panel as one summary line, not as a list |
| Live runs + phase (4.1) | n | ● | ● | The icon carries only the number, never the phase |
| Capacity max_parallel / in_flight (4.11) | — | ● | ● | Saturated is highlighted only if there is also a queue waiting |
| PR, CI, verdict (4.4) | — | — | ● | Exception: red CI with no run assigned rises to the panel |
| Issue queue (4.5) | — | n | ● | In the panel, only the count |
| Foreign branches (4.10) | — | ● | ● | They occupy capacity: they go in the capacity row, not apart |
| History, 100 runs (4.8) | — | — | ● | The "Overnight" view, not a raw chronological table |
| Logs (4.12), vars, worktree, model | — | — | detail | Level 4: not seen until looked for |
| Decision queue (4.13) | — | — | on demand | Side inspector, asked for; never open by default |

### Window navigation

An edge-to-edge 216 pt sidebar with icons in color (macOS 27 brought them back). Two groups:
Repositories — one item per daemon, with its health mark on the right — and Across all —
Overnight and Attention. Selecting a repo opens its board; the view switcher within the repo
(Board · Queue · History) lives in the unified toolbar as a segmented control, not in the sidebar,
because it is a view of the same object and not a different destination. Maximum depth: two levels
plus an inspector. No nested tabs and no secondary windows except the detached log.

## 03 · Visual system

**Tabular density, typographic calm.**

### Type scale

| Style | Spec | Use |
|---|---|---|
| Display | 22 pt / 600 | The panel's header figures, and the notice that nothing is left ready |
| Title | 15 pt / 600 | Window and section titles |
| Body | 13 pt / 400 | Primary row text. 80% of the app |
| Meta | 11 pt / 400 · 62% opacity | Age, branch, model, counters |
| Label | 10 pt / 600 · +0.06 em | States only. Never decorative |
| Mono | 11.5 pt SF Mono | Logs, branches, run ids, vars |

Six sizes across the whole app. Every figure that changes on its own (ages, diffs, counters) is
set with `.monospacedDigit()` so the widths don't dance.

### Grid, density and shape

| | |
|---|---|
| Base grid | 4 pt. Everything a multiple |
| Work row | 44 pt normal · 32 pt compact |
| Secondary row (run, history) | 28 pt · 24 pt compact |
| Row indent | 14 pt left · 12 pt right |
| Content margins | 20 pt · groups 24 pt apart |
| Radii | Window 10 · card/panel 8 · control 6 · tag 4 |
| Dividers | 1 px solid at 16% of the text, indented to the content column |
| Minimum window size | 920 × 560 pt · ideal 1180 × 760 |

System note: Nocturne's dividers fade out at the ends. That signature belongs to the document, not
the product: inside the app, table separators are solid hairlines, because a gradient divider in a
thirty-row list reads as a rendering fault.

### Materials: where yes and where no

macOS 27 makes Liquid Glass user-adjustable, from maximum translucency to a nearly opaque tint. No
hierarchy in this app depends on anything showing through. Glass belongs to the chrome the system
draws; everything that carries information sits on an opaque surface.

Glass yes:

- The MenuBarExtra panel's background (the system provides it)
- The window's unified toolbar
- The sidebar's background, edge-to-edge, with no shadow and no floating
- A single GlassEffectContainer grouping the toolbar's controls so they share a single reflection

Glass no:

- Rows, cards and any data container
- The attention band — it must be solid at both ends of the setting
- State labels and color marks
- The log viewer: flat background, always
- Confirmation sheets for destructive actions

## 04 · Semantic color

**Four state families, a single scale of attention.**

If CI, the verdict, the phase and human attention each demand their own color, the screen is a
broken traffic light. The rule is that color does not encode *what* a state is but *how much it
claims you*. The state's identity is carried by the shape and the word.

### The four weights

| Weight | Treatment | What |
|---|---|---|
| 1 · Shouts | Tinted background + mark + word | Only `attention` and a spent ceiling. At most one band and its rows. If there were more than 6 at once, they collapse into a single summary. |
| 2 · Speaks | Colored mark, no background | Red CI, conflict, daemon down, stale config, read error. Things that are wrong but that the loop tries to resolve on its own. |
| 3 · Whispers | Monochrome or accent mark | Activity in progress, phase, green CI, approved verdict. The accent marks "alive", not "good". |
| 4 · Quiet | Meta text, no mark | Ages, models, effort, worktrees, complexity, addressed verdict, cadences. Read if looked for. |

### State palette — dark (canonical)

All hues are generated in OKLCH at the same lightness as Nocturne's accent (L 0.66–0.76) and with
chroma in its same range, so no state outweighs another by optical accident. The system accent
(`#9184d9`) is the color of "alive"; the others are hue deviations from it.

| State | Shape | Token · dark | Light | Weight | Where |
|---|---|---|---|---|---|
| Needs you | filled triangle | `stateAttention` `oklch(.76 .145 72)` | `oklch(.58 .15 68)` | 1 | Icon, band, row, notification |
| Given up | horizontal bar | `stateSpent` `oklch(.72 .13 42)` | `oklch(.55 .14 40)` | 1 | Work row, panel, Overnight |
| CI failing | filled square | `stateFail` `oklch(.66 .155 25)` | `oklch(.52 .17 27)` | 2 | Stage track, detail |
| Conflicting | hollow diamond | `stateConflict` `oklch(.72 .13 42)` | `oklch(.55 .14 40)` | 2 | Precedes everything: kills the whole row |
| Running | open spinning ring | `stateLive` `#9184d9` (accent) | `oklch(.50 .13 289)` | 3 | Every surface |
| CI green / Approved | filled circle | `statePass` `oklch(.74 .12 155)` | `oklch(.52 .12 155)` | 3 | Stage track. Never a tinted background |
| Missing / Unknown | dotted circle | `stateAbsent` `neutral-600` | `neutral-500` | 4 | Tells "there is none" apart from "I couldn't ask" |
| Stale / superseded | hollow circle | `stateStale` `neutral-600` | `neutral-500` | 4 | Verdict already addressed, old data |

### Behavior with the transparency setting

Maximum translucency: the desktop bleeds through the toolbar and the sidebar. All state marks live
on an opaque surface (`--color-surface`), never on glass, so their contrast does not change. The
attention band carries a 100% solid background, no material.

Opaque tint: the glass approaches the window background and the darkened edges gain weight. Since
the separation of planes is already carried by the hairline and the surface tone change
(bg → surface, 2 ramp steps), nothing is lost. No zone depends on seeing through.

### Color blindness: shape comes first

CI's red and green are never the only signal: each state has a distinct silhouette at 11 pt —
filled circle, square, open ring, dotted circle, diamond, triangle, bar. Without color, the stage
track is still legible.

Hue-free simulation: in addition, a Preferences setting — Status marks: Color and shape / Shape
only — turns off the hue of weights 2–3 and leaves weight 1's amber as the app's only chromatic
signal.

### Sample in light appearance

Same row, same hierarchy, hues lowered in lightness to preserve contrast on a light background.
Nocturne is a dark system; light mode reuses its inverted ramps (neutral-100 as background,
neutral-900 as text) and introduces not a single new hue.

Dark:

```text
#118 · Streaming diff parser
auto-implement · waiting for you · 41m          Needs you

#114 · Retry budget per branch
CI green · approved · merging
```

Light:

```text
#118 · Streaming diff parser
auto-implement · waiting for you · 41m          Needs you

#114 · Retry budget per branch
CI green · approved · merging
```

## 05 · Iconography

**SF Symbols in moderation.**

macOS 27 asks for icons "with restraint and with purpose". Here there are exactly three legitimate
uses: a run's role (identifies who works), the sidebar (places, and in color) and the state (which
is also a shape). Phases carry no icon: they carry a position on the track. Menus carry no icon
except on the five most common actions.

### Roles — 8 symbols, 20 pt in detail, 13 pt in a row

| Role | Symbol |
|---|---|
| auto-implement | `hammer` |
| cto-review | `checkmark.seal` |
| address-review | `arrow.uturn.backward` |
| auto-fix-ci | `wrench.adjustable` |
| resolve-conflicts | `arrow.triangle.merge` |
| project-manager | `list.clipboard` |
| researcher | `binoculars` |
| triage | `scalemass` |

All monochrome at 70% of the text. The role icon is never colored by state: if it were, each row
would have two chromatic signals competing.

### Sidebar (in color, macOS 27) and states

| Item | Symbol |
|---|---|
| Repository | `cube` (accent) |
| Overnight | `moon` (accent-2) |
| Attention | `hand.raised` (amber) |
| Needs you | `hand.raised.fill` |
| Given up | `exclamationmark.arrow.circlepath` |
| Conflicting | `arrow.triangle.branch` |
| Daemon down | `bolt.horizontal.circle` |
| Stale config | `arrow.clockwise.circle` |
| Foreign branch | `person.crop.circle.badge.questionmark` |

Icons allowed in menus, only these five: Open Window, Follow Log, Reveal Worktree, Restart Daemon,
Quit. The rest of the menu goes without icons, as the guidelines ask.

## 06 · The visual unit of work

**A story told in six places needs a single line.**

An issue, its branch, its PR, its CI, its verdict and its runs are a single object: the unit of
work. It is what the user thinks of when they say "118". Three candidate forms, with the same
data, compared on the same case: issue #118, with an open PR, red CI, 2 of 3 attempts spent and an
auto-fix-ci running for the last 12 minutes.

### A · Tabular row

```text
#    Title                       CI   Verdict   Age
118  Streaming diff parser            —         12m
114  Retry budget per branch          OK        3h
109  Socket reconnect backoff         —         2d
```

It holds up at scale — 40 rows fit effortlessly, sortable, familiar. But each column is an
isolated datum: it doesn't say where along the road the work is, and the spent counters have
nowhere to go without adding a seventh column. The story is lost.

### B · Card

```text
#118 · cx/4-medium · P1

Streaming diff parser
claude/issue-118 → PR #121

  CI failing        No verdict

auto-fix-ci · CI · 12m
Attempt 2 of 3
```

It tells the whole story and is the best at 2 PRs. At 30 units it is 30 cards of 150 pt: three
screens of scrolling, no vertical alignment that lets the eye sweep, and the eye cannot compare
two states 400 pt apart.

### C · Row with a stage track — chosen

```text
118  Streaming diff parser
     Attempt 2 of 3 · auto-fix-ci 12m

114  Retry budget per branch
     Approved · merging

109  Socket reconnect backoff
     Ready · queued, no capacity
```

The timeline compressed to 148 pt. Table density and card narrative at once: the position of the
live dot says where the work is without reading a word, and the tracks aligned in a column compare
at a glance. Card B does not disappear — it is what heads the unit's panel.

### The stage track, in detail

Six fixed nodes, always the same, always in the same place: Issue → Branch → PR → CI → Review →
Merge. 9 pt of node, 14 pt of track, 148 pt in total. Its value is that the position is constant
across rows: the eye compares columns, not texts.

- **Past** — filled neutral dot. It no longer matters.
- **Present** — open ring in accent, spinning at 1.6 s. At most one per row.
- **Future** — dotted circle. Neither dead gray nor empty: pending.
- **Failure** — square. It breaks the track's round silhouette and is seen in peripheral vision.
- **Conflict** — hollow diamond on the PR node, and the whole track after it dims to 30%: a
  conflicted PR is dead even if CI is green.

The row's second line is a single status phrase, not a list of fields. Its order of precedence
decides what gets said, and only the first that applies is shown.

Status phrase · precedence:

1. Waiting for you · 41m
2. Branch conflicts with main
3. Gave up after 3 attempts · 2d
4. auto-fix-ci · CI · 12m
5. Approved · waiting for the merge
6. Changes requested · addressed
7. CI green · no verdict yet
8. Ready · queued, no capacity

## 07 · Menu bar

**Four shapes, and not one more.**

The menu bar is shared, narrow territory: 22 pt tall, with neighbors that also want attention. The
icon gets looked at dozens of times a day for half a second, so it can encode only one thing —
whether you can keep doing your thing — plus a number.

### The symbol: three warp threads

A custom template glyph (18 × 14 pt, monochrome, respects the system tint): three horizontal
threads of a loom. Filled threads are live runs, up to three; beyond that the figure appears. It
reads as activity without being a nervous counter.

- **Resting** — Daemons alive, nothing running. Three threads at 55% of the tint. The most
  frequent state of the day.
- **Working (n)** — Filled threads = runs. The figure only from 2 up. It never animates: an icon
  that pulses in the menu bar is an app that doesn't know how to stay quiet.
- **Needs you** — A 9 pt amber triangle at the top right. The only state with color in the whole
  bar, and therefore irresistible. It enters with a 200 ms fade and then holds still.
- **Offline** — No daemon answers the socket. Threads at 40% with a diagonal bar. It is not an
  alarm: it is absence.

What the icon does NOT show: red CI, conflicts, verdicts, open PRs, queued issues, saturation,
stale config or spent ceilings. All of that can wait for the panel. A spent ceiling has been there
for days: it gains nothing by shouting from the bar, and if it shouted, the "an agent is waiting
for you" signal would stop being unique.

### The panel — 360 pt wide, 560 pt maximum height

```text
1 agent is waiting for you
telar/telar · #118 Streaming diff parser · 41m
  [Open session]  [Details]

Running                                3 of 3 · in flight 4 of 4
  auto-fix-ci · #118        CI                             12m
  auto-implement · #121     +{{ adds }} −{{ dels }}        1h04
  project-manager           working                        3m

2 branches given up                    2d, 5h
1 branch held by another agent

telar/telar                            3 running · 6 ready
acme/web                               idle · 0 ready
acme/api                               not running

Open telar                             ⌘O
Preferences…                           ⌘,
Quit telar                             ⌘Q

GitHub read {{ readAge }}s ago · next in {{ nextRead }}s
```

### Panel rules

The attention band comes first and pushes everything down. Solid background tinted at 15%, no
glass, bottom hairline. With more than one agent waiting, the title becomes "3 agents are waiting
for you" and the lines stack at 44 pt, up to 4; beyond that, "+2 more" opens the window.

Running lists runs, not units of work. Here the question is "what is it up to?", not "where is
118?". At most 6 rows of 32 pt; the rest collapses into "+4 more running".

Capacity goes in the header, in monospaced digits. 3 of 3 is tinted accent only if there are also
ready issues waiting — saturated with an empty queue is not a problem.

The quiet block (spent ceilings, foreign branches) is a summary line with its age. It is not
actionable from here: it leads to the window.

The repos go at the end, not the beginning: in 90% of cases there is only one, and it would be
header noise. Clicking a repo opens the window on it.

A single clock, at the very bottom. The age of the GitHub read is said once, at 10.5 pt, and not
repeated per row. If the last read failed, that line rises to weight 2: Last read 6m ago · GitHub
unreachable.

No destructive action. The panel does not kill runs, does not launch roles, does not prune. It
only opens things. Anything destructive demands a window with focus.

### Panel at rest — the version seen almost always

```text
Nothing running
Queue is empty · last run finished 2h ago

  telar/telar                            idle

Open telar                               ⌘O
Preferences…                             ⌘,
Quit telar                               ⌘Q

GitHub read 8s ago
```

204 pt tall. No illustration, no "all good!", no green checkmark. Rest is not celebrated: it is
noted, and you leave.

## 08 · Main window

**Board — the board of one repository.**

1180 × 760 pt ideal size, 920 × 560 minimum. Edge-to-edge 216 pt sidebar with icons in color, a
52 pt unified toolbar with visible dividers, and a single content column divided into groups.
Everything seen here is in the data inventory; nothing is invented.

```text
telar/telar
main · every 30s
  [Board · Queue · History]      [What would run?]  [Run a role…]

Repositories
  telar/telar
  acme/web
  acme/api                                 off

Across all
  Attention                                1
  Overnight

3 daemons · 1 off

An agent has been waiting for you for 41 minutes
#118 Streaming diff parser · auto-implement on claude/issue-118 · asked for permission
  [Open session]

Work in flight                 4 of 4 issues · 3 of 3 runs

  118  Streaming diff parser
       Waiting for you · 41m               cx/4-medium         41m

  121  Socket reconnect backoff
       auto-implement · working · +{{ adds }} −{{ dels }}
                                           cx/5-large · opus   1h04

  116  Worktree GC on daemon start
       auto-fix-ci · attempt 2 of 3 · CI   PR #124             12m

  114  Retry budget per branch
       cto-review · verifying              PR #120             4m

Given up · telar stopped working on these

  102  Drop the legacy status endpoint
       Gave up after 3 CI attempts · nothing has touched it for 2d 4h
                                           PR #111             2d

  97   Rename the dispatcher package
       Gave up after 3 review rounds · nothing has touched it for 5h
                                           PR #104             5h

Not tied to an issue

  project-manager · working                ran today           3m
  researcher · idle                        last ran 2026-W31   8d

  1 branch held by another agent — feat/pricing-page, unknown since telar started

GitHub read {{ readAge }}s ago · next in {{ nextRead }}s
daemon up 6d 4h                            6 ready · 12 unestimated
```

### When nothing carries the ready label

```text
Nothing is ready to work on

No open issue carries the ready label, so telar will not start any new work.

13 open issues are waiting outside the queue — 2 blocked on a decision ·
3 waiting for you to approve · 8 nobody has judged yet.

project-manager labels ready every issue that is unblocked and has acceptance
criteria a command can check. It runs once a day on its own.

  [Run project-manager]   [Run triage]
```

A board without a single unit of work — neither in flight nor abandoned — does not go mute. The
block heads the content, above "Not tied to an issue", which keeps appearing below with its
cadences. It is the only piece at 22 pt outside the panel and it is not an alarm: opaque surface,
no tint, no breathing and no notification. It says the three things a blank screen cannot say —
that nothing carries the label, what is open on GitHub and why it doesn't count, and which role
unblocks it — because an empty board with thirteen open issues reads as "everything is done",
which is exactly the opposite of what is happening.

The counts are grouped by reason and in the order of who has to move them: first what only a human
can move (blocked, proposal), then what an agent will do on its own (needs-spec, untriaged). The
triage button appears only when what is missing is estimates — three or more of the backlog
without complexity, the same rule as the queue's banner —; the project-manager one is always
there, because it is the one that hands out the label.

With the backlog also empty, the message is shorter, because there is nothing left to explain:

```text
Nothing left to work on

No open issue carries the ready label, and nothing else is open on GitHub
either. telar starts nothing until somebody files work.
```

### Why it is grouped this way

Three groups and always the same ones, in the same order, even when empty of content — the header
disappears, the arrangement does not change. Work in flight is the present; Given up is the
graveyard nobody looks at; Not tied to an issue is the cadence roles and the foreign branches, at
28 pt because they are not units of work.

Within each group the order is by urgency, not by number or by date: attention → conflict → red CI
→ alive → stopped. An order that changes on its own is acceptable here because the user arrives
looking for the worst, not for a specific item.

### Individual decisions

- Capacity bar — four segments of 20 × 4 pt, one per max_in_flight slot. It is the app's only
  "chart" and it is not a metric: it is an inventory of seats.
- The sidebar's mark is that repo's worst news, with the same shape as in the row. Never a red
  notification number.
- The status bar is the only place where the data's age lives, including "12 unestimated" — which
  get fixed in ten seconds, and that is why they sit where they are seen without bothering.
- No actions column. You act with right click, with the menu bar or with the keyboard. A column of
  buttons per row would turn the app into a console.
- Selection with ↑↓, expansion with →, which unfolds card B inside the row with a 200 ms push.

## 09 · Detail and log

**One depth: the row opens its panel.**

Opening a unit of work (⏎) slides the 460 pt inspector out from the right: first its state —
labels, reference, counters —, below that its history, and below that the run it is about, with
the log inside. Always the same place and always in that order, also when nothing has run it yet.
Nothing unfolds inside the row: a row that grows moves all the ones below it, and the answer never
measured the same twice.

### The unit's panel — 460 pt

```text
116  [cx/3-small]                                        ✕
Worktree GC on daemon start
auto-fix-ci · attempt 2 of 3 · CI

  [P1] [local CI failing] [No verdict yet]
claude/issue-116 → PR #124 · mergeable
CI attempts 2 of 3 · review rounds 1 of 2 · +38 −11
```

Three lines of identity, then three of state: what it is labelled, where it lives, and how much of
its budget it has spent. The counters are one line and not a field each — three label columns for
three numbers nobody reads separately.

That branch's runs in reverse order are the only thing in the app that resembles a chronological
timeline, and only here, because this is where the question is "how many times has it tried this".
They are a MENU on the run's own line — `2 of 4 runs ⌄` — and not a list: six rows of timeline is
148 pt of a panel that has none to spare, and it is only ever read on the branches that failed more
than once. At most 6 in the menu; "Show all in History" under them.

### Run inspector — 460 pt

```text
◐ fix-124  Running                             2 of 4 runs ⌄
auto-fix-ci · claude-sonnet-5 · effort medium · from cx/3-small

▬▬▬  ▬▬▬  ▬▬▬  ▬▬▬  ▭▭▭  ▭▭▭  ▭▭▭
working                                                4 of 7

started     14:02 · 12m ago
worktree    ~/.telar/wt/issue-116
vars        PR=124 ISSUE=116 COMPLEXITY=cx/3-small
last event  Re-running the failing integration test

SUBAGENTS                            4 · 2 running · 26.4k out

  ◐ revisor  running  claude-sonnet-5 · high · inherited    4m
    Bash go test ./…                        12 tools · 8.4k out

  ○ revisor  done  claude-sonnet-5 · high · inherited       5m
    nothing covers the tenancy filter      31 tools · 12.1k out
```

The phases are a rail of seven segments with the current one named under it, not seven labels: at
460 pt each label has 62, and `waiting for CI` scaled down to fit was the widest thing on the panel
and the least readable. Every segment carries its own name in its tooltip.

A run that has ended gets no rail at all: the phase it ends on is `done`, which is not a place on
the track but the absence of one, and printing that word alone spent a band of the panel on the one
screen where the log is worth the most. A run killed part way through keeps its rail — `working` is
a place, and where it stopped is the question.

Every fact above the fan-out is PINNED and holds itself to one line, with the tooltip carrying what
the line could not. Nothing in this panel scrolls but the fan-out and the log — a panel whose height
is the sum of what it holds only fits by accident, and when it does not fit it is clipped at both
ends: the issue number under the toolbar, the buttons off the bottom edge.

Between a subagent's start and its end, Claude Code fires no hook: what the second line says — the
tool it just used, and its answer as soon as it has one — the engine reads from the subagent's own
transcript, which is the only source there is. That is why the row has two lines and not one: four
`revisor` on the same model and the same effort are told apart by nothing but what each one is
doing.

Fixed height, one line each and the clock in its 52 pt column: the row redraws every two seconds,
and one that changes height on every push from the daemon moves the log scroller underneath it. The
height is exact rather than a minimum, because the list above the log counts these rows to work out
how tall it may ask to be — four of them at most, and then it scrolls, with the row at the edge
faded out rather than sliced. At most twelve rows in it, and the live ones are never left out —
what is still working goes first, and the rest of the space is for what finished latest —; below,
"N more · telar in \<run>". The tooltip carries what the row truncated: what it was asked, and what
it answered, whole.

The live ring turns here like it does everywhere else. A three-quarter ring standing still beside
the word `running` is not a state, it is a spinner that has hung.

### Log

```text
LOG                                     412 lines · following

14:12:41  · working
14:12:44    running go test ./internal/dispatch/… and reading what
            it says about the worktree it left behind
14:12:44    --- FAIL: TestWorktreeGC (0.42s)
14:12:58    reading internal/dispatch/gc.go
14:13:51    re-running the failing integration test

  [Reveal worktree]   [Kill run…]
```

The log is plain text on a flat background — no terminal chrome: no bezel, no phosphor-green
cursor, no fake title bar. Just the time in gray, the body at 72%. No syntax highlighting: we don't
know what format it comes in.

Two columns, and that is the whole of the structure: the time in its own, and the body in one that
WRAPS INSIDE ITSELF. Flat, the second half of a long entry came back out to the left margin and sat
directly under the next entry's timestamp — a continuation and a new line looked identical, and the
column of times stopped being a column. The engine's own nesting is carried the same way, as an
offset the wrapped rows hang from rather than as the spaces it was written with.

The brackets around the timestamp go with the split: they are telar's own framing, and once the time
has a column and a colour they are punctuation carrying nothing. Only an exact `[hh:mm:ss]` at the
very front is taken — a line the agent itself wrote keeps every character it came with, and starts
where the other bodies do.

The header says how much there is and whether the view is still moving with it. Said once, in the
section's line: the pill at the bottom is the way BACK to the end, not the statement of where you
are.

The log takes whatever the facts above it did not, and asks for no floor of its own: it is the last
flexible thing in the panel, so it is the part that yields rather than the part that pushes.

The log never autoscrolls if the user has touched the wheel. On detaching, a fixed pill appears at
the bottom — 3 new lines · Jump to end — and on reaching the end it follows again. It is the only
scroll rule in the whole app, and it avoids the classic frustration of reading a live log.

## 10 · The other views

**Queue, morning, decision, settings.**

### Queue & triage — the one place where the human wins in ten seconds

```text
12 of 18 ready issues have no complexity estimate
Without one, telar picks the role's default model. triage estimates them
all in one pass.
  [Run triage]

#   Ready queue · in dispatch order               Complexity      Age
1   [request] Export the decision queue as JSON   cx/2-tiny       3h
2   [P0] Daemon leaks worktrees after a kill      cx/4-medium     1d
3   [P1] Backoff when GitHub rate-limits us       not estimated   2d
4   [P2] Document the socket protocol             not estimated   6d

Nothing below #4 will start until a slot frees up.
```

The queue is shown in real dispatch order (human request → priority → age) and numbered, because
its value is answering "when is mine up?". Absent complexity is not an error: it is a dotted
circle and a word in gray. The triage banner appears only if there are at least 3 unestimated.

### Waiting in GitHub — the open work the queue does not see

```text
WAITING IN GITHUB
13 open · none of them queued

Blocked · 2
A decision no agent can make is missing. telar leaves these alone until a
human answers on the issue; once it is answered, the next project-manager
pass can label it ready.

  #284  Decide whether the daemon owns the worktree cache     cx/3-small

Proposed by the researcher · 3
The researcher opened these and is not allowed to queue its own work — a
proposal becomes work when you say so. Add the ready label on GitHub and
the dispatcher picks it up on the next tick.

  #297  Ship the socket protocol as a document                not estimated

No verifiable acceptance criteria · 2
Nothing here can be checked with a command, so no agent can tell whether it
finished. Write acceptance criteria something can verify and the next
project-manager pass labels it ready.

  #262  Make the log viewer nicer                             not estimated

Not judged yet · 6                                  [Run project-manager]
The project-manager has not judged these yet. It runs once a day and labels
ready everything that is unblocked and verifiable — running it now does the
same pass.

  #301  Backoff when GitHub rate-limits us                    cx/2-tiny
```

Below the queue — or in its place when it is empty, headed then by the same large block as the
board's — go the open issues that do not carry the label, grouped by the reason they are not
queued. Each group carries its name, its count and an explanation that stands on its own: what the
state means, why the dispatcher passes it by, and what it takes to reach ready. The rows are the
queue's without their order number — there is no order to give — which is why they start with
"#297".

The reason is an engine slug and there are only four: blocked, needs-spec, proposal, untriaged.
One this build does not know is not discarded: it forms its own group, with the engine's word in
quotes, just like a strange attention value. Hiding open work behind an app update would be worse
than showing it without knowing how to name it.

Only one group carries a button — untriaged, because the project-manager's next pass is exactly
what they are waiting for. Proposals carry none: approving them is writing to GitHub, and the app
does not write to GitHub. Their context menu opens the issue so you can put the label on it, or
launches auto-implement if what you want is to start it now; everything that touches the
repository goes through an agent or through the browser.

### Overnight — the morning review

```text
Since you left, 14 hours ago
21:40 yesterday → 08:12 today · 23 runs · 3 repositories

  5 merged     2 still open     2 gave up     1 waiting for you

Needs a human
  #118  waiting for permission since 02:14                    6h
  #102  gave up after 3 CI attempts at 23:51                  8h
  #97   gave up after 3 review rounds at 03:02                5h

Merged
  #113  Rotate the daemon log file                            01:22
  #110  Parallel worktree sync                                00:47
  +3 more

1 run has no record — the daemon restarted at 04:10 while it was working.
```

It is not a table of 100 runs: it is the answer to "what happened overnight", ordered by what
demands action. The four figures at the top are the only ones in the app at 22 pt, and they are
not productivity metrics — they are a count of work with a destination. A gap in the history (§6
of the brief) is declared in a gray sentence, not papered over.

### What would run? — the decision queue, on demand

```text
What telar would run right now
A dry run. Nothing here has started.

1  resolve-conflicts on claude/issue-95
   PR #99 conflicts with main

2  cto-review on PR #124
   CI green, no verdict yet

3  auto-implement for #131
   Blocked · no free slot (3 of 3 running)
```

A 420 pt popover from the toolbar button, never open by default. It exists to answer why the
system is NOT doing something, so the reason for the block is the line that matters most. It
carries no "launch this" button: it would turn a diagnosis into a console.

### Preferences — one repository

```text
telar.toml can't be run
The loop keeps going with the last config that worked. Fix the file, or
save from here.

Repository         telar/telar
Base branch        main
Poll interval      30s
Parallel runs      3
Issues in flight   4
CI attempts        3
Review rounds      3

Status marks — Colour and shape / Shape only
  ( Both | Shape )

Notify me when an agent waits
  The only notification telar sends

Worktrees — 4 stale, 1.2 GB                       [Prune]

Daemon running · pid 41822 · up 6d 4h             [Stop]
```

The daemon's configuration is edited here, in three pages — Loop, Roles, Complexity — per
repository, chosen with the selector at the top. Saving writes telar.toml and the daemon adopts it
on the spot: nothing has to be restarted. What is already running finishes with the config it
started with.

What is edited is a local draft, and the save is explicit: writing on every keystroke would leave
a file on disk — and a daemon adopting it — for every character of a half-typed name. The other
direction is continuous: the daemon pushes an event when the file changes, whoever changed it, and
a draft nobody has touched follows it. One that has been touched is not overwritten; the window's
footer says the two have diverged, and whoever is typing decides which one wins.

The file is PATCHED, never regenerated: each value is rewritten where it already was, and the
comments stay where they are. The telar.toml that ships has more comment than key, and a settings
window that replaced them with the same values in a drier file would be taking something away on
every visit.

The app's own settings — status marks, notification, appearance — live in the other tab: they
belong to this Mac, not to the repository.

## 11 · Density and scale

**The same design with 2 PRs and with 30.**

Nothing changes except three things that are already in the system: the row height drops from 44
to 32 pt (manual setting, or automatic above 20 rows), pinned group headers appear on scroll, and
the stage track is trimmed to its last three nodes when the window width drops below 1000 pt. No
alternative view, no table mode, no pagination.

### 1 repository · 2 PRs · 44 pt rows

```text
Work in flight                 2 of 4 issues · 1 of 3 runs

  #121  Socket reconnect backoff
        auto-implement · working · +{{ adds }} −{{ dels }}     1h04

  #114  Retry budget per branch
        CI green · no verdict yet                              3h

GitHub read {{ readAge }}s ago · 0 ready
```

With little content, the window is not filled in: the empty groups leave no boxes and no
illustrations, and air remains at the bottom. A calm app can afford emptiness; one that fills it
in looks like it is hiding something.

### 4 repositories · 30 PRs · 40 queued · 32 pt rows

```text
Work in flight                 12 of 12 · 8 of 8 runs

  1 waiting

  {{ row.n }}   {{ row.title }}   {{ row.phrase }}

GitHub read {{ readAge }}s ago             40 ready · 12 unestimated
```

At 32 pt, 13 rows fit per screen. What saves the density is that only two rows out of thirty have
color: the attention one and the spent ones. The rest is a uniform gray texture over which the two
exceptions stand out effortlessly — exactly the opposite of a board where everything asks for
something.

With 4 repos, the sidebar is what absorbs the scale: each one carries its worst-news mark, and the
Attention destination aggregates all the waiting agents of all the daemons into a single list. You
never have to visit four boards to know whether something is waiting for you.

## 12 · State catalogue

**What you see when there is nothing to see.**

| State | Icon | Panel | Window |
|---|---|---|---|
| Rest — daemon alive, nothing running, queue empty | Three threads at 55% | Nothing running · Queue is empty · last run finished 2h ago | Empty groups without headers, air below. Status bar with the read's age. No illustration |
| Nothing ready — no open issue carries the ready label | No change — it reads as rest, and it is | No change: Queue is empty already says it | A 22 pt block heading the board and the queue: Nothing is ready to work on, the backlog count by reason and the role that unblocks it. Below, in Queue, the group-by-group breakdown. With the backlog also empty, Nothing left to work on and nothing else |
| Truly empty — no daemon configured | Crossed-out threads | No repositories yet + Add one… | The only screen with centering and a primary action: the telar init command line, copyable |
| Loading — first connection to the socket | No change (uses the last known state) | Structure with rows in gray at 8%, no spinner | The same. 600 ms at most: past that, Still connecting to the daemon… |
| Old data — the last GitHub read failed | No change — not its business | Clock line at weight 2: Last read 6m ago · GitHub unreachable | Everything derived from GitHub drops to 60% opacity — it reads as old without being hidden. The live runs, which come from the daemon, keep their opacity |
| Couldn't ask — there never was a good read | No change | PR/queue blocks replaced by Couldn't read GitHub | A dotted circle in place of each mark. Never a zero and never a "no PRs": absent data and zero data are visually distinct |
| Daemon down | Threads at 40% with a diagonal bar, only if all of them are down | Repo row at 62% with not running | Board with the last known state in gray + a band: The daemon stopped 12m ago. Nothing is running. with Start. The content is not erased: knowing what was there is half the answer |
| Paused — a human stopped the dispatcher | No change: the threads keep counting the runs still finishing their turn | paused next to the repo's name, in addition to its health mark | A weight 2 band with Resume, and the toolbar button becomes Resume. The content does not change opacity: the queue is real, the PRs are real, and nobody is launching them. It is not the daemon down in another form — nothing has been lost, and coming back is one click |
| Stale config | No change | No change | A weight 2 band in Preferences, and a dot next to the repo's name in the sidebar. It does not interrupt: the daemon keeps working |
| Saturated — 3/3 and 4/4 | No change | Capacity figure in accent, only if a queue is waiting | Capacity bar full in accent and, in Queue, Nothing below #4 will start until a slot frees up. Saturated is health, not alarm |
| Unknown attention — attention carries a value we don't know | Amber triangle, the same | Same band, with the raw value in quotes | The agent is waiting for you — it says "review_needed". Any non-empty value is attention; only the noun changes |
| Run with no record — the daemon died halfway | — | — | Overnight's footer: 1 run has no record — the daemon restarted at 04:10 while it was working. A declared gap, not a ghost row |

## 13 · The weight of actions

**One of them merges code to main.**

Three levels, and the level decides where the control lives, not just how it is painted. What
matters is that level 3 has no button on any screen: you have to go looking for it.

### Level 1 · Harmless

No confirmation.

Viewing the decision queue, following a log, revealing a worktree, switching views, prune
(reversible in practice), pausing and resuming the dispatcher.

Where: toolbar and context menu. Secondary button, neutral border.

Pause is the only one at this level with its own button in the toolbar, and for this reason: it is
the only thing pressed while looking at the board and not after deciding something. The label is
always the verb — Pause or Resume — never the state: a button that says "Paused" cannot be told
apart from a badge, and the two readings ask for opposite clicks. No confirmation sheet: it does
not touch what is already running, and the way back is the same button.

### Level 2 · Irreversible but local

Confirmation sheet.

Killing a run, stopping or restarting the daemon, launching a role that does not merge
(auto-implement, auto-fix-ci, triage…).

Where: context menu and inspector. Red border, red text, never filled. The sheet names the side
effect nobody remembers: "The agent keeps running in super.engineering. Killing the run only frees
the branch."

### Level 3 · Touches main

A dialog that names the PR.

Launching cto-review by hand. It is the only thing that can merge.

Where: only inside the "Run a role…" sheet, last in the list, separated by a divider, with the
label Can merge. Never in a context menu, never with a keyboard shortcut, never in the panel.

```text
Run cto-review on PR #124?

If the reviewer approves, it will merge PR #124 into main without asking
again.

"Worktree GC on daemon start" · 7 commits · CI green · no verdict yet

                                        [Cancel]   [Run cto-review]
```

### Confirmation rules

- The title is a question with the real object inside. Never "Are you sure?".
- The button repeats the verb, it does not say "OK". ⏎ is on Cancel, not on the verb — it is the
  only action in the app where the default is to do nothing.
- The dialog shows the state the user should look at before deciding: commits, CI, verdict. A
  dialog without data forces you to close it to check.
- No "don't ask again". It is a merge to main.

## 14 · Microcopy

**Say what is happening, how long it has been happening, and what can be done.**

Voice: plain, in the present tense, no exclamation marks, no machine metaphors ("telar is
thinking"), no apologies. When something has been stopped for hours, the sentence must carry the
time, because it is the datum that turns a state into a decision.

### Strings by state

| State | String |
|---|---|
| Attention, 1 | An agent has been waiting for you for 41 minutes |
| Attention, N | 3 agents are waiting for you · the oldest for 2 hours |
| Attention, strange value | The agent is waiting for you — it says "review_needed" |
| Attempt ceiling | Gave up after 3 CI attempts · nothing has touched it for 2d 4h |
| Round ceiling | Gave up after 3 review rounds · waiting for a human since 03:02 |
| Conflict | Branch conflicts with main · CI results don't matter yet |
| Approved, not merged | Approved · waiting for the merge |
| Approved on a protected branch | Approved · telar reviews this branch and leaves the merge to you |
| Verdict addressed | Changes requested, then addressed · verdict is out of date |
| CI absent | No local CI has reported on this branch |
| No capacity | Ready · waiting for a free slot |
| Nothing ready | Nothing is ready to work on · No open issue carries the ready label, so telar will not start any new work |
| Nothing ready, nothing open | Nothing left to work on · No open issue carries the ready label, and nothing else is open on GitHub either. telar starts nothing until somebody files work |
| Backlog, in one line | 13 open issues are waiting outside the queue — 2 blocked on a decision · 3 waiting for you to approve · 8 nobody has judged yet |
| Researcher's proposal | The researcher opened these and is not allowed to queue its own work — a proposal becomes work when you say so |
| Foreign branch | Held by an agent telar didn't start · it holds one of your 3 slots |
| Cadence | project-manager ran today · it doesn't check whether it changed anything |
| GitHub down | Last read 6m ago · GitHub unreachable. Showing what we had. |
| Daemon down | The daemon stopped 12 minutes ago. Nothing is running. |
| Unreadable config | telar.toml can't be run · still going with the last one that worked |
| Killing a run | Kill fix-124? The branch frees up. The agent keeps running in super.engineering. |

### Writing rules

Time whenever there is waiting. "Waiting" without a duration is not information. Format: < 60 s
just now; < 60 min 41m; < 24 h 1h04; after that 2d 4h. In prose it is written out ("41 minutes");
in rows, abbreviated.

"Gave up", not "Failed" or "Max retries reached". It describes what the system did, in the active
voice, and admits that it stopped trying. It is the one thing that motivates a human to look.

Name the side effects the user's mental model does not include: that killing a run does not kill
the agent, that a merge is a merge, that ran today does not mean it did anything.

Closed vocabulary — one concept, one word, always the same: run (never job/task), role (never
agent type), work (never ticket), branch, verdict, attempt, round, slot.

Never say "error" about a state the loop will resolve on its own. Red CI is not an app error; it
is a stage.

The engine's raw data (event, error, agent_status) are shown verbatim and in quotes, never
rewritten: they are by another author.

### The system's only notification

```text
telar · telar/telar
An agent is waiting for you on #118
Streaming diff parser · asked for permission
```

It is sent once per attention event, with a 60 s grace period in case it resolves itself, and it
never repeats for the same run. Spent ceilings, red CI, merges and downed daemons do not notify:
they have been there for hours and can hold until the next glance.

## 15 · Motion and sound

**Glanced at sideways: almost nothing moves.**

Three different clocks live on the same screen — GitHub every 30 s, phases in seconds, the diff
continuously. If all three animate, the window is unlivable. The rule: the transition is animated,
never the state. There is only one exception that pulses, and it is the one that must interrupt.

| What | How | Duration | Why |
|---|---|---|---|
| Attention band appearing | Content push + fade | 220 ms | The displacement of everything else is what peripheral vision perceives |
| Attention triangle | Opacity breathing .55→1 | 3 s, looping | The app's only looping animation. Only in the panel and the window; in the menu bar, never |
| Live run's ring | Continuous rotation | 1.6 s/turn | Slow on purpose. It is a heartbeat, not a loader. It stops with the window in the background |
| Phase advance | The node fills; the ring jumps to the next | 180 ms | Short and without bounce: it is not an achievement, it is a step |
| Diff figures | Cross-fade, no counter | 120 ms, max 1 every 3 s | It changes continuously. A number roller would turn the row into a casino |
| Ages ("12m") | Dry replacement | 0 ms, every 60 s | Nothing to animate. Refresh per minute, not per second, except under a minute |
| Row entry and exit | Height + opacity | 160 ms | So it appears without a jolt and without the list jumping under the cursor |
| View and repo switch | Cross-fade, no slide | 150 ms | There is no spatial hierarchy between views: there is no "forward" and no "back" |
| Row reordering when urgency changes | Nothing — applied when the window regains focus | — | A list reordering itself while you read it is the worst possible experience in a reading app |
| Menu bar icon | Nothing, ever | — | Shared territory. An icon that moves is a rude neighbor |

### Sound

None of its own. The only possible sound is the one the system puts on the attention notification,
and only if the user has not silenced it. Nothing sounds when a run finishes, when something
merges, or when CI fails: they are events of a machine working in the background, and whoever
looks at it does so when they choose to.

### With prefers-reduced-motion

The triangle's breathing stops at 100% opacity (it does not disappear: it is the most important
signal). The live run's ring stops spinning and becomes a static three-quarter ring, which is
still distinct from the filled circle and from the dotted one. All transitions become 100 ms
fades; none becomes a hard cut, which also disturbs.

## 16 · Accessibility

**Nothing that is only color.**

### Contrast

13 pt row text: ≥ 7:1 over surface. 11 pt meta at 62%: ≥ 4.5:1 (which is why 62% and not 50%).

State marks: ≥ 3:1 against their background, measured on surface, not on the glass — which can
lighten with the desktop behind it.

Text on the attention band: the amber is a background tinted at 13%, never a paragraph text color.
The text is pure `--color-text`.

With the system's Increase contrast: the hairlines go from 16% to 34%, the marks gain a 1 px outer
ring, and the tinted backgrounds rise from 9% to 18%.

### VoiceOver

Each row is a single element with a complete label, not six nodes: "Issue 118, Streaming diff
parser. An agent has been waiting for you for 41 minutes. Stage 4 of 6, CI."

The stage track has an accessibilityValue of "stage 4 of 6, CI failing" and does not expose the
nodes one by one.

The menu bar icon announces the state, not the drawing: "telar, 2 runs, one agent waiting for
you".

The log is a region with accessibilityLiveRegion in polite mode, grouped by seconds, so as not to
read a continuous stream line by line.

The attention band is announced when it appears even if the window does not have focus.

### Keyboard and typography

Everything reachable without a mouse: ⌘1…4 sidebar, ⌥⇧←→ views, ↑↓ rows, ⏎ the panel, ⌘⇧A jump to
the first waiting agent.

A 2 px focus ring in accent with 2 px of separation, visible on surface and on the amber band.

No shortcut for anything destructive. Killing and launching roles have no key.

Dynamic Type: rows grow in height, the stage track does not scale beyond +2 steps and past that it
is replaced by its status text — the signal degrades to a word, it never disappears.

## 17 · Out of scope, deliberately

**What I decided not to design.**

### Charts of anything

No runs per day, no success rate, no mean time to merge. The engine could feed them and nobody
needs them: the question is never "how much did it produce?", it is "is it stuck?". The app's only
bar counts occupied seats.

### A GitHub client

No diffs, no full PR comments, no labelling from the app, no issue body. telar knows how to read
all that, but competing with GitHub and with super.engineering is losing: the app takes you there
in one click and does not try to replace them.

### Prompt editing

The .telar/prompts/*.md are long prose that gets written where the code gets written, with the
history beside it. The config is edited from the app — it is forty bounded values, and the daemon
adopts them hot — but a two-page prompt in a text field would be worse than the editor you already
have open.

### A global view of all repos

There are only two cross-cutting destinations (Attention and Overnight) because they are the two
real moments when a human thinks "about all of them". A global board would mix different
capacities, cadences and base branches into a single meaningless table.

### Filters and search

With 30 units and 40 in the queue, the urgency order and the three groups are enough. A search
field would invite using the app as a database, which is exactly what the CLI already does better.
If they are ever needed, they go in the toolbar with a low `.visibilityPriority()`.

### Onboarding and daemon settings

Anyone with a Go daemon running per repo has already been through the terminal. The empty screen
shows a copyable command line and steps aside.

---

telar.app · design specification · macOS 27 Golden Gate
Visual system: Nocturne · August 2026
