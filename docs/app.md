# telar.app

The macOS client: a window onto a loop that already works without you.

![telar.app](assets/app.png)

telar.app is **an observatory, not a console**. The daemon answers in data — `snapshot`, `events`,
and a handful of commands over its unix socket — and only the app decides how to lay it out; the
engine knows nothing about the app and works exactly the same without it. Only two states raise
their voice: an agent waiting for a human, and a branch that spent its limits. Everything else is
information, not signal.

> The design specification lives at [`docs/design/spec.md`](design/spec.md) and is the authority
> on the app's look; [`docs/design/README.md`](design/README.md) records where the spec and the
> engine have drifted. This page is about using the app.

## What it needs

A running daemon per repository. The app discovers each one through its runtime directory under
`~/.telar/<repo>-<hash>/` and talks over the `sock` inside it; a repository whose daemon is down
still shows its last known board, in gray, with a Start button.

The app has no `gh` of its own and never shells out to it. The daemon holds the repository, the
token and the label vocabulary; every read and every write goes through it, and it re-reads GitHub
after a write so every client agrees. The one thing the app cannot ask a daemon to do is start
one, so for that it shells out to the same `telar` binary you installed, looking in
`~/.local/bin`, `/opt/homebrew/bin`, `/usr/local/bin` and `~/go/bin` (a GUI app starts with a
minimal `PATH`). If the binary is nowhere to be found, the app shows you the command to paste into
a terminal instead of failing silently.

## Building it

The Xcode project is `app/telar.xcodeproj`, scheme `telar`. Its test suite:

```bash
xcodebuild -project app/telar.xcodeproj -scheme telar -configuration Debug test
```

The suite is not `go test` and CI cannot run it — it needs Xcode. `./install.sh` runs it (set
`TELAR_SKIP_APP_TESTS=1` to skip it while iterating on the engine). The tests in
`app/TelarTests/` pin one structural rule: a view hosted as a split-view child never reports its
own minimum size (`PaneTests`), which is the crash class the `Pane` wrapper exists to end.

## A tour by surface

Three surfaces, three questions: the icon answers "does something need me?", the panel "what is it
up to?", and the window "why isn't this moving, and what happened last night?".

### The menu bar

A custom glyph — three warp threads of a loom — with four shapes and not one more:

- **Resting** — threads dimmed: daemons alive, nothing running.
- **Working (n)** — filled threads count live runs, up to three; a number appears from 2 up.
- **Needs you** — a small amber triangle, the only colour in the bar, and the only state that
  notifies.
- **Offline** — dimmed threads with a diagonal slash: no daemon answers the socket. Absence, not
  alarm.

The icon never animates. It carries no CI, no verdicts, no counters of PRs: all of that waits for
the panel — one click away — which shows what blocks, what is running with its age, the occupancy,
the repositories, and one clock line with the age of the last GitHub read. The panel takes no
destructive action: it only opens things.

### The board

The main window: an edge-to-edge sidebar (Repositories, each with its worst-news mark; and Across
all: **Attention** — every waiting agent of every daemon in one list — and **Overnight**), and a
per-repo view switcher in the toolbar: **Board · Queue · History · Usage**.

The board's unit is one row per piece of work with a **stage track**: six fixed nodes — Issue →
Branch → PR → CI → Review → Merge — always in the same place, so the eye compares positions down a
column instead of reading six fields. The row's second line is a single status phrase chosen by
precedence (waiting for you → conflicts → gave up → running → approved → …). Rows group into
**Work in flight**, **Given up** (branches that spent their attempts or rounds — painted as
abandonment, not error), and **Not tied to an issue** (cadence roles, foreign branches). When no
issue carries the `ready` label, the board says so in prose — what is open, why it does not count,
and which role unblocks it — instead of presenting an empty screen that reads as "everything is
done".

The toolbar also holds **Pause/Resume**, **What would run?** — a dry-run popover listing what the
dispatcher wants right now and why the rest is blocked, with deliberately no launch button — and
**Run a role…**, where `cto-review` sits last, behind a divider, labelled *Can merge*, and asks
with a dialog that names the PR.

### The run inspector

Opening a run slides out a fixed-width inspector: the role, the model and effort it was actually
launched with (and which complexity level bought them), a phase strip — worktree → syncing →
launching → working → waiting for CI → CI → verifying — the branch, worktree, variables, diff and
last event, then the **subagent fan-out**: one two-line row per subagent with its state, model,
effort (or "inherited"), and what it is doing right now — read from the subagent's own transcript,
because Claude Code fires no hook between a subagent's start and its end.

