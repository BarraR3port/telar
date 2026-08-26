# Roles and prompts

What the loop actually runs, in what order, and how to change what each agent is told.

A role is two things: an editable prompt in `.telar/prompts/<role>.md` (versioned with your
repository) and an entry in the machine's config (`~/.telar/config.json`) carrying its model,
effort, cadence and how it scales with an issue's estimated complexity. A role missing from the
config is never dispatched — **that is how you turn one off**; leave its prompt where it is. Two
of the jobs below (`ci` and `merge`) are not agents at all: telar does them itself.

> Related: [configuration](configuration.md) for the config keys ·
> [providers](providers.md) for what a role's model actually resolves to ·
> [getting started](getting-started.md) for the first run.

## The roles

**auto-implement** — dispatched for the `ready` issue at the head of the queue, when there is a
free in-flight slot. Opens `claude/issue-<n>` off the base, implements, pushes early and often,
gets the gate green, and opens a PR that closes the issue. An issue too big for one turn is split
into sub-issues rather than a giant PR, and the agent corrects the issue's complexity label when
the estimate turns out to be wrong. It must not change behaviour the issue did not ask for, weaken
a gate or a check to reach green, or touch unrelated files. Receives `$ISSUE`, `$TITLE`,
`$BRANCH`.

**ci** — not an agent. Runs the repo's `ci_cmd` against the PR's worktree and expects it to
publish a commit status named `ci_context` on that worktree's HEAD. With `ci_exclusive = true`
(the default) it never runs in parallel with itself — a compose file with fixed ports and volumes
cannot take two at once. A gate that exits 0 and publishes nothing is a failed run, not a green
PR: telar says so instead of asking for the gate again every tick.

**auto-fix-ci** — dispatched for a PR whose `ci_context` status is red, while attempts remain.
Reads the log of that PR's own `ci` run (`$CI_LOG`), reproduces, and fixes the root cause — never
adapting the test or relaxing the check to pass. Each attempt spends one of the branch's
`ci_attempts`; once spent, the PR stops producing work and stays visible on the board for a human.

**resolve-conflicts** — dispatched when GitHub reports the PR as `CONFLICTING` (`UNKNOWN` does not
count: mergeability is computed lazily, and reading the first "don't know yet" as a conflict sends
an agent off to resolve nothing). It runs before everything else on that branch, merges the base
in (merge, never rebase — the branch is published), resolves each file by hand, and never uses
`--ours`/`--theirs` over a whole file. It shares auto-fix-ci's attempt counter on purpose: both
mean "this branch is stuck", and one cap is enough. Receives `$PR`, `$BRANCH`.

**cto-review** — dispatched for a green PR with no current verdict, or whose verdict is older than
the last push. It reviews what the gates cannot see — correctness, security, data, design, scope —
and publishes a comment whose first line is `VERDICT: APPROVED` or `VERDICT: CHANGES`. That is the
whole job: **it does not merge**. `CHANGES` is expensive — it holds the PR and spends one of the
branch's `review_rounds` — so it is reserved for what you would revert in production; everything
else is approved with notes underneath. Branches starting with `release-please` arrive with
`$PROTECTED=true`: reviewed, never merged — the one place a human still decides. Receives `$PR`,
`$BRANCH`, `$PROTECTED`.

**merge** — not an agent. Squash-merges an approved, green, unprotected PR through the API and
deletes its branch on the remote, on the tick after the verdict. It used to be the reviewing
agent's last step, so a PR landed only if that turn survived long enough to type the command — and
the recovery for one that did not was another full review, which is how a PR once got approved at
14:55 and talked back down to `CHANGES` by 15:12. There is no judgement left in a merge, so telar
makes the call itself. It is capped by the same attempt counter as conflicts and red CI — a merge
GitHub will never allow must stop being asked for — and a PR telar has landed is remembered until
GitHub stops listing it open, which it does for several seconds after a squash merge.

**address-review** — dispatched when the newest verdict is `CHANGES` and there has been no push
since it, while rounds remain. It addresses the **most recent** objection, not one already
superseded by a later push, applying each point or pushing back with evidence — never staying
silent. Each round spends one of `review_rounds`. Receives `$PR`, `$BRANCH`.

**project-manager** — daily cadence. The director: closes issues a merged PR already resolved,
files what is missing, estimates what it creates, and labels `ready` everything that is unblocked
and has acceptance criteria a command can check. It writes to GitHub and never commits; it still
gets a dated worktree of its own (`claude/pm-<day>`), because a role with no branch would resolve
to *your* working tree.

