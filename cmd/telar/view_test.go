package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// The rendering is pure —a Board in, a string out— so it is pinned the way the dispatcher is: with a
// board holding every state that has ever mattered, and the exact text it has to produce. A column
// that shifts by one space is a diff here, not a surprise in somebody's terminal.
func sampleBoard() Board {
	at := time.Date(2026, 8, 7, 14, 0, 0, 0, time.UTC)
	started := time.Date(2026, 8, 7, 9, 0, 0, 0, time.UTC)
	at30 := at.Add(-30 * time.Second)
	return Board{
		Version: "9.9.9", At: at, Repo: "acme/widgets", Base: "main",
		DaemonPID: 4242, MaxParallel: 4, MaxInFlight: 4,
		// A config that cannot be parsed does not stop the loop: the board says so and everything
		// below it is what the daemon is still going by.
		StaleConfig: true, ConfigError: `telar.toml:12: unknown key "max_paralel"`,
		VerdictPrefix: "VERDICT:", ReadyLabel: "ready",
		// What a run was launched with is on the row: the model and the effort AFTER the complexity
		// scaling, which is the only place they are ever written down. `merge` is the case with
		// nothing to say — it is not an agent — and it says so rather than borrowing a model.
		Runs: []Run{
			{ID: "issue-42", Role: "auto-implement", Branch: "claude/issue-42",
				Phase: "working", Event: "wrote the migration", Started: started,
				Model: "claude-sonnet-5", Effort: "medium"},
			{ID: "cto-118", Role: "cto-review", Branch: "claude/issue-118",
				Phase: "verifying", Started: started, Model: "claude-opus-5", Effort: "high"},
			{ID: "merge-7", Role: "merge", Branch: "claude/issue-7",
				Phase: "merging", Event: "merged PR #7", Started: started},
		},
		Foreign: []Foreign{{Branch: "feature/hand-written", Status: "working"}},
		World: World{
			ReadAt: &at30, InFlight: 2,
			PRs: []PRView{
				{Number: 118, Title: "Add the notifications module", Branch: "claude/issue-118",
					CI: "green", Verdict: "APPROVED"},
				{Number: 7, Title: "Rework the exporter", Branch: "claude/issue-7",
					CI: "running", Verdict: "CHANGES", Addressed: true},
				{Number: 42, Title: "Fix the tenancy leak in the report exporter",
					Branch: "claude/issue-42", CI: "red", Mergeable: "CONFLICTING"},
			},
			Issues: []IssueView{
				{Number: 201, Title: "Support webhooks", Size: "cx/5-large"},
				{Number: 202, Title: "Typo in the settings page"},
			},
			// The four reasons an open issue is not in the queue, out of order on the wire and
			// grouped by the renderer, because the daemon answers in data and only the client lays
			// it out.
			Backlog: []BacklogIssue{
				{Number: 203, Title: "Nobody has looked at this one", Hold: "untriaged"},
				{Number: 204, Title: "Move to the new billing provider", Hold: "blocked",
					Size: "cx/8-epic", Labels: []string{"blocked", "cx/8-epic"}},
				{Number: 205, Title: "Add a public changelog", Hold: "proposal",
					Labels: []string{"proposal"}},
				{Number: 206, Title: "Rework the exporter", Hold: "needs-spec",
					Labels: []string{"needs-spec"}},
				{Number: 207, Title: "Decide what happens to the old API keys", Hold: "blocked",
					Labels: []string{"blocked"}},
			},
		},
		Attempts: Counters{Limit: 3, Spent: []Counter{
			{"claude/issue-42", 3, true}, {"claude/issue-7", 1, false},
		}},
		Rounds:   Counters{Limit: 3, Spent: []Counter{{"claude/issue-7", 2, false}}},
		Cadences: []Cadence{{"project-manager", "daily", "2026-08-07", false}, {"researcher", "weekly", "", true}},
		Sessions: []Session{
			{Branch: "claude/issue-42", AgentStatus: "working", Attention: "completion",
				Additions: 120, Deletions: 8, Tabs: []Tab{{Title: "implement the exporter", State: "idle"}}},
			{Branch: "claude/issue-118", AgentStatus: "working", Additions: 4, Deletions: 0},
		},
		SCAnswering: true,
	}
}