Below that, the **log**: plain text on a flat background, following the tail. Scrolling away
stops the follow and a pill counts the new lines — *3 new lines · Jump to end* — and reaching the
end resumes it. The first fill never switches the follow off: a report of "not at the end" before
anyone has scrolled is the view catching up, not a reader moving away. `Reveal worktree` and
`Stop this run…` live at the bottom; stopping confirms first and names the side effect (the run
ends and its branch frees; under the `sc` surface the agent's tab lives in the host app).

### Queue & triage

The queue view lists `ready` issues **in real dispatch order** — human request → priority → age —
and numbered, because its value is answering "when is mine up?". A banner offers **Run triage**
when three or more queued issues have no complexity estimate. Below the queue, **Waiting in
GitHub** groups the open issues that carry no queue label by the reason they are not queued —
blocked, proposed by the researcher, no verifiable acceptance criteria, not judged yet — each
group with an explanation of what would move it to `ready`. A reason slug this build does not know
forms its own group with the engine's word in quotes: hiding open work behind an app update would
be worse than showing it unnamed.

Rows in the queue and the backlog open an **issue inspector** — the one thing in the app not fed
from `snapshot`: the issue's body is asked for by number when the row opens, because the board
carries every open issue and a body is kilobytes of prose each.

### Overnight

The morning review: since you left, how many runs, and where the work went — merged, still open,
gave up, waiting for you — ordered by what demands action, not chronologically. A gap in the
history (the daemon restarted mid-run) is declared in a sentence, never papered over.

### Usage

What every agent on this machine is spending, read by the daemon from Claude Code's own
transcripts. The screen is built around one finding: what an agent *writes* is a small fraction of
the bill, and the rest is the conversation it re-reads on every tool call — so the composition bar
comes before the timeline, and the timeline before the models. A project picker cuts every figure
to one repository, worktrees included.

Usage is deliberately not part of the board: the board is pushed on every event, several times a
second while a fan-out works, and a usage report carries two timelines and a row per live session.
The app polls `usage` every five seconds, and **only while the view is on screen**.

### Settings

Two tabs, kept apart because they are different kinds of thing.

**General** is this Mac's: status marks (colour and shape / shape only), the one notification
(an agent waiting), compact rows, **Provider keys** — stored in the keychain, encrypted, once for
every repository; see [providers](providers.md) — and the version of the app and of every daemon,
listed per repository because nothing keeps them on the same build.

**Projects** edits one repository's block of `~/.telar/config.json` — the same file, through the
daemon — in four pages: **Loop** (repo, base, interval, surface, capacity, limits, the gate, the
labels and the verdict words), **Roles**, **Complexity** (where the order of the list *is* the
level), and **Providers** — the enable switch first, and the whole block editable, with **Add a
provider** arriving prefilled for DeepSeek (endpoint, key variable, context window, both aliases),
because "add a provider" is otherwise a form nobody can fill from memory. Every block carries a
`note` field that nothing reads: it is where the reasoning behind a value outlives whoever set it.

The edit is a local draft and the save is explicit; the daemon validates it and answers with a
sentence when it refuses, with nothing written. A config changed elsewhere flows into an untouched
draft; one you have edited is left alone, and the footer says the two diverged. The engine stores
only what the repo does not inherit from `defaults`, so saving from the app never flattens the
inheritance. Saving needs the daemon running: the file is the daemon's to write.

## What the app writes to GitHub

Exactly four things, all of them about an issue and none about the repository's code:

1. the label that **queues** it (`ready` on / off),
2. the label that **orders** it (`P0`/`P1`/`P2`),
3. the label that **estimates** it (one `cx/…` level), and
4. whether it is **open at all** (close as not planned, reopen from the issue inspector).

They are a human's decision about the loop, each one click to undo, and they carry no comment.
The write itself is the daemon's — `label`, `close` and `reopen` on the socket — so one process
holds the repository, the token and the label vocabulary, and re-reads GitHub afterwards so every
client agrees. Everything that touches the **code** still goes through an agent, which is the only
thing that leaves a trail: the same context menu's "Start work on it now…" launches
`auto-implement` rather than doing anything itself. (Before 0.20.0 these were menu items that
opened a browser tab and told you what to do in it.)

## Removing a repository from the sidebar

**Remove** takes the repository off the list for good by deleting its runtime directory under
`~/.telar/` and the board cached from it. It is refused while the daemon is running — that
directory is the one it is writing to.

What stays: the repository itself, its `.telar/` prompts, and its block in
`~/.telar/config.json`. `telar up` in that repository puts it back on the list with the settings
it always had; what is gone is only what the daemon had *counted* — the run history, the CI
attempts, the review rounds and the cadence marks.

---

See also: [getting started](getting-started.md) · [configuration](configuration.md) ·
[providers](providers.md) · [roles and prompts](roles-and-prompts.md) ·
[troubleshooting](troubleshooting.md) · [README](../README.md)