**researcher** — weekly cadence, and last in the queue: looking outward is never more urgent than
closing what is open. The only role that uses the web. It commits its record under
`docs/research/`, opens the PR carrying it, and files at most three `proposal` issues — never
`ready`: proposals are approved by a human. Receives `$BRANCH` (`claude/research-<week>`).

**triage** — never dispatched; you ask for it with `telar triage` (add `--missing` to touch only
unlabelled issues). It reads each open issue against the code and leaves exactly one complexity
label. The dispatcher never asks for it on purpose: what it reads is a backlog a human just wrote.
Receives `$SCOPE` (`all` | `missing`).

## The dispatch order

Finish what was started before starting anything new. On every tick the dispatcher returns, in
priority order, every job that is due:

1. PR that conflicts with the base, attempts < limit → `resolve-conflicts`
2. PR with `VERDICT: CHANGES` and no later push, rounds < limit → `address-review`
3. PR with a red CI and attempts < limit → `auto-fix-ci`
4. PR with no commit status for the configured context → `ci`
5. Green PR with no current verdict → `cto-review`
6. Green PR approved, not protected, attempts < limit → `merge`
7. `ready` issue with no branch+PR, if in flight < `max_in_flight` → `auto-implement`
8. The manager has not run today → `project-manager`
9. The researcher has not run this week → `researcher`

The order is the priority, and each rule is a lesson somebody paid for once:

- **Conflicts come first** because a conflicting PR is dead until somebody rebuilds it: the CI can
  be green and the reviewer can approve, and the merge still fails — reviewing it first spends a
  full review on a diff that cannot land. Once the attempts are spent, the PR stops there rather
  than falling through to a review that ends at a merge GitHub is going to refuse.
- **Only your own commit status counts.** GitHub Actions checks are ignored unless their name
  matches `ci_context`: when Actions cannot start a job for billing reasons it reports `FAILURE`
  exactly as if the code were broken, and that once sent auto-fix-ci off to fix healthy code,
  burning an attempt. The authority is the gate that actually ran.
- **Review rounds are capped** because a disagreement between the reviewer and whoever addresses
  it bounces forever otherwise, two agent turns per bounce (measured: six `CHANGES` in a row).
  Spent rounds stop the ping-pong, not the review of *new* work: a green PR whose commits the last
  verdict never saw is still reviewed, which is what keeps a finished PR from dying in "given up"
  with its objections already addressed.
- **The cap is on work in flight, not on labels.** `ready` is the queue and can hold any number of
  issues; every PR that comes from an issue takes a slot until it merges. PRs that do not come
  from an issue — the researcher's branch, release-please's — take no slot.
- **Queue order** is the `request` label first (a human asked), then `P0`/`P1`/`P2`, then the
  oldest issue. Complexity never touches the order: how big something is says nothing about how
  urgent it is.
- **Exclusion is per branch.** Two runs never share a branch, and roles with no branch are
  excluded against themselves. That is what allows N runs at a time.
- **A failed job is not due again on the next tick.** Whatever broke it is usually still broken a
  second later, so the wait doubles with each failure up to half an hour. `telar dry` says how
  much cooldown is left; `telar run` ignores it — asking by hand is asking for now.

## Cadence marks, and "did it leave work behind"

When a turn ends, telar does not take the agent's word for it. It re-reads GitHub and asks the
dispatcher again: **if it still wants the same job, the turn died without publishing anything**,
and the run is marked failed instead of declaring victory. The tab of a failed run is kept open —
it is the only place left to see where the agent stopped. When GitHub itself cannot be read, the
verification is *unverifiable*, which is neither success nor failure: the job simply goes back
through the dispatcher when it is next due.

The cadence roles skip this verification, and that is deliberate: their mark takes them out of the
queue whether or not they published anything.

- **project-manager** (daily): the mark is written even if the turn published nothing — it is what
  keeps the role out of the queue until tomorrow.
- **researcher** (weekly): a mark written by a dead turn costs the whole week, so it is written
  only if the run left its branch on the remote — the only proof it saved what it found.

Marks live in `state.json` and survive restarts. `telar reset cadence [role]` clears one so the
role comes due again.

## Complexity: what a turn costs

Every issue can carry one label from a seven-level scale, and that label picks the model — twice:
one pair for the roles that decide, one for the roles that execute. The defaults:

| label | what it means |
|---|---|
| `cx/1-trivial` | a typo, a translation, a constant, a type annotation |
| `cx/2-tiny` | one obvious bug in one file, expected behaviour already written down |
| `cx/3-small` | a contained change plus its test, on a pattern the repo already has |
| `cx/4-medium` | several files inside one layer, or edge cases worth thinking through |
| `cx/5-large` | a feature across layers, or a change to a contract others depend on |
| `cx/6-xlarge` | a design decision with no precedent: a migration, a new integration |
| `cx/7-epic` | does not fit in one turn: split into sub-issues before writing anything |