// The three states a subagent is read in —queued, running, done— and the two ways it gets its model:
// asked for by name, or inherited from the run because nobody chose one. All four are on the same
// board because the app shows exactly one agent per worktree however wide the turn fanned out, and
// this view is the only place the rest of them exist.
func sampleDetail() RunDetail {
	at := time.Date(2026, 8, 7, 14, 0, 0, 0, time.UTC)
	stopped := at.Add(-72 * time.Minute)
	return RunDetail{
		Run: Run{ID: "issue-42", Role: "auto-implement", Branch: "claude/issue-42",
			Worktree: "/tmp/wt/issue-42", Phase: "working", Event: "wrote the migration",
			Vars:    map[string]string{"ISSUE": "42", "BRANCH": "claude/issue-42", "COMPLEXITY": "cx/5-large"},
			Started: at.Add(-90 * time.Minute),
			Model:   "claude-opus-5", Effort: "high",
			Subagents: []Subagent{
				{ID: "abd492075bdc33230", Type: "Explore", Task: "Read the exporter's tests",
					Model: "claude-haiku-4-5-20251001", Effort: "high",
					Started: at.Add(-80 * time.Minute), Ended: &stopped,
					Turns: 12, Tools: 9, Tokens: 8420,
					Result: "nothing covers the tenancy filter"},
				{ID: "f10c2b7419aa0e33", Type: "general-purpose", Task: "Port the fixtures",
					Model: "claude-opus-5", Effort: "high", Inherited: true,
					Started: at.Add(-70 * time.Minute),
					Turns:   4, Tools: 6, Tokens: 2100, Activity: "Edit fixtures_test.go"},
				{Type: "Plan", Task: "Design the tenancy migration", Model: "sonnet", Effort: "high",
					Started: at.Add(-2 * time.Minute)},
			}},
		At: at, Live: true, Agent: "working",
		LogPath: "/tmp/runs/issue-42/output.log",
		Log:     []string{"starting", "wrote the migration"},
	}
}

// The one line that ends in whitespace is the run with no event yet, and it is written out rather
// than trimmed: the columns are what this test is for.
const wantBoard = `telar 9.9.9 · 2026-08-07T14:00:00Z · acme/widgets

⚠️  the config cannot be run: telar.toml:12: unknown key "max_paralel"
    still looping on the last config that worked. ` + "`telar config`" + ` prints it

── runs (4/4)
  ID                       ROLE             BRANCH                         PHASE          MODEL                       AGE  LAST
  issue-42                 auto-implement   claude/issue-42                working        claude-sonnet-5 · medium 5h0m0s  wrote the migration
  cto-118                  cto-review       claude/issue-118               verifying      claude-opus-5 · high     5h0m0s  ` + `
  merge-7                  merge            claude/issue-7                 merging        —                        5h0m0s  merged PR #7
  —                        not ours         feature/hand-written           working        —                             —  an agent in the app holds this branch

── PRs · read 30s ago
  #118  🟢 green      VERDICT: APPROVED              Add the notifications module
  #7    🟡 running    VERDICT: CHANGES (addressed)   Rework the exporter
  #42   🔴 red        no verdict                     Fix the tenancy leak in the report exporter

  in flight: 2/4

── queue: 2 issue(s) labelled ready
  #201  cx/5-large     Support webhooks
  #202  not sized      Typo in the settings page

── backlog: 5 issue(s) open and not labelled ready
  #204  blocked        Move to the new billing provider
  #207  blocked        Decide what happens to the old API keys
  #206  needs-spec     Rework the exporter
  #205  proposal       Add a public changelog
  #203  untriaged      Nobody has looked at this one

── CI fix attempts spent (limit 3)
  claude/issue-42                          3/3  ⚠️  spent: waiting for a human
  claude/issue-7                           1/3

── review rounds spent (limit 3)
  claude/issue-7                           2/3

── cadences
  project-manager      daily    last: 2026-08-07
  researcher           weekly   last: never  · due

── sessions in super.engineering
  claude/issue-42                working    +120/-8  ⚠️  WAITING FOR YOU (completion)
    · implement the exporter                       idle
  claude/issue-118               working    +4/-0
`

