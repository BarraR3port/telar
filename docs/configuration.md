# Configuration

Everything the loop runs by lives in **one file per machine**: `~/.telar/config.json`. This page
is the reference — the model first, then every key. [getting-started.md](getting-started.md)
covers the three keys a new repo actually needs; [providers.md](providers.md) goes deeper on the
`providers` list.

## The model

The file holds a block per repository, keyed by the repo's absolute path, over a shared `defaults`
block:

```jsonc
{
  "version": 1,
  "defaults": {
    "base": "main",
    "interval": "30s",
    "providers": [ /* written once, inherited by every repo below */ ]
  },
  "repos": {
    "/Users/you/code/project": {
      "repo": "owner/project",
      "max_parallel": 1
    }
  }
}
```

A config is resolved in layers: telar's built-in defaults, then `defaults`, then the repo's own
block, each layer overwriting only the keys it actually names.

**A key a repo does not name is inherited.** On a list, that makes absent and empty *different
answers*: no `providers` key takes the machine's, `"providers": []` means this repo has none. A
list a layer does name replaces the inherited one whole — entries are never merged element by
element.

**`note` is prose, and only prose.** The repo, and every role, level and provider, can carry one.
Nothing in the loop reads it; it exists so the reason a limit is what it is outlives whoever set
it. When a legacy `telar.toml` is converted, its comments become the `note` of whatever they were
written above.

**A save stores only what differs.** The app's settings window — and `Config.Save` generally —
diffs the config against what the repo would inherit and writes only the difference (plus `repo`,
always, so a block can be read on its own). This is not tidiness: a client is handed the config
*resolved*, and storing that whole answer back would freeze forty inherited values into the block
on the first save — the inheritance would still be in the file and mean nothing. For the same
reason a save that carries no notes deletes none: erasing a note is done where notes are written.

**The file is hot-reloaded.** Every daemon watches it and adopts a change on its next tick,
whoever made it — an editor, the app, another repo's daemon saving its own block. There is nothing
to restart. A daemon only announces a reload when its *own* resolved config actually changed. A
run already in flight is not moved onto the new config: it took one when it started and finishes
on that, so a save cannot change the base branch between a run's first git call and its last.

**A file that does not parse is not adopted, and stops nothing.** The loop carries on with the
last config that worked and says what is wrong — on the board, and in `telar config`. Half a line
typed into an editor is never grounds for taking a daemon down.

**Unknown keys are warned about, never refused.** JSON's decoder ignores a key it does not know,
so a misspelled `max_paralell` would silently leave the default in place; refusing is not an
option either, because a block has to stay readable by a telar older than the keys in it. So
unknown keys are named on stderr and the config is adopted without them.

**Writes are serialised with a lock file** (`~/.telar/config.lock`, `flock`, five-second
timeout): four daemons can save their own blocks into the one file without eating each other's,
and every other repo's block is written back byte for byte — including keys written by a newer
telar than the one saving. A file whose `version` is ahead of the binary is never written down to.

### Migrating from `.telar/telar.toml`

