# Working on telar

telar is an autonomous development loop for a GitHub repository: a daemon per repo that polls
GitHub, decides what work is due, and launches Claude agents in parallel worktrees. `README.md`
explains the model; this file is about changing the code.

## Layout

Two products in one repository, and they only meet at the socket:

| directory | what lives there |
|---|---|
| `cmd/telar/` | the engine: the daemon and the CLI, one Go `package main`, standard library only |
| `app/` | `telar.app`, the macOS client. Swift and SwiftUI, talks to the daemon over its socket |
| `app/TelarTests/` | the app's own suite. One rule lives here: what a hosted view may tell AppKit its minimum is |
| `docs/design/` | the design specification the app implements. It is the authority on the app's look |

The engine knows nothing about the app. It answers `snapshot` and `events`; anything the app needs
that is not in that answer is a change to `view.go`, never a second way in.

### Inside `cmd/telar/`

| file | what lives there |
|---|---|
| `main.go` | subcommand dispatch, flag pulling, the commands that work without a daemon |
| `help.go` | `--help` and `telar help <topic>`. The whole model, readable without the README |
| `config.go` | `Config`: the types, the defaults, and the gate (`validate`) every config passes before a daemon is built on it |
| `store.go` | `~/.telar/config.json` ⇄ `Config`: one file per machine, a block per repo over a shared `defaults`, and the diff-and-lock that lets four daemons write to it |
| `migrate.go` | the one-way door out of `.telar/telar.toml`, comments included — they become the `note` of whatever they were written above |
| `github.go` | everything that shells out to `gh` |
| `dispatch.go` | **the dispatcher**: given the world, return the list of jobs that are due |
| `dispatch_test.go` | the table tests. This is the only piece with real logic and it is fully covered |
| `state.go` | `Run`, and `state.json`: counters, cadence marks, history |
| `run.go` | the lifecycle of one run, from worktree to verification |
| `sc.go` | the super.engineering adapter, plus the git helpers |
| `daemon.go` | the tick loop, the unix socket, run bookkeeping |
| `hook.go` | `telar hook`: the Claude Code hooks that tell telar a turn started, parked, ended, or spawned a subagent |
| `subagents.go` | the fan-out of a turn: the record the hooks assemble, and the reader that follows each subagent's own transcript while it works |
| `view.go` | the view model: the board as data, and the code that assembles it from the world |
| `usage.go` | what every agent on this machine has spent, read from Claude Code's own transcripts: the histogram, the prices, and the report behind `telar usage` |
| `events.go` | the push stream: the subscriber bus, and `telar events` |
| `client.go` | the renderers —pure functions of the view model— and the client-side commands |
| `init.go` + `templates/` | `telar init` and what it writes into `.telar/` |

## Rules

**No dependencies.** Standard library only. If something needs a library, it probably needs less
code instead. The TOML reader in `config.go` exists for exactly this reason.

**`dispatch.go` stays pure.** It takes an `Input` struct and returns `[]Job`. No I/O, no clock, no
network — that is what makes it testable, and its test suite is the specification. Every case in
`dispatch_test.go` is a real failure somebody paid for once. Add cases; think hard before deleting
one.

**The daemon answers in data; only the client lays it out.** `view.go` does the I/O and returns a
`Board`; the `render*` functions in `client.go` take that `Board` and return a string, with no clock
and no network of their own — which is why `view_test.go` can pin the output byte for byte. Adding a
field to the board is cheap. Reaching for `d.cfg` or `Watch()` from a renderer puts the layout back
where a second client cannot reach it.

**Comments carry a *why*, never a *what*.** The code says what it does. A comment earns its place
when it records an external constraint the code cannot show: an API quirk, a race, a measured
failure. Most of the comments in `sc.go` and `run.go` are exactly that — each one is a workaround
for something that broke in production. Do not delete them along with the code they explain without
understanding what they are protecting against.

**A hosted view never reports its own minimum.** Every SwiftUI root AppKit hosts as a split view
child goes through `.pane(...)`, and a pane answers "how small can you be?" from a constant without
measuring what it holds. Measured at zero width a `fixedSize(horizontal: false, vertical: true)`
paragraph asks for 23_520 pt, a window cannot satisfy that, and AppKit throws rather than run
another constraints pass. This crash was fixed six times in six views before there was one place to
fix it — see `Pane`, and `PaneTests` for the rule. A `.frame(maxHeight: .infinity)` over the top
looks like it bounds this and does not; that is measured too.

