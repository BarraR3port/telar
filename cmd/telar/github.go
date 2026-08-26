package main

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type Check struct {
	Context    string `json:"context"`
	Name       string `json:"name"`
	State      string `json:"state"`
	Conclusion string `json:"conclusion"`
}

type Commit struct {
	CommittedDate string `json:"committedDate"`
}

type Comment struct {
	Body      string `json:"body"`
	CreatedAt string `json:"createdAt"`
}

type Label struct {
	Name string `json:"name"`
}

type PR struct {
	Number            int       `json:"number"`
	Title             string    `json:"title"`
	HeadRefName       string    `json:"headRefName"`
	IsDraft           bool      `json:"isDraft"`
	Commits           []Commit  `json:"commits"`
	Comments          []Comment `json:"comments"`
	StatusCheckRollup []Check   `json:"statusCheckRollup"`
	// MERGEABLE, CONFLICTING or UNKNOWN. GitHub computes it lazily: the first read of a PR it has
	// not tested yet answers UNKNOWN, and only asking again gets a real answer. Only CONFLICTING
	// ever means conflict — treating UNKNOWN as one sends an agent to resolve nothing.
	Mergeable string `json:"mergeable"`
}

type Issue struct {
	Number int     `json:"number"`
	Title  string  `json:"title"`
	Labels []Label `json:"labels"`
}

// gh's stderr is the only thing that tells "no network" from "no permission" from "no keychain",
// and unattended it is the only thing you will get to read. A bare error diagnoses nothing.
func gh(args ...string) ([]byte, error) {
	out, _, err := ghRun(args...)
	return out, err
}

// ghRun hands back what gh wrote to stderr even when it succeeded, which is where gh reports the
// state it FOUND rather than the work it did: "was already merged", on exit 0. Without that line
// there is no way to tell a merge this call performed from one it only found done.
func ghRun(args ...string) ([]byte, string, error) {
	var errb strings.Builder
	c := exec.Command("gh", args...)
	c.Stderr = &errb
	out, err := c.Output()
	said := strings.TrimSpace(errb.String())
	if err != nil {
		return nil, said, fmt.Errorf("gh %s: %s", strings.Join(args, " "), said)
	}
	return out, said, nil
}

func ghJSON(into any, args ...string) error {
	out, err := gh(args...)
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(out))) == 0 {
		return nil
	}
	return json.Unmarshal(out, into)
}

// No --limit on purpose: gh's default (30) is as many PRs as this query can carry. Asking for 100
// with these fields exceeds GitHub's GraphQL node limit and the whole call fails with
// "it is requesting up to 1,000,000 possible nodes".
func OpenPRs(repo string) ([]PR, error) {
	var prs []PR
	err := ghJSON(&prs, "pr", "list", "--repo", repo, "--state", "open",
		"--json", "number,title,headRefName,isDraft,commits,comments,statusCheckRollup,mergeable")
	return prs, err
}

// The whole open backlog in one call, and the queue filtered out of it here: two queries —one for
// the ready issues, one for the rest— are two different instants, and an issue relabelled between
// them lands in both lists or in neither. Unlike OpenPRs, --limit is safe: three scalar fields per
// issue come nowhere near the GraphQL node limit that breaks the PR query.
func OpenIssues(repo string) ([]Issue, error) {
	var issues []Issue
	err := ghJSON(&issues, "issue", "list", "--repo", repo, "--state", "open", "--limit", "300",
		"--json", "number,title,labels")
	return issues, err
}

// RepoTouched is the cheap half of reading GitHub: a mark that changes whenever anything happens to
// an issue or a pull request, in ONE REST call that costs no GraphQL points at all. The two queries
// above are billed in points —`commits`, `comments` and `statusCheckRollup` are nested connections,
// and polling them every 15 seconds once drank the whole hourly budget— so the loop asks this first
// and only pays for the real read when the answer moves.
//
// REST's issue list carries the pull requests too, which is why one call covers both queries. Sorted
// by update and asked one item deep, the newest item IS the mark; `state=all` keeps a merge from
// moving it backwards onto a value the loop had already seen, and the number rides along because two
// items can share a timestamp to the second.
//
// What it does NOT see is a commit status: a check turning green is written to the commit, not to
// the pull request, and leaves `updated_at` exactly where it was. So this may only ever bring the
// real read FORWARD — `pollEvery` stays the ceiling, and that is what still catches a gate that
// went green with nothing else happening.
func RepoTouched(repo string) (string, error) {
	var items []struct {
		Number    int    `json:"number"`
		UpdatedAt string `json:"updated_at"`
	}
	err := ghJSON(&items, "api", "repos/"+repo+"/issues?state=all&sort=updated&direction=desc&per_page=1")
	if err != nil || len(items) == 0 {
		return "", err
	}
	return fmt.Sprintf("%s#%d", items[0].UpdatedAt, items[0].Number), nil
}

