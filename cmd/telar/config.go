package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Role struct {
	Name    string `json:"name"`
	Model   string `json:"model"`
	Effort  string `json:"effort"`
	Cadence string `json:"cadence"` // "always" | "daily" | "weekly"
	// Which half of the estimated complexity this role is paid from: "plan" for the roles that
	// decide (reviewing is deciding), "implement" for the ones that execute, "" for the roles that
	// hang off no issue and always run with their own model.
	Scales string `json:"scales"`
	// Why this role is set up the way it is, in the words of whoever set it up. It carries what the
	// comments around a `[[role]]` block used to carry — an incident, a measurement, a deliberate
	// exception — and it exists because JSON has nowhere else to put it. The migration from
	// telar.toml fills it from the comments that stood above the block. Last in the struct so it
	// lands last in the stored object: the reasoning reads better after the values it is about.
	Note string `json:"note,omitempty"`
}

// Complexity is one level of the estimate an issue carries as a GitHub label, and the two pairs of
// model+effort the loop spends on it: one to think, one to build. Fixing a typo and designing a
// migration are the same job to the dispatcher and nothing alike to bill.
type Complexity struct {
	Level      int    `json:"level"`
	Label      string `json:"label"`
	What       string `json:"what"`
	PlanModel  string `json:"plan_model"`
	PlanEffort string `json:"plan_effort"`
	Model      string `json:"model"`
	Effort     string `json:"effort"`
	Note       string `json:"note,omitempty"`
}

// Provider is somewhere other than Anthropic that answers the Anthropic API, and the models it
// serves. The loop still launches `claude`: what changes is the two environment variables that
// binary reads, so the hooks, the transcript, and everything `usage` counts keep working exactly as
// they do against Anthropic's own endpoint.
//
// It is keyed by a MODEL prefix rather than named per role, because the model is already what a role
// and a complexity level both choose. `model = "deepseek-v4-pro"` is the whole configuration, and it
// is also what lands in the transcript — which is the only reason `usage` can tell the two apart
// afterwards, since nothing in that file records the endpoint a turn was served by.
type Provider struct {
	Prefix string `json:"prefix"`
	// Off sends every model this claims to its `sc_alias` instead — the Anthropic name that pair
	// already declares as its equivalent. That is what makes it a switch and not a demolition: the
	// roles and the levels keep saying `deepseek-v4-pro`, and the loop runs `claude-opus-5` until
	// it is turned back on. Absent from the file it is ON, because a provider nobody asked to
	// disable is one somebody wrote down on purpose.
	Enabled bool   `json:"enabled"`
	BaseURL string `json:"base_url"`
	// The environment variable the key is read from, never the key itself: this file is committed.
	KeyEnv string `json:"key_env"`
	// The model's real context window. Claude Code only knows the windows of the models it ships
	// with, and assumes 200k for anything else — so a model with a million-token window gets
	// auto-compacted at a fifth of it, losing context it never had to lose and paying for the
	// compaction. Zero leaves Claude Code's assumption alone.
	ContextTokens int `json:"context_tokens,omitempty"`
	// How to ask the APP for one of this provider's models, as `mine=theirs` pairs.
	//
	// Under `ui = "sc"` telar does not launch the agent: the app does, and it only accepts models
	// from its own catalogue. So the request goes out under an Anthropic name and the provider maps
	// it back at the other end — DeepSeek serves v4-pro for any `claude-opus-*` and v4-flash for
	// everything else. The mapping is the provider's and cannot be guessed, which is why it is
	// written here rather than inferred.
	//
	// Empty means this provider only works headless, which is the honest default: a provider whose
	// models the app cannot name has nothing to launch.
	SCAlias map[string]string `json:"sc_alias,omitempty"`
	Note    string            `json:"note,omitempty"`
}

// AliasFor is the name to ask the app for when it cannot be asked for `model` directly, and false
// when there is nothing to translate — either the model goes where the app already points, or this
// provider never said how to reach it from there.
func (c *Config) AliasFor(model string) (string, bool) {
	p, routed := c.ProviderFor(model)
	if !routed {
		return model, false
	}
	alias, known := p.SCAlias[model]
	return alias, known
}

