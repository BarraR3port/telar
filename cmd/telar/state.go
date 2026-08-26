package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Run is the lifecycle of one job: born when it is dispatched, dead when its turn closes.
type Run struct {
	ID       string            `json:"id"`
	Role     string            `json:"role"`
	Branch   string            `json:"branch"`
	Worktree string            `json:"worktree"`
	Vars     map[string]string `json:"vars"`
	Phase    string            `json:"phase"`
	Event    string            `json:"event"`
	Error    string            `json:"error,omitempty"`
	Started  time.Time         `json:"started"`
	Ended    time.Time         `json:"ended,omitempty"`

	// The app's own id for the agent running this turn — `terminal:<uuid>` — recorded as soon as it
	// starts. It is what survives the daemon: a restart forgets `live`, and this is the thread back
	// to the session that is still working. Empty for a headless run, which dies with the daemon,
	// and for `ci`, which is not an agent.
	Target string `json:"target,omitempty"`

	// What this run's agent was actually launched with, after the complexity scaling. Recorded here
	// and not only in the log because what a turn cost is the one thing nobody can reconstruct
	// afterwards: the session transcript records the work and never the model it ran on, and the
	// scaling line is only written when scaling changed something — a run that did not scale said
	// nothing at all. Empty for `merge` and `ci`, which are not agents.
	Model  string `json:"model"`
	Effort string `json:"effort"`

	// Every subagent this run's agent spawned, in the order they appeared. The app shows ONE agent
	// working, so a fan-out onto four opus subagents was invisible from outside the session.
	Subagents []Subagent `json:"subagents"`

	// Set by the Stop hook when it sends the agent back to work, read by launchSC so it waits
	// again instead of calling the turn over. Unexported so it never reaches state.json: it is
	// true for seconds, and only ever within one turn.
	sentBack bool

	// Set by the Stop hook when the turn ends and the agent is not being sent back. It is the only
	// end-of-turn signal telar can rely on: the app reports `working` for as long as the session
	// lives whenever a turn ends without it noticing, and then `agent wait --idle` never returns on
	// its own. Measured on issue-217: the work was pushed, the PR opened, and the wait sat there
	// until a notification a minute later was mistaken for a question.
	finished bool

	// True once an agent is actually working in this turn. A run that dies before that —the app was
	// busy creating a worktree, the tab of a previous turn is still open— cost nobody anything, and
	// must not spend one of the branch's limited attempts.
	launched bool

	// True from the moment a Stop arrives until the hook has decided whether to send the agent back.
	// That decision asks GitHub and takes seconds, and the idle that fired the hook is the same one
	// the wait returns on: reading `sentBack` before the hook has written it calls the turn over and
	// orphans an agent that is about to be revived. Measured on cto-236, twice in one evening.
	deciding bool
}

func (r *Run) Age() time.Duration {
	if r.Ended.IsZero() {
		return time.Since(r.Started)
	}
	return r.Ended.Sub(r.Started)
}

// Subagent is one agent the run's own agent spawned, assembled from three hooks that share no id:
// the tool call says what was asked for, `SubagentStart` gives it a name, and `SubagentStop` is the
// only one that knows which model actually answered.
type Subagent struct {
	// Claude Code's `agent_id`, empty while only the tool call has been seen.
	ID   string `json:"id"`
	Type string `json:"type"`
	Task string `json:"task,omitempty"`
	// As asked for until the subagent stops, which is when the transcript replaces the alias
	// ("haiku") with the id of the model that answered.
	Model string `json:"model"`
	// Always the run's: the Agent tool takes no effort of its own.
	Effort string `json:"effort"`
	// True when nobody picked the model and the subagent simply got the run's. It is shown rather
	// than smoothed over: a board that claims a choice nobody made is worse than one that says so.
	Inherited bool      `json:"inherited"`
	Started   time.Time `json:"started"`
	// A pointer so that absence is absence: a zero date is a date, and "still running" is exactly
	// what a client reads off a missing end.
	Ended *time.Time `json:"ended,omitempty"`

	// What it is doing, read out of its own transcript while it works — see `subagents.go`. Nothing
	// between `SubagentStart` and `SubagentStop` is a hook, and for a subagent that runs ten minutes
	// that silence is the whole of it: a board could say "running" and nothing else.
	Activity string `json:"activity,omitempty"`
	Turns    int    `json:"turns,omitempty"`
	Tools    int    `json:"tools,omitempty"`
	// Output tokens only. They are the ones that are billed at the rate anybody notices, and the
	// only ones a fan-out multiplies.
	Tokens int `json:"tokens,omitempty"`
	// The subagent's last word, which `SubagentStop` carries and nothing else does. It is what the
	// orchestrator acted on, so it is the one line that says whether the fan-out was worth it.
	Result string `json:"result,omitempty"`

	// Where the transcript is, and how far it has been read. Unexported: it is this daemon's
	// bookkeeping, it names paths on this machine, and a run restored from state.json is one
	// nothing is reading any more.
	home       string
	transcript string
	read       progress
}

