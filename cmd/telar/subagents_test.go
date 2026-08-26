package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// Claude Code's own format, as it is on disk. Two things in it are not obvious and both were
// measured on real transcripts: ONE content block per line, and the same message id repeated across
// the lines of a single answer — thinking, then text, then the tools it called — with
// `output_tokens` growing until the last of them carries the whole message's.
//
// So this is two answers and three tool calls, and it cost 233 + 18 tokens, not 1 + 3 + 233 + 18.
const liveTranscript = `{"type":"user","message":{"role":"user","content":"read the exporter"}}
{"type":"assistant","message":{"id":"msg_1","model":"claude-haiku-4-5-20251001","content":[{"type":"text","text":"I'll start with the tests.\nThen the exporter itself."}],"usage":{"output_tokens":1}}}
{"type":"assistant","message":{"id":"msg_1","model":"claude-haiku-4-5-20251001","content":[{"type":"tool_use","name":"Read","input":{"file_path":"/repo/cmd/telar/export.go"}}],"usage":{"output_tokens":3}}}
{"type":"assistant","message":{"id":"msg_1","model":"claude-haiku-4-5-20251001","content":[{"type":"tool_use","name":"Grep","input":{"pattern":"func Export"}}],"usage":{"output_tokens":233}}}
{"type":"attachment","attachment":{"type":"file"}}
{"type":"assistant","message":{"id":"msg_2","model":"claude-haiku-4-5-20251001","content":[{"type":"tool_use","name":"Bash","input":{"command":"go test ./...","description":"Run the suite"}}],"usage":{"output_tokens":18}}}
`

// The pass that follows a subagent while it works. Everything a row shows about one —what it is
// doing, how many tools it has spent, what it is costing— comes from here, and none of it is in any
// hook: between `SubagentStart` and `SubagentStop` Claude Code says nothing at all.
func TestReadingASubagentsTranscript(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent-abd492075bdc33230.jsonl")
	write(t, path, liveTranscript)

	p, fresh := readTranscript(path, progress{})
	if !fresh {
		t.Fatal("a transcript with six lines in it read as nothing new")
	}
	if p.turns != 2 {
		t.Errorf("turns = %d, want 2: four of those lines are one answer", p.turns)
	}
	if p.tools != 3 {
		t.Errorf("tools = %d, want 3: every tool_use block, on whichever line it landed", p.tools)
	}
	if p.spent() != 251 {
		t.Errorf("spent = %d, want 251: the largest count per message, never their sum", p.spent())
	}
	if p.model != "claude-haiku-4-5-20251001" {
		t.Errorf("model = %q, want the one that actually answered", p.model)
	}
	if p.activity != "Bash Run the suite" {
		t.Errorf("activity = %q, want the last tool call in the words of the call", p.activity)
	}
	if p.offset != int64(len(liveTranscript)) {
		t.Errorf("offset = %d, want the whole file (%d)", p.offset, len(liveTranscript))
	}

	// Nothing has been appended: the pass costs a stat and says so, rather than pushing the same
	// numbers at every client every two seconds.
	if _, fresh := readTranscript(path, p); fresh {
		t.Error("a transcript nothing was appended to read as fresh")
	}

	// A file being appended to ends mid-line as often as not. Half a line of JSON is not an error,
	// it is a line that has not finished being written: it is left where it is and read when the
	// rest of it arrives.
	half := `{"type":"assistant","message":{"id":"msg_3","content":[{"type":"tool_us`
	rest := `e","name":"Edit","input":{"file_path":"/repo/app/Telar/UI/BoardView.swift"}}],"usage":{"output_tokens":7}}}` + "\n"
	appendTo(t, path, half)
	if _, fresh := readTranscript(path, p); fresh {
		t.Error("half a line of JSON was read as a turn")
	}
	appendTo(t, path, rest)
	after, fresh := readTranscript(path, p)
	if !fresh || after.turns != 3 || after.tools != 4 {
		t.Fatalf("the completed line read as %+v, want a third turn and a fourth tool", after)
	}
	if after.activity != "Edit BoardView.swift" {
		t.Errorf("activity = %q, want the file's name and not its path", after.activity)
	}
	if after.spent() != 258 {
		t.Errorf("spent = %d, want 258: the finished answers plus the one being written", after.spent())
	}
}

