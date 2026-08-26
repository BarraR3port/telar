package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "⚠️  "+err.Error())
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Print(generalHelp)
		return nil
	}
	cmd, args := args[0], args[1:]

	switch cmd {
	case "help":
		return helpTopic(args)
	case "init":
		// --no-setup pulled first: the session is the default, and a scripted init wants it gone.
		noSetup := pull(&args, "--no-setup")
		force := pull(&args, "--force")
		if err := extra("init", args, "init [--force] [--no-setup]"); err != nil {
			return err
		}
		return Init(force, !noSetup)
	case "version":
		fmt.Println("telar " + version)
		return nil
	case "hook":
		// Before the config is read: this runs inside every Claude session in the repo, including
		// yours, and a repo the store has never heard of must not print an error into somebody's tab.
		return Hook()
	}

	// Before the repo and the config are touched: everything below needs both, and a mistyped
	// command used to be answered with "did you run `telar init`?" — the config error of a repo the
	// user was never asking about. The name is the one thing that can be checked for free.
	if !known[cmd] {
		return unknownCommand(cmd)
	}
	root, err := RepoRoot(".")
	if err != nil {
		return err
	}
	dir := RuntimeDir(root)
	cfg, err := LoadConfig(root)
	if err != nil {
		// A file that does not parse is exactly when somebody needs to ask what the loop is still
		// running on, and where the mistake is — and this is the one command that can answer without
		// a config of its own, because a live daemon already holds one. Every other command here
		// builds an ephemeral daemon out of the file, and there is no file.
		if _, alive := DaemonAlive(dir); alive && cmd == "config" {
			return show(dir, Request{Cmd: "config"})
		}
		return err
	}

	switch cmd {
	case "serve":
		d, err := NewDaemon(cfg)
		if err != nil {
			return err
		}
		return d.Serve()
	case "up":
		launchd := pull(&args, "--launchd")
		if err := extra("up", args, "up [--launchd]"); err != nil {
			return err
		}
		return cmdUp(dir, cfg, launchd)
	case "down":
		if err := extra("down", args, "down"); err != nil {
			return err
		}
		return cmdDown(dir)
	// Through `withDaemon` and not `show`: pausing works with the loop stopped too, and it has to
	// — the pause is a file, and a daemon started afterwards comes up honouring it.
	case "pause":
		if err := extra("pause", args, "pause"); err != nil {
			return err
		}
		return withDaemon(dir, cfg, Request{Cmd: "pause"})
	case "resume":
		if err := extra("resume", args, "resume"); err != nil {
			return err
		}
		return withDaemon(dir, cfg, Request{Cmd: "resume"})
	case "restart":
		if err := extra("restart", args, "restart"); err != nil {
			return err
		}
		if err := cmdDown(dir); err != nil {
			return err
		}
		return cmdUp(dir, cfg, false)
	case "ls":
		all := pull(&args, "--all")
		if err := extra("ls", args, "ls [--all]"); err != nil {
			return err
		}
		return cmdLs(dir, all)
	case "logs":
		follow := pull(&args, "-f") || pull(&args, "--follow")
		if len(args) == 0 {
			return fmt.Errorf("missing id: telar logs <id> [-f]")
		}
		id := args[0]
		if err := extra("logs", args[1:], "logs <id> [-f]"); err != nil {
			return err
		}
		return cmdLogs(dir, id, follow)
	case "in":
		follow := pull(&args, "--follow") || pull(&args, "-f")
		if len(args) == 0 {
			return fmt.Errorf("missing id: telar in <id> [--follow]")
		}
		id := args[0]
		if err := extra("in", args[1:], "in <id> [--follow]"); err != nil {
			return err
		}
		if _, alive := DaemonAlive(dir); !alive {
			// Nothing is moving with the daemon stopped, so there is nothing to follow: this
			// answers from the history and returns.
			return withDaemon(dir, cfg, Request{Cmd: "in", Args: []string{id}})
		}
		return cmdIn(dir, id, follow)
	case "status":
		w := pull(&args, "-w") || pull(&args, "--watch")
		if err := extra("status", args, "status [-w]"); err != nil {
			return err
		}
		if w {
			return watch(dir, cfg, Request{Cmd: "status"})
		}
		return withDaemon(dir, cfg, Request{Cmd: "status"})
	case "history":
		n, err := pullCount(&args, defaultHistory)
		if err != nil {
			return err
		}
		if err := extra("history", args, "history [-n <count>]"); err != nil {
			return err
		}
		return withDaemon(dir, cfg, Request{Cmd: "history", Args: []string{strconv.Itoa(n)}})
	case "snapshot":
		if err := extra("snapshot", args, "snapshot"); err != nil {
			return err
		}
		return withDaemon(dir, cfg, Request{Cmd: "snapshot"})
	case "usage":
		w := pull(&args, "-w") || pull(&args, "--watch")
		// One argument, and it is the project to cut the report to. The names are the ones the report
		// itself lists, so `telar usage` is how you find out what to type here.
		project := ""
		if len(args) > 0 {
			project, args = args[0], args[1:]
		}
		if err := extra("usage", args, "usage [<project>] [-w]"); err != nil {
			return err
		}
		req := Request{Cmd: "usage", Args: []string{project}}
		if w {
			return watch(dir, cfg, req)
		}
		return withDaemon(dir, cfg, req)
	// Read-only on purpose: the file is the place to edit this by hand, and the app's settings
	// window is the place to edit it without one. What this answers is the config the DAEMON is on,
	// which is not always the file — one it could not parse leaves the loop on the last that worked.
	case "config":
		if err := extra("config", args, "config"); err != nil {
			return err
		}
		return withDaemon(dir, cfg, Request{Cmd: "config"})
	case "events":
		if err := extra("events", args, "events"); err != nil {
			return err
		}
		return cmdEvents(dir)
	case "dry":
		if err := extra("dry", args, "dry"); err != nil {
			return err
		}
		return withDaemon(dir, cfg, Request{Cmd: "dry"})
	case "prune":
		if err := extra("prune", args, "prune"); err != nil {
			return err
		}
		return withDaemon(dir, cfg, Request{Cmd: "prune"})
	case "kill":
		if len(args) == 0 {
			return fmt.Errorf("missing id: telar kill <id>")
		}
		if err := extra("kill", args[1:], "kill <id>"); err != nil {
			return err
		}
		return show(dir, Request{Cmd: "kill", Args: args[:1]})
	case "refresh":
		if err := extra("refresh", args, "refresh"); err != nil {
			return err
		}
		return show(dir, Request{Cmd: "refresh"})
	case "reset":
		if len(args) == 0 {
			return fmt.Errorf("missing counter: telar reset <attempts|rounds|cadence> [branch|role]")
		}
		if len(args) > 2 {
			return extra("reset", args[2:], "reset <attempts|rounds|cadence> [branch|role]")
		}
		return withDaemon(dir, cfg, Request{Cmd: "reset", Args: args})
	case "run":
		return cmdRun(dir, cfg, args)
	case "triage":
		missing := pull(&args, "--missing")
		if err := extra("triage", args, "triage [--missing]"); err != nil {
			return err
		}
		return cmdTriage(dir, cfg, missing)
	case "import":
		return cmdImport(dir, args)
	}
	return unknownCommand(cmd)
}