// The three states a client reads off the record, with no extra field.
func (s Subagent) State() string {
	switch {
	case s.ID == "":
		return "queued"
	case s.Ended == nil:
		return "running"
	}
	return "done"
}

// Fifty is more fan-out than anybody reads, and the history keeps a hundred runs: an agent that
// spawns in a loop must not be what fills state.json.
const maxSubagents = 50

func (r *Run) addSubagent(s Subagent) {
	if len(r.Subagents) >= maxSubagents {
		return
	}
	r.Subagents = append(r.Subagents, s)
}

// queuedSubagent is the oldest tool call of that type that has not started yet. It is the whole of
// the pairing: `PreToolUse` and `SubagentStart` carry no id in common, so they are matched FIFO per
// type and a pair that cannot be made is not an error.
func (r *Run) queuedSubagent(kind string) *Subagent {
	for i := range r.Subagents {
		if r.Subagents[i].ID == "" && r.Subagents[i].Type == kind {
			return &r.Subagents[i]
		}
	}
	return nil
}

func (r *Run) subagent(id string) *Subagent {
	if id == "" {
		return nil
	}
	for i := range r.Subagents {
		if r.Subagents[i].ID == id {
			return &r.Subagents[i]
		}
	}
	return nil
}

// clone is the copy that leaves the lock. A plain `*r` shares the subagents' backing array, and the
// hooks correct an entry in place —`SubagentStop` writes the model it resolved— while a snapshot of
// the same run is being marshalled onto the socket.
func (r *Run) clone() Run {
	out := *r
	out.Subagents = slices.Clone(r.Subagents)
	return out
}

// State replaces the scattered files of the shell loop (one file per branch for attempt counters,
// one for the manager's last day) with a single JSON written atomically. It is restored on startup:
// a restart does not hand fresh attempts to a PR that already spent them.
type State struct {
	mu     sync.Mutex
	path   string
	warned bool

	Attempts map[string]int    `json:"attempts"`
	Rounds   map[string]int    `json:"rounds"`
	Cadence  map[string]string `json:"cadence"`
	History  []Run             `json:"history"`

	// A human stopped the dispatcher. It lives here, and not in memory, because the one thing a
	// pause has to survive is the thing most likely to happen to a paused loop: `telar restart`,
	// an install, a reboot. A pause that a restart quietly undoes is worse than no pause at all —
	// you go to bed with the loop stopped and wake up to a night of dispatched work.
	Paused   bool      `json:"paused,omitempty"`
	PausedAt time.Time `json:"paused_at,omitempty"`
}

const maxHistory = 100

func LoadState(runtimeDir string) (*State, error) {
	s := &State{
		path:     filepath.Join(runtimeDir, "state.json"),
		Attempts: map[string]int{},
		Rounds:   map[string]int{},
		Cadence:  map[string]string{},
	}
	data, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return s, s.Save()
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, s); err != nil {
		return nil, err
	}
	for _, m := range []*map[string]int{&s.Attempts, &s.Rounds} {
		if *m == nil {
			*m = map[string]int{}
		}
	}
	if s.Cadence == nil {
		s.Cadence = map[string]string{}
	}
	return s, nil
}

// Save marshals the whole state, so it reads every map in it: the caller must hold the lock. It used
// to be called with the lock already released, which meant one goroutine serialising `Attempts`
// while another bumped it — a concurrent map read and write, which the Go runtime does not recover
// from. Two runs ending in the same second is all it took.
func (s *State) Save() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// A failed save used to be swallowed here, and it is the one failure in this file that has to be
// heard: the counters are what stops a broken PR from being retried forever, and a state.json that
// never lands hands the next daemon fresh limits. Said once — a full disk fails every write, and a
// line per bump would bury the daemon log it belongs in.
func (s *State) locked(f func()) {
	s.mu.Lock()
	f()
	err := s.Save()
	first := err != nil && !s.warned
	s.warned = s.warned || err != nil
	s.mu.Unlock()
	if first {
		fmt.Fprintf(os.Stderr, "⚠️  cannot write %s: %v — limits and cadences will not survive a "+
			"restart until this is fixed\n", s.path, err)
	}
}

func (s *State) Snapshot() (map[string]int, map[string]int, map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return copyInts(s.Attempts), copyInts(s.Rounds), copyStrings(s.Cadence)
}

func (s *State) Record(r Run) {
	s.locked(func() {
		s.History = append(s.History, r)
		if len(s.History) > maxHistory {
			s.History = s.History[len(s.History)-maxHistory:]
		}
	})
}

// Past is the recorded history, newest first, copied so a reader cannot race the loop that appends
// to it.
func (s *State) Past() []Run {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Run, 0, len(s.History))
	for i := len(s.History) - 1; i >= 0; i-- {
		out = append(out, s.History[i])
	}
	return out
}

