# Changelog

Notable changes, per release. telar follows semantic versioning: a patch is a fix,
a minor is new behaviour, and the board prints the version so you can tell whether
the daemon answering you is the build you installed.

## 0.32.0 — first public release

Everything before this line was built in private. The highlights of what ships:

- **The loop**: a daemon per repository that polls GitHub, decides what work is due,
  and launches Claude agents in parallel worktrees — implementers, reviewers, CI
  fixers, a project manager, a researcher, and a `merge` job that lands what a
  review approved.
- **One config per machine**: `~/.telar/config.json`, a block per repository over a
  shared `defaults`, edited by hand, by the app, or by any daemon — with a
  diff-and-lock so several daemons can write to the same file. A legacy
  `.telar/telar.toml` is migrated one way, comments becoming `note` fields.
- **Providers**: roles and complexity levels can route to another
  Anthropic-compatible endpoint (DeepSeek ships as the worked example), with keys
  from the environment or the macOS keychain, and `telar usage` pricing what the
  transcript says actually ran.
- **telar.app**: a macOS observatory — menu-bar state, the board, a run inspector
  that follows subagent fan-outs, a usage view, and a settings window that edits
  the same config file the daemon reloads.
- **Cost accounting**: `telar usage` reads Claude Code's own transcripts — deltas,
  cache reads, peak/off-peak pricing — grouped by repository, not by worktree.
