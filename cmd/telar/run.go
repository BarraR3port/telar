package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// A legitimate wait runs up to an hour and a half: a review over a large diff fans out, waits for
// its reviewers and only then publishes.
const maxWait = 90 * time.Minute

// WebSearch belongs to the researcher: without it, it goes to look outward unable to search.
// `Agent` enables subagents and `Skill` the installed skills — the name is `Agent`, not `Task`.
// This only applies to headless; under `sc` the app decides the tool set.
const headlessTools = "Bash,Edit,Write,Read,Glob,Grep,WebFetch,WebSearch,Agent,Skill"

func (d *Daemon) execute(j Job) {
	r := &Run{
		ID: j.ID, Role: j.Role, Branch: j.Branch, Vars: j.Vars,
		Started: time.Now(), Phase: "starting",
	}
	d.begin(r)
	// The config is taken ONCE, here, and threaded through the whole turn. It can be replaced while
	// this run works —the settings window writes it, and so does anyone with an editor— and a run
	// that read it again halfway could sync against one base branch and open its PR against another.
	d.finish(r, d.lifecycle(d.config(), r, j))
}

// finish is a run's last three steps, wherever it was launched from: the record, the worktree its
// turn left behind, and the look it owes whatever it has just made possible.
func (d *Daemon) finish(r *Run, err error) {
	d.end(r, err)
	// A merge leaves its worktree and its branch behind, and the next tick dispatches another issue
	// on top of them. Pruning here —not only on the half-hour mark— closes the run's own leftovers
	// before the slot is handed to the next job.
	d.prune()
	// The slot is free and the verification has just read GitHub for this very question, so whatever
	// this run made possible —the merge of the PR it approved, the gate on the PR it opened, the
	// issue its merge made room for— is due right now, against a world nothing else has to fetch.
	// Without this the loop sleeps out the rest of its interval before noticing any of it.
	d.nudge()
}

func (d *Daemon) lifecycle(cfg *Config, r *Run, j Job) error {
	role, known := cfg.Role(j.Role)
	if !known && j.Role != "ci" && j.Role != "merge" {
		return fmt.Errorf("role %q is not in the config", j.Role)
	}

	// Before the worktree: landing a PR is one API call, and resolving a tree for it would build —
	// or wait on — a checkout nothing is going to read.
	if j.Role == "merge" {
		return d.land(cfg, r, j)
	}

	wt, err := d.resolve(cfg, r, j)
	if err != nil {
		return err
	}
	r.Worktree = wt
	d.event(r, "worktree: "+wt)

	if err := d.syncBranch(r, wt, j.Branch); err != nil {
		return err
	}
	d.fastForwardPrimary(cfg, r)

	if j.Role == "ci" {
		if err := d.runCI(cfg, r, wt); err != nil {
			return err
		}
		// The gate is a script this repo wrote, and the commit status is the only trace of it telar
		// can read. One that exits 0 and publishes nothing leaves the PR ungated, so `ci` is due
		// again on the very next tick — the merge's loop at the price of a whole test suite per lap.
		// Asking the dispatcher again turns it into one failure, with a cooldown, that says so.
		if err := d.verify(r, j); err != nil {
			if isUnverifiable(err) {
				return err
			}
			return fmt.Errorf("the gate exited 0 and published no status: %s must post %q on the "+
				"worktree's HEAD, or telar reads the PR as ungated and asks for the gate again",
				cfg.CICmd, cfg.CIContext)
		}
		return nil
	}

	// Every review round is two agent turns —the one objecting and the one addressing— so an
	// uncapped disagreement eats the quota with nobody watching. The dispatcher stops at the limit.
	//
	// Spent before the agent runs, and given back if it never does: a launch that dies on the app
	// —a worktree still holding a tab, a busy create— used to cost a real attempt, and three of
	// those in ninety seconds retire a PR nothing ever looked at.
	var spent map[string]int
	switch j.Role {
	case "address-review":
		spent = d.state.Rounds
	// Both mean "this branch is stuck", and dispatch.go gates both on this counter. resolve-conflicts
	// was gated on it and never spent it — `attempts` sat empty in state.json while merge-257 ran
	// three times over the same branch — so the cap the comment promised did not exist.
	case "auto-fix-ci", "resolve-conflicts":
		spent = d.state.Attempts
	}
	if spent != nil {
		d.state.Bump(spent, j.Branch)
		defer func() {
			if !d.agentRan(r) {
				d.state.Refund(spent, j.Branch)
				d.event(r, "no agent ever started, so this did not cost an attempt")
			}
		}()
	}

	prompt, err := d.buildPrompt(cfg, j)
	if err != nil {
		return err
	}
	role = d.scale(cfg, r, role, j)
	waitErr := d.launch(cfg, r, role, prompt, wt)
	var lost waitFailed
	if waitErr != nil && !errors.As(waitErr, &lost) {
		// The launch itself failed: there is no turn to close, and nothing was published.
		return waitErr
	}
	return d.closeTurn(cfg, r, j, role, waitErr)
}