// Reset undoes one exhausted counter or one cadence mark. It is the only way back from a limit:
// a branch that has spent its CI attempts produces no more work and nobody is told, and until now
// the only cure was editing state.json by hand with the daemon stopped.
//
// Clearing a cadence mark does not run the role — it puts it back in the queue, which is a smaller
// promise than launching it and the right one for "do this again today".
func (s *State) Reset(kind, key string) (bool, error) {
	var found bool
	switch kind {
	case "attempts", "rounds":
		m := s.Attempts
		if kind == "rounds" {
			m = s.Rounds
		}
		s.locked(func() {
			if key == "" {
				found = len(m) > 0
				for k := range m {
					delete(m, k)
				}
				return
			}
			_, found = m[key]
			delete(m, key)
		})
	case "cadence":
		s.locked(func() {
			if key == "" {
				found = len(s.Cadence) > 0
				for k := range s.Cadence {
					delete(s.Cadence, k)
				}
				return
			}
			_, found = s.Cadence[key]
			delete(s.Cadence, key)
		})
	default:
		return false, fmt.Errorf("unknown counter %q (attempts | rounds | cadence)", kind)
	}
	return found, nil
}

// Failed reports whether the last recorded run under that id ended badly. A run that never got
// recorded —the daemon died mid-turn— did not fail: nobody was there to say.
func (s *State) Failed(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.History) - 1; i >= 0; i-- {
		if s.History[i].ID == id {
			return s.History[i].Error != ""
		}
	}
	return false
}

// Closed reports whether a run under that id has already ended. Only ended runs are recorded, so an
// id in the history names a turn this loop is done with — which is what tells the session an agent
// is still carrying in a worktree from one telar is actually running.
func (s *State) Closed(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.History {
		if r.ID == id {
			return true
		}
	}
	return false
}

// RunOf names the ended turn that ran in a session, by the app's own id for it. A label is the
// ordinary way to name one and the app loses them: super.engineering restarted at 17:48 and handed
// back every session it had with no label at all, which made three turns telar had launched itself
// indistinguishable from a human's tab — unnameable, so never abandoned, so holding their branches
// for as long as the app lived. The target survives that, because telar recorded it when it
// launched the turn rather than reading it back afterwards.
func (s *State) RunOf(target string) string {
	if target == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.History) - 1; i >= 0; i-- {
		if s.History[i].Target == target {
			return s.History[i].ID
		}
	}
	return ""
}

// PausedSince is the pause and the instant it started, which is what a board shows instead of
// "paused" alone: an hour is a coffee, six hours is a loop somebody forgot they stopped.
func (s *State) PausedSince() (bool, time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Paused, s.PausedAt
}

// Pause stops the dispatcher, or starts it again. It reports whether anything changed, so the
// answer can tell "paused" from "it was already paused" — the second is not a failure and must not
// read like one.
func (s *State) Pause(paused bool, now time.Time) (bool, time.Time) {
	var changed bool
	var since time.Time
	s.locked(func() {
		changed = s.Paused != paused
		if changed {
			s.Paused = paused
			s.PausedAt = now
			if !paused {
				s.PausedAt = time.Time{}
			}
		}
		since = s.PausedAt
	})
	return changed, since
}

func (s *State) Bump(which map[string]int, branch string) {
	s.locked(func() { which[branch]++ })
}

// Refund gives back an attempt the run never got to spend. A counter is a budget for an agent's
// time, and a launch that died before any agent ran spent none of it.
func (s *State) Refund(which map[string]int, branch string) {
	s.locked(func() {
		if which[branch] <= 1 {
			delete(which, branch)
			return
		}
		which[branch]--
	})
}

func (s *State) Mark(role, value string) {
	s.locked(func() { s.Cadence[role] = value })
}

// ImportCounters seeds a counter map from a directory holding one file per branch, which is how
// file-based loops usually keep them. Migrating without this hands fresh attempts to a PR that
// already spent them. File names are the branch with `/` replaced by `_`, and the contents a number.
func (s *State) ImportCounters(kind, dir string) (int, error) {
	var into map[string]int
	switch kind {
	case "attempts":
		into = s.Attempts
	case "rounds":
		into = s.Rounds
	default:
		return 0, fmt.Errorf("unknown counter %q (attempts | rounds)", kind)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	found := 0
	for _, f := range entries {
		data, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil {
			continue
		}
		if n, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && n > 0 {
			into[strings.ReplaceAll(f.Name(), "_", "/")] = n
			found++
		}
	}
	return found, s.Save()
}

func Today() string { return dayOf(time.Now()) }

func Week() string { return weekOf(time.Now()) }

func dayOf(t time.Time) string { return t.UTC().Format("2006-01-02") }

func weekOf(t time.Time) string {
	year, week := t.UTC().ISOWeek()
	return fmt.Sprintf("%04d-W%02d", year, week)
}

func copyInts(m map[string]int) map[string]int {
	c := make(map[string]int, len(m))
	for k, v := range m {
		c[k] = v
	}
	return c
}

func copyStrings(m map[string]string) map[string]string {
	c := make(map[string]string, len(m))
	for k, v := range m {
		c[k] = v
	}
	return c
}
