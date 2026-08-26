package main

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestPollIntervalIsTheLongerOfTheTwo(t *testing.T) {
	for interval, want := range map[time.Duration]time.Duration{
		time.Second:             pollEvery,
		pollEvery / 2:           pollEvery,
		pollEvery + time.Second: pollEvery + time.Second,
		5 * time.Minute:         5 * time.Minute,
	} {
		d := on(&Config{Interval: interval}, &Daemon{})
		if got := d.pollInterval(); got != want {
			t.Errorf("interval %s: poll = %s, want %s", interval, got, want)
		}
	}
}

func TestForgetMakesTheNextReadRefresh(t *testing.T) {
	d := on(&Config{Interval: time.Minute}, &Daemon{})
	d.seen = snapshot{at: time.Now()}
	if seen, _ := d.world(); seen.at.IsZero() {
		t.Fatal("world() refreshed a snapshot that is still within the poll interval")
	}
	d.forget()
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.seen.at.IsZero() {
		t.Error("forget() left the snapshot fresh")
	}
	if !d.tried.IsZero() {
		t.Error("forget() left the failed attempt fresh, so a run would verify against a stale world")
	}
}

// The empty snapshot returned while the first poll is in flight used to come back with a nil error,
// and the dispatcher read it as "no PRs, no issues": the cadence roles, the only ones that need
// nothing from GitHub, took the slot with real work waiting.
func TestNothingKnownYetIsNotAnEmptyWorld(t *testing.T) {
	d := on(&Config{Interval: time.Second}, &Daemon{})
	d.tried = time.Now()

	seen, err := d.world()
	if err == nil {
		t.Fatal("world() handed out an empty snapshot as a valid world before the first read landed")
	}
	if !seen.at.IsZero() {
		t.Error("world() invented a snapshot out of a poll that had not answered yet")
	}
}

// The merge is the one job that ends without changing anything the next tick can see, so the mark
// telar leaves on a PR it has landed is the whole of what stops it being dispatched again: #278
// merged at 05:57:19 and was asked for again at 05:57:27, and once a second after that, because
// GitHub went on listing it open and gh answered "was already merged" without anybody recording it.
// The mark has to outlive the stale snapshot, and nothing more: it is dropped by the first read
// where GitHub agrees the PR is gone, which is what keeps it to the PRs in flight.
func TestAMergedPRStaysMarkedUntilGitHubStopsListingIt(t *testing.T) {
	d := &Daemon{}
	if len(d.mergedPRs()) != 0 {
		t.Fatal("a daemon that has merged nothing is holding marks")
	}
	d.markMerged("278")
	if !d.mergedPRs()["278"] {
		t.Fatal("the merge left no mark: the next tick reads the same open PR and asks for it again")
	}
	d.caughtUp([]PR{pr(278, prOpts{}), pr(279, prOpts{})})
	if !d.mergedPRs()["278"] {
		t.Error("the mark was dropped while GitHub was still listing the PR open, which is the loop")
	}
	d.caughtUp([]PR{pr(279, prOpts{})})
	if d.mergedPRs()["278"] {
		t.Error("the mark outlived the world it was correcting: it would pile up, one per PR merged")
	}
}

// Measured, and it had no way out. A daemon stopped 69 seconds into a `cto-review` forgot the run
// —`live` is memory— and the agent went on to approve and merge PR #209 on its own. From then on
// the app answered `agent_status: working` for that worktree indefinitely, and telar read it as a
// foreign branch: it spent one of two slots, and because prune skips anything in use, the "its PR
// is merged" rule that reclaims every other worktree could never fire on this one. Hours later the
// branch was still holding a slot for work that had already landed.
//
// The app hands telar the answer in the same call: `pr.state`. A branch whose PR merged is finished
// whatever the app thinks its agent is still doing.
func TestAForeignBranchWhosePRMergedHoldsNothing(t *testing.T) {
	foreign := map[string]Foreign{
		"claude/issue-203": {Branch: "claude/issue-203", Status: "working", PR: 209, PRState: "merged", Done: true},
		"claude/issue-192": {Branch: "claude/issue-192", Status: "working", PR: 212, PRState: "open"},
		"feature/by-hand":  {Branch: "feature/by-hand", Status: "working"},
	}
	held := holding(foreign)
	if held["claude/issue-203"] {
		t.Error("a merged PR still held its slot: this is the deadlock, it cannot clear itself")
	}
	// A closed PR is finished too — nothing is going to be dispatched onto it either.
	if !held["claude/issue-192"] || !held["feature/by-hand"] {
		t.Error("an agent that is genuinely working stopped counting: telar would stack another on top")
	}
	if len(held) != 2 {
		t.Errorf("held %d branches, want 2", len(held))
	}
}

