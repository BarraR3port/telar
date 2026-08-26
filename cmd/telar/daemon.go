package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type Daemon struct {
	// Never read directly: `config()` is the only way in. The config is replaced while the loop
	// is running —by the app's settings window, and by anyone editing ~/.telar/config.json— and a
	// field read from a run's goroutine while the tick loop swaps it is a data race with the whole
	// config in it.
	cfg   atomic.Pointer[Config]
	state *State
	dir   string

	mu   sync.Mutex
	live map[string]*Run
	// How long each failed job is left alone before it is due again. See cool().
	cooling    map[string]cooldown
	saidNoGate map[string]bool
	// One per run waiting on its agent, so the Notification hook can cut a wait short when the
	// agent parks on a human instead of working.
	waits map[string]context.CancelFunc
	// The process each run is waiting on, when telar launched one itself — headless agents and the
	// CI gate. Empty under `ui = "sc"`, where the turn belongs to the app.
	procs   map[string]*os.Process
	ci      sync.Mutex
	pruning sync.Mutex

	subsMu sync.Mutex
	subs   map[chan Event]bool

	// What every agent on this machine has spent, read from Claude Code's own transcripts. It has a
	// lock of its own because it is filled by a goroutine that touches nothing else here, and
	// answering `usage` must not queue behind a run holding `mu` for a git call.
	usage *usageStore

	// The mtime of the config the daemon is running on, and why the file beside it could not be
	// adopted. Editing the config used to change nothing until a restart — a silent trap that cost
	// an hour of chasing a "dispatcher bug" that was a daemon running with the previous file. It is
	// picked up on its own now, and this pair is what is left: the mark that says whether the file
	// moved, and the parse error to put on the board when the one it moved to cannot be run.
	cfgStamp time.Time
	cfgFault string

	seen    snapshot
	tried   time.Time
	pollErr error
	// The cheap read's answer, and what the loop still owes it. See sense() and RepoTouched.
	touched string
	unread  bool
	// The PRs this loop merged itself, kept until GitHub stops listing them open. See markMerged.
	merged map[string]bool

	saidBlocked string

	// The interruptions to the loop's own clock. See nudge.
	wake chan struct{}

	stop chan struct{}
	once sync.Once
}

// nudge asks the loop to look now instead of at its next tick. It is sent wherever telar's OWN doing
// changes what is due — a run ending, a run killed, a pause lifted — and never for anything only
// GitHub can change: the world is still read on its own clock, so a nudge costs a dispatcher pass
// over the snapshot that is already in memory and nothing on the network.
//
// It is what takes the interval out of every hand-off between two roles. The work of a loop is a
// chain —a review approves, the merge is due; a merge lands, the next issue has room— and each link
// used to wait out the rest of the tick it did not need: a PR approved at :01 was merged at :30, and
// with `interval = "30s"` that is half a minute of nothing per step, several times per issue.
//
// A send that would block is dropped: the buffer already holds a look nobody has taken yet, and
// three runs ending together want one look, which is all a look ever was. Free on a daemon with no
// loop behind it —every test builds one by hand— because a send to a nil channel never fires.
func (d *Daemon) nudge() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// The board's two GitHub queries take seconds, and `telar status -w` redraws every 2. Everything
// paints and dispatches from the last snapshot instead: a PR list one poll behind is exactly the
// world the daemon is acting on. The one caller that must not read it is a run's verification —
// a stale world there would lie about the work the run left behind — and it calls forget() first.
type snapshot struct {
	at  time.Time
	prs []PR
	// Every open issue, not the queue: the queue is `withLabel(issues, cfg.ReadyLabel)` and the rest
	// is what the board explains itself with. A caller that means the queue has to say so.
	issues []Issue
}

// GitHub is polled on its own clock. `interval` is how often the loop looks at what it already
// knows —the app answers in milliseconds, gh does not— and tying the queries to it meant
// `interval = "1s"` asked gh twice a second, for a PR list that does not change that fast. A slower
// interval still wins: the poll is the longer of the two.
//
// The GraphQL budget is 5000 POINTS an hour, not 5000 calls, and `commits`, `comments` and
// `statusCheckRollup` are nested connections that cost many points each. At 15s —240 calls an
// hour— the loop drank the whole hourly budget on its own and spent six minutes answering "API
// rate limit already exceeded" to itself while the agents' own gh calls failed alongside it.
const pollEvery = 60 * time.Second

// The pace of the cheap read that decides whether the expensive one is worth making. One REST call,
// no GraphQL points, and 240 an hour out of a REST budget of 5000 the agents' own gh calls also draw
// on — against a GraphQL budget the real read can exhaust on its own.
const senseEvery = 15 * time.Second

// The floor between two REAL reads, however often the cheap one says the repo moved. `pollEvery` is
// the other end: the CEILING, how stale the world may get while nothing happens at all. An hour of a
// repo changing every half minute costs 120 expensive reads here, against the 60 a quiet hour costs
// anyway — and the measurement that set `pollEvery` was 240 an hour drinking the whole budget, so
// this leaves the same headroom for the queries the agents make themselves.
const minPoll = 30 * time.Second

// config is the config the daemon is running on right now. Every caller takes it once and works
// from what it took: a run that read `config().Base` twice could straddle a save and sync against
// one branch while it opened its PR against another.
func (d *Daemon) config() *Config { return d.cfg.Load() }

func (d *Daemon) pollInterval() time.Duration {
	if interval := d.config().Interval; interval > pollEvery {
		return interval
	}
	return pollEvery
}

// senseGitHub asks the cheap question on a clock of its own, the way the subagent reader does: the
// loop's tick is for what telar already knows, and how fast it hears about a comment somebody left
// or a PR somebody opened has nothing to do with how often it looks at its own runs.
func (d *Daemon) senseGitHub() {
	t := time.NewTicker(senseEvery)
	defer t.Stop()
	for {
		select {
		case <-d.stop:
			return
		case <-t.C:
			d.sense()
		}
	}
}

// sense is the whole of the cache: the expensive read is made when the world it holds is OUTDATED
// —`pollEvery`, which is what world() has always enforced— or when this says it has actually
// changed, and never merely because a tick came round.
//
// It is what a nudge cannot be. A run ending is telar's own doing and the loop hears it first-hand;
// a human labelling an issue, a reviewer commenting, a PR somebody opened by hand are GitHub's, and
// there is nothing to hear them with but a question. Asking the expensive one that often is what the
// GraphQL budget cannot pay for, so this asks the cheap one instead and only upgrades to the real
// read when the answer moved.
//
// Failures are silent on purpose: this runs every few seconds, it costs nothing when it fails, and
// the read it accelerates reports its own failures with the words a human needs. A rate limit here
// would otherwise write a line every fifteen seconds on top of the one that matters.
func (d *Daemon) sense() {
	mark, err := RepoTouched(d.config().Repo)
	if err != nil || mark == "" {
		return
	}
	if !d.moved(mark) {
		return
	}
	// In this order, and both: the first drops the cached world so the next read goes to GitHub, and
	// the second is what makes that read happen now instead of at the next tick.
	d.forget()
	d.nudge()
}

// moved records what the cheap read found and answers whether it is worth paying for the real one.
// The first mark buys nothing: there is no previous one to differ from, and the first poll happens on
// its own clock anyway.
func (d *Daemon) moved(mark string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.touched != "" && mark != d.touched {
		d.unread = true
	}
	d.touched = mark
	if !d.unread {
		return false
	}
	// forget() clears the marks the poll keeps its own pacing in, so what that pacing would have
	// decided is decided here instead. A read that FAILED is left the whole interval: a rate limit is
	// not cleared by asking again sooner, and the cheap call runs on a different budget from the one
	// that is exhausted — so without this, an unreadable world would be asked for every fifteen
	// seconds for as long as it stayed unreadable.
	wait := minPoll
	if d.pollErr != nil {
		wait = d.pollInterval()
	}
	return time.Since(d.tried) >= wait
}