// A transcript that is not there is Claude Code's business, not telar's: the caller keeps what it
// knew rather than blanking a row over a missing file. One that is SHORTER than what has been read
// is not the same file any more, and is counted again from the top.
func TestATranscriptThatCannotBeReadChangesNothing(t *testing.T) {
	dir := t.TempDir()
	known := progress{turns: 4, tools: 9, tokens: 300, offset: 1200}
	if got, fresh := readTranscript(filepath.Join(dir, "gone.jsonl"), known); fresh || got != known {
		t.Errorf("a missing transcript answered %+v, %v — want what was already known", got, fresh)
	}

	path := filepath.Join(dir, "agent-1.jsonl")
	write(t, path, liveTranscript)
	p, fresh := readTranscript(path, progress{offset: int64(len(liveTranscript)) + 9000, turns: 40})
	if !fresh || p.turns != 2 || p.offset != int64(len(liveTranscript)) {
		t.Errorf("a replaced transcript read as %+v, want the whole file counted again", p)
	}
}

// Nothing in the payload gives the path of a subagent's transcript. Both halves of it are in every
// hook, and the file is looked for rather than assumed — an id that does not name a file is a
// subagent telar follows in silence, never one it follows onto somebody else's row.
func TestFindingASubagentsTranscript(t *testing.T) {
	dir := t.TempDir()
	session := "8a650910-2b8d-4c1e-9a11-2f0d4c8e77aa"
	home := filepath.Join(dir, session, "subagents")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	ev := HookEvent{Session: session, Transcript: filepath.Join(dir, session+".jsonl"),
		AgentID: "abd492075bdc33230"}
	if got := subagentHome(ev); got != home {
		t.Fatalf("subagentHome = %q, want %q", got, home)
	}

	if got := subagentFile(home, ev.AgentID); got != "" {
		t.Errorf("an id with no file behind it answered %q, want nothing", got)
	}
	want := filepath.Join(home, "agent-abd492075bdc33230.jsonl")
	write(t, want, liveTranscript)
	if got := subagentFile(home, ev.AgentID); got != want {
		t.Errorf("subagentFile = %q, want %q", got, want)
	}

	// The payloads captured from Claude Code 2.1.229 in `hook_test.go` carry no `transcript_path`,
	// documented or not. The working directory answers for it: the path is built out of that same
	// directory, with everything that is not a letter or a digit flattened to a dash.
	config := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	fallback := subagentHome(HookEvent{Session: session, Cwd: "/Users/x/.telar/wt"})
	if want := filepath.Join(config, "projects", "-Users-x--telar-wt", session, "subagents"); fallback != want {
		t.Errorf("subagentHome fell back to %q, want %q", fallback, want)
	}

	// A hook with neither —no session at all— leaves the subagent unfollowed, and that is a row with
	// no progress on it, never a wrong one.
	if got := subagentHome(HookEvent{Cwd: "/Users/x/repo"}); got != "" {
		t.Errorf("a hook with no session answered %q", got)
	}
}

// The whole loop, from the hooks that announce a subagent to the row a client draws: the two events
// place its transcript, the pass reads it, and what comes back is what the panel shows. The payloads
// are the ones captured from Claude Code in `hook_test.go` — no `transcript_path` among them, which
// is the case this has to survive.
func TestARunningSubagentReportsItsProgress(t *testing.T) {
	wt := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	live := &Run{ID: "issue-42", Role: "auto-implement", Worktree: wt,
		Model: "claude-opus-5", Effort: "high"}
	d := on(&Config{}, &Daemon{dir: t.TempDir(), live: map[string]*Run{live.ID: live}})

	fire(t, d, fmt.Sprintf(preToolUseJSON, wt))
	fire(t, d, fmt.Sprintf(subagentStartJSON, wt))

	// A pass before Claude Code has written anything: a subagent nothing can be read about keeps the
	// row it already had.
	d.readSubagents()
	if got := live.Subagents[0]; got.Turns != 0 || got.Activity != "" {
		t.Errorf("a subagent with no transcript yet reported %+v", got)
	}

	home := filepath.Join(projectHome(wt), "8a650910", "subagents")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(home, "agent-abd492075bdc33230.jsonl"), liveTranscript)

	d.readSubagents()
	got := live.Subagents[0]
	if got.Turns != 2 || got.Tools != 3 || got.Tokens != 251 {
		t.Errorf("progress = %d turns, %d tools, %d tokens; want 2, 3, 251",
			got.Turns, got.Tools, got.Tokens)
	}
	if got.Activity != "Bash Run the suite" {
		t.Errorf("activity = %q, want what its last tool call says it is doing", got.Activity)
	}
	// The alias the tool call was written with, replaced by the model that answered — while it is
	// still running, and without waiting for the stop.
	if got.Model != "claude-haiku-4-5-20251001" {
		t.Errorf("model = %q, want the one resolved from the transcript", got.Model)
	}
	if got.State() != "running" {
		t.Errorf("state = %q, want running: nothing here ends a subagent", got.State())
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func appendTo(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
}
