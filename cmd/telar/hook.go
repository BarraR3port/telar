package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Claude Code fires these inside the agent's own session, so telar hears the turn instead of
// polling for it: https://code.claude.com/docs/en/hooks.
//
// The hook is installed repo-wide, which means it also fires in YOUR sessions, in the primary
// worktree and in any other. Everything that is not a live run of this daemon is a silent no-op —
// a hook that breaks a human's session is worse than the polling it replaces. For the same reason
// nothing in this file returns an error: `telar hook` always exits 0.
type HookEvent struct {
	Name string `json:"hook_event_name"`
	Cwd  string `json:"cwd"`
	// Every hook carries both. Together with `agent_id` they are what locates a subagent's own
	// transcript —`<dir of the session's transcript>/<session>/subagents/agent-<id>.jsonl`— which is
	// the only place its progress is written while it works.
	Session    string `json:"session_id,omitempty"`
	Transcript string `json:"transcript_path,omitempty"`
	// Notification only. `permission_prompt` and `idle_prompt` are the two that mean a human is
	// being waited on; the rest (auth_success, …) are noise.
	Notification string `json:"notification_type"`
	// Stop only: true when this turn is already the result of a previous block. Not checking it is
	// how a Stop hook keeps sending the agent back and the turn never ends.
	StopActive bool `json:"stop_hook_active"`

	// PreToolUse only, and only worth anything for the tool that spawns a subagent — `Agent`, or
	// `Task` in builds before it was renamed.
	ToolName  string    `json:"tool_name,omitempty"`
	ToolInput ToolInput `json:"tool_input,omitempty"`

	// SubagentStart and SubagentStop. They are the only two events that name a subagent, and neither
	// shares an id with the tool call that asked for it.
	AgentID   string `json:"agent_id,omitempty"`
	AgentType string `json:"agent_type,omitempty"`
	// SubagentStop only: the subagent's own JSONL. The hook says which model answered nowhere else,
	// and the last `assistant` line in that file does.
	AgentTranscript string `json:"agent_transcript_path,omitempty"`
	// SubagentStop only: the subagent's final answer to the orchestrator, verbatim.
	LastMessage string `json:"last_assistant_message,omitempty"`
}

// The Agent tool's arguments, which is where the orchestrator's intent is: everything after this
// event is what actually happened.
type ToolInput struct {
	SubagentType string `json:"subagent_type,omitempty"`
	Description  string `json:"description,omitempty"`
	// An alias — "haiku", "sonnet" — and not a model id. It is recorded as given until the
	// transcript says what really answered.
	Model string `json:"model,omitempty"`
}

// What `telar init` installs. Only `Stop` is synchronous — it is the one whose answer Claude Code
// reads back, and its timeout has to cover a dispatcher pass, which asks GitHub. Everything else
// only reports, so it runs in the background and never holds a turn: a subagent must not wait on
// telar to be allowed to start.
//
// PreToolUse fires for EVERY tool call in every session on this machine. The matcher is what keeps
// that from being a socket round trip per Read — telar's own guard is in `Hook` as well, for a
// settings.json somebody merged by hand.
const hooksJSON = `{
  "Stop": [
    {"hooks": [{"type": "command", "command": "telar hook", "timeout": 180}]}
  ],
  "SessionStart": [
    {"matcher": "startup", "hooks": [{"type": "command", "command": "telar hook", "async": true}]}
  ],
  "Notification": [
    {"matcher": "permission_prompt|idle_prompt",
     "hooks": [{"type": "command", "command": "telar hook", "async": true}]}
  ],
  "PreToolUse": [
    {"matcher": "Agent|Task",
     "hooks": [{"type": "command", "command": "telar hook", "async": true}]}
  ],
  "SubagentStart": [
    {"hooks": [{"type": "command", "command": "telar hook", "async": true}]}
  ],
  "SubagentStop": [
    {"hooks": [{"type": "command", "command": "telar hook", "async": true}]}
  ]
}`

