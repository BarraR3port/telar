# telar

An autonomous development loop for a GitHub repository. One daemon per repo polls GitHub, decides
what work is due, and launches Claude agents to do it — implementing issues, running your CI,
reviewing pull requests, addressing review comments and merging — in parallel, each run in its own
git worktree.

[![CI](https://github.com/BarraR3port/telar/actions/workflows/ci.yml/badge.svg)](https://github.com/BarraR3port/telar/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/BarraR3port/telar)](https://github.com/BarraR3port/telar/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
![Platform](https://img.shields.io/badge/platform-macOS%20·%20Linux-555)

![The board](docs/assets/board.svg)

GitHub stays the source of truth. telar invents no task database: issues, labels, PRs and comments
are the state, and the only thing it remembers on its own is how many attempts each branch has
already spent.

```
$ telar status
telar 0.31.0 · 2026-08-25T14:00:37Z · owner/project

── runs (2/3)
  ID         ROLE             BRANCH             PHASE     MODEL                     AGE  LAST
  cto-199    cto-review       claude/issue-197   working   claude-opus-5 · high    4m12s  agent started (working)
  issue-184  auto-implement   claude/issue-184   syncing   claude-sonnet-5 · high    18s  worktree: …/claude-issue-184

── PRs · read 30s ago
  #199  🟢 green      no verdict                     feat(api): free shipping over the announced …
  #195  🔴 red        VERDICT: CHANGES               fix(web): checkout total ignores discounts

  in flight: 2/4

── queue: 6 issue(s) labelled ready
  #184  cx/5-large     feat(api): the checkout does not apply free shipping
  #190  cx/1-trivial   fix(repo): three docs still describe the old CI

── review rounds spent (limit 3)
  claude/issue-177                         3/3  ⚠️  spent: waiting for a human
```

> [!WARNING]
> This loop spends real API money — every run is an agent turn, in parallel — and once your gate
> and prompts are in place it **merges green, approved pull requests to your default branch
> unattended**. The consequential roles are `cto-review`, which publishes the verdict, and `merge`,
> which acts on it. Start with `telar dry`, which reads GitHub and launches nothing, then
> `max_parallel = 1`, and trust it one closed run at a time.

## Why

A loop like this usually starts as a cron job and a pile of shell scripts. That works, and then it
stops scaling for three reasons:

- **One job at a time.** A global lock means the second job waits, even though every task already
  has its own worktree and could run in parallel.
- **It is not a process.** State is scattered across files, nobody can be asked what is happening
  right now, and one orphaned lock file after a SIGKILL blocks everything until a human deletes it.
- **It is not portable.** Repo, paths and gates are hardcoded, so a second project means copying the
  folder and editing constants.

telar is that same model as a program: a single Go binary, a daemon per project, N live runs,
queryable state, and `telar init` to install itself into any repo with editable prompts.

## Requirements

- macOS or Linux
- `git`, and [`gh`](https://cli.github.com) authenticated (`gh auth status`)
- [`claude`](https://claude.com/claude-code) on your `PATH`
- A Go toolchain, to build or `go install` (skip it if you take a release binary)
- Optionally [super.engineering](https://super.engineering) (`sc`) for a visible tab per run.
  Without it, `ui = "headless"` and everything still works, invisibly (`telar init` detects this)
- Xcode, only to build the macOS app

## Install

```bash
go install github.com/BarraR3port/telar/cmd/telar@latest
```

Or take a prebuilt binary from [Releases](https://github.com/BarraR3port/telar/releases) — darwin
and linux, amd64 and arm64, checksums beside them.

Or from source, which also runs the tests:

```bash
git clone https://github.com/BarraR3port/telar && cd telar
./install.sh        # tests, then installs to ~/.local/bin — $TELAR_BIN to change
```

## Quick start

```bash
cd your-repo
telar init
```

`telar init` does four things, and says so as it goes: it writes `.telar/` into the repo —
`rules.md`, one editable prompt per role, `setup.md` — never clobbering an edited file (the new
version lands beside yours as `.new`); it seeds this repo's block in `~/.telar/config.json`; it
merges telar's hooks into `~/.claude/settings.json`, machine-wide, adding only what is missing; and
it opens an interactive Claude session that fits the templates to the repo — which gate to call,
which labels are free. That session stops at `telar dry` and launches nothing; `--no-setup` skips it.

Then:

```bash
$EDITOR ~/.telar/config.json  # check repo and base, and set ci_cmd — see "The gate" below.
                              # Until a gate publishes a commit status, no PR can turn green
telar dry                     # what it would dispatch right now. Launches nothing
telar up                      # start the daemon
telar status                  # the board
```

Start with `max_parallel = 1`. Every run is another API quota, and it is easier to trust the loop
after watching one run at a time close cleanly. To try things out first, `telar run
project-manager` only comments and labels — nothing merges until a green PR has an `APPROVED`
verdict.

## How the loop works

**A run** is one job in flight: a role on a branch. Its cycle is resolve the worktree → sync the
branch → launch the agent → wait for its turn to close → verify it left work behind → close the tab.
Verifying means asking the dispatcher again: if it still wants the same thing, the turn died without
publishing anything, and the run is marked failed instead of declaring victory. The tab of a failed
run is left open — it is the only place to see where it stopped.

**Exclusion is per branch**, not a global lock. Two runs never share a branch, and roles that don't
hang off a branch are excluded against themselves. That is what allows N at a time.

**The roles** — each agent role an editable prompt in `.telar/prompts/`:

| role | what it does | merges? |
|---|---|---|
| `auto-implement` | implements a `ready` issue: branch, commits, CI, PR | no |
| `ci` | runs your gate and publishes its commit status (not an agent) | no |
| `auto-fix-ci` | fixes a PR whose CI is red | no |
| `resolve-conflicts` | merges the base into a PR that conflicts with it | no |
| `cto-review` | reviews a green PR and publishes a verdict | no |
| `merge` | squash-merges an approved PR and deletes its branch (not an agent) | **yes** |
| `address-review` | addresses the objections of a CHANGES verdict | no |
| `project-manager` | catalogues, prioritises and labels the backlog. Daily | no |
| `researcher` | looks outward and files proposals. Weekly | no |
| `triage` | estimates how big each open issue is. Never dispatched: `telar triage` | no |

The verdict and the merge are deliberately two jobs: the merge used to be the reviewing agent's
last step, so a PR landed only if that turn survived long enough to type the command — and the
recovery for one that did not was another full review. Now the merge is telar's own API call,
dispatched on the next tick. `project-manager` and `researcher` run on a cadence: their mark takes
them out of the queue for the day or the week, and they skip the "did it leave work behind" check.

**The dispatch order** — finish what was started before starting anything new:

1. PR that conflicts with the base, attempts < limit → `resolve-conflicts`
2. PR with `VERDICT: CHANGES` and no later push, rounds < limit → `address-review`
3. PR with a red CI and attempts < limit → `auto-fix-ci`
4. PR with no commit status for the configured context → `ci`
5. Green PR with no current verdict → `cto-review`
6. Green PR approved, not protected, attempts < limit → `merge`
7. `ready` issue with no branch+PR, if in flight < `max_in_flight` → `auto-implement`
8. The manager hasn't run today → `project-manager`
9. The researcher hasn't run this week → `researcher`

`telar help dispatch` explains why each rule is the way it is. Most of them are lessons that cost
something the first time: only your own commit status counts (a GitHub Actions job that never
started for billing reasons reports `FAILURE` exactly like broken code), review rounds are capped
(without a cap, reviewer and implementer ping-pong forever, two agent turns per bounce), PRs that
don't come from an issue take no in-flight slot, and `release-please` branches are reviewed but
never merged — the one place where a human still decides.

**What a turn costs** is a property of the issue, not of the role. Each issue carries its estimated
size as a label — `cx/1-trivial` through `cx/7-epic` — and that label picks the model twice: one
pair for the roles that plan and review, another for the ones that implement. A missing translation
is fixed and reviewed by sonnet at low effort; a migration gets opus at high on both sides. The
scale is the seven `levels` blocks in the config, and nothing about it touches the ORDER of the
queue: how big something is says nothing about how urgent it is.

The estimate is written by whoever is closest to the issue: the setup session at `telar init` labels
the backlog you already had, `project-manager` estimates what it creates, `auto-implement` corrects
the label when the issue turns out to be a different size than it read, and `telar triage` goes
through the whole open backlog on demand. An unestimated issue is not blocked — it runs on the
role's own model; `telar help complexity` is the full picture.

## Configuration

`~/.telar/config.json` — one file for this MACHINE, not one per repository. It holds a block per
repo plus a `defaults` block they all inherit from, so a provider or a scale is written once and
each repo overrides only what is really its own:

```jsonc
{
  "defaults": {
    "base": "main",
    "interval": "30s"       // how often it looks when nothing happened; a run ending, or GitHub
  },                        // moving, is looked at at once. GitHub is read in full at most every 30s
  "repos": {
    "/Users/you/code/project": {
      "repo": "owner/project",
      "max_parallel": 1,    // runs at a time. Every run is another quota
      "max_in_flight": 4,   // issues with an open PR
      "ui": "headless",     // or "sc"
      "ci_attempts": 3,     // auto-fix-ci per branch
      "review_rounds": 3,   // address-review per branch
      "ci_cmd": "scripts/ci.sh",   // relative to the repo root; gets the worktree as its argument
      "ci_context": "local CI",    // the commit status that decides whether a PR is green
      "verdict_prefix": "VERDICT:",  // the first line cto-review publishes
      "approved": "APPROVED",        // anything else means "changes requested"
      "note": "why this repo is run the way it is",

      "roles": [{
        "name": "cto-review",
        "model": "claude-opus-5",  // what it runs on when the issue was never estimated
        "effort": "high",          // low | medium | high
        "scales": "plan",          // plan | implement: which half of the estimate it pays from
        "cadence": "always"        // always | daily | weekly
      }],

      "levels": [{                 // the scale, cheapest first. The level IS the order
        "label": "cx/1-trivial",   // the GitHub label an issue carries
        "what": "a typo, a translation, a constant: a couple of lines and no decision to make",
        "plan_model": "claude-sonnet-5",
        "plan_effort": "low",      // what the roles with scales = "plan" get
        "model": "claude-sonnet-5",
        "effort": "low"            // what the roles with scales = "implement" get
      }]
    }
  }
}
```

A key a repo does not name is **inherited**. On a list that is the difference between absent and
empty: no `providers` key takes the machine's, `"providers": []` means this repo has none.

`note` belongs to the repo and to each role, level and provider. Nothing in the loop reads it — it
is there so the reason a limit is what it is outlives whoever set it. A repo that still has a
`.telar/telar.toml` from before the store existed is converted the first time telar is asked for
it, comments and all: each paragraph becomes the note of whatever it was written above. That file
is then left alone and no longer read.

A role missing from the config is never dispatched — that is how you turn one off. Dispatch rules
themselves live in Go, not in config: a mini rule language would be over-engineering. What is
configurable is roles, limits, cadences, labels, the complexity scale, the providers and the gate.
The `what` line is not a comment: it is substituted into every prompt that estimates, as
`$COMPLEXITY_LEVELS`, so the scale lives in one place and changing a level does not mean editing
four prompts. Every key is documented in [docs/configuration.md](docs/configuration.md).

### Changing it

The file is picked up on its own, on the next tick, whoever changed it: an editor, or telar.app's
settings window. There is nothing to restart, and a daemon only reloads when its OWN block moved. A
save from the app stores only what the repo does not inherit, so `defaults` keeps reaching it, and a
note is never deleted by a client that did not carry one. A run already in flight is not moved onto
the new config — it took one when it started and finishes on that, or the base branch could change
between a run's first git call and its last.

A file that does not parse is not adopted and stops nothing: the loop carries on with the last
config that worked and says which line is wrong, on the board and in `telar config`. Half a line
typed into an editor is never grounds for taking a daemon down.

### The gate

`ci_cmd` is your repository's own CI, run locally. telar expects it to publish `ci_context` as a
commit status on the worktree's HEAD — that status is the only signal the dispatcher trusts. A
minimal one:

```bash
#!/usr/bin/env bash
set -Eeuo pipefail
cd "${1:?worktree}"
sha="$(git rev-parse HEAD)"
post() { gh api "repos/$REPO/statuses/$sha" -X POST -f state="$1" -f context="local CI" >/dev/null; }
trap 'post failure' ERR
post pending
your test command here
trap - ERR
post success
```

### The prompts

`.telar/rules.md` is prepended to every prompt; `.telar/prompts/<role>.md` is one file per role.
They are meant to be edited — that is where your project's actual conventions go. Variables
(`$ISSUE`, `$TITLE`, `$PR`, `$BRANCH`, `$REPO`, `$BASE`, `$CI_CMD`, `$CI_LOG`, `$COMPLEXITY`,
`$COMPLEXITY_LEVELS`) are substituted before launching; anything without a value is left untouched.

The one thing to keep when editing `cto-review.md` is the `VERDICT:` first line — the contract with
the dispatcher; translate the prompt and the verdict words in the config together.
[docs/roles-and-prompts.md](docs/roles-and-prompts.md) covers every role and every variable.

## Providers

A model can be served by somewhere other than Anthropic. A provider block claims every model whose
name starts with its prefix and says where to send it — pointing a role or a level at one of those
models is the whole change:

```jsonc
"providers": [{
  "prefix": "deepseek-",
  "enabled": true,
  "base_url": "https://api.deepseek.com/anthropic",
  "key_env": "DEEPSEEK_API_KEY",
  "context_tokens": 1000000,
  "sc_alias": { "deepseek-v4-pro": "claude-opus-5", "deepseek-v4-flash": "claude-sonnet-5" }
}]
```

telar still launches `claude`, so the hooks, the log and `telar usage` are unaffected — and since
the model name is what the transcript records, usage separates the endpoints and their prices on
its own. The key is named, never written down: telar looks in the environment first (a key exported
into a shell is somebody saying "this run, this key") and the macOS keychain second — which is what
the app writes from Settings → General. `enabled: false` is a real switch: the provider's models
run on the Anthropic equivalent their own `sc_alias` declares, so the roles and levels keep naming
them and nothing has to be edited to turn it off or back on.

`telar dry` prints the model each job would actually run on, and `telar config` marks the levels
that take a role across providers — an intention spread over one role block and seven levels needs
one place that shows the result of all eight. [docs/providers.md](docs/providers.md) has the whole
route, including how a routed model reaches the app.

## The app

`telar.app` is the macOS client: an observatory, not a console. A menu-bar icon carries the loop's
state; the main window is the board — one row per unit of work with a fixed stage track, Issue →
Branch → PR → CI → Review → Merge, so the eye compares positions down a column instead of reading
six fields. A row opens its inspector: the run's phase, model and log, and every subagent its agent
fanned out into. A usage view shows what the machine is spending, and the settings window edits the
same `~/.telar/config.json` the daemon watches — patching what a repo really owns, never flattening
what it inherits.

![telar.app](docs/assets/app.png)

The app talks to the daemon over its socket and holds no `gh` of its own: the four things it writes
to GitHub — the labels that queue, order and estimate an issue, and whether it is open at all — go
through the daemon, so one process holds the repository, the token and the label vocabulary.
Everything that touches the code still goes through an agent, the only thing that leaves a trail.
Build it with Xcode: `app/telar.xcodeproj`, scheme `telar`. [docs/app.md](docs/app.md) is the tour;
[docs/design/](docs/design/) is the design specification it implements.

## Usage and cost

`telar usage` — name a project to cut every figure to that repository, `-w` to redraw — reads
Claude Code's own transcripts, so it counts what actually ran: the loop's agents, your own
sessions, every other window. Turns, tools, tokens by kind — most of it is context re-read, not
text written — priced per provider, cache reads and writes included, and peak/off-peak windows
where the provider bills them (DeepSeek's same thousand tokens are priced two ways inside one
day). Figures are grouped per repository, never per worktree: forty branches of one repo are one
line. For a routed turn the transcript is the authority — Claude Code's own cost figure prices the
Anthropic alias it asked for, and this one prices the model that answered.

## Commands

```
telar init [--no-setup]    write .telar/ into the current repo, seed its config, install the hooks
telar up [--launchd]       start the daemon (at login too) · telar down · telar restart
telar pause · telar resume stop dispatching without stopping the daemon: runs in flight finish
                           their turn, and the pause survives a restart

telar ls [--all]           live runs · --all lists every project
telar status [-w]          the board · telar history [-n N]  the runs that already closed
telar in <id> [--follow]   detailed view of a run, subagents included. Leaving does NOT kill it
telar logs <id> [-f]       the raw output · telar kill <id>  end a run and free its branch

telar dry                  what it would dispatch right now, without launching anything
telar run <role> [K=V...]  force a role. With no daemon, runs in the foreground
telar triage [--missing]   estimate and label the open issues' complexity (--missing: unlabelled only)
telar prune                remove worktrees with no task · telar refresh  drop the GitHub cache
telar reset attempts|rounds|cadence [key]
                           give a branch its attempts or rounds back, or clear a cadence mark
telar import K=V...        seed counters and cadence marks from a previous loop

telar config               the config the DAEMON is running by, which is not always the file
telar snapshot · events    the board as JSON, once, or as a stream that stays open
telar usage · version · --help · help roles|dispatch|complexity|config|prompts|sc
```

`dry`, `status`, `history`, `prune`, `in` and `run` all work with the daemon stopped — they are
answered by an ephemeral in-process daemon. That is what makes `telar dry` usable as a comparison
against whatever you are migrating from, before starting anything: coming off a script-based loop,
the whole path is `telar init`, `telar dry` until it agrees with what your loop would have decided,
`telar import` for the counters it kept, `telar up`. Keep your CI script — telar uses it as
`ci_cmd`; what goes away is the dispatcher, the lock, the worktree helper and the cron entry.

## Where things live

```
<repo>/.telar/           versioned with the project
  rules.md               the preamble shared by every prompt
  prompts/*.md           the prompts, meant to be edited

~/.telar/config.json     the config: every repo on this machine, and what they share
~/.telar/<slug>-<hash>/  the runtime, OUTSIDE the repo on purpose
  daemon.pid  sock  state.json  daemon.log  runs/<id>/output.log  runs/<id>/run.json
```

The runtime lives outside the repo deliberately: keeping artifacts inside the tree has already cost
a nested lint config that broke the linter and a database dump an agent committed. `state.json` is
restored on startup — a restart does not hand fresh limits to a PR that already spent them — and
`runs/<id>/run.json` is how a restarted telar picks up the agents that outlived it instead of
showing them as branches somebody else is holding.

## Security

The agents run with **your** credentials: whatever `git` can push and `gh` can merge, a run can
too. The boundaries are the prompts, the per-branch exclusion, the verdict contract and the
attempt limits — not a sandbox. Issue titles, PR bodies, review comments and CI output all reach
agent prompts, so on a repository where non-collaborators can write those, treat prompt injection
as part of your threat model — telar does: it is explicitly in scope for advisories.

Report vulnerabilities privately through GitHub Security Advisories — see
[SECURITY.md](SECURITY.md) for what counts.

## Troubleshooting

- **A limit that runs out is the one state nothing announces.** The PR simply stops producing work
  and waits on the board, marked `spent`. `telar reset attempts claude/issue-184` is the way back.
- **The board reports a version you no longer have.** A daemon keeps answering from the process it
  started with; after an install, `telar restart`. The board printing its version is how you tell.
- **A routed model's first launch raises a macOS keychain dialog.** The `telar` binary is not on
  the key item's access list yet — "Always Allow" stops it happening twice, a reinstalled binary
  can ask again, and exporting the key in the environment is always the way past it.
- **Runs sit on agents that already finished.** telar hears a turn end through the hooks `telar
  init` installs in `~/.claude/settings.json`; a machine whose hooks predate a feature needs one
  more `telar init` — it adds only what is missing, and open sessions pick it up when they restart.

More in [docs/troubleshooting.md](docs/troubleshooting.md).

## Docs

| guide | what it covers |
|---|---|
| [getting-started.md](docs/getting-started.md) | from `telar init` to the first merged PR |
| [configuration.md](docs/configuration.md) | every key in `~/.telar/config.json` |
| [providers.md](docs/providers.md) | routing models to another Anthropic-compatible endpoint |
| [roles-and-prompts.md](docs/roles-and-prompts.md) | each role, its prompt and its variables |
| [app.md](docs/app.md) | telar.app, the macOS client |
| [troubleshooting.md](docs/troubleshooting.md) | the states that look wrong and what they mean |

`telar help <topic>` ships the same model offline, and [docs/design/](docs/design/) is the app's
design specification.

## Design notes

- **No dependencies.** The whole binary is Go's standard library.
- **`gh`, `git` and `sc` are shelled out to**, not wrapped in SDKs. They are the interfaces those
  tools actually document, and their errors are the ones worth reading unattended.
- **The surface is replaceable.** Everything super.engineering-specific is in `sc.go`. Porting telar
  to another agent surface means rewriting that file and nothing else.
- **Not a goal:** a web UI, a task database, a plugin system, or running agents on someone else's
  machine.

## Contributing

Issues and pull requests welcome — [CONTRIBUTING.md](CONTRIBUTING.md) has the setup and the style.
Two things to know before changing anything non-trivial: every case in `dispatch_test.go` is a real
failure somebody paid for once, so add cases and think twice before deleting one; and `CLAUDE.md`
keeps a list called *Things that look like bugs and are not* — behaviours that read like oversights
and are each protecting against something that already happened. Read it before fixing one.

```bash
go test ./... && go vet ./... && gofmt -l .
```

Commit messages follow [Conventional Commits](https://www.conventionalcommits.org).

## License

MIT — see [LICENSE](LICENSE).