// Every command a human types, for the suggestion below. `serve` is left out on purpose: it is what
// `up` execs, and nobody should be nudged towards running the daemon in their foreground.
var commands = []string{
	"help", "init", "version", "up", "down", "restart", "pause", "resume", "ls", "logs", "in",
	"status", "history", "usage", "snapshot", "events", "config", "dry", "prune", "kill", "refresh", "reset",
	"run", "triage", "import",
}

// What the switch below actually accepts, `serve` included. Suggestions come from `commands`; this
// is only ever asked whether a name exists at all.
var known = func() map[string]bool {
	m := map[string]bool{"serve": true, "hook": true}
	for _, c := range commands {
		m[c] = true
	}
	return m
}()

func unknownCommand(cmd string) error {
	if near := closest(cmd, commands); near != "" {
		return fmt.Errorf("unknown command %q — did you mean `telar %s`? `telar --help` lists them all", cmd, near)
	}
	return fmt.Errorf("unknown command %q. `telar --help` lists them all", cmd)
}

// Anything still in args once the flags have been pulled and the positional arguments taken is a
// typo, and used to be dropped in silence: `telar status --json` printed the board as if the flag
// had been honoured, and `telar up --launchdd` started a daemon nothing had scheduled. The same
// lesson as the role validation in `force` — a mistyped flag once cost a whole dispatch pass.
func extra(cmd string, args []string, usage string) error {
	if len(args) == 0 {
		return nil
	}
	return fmt.Errorf("telar %s does not take %q. Usage: telar %s", cmd, args[0], usage)
}

const defaultHistory = 20

func pullCount(args *[]string, fallback int) (int, error) {
	for i, a := range *args {
		if a != "-n" {
			continue
		}
		if i+1 >= len(*args) {
			return 0, fmt.Errorf("-n needs a count: telar history -n 50")
		}
		n, err := strconv.Atoi((*args)[i+1])
		if err != nil || n < 1 {
			return 0, fmt.Errorf("-n %q is not a count", (*args)[i+1])
		}
		*args = append((*args)[:i], (*args)[i+2:]...)
		return n, nil
	}
	return fallback, nil
}