type Config struct {
	// Never stored: the block is keyed by this path already, and it is this machine's answer, not
	// something a config file gets to disagree with.
	Root string `json:"-"`

	// Why this repository is run the way it is. The preamble of the telar.toml it came from.
	Note        string        `json:"note,omitempty"`
	Repo        string        `json:"repo"`
	Base        string        `json:"base"`
	Interval    time.Duration `json:"interval"`
	MaxParallel int           `json:"max_parallel"`
	MaxInFlight int           `json:"max_in_flight"`
	UI          string        `json:"ui"`
	CountMain   bool          `json:"count_main"`

	CIAttempts   int `json:"ci_attempts"`
	ReviewRounds int `json:"review_rounds"`

	CICmd       string `json:"ci_cmd"`
	CIContext   string `json:"ci_context"`
	CIExclusive bool   `json:"ci_exclusive"`

	ReadyLabel   string `json:"ready_label"`
	RequestLabel string `json:"request_label"`

	VerdictPrefix string `json:"verdict_prefix"`
	Approved      string `json:"approved"`

	Roles     []Role       `json:"roles"`
	Levels    []Complexity `json:"levels"`
	Providers []Provider   `json:"providers"`
}

// ProviderFor is the endpoint a model is served by, and false for the models that go where `claude`
// already points — including the models of a provider that is switched off. The longest matching
// prefix wins, so a provider can serve a whole family and another one override a single model
// inside it.
func (c *Config) ProviderFor(model string) (Provider, bool) {
	p, found := c.claimedBy(model)
	if !found || !p.Enabled {
		return Provider{}, false
	}
	return p, true
}

// claimedBy is the same search ignoring the switch: what WOULD serve this model. Only `Resolve` and
// the config renderer want that — everywhere else, a provider that is off has to be invisible.
func (c *Config) claimedBy(model string) (Provider, bool) {
	best, found := Provider{}, false
	for _, p := range c.Providers {
		if p.Prefix == "" || !strings.HasPrefix(model, p.Prefix) {
			continue
		}
		if !found || len(p.Prefix) > len(best.Prefix) {
			best, found = p, true
		}
	}
	return best, found
}

// Resolve is the model a turn actually runs on: itself, or — when the provider that claims it is
// switched off — the Anthropic model its `sc_alias` names as the equivalent.
//
// This is the whole of the switch, and it happens once, where the model is chosen, so that the
// board, the log and the run's record all say the same thing. A provider off with no alias for one
// of its models leaves that model alone: telar has not been told what it is equivalent to, and
// picking one for somebody would spend their money on a model they never named.
func (c *Config) Resolve(model string) string {
	p, claimed := c.claimedBy(model)
	if !claimed || p.Enabled {
		return model
	}
	if alias, known := p.SCAlias[model]; known {
		return alias
	}
	return model
}

