# Security

## Reporting a vulnerability

Report privately through GitHub Security Advisories: **Security → Report a vulnerability** on this
repository. Do not open a public issue for anything exploitable. You will get an answer in the
advisory thread; there is no email channel.

## Supported versions

The latest release. Fixes are not backported.

## What counts

telar runs autonomous agents that hold the operator's real `git` and `gh` credentials, and one of
its roles merges pull requests unattended. That shapes severity:

- **Prompt injection is in scope.** Issue titles, PR bodies, review comments and CI output all
  reach agent prompts. A path by which crafted content in any of them steers an agent beyond its
  role — or steers `cto-review` toward a merge — is a vulnerability, not a prompt-quality issue.
- **Anything that widens what an agent may touch**: escaping its worktree, reaching another run's
  branch, reading secrets it was not handed (keychain, environment, `.claude/settings.local.json`).
- **Anything that lets a non-collaborator drive the loop**: making the dispatcher launch work, or
  spend attempts, from content someone without write access can produce.

Bugs that only waste API money or stall the loop are real, but they are issues, not advisories.