func (d *Daemon) forget() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.seen.at = time.Time{}
	d.tried = time.Time{}
}

// markMerged records a PR telar has just landed, which is the one thing it knows and its world does
// not: `gh pr list` went on answering `open` for #278 after it merged, and the snapshot the loop
// dispatches from is a poll behind that. The merge was asked for again eight seconds later and once
// a second after that, each time reaching gh's "was already merged" and ending with no attempt
// spent, no mark left and nothing for the next tick to decide differently on.
//
// In memory and not in state.json on purpose: the mark corrects a snapshot, and a snapshot does not
// survive a restart either. A daemon that came back inside the window merges once more, gets the
// same "was already merged" from gh — which marks it again — and stops there, which is cheaper than
// a file of PR numbers that outlive the world they were describing.
func (d *Daemon) markMerged(number string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.merged == nil {
		d.merged = map[string]bool{}
	}
	d.merged[number] = true
}

func (d *Daemon) mergedPRs() map[string]bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return maps.Clone(d.merged)
}

// caughtUp drops the marks the world no longer needs: a PR GitHub has stopped listing as open needs
// no correcting, and a merged PR cannot be reopened, so a mark dropped here is never wanted again.
// This is what keeps the set to the handful of PRs in flight instead of every PR telar ever landed.
func (d *Daemon) caughtUp(prs []PR) {
	d.mu.Lock()
	defer d.mu.Unlock()
	open := make(map[string]bool, len(prs))
	for _, p := range prs {
		open[strconv.Itoa(p.Number)] = true
	}
	for n := range d.merged {
		if !open[n] {
			delete(d.merged, n)
		}
	}
}

// world returns a snapshot no older than one poll, refreshing it if there is none. On a failed
// refresh it returns the stale one alongside the error: the caller decides whether an old board is
// better than no board.
//
// A failed attempt is still an attempt. Without that, `gh` answering "API rate limit exceeded"
// left every tick asking again — once a second, a thousand refusals an hour, and a limit that
// could never clear itself.
func (d *Daemon) world() (snapshot, error) {
	d.mu.Lock()
	seen, tried, lastErr := d.seen, d.tried, d.pollErr
	d.mu.Unlock()
	if !seen.at.IsZero() && time.Since(seen.at) < d.pollInterval() {
		return seen, nil
	}
	if time.Since(tried) < d.pollInterval() {
		// An empty snapshot is not an empty world. `poll()` marks `tried` BEFORE calling `gh`, so
		// for the second or two the first read takes there is a fresh mark, no error and nothing
		// seen — and handing that back with a nil error told the dispatcher there were no PRs and
		// no issues. The cadence roles are the only ones that need nothing from GitHub, so they are
		// exactly the ones that got dispatched over that void: measured, a restart with a review
		// pending launched project-manager and spent the only slot on it.
		if seen.at.IsZero() && lastErr == nil {
			return seen, errors.New("still reading GitHub for the first time")
		}
		return seen, lastErr
	}
	prs, issues, err := d.poll()
	if err != nil {
		return seen, err
	}
	return snapshot{time.Now(), prs, issues}, nil
}

// Logged here and not at the call site: with a one-second tick, a dispatcher that logged every
// failed world() wrote the same rate-limit line 3600 times an hour. One line per real attempt.
func (d *Daemon) poll() ([]PR, []Issue, error) {
	// The mark goes up before the query and not after it: `gh` takes about a second to answer, and
	// every tick that fired in the meantime still saw the old mark and asked again.
	d.mu.Lock()
	d.tried = time.Now()
	d.mu.Unlock()

	prs, issues, err := readGitHub(d.config())
	if err != nil {
		d.log("could not read GitHub, retrying in %s: %v", d.pollInterval(), err)
	}
	d.mu.Lock()
	d.tried, d.pollErr = time.Now(), err
	if err == nil {
		d.seen = snapshot{time.Now(), prs, issues}
		// Whatever the cheap read had seen and this one had not, this one has now. Cleared only on a
		// read that worked: one that failed saw nothing, and the change is still owed.
		d.unread = false
	}
	d.mu.Unlock()
	if err == nil {
		d.caughtUp(prs)
	}

	// GitHub turns on its own clock, far slower than the runs do. Saying so is what lets a client
	// refresh the half of its board that only this can change, instead of polling for it.
	ev := Event{Kind: EventWorld}
	if err != nil {
		ev.Text = err.Error()
	}
	d.publish(ev)
	return prs, issues, err
}

// The two queries are independent and each costs about a second against GitHub. Run one after the
// other they set the floor on how fresh the world can ever be — and the poll is already the longest
// thing in a tick, the reason `interval` cannot buy any more freshness on its own.
func readGitHub(cfg *Config) ([]PR, []Issue, error) {
	var (
		prs             []PR
		issues          []Issue
		prErr, issueErr error
		wg              sync.WaitGroup
	)
	wg.Add(2)
	go func() { defer wg.Done(); prs, prErr = OpenPRs(cfg.Repo) }()
	go func() { defer wg.Done(); issues, issueErr = OpenIssues(cfg.Repo) }()
	wg.Wait()
	// The PR error first: it is the one that says "no network" or "rate limit", and the issue query
	// fails the same way for the same reason. Reporting both would be one cause read twice.
	if prErr != nil {
		return nil, nil, prErr
	}
	if issueErr != nil {
		return nil, nil, issueErr
	}
	return prs, issues, nil
}

// Every run prunes when it ends, which is where a merge's leftovers actually get cleaned. This is
// the floor for everything else —a merge from outside the loop, a worktree left by a killed daemon—
// and it is half an hour rather than every tick because it asks the app and GitHub once per worktree.
const pruneEvery = 30 * time.Minute

func NewDaemon(cfg *Config) (*Daemon, error) {
	dir := RuntimeDir(cfg.Root)
	if err := os.MkdirAll(filepath.Join(dir, "runs"), 0o755); err != nil {
		return nil, err
	}
	state, err := LoadState(dir)
	if err != nil {
		return nil, err
	}
	d := &Daemon{state: state, dir: dir, live: map[string]*Run{},
		waits: map[string]context.CancelFunc{}, procs: map[string]*os.Process{}, usage: newUsageStore(),
		wake: make(chan struct{}, 1), stop: make(chan struct{})}
	d.cfg.Store(cfg)
	if fi, err := os.Stat(StorePath()); err == nil {
		d.cfgStamp = fi.ModTime()
	}
	return d, nil
}

func (d *Daemon) Serve() error {
	if pid, alive := DaemonAlive(d.dir); alive {
		return fmt.Errorf("this project already has a daemon (pid %d)", pid)
	}
	pidFile := filepath.Join(d.dir, "daemon.pid")
	if err := os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		return err
	}
	defer os.Remove(pidFile)

	// A socket orphaned by a daemon killed with SIGKILL is nobody's to release. Ownership is
	// checked through the pid file above —not through the socket's age— because an orphan lock once
	// blocked the whole loop until a human deleted it by hand.
	sock := filepath.Join(d.dir, "sock")
	os.Remove(sock)
	listener, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	defer listener.Close()

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-signals
		d.Stop()
	}()
	go d.listen(listener)
	// Its own pace, and not the tick's: the tick asks GitHub once a minute, and a subagent that says
	// what it is doing once a minute has said nothing.
	go d.followSubagents()
	// The other half of that: how fast telar hears about a comment or a label somebody left is not
	// how often it looks at its own runs either.
	go d.senseGitHub()
	// And the slowest of the three, because what it reads is history: the transcripts are written
	// as the agents work and nothing about them is urgent until somebody opens the report.
	go d.followUsage()

	cfg := d.config()
	d.log("telar up: %s every %s (GitHub checked every %s and read whenever it has moved, "+
		"every %s regardless), up to %d runs at a time",
		cfg.Repo, cfg.Interval, senseEvery, d.pollInterval(), cfg.MaxParallel)
	// A daemon that came up into a pause somebody left days ago would otherwise say "up" and then
	// never dispatch, and the log is where you look when that happens.
	if paused, since := d.state.PausedSince(); paused {
		d.log("paused since %s: nothing is dispatched until `telar resume`", since.UTC().Format(time.RFC3339))
	}
	// Before the prune and before the first tick: an adopted run's worktree is in use, and its slot
	// is spent.
	d.adopt()
	d.prune()
	lastPrune := time.Now()
	pace := cfg.Interval
	tick := time.NewTicker(pace)
	defer tick.Stop()
	for {
		select {
		case <-d.stop:
			d.log("telar down")
			return nil
		// Something telar did just changed what is due. No interval check and no prune: the clock's
		// own tick keeps both on their pace, and a run that ends prunes on its way out.
		case <-d.wake:
			d.tick()
		case <-tick.C:
			// The interval is configuration like everything else, and a reload that never reached
			// the ticker would leave the one number a human can watch on the board as the one number
			// that did not actually change.
			if now := d.config().Interval; now != pace {
				pace = now
				tick.Reset(pace)
				d.log("interval is now %s", pace)
			}
			if time.Since(lastPrune) > pruneEvery {
				d.prune()
				lastPrune = time.Now()
			}
			d.tick()
		}
	}
}

