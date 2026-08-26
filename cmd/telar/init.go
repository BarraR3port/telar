package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

//go:embed templates
var templates embed.FS

// Init writes <repo>/.telar/ with a config and one editable prompt per role.
//
// Idempotent by default: a file that already exists is never overwritten. The new version is left
// beside it as `<name>.new` and reported. The prompts exist to be edited — losing those edits
// would be the worst possible outcome, so overwriting takes an explicit --force.
func Init(force, setup bool) error {
	root, err := RepoRoot(".")
	if err != nil {
		return err
	}
	dot := filepath.Join(root, ".telar")

	repo := DetectRepo()
	if repo == "" {
		fmt.Printf("could not detect the repo with `gh repo view`; set `repo` for this project in %s by hand\n",
			StorePath())
		repo = "owner/project"
	}

	var written, kept []string
	err = fs.WalkDir(templates, "templates", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		body, err := templates.ReadFile(path)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(path, "templates/")
		// The config no longer lands in the repository. The template is still where its defaults
		// and its explanations are written, but they reach the machine's store instead — see
		// seedConfig.
		if rel == "telar.toml" {
			return nil
		}
		target := filepath.Join(dot, rel)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if _, err := os.Stat(target); err == nil && !force {
			old, _ := os.ReadFile(target)
			if string(old) == string(body) {
				return nil
			}
			if err := os.WriteFile(target+".new", body, 0o644); err != nil {
				return err
			}
			kept = append(kept, rel)
			return nil
		}
		written = append(written, rel)
		return os.WriteFile(target, body, 0o644)
	})
	if err != nil {
		return err
	}

	for _, f := range written {
		fmt.Printf("  wrote  .telar/%s\n", f)
	}
	for _, f := range kept {
		fmt.Printf("  kept   .telar/%s (yours differs; new one left as %s.new)\n", f, f)
	}
	if len(written) == 0 && len(kept) == 0 {
		fmt.Println("  everything already up to date")
	}
	if err := seedConfig(root, repo, force); err != nil {
		return err
	}
	fmt.Print(installHooks())
	if setup {
		return offerSetup(root, repo, DefaultConfig().Base)
	}
	fmt.Printf("\nNext: check %s (repo, base, ci_cmd) and edit the prompts, then\n"+
		"  telar dry     # what it would dispatch, without launching anything\n"+
		"  telar up      # start the daemon\n", StorePath())
	return nil
}

// seedConfig gives the repository its block in the machine's store, built from the same template
// the config used to be copied from — values and explanations both, the explanations landing in the
// `note` of whatever they were written above.
//
// A repo that already has a block is left alone, and not merged into: its values are what a daemon
// has been looping by, and `telar init` is run again mostly to pick up new prompts or a new hook.
// Overwriting somebody's limits as a side effect of that is not a trade worth making, so it takes
// --force, the same flag the prompts take.
func seedConfig(root, repo string, force bool) error {
	s, err := readStore()
	if err != nil {
		return err
	}
	if _, known := s.Repos[root]; known && !force {
		fmt.Printf("  kept   %s (this project already has a config there)\n", StorePath())
		return nil
	}
	// A customized telar.toml outranks the shipped template: seeding here would leave the block
	// "known" and the conversion unreachable, silently trading somebody's tuned config for the
	// defaults. Once converted —or under --force— the template is back to being the answer.
	if _, err := os.Stat(legacyConfigPath(root)); err == nil && !s.Migrated[root] && !force {
		_, err := migrateRepo(root)
		return err
	}
	body, err := templates.ReadFile("templates/telar.toml")
	if err != nil {
		return err
	}
	text := strings.ReplaceAll(string(body), "owner/project", repo)
	cfg, err := parseConfig([]byte(text), "templates/telar.toml")
	if err != nil {
		return err
	}
	carryNotes(cfg, text)
	cfg.Root = root
	// The template says `ui = "sc"`, and on a machine without super.engineering that seeds a loop
	// whose every launch reports the app missing. Decided once, at the seed, and written into the
	// block explicitly — installing `sc` later must not change a running loop behind anybody's back.
	if _, err := exec.LookPath("sc"); err != nil {
		cfg.UI = "headless"
		fmt.Println("  set    ui = \"headless\" (super.engineering's `sc` is not on the PATH)")
	}
	if err := cfg.Save(root); err != nil {
		return err
	}
	// Seeded is as final as converted: a telar.toml this repo gains later — a git pull, a stale
	// branch — must never be auto-adopted over a block somebody deleted on purpose. `telar init`
	// stays the one explicit way in.
	if err := markMigrated(root); err != nil {
		return fmt.Errorf("wrote this project's block but could not record the seed in %s: %w — "+
			"a .telar/telar.toml appearing later would be converted over it", StorePath(), err)
	}
	fmt.Printf("  wrote  %s (this project's block)\n", StorePath())
	return nil
}

