package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func hooked(t *testing.T, live *Run, ev HookEvent) (*Daemon, Reply) {
	t.Helper()
	d := on(&Config{}, &Daemon{dir: t.TempDir(), live: map[string]*Run{}})
	if live != nil {
		d.live[live.ID] = live
	}
	payload, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	return d, d.hook([]string{string(payload)})
}

// The hook is installed repo-wide: it fires in the human's sessions too, and in worktrees this
// daemon has no run on. Answering any of those would report a phase onto somebody else's run — or
// send a human's own session back to work.
func TestAForeignSessionIsIgnored(t *testing.T) {
	live := &Run{ID: "r", Role: "auto-implement", Worktree: t.TempDir(), Phase: "working"}
	_, reply := hooked(t, live, HookEvent{Name: "Stop", Cwd: t.TempDir()})
	if reply.Text != "" {
		t.Errorf("answered a session in a worktree with no live run: %q", reply.Text)
	}
	if live.Phase != "working" {
		t.Errorf("moved an unrelated run to %q", live.Phase)
	}
}

// The incident this file exists for. issue-217 pushed its branch, opened PR #235 and commented on
// the issue; its Stop hook verified all of that at 02:14:57. Sixty seconds later Claude Code sent
// the `idle_prompt` every finished session sends, telar read it as "the agent is asking you
// something", marked the run failed and let go of it — with the agent still in its tab. The app went
// on calling that session `working`, so the branch was never dispatched onto again: the PR sat
// green, unreviewed and unmerged, and the whole loop stopped once the other slot filled.
func TestAFinishedTurnIsNotMistakenForAQuestion(t *testing.T) {
	wt := t.TempDir()
	live := &Run{ID: "issue-217", Role: "auto-implement", Branch: "claude/issue-217",
		Worktree: wt, Phase: "working"}
	// This role does go through the verification, and the verification asks GitHub — it drops the
	// cached read on purpose. A repo name `gh` rejects on sight keeps the question local: a world
	// that could not be read is one the dispatcher wants nothing over, which is the same answer
	// published work gives it.
	d := on(&Config{Repo: "not a repo", Roles: []Role{{Name: "auto-implement"}}}, &Daemon{dir: t.TempDir(), live: map[string]*Run{live.ID: live}})
	stop, _ := json.Marshal(HookEvent{Name: "Stop", Cwd: wt})
	d.hook([]string{string(stop)})
	if !live.finished {
		t.Fatal("a Stop did not end the turn: the wait can only end on an app that may never say idle")
	}

	live.Phase = "working"
	payload, _ := json.Marshal(HookEvent{Name: "Notification", Notification: "idle_prompt", Cwd: wt})
	d.hook([]string{string(payload)})
	if live.Phase != "working" {
		t.Errorf("phase = %q: the notification a finished session sends was read as a question", live.Phase)
	}
}

// The verification asks GitHub and takes seconds. The wait for the agent returns on the very idle
// that fired the hook, so it must not read `sentBack` until the hook has finished deciding — twice
// in one evening cto-236 was sent back and written off in the same second, leaving an agent working
// with nobody listening and a branch nothing could be dispatched onto.
func TestAStopBeingAnsweredHoldsTheTurnOpen(t *testing.T) {
	d := on(&Config{}, &Daemon{dir: t.TempDir(), live: map[string]*Run{}})
	r := &Run{ID: "cto-236"}
	d.deciding(r, true)

	settled := make(chan struct{})
	go func() { d.settle(r); close(settled) }()
	select {
	case <-settled:
		t.Fatal("the wait read the turn as over while the Stop hook was still deciding")
	case <-time.After(50 * time.Millisecond):
	}
	d.deciding(r, false)
	select {
	case <-settled:
	case <-time.After(2 * time.Second):
		t.Fatal("the wait never resumed after the hook had answered")
	}
}

func TestWaitingOnAHumanIsVisibleOnTheBoard(t *testing.T) {
	wt := t.TempDir()
	live := &Run{ID: "r", Role: "auto-implement", Worktree: wt, Phase: "working"}
	hooked(t, live, HookEvent{Name: "Notification", Notification: "idle_prompt", Cwd: wt})
	if live.Phase != "waiting on you" {
		t.Errorf("phase = %q, want the run marked as parked on a human", live.Phase)
	}

	live.Phase = "working"
	hooked(t, live, HookEvent{Name: "Notification", Notification: "auth_success", Cwd: wt})
	if live.Phase != "working" {
		t.Errorf("a notification that wants nothing from a human moved the run to %q", live.Phase)
	}
}