// waitFailed is the wait for a turn ending badly —cancelled because the agent parked on a human, or
// timed out— as opposed to the launch never happening. The agent ran, so the work may well be
// there: the difference is what decides whether the turn is written off or verified first.
type waitFailed struct{ error }

// closeTurn is how every turn ends, however its wait went. A wait that ended badly is not proof
// that nothing was published — the app loses sight of sessions, and an agent that stops to ask
// something may have pushed, opened its PR and commented before asking. Writing the turn off on the
// wait alone marks it failed, skips the verification, leaves its tab open, and hands the branch to
// an agent nobody is listening to: that is exactly how PR #235 sat green and unreviewed for an hour.
//
// Cadence roles are left out: their mark comes off the run's own clock and takes the role out of
// the queue for the day whether or not it published, so marking one on the back of a broken wait
// would quietly skip a whole day's manager.
func (d *Daemon) closeTurn(cfg *Config, r *Run, j Job, role Role, waitErr error) error {
	if waitErr != nil && (role.Cadence == "daily" || role.Cadence == "weekly") {
		return waitErr
	}
	if err := d.afterTurn(cfg, r, j, role); err != nil {
		if waitErr != nil {
			return waitErr
		}
		return err
	}
	if waitErr != nil {
		d.event(r, "the wait ended badly, but the work is published, so the turn is done: "+waitErr.Error())
	}
	return nil
}

// afterTurn is everything a run owes once its agent has stopped: the cadence mark, the check that it
// left work behind, and the tab. It is a step of its own because a turn can outlive the daemon that
// launched it, and the one that adopts it afterwards owes exactly the same things — see rejoin.
func (d *Daemon) afterTurn(cfg *Config, r *Run, j Job, role Role) error {
	// The period is the run's own, not the one the clock is in now: a run adopted after a restart can
	// have started yesterday, and marking today with it would take the role out of today's queue.
	switch role.Cadence {
	case "daily":
		// The mark is written even if the turn published nothing: it is what takes the role out of
		// the queue until tomorrow.
		d.state.Mark(j.Role, dayOf(r.Started))
		d.closeTab(cfg, r)
		return nil
	case "weekly":
		// A weekly mark written by a dead turn costs the whole week. It is only written if the run
		// left its branch on the remote, which is the only proof it saved what it found.
		if out, _ := git(r.Worktree, "ls-remote", "--heads", "origin", j.Branch); strings.TrimSpace(out) == "" {
			return fmt.Errorf("finished without pushing %s: not marking the week, the next tick retries", j.Branch)
		}
		d.state.Mark(j.Role, weekOf(r.Started))
		d.closeTab(cfg, r)
		return nil
	}

	if err := d.verify(r, j); err != nil {
		// A tab is kept open to show where an agent stopped. When the verification is what could not
		// run, the agent did not stop anywhere — GitHub did — and leaving its session open only feeds
		// the app another branch it will call `working` forever.
		if isUnverifiable(err) {
			d.closeTab(cfg, r)
			return err
		}
		return fmt.Errorf("%w. Leaving the tab open so you can see where it stopped", err)
	}
	d.closeTab(cfg, r)
	return nil
}

// No role runs in the primary worktree: that is where you work by hand, and an agent launched there
// writes over your session —measured, project-manager did exactly that— and commits to your tree.
// A job with no branch, or one on the base branch, resolves to the primary, so this is checked
// rather than trusted to whoever dispatched.
func (d *Daemon) resolve(cfg *Config, r *Run, j Job) (string, error) {
	d.phase(r, "worktree")
	wt, err := ResolveWorktree(cfg.Root, cfg.Base, j.Branch)
	if err != nil {
		return "", err
	}
	if samePath(wt, cfg.Root) {
		return "", fmt.Errorf("%s resolved to the primary worktree (%s), where your working tree lives: "+
			"this role is missing a branch of its own; aborting before the agent runs there", j.Role, cfg.Root)
	}
	return wt, nil
}