func DefaultConfig() Config {
	return Config{
		Base:        "main",
		Interval:    30 * time.Second,
		MaxParallel: 3,
		MaxInFlight: 4,
		UI:          "sc",

		CIAttempts:   3,
		ReviewRounds: 3,

		CIContext:   "local CI",
		CIExclusive: true,

		ReadyLabel:   "ready",
		RequestLabel: "request",

		VerdictPrefix: "VERDICT:",
		Approved:      "APPROVED",

		// Roles that decide or write go to the stronger model; the ones executing a diagnosis
		// somebody else already made go to the cheaper one. These are the fallback: a role that
		// scales runs on the model of the issue's complexity instead, whenever the issue carries one.
		Roles: []Role{
			{"auto-implement", "claude-opus-5", "medium", "always", "implement", ""},
			{"cto-review", "claude-opus-5", "high", "always", "plan", ""},
			{"address-review", "claude-sonnet-5", "medium", "always", "implement", ""},
			{"auto-fix-ci", "claude-sonnet-5", "medium", "always", "implement", ""},
			{"resolve-conflicts", "claude-opus-5", "medium", "always", "implement", ""},
			{"project-manager", "claude-opus-5", "medium", "daily", "", ""},
			{"researcher", "claude-opus-5", "high", "weekly", "", ""},
			{"triage", "claude-sonnet-5", "high", "always", "", ""},
		},

		// The seven levels, cheapest first. The label is what lives in GitHub; `what` is the
		// definition the estimating agent reads, and the only thing that keeps two agents from
		// calling the same issue different sizes.
		Levels: []Complexity{
			{1, "cx/1-trivial", "a typo, a translation, a constant, a type annotation: a couple of lines and no decision to make",
				"claude-sonnet-5", "low", "claude-sonnet-5", "low", ""},
			{2, "cx/2-tiny", "one obvious bug in one file, with the expected behaviour already written down somewhere",
				"claude-sonnet-5", "low", "claude-sonnet-5", "medium", ""},
			{3, "cx/3-small", "a contained change plus its test, following a pattern the repo already has",
				"claude-sonnet-5", "medium", "claude-sonnet-5", "medium", ""},
			{4, "cx/4-medium", "several files inside one layer, or a change with edge cases worth thinking through",
				"claude-opus-5", "medium", "claude-sonnet-5", "high", ""},
			{5, "cx/5-large", "a new feature across layers, or a change to a contract other code depends on",
				"claude-opus-5", "high", "claude-opus-5", "medium", ""},
			{6, "cx/6-xlarge", "a design decision with no precedent in the repo: a migration, a new integration, a rewrite",
				"claude-opus-5", "high", "claude-opus-5", "high", ""},
			{7, "cx/7-epic", "does not fit in one turn: it is split into sub-issues before anything is written",
				"claude-opus-5", "high", "claude-opus-5", "high", ""},
		},
	}
}

// Scale returns the model and effort a role runs with on a job of this complexity. Falling back to
// the role's own is the normal case, not an error: an issue nobody estimated, a role that does not
// scale, or a label that is no longer in the config all mean "run this the way you always did".
func (c *Config) Scale(r Role, label string) (string, string) {
	cx, ok := c.LevelOf(label)
	if !ok || r.Scales == "" {
		return r.Model, r.Effort
	}
	if r.Scales == "plan" {
		return cx.PlanModel, cx.PlanEffort
	}
	return cx.Model, cx.Effort
}

// Routed says whether the two models are served by different places. Comparing the prefixes and not
// the providers themselves so that "no provider" — Anthropic, where `claude` already points — is one
// of the answers rather than a missing one.
func (c *Config) Routed(a, b string) bool {
	pa, _ := c.ProviderFor(a)
	pb, _ := c.ProviderFor(b)
	return pa.Prefix != pb.Prefix
}

// Scaled is every model+effort a role can actually run on, by the level that would give it: its own
// pair under "", and one per complexity level when it scales.
//
// What a role DECLARES is only the fallback — the pair for work nobody estimated — and reading
// its `"model": "claude-opus-5"` as a guarantee is the mistake this exists to make visible. It cost
// one: cto-review, the only role that merges, was declared on opus and quietly reviewed and merged
// on a routed model for every issue labelled below cx/5, because that is what those levels' plan
// pair said. Nothing printed the model until the run was already working.
func (c *Config) Scaled(r Role) []UsageOfModel {
	own := UsageOfModel{From: "", Model: r.Model, Effort: r.Effort}
	if r.Scales == "" {
		return []UsageOfModel{own}
	}
	out := []UsageOfModel{own}
	for _, cx := range c.Levels {
		model, effort := cx.Model, cx.Effort
		if r.Scales == "plan" {
			model, effort = cx.PlanModel, cx.PlanEffort
		}
		out = append(out, UsageOfModel{From: cx.Label, Model: model, Effort: effort})
	}
	return out
}

// UsageOfModel is one pair a role can run with, and where it comes from. `From` is "" for the role's
// own, and a complexity label for the rest.
type UsageOfModel struct {
	From   string
	Model  string
	Effort string
}