// FullIssue is one issue with everything a human reads on GitHub, the body included. It is a type
// of its own so that the body never reaches the list query: `OpenIssues` asks for the whole open
// backlog in one call, and a body is the one field with no ceiling on its size.
type FullIssue struct {
	Number int     `json:"number"`
	Title  string  `json:"title"`
	Body   string  `json:"body"`
	Labels []Label `json:"labels"`
	State  string  `json:"state"`
	URL    string  `json:"url"`
	Author struct {
		Login string `json:"login"`
	} `json:"author"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	Comments  []Comment `json:"comments"`
}

// One issue read whole, asked for by number and only when somebody opens it.
func ReadIssue(repo string, number int) (FullIssue, error) {
	var is FullIssue
	if err := ghJSON(&is, "issue", "view", strconv.Itoa(number), "--repo", repo,
		"--json", "number,title,body,labels,state,url,author,createdAt,updatedAt,comments"); err != nil {
		return FullIssue{}, err
	}
	// ghJSON is silent when gh writes nothing at all, and an empty panel would not say why it is
	// empty. The number is what came back, so it is also the check.
	if is.Number == 0 {
		return FullIssue{}, fmt.Errorf("gh said nothing about issue %d in %s", number, repo)
	}
	return is, nil
}

// The three writes telar makes on a human's behalf rather than an agent's. They carry no comment
// and no explanation: an agent writing to an issue is telling you what it decided, and these are
// you deciding, on an issue you already have open in front of you.
//
// gh fails the WHOLE edit when told to remove a label the issue does not carry, so the caller reads
// the issue first and sends only what is really there.
func EditIssueLabels(repo string, number int, add, remove []string) error {
	args := []string{"issue", "edit", strconv.Itoa(number), "--repo", repo}
	for _, l := range add {
		args = append(args, "--add-label", l)
	}
	for _, l := range remove {
		args = append(args, "--remove-label", l)
	}
	_, err := gh(args...)
	return err
}

// The reason is GitHub's own vocabulary — completed | not planned | duplicate — and it is what the
// timeline shows. telar only ever closes one way: a human said this is not going to be done.
func CloseIssue(repo string, number int, reason string) error {
	_, err := gh("issue", "close", strconv.Itoa(number), "--repo", repo, "--reason", reason)
	return err
}

func ReopenIssue(repo string, number int) error {
	_, err := gh("issue", "reopen", strconv.Itoa(number), "--repo", repo)
	return err
}

func withLabel(issues []Issue, label string) []Issue {
	var out []Issue
	for _, is := range issues {
		if hasLabel(is, label) {
			out = append(out, is)
		}
	}
	return out
}

func hasLabel(is Issue, label string) bool {
	for _, l := range is.Labels {
		if l.Name == label {
			return true
		}
	}
	return false
}

func PostStatus(repo, sha, state, context, description string) error {
	_, err := gh("api", "repos/"+repo+"/statuses/"+sha, "-X", "POST",
		"-f", "state="+state, "-f", "context="+context, "-f", "description="+description)
	return err
}

// The error is not swallowed into a false: "not merged" and "I could not ask" send prune in
// opposite directions, and gh answers the second one every time GitHub rate-limits the loop —
// which is exactly when the daemon restarts and prunes. Reported as false and the caller deletes
// nothing and says nothing; the worktrees pile up in silence.
func PRMerged(repo, branch string) (bool, error) {
	var prs []PR
	if err := ghJSON(&prs, "pr", "list", "--repo", repo, "--head", branch,
		"--state", "merged", "--limit", "1", "--json", "number"); err != nil {
		return false, err
	}
	return len(prs) > 0, nil
}

// MergePR is the loop's terminal step, and telar runs it itself: a merge is one API call with no
// judgement left in it, and leaving it to the agent that approved meant the PR only landed if that
// turn survived long enough to type the command. Measured on #257: approved at 14:55, still open at
// 21:00, re-reviewed twice and talked back down to CHANGES.
//
// `--repo` keeps gh remote-only, which is what makes `--delete-branch` safe here: from a task
// worktree the local half of that flag aborts with "'main' is already used by worktree at …". The
// local branch and its tree are prune's, and it already knows how to reach them.
// The bool is whether this call is what merged it. The loop reaches here twice on purpose and
// cannot help it: GitHub's own PR list went on answering `open` for three seconds after #258 landed,
// so the dispatcher asked for the merge it had just been given. gh does the right thing —"was
// already merged", exit 0, nothing merged twice— and the only casualty was the log, which announced
// a merge that had not happened on a line somebody reads hours later to find out what the loop did.
func MergePR(repo, number string) (bool, error) {
	_, said, err := ghRun("pr", "merge", number, "--repo", repo, "--squash", "--delete-branch")
	if err != nil {
		return false, err
	}
	return !strings.Contains(said, "already merged"), nil
}

func DetectRepo() string {
	var r struct {
		NameWithOwner string `json:"nameWithOwner"`
	}
	out, err := gh("repo", "view", "--json", "nameWithOwner")
	if err != nil || json.Unmarshal(out, &r) != nil {
		return ""
	}
	return r.NameWithOwner
}
