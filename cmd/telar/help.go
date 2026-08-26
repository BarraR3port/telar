package main

import (
	"fmt"
	"sort"
	"strings"
)

const generalHelp = `telar — an autonomous development loop, one per repository.

WHAT IT DOES
  A daemon per repo polls GitHub once a minute, decides what work is due, and launches one
  Claude agent per job, in parallel, each in its own git worktree. GitHub stays the source of
  truth: issues, labels, PRs and comments. telar invents no task database — it only dispatches
  and remembers limits.

A RUN
  One job in flight: a role on a branch. Its cycle is resolve the worktree → sync the branch →
  launch the agent → wait for its turn to close → verify it left work behind → close the tab.
  Verifying means asking the dispatcher again: if it still wants the same thing, the turn died
  without publishing anything and the run is marked failed instead of declaring victory. The tab
  of a failed run is NOT closed: it is the only place left to see where it stopped.

  Two runs never share a branch — exclusion is per branch, not a global lock. That is what allows
  N at a time; ` + "`max_parallel`" + ` is the valve, and every run is another API quota.

THE ROLES
  auto-implement    implements a ` + "`ready`" + ` issue: branch, commits, CI, PR
  ci                runs the repo's gate and publishes its commit status. Not an agent
  auto-fix-ci       fixes a PR whose CI is red
  resolve-conflicts merges the base into a PR that conflicts with it
  cto-review        reviews a green PR and publishes a verdict
  merge             squash-merges an approved PR and deletes its branch. Not an agent
  address-review    addresses the objections of a CHANGES verdict
  project-manager   the director: catalogues, prioritises, labels. Daily cadence
  researcher        looks outward and proposes. Weekly cadence
  triage            estimates the backlog's complexity. Never dispatched: ` + "`telar triage`" + `

  Each has an editable prompt in ` + "`.telar/prompts/<role>.md`" + `, and its model, effort and
  cadence in the machine's config. A role missing from it is never dispatched: that is how you
  turn one off.

WHAT A TURN COSTS
  An issue carries its estimated size as a label —` + "`cx/1-trivial`" + ` … ` + "`cx/7-epic`" + `— and
  that label picks the model: one pair for the roles that plan and review, another for the ones
  that implement. A typo is not worth opus twice, and a migration is not worth sonnet once. The
  scale lives under ` + "`levels`" + ` in ` + "`~/.telar/config.json`" + `; ` + "`telar help complexity`" + ` explains it.

  A model can be served by somewhere other than Anthropic. A ` + "`providers`" + ` entry claims every
  model whose name starts with its prefix and gives the endpoint and the name its key is stored
  under — the environment first, this Mac's keychain second, which is what the app writes from
  Settings → General. Pointing a role or a level at one of those models is the whole change. telar
  still launches ` + "`claude`" + `, so the hooks, the log and ` + "`telar usage`" + ` are unaffected — and since the
  model name is what the transcript records, usage separates the endpoints on its own.

  Both UIs work, by different routes. Headless gets the endpoint in the turn's environment. Under
  ` + "`sc`" + ` the app launches the agent and never sees that environment, so telar writes the routing into
  the run's worktree instead and asks the app for the model under an Anthropic name the provider
  maps back — which is what a provider's ` + "`sc_alias`" + ` is for. That path reads the key
  from the keychain only, since the app cannot see the daemon's environment either.

  ` + "`\"enabled\": false`" + ` turns a provider off without unpicking anything: its models run on the Anthropic
  equivalent its own ` + "`sc_alias`" + ` declares, so the roles and the levels go on naming them. The app's
  settings window is a switch on it (Projects → Providers).

DISPATCH ORDER
  Finish what was started before starting anything new:

  1. PR that conflicts with the base, attempts < limit            → resolve-conflicts
  2. PR with ` + "`VERDICT: CHANGES`" + ` and no later push, rounds < limit   → address-review
  3. PR with a red CI and attempts < limit                        → auto-fix-ci
  4. PR with no commit status for the configured context          → ci
  5. Green PR with no current verdict                             → cto-review
  6. Green PR approved, not protected, attempts < limit           → merge
  7. ` + "`ready`" + ` issue with no branch+PR, if in flight < max_in_flight  → auto-implement
  8. The manager has not run today                                → project-manager
  9. The researcher has not run this week                         → researcher

  ` + "`telar help dispatch`" + ` explains the reasoning behind each rule.

THE LABELS
  ready       the auto-implement queue. NOT a cap: any number of issues can carry it; what limits
              is ` + "`max_in_flight`" + `, which counts WORK in flight (issues with an open PR)
  request     a human asked for this directly: it goes first in the queue
  P0 P1 P2    priority. On a tie, the oldest issue wins
  cx/1…cx/7   estimated complexity: how much model the loop spends on that issue. It changes
              nothing about the ORDER — that is the priority labels' job
  Both label names are configurable (` + "`ready_label`" + `, ` + "`request_label`" + `); the rest (blocked,
  needs-spec, proposal) are used by the prompts, not by the dispatcher.

WHERE THINGS LIVE
  <repo>/.telar/           versioned with the project
    rules.md               the preamble shared by every prompt
    prompts/*.md           the prompts, meant to be edited
  ~/.telar/config.json     the config: every repo on this machine, and what they share
  ~/.telar/<slug>-<hash>/  the runtime, OUTSIDE the repo on purpose
    daemon.pid  sock  state.json  runs/<id>/output.log  runs/<id>/run.json

  ` + "`state.json`" + ` holds the per-branch attempt and round counters, the cadence marks and the
  run history. It is restored on startup: a restart does not hand fresh limits to a PR that
  already spent them. Each recorded run carries what it ran on —model and effort, after the
  complexity scaling— and every subagent it spawned, so a turn that finished last night can still
  say what it cost. ` + "`telar in <id>`" + ` prints them.

  ` + "`runs/<id>/run.json`" + ` exists only while that run's agent is working, and carries the app's
  own id for its session. It is how ` + "`telar restart`" + ` picks the turns back up instead of
  losing them: the agents keep working either way, and without it telar could no longer say which
  run each one was — they showed up as somebody else's branches, holding their slots.

COMMANDS
  telar init [--no-setup]    write .telar/ into the current repo (config + editable prompts) and
                             install the hooks, then open a Claude session that fits the templates
                             to this repo. --no-setup writes the files and stops there
  telar up [--launchd]       start the daemon (and schedule it at login)
  telar down · telar restart
  telar pause · telar resume stop dispatching without stopping the daemon. The runs in flight
                             finish, ` + "`telar run`" + ` still works, and the pause survives a restart

  telar ls [--all]           live runs. --all lists every project
  telar status [-w]          the board: queue, PRs with their CI and verdict, in flight, limits
                             -w redraws it every second until you interrupt it
  telar history [-n N]       the runs that already closed, newest first: what they took and how
                             they ended. Survives restarts — it is read from state.json
  telar usage [<project>] [-w]
                             what the agents on this machine are spending, read from Claude Code's
                             own transcripts: the loop's, yours in this repo, and everything else.
                             Most of it is context re-read, not text written. With a project named
                             —one of the ones it lists— every figure is cut to that repository,
                             worktrees included
  telar in <id> [--follow]   detailed view of a run. Leaving does NOT kill it
  telar logs <id> [-f]       the raw output
  telar kill <id>            end a run and free its branch
  telar snapshot             the whole board as JSON, for something that draws its own
  telar events               one JSON line per change, on a connection that stays open
  telar config               the config the DAEMON is running by, which is not always the file

  telar dry                  what it would dispatch right now, without launching anything
  telar run <role> [K=V...]  force a role. With no daemon, runs in the foreground
  telar triage [--missing]   estimate the open issues and label their complexity, re-estimating
                             the ones already labelled. --missing only touches the unlabelled ones
  telar prune                remove worktrees with no task
  telar refresh              drop the cached read of GitHub: the next question goes to the network
  telar reset attempts|rounds|cadence [key]
                             give a branch its CI attempts or review rounds back, or clear a role's
                             cadence mark so it comes due again. With no key, all of them
  telar import K=V...        seed counters and cadence marks from a previous loop
  telar version              the build. The board prints it too: a daemon up for days is not
                             necessarily the binary you just rebuilt

  telar hook                 not for you: the Claude Code hooks init installs call this to say a
                             turn started, parked on you, ended, or spawned a subagent

  telar help roles|dispatch|complexity|config|prompts|sc

CAREFUL
  cto-review approves and the ` + "`merge`" + ` job merges what it approved, one tick later — so
  ` + "`telar run cto-review`" + ` sets a real merge in motion. To try things out start with
  ` + "`telar run project-manager`" + `, which comments and labels but never merges.
`