// The hooks go in ~/.claude/settings.json and not in the repo's, which was the first attempt: a
// committed .claude/settings.json only reaches a worktree if the branch checked out there carries
// it, and telar's worktrees sit on PR branches opened long before. syncBranch resets them hard to
// origin, so the hook would be missing exactly where it is needed. Machine-wide it is always there,
// and it costs nothing in repos telar does not run: every event outside a live run is a no-op.
//
// Merged per event, never replaced: this file is where a human's own hooks live.
// Merged per EVENT, so `telar init` on a machine that already has an older telar's hooks installs
// only the ones it is missing — which is the whole upgrade path: nobody should have to edit JSON to
// get a new hook.
func installHooks() string {
	path := filepath.Join(home(), ".claude", "settings.json")
	settings := map[string]json.RawMessage{}
	if data, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(data, &settings) != nil {
			return byHand("it is not valid JSON, and telar will not rewrite a file it cannot read")
		}
	}
	hooks := map[string][]json.RawMessage{}
	if raw, ok := settings["hooks"]; ok && json.Unmarshal(raw, &hooks) != nil {
		return byHand("its `hooks` is not a map of event → entries, which is the only shape telar " +
			"knows how to merge into")
	}
	var mine map[string][]json.RawMessage
	if err := json.Unmarshal([]byte(hooksJSON), &mine); err != nil {
		return ""
	}
	var added []string
	for event, entries := range mine {
		for _, entry := range entries {
			if slices.ContainsFunc(hooks[event], func(had json.RawMessage) bool {
				return strings.Contains(string(had), `"telar hook"`)
			}) {
				continue
			}
			hooks[event] = append(hooks[event], entry)
			added = append(added, event)
		}
	}
	if len(added) == 0 {
		return "  kept   ~/.claude/settings.json (telar's hooks are all already installed)\n"
	}
	slices.Sort(added)
	settings["hooks"], _ = json.Marshal(hooks)
	body, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return ""
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return byHand(fmt.Sprintf("its directory could not be created (%v)", err))
	}
	if err := os.WriteFile(path, append(body, '\n'), 0o644); err != nil {
		return byHand(fmt.Sprintf("it could not be written (%v)", err))
	}
	return fmt.Sprintf("  wrote  ~/.claude/settings.json (+%d: %s)\n"+
		"         telar hears a turn start, park and end, and every subagent its agents spawn.\n"+
		"         Sessions already open pick the new hooks up when they restart\n",
		len(added), strings.Join(added, ", "))
}

// The one outcome an install must never have is a silent one: a hook that is not there costs telar
// the end of every turn, and it is invisible until a run sits for ninety minutes on an agent that
// finished. So when the file cannot be merged into, this says why, and prints exactly what to paste
// where — the alternative is a user who believes they have hooks and does not.
func byHand(why string) string {
	return fmt.Sprintf("  ⚠️  left ~/.claude/settings.json alone: %s.\n"+
		"      Nothing was installed. Merge this into its `hooks` by hand, or telar will not hear\n"+
		"      its agents start, park, finish or fan out:\n\n%s\n\n", why, indent(hooksJSON, "      "))
}

func indent(text, by string) string {
	return by + strings.ReplaceAll(text, "\n", "\n"+by)
}