// pr-258 ended, telar stopped its agent, `sc agent stop` returned OK — and the app went on answering
// `working` for that session for eighty minutes. It was counted as an agent no run owned, so
// claude/issue-226 was busy on every tick, and its PR — CONFLICTING on GitHub the whole time — was
// never dispatched to. resolve-conflicts is the first thing the dispatcher wants on such a branch.
func TestASessionOfARunThatEndedHoldsNothing(t *testing.T) {
	closed := func(id string) bool { return id == "pr-258" || id == "cto-258" }
	// What the app answers when it has forgotten a label, and what telar recorded itself when it
	// launched that turn. Everything else is a session it cannot name.
	named := func(a Agent) string {
		if a.Label != "" {
			return a.Label
		}
		if a.StableTargetID == "terminal:known" {
			return "cto-258"
		}
		return ""
	}
	for _, c := range []struct {
		name  string
		found []Agent
		live  map[string]bool
		want  bool
	}{
		{"the app still calls a finished run working", []Agent{{Label: "pr-258", State: "working"}},
			nil, true},
		{"and its tab left idle, same answer", []Agent{{Label: "pr-258", State: "idle"}}, nil, true},
		{"a run of this daemon that is still working", []Agent{{Label: "pr-258", State: "working"}},
			map[string]bool{"pr-258": true}, false},
		{"an agent started by hand", []Agent{{Label: "", State: "working"}}, nil, false},
		{"a run this daemon never closed: lost across a restart", []Agent{{Label: "issue-226", State: "working"}},
			nil, false},
		{"one live agent beside a finished one holds the tree",
			[]Agent{{Label: "cto-258", State: "idle"}, {Label: "issue-226", State: "working"}}, nil, false},
		{"a worktree with nobody in it is not abandoned, it is empty", nil, nil, false},
		// super.engineering restarted and handed back every session with no label. Without the
		// fallback these three read as a human's tab and held their branches for as long as the app
		// lived.
		{"a label the app dropped, and telar knows whose session it is",
			[]Agent{{StableTargetID: "terminal:known", State: "working"}}, nil, true},
		{"a session telar never launched is still somebody else's",
			[]Agent{{StableTargetID: "terminal:someone-elses", State: "working"}}, nil, false},
		{"a dropped label on a run this daemon is still running",
			[]Agent{{StableTargetID: "terminal:known", State: "working"}},
			map[string]bool{"cto-258": true}, false},
	} {
		if got := allClosed(c.found, c.live, named, closed); got != c.want {
			t.Errorf("%s: every agent closed = %v, want %v", c.name, got, c.want)
		}
	}
}

// The row exists to be read by somebody wondering why nothing moves. Naming the branch and nothing
// else is what made the incident above invisible for hours.
func TestAForeignRowSaysWhyItIsStuck(t *testing.T) {
	done := whyForeign(Foreign{Branch: "claude/issue-203", PR: 209, PRState: "merged", Done: true})
	for _, want := range []string{"#209", "merged", "prune"} {
		if !strings.Contains(done, want) {
			t.Errorf("a finished branch should say %q: %s", want, done)
		}
	}
	working := whyForeign(Foreign{Branch: "claude/issue-192", Status: "working", PR: 212, PRState: "open"})
	if !strings.Contains(working, "#212") || strings.Contains(working, "merged") {
		t.Errorf("an open PR reads as still held: %s", working)
	}
	// The branchless roles never open a PR, and their rows must not invent a "#0".
	if bare := whyForeign(Foreign{Branch: "claude/pm-2026-08-07", Status: "working"}); strings.Contains(bare, "#") {
		t.Errorf("a branch with no PR should not name one: %s", bare)
	}
}

// Measured twice in one night, on two different causes: `ci-199` had no `ci.cmd` to run and
// `issue-184` found its worktree still holding an agent. Both failed on the spot, both were due
// again on the next tick, and both went on failing every 30 seconds — six runs and nine runs of
// pure loss, with a slot spent on each. Whatever breaks a job is usually still broken a second
// later, so the wait doubles until somebody looks.
func TestAJobThatFailsIsNotDueAgainImmediately(t *testing.T) {
	d := on(&Config{}, &Daemon{})
	if d.coolingOff("ci-199") {
		t.Fatal("a job nothing has run yet is being held back")
	}
	first := d.cool("ci-199")
	if !d.coolingOff("ci-199") {
		t.Fatal("a failed job was due again immediately: this is the 30-second loop")
	}
	if second := d.cool("ci-199"); second <= first {
		t.Errorf("the wait did not grow with the second failure: %s then %s", first, second)
	}
	// Another job is another matter, and anything that succeeds starts over.
	if d.coolingOff("cto-235") {
		t.Error("one job's failure held back another")
	}
	d.warm("ci-199")
	if d.coolingOff("ci-199") {
		t.Error("a job that has since succeeded is still being held back")
	}
	if again := d.cool("ci-199"); again != first {
		t.Errorf("the next failure was punished for the forgiven ones: %s, want %s", again, first)
	}
}

