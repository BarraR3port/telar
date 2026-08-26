package main

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The fan-out of a turn: every agent the run's own agent spawned, and what each of them is doing.
//
// Three hooks describe the shape of it —the tool call, `SubagentStart`, `SubagentStop`— and between
// the start and the stop there is nothing at all. For a subagent that reads for ten minutes that
// silence IS the report: a run showed `4 subagents · running` and could not say one word about any
// of them. So the record is filled in from two sides: the hooks, and the transcript Claude Code
// writes as the subagent works, which is the only place its progress exists.

// The tool is `Agent`; it was called `Task` in builds before the rename, and both are still in the
// field.
func spawnsSubagent(tool string) bool { return tool == "Agent" || tool == "Task" }

// subagentAsked records a subagent the moment its tool call is seen — before it has started, with no
// id yet, which is exactly how a client reads it as queued. It is the only event that carries what
// the orchestrator asked for.
func (d *Daemon) subagentAsked(r *Run, ev HookEvent) {
	d.recording(r, func() {
		s := Subagent{Type: ev.ToolInput.SubagentType, Task: ev.ToolInput.Description,
			Model: ev.ToolInput.Model, Effort: r.Effort, Started: time.Now().UTC(),
			home: subagentHome(ev)}
		if s.Model == "" {
			s.Model, s.Inherited = r.Model, true
		}
		r.addSubagent(s)
	})
}

// subagentStarted is the first event that names the subagent, and it carries no model: it is paired
// with the tool call that asked for it. One that cannot be paired —telar started mid-turn, or the
// cap swallowed the tool call— is recorded on its own rather than dropped: a subagent telar cannot
// explain is still one the run is paying for.
func (d *Daemon) subagentStarted(r *Run, ev HookEvent) {
	d.recording(r, func() {
		if queued := r.queuedSubagent(ev.AgentType); queued != nil {
			queued.ID = ev.AgentID
			queued.home = subagentHome(ev)
			return
		}
		r.addSubagent(Subagent{ID: ev.AgentID, Type: ev.AgentType, Model: r.Model,
			Effort: r.Effort, Inherited: true, Started: time.Now().UTC(), home: subagentHome(ev)})
	})
}

// subagentStopped closes the record and corrects it: `tool_input.model` was an alias somebody typed,
// and the transcript is where the id of the model that actually answered is written. What it
// answered comes with the hook and nowhere else — the transcript's last line is a tool result as
// often as it is a conclusion.
func (d *Daemon) subagentStopped(r *Run, ev HookEvent) {
	// Read before the lock: it is a file on disk, and the run's own goroutine is waiting on the same
	// mutex to make progress.
	path := ev.AgentTranscript
	if path == "" {
		path = subagentFile(subagentHome(ev), ev.AgentID)
	}
	model := resolvedModel(path)
	d.recording(r, func() {
		s := r.subagent(ev.AgentID)
		if s == nil {
			if s = r.queuedSubagent(ev.AgentType); s != nil {
				s.ID = ev.AgentID
			}
		}
		if s == nil {
			r.addSubagent(Subagent{ID: ev.AgentID, Type: ev.AgentType, Model: r.Model,
				Effort: r.Effort, Inherited: true, Started: time.Now().UTC()})
			if s = r.subagent(ev.AgentID); s == nil {
				return
			}
		}
		if model != "" {
			s.Model = model
		}
		if s.home == "" {
			s.home = subagentHome(ev)
		}
		// The last chance to know where its work is written: this event carries the path outright,
		// and a subagent whose start telar could not place is followed from here for as long as the
		// tail lasts.
		if s.transcript == "" {
			s.transcript = path
		}
		if summary := phrase(ev.LastMessage, resultWidth); summary != "" {
			s.Result = summary
		}
		ended := time.Now().UTC()
		s.Ended = &ended
	})
}