// telar stops a session it did not ask about only when all three are true: it launched it, that run
// ended badly, and nothing is using it now. Getting this wrong reaches into a human's own tab.
func TestOnlyATurnTelarLostIsStoppedByItself(t *testing.T) {
	state, err := LoadState(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d := on(&Config{UI: "sc"}, &Daemon{state: state, dir: t.TempDir(),
		live: map[string]*Run{"cto-236": {ID: "cto-236"}}})
	state.Record(Run{ID: "issue-217", Error: "the agent stopped to ask you something"})
	state.Record(Run{ID: "issue-221"})
	state.Record(Run{ID: "cto-236", Error: "finished without leaving any work"})

	if !d.lostTurn("issue-217") {
		t.Error("a run telar let go of, whose agent finished on its own, is exactly the one to stop")
	}
	if d.lostTurn("issue-221") {
		t.Error("a run that ended well would be stopped: it closed its own tab already")
	}
	if d.lostTurn("cto-236") {
		t.Error("a live run would be stopped mid-turn")
	}
	// A session telar never launched — a human's own tab in one of our worktrees — has no run id.
	if d.lostTurn("") || d.lostTurn("my own tab") {
		t.Error("telar would reach into a session it knows nothing about")
	}
}

// Blocking a Stop that was itself the product of a block is how the turn never ends.
func TestARunIsNotSentBackTwice(t *testing.T) {
	wt := t.TempDir()
	live := &Run{ID: "r", Role: "auto-implement", Worktree: wt}
	_, reply := hooked(t, live, HookEvent{Name: "Stop", Cwd: wt, StopActive: true})
	if reply.Text != "" {
		t.Errorf("blocked a turn that had already been sent back once: %q", reply.Text)
	}
}

// The three payloads below are Claude Code 2.1.229's own, captured from a real fan-out and trimmed
// of nothing that matters: the tool call, the start, and the stop of one `Explore` subagent asked
// for as "haiku" and answered by claude-haiku-4-5-20251001. Nothing in them shares an id, which is
// the whole reason the pairing exists.
const (
	preToolUseJSON = `{"session_id":"8a650910","cwd":"%s","permission_mode":"default",` +
		`"hook_event_name":"PreToolUse","tool_name":"Agent","tool_input":{` +
		`"description":"Read nota.txt contents",` +
		`"prompt":"Lee el archivo nota.txt","subagent_type":"Explore","model":"haiku",` +
		`"run_in_background":false},"tool_use_id":"toolu_01Lqz6HUNFqDKSwHme5pvmEh"}`
	subagentStartJSON = `{"session_id":"8a650910","cwd":"%s","agent_id":"abd492075bdc33230",` +
		`"agent_type":"Explore","hook_event_name":"SubagentStart"}`
	subagentStopJSON = `{"session_id":"8a650910","cwd":"%s","permission_mode":"default",` +
		`"agent_id":"abd492075bdc33230","agent_type":"Explore","hook_event_name":"SubagentStop",` +
		`"stop_hook_active":false,"agent_transcript_path":"%s","background_tasks":[],"session_crons":[]}`
)

// One assistant line per model, in the order Claude Code writes them: the LAST one is the answer.
const subagentTranscript = `{"type":"user","message":{"role":"user","content":"hola"}}
{"type":"attachment","attachment":{"type":"file"}}
{"type":"assistant","message":{"model":"claude-haiku-4-5-20251001","role":"assistant"}}
not json at all
{"type":"assistant","message":{"model":"claude-haiku-4-5-20251001","role":"assistant"}}
`

func fire(t *testing.T, d *Daemon, payload string) {
	t.Helper()
	var ev HookEvent
	if err := json.Unmarshal([]byte(payload), &ev); err != nil {
		t.Fatalf("the captured payload no longer decodes into HookEvent: %v", err)
	}
	again, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	d.hook([]string{string(again)})
}

// The whole of a subagent's life, from the three hooks that describe it. What the app can be asked
// is "one agent is working": a turn that fanned out onto four opus subagents looked exactly like one
// that did the work itself, and the difference is most of the bill.
func TestASubagentIsRecordedFromItsThreeHooks(t *testing.T) {
	wt := t.TempDir()
	transcript := filepath.Join(wt, "agent-abd492075bdc33230.jsonl")
	if err := os.WriteFile(transcript, []byte(subagentTranscript), 0o644); err != nil {
		t.Fatal(err)
	}
	live := &Run{ID: "issue-42", Role: "auto-implement", Worktree: wt,
		Model: "claude-opus-5", Effort: "high"}
	d := on(&Config{}, &Daemon{dir: t.TempDir(), live: map[string]*Run{live.ID: live}})

	fire(t, d, fmt.Sprintf(preToolUseJSON, wt))
	if len(live.Subagents) != 1 {
		t.Fatalf("the tool call recorded %d subagents, want 1 queued", len(live.Subagents))
	}
	queued := live.Subagents[0]
	if queued.State() != "queued" {
		t.Errorf("state = %q before the subagent started, want queued", queued.State())
	}
	if queued.Type != "Explore" || queued.Task != "Read nota.txt contents" {
		t.Errorf("the tool call was read as %+v", queued)
	}
	// The alias as it was asked for, and the run's effort: the Agent tool takes none of its own.
	if queued.Model != "haiku" || queued.Effort != "high" || queued.Inherited {
		t.Errorf("model/effort = %q/%q inherited=%v, want the alias as asked and the run's effort",
			queued.Model, queued.Effort, queued.Inherited)
	}

	fire(t, d, fmt.Sprintf(subagentStartJSON, wt))
	if len(live.Subagents) != 1 {
		t.Fatalf("the start was recorded as a second subagent: %+v", live.Subagents)
	}
	if got := live.Subagents[0]; got.ID != "abd492075bdc33230" || got.State() != "running" {
		t.Errorf("after the start: id=%q state=%q, want the tool call claimed and running",
			got.ID, got.State())
	}

	fire(t, d, fmt.Sprintf(subagentStopJSON, wt, transcript))
	done := live.Subagents[0]
	if done.State() != "done" {
		t.Errorf("state = %q after the stop, want done", done.State())
	}
	// The alias is what somebody typed; this is what actually answered, and it is the only place it
	// is written down.
	if done.Model != "claude-haiku-4-5-20251001" {
		t.Errorf("model = %q, want the one resolved from the transcript", done.Model)
	}
}

// PreToolUse fires for every tool in every session on this machine. Everything that is not the tool
// that spawns a subagent is dropped before it can touch a run.
func TestOnlyTheAgentToolIsRecorded(t *testing.T) {
	wt := t.TempDir()
	live := &Run{ID: "issue-42", Worktree: wt, Model: "claude-opus-5", Effort: "high"}
	d := on(&Config{}, &Daemon{dir: t.TempDir(), live: map[string]*Run{live.ID: live}})
	for _, tool := range []string{"Read", "Bash", "Edit"} {
		payload, _ := json.Marshal(HookEvent{Name: "PreToolUse", Cwd: wt, ToolName: tool})
		d.hook([]string{string(payload)})
	}
	if len(live.Subagents) != 0 {
		t.Fatalf("an ordinary tool call was recorded as a subagent: %+v", live.Subagents)
	}
	// `Task` is what the tool was called before the rename, and both are in the field.
	payload, _ := json.Marshal(HookEvent{Name: "PreToolUse", Cwd: wt, ToolName: "Task",
		ToolInput: ToolInput{SubagentType: "Explore"}})
	d.hook([]string{string(payload)})
	if len(live.Subagents) != 1 {
		t.Fatalf("the older name for the same tool was dropped: %+v", live.Subagents)
	}
}

// Nothing pairs a tool call with a start, so they are matched FIFO per type — and a start that
// cannot be paired is recorded anyway: a subagent telar cannot explain is still one the run pays
// for, and its model is the run's, which is exactly what `inherited` is for.
func TestSubagentsArePairedFIFOPerType(t *testing.T) {
	wt := t.TempDir()
	live := &Run{ID: "issue-42", Worktree: wt, Model: "claude-opus-5", Effort: "medium"}
	d := on(&Config{}, &Daemon{dir: t.TempDir(), live: map[string]*Run{live.ID: live}})
	ask := func(kind, task, model string) {
		payload, _ := json.Marshal(HookEvent{Name: "PreToolUse", Cwd: wt, ToolName: "Agent",
			ToolInput: ToolInput{SubagentType: kind, Description: task, Model: model}})
		d.hook([]string{string(payload)})
	}
	start := func(kind, id string) {
		payload, _ := json.Marshal(HookEvent{Name: "SubagentStart", Cwd: wt, AgentType: kind, AgentID: id})
		d.hook([]string{string(payload)})
	}
	ask("Explore", "first", "haiku")
	ask("Plan", "the plan", "opus")
	ask("Explore", "second", "")
	start("Explore", "a1")
	start("Plan", "p1")
	start("Explore", "a2")
	start("Explore", "a3")

	if len(live.Subagents) != 4 {
		t.Fatalf("want three paired subagents and one that could not be, got %d", len(live.Subagents))
	}
	for i, want := range []struct {
		id, kind, task, model string
		inherited             bool
	}{
		{"a1", "Explore", "first", "haiku", false},
		{"p1", "Plan", "the plan", "opus", false},
		{"a2", "Explore", "second", "claude-opus-5", true},
		{"a3", "Explore", "", "claude-opus-5", true},
	} {
		got := live.Subagents[i]
		if got.ID != want.id || got.Type != want.kind || got.Task != want.task ||
			got.Model != want.model || got.Inherited != want.inherited {
			t.Errorf("subagent %d = %+v, want %+v", i, got, want)
		}
	}
}

// A transcript telar cannot read is not an error: the file is Claude Code's, and blanking the model
// over a missing one would replace something true with nothing.
func TestAnUnreadableTranscriptKeepsWhatWasKnown(t *testing.T) {
	wt := t.TempDir()
	live := &Run{ID: "issue-42", Worktree: wt, Model: "claude-opus-5", Effort: "high"}
	d := on(&Config{}, &Daemon{dir: t.TempDir(), live: map[string]*Run{live.ID: live}})
	fire(t, d, fmt.Sprintf(preToolUseJSON, wt))
	fire(t, d, fmt.Sprintf(subagentStartJSON, wt))
	fire(t, d, fmt.Sprintf(subagentStopJSON, wt, filepath.Join(wt, "nothing-here.jsonl")))

	got := live.Subagents[0]
	if got.Model != "haiku" {
		t.Errorf("model = %q, want the alias the tool call asked for", got.Model)
	}
	if got.State() != "done" {
		t.Errorf("state = %q: the subagent stopped whether or not its transcript was there", got.State())
	}
}

// The hooks fire in every session on this machine, telar's or not. A worktree no live run owns is
// the human's own tab, and recording a subagent onto somebody else's run is the same mistake as
// answering their Stop.
func TestSubagentHooksIgnoreAForeignSession(t *testing.T) {
	live := &Run{ID: "issue-42", Worktree: t.TempDir(), Model: "claude-opus-5"}
	elsewhere := t.TempDir()
	d, _ := hooked(t, live, HookEvent{Name: "PreToolUse", Cwd: elsewhere, ToolName: "Agent",
		ToolInput: ToolInput{SubagentType: "Explore"}})
	payload, _ := json.Marshal(HookEvent{Name: "SubagentStart", Cwd: elsewhere,
		AgentType: "Explore", AgentID: "a1"})
	d.hook([]string{string(payload)})
	if len(live.Subagents) != 0 {
		t.Errorf("recorded a subagent from a session in another worktree: %+v", live.Subagents)
	}
}

// Their cadence mark takes them out of the queue whether or not they published, so asking the
// dispatcher about them answers "no longer wanted" for a turn that did nothing — and `ci` is not
// an agent at all. Neither reaches the verification, which is what makes this test never touch
// the network.
func TestRolesTheVerificationDoesNotCoverAreLeftAlone(t *testing.T) {
	wt := t.TempDir()
	for _, role := range []string{"project-manager", "ci"} {
		live := &Run{ID: "r", Role: role, Worktree: wt}
		d := on(&Config{Roles: []Role{{Name: "project-manager", Cadence: "daily"}}}, &Daemon{dir: t.TempDir(), live: map[string]*Run{"r": live}})
		payload, _ := json.Marshal(HookEvent{Name: "Stop", Cwd: wt})
		if reply := d.hook([]string{string(payload)}); reply.Text != "" {
			t.Errorf("%s: verified a role the verification does not cover: %q", role, reply.Text)
		}
	}
}