func (d *Daemon) Stop() { d.once.Do(func() { close(d.stop) }) }

func (d *Daemon) tick() {
	d.reloadConfig()
	// The whole of a pause: the loop is alive —it reloads its config, it answers, the runs already
	// in flight finish their turn— and it dispatches nothing. The gate is here and not in `due()`
	// on purpose: `due()` is also what a run's verification asks whether it left work behind, and a
	// pause there would answer "nothing is due" and close every turn as a success.
	if paused, _ := d.state.PausedSince(); paused {
		return
	}
	busy := holding(d.foreign())
	free := d.config().MaxParallel - len(d.Live()) - len(busy)
	if free <= 0 {
		d.sayBlocked(busy)
		return
	}
	d.sayBlocked(nil)
	var todo []Job
	for _, j := range d.dispatch("") {
		if !busy[j.Branch] && !d.coolingOff(j.ID) {
			todo = append(todo, j)
		}
	}
	if len(todo) == 0 {
		return
	}
	// A merge's leftovers outlive the run that made them whenever the daemon is restarted mid-turn:
	// its `execute` —and the prune that closes it— died with the process, and the agent went on to
	// merge with nobody left to clean up after it. Prune here so the next issue starts on a repo
	// without the previous one's worktree, instead of half an hour later. Only when something is
	// actually about to launch: this runs on every tick.
	d.prune()
	for _, j := range todo {
		if free == 0 {
			return
		}
		d.log("dispatching %s", j)
		// Reserved before launching: a run takes a moment to register, and without this the same
		// tick would dispatch the same branch twice.
		d.reserve(j)
		go d.execute(j)
		free--
	}
}

// dispatch returns the due jobs, dropping the ones already in flight. It reads the world through
// the snapshot, so a fast `interval` costs nothing on GitHub. `except`
// removes one key from the busy set: it is what lets a run ask the dispatcher whether it itself
// left any work behind.
func (d *Daemon) dispatch(except string) []Job {
	jobs, _ := d.due(except)
	return jobs
}

// due is dispatch with the one thing dispatch throws away: whether the world could be read at all.
// An unreadable world produces no jobs, and "no jobs" is what the verification reads as "the work is
// published" — so a rate limit, which is exactly when everything else is failing too, used to close
// every turn as a success and shut its tab on whatever it had not done.
func (d *Daemon) due(except string) ([]Job, error) {
	seen, err := d.world()
	if err != nil {
		return nil, err
	}
	cfg := d.config()
	// The dispatcher works on the queue and on nothing else: the snapshot carries the whole open
	// backlog so the board can explain it, and handing that to Dispatch would launch an agent at every
	// issue a human has not approved yet.
	prs, issues := seen.prs, withLabel(seen.issues, cfg.ReadyLabel)

	withPR := map[string]bool{}
	for _, p := range prs {
		withPR[p.HeadRefName] = true
	}
	attempts, rounds, cadence := d.state.Snapshot()
	busy := d.busy()
	delete(busy, except)

	jobs := Dispatch(Input{
		PRs: prs, Issues: issues,
		BranchesWithPR:     withPR,
		Busy:               busy,
		Merged:             d.mergedPRs(),
		Attempts:           attempts,
		Rounds:             rounds,
		ManagerRanToday:    d.cadenceMet("project-manager", cadence),
		ResearchedThisWeek: d.cadenceMet("researcher", cadence),
		Day:                Today(),
		Week:               Week(),
		CIContext:          cfg.CIContext,
		RequestLabel:       cfg.RequestLabel,
		VerdictPrefix:      cfg.VerdictPrefix,
		Approved:           cfg.Approved,
		MaxAttempts:        cfg.CIAttempts,
		MaxRounds:          cfg.ReviewRounds,
		MaxInFlight:        cfg.MaxInFlight,
		ComplexityLabels:   cfg.ComplexityLabels(),
	})

	// A role that is not in the config is simply never dispatched: that is how you turn one off.
	// `ci` is not a role but a command, and a repo that has not said how to run its gate cannot run
	// it: dispatching it anyway produced a run that failed on the spot and was due again on the next
	// tick, six times in three minutes for PR #199 alone.
	var known []Job
	for _, j := range jobs {
		// `merge` is a command too, and the one that needs nothing configured: a repo that dispatches
		// work at all can land it.
		if j.Role == "merge" {
			known = append(known, j)
			continue
		}
		if j.Role == "ci" {
			if cfg.CICmd != "" {
				known = append(known, j)
			} else {
				d.sayNoGate(j)
			}
			continue
		}
		if _, ok := cfg.Role(j.Role); ok {
			known = append(known, j)
		}
	}
	return known, nil
}

// Said once per PR, not once per tick: the PR stays without a status until somebody adds `ci_cmd`
// or posts one by hand, so the condition holds for hours.
func (d *Daemon) sayNoGate(j Job) {
	d.mu.Lock()
	if d.saidNoGate == nil {
		d.saidNoGate = map[string]bool{}
	}
	first := !d.saidNoGate[j.ID]
	d.saidNoGate[j.ID] = true
	d.mu.Unlock()
	if first {
		d.log("PR #%s has no CI status and this repo has no `ci_cmd` in %s to produce one: "+
			"nothing will review it until you add one or post the status yourself",
			j.Vars["PR"], StorePath())
	}
}

func (d *Daemon) cadenceMet(name string, cadence map[string]string) bool {
	r, ok := d.config().Role(name)
	if !ok {
		return true
	}
	switch r.Cadence {
	case "daily":
		return cadence[name] == Today()
	case "weekly":
		return cadence[name] == Week()
	}
	return false
}

// Runs finishing together each prune, and two passes deleting the same worktree turn one of them
// into a "could not prune" nobody should read.
func (d *Daemon) prune() {
	d.pruning.Lock()
	defer d.pruning.Unlock()
	cfg := d.config()
	d.closeOrphanTabs()
	for _, line := range Prune(cfg.Root, cfg.Base, cfg.Repo, d.inUse()) {
		d.log("prune: %s", line)
	}
}

// inUse is every branch somebody is working on: this daemon's live runs, plus the agents the app
// has on our worktrees that no run owns. Pruning skips them — a worktree that has not pushed yet
// looks exactly like an orphan, and the cadence roles never push at all.
func (d *Daemon) inUse() map[string]bool {
	busy := d.busy()
	for branch := range holding(d.foreign()) {
		busy[branch] = true
	}
	return busy
}

