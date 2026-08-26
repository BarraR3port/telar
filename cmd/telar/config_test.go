package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestScale(t *testing.T) {
	cfg := DefaultConfig()
	role := func(name string) Role {
		r, ok := cfg.Role(name)
		if !ok {
			t.Fatalf("no %s role in the defaults", name)
		}
		return r
	}

	cases := []struct {
		name   string
		role   Role
		label  string
		model  string
		effort string
	}{
		{"a trivial issue is implemented cheaply", role("auto-implement"), "cx/1-trivial",
			"claude-sonnet-5", "low"},
		{"and reviewed cheaply too", role("cto-review"), "cx/1-trivial",
			"claude-sonnet-5", "low"},
		{"a design decision is reviewed with everything", role("cto-review"), "cx/6-xlarge",
			"claude-opus-5", "high"},
		// The two halves are configured apart on purpose: the level that plans with opus still
		// implements with sonnet, because deciding and typing are not the same job.
		{"planning and implementing are paid apart", role("auto-implement"), "cx/4-medium",
			"claude-sonnet-5", "high"},
		{"an unestimated issue leaves the role as it was", role("auto-implement"), "",
			"claude-opus-5", "medium"},
		{"so does a label that is not in the scale", role("auto-implement"), "size/XL",
			"claude-opus-5", "medium"},
		// It hangs off no issue: there is nothing to size it by.
		{"a role that does not scale never moves", role("project-manager"), "cx/1-trivial",
			"claude-opus-5", "medium"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			model, effort := cfg.Scale(c.role, c.label)
			if model != c.model || effort != c.effort {
				t.Errorf("%s %s ≠ %s %s", model, effort, c.model, c.effort)
			}
		})
	}
}

