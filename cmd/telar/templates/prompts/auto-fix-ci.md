The CI failed on `$BRANCH` (PR #$PR).

**Done when**: the root cause is fixed in the code, pushed to `$BRANCH`, `$CI_CMD` is green on the
new HEAD, and the PR carries a comment saying what was failing.

You write this one yourself: a red CI is a single, bounded failure, and splitting it costs more than
fixing it. If the log does not tell you where it comes from, use a search agent to trace the origin.

1. Read the log of the run that failed: `$CI_LOG`. It tells you which gate fell.
2. Reproduce it. Use the repo's fast, targeted gates first — they run in seconds; then `$CI_CMD`
   for the whole thing.
3. Fix the root cause in the code. Do not adapt the test or relax the check to make it pass, unless
   the test is objectively wrong — and if it is, say so in the comment. A gate commented out
   "temporarily" is not green.
4. Commit and push to the SAME branch, then `$CI_CMD` green: the commit status is published against
   HEAD, so it goes after the push. Comment on the PR what was failing and what you changed. If it
   is still red, this same automation fires again, up to its attempt limit.

If you cannot fix it, comment on the PR anyway with the diagnosis and what you ruled out, and push
whatever you got done. Finishing silently leaves the PR red with no explanation, and your attempt
is spent either way.