// Hook is `telar hook`: the event arrives on stdin, and whatever the daemon answers goes to stdout
// for Claude Code to read back.
func Hook() error {
	var ev HookEvent
	if json.NewDecoder(os.Stdin).Decode(&ev) != nil || ev.Cwd == "" {
		return nil
	}
	// Every other tool call would cost a `git rev-parse` and a socket round trip, in every session
	// on this machine, to be dropped by the daemon.
	if ev.Name == "PreToolUse" && !spawnsSubagent(ev.ToolName) {
		return nil
	}
	root, err := primaryRoot(ev.Cwd)
	if err != nil {
		return nil
	}
	dir := RuntimeDir(root)
	if _, alive := DaemonAlive(dir); !alive {
		return nil
	}
	payload, err := json.Marshal(ev)
	if err != nil {
		return nil
	}
	reply, err := Ask(dir, Request{Cmd: "hook", Args: []string{string(payload)}})
	if err == nil && reply.Text != "" {
		fmt.Print(reply.Text)
	}
	return nil
}

// The hook runs in the agent's worktree, where `--show-toplevel` answers the worktree itself: an
// instance is keyed on the primary root, so its runtime dir would never be found. `--git-common-dir`
// points at the primary's .git from inside any worktree.
func primaryRoot(cwd string) (string, error) {
	out, err := exec.Command("git", "-C", cwd, "rev-parse",
		"--path-format=absolute", "--git-common-dir").Output()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(filepath.Dir(strings.TrimSpace(string(out))))
}

// ─── the daemon's side ───────────────────────────────────────────────────────────────────────────

// The run is found by worktree and not by label: telar's label lives in the app, and the hook only
// ever knows where it is standing. In headless there is no label at all.
func (d *Daemon) hook(args []string) Reply {
	if len(args) == 0 {
		return Reply{}
	}
	var ev HookEvent
	if json.Unmarshal([]byte(args[0]), &ev) != nil {
		return Reply{}
	}
	d.mu.Lock()
	var r *Run
	for _, live := range d.live {
		if live.Worktree != "" && samePath(live.Worktree, ev.Cwd) {
			r = live
			break
		}
	}
	d.mu.Unlock()
	if r == nil {
		if ev.Name == "Stop" {
			go d.orphanTurn(ev.Cwd)
		}
		return Reply{}
	}

	switch ev.Name {
	case "SessionStart":
		d.phase(r, "working")
	case "Notification":
		if ev.Notification == "permission_prompt" || ev.Notification == "idle_prompt" {
			// `idle_prompt` fires a minute after ANY turn ends, a finished one included: it says the
			// session is sitting at its prompt, not that somebody was asked something. Read as a
			// question it turned the best possible turn into a failure — issue-217 had pushed,
			// opened its PR and commented on the issue, and telar wrote it off 60 seconds later and
			// left its agent holding the branch. Nothing was dispatched onto that PR for an hour.
			if d.turnIsOver(r) {
				return Reply{}
			}
			d.phase(r, "waiting on you")
			d.event(r, "the agent is NOT working: it is waiting for your answer. Open its tab "+
				"and answer, or that task never moves")
			d.stopWaiting(r.ID)
		}
	case "PreToolUse":
		if spawnsSubagent(ev.ToolName) {
			d.subagentAsked(r, ev)
		}
	case "SubagentStart":
		d.subagentStarted(r, ev)
	case "SubagentStop":
		d.subagentStopped(r, ev)
	case "Stop":
		return d.stopHook(r, ev)
	}
	return Reply{}
}

// A Stop from a worktree no live run owns is a turn nobody was listening to. There is one way to
// get one: telar let go of a run because its agent parked on a human, the human answered, and the
// agent went on to finish with no run left to record it. Its session then stays open forever, and
// the app calls an open session `working` for as long as it lives — which holds that branch against
// every future dispatch, on work that is already done.
//
// Only sessions telar itself launched and then lost: the label is a run id, and that run has to
// have ended badly. A human's own tab carries no such label, and a run that ended well closed its
// tab already. The tab is left open even so — for a released run it is the only place its story is
// written — and stopping the agent is what frees the branch.
func (d *Daemon) orphanTurn(cwd string) {
	if d.config().UI != "sc" {
		return
	}
	// The hook is answered before this runs, but Claude Code is still reading that answer: stopping
	// the session it is talking to, in the same instant, would cut the reply in half.
	time.Sleep(2 * time.Second)
	for _, a := range agents(cwd) {
		if !d.lostTurn(a.Label) {
			continue
		}
		if err := StopAgent("label:"+a.Label, cwd); err == nil {
			d.log("%s ended a turn nobody was listening to: stopped its agent so its branch is "+
				"free again. Its tab stays open in %s", a.Label, cwd)
		}
	}
}

