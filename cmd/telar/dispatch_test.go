package main

import (
	"strconv"
	"testing"
)

// These cases are the test suite of the shell-and-python loop this tool replaces, ported over.
// Each one documents a decision that cost something the first time around.

const testCIContext = "local CI"

var (
	green   = []Check{{Context: testCIContext, State: "SUCCESS"}}
	red     = []Check{{Context: testCIContext, State: "FAILURE"}}
	running = []Check{{Context: testCIContext, State: "PENDING"}}
	// An Actions job that never started for billing reasons arrives as FAILURE and must not count.
	brokenActions = []Check{{Name: "Format, lint and types", Conclusion: "FAILURE"}}

	changes  = Comment{"VERDICT: CHANGES\nthis is missing", "2026-01-02T00:00:00Z"}
	approved = Comment{"VERDICT: APPROVED", "2026-01-02T00:00:00Z"}
)

type prOpts struct {
	checks    []Check
	commits   string
	comments  []Comment
	branch    string
	draft     bool
	mergeable string
}

func pr(n int, o prOpts) PR {
	if o.checks == nil {
		o.checks = green
	}
	if o.mergeable == "" {
		o.mergeable = "MERGEABLE"
	}
	if o.commits == "" {
		o.commits = "2026-01-01T00:00:00Z"
	}
	if o.branch == "" {
		o.branch = "claude/issue-" + strconv.Itoa(n)
	}
	return PR{
		Number:            n,
		HeadRefName:       o.branch,
		IsDraft:           o.draft,
		Commits:           []Commit{{o.commits}},
		Comments:          o.comments,
		StatusCheckRollup: o.checks,
		Mergeable:         o.mergeable,
	}
}

func issue(n int, labels ...string) Issue {
	is := Issue{Number: n, Title: "issue " + strconv.Itoa(n)}
	for _, l := range labels {
		is.Labels = append(is.Labels, Label{l})
	}
	return is
}

type tweak func(*Input)

func managerRan(in *Input)    { in.ManagerRanToday = true }
func notResearched(in *Input) { in.ResearchedThisWeek = false; in.Week = "2026-W32" }

func rounds(n int) tweak   { return spend(func(in *Input) map[string]int { return in.Rounds }, n) }
func attempts(n int) tweak { return spend(func(in *Input) map[string]int { return in.Attempts }, n) }

func spend(which func(*Input) map[string]int, n int) tweak {
	return func(in *Input) {
		for _, p := range in.PRs {
			which(in)[p.HeadRefName] = n
		}
	}
}

func withPRs(bs ...string) tweak { return func(in *Input) { in.BranchesWithPR = set(bs) } }
func busy(bs ...string) tweak    { return func(in *Input) { in.Busy = set(bs) } }
func merged(ns ...string) tweak  { return func(in *Input) { in.Merged = set(ns) } }

func set(ss []string) map[string]bool {
	m := map[string]bool{}
	for _, s := range ss {
		m[s] = true
	}
	return m
}

func input(prs []PR, issues []Issue, tweaks ...tweak) Input {
	in := Input{
		PRs: prs, Issues: issues,
		BranchesWithPR:     map[string]bool{},
		Busy:               map[string]bool{},
		Attempts:           map[string]int{},
		Rounds:             map[string]int{},
		ResearchedThisWeek: true,
		Day:                "0000-00-00",
		Week:               "0000-W00",
		CIContext:          testCIContext,
		RequestLabel:       "request",
		VerdictPrefix:      "VERDICT:",
		Approved:           "APPROVED",
		MaxAttempts:        3,
		MaxRounds:          3,
		MaxInFlight:        4,
		ComplexityLabels:   set([]string{"cx/1-trivial", "cx/6-xlarge"}),
	}
	for _, t := range tweaks {
		t(&in)
	}
	return in
}