Each level carries `plan_model`/`plan_effort` (for roles with `scales = "plan"` — cto-review) and
`model`/`effort` (for `scales = "implement"` — auto-implement, address-review, auto-fix-ci,
resolve-conflicts). project-manager, researcher and triage hang off no issue and always run on
their own model. A role's own `model` is only the fallback for work nobody estimated.

**The estimate reaches a PR through the branch, not through the PR's labels.** The label lives on
the issue; the dispatcher maps `claude/issue-<n>` back to issue `n` and carries the label into
*every* job on that branch — the review, the CI fixes, the conflict resolution — as
`$COMPLEXITY`. Asking GitHub for the PR's labels would be the obvious way and is the one that
breaks: that query already sits against GitHub's GraphQL node limit. It also means a PR whose
issue was closed or unqueued quietly falls back to the role's own model — the behaviour telar had
before complexity existed.

The estimate is written by whoever is closest to the issue: the `telar init` setup session labels
the backlog you already had, `telar triage` does the whole open backlog on demand,
project-manager estimates everything it creates or marks `ready`, and auto-implement corrects the
label when the issue turns out to be a different size than it read.

`telar dry` prints the model each job would actually run on after all of this (and after provider
resolution — see [providers](providers.md)). To force a size for a single run without touching the
issue:

```bash
telar run cto-review PR=42 BRANCH=claude/issue-42 COMPLEXITY=cx/6-xlarge
```

## The prompts

```
<repo>/.telar/
  rules.md        prepended to EVERY prompt
  prompts/*.md    one file per role, meant to be edited
```

`rules.md` carries what belongs to this setup and is not in the repo's own instruction files: the
target branch is told, not inferred; the gate and where its log lands; that an unpushed turn is a
lost turn; how subagents may be used (synchronously, never in the background); that the repo's own
`.claude/` standards win over machine-wide plugins.

`templates/setup.md` is not a role's prompt: it is the session `telar init` opens after writing
the templates, whose job is to fit them to *this* repository — confirm `repo` and `base`, write
the CI gate, adapt `rules.md`, create the scale's labels, and estimate the existing backlog. It
ends at `telar dry` and is forbidden from launching anything. `telar init --no-setup` writes the
files and skips the session.

### Variables

Substituted before launch; anything without a value is left untouched, so an unknown `$THING`
never breaks a prompt.

| variable | when |
|---|---|
| `$REPO` `$BASE` `$CI_CMD` `$CI_LOG` | always |
| `$COMPLEXITY_LEVELS` | always — the scale, rendered from the config |
| `$COMPLEXITY` | every job on an issue's branch; `none yet` when nobody estimated it |
| `$ISSUE` `$TITLE` `$BRANCH` | auto-implement |
| `$PR` `$BRANCH` | auto-fix-ci, address-review, resolve-conflicts |
| `$PR` `$BRANCH` `$PROTECTED` | cto-review |
| `$BRANCH` | researcher |
| `$SCOPE` | triage (`all` \| `missing`) |

### Editing them safely

- **`telar init` is idempotent.** A file that exists and was edited is never overwritten — the new
  template lands beside it as `.new`, and telar says so. Losing your edits would be the worst
  possible outcome.
- **Turning a role off is a config change, not a file deletion.** Remove the role from the
  config's `roles` list and it is never dispatched again; delete its prompt instead and the role
  stays in the queue but every launch fails. Keep the prompt.
- **Keep the `VERDICT:` line.** The first line cto-review publishes is a contract between its
  prompt and the dispatcher: `verdict_prefix` and `approved` in the config are the two ends of it.
  Anything that is not the configured approved word counts as a request for changes — the
  fail-safe side, so a mistyped verdict holds a PR instead of merging it. Without the line
  entirely, the dispatcher calls the review again from scratch, forever. Translate or rename both
  ends together, or neither.
- **The scale is configuration, never a copy in a prompt.** Prompts that estimate read it as
  `$COMPLEXITY_LEVELS`; edit the levels in the config and every agent reads the new scale on its
  next turn.
- **`ci_cmd` is the gate everything else trusts.** It is relative to the repo root, receives the
  worktree path as its only argument, and must publish the `ci_context` status on the worktree's
  HEAD — after pushing, because GitHub rejects a status on a SHA the remote has not seen. Only
  that context (or a check by that name) decides whether a PR is green; a gate that publishes
  nothing leaves every PR forever short of review.

---

See also: [providers](providers.md) · [the app](app.md) · [getting started](getting-started.md) ·
[configuration](configuration.md) · [troubleshooting](troubleshooting.md) · [README](../README.md)