const wantDetail = `issue-42 · auto-implement
  branch    claude/issue-42
  worktree  /tmp/wt/issue-42
  phase     working
  model     claude-opus-5 · high
  age       1h30m0s
  last      wrote the migration
  complexity cx/5-large
  issue     42
  agent     working

── subagents (3 · 1 running)
  Explore            done     claude-haiku-4-5-20251001 · high                 8m0s  9 tools · 8.4k out
    task  Read the exporter's tests
    said  nothing covers the tenancy filter
  general-purpose    running  claude-opus-5 · high (inherited)              1h10m0s  6 tools · 2.1k out
    task  Port the fixtures
    now   Edit fixtures_test.go
  Plan               queued   sonnet · high
    task  Design the tenancy migration

── last lines of /tmp/runs/issue-42/output.log
  starting
  wrote the migration
`

// History is the half of state.json the terminal could not read until now, and the three states
// that matter are here: a run that closed, one that failed, and one nobody was left to close.
func TestRenderHistory(t *testing.T) {
	at := time.Date(2026, 8, 7, 14, 0, 0, 0, time.UTC)
	v := Board{At: at, History: []Run{
		{ID: "cto-118", Role: "cto-review", Started: at.Add(-2 * time.Hour),
			Ended: at.Add(-2*time.Hour - -3*time.Minute)},
		{ID: "issue-42", Role: "auto-implement", Started: at.Add(-5 * time.Hour),
			Ended: at.Add(-4 * time.Hour), Error: "finished without leaving any work:\nthe dispatcher still wants it"},
		{ID: "pm", Role: "project-manager", Started: at.Add(-9 * time.Hour), Phase: "killed",
			Ended: at.Add(-9*time.Hour - -20*time.Second)},
	}}

	want := `  ENDED               ID                       ROLE                 TOOK  RESULT
  2026-08-07 12:03:00 cto-118                  cto-review           3m0s  ok
  2026-08-07 10:00:00 issue-42                 auto-implement     1h0m0s  ⚠️  finished without leaving any work:
  2026-08-07 05:00:20 pm                       project-manager       20s  killed
`
	if got := renderHistory(v, 20); got != want {
		t.Errorf("history mismatch\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}

	t.Run("nothing recorded says so", func(t *testing.T) {
		if got := renderHistory(Board{At: at}, 20); !strings.Contains(got, "no runs recorded") {
			t.Errorf("an empty history should say so: %q", got)
		}
	})

	// Truncating in silence would read as "that is all there was", which is the one thing a history
	// must never say.
	t.Run("what was cut off is named", func(t *testing.T) {
		got := renderHistory(v, 1)
		if !strings.Contains(got, "2 more · telar history -n 3") {
			t.Errorf("a truncated history should say what it dropped:\n%s", got)
		}
	})
}

func TestRenderBoard(t *testing.T) {
	if got := renderBoard(sampleBoard()); got != wantBoard {
		t.Errorf("board mismatch\n--- got ---\n%s\n--- want ---\n%s", got, wantBoard)
	}
}

// A repo where every open issue is queued has no backlog to explain, and a heading over nothing
// reads as a section that failed to load.
func TestRenderBoardWithoutBacklog(t *testing.T) {
	v := sampleBoard()
	v.World.Backlog = nil
	got := renderBoard(v)
	if strings.Contains(got, "backlog") {
		t.Errorf("a board with nothing outside the queue should not print a backlog section:\n%s", got)
	}
	if !strings.Contains(got, "── queue: 2 issue(s) labelled ready") {
		t.Errorf("the queue should be untouched by the backlog being empty:\n%s", got)
	}
}

// The one place the two sections have to agree: telling somebody to label an issue while saying
// nothing about the issues sitting right there sends them to GitHub to count them.
func TestRenderEmptyQueueOverABacklog(t *testing.T) {
	v := sampleBoard()
	v.World.Issues = nil
	got := renderBoard(v)
	for _, want := range []string{
		"── queue: 0 issue(s) labelled ready",
		"nothing waiting: label one of the 5 issue(s) below ready to queue it",
		"── backlog: 5 issue(s) open and not labelled ready",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("an empty queue over a backlog should say %q:\n%s", want, got)
		}
	}

	t.Run("with nothing open at all it still says how to queue one", func(t *testing.T) {
		v.World.Backlog = nil
		if got := renderBoard(v); !strings.Contains(got, "nothing waiting: label an issue ready to queue it") {
			t.Errorf("an empty world should keep the original sentence:\n%s", got)
		}
	})
}

// Why an issue is out of the queue, which is the whole point of the backlog: `blocked` and
// `needs-spec` are what the project-manager marks, `proposal` is what the researcher files and never
// marks ready, and everything else is an issue nobody has judged yet.
func TestHoldFor(t *testing.T) {
	labelled := func(names ...string) Issue {
		is := Issue{Number: 1, Title: "Something"}
		for _, n := range names {
			is.Labels = append(is.Labels, Label{Name: n})
		}
		return is
	}
	for _, c := range []struct {
		name   string
		issue  Issue
		want   string
		labels []string
	}{
		{name: "queued issues are never in the backlog", issue: labelled("ready", "cx/2-small"), want: ""},
		// A human labels `ready` on top of whatever the project-manager left, and the queue is the
		// answer whichever order the two happened in.
		{name: "ready wins over every hold", issue: labelled("blocked", "needs-spec", "proposal", "ready"), want: ""},
		{name: "blocked", issue: labelled("blocked"), want: "blocked"},
		{name: "needs-spec", issue: labelled("needs-spec"), want: "needs-spec"},
		{name: "proposal", issue: labelled("proposal"), want: "proposal"},
		{name: "blocked before needs-spec", issue: labelled("needs-spec", "blocked"), want: "blocked"},
		{name: "blocked before proposal", issue: labelled("proposal", "blocked"), want: "blocked"},
		{name: "needs-spec before proposal", issue: labelled("proposal", "needs-spec"), want: "needs-spec"},
		{name: "no labels at all", issue: labelled(), want: "untriaged"},
		{name: "labels that say nothing about the queue", issue: labelled("bug", "cx/3-medium"), want: "untriaged"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := holdFor(c.issue, "ready"); got != c.want {
				t.Errorf("holdFor = %q, want %q", got, c.want)
			}
		})
	}

	// The ready label is configuration: a repo that calls it `approved` queues on that word and on
	// nothing else, and `ready` is then just another label nobody in telar reads.
	t.Run("the ready label comes from the config", func(t *testing.T) {
		if got := holdFor(labelled("ready"), "approved"); got != "untriaged" {
			t.Errorf("holdFor = %q, want %q", got, "untriaged")
		}
		if got := holdFor(labelled("approved"), "approved"); got != "" {
			t.Errorf("holdFor = %q, want the queue", got)
		}
	})
}

