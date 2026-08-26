package main

import (
	"slices"
	"testing"
)

// telar is normally started from a terminal INSIDE the app, and it inherits that terminal's id.
// The app authorises layout commands by it, and that terminal belongs to one workspace — so every
// tab telar tried to close in a task worktree came back "invoking terminal identity was not found
// in the workspace". Measured on a real loop: one tab closed in thirty-five runs, and every other
// run left a session the app went on calling `working`, holding its branch and a slot for hours.
func TestScIsCalledFromOutsideTheApp(t *testing.T) {
	env := outsideTheApp([]string{
		"PATH=/usr/bin",
		"SUPERCONDUCTOR_TERMINAL_ID=c2edf04f-509a-46e0-aae4-93abead97f3c",
		"SUPERCONDUCTOR_WORKSPACE_NAME=main",
		"HOME=/Users/somebody",
	})
	if slices.ContainsFunc(env, func(kv string) bool {
		return len(kv) > 27 && kv[:27] == "SUPERCONDUCTOR_TERMINAL_ID="
	}) {
		t.Fatal("sc is still invoked as the terminal that started telar: every layout call it makes " +
			"against a task worktree is refused")
	}
	// Everything else has to survive: `sc` is found through PATH, and the app's own runtime paths
	// come through the environment too.
	for _, want := range []string{"PATH=/usr/bin", "SUPERCONDUCTOR_WORKSPACE_NAME=main", "HOME=/Users/somebody"} {
		if !slices.Contains(env, want) {
			t.Errorf("dropped %q along with the identity", want)
		}
	}
}

// Every case here is a row `sc workspace list` really answered. `review` is the one that cost:
// telar read it as an agent it had not started, and claude/issue-223 held one of two slots — and
// blocked its own next round — for half an hour after telar had closed that very session.
func TestOnlyALiveSessionHoldsAWorktree(t *testing.T) {
	for _, c := range []struct {
		name     string
		item     Item
		wantHeld bool
	}{
		{"a turn in flight", item("working", "", "working"), true},
		{"parked on a question", item("working", "completion", "working"), true},
		{"a PR open and green, nobody in the tree", item("review", "completion", "idle"), false},
		{"the tab telar left open on a failed run", item("idle", "completion", "idle"), false},
		{"the session telar just closed", item("review", "completion"), false},
		{"a tree nobody has opened", item("idle", ""), false},
		{"no sessions listed, and the app says working", item("working", ""), true},
		{"one idle tab among the working ones", item("working", "", "idle", "working"), true},
	} {
		if got := c.item.HasLiveAgent(); got != c.wantHeld {
			t.Errorf("%s: holds a slot = %v, want %v", c.name, got, c.wantHeld)
		}
	}
}

func item(status, attention string, sessions ...string) Item {
	it := Item{AgentStatus: status, Attention: attention}
	for _, state := range sessions {
		it.Sessions = append(it.Sessions, struct {
			Title string `json:"title"`
			State string `json:"state"`
		}{State: state})
	}
	return it
}
