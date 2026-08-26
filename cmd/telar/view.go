package main

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"
)

// The view model is everything a client needs to paint telar, and nothing about how it is painted.
// It exists because the daemon used to answer in rendered text: the terminal was the only client, so
// the tables were built where the data lived. A second client cannot parse those tables — they are
// laid out for a human — so the socket carries this instead, and the text is rendered from it.
//
// Nothing here reads a clock: `At` is the instant the board was taken and every age on screen is
// measured against it. That is what makes rendering deterministic, and testable the way the
// dispatcher is.
type Board struct {
	Version string    `json:"version"`
	At      time.Time `json:"at"`
	Repo    string    `json:"repo"`
	Base    string    `json:"base"`
	Root    string    `json:"root"`
	// The rules the loop is running by, whole, so a client can show them and send them back changed.
	Config ConfigView `json:"config"`
	// True when what is in ~/.telar/config.json is NOT what this daemon is running on. It used to
	// mean "the file changed and you have to restart"; the daemon reloads on its own now, so the
	// only way to get one is a file it could not adopt — and then the loop carries on with the
	// last config that worked, which is a state worth saying out loud.
	StaleConfig bool `json:"stale_config"`
	// Why it could not be adopted, in the parser's own words, naming the line.
	ConfigError string `json:"config_error,omitempty"`
	// The pid of the daemon that is actually looping, or 0 when this board was assembled by the
	// ephemeral one that answers with the loop stopped. The two boards are identical and mean
	// opposite things: one is what telar is working on, the other is what it WOULD work on.
	DaemonPID   int `json:"daemon_pid"`
	MaxParallel int `json:"max_parallel"`
	MaxInFlight int `json:"max_in_flight"`

	// A human stopped the dispatcher. The daemon is up and everything else on this board is true:
	// the queue is real, the PRs are real, and none of it is being launched. It is not `DaemonPID
	// == 0` in another shape — that board is what telar WOULD do with nobody home, this one is what
	// telar knows and is deliberately not acting on.
	Paused bool `json:"paused"`
	// When the pause started. Absent when the loop is running: an hour paused is a coffee, six
	// hours is a loop somebody forgot they stopped, and only the instant tells them apart.
	PausedAt *time.Time `json:"paused_at,omitempty"`

	VerdictPrefix string `json:"verdict_prefix"`
	// The verdict that approves, so a client can tell "the reviewer still wants changes" from "the
	// reviewer is done" without reading the config separately. It is what decides whether a spent
	// branch would go back to address-review or to the merge.
	Approved     string `json:"approved"`
	ReadyLabel   string `json:"ready_label"`
	RequestLabel string `json:"request_label"`

	Runs    []Run     `json:"runs"`
	Foreign []Foreign `json:"foreign"`

	World    World     `json:"world"`
	Attempts Counters  `json:"attempts"`
	Rounds   Counters  `json:"rounds"`
	Cadences []Cadence `json:"cadences"`

	Sessions    []Session `json:"sessions"`
	SCAnswering bool      `json:"sc_answering"`

	Roles   []RoleView `json:"roles"`
	History []Run      `json:"history"`
}

// RoleView is a role as an operator sees it: what it spends, when it comes due on its own, and
// whether anything ever dispatches it. A client builds its "run this now" list from here — one that
// hard-codes role names goes stale the moment somebody edits the config.
type RoleView struct {
	Name    string `json:"name"`
	Model   string `json:"model"`
	Effort  string `json:"effort"`
	Cadence string `json:"cadence"`
	Scales  string `json:"scales"`
	// True for the roles nothing puts in the queue, which are exactly the ones worth offering by
	// hand. Today that is `triage`: what it reads is a backlog a human just wrote.
	Manual bool `json:"manual"`
	// True when launching the role can put code on the base branch. telar does the merge itself now,
	// so no agent runs the command any more — but cto-review's approval is what releases it, one
	// tick later and with nothing in between. The field still means what a client needs it to mean:
	// this launch can ship, and it owes the user a harder question than "are you sure".
	Merges bool `json:"merges"`
	// The variables it needs that the caller has to supply, in the order they are asked for.
	Wants []string `json:"wants"`
}