// A run closes its own tab when it ends, so an idle tab still carrying a run's label belongs to a
// turn nobody was listening to: the daemon was restarted —or was down— while its agent worked, and
// the work landed on GitHub with the session left open in the app. That is what happened to the
// first run this was written for: PR opened, tab open for hours.
//
// The tab of a run that FAILED is not touched: it is the only place left showing where it stopped.
//
// A session the app still calls `working` an hour after its run ended is stopped instead of closed,
// failed or not. Stopping it is what takes the branch back — the app answers `working` for a session
// it has lost sight of, and `allClosed` is telar refusing to believe it, but a branch nothing ever
// stops keeps that answer on the board and in every `sc agents list` a human reads.
func (d *Daemon) closeOrphanTabs() {
	cfg := d.config()
	if cfg.UI != "sc" {
		return
	}
	live := d.liveIDs()
	for path := range branchesByPath(cfg.Root) {
		if samePath(path, cfg.Root) {
			continue
		}
		for _, a := range agents(path) {
			id, to := d.named(a), selectorFor(a)
			if id == "" || to == "" || live[id] {
				continue
			}
			if a.State != "" && a.State != "idle" {
				// An idle tab is over whatever telar remembers of it — that is what idle means, and a
				// run the daemon never got to record is the case this was written for. A session the
				// app calls `working` is not: only a run telar closed itself proves that turn ended,
				// and stopping an agent on any weaker evidence cuts off work in progress.
				if d.state.Closed(id) && StopAgent(to, path) == nil {
					d.log("prune: stopped %s, a turn that ended and the app was still calling working", id)
				}
				continue
			}
			if d.state.Failed(id) {
				continue
			}
			if CloseTab(to, path) == nil {
				d.log("prune: closed the tab %s left behind", id)
			}
		}
	}
}

func (d *Daemon) liveIDs() map[string]bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	m := map[string]bool{}
	for id := range d.live {
		m[id] = true
	}
	return m
}

// A job that fails is due again on the very next tick, and if what broke it is still broken it fails
// again: measured at one run every 30 seconds for as long as it took somebody to look. `ci-199` had
// no `ci_cmd` to run and burned six; `issue-184` found its worktree holding an agent and burned
// nine. Both would have gone on all night. The counters in state.json only slow down the two roles
// that spend a limit — this covers every job there is.
//
// In memory and not in state.json on purpose: restarting telar is a human saying "try it again now",
// and so is `telar run`.
type cooldown struct {
	until time.Time
	tries int
}

const (
	firstCooldown = time.Minute
	maxCooldown   = 30 * time.Minute
)

func (d *Daemon) coolingOff(id string) bool { return d.coolsFor(id) > 0 }

// coolsFor is what is left of the wait, so a client can say why a job the dispatcher wants is not
// being launched instead of leaving somebody to guess.
func (d *Daemon) coolsFor(id string) time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	return time.Until(d.cooling[id].until)
}

// cool doubles the wait for each consecutive failure and returns it, so the line that reports the
// failure can say when telar will try again. Anything that succeeds clears the run's record.
func (d *Daemon) cool(id string) time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cooling == nil {
		d.cooling = map[string]cooldown{}
	}
	c := d.cooling[id]
	wait := firstCooldown << c.tries
	if wait > maxCooldown || wait <= 0 {
		wait = maxCooldown
	}
	d.cooling[id] = cooldown{until: time.Now().Add(wait), tries: c.tries + 1}
	return wait
}

func (d *Daemon) warm(id string) {
	d.mu.Lock()
	delete(d.cooling, id)
	d.mu.Unlock()
}

// A loop with no free slot reads exactly like a loop with nothing to do: silent. The difference
// matters when the slots are held by agents no run of this daemon owns, because those do not end on
// their own — the app calls a session `working` for as long as it lives, and one whose turn ended
// without it noticing holds its branch until somebody looks. Said once, and again only when the set
// of branches changes, so a loop that is legitimately full does not write a line a second.
func (d *Daemon) sayBlocked(held map[string]bool) {
	branches := strings.Join(slices.Sorted(maps.Keys(held)), " ")
	d.mu.Lock()
	changed := branches != d.saidBlocked
	d.saidBlocked = branches
	d.mu.Unlock()
	if changed && branches != "" {
		d.log("nothing dispatched: every slot is taken and %d of them by agents no run of mine owns "+
			"(%s). If one of those has already finished, its tab is still open in the app", len(held), branches)
	}
}

func (d *Daemon) busy() map[string]bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	m := map[string]bool{}
	for _, r := range d.live {
		m[keyOf(r)] = true
	}
	return m
}

func (d *Daemon) reserve(j Job) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, already := d.live[j.ID]; !already {
		d.live[j.ID] = &Run{ID: j.ID, Role: j.Role, Branch: j.Branch,
			Vars: j.Vars, Started: time.Now(), Phase: "starting"}
	}
}

// foreign lists the branches of this repo where the app is running an agent that no live run owns,
// mapped to what that agent is doing. Two ways to get one: restarting the daemon while a run works
// —`live` is memory, a restart forgets it— or starting an agent by hand. It still holds the branch
// and still spends quota, so it counts against max_parallel and its branch is not dispatched. Until
// this existed, a restart put the loop in a cycle of dispatching the same issue every tick, each
// one stopped at the last moment by "not stacking another on top" after doing all the work of
// resolving and syncing the worktree.
func (d *Daemon) foreign() map[string]Foreign { return d.foreignFrom(Watch()) }

// foreignFrom takes the app's answer instead of asking for it, so a caller that already needs the
// same list —the board needs it for the sessions too— reads one consistent answer. Two separate
// calls disagreed whenever an agent finished between them.
func (d *Daemon) foreignFrom(items []Item) map[string]Foreign {
	cfg := d.config()
	ours := branchesByPath(cfg.Root)
	mine := d.busy()
	out := map[string]Foreign{}
	for _, it := range items {
		branch, isOurs := ours[realPath(it.Path)]
		if !isOurs || mine[branch] || !it.HasLiveAgent() {
			continue
		}
		// The main worktree is where a human works: your own session there is not a run of this
		// loop and holds no branch it would ever dispatch to. Counting it stopped the loop dead
		// with `max_parallel = 1` for as long as you had a tab open. `count_main = true` for a
		// repo where nobody works by hand and the primary tree really is another slot.
		if !cfg.CountMain && samePath(it.Path, cfg.Root) {
			continue
		}
		// Last, because it costs a call per candidate: only a branch that has already passed
		// everything else pays for it.
		if d.abandoned(realPath(it.Path)) {
			continue
		}
		f := Foreign{Branch: branch, Status: it.AgentStatus}
		if it.PR != nil {
			f.PR, f.PRState = it.PR.Number, it.PR.State
			f.Done = it.PR.State == "merged" || it.PR.State == "closed"
		}
		out[branch] = f
	}
	return out
}

func (d *Daemon) abandoned(wt string) bool {
	return allClosed(agents(wt), d.liveIDs(), d.named, d.state.Closed)
}

// agentsWorking is how many agents in wt are really in a turn, which is not the same as how many the
// app calls `working`. When every one of them belongs to a run this daemon closed, they are its own
// to end and it ends them here rather than counting them: this is the last gate before a launch,
// after the dispatcher and `foreign` have both let the job through, and a gate that answers "someone
// is working here" about a turn that is over rejects the same job every tick for as long as the
// session lives — which is what kept resolve-conflicts off claude/issue-226.
func (d *Daemon) agentsWorking(wt string) int {
	found := agents(wt)
	busy := 0
	for _, a := range found {
		if a.State != "" && a.State != "idle" {
			busy++
		}
	}
	if busy == 0 || !allClosed(found, d.liveIDs(), d.named, d.state.Closed) {
		return busy
	}
	for _, a := range found {
		if err := StopAgent(selectorFor(a), wt); err != nil {
			d.log("could not stop %s, the ended turn the app is still calling working in %s: %v",
				d.named(a), wt, err)
		}
	}
	return 0
}