**Errors are read unattended.** An error message from this program is often the only thing a human
will see about a failed run, hours later. Say what happened, and what they should look at.

**English everywhere**: identifiers, comments, CLI output, docs, commit messages.

**The config is reloaded, never restarted into.** The daemon holds it in an atomic pointer and
swaps it whenever `~/.telar/config.json` changes — an editor, the app's settings window, another
daemon saving its own repo. Read it only through `d.config()`, and take it ONCE: a run captures it
at the top of `execute` and threads it through its whole lifecycle, so a save halfway cannot change
the base branch between a run's first git call and its last. A file that does not parse is not
adopted and stops nothing.

**The config is per MACHINE, and the prompts are per repo.** `~/.telar/config.json` holds a block
per repository over a shared `defaults`, and `.telar/` in the repo keeps only what is prose about
that codebase: `rules.md`, `prompts/*.md`, the gate. A value a repo does not name is inherited —
which is why absent and empty are different answers on a list, and why `Save` stores only what
differs. Anything that writes a resolved config back whole kills the inheritance in silence.

**Every fix bumps `version` in `main.go`.** Patch for a fix, minor for a new behaviour. The board
prints it, and that is how you tell whether the daemon answering you is the build you just made.

## Verifying a change

```bash
go test ./...    # no network, no side effects
go vet ./...
gofmt -l .

xcodebuild -project app/telar.xcodeproj -scheme telar -configuration Debug test
```

The app's suite is not `go test`, and CI cannot run it: the workflow is on ubuntu and this needs
Xcode. `./install.sh` runs it, which is the only thing that does — `TELAR_SKIP_APP_TESTS=1` skips it
while iterating on the engine.

`./install.sh` runs the tests and puts the binary on the PATH (`$TELAR_BIN`, `~/.local/bin/telar` by
default). It names the daemons still running an older build: those keep answering from the process
they started with until `telar restart`, which is why a board can report a version you no longer
have on disk.

Beyond the tests, the safe manual checks, in order of how much they commit to:

```bash
telar dry                      # reads GitHub, launches nothing
telar status                   # reads GitHub and the app
telar prune                    # deletes worktrees with no task — real, but reversible
telar run project-manager      # a real agent that comments and labels, and never merges
```

`telar run cto-review` **merges pull requests**. It is not a smoke test.

To try things against a repository you don't want to touch, point `repo` at it in a throwaway
directory's block in `~/.telar/config.json` and use `dry`: the dispatcher only reads.

## Things that look like bugs and are not

- `OpenPRs` deliberately passes no `--limit`. Asking `gh` for 100 PRs with those fields exceeds
  GitHub's GraphQL node limit and the whole call fails.
- `Item.Attention` is a string, not a bool. The app sends `"completion"` or `null`. And
  `"completion"` is not a question: it is the Stop hook saying a turn ended, so `view.go` forwards it
  only when the turn is nobody's that telar launched — see `asksYou`. A run of its own ends into
  telar, which verifies it and closes its session a tick later, and announcing that as "an agent is
  waiting for you" put the banner over a PR whose merge was already due.
- `Board.StaleConfig` no longer means "the file changed, restart". It means telar.toml cannot be
  parsed and the loop is still going by the last config that could — which is why `ConfigError`
  rides beside it. The name survives because the app decodes `stale_config` non-optionally and
  boards from before this are still in its cache.
- The app's `branch` field is not trustworthy — it carries the worktree name, or even a path, when
  there is no branch. Branches always come from `git worktree list`.
- Cadence roles (`project-manager`, `researcher`) skip the "did it leave work behind" verification:
  their cadence mark takes them out of the queue whether or not they published anything.
- `triage` is a role the dispatcher never returns. It is not an oversight: what it reads is a
  backlog a human just wrote, so it is asked for with `telar triage` and nothing puts it in the
  queue.
- `JobID` in `dispatch.go` repeats the ids the dispatcher writes inline. That duplication is
  deliberate — refactoring `Dispatch` to call it would put a function between the specification and
  its test suite — and `TestJobIDMatchesTheDispatcher` is what keeps the two from drifting.
- The app writes exactly four things to GitHub, all of them about an issue and none of them about the
  repository: the label that queues it, the one that orders it, the one that estimates it, and
  whether it is open at all (`label`, `close` and `reopen` on the socket — see `IssueCommands`).
  They are a human's decision about the loop, they are one click to undo, and they carry no comment.
  Everything that touches the CODE still goes through an agent, which is the only thing that leaves a
  trail. And the write itself is the daemon's: the app has no `gh` of its own, so one process holds
  the repository, the token and the label vocabulary, and re-reads GitHub afterwards so every client
  agrees. Before 0.20.0 these were menu items that opened a browser tab and told you what to do in it.
