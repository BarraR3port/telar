package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Job is one dispatchable unit of work: a role with its variables, on a branch.
type Job struct {
	Role   string            `json:"role"`
	ID     string            `json:"id"`
	Branch string            `json:"branch"`
	Vars   map[string]string `json:"vars"`
}

// Exclusion is per branch, not a global lock: that is what allows N runs at once.
// Roles that don't hang off a branch are excluded against themselves.
func (j Job) Key() string {
	if j.Branch != "" {
		return j.Branch
	}
	return j.Role
}

type Input struct {
	PRs            []PR
	Issues         []Issue
	BranchesWithPR map[string]bool
	Busy           map[string]bool
	Attempts       map[string]int
	Rounds         map[string]int

	ManagerRanToday    bool
	ResearchedThisWeek bool
	Day                string
	Week               string

	// The PR numbers telar has already merged, which GitHub may still be listing as open. The
	// dispatcher cannot see that on its own: a merged PR looks exactly like the approved, green one
	// it was a second earlier, and asking for the merge again is the one job that ends without
	// changing anything the next tick can see. The daemon keeps the set — see markMerged.
	Merged map[string]bool

	CIContext     string
	RequestLabel  string
	VerdictPrefix string
	Approved      string
	MaxAttempts   int
	MaxRounds     int
	MaxInFlight   int
	// The labels that mean "this is how big the work is". The dispatcher does not know what any of
	// them costs — it only carries the one an issue wears into the job, and the config turns it into
	// a model.
	ComplexityLabels map[string]bool
}

// Dispatch returns, in priority order, every job that is due right now.
// Finish what was started before starting anything new.
func Dispatch(in Input) []Job {
	var jobs []Job
	cx := complexityByBranch(in)
	add := func(j Job) {
		if in.Busy[j.Key()] {
			return
		}
		if label := cx[j.Branch]; label != "" && j.Vars != nil {
			j.Vars["COMPLEXITY"] = label
		}
		jobs = append(jobs, j)
	}

	for _, pr := range in.PRs {
		if pr.IsDraft {
			continue
		}
		n := strconv.Itoa(pr.Number)
		// A PR this loop has already landed. GitHub goes on listing a squash merge as open for
		// several seconds, and the world the dispatcher reads is a poll behind on top of that: #278
		// was merged at 05:57:19 and dispatched to be merged again eight seconds later, and once a
		// second after that until the API caught up. Nothing on a merged PR is due — not the review,
		// not the gate, and least of all the merge. It stays in `PRs` on purpose: its branch still
		// holds the slot its issue is occupying until GitHub says otherwise.
		if in.Merged[n] {
			continue
		}
		branch := pr.HeadRefName
		v, verdictAt := verdict(pr, in.VerdictPrefix)
		wantsChanges := v != "" && v != in.Approved
		ci := ciState(pr, in.CIContext)
		protected := protectedBranch(branch)

		switch {
		// A conflicting PR is dead until somebody rebuilds it: the CI can be green and the reviewer
		// can approve, and the merge still fails. So it comes before everything else on the branch —
		// there is no point reviewing a diff that cannot land. It shares auto-fix-ci's attempt
		// counter on purpose: both mean "this branch is stuck", and one cap is enough to stop a
		// conflict nobody can resolve from looping forever.
		case pr.Mergeable == "CONFLICTING":
			// Once the attempts are spent the PR stops here rather than falling through: everything
			// below ends at a merge GitHub is going to refuse, and cto-review would burn a full
			// review on a diff that cannot land. It stays visible in `telar status`, for a human.
			if in.Attempts[branch] < in.MaxAttempts {
				add(Job{"resolve-conflicts", "merge-" + n, branch, map[string]string{"PR": n, "BRANCH": branch}})
			}
		case wantsChanges && verdictAt > lastCommit(pr) && in.Rounds[branch] < in.MaxRounds:
			add(Job{"address-review", "pr-" + n, branch, map[string]string{"PR": n, "BRANCH": branch}})
		case ci == "red" && in.Attempts[branch] < in.MaxAttempts:
			add(Job{"auto-fix-ci", "fix-" + n, branch, map[string]string{"PR": n, "BRANCH": branch}})
		case ci == "missing":
			add(Job{"ci", "ci-" + n, branch, map[string]string{"PR": n, "BRANCH": branch}})
		// Reaching here with a verdict means the branch has commits the verdict never saw, so this is
		// never the ping-pong: it is the review of work that has already been done. That holds when
		// the rounds are spent too, and it used to be cut off there — which threw away the last round
		// of the three somebody paid for and left a finished PR sitting in `given up` forever, with
		// its objections addressed and nobody coming to look. It cannot loop: a verdict published
		// here is newer than the last commit, and with the rounds spent nothing is left to push.
		case ci == "green" && (v == "" || verdictAt < lastCommit(pr)):
			add(Job{"cto-review", "cto-" + n, branch, map[string]string{
				"PR": n, "BRANCH": branch, "PROTECTED": strconv.FormatBool(protected),
			}})
		// Approved, green and still open: the merge the verdict promised. `merge` is not a role but a
		// command — telar makes the API call itself, on the tick after the verdict. It used to be the
		// reviewing agent's last step, and an approval only landed if that turn survived long enough
		// to type it; the recovery for one that did not was ANOTHER full review, which is how #257
		// was approved at 14:55 and talked back down to CHANGES by 15:12.
		//
		// Not for the protected branches: not merging is the whole point there. Capped by the same
		// counter as conflicts and CI, for the same reason — all three mean "this branch is stuck",
		// and a merge GitHub will never allow must stop being asked for.
		case ci == "green" && v == in.Approved && !protected && in.Attempts[branch] < in.MaxAttempts:
			add(Job{"merge", "land-" + n, branch, map[string]string{"PR": n, "BRANCH": branch}})
		}
	}

	// The cap is on work IN FLIGHT, not on labels: `ready` is the queue and may hold any number of
	// issues. A PR that doesn't come from an issue —the researcher's branch, release-please— takes
	// no slot.
	slots := in.MaxInFlight - inFlight(in)
	issues := append([]Issue(nil), in.Issues...)
	sort.SliceStable(issues, func(i, j int) bool { return before(issues[i], issues[j], in.RequestLabel) })
	for _, is := range issues {
		if slots <= 0 {
			break
		}
		n := strconv.Itoa(is.Number)
		// BRANCH even though it doesn't exist yet: without it the role falls back to the PRIMARY
		// worktree —the human's working tree— and the agent ends up creating its branch and
		// committing there.
		branch := IssueBranch(n)
		if in.BranchesWithPR[branch] || in.Busy[branch] {
			continue
		}
		vars := map[string]string{"ISSUE": n, "TITLE": is.Title, "BRANCH": branch}
		if label := cx[branch]; label != "" {
			vars["COMPLEXITY"] = label
		}
		jobs = append(jobs, Job{"auto-implement", "issue-" + n, branch, vars})
		slots--
	}

	// The manager reads the repo and writes to GitHub; it never commits. It still gets a branch of
	// its own, because a job with no branch resolves to the primary worktree — YOUR working tree —
	// and telar used to open its session right on top of yours. Dated like the researcher's: the
	// tree comes off an up-to-date base every day, and `prune` clears the old one.
	if !in.ManagerRanToday {
		branch := ManagerBranch(in.Day)
		add(Job{"project-manager", "pm", branch, map[string]string{"BRANCH": branch}})
	}

	// Last in the queue: looking outward is never more urgent than closing what's already open.
	// The branch carries the week because the researcher is the only role that doesn't hang off an
	// issue: with a fixed name, the next run would collide with the previous one's branch, already
	// merged and deleted on the remote, and there'd be nothing to check out.
	branch := ResearchBranch(in.Week)
	if !in.ResearchedThisWeek && !in.BranchesWithPR[branch] {
		add(Job{"researcher", "research-" + in.Week, branch, map[string]string{"BRANCH": branch}})
	}
	return jobs
}