func (d *Daemon) syncBranch(r *Run, wt, branch string) error {
	d.phase(r, "syncing")
	if _, err := git(wt, "fetch", "--quiet", "--prune", "origin"); err != nil {
		d.event(r, "warning: "+err.Error())
	}
	if branch == "" {
		return nil
	}
	// auto-implement starts a fresh branch: the app creates it locally and nobody has pushed it, so
	// `origin/<branch>` does not exist and there is nothing to sync against. Without this check the
	// reset below aborts with "ambiguous argument".
	if _, err := git(wt, "rev-parse", "--verify", "--quiet", "origin/"+branch); err != nil {
		d.event(r, "new branch: no origin/"+branch+" yet, nothing to sync")
		return nil
	}
	// And even with the branch on the remote it is not synced blindly: an earlier run may have died
	// with unpushed commits, and the prompts count on being able to resume them. An unconditional
	// --hard would delete them silently.
	aheadStr, _ := git(wt, "rev-list", "--count", "origin/"+branch+"..HEAD")
	dirty, _ := git(wt, "status", "--porcelain")
	ahead, _ := strconv.Atoi(strings.TrimSpace(aheadStr))
	if ahead > 0 || strings.TrimSpace(dirty) != "" {
		d.event(r, fmt.Sprintf("not syncing: %d commits ahead of origin, %d uncommitted files",
			ahead, len(splitLines(dirty))))
		return nil
	}
	if _, err := git(wt, "reset", "--hard", "--quiet", "origin/"+branch); err != nil {
		return err
	}
	_, err := git(wt, "clean", "-qfd")
	return err
}

// telar merges to the base branch on its own, and your main tree falls behind without anything
// saying so. It is fast-forwarded here, but never by force: with uncommitted changes or a diverged
// branch it only warns.
func (d *Daemon) fastForwardPrimary(cfg *Config, r *Run) {
	root := cfg.Root
	current, err := git(root, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return
	}
	current = strings.TrimSpace(current)
	if _, err := git(root, "fetch", "--quiet", "--prune", "origin"); err != nil {
		return
	}
	base := cfg.Base
	// The base branch is rarely the checked-out one, and there a merge doesn't reach it.
	// `fetch origin base:base` advances it without touching the working tree, and bounces on its
	// own if it wouldn't be a fast-forward.
	if current != base {
		if behind := count(git(root, "rev-list", "--count", base+"..origin/"+base)); behind > 0 {
			if _, err := git(root, "fetch", "--quiet", "origin", base+":"+base); err == nil {
				d.event(r, fmt.Sprintf("your tree: %s advanced %d commits", base, behind))
			} else {
				d.event(r, fmt.Sprintf("warning: %s diverged from origin/%s, advance it by hand", base, base))
			}
		}
	}
	behind := count(git(root, "rev-list", "--count", "HEAD..origin/"+current))
	if behind == 0 {
		return
	}
	if dirty, _ := git(root, "status", "--porcelain"); strings.TrimSpace(dirty) != "" {
		d.event(r, fmt.Sprintf("warning: your tree (%s) is %d commits behind and has uncommitted changes: leaving it", current, behind))
		return
	}
	if _, err := git(root, "merge", "--ff-only", "--quiet", "origin/"+current); err == nil {
		d.event(r, fmt.Sprintf("your tree: %s advanced %d commits", current, behind))
	} else {
		d.event(r, fmt.Sprintf("warning: %s diverged from origin, advance it by hand", current))
	}
}

func (d *Daemon) runCI(cfg *Config, r *Run, wt string) error {
	if cfg.CICmd == "" {
		return fmt.Errorf("no `ci_cmd` for this repo in %s: I don't know how to run its gate", StorePath())
	}
	// The CI does not run in parallel with itself when its compose file uses fixed ports and volumes.
	if cfg.CIExclusive {
		d.phase(r, "waiting for CI")
		d.ci.Lock()
		defer d.ci.Unlock()
	}
	d.phase(r, "CI")
	cmd := exec.Command("bash", filepath.Join(cfg.Root, cfg.CICmd), wt)
	cmd.Dir = wt
	return d.runLogged(r, cmd)
}

// land is the whole of the `merge` job: the verdict said approved, the gate is green, and what is
// left has no judgement in it. No worktree, no agent, no tokens — and no prompt to get right, which
// is what the reviewing agent's step 5 was.
//
// The attempt is spent HERE rather than up front, because the refund the other roles rely on is
// conditioned on an agent having run and none ever runs for this one. A merge GitHub refuses — a
// branch protection, a required check telar does not know about — would otherwise be asked for on
// every tick for as long as the PR stays open.
func (d *Daemon) land(cfg *Config, r *Run, j Job) error {
	d.phase(r, "merging")
	pr := j.Vars["PR"]
	merged, err := MergePR(cfg.Repo, pr)
	if err != nil {
		d.state.Bump(d.state.Attempts, j.Branch)
		return fmt.Errorf("approved, green, and GitHub still refused the merge: %w", err)
	}
	// Both answers mean the PR has landed, and this is the mark that says so — the attempt is not,
	// and must not be: that counter is the budget for a branch nobody can unstick, and this branch
	// is on the base now. Without a mark the already-merged answer changed nothing anybody could
	// see, so the next tick read the same stale world and asked for the same merge, every second.
	d.markMerged(pr)
	if !merged {
		d.event(r, "PR #"+pr+" was already merged: GitHub was still listing it open "+
			"when this was dispatched, and nothing here had anything left to do")
		return nil
	}
	d.event(r, "merged PR #"+pr+", and "+j.Branch+" is gone from the remote")
	return nil
}