- A subagent's transcript is written ONE content block per line, with the same `message.id` repeated
  across the lines of a single answer (thinking, then text, then each tool call), and its
  `output_tokens` grows until the last of those lines carries the whole message's. So a turn is a
  change of id, a tool is every `tool_use` block on any line, and the cost of a message is the
  LARGEST count seen for its id, never the sum. Counting lines instead was three times the turns and
  five times the tokens.
- An issue's complexity reaches its PR through the BRANCH, not through the PR's labels. Adding
  `labels` to `OpenPRs`' field list would be the obvious way and is the one that breaks: that query
  already sits against GitHub's GraphQL node limit. `complexityByBranch` maps `claude/issue-N` back
  to the issue instead, which also means a PR whose issue was closed or unqueued quietly falls back
  to the role's own model.
- `OpenIssues` reads the WHOLE open backlog in one call and the queue is filtered out of it in Go,
  rather than asking `gh` for the ready ones and the rest separately. Two queries are two instants:
  an issue relabelled in between lands in both lists or in neither, and the board would explain a
  backlog that contradicts the queue beside it. `--limit 300` is safe here and `OpenPRs` still
  carries no limit at all — the difference is the fields, not the count: three scalars per issue
  come nowhere near the GraphQL node limit that a hundred PRs with `commits`, `comments` and
  `statusCheckRollup` blow straight through.
- `snapshot.issues` is therefore every open issue, and `Input.Issues` is only the ready ones. The
  dispatcher's semantics did not change: `due()` filters with `withLabel` before it calls
  `Dispatch`, and anything else reading the snapshot has to say which of the two it means.
- An issue's BODY is deliberately not in the snapshot. `snapshot.issues` plus `snapshot.backlog` is
  every open issue in the repository and the board is pushed on every event; a body is kilobytes of
  prose each, so the socket answers `issue <n>` for one issue read whole — data only, like
  `snapshot`, because the terminal already has `gh issue view`. It reads GitHub on every call and
  caches nothing: it is asked for by somebody looking at that issue right now.
- The pause gates `tick()` and NOT `due()`. `due()` is also what a run asks whether it left any work
  behind, and a pause answering "nothing is due" there would close every turn in flight as a
  success — the same failure a rate limit caused once, from the other direction. It lives in
  `state.json` for the opposite reason: a pause that a restart undoes is worse than no pause, so
  `telar pause && telar restart` comes back up still paused, and says so in its log.
- `nudge()` deliberately does NOT call `forget()`. It wakes the dispatcher, not the poller: the two
  clocks stay separate, and the snapshot a woken tick reads is the one the ending run's own
  `verify()` has just fetched — which is why the merge of a PR approved a second ago is dispatched
  against a world that already has the approval in it. Forcing a read there would put a GitHub poll
  on the end of every run, on top of the one `verify` already pays for, and `pollEvery` is the size
  it is because a faster poll drank the whole hourly GraphQL budget once. `sense()` is the one
  caller that does both, and only after `moved()` has said the repo really changed.
- Reading GitHub is TWO calls at very different prices, and only one of them is a cache miss.
  `RepoTouched` is one REST call on the REST budget (5000 requests an hour, and a 404 there costs
  the GraphQL budget nothing); `OpenPRs` + `OpenIssues` are GraphQL and billed in points. So the
  loop asks the cheap one every `senseEvery` and upgrades to the expensive one only when the mark
  moved (`minPoll` apart at most) or when the cached world is older than `pollEvery`. Do not
  "simplify" this into one query on one clock: that clock is `pollEvery`, and it is 60s for a
  measured reason.
- The cheap read is deliberately allowed to MISS things, and that is why `pollEvery` still exists.
  A commit status —a CI check turning green— is written to the commit, never to the pull request, so
  it does not move `updated_at` and `sense()` cannot see it. `sense()` may therefore only ever pull
  the real read earlier, never postpone it. Anything that makes the ceiling conditional on the cheap
  read puts a PR that went green with nothing else happening outside telar's sight entirely.
- `usage` is NOT part of the board, and that is not an oversight. The board is pushed on every
  event —several times a second while a fan-out works— and a report carries two timelines and a row
  per live session. It is asked for, like `issue <n>`, by whoever has it open; the app polls it
  every five seconds and only while the Usage view is on screen.