// protectedBranch is a branch telar reviews and never merges: release-please owns the release PR,
// and a human tags the release by merging it. It is a predicate rather than a literal in the switch
// above because the board has to say so too — a PR sitting approved and green forever is the loop
// working as intended there, and a client that did not know would report it as a merge overdue.
func protectedBranch(branch string) bool { return strings.HasPrefix(branch, "release-please") }

// The dated branches the branchless roles work on. They live here, next to the dispatcher that
// invents them, so that launching one of these roles by hand lands on the same tree the queue would
// have given it: a job with no branch resolves to the PRIMARY worktree — yours — and the agent
// commits there.
func ManagerBranch(day string) string   { return "claude/pm-" + day }
func ResearchBranch(week string) string { return "claude/research-" + week }
func TriageBranch(day string) string    { return "claude/triage-" + day }
func IssueBranch(number string) string  { return "claude/issue-" + number }

// JobID mirrors the ids the dispatcher writes above, for the same job launched by hand. An id names
// the log file and is what `telar kill` and the history are read by, so a role a human started
// should not answer to a different name than the same role started by the queue.
// `TestJobIDMatchesTheDispatcher` is what keeps the two in step.
func JobID(role, branch string, vars map[string]string) string {
	if n := vars["PR"]; n != "" {
		switch role {
		case "cto-review":
			return "cto-" + n
		case "address-review":
			return "pr-" + n
		case "auto-fix-ci":
			return "fix-" + n
		case "resolve-conflicts":
			return "merge-" + n
		case "ci":
			return "ci-" + n
		case "merge":
			return "land-" + n
		}
	}
	if role == "auto-implement" && vars["ISSUE"] != "" {
		return "issue-" + vars["ISSUE"]
	}
	if role == "project-manager" {
		return "pm"
	}
	if branch == "" {
		return role
	}
	if rest, ok := strings.CutPrefix(branch, "claude/"); ok {
		return rest
	}
	return role + "-" + strings.ReplaceAll(branch, "/", "-")
}

