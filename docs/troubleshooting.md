# Troubleshooting

Organised by symptom: what you see, what it means, what to do. The general instruments first —
most entries below end at one of them.

```bash
telar status                     # the board: version, runs, PRs, queue, spent limits
telar dry                        # what the dispatcher wants right now, and on which model
telar config                     # the config the DAEMON is running by, not always the file
telar logs <id> [-f]             # one run's raw output, read straight off disk
telar in <id> [--follow]         # one run's detail: phases, subagents, last log lines
tail -f ~/.telar/<repo>-<hash>/daemon.log    # the daemon's own log; `telar up` prints the path
```

`telar logs` and the history work with the daemon stopped — which is exactly when you need them.
Run logs live at `~/.telar/<repo>-<hash>/runs/<id>/output.log`; the daemon's at
`~/.telar/<repo>-<hash>/daemon.log`.

---

## A PR stopped producing work, and nothing says why

**What you see.** The daemon is up, the board moves for everything else, but one PR just sits
there — red CI nobody fixes, a `CHANGES` verdict nobody addresses, an approved PR nobody merges.

**What it means.** A limit ran out. `ci_attempts` caps `auto-fix-ci`, `resolve-conflicts` and
`merge` on a branch (all three mean "this branch is stuck"); `review_rounds` caps
`address-review`. A spent counter is deliberate — without it a broken branch loops forever, two
agent turns per bounce — but it is the loop's one *quiet* state: the PR simply stops and waits for
a human.

**What to do.** The board says so, at the bottom: the `CI fix attempts spent` and
`review rounds spent` sections mark exhausted branches with `spent: waiting for a human`. Fix
whatever actually stuck the branch, then give the counter back:

```bash
telar reset attempts claude/issue-184     # or: rounds
telar reset attempts                      # with no key: all of them
```

`telar reset cadence [role]` is the same gesture for a cadence role's daily/weekly mark. The
counters live in `state.json` and survive restarts on purpose — a restart must not hand fresh
attempts to a PR that already spent them.

---

## The board reports a version older than the binary

**What you see.** You just installed a new build; `telar version` prints it; `telar status` still
shows the previous one.

**What it means.** A running daemon answers from the process it was started with, not from the
file on disk. This is exactly why the board prints the version. `install.sh` names the daemons
left on old builds when it finishes.

**What to do.** `telar restart` in that repository. Runs in flight are picked back up — the
record in `runs/<id>/run.json` is what lets a restarted daemon adopt turns still working.

---

## A macOS keychain dialog appears

**What you see.** macOS asks whether `telar` (or `security`) may read an item under
`dev.telar.provider`.

**What it means.** The first turn on a routed model after the app stored the provider's key: the
`telar` binary is not yet on the keychain item's access list, so macOS asks. On a daemon in the
background nobody sees the dialog, which is why the keychain read has a five-second deadline — the
launch fails with the variable's name in the error instead of blocking until someone notices.

**What to do.** Click **Always Allow** — that is what stops it happening twice. A *reinstalled*
binary is a new signature and can ask again; the way out that needs no dialog is the environment:
export the key (its `key_env` name, e.g. `DEEPSEEK_API_KEY`) in the shell that runs `telar up` —
the environment is checked before the keychain, precisely so a shell can override the stored key.

---

## A routed role refuses to launch

**What you see.** A run fails immediately, with one of:

- *"…its key can only come from the keychain — the app launches the agent and never sees this
  daemon's environment"* (under `ui = "sc"`)
- *"…provider … has no `sc_alias` for it — the app can only launch models from its own
  catalogue"* (under `ui = "sc"`)
- *"…no key was found: $VAR is empty and the keychain has nothing under …"* (headless)

**What it means.** All three are by design, and all three fail **at the launch**, not when the
config was parsed: a daemon started before its secrets were exported is not a broken config, and
refusing to adopt one would stop the whole loop over a single role's endpoint. What telar must not
do is launch anyway — an unauthenticated turn comes back as an opaque failure hours later.

Under `ui = "sc"` the app launches the agent, so it never sees the daemon's environment: the key
*must* be in the keychain (telar writes the routing into the worktree's
`.claude/settings.local.json`, with a command that reads the keychain — the key itself never lands
on disk), and the model must have an `sc_alias`, because the app only accepts models from its own
catalogue.

**What to do.** For the key: set it in the app (Settings → General → Provider keys), or — headless
only — export `key_env`'s variable where the daemon runs (`telar up` inherits your shell). For the
alias: add the `mine=theirs` pair to the provider's `sc_alias`, or run the repo with
`ui = "headless"`. [providers.md](providers.md) has the full picture.

---

## "the config cannot be run" on the board

**What you see.** `telar status` opens with
`⚠️  the config cannot be run: … still looping on the last config that worked`.

