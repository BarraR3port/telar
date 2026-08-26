Implement issue #$ISSUE: "$TITLE".

**Done when**: `$BRANCH` is pushed, `$CI_CMD` is green on its HEAD, and a PR against `$BASE` closing
#$ISSUE is open. Anything short of that is an unfinished run, and the last section says what to do
with one.

**Never**: change behaviour the issue did not ask for, weaken a gate or a check to reach green, or
touch files unrelated to the issue. If the issue turns out to need one of those, say so in a comment
and implement the part that does not.

You may delegate under the rules above (synchronous, never in the background). Where it pays off
and where it does not:

- **A search agent** to locate code before writing: where a flow lives, what other places repeat
  the pattern you are about to touch. That is what saves you reading half the repo.
- **The repo's own agents**, if it ships any under `.claude/`: they already know this stack and its
  conventions, which a generic agent has to guess at.
- **One agent per part of the issue that touches a *different set of files***, in parallel. You do
  the split before launching, with each one's contract explicit: two subagents on the same file
  overwrite each other.
- A two-file change is not worth delegating: the split costs more than the change.

Integrating, verifying and committing is always yours — a subagent finishes and disappears. And if
the work does not fit in this turn, it is split into sub-issues (step 6), not into more agents.

1. `gh issue view $ISSUE --comments`, and read the plan it references if there is one. The issue
   usually carries the state already measured: trust that instead of auditing the whole repo again.
   **Decide the size here, before writing anything**: if it spans several areas, go to step 6 now,
   not after half the work is done.

   This issue was estimated as **$COMPLEXITY**, against this scale:

$COMPLEXITY_LEVELS

   That estimate is what bought the model you are running on. Once you have read the issue and the
   code it touches, correct it if it is wrong — `gh issue edit $ISSUE --add-label "<real>"
   --remove-label "<old>"`, one line in a comment saying what the estimate missed. You keep the
   model you were launched with either way; what you are fixing is what the review and every retry
   of this issue get to spend.
2. Branch `$BRANCH` off `$BASE`. If it already exists on the remote WITH commits ahead of $BASE, an
   earlier run was cut short: continue on top of it. If it does not exist, or exists but is empty,
   start from $BASE.
3. Commit and push as soon as you have the first real change, and at every meaningful step after
   that. A run can die from time or quota at any moment and whatever is not pushed is lost
   entirely. Do not push an empty branch: it does nothing and makes the next run believe there is
   work to resume.
4. While working, use the repo's fast gates (its lint and type checks) — they run in seconds.
5. The gate for opening the PR is `$CI_CMD` green, run from your worktree, **after pushing**.
6. If the issue is ambiguous or spans several areas, do not produce a giant PR: create sub-issues
   with `gh issue create`, inheriting the area and priority labels of the original, comment what
   you decided and why, and implement only the first part.
7. Open the PR against `$BASE` with a Conventional Commit title, using the types and scopes this
   repo's commit tooling validates:
   `gh pr create --base $BASE --title "..." --body "..."`. The body carries "Closes #$ISSUE", what
   you did and how you verified it. Pass through the priority labels the issue carried with
   `--label`: that is what makes it visible in the PR list which one to review first.
8. Comment on the issue with a link to the PR.

If you CANNOT finish — you run out of time, the task turns out bigger than it looked, or you get
blocked —: commit and push what you have, comment on the issue with what you did, what is missing
and what blocked you, and say so explicitly in your final message. Finishing silently with no
commits is the worst possible outcome: it burns quota and leaves nothing to continue.