// A client one version behind a daemon should be missing a heading, never an issue: a hold this
// build has no name for still gets its row, after the ones it knows.
func TestRenderBacklogKeepsAHoldItDoesNotKnow(t *testing.T) {
	got := renderBacklog(World{Backlog: []BacklogIssue{
		{Number: 9, Title: "From a newer daemon", Hold: "waiting-on-legal"},
		{Number: 8, Title: "Nobody has looked at this one", Hold: "untriaged"},
	}}, "ready")
	want := "── backlog: 2 issue(s) open and not labelled ready\n" +
		"  #8    untriaged      Nobody has looked at this one\n" +
		"  #9    waiting-on-legal From a newer daemon\n\n"
	if got != want {
		t.Errorf("backlog mismatch\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

func TestRenderDetail(t *testing.T) {
	if got := renderDetail(sampleDetail()); got != wantDetail {
		t.Errorf("detail mismatch\n--- got ---\n%s\n--- want ---\n%s", got, wantDetail)
	}
}

// `merge` and `ci` are not agents: no model, no effort, no subagents. There is no line for any of
// it, because a dash there would be a fact of its own — "it ran on nothing" — where the truth is
// that nothing ran. The worktree line is empty for the same reason and is written out rather than
// trimmed: a merge resolves no tree at all.
func TestRenderDetailOfSomethingThatIsNotAnAgent(t *testing.T) {
	at := time.Date(2026, 8, 7, 14, 0, 0, 0, time.UTC)
	r := RunDetail{
		Run: Run{ID: "merge-7", Role: "merge", Branch: "claude/issue-7",
			Phase: "done", Event: "merged PR #7, and claude/issue-7 is gone from the remote",
			Vars: map[string]string{"PR": "7"}, Started: at.Add(-4 * time.Second)},
		At: at, LogPath: "/tmp/runs/merge-7/output.log", LogMissing: true,
	}
	want := "merge-7 · merge\n" +
		"  branch    claude/issue-7\n" +
		"  worktree  \n" +
		"  phase     done\n" +
		"  age       4s\n" +
		"  last      merged PR #7, and claude/issue-7 is gone from the remote\n" +
		"  pr        7\n" +
		"\n── last lines of /tmp/runs/merge-7/output.log\n" +
		"  (no log yet)\n"
	if got := renderDetail(r); got != want {
		t.Errorf("detail mismatch\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

// `telar config` is the screen somebody reads right before editing ~/.telar/config.json, so every
// key it prints has to be the flat JSON key as it appears in that file — a heading-style `cmd` or
// `prefix` sends the reader grepping for a key the store does not contain.
func TestRenderConfig(t *testing.T) {
	c := &Config{
		Repo: "owner/project", Base: "main", Interval: 30 * time.Second,
		MaxParallel: 3, MaxInFlight: 4, UI: "headless", CountMain: true,
		CIAttempts: 3, ReviewRounds: 2,
		CICmd: ".telar/ci.sh", CIContext: "local CI", CIExclusive: true,
		ReadyLabel: "ready", RequestLabel: "request",
		VerdictPrefix: "VERDICT:", Approved: "APPROVED",
		Roles: []Role{{Name: "cto-review", Model: "claude-opus-5", Effort: "high",
			Cadence: "always", Scales: "plan"}},
		Levels: []Complexity{{Level: 1, Label: "cx/1-trivial", What: "a typo: a couple of lines",
			PlanModel: "claude-sonnet-5", PlanEffort: "low", Model: "claude-sonnet-5", Effort: "low"}},
	}

	want := StorePath() + "\n\n" +
		"  repo             owner/project\n" +
		"  base             main\n" +
		"  interval         30s\n" +
		"  max_parallel     3\n" +
		"  max_in_flight    4\n" +
		"  ui               headless\n" +
		"  count_main       true\n" +
		"\n── limits\n" +
		"  ci_attempts      3\n" +
		"  review_rounds    2\n" +
		"\n── ci\n" +
		"  ci_cmd           .telar/ci.sh\n" +
		"  ci_context       local CI\n" +
		"  ci_exclusive     true\n" +
		"\n── labels\n" +
		"  ready_label      ready\n" +
		"  request_label    request\n" +
		"\n── verdict\n" +
		"  verdict_prefix   VERDICT:\n" +
		"  approved         APPROVED\n" +
		"\n── roles\n" +
		"  cto-review         claude-opus-5    high     always   plan\n" +
		"\n── complexity, cheapest first\n" +
		"  1 cx/1-trivial   plan claude-sonnet-5 low     build claude-sonnet-5 low\n" +
		"    a typo: a couple of lines\n"
	if got := renderConfig(c, ""); got != want {
		t.Errorf("config mismatch\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

// Every run recorded before this version has no subagents at all, and it goes on travelling in the
// history for another hundred runs. A typed client tells `null` from `[]` and should not have to:
// none is not the same answer as missing.
func TestSubagentsAlwaysGoOutAsAList(t *testing.T) {
	b := Board{Runs: []Run{{ID: "issue-42"}}, History: []Run{{ID: "cto-118"}}}
	b.normalize()
	data, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(data), `"subagents":[]`); n != 2 {
		t.Errorf("%d of the 2 runs on the board answered with a list:\n%s", n, data)
	}
	if strings.Contains(string(data), `"subagents":null`) {
		t.Error("a run went out with `subagents: null`, which a client reads as missing")
	}
}

// An empty backlog is an empty backlog and not a daemon too old to have one, and an issue with no
// labels is an issue with no labels. A typed client should not have to tell `null` from `[]` to
// know which.
func TestBacklogAlwaysGoesOutAsAList(t *testing.T) {
	b := Board{World: World{Backlog: []BacklogIssue{{Number: 1, Hold: "untriaged"}}}}
	b.normalize()
	data, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"labels":[]`) {
		t.Errorf("a backlog issue with no labels answered with null:\n%s", data)
	}

	empty := Board{}
	empty.normalize()
	data, err = json.Marshal(empty)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"backlog":[]`) {
		t.Errorf("an empty backlog answered with null:\n%s", data)
	}
}

// An empty board is the state telar is in most of the time, and the one where a client is most
// likely to be handed a nil slice and paint nothing at all.
func TestRenderEmptyBoard(t *testing.T) {
	v := Board{Version: "9.9.9", At: time.Date(2026, 8, 7, 14, 0, 0, 0, time.UTC), Repo: "acme/widgets"}
	got := renderBoard(v)
	// The daemon warning belongs here and not with the other empty-state lines: a board with no pid
	// is the one a stopped loop answers, and everything else on it means nothing without it.
	for _, want := range []string{"no live runs", "not read yet", "sc is not answering", "no daemon"} {
		if !strings.Contains(got, want) {
			t.Errorf("an empty board should say %q:\n%s", want, got)
		}
	}
}

// A world that was read once and then failed to refresh still shows its PRs: an old board beats no
// board, as long as it says it is old.
func TestRenderStaleWorld(t *testing.T) {
	at := time.Date(2026, 8, 7, 14, 0, 0, 0, time.UTC)
	twoAgo := at.Add(-2 * time.Minute)
	v := Board{Version: "9.9.9", At: at, World: World{
		ReadAt: &twoAgo, Err: "gh: API rate limit exceeded",
		PRs: []PRView{{Number: 1, Title: "Something", CI: "green"}},
	}}
	got := renderBoard(v)
	for _, want := range []string{"read 2m0s ago", "last refresh failed", "#1"} {
		if !strings.Contains(got, want) {
			t.Errorf("a stale world should say %q:\n%s", want, got)
		}
	}
}

// A paused board is not a stopped one: the daemon is there, everything on the board is true, and a
// human told it not to launch. Both lines can be up at once — a pause outlives the daemon that was
// asked for it — so neither may replace the other.
func TestRenderPausedBoard(t *testing.T) {
	v := sampleBoard()
	since := v.At.Add(-90 * time.Minute)
	v.Paused, v.PausedAt = true, &since
	got := renderBoard(v)
	if !strings.Contains(got, "⏸  paused for 1h30m0s: nothing is dispatched. `telar resume` starts the loop again") {
		t.Errorf("a paused board should say so, and say for how long:\n%s", got)
	}
	if !strings.Contains(got, "── queue: 2 issue(s) labelled ready") {
		t.Errorf("a pause changes nothing else on the board:\n%s", got)
	}

	t.Run("a daemon too old to carry the instant still says it is paused", func(t *testing.T) {
		v.PausedAt = nil
		if got := renderBoard(v); !strings.Contains(got, "⏸  paused: nothing is dispatched") {
			t.Errorf("a pause with no instant should still be announced:\n%s", got)
		}
	})

	t.Run("a stopped daemon and a paused loop are two different sentences", func(t *testing.T) {
		v.DaemonPID = 0
		got := renderBoard(v)
		for _, want := range []string{"no daemon", "paused"} {
			if !strings.Contains(got, want) {
				t.Errorf("a paused board with no daemon should say %q:\n%s", want, got)
			}
		}
	})
}

// The window sends the whole config back on every save. A client that predates providers sends no
// such key, and reading that as "remove them all" would delete the [[provider]] block from a save
// that was about the interval — sending every routed model back to Anthropic on the next tick.
func TestASaveWithoutProvidersLeavesThemAlone(t *testing.T) {
	var older ConfigView
	if err := json.Unmarshal([]byte(`{"repo":"o/r","interval":"30s","ui":"sc"}`), &older); err != nil {
		t.Fatal(err)
	}
	if older.Providers != nil {
		t.Fatal("a missing key has to arrive as nil, or absent and empty cannot be told apart")
	}

	// And one that sends an empty list means it: the window can only produce that by removing the
	// last provider itself.
	var emptied ConfigView
	if err := json.Unmarshal([]byte(`{"repo":"o/r","interval":"30s","ui":"sc","providers":[]}`),
		&emptied); err != nil {
		t.Fatal(err)
	}
	if emptied.Providers == nil {
		t.Error("an empty list arrived as nil: removing the last provider would never take effect")
	}
}

// What the window is given has to be a list it can build rows from, whether or not there are any.
func TestTheConfigViewAlwaysCarriesAProviderList(t *testing.T) {
	v := configView(&Config{Repo: "o/r", Interval: time.Second})
	if v.Providers == nil {
		t.Error("providers came back null, which a client reads as an older daemon")
	}
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"providers":[]`) {
		t.Errorf("providers is not an empty list on the wire: %s", raw)
	}
}