// lostTurn is the one session telar may stop without being asked: one it launched itself (the label
// is a run id), whose run ended badly (it was let go of, or it failed), and which no live run is
// using now. A human's own tab has no such label, and a run that ended well has already closed its
// tab — neither is ever touched.
func (d *Daemon) lostTurn(label string) bool {
	if label == "" || d.liveIDs()[label] {
		return false
	}
	return d.state.Failed(label)
}

// A Stop is the end of a turn, and it is the only end telar hears first-hand: the app can lose
// sight of a session and go on calling it `working` forever. So whatever else this decides, it ends
// by telling the wait it can stop waiting.
//
// Before that, the verification telar used to do after the fact, done while the agent can still act
// on it: if the dispatcher still wants this job, the turn published nothing, and saying so here
// costs one more round instead of a whole new run. Only once per turn, and only for roles the
// verification applies to — cadence roles are taken out of the queue by their mark whether or not
// they published, and `ci` is not an agent.
func (d *Daemon) stopHook(r *Run, ev HookEvent) Reply {
	d.deciding(r, true)
	defer d.deciding(r, false)

	role, known := d.config().Role(r.Role)
	verifies := !ev.StopActive && known && role.Cadence != "daily" && role.Cadence != "weekly"
	if verifies {
		j := Job{ID: r.ID, Role: r.Role, Branch: r.Branch, Vars: r.Vars}
		// Not knowing is not grounds for sending an agent back to work: it would be sent back over a
		// rate limit rather than over anything it did. The turn closes, and what could not be checked
		// here is checked again when the job comes round.
		if owed := d.verify(r, j); owed != nil && !isUnverifiable(owed) {
			// The dispatcher's own words for what is missing, because they are not always the same
			// thing: a review that approved and never merged did publish, and telling it otherwise
			// sends it looking for work it already did.
			if sendBack, err := json.Marshal(map[string]string{
				"decision": "block",
				"reason": "telar's dispatcher still wants this job: " + owed.Error() + ". That means " +
					"this turn did not finish what it was for. Look at what you were asked for, finish " +
					"it and publish it. If it is genuinely already done, say what you looked at and " +
					"stop again — you will not be sent back twice.",
			}); err == nil {
				// Before answering, not after: the moment Claude Code reads the block the agent goes
				// back to working, and the wait —which may have returned on the idle that fired this
				// hook— has to find the flag already set. `deciding` above holds it until then.
				d.mu.Lock()
				r.sentBack = true
				d.mu.Unlock()
				d.event(r, "stopped without leaving work behind: sent back for one more round")
				return Reply{Text: string(sendBack)}
			}
		}
	}
	d.turnEnded(r)
	return Reply{}
}

// deciding brackets the window in which a Stop is being answered, so a wait that ends inside it
// waits for the answer instead of racing it.
func (d *Daemon) deciding(r *Run, yes bool) {
	d.mu.Lock()
	r.deciding = yes
	d.mu.Unlock()
}

// turnEnded is telar hearing, from inside the agent's own session, what the app cannot always tell
// it: this turn is over. The wait is cut short with it, exactly as the Notification hook cuts one
// short — but this one ends the turn instead of abandoning it.
func (d *Daemon) turnEnded(r *Run) {
	d.mu.Lock()
	r.finished = true
	d.mu.Unlock()
	d.stopWaiting(r.ID)
}

func (d *Daemon) turnIsOver(r *Run) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return r.finished || r.deciding
}