// scale replaces the role's model with the one the issue's estimated complexity is worth, and says
// on the board which one it used. What it cost is the only thing nobody can reconstruct afterwards:
// the log records the turn, never the model it ran on.
func (d *Daemon) scale(cfg *Config, r *Run, role Role, j Job) Role {
	label := j.Vars["COMPLEXITY"]
	model, effort := cfg.Scale(role, label)
	// The switch is applied here, once, where the model is chosen — so the event below, the board,
	// the log and the run's record all name the model the turn will really run on. Applied at the
	// launch instead, every one of them would still be quoting a provider nobody is talking to.
	if chosen := cfg.Resolve(model); chosen != model {
		d.event(r, fmt.Sprintf("%s is switched off in the config: running %s instead", model, chosen))
		model = chosen
	}
	if model == role.Model && effort == role.Effort {
		return role
	}
	role.Model, role.Effort = model, effort
	d.event(r, fmt.Sprintf("%s: %s %s (%s)", label, model, effort, role.Scales))
	return role
}

func (d *Daemon) launch(cfg *Config, r *Run, role Role, prompt, wt string) error {
	ui := cfg.UI
	if ui == "sc" && !HasOrchestration() {
		if _, err := exec.LookPath("sc"); err != nil {
			d.event(r, fmt.Sprintf("super.engineering (`sc`) is not installed: running headless. "+
				"Set ui = \"headless\" for this repo in %s to stop asking for it", StorePath()))
		} else {
			d.event(r, "sc has no agent orchestration (Settings → Experimental → Agent orchestration); falling back to headless")
		}
		ui = "headless"
	}
	if ui == "headless" {
		return d.launchHeadless(cfg, r, role, prompt, wt)
	}
	return d.launchSC(cfg, r, role, prompt, wt)
}

func (d *Daemon) launchHeadless(cfg *Config, r *Run, role Role, prompt, wt string) error {
	env, err := providerEnv(cfg, role.Model)
	if err != nil {
		return err
	}
	d.phase(r, "working")
	d.ran(r)
	d.ranOn(r, role)
	cmd := exec.Command("claude", "-p", prompt, "--model", role.Model,
		"--effort", role.Effort, "--allowedTools", headlessTools)
	cmd.Dir = wt
	// Machine-wide plugins can inject a preamble written for other repos that contradicts these
	// prompts head-on — one of them forbids writing code, which is exactly what this loop needs.
	// This hook variable turns that off for telar's sessions only.
	cmd.Env = append(os.Environ(), "RB_ORCHESTRATOR_CHARTER=off")
	cmd.Env = append(cmd.Env, env...)
	return d.runLogged(r, cmd)
}

// routeWorktree points the Claude Code sessions of ONE worktree at a provider, by writing the
// settings file every session started there reads.
//
// This is how a provider reaches the app. Under `ui = "sc"` telar does not launch the agent and
// cannot hand it an environment — the app does, from its own — so the routing has to be waiting in
// the worktree when the session starts. `.claude/settings.local.json` is the right file for it: it
// is per-directory, it outranks the user's own settings, and it is the scope conventionally kept
// out of git.
//
// The key is NOT written. `apiKeyHelper` is a command, so what lands on disk is an instruction to
// read the keychain rather than the secret itself — which also means the keychain is not optional
// here the way it is headless: the app's agent never sees the daemon's environment.
func routeWorktree(cfg *Config, model, wt string) error {
	p, routed := cfg.ProviderFor(model)
	if !routed {
		return nil
	}
	if providerKey(p.KeyEnv) == "" {
		return fmt.Errorf("%s is served by %s, and under `ui = \"sc\"` its key can only come from "+
			"the keychain — the app launches the agent and never sees this daemon's environment. "+
			"Set it in the app (Settings → General → Provider keys); $%s being exported here is "+
			"not enough", model, p.BaseURL, p.KeyEnv)
	}

	path := filepath.Join(wt, ".claude", "settings.local.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("cannot prepare %s: %w", path, err)
	}
	// Merged rather than written over: a worktree is fresh per run, but the file is also where a
	// human keeps their own local settings, and a repo that ships one would lose it.
	settings := map[string]any{}
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &settings)
	}
	env := map[string]any{}
	if existing, ok := settings["env"].(map[string]any); ok {
		env = existing
	}
	env["ANTHROPIC_BASE_URL"] = p.BaseURL
	if p.ContextTokens > 0 {
		env["CLAUDE_CODE_MAX_CONTEXT_TOKENS"] = strconv.Itoa(p.ContextTokens)
	}
	settings["env"] = env
	settings["apiKeyHelper"] = fmt.Sprintf("/usr/bin/security find-generic-password -s %s -a %s -w",
		keychainService, p.KeyEnv)

	body, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(body, '\n'), 0o600)
}

