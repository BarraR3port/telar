package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The super.engineering adapter. Everything in here is a workaround the shell loop paid for once;
// the comments say which.

type Item struct {
	ID        string `json:"id"`
	Path      string `json:"path"`
	Branch    string `json:"branch"`
	IsPrimary bool   `json:"is_primary"`
	// A string ("completion", …) or null, not a boolean: any non-empty value means the app wants
	// something from a human. Reading it as a bool made the whole workspace listing fail to parse.
	// It is not cleared when the session it was about ends, so it means nothing on its own — see
	// HasLiveAgent.
	Attention   string `json:"attention"`
	AgentStatus string `json:"agent_status"`
	// The PR of the worktree's branch, answered in the same call as the agent's status and dropped
	// on the floor until now. It is the only thing that tells a branch which is FINISHED from one
	// whose agent the app still reports as `working` — which it does indefinitely when a turn ends
	// without the app noticing: measured on a review that merged its PR and then held a slot for
	// hours. `state` is open | merged | closed.
	PR *struct {
		Number int    `json:"number"`
		State  string `json:"state"`
	} `json:"pr"`
	Diff struct {
		Additions int `json:"additions"`
		Deletions int `json:"deletions"`
	} `json:"diff"`
	Sessions []struct {
		Title string `json:"title"`
		State string `json:"state"`
	} `json:"sessions"`
}

// HasLiveAgent answers the only question telar asks the app's sidebar: is somebody's turn running
// in this worktree right now.
//
// NOT `agent_status != idle`, which is what it used to be. That field is the WORKTREE's status and
// only reads like an agent's: a tree whose PR is open and green answers `review` with no agent in
// it at all — no sessions, `sc agents list` empty. telar counted that as an agent it had not
// started, so claude/issue-223 held one of two slots and refused its own rebranch for half an hour
// after telar itself had closed that session, on a loop with nothing else to do.
//
// A session the app has not seen end is the thing that really holds a slot, and the app names it in
// `sessions` — including the one parked on a question, which stays non-idle until it is answered.
// `working` on the item is kept as the answer for a worktree the app lists with no sessions at all.
func (it Item) HasLiveAgent() bool {
	for _, s := range it.Sessions {
		if s.State != "" && s.State != "idle" {
			return true
		}
	}
	return len(it.Sessions) == 0 && it.AgentStatus == "working"
}

type Project struct {
	ProjectID             string `json:"project_id"`
	BlankWorktreeCreation string `json:"blank_worktree_creation"`
	Items                 []Item `json:"items"`
}

type workspaceTree struct {
	Workspaces []struct {
		ID       string `json:"id"`
		Sections []struct {
			Projects []Project `json:"projects"`
		} `json:"sections"`
	} `json:"workspaces"`
}

type Agent struct {
	Label          string `json:"label"`
	State          string `json:"state"`
	StableTargetID string `json:"stable_target_id"`
}

func sc(dir string, args ...string) ([]byte, error) {
	return scCtx(context.Background(), dir, args...)
}