func TestLoadComplexity(t *testing.T) {
	write := func(t *testing.T, body string) (*Config, error) {
		root := inTempHome(t)
		dot := filepath.Join(root, ".telar")
		if err := os.MkdirAll(dot, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dot, "telar.toml"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return LoadConfig(root)
	}

	t.Run("the level is the order of the blocks", func(t *testing.T) {
		cfg, err := write(t, `repo = "o/p"
[[complexity]]
label = "small"
model = "claude-sonnet-5"
effort = "low"
[[complexity]]
label = "big"
plan_model = "claude-opus-5"
plan_effort = "high"
`)
		if err != nil {
			t.Fatal(err)
		}
		if len(cfg.Levels) != 2 || cfg.Levels[1].Level != 2 {
			t.Fatalf("levels: %+v", cfg.Levels)
		}
		// A level defined in the file replaces the defaults whole: leaving the seven built-in ones
		// underneath would answer with a scale nobody wrote.
		if _, ok := cfg.LevelOf("cx/1-trivial"); ok {
			t.Error("the default scale survived a file that declares its own")
		}
		if cfg.Levels[1].Model != "claude-opus-5" {
			t.Errorf("an unset model falls back to opus, got %q", cfg.Levels[1].Model)
		}
	})

	t.Run("two levels with the same label are refused", func(t *testing.T) {
		_, err := write(t, `repo = "o/p"
[[complexity]]
label = "same"
[[complexity]]
label = "same"
`)
		if err == nil {
			t.Fatal("expected an error naming the duplicated label")
		}
	})

	t.Run("a role scaling by something that is not a phase is refused", func(t *testing.T) {
		_, err := write(t, `repo = "o/p"
[[role]]
name = "auto-implement"
scales = "sometimes"
`)
		if err == nil {
			t.Fatal("expected an error on `scales`")
		}
	})
}

// Every case here is a config the parser accepts happily and that only goes wrong once a daemon is
// built on it — hours later, unattended, which is the worst place to find out.
func TestConfigValidation(t *testing.T) {
	load := func(t *testing.T, body string) error {
		root := inTempHome(t)
		dot := filepath.Join(root, ".telar")
		if err := os.MkdirAll(dot, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dot, "telar.toml"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := LoadConfig(root)
		return err
	}

	refused := []struct {
		name string
		body string
	}{
		// `time.NewTicker` panics on this, so it did not misbehave: it took the daemon down.
		{"an interval of zero", "repo = \"o/p\"\ninterval = \"0s\"\n"},
		{"a negative interval", "repo = \"o/p\"\ninterval = \"-30s\"\n"},
		// Not clamped like max_parallel: a zero here stops the queue in silence.
		{"no room in flight", "repo = \"o/p\"\nmax_in_flight = 0\n"},
		{"no CI attempts", "repo = \"o/p\"\n[limits]\nci_attempts = 0\n"},
		{"no review rounds", "repo = \"o/p\"\n[limits]\nreview_rounds = 0\n"},
		// Every comment's first line would start with it, so the last thing anybody said on the PR
		// would be read as its verdict.
		{"an empty verdict prefix", "repo = \"o/p\"\n[verdict]\nprefix = \"\"\n"},
		{"an empty approved word", "repo = \"o/p\"\n[verdict]\napproved = \"\"\n"},
		// Only the first is ever read, and the second is invisible.
		{"two roles with the same name", "repo = \"o/p\"\n[[role]]\nname = \"ci\"\n[[role]]\nname = \"ci\"\n"},
		{"a role with no name", "repo = \"o/p\"\n[[role]]\nmodel = \"claude-opus-5\"\n"},
		{"an effort nothing takes", "repo = \"o/p\"\n[[role]]\nname = \"cto-review\"\neffort = \"hgh\"\n"},
		{"a level's effort nothing takes", "repo = \"o/p\"\n[[complexity]]\nlabel = \"cx/1\"\neffort = \"very\"\n"},
	}
	for _, c := range refused {
		t.Run(c.name, func(t *testing.T) {
			if err := load(t, c.body); err == nil {
				t.Fatal("accepted a config that cannot work")
			}
		})
	}

	t.Run("the defaults are a valid config", func(t *testing.T) {
		if err := load(t, "repo = \"o/p\"\n"); err != nil {
			t.Fatalf("a minimal config was refused: %v", err)
		}
	})

	// The surface takes more than the three the docs name, and refusing one telar has not heard of
	// would be the wrong kind of strict.
	t.Run("the wider effort scale is accepted", func(t *testing.T) {
		if err := load(t, "repo = \"o/p\"\n[[role]]\nname = \"cto-review\"\neffort = \"xhigh\"\n"); err != nil {
			t.Fatalf("xhigh was refused: %v", err)
		}
	})
}

// The README invites editing the store by hand, and the JSON decoder — unlike the TOML setter it
// replaced — does not upper-case the verdict word. Left as typed, a lowercase `approved` matches no
// verdict ever: every approved PR re-reads as changes and the loop stalls with no error anywhere.
func TestApprovedIsNormalizedOnTheStorePath(t *testing.T) {
	root := inTempHome(t)
	writeRawStore(t, `{"version": 1, "repos": {"`+root+`": {"repo": "o/p", "approved": "approved"}}}`)
	c, err := LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if c.Approved != "APPROVED" {
		t.Errorf("Approved = %q, want %q", c.Approved, "APPROVED")
	}
}

// The TOML setter refused a cadence typo; the JSON path adopted it, and cadenceMet reads anything
// that is not "daily" or "weekly" as never met — so "dayly" dispatched project-manager on every
// tick, spending without an error anywhere.
func TestACadenceTypoIsRefusedOnTheStorePath(t *testing.T) {
	root := inTempHome(t)
	writeRawStore(t, `{"version":1,"repos":{"`+root+`":{"repo":"o/p",
	  "roles":[{"name":"project-manager","effort":"medium","cadence":"dayly"}]}}}`)
	_, err := LoadConfig(root)
	if err == nil {
		t.Fatal("a cadence nothing matches was adopted: the role would run every tick")
	}
	for _, want := range []string{"project-manager", "daily", "weekly"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not name %q: %v", want, err)
		}
	}

	// A real cadence, and none at all — the JSON shape of "always" — both keep working.
	writeRawStore(t, `{"version":1,"repos":{"`+root+`":{"repo":"o/p",
	  "roles":[{"name":"project-manager","effort":"medium","cadence":"daily"},
	           {"name":"triage","effort":"high"}]}}}`)
	if _, err := LoadConfig(root); err != nil {
		t.Errorf("a valid cadence, or an absent one, was refused: %v", err)
	}
}

// launch() reads any `ui` that is not "headless" as sc, and the hooks read anything that is not
// "sc" as headless — a typo did not pick a mode, it split the daemon between the two. The parser
// and the app both refuse it; the hand-edited store has to be gated the same way.
func TestAUITypoIsRefusedOnTheStorePath(t *testing.T) {
	root := inTempHome(t)
	writeRawStore(t, `{"version":1,"repos":{"`+root+`":{"repo":"o/p","ui":"headles"}}}`)
	_, err := LoadConfig(root)
	if err == nil {
		t.Fatal(`ui = "headles" was adopted: half the loop would run it as headless and the launch as sc`)
	}
	if !strings.Contains(err.Error(), `"headles"`) || !strings.Contains(err.Error(), "sc | headless") {
		t.Errorf("the refusal does not name the typo and the valid values: %v", err)
	}
}

// validate() upper-cases `approved`, but save() diffs against a base built straight through the
// decoder — left as typed, a defaults holding "lgtm" read as different from every validated
// config, and the word was frozen into each repo's block on any save. Inheritance of `approved`
// died in silence: a later change to defaults reached every repo except the saved ones.
func TestAnInheritedApprovedIsNotFrozenByASave(t *testing.T) {
	root := inTempHome(t)
	writeRawStore(t, `{"version":1,"defaults":{"approved":"lgtm"},"repos":{"`+root+`":{"repo":"o/p"}}}`)
	c, err := LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if c.Approved != "LGTM" {
		t.Fatalf("Approved = %q, want it normalized", c.Approved)
	}
	c.MaxParallel = 5
	if err := c.Save(root); err != nil {
		t.Fatal(err)
	}

	var s store
	if err := json.Unmarshal([]byte(storeBody(t)), &s); err != nil {
		t.Fatal(err)
	}
	var kept map[string]any
	if err := json.Unmarshal(s.Repos[root], &kept); err != nil {
		t.Fatal(err)
	}
	if _, frozen := kept["approved"]; frozen {
		t.Errorf("an inherited `approved` was frozen into the repo's block: %s", s.Repos[root])
	}

	s.Defaults = json.RawMessage(`{"approved":"shipit"}`)
	if _, err := writeStore(&s); err != nil {
		t.Fatal(err)
	}
	back, err := LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if back.Approved != "SHIPIT" {
		t.Errorf("Approved = %q: a change to defaults no longer reaches this repo", back.Approved)
	}
}

// The config is edited from the app now, so the file is written by a program on somebody's behalf.
// What it must not do is take anything away: the file telar ships has more comment than key, every
// paragraph of it a reason for a number, and a save that replaced all that with the same values in
// a terser file would be stealing the explanation on every visit to a settings window.
func mustParse(t *testing.T, body string) *Config {
	t.Helper()
	c, err := parseConfig([]byte(body), "patched")
	if err != nil {
		t.Fatalf("what the writer produced does not parse: %v\n%s", err, body)
	}
	return c
}

func indexOfRole(t *testing.T, roles []Role, name string) int {
	t.Helper()
	for i, r := range roles {
		if r.Name == name {
			return i
		}
	}
	t.Fatalf("no %s role in the template", name)
	return -1
}

// The two files are nearly identical by design, so a diff of the whole thing hides the one line
// that moved. This is the first line that differs, with its number.
func firstDifference(want, got string) string {
	a, b := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := 0; i < len(a) || i < len(b); i++ {
		x, y := "", ""
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			return fmt.Sprintf("line %d\n  was: %q\n  now: %q", i+1, x, y)
		}
	}
	return "(no difference found)"
}