var topics = map[string]string{
	"roles": `telar help roles

One prompt per role, plus the mechanical job that glues them together.

auto-implement · writes · task worktree
  Takes the issue at the head of the queue, opens ` + "`claude/issue-<n>`" + `, implements it, gets
  the CI green and opens the PR. If the issue is bigger than one turn, it splits it into
  sub-issues instead of producing a giant PR. Receives $ISSUE, $TITLE and $BRANCH.

ci · not an agent · task worktree
  Runs ` + "`ci_cmd`" + ` against the PR's worktree and publishes the ` + "`ci_context`" + ` commit
  status. With ` + "`\"ci_exclusive\": true`" + ` it never runs in parallel with itself: a compose file
  with fixed ports and volumes cannot take two at once.

auto-fix-ci · writes · task worktree
  Diagnoses the red CI from its log ($CI_LOG) and fixes the root cause. Each attempt spends one of
  ` + "`ci_attempts`" + `; once spent, the PR stops producing work and stays visible.

resolve-conflicts · writes · task worktree
  Merges the base into a PR GitHub reports as CONFLICTING, and resolves what comes out. It comes
  before everything else on that branch: a conflicting PR can have a green CI and an approval and
  still refuse to merge, so reviewing it first spends a full review on a diff that cannot land. It
  shares auto-fix-ci's attempt counter — both mean "this branch is stuck", and one cap is enough.
  Receives $PR and $BRANCH.

cto-review · writes · task worktree
  Reviews what the gates cannot see: correctness, security, data, design and scope. Publishes a
  first line ` + "`VERDICT: APPROVED`" + ` or ` + "`VERDICT: CHANGES`" + ` and stops there — the merge is
  telar's. Branches starting with ` + "`release-please`" + ` arrive with $PROTECTED=true: they are
  reviewed but never merged, the one place where a human still decides.

  CHANGES is expensive: it holds the PR and spends one of the branch's review rounds. It is for
  what would make you revert this in production — correctness, security, data, scope. Anything
  else is approved with the notes written underneath, because a round spent on a nitpick is a
  round the next real objection will not have.

merge · not an agent
  Squash-merges an approved PR and deletes its branch on the remote. telar calls the API itself:
  there is no judgement left in a merge, and the reviewing agent used to carry it as a last step
  that only ran if that turn survived long enough to type it. Shares the attempt counter with
  resolve-conflicts and auto-fix-ci: a merge GitHub refuses stops being asked for.

address-review · writes · task worktree
  Addresses the MOST RECENT objection, not one already superseded by a later push. Each round
  spends one of ` + "`review_rounds`" + `.

project-manager · writes to GitHub · task worktree
  Closes what is done, files what is missing, labels ` + "`ready`" + ` whatever is unblocked. It only
  reads code, but it gets a worktree of its own like everyone else: your tree is yours.

researcher · writes · task worktree
  The only role that looks outward. Saves its findings in the repo and proposes at most three
  ` + "`proposal`" + ` issues — never ` + "`ready`" + `: those are approved by a human. Its weekly mark is
  written only if it pushed its branch, the only proof it saved what it found.

triage · writes to GitHub · task worktree · never dispatched
  Reads the open issues, sizes each one against the code and leaves the estimate as a ` + "`cx/…`" + `
  label. It is the only role the dispatcher never asks for: what it reads is a backlog somebody
  just wrote, so you ask for it with ` + "`telar triage`" + `. Receives $SCOPE (all | missing).
  The manager estimates what it creates as it goes; this is for the backlog that came from before.

The ` + "`VERDICT:`" + ` first line is the contract between cto-review's prompt and the dispatcher.
Edit the prompt freely, but keep that line: without it the dispatcher calls the review again from
scratch, forever.
`,

	"dispatch": `telar help dispatch

The order is the priority, and every rule is a lesson somebody already paid for.

A conflicting PR is dead until somebody rebuilds it.
  So it goes before everything else on its branch. The CI can be green and the reviewer can
  approve, and the merge still fails — there is no point reviewing a diff that cannot land. Once
  the attempts are spent the PR stops there rather than falling through to a review that would end
  at a merge GitHub is going to refuse. Only CONFLICTING counts: GitHub computes mergeability
  lazily and answers UNKNOWN the first time it is asked, and reading that as a conflict sends an
  agent off to resolve nothing.

Only our own commit status counts; GitHub Actions checks are ignored.
  When Actions cannot start a job for billing reasons it marks it FAILURE exactly as if the code
  were broken, and that sent auto-fix-ci off to fix healthy code, burning one of its attempts. The
  authority is the gate that actually ran: ` + "`ci_context`" + `.

A limit on review rounds.
  Without it, a disagreement between the reviewer and whoever addresses it bounces forever, two
  agent turns per bounce. Measured on a real PR: six CHANGES in a row, no approval. Once the
  rounds are spent the PR stops producing work entirely —no more objections addressed, no more
  reviews— and stays visible in ` + "`telar status`" + ` waiting for a human.

A push after the verdict already addressed it.
  address-review is not dispatched again over an objection somebody already answered with code.

The cap is on work IN FLIGHT, not on labels.
  ` + "`ready`" + ` is the queue and can hold any number of issues. Every PR that comes from an issue
  takes a slot until it merges; when one frees up, the next in the queue enters on its own.

PRs that do not come from an issue take no slot.
  The researcher's branch and release-please's.

release-please is reviewed but not merged.
  The one place where a human still decides. Left alone — and left alone once approved, too, which
  is the one exception to the rule below.

An approved PR is merged by telar, not by the agent that approved it.
  A merge has no judgement left in it, and it used to be the reviewing agent's last step — so a PR
  landed only if that turn survived long enough to type the command, and the recovery for one that
  did not was another full review. #257 was approved at 14:55, re-reviewed twice while it sat open,
  and talked back down to CHANGES by 15:12. Now the verdict is the agent's whole job and the merge
  is a job of its own, dispatched on the next tick. Capped by the same counter as conflicts and a
  red CI: all three mean the branch is stuck, and a merge GitHub will never allow has to stop asking.
  A PR telar has landed is remembered until GitHub stops listing it open, which it does for several
  seconds after a squash merge: without that the loop kept asking to merge what it had just merged.

Exclusion is per branch.
  Two runs never share a branch, and roles with no branch (the manager) are excluded against
  themselves. That is what replaces the global lock of a one-job-at-a-time loop.

A job that fails is not due again on the next tick.
  Whatever broke it is usually still broken a second later, and a job that is due every second is a
  run that fails every thirty. Measured: six for a ` + "`ci`" + ` with no gate to run, nine for a worktree
  whose tab was still open — all night, if nobody had looked. The wait doubles with each failure up
  to half an hour, ` + "`telar dry`" + ` says how much of it is left, and ` + "`telar run`" + ` ignores it: asking by
  hand is asking for now.
`,

	"complexity": `telar help complexity

Every issue costs a different amount to do and the loop used to pay the same for all of them: the
model was a property of the ROLE, so fixing a typo and designing a migration both ran on whatever
` + "`auto-implement`" + ` was configured with. The estimate moves that decision to the issue.

THE SCALE
  Seven levels, cheapest first, each one a GitHub label. The defaults:

    cx/1-trivial   a typo, a translation, a constant, a type annotation
    cx/2-tiny      one obvious bug in one file, expected behaviour already written down
    cx/3-small     a contained change plus its test, on a pattern the repo already has
    cx/4-medium    several files inside one layer, or edge cases worth thinking through
    cx/5-large     a feature across layers, or a change to a contract others depend on
    cx/6-xlarge    a design decision with no precedent: a migration, a new integration
    cx/7-epic      does not fit in one turn: split into sub-issues before writing anything

  The label is what lives in GitHub, and the ` + "`what`" + ` beside it in the config is the
  definition every estimating agent reads — it is substituted into their prompts as
  $COMPLEXITY_LEVELS, so the scale is configuration and never a copy inside a prompt.

TWO PAIRS PER LEVEL
  ` + "`plan_model`/`plan_effort`" + ` for the roles that decide, ` + "`model`/`effort`" + ` for the ones
  that execute. Each role says which half it is paid from with ` + "`scales`" + `:

    plan        cto-review
    implement   auto-implement, address-review, auto-fix-ci, resolve-conflicts
    (neither)   project-manager, researcher, triage — they hang off no issue

  A cx/1 is reviewed by sonnet at low effort and a cx/6 by opus at high, from the same role.

WHERE THE ESTIMATE COMES FROM
  telar init      the setup session creates the labels and estimates the issues you already have
  telar triage    the whole open backlog, re-estimating what is already labelled (--missing skips it)
  project-manager estimates every issue it creates or marks ` + "`ready`" + `, daily
  auto-implement  corrects the label when the issue turns out to be a different size than it read

HOW IT REACHES A RUN
  The dispatcher reads the label off the issue and carries it into the job as $COMPLEXITY — and
  into every job on that issue's branch, so the PR's review and its CI fixes are paid at the same
  size without asking GitHub for the PR's labels (that query has blown the GraphQL node limit
  before). An issue nobody estimated, or one that left the queue, falls back to the role's own
  model: the behaviour telar had before any of this.

WHAT A RUN RECORDS ABOUT IT
  Every run keeps the model and the effort its agent was actually LAUNCHED with, scaled or not —
  the session transcript records the turn and never what it ran on, and the scaling line in the log
  was only ever written when scaling changed something, so a run on its role's own model recorded
  nothing at all. It survives in state.json, so a run that ended last night still says what it cost.

  Along with it, every subagent that run's agent spawned: its type, the model that actually
  answered it, the run's effort —the Agent tool takes none of its own— and whether it is queued,
  running or done. A subagent that inherited the run's model rather than being given one says so:
  a board that claimed a choice nobody made would be worse than one that says "inherited". Fifty
  per run, which is more fan-out than anybody reads.

  ` + "`telar in <id>`" + ` prints all of it; the board's run line carries the model and the effort.
  It comes from Claude Code's own hooks —the ones ` + "`telar init`" + ` installs— so a machine whose
  hooks predate this needs one more ` + "`telar init`" + `: it adds only what is missing.

  Complexity does not touch the ORDER of the queue. That is ` + "`request`" + `, then P0/P1/P2, then
  the oldest issue, and it stays that way: how big something is says nothing about how urgent it is.

  Forcing one by hand, for a single run and without touching the issue:
    telar run cto-review PR=42 BRANCH=claude/issue-42 COMPLEXITY=cx/6-xlarge
`,

	"config": `telar help config — ~/.telar/config.json

  One file per MACHINE, not one per repository. It holds a block per repo plus a ` + "`defaults`" + `
  block they all inherit from, so what every project has in common —a provider, a scale, a
  limit— is written once and each repo overrides only what is really its own.

  {
    "version": 1,
    "defaults": {
      "base": "main",
      "interval": "30s",         // how often the loop looks when nothing happened. A run that
                                 // ends, or GitHub moving, is looked at at once anyway
      "providers": [ … ]         // written once, inherited by every repo below
    },
    "repos": {
      "/Users/you/code/project": {
        "repo": "owner/project", // the GitHub repo. telar init detects it with gh
        "max_parallel": 3,       // runs at a time. Each one is another quota: start at 1
        "max_in_flight": 4,      // issues with an open PR
        "ui": "sc",              // or "headless", with no tab
        "count_main": false,     // whether an agent in the MAIN worktree takes a slot too
        "ci_attempts": 3,        // auto-fix-ci per branch
        "review_rounds": 3,      // address-review per branch
        "ci_cmd": "scripts/ci-local.sh",  // relative to the repo root; gets the worktree
        "ci_context": "local CI",         // the commit status that decides whether a PR is green
        "ci_exclusive": true,             // the CI never runs in parallel with itself
        "ready_label": "ready",           // the queue label
        "request_label": "request",       // "a human asked for this": jumps the queue
        "verdict_prefix": "VERDICT:",     // the first line cto-review publishes
        "approved": "APPROVED",           // the word that means "merge it". Anything else is changes
        "note": "why this repo is run the way it is",

        "roles": [{
          "name": "cto-review",
          "model": "claude-opus-5",  // what it runs on when the issue was never estimated
          "effort": "high",          // low | medium | high
          "scales": "plan",          // plan | implement: which half of the estimate it is paid from
          "cadence": "always",       // always | daily | weekly
          "note": "the only one that merges: it stays on the big model"
        }],

        "levels": [{                 // the scale, cheapest first. The level IS the order
          "label": "cx/1-trivial",   // the GitHub label an issue carries
          "what": "a typo, …",       // the definition the estimating agents read
          "plan_model": "claude-sonnet-5",
          "plan_effort": "low",      // what the roles with scales = "plan" get
          "model": "claude-sonnet-5",
          "effort": "low"            // what the roles with scales = "implement" get
        }]
      }
    }
  }

  A key a repo does not name is INHERITED. On a list, that is the difference between absent and
  empty: no ` + "`providers`" + ` key takes the machine's, and ` + "`\"providers\": []`" + ` means this repo has none.

  ` + "`note`" + ` is what the comments of the old telar.toml became: it belongs to the repo, and to
  each role, level and provider. Nothing reads it — it is there so the reason a limit is what it
  is outlives whoever set it.

Dispatch rules live in Go, not here: a mini rule language would be over-engineering. What is
configurable is the roles, the limits, the cadences, the labels, the complexity scale and the gate.

CHANGING IT
  Picked up on its own, on the next tick, whoever changed it: an editor or telar.app's settings
  window. There is nothing to restart. Every daemon on the machine watches the same file and only
  reloads when its OWN block changed.

  A run already in flight is NOT moved onto the new config. It took one when it started and
  finishes on that, or the base branch could change between a run's first git call and its last.

  A file that does not parse is not adopted and stops nothing: the loop carries on with the last
  config that worked and says what is wrong — on the board, and in ` + "`telar config`" + `. Half a line
  typed into an editor is never grounds for taking a daemon down.

  A repo saved from the app stores only what it does not inherit, so ` + "`defaults`" + ` keeps reaching it.
  Notes are never removed by a save that did not carry them: a client that has never heard of a
  note must not be able to delete one.

WHERE IT USED TO BE
  <repo>/.telar/telar.toml, committed. The first time telar is asked for a repo the store has
  never heard of, that file is converted —comments and all, into the notes— and left on disk.
  It is no longer read: edit the store, not the toml.
`,

	"prompts": `telar help prompts

  .telar/rules.md       prepended to EVERY prompt. What belongs to the machine and the app and is
                        not in the repo's own agent instructions: worktree, subagents, plugins.
  .telar/prompts/*.md   one file per role. They are meant to be edited.

Variables, substituted before launching. Anything without a value is left untouched:

  $REPO $BASE $CI_CMD $CI_LOG   always
  $COMPLEXITY_LEVELS            always: the scale, rendered from the config's ` + "`levels`" + `
  $COMPLEXITY                   every job on an issue's branch; "none yet" when nobody estimated it
  $ISSUE $TITLE $BRANCH         auto-implement
  $PR $BRANCH                   auto-fix-ci, address-review
  $PR $BRANCH $PROTECTED        cto-review
  $BRANCH                       researcher
  $SCOPE                        triage (all | missing)

` + "`telar init`" + ` is idempotent: if a file already exists and was edited, it is not overwritten —
the new one is left beside it as ` + "`.new`" + ` and telar says so. Losing your edits would be the
worst possible outcome.
`,

	"sc": `telar help sc — the surface

One worktree and one tab per run, in super.engineering. Entering a session is the app's job;
` + "`telar in`" + ` is a status view, not an attach.

  sc worktree create   requires explicit human authorization, and its --prompt mode rejects
                       external shells. telar uses the blank mode (--workspace/--project) and
                       launches the agent afterwards with ` + "`sc layout run`" + `.
  explicit --branch    without it the app names the branch ` + "`sc-…`" + ` and BLOCKS its review
                       actions until somebody renames it by hand.
  the target branch    telar sets it with ` + "`sc worktree set-target-branch`" + `; the app's docs ask
                       you not to infer it from the folder or from origin/HEAD.
  the extra tab        creating a worktree opens a Claude tab nobody asked for. telar closes it as
                       soon as its own starts —not before, the app refuses to close the last
                       view— and only if it is unlabelled and idle.
  two names per agent  telar labels every agent with the run's id, and records the app's own
                       ` + "`id:<stable_target_id>`" + ` for it. The id is exact but names a session, so it
                       dies with the app; the label survives that. Both are how a restarted
                       telar finds a turn that is still running instead of losing it.
  the invoking        the app authorises a layout command by the identity of the terminal that ran
  identity            it, and telar is usually started from a terminal inside the app. That terminal
                       belongs to one workspace, so every ` + "`sc layout`" + ` aimed at a task worktree came
                       back "invoking terminal identity was not found in the workspace" — one tab
                       closed in thirty-five runs, and each of the others left a session the app
                       called working forever. telar drops SUPERCONDUCTOR_TERMINAL_ID before every
                       call: it is a caller from outside, and it always names the worktree it means.
  ending a session     stopping the agent is what frees a branch; closing its tab is tidiness. The
                       app will not close a worktree's last view, which is the shape of every run's
                       worktree, so a tab left behind is normal and an agent left running is not.
  a working agent      is not a promise. The app reports one as working for as long as its session
                       lives, and a turn that ends without it noticing never becomes idle:
                       ` + "`agent wait --idle`" + ` then sits out its 90 minutes on work that finished
                       long ago, and the branch is held by nobody. What telar trusts to end a turn
                       is the Stop hook, which fires inside the agent's own session — so a session
                       still labelled with a run telar has already closed holds nothing: it is
                       stopped again and its branch goes back to the dispatcher, which is what
                       gets a conflict that appeared after the turn ended resolved at all.

Agent orchestration is experimental (Settings → Experimental → Agent orchestration). With it off,
` + "`sc layout run`" + ` does not exist and telar falls back to headless saying so: the work still
happens, without a tab. Reading the sidebar (` + "`sc workspace list`" + `, which feeds ` + "`telar status`" + `)
works with the flag off.

telar talks to the app only through its documented CLI. Porting it to another surface means
rewriting sc.go and nothing else.
`,
}

func helpTopic(args []string) error {
	if len(args) == 0 {
		fmt.Println("topics: " + strings.Join(topicNames(), " "))
		return nil
	}
	text, ok := topics[args[0]]
	if !ok {
		if near := closest(args[0], topicNames()); near != "" {
			return fmt.Errorf("no topic %q — did you mean `telar help %s`? Available: %s",
				args[0], near, strings.Join(topicNames(), " "))
		}
		return fmt.Errorf("no topic %q. Available: %s", args[0], strings.Join(topicNames(), " "))
	}
	if err := extra("help "+args[0], args[1:], "help "+args[0]); err != nil {
		return err
	}
	fmt.Print(text)
	return nil
}

func topicNames() []string {
	ks := make([]string, 0, len(topics))
	for k := range topics {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