func (c *Config) LevelOf(label string) (Complexity, bool) {
	for _, cx := range c.Levels {
		if cx.Label == label {
			return cx, true
		}
	}
	return Complexity{}, false
}

func (c *Config) ComplexityLabels() map[string]bool {
	m := map[string]bool{}
	for _, cx := range c.Levels {
		m[cx.Label] = true
	}
	return m
}

// LevelTable is substituted into the prompts as $COMPLEXITY_LEVELS. The scale is configuration, so
// the prompts that estimate against it are not allowed to carry their own copy: edit the config and
// every agent reads the new one on its next turn.
func (c *Config) LevelTable() string {
	var b strings.Builder
	for _, cx := range c.Levels {
		fmt.Fprintf(&b, "  %-14s %s\n", cx.Label, cx.What)
	}
	return strings.TrimRight(b.String(), "\n")
}

func (c *Config) Role(name string) (Role, bool) {
	for _, r := range c.Roles {
		if r.Name == name {
			return r, true
		}
	}
	return Role{}, false
}

func (c *Config) RoleNames() []string {
	names := []string{"ci"}
	for _, r := range c.Roles {
		names = append(names, r.Name)
	}
	return names
}

// parseConfig is LoadConfig without the disk and without the last gate, which is what lets the
// writer read back what it just produced before anything is committed to a file. `path` is only
// ever used to name the source in an error.
func parseConfig(data []byte, path string) (*Config, error) {
	c := DefaultConfig()

	var roles []Role
	var levels []Complexity
	var providers []Provider
	section := ""
	for n, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if line == "[[role]]" {
			roles = append(roles, Role{Cadence: "always",
				Model: "claude-opus-5", Effort: "medium"})
			section = "role"
			continue
		}
		if line == "[[complexity]]" {
			// The level is the position in the file, not a key: two entries claiming to be level 3
			// is a config nobody can act on, and the order is what the scale means anyway.
			levels = append(levels, Complexity{Level: len(levels) + 1,
				PlanModel: "claude-opus-5", PlanEffort: "medium",
				Model: "claude-opus-5", Effort: "medium"})
			section = "complexity"
			continue
		}
		if line == "[[provider]]" {
			// On unless the file says otherwise: a provider nobody asked to disable is one
			// somebody wrote down on purpose.
			providers = append(providers, Provider{Enabled: true})
			section = "provider"
			continue
		}
		if strings.HasPrefix(line, "[") {
			section = strings.Trim(line, "[]")
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("%s:%d: cannot parse %q", path, n+1, line)
		}
		key, value = strings.TrimSpace(key), tomlValue(value)

		var bad error
		switch section {
		case "":
			bad = c.setTop(key, value)
		case "limits":
			bad = c.setLimits(key, value)
		case "ci":
			bad = c.setCI(key, value)
		case "labels":
			bad = c.setLabels(key, value)
		case "verdict":
			bad = c.setVerdict(key, value)
		case "role":
			if len(roles) == 0 {
				bad = fmt.Errorf("%q outside a [[role]]", key)
				break
			}
			bad = setRole(&roles[len(roles)-1], key, value)
		case "complexity":
			if len(levels) == 0 {
				bad = fmt.Errorf("%q outside a [[complexity]]", key)
				break
			}
			bad = setComplexity(&levels[len(levels)-1], key, value)
		case "provider":
			if len(providers) == 0 {
				bad = fmt.Errorf("%q outside a [[provider]]", key)
				break
			}
			bad = setProvider(&providers[len(providers)-1], key, value)
		default:
			bad = fmt.Errorf("unknown section [%s]", section)
		}
		if bad != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, n+1, bad)
		}
	}

	if len(roles) > 0 {
		c.Roles = roles
	}
	if len(levels) > 0 {
		c.Levels = levels
	}
	c.Providers = providers
	return &c, nil
}