// allClosed answers whether every agent the app lists in a worktree belongs to a turn this daemon
// has already closed. It is the one case where the app's `working` is not to be believed: telar
// hears the end of its own turns first-hand —the Stop hook— and stops their agent on the way out, so
// a session still carrying a finished run's label is one the app lost sight of, not a turn in
// flight.
//
// Measured on pr-258: the run ended, `sc agent stop` returned OK, and `agents list` went on
// answering `working` for eighty minutes. `foreign` counted that session, claude/issue-226 was busy
// on every tick since, and the PR GitHub had been calling CONFLICTING the whole time was never
// dispatched to — resolve-conflicts is the first thing the dispatcher wants on a branch like that,
// and it never got asked.
//
// The label is how a session is named and the app loses them: a restart of super.engineering hands
// back every session it had with none, and a turn telar launched itself then reads as a human's tab
// — held forever, on a branch nothing will dispatch to. `name` falls back to the session's own id,
// which telar recorded when it launched the turn and no restart can take away.
//
// One agent that is not ours, or one whose run is still live, and the worktree is held as before: a
// human working in a task tree, or an agent this daemon lost across a restart, is exactly what the
// foreign set is for.
func allClosed(found []Agent, live map[string]bool, name func(Agent) string, closed func(string) bool) bool {
	if len(found) == 0 {
		return false
	}
	for _, a := range found {
		id := name(a)
		if id == "" || live[id] || !closed(id) {
			return false
		}
	}
	return true
}

// named is the turn an agent belongs to: the label the app carries for it, or —when the app has
// forgotten the label— the run telar launched in that very session. A session it can name neither
// way is somebody else's, and that is what the foreign set is for.
func (d *Daemon) named(a Agent) string {
	if a.Label != "" {
		return a.Label
	}
	return d.state.RunOf(a.StableTargetID)
}

// How to point an `sc` command at an agent: by label when it has one, and by the session's own id
// when the app has dropped it. Stopping the wrong one is worse than stopping none.
func selectorFor(a Agent) string {
	if a.Label != "" {
		return "label:" + a.Label
	}
	if a.StableTargetID == "" {
		return ""
	}
	return "id:" + a.StableTargetID
}

// holding is the branches a foreign agent is actually holding. A branch whose PR already merged is
// finished work: it stays on the board to explain itself, and nothing else. Counting it was a
// deadlock with no way out — it spent a slot AND kept `prune` off its own worktree, so the state
// that would have cleaned it up could never be reached.
func holding(foreign map[string]Foreign) map[string]bool {
	out := map[string]bool{}
	for branch, f := range foreign {
		if !f.Done {
			out[branch] = true
		}
	}
	return out
}

func keyOf(r *Run) string {
	if r.Branch != "" {
		return r.Branch
	}
	return r.Role
}

func (d *Daemon) Live() []Run {
	d.mu.Lock()
	defer d.mu.Unlock()
	var rs []Run
	for _, r := range d.live {
		rs = append(rs, r.clone())
	}
	sort.Slice(rs, func(i, j int) bool { return rs[i].Started.Before(rs[j].Started) })
	return rs
}

// waitIdle blocks until no runs are live: `telar run` in the foreground.
func (d *Daemon) waitIdle() {
	for len(d.Live()) > 0 {
		time.Sleep(time.Second)
	}
}

func (d *Daemon) begin(r *Run) {
	d.mu.Lock()
	d.live[r.ID] = r
	started := r.clone()
	d.mu.Unlock()
	d.writeLog(r, "════ %s · %s · %s", r.Role, r.ID, r.Started.UTC().Format(time.RFC3339))
	d.publishRun(EventStarted, started)
}

func (d *Daemon) end(r *Run, err error) {
	d.mu.Lock()
	r.Ended = time.Now()
	r.Phase = "done"
	if err != nil {
		r.Phase = "failed"
		r.Error = err.Error()
	}
	_, stillOurs := d.live[r.ID]
	delete(d.live, r.ID)
	snapshot := r.clone()
	d.mu.Unlock()
	// The turn is closed, so there is nothing left for a next daemon to pick up.
	d.detach(r.ID)

	if err != nil {
		wait := d.cool(r.ID)
		d.log("⚠️  %s: %v", r.ID, err)
		d.log("%s is not due again for %s: whatever broke it is usually still broken a tick later",
			r.ID, wait)
		d.writeLog(r, "⚠️  %v", err)
		d.writeLog(r, "not due again for %s", wait)
	} else {
		d.warm(r.ID)
		d.log("%s done in %s", r.ID, round(r.Age()))
		d.writeLog(r, "done in %s", round(r.Age()))
	}
	// If it is no longer ours, `telar kill` already recorded it.
	if stillOurs {
		d.state.Record(snapshot)
	}
	d.publishRun(EventEnded, snapshot)
}

func (d *Daemon) phase(r *Run, phase string) {
	d.mu.Lock()
	r.Phase = phase
	moved := r.clone()
	d.mu.Unlock()
	d.writeLog(r, "· %s", phase)
	d.publishRun(EventPhase, moved)
}

func (d *Daemon) event(r *Run, text string) {
	d.mu.Lock()
	r.Event = text
	noted := r.clone()
	d.mu.Unlock()
	d.log("%s: %s", r.ID, text)
	d.writeLog(r, "  %s", text)
	d.publishRun(EventNote, noted)
}

func (d *Daemon) logPath(id string) string {
	return filepath.Join(d.dir, "runs", id, "output.log")
}

func (d *Daemon) openLog(r *Run) (*os.File, error) {
	path := d.logPath(r.ID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	return os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
}

func (d *Daemon) writeLog(r *Run, format string, args ...any) {
	f, err := d.openLog(r)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "[%s] %s\n", time.Now().UTC().Format("15:04:05"), fmt.Sprintf(format, args...))
}

func (d *Daemon) runLogged(r *Run, cmd *exec.Cmd) error {
	f, err := d.openLog(r)
	if err != nil {
		return err
	}
	defer f.Close()
	cmd.Stdout, cmd.Stderr = f, f
	// Its own process group, and held for as long as it runs, so `kill` can actually end it. An
	// agent launched headless is a child of this daemon and nothing else knows about it: before
	// this, killing a run freed its branch and left the agent writing to the worktree — the
	// dispatcher would then hand that same branch to a second one. Under `ui = "sc"` the turn
	// belongs to the app and there is no child here to hold, which is why this is not conditional:
	// what is held is whatever telar started, and `halt` ends whatever is held.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	d.hold(r.ID, cmd.Process)
	defer d.release(r.ID)
	return cmd.Wait()
}

func (d *Daemon) hold(id string, p *os.Process) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.procs[id] = p
}

func (d *Daemon) release(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.procs, id)
}

// halt ends a run's process and everything it spawned, and says whether there was one to end.
//
// The negative pid signals the whole GROUP: an agent runs bash, bash runs its own children, and
// signalling only the process telar started leaves those behind — still holding the worktree a
// human just asked to have back. SIGTERM and not SIGKILL so the turn can close its files; a turn
// that ignores it is a turn the human can see is still there, which beats one killed halfway
// through a git write.
func (d *Daemon) halt(id string) bool {
	d.mu.Lock()
	p := d.procs[id]
	delete(d.procs, id)
	d.mu.Unlock()
	if p == nil {
		return false
	}
	if err := syscall.Kill(-p.Pid, syscall.SIGTERM); err == nil {
		return true
	}
	return p.Kill() == nil
}