// recording is how the hooks write a run: under the lock, because these are the only events that
// change a run from outside its own goroutine, and followed by a push, because a client that draws
// the fan-out cannot poll for it.
func (d *Daemon) recording(r *Run, write func()) {
	d.mu.Lock()
	write()
	noted := r.clone()
	d.mu.Unlock()
	d.publishRun(EventNote, noted)
}

// ─── following a subagent while it works ─────────────────────────────────────────────────────────

// Claude Code writes each subagent's conversation next to the session's own, under a directory
// named after the session: `<projects>/<slug>/<session>/subagents/agent-<agent_id>.jsonl`. Nothing
// in the payload gives that path directly, but every hook carries the two halves of it.
//
// `transcript_path` is documented on every event and is the one to trust. It is not in the payloads
// captured from 2.1.229 in `hook_test.go`, which is why the working directory answers for it: the
// same directory is what the path is built from in the first place.
func subagentHome(ev HookEvent) string {
	if ev.Session == "" {
		return ""
	}
	dir := projectHome(ev.Cwd)
	if ev.Transcript != "" {
		dir = filepath.Dir(ev.Transcript)
	}
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, ev.Session, "subagents")
}

// Where Claude Code keeps the transcripts of one directory's sessions: under its configuration
// directory, in a folder named after the directory itself with every character that is not a letter
// or a digit flattened to a dash — `/Users/x/.telar/wt` becomes `-Users-x--telar-wt`.
func projectHome(cwd string) string {
	if cwd == "" {
		return ""
	}
	root := os.Getenv("CLAUDE_CONFIG_DIR")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		root = filepath.Join(home, ".claude")
	}
	slug := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return '-'
	}, cwd)
	return filepath.Join(root, "projects", slug)
}

// The file is named after the agent id, and it is looked for rather than assumed: the id in the
// payload and the one in the filename have matched in every build so far, and a glob costs one
// directory read to survive the one where they do not. Two matches are no match — a guess about
// which subagent is being followed would put one subagent's work on another's row.
func subagentFile(home, id string) string {
	if home == "" || id == "" {
		return ""
	}
	direct := filepath.Join(home, "agent-"+id+".jsonl")
	if _, err := os.Stat(direct); err == nil {
		return direct
	}
	if found, err := filepath.Glob(filepath.Join(home, "*"+id+"*.jsonl")); err == nil && len(found) == 1 {
		return found[0]
	}
	return ""
}

// How often the transcripts are read. A subagent's work is a tool call every few seconds, and the
// cost of a pass with nothing to say is one `stat` per subagent.
const subagentPace = 2 * time.Second

// How long a subagent is still read after it has stopped. Claude Code writes the last of a
// subagent's work while the hook that announced its end is already being answered.
const subagentTail = 30 * time.Second

// followSubagents is the only reader of those transcripts. It runs for as long as the daemon does,
// because a run with no fan-out costs it nothing: `live` is normally empty of subagents entirely.
func (d *Daemon) followSubagents() {
	tick := time.NewTicker(subagentPace)
	defer tick.Stop()
	for {
		select {
		case <-d.stop:
			return
		case <-tick.C:
			d.readSubagents()
		}
	}
}