// validate is the last gate before a daemon is built on this config. Everything here is a value the
// parser accepts on its own and that only becomes wrong once something reads it: the loop is started
// unattended, and a daemon that dies —or worse, that runs and dispatches nothing— hours after the
// edit is the most expensive way to learn about a typo.
func (c *Config) validate(path string) error {
	fail := func(format string, args ...any) error {
		return fmt.Errorf("%s: "+format, append([]any{path}, args...)...)
	}
	if c.Repo == "" {
		return fail("`repo` is required")
	}
	// `time.NewTicker` panics on a non-positive interval, so `interval = "0s"` did not misbehave —
	// it took the daemon down on its first tick, from a background process nobody was watching.
	if c.Interval <= 0 {
		return fail("`interval` is %s: the loop has to have one. Try \"30s\"", c.Interval)
	}
	if c.MaxParallel < 1 {
		c.MaxParallel = 1
	}
	// Not clamped like max_parallel: a zero here does not degrade the loop, it silently stops the
	// queue. Every PR role keeps working and no issue is ever picked up again.
	if c.MaxInFlight < 1 {
		return fail("`max_in_flight` is %d: no issue would ever be dispatched", c.MaxInFlight)
	}
	if c.CIAttempts < 1 || c.ReviewRounds < 1 {
		return fail("`ci_attempts` or `review_rounds` is zero: a branch would be out of attempts before its first try")
	}
	// A typo here does not pick a mode, it splits the daemon between the two: the launcher reads
	// anything that is not "headless" as sc while the hooks read anything that is not "sc" as
	// headless. The parser and the app both check this; the store is edited by hand too.
	if c.UI != "sc" && c.UI != "headless" {
		return fail("`ui` is %q (sc | headless)", c.UI)
	}
	// An empty prefix matches the first line of EVERY comment, so the last thing anybody said on the
	// PR becomes its verdict.
	if c.VerdictPrefix == "" {
		return fail("`verdict_prefix` is empty: every comment would be read as a verdict")
	}
	if c.Approved == "" {
		return fail("`approved` is empty: no review could ever approve anything")
	}
	// The verdict comparison is upper-cased on the comment side, and only the TOML setter used to
	// upper-case this one — a hand-edited lowercase `approved` in the store matched nothing, so
	// every approved PR re-read as changes and the loop stalled with no error anywhere.
	c.Approved = strings.ToUpper(c.Approved)

	seenRole := map[string]bool{}
	for _, r := range c.Roles {
		if r.Name == "" {
			return fail("a role with no `name`")
		}
		if seenRole[r.Name] {
			return fail("two roles named %q — only the first one is ever read", r.Name)
		}
		seenRole[r.Name] = true
		if !validEffort[r.Effort] {
			return fail("role %q: effort = %q (%s)", r.Name, r.Effort, effortList)
		}
		// cadenceMet reads anything that is not "daily" or "weekly" as never met, so a typo is not
		// ignored — it dispatches the role on every tick, spending without an error anywhere.
		switch r.Cadence {
		case "", "always", "daily", "weekly":
		default:
			return fail("role %q: cadence = %q (always | daily | weekly)", r.Name, r.Cadence)
		}
	}

	// A label nobody can tell from another silently sends every issue to the first of the two.
	seenLevel := map[string]bool{}
	for _, cx := range c.Levels {
		if cx.Label == "" {
			return fail("a level with no `label`")
		}
		if seenLevel[cx.Label] {
			return fail("two levels labelled %q", cx.Label)
		}
		seenLevel[cx.Label] = true
		if !validEffort[cx.PlanEffort] {
			return fail("%s: plan_effort = %q (%s)", cx.Label, cx.PlanEffort, effortList)
		}
		if !validEffort[cx.Effort] {
			return fail("%s: effort = %q (%s)", cx.Label, cx.Effort, effortList)
		}
	}

	// A provider is read at the moment a turn is launched, hours after this file was edited and from
	// a process nobody is watching. Everything about it that can be wrong on paper is caught here;
	// the one thing that cannot — whether the key is actually in the environment — is checked at the
	// launch, because a daemon started before its secrets are exported is not a broken config.
	seenPrefix := map[string]bool{}
	for _, p := range c.Providers {
		if p.Prefix == "" {
			return fail("a provider with no `prefix`: nothing would ever be routed to it")
		}
		if seenPrefix[p.Prefix] {
			return fail("two providers for prefix %q", p.Prefix)
		}
		seenPrefix[p.Prefix] = true
		if !strings.HasPrefix(p.BaseURL, "http://") && !strings.HasPrefix(p.BaseURL, "https://") {
			return fail("provider %q: base_url = %q, which is not a URL", p.Prefix, p.BaseURL)
		}
		if p.KeyEnv == "" {
			return fail("provider %q: `key_env` is required — name the variable holding the key, "+
				"never the key itself: keys stay in the environment or the keychain, out of the store", p.Prefix)
		}
		// A negative window would be exported as-is and read by Claude Code as a ceiling no prompt
		// can fit under, which fails every turn on this provider before the model is ever reached.
		if p.ContextTokens < 0 {
			return fail("provider %q: context_tokens = %d", p.Prefix, p.ContextTokens)
		}
	}
	return nil
}

