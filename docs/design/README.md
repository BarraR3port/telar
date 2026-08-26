# The design of telar.app

`spec.md` is the design specification for the macOS client: the complete English translation of
the Spanish brief it was delivered as, faithful to its structure and every value in it.

The app icon is not in the specification — it is in `icon/`, which owns its sources and its build.

Source: a Claude Design project, imported August 2026. The visual system it is built on is called
Nocturne; its tokens are reproduced below because the app implements them in Swift and does not
carry the stylesheet.

## What it decides

The specification is the authority on layout, weight, colour, motion and wording. Where the code
disagrees with it, the code is wrong. Its two load-bearing decisions:

- **An observatory, not a console.** Only two states raise their voice: an agent waiting for a human,
  and a branch that spent its limits. Everything else is information, not signal.
- **The work unit is one row with a stage track.** Issue → Branch → PR → CI → Review → Merge, six
  fixed nodes, so the eye compares positions down a column instead of reading six fields.

## Where it does not match the engine

The specification was written against the design brief, not against the source, and three details
drifted. The code follows the engine:

- It edits the config as `telar.toml`, one file in the repo. The real config is per machine:
  `~/.telar/config.json`, a block per repository over a shared `defaults` — `.telar/` in the repo
  keeps only what is prose about the codebase: `rules.md`, the prompts, the gate.
- It shows worktrees under `~/.telar/wt/<id>`. The real path is whatever the run reports in
  `worktree`; the runtime directory is `~/.telar/<repo>-<hash>/`.
- It says the app never writes to GitHub (§10, §17). Since 0.20.0 the app writes exactly four
  things, all about an issue and none about the code: the label that queues it, the one that orders
  it, the one that estimates it, and whether it is open at all — through the daemon, never with a
  `gh` of its own.

Anything else that cannot be fed from `telar snapshot` is a bug in the implementation, not a licence
to invent data: §4 of the brief is the whole inventory.

## What the app adds to it

One screen the brief does not draw, built on a rule the brief does state — "one depth: the row opens
its panel", §9:

- **The queue's rows open an issue inspector.** The same 460 pt panel the board's rows open, showing
  what a row has no width for: the issue's own description, its labels, and the way to GitHub. Its
  body is the one thing in the app that does not come from `snapshot` — it is asked for by number,
  when a row is opened, because the board carries every open issue there is and a body is kilobytes
  of prose per issue.

## Nocturne tokens

The document's own system, carried into the app as the neutral ground and the accent. The state
colours are not here — they are specified in OKLCH in §4 of `spec.md`, generated on one shared
lightness so no state outweighs another by optical accident.

| token | dark |
|---|---|
| bg | `#161826` |
| surface | `#232532` |
| text | `#e9e9ed` |
| accent (alive) | `#9184d9` |
| accent-2 | `#a7a1db` |
| divider | text at 16% |

Neutral ramp: `#f3f5fe` `#e4e7f5` `#cfd3e5` `#b2b6ca` `#9397ab` `#75798c` `#595d6c` `#3f424d`
`#292b31` (100 → 900).

One deviation from the document, stated in it: Nocturne's rules fade out at both ends. That is a
signature of the deck, not of the product — in the app, table separators are solid hairlines,
because a gradient divider in a list of thirty rows reads as a rendering fault.