// ConfigView is the repo's config as data: the whole block, not a summary of it. A client that
// can show half the config and edit a third of it sends a human back to the terminal for the
// rest, and then there are two places to change one number — which is the problem this exists to
// remove.
//
// It is not `Config` on the wire because two of its fields cannot survive the trip: `interval` is a
// duration, and Go marshals one as a count of nanoseconds nobody would type back, and `root` is
// this machine's path to the repository, which is telar's answer and never the caller's.
type ConfigView struct {
	// Why this repository is run the way it is, and the same field on each role, level and provider
	// below. They carry what the comments of the telar.toml carried before the config moved out of
	// the repo, which was most of what that file was worth reading for.
	Note string `json:"note,omitempty"`
	Repo string `json:"repo"`
	Base string `json:"base"`
	// As it is written in the file: "30s".
	Interval    string `json:"interval"`
	MaxParallel int    `json:"max_parallel"`
	MaxInFlight int    `json:"max_in_flight"`
	UI          string `json:"ui"`
	CountMain   bool   `json:"count_main"`

	CIAttempts   int `json:"ci_attempts"`
	ReviewRounds int `json:"review_rounds"`

	CICmd       string `json:"ci_cmd"`
	CIContext   string `json:"ci_context"`
	CIExclusive bool   `json:"ci_exclusive"`

	ReadyLabel   string `json:"ready_label"`
	RequestLabel string `json:"request_label"`

	VerdictPrefix string `json:"verdict_prefix"`
	Approved      string `json:"approved"`

	Roles  []Role       `json:"roles"`
	Levels []Complexity `json:"levels"`
	// Absent from an older app's save, which is why the config below is only replaced when it is
	// sent: a window that predates this field must not delete a provider it never knew about.
	Providers []Provider `json:"providers"`
}

func configView(c *Config) ConfigView {
	v := ConfigView{
		Note: c.Note,
		Repo: c.Repo, Base: c.Base, Interval: c.Interval.String(),
		MaxParallel: c.MaxParallel, MaxInFlight: c.MaxInFlight, UI: c.UI, CountMain: c.CountMain,
		CIAttempts: c.CIAttempts, ReviewRounds: c.ReviewRounds,
		CICmd: c.CICmd, CIContext: c.CIContext, CIExclusive: c.CIExclusive,
		ReadyLabel: c.ReadyLabel, RequestLabel: c.RequestLabel,
		VerdictPrefix: c.VerdictPrefix, Approved: c.Approved,
		Roles: slices.Clone(c.Roles), Levels: slices.Clone(c.Levels),
		Providers: slices.Clone(c.Providers),
	}
	if v.Roles == nil {
		v.Roles = []Role{}
	}
	if v.Levels == nil {
		v.Levels = []Complexity{}
	}
	// Empty rather than null: the window builds its list from this, and a null would arrive as a
	// missing key that reads the same as "an older daemon", which is a different thing entirely.
	if v.Providers == nil {
		v.Providers = []Provider{}
	}
	return v
}