// reloadConfig picks ~/.telar/config.json back up whenever it changes, whoever changed it: the
// settings window, an editor, another daemon saving its own repo. It used to only warn, and
// telling somebody to restart a loop that has agents mid-turn is telling them to wait — so the
// file was edited, nothing happened, and the daemon went on dispatching by rules nobody could
// see any more.
//
// A run in flight is NOT moved onto the new config: it took one at the top of its lifecycle and
// finishes on that. Swapping it underneath would change the gate, the base branch or the limits
// between a run's first git call and its last.
//
// A file that does not parse is not adopted and does not stop anything: the loop carries on with
// the last config that worked, and the board says which line is wrong. That asymmetry is the point
// — half a line typed into an editor should never take a daemon down.
func (d *Daemon) reloadConfig() {
	cfg := d.config()
	fi, err := os.Stat(StorePath())
	if err != nil {
		return
	}
	d.mu.Lock()
	moved := !fi.ModTime().Equal(d.cfgStamp)
	d.cfgStamp = fi.ModTime()
	d.mu.Unlock()
	if !moved {
		return
	}
	fresh, err := LoadConfig(cfg.Root)
	if err != nil {
		d.setConfigFault(err.Error())
		d.log("the config changed and cannot be run: %v", err)
		d.log("still looping on the config from before. Fix it and it is picked up on the next tick")
		return
	}
	// The store holds every repository on this machine, so the file moves whenever ANY daemon saves
	// — and on a machine running four of them, three of those writes have nothing to do with this
	// loop. Adopting on the timestamp alone would announce a reload none of them had, three times
	// over, and hand a fresh config to a tick that was already running by the same values.
	changed, err := whatChanged(fresh, cfg)
	if err != nil {
		d.log("cannot tell the fresh config from the running one, adopting it whole: %v", err)
	}
	if err == nil && len(changed) == 0 {
		// The fix for a broken edit is often putting the file back the way it was — which parses,
		// differs in nothing, and must still clear the fault, or the board goes on reporting an
		// error that is no longer in the file.
		d.setConfigFault("")
		return
	}
	d.adoptConfig(fresh, fi.ModTime())
	d.log("config reloaded: %s every %s, up to %d runs at a time",
		fresh.Repo, fresh.Interval, fresh.MaxParallel)
}

// adoptConfig puts a config in front of everything that has not started yet, and says so on the
// stream. The mark is moved with it so the watcher above does not read telar's own write as a
// change somebody made — and it is the mtime of the very write this config came from, never a stat
// taken here: the store's flock is long released by now, and another daemon's save landing between
// the rename and a stat would be absorbed as this daemon's own write and never reloaded.
func (d *Daemon) adoptConfig(cfg *Config, stamp time.Time) {
	d.cfg.Store(cfg)
	d.mu.Lock()
	d.cfgStamp, d.cfgFault = stamp, ""
	d.mu.Unlock()
	d.publish(Event{Kind: EventConfig})
}

func (d *Daemon) setConfigFault(why string) {
	d.mu.Lock()
	d.cfgFault = why
	d.mu.Unlock()
}

func (d *Daemon) configError() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cfgFault
}

// To stderr, not stdout: a command answered by an ephemeral daemon writes its log to the same
// terminal as its answer, and a log line landing in the middle of `telar snapshot` leaves a client
// parsing JSON that starts with a timestamp. `serve` sends both streams to the same daemon.log, so
// nothing is lost where the logs are actually read.
func (d *Daemon) log(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "[%s] %s\n", time.Now().UTC().Format(time.RFC3339), fmt.Sprintf(format, args...))
}

// ─── the socket ──────────────────────────────────────────────────────────────────────────────────

type Request struct {
	Cmd  string   `json:"cmd"`
	Args []string `json:"args"`
	// The commands that carry a whole document rather than a handful of words. `configure` sends a
	// board's `config` back changed, and squeezing that through `args` would mean a client encoding
	// JSON into a string for a daemon to decode out of one. A daemon older than this ignores the
	// field, and every command that predates it never sends one.
	Body json.RawMessage `json:"body,omitempty"`
}

// Text is what a terminal prints; Data is the same answer before anybody laid it out, and it is the
// only thing a second client should read. A reply carries whichever of the two it has: a command
// that only ever produces prose has no Data, and a daemon older than the client sends none at all.
type Reply struct {
	Text  string          `json:"text"`
	Data  json.RawMessage `json:"data,omitempty"`
	Error string          `json:"error,omitempty"`
}

func (r Reply) with(v any) Reply {
	data, err := json.Marshal(v)
	if err != nil {
		// The text is already built and correct; losing the structured half is not worth failing a
		// board over. The client that needed Data will say so louder than this ever could.
		return r
	}
	r.Data = data
	return r
}

func (d *Daemon) listen(l net.Listener) {
	for {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			defer conn.Close()
			var req Request
			if json.NewDecoder(conn).Decode(&req) != nil {
				return
			}
			// Not a question with an answer: the connection stays open and carries events until one
			// side goes away.
			if req.Cmd == "events" {
				d.stream(conn)
				return
			}
			_ = json.NewEncoder(conn).Encode(d.answer(req))
		}()
	}
}

func (d *Daemon) answer(req Request) Reply {
	switch req.Cmd {
	case "ls":
		v := d.runs(Watch())
		return Reply{Text: renderRuns(v)}.with(v)
	case "status":
		v := d.view()
		return Reply{Text: renderBoard(v)}.with(v)
	// The board with no text at all: the one command written for a client that draws its own.
	case "snapshot":
		return Reply{}.with(d.view())
	case "config":
		cfg := d.config()
		return Reply{Text: renderConfig(cfg, d.configError())}.with(configView(cfg))
	case "configure":
		return d.configure(req.Body)
	// Watch() is not asked for: the recorded runs are all in memory and none of them is in the app
	// any more. It is what makes `telar history` answer instantly with the daemon stopped too.
	case "history":
		v := d.runs(nil)
		n := defaultHistory
		if len(req.Args) > 0 {
			if parsed, err := strconv.Atoi(req.Args[0]); err == nil && parsed > 0 {
				n = parsed
			}
		}
		return Reply{Text: renderHistory(v, n)}.with(v)
	case "in":
		if len(req.Args) == 0 {
			return Reply{Error: "missing id"}
		}
		r, found := d.runDetail(req.Args[0])
		if !found {
			return Reply{Error: "no run known by the id " + req.Args[0]}
		}
		return Reply{Text: renderDetail(r)}.with(r)
	// One issue read whole, body included. Data only, like `snapshot`: it exists for a client that
	// draws the issue beside its queue, and the terminal has `gh issue view` for the same question.
	case "issue":
		if len(req.Args) == 0 {
			return Reply{Error: "missing issue number"}
		}
		n, err := issueNumber(req.Args[0])
		if err != nil {
			return Reply{Error: err.Error()}
		}
		v, err := d.issueDetail(n)
		if err != nil {
			return Reply{Error: err.Error()}
		}
		return Reply{}.with(v)
	// What every agent on this machine is spending. Not part of the board on purpose: the board is
	// pushed on every event, several times a second while a fan-out is working, and this carries two
	// timelines and a row per live session. It is asked for by whoever is looking at it.
	//
	// With a project named, the whole report is cut to it — the catalogue in `by_project` is not, so
	// one answer is enough to section by and to get back out of.
	case "usage":
		project := ""
		if len(req.Args) > 0 {
			project = req.Args[0]
		}
		v := d.usageReport(project)
		return Reply{Text: renderUsage(v)}.with(v)
	// The three writes a human makes from a client, on an issue they are looking at. They are not
	// CLI commands: the terminal has `gh issue edit` and `gh issue close`, and what this exists for
	// is the panel beside the queue.
	case "label":
		return d.relabel(req.Args)
	case "close":
		return d.setOpen(req.Args, false)
	case "reopen":
		return d.setOpen(req.Args, true)
	case "pause":
		return d.pause(true)
	case "resume":
		return d.pause(false)
	case "dry":
		var b strings.Builder
		cfg := d.config()
		d.forget()
		for _, j := range d.dispatch("") {
			// `dry` answers what the dispatcher wants, and the loop does not launch all of it: a job
			// still cooling off after a failure would otherwise be listed as due and never appear.
			if wait := d.coolsFor(j.ID); wait > 0 {
				fmt.Fprintf(&b, "  %s — held back for %s after a failed run\n", j, round(wait))
				continue
			}
			fmt.Fprintf(&b, "  %s\n", j)
			// The model this would actually run on, which is the one thing `dry` could not say and
			// the whole reason somebody runs it. A role's declared model is only its fallback: the
			// issue's estimate overrides it, so reading the role's own entry is not enough to know
			// where a job is going — and when the override crosses to another provider, that is a
			// turn leaving for somewhere else without anything having said so.
			if role, known := cfg.Role(j.Role); known {
				model, effort := cfg.Scale(role, j.Vars["COMPLEXITY"])
				model = cfg.Resolve(model)
				// Where the pair came from, and not whether it happens to differ from the role's:
				// a level that names the same model as the role is still the level deciding, and
				// saying "the role" there points at the wrong line to edit.
				from := "the role"
				if label := j.Vars["COMPLEXITY"]; label != "" && role.Scales != "" {
					if _, known := cfg.LevelOf(label); known {
						from = label
					}
				}
				note := ""
				if cfg.Routed(model, role.Model) {
					note = fmt.Sprintf(" ⚠️  not %s, which is what the role declares", role.Model)
				}
				fmt.Fprintf(&b, "      %s %s · from %s%s\n", model, effort, from, note)
			}
		}
		if b.Len() == 0 {
			b.WriteString("  nothing pending\n")
		}
		// After the list and not instead of it: `dry` is asked precisely to see what is waiting, and
		// a pause is the reason none of it moves.
		if paused, since := d.state.PausedSince(); paused {
			fmt.Fprintf(&b, "\n  ⏸  paused %s ago: nothing above is being dispatched. `telar resume`\n",
				round(time.Since(since)))
		}
		return Reply{Text: b.String()}
	case "run":
		return d.force(req.Args)
	case "kill":
		return d.kill(req.Args)
	case "prune":
		var b strings.Builder
		cfg := d.config()
		for _, line := range Prune(cfg.Root, cfg.Base, cfg.Repo, d.inUse()) {
			fmt.Fprintf(&b, "  %s\n", line)
		}
		if b.Len() == 0 {
			return Reply{Text: "  nothing to prune\n"}
		}
		return Reply{Text: b.String()}
	// Drops the cached read of GitHub so the next question goes to the network. It does not wait:
	// what refreshes the board is the snapshot that follows, or the next tick.
	case "refresh":
		d.forget()
		return Reply{Text: "the next read goes to GitHub\n"}
	case "reset":
		return d.reset(req.Args)
	case "down":
		go func() { time.Sleep(100 * time.Millisecond); d.Stop() }()
		return Reply{Text: "daemon stopping; live runs finish their turn\n"}
	case "root":
		return Reply{Text: d.config().Root}
	case "hook":
		return d.hook(req.Args)
	}
	return Reply{Error: "unknown command: " + req.Cmd}
}