- The usage store counts DELTAS per line, not lines. Claude Code repeats a message's id across its
  content blocks and its usage grows until the last of them, so counting lines was several times the
  truth — and consolidating at the end of a message cannot work when the message is still being
  written between two passes. `since()` is what makes a partial read and a complete one land on the
  same total.
- Only ONE pass over the transcripts may run at a time (`usageStore.pass`). The follower's tick and
  the first `usage` a client asks for used to read the same file from the same offset and both count
  what they found: the totals came back 58% high, which reads exactly like a bad week and sends
  somebody hunting a runaway agent that does not exist.
- Nothing about usage is written to disk. A restart re-reads the transcripts inside the retention
  window, which is seconds, and the alternative is a second copy of the numbers that can disagree
  with the transcripts they came from. The files older than the window are skipped on their mtime,
  before they are opened — that is what keeps a normal pass to one `stat` per file.
- A session's `source` comes from the transcript's own `cwd`, matched against `git worktree list`.
  It cannot come from the directory Claude Code keeps it in: that name flattens every character that
  is not a letter or a digit, and cannot be turned back into a path.
- A usage report's PROJECT is the repository, never the worktree. The app keeps one worktree per
  branch, so grouping by directory listed 181 entries — forty of them one repository's branches —
  and hid the name they all belong to. `projectOf` answers exactly for this daemon's own paths (it
  has git for that) and reads the rest off the `…/worktrees/<repo>/<branch>` layout.
- `by_project` is the ONE list a cut report does not cut. It is the catalogue a client sections by,
  and a list holding only the section you are already in is a dead end. Its percentages are measured
  against the machine for the same reason — a row at 100% under a cut report is not a reading.
- A `[[provider]]` is keyed by a MODEL prefix and not named per role, because the model name is the
  only thing that survives into the transcript: nothing Claude Code writes records the endpoint a
  turn was served by, and `usage` has to tell them apart hours later. DeepSeek's Anthropic-compatible
  endpoint answers `model: "deepseek-v4-pro"` even when the request asked for `claude-opus-5` — which
  is what makes this safe, and is worth re-checking before adding a second provider. One that echoed
  the requested name back would have every one of its tokens priced as opus.
- Providers only work under `ui = "headless"`. The app launches its own agent and never sees the two
  environment variables, so a routed role under `ui = "sc"` is refused at the launch rather than left
  to `ModelExists`, which would blame the app's model catalog for a model that was never going there.
- The provider's key is read at the LAUNCH, not when the config was parsed. A daemon started before
  its secrets were exported is not a broken config, and refusing to adopt one would stop the whole
  loop over a single role's endpoint. What it must not do is launch anyway: an unauthenticated turn
  comes back as an opaque failure hours later, so the run fails with the variable's name in it.
- The cost of a message is worked out from the DELTA, exactly like its tokens. Pricing the running
  total on every line charged a three-line message three times over — the same overcount `since`
  exists to prevent, arriving by the other door, and the harder half to notice because the token
  counts beside it were right all along.
- `usageStore.split` is a second map over the same daily keys, and not a derivation from the token
  totals, because a rate can change between two messages in one bucket: DeepSeek bills peak between
  01:00–04:00 and 06:00–10:00 UTC and half price outside it, so the same thousand tokens are priced
  two ways inside one day. `ByPart` is summed from that map for the same reason.
- DeepSeek charges nothing to WRITE its cache and about a thirtieth of a miss to read it — it caches
  by prefix on its own, with nothing to ask for. Its endpoint ignores `cache_control`, but the cache
  still happens: a repeated prefix comes back as `cache_read_input_tokens` with the input collapsed.
  That is why `providerCache` is per-provider rather than the three constants it used to be.
- A provider's key is looked for in the environment FIRST and the macOS keychain second, and that
  order is deliberate: a key exported into a shell is somebody saying "this run, this key", and the
  stored one is the standing answer. Reversed, a single `telar run` could never override what the
  app saved.
- `keychainKey` shells out to `security` with a five-second deadline, and the deadline is the whole
  point. A binary that is not on a keychain item's access list makes macOS raise a dialog; the app
  creates the item, so the first turn telar launches on a routed model raises one, and on a daemon
  in the background nobody is looking at it. Without the deadline that launch would block until
  somebody noticed. "Always Allow" is what stops it happening twice — and a reinstalled `telar`
  binary can ask again, which is why the environment variable has to keep working as the way out.
