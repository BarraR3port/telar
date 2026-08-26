# Contributing to telar

telar launches autonomous agents that spend real API money and can merge pull requests
unattended. Changes here are held to the standard that failure mode implies: small, tested, and
explained.

## Dev setup

You need a Go toolchain (any recent release; CI builds on `stable`) and [`gh`](https://cli.github.com),
authenticated. Xcode is needed only if you touch the macOS app under `app/`.

```bash
git clone https://github.com/BarraR3port/telar && cd telar
./install.sh
```

`./install.sh` runs the tests and puts the binary on your PATH (`$TELAR_BIN`, `~/.local/bin/telar`
by default). It runs the app's suite too when Xcode is present; set `TELAR_SKIP_APP_TESTS=1` while
iterating on the engine.

## Repository layout

| directory | what lives there |
|---|---|
| `cmd/telar/` | the engine: daemon and CLI, one Go `package main`, standard library only |
| `app/` | `telar.app`, the macOS client — Swift/SwiftUI, talks to the daemon over its socket |
| `app/TelarTests/` | the app's own suite |
| `docs/design/` | the design specification the app implements; the authority on its look |

`CLAUDE.md` at the root is the deep map: what each file in `cmd/telar/` owns, and the rules that
keep the pieces apart. Read it before changing anything non-trivial.

## Verification

```bash
go test ./... && go vet ./... && gofmt -l .

xcodebuild -project app/telar.xcodeproj -scheme telar -configuration Debug test
```

The Go suite needs no network and has no side effects. CI runs both — the engine job on ubuntu,
the app job on macOS — and a PR must be green on both to merge.

To try a change against a live repository without committing to anything, `telar dry` reads GitHub
and launches nothing. `telar run cto-review` **merges pull requests**; it is not a smoke test.

## Code style

- **Standard library only.** No dependencies, in Go or in tooling. If something needs a library, it
  probably needs less code instead — the TOML reader in `config.go` exists for exactly this reason.
- **Comments carry a *why*, never a *what*.** The code says what it does; a comment earns its place
  only when it records something the code cannot show — an API quirk, a race, a measured failure.
  Zero narration, no section labels, no commented-out code.
- **English everywhere**: identifiers, comments, CLI output, docs, commit messages.
- **`dispatch.go` stays pure.** It takes an `Input` and returns `[]Job` — no I/O, no clock, no
  network. Its table tests in `dispatch_test.go` are the specification, and every case is a real
  failure somebody paid for once. Add cases; think hard before deleting one.
- **The daemon answers in data; only the client lays it out.** `view.go` returns a `Board`; the
  `render*` functions in `client.go` turn it into a string with no clock or network of their own.
  Anything a client needs that is not in the board is a change to `view.go`, never a second way in.
- **Errors are read unattended.** An error from this program is often the only thing a human sees
  about a failed run, hours later. Say what happened, and what to look at.
- **Every hosted SwiftUI view goes through `.pane(...)`.** A view AppKit hosts as a split view
  child must answer its minimum size from a constant, never by measuring — the reason is a crash,
  documented at `Pane` and pinned by `PaneTests`.
- **Every behaviour change bumps `version` in `main.go`**: patch for a fix, minor for new
  behaviour. The board prints it, and that is how anyone tells whether the daemon answering is the
  build they just made.

## Commits and pull requests

Commit messages follow [Conventional Commits](https://www.conventionalcommits.org) with the scopes
the history already uses: `engine` for `cmd/telar/`, `app` for `app/`, both when a change spans the
socket — `fix(engine): …`, `feat(app,engine): …`.

Keep PRs small and focused: one behaviour per PR. A behaviour change comes with a test that fails
without it. `main` is protected — everything lands through a PR with green CI.

Reviewers look for: a test that pins the new behaviour, the `version` bump, error messages that
work unattended, and whether the change respects the boundaries above (purity of `dispatch.go`,
data-only daemon answers, no dependencies).

## Before you fix a "bug"

`CLAUDE.md` has a section called **Things that look like bugs and are not** — behaviours that read
like oversights and are each protecting against a failure that already happened, from GraphQL node
limits to a merge shipped on the wrong model. Read it before "fixing" anything it lists; if you
still think one is wrong, the PR should say why the recorded reason no longer holds.