// One pass: take what has to be read under the lock, read the files without it, and write back what
// the files said. The index is the identity — subagents are only ever appended to a run — and it is
// checked against the length again on the way back in, because the run may have ended meanwhile.
//
// A subagent that has stopped is read for a while longer: its last tool calls land in the file
// after the hook fires, and a row that stops one call short of the truth is how a fan-out gets
// under-reported. After that it is left alone — a turn that spawned fifty of them would otherwise
// cost a stat each, every two seconds, for the rest of the run.
func (d *Daemon) readSubagents() {
	type target struct {
		run   string
		index int
		s     Subagent
	}
	d.mu.Lock()
	var targets []target
	for id, r := range d.live {
		for i := range r.Subagents {
			s := r.Subagents[i]
			if s.ID == "" || (s.Ended != nil && time.Since(*s.Ended) > subagentTail) {
				continue
			}
			targets = append(targets, target{run: id, index: i, s: s})
		}
	}
	d.mu.Unlock()

	changed := map[string]bool{}
	for _, t := range targets {
		path := t.s.transcript
		if path == "" {
			if path = subagentFile(t.s.home, t.s.ID); path == "" {
				continue
			}
		}
		p, fresh := readTranscript(path, t.s.read)
		if !fresh && path == t.s.transcript {
			continue
		}
		d.mu.Lock()
		if r, live := d.live[t.run]; live && t.index < len(r.Subagents) {
			s := &r.Subagents[t.index]
			s.transcript = path
			if fresh {
				s.read = p
				s.Turns, s.Tools, s.Tokens = p.turns, p.tools, p.spent()
				if p.activity != "" {
					s.Activity = p.activity
				}
				// The model that actually answered, known here as soon as the first reply lands
				// instead of only at the stop. `Inherited` is untouched: it says nobody chose this
				// model, which stays true however precisely it is now named.
				if p.model != "" {
					s.Model = p.model
				}
				changed[t.run] = true
			}
		}
		d.mu.Unlock()
	}
	for id := range changed {
		d.mu.Lock()
		r, live := d.live[id]
		var noted Run
		if live {
			noted = r.clone()
		}
		d.mu.Unlock()
		if live {
			d.publishRun(EventNote, noted)
		}
	}
}

// Everything one subagent's transcript has said so far: the totals a row shows, and the bookkeeping
// that lets the next pass carry on from where this one stopped instead of reading the file again.
//
// Claude Code writes ONE content block per line and repeats the message id across them, so a single
// answer —think, then say, then call two tools— is five lines. The id is what turns those back into
// one turn. `output_tokens` grows across those same lines and the last is the whole message's, which
// is why the message being written is held apart in `pending` until its id changes.
type progress struct {
	offset  int64
	message string
	pending int

	turns    int
	tools    int
	tokens   int
	activity string
	model    string
}

// What the subagent has spent, the message being written included: a row that only counts finished
// messages sits still through the longest ones, which are the expensive ones.
func (p progress) spent() int { return p.tokens + p.pending }

const (
	activityWidth = 52
	resultWidth   = 160
)

// readTranscript reads the part of a subagent's transcript that has not been read yet, and answers
// with the totals for the whole of it. It is a pure function of a file and where the last read
// stopped, so that it can be tested against a real transcript, and it is the only thing in telar
// that parses Claude Code's own format.
//
// Whole lines only: the file is being appended to while it is read, and half a line of JSON is not
// an error, it is a line that has not finished being written. The offset stops before it, and the
// rest arrives on the next pass.
//
// A file that cannot be read is not an error either — it is Claude Code's, not telar's, and the
// caller keeps what it already knew rather than blanking a row over a missing file.
func readTranscript(path string, from progress) (progress, bool) {
	f, err := os.Open(path)
	if err != nil {
		return from, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return from, false
	}
	p := from
	// Shorter than what has already been read: this is not the same file any more. Everything that
	// was counted came from a file that is gone, so it is read again from the top.
	if info.Size() < from.offset {
		p = progress{}
	}
	if info.Size() <= p.offset {
		return from, false
	}
	if _, err := f.Seek(p.offset, io.SeekStart); err != nil {
		return from, false
	}

	// Line by line, and not ReadFile: one line of a transcript is a whole tool result, and a turn's
	// worth of them is megabytes.
	reader := bufio.NewReader(f)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			break
		}
		p.offset += int64(len(line))
		p.readLine(line)
	}
	// The offset only moves on a whole line, so a pass that arrived mid-line has nothing to say and
	// says so: pushing the same numbers at every client every two seconds is not news.
	if p.offset == from.offset {
		return from, false
	}
	return p, true
}