// providerEnv is what `claude` has to be told to reach somewhere other than Anthropic, and nothing
// when the model goes where it already points.
//
// The key is looked up here, at the launch, rather than when the config was read: the daemon may
// well have started before the secret was exported, and a config that cannot be adopted would stop
// the whole loop over one role's endpoint. Missing, it fails THIS run naming both places it looked
// — the alternative is a turn that runs unauthenticated and comes back as an opaque 401 hours later.
//
// The environment wins over the keychain, and not the other way round: a key exported into a shell
// is somebody saying "this run, this key", and a stored one is the standing answer. Reversing them
// would make the standing answer impossible to override for a single `telar run`.
func providerEnv(cfg *Config, model string) ([]string, error) {
	p, routed := cfg.ProviderFor(model)
	if !routed {
		return nil, nil
	}
	key := os.Getenv(p.KeyEnv)
	if key == "" {
		key = providerKey(p.KeyEnv)
	}
	if key == "" {
		return nil, fmt.Errorf("%s is served by %s, and no key was found: $%s is empty and the "+
			"keychain has nothing under %q for %q. Set it in the app (Settings → General → "+
			"Provider keys), or export it where the daemon runs — `telar up` inherits your shell",
			model, p.BaseURL, p.KeyEnv, keychainService, p.KeyEnv)
	}
	// ANTHROPIC_AUTH_TOKEN alongside the key because the two endpoints disagree on which they read,
	// and a variable the server ignores costs nothing. ANTHROPIC_DEFAULT_* would not do: they are
	// consulted only when no --model is passed, and one always is.
	env := []string{
		"ANTHROPIC_BASE_URL=" + p.BaseURL,
		"ANTHROPIC_API_KEY=" + key,
		"ANTHROPIC_AUTH_TOKEN=" + key,
	}
	// Claude Code knows the context window of every model it ships with and assumes 200k for the
	// rest, so a routed model with a larger one is auto-compacted at a fraction of its real size:
	// context thrown away that never had to be, and paid for twice — once to summarise it and again
	// to re-read the summary. It says so in the turn's log, which is nowhere anybody is looking.
	if p.ContextTokens > 0 {
		env = append(env, fmt.Sprintf("CLAUDE_CODE_MAX_CONTEXT_TOKENS=%d", p.ContextTokens))
	}
	return env, nil
}

func (d *Daemon) launchSC(cfg *Config, r *Run, role Role, prompt, wt string) error {
	// A routed model is asked for under a name the app's catalogue has, and the provider maps it
	// back at the other end. The worktree is what carries the routing — see routeWorktree — so it
	// has to be written before the agent starts, not after.
	model := role.Model
	if p, routed := cfg.ProviderFor(model); routed {
		alias, known := cfg.AliasFor(model)
		if !known {
			return fmt.Errorf("role %q runs on %s, and provider %q has no `sc_alias` for it — the "+
				"app can only launch models from its own catalogue, so a routed model needs the "+
				"name to ask for. Add it, or run this repo with `ui = \"headless\"`",
				role.Name, model, p.Prefix)
		}
		if err := routeWorktree(cfg, model, wt); err != nil {
			return err
		}
		d.event(r, fmt.Sprintf("%s is served by %s: the app is asked for %s, which it maps back",
			model, p.BaseURL, alias))
		model = alias
	}
	if !ModelExists(model) {
		return fmt.Errorf("%q is not in the app's model catalog", model)
	}
	if busy := d.agentsWorking(wt); busy > 0 {
		if WaitingOnYou(wt) {
			return fmt.Errorf("the agent in %s is NOT working: it is waiting for your answer. "+
				"Open its tab and reply, or that task never moves", wt)
		}
		return fmt.Errorf("%s already has %d agent(s) working: not stacking another on top", wt, busy)
	}

	d.phase(r, "launching")
	if err := LaunchAgent(r.ID, prompt, wt, model, role.Effort); err != nil {
		return err
	}
	// Before the wait, so the record written by `attach` below carries it: a daemon that restarts
	// mid-turn picks the run back up, and what it cost is not in anything the app can be asked.
	d.ranOn(r, role)

	// `run` confirms the dispatch, NOT that the turn started. Without waiting for it to get to
	// work, the `wait --idle` below returns instantly on the previous idle and telar calls a job
	// finished that never ran.
	state := "lost"
	started := false
	for i := 0; i < 60; i++ {
		agent, known := agentAt("label:"+r.ID, wt)
		state = "lost"
		if known {
			state = agent.State
		}
		// "lost" waits too: right after `run` the app can take a moment to register the agent.
		if state != "idle" && state != "lost" {
			// Recorded before the wait, not after it: from here on this turn can outlive the daemon
			// waiting on it, and the record is the only way back to the agent.
			d.attach(r, agent.StableTargetID)
			started = true
			break
		}
		time.Sleep(2 * time.Second)
	}
	if !started {
		if state == "lost" {
			return fmt.Errorf("%s disappeared: the app no longer knows that agent. Usually the "+
				"worktree's workspace was closed — the turn dies with it and leaves no trace", r.ID)
		}
		return fmt.Errorf("%s did not start within 2 min. The app models 'waiting for permission' "+
			"as a state: open its tab and check for a pending approval", r.ID)
	}
	d.phase(r, "working")
	d.ran(r)
	d.event(r, "agent started ("+state+")")
	if err := d.awaitTurn(r); err != nil {
		return waitFailed{err}
	}
	return nil
}