// Checked here and not in setRole, because a level's two efforts come from a different setter and a
// role's may never be written at all. The list is wider than the three the docs name: the agent
// surface takes more, and refusing one telar simply has not heard of would be the wrong kind of
// strict.
var validEffort = map[string]bool{
	"low": true, "medium": true, "high": true, "xhigh": true, "max": true,
}

const effortList = "low | medium | high | xhigh | max"

func (c *Config) setTop(key, value string) error {
	switch key {
	case "repo":
		c.Repo = value
	case "base":
		c.Base = value
	case "interval":
		d, err := time.ParseDuration(value)
		if err != nil {
			return err
		}
		c.Interval = d
	case "max_parallel":
		return number(value, &c.MaxParallel)
	case "max_in_flight":
		return number(value, &c.MaxInFlight)
	case "ui":
		if value != "sc" && value != "headless" {
			return fmt.Errorf("ui: %q (sc | headless)", value)
		}
		c.UI = value
	case "count_main":
		c.CountMain = value == "true"
	default:
		return fmt.Errorf("unknown key %q", key)
	}
	return nil
}

func (c *Config) setLimits(key, value string) error {
	switch key {
	case "ci_attempts":
		return number(value, &c.CIAttempts)
	case "review_rounds":
		return number(value, &c.ReviewRounds)
	}
	return fmt.Errorf("unknown key %q in [limits]", key)
}

func (c *Config) setCI(key, value string) error {
	switch key {
	case "cmd":
		c.CICmd = value
	case "context":
		c.CIContext = value
	case "exclusive":
		c.CIExclusive = value == "true"
	default:
		return fmt.Errorf("unknown key %q in [ci]", key)
	}
	return nil
}

// The queue labels are configurable because they live in someone else's GitHub repo, which may
// already use its own vocabulary — including another language.
func (c *Config) setLabels(key, value string) error {
	switch key {
	case "ready":
		c.ReadyLabel = value
	case "request":
		c.RequestLabel = value
	default:
		return fmt.Errorf("unknown key %q in [labels]", key)
	}
	return nil
}

// The verdict marker is the contract between cto-review's prompt —which anyone may edit or
// translate— and the dispatcher, so both ends have to be able to move together.
func (c *Config) setVerdict(key, value string) error {
	switch key {
	case "prefix":
		c.VerdictPrefix = value
	case "approved":
		c.Approved = strings.ToUpper(value)
	default:
		return fmt.Errorf("unknown key %q in [verdict]", key)
	}
	return nil
}

func setRole(r *Role, key, value string) error {
	switch key {
	case "name":
		r.Name = value
	case "model":
		r.Model = value
	case "effort":
		r.Effort = value
	// Kept only to explain itself: `worktree = "primary"` used to run a role in your own working
	// tree, and telar ran project-manager there until it collided with the session you had open.
	case "worktree":
		return fmt.Errorf("worktree: every role gets its own worktree now — delete this line")
	case "cadence":
		if value != "always" && value != "daily" && value != "weekly" {
			return fmt.Errorf("cadence: %q (always | daily | weekly)", value)
		}
		r.Cadence = value
	case "scales":
		if value != "" && value != "plan" && value != "implement" {
			return fmt.Errorf("scales: %q (plan | implement, or the key removed)", value)
		}
		r.Scales = value
	default:
		return fmt.Errorf("unknown key %q in [[role]]", key)
	}
	return nil
}