- The keychain account IS the environment variable's name (`DEEPSEEK_API_KEY`), not a name of its
  own. One vocabulary across the toml's `key_env`, the shell and the app: three places that have to
  agree about a secret, and inventing a fourth name for it in the keychain is how they stop agreeing.
- `context_tokens` on a `[[provider]]` exists because Claude Code knows the context window of every
  model it ships with and assumes 200k for anything else. A routed model with a million-token window
  is therefore auto-compacted at a fifth of it: context thrown away that never had to be, and paid
  for twice — once to summarise it, again to re-read the summary. Claude Code says so in the turn's
  log, which is the one place nobody reads. Left at zero its assumption stands, which is the right
  default: telar must not invent a window for a model whose real one nobody wrote down.
- A `[[role]]`'s `model` is its FALLBACK and not a guarantee: `Scale` returns it only for work
  nobody estimated, and an issue carrying a complexity label runs the role on that level's pair
  instead. `plan_model` is therefore, in practice, cto-review's model — it is the only role with
  `scales = "plan"` — so setting it to a routed model sends the one role that MERGES to another
  provider while its own block still reads `claude-opus-5`. That is not hypothetical: it shipped on
  2026-08-14 and reviewed a green PR on a routed model before anybody noticed.
- Which is why `dry` prints the model each job would actually run on, and `telar config` marks the
  levels that take a role across providers. The dispatcher resolved the model inside `execute`, so
  the first time anything said which model a turn was on was the board, with the run already
  working. An intention spread over eight places — one role block and seven levels — needs one place
  that shows the result of all eight.
- `kill` now ENDS the process, and that is new: it used to only free the branch and drop the record,
  because the comment beside it was written when every turn lived in the app under `ui = "sc"`.
  Headless made that wrong — the agent is a child of this daemon and nothing else knows about it, so
  a killed run left it writing while the dispatcher handed the same branch to a second one. Runs are
  started in their own process group precisely so `halt` can signal the group: an agent runs bash
  and bash runs its own children, and signalling only the process telar started leaves those behind.
- The `kill` reply says what it DID, not what the config implies. Under `ui = "sc"` there is no
  child here to end and the tab really is where the turn is; headless has no tab at all. Reading the
  config to word it would be right twice and wrong the moment somebody switches `ui` with a run in
  flight.
- A provider reaches the app through the WORKTREE, not the environment. Under `ui = "sc"` telar does
  not launch the agent and cannot hand it variables, so `routeWorktree` writes
  `.claude/settings.local.json` into the run's worktree before the app starts the session: that file
  is per-directory, outranks the user's own settings, and is the scope kept out of git. Measured, not
  assumed — a session started there with no ANTHROPIC_* in the shell answered from DeepSeek, and its
  transcript recorded `deepseek-v4-pro`, which is what keeps `usage` honest.
- The key is never written to the worktree. `apiKeyHelper` is a COMMAND, so what lands on disk reads
  the keychain instead of holding the secret — and that is why the keychain is not optional under
  `ui = "sc"` the way it is headless: the app's agent never sees the daemon's environment. A run
  whose key is only exported in the shell is refused at the launch rather than 401ing mid-turn.
- `sc_alias` exists because the app validates models against its own catalogue. A routed model is
  asked for under an Anthropic name and mapped back at the other end, which means there are as many
  rungs as the provider maps — DeepSeek has two, v4-pro for any `claude-opus-*` and v4-flash for the
  rest — and not the six the complexity scale has. The board still shows the real model: `ranOn`
  records the role's, not the alias.
- Claude Code's own cost figure is WRONG for a routed turn: it prices the alias it asked for. Its
  `modelUsage` said `claude-opus-5` while the transcript said `deepseek-v4-pro`. `telar usage` reads
  the transcript, so its number is the right one — the app's tab is the one to distrust.
- `enabled = false` on a provider does NOT make its models unroutable: `Resolve` swaps each one for
  the Anthropic model its `sc_alias` already declares as the equivalent. That is what makes it a
  switch somebody will actually use — turning DeepSeek off by hand would otherwise mean editing
  seven levels and eight roles, and turning it back on means editing them again. A provider off with
  no alias for a model leaves that model alone: telar was never told what it is equivalent to, and
  choosing one would spend somebody's money on a model they never named.
- `Resolve` is applied in `scale()`, once, where the model is chosen — not at the launch. Anywhere
  later and the board, the log and the run's record would each go on quoting a provider nobody is
  talking to. `ProviderFor` hides a disabled provider from everything that routes; `claimedBy` is
  the one that ignores the switch, and only `Resolve` and the config renderer may use it.