// The wait runs more than once because the Stop hook can send the agent back: it answers the idle
// that ended the wait by putting the agent to work again, so returning there would call the turn
// over and orphan an agent that is running. The hook only ever blocks once per turn
// —`stop_hook_active` is its own stop— so this goes round at most twice.
func (d *Daemon) awaitTurn(r *Run) error {
	for {
		if err := d.awaitIdle(r, r.Worktree); err != nil {
			return err
		}
		d.settle(r)
		d.mu.Lock()
		again := r.sentBack
		r.sentBack, r.finished = false, false
		d.mu.Unlock()
		if !again {
			return nil
		}
		d.phase(r, "working")
	}
}

// ran records that an agent actually got to work in this turn. It is what tells a launch that died
// on the app —a worktree with a tab still open, a create the app was too busy for— from one that
// spent an agent's time, and only the second is worth a limited attempt.
func (d *Daemon) ran(r *Run) {
	d.mu.Lock()
	r.launched = true
	d.mu.Unlock()
}

// ranOn records what the agent was actually launched with, once the scaling has had its say. The
// board used to learn it only from `scale`, and only when scaling changed something: a run on its
// role's own model recorded nothing, and afterwards nobody could say what the turn had cost.
func (d *Daemon) ranOn(r *Run, role Role) {
	d.mu.Lock()
	r.Model, r.Effort = role.Model, role.Effort
	moved := r.clone()
	d.mu.Unlock()
	d.publishRun(EventNote, moved)
}

func (d *Daemon) agentRan(r *Run) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return r.launched
}

// settle waits out a Stop that is still being answered. Its verification asks GitHub and takes
// seconds, and the wait above returns on the very idle that fired that hook: reading `sentBack`
// first calls the turn over and abandons an agent the hook is about to send back to work. Measured
// on cto-236 — sent back and written off in the same second, twice in one evening, each time
// leaving an agent nobody was listening to and a branch nothing could be dispatched onto.
//
// The ceiling is Claude Code's own timeout for the Stop hook: past it there is nobody left deciding.
func (d *Daemon) settle(r *Run) {
	for waited := time.Duration(0); waited < stopHookTimeout; waited += settleEvery {
		d.mu.Lock()
		deciding := r.deciding
		d.mu.Unlock()
		if !deciding {
			return
		}
		time.Sleep(settleEvery)
	}
}

const (
	stopHookTimeout = 180 * time.Second
	settleEvery     = 100 * time.Millisecond
)

func (d *Daemon) awaitIdle(r *Run, wt string) error {
	ctx, cancel := context.WithCancel(context.Background())
	d.mu.Lock()
	d.waits[r.ID] = cancel
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		delete(d.waits, r.ID)
		d.mu.Unlock()
		cancel()
	}()
	d.mu.Lock()
	target := targetOf(*r)
	d.mu.Unlock()
	if err := WaitIdle(ctx, target, wt, maxWait); err != nil {
		// The Stop hook heard the turn end from inside the session. The app did not, and it is the
		// one being waited on here: it reports `working` for as long as the session lives whenever a
		// turn ends without it noticing, so this wait could only ever end by cancellation or by
		// timing out — on a turn that finished minutes ago.
		d.mu.Lock()
		finished := r.finished
		d.mu.Unlock()
		if finished {
			return nil
		}
		// Cancelled means the Notification hook saw the agent park on a human. Sitting on it for the
		// rest of maxWait helps nobody: the slot goes back to the dispatcher and the tab stays open
		// with the question in it. The next tick will not stack another agent on top — launchSC
		// refuses a worktree whose agent is waiting on you.
		if ctx.Err() != nil {
			return fmt.Errorf("the agent stopped to ask you something, so telar let go of it "+
				"rather than hold the slot for %s. Its tab is open with the question; answer it "+
				"and it carries on from there", maxWait)
		}
		return fmt.Errorf("the wait failed (%v). Its agent may still be working in its tab; "+
			"look before redispatching", err)
	}
	return nil
}

