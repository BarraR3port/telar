package main

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

// The app dropped every label when it restarted, and a session telar cannot name is one it leaves
// alone — so three turns it had launched itself held their branches until the app was closed. The
// session's own id is the thread back, because telar wrote it down when it launched the turn.
func TestASessionIsNamedByItsIDWhenTheAppForgetsTheLabel(t *testing.T) {
	s, err := LoadState(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.Record(Run{ID: "cto-258", Target: "terminal:abc"})
	if got := s.RunOf("terminal:abc"); got != "cto-258" {
		t.Errorf("RunOf gave %q, want the turn that ran in that session", got)
	}
	if got := s.RunOf("terminal:somebody-else"); got != "" {
		t.Errorf("a session telar never launched is named %q, and must not be", got)
	}
	// A headless run records no target, and every one of them would otherwise answer to the empty
	// label the app hands back for a human's tab.
	s.Record(Run{ID: "issue-9"})
	if got := s.RunOf(""); got != "" {
		t.Errorf("the empty target named %q; a run with no session must never claim one", got)
	}
}

// An attempt is a budget for an agent's time. A launch that died on the app before any agent ran
// —a worktree whose tab was still open, a create the app was too busy for— spent none of it, and
// three of those in ninety seconds used to retire a PR that nothing had ever looked at.
func TestAnAttemptNobodySpentIsGivenBack(t *testing.T) {
	s, err := LoadState(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.Bump(s.Attempts, "claude/issue-184")
	s.Bump(s.Attempts, "claude/issue-184")
	s.Refund(s.Attempts, "claude/issue-184")
	if got := s.Attempts["claude/issue-184"]; got != 1 {
		t.Errorf("attempts = %d, want the unspent one back", got)
	}
	// Refunded down to nothing the branch leaves no trace: a counter at zero on the board reads as
	// a PR that has been fought over, and this one has not.
	s.Refund(s.Attempts, "claude/issue-184")
	if _, still := s.Attempts["claude/issue-184"]; still {
		t.Error("a branch that never spent an attempt is still counted on the board")
	}
	// Nothing to give back is not an error, and must never go negative: a negative count reads as
	// attempts nobody has spent yet.
	s.Refund(s.Attempts, "claude/issue-999")
	if got, still := s.Attempts["claude/issue-999"]; still || got != 0 {
		t.Errorf("refunding a branch that never ran left %d", got)
	}
}

// Save serialises every map in the state, so it has to hold the lock. It used to be called with the
// lock already released: one goroutine marshalling `Attempts` while another bumped it is a
// concurrent map read and write, which the Go runtime does not recover from — it takes the daemon
// down, and with it every agent still waiting on it. Two runs ending in the same second was enough.
//
// This test only fails under `go test -race` (or on the crash itself), which is exactly why the bug
// survived: with runs a minute apart it never fires.
func TestConcurrentBumpsDoNotRaceTheSave(t *testing.T) {
	s := &State{
		path:     t.TempDir() + "/state.json",
		Attempts: map[string]int{},
		Rounds:   map[string]int{},
		Cadence:  map[string]string{},
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(3)
		go func() { defer wg.Done(); s.Bump(s.Attempts, "claude/issue-1") }()
		go func() { defer wg.Done(); s.Mark("project-manager", "2026-08-07") }()
		go func() { defer wg.Done(); s.Record(Run{ID: "issue-1"}) }()
	}
	wg.Wait()
	if attempts, _, cadence := s.Snapshot(); attempts["claude/issue-1"] != 8 || cadence["project-manager"] == "" {
		t.Errorf("lost a write: attempts=%v cadence=%v", attempts, cadence)
	}
}

// An agent that spawns subagents in a loop must not be what fills state.json: the history keeps a
// hundred runs, and each of them keeps at most fifty subagents. Past the cap the run stops
// appending — it does not start forgetting the ones it already recorded.
func TestSubagentsAreCappedPerRun(t *testing.T) {
	r := &Run{ID: "issue-42"}
	for i := 0; i < maxSubagents+20; i++ {
		r.addSubagent(Subagent{ID: fmt.Sprintf("a%d", i), Type: "Explore"})
	}
	if len(r.Subagents) != maxSubagents {
		t.Fatalf("kept %d subagents, want the cap of %d", len(r.Subagents), maxSubagents)
	}
	if r.Subagents[0].ID != "a0" {
		t.Errorf("the first subagent is now %q: the cap dropped what was already recorded",
			r.Subagents[0].ID)
	}
	// And the run goes on working: a capped fan-out is not a failure, it is a number nobody reads
	// past.
	if r.subagent("a0") == nil || r.subagent("a60") != nil {
		t.Error("lookups stopped answering once the cap was reached")
	}
}

// What a turn cost is worth nothing if it dies with the daemon: the record is read hours later,
// from a history that survived a restart.
func TestWhatARunCostSurvivesTheState(t *testing.T) {
	dir := t.TempDir()
	s, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	ended := time.Date(2026, 8, 12, 23, 48, 20, 0, time.UTC)
	s.Record(Run{ID: "issue-42", Role: "auto-implement", Model: "claude-opus-5", Effort: "high",
		Subagents: []Subagent{
			{ID: "abd492075bdc33230", Type: "Explore", Task: "Read nota.txt",
				Model: "claude-haiku-4-5-20251001", Effort: "high",
				Started: ended.Add(-7 * time.Second), Ended: &ended},
			{Type: "Plan", Model: "claude-opus-5", Effort: "high", Inherited: true},
		}})

	back, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(back.History) != 1 {
		t.Fatalf("the history came back with %d runs", len(back.History))
	}
	got := back.History[0]
	if got.Model != "claude-opus-5" || got.Effort != "high" {
		t.Errorf("the run came back on %q/%q, and what it ran on is the one thing nothing else records",
			got.Model, got.Effort)
	}
	if len(got.Subagents) != 2 {
		t.Fatalf("the subagents came back as %+v", got.Subagents)
	}
	if got.Subagents[0].Model != "claude-haiku-4-5-20251001" || got.Subagents[0].State() != "done" {
		t.Errorf("a finished subagent came back as %+v", got.Subagents[0])
	}
	// The state a client reads with no extra field: an end that was never written must not come back
	// as a date.
	if got.Subagents[1].State() != "queued" || !got.Subagents[1].Inherited {
		t.Errorf("a subagent that never started came back as %+v", got.Subagents[1])
	}
}

// A run's snapshot leaves the lock and is marshalled while its hooks go on writing: `SubagentStop`
// corrects an entry in place, so a copy that shared the backing array would be rewritten under
// whoever was reading it.
func TestASnapshotDoesNotShareItsSubagents(t *testing.T) {
	r := &Run{ID: "issue-42"}
	r.addSubagent(Subagent{ID: "a1", Type: "Explore", Model: "haiku"})
	snapshot := r.clone()
	r.subagent("a1").Model = "claude-haiku-4-5-20251001"
	if snapshot.Subagents[0].Model != "haiku" {
		t.Error("correcting a subagent reached into a snapshot somebody else was already holding")
	}
}

// Closed is what tells a session telar left behind from one it is running: only ended runs are
// recorded, and how the run ended does not matter — a failed turn is over as much as a good one.
func TestClosedIsAnyRunTheHistoryRecorded(t *testing.T) {
	s := &State{History: []Run{
		{ID: "issue-184", Error: "finished without leaving any work"},
		{ID: "pr-258"},
	}}
	for id, want := range map[string]bool{"issue-184": true, "pr-258": true, "cto-259": false, "": false} {
		if got := s.Closed(id); got != want {
			t.Errorf("Closed(%q) = %v, want %v", id, got, want)
		}
	}
}

func TestFailedReadsTheLastRunOfThatID(t *testing.T) {
	s := &State{History: []Run{
		{ID: "issue-184", Error: "finished without leaving any work"},
		{ID: "cto-201"},
		{ID: "issue-184"},
	}}
	for id, want := range map[string]bool{"issue-184": false, "cto-201": false, "never-ran": false} {
		if got := s.Failed(id); got != want {
			t.Errorf("Failed(%q) = %v, want %v", id, got, want)
		}
	}
	s.History = s.History[:1]
	if !s.Failed("issue-184") {
		t.Error("Failed(issue-184) = false with only the failed run recorded")
	}
}

// The one thing a pause has to survive is the thing most likely to happen to a paused loop: a
// restart. `telar pause && ./install.sh && telar restart` must not go back to dispatching.
func TestAPauseSurvivesTheDaemonThatWasAskedForIt(t *testing.T) {
	dir := t.TempDir()
	s, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if paused, _ := s.PausedSince(); paused {
		t.Error("a fresh state is paused, and nothing asked for it")
	}
	at := time.Date(2026, 8, 13, 22, 0, 0, 0, time.UTC)
	if changed, since := s.Pause(true, at); !changed || !since.Equal(at) {
		t.Errorf("pausing reported changed=%v since=%s, want true and the instant it was asked for", changed, since)
	}
	// Asking twice is not a failure and must not read like one: the mark keeps the instant of the
	// pause that is actually in force, not the moment somebody pressed the button again.
	if changed, since := s.Pause(true, at.Add(time.Hour)); changed || !since.Equal(at) {
		t.Errorf("pausing an already paused loop reported changed=%v since=%s", changed, since)
	}

	restarted, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	paused, since := restarted.PausedSince()
	if !paused || !since.Equal(at) {
		t.Errorf("a daemon that came back reads paused=%v since=%s, want the pause it was left with", paused, since)
	}
	if changed, _ := restarted.Pause(false, at.Add(2*time.Hour)); !changed {
		t.Error("resuming a paused loop reported no change")
	}
	if paused, since := restarted.PausedSince(); paused || !since.IsZero() {
		t.Errorf("after resuming: paused=%v since=%s, want a loop that is running and no mark", paused, since)
	}
}
