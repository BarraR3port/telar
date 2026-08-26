# Getting started

telar is an autonomous development loop for one GitHub repository: a daemon per repo polls
GitHub, decides what work is due, and launches Claude agents in parallel git worktrees —
implementing issues, running your gate, reviewing pull requests, addressing review comments and
merging. GitHub stays the source of truth; telar invents no task database. [../README.md](../README.md)
explains the model; this page gets you from nothing to a loop you can trust.

## Prerequisites

- **macOS or Linux.**
- **git.** telar drives everything through worktrees.
- **[`gh`](https://cli.github.com), authenticated** — `gh auth status` must pass. Every read and
  write of GitHub goes through it; there is no token of telar's own.
- **[`claude`](https://claude.com/claude-code) on your `PATH`.** It is what telar launches; it is
  also who fills in the templates at `telar init`.
- **Go** — only to build or `go install`; the release binaries need none.
- **Optionally [super.engineering](https://super.engineering) (`sc`)**, for a visible tab per run.
  Without it on the `PATH`, `telar init` sets `ui = "headless"` for the repo and everything still
  works, invisibly.
- **Xcode** — only for `telar.app`, the macOS observatory. The engine never needs it. See
  [app.md](app.md).

## Install

Any one of these:

```bash
go install github.com/BarraR3port/telar/cmd/telar@latest
```

Or take a binary from [GitHub Releases](https://github.com/BarraR3port/telar/releases): tarballs
for macOS and Linux, amd64 and arm64, with a `SHA256SUMS` beside them. Unpack `telar` somewhere on
your `PATH`.

Or from a clone:

```bash
git clone https://github.com/BarraR3port/telar && cd telar
./install.sh
```

`install.sh` runs `go test ./...`, runs the app's own test suite when `xcodebuild` is available
(`TELAR_SKIP_APP_TESTS=1` skips that while iterating on the engine), builds the binary to
`$TELAR_BIN` — `~/.local/bin/telar` by default — and then names every daemon on the machine still
running an older build. A running daemon keeps answering from the process it started with, so after
any reinstall the board can report a version you no longer have on disk until you `telar restart`
in that repository.

## `telar init`

Run it once in the repository the loop is for:

```bash
cd your-repo
telar init
```

It does four things, in this order.

**1. Writes `.telar/` into the repo.** One `rules.md` (the preamble prepended to every prompt),
one `prompts/<role>.md` per role, and `setup.md` (the brief for the setup session below). These
files are versioned with the project and meant to be edited. `init` is idempotent: a file you have
edited is never overwritten — the new template is left beside it as `<name>.new` and telar says so.
Overwriting takes an explicit `--force`. The config does **not** land in the repo any more; see
the next step.

**2. Seeds this repo's block in `~/.telar/config.json`.** The config is one file per machine —
a block per repository over a shared `defaults` — and `init` writes the block from the shipped
template: `max_parallel = 1`, the seven-level complexity scale, the default roles. The GitHub
`repo` is detected with `gh repo view`; if that fails, telar says so and you set it by hand. On a
machine without `sc` on the `PATH` the block is written with `ui = "headless"` — decided once, at
the seed, so installing `sc` later does not change a running loop behind your back. A repo that
already has a block is left alone (`init` is how you pick up new prompts and hooks, not how you
lose your limits), and a repo that still has a legacy `.telar/telar.toml` is converted from it
instead — see [configuration.md](configuration.md).

**3. Merges telar's hooks into `~/.claude/settings.json`** — machine-wide, not per repo. The hooks
(`Stop`, `SessionStart`, `Notification`, `PreToolUse`, `SubagentStart`, `SubagentStop`, each
running `telar hook`) are how the daemon hears a turn start, park on you, end, or spawn a
subagent. They must be machine-wide because telar's worktrees sit on PR branches opened long
before any committed settings file could reach them — and they cost nothing in repos telar does
not run: every event outside a live run is a no-op. The merge is per event, adds only what is
missing, and never rewrites a file it cannot read; if it cannot merge, it prints exactly what to
paste and why (see [troubleshooting.md](troubleshooting.md) — a missing hook is the worst kind of
failure, because it is invisible until a run sits ninety minutes on an agent that already
finished).

**4. Opens an interactive Claude setup session** — the default; `telar init --no-setup` skips it.
The templates `init` writes are generic, and the gap between them and a config that fits this
repository is an hour of reading the project. The session does that hour: it confirms `repo` and
`base`, works out how the project actually tests and writes the gate script, rewrites `rules.md`
with what an agent who has never seen the repo cannot guess, checks the label vocabulary against
`gh label list`, creates the complexity labels, and estimates the open backlog. It is interactive
on purpose — half of what is left is a decision that belongs to you, like whether this repo may be
merged into without a human — and it ends at `telar dry`: it never runs `telar up` and never
launches an agent.

## Configure

If you skipped the setup session, three things need your hand before the loop is worth starting.
Edit `~/.telar/config.json` (or the app's settings window); the daemon picks the file up on its
own, on the next tick. [configuration.md](configuration.md) is the full reference.

- **`repo`** — the `owner/name` on GitHub. Required.
- **`base`** — the branch PRs merge into. Default `main`.
- **`ci_cmd` and `ci_context`** — the gate. `ci_cmd` is a script, relative to the repo root, that
  receives the worktree path as its only argument and must publish `ci_context` as a **commit
  status** on that worktree's HEAD. That status is the only signal the dispatcher trusts: a PR is
  green, red or ungated by it alone, and everything downstream — review, merge — waits on green.
  With `ci_cmd` empty telar has no gate to run: the `ci` job fails saying so and retries with a
  growing backoff, and no PR ever goes green unless something else publishes a check named exactly
  `ci_context` — which is a legitimate setup: if GitHub Actions already gates every PR, leave
  `ci_cmd` empty and set `ci_context` to that check's name.

Then teach the loop your **labels**, or adopt its defaults: `ready` marks an issue the loop may
pick up (the queue — it can be any length; `max_in_flight` is what caps work), `request` jumps the
queue, `P0`/`P1`/`P2` order it, and `cx/1-trivial` … `cx/7-epic` carry the size estimate that
picks the model. Both queue label names are configurable, because they live in a repository that
may already use its own vocabulary.

Queueing your first issue is one label:

```bash
gh issue edit 42 --add-label ready
```

## First runs: the safety ladder

In order of how much each step commits to.

```bash
telar dry
```

Reads GitHub and launches nothing. It prints every job the dispatcher wants right now, and under
each one the model and effort it would actually run on — the role's own, or the level an issue's
complexity label routes it to. Run it until its answers stop surprising you.

```bash
telar status
```

The board: version, live runs, PRs with their gate and verdict, the queue, and the spent limits.
`-w` redraws it every second. Also read-only.

```bash
telar up
telar status
tail -f ~/.telar/<repo>-<hash>/daemon.log
```

Starts the daemon. `telar up` prints the log path; the daemon writes everything there. On macOS,
`telar up --launchd` also schedules it at login. Keep `max_parallel = 1` until a batch of runs has
closed cleanly — every run is another API quota.

```bash
telar pause      # stop dispatching; the daemon stays up
telar resume
```

A pause lets runs already in flight finish their turn, keeps `telar run` working, and survives a
restart on purpose: `telar pause && telar restart` comes back up still paused, and says so in its
log.

**Before you let it review:** `cto-review` publishes a verdict, and telar itself merges an
approved, green PR on the next tick — `telar run cto-review` is **not** a smoke test. To watch an
agent work without anything landing, start with:

```bash
telar run project-manager
```

which comments and labels on GitHub and never merges. With no daemon running, `telar run` executes
in the foreground so you can watch it.

The rest of the lifecycle:

```bash
telar down       # stop the daemon; runs in flight finish their turn
telar restart    # down + up — also how a daemon adopts a newly installed binary
telar prune      # remove worktrees with no task. Real, but reversible
```

`telar --help` is the whole model on one screen, and `telar help roles|dispatch|complexity|config|prompts|sc`
goes deeper on each part. When something misbehaves, [troubleshooting.md](troubleshooting.md) is
organised by symptom.