// Called from the Notification hook. Cancelling a wait that is already gone is free: the entry is
// deleted as launchSC returns.
func (d *Daemon) stopWaiting(id string) {
	d.mu.Lock()
	cancel := d.waits[id]
	d.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// A turn can die from quota, an interruption or a timeout and leave the agent `idle` without having
// published anything: without this telar declares victory and the work is lost silently. Instead of
// a per-role check, we ask the dispatcher again: if it still wants the same thing, nothing happened.
// (This does not cover cadence roles: their mark takes them out of the queue as if they had worked.)
func (d *Daemon) verify(r *Run, j Job) error {
	d.phase(r, "verifying")
	// The one place that pays for a fresh read: the run just published —or failed to— and the
	// snapshot predates it, so asking the dispatcher over an old world always answers "still wants
	// it" and every run reports itself as having left nothing behind.
	d.forget()
	jobs, err := d.due(j.Key())
	if err != nil {
		// A world that cannot be read answers nothing, and nothing used to read exactly like "the
		// work is published": a rate limit —which is when everything else is failing too— closed
		// every turn as a success and shut its tab on whatever it had not done. Waiting here would
		// hold the slot for as long as GitHub is out; the cooldown on a failed run is the retry, and
		// it goes back through the dispatcher, so a turn that did publish is simply no longer due.
		return unverifiable{fmt.Errorf("could not check whether it left any work behind (%w). "+
			"telar will ask the dispatcher again when it is due", err)}
	}
	for _, next := range jobs {
		if next.ID != j.ID {
			continue
		}
		return errors.New("finished without leaving any work: the dispatcher still wants it")
	}
	return nil
}

// unverifiable is the verification failing to run, as opposed to failing: nobody could see GitHub,
// so nothing is known about what the turn published. It is not grounds for sending an agent back to
// work — it would be sent back over a rate limit, not over anything it did.
type unverifiable struct{ error }

func isUnverifiable(err error) bool {
	var u unverifiable
	return errors.As(err, &u)
}

// Only after verified work: the tab of a failed run is the only thing left to see where it stopped,
// and the session transcript survives on disk either way.
// What a finished turn owes the app, in the order that matters. STOPPING the agent is the half that
// counts and the half that always works: a session the app has not seen end is reported as
// `working` for as long as it lives, and a working session holds its branch and one of
// max_parallel's slots against a turn that is already over — hours of a loop with nothing to do and
// a PR sitting green.
//
// Closing the tab is tidiness on top of that, and it can only be done when the worktree has another
// view to fall back on: the app refuses to close its last one, which is precisely the shape of a
// run's own worktree. So a tab that stays open is not worth a word; an agent that would not stop is.
func (d *Daemon) closeTab(cfg *Config, r *Run) {
	if cfg.UI != "sc" || r.Worktree == "" {
		return
	}
	if err := StopAgent(targetOf(*r), r.Worktree); err != nil {
		d.event(r, "could not stop its agent ("+err.Error()+"): the app will go on calling it "+
			"working, and that holds "+orElse(r.Branch, "its branch")+" until you close its tab")
		return
	}
	if CloseTab("label:"+r.ID, r.Worktree) == nil {
		d.event(r, "tab closed")
		return
	}
	d.event(r, "agent stopped; its tab stays open where you can read it")
}

// ─── picking a turn back up after a restart ──────────────────────────────────────────────────────

func (d *Daemon) runPath(id string) string {
	return filepath.Join(d.dir, "runs", id, "run.json")
}

// attach records a run for as long as its agent is working, and remembers the app's own id for that
// session. `live` is memory: a daemon restarted mid-turn forgot every run in flight while the app
// went on working, and those branches came back onto the board as `foreign` rows — no role, no
// phase, nothing to open, each holding a slot against max_parallel, their work never verified and
// their tab never closed. Measured on three agents at once, with the loop stopped for hours.
//
// Written when the agent starts and not when the job is dispatched: before that there is no session
// to come back to, and the record would be adopted as a turn that never ran.
func (d *Daemon) attach(r *Run, target string) {
	d.mu.Lock()
	r.Target = target
	working := r.clone()
	d.mu.Unlock()

	path := d.runPath(working.ID)
	data, err := json.MarshalIndent(working, "", "  ")
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0o755)
	}
	if err == nil {
		err = os.WriteFile(path, data, 0o644)
	}
	if err != nil {
		d.log("could not record %s as in flight (%v): if telar is restarted before this turn ends, "+
			"its agent goes on working with nobody listening", working.ID, err)
	}
}

func (d *Daemon) detach(id string) { os.Remove(d.runPath(id)) }