// config turns an answered board's config back into one telar can run on. `root` is supplied by the
// daemon and not by the caller: it is the one field of a Config that says where this instance lives,
// and a client that could set it would be choosing which repository gets written to.
//
// The level of a complexity is its position, exactly as in the file — a client that reorders the
// scale is changing what the levels mean, and renumbering here is what makes that work.
func (v ConfigView) config(root string) (*Config, error) {
	interval, err := time.ParseDuration(v.Interval)
	if err != nil {
		return nil, fmt.Errorf("interval: %q is not a duration. Try \"30s\"", v.Interval)
	}
	c := &Config{
		Root: root,
		Note: v.Note,
		Repo: v.Repo, Base: v.Base, Interval: interval,
		MaxParallel: v.MaxParallel, MaxInFlight: v.MaxInFlight, UI: v.UI, CountMain: v.CountMain,
		CIAttempts: v.CIAttempts, ReviewRounds: v.ReviewRounds,
		CICmd: v.CICmd, CIContext: v.CIContext, CIExclusive: v.CIExclusive,
		ReadyLabel: v.ReadyLabel, RequestLabel: v.RequestLabel,
		// `approved` is upper-cased by the parser and the prefix is not, so this has to agree with it
		// exactly: the file is read back and compared before it is written, and a config that reads
		// back as something else is refused as a bug rather than saved.
		VerdictPrefix: v.VerdictPrefix, Approved: strings.ToUpper(v.Approved),
		Roles: slices.Clone(v.Roles), Levels: slices.Clone(v.Levels),
		Providers: slices.Clone(v.Providers),
	}
	// `ui` is checked by the parser and never by validate, so a board sent back with a typo in it
	// would be written to the file and only refused on the next read — by which time the daemon
	// answering is one nobody can reach.
	if c.UI != "sc" && c.UI != "headless" {
		return nil, fmt.Errorf("ui: %q (sc | headless)", c.UI)
	}
	for i := range c.Levels {
		c.Levels[i].Level = i + 1
	}
	return c, nil
}

// Foreign is a branch with an agent this daemon did not launch — normally because the daemon was
// restarted while the run was working, and `live` is memory. telar knows neither what it was asked
// to do nor for how long.
type Foreign struct {
	Branch string `json:"branch"`
	Status string `json:"status"`
	// The PR the app reports on that branch, when there is one, and its state: open | merged |
	// closed. It is what makes the row explain itself instead of only naming a branch.
	PR      int    `json:"pr,omitempty"`
	PRState string `json:"pr_state,omitempty"`
	// True once that PR is merged or closed: the branch is finished whatever the app thinks its
	// agent is still doing. Such a row stays on the board to say so, but stops holding a slot and
	// stops protecting its worktree from `prune` — which is the deadlock this flag exists for. The
	// app reports `agent_status: working` forever when a turn ends without it noticing, and a branch
	// stuck that way spent one of two slots and blocked its own cleanup for hours: prune skips
	// anything in use, so the "its PR is merged" rule that reclaims every other worktree could
	// never fire on this one.
	Done bool `json:"done"`
}

// World is the last read of GitHub. ReadAt is absent when there has never been a successful one,
// which is the only case where Err means "there is nothing to show" rather than "this is one poll
// old". It is a pointer so that absence is absence: a zero date is a date, and a client that does
// arithmetic on it reports having read GitHub two million hours ago.
type World struct {
	ReadAt *time.Time  `json:"read_at,omitempty"`
	Err    string      `json:"error,omitempty"`
	PRs    []PRView    `json:"prs"`
	Issues []IssueView `json:"issues"`
	// The open issues the queue does not hold, each with the reason it is not in it. Without this the
	// backlog is invisible to every client: telar reads the whole thing and used to show the handful
	// carrying the ready label, so an issue waiting on a human decision and an issue nobody has
	// judged yet looked exactly alike — like nothing at all.
	Backlog  []BacklogIssue `json:"backlog"`
	InFlight int            `json:"in_flight"`
}

type PRView struct {
	Number    int    `json:"number"`
	Title     string `json:"title"`
	Branch    string `json:"branch"`
	Draft     bool   `json:"draft"`
	Mergeable string `json:"mergeable"`
	// green | red | running | missing, read off the one CI context that counts.
	CI string `json:"ci"`
	// The last verdict without its prefix, and whether commits landed after it — a verdict the code
	// has moved past no longer describes the code.
	Verdict   string `json:"verdict,omitempty"`
	Addressed bool   `json:"addressed"`
	// Approved and green is the end of the line here: telar reviews this branch and leaves the merge
	// to a human. Without it a client has to guess, and the only guess available is the dispatcher's
	// own prefix rule copied into a second place.
	Protected bool `json:"protected"`
}