func TestDispatch(t *testing.T) {
	queue := make([]Issue, 0, 10)
	for n := 20; n < 30; n++ {
		queue = append(queue, issue(n))
	}
	// Work in flight: a PR whose gate is still running is the one state that holds a slot and asks
	// for nothing. These used to be approved PRs, which is what an in-flight PR looked like before
	// an approved one that never merged became work of its own — see "approved and still open".
	flying := make([]PR, 0, 4)
	flyingBranches := make([]string, 0, 4)
	for n := 1; n < 5; n++ {
		p := pr(n, prOpts{checks: running})
		flying = append(flying, p)
		flyingBranches = append(flyingBranches, p.HeadRefName)
	}
	// A PR that doesn't come from an issue —research, a release— takes no slot.
	foreign := []PR{
		pr(90, prOpts{branch: "claude/research-2026-W32", checks: running}),
		pr(91, prOpts{branch: "release-please--branches--main", comments: []Comment{approved}}),
	}
	spent := pr(1, prOpts{commits: "2026-01-03T00:00:00Z", comments: []Comment{changes}})

	cases := []struct {
		name  string
		in    Input
		role  string // "" = nothing to do
		id    string
		vars  map[string]string
		total int // 0 = not checked
	}{
		{name: "unaddressed changes verdict", role: "address-review",
			in: input([]PR{pr(1, prOpts{comments: []Comment{changes}})}, nil)},
		{name: "a push after the verdict already addressed it", role: "cto-review",
			in: input([]PR{pr(1, prOpts{commits: "2026-01-03T00:00:00Z", comments: []Comment{changes}})}, nil)},
		{name: "spent rounds stop the ping-pong", role: "",
			in: input([]PR{pr(1, prOpts{comments: []Comment{changes}})}, nil, rounds(3), managerRan)},
		// The rounds cap what telar may PUSH, not what it may look at. A branch whose objections
		// were addressed has commits nobody reviewed, and refusing to review them was throwing away
		// the last of the three rounds that were paid for: measured on #257, three rounds spent, the
		// work done and pushed, and the PR sat in `given up` with nothing coming for it.
		{name: "spent rounds still get the review the last push earned", role: "cto-review",
			in: input([]PR{spent}, nil, rounds(3), managerRan)},
		{name: "with rounds left a later push is reviewed again", role: "cto-review",
			in: input([]PR{spent}, nil, rounds(1))},
		{name: "an approved verdict does not count as spent", role: "cto-review",
			in: input([]PR{pr(1, prOpts{commits: "2026-01-03T00:00:00Z", comments: []Comment{approved}})},
				nil, rounds(3))},
		{name: "a conflicting PR is rebuilt before it is reviewed", role: "resolve-conflicts",
			id: "merge-1", vars: map[string]string{"PR": "1", "BRANCH": "claude/issue-1"},
			in: input([]PR{pr(1, prOpts{mergeable: "CONFLICTING"})}, nil)},
		// GitHub computes mergeability lazily and answers UNKNOWN until it has tested the merge.
		// Reading that as a conflict sends an agent to resolve a branch that merges cleanly.
		{name: "UNKNOWN mergeability is not a conflict", role: "cto-review",
			in: input([]PR{pr(1, prOpts{mergeable: "UNKNOWN"})}, nil)},
		{name: "a conflict outranks a changes verdict: the diff cannot land either way",
			role: "resolve-conflicts",
			in:   input([]PR{pr(1, prOpts{mergeable: "CONFLICTING", comments: []Comment{changes}})}, nil)},
		{name: "spent attempts stop a conflict nobody can resolve", role: "",
			in: input([]PR{pr(1, prOpts{mergeable: "CONFLICTING"})}, nil, attempts(3), managerRan)},
		{name: "red CI", role: "auto-fix-ci",
			in: input([]PR{pr(2, prOpts{checks: red})}, nil)},
		{name: "spent attempts stop the PR from producing work", role: "",
			in: input([]PR{pr(2, prOpts{checks: red})}, nil, attempts(3), managerRan)},
		{name: "no checks at all", role: "ci",
			in: input([]PR{pr(3, prOpts{checks: []Check{}})}, nil)},
		{name: "a failed Actions job is not our CI", role: "ci",
			in: input([]PR{pr(3, prOpts{checks: brokenActions})}, nil)},
		{name: "broken Actions but our gate green means review", role: "cto-review",
			in: input([]PR{pr(3, prOpts{checks: append(append([]Check{}, brokenActions...), green...)})}, nil)},
		{name: "a running CI produces no work", role: "",
			in: input([]PR{pr(4, prOpts{checks: []Check{{Context: testCIContext, State: "PENDING"}}})}, nil, managerRan)},
		{name: "green and unreviewed", role: "cto-review",
			in: input([]PR{pr(5, prOpts{})}, nil)},
		// This case used to read "green and approved produces no work", on the assumption that an
		// approved PR is a merged PR a moment later — the reviewing agent's own last step. When that
		// moment did not arrive —the turn died between the verdict and the merge, or GitHub refused
		// it— the PR was approved, green, open and wanted by nobody. It is telar's own step now, and
		// an approved PR is one API call from gone.
		{name: "approved and green is merged by telar itself", role: "merge", id: "land-5",
			vars: map[string]string{"PR": "5"},
			in:   input([]PR{pr(5, prOpts{comments: []Comment{approved}})}, nil, managerRan)},
		// The merge is the one job that can end without changing anything the next tick can see, and
		// this is what it cost: PR #278 merged at 05:57:19, dispatched to be merged again at 05:57:27
		// —GitHub was still listing it open, and the snapshot was a poll behind on top of that— and
		// once a second from then on, each lap reaching gh's "was already merged" and leaving no
		// trace. The world cannot tell a landed PR from the approved, green one it was a moment ago;
		// telar can, because it is what merged it.
		{name: "a PR telar has just merged is not asked for again", role: "",
			in: input([]PR{pr(5, prOpts{comments: []Comment{approved}})}, nil, managerRan, merged("5"))},
		// Nothing else on it either: a PR that has landed is not gated, rebuilt or reviewed while
		// GitHub catches up with it. Its CI is red because the base moved under a branch that no
		// longer exists.
		{name: "nothing else is dispatched on a merged PR either", role: "",
			in: input([]PR{pr(5, prOpts{checks: red}), pr(6, prOpts{})}, nil,
				managerRan, merged("5", "6"))},
		// The mark corrects one thing and not the world: a merged PR keeps its place until GitHub
		// stops listing it. Dropping it from the snapshot instead would free the slot it holds and
		// hand it to its own issue, whose branch was deleted with the merge.
		{name: "a merged PR still holds the slot it took", role: "",
			in: input(flying, queue, withPRs(flyingBranches...), managerRan, merged("1"))},
		// Not merging is the whole point of a release PR: re-dispatching one would review the same
		// release every half hour until a human got to it.
		{name: "an approved release is left for its human", role: "",
			in: input([]PR{pr(91, prOpts{branch: "release-please--branches--main",
				comments: []Comment{approved}})}, nil, managerRan)},
		// A merge GitHub will not allow —a branch protection, a required check nobody can satisfy—
		// is a stuck branch like any other, and it shares the counter with the other two.
		{name: "spent attempts stop asking for a merge that cannot happen", role: "",
			in: input([]PR{pr(5, prOpts{comments: []Comment{approved}})}, nil, attempts(3), managerRan)},
		// The review is the work, not a retry: it carries no counter of its own, or an ordinary
		// review would eat the attempts the CI needs.
		{name: "a review is dispatched with no merge flag of any kind", role: "cto-review",
			vars: map[string]string{"PROTECTED": "false"},
			in:   input([]PR{pr(5, prOpts{})}, nil, managerRan)},
		{name: "drafts are ignored", role: "",
			in: input([]PR{pr(6, prOpts{draft: true})}, nil, managerRan)},
		{name: "a release is reviewed but flagged not to merge", role: "cto-review",
			vars: map[string]string{"PROTECTED": "true"},
			in:   input([]PR{pr(7, prOpts{branch: "release-please--branches--main"})}, nil)},
		{name: "started work comes before new work", role: "auto-fix-ci",
			in: input([]PR{pr(8, prOpts{checks: red})}, []Issue{issue(9)})},
		{name: "a ready issue with no branch", role: "auto-implement", id: "issue-9",
			vars: map[string]string{"BRANCH": "claude/issue-9"},
			in:   input(nil, []Issue{issue(9)})},
		{name: "an issue whose branch already has a PR is not reimplemented", role: "project-manager",
			in: input(nil, []Issue{issue(9)}, withPRs("claude/issue-9"))},
		{name: "nothing to do", role: "",
			in: input(nil, nil, managerRan)},
		{name: "the in-flight cap holds the queue back", role: "",
			in: input(flying, queue, withPRs(flyingBranches...), managerRan)},
		{name: "when one merges the next in the queue enters, alone", role: "auto-implement", total: 1,
			in: input(flying[1:], queue, withPRs(flyingBranches[1:]...), managerRan)},
		{name: "PRs unrelated to an issue take no slot", role: "auto-implement", total: 1,
			in: input(append(append([]PR{}, foreign...), flying[1:]...), queue, managerRan)},
		{name: "queue: requested beats priority", role: "auto-implement",
			vars: map[string]string{"ISSUE": "31"},
			in:   input(nil, []Issue{issue(30, "P0"), issue(31, "request", "P2")})},
		{name: "queue: P0 beats P1 and P2", role: "auto-implement",
			vars: map[string]string{"ISSUE": "33"},
			in:   input(nil, []Issue{issue(32, "P2"), issue(33, "P0"), issue(34, "P1")})},
		{name: "queue: on a tie, the oldest wins", role: "auto-implement",
			vars: map[string]string{"ISSUE": "35"},
			in:   input(nil, []Issue{issue(36, "P1"), issue(35, "P1")})},
		{name: "queue: no priority goes last, not first", role: "auto-implement",
			vars: map[string]string{"ISSUE": "38"},
			in:   input(nil, []Issue{issue(37), issue(38, "P2")})},
		{name: "the researcher when it hasn't run this week", role: "researcher",
			id:   "research-2026-W32",
			vars: map[string]string{"BRANCH": "claude/research-2026-W32"},
			in:   input(nil, nil, managerRan, notResearched)},
		{name: "with its PR already open the job is to review it", role: "",
			in: input(nil, nil, managerRan, notResearched, withPRs("claude/research-2026-W32"))},
		{name: "the researcher comes after the manager", role: "project-manager",
			in: input(nil, nil, notResearched)},
		// A job with no branch resolves to the primary worktree, which is the human's. The manager
		// never commits, and it still gets a branch of its own for exactly that reason.
		{name: "the manager carries a branch, so it never lands on your tree", role: "project-manager",
			vars: map[string]string{"BRANCH": "claude/pm-0000-00-00"},
			in:   input(nil, nil)},
		{name: "the researcher comes after a ready issue", role: "auto-implement",
			in: input(nil, []Issue{issue(9)}, managerRan, notResearched)},
		{name: "the researcher comes after any live PR", role: "auto-fix-ci",
			in: input([]PR{pr(2, prOpts{checks: red})}, nil, managerRan, notResearched)},

		// What telar adds on top of the loop it replaces: a list, and per-branch exclusion.
		{name: "returns every due job, not just the first", role: "auto-fix-ci", total: 3,
			in: input([]PR{pr(2, prOpts{checks: red}), pr(3, prOpts{checks: []Check{}})},
				[]Issue{issue(9)}, managerRan)},
		{name: "a branch with a live run is not dispatched again", role: "ci", total: 1,
			in: input([]PR{pr(2, prOpts{checks: red}), pr(3, prOpts{checks: []Check{}})},
				nil, managerRan, busy("claude/issue-2"))},
		{name: "a live auto-implement run already spent its slot", role: "",
			in: input(flying[1:], queue, withPRs(flyingBranches[1:]...), managerRan,
				busy("claude/issue-20"))},

		// The estimate decides the model, so it has to reach the job. It is read off the issue and
		// carried by the branch: the PR's own roles never see the issue again.
		{name: "an estimated issue carries its size into the job", role: "auto-implement",
			vars: map[string]string{"COMPLEXITY": "cx/1-trivial"},
			in:   input(nil, []Issue{issue(9, "cx/1-trivial")})},
		{name: "an unestimated issue carries none: the role keeps its own model",
			role: "auto-implement", vars: map[string]string{"COMPLEXITY": ""},
			in: input(nil, []Issue{issue(9)})},
		{name: "the PR of an estimated issue is reviewed at the issue's size", role: "cto-review",
			vars: map[string]string{"COMPLEXITY": "cx/6-xlarge"},
			in:   input([]PR{pr(9, prOpts{})}, []Issue{issue(9, "cx/6-xlarge")}, managerRan)},
		{name: "a PR that comes from no issue has no size", role: "cto-review",
			vars: map[string]string{"COMPLEXITY": ""},
			in: input([]PR{pr(90, prOpts{branch: "release-please--branches--main"})},
				[]Issue{issue(9, "cx/6-xlarge")}, managerRan, busy("claude/issue-9"))},
		// Priority and size are different questions: a trivial P0 is still the next thing done.
		{name: "size does not reorder the queue", role: "auto-implement",
			vars: map[string]string{"ISSUE": "40", "COMPLEXITY": "cx/1-trivial"},
			in:   input(nil, []Issue{issue(39, "cx/6-xlarge", "P1"), issue(40, "cx/1-trivial", "P0")})},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Dispatch(c.in)
			if c.role == "" {
				if len(got) != 0 {
					t.Fatalf("expected nothing, got %v", got)
				}
				return
			}
			if len(got) == 0 {
				t.Fatalf("expected %s, got nothing", c.role)
			}
			if got[0].Role != c.role {
				t.Errorf("role: %s ≠ %s", got[0].Role, c.role)
			}
			if c.id != "" && got[0].ID != c.id {
				t.Errorf("id: %s ≠ %s", got[0].ID, c.id)
			}
			for k, v := range c.vars {
				if got[0].Vars[k] != v {
					t.Errorf("%s: %q ≠ %q", k, got[0].Vars[k], v)
				}
			}
			if c.total != 0 && len(got) != c.total {
				t.Errorf("%d jobs ≠ %d: %v", len(got), c.total, got)
			}
		})
	}
}

