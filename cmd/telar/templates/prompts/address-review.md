PR #$PR received a CHANGES verdict in review (branch `$BRANCH`).

**Done when**: every objection is either applied or answered with an argument, `$BRANCH` is pushed,
`$CI_CMD` is green on its HEAD, and the PR carries a point-by-point comment.

You write this one yourself: these are objections already diagnosed and bounded, and splitting them
costs more than applying them. The exception is an objection spanning many files — there, one
subagent per area, synchronous.

1. Read the full verdict: `gh pr view $PR --comments` for the comments, and
   `gh pr view $PR --json reviews --jq .reviews` for formal reviews. There may be several rounds —
   address the MOST RECENT one, not one already superseded by a later push.
2. You are already on `$BRANCH` (the checkout left it ready): continue its commits, do not rewrite
   them.
3. Address each objection one by one. If one looks wrong to you, do not ignore it silently: push
   back in a comment with evidence (`file:line`) and explain why you are not applying it.
   Disagreeing with an argument is valid; staying quiet is not.
4. Commit and push to the SAME branch, then `$CI_CMD` green. It goes after the push because the
   commit status is attached to HEAD. Comment on the PR what you changed for each objection, point
   by point.
5. If you cannot resolve something, say so explicitly in the comment and push whatever you did get
   done. Finishing silently is the worst outcome.

There is a limit on review rounds. Once it is spent the PR stops producing work entirely and waits
for a human, so a round wasted on silence is a round nobody gets back.
