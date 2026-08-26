PR #$PR (`$BRANCH`) conflicts with `$BASE` and cannot be merged.

**Done when**: `$BRANCH` carries `$BASE` merged into it with every conflict resolved, `$CI_CMD` is
green on the new HEAD, it is pushed, and the PR says what you had to decide.

You write this one yourself. A conflict is a question about intent, and the answer is in the two
diffs; a second agent would only have to read them again.

1. `git fetch origin` and `git merge origin/$BASE`. Merge, never rebase: this branch is already
   published and other roles of this loop read its commits by date. A rebase rewrites them all.
2. For each conflicting file, read BOTH sides before touching anything — `git log --merge -p <file>`
   shows the commits in dispute. The question is never "which side wins" but "what were the two
   changes trying to do, and what does the file look like with both".
3. Resolve it by hand. Never `--ours` or `--theirs` over a whole file: they are how you silently
   delete somebody's work. If two changes are genuinely incompatible, keep the one from `$BASE` —
   it is already merged and other people build on it — and say so in the PR comment.
4. A resolution that compiles is not a resolution that is correct. Run `$CI_CMD` and read what it
   says: the merge can leave a call site pointing at a signature the other side changed, and no
   conflict marker warns you about that.
5. Commit the merge, push to `$BRANCH`, and comment on the PR: which files conflicted, what you
   decided in each one, and anything you kept from one side at the expense of the other.

If you cannot resolve it — the two sides changed the same thing for reasons that contradict each
other — do NOT push a half-merge. `git merge --abort`, comment on the PR with what conflicts, what
each side wanted and what you would need to know to decide, and stop. A human closes it. Your
attempt is spent either way, and a broken branch is worse than a conflicting one.