// interrupted is every run whose record outlived the daemon that wrote it. A record with no worktree
// is not one of them: nothing was ever launched in it.
func (d *Daemon) interrupted() []Run {
	entries, err := os.ReadDir(filepath.Join(d.dir, "runs"))
	if err != nil {
		return nil
	}
	var out []Run
	for _, e := range entries {
		data, err := os.ReadFile(d.runPath(e.Name()))
		if err != nil {
			continue
		}
		var r Run
		if json.Unmarshal(data, &r) != nil || r.ID == "" || r.Worktree == "" {
			continue
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Started.Before(out[j].Started) })
	return out
}

// adopt takes the interrupted runs back, before the loop's first tick: they are registered here and
// finished in the background, so the dispatcher sees them as in flight from the very first tick
// rather than reserving their slots for something else.
func (d *Daemon) adopt() {
	cfg := d.config()
	for _, r := range d.interrupted() {
		if _, err := os.Stat(r.Worktree); err != nil {
			d.log("%s cannot be picked back up: its worktree %s is gone", r.ID, r.Worktree)
			d.detach(r.ID)
			continue
		}
		d.log("picking %s back up: its agent in %s outlived the daemon that launched it", r.ID, r.Worktree)
		d.begin(&r)
		go func() { d.finish(&r, d.rejoin(cfg, &r)) }()
	}
}

// reattach finds the agent again and answers with what it is doing. Two ids, and both are needed:
// the app's own one is exact, but it names a SESSION, so it dies when the app itself is restarted —
// and the label survives that, because the app restores the session under the name telar gave it.
// When the label answers, the new id is recorded in its place.
func (d *Daemon) reattach(r *Run) string {
	if agent, known := agentAt(targetOf(*r), r.Worktree); known {
		return agent.State
	}
	if r.Target == "" {
		return "lost"
	}
	agent, known := agentAt("label:"+r.ID, r.Worktree)
	if !known {
		return "lost"
	}
	d.attach(r, agent.StableTargetID)
	return agent.State
}

// rejoin finishes a turn this daemon did not launch. What the app says about the agent decides how
// much of it is left: one still working is waited out; one the app calls idle —or no longer knows at
// all— ended while nobody was listening, and what it left behind still has to be verified, its
// cadence marked and its tab closed.
func (d *Daemon) rejoin(cfg *Config, r *Run) error {
	role, known := cfg.Role(r.Role)
	if !known {
		return fmt.Errorf("role %q is no longer in the config, so telar cannot tell what this turn "+
			"owed: its agent is in its tab in the app, and the branch is free for the dispatcher", r.Role)
	}
	j := Job{ID: r.ID, Role: r.Role, Branch: r.Branch, Vars: r.Vars}
	var waitErr error
	switch state := d.reattach(r); state {
	case "idle", "lost":
		d.event(r, "picked back up after a restart: its turn had already ended ("+state+")")
	default:
		d.phase(r, "working")
		d.event(r, "picked back up after a restart: its agent is still "+state)
		waitErr = d.awaitTurn(r)
	}
	return d.closeTurn(cfg, r, j, role, waitErr)
}

// buildPrompt prepends rules.md to the role's prompt and substitutes the variables. Whatever has no
// value is left as-is, so an unknown $THING never breaks the prompt.
func (d *Daemon) buildPrompt(cfg *Config, j Job) (string, error) {
	base := filepath.Join(cfg.Root, ".telar")
	rules, err := os.ReadFile(filepath.Join(base, "rules.md"))
	if err != nil {
		return "", err
	}
	body, err := os.ReadFile(filepath.Join(base, "prompts", j.Role+".md"))
	if err != nil {
		return "", fmt.Errorf("no prompt for %q: %w", j.Role, err)
	}
	// auto-fix-ci is sent to read the log of the gate that failed, which belongs to the `ci` run of
	// that same PR — not to its own, which is still empty when the prompt is built. Pointing it at
	// its own log left it with nothing to diagnose and it went hunting the failure blind.
	logID := j.ID
	if j.Role == "auto-fix-ci" {
		logID = "ci-" + j.Vars["PR"]
	}
	vars := map[string]string{
		"REPO":   cfg.Repo,
		"BASE":   cfg.Base,
		"CI_CMD": cfg.CICmd,
		"CI_LOG": d.logPath(logID),
		// Not left as a bare $COMPLEXITY: the prompts ask the agent to check the estimate, and an
		// unsubstituted variable reads as a broken prompt rather than as "nobody estimated this".
		"COMPLEXITY":        "none yet",
		"COMPLEXITY_LEVELS": cfg.LevelTable(),
	}
	for k, v := range j.Vars {
		vars[k] = v
	}
	text := string(rules) + "\n" + string(body)
	return os.Expand(text, func(k string) string {
		if v, ok := vars[k]; ok {
			return v
		}
		return "$" + k
	}), nil
}

func splitLines(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func count(out string, err error) int {
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(out))
	return n
}