// The test never reaches the network: if the backoff is gone, world() calls gh and the error it
// returns is not this one.
func TestAFailedPollWaitsBeforeAskingAgain(t *testing.T) {
	rateLimited := errors.New("API rate limit exceeded")
	d := on(&Config{Interval: time.Second}, &Daemon{})
	d.tried, d.pollErr = time.Now(), rateLimited

	seen, err := d.world()
	if !errors.Is(err, rateLimited) {
		t.Fatalf("world() asked GitHub again inside the poll interval: %v", err)
	}
	if !seen.at.IsZero() {
		t.Error("world() invented a snapshot out of a failed poll")
	}
}

// on hands a daemon the config it runs by. Every test here builds its daemon by hand —NewDaemon
// wants a real repository and a runtime directory— and the config cannot be set from a struct
// literal: it is held in an atomic pointer so the loop can be given a new one while it runs.
// `issue` is the one command that goes to GitHub for a single number, and the app asks for it on
// every click. What it refuses is what is checked here: a number that is not one has to be told
// apart from an issue gh could not read, because the panel prints the sentence either way and only
// one of the two is worth asking again about.
func TestIssueCommandRefusesWhatIsNotANumber(t *testing.T) {
	d := on(&Config{Repo: "owner/repo"}, &Daemon{})
	for _, args := range [][]string{nil, {"none"}, {"0"}, {"-3"}, {"#12"}} {
		if reply := d.answer(Request{Cmd: "issue", Args: args}); reply.Error == "" {
			t.Errorf("issue %q: answered without an error", args)
		}
	}
}

// `label` is the one command a client sends that WRITES to GitHub, and everything it refuses it has
// to refuse before it gets there: a malformed label reaching gh is an edit somebody has to undo by
// hand. Nothing here is allowed to touch the network, which is why every case is a bad one.
func TestLabelCommandRefusesBeforeItWrites(t *testing.T) {
	d := on(&Config{Repo: "owner/repo"}, &Daemon{})
	for _, args := range [][]string{
		nil,             // no issue and nothing to do to it
		{"12"},          // an issue and no labels
		{"none", "+P1"}, // not a number
		{"12", "P1"},    // neither added nor removed
		{"12", "+"},     // a sign and no label
		{"12", "-"},
	} {
		if reply := d.answer(Request{Cmd: "label", Args: args}); reply.Error == "" {
			t.Errorf("label %q: answered without an error", args)
		}
	}
	for _, cmd := range []string{"close", "reopen"} {
		if reply := d.answer(Request{Cmd: cmd}); reply.Error == "" {
			t.Errorf("%s with no issue: answered without an error", cmd)
		}
	}
}

// The work of a loop is a chain, and every link used to wait out the tick it did not need: a review
// approving at :01 had its merge dispatched at :30, and a merge landing at :31 made room for an
// issue nothing looked at until :00. What a run ends with is a world its own verification has just
// read, so the look is owed right then and costs nothing on the network.
//
// The channel is buffered and the send never blocks: a run's goroutine must not wait on the loop,
// and three runs ending together are one look — which is all a look ever was.
func TestARunEndingWakesTheLoop(t *testing.T) {
	d := on(&Config{Interval: 30 * time.Second}, &Daemon{wake: make(chan struct{}, 1)})
	d.nudge()
	d.nudge()
	d.nudge()
	select {
	case <-d.wake:
	default:
		t.Fatal("the loop was not woken: every hand-off between two roles waits out a whole interval")
	}
	select {
	case <-d.wake:
		t.Error("three runs ending at once queued three passes over a world that only changed once")
	default:
	}
}

// Every daemon outside `NewDaemon` is built by hand —the tests here, and any future one— and one
// with no loop behind it must not take the process down for being nudged: a send to a nil channel
// never fires its case.
func TestNudgingADaemonWithNoLoopIsFree(t *testing.T) {
	on(&Config{}, &Daemon{}).nudge()
}