// pause stops the dispatcher, or starts it again, and says exactly what that means: the daemon is
// still up, the runs in flight finish, and `telar run` still launches whatever you ask it to. It is
// the answer to "stop, but do not lose what you know" — stopping the daemon forgets the snapshot,
// the cooldowns and the live runs' bookkeeping, and starting it again is a different gesture.
//
// It works with the loop stopped too: the state is a file, and a daemon that comes up finds it
// paused. That is the point — `telar pause && telar restart` must not go back to dispatching.
func (d *Daemon) pause(paused bool) Reply {
	changed, since := d.state.Pause(paused, time.Now())
	verb := "paused"
	if !paused {
		verb = "resumed"
	}
	if changed {
		d.log("telar %s", verb)
		// Nothing about the config moved, but this is the event that means "ask for a board again",
		// and a client showing a Pause button has to see it flip the moment another one presses it.
		d.publish(Event{Kind: EventConfig, Text: "telar " + verb})
		if !paused {
			d.nudge()
		}
	}
	switch {
	case paused && !changed:
		return Reply{Text: fmt.Sprintf("already paused, %s ago. `telar resume` starts dispatching again\n",
			round(time.Since(since)))}
	case paused:
		return Reply{Text: fmt.Sprintf("paused: nothing new is dispatched. The %d run(s) in flight finish "+
			"their turn, `telar run` still works, and `telar resume` starts the loop again\n", len(d.Live()))}
	case !changed:
		return Reply{Text: "not paused: the loop is already dispatching\n"}
	default:
		return Reply{Text: "resumed: whatever is due is dispatched now\n"}
	}
}

// configure writes a config to the store and puts it in front of the loop, in that order. Nothing
// is adopted that was not written: a daemon dispatching by rules that are not in the file is the
// state this whole thing exists to remove, and it is worse than a save that failed and said so.
//
// Refused wholesale on the first thing wrong with it. There is no half-applied config — an
// `interval` that took and a `max_parallel` that did not is a loop nobody can reason about.
func (d *Daemon) configure(body json.RawMessage) Reply {
	if len(body) == 0 {
		return Reply{Error: "configure carries the config in its body, and this request has none"}
	}
	var wanted ConfigView
	if err := json.Unmarshal(body, &wanted); err != nil {
		return Reply{Error: "cannot read the config sent: " + err.Error()}
	}
	current := d.config()
	fresh, err := wanted.config(current.Root)
	if err != nil {
		return Reply{Error: err.Error()}
	}
	// Absent means "unchanged", and only an empty list means "remove them". Every other field here
	// is refused wholesale on the first thing wrong with it, but this one has a client older than
	// itself: a window that predates providers sends a config with no such key, and treating that
	// as an empty list would silently delete the repo's providers — routing every model of them
	// back to Anthropic on the next tick, from a save that was about something else entirely.
	if wanted.Providers == nil {
		// Cloned, never aliased: keepNotes writes each Note in place, and the current slice is
		// what every goroutine routing through d.config() is reading.
		fresh.Providers = slices.Clone(current.Providers)
	}
	keepNotes(fresh, current)
	stamp, err := fresh.save(current.Root)
	if err != nil {
		return Reply{Error: err.Error()}
	}
	d.adoptConfig(fresh, stamp)
	d.log("config saved and adopted: %s every %s, up to %d runs at a time",
		fresh.Repo, fresh.Interval, fresh.MaxParallel)
	return Reply{Text: fmt.Sprintf("%s saved. The loop dispatches by it from the next tick; the %d "+
		"run(s) already in flight finish on the config they started with\n",
		StorePath(), len(d.Live()))}.with(configView(fresh))
}

func (d *Daemon) force(args []string) Reply {
	if len(args) == 0 {
		return Reply{Error: "missing role"}
	}
	role := args[0]
	// The role is validated before anything happens: in the shell loop, a mistyped flag was taken
	// as a role name and started a whole pass for the "role" --quiet — it pruned worktrees, resolved
	// one, and only died at the very end.
	cfg := d.config()
	if _, ok := cfg.Role(role); !ok && role != "ci" && role != "merge" {
		return Reply{Error: fmt.Sprintf("no such role %q. Available: %s", role, strings.Join(cfg.RoleNames(), " "))}
	}
	j := Job{Role: role, ID: role, Vars: map[string]string{}}
	for _, kv := range args[1:] {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			return Reply{Error: "expected K=V, got " + kv}
		}
		j.Vars[k] = v
		if k == "BRANCH" {
			j.Branch = v
		}
	}
	if err := d.completeJob(&j); err != nil {
		return Reply{Error: err.Error()}
	}
	if d.busy()[j.Key()] {
		return Reply{Error: j.Key() + " is already in flight"}
	}
	// A human asking for it by hand is a human saying "now": whatever this job's last failure earned
	// it, the wait is over.
	d.warm(j.ID)
	d.reserve(j)
	go d.execute(j)
	return Reply{Text: fmt.Sprintf("launched %s (%s)\n", j.ID, j.Role)}
}

