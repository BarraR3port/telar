package main

import (
	"strings"
	"testing"
)

// Every one of these used to be accepted in silence, which is the failure mode this whole check
// exists for: `telar status --json` printed the board as if the flag had been honoured, and
// `telar up --launchdd` started a daemon nothing had scheduled at login.
func TestExtraRefusesWhatWasIgnored(t *testing.T) {
	if err := extra("status", nil, "status [-w]"); err != nil {
		t.Fatalf("a command with nothing left over is fine: %v", err)
	}
	err := extra("status", []string{"--json"}, "status [-w]")
	if err == nil {
		t.Fatal("an unknown flag was accepted")
	}
	// The usage line is the whole point: the error has to say what the command does take.
	for _, want := range []string{"--json", "telar status [-w]"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error should name %q: %s", want, err)
		}
	}
}

func TestClosestSuggestsTheCommandThatWasMeant(t *testing.T) {
	cases := []struct {
		typed string
		want  string
	}{
		{"statsu", "status"},
		{"status", "status"},
		{"histroy", "history"},
		{"prnue", "prune"},
		{"kil", "kill"},
		// Far enough away that it is a different word, not a slip. Guessing here is worse than the
		// plain "unknown command" — it sends somebody off to read the help for a command they never
		// wanted.
		{"deploy", ""},
		{"", ""},
	}
	for _, c := range cases {
		t.Run(c.typed, func(t *testing.T) {
			if got := closest(c.typed, commands); got != c.want {
				t.Errorf("closest(%q) = %q, want %q", c.typed, got, c.want)
			}
		})
	}
}

// The suggestion is the visible half; that every command in the switch is in the list is what keeps
// it honest. A command added to one and not the other suggests something else in its place.
func TestEveryCommandIsSuggestable(t *testing.T) {
	for _, cmd := range commands {
		if got := closest(cmd, commands); got != cmd {
			t.Errorf("%q suggests %q instead of itself", cmd, got)
		}
	}
}

func TestPullCount(t *testing.T) {
	args := []string{"-n", "50"}
	n, err := pullCount(&args, defaultHistory)
	if err != nil || n != 50 || len(args) != 0 {
		t.Fatalf("n=%d args=%v err=%v", n, args, err)
	}

	args = nil
	if n, err := pullCount(&args, defaultHistory); err != nil || n != defaultHistory {
		t.Fatalf("with no -n it falls back: n=%d err=%v", n, err)
	}

	// Silently taking a 0 would print an empty table and read as "no history".
	for _, bad := range [][]string{{"-n"}, {"-n", "zero"}, {"-n", "0"}, {"-n", "-3"}} {
		args := append([]string(nil), bad...)
		if _, err := pullCount(&args, defaultHistory); err == nil {
			t.Errorf("%v was accepted as a count", bad)
		}
	}
}