func setProvider(p *Provider, key, value string) error {
	switch key {
	case "prefix":
		p.Prefix = value
	case "base_url":
		p.BaseURL = value
	case "enabled":
		p.Enabled = value == "true"
	case "key_env":
		p.KeyEnv = value
	case "context_tokens":
		return number(value, &p.ContextTokens)
	// One line rather than a nested table, because the reader in this file is deliberately flat:
	// `sc_alias = "deepseek-v4-pro=claude-opus-5, deepseek-v4-flash=claude-sonnet-5"`.
	case "sc_alias":
		p.SCAlias = map[string]string{}
		for _, pair := range strings.Split(value, ",") {
			mine, theirs, ok := strings.Cut(strings.TrimSpace(pair), "=")
			mine, theirs = strings.TrimSpace(mine), strings.TrimSpace(theirs)
			if !ok || mine == "" || theirs == "" {
				return fmt.Errorf("sc_alias: %q is not `mine=theirs`", strings.TrimSpace(pair))
			}
			p.SCAlias[mine] = theirs
		}
	default:
		return fmt.Errorf("unknown [[provider]] key %q", key)
	}
	return nil
}

func setComplexity(cx *Complexity, key, value string) error {
	switch key {
	case "label":
		cx.Label = value
	case "what":
		cx.What = value
	case "plan_model":
		cx.PlanModel = value
	case "plan_effort":
		cx.PlanEffort = value
	case "model":
		cx.Model = value
	case "effort":
		cx.Effort = value
	case "level":
		return fmt.Errorf("level: the level is the order of the [[complexity]] blocks — delete this line")
	default:
		return fmt.Errorf("unknown key %q in [[complexity]]", key)
	}
	return nil
}

func number(value string, into *int) error {
	n, err := strconv.Atoi(value)
	if err != nil {
		return err
	}
	*into = n
	return nil
}

func tomlValue(v string) string {
	v = strings.TrimSpace(v)
	if strings.HasPrefix(v, `"`) {
		if end := strings.Index(v[1:], `"`); end >= 0 {
			return v[1 : end+1]
		}
		return strings.Trim(v, `"`)
	}
	v, _, _ = strings.Cut(v, "#")
	return strings.TrimSpace(v)
}

// RepoRoot returns the root of the git repository containing dir. A linked worktree answers with
// the repository it belongs to and not with itself.
//
// Through the common dir and not `--show-toplevel`, which names the worktree's own root. Every
// agent telar starts runs INSIDE one of those trees, so an agent that asked telar about itself
// hashed a path nothing else shared: it got a RuntimeDir of its own, read an empty state, and was
// told the cadences had never run on a morning they had both run. It also left one orphaned
// directory in ~/.telar per run. The common dir is what every worktree of a repository shares,
// which is the instance the question is about.
//
// --path-format needs git 2.31 (2021). Older git fails the call and the error below is wrong about
// why — worth knowing if this ever has to run somewhere ancient.
func RepoRoot(dir string) (string, error) {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--path-format=absolute",
		"--git-common-dir").Output()
	if err != nil {
		return "", fmt.Errorf("%s is not inside a git repository", dir)
	}
	return filepath.EvalSymlinks(filepath.Dir(strings.TrimSpace(string(out))))
}

// RuntimeDir is where an instance keeps its state: outside the repo, on purpose. Keeping worktrees
// and artifacts inside the tree has already cost a nested lint config that broke the linter and a
// database dump an agent committed because its folder wasn't gitignored. The hash of the real path
// identifies the instance: two clones of the same repo are two different daemons.
func RuntimeDir(root string) string {
	sum := sha256.Sum256([]byte(root))
	name := filepath.Base(root) + "-" + hex.EncodeToString(sum[:4])
	return filepath.Join(home(), ".telar", name)
}

func home() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return h
}