// JobID exists so that a role launched by hand answers to the same name as the same role launched
// by the queue: the id names its log file, and `telar kill` and the history are read by it. The two
// live in different functions, so this is what keeps them from drifting apart.
func TestJobIDMatchesTheDispatcher(t *testing.T) {
	in := Input{
		PRs: []PR{
			pr(1, prOpts{mergeable: "CONFLICTING"}),
			pr(2, prOpts{comments: []Comment{changes}}),
			pr(3, prOpts{checks: red}),
			pr(4, prOpts{checks: []Check{}}),
			pr(5, prOpts{}),
			pr(7, prOpts{comments: []Comment{approved}}),
		},
		Issues: []Issue{{Number: 6, Title: "something"}},
		// Seven, not six: the six PRs are all on issue branches and each one already spends a slot.
		MaxInFlight: 7, MaxAttempts: 3, MaxRounds: 3,
		CIContext: testCIContext, VerdictPrefix: "VERDICT:", Approved: "APPROVED",
		Day: "2026-01-02", Week: "2026-W01",
	}
	jobs := Dispatch(in)
	// A world built to dispatch one of everything. If this drops, the loop below is checking less
	// than it reads as checking.
	if len(jobs) != 9 {
		t.Fatalf("expected one job per role, got %d: %v", len(jobs), jobs)
	}
	for _, j := range jobs {
		if got := JobID(j.Role, j.Branch, j.Vars); got != j.ID {
			t.Errorf("%s: JobID gave %q, the dispatcher gave %q", j.Role, got, j.ID)
		}
	}
}

// The board and the dispatcher disagreed about how much work was in flight, because each counted it
// with its own arithmetic: the board counted PRs on issue branches, and the dispatcher also counted
// the auto-implement runs whose PR does not exist yet. With PR #258 open and issue-243 still being
// written, the app said one of four while the dispatcher was working with two — the one number a
// human reads to decide whether to queue more work, and it was not the one deciding anything.
func TestWorkInFlightCountsBranchesWithNoPRYet(t *testing.T) {
	in := Input{
		PRs:            []PR{pr(258, prOpts{branch: "claude/issue-226"})},
		Busy:           map[string]bool{"claude/issue-243": true},
		BranchesWithPR: map[string]bool{"claude/issue-226": true},
	}
	if got := inFlight(in); got != 2 {
		t.Errorf("in flight = %d, want the open PR and the issue still being written", got)
	}
	// The researcher's branch and release-please's are not issues and take no slot.
	in.PRs = append(in.PRs, pr(300, prOpts{branch: "release-please--branches--main"}))
	if got := inFlight(in); got != 2 {
		t.Errorf("in flight = %d: a PR that comes from no issue must not spend a slot", got)
	}
}
