package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Measured, twice in one afternoon: `telar restart` with three agents working left telar unable to
// name a single one of them. They came back as `foreign` rows — no role, no phase, nothing to open —
// each holding a slot, and the board said "0 of 2 runs" with the whole loop stopped. The record is
// what a restart reads to find them again, and the app's own id is what it addresses them by.
func TestAnInterruptedTurnIsRecordedForTheNextDaemon(t *testing.T) {
	d := on(ptr(DefaultConfig()), &Daemon{dir: t.TempDir()})
	working := &Run{ID: "auto-implement-106", Role: "auto-implement", Branch: "claude/issue-106",
		Worktree: t.TempDir(), Vars: map[string]string{"ISSUE": "106"}, Started: time.Now()}
	d.attach(working, "terminal:6d443fb4")

	if working.Target != "terminal:6d443fb4" {
		t.Fatalf("the run does not carry the app's id: %q", working.Target)
	}
	found := d.interrupted()
	if len(found) != 1 {
		t.Fatalf("read back %d interrupted runs, want 1", len(found))
	}
	if got := found[0]; got.ID != working.ID || got.Role != working.Role ||
		got.Worktree != working.Worktree || got.Vars["ISSUE"] != "106" {
		t.Errorf("the record lost what the turn was: %+v", got)
	}
	if got := targetOf(found[0]); got != "id:terminal:6d443fb4" {
		t.Errorf("the adopted run would be addressed as %q, not by the app's own id", got)
	}

	// A closed turn leaves nothing to pick up: without this every restart would adopt runs that
	// finished hours ago and verify them against a world that has moved on.
	d.detach(working.ID)
	if left := d.interrupted(); len(left) != 0 {
		t.Errorf("a closed turn is still on disk: %+v", left)
	}
}

// A record written before the agent existed —no worktree, no session— is a run nothing can be
// rejoined to. Adopting it would wait on an agent that was never launched.
func TestARecordWithNoWorktreeIsNotPickedBackUp(t *testing.T) {
	d := on(ptr(DefaultConfig()), &Daemon{dir: t.TempDir()})
	d.attach(&Run{ID: "researcher", Role: "researcher", Started: time.Now()}, "")
	if found := d.interrupted(); len(found) != 0 {
		t.Errorf("adopted a run that never reached a worktree: %+v", found)
	}
}

// Without the id, the label is still there to fall back on: it is telar's own name for the agent and
// what every run launched before this existed has.
func TestTheLabelIsTheFallbackTarget(t *testing.T) {
	if got := targetOf(Run{ID: "cto-review-128"}); got != "label:cto-review-128" {
		t.Errorf("targetOf = %q, want the label", got)
	}
}