// telar starts every run inside a linked worktree, so "the repository I am in" is asked from one
// far more often than from the repository itself. A worktree that answers with its own root gets a
// RuntimeDir nothing else shares: an agent asking telar about itself read an empty state and was
// told the cadences had never run on a morning they had both run, and every run left another
// orphaned directory in ~/.telar.
func TestAWorktreeResolvesToItsRepository(t *testing.T) {
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("git %v is unavailable here: %v\n%s", args, err, out)
		}
	}

	root := t.TempDir()
	git(root, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(root, "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(root, "add", "f")
	git(root, "commit", "-m", "one")

	tree := filepath.Join(t.TempDir(), "wt")
	git(root, "worktree", "add", "-b", "side", tree)

	want, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{root, tree} {
		got, err := RepoRoot(dir)
		if err != nil {
			t.Fatalf("RepoRoot(%s): %v", dir, err)
		}
		if got != want {
			t.Errorf("RepoRoot(%s) = %s, want %s", dir, got, want)
		}
	}

	// The runtime is what the resolution is FOR, and where the damage showed up.
	if RuntimeDir(mustRepoRoot(t, tree)) != RuntimeDir(want) {
		t.Errorf("a run in %s keeps its state somewhere the daemon never looks", tree)
	}
}

func mustRepoRoot(t *testing.T, dir string) string {
	t.Helper()
	root, err := RepoRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// A provider claims models by prefix, so pointing a role at one of its models is the whole
// configuration. The longest prefix wins: a provider can serve a family and another one override a
// single model inside it.
func TestAProviderClaimsTheModelsItsPrefixNames(t *testing.T) {
	c, err := parseConfig([]byte(`
repo = "owner/repo"

[[provider]]
prefix = "deepseek-"
base_url = "https://api.deepseek.com/anthropic"
key_env = "DEEPSEEK_API_KEY"

[[provider]]
prefix = "deepseek-v4-flash"
base_url = "https://elsewhere.example/anthropic"
key_env = "OTHER_KEY"
`), "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.validate("test"); err != nil {
		t.Fatal(err)
	}

	p, routed := c.ProviderFor("deepseek-v4-pro")
	if !routed || p.KeyEnv != "DEEPSEEK_API_KEY" {
		t.Errorf("deepseek-v4-pro routed to %+v (%v), want the family's provider", p, routed)
	}
	if p, _ := c.ProviderFor("deepseek-v4-flash"); p.KeyEnv != "OTHER_KEY" {
		t.Errorf("deepseek-v4-flash routed to %+v, want the longer prefix to win", p)
	}
	// Everything else goes where `claude` already points, which is the whole default.
	if _, routed := c.ProviderFor("claude-opus-5"); routed {
		t.Error("claude-opus-5 was routed to a provider it does not match")
	}
}

// The loop is started unattended and a provider is only read hours later, at a launch. Everything
// about one that can be wrong on paper has to fail here, while somebody is still looking at it.
func TestAProviderIsRefusedBeforeTheLoopStarts(t *testing.T) {
	for name, block := range map[string]string{
		"no prefix":   "base_url = \"https://x.example\"\nkey_env = \"K\"",
		"no key_env":  "prefix = \"x-\"\nbase_url = \"https://x.example\"",
		"not a url":   "prefix = \"x-\"\nbase_url = \"api.example.com\"\nkey_env = \"K\"",
		"two of them": "prefix = \"x-\"\nbase_url = \"https://x.example\"\nkey_env = \"K\"\n\n[[provider]]\nprefix = \"x-\"\nbase_url = \"https://y.example\"\nkey_env = \"K\"",
	} {
		c, err := parseConfig([]byte("repo = \"owner/repo\"\n\n[[provider]]\n"+block+"\n"), "test")
		if err != nil {
			continue // refused by the parser, which is just as good
		}
		if err := c.validate("test"); err == nil {
			t.Errorf("%s: accepted, want a refusal a human can read", name)
		}
	}
}

// The key is named here and read from the environment: this file is committed, and a provider block
// is the one place somebody would be tempted to paste a secret.
func TestAProviderNamesItsKeyAndNeverCarriesIt(t *testing.T) {
	c, err := parseConfig([]byte(`
repo = "owner/repo"

[[provider]]
prefix = "deepseek-"
base_url = "https://api.deepseek.com/anthropic"
key_env = "DEEPSEEK_API_KEY"
`), "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := setProvider(&c.Providers[0], "api_key", "sk-secret"); err == nil {
		t.Error("`api_key` was accepted in a [[provider]]: the key belongs in the environment")
	}
}

// A role's declared model is its FALLBACK, not a guarantee: an estimated issue runs it on whatever
// its complexity level says. Reading `[[role]]` as a promise is what sent cto-review — the only
// role that merges — to a routed model for every issue below cx/5, with nothing printing the model
// until the run was already working.
func TestARoleDeclaresAFallbackAndTheLevelsOverrideIt(t *testing.T) {
	c, err := parseConfig([]byte(`
repo = "owner/repo"

[[provider]]
prefix = "deepseek-"
base_url = "https://api.deepseek.com/anthropic"
key_env = "DEEPSEEK_API_KEY"

[[role]]
name = "cto-review"
model = "claude-opus-5"
effort = "high"
scales = "plan"

[[complexity]]
label = "cx/1-trivial"
plan_model = "deepseek-v4-flash"
plan_effort = "low"
model = "deepseek-v4-flash"
effort = "low"

[[complexity]]
label = "cx/6-xlarge"
plan_model = "claude-opus-5"
plan_effort = "high"
model = "claude-opus-5"
effort = "high"
`), "test")
	if err != nil {
		t.Fatal(err)
	}
	role, _ := c.Role("cto-review")

	// The declared pair is what unestimated work gets, and nothing else.
	if model, _ := c.Scale(role, ""); model != "claude-opus-5" {
		t.Errorf("unestimated = %q, want the role's own model", model)
	}
	// An estimate overrides it — including all the way to another provider.
	if model, _ := c.Scale(role, "cx/1-trivial"); model != "deepseek-v4-flash" {
		t.Errorf("cx/1-trivial = %q, want the level's plan model", model)
	}

	// And `Scaled` is what makes that visible before a run, one entry per level plus the fallback.
	var routed []string
	for _, u := range c.Scaled(role) {
		if u.From != "" && c.Routed(u.Model, role.Model) {
			routed = append(routed, u.From)
		}
	}
	if len(routed) != 1 || routed[0] != "cx/1-trivial" {
		t.Errorf("levels leaving the role's provider = %v, want just cx/1-trivial", routed)
	}
}

// Anthropic is "no provider" and has to compare as one, or every model would read as a crossing.
func TestRoutedTreatsTheDefaultEndpointAsAPlace(t *testing.T) {
	c, err := parseConfig([]byte(`
repo = "owner/repo"

[[provider]]
prefix = "deepseek-"
base_url = "https://api.deepseek.com/anthropic"
key_env = "K"
`), "test")
	if err != nil {
		t.Fatal(err)
	}
	if c.Routed("claude-opus-5", "claude-sonnet-5") {
		t.Error("two Anthropic models read as different endpoints")
	}
	if c.Routed("deepseek-v4-pro", "deepseek-v4-flash") {
		t.Error("two models of one provider read as different endpoints")
	}
	if !c.Routed("claude-opus-5", "deepseek-v4-pro") {
		t.Error("a crossing to a provider did not read as one")
	}
}

// The switch has to be a switch: off, the roles and the levels keep naming the provider's models
// and the loop runs the Anthropic equivalent the `sc_alias` pair already declares. Anything that
// required editing every level to turn DeepSeek off would not get turned off.
func TestAProviderSwitchedOffFallsBackToItsAnthropicEquivalent(t *testing.T) {
	body := `
repo = "owner/repo"

[[provider]]
prefix = "deepseek-"
enabled = %s
base_url = "https://api.deepseek.com/anthropic"
key_env = "K"
sc_alias = "deepseek-v4-pro=claude-opus-5, deepseek-v4-flash=claude-sonnet-5"
`
	on, err := parseConfig([]byte(fmt.Sprintf(body, "true")), "test")
	if err != nil {
		t.Fatal(err)
	}
	if got := on.Resolve("deepseek-v4-pro"); got != "deepseek-v4-pro" {
		t.Errorf("on: resolve = %q, want the model itself", got)
	}
	if _, routed := on.ProviderFor("deepseek-v4-pro"); !routed {
		t.Error("on: nothing routed to an enabled provider")
	}

	off, err := parseConfig([]byte(fmt.Sprintf(body, "false")), "test")
	if err != nil {
		t.Fatal(err)
	}
	if got := off.Resolve("deepseek-v4-pro"); got != "claude-opus-5" {
		t.Errorf("off: resolve = %q, want the equivalent from sc_alias", got)
	}
	if got := off.Resolve("deepseek-v4-flash"); got != "claude-sonnet-5" {
		t.Errorf("off: resolve = %q, want the equivalent from sc_alias", got)
	}
	// Off has to be invisible to everything that routes, or a turn would be sent to an endpoint
	// nobody is meant to be talking to.
	if _, routed := off.ProviderFor("deepseek-v4-pro"); routed {
		t.Error("off: a model was still routed to the provider")
	}
}

// Absent from the file it is on: a provider nobody asked to disable is one somebody wrote down on
// purpose, and defaulting it off would silently stop routing the day this field shipped.
func TestAProviderWithNoEnabledKeyIsOn(t *testing.T) {
	c, err := parseConfig([]byte(`
repo = "owner/repo"

[[provider]]
prefix = "deepseek-"
base_url = "https://x.example"
key_env = "K"
`), "test")
	if err != nil {
		t.Fatal(err)
	}
	if !c.Providers[0].Enabled {
		t.Error("a provider with no `enabled` key came back off")
	}
}

// Off with nothing to fall back to leaves the model alone: telar was never told what it is
// equivalent to, and choosing one would spend somebody's money on a model they never named.
func TestAProviderOffWithNoAliasLeavesTheModelAlone(t *testing.T) {
	c, err := parseConfig([]byte(`
repo = "owner/repo"

[[provider]]
prefix = "deepseek-"
enabled = false
base_url = "https://x.example"
key_env = "K"
`), "test")
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Resolve("deepseek-v4-pro"); got != "deepseek-v4-pro" {
		t.Errorf("resolve = %q, want the model untouched", got)
	}
}

// The switch is flipped from a window, which means the block is rewritten every time. Everything
// the provider carries has to survive that: a toggle that quietly dropped `sc_alias` would leave
// the models unroutable the next time it was turned back on.
func TestAProviderSurvivesBeingSavedBack(t *testing.T) {
	root := inTempHome(t)

	c := DefaultConfig()
	c.Root, c.Repo = root, "owner/repo"
	c.Providers = []Provider{{
		Prefix: "deepseek-", Enabled: false,
		BaseURL: "https://api.deepseek.com/anthropic", KeyEnv: "DEEPSEEK_API_KEY",
		ContextTokens: 1_000_000,
		SCAlias: map[string]string{
			"deepseek-v4-pro": "claude-opus-5", "deepseek-v4-flash": "claude-sonnet-5"},
		Note: "el proveedor, con su comentario",
	}}
	if err := c.Save(root); err != nil {
		t.Fatal(err)
	}

	back, err := LoadConfig(root)
	if err != nil {
		t.Fatalf("what was saved cannot be read back: %v", err)
	}
	if len(back.Providers) != 1 {
		t.Fatalf("providers came back as %+v", back.Providers)
	}
	p := back.Providers[0]
	if p.Enabled {
		t.Error("the switch did not survive the save")
	}
	if p.Note != "el proveedor, con su comentario" {
		t.Errorf("the note above the block was lost: %q", p.Note)
	}
	if p.BaseURL != "https://api.deepseek.com/anthropic" || p.KeyEnv != "DEEPSEEK_API_KEY" {
		t.Errorf("endpoint or key name lost: %+v", p)
	}
	if p.ContextTokens != 1_000_000 {
		t.Errorf("context_tokens = %d, want it kept", p.ContextTokens)
	}
	if p.SCAlias["deepseek-v4-pro"] != "claude-opus-5" ||
		p.SCAlias["deepseek-v4-flash"] != "claude-sonnet-5" {
		t.Errorf("sc_alias = %v, want both pairs kept", p.SCAlias)
	}
	// And with it off, the models it claims run on the equivalents that just survived.
	if got := back.Resolve("deepseek-v4-pro"); got != "claude-opus-5" {
		t.Errorf("resolve after the round trip = %q", got)
	}
}