// One line of the transcript. Only the assistant's own are read: a `user` line is a tool result
// coming back, and an `attachment` is Claude Code's own bookkeeping.
func (p *progress) readLine(line string) {
	var kind struct {
		Type string `json:"type"`
	}
	if json.Unmarshal([]byte(line), &kind) != nil || kind.Type != "assistant" {
		return
	}
	var entry struct {
		Message struct {
			ID      string `json:"id"`
			Model   string `json:"model"`
			Content []struct {
				Type  string          `json:"type"`
				Text  string          `json:"text"`
				Name  string          `json:"name"`
				Input json.RawMessage `json:"input"`
			} `json:"content"`
			Usage struct {
				Output int `json:"output_tokens"`
			} `json:"usage"`
		} `json:"message"`
	}
	if json.Unmarshal([]byte(line), &entry) != nil {
		return
	}
	m := entry.Message
	if m.ID != p.message {
		p.tokens += p.pending
		p.pending = 0
		p.message = m.ID
		p.turns++
	}
	// The largest, not the last: the count grows as the message is written, and one line of it
	// arriving out of order would otherwise undo what the message already cost.
	if m.Usage.Output > p.pending {
		p.pending = m.Usage.Output
	}
	if m.Model != "" {
		p.model = m.Model
	}
	for _, block := range m.Content {
		switch block.Type {
		case "tool_use":
			p.tools++
			if said := toolActivity(block.Name, block.Input); said != "" {
				p.activity = said
			}
		case "text":
			if said := phrase(block.Text, activityWidth); said != "" {
				p.activity = said
			}
		}
	}
}

// What a tool call says it is doing, in the words of the call itself: `Read board.swift`,
// `Bash go test ./…`. The argument is picked by name rather than by tool so that a tool telar has
// never heard of still says something, and the input is decoded on its own so that an argument of
// an unexpected shape costs its line and not the whole record.
func toolActivity(name string, input json.RawMessage) string {
	if name == "" {
		return ""
	}
	var args struct {
		FilePath    string `json:"file_path"`
		Description string `json:"description"`
		Command     string `json:"command"`
		Pattern     string `json:"pattern"`
		Query       string `json:"query"`
		Prompt      string `json:"prompt"`
		URL         string `json:"url"`
		Path        string `json:"path"`
		Skill       string `json:"skill"`
	}
	_ = json.Unmarshal(input, &args)
	target := args.Description
	if args.FilePath != "" {
		target = filepath.Base(args.FilePath)
	}
	for _, candidate := range []string{target, args.Command, args.Pattern, args.Query,
		args.Skill, args.URL, args.Path, args.Prompt} {
		if said := phrase(candidate, activityWidth-len(name)-1); said != "" {
			return name + " " + said
		}
	}
	return name
}

// The first line of somebody else's text, short enough for a row. A subagent's reasoning runs to
// paragraphs and its final answer to pages; what fits is the first sentence of it, and the whole of
// it is in its own transcript for anybody who wants it.
func phrase(text string, width int) string {
	return clip(strings.TrimSpace(firstLine(strings.TrimSpace(text))), width)
}

// resolvedModel reads the model that answered out of a subagent's own transcript: the last
// `assistant` line, which is where Claude Code writes it. Nothing in the hook payload says it, and
// what the tool call asked for was an alias.
//
// A transcript that cannot be read is not an error — the file is Claude Code's, not telar's, and the
// caller keeps whatever model was already known rather than blanking a record over a missing file.
func resolvedModel(path string) string {
	if path == "" {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	// Line by line, and not ReadFile: a long turn's transcript is megabytes of tool output, and one
	// line of it can be larger than a bufio.Scanner will hand back.
	var model string
	reader := bufio.NewReader(f)
	for {
		line, err := reader.ReadString('\n')
		var entry struct {
			Type    string `json:"type"`
			Message struct {
				Model string `json:"model"`
			} `json:"message"`
		}
		if json.Unmarshal([]byte(line), &entry) == nil &&
			entry.Type == "assistant" && entry.Message.Model != "" {
			model = entry.Message.Model
		}
		if err != nil {
			return model
		}
	}
}