// completeJob fills in what the dispatcher would have filled in. Without it, `telar run
// project-manager` starts a role with no branch, and a job with no branch resolves to the primary
// worktree — the one you are working in.
//
// The PR roles are the one case that needs the network: a PR number does not tell you its branch,
// and running one of them on the wrong branch reviews somebody else's code.
func (d *Daemon) completeJob(j *Job) error {
	if j.Branch != "" {
		j.ID = JobID(j.Role, j.Branch, j.Vars)
		return nil
	}
	branch := ""
	switch j.Role {
	case "project-manager":
		branch = ManagerBranch(Today())
	case "researcher":
		branch = ResearchBranch(Week())
	case "triage":
		branch = TriageBranch(Today())
		if j.Vars["SCOPE"] == "" {
			j.Vars["SCOPE"] = "all"
		}
	case "auto-implement":
		n := j.Vars["ISSUE"]
		if n == "" {
			return fmt.Errorf("auto-implement needs the issue: telar run auto-implement ISSUE=123")
		}
		branch = IssueBranch(n)
		if j.Vars["TITLE"] == "" {
			seen, _ := d.world()
			for _, is := range seen.issues {
				if strconv.Itoa(is.Number) == n {
					j.Vars["TITLE"] = is.Title
				}
			}
		}
	default:
		n := j.Vars["PR"]
		if n == "" {
			return nil
		}
		seen, err := d.world()
		if err != nil && seen.at.IsZero() {
			return fmt.Errorf("cannot tell which branch PR #%s is on: %w", n, err)
		}
		for _, p := range seen.prs {
			if strconv.Itoa(p.Number) == n {
				branch = p.HeadRefName
			}
		}
		if branch == "" {
			return fmt.Errorf("no open PR #%s in %s. Pass BRANCH= if you know it", n, d.config().Repo)
		}
	}
	if branch == "" {
		return nil
	}
	j.Branch = branch
	j.Vars["BRANCH"] = branch
	j.ID = JobID(j.Role, branch, j.Vars)
	return nil
}

// relabel changes what an issue carries, which is how a human puts work into the loop and takes it
// out again: the ready label IS the queue, and the priority is the order inside it.
//
// The issue is read before it is written. gh fails the whole edit when told to remove a label that
// is not there, and "make this P1" is written as one label added and two removed that usually are
// not — so what is asked for is filtered down to what is really true, and an edit that would change
// nothing is not sent at all.
func (d *Daemon) relabel(args []string) Reply {
	if len(args) < 2 {
		return Reply{Error: "usage: label <issue> <+label|-label>…"}
	}
	n, err := issueNumber(args[0])
	if err != nil {
		return Reply{Error: err.Error()}
	}
	var add, remove []string
	for _, a := range args[1:] {
		switch {
		case strings.HasPrefix(a, "+") && len(a) > 1:
			add = append(add, a[1:])
		case strings.HasPrefix(a, "-") && len(a) > 1:
			remove = append(remove, a[1:])
		default:
			return Reply{Error: "each label is +name to add or -name to remove, not " + a}
		}
	}

	cfg := d.config()
	is, err := ReadIssue(cfg.Repo, n)
	if err != nil {
		return Reply{Error: err.Error()}
	}
	carries := map[string]bool{}
	for _, l := range is.Labels {
		carries[l.Name] = true
	}
	add = slices.DeleteFunc(add, func(l string) bool { return carries[l] })
	remove = slices.DeleteFunc(remove, func(l string) bool { return !carries[l] })
	if len(add) == 0 && len(remove) == 0 {
		return Reply{Text: fmt.Sprintf("#%d already reads that way\n", n)}
	}
	if err := EditIssueLabels(cfg.Repo, n, add, remove); err != nil {
		return Reply{Error: err.Error()}
	}
	d.wrote()

	var said []string
	if len(add) > 0 {
		said = append(said, "added "+strings.Join(add, ", "))
	}
	if len(remove) > 0 {
		said = append(said, "took off "+strings.Join(remove, ", "))
	}
	return Reply{Text: fmt.Sprintf("#%d: %s\n", n, strings.Join(said, " · "))}
}

// Closing an issue is telar's way of saying no to a proposal without arguing with it on GitHub, and
// reopening is the way back. Neither touches a branch: work already in flight has a PR of its own,
// and it goes on until somebody stops it.
func (d *Daemon) setOpen(args []string, open bool) Reply {
	if len(args) == 0 {
		return Reply{Error: "missing issue number"}
	}
	n, err := issueNumber(args[0])
	if err != nil {
		return Reply{Error: err.Error()}
	}
	repo := d.config().Repo
	if open {
		if err := ReopenIssue(repo, n); err != nil {
			return Reply{Error: err.Error()}
		}
		d.wrote()
		return Reply{Text: fmt.Sprintf("reopened #%d\n", n)}
	}
	if err := CloseIssue(repo, n, "not planned"); err != nil {
		return Reply{Error: err.Error()}
	}
	d.wrote()
	return Reply{Text: fmt.Sprintf("closed #%d as not planned\n", n)}
}

func issueNumber(arg string) (int, error) {
	n, err := strconv.Atoi(arg)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%q is not an issue number", arg)
	}
	return n, nil
}

// A change to GitHub that the loop did not make, and that the cached world is now wrong about. The
// read goes off the tick's clock so the client that asked has its board back in a second or two
// rather than at the next poll, and the look after it is what makes a freshly labelled issue start
// now: `ready` on an issue nothing else was waiting for is a job that is due the moment it lands.
func (d *Daemon) wrote() {
	go func() {
		d.forget()
		_, _, _ = d.poll()
		d.nudge()
	}()
}

func (d *Daemon) reset(args []string) Reply {
	if len(args) == 0 {
		return Reply{Error: "missing counter: telar reset <attempts|rounds|cadence> [key]"}
	}
	key := ""
	if len(args) > 1 {
		key = args[1]
	}
	found, err := d.state.Reset(args[0], key)
	if err != nil {
		return Reply{Error: err.Error()}
	}
	if !found {
		return Reply{Text: fmt.Sprintf("no %s counter to clear for %q\n", args[0], key)}
	}
	if key == "" {
		return Reply{Text: fmt.Sprintf("cleared every %s counter\n", args[0])}
	}
	return Reply{Text: fmt.Sprintf("cleared the %s counter for %s. The dispatcher can work on it "+
		"again on the next tick\n", args[0], key)}
}

func (d *Daemon) kill(args []string) Reply {
	if len(args) == 0 {
		return Reply{Error: "missing id"}
	}
	d.mu.Lock()
	r, found := d.live[args[0]]
	if found {
		delete(d.live, args[0])
		r.Ended = time.Now()
		r.Phase = "killed"
	}
	d.mu.Unlock()
	if !found {
		return Reply{Error: "no live run with id " + args[0]}
	}
	// Ended before the branch is freed, and not after: the dispatcher is about to be allowed to
	// hand that branch to another run, and two agents in one worktree overwrite each other.
	stopped := d.halt(r.ID)
	// The record goes with it, or the next restart would pick up a run a human deliberately let go
	// of.
	d.detach(r.ID)
	d.state.Record(*r)
	// The slot it was holding is free, and a human asking for it back is a human waiting to see
	// something else take it.
	d.nudge()
	// What was actually done, not what the config suggests: saying the wrong one sends somebody
	// looking for a tab that does not exist, or leaves them believing a process they cannot see is
	// still writing to the worktree.
	left := "Its agent is still in its tab in the app: close it yourself if you don't want it"
	if stopped {
		left = "Its agent was signalled and the worktree is nobody's now"
	}
	return Reply{Text: fmt.Sprintf("%s released. %s\n", r.ID, left)}
}

// ─── pid and socket, from the outside ─────────────────────────────────────────────────────────────

func DaemonAlive(dir string) (int, bool) {
	data, err := os.ReadFile(filepath.Join(dir, "daemon.pid"))
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return 0, false
	}
	// A SIGKILL or a reboot does not remove the pid file: ask the process, not the file.
	if syscall.Kill(pid, 0) != nil {
		return pid, false
	}
	return pid, true
}

func Ask(dir string, req Request) (Reply, error) {
	conn, err := net.DialTimeout("unix", filepath.Join(dir, "sock"), 2*time.Second)
	if err != nil {
		return Reply{}, fmt.Errorf("no daemon listening at %s — try `telar up`", dir)
	}
	defer conn.Close()
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return Reply{}, err
	}
	var reply Reply
	if err := json.NewDecoder(bufio.NewReader(conn)).Decode(&reply); err != nil {
		return Reply{}, err
	}
	return reply, nil
}

func round(d time.Duration) time.Duration { return d.Round(time.Second) }
