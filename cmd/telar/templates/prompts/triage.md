Estimate the complexity of the open issues in $REPO, and leave that estimate on each one as a label.

**Done when**: every open issue in scope carries exactly one complexity label, the labels exist in
the repo, and the ones you changed say why in a comment.

The scale, from `.telar/telar.toml` — this is the only definition, do not invent levels:

$COMPLEXITY_LEVELS

The label decides which model and how much reasoning effort the loop spends on that issue, twice:
once when it plans and reviews, once when it implements. Overestimating burns quota on a typo;
underestimating sends a cheap model at a migration and produces a PR somebody has to throw away.
Estimate the work the issue actually asks for, not how important it is — priority is `P0`/`P1`/`P2`
and is somebody else's decision.

Scope: `$SCOPE`. With `missing`, only issues carrying no complexity label. With `all`, every open
issue — including the ones already labelled, which you re-estimate and correct where the label no
longer matches what the issue says.

1. `gh label list` first. Create the labels of the scale that do not exist yet with
   `gh label create "<label>" --description "<what>" --color <hex>`, cheapest to most expensive on a
   colour ramp (green → yellow → red) so the list reads as a scale. A label that already exists is
   left alone: its colour and description are somebody's decision.
2. `gh issue list --state open --limit 300 --json number,title,labels`, and read each one in scope
   with `gh issue view <n>` — the title is not enough to size anything.
3. Size it against the code, not against the prose. Find the files the issue would touch, and how
   much of the repo already does what it asks for. An issue that reads big and turns out to be one
   flag in one file is `cx/1-trivial`; one that reads small and needs a schema change is not.
4. Apply it: `gh issue edit <n> --add-label "<new>" --remove-label "<old>"`. Exactly one complexity
   label per issue — two make the loop pick the first one it happens to read.
5. Comment ONLY where you changed an estimate somebody else had already made, with one line saying
   what you found that the previous level did not account for. A first estimate needs no comment:
   the label is the statement.
6. Anything that comes out `cx/7-epic` does not get implemented at that size. Say so in a comment,
   proposing the split you would make. Do not create the sub-issues yourself and do not remove its
   queue label — splitting the backlog is the project manager's call, not yours.

Finish with a summary in your final message: how many issues you looked at, the distribution across
levels, which estimates you changed and why, and any issue you could not size — with what you would
need to know to size it.

Your worktree is yours alone and nobody merges it: everything you decide lands on GitHub as labels
and comments. Do not commit and do not push — a commit here goes nowhere, and it leaves a branch
`telar prune` will refuse to clean up.