// What a role needs from whoever launches it by hand. The dispatcher builds these jobs itself and
// knows the roles by name, so the table belongs beside it rather than in the config: a role telar
// does not dispatch is one it has nothing to say about.
func RoleWants(role string) []string {
	switch role {
	case "auto-implement":
		return []string{"ISSUE"}
	case "cto-review", "address-review", "auto-fix-ci", "resolve-conflicts", "ci", "merge":
		return []string{"PR"}
	}
	return []string{}
}

// complexityByBranch maps every branch whose work was estimated to the label carrying the estimate.
// The estimate lives on the issue, and the branch is what a job is dispatched on: that is what
// carries it to the PR's own roles —reviewing, fixing its CI, addressing its review— without asking
// GitHub for the PR's labels, a field that has already blown the node limit of that query once.
//
// An issue that lost its queue label, or was closed, stops being read: its PR falls back to the
// role's own model, which is what the loop did before any of this existed.
func complexityByBranch(in Input) map[string]string {
	if len(in.ComplexityLabels) == 0 {
		return nil
	}
	out := map[string]string{}
	for _, is := range in.Issues {
		for _, l := range is.Labels {
			if in.ComplexityLabels[l.Name] {
				out["claude/issue-"+strconv.Itoa(is.Number)] = l.Name
				break
			}
		}
	}
	return out
}

func inFlight(in Input) int {
	n := 0
	for _, p := range in.PRs {
		if strings.HasPrefix(p.HeadRefName, "claude/issue-") {
			n++
		}
	}
	// A live auto-implement run has no PR yet, but its slot is already spent.
	for branch, busy := range in.Busy {
		if busy && strings.HasPrefix(branch, "claude/issue-") && !in.BranchesWithPR[branch] {
			n++
		}
	}
	return n
}

// Queue order: what a human asked for first, then priority, then oldest wins.
func before(a, b Issue, requestLabel string) bool {
	pa, pb := rank(a, requestLabel), rank(b, requestLabel)
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] < pb[i]
		}
	}
	return false
}

func rank(is Issue, requestLabel string) [3]int {
	labels := map[string]bool{}
	for _, l := range is.Labels {
		labels[l.Name] = true
	}
	priority := 3
	for i, p := range []string{"P0", "P1", "P2"} {
		if labels[p] {
			priority = i
			break
		}
	}
	requested := 1
	if labels[requestLabel] {
		requested = 0
	}
	return [3]int{requested, priority, is.Number}
}

// Anything that is not the configured "approved" word counts as a request for changes: the
// fail-safe side. A verdict the reviewer mistyped holds the PR instead of merging it.
func verdict(pr PR, prefix string) (string, string) {
	for i := len(pr.Comments) - 1; i >= 0; i-- {
		c := pr.Comments[i]
		first, _, _ := strings.Cut(strings.TrimSpace(c.Body), "\n")
		if v, ok := strings.CutPrefix(first, prefix); ok {
			return strings.ToUpper(strings.TrimSpace(v)), c.CreatedAt
		}
	}
	return "", ""
}

// Only our own commit status counts; GitHub Actions checks are ignored on purpose. When Actions
// can't start a job for billing reasons it marks it FAILURE exactly as if the code were broken
// ("The job was not started because recent account payments have failed"), and reading that as a
// red CI sent auto-fix-ci off to fix healthy code, burning one of its three attempts. The authority
// is the gate that actually ran: `ci_context`.
func ciState(pr PR, context string) string {
	var ours []Check
	for _, c := range pr.StatusCheckRollup {
		name := c.Context
		if name == "" {
			name = c.Name
		}
		if name == context {
			ours = append(ours, c)
		}
	}
	if len(ours) == 0 {
		return "missing"
	}
	last := ours[len(ours)-1]
	result := last.State
	if result == "" {
		result = last.Conclusion
	}
	switch strings.ToUpper(result) {
	case "FAILURE", "ERROR":
		return "red"
	case "PENDING", "", "EXPECTED":
		return "running"
	}
	return "green"
}

func lastCommit(pr PR) string {
	if len(pr.Commits) == 0 {
		return ""
	}
	return pr.Commits[len(pr.Commits)-1].CommittedDate
}

func (j Job) String() string {
	var kv []string
	for _, k := range sortedKeys(j.Vars) {
		kv = append(kv, fmt.Sprintf("%s=%s", k, j.Vars[k]))
	}
	return strings.TrimSpace(fmt.Sprintf("%s → %s %s", j.Role, j.ID, strings.Join(kv, " ")))
}

func sortedKeys(m map[string]string) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