// A cadence mark belongs to the period the run STARTED in. A turn adopted after a restart can have
// begun yesterday, and marking today with it would take the role out of today's queue for work it
// never did.
func TestACadenceMarkBelongsToTheRunsOwnDay(t *testing.T) {
	cfg := DefaultConfig()
	cfg.UI = "headless"
	state, err := LoadState(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d := on(&cfg, &Daemon{state: state, dir: t.TempDir()})

	yesterday := time.Now().AddDate(0, 0, -1)
	r := &Run{ID: "pm", Role: "project-manager", Started: yesterday}
	if err := d.afterTurn(d.config(), r, Job{ID: r.ID, Role: r.Role}, Role{Name: r.Role, Cadence: "daily"}); err != nil {
		t.Fatal(err)
	}
	_, _, cadence := d.state.Snapshot()
	if got := cadence["project-manager"]; got != dayOf(yesterday) {
		t.Errorf("marked %q for a run that started on %s", got, dayOf(yesterday))
	}
}

// A world nobody could read produces no jobs, and no jobs used to read exactly like "the work is
// published": every turn that ended during a rate limit —which is when everything else is failing
// too— was closed as a success and had its tab shut on whatever it had not done. Not knowing has to
// be its own answer.
//
// The repo name is one `gh` rejects on sight, so the question never leaves the machine.
func TestAWorldNobodyCouldReadIsNotAVerdict(t *testing.T) {
	d := on(&Config{Repo: "not a repo"}, &Daemon{dir: t.TempDir()})
	r := &Run{ID: "issue-217", Role: "auto-implement", Worktree: t.TempDir()}

	err := d.verify(r, Job{ID: r.ID, Role: r.Role, Branch: "claude/issue-217"})
	if err == nil {
		t.Fatal("a turn was declared verified over a world that could not be read")
	}
	if !isUnverifiable(err) {
		t.Errorf("not knowing was reported as the agent's failure, which is what sends it back to "+
			"work over a rate limit: %v", err)
	}
}

// A wait that ended badly says nothing about whether the work is there: the app loses sight of
// sessions and calls them `working` for hours, and an agent that stops to ask something may well
// have pushed, opened its PR and commented before asking. So the turn goes through the verification
// either way, and it is the wait's own error that comes out when that verification does not clear
// it — it is the one that says where the turn actually stopped.
//
// The cadence roles are the exception: their mark comes off the run's own clock and takes the role
// out of the queue for the whole period, published or not, so a broken wait must not write one.
func TestAWaitThatEndedBadlyStillAsksWhetherTheWorkIsThere(t *testing.T) {
	state, err := LoadState(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d := on(&Config{Repo: "not a repo"}, &Daemon{state: state, dir: t.TempDir()})
	r := &Run{ID: "pm", Role: "project-manager", Started: time.Now(), Worktree: t.TempDir()}
	j := Job{ID: r.ID, Role: r.Role}
	parked := errors.New("the agent stopped to ask you something")

	if err := d.closeTurn(d.config(), r, j, Role{Name: "project-manager", Cadence: "daily"}, parked); err != parked {
		t.Errorf("the reason the turn broke was replaced on the way out: %v", err)
	}
	if _, _, cadence := d.state.Snapshot(); cadence["project-manager"] != "" {
		t.Error("marked a whole day's cadence on the back of a wait that broke")
	}
}

// The two ways a turn can fail look the same from the outside and mean opposite things: one is an
// agent that never ran, the other one that ran and may have finished everything it was asked for.
func TestOnlyAFailedWaitIsWorthVerifying(t *testing.T) {
	var lost waitFailed
	if errors.As(errors.New("sc worktree create: busy"), &lost) {
		t.Error("a launch that never happened would be verified as if an agent had worked")
	}
	if err := error(waitFailed{errors.New("timed out")}); !errors.As(err, &lost) || lost.Error() != "timed out" {
		t.Errorf("a failed wait lost what it was on the way up: %v", err)
	}
}

func ptr[T any](v T) *T { return &v }

// The prompts ask the agent to estimate against the scale, and the scale reaches them only through
// substitution: a variable that is not substituted leaves the agent reading `$COMPLEXITY_LEVELS`
// and inventing its own levels, which is worse than not estimating at all.
func TestPromptCarriesTheScale(t *testing.T) {
	root := t.TempDir()
	dot := filepath.Join(root, ".telar", "prompts")
	if err := os.MkdirAll(dot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".telar", "rules.md"), []byte("rules\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	body := "size: $COMPLEXITY, scale:\n$COMPLEXITY_LEVELS\nissue $ISSUE\n"
	if err := os.WriteFile(filepath.Join(dot, "auto-implement.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := DefaultConfig()
	cfg.Root, cfg.Repo = root, "o/p"
	d := on(&cfg, &Daemon{dir: t.TempDir()})

	job := Job{Role: "auto-implement", ID: "issue-1", Branch: "claude/issue-1",
		Vars: map[string]string{"ISSUE": "1", "COMPLEXITY": "cx/3-small"}}
	prompt, err := d.buildPrompt(d.config(), job)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"size: cx/3-small", "cx/1-trivial", "cx/7-epic", "issue 1"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt does not carry %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "$COMPLEXITY") {
		t.Errorf("a variable was left unsubstituted:\n%s", prompt)
	}

	// An unestimated issue reads as "none yet", never as a broken variable.
	job.Vars = map[string]string{"ISSUE": "1"}
	prompt, err = d.buildPrompt(d.config(), job)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "size: none yet") {
		t.Errorf("an unestimated issue should say so:\n%s", prompt)
	}
}

// A model with no provider goes where `claude` already points, and one with a provider carries the
// endpoint and the key into the turn's environment — which is the whole reason the hooks, the
// transcript and `telar usage` keep working against somewhere other than Anthropic.
func TestProviderEnvIsOnlySetForTheModelsThatNeedIt(t *testing.T) {
	cfg := &Config{Providers: []Provider{
		{Prefix: "deepseek-", Enabled: true, BaseURL: "https://api.deepseek.com/anthropic", KeyEnv: "DS_KEY"},
	}}
	t.Setenv("DS_KEY", "sk-test")

	env, err := providerEnv(cfg, "claude-opus-5")
	if err != nil || env != nil {
		t.Errorf("claude-opus-5 = %v, %v — want nothing added", env, err)
	}

	env, err = providerEnv(cfg, "deepseek-v4-pro")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{
		"ANTHROPIC_BASE_URL=https://api.deepseek.com/anthropic": false,
		"ANTHROPIC_API_KEY=sk-test":                             false,
		"ANTHROPIC_AUTH_TOKEN=sk-test":                          false,
	}
	for _, got := range env {
		if _, ok := want[got]; !ok {
			t.Errorf("unexpected %q in the turn's environment", got)
		}
		want[got] = true
	}
	for k, seen := range want {
		if !seen {
			t.Errorf("missing %q", k)
		}
	}
}

// The secret is looked up at the launch and not when the config was read: a daemon started before
// its environment was exported is not a broken config. What it must not do is launch anyway — an
// unauthenticated turn comes back as an opaque failure hours later.
func TestAMissingProviderKeyFailsTheRunAndNamesTheVariable(t *testing.T) {
	cfg := &Config{Providers: []Provider{
		{Prefix: "deepseek-", Enabled: true, BaseURL: "https://api.deepseek.com/anthropic", KeyEnv: "DS_KEY"},
	}}
	t.Setenv("DS_KEY", "")

	_, err := providerEnv(cfg, "deepseek-v4-pro")
	if err == nil {
		t.Fatal("a turn was launched with no key")
	}
	if !strings.Contains(err.Error(), "DS_KEY") {
		t.Errorf("error = %q, want the variable named so somebody can export it", err)
	}
}

// Claude Code assumes 200k for a model it does not ship with, so a routed model with a larger
// window is auto-compacted at a fraction of it — context thrown away that never had to be, and paid
// for twice. The provider carries the real number so the turn is told.
func TestAProviderCanDeclareTheModelsRealContextWindow(t *testing.T) {
	cfg := &Config{Providers: []Provider{
		{Prefix: "deepseek-", Enabled: true, BaseURL: "https://api.deepseek.com/anthropic",
			KeyEnv: "DS_KEY", ContextTokens: 1_000_000},
	}}
	t.Setenv("DS_KEY", "sk-test")

	env, err := providerEnv(cfg, "deepseek-v4-pro")
	if err != nil {
		t.Fatal(err)
	}
	var found string
	for _, e := range env {
		if strings.HasPrefix(e, "CLAUDE_CODE_MAX_CONTEXT_TOKENS=") {
			found = e
		}
	}
	if found != "CLAUDE_CODE_MAX_CONTEXT_TOKENS=1000000" {
		t.Errorf("got %q, want the window exported so auto-compact uses the real one", found)
	}

	// Left unset, Claude Code's own assumption stands: telar must not invent a window for a model
	// whose real one nobody wrote down.
	cfg.Providers[0].ContextTokens = 0
	env, _ = providerEnv(cfg, "deepseek-v4-pro")
	for _, e := range env {
		if strings.HasPrefix(e, "CLAUDE_CODE_MAX_CONTEXT_TOKENS=") {
			t.Errorf("%q was exported with no context_tokens configured", e)
		}
	}
}

// Killing a run used to free its branch and leave the agent running. Under `ui = "sc"` that was
// right — the turn lives in the app — but a headless agent is a child of this daemon and nothing
// else knows about it: the dispatcher would hand that same branch to a second run while the first
// was still writing to the worktree.
func TestKillingARunEndsItsProcessAndEverythingItSpawned(t *testing.T) {
	d := &Daemon{procs: map[string]*os.Process{}}

	// A child that outlives its parent unless the whole group is signalled — an agent running bash,
	// and bash running something of its own.
	grandchild := filepath.Join(t.TempDir(), "pid")
	cmd := exec.Command("bash", "-c", `sleep 30 & echo $! > "$0"; wait`, grandchild)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	d.hold("r1", cmd.Process)

	var pid int
	for i := 0; i < 100; i++ {
		if raw, err := os.ReadFile(grandchild); err == nil {
			if pid, _ = strconv.Atoi(strings.TrimSpace(string(raw))); pid > 0 {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if pid == 0 {
		t.Fatal("the child never started: nothing to prove")
	}

	if !d.halt("r1") {
		t.Fatal("halt reported nothing to end while a process was held")
	}
	_ = cmd.Wait()

	// Signal 0 asks whether the process is still there without touching it.
	for i := 0; i < 100; i++ {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Error("the spawned child survived the kill: only the process telar started was signalled")
}

// Nothing held is not an error: under `ui = "sc"` the turn belongs to the app and there is no child
// here, and `kill` still has to free the branch and say what it did honestly.
func TestKillingARunThatOwnsNoProcessSaysSo(t *testing.T) {
	d := &Daemon{procs: map[string]*os.Process{}}
	if d.halt("nobody") {
		t.Error("halt claimed to have ended a process that was never held")
	}
}

// Under `ui = "sc"` telar does not launch the agent and cannot hand it an environment: the routing
// has to be waiting in the worktree when the app starts the session. And the key must not be in it —
// what lands on disk is a command that reads the keychain.
func TestRoutingAWorktreeLeavesTheEndpointAndNotTheKey(t *testing.T) {
	was := providerKey
	providerKey = func(string) string { return "sk-secret-value" }
	t.Cleanup(func() { providerKey = was })

	wt := t.TempDir()
	cfg := &Config{Providers: []Provider{{
		Prefix: "deepseek-", Enabled: true, BaseURL: "https://api.deepseek.com/anthropic",
		KeyEnv: "DS_KEY", ContextTokens: 1_000_000,
		SCAlias: map[string]string{"deepseek-v4-pro": "claude-opus-5"},
	}}}
	if err := routeWorktree(cfg, "deepseek-v4-pro", wt); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(filepath.Join(wt, ".claude", "settings.local.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "sk-secret-value") {
		t.Error("the key was written to the worktree: apiKeyHelper exists so it is not")
	}
	var got struct {
		Env          map[string]string `json:"env"`
		APIKeyHelper string            `json:"apiKeyHelper"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Env["ANTHROPIC_BASE_URL"] != "https://api.deepseek.com/anthropic" {
		t.Errorf("base url = %q", got.Env["ANTHROPIC_BASE_URL"])
	}
	if got.Env["CLAUDE_CODE_MAX_CONTEXT_TOKENS"] != "1000000" {
		t.Errorf("context window = %q, want the provider's", got.Env["CLAUDE_CODE_MAX_CONTEXT_TOKENS"])
	}
	if !strings.Contains(got.APIKeyHelper, "DS_KEY") || !strings.Contains(got.APIKeyHelper, "security") {
		t.Errorf("apiKeyHelper = %q, want it reading the keychain", got.APIKeyHelper)
	}
}

// The file is also where a human keeps their own local settings, and a repo can ship one.
func TestRoutingAWorktreeKeepsWhatWasAlreadyInTheFile(t *testing.T) {
	was := providerKey
	providerKey = func(string) string { return "sk-test" }
	t.Cleanup(func() { providerKey = was })

	wt := t.TempDir()
	if err := os.MkdirAll(filepath.Join(wt, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(wt, ".claude", "settings.local.json")
	if err := os.WriteFile(path, []byte(`{"env":{"MINE":"kept"},"permissions":{"allow":["Bash"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &Config{Providers: []Provider{{
		Prefix: "deepseek-", Enabled: true, BaseURL: "https://x.example", KeyEnv: "DS_KEY",
	}}}
	if err := routeWorktree(cfg, "deepseek-v4-pro", wt); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	for _, want := range []string{`"MINE"`, `"kept"`, `"permissions"`, "https://x.example"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("%s is gone from the merged settings:\n%s", want, raw)
		}
	}
}

// Headless can fall back to the daemon's own environment; the app cannot see it. Saying so at the
// launch beats a session that starts, asks the provider with no key and comes back 401.
func TestRoutingAWorktreeRefusesWhenTheKeychainHasNothing(t *testing.T) {
	was := providerKey
	providerKey = func(string) string { return "" }
	t.Cleanup(func() { providerKey = was })

	cfg := &Config{Providers: []Provider{{
		Prefix: "deepseek-", Enabled: true, BaseURL: "https://x.example", KeyEnv: "DS_KEY",
	}}}
	err := routeWorktree(cfg, "deepseek-v4-pro", t.TempDir())
	if err == nil {
		t.Fatal("a worktree was routed with no key to reach the provider with")
	}
	if !strings.Contains(err.Error(), "keychain") || !strings.Contains(err.Error(), "DS_KEY") {
		t.Errorf("error = %q, want the keychain and the variable named", err)
	}
}

// A model the app cannot name has to be translated, and the provider is the only one who knows into
// what: DeepSeek serves v4-pro for any claude-opus-* and v4-flash for everything else.
func TestTheAppIsAskedForANameItsCatalogueHas(t *testing.T) {
	cfg := &Config{Providers: []Provider{{
		Prefix: "deepseek-", Enabled: true, BaseURL: "https://x.example", KeyEnv: "K",
		SCAlias: map[string]string{"deepseek-v4-pro": "claude-opus-5"},
	}}}
	if alias, known := cfg.AliasFor("deepseek-v4-pro"); !known || alias != "claude-opus-5" {
		t.Errorf("alias = %q (%v), want claude-opus-5", alias, known)
	}
	// Declared by the provider or not at all — guessing one would launch a turn on a model nobody chose.
	if _, known := cfg.AliasFor("deepseek-v4-flash"); known {
		t.Error("an alias was invented for a model the provider never mapped")
	}
	// Anthropic's own models are asked for as themselves.
	if alias, known := cfg.AliasFor("claude-opus-5"); known || alias != "claude-opus-5" {
		t.Errorf("alias = %q (%v), want the model itself and no translation", alias, known)
	}
}
