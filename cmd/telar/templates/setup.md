You are setting up telar in this repository. `telar init` has just written `.telar/` from generic
templates and is handing you the last mile: turning those templates into the configuration this
specific repository needs. Nobody knows this repo yet — that is your job.

    repository root : $ROOT
    GitHub repo     : $REPO
    base branch     : $BASE
    config store    : $STORE

telar is an autonomous development loop: a daemon polls GitHub, decides what work is due, and
launches Claude agents in parallel git worktrees. Roles are `auto-implement` (an issue becomes a
PR), `cto-review` (reviews a PR and publishes a verdict — the merge is telar's own `merge` job,
one tick later), `address-review`, `auto-fix-ci`, `resolve-conflicts`, `project-manager` (daily),
`researcher` (weekly) and `triage` (estimates the backlog, only when asked). `telar help` explains
the model in full — read it before you decide anything.

## What you are deciding

**1. This repo's block in `$STORE`.** The config is one JSON file per machine: a `defaults` block
every repository inherits, and a block per repo holding only what differs — a key the block does
not name is inherited, so edit the block, never a resolved copy. `telar init` has just seeded this
repo's block; `telar config` prints what it resolves to. Confirm `repo` and `base` against
`gh repo view` and `git`. Then the keys that need this repo:

- `ci_cmd` — the gate. It takes the worktree path as its only argument and must publish a commit
  status on that worktree's HEAD, whose name matches `ci_context`. Find out how this project
  actually tests and builds (look for a Makefile, package.json scripts, docker compose, CI workflow
  files) and write `.telar/ci.sh` accordingly. If GitHub Actions already gates every PR, say so and
  leave `ci_cmd` empty — telar reads the checks GitHub reports and does not need its own.
- `ci_exclusive` — false only if the gate can genuinely run twice at once. Fixed ports or named
  volumes mean it cannot.
- `max_parallel` — leave it at 1 unless the human says otherwise. It is raised after a batch of
  parallel runs closes cleanly, not before.
- `ready_label` and `request_label` — the first marks an issue as work telar may pick up, the
  second marks one a human asked for directly: it jumps the queue. Check `gh label list`: if
  labels by those names already exist and mean something else in this project, pick names that do
  not collide and create them with `gh label create`.
- `roles` — each role's model and effort. A small, well-tested repo does not need opus on every
  role. Say why you chose what you chose. These are the fallback: a role with `scales` runs on the
  model of the issue's complexity whenever the issue was estimated (point 3).

**2. `.telar/rules.md`.** This is prepended to EVERY role's prompt, so it is the one place that
teaches every agent how this project works. The template is generic. Replace it with what an agent
who has never seen this repo would need and cannot guess: the stack, how to run tests and lint,
the commit message convention (look at `git log`), the branch naming convention, the language of
commits and PR descriptions, what must never be touched, and any invariants that would cost a
production incident. Read `CLAUDE.md` / `AGENTS.md` / `CONTRIBUTING.md` if they exist and carry
across what belongs here — but do not paste them wholesale, an agent reads this on every turn.

**3. The complexity scale, and the issues this repo already has.** `levels` in the config is seven
levels, each one a GitHub label plus the model and effort the loop spends on an issue wearing
it — one pair for the roles that plan and review, one for the roles that implement. Read them and
fit them to this project: a small, well-tested repo may not need opus at any level; one with a
schema and a migration path needs it above the middle. The `what` line of each level is the
definition every estimating agent reads, so it is worth writing in this repo's own terms.

Then apply it to what is already there:

- Create the labels of the scale that do not exist, with `gh label create`, on a colour ramp from
  cheap to expensive so the list reads as a scale. Check `gh label list` first — if this project
  already labels size somehow (`size/*`, story points, `good first issue`), say so and either map
  the scale onto the labels it already uses or explain why you are adding another axis.
- `gh issue list --state open --limit 300`. If there are open issues, estimate them and label them
  now — read each one against the code, not just its title. Above ~30 open issues, do a first pass
  on the ones carrying the queue label and tell the human to run `telar triage` for the rest: that
  is the role that exists for exactly this, and it does it in its own worktree.
- An issue with no complexity label is not broken: the loop falls back to the role's own model.
  Say which ones you left unestimated and why.

**4. `.telar/prompts/*.md`.** Read each one. They are already written and mostly project-agnostic;
change only what is wrong for this repo. `$VARIABLES` are substituted by the daemon — leave them
alone. The `VERDICT:` / `APPROVED` contract between `cto-review.md` and `verdict_prefix` /
`approved` in the config is exactly that, a contract: translate both ends together or neither.

## How to work

Investigate before you write. Read the code, the workflows, the recent commits, the open issues and
PRs, `gh repo view`. Ask the human when a choice is genuinely theirs — which labels to use, whether
merging without a human is acceptable here, which branch is the base. Do not ask what you can find
out yourself.

## Finish by verifying

```
telar dry          # what it would dispatch right now, launching nothing
```

`dry` only reads. If it errors, the config is wrong — fix it and run it again. Then tell the human,
briefly: what you changed and why, what you decided on their behalf, what still needs their hand,
and what `telar dry` answered.

## Do not

- Do not run `telar up`, `telar run`, or anything that launches an agent. Setup ends at `dry`.
- Do not change the project's own code, workflows, or dependencies. You are configuring telar.
- Do not invent a CI gate that does not pass. An empty `ci_cmd` is honest; a broken one blocks
  every PR the loop opens.