**What it means.** `~/.telar/config.json` changed into something that does not parse or does not
validate — half a line typed into an editor, a zero where a limit must be positive. That is never
grounds for taking a daemon down: the loop carries on with the last config that worked and reports
the fault instead.

**What to do.** `telar config` prints both halves — the error, and the values still in force.
Fix the file; adoption is automatic on the next tick, nothing to restart. Putting the file back
exactly as it was also clears the fault.

---

## "names keys this telar does not know" after hand-editing

**What you see.** On stderr:
`note: the defaults block in ~/.telar/config.json names keys this telar does not know: max_paralell. They change nothing — misspelled, or written by a newer telar`.

**What it means.** JSON's decoder ignores unknown keys, so a typo would silently leave the
default in place; refusing is not an option either, because a block has to stay readable by a
telar older than the keys in it. So unknown keys are named and the config is adopted without
them.

**What to do.** If it is a typo, fix the spelling ([configuration.md](configuration.md) lists
every key). If the key was written by a newer telar — the app, another machine's binary — leave
it: it rides through saves untouched.

---

## `telar init` says it left `~/.claude/settings.json` alone

**What you see.**
`⚠️  left ~/.claude/settings.json alone: …  Nothing was installed. Merge this into its hooks by hand…`
followed by a JSON block.

**What it means.** The settings file is where your own hooks live, and telar will not rewrite a
file it cannot read (invalid JSON) or a `hooks` shape it does not understand. But a missing hook
is the worst failure this install can have, because it is silent: the `Stop` hook is the *only*
end-of-turn signal telar trusts, and without it every run sits out its full 90-minute wait on an
agent that already finished — and telar never hears a turn park on you or fan out into subagents.

**What to do.** Paste the printed block into the `hooks` object of `~/.claude/settings.json` by
hand (fixing whatever made the file unreadable first). Sessions already open pick new hooks up
when they restart. Re-running `telar init` later is safe: it merges per event and adds only what
is missing.

---

## CI went green but nothing was dispatched for up to a minute

**What you see.** Your gate (or an external check) published a green status, and the review it
unblocks starts noticeably later — up to `pollEvery` (60 seconds, or `interval` if larger).

**What it means.** Expected. telar checks GitHub every 15 seconds with one cheap call
(`updated_at` on the repo) and only pays for the full read when that says something moved — but a
commit status is written to the *commit*, never to the pull request, so it does not move
`updated_at` and the cheap read cannot see it. That is why the full read still happens on a
ceiling regardless: a status that went green with nothing else happening is caught within a
minute, never missed. Work telar did itself — its own gate run ending, a merge landing — is
noticed immediately; only changes made *outside* the loop wait on the clock.

**What to do.** Nothing, usually. `telar refresh` drops the cached read so the next question goes
to the network now.

---

## Runs die immediately under `ui = "sc"`

**What you see.** Runs fail within seconds of dispatch, over and over, with errors like:

- *"the agent in `<worktree>` is NOT working: it is waiting for your answer"* — a previous turn
  parked on a question. Open its tab and reply; telar never stacks a second agent onto a worktree
  whose agent is waiting on you.
- *"`<worktree>` already has N agent(s) working: not stacking another on top"* — the branch is
  held by a session telar does not own (often yours, or one orphaned by a restart). Finish or stop
  it; `telar prune` clears worktrees with no task.
- *"`<id>` did not start within 2 min"* — the app models a pending permission prompt as a state.
  Open the tab and approve it.
- *"`<id>` disappeared: the app no longer knows that agent"* — usually the worktree's workspace
  was closed; the turn dies with it.
- *"sc has no agent orchestration … falling back to headless"* — not a failure: with the app's
  Settings → Experimental → Agent orchestration off, the work still happens, without a tab.
- *"`<role>` resolved to the primary worktree … aborting before the agent runs there"* — the job
  is missing a branch; no role is ever run in your own working tree.

**What it means.** The preconditions of a launch, checked before an agent is allowed to cost
anything — a launch that dies here refunds the attempt it reserved. A job that fails is not due
again on the next tick: the wait doubles per consecutive failure, from 1 minute up to 30, because
whatever broke it is usually still broken a second later.

**What to do.** `telar dry` shows the held-back jobs and how much cooldown is left
(`held back for … after a failed run`). `telar run <role> …` ignores the cooldown — asking by
hand is asking for now. Restarting the daemon also clears cooldowns: the memory is deliberately
not persisted, because a restart is a human saying "try again now". The failure itself is in
`telar logs <id>` and, for launch-phase deaths, in `telar in <id>` and the daemon log at
`~/.telar/<repo>-<hash>/daemon.log`.

---

Still stuck? `telar help dispatch` explains why each rule behaves the way it does — most
surprises are one of its lessons. For the config's own semantics, see
[configuration.md](configuration.md); for the first-run path, [getting-started.md](getting-started.md).