// closest is one edit distance pass over the command names, so a slip of one key answers with the
// command that was meant instead of a list to read. Anything further away than a third of the word
// is not a typo, it is a different word, and guessing there is worse than saying nothing.
func closest(typed string, options []string) string {
	best, bestDist := "", len(typed)/3+2
	for _, o := range options {
		if d := distance(typed, o); d < bestDist {
			best, bestDist = o, d
		}
	}
	return best
}

func distance(a, b string) int {
	prev := make([]int, len(b)+1)
	curr := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		curr[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			curr[j] = min(min(curr[j-1]+1, prev[j]+1), prev[j-1]+cost)
		}
		prev, curr = curr, prev
	}
	return prev[len(b)]
}

// Bumped on every fix. The board prints it, so a daemon that has been up for days says which build
// is actually running — the binary you just rebuilt is not the one answering until `telar restart`.
const version = "0.32.0"

// Queries work with the daemon stopped: they are answered by an ephemeral daemon that listens to
// nobody. `telar dry` has to be comparable against whatever you are migrating from before starting
// anything.
func withDaemon(dir string, cfg *Config, req Request) error {
	if _, alive := DaemonAlive(dir); alive {
		return show(dir, req)
	}
	d, err := NewDaemon(cfg)
	if err != nil {
		return err
	}
	return emit(d.answer(req))
}

// With no daemon, `telar run` executes the job in the foreground and you watch it there: that is
// how you try a single role without putting the whole loop in motion.
func cmdRun(dir string, cfg *Config, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("missing role: telar run <role> [K=V...]")
	}
	if _, alive := DaemonAlive(dir); alive {
		return show(dir, Request{Cmd: "run", Args: args})
	}
	d, err := NewDaemon(cfg)
	if err != nil {
		return err
	}
	reply := d.force(args)
	if reply.Error != "" {
		return fmt.Errorf("%s", reply.Error)
	}
	fmt.Print(reply.Text)
	d.waitIdle()
	return nil
}

// triage is not in the dispatch order and never comes due on its own: what it reads is a backlog
// somebody just wrote, so it is asked for. It gets a dated branch of its own for the same reason
// the manager does — a role with no branch resolves to the primary worktree, which is yours.
func cmdTriage(dir string, cfg *Config, missing bool) error {
	// Pointing at `telar init` here would be a lie in the one case this fires: init leaves a block
	// that already exists alone, precisely so it cannot overwrite what a daemon is looping by.
	if _, ok := cfg.Role("triage"); !ok {
		return fmt.Errorf("no `triage` role in this project's config (%s). It predates the role: "+
			"add a `triage` entry to its `roles`, next to the ones already there. "+
			"`telar help complexity` explains what it is for", StorePath())
	}
	if len(cfg.Levels) == 0 {
		return fmt.Errorf("no complexity levels in this project's config (%s): there is nothing to "+
			"label with. `telar help complexity` lists the seven and what each one means", StorePath())
	}
	scope := "all"
	if missing {
		scope = "missing"
	}
	return cmdRun(dir, cfg, []string{"triage",
		"BRANCH=claude/triage-" + Today(), "SCOPE=" + scope})
}

const importUsage = `telar import attempts=<dir> rounds=<dir> [<role>=<mark>...]

Seeds the state from a previous file-based loop, so a migrated PR does not get fresh limits.
The counter directories hold one file per branch, named with "/" replaced by "_".
A role mark is what its cadence writes: a date (YYYY-MM-DD) for daily, YYYY-Www for weekly.

  telar import attempts=~/.loop/ci-attempts rounds=~/.loop/review-rounds project-manager=2026-08-06`

func cmdImport(dir string, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("%s", importUsage)
	}
	state, err := LoadState(dir)
	if err != nil {
		return err
	}
	for _, arg := range args {
		key, value, ok := strings.Cut(arg, "=")
		if !ok {
			return fmt.Errorf("%s", importUsage)
		}
		switch key {
		case "attempts", "rounds":
			n, err := state.ImportCounters(key, expandHome(value))
			if err != nil {
				return err
			}
			fmt.Printf("imported %d %s counters from %s\n", n, key, value)
		default:
			// A cadence mark seeded by hand: "the manager already ran today". Without it, migrating
			// costs one extra run of each cadence role — harmless, but noisy.
			state.Mark(key, value)
			fmt.Printf("marked %s as last run on %s\n", key, value)
		}
	}
	return nil
}

func expandHome(path string) string {
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		return filepath.Join(home(), rest)
	}
	return path
}

func pull(args *[]string, flag string) bool {
	for i, a := range *args {
		if a == flag {
			*args = append((*args)[:i], (*args)[i+1:]...)
			return true
		}
	}
	return false
}