func scCtx(ctx context.Context, dir string, args ...string) ([]byte, error) {
	c := exec.CommandContext(ctx, "sc", args...)
	c.Dir = dir
	c.Env = outsideTheApp(os.Environ())
	var errb strings.Builder
	c.Stderr = &errb
	out, err := c.Output()
	// sc reports its own errors as JSON on stdout with a non-zero exit code; stderr only matters
	// when it never got to speak (binary missing, permissions).
	if err != nil && len(strings.TrimSpace(string(out))) == 0 {
		return nil, fmt.Errorf("sc %s: %s", strings.Join(args, " "), strings.TrimSpace(errb.String()))
	}
	var maybeError struct {
		Kind  string `json:"kind"`
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(out, &maybeError) == nil && maybeError.Kind == "cli_error" {
		return nil, fmt.Errorf("sc %s: %s", strings.Join(args, " "), maybeError.Error.Message)
	}
	return out, nil
}

// The app authorises a layout command by the identity of the terminal that invoked it, and telar is
// normally started FROM a terminal inside the app — `telar up` in a tab, or a daemon inheriting that
// environment. That terminal belongs to ONE workspace, so every `sc layout` telar aimed at another
// worktree came back `invoking terminal identity was not found in the workspace`, and telar is only
// ever aiming at another worktree: its runs live in the task trees, never in yours.
//
// The damage was invisible because closing a tab is best-effort: measured on a real loop, ONE tab
// closed in thirty-five runs. Every other run left its session open, and a session the app has not
// closed is one it reports as `working` for as long as it lives — holding its branch, spending a
// slot against max_parallel, and stopping the whole loop once the last slot went. PRs #235 and #237
// both sat green and unreviewed for hours behind exactly this.
//
// Dropping the variable makes telar what it actually is: a caller from outside, which is why it
// always names the worktree it means.
func outsideTheApp(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if strings.HasPrefix(kv, "SUPERCONDUCTOR_TERMINAL_ID=") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func scJSON(dir string, into any, args ...string) error {
	out, err := sc(dir, args...)
	if err != nil {
		return err
	}
	return json.Unmarshal(out, into)
}

// projectFor finds the workspace and project whose primary worktree IS this root.
//
// By path and not by name: there can be several projects with the same name —a clone opened as its
// own workspace shows up twice— and looking up by name would resolve to the wrong one.
func projectFor(root string) (string, Project, error) {
	var r struct {
		Response workspaceTree `json:"response"`
	}
	if err := scJSON(root, &r, "workspace", "list", "--json"); err != nil {
		return "", Project{}, err
	}
	for _, w := range r.Response.Workspaces {
		for _, s := range w.Sections {
			for _, p := range s.Projects {
				for _, it := range p.Items {
					if it.IsPrimary && samePath(it.Path, root) {
						return w.ID, p, nil
					}
				}
			}
		}
	}
	return "", Project{}, fmt.Errorf("no project in the app has %s as its primary worktree", root)
}

// branchesByPath reads branches from git, not from the app: the app watches the repo and learns
// about a checkout seconds later —sometimes more than 40— and in that window it reported a branch as
// having no worktree when it did. The run created another one and git refused with "is already used
// by worktree at …", killing the whole pass. On top of that, the app's `branch` field carries the
// worktree NAME when there is no branch (detached HEAD), and that made-up branch exists as no ref.
func branchesByPath(root string) map[string]string {
	out, err := exec.Command("git", "-C", root, "worktree", "list", "--porcelain").Output()
	if err != nil {
		return nil
	}
	branches, path := map[string]string{}, ""
	for _, line := range strings.Split(string(out), "\n") {
		if p, ok := strings.CutPrefix(line, "worktree "); ok {
			path = realPath(p)
		} else if b, ok := strings.CutPrefix(line, "branch refs/heads/"); ok && path != "" {
			branches[path] = strings.TrimSpace(b)
		}
	}
	return branches
}

// FindWorktree returns the path of the worktree sitting on that branch, or "" if there is none.
// The base branch resolves to the primary repo: roles that only read need no isolation.
func FindWorktree(root, base, branch string) string {
	if branch == "" || branch == base {
		return root
	}
	for p, b := range branchesByPath(root) {
		if b == branch && p != root {
			return p
		}
	}
	return ""
}

// The app builds one worktree at a time per project and answers `busy` to anything asked while it
// is at it. Two issues dispatched in the same tick is the ordinary case, so without this one of the
// two died on the spot — and telar counted a failed run for a job whose only problem was arriving a
// second early. Waiting our turn costs seconds; the queue is what the app was going to impose anyway.
var creating sync.Mutex

// ResolveWorktree returns the worktree for a branch, creating it through `sc` if needed.
func ResolveWorktree(root, base, branch string) (string, error) {
	if path := FindWorktree(root, base, branch); path != "" {
		return path, trust(path)
	}
	creating.Lock()
	defer creating.Unlock()
	// Somebody may have created it while we queued: the app allows one at a time, so the wait can be
	// as long as a whole checkout.
	if path := FindWorktree(root, base, branch); path != "" {
		return path, trust(path)
	}
	path, err := createWorktree(root, base, branch)
	if err != nil {
		return "", err
	}
	return path, trust(path)
}

func createWorktree(root, base, branch string) (string, error) {
	ws, project, err := projectFor(root)
	if err != nil {
		return "", err
	}
	// `sc worktree create` requires explicit human authorization, and its --prompt mode rejects
	// external shells: from here only the blank mode works.
	if project.BlankWorktreeCreation != "available" {
		return "", fmt.Errorf("this project does not allow blank worktree creation (mode: %s)",
			project.BlankWorktreeCreation)
	}

	common := []string{"worktree", "create", "--workspace", ws, "--project", project.ProjectID,
		"--worktree-name", strings.ReplaceAll(branch, "/", "-"), "--background", "--json"}

	// An explicit --branch avoids the `sc-` prefix the app assigns by default, which BLOCKS its
	// review actions. It only works for new branches: the app rejects with `conflict` if the branch
	// already exists locally or on the remote.
	path := ""
	if _, err := sc(root, append(common, "--branch", branch)...); err != nil {
		if !strings.Contains(err.Error(), "conflict") {
			return "", err
		}
		// The branch already exists — the normal case: reviewing or fixing an open PR. Create it
		// blank and check out inside; the `sc-` prefix disappears with the checkout, which is what
		// the app needs to unblock its review actions.
		known := pathsOf(project.Items)
		if _, err := sc(root, common...); err != nil {
			return "", err
		}
		_, after, err := projectFor(root)
		if err != nil {
			return "", err
		}
		for _, it := range after.Items {
			if !known[realPath(it.Path)] {
				path = it.Path
				break
			}
		}
		if path == "" {
			return "", fmt.Errorf("the app reported no new worktree for %s", branch)
		}
		if err := checkoutInBlank(path, branch); err != nil {
			return "", err
		}
		waitForAppToSeeBranch(path, branch)
	} else {
		path = FindWorktree(root, base, branch)
	}

	if path == "" {
		return "", fmt.Errorf("the app said it created the worktree for %s but it is not listed", branch)
	}
	// The app owns the target branch and its docs ask you not to infer it from the folder name or
	// from origin/HEAD. Set it explicitly.
	_, _ = sc(path, "worktree", "set-target-branch", base, "--json")
	return path, nil
}

func checkoutInBlank(path, branch string) error {
	// The branch may exist only locally: branches of already-merged PRs, which the squash deleted
	// on the remote but not here. There `fetch origin <branch>` exits 128 and killed the whole pass;
	// and `checkout -B` with no start point would be worse, because it repoints the branch at HEAD
	// and takes its commits with it.
	order := []string{"checkout", "--quiet", branch}
	if _, err := git(path, "fetch", "--quiet", "origin", branch); err == nil {
		order = []string{"checkout", "--quiet", "-B", branch, "origin/" + branch}
	}
	_, err := git(path, order...)
	return err
}

// The app notices the checkout by itself, but it takes a while; until then it still shows the `sc-…`
// branch and keeps its review actions blocked. We wait, but it is no longer fatal: the worktree is
// ready and FindWorktree resolves it through git, so aborting over a UI lag used to cost the whole
// job.
func waitForAppToSeeBranch(path, branch string) {
	for i := 0; i < 20; i++ {
		var r struct {
			Response struct {
				Branch string `json:"branch"`
			} `json:"response"`
		}
		if scJSON(path, &r, "worktree", "status", "--json") == nil && r.Response.Branch == branch {
			return
		}
		time.Sleep(2 * time.Second)
	}
}

// Prune deletes task worktrees that no longer have a task. Without it you accumulate one per issue.
//
// Two signals: the branch is gone from the remote (a squash merge deletes it), or the worktree was
// left on the base branch (when its branch is deleted, git leaves it there). What protects against
// a false positive is the clean tree, not the branch heuristic.
//
// `inUse` holds the branches somebody is working on right now: before its first push a live run is
// indistinguishable from an orphan, and deleting its worktree takes the turn with it.
//
// The list comes from git, not from the app. The app forgets a worktree when its session is closed
// —measured: PR merged, session gone, tree still on disk— and a pass that walked the app's items
// never even looked at the ones it had dropped, which are precisely the abandoned ones.
func Prune(root, base, repo string, inUse map[string]bool) []string {
	// Registrations whose directory is already gone. Cheap, and it never touches a live worktree.
	git(root, "worktree", "prune")

	ids := map[string]string{}
	if _, project, err := projectFor(root); err == nil {
		for _, it := range project.Items {
			ids[realPath(it.Path)] = it.ID
		}
	}
	branches := branchesByPath(root)
	var said []string
	for _, path := range sortedKeys(branches) {
		// No branch means it is not one of our task worktrees —ours always sit on their branch— so
		// it is not ours to delete.
		branch := branches[path]
		if samePath(path, root) || inUse[branch] {
			continue
		}
		onRemote := false
		if branch != base {
			_, err := git(root, "ls-remote", "--exit-code", "--heads", "origin", branch)
			onRemote = err == nil
		}
		// `gh pr merge --delete-branch` cannot delete the branch it is standing on, and standing on it
		// is exactly what cto-review does: the merge lands, the branch survives on the remote, and a
		// check that only ever asked git would keep that worktree alive forever. GitHub knows.
		var merged bool
		if branch != base {
			var err error
			if merged, err = PRMerged(repo, branch); err != nil {
				said = append(said, fmt.Sprintf("%s: could not ask GitHub whether %s is merged, leaving it: %v", path, branch, err))
				continue
			}
		}
		if onRemote && !merged {
			continue
		}
		why := "its branch is gone from the remote"
		switch {
		case branch == base:
			why = "it was left on " + base
		case merged:
			why = "its PR is merged and the branch outlived it"
		}
		if dirty, _ := git(path, "status", "--porcelain"); strings.TrimSpace(dirty) != "" {
			said = append(said, fmt.Sprintf("%s: %s, but has uncommitted changes. Leaving it", path, why))
			continue
		}
		// A clean tree is not enough: a branch auto-implement just created is not on the remote
		// either, and if it committed without pushing, "clean" + "not on the remote" would delete it
		// with all its work inside. But "commits the base doesn't have" doesn't mean "lost work"
		// either: a squash merge rewrites the commits, so the originals never land on the base and
		// that counter stays high forever. GitHub is the one that knows.
		ownStr, _ := git(root, "rev-list", "--count", base+".."+branch)
		own, _ := strconv.Atoi(strings.TrimSpace(ownStr))
		if own > 0 && !merged {
			said = append(said, fmt.Sprintf("%s: %s, but has %d unpushed commits. Leaving it", path, why, own))
			continue
		}
		if err := removeWorktree(root, path, ids[path]); err != nil {
			said = append(said, fmt.Sprintf("could not prune %s: %v", path, err))
			continue
		}
		said = append(said, fmt.Sprintf("pruned %s (%s)", path, why))
		if merged && onRemote {
			if _, err := git(root, "push", "--quiet", "origin", "--delete", branch); err != nil {
				said = append(said, fmt.Sprintf("%s is merged but its branch is still on the remote: %v", branch, err))
			} else {
				said = append(said, "deleted the merged branch "+branch+" from the remote")
			}
		}
		// The local branch outlives the worktree, and it can only be deleted once the worktree that
		// held it checked out is gone — which is why this comes last.
		//
		// Two deletes, and the difference is what git is allowed to refuse. After a merge it has to
		// be `-D`: a squash rewrites the commits, so git never sees the branch as merged however
		// long ago it landed, and GitHub has already settled the question. Without a merge it is
		// `-d`, which refuses a branch holding commits the base doesn't have — that refusal is the
		// protection, and it is why the branchless roles' leftovers can be swept without asking
		// GitHub about a PR they never opened.
		if branch != base {
			flag := "-d"
			if merged {
				flag = "-D"
			}
			if _, err := git(root, "branch", flag, branch); err == nil {
				said = append(said, "deleted the local branch "+branch)
			}
		}
	}
	return said
}

// The app is asked first when it still knows the worktree, so its own bookkeeping goes with it. An
// `id` of "" means it has already forgotten it — its session was closed — and then git is the only
// one left holding the registration.
//
// Always --force, and that is not carelessness: by the time Prune calls this it has already
// established there is nothing to lose. Either GitHub confirmed the PR merged, or the tree is clean
// AND the branch has no commit the base doesn't have. Anything else took the `continue` above.
//
// This used to force only on a confirmed merge, and the roles that never open a PR paid for it: the
// app refuses with "branch with no upstream (push state unverifiable)", which is permanently true
// for triage and the manager — they label issues and comment, they never push. Measured: one fossil
// worktree per day, and the same refusal in the log on every prune, forever.
func removeWorktree(root, path, id string) error {
	if id == "" {
		_, err := git(root, "worktree", "remove", "--force", path)
		return err
	}
	_, err := sc(root, "worktree", "delete", id, "--force", "--json")
	return err
}

// HasOrchestration reports whether `sc layout run` exists: it sits behind Settings → Experimental →
// Agent orchestration. With it off, telar falls back to headless and says so.
func HasOrchestration() bool {
	out, err := sc("", "layout", "capabilities", "--output", "json")
	return err == nil && strings.Contains(string(out), `"run":["`)
}

// The app accepts any --model without complaining, dry-run included: a typo is not an error, it
// just runs something else. And a model can disappear from the catalog between versions.
func ModelExists(model string) bool {
	var r struct {
		Providers []struct {
			ProviderKey string `json:"provider_key"`
			Models      []struct {
				ID string `json:"id"`
			} `json:"models"`
		} `json:"providers"`
	}
	if err := scJSON("", &r, "chat", "providers", "--json"); err != nil {
		return true // no catalog, nothing to check; let the app decide
	}
	for _, p := range r.Providers {
		if p.ProviderKey != "claude" {
			continue
		}
		for _, m := range p.Models {
			if m.ID == model {
				return true
			}
		}
		return false
	}
	return true
}

// targetOf is how the app is asked about a run's agent. `id:<stable_target_id>` is the app's own
// name for that session and the one its docs ask for; the label is telar's, and it is only a
// fallback — for a run launched before the id was recorded, or one whose launch never got that far.
func targetOf(r Run) string {
	if r.Target != "" {
		return "id:" + r.Target
	}
	return "label:" + r.ID
}

func agentAt(target, wt string) (Agent, bool) {
	var r struct {
		Response struct {
			Agent Agent `json:"agent"`
		} `json:"response"`
	}
	if err := scJSON(wt, &r, "agents", "get", "--to", target, "--worktree", wt, "--output", "json"); err != nil {
		return Agent{}, false
	}
	if r.Response.Agent.State == "" {
		return Agent{}, false
	}
	return r.Response.Agent, true
}

// "lost" and not "idle" when the app doesn't know the agent: if the worktree's workspace is closed
// the agent dies with it, and returning "idle" made that indistinguishable from a finished turn.
func AgentState(target, wt string) string {
	a, known := agentAt(target, wt)
	if !known {
		return "lost"
	}
	return a.State
}

func agents(wt string) []Agent {
	var r struct {
		Response struct {
			Agents []Agent `json:"agents"`
		} `json:"response"`
	}
	if err := scJSON(wt, &r, "agents", "list", "--worktree", wt, "--output", "json"); err != nil {
		return nil
	}
	return r.Response.Agents
}

// `sc agents list` says `working` even when the agent is parked waiting for a human to answer it.
// What tells those apart is `sc workspace watch` and its `attention` flag. The difference decides
// the message: one is "wait for it to finish", the other is "go answer it or this never moves".
func WaitingOnYou(wt string) bool {
	for _, it := range Watch() {
		if samePath(it.Path, wt) && it.Attention != "" {
			return true
		}
	}
	return false
}

// Watch reads what the app's sidebar shows: one row per worktree, with its agent status.
//
// Through `workspace list` and not `workspace watch`. The stream sends one full snapshot and then
// revisioned deltas that carry no state, and telar only ever parsed the snapshot: a session that
// finished after the daemon started stayed `working` on the board forever, holding its branch and
// its slot against max_parallel. `list` answers the same tree in milliseconds, always current.
// Neither needs the orchestration flag, which is why `telar status` works even when launching
// agents doesn't.
func Watch() []Item {
	var r struct {
		Response workspaceTree `json:"response"`
	}
	if scJSON("", &r, "workspace", "list", "--json") != nil {
		return nil
	}
	var items []Item
	for _, w := range r.Response.Workspaces {
		for _, s := range w.Sections {
			for _, p := range s.Projects {
				items = append(items, p.Items...)
			}
		}
	}
	return items
}

// Through --prompt and not --from-file: `layout run`'s --from-file expects a JSONL of roles, not the
// text of the prompt (the one on `worktree create` is plain text). Given a .md it answers
// "invalid layout run JSONL at line 1".
//
// `views --replace` and not `tabs`: creating the worktree always leaves an idle session behind
// (blank mode is the only one an external shell may use), and `tabs` would stack a second one on
// top of it. --replace lands on view:1/tab:1 — the session that is already there — so the first
// tab the human sees is the one carrying the prompt. `tabs` rejects --replace.
func LaunchAgent(label, prompt, wt, model, effort string) error {
	_, err := sc(wt, "layout", "run", "views", "--replace", "--label", label, "--replace-label",
		"--prompt", prompt, "--model", model, "--reasoning", effort,
		"--worktree", wt, "--open-if-needed", "--output", "json")
	return err
}

// The context is how a wait is cut short: an agent that stopped to ask a human something would
// otherwise hold its slot for the whole timeout. The Notification hook cancels it.
func WaitIdle(ctx context.Context, target, wt string, timeout time.Duration) error {
	_, err := scCtx(ctx, wt, "agent", "wait", "--to", target, "--idle",
		"--timeout-ms", strconv.FormatInt(timeout.Milliseconds(), 10),
		"--worktree", wt, "--open-if-needed", "--output", "json")
	return err
}

// StopAgent ends a session without closing its tab. It is what telar falls back to when it cannot
// close one: an agent the app still counts as working holds its branch, and stopping it is the half
// of the job that works from outside the workspace. The turn is over by the time this is called —
// there is nothing left to interrupt.
func StopAgent(target, wt string) error {
	_, err := sc(wt, "agent", "stop", "--to", target, "--worktree", wt, "--output", "json")
	return err
}

// In two steps because `layout close` only closes whole views, not single tabs: move it to its own
// view and close that. It cannot happen before the agent's tab exists — the app refuses with
// "cannot close every split view".
func CloseTab(target, wt string) error {
	var r struct {
		Response struct {
			DestinationViewIndex int `json:"destination_view_index"`
		} `json:"response"`
	}
	if err := scJSON(wt, &r, "layout", "move", "--from", target, "--to", "new-view",
		"--worktree", wt, "--output", "json"); err != nil {
		return err
	}
	_, err := sc(wt, "layout", "close", "--target",
		"view:"+strconv.Itoa(r.Response.DestinationViewIndex), "--worktree", wt, "--output", "json")
	return err
}

// Without this the agent starts at "Do you trust the files in this folder?" and stays there: the app
// reports it idle and telar would believe the work was done.
func trust(path string) error {
	cfg := filepath.Join(home(), ".claude.json")
	data, err := os.ReadFile(cfg)
	if err != nil {
		return nil
	}
	var all map[string]any
	if json.Unmarshal(data, &all) != nil {
		return nil
	}
	projects, _ := all["projects"].(map[string]any)
	if projects == nil {
		projects = map[string]any{}
		all["projects"] = projects
	}
	entry, _ := projects[path].(map[string]any)
	if entry == nil {
		entry = map[string]any{}
		projects[path] = entry
	}
	if entry["hasTrustDialogAccepted"] == true {
		return nil
	}
	entry["hasTrustDialogAccepted"] = true
	entry["hasCompletedProjectOnboarding"] = true
	entry["projectOnboardingSeenCount"] = 1
	updated, err := json.Marshal(all)
	if err != nil {
		return err
	}
	tmp := cfg + ".telar.tmp"
	if err := os.WriteFile(tmp, updated, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, cfg)
}

func git(dir string, args ...string) (string, error) {
	c := exec.Command("git", append([]string{"-C", dir}, args...)...)
	var errb strings.Builder
	c.Stderr = &errb
	out, err := c.Output()
	if err != nil {
		return string(out), fmt.Errorf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(errb.String()))
	}
	return string(out), nil
}

func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

func samePath(a, b string) bool { return realPath(a) == realPath(b) }

func pathsOf(items []Item) map[string]bool {
	m := map[string]bool{}
	for _, it := range items {
		m[realPath(it.Path)] = true
	}
	return m
}
