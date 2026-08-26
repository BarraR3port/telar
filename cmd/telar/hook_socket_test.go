package main

import (
	"encoding/json"
	"net"
	"path/filepath"
	"testing"
)

// The whole path a hook takes, over a real socket: `telar hook` marshals the event into Args, the
// daemon unmarshals it, finds the run by worktree and answers. Everything in between is where a
// silent no-op would hide — the client ignores an unknown-command error by design, so a missing
// case in answer() looks exactly like "not my session".
func TestAHookReachesItsRunOverTheSocket(t *testing.T) {
	dir := t.TempDir()
	wt := t.TempDir()
	live := &Run{ID: "r", Role: "auto-implement", Worktree: wt, Phase: "working"}
	d := on(&Config{}, &Daemon{dir: dir, live: map[string]*Run{"r": live}})

	l, err := net.Listen("unix", filepath.Join(dir, "sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go d.listen(l)

	ev, err := json.Marshal(HookEvent{Name: "Notification", Notification: "permission_prompt", Cwd: wt})
	if err != nil {
		t.Fatal(err)
	}
	reply, err := Ask(dir, Request{Cmd: "hook", Args: []string{string(ev)}})
	if err != nil {
		t.Fatalf("the daemon did not answer a hook: %v", err)
	}
	if reply.Error != "" {
		t.Fatalf("the daemon rejected the hook command: %s", reply.Error)
	}
	if live.Phase != "waiting on you" {
		t.Errorf("phase = %q: the event crossed the socket but never reached the run", live.Phase)
	}
}