type IssueView struct {
	Number int      `json:"number"`
	Title  string   `json:"title"`
	Size   string   `json:"size,omitempty"`
	Labels []string `json:"labels"`
}

// IssueDetailView is one issue read whole, for a client that opens it beside the queue. It is asked
// for by hand and never rides in the board: the board carries every open issue there is and is
// pushed on every event, and a body is kilobytes of prose per issue.
type IssueDetailView struct {
	Number int      `json:"number"`
	Title  string   `json:"title"`
	Body   string   `json:"body"`
	Labels []string `json:"labels"`
	Size   string   `json:"size,omitempty"`
	// Why the loop is leaving it alone, by the same rule the backlog uses, and "" for an issue the
	// queue holds. Answered here too so a panel opened on an issue the board never carried — one
	// closed since the last read, one asked for by number — still says where it stands.
	Hold      string     `json:"hold,omitempty"`
	State     string     `json:"state"`
	URL       string     `json:"url"`
	Author    string     `json:"author,omitempty"`
	CreatedAt *time.Time `json:"created_at,omitempty"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
	// The count and not the conversation: reading it is what the link is for.
	Comments int `json:"comments"`
}

// BacklogIssue is an open issue the loop will not pick up, and why. Hold is a slug and never a
// sentence: the words belong to the client, the same way every other reason on this board does.
type BacklogIssue struct {
	Number int      `json:"number"`
	Title  string   `json:"title"`
	Size   string   `json:"size,omitempty"`
	Labels []string `json:"labels"`
	Hold   string   `json:"hold"`
}

// The reasons an open issue is not queued, in the order they take precedence. The first three are
// labels telar installs and its own agents write: `project-manager.md` marks `blocked` what waits on
// a human decision and `needs-spec` what has no verifiable acceptance criteria, and `researcher.md`
// files its proposals as `proposal` and "never `ready`: these proposals are approved by a human".
// That is why they are spelled out here instead of coming from the config — they are telar's own
// vocabulary, not the repository's. The last is not a label: it is what is left when the
// project-manager has not judged the issue at all.
var backlogHolds = []string{"blocked", "needs-spec", "proposal", "untriaged"}

// holdFor answers why an issue is out of the queue, and "" for one that is in it.
func holdFor(is Issue, readyLabel string) string {
	if hasLabel(is, readyLabel) {
		return ""
	}
	for _, hold := range backlogHolds {
		if hasLabel(is, hold) {
			return hold
		}
	}
	return backlogHolds[len(backlogHolds)-1]
}

// Counters carries its limit alongside the counts because a count means nothing without one: 3 is
// healthy under a limit of 5 and terminal under a limit of 3.
type Counters struct {
	Limit int       `json:"limit"`
	Spent []Counter `json:"spent"`
}

type Counter struct {
	Branch string `json:"branch"`
	Count  int    `json:"count"`
	// An exhausted branch produces no more work and nobody is told. This is the flag a client has
	// to surface on its own.
	Exhausted bool `json:"exhausted"`
}

type Cadence struct {
	Role    string `json:"role"`
	Every   string `json:"every"`
	Last    string `json:"last,omitempty"`
	Overdue bool   `json:"overdue"`
}

// Session is one worktree as the host app sees it. Attention is why it is on the board at all: it is
// the app saying the agent stopped to ask a human something — and it is only sent while that agent
// is still there to answer, and only when the turn is not one of telar's own. See asksYou.
type Session struct {
	Branch      string `json:"branch"`
	AgentStatus string `json:"agent_status"`
	Attention   string `json:"attention,omitempty"`
	Additions   int    `json:"additions"`
	Deletions   int    `json:"deletions"`
	Tabs        []Tab  `json:"tabs"`
}

type Tab struct {
	Title string `json:"title"`
	State string `json:"state"`
}

type RunDetail struct {
	Run
	At         time.Time `json:"at"`
	Live       bool      `json:"live"`
	Agent      string    `json:"agent,omitempty"`
	LogPath    string    `json:"log_path"`
	Log        []string  `json:"log"`
	LogMissing bool      `json:"log_missing"`
}

// ─── assembling it ───────────────────────────────────────────────────────────────────────────────

// runs is the cheap half of the board: what is in flight right now, without asking GitHub. `ls`
// stops here, and it is the one a client can afford to ask for every second.
func (d *Daemon) runs(items []Item) Board {
	cfg := d.config()
	unread := d.configError()
	b := Board{
		Version:       version,
		At:            time.Now().UTC(),
		Repo:          cfg.Repo,
		Base:          cfg.Base,
		Root:          cfg.Root,
		Config:        configView(cfg),
		StaleConfig:   unread != "",
		ConfigError:   unread,
		MaxParallel:   cfg.MaxParallel,
		MaxInFlight:   cfg.MaxInFlight,
		VerdictPrefix: cfg.VerdictPrefix,
		Approved:      cfg.Approved,
		ReadyLabel:    cfg.ReadyLabel,
		RequestLabel:  cfg.RequestLabel,
		Runs:          d.Live(),
	}
	if pid, alive := DaemonAlive(d.dir); alive {
		b.DaemonPID = pid
	}
	if paused, since := d.state.PausedSince(); paused {
		b.Paused = true
		if !since.IsZero() {
			at := since.UTC()
			b.PausedAt = &at
		}
	}
	held := d.foreignFrom(items)
	for _, branch := range slices.Sorted(maps.Keys(held)) {
		b.Foreign = append(b.Foreign, held[branch])
	}

	// The limits and the cadence marks come from memory, not from the network, so they belong to the
	// cheap half: a client handed a board without them reads limit 0 and paints "3/0".
	attempts, rounds, cadence := d.state.Snapshot()
	b.Attempts = counters(attempts, cfg.CIAttempts)
	b.Rounds = counters(rounds, cfg.ReviewRounds)
	b.History = d.state.Past()
	for _, r := range cfg.Roles {
		b.Roles = append(b.Roles, RoleView{
			Name: r.Name, Model: r.Model, Effort: r.Effort, Cadence: r.Cadence, Scales: r.Scales,
			Manual: r.Name == "triage", Merges: r.Name == "cto-review",
			Wants: RoleWants(r.Name),
		})
		if r.Cadence == "always" {
			continue
		}
		b.Cadences = append(b.Cadences, Cadence{
			Role: r.Name, Every: r.Cadence, Last: cadence[r.Name],
			Overdue: overdue(r.Cadence, cadence[r.Name]),
		})
	}
	b.normalize()
	return b
}

// view is the whole board: the runs, plus everything that has to be asked of GitHub and of the app.
// The app is asked once and the answer feeds both the foreign branches and the sessions — two calls
// used to disagree with each other whenever an agent finished between them.
func (d *Daemon) view() Board {
	cfg := d.config()
	items := Watch()
	b := d.runs(items)
	b.SCAnswering = len(items) > 0

	seen, err := d.world()
	b.World = World{}
	if !seen.at.IsZero() {
		at := seen.at.UTC()
		b.World.ReadAt = &at
	}
	if err != nil {
		b.World.Err = err.Error()
	}
	withPR := map[string]bool{}
	for _, p := range seen.prs {
		withPR[p.HeadRefName] = true
	}
	// Counted by the dispatcher's own function rather than by a second one that looked right. The
	// board used to count PRs on issue branches and nothing else, so an auto-implement still working
	// on the branch where its PR does not exist yet was invisible: with one PR open and one issue
	// being written, the board said one of four and the dispatcher was working with two.
	b.World.InFlight = inFlight(Input{PRs: seen.prs, Busy: d.busy(), BranchesWithPR: withPR})
	for _, p := range seen.prs {
		v, at := verdict(p, cfg.VerdictPrefix)
		b.World.PRs = append(b.World.PRs, PRView{
			Number: p.Number, Title: p.Title, Branch: p.HeadRefName, Draft: p.IsDraft,
			Mergeable: p.Mergeable, CI: ciState(p, cfg.CIContext),
			Verdict: v, Addressed: v != "" && at < lastCommit(p),
			Protected: protectedBranch(p.HeadRefName),
		})
	}
	levels := cfg.ComplexityLabels()
	for _, is := range seen.issues {
		var labels []string
		size := ""
		for _, l := range is.Labels {
			labels = append(labels, l.Name)
			if levels[l.Name] {
				size = l.Name
			}
		}
		if hold := holdFor(is, cfg.ReadyLabel); hold != "" {
			b.World.Backlog = append(b.World.Backlog, BacklogIssue{
				Number: is.Number, Title: is.Title, Size: size, Labels: labels, Hold: hold})
			continue
		}
		b.World.Issues = append(b.World.Issues,
			IssueView{Number: is.Number, Title: is.Title, Size: size, Labels: labels})
	}

	// The app's worktrees live outside the repo, so the filter cannot be the path: ours are exactly
	// the ones git knows as worktrees of this root. That map is also where the branch comes from —
	// the app's own `branch` field carries a worktree name, or a path, whenever there is no branch.
	ours := branchesByPath(cfg.Root)
	running := d.busy()
	for _, it := range items {
		branch, mine := ours[realPath(it.Path)]
		if !mine {
			continue
		}
		// Attention outlives the agent it was about: the app still flagged `completion` on
		// claude/issue-223 long after telar had verified that turn and closed its session, and the
		// board answered with a banner sending you to open a tab that was not there any more. It is
		// a question somebody is waiting on, so it is only worth a word while somebody is there.
		s := Session{Branch: branch, AgentStatus: it.AgentStatus,
			Additions: it.Diff.Additions, Deletions: it.Diff.Deletions}
		if it.HasLiveAgent() && d.asksYou(it, branch, running) {
			s.Attention = it.Attention
		}
		for _, t := range it.Sessions {
			s.Tabs = append(s.Tabs, Tab{Title: t.Title, State: t.State})
		}
		b.Sessions = append(b.Sessions, s)
	}
	b.normalize()
	return b
}

// asksYou is whether the app's attention flag is a human's to answer. `completion` is the Stop hook
// under another name — a turn ended — and a turn telar launched ends into telar: the run is
// verified and its session closed a tick or two later. Forwarding it flew "an agent is waiting for
// you" over PR #7 while its own cto-review was being closed and the merge that review had approved
// was already due, which is the loop working rather than a question for anybody.
//
// Any other value is somebody stopping to ask, and it reaches the board whoever launched the turn.
// So does `completion` in a tree telar is running nothing in and has closed nothing in: that is your
// own tab, and its turn ending is the whole reason you wanted to be told.
func (d *Daemon) asksYou(it Item, branch string, running map[string]bool) bool {
	if it.Attention != "completion" {
		return true
	}
	return !running[branch] && !d.abandoned(realPath(it.Path))
}

// A typed client tells `null` from `[]`, and should not have to: an empty board is empty, not
// missing. Every list goes out as a list.
func (b *Board) normalize() {
	if b.Runs == nil {
		b.Runs = []Run{}
	}
	if b.Foreign == nil {
		b.Foreign = []Foreign{}
	}
	if b.World.PRs == nil {
		b.World.PRs = []PRView{}
	}
	if b.World.Issues == nil {
		b.World.Issues = []IssueView{}
	}
	if b.World.Backlog == nil {
		b.World.Backlog = []BacklogIssue{}
	}
	if b.Cadences == nil {
		b.Cadences = []Cadence{}
	}
	if b.Sessions == nil {
		b.Sessions = []Session{}
	}
	if b.Attempts.Spent == nil {
		b.Attempts.Spent = []Counter{}
	}
	if b.Rounds.Spent == nil {
		b.Rounds.Spent = []Counter{}
	}
	if b.Roles == nil {
		b.Roles = []RoleView{}
	}
	if b.History == nil {
		b.History = []Run{}
	}
	// A run recorded before this version has no subagents at all, and it travels in the history for
	// another hundred runs: `null` there would reach a client as "missing" rather than "none".
	for _, rs := range [][]Run{b.Runs, b.History} {
		for i := range rs {
			if rs[i].Subagents == nil {
				rs[i].Subagents = []Subagent{}
			}
		}
	}
	for i := range b.Sessions {
		if b.Sessions[i].Tabs == nil {
			b.Sessions[i].Tabs = []Tab{}
		}
	}
	for i := range b.World.Issues {
		if b.World.Issues[i].Labels == nil {
			b.World.Issues[i].Labels = []string{}
		}
	}
	for i := range b.World.Backlog {
		if b.World.Backlog[i].Labels == nil {
			b.World.Backlog[i].Labels = []string{}
		}
	}
}

// The read goes to GitHub every time and nothing here is cached: the daemon's cached world holds
// what the loop needs to decide, and this is asked for by somebody who has the issue open in front
// of them and wants what it says now.
func (d *Daemon) issueDetail(number int) (IssueDetailView, error) {
	cfg := d.config()
	full, err := ReadIssue(cfg.Repo, number)
	if err != nil {
		return IssueDetailView{}, err
	}
	levels := cfg.ComplexityLabels()
	out := IssueDetailView{
		Number: full.Number, Title: full.Title, Body: full.Body, Labels: []string{},
		State: strings.ToLower(full.State), URL: full.URL, Author: full.Author.Login,
		Hold:     holdFor(Issue{Number: full.Number, Title: full.Title, Labels: full.Labels}, cfg.ReadyLabel),
		Comments: len(full.Comments),
	}
	for _, l := range full.Labels {
		out.Labels = append(out.Labels, l.Name)
		if levels[l.Name] {
			out.Size = l.Name
		}
	}
	if !full.CreatedAt.IsZero() {
		out.CreatedAt = &full.CreatedAt
	}
	if !full.UpdatedAt.IsZero() {
		out.UpdatedAt = &full.UpdatedAt
	}
	return out, nil
}

func (d *Daemon) runDetail(id string) (RunDetail, bool) {
	d.mu.Lock()
	r, live := d.live[id]
	var found Run
	if live {
		found = r.clone()
	}
	d.mu.Unlock()
	if !live {
		for _, h := range d.state.History {
			if h.ID == id {
				found = h
			}
		}
		if found.ID == "" {
			return RunDetail{}, false
		}
	}

	if found.Subagents == nil {
		found.Subagents = []Subagent{}
	}
	out := RunDetail{Run: found, At: time.Now().UTC(), Live: live, LogPath: d.logPath(id)}
	if live && d.config().UI == "sc" && found.Worktree != "" {
		out.Agent = AgentState(targetOf(found), found.Worktree)
	}
	data, err := os.ReadFile(out.LogPath)
	if err != nil {
		out.LogMissing = true
	} else {
		out.Log = splitLines(string(data))
		if len(out.Log) > logTail {
			out.Log = out.Log[len(out.Log)-logTail:]
		}
	}
	if out.Log == nil {
		out.Log = []string{}
	}
	return out, true
}

const logTail = 20

func counters(data map[string]int, limit int) Counters {
	c := Counters{Limit: limit}
	for _, branch := range sortedIntKeys(data) {
		c.Spent = append(c.Spent, Counter{branch, data[branch], data[branch] >= limit})
	}
	return c
}

// A role that has never run is overdue by definition: its work is due and nothing has done it.
func overdue(every, last string) bool {
	switch every {
	case "daily":
		return last != Today()
	case "weekly":
		return last != Week()
	}
	return false
}

// Age measured against the board's own instant, so every row on one board agrees with the others.
func (b Board) age(r Run) time.Duration { return age(r, b.At) }

func (r RunDetail) age() time.Duration { return age(r.Run, r.At) }

func age(r Run, now time.Time) time.Duration {
	if !r.Ended.IsZero() {
		return r.Ended.Sub(r.Started)
	}
	return now.Sub(r.Started)
}