// The cache: the expensive read is made when the world is outdated, or when the cheap read says it
// has actually changed, and never merely because a clock came round. What the cheap one costs is one
// REST call; what it buys is hearing about a comment or a label within seconds instead of within the
// minute the GraphQL budget can afford.
func TestTheRealReadIsOnlyMadeWhenTheRepoMoved(t *testing.T) {
	d := on(&Config{Interval: 30 * time.Second}, &Daemon{})
	long := time.Now().Add(-time.Hour)

	d.tried = long
	if d.moved("2026-08-13T10:00:00Z#42") {
		t.Error("the first mark bought a read: there was nothing yet for it to differ from")
	}
	if d.moved("2026-08-13T10:00:00Z#42") {
		t.Error("a repo that has not moved was read again anyway, which is the whole cost this saves")
	}
	if !d.moved("2026-08-13T10:04:00Z#43") {
		t.Fatal("the repo moved and the loop did not go and look: this is the minute of waiting")
	}

	// Between two real reads there is a floor, and a change inside it is not dropped: it is owed
	// until a read that works collects it. Otherwise a busy hour is one expensive query per change.
	d.tried = time.Now()
	if d.moved("2026-08-13T10:04:30Z#44") {
		t.Error("a second change inside the floor bought a second read")
	}
	d.tried = time.Now().Add(-minPoll)
	if !d.moved("2026-08-13T10:04:30Z#44") {
		t.Error("the change held back by the floor was forgotten instead of collected after it")
	}

	// And a read that FAILED waits the whole interval. The cheap call is billed on another budget and
	// goes on answering through a rate limit — asking the exhausted one every fifteen seconds is the
	// thousand refusals an hour the poll's own backoff exists to stop.
	d.pollErr, d.tried = errors.New("API rate limit exceeded"), time.Now().Add(-minPoll)
	if d.moved("2026-08-13T10:09:00Z#45") {
		t.Error("a rate-limited read was asked for again after the short floor")
	}
	d.tried = time.Now().Add(-d.pollInterval())
	if !d.moved("2026-08-13T10:09:00Z#45") {
		t.Error("the read was never retried once its own interval had passed")
	}

	// A read that works is what clears the debt: the poll is the only thing that collects it.
	d.mu.Lock()
	d.unread, d.pollErr, d.tried = false, nil, long
	d.mu.Unlock()
	if d.moved("2026-08-13T10:09:00Z#45") {
		t.Error("the same mark was read again after a poll had already collected it")
	}
}

func on(cfg *Config, d *Daemon) *Daemon {
	d.cfg.Store(cfg)
	return d
}

// The pause gates the tick and nothing else. `due()` is also what a run asks whether it left any
// work behind, and a pause answering "nothing is due" there would close every turn in flight as a
// success — the same failure a rate limit caused once, from the other direction.
func TestAPauseDoesNotAnswerForTheVerification(t *testing.T) {
	rateLimited := errors.New("API rate limit exceeded")
	d := on(&Config{Interval: time.Second}, &Daemon{dir: t.TempDir()})
	state, err := LoadState(d.dir)
	if err != nil {
		t.Fatal(err)
	}
	d.state = state
	d.tried, d.pollErr = time.Now(), rateLimited
	d.state.Pause(true, time.Now())
	if _, err := d.due(""); !errors.Is(err, rateLimited) {
		t.Errorf("due() on a paused loop answered %v, want the world it could not read", err)
	}
}

// Pausing and resuming reach the board, which is what every client draws its button from.
func TestPausingIsOnTheBoard(t *testing.T) {
	dir := t.TempDir()
	state, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	d := on(&Config{Interval: time.Second}, &Daemon{dir: dir, state: state})
	if reply := d.answer(Request{Cmd: "pause"}); !strings.Contains(reply.Text, "paused") {
		t.Errorf("pause answered %q", reply.Text)
	}
	b := d.runs(nil)
	if !b.Paused || b.PausedAt == nil {
		t.Errorf("the board says paused=%v at=%v after a pause", b.Paused, b.PausedAt)
	}
	// Asking again is not a failure: it says what is already true, and says how long it has been.
	if reply := d.answer(Request{Cmd: "pause"}); !strings.Contains(reply.Text, "already paused") {
		t.Errorf("pausing twice answered %q", reply.Text)
	}
	if reply := d.answer(Request{Cmd: "resume"}); !strings.Contains(reply.Text, "resumed") {
		t.Errorf("resume answered %q", reply.Text)
	}
	if b := d.runs(nil); b.Paused || b.PausedAt != nil {
		t.Errorf("the board still says paused=%v at=%v after resuming", b.Paused, b.PausedAt)
	}
}