The config used to live in the repo, committed. The first time telar is asked for a repo the store
has never heard of, that file is converted automatically — every key, and every comment, which
becomes the `note` of the block it stood above. The toml is left on disk (deleting a committed
file is not telar's call) but **no longer read**: edit the store from then on. The conversion is
recorded, one way — deleting the repo's block later does not resurrect the stale toml, and a repo
in that state is told to run `telar init` again.

## Every key

Grouped the way `telar config` prints them. "Default" is what the built-in layer answers when no
layer names the key; note that `telar init` deliberately seeds some blocks differently (marked).

### The repo

| key | default | what it does |
|---|---|---|
| `repo` | — (required) | The GitHub `owner/name`. The one key validation refuses to run without. |
| `base` | `"main"` | The branch PRs merge into, and what task worktrees are cut from. |
| `ui` | `"sc"` | `"sc"` opens a tab per run in super.engineering; `"headless"` runs invisibly. `init` seeds `"headless"` when `sc` is not on the `PATH`. |
| `interval` | `"30s"` | How often the loop looks at what it already knows when nothing happened. A run ending, or GitHub moving, is looked at at once anyway; GitHub itself is sensed every 15s with one cheap call and read in full when that says something changed (at most every 30s), or every 60s regardless. `"0s"` is refused: it used to take the daemon down on its first tick. Written as a duration string (`30s`, `2m`), never nanoseconds. |
| `max_parallel` | `3` (seeded `1`) | Runs at a time. Every run is another API quota: start at 1 and raise it once a batch of parallel runs closes cleanly. Values below 1 are clamped to 1. |
| `max_in_flight` | `4` | Issues with an open PR. A cap on work in flight, not on labels — the `ready` queue can be any length. Zero is refused: it would silently stop the queue while every PR role kept working. |
| `count_main` | `false` | Whether an agent working in the *main* worktree takes one of `max_parallel`'s slots. Off because the main tree is where you work by hand — with `max_parallel = 1`, your own tab would stop the loop. Turn it on for a repo nobody touches by hand. |
| `note` | — | Why this repo is run the way it is. |

### Limits

| key | default | what it does |
|---|---|---|
| `ci_attempts` | `3` | Per branch: how many times `auto-fix-ci` may try. Shared with `resolve-conflicts` and `merge` — all three mean "this branch is stuck", and one cap is enough. |
| `review_rounds` | `3` | Per branch: how many `CHANGES` verdicts get addressed. Without a cap, reviewer and implementer ping-pong forever, two agent turns per bounce. |

Zero in either is refused: a branch would be out of attempts before its first try. A spent counter
is the one *silent* state the loop has — the PR just stops producing work and waits on the board;
`telar reset` is the way back (see [troubleshooting.md](troubleshooting.md)).

### CI

| key | default | what it does |
|---|---|---|
| `ci_cmd` | `""` | The gate: a script relative to the repo root, given the worktree path as its only argument, expected to publish `ci_context` as a commit status on the worktree's HEAD. Empty means telar has nothing to run — fine if an external check (e.g. a GitHub Actions job named exactly `ci_context`) publishes the status instead; otherwise no PR ever goes green. |
| `ci_context` | `"local CI"` | The commit status name that decides whether a PR is green. **The only signal the dispatcher trusts** — every other check on the PR is ignored on purpose (an Actions job that never starts for billing reasons reports `FAILURE` exactly like broken code). |
| `ci_exclusive` | `true` | The gate never runs in parallel with itself. Set `false` only if it genuinely can run twice at once — fixed ports or named volumes mean it cannot. |

### Labels

| key | default | what it does |
|---|---|---|
| `ready_label` | `"ready"` | The queue: issues wearing it may be implemented. |
| `request_label` | `"request"` | A human asked for this directly: it goes first in the queue. |

Configurable because they live in someone else's repository, which may already use its own
vocabulary — including another language. The complexity labels come from `levels` below;
`P0`/`P1`/`P2` are fixed.

### Verdict

| key | default | what it does |
|---|---|---|
| `verdict_prefix` | `"VERDICT:"` | The first line `cto-review` publishes. The contract between that prompt and the dispatcher — translate both ends together or neither. Empty is refused: it would make every comment's first line read as a verdict. |
| `approved` | `"APPROVED"` | The word that means "merge it". *Anything else* counts as changes requested — the fail-safe side: a mistyped verdict holds the PR instead of merging it. Uppercased on read. Empty is refused. |

### Roles

`roles` is a list; each entry:

| key | what it does |
|---|---|
| `name` | One of the roles the dispatcher knows (`telar help roles`). Unique — a duplicate is refused. A role missing from the list is never dispatched: that is how you turn one off. |
| `model` | The **fallback**, not a guarantee: what the role runs on when the work was never estimated. An issue carrying a complexity label runs the role on that level's pair instead — which is why `telar dry` prints the model each job would actually use, and `telar config` flags the levels that take a role to another provider. |
| `effort` | `low` \| `medium` \| `high` \| `xhigh` \| `max`. The docs mostly name the first three; the wider list is accepted deliberately. |
| `cadence` | `always` (default) \| `daily` \| `weekly`. Cadence roles come due once per period and their mark takes them out of the queue whether or not they published. |
| `scales` | Which half of the estimate the role is paid from: `"plan"` for the roles that decide, `"implement"` for the ones that execute, absent for the roles that hang off no issue. Remove it and the role always runs on its own `model`. |
| `note` | Why this role is set up the way it is. |

Defaults (also what `init` seeds): `auto-implement`, `resolve-conflicts` opus/medium implement;
`cto-review` opus/high plan; `address-review`, `auto-fix-ci` sonnet/medium implement;
`project-manager` opus/medium daily; `researcher` opus/high weekly; `triage` sonnet/high, never
dispatched by the loop.

Common mistake: reading a role's `model` as what it runs on. `plan_model` on the levels is, in
practice, `cto-review`'s model — it is the only role with `scales = "plan"` — so pointing the
levels at a cheap or routed model moves the one role that merges, while its own block still reads
`claude-opus-5`.

### Levels (the complexity scale)

`levels` is a list, cheapest first — **the position is the level**; there is no ordering key to
get wrong. Each entry:

| key | what it does |
|---|---|
| `label` | The GitHub label an issue carries (`cx/1-trivial` … `cx/7-epic` by default). Unique — a duplicate is refused, because a label nobody can tell apart silently sends every issue to the first one. |
| `what` | The definition every estimating agent reads. Substituted into the prompts as `$COMPLEXITY_LEVELS`, so the scale is configuration and never a copy inside a prompt: edit it here and every agent follows on its next turn. |
| `plan_model`, `plan_effort` | What the roles with `scales = "plan"` get on this level. |
| `model`, `effort` | What the roles with `scales = "implement"` get. |
| `note` | — |

An issue with no label from the scale is not blocked: the role falls back to its own `model`. An
empty `levels` list means every role always does.

### Providers

`providers` is the one list that usually belongs in `defaults`: somewhere other than Anthropic
that answers the Anthropic API, claiming every model whose name starts with its prefix. Each
entry:

| key | what it does |
|---|---|
| `prefix` | The model-name prefix this provider serves (`"deepseek-"`). Required and unique; the longest matching prefix wins. Keyed by model, not by role, because the model name is the only thing that survives into the transcript — it is how `telar usage` tells endpoints apart afterwards. |
| `enabled` | The switch. **Absent means on** — a provider nobody asked to disable is one somebody wrote down on purpose. Off, nothing routes there: every model it claims runs on the Anthropic equivalent its own `sc_alias` declares, so roles and levels keep naming the routed model and nothing has to be edited in either direction. The app flips this from Projects → Loop. |
| `base_url` | The endpoint. Must be an `http(s)://` URL. |
| `key_env` | The **name** of the variable holding the key — never the key itself. The key is read at launch: the environment first (a key exported into a shell is "this run, this key"), the macOS keychain second (the standing answer, written by the app under this same name). Required. |
| `context_tokens` | The model's real context window. Claude Code assumes 200k for models it does not ship with, so a million-token model gets auto-compacted at a fifth of its window — context thrown away and paid for twice. Zero leaves the assumption alone, which is right for a model whose real window nobody wrote down. Negative is refused. |
| `sc_alias` | `{"mine": "theirs"}` pairs: which Anthropic name to ask the app for under `ui = "sc"`, mapped back by the provider at the other end. Without it, the provider's models only run headless. |
| `note` | — |

Providers only route under `ui = "headless"` unless `sc_alias` covers the model; under `sc` the
key must be in the keychain — the app never sees the daemon's environment. The full story,
including how routing reaches an `sc` worktree, is in [providers.md](providers.md).

## Editing it

Three ways, all ending in the same file:

- **An editor on the JSON.** Saved, the change is adopted on the next tick — a broken save is
  reported and skipped, never fatal.
- **The app's settings window** (Settings → Projects). It saves only what the repo does not
  inherit and never deletes a note it did not carry. See [app.md](app.md).
- **`telar config`** — read-only, and the place to *verify*. It prints the config the **daemon is
  running by**, which is not always the file: a file that cannot be parsed leaves the loop on the
  last config that worked, and this command shows both the fault and the values still in force. It
  also prints what the file alone cannot show: for each provider, its switch and what each alias
  means right now; and under each role, a warning per level that would take it to another provider
  — the eight-places-one-intention problem made visible.

Dispatch rules themselves live in Go, not here: a mini rule language would be over-engineering.
What is configurable is the roles, the limits, the cadences, the labels, the scale, the providers
and the gate.