- A `Provider` built in Go rather than parsed is OFF unless it says `Enabled: true` — the default
  lives in the parser, where an absent key means on. That asymmetry is deliberate (a config file
  that never mentions the switch must keep working) and it is why the tests construct providers with
  the field set.
- The whole `[[provider]]` block is editable from the app, not just its switch, and that is what
  makes a SECOND repository possible without an editor: the block only ever existed in the file, so
  before this a new repo could only be given one by hand. `ProviderSetting()` in Swift arrives
  filled in for DeepSeek — the endpoint, the key's variable, the window and both aliases — because
  "add a provider" is otherwise a form nobody can fill without reading this file.
- The sidebar's list is `~/.telar`'s subdirectories, and a folder there is NOT a repository. Since
  the config moved in beside them that directory is telar's home rather than a list of runtimes:
  `state.json` is what marks one, and `LoadState` writes it before the daemon answers anything, so
  a repo that has only just come up is not hidden by the test. Measured on a real machine — a CI
  script kept its logs and database dumps in `~/.telar/ci-acme` and the app listed it as a
  fourth project, with a name, a row and a context menu offering to remove it.
- The crash `Pane` ends is NOT "a view was too big". It is a view answering the wrong QUESTION: AppKit
  asks a split view child how small it can be, SwiftUI answers by laying the tree out at zero width,
  and `fixedSize(horizontal: false, vertical: true)` — nine of them in this app — turns a paragraph
  into 23_520 pt of demanded minimum. Measured, on macOS 27, with the numbers in `PaneTests`. Two
  things that look like fixes and are not: a flexible `frame(maxHeight: .infinity)` over the top,
  which changes nothing (it is measured in the suite for exactly that reason), and a `lineLimit` on
  each sentence, which works until somebody writes the next sentence.
- `NSHostingController.sizeThatFits(in:)` is NOT the question AppKit asks a split view child. It
  measures with truncation and answers 16 pt for a paragraph that wraps to 23_520 — a first version
  of `PaneTests` asserted the mechanism through it and passed while measuring nothing. The one that
  sees it is `NSHostingView.sizingOptions = [.minSize]` with the view inside a real window, read
  through `fittingSize`. Outside a window it answers 0 for everything.
- Nothing in an inspector scrolls but the FAN-OUT and the LOG, and neither of them asks for a
  height. Capping each section with a constant instead — 260 pt of unit facts, 380 of run facts, a
  200 pt floor under the log — was itself the bug: those constants plus the two headers and the
  buttons come to a thousand points against a column that is 508 at the window's minimum, and a
  stack taller than its column is clipped at BOTH ends. It cut the issue number off under the
  toolbar, `Stop this run` off the bottom edge, and a subagent row through the middle of its own
  text where the middle scroller ran out. Measuring the sections and handing each one its share is
  not the fix either — that is the loop `PanelView` already went down to. So: every fact is pinned
  and held to one line, the fan-out is bounded by COUNTING its rows against `Metrics.subagentRow`,
  and the log takes what is left with no floor of its own. A floor there is what lets the stack ask
  for more than the column again, which is why the placeholder that stands in for a log it could not
  read is inside a scroller too. `InspectorLayoutTests` is that arithmetic read out loud, negative
  control included.
- A log line is TWO columns, and that is what makes it readable: the time in its own, and the body
  in one that wraps inside itself. Flat, the second half of a long entry came back out to the left
  margin and sat under the next entry's timestamp — a continuation and a new line looked identical.
  `LogLine.split` takes off only an exact `[hh:mm:ss]` at the very front, and counts the spaces
  behind it so the engine's nesting becomes an offset the wrapped rows hang from too. Anything the
  agent itself wrote keeps every character it came with, which is why the match is that strict and
  why `InspectorLayoutTests` walks a list of near-misses.
- `LogView.settled` exists because the first fill is taller than the view the instant it lands. The
  scroller reports "not at the end" before anybody has scrolled, which switched the follow off on
  open and left a live log sitting at line one under a "jump to end" button. Until the first jump has
  happened that report is the view catching up, not a reader moving away.

- `configure` treats an ABSENT `providers` key as "unchanged" and only an empty list as "remove
  them all". Every other field is refused wholesale on the first thing wrong with it, but this one
  has clients older than itself: a window that predates providers sends no such key, and reading
  that as an empty list would delete the block from a save that was about the interval — routing
  every model of it back to Anthropic on the next tick.
