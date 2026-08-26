package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// inTempHome points the store at a home of this test's own and answers with a repo root to key a
// block by. Nothing here may reach the real ~/.telar/config.json: that file is what four daemons on
// this machine are looping by.
func inTempHome(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	root := filepath.Join(t.TempDir(), "project")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	return root
}

func storeBody(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(StorePath())
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func writeRawStore(t *testing.T, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(StorePath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(StorePath(), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// The whole point of one file per machine: what every repo has in common is written once. A second
// repository used to mean copying the `[[provider]]` block by hand — seven lines and a mapping —
// and a provider that only half the repos knew about is one whose models half of them cannot route.
func TestARepoInheritsWhatItDoesNotSayItself(t *testing.T) {
	root := inTempHome(t)
	writeRawStore(t, `{
	  "version": 1,
	  "defaults": {
	    "base": "trunk",
	    "max_parallel": 7,
	    "providers": [{"prefix": "deepseek-", "base_url": "https://api.deepseek.com/anthropic",
	                   "key_env": "DEEPSEEK_API_KEY", "sc_alias": {"deepseek-v4-pro": "claude-opus-5"}}]
	  },
	  "repos": {
	    "`+root+`": {"repo": "owner/project", "max_parallel": 2}
	  }
	}`)

	c, err := LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if c.MaxParallel != 2 {
		t.Errorf("max_parallel = %d, want the repo's 2 over the machine's 7", c.MaxParallel)
	}
	if c.Base != "trunk" {
		t.Errorf("base = %q, want the inherited %q", c.Base, "trunk")
	}
	if c.Interval != DefaultConfig().Interval {
		t.Errorf("interval = %s, want the built-in default nobody overrode", c.Interval)
	}
	if len(c.Providers) != 1 || c.Providers[0].BaseURL != "https://api.deepseek.com/anthropic" {
		t.Fatalf("the machine's provider did not reach the repo: %+v", c.Providers)
	}
	// Absent from the file, and therefore on: a provider nobody asked to switch off is one somebody
	// wrote down on purpose. It is the answer the TOML parser gave and it has to survive the format.
	if !c.Providers[0].Enabled {
		t.Error("a provider with no `enabled` key came back off")
	}
}

// `null` and `[]` are different answers, and the difference is a whole repository's routing. A
// client older than a field sends no such key, and reading that as "remove them all" would delete
// the providers from a save that was about the interval.
func TestAnAbsentListInheritsAndAnEmptyOneRemoves(t *testing.T) {
	root := inTempHome(t)
	defaults := `"defaults": {"providers": [{"prefix": "deepseek-", "base_url": "https://x", "key_env": "K"}]}`

	t.Run("absent inherits", func(t *testing.T) {
		writeRawStore(t, `{"version":1,`+defaults+`,"repos":{"`+root+`":{"repo":"o/p"}}}`)
		c, err := LoadConfig(root)
		if err != nil {
			t.Fatal(err)
		}
		if len(c.Providers) != 1 {
			t.Errorf("providers = %+v, want the machine's one", c.Providers)
		}
	})

	t.Run("empty removes", func(t *testing.T) {
		writeRawStore(t, `{"version":1,`+defaults+`,"repos":{"`+root+`":{"repo":"o/p","providers":[]}}}`)
		c, err := LoadConfig(root)
		if err != nil {
			t.Fatal(err)
		}
		if len(c.Providers) != 0 {
			t.Errorf("providers = %+v, want none", c.Providers)
		}
	})
}

// Saving is where inheritance dies if nobody is looking. A client sends back the config it was
// given — every value RESOLVED — and storing that answer whole would freeze forty inherited values
// into the repo's block, so a later change to `defaults` would reach every repo except the one that
// had been saved from the settings window.
func TestSavingStoresOnlyWhatIsNotInherited(t *testing.T) {
	root := inTempHome(t)
	writeRawStore(t, `{"version":1,"defaults":{"base":"trunk","max_parallel":7},"repos":{}}`)

	c, err := layered(json.RawMessage(`{"base":"trunk","max_parallel":7}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	c.Root, c.Repo = root, "owner/project"
	c.MaxParallel = 2
	if err := c.Save(root); err != nil {
		t.Fatal(err)
	}

	body := storeBody(t)
	if !strings.Contains(body, `"max_parallel": 2`) {
		t.Errorf("what differs was not stored:\n%s", body)
	}
	if strings.Contains(body, `"base": "trunk"`) && strings.Count(body, `"base"`) > 1 {
		t.Errorf("an inherited value was frozen into the repo's block:\n%s", body)
	}

	back, err := LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if back.MaxParallel != 2 || back.Base != "trunk" {
		t.Errorf("round trip lost something: max_parallel=%d base=%q", back.MaxParallel, back.Base)
	}
}

// One file, one daemon per repository, and all of them writing to it. A save that dropped the other
// blocks would stop every other loop on this machine, and the daemon that did it would be the one
// that never noticed.
func TestSavingOneRepoLeavesTheOthersAlone(t *testing.T) {
	root := inTempHome(t)
	writeRawStore(t, `{"version":1,"repos":{
	  "/somewhere/else": {"repo":"other/repo","max_parallel":9,"unknown_to_this_build":true},
	  "`+root+`": {"repo":"owner/project"}
	}}`)

	c, err := LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	c.MaxParallel = 5
	if err := c.Save(root); err != nil {
		t.Fatal(err)
	}

	var s store
	if err := json.Unmarshal([]byte(storeBody(t)), &s); err != nil {
		t.Fatal(err)
	}
	other, held := s.Repos["/somewhere/else"]
	if !held {
		t.Fatal("the other repository's block is gone from the store")
	}
	// Key for key, including ones this build has never heard of. The store outlives any single
	// version of telar — an older daemon writing its own repo must not silently downgrade the block
	// next to it by dropping what it cannot decode. Only the indentation is telar's to change.
	var kept map[string]any
	if err := json.Unmarshal(other, &kept); err != nil {
		t.Fatalf("the other repository's block is no longer JSON: %s", other)
	}
	if kept["unknown_to_this_build"] != true {
		t.Errorf("a key this build does not know was dropped: %s", other)
	}
	if kept["max_parallel"] != float64(9) || kept["repo"] != "other/repo" {
		t.Errorf("the other repository's config was rewritten: %s", other)
	}
}

// A config that would stop the loop is refused before anything reaches the disk. The alternative is
// a store that no longer means what anybody meant, found hours later by a daemon nobody is watching.
func TestARefusedSaveTouchesNothing(t *testing.T) {
	root := inTempHome(t)
	before := `{"version":1,"repos":{"` + root + `":{"repo":"o/p","max_parallel":2}}}`
	writeRawStore(t, before)

	broken := DefaultConfig()
	broken.Root, broken.Repo, broken.MaxInFlight = root, "o/p", 0
	if err := broken.Save(root); err == nil {
		t.Fatal("saved a config in which no issue would ever be dispatched")
	}
	if after := storeBody(t); after != before {
		t.Errorf("a refused save still wrote to the store:\n%s", after)
	}
}

// The conversion is the only way out of the old format, it runs unattended the first time a daemon
// asks, and it gets one shot. Every value has somewhere to land — but the comments are most of that
// file and all of its reasoning, and dropping them would trade a repository's operating memory for
// a tidier format.
func TestTheConversionCarriesTheCommentsIntoNotes(t *testing.T) {
	root := inTempHome(t)
	if err := os.MkdirAll(filepath.Join(root, ".telar"), 0o755); err != nil {
		t.Fatal(err)
	}
	toml := `repo = "owner/project"

# With DeepSeek underneath it has to be "headless": the routing rides on environment variables.
ui = "headless"

# Every run is another API quota: raise it one at a time.
max_parallel = 2

# The only one that merges. A review that over-approves is undone by reverting main.
[[role]]
name = "cto-review"
model = "claude-opus-5"
effort = "high"
scales = "plan"

# Implementing is execution: it goes to the cheap model.
[[role]]
name = "auto-implement"
model = "deepseek-v4-pro"
effort = "medium"
scales = "implement"

# The border sits between 5 and 6, where undoing stops being cheap.
[[complexity]]
label = "cx/1-trivial"
what = "a typo"
model = "deepseek-v4-flash"
effort = "low"

# DeepSeek answers the Anthropic API, so telar still launches claude.
[[provider]]
prefix = "deepseek-"
base_url = "https://api.deepseek.com/anthropic"
key_env = "DEEPSEEK_API_KEY"
`
	if err := os.WriteFile(legacyConfigPath(root), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	c, err := LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if c.UI != "headless" || c.MaxParallel != 2 {
		t.Errorf("values did not survive the conversion: ui=%q max_parallel=%d", c.UI, c.MaxParallel)
	}
	// Named by the key it was written above. The repo's note is one field, so a paragraph dropped
	// into it whole arrives having lost the only thing that made it actionable: which value it is
	// about. "With DeepSeek underneath it has to be headless" is advice about `ui` or it is nothing.
	if !strings.Contains(c.Note, `ui: With DeepSeek underneath it has to be "headless"`) {
		t.Errorf("the paragraph above a top-level key did not reach the repo's note named: %q", c.Note)
	}
	if !strings.Contains(c.Note, "max_parallel: ") {
		t.Errorf("a second top-level paragraph lost its key: %q", c.Note)
	}
	// Each comment lands on the block it was written above, and on no other. Attaching a level's
	// reasoning to the last role read is how a note stops being worth reading.
	cto := c.Roles[indexOfRole(t, c.Roles, "cto-review")]
	if !strings.Contains(cto.Note, "The only one that merges") {
		t.Errorf("cto-review's note = %q", cto.Note)
	}
	if strings.Contains(cto.Note, "Implementing is execution") {
		t.Errorf("cto-review took the note of the block after it: %q", cto.Note)
	}
	if !strings.Contains(c.Levels[0].Note, "The border sits between 5 and 6") {
		t.Errorf("the level's note = %q", c.Levels[0].Note)
	}
	if !strings.Contains(c.Providers[0].Note, "DeepSeek answers the Anthropic API") {
		t.Errorf("the provider's note = %q", c.Providers[0].Note)
	}
	if strings.Contains(c.Levels[0].Note, "DeepSeek answers") {
		t.Errorf("the level took the provider's note: %q", c.Levels[0].Note)
	}

	// And it happened once: the block is in the store, so the toml is not read again. It is left on
	// disk on purpose — it is a committed file in somebody's repository — but it no longer decides
	// anything, and a second read would silently undo whatever was saved since.
	if !strings.Contains(storeBody(t), `"ui": "headless"`) {
		t.Error("the conversion did not reach the store")
	}
	if _, err := os.Stat(legacyConfigPath(root)); err != nil {
		t.Errorf("the conversion deleted somebody's committed file: %v", err)
	}
	if err := os.WriteFile(legacyConfigPath(root), []byte("repo = \"o/p\"\nui = \"sc\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	again, err := LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if again.UI != "headless" {
		t.Errorf("ui = %q: the toml was read again and overrode the store", again.UI)
	}
}

// `interval` is written the way somebody would type it. Marshalled as a duration it becomes a count
// of nanoseconds nobody would type back, and a config file you cannot edit by hand is one whose
// values you cannot check against what the board says.
func TestTheIntervalIsStoredTheWayItIsTyped(t *testing.T) {
	root := inTempHome(t)
	writeRawStore(t, `{"version":1,"repos":{"`+root+`":{"repo":"o/p","interval":"45s"}}}`)

	c, err := LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if c.Interval.String() != "45s" {
		t.Fatalf("interval = %s", c.Interval)
	}
	if err := c.Save(root); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(storeBody(t), `"interval": "45s"`) {
		t.Errorf("the interval was not stored as text:\n%s", storeBody(t))
	}
}

// A layer that names a list replaces it whole. Decoded on top of the layer below, json reuses the
// populated slice's same-index elements, and an override inherited every field it omitted from
// whatever entry sat at its position underneath. It also broke saving: `omitempty` keeps the
// leaked fields out of the written block, so the read-back gate saw them "come back different" and
// refused the save.
func TestAListOverrideDoesNotInheritByPosition(t *testing.T) {
	root := inTempHome(t)
	writeRawStore(t, `{
	  "version": 1,
	  "defaults": {
	    "providers": [{"prefix": "deepseek-", "base_url": "https://api.deepseek.com/anthropic",
	                   "key_env": "DEEPSEEK_API_KEY", "context_tokens": 1000000,
	                   "sc_alias": {"deepseek-v4-pro": "claude-opus-5"}}]
	  },
	  "repos": {
	    "`+root+`": {"repo": "owner/project",
	                 "providers": [{"prefix": "other-", "base_url": "https://api.other.dev",
	                                "key_env": "OTHER_API_KEY"}]}
	  }
	}`)

	c, err := LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Providers) != 1 || c.Providers[0].Prefix != "other-" {
		t.Fatalf("providers = %+v, want only the repo's own", c.Providers)
	}
	if c.Providers[0].SCAlias != nil || c.Providers[0].ContextTokens != 0 {
		t.Errorf("the override inherited the defaults' same-index provider: %+v", c.Providers[0])
	}
	if err := c.Save(root); err != nil {
		t.Errorf("saving the config back exactly as loaded was refused: %v", err)
	}

	over, err := layered(nil, json.RawMessage(`{"repo":"o/p","roles":[{"name":"cto-review"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(over.Roles) != 1 {
		t.Fatalf("roles = %+v, want the one the layer names", over.Roles)
	}
	if r := over.Roles[0]; r.Model != "" || r.Cadence != "" || r.Scales != "" {
		t.Errorf("cto-review carries the fields of whichever role sat at its position: %+v", r)
	}
}

// `telar init` on a repo with a customized telar.toml has to convert it, not bury it: seeding the
// template writes a block, the block makes the root "known", and the conversion becomes
// unreachable — the tuned config silently replaced by the defaults.
func TestInitConvertsACustomizedTomlInsteadOfSeedingTheTemplate(t *testing.T) {
	root := inTempHome(t)
	if err := os.MkdirAll(filepath.Join(root, ".telar"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyConfigPath(root),
		[]byte("repo = \"owner/tuned\"\nmax_parallel = 4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := seedConfig(root, "owner/tuned", false); err != nil {
		t.Fatal(err)
	}
	c, err := LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if c.Repo != "owner/tuned" || c.MaxParallel != 4 {
		t.Errorf("init seeded the template over a customized telar.toml: repo=%q max_parallel=%d",
			c.Repo, c.MaxParallel)
	}
}

// The conversion's printed promise is that the toml no longer changes anything. Deleting a repo's
// block is somebody removing a config on purpose, and re-reading the stale committed file would
// quietly resurrect it — `telar init` is the way back, and it starts fresh.
func TestADeletedBlockIsNotResurrectedFromTheToml(t *testing.T) {
	root := inTempHome(t)
	if err := os.MkdirAll(filepath.Join(root, ".telar"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyConfigPath(root),
		[]byte("repo = \"o/p\"\nmax_parallel = 4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(root); err != nil {
		t.Fatal(err)
	}

	s, err := readStore()
	if err != nil {
		t.Fatal(err)
	}
	delete(s.Repos, root)
	if _, err := writeStore(s); err != nil {
		t.Fatal(err)
	}

	if _, err := LoadConfig(root); err == nil {
		t.Fatal("a block deleted from the store came back from the toml")
	} else if !strings.Contains(err.Error(), "telar init") {
		t.Errorf("the refusal does not say what to do: %v", err)
	}

	if err := seedConfig(root, "o/p", false); err != nil {
		t.Fatal(err)
	}
	c, err := LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if c.MaxParallel == 4 {
		t.Error("`telar init` after the deletion re-read the toml instead of seeding fresh")
	}
}

// The TOML parser refused a key it did not know; the JSON decoder ignores one, so `max_paralell`
// used to leave the default in place with nothing said anywhere. It still cannot REFUSE — a block
// has to stay readable by a telar older than the keys in it — so the unknown keys are named.
func TestAMisspelledKeyIsNamedRatherThanSwallowed(t *testing.T) {
	root := inTempHome(t)
	block := `{"repo":"o/p","max_paralell":9,
	  "providers":[{"prefix":"deepseek-","base_url":"https://x","key_env":"K","sc_alis":{"a":"b"}}]}`
	writeRawStore(t, `{"version":1,"repos":{"`+root+`":`+block+`}}`)

	c, err := LoadConfig(root)
	if err != nil {
		t.Fatalf("an unknown key warns, never refuses: %v", err)
	}
	if c.MaxParallel == 9 {
		t.Fatal("max_paralell reached max_parallel; the fixture no longer misspells it")
	}
	got := unknownConfigKeys(json.RawMessage(block))
	want := []string{"max_paralell", "providers[0].sc_alis"}
	if !slices.Equal(got, want) {
		t.Errorf("unknown keys = %v, want %v", got, want)
	}
	if unknownConfigKeys(json.RawMessage(`{"repo":"o/p","interval":"45s","note":"x"}`)) != nil {
		t.Error("a key every config has was reported as unknown")
	}
}

// `omitempty` drops a deleted note's key from the marshalled config, and a diff read only off the
// first map reported the deletion as "unchanged": the reload gate never adopted it, and a save
// meaning "no note" was read back with the old note still in it — silently, in both directions.
func TestDeletingANoteIsAChange(t *testing.T) {
	with := DefaultConfig()
	with.Repo, with.Note = "o/p", "kept for a reason"
	without := DefaultConfig()
	without.Repo = "o/p"
	changed, err := whatChanged(&without, &with)
	if err != nil {
		t.Fatal(err)
	}
	if _, held := changed["note"]; !held {
		t.Fatal("deleting the note is not reported as a change")
	}

	root := inTempHome(t)
	writeRawStore(t, `{"version":1,"defaults":{"note":"machine-wide reasoning"},"repos":{}}`)
	c, err := layered(json.RawMessage(`{"note":"machine-wide reasoning"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	c.Root, c.Repo, c.Note = root, "o/p", ""
	if err := c.Save(root); err != nil {
		t.Fatal(err)
	}
	back, err := LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if back.Note != "" {
		t.Errorf("an erased note came back through the layers: %q", back.Note)
	}
}

// A fault used to be cleared only by adopting a DIFFERENT config, so fixing the file by putting it
// back the way it was — `git checkout`, an editor's undo — left the board reporting an error that
// was no longer in the file, forever.
func TestAFaultClearsWhenTheFileIsPutBack(t *testing.T) {
	root := inTempHome(t)
	writeRawStore(t, `{"version":1,"repos":{"`+root+`":{"repo":"o/p"}}}`)
	cfg, err := LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	d := on(cfg, &Daemon{})
	d.setConfigFault("max_in_flight is 0: no issue would ever be dispatched")
	d.reloadConfig()
	if fault := d.configError(); fault != "" {
		t.Errorf("the file parses and matches the running config, and the fault stayed: %q", fault)
	}
}

// The stamp adoptConfig records is the mtime of the write the config came from, taken under the
// store's flock. A stat taken afterwards can land on ANOTHER daemon's save — absorbed as this
// daemon's own write, and its changes never reloaded.
func TestAdoptingASaveDoesNotAbsorbAConcurrentWrite(t *testing.T) {
	root := inTempHome(t)
	writeRawStore(t, `{"version":1,"repos":{"`+root+`":{"repo":"o/p","max_parallel":2}}}`)
	cfg, err := LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	d := on(cfg, &Daemon{})
	stamp, err := cfg.save(root)
	if err != nil {
		t.Fatal(err)
	}
	writeRawStore(t, `{"version":1,"repos":{"`+root+`":{"repo":"o/p","max_parallel":3}}}`)
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(StorePath(), later, later); err != nil {
		t.Fatal(err)
	}
	d.adoptConfig(cfg, stamp)
	d.reloadConfig()
	if got := d.config().MaxParallel; got != 3 {
		t.Errorf("max_parallel = %d: the other daemon's save was absorbed as this one's and never reloaded", got)
	}
}

// The store outlives any single build of telar. An older daemon saving its own repo used to force
// the version back down and drop the top-level keys it could not decode — a silent downgrade of a
// file a newer telar was still working by.
func TestAnOlderTelarDoesNotDowngradeANewerStore(t *testing.T) {
	root := inTempHome(t)

	t.Run("a newer version is refused, with the way out named", func(t *testing.T) {
		before := `{"version":99,"repos":{"` + root + `":{"repo":"o/p"}}}`
		writeRawStore(t, before)
		c, err := LoadConfig(root)
		if err != nil {
			t.Fatal(err)
		}
		err = c.Save(root)
		if err == nil {
			t.Fatal("saved over a store written by a newer telar")
		}
		if !strings.Contains(err.Error(), "newer") {
			t.Errorf("the refusal does not say whose file it is: %v", err)
		}
		if storeBody(t) != before {
			t.Error("a refused save still wrote to the store")
		}
	})

	t.Run("unknown top-level keys ride through a save", func(t *testing.T) {
		writeRawStore(t, `{"version":1,"coordination":{"leader":"elsewhere"},"repos":{"`+root+`":{"repo":"o/p"}}}`)
		c, err := LoadConfig(root)
		if err != nil {
			t.Fatal(err)
		}
		c.MaxParallel = 5
		if err := c.Save(root); err != nil {
			t.Fatal(err)
		}
		body := storeBody(t)
		if !strings.Contains(body, `"leader": "elsewhere"`) {
			t.Errorf("a top-level key this build does not know was dropped:\n%s", body)
		}
		if !strings.Contains(body, `"version": 1`) {
			t.Errorf("the version did not survive the save:\n%s", body)
		}
	})
}

// A repo seeded straight into the store — no toml at init time — can gain a .telar/telar.toml
// later, from a git pull. Deleting its block is somebody removing a config on purpose, and a seed
// that left no Migrated mark let that file quietly resurrect it: the exact failure the record
// exists to prevent. `telar init` stays the one explicit way back in.
func TestASeededRepoDoesNotAutoAdoptATomlItGainsLater(t *testing.T) {
	root := inTempHome(t)
	if err := seedConfig(root, "owner/project", false); err != nil {
		t.Fatal(err)
	}
	s, err := readStore()
	if err != nil {
		t.Fatal(err)
	}
	if !s.Migrated[root] {
		t.Fatal("the seed left no mark: a toml gained later would be auto-converted")
	}

	if err := os.MkdirAll(filepath.Join(root, ".telar"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyConfigPath(root),
		[]byte("repo = \"owner/pulled\"\nmax_parallel = 9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	delete(s.Repos, root)
	if _, err := writeStore(s); err != nil {
		t.Fatal(err)
	}

	if _, err := LoadConfig(root); err == nil {
		t.Fatal("a deliberately deleted block came back from a toml the seed never converted")
	} else if !strings.Contains(err.Error(), "telar init") {
		t.Errorf("the refusal does not say what to do: %v", err)
	}
}

// warnUnknownKeys promises that a key written by a newer telar "changes nothing" — and save()
// then rebuilt the saved repo's own block from this build's Config, dropping it. The other repos'
// blocks ride through raw; the saved one's unknown keys have to ride through the rebuild.
func TestSavingKeepsTheSavedBlocksOwnUnknownKeys(t *testing.T) {
	root := inTempHome(t)
	writeRawStore(t, `{"version":1,"repos":{"`+root+
		`":{"repo":"o/p","max_parallel":2,"from_the_future":{"answer":42}}}}`)
	c, err := LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	c.MaxParallel = 5
	if err := c.Save(root); err != nil {
		t.Fatal(err)
	}

	var s store
	if err := json.Unmarshal([]byte(storeBody(t)), &s); err != nil {
		t.Fatal(err)
	}
	var kept map[string]any
	if err := json.Unmarshal(s.Repos[root], &kept); err != nil {
		t.Fatal(err)
	}
	future, held := kept["from_the_future"].(map[string]any)
	if !held || future["answer"] != float64(42) {
		t.Errorf("a key a newer telar wrote was dropped by this build's save: %s", s.Repos[root])
	}
	if kept["max_parallel"] != float64(5) {
		t.Errorf("the save itself did not land: %s", s.Repos[root])
	}
	if _, err := LoadConfig(root); err != nil {
		t.Errorf("the block no longer loads: %v", err)
	}
}

// `configure` used to alias the live config's Providers on the omitted-key path, and keepNotes
// then wrote each Note in place — a write into the slice every goroutine that routes is reading
// through d.config(). The value happened to be identical, which is why only -race sees it.
func TestConfigureDoesNotWriteIntoTheLiveConfig(t *testing.T) {
	root := inTempHome(t)
	writeRawStore(t, `{"version":1,"repos":{"`+root+`":{"repo":"o/p",
	  "providers":[{"prefix":"deepseek-","base_url":"https://x.example","key_env":"K"}]}}}`)
	cfg, err := LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	d := on(cfg, &Daemon{})

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			for _, p := range d.config().Providers {
				_ = p.Note
			}
		}
	}()

	view, err := json.Marshal(configView(cfg))
	if err != nil {
		t.Fatal(err)
	}
	sent := map[string]json.RawMessage{}
	if err := json.Unmarshal(view, &sent); err != nil {
		t.Fatal(err)
	}
	// An app older than providers sends no such key: the path that aliased the live slice.
	delete(sent, "providers")
	body, err := json.Marshal(sent)
	if err != nil {
		t.Fatal(err)
	}
	if reply := d.configure(body); reply.Error != "" {
		t.Fatal(reply.Error)
	}
	close(stop)
	<-done
	if got := d.config().Providers; len(got) != 1 || got[0].Prefix != "deepseek-" {
		t.Errorf("the omitted key did not keep the providers: %+v", got)
	}
}

// tomlValue cuts an inline comment off before the parser sees it, so the conversion — the only
// reader left, and a one-way door whose purpose is preserving comments — silently lost every
// comment written beside its key instead of above it.
func TestTheConversionKeepsInlineComments(t *testing.T) {
	root := inTempHome(t)
	if err := os.MkdirAll(filepath.Join(root, ".telar"), 0o755); err != nil {
		t.Fatal(err)
	}
	toml := `repo = "owner/project"

# Raised once already.
max_parallel = 2  # one per API quota

[ci]
cmd = "make test # unit"  # the quoted hash is part of the command

[[role]]
name = "cto-review"
model = "claude-opus-5"
effort = "high"
cadence = "daily"  # weekly left PRs sitting for days
`
	if err := os.WriteFile(legacyConfigPath(root), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	// Both styles are one explanation in the file, so they land in one note, above first.
	if !strings.Contains(c.Note, "max_parallel: Raised once already.\none per API quota") {
		t.Errorf("the inline comment did not join the paragraph above its key: %q", c.Note)
	}
	if c.CICmd != "make test # unit" {
		t.Errorf("a quoted # was cut as a comment: %q", c.CICmd)
	}
	if !strings.Contains(c.Note, "cmd: the quoted hash is part of the command") {
		t.Errorf("the comment after a quoted value was lost: %q", c.Note)
	}
	cto := c.Roles[indexOfRole(t, c.Roles, "cto-review")]
	if !strings.Contains(cto.Note, "weekly left PRs sitting for days") {
		t.Errorf("an inline comment inside a block did not reach its note: %q", cto.Note)
	}
	if strings.Contains(cto.Note, "unit") {
		t.Errorf("cto-review took a comment from another section: %q", cto.Note)
	}
}

// A machine without super.engineering seeds `ui = "headless"`: the template's `ui = "sc"` would
// point every launch at an app that is not installed. Only the fresh seed decides — an existing
// block and a conversion keep saying whatever they say.
func TestAFreshSeedGoesHeadlessWithoutSC(t *testing.T) {
	t.Run("no sc on the PATH", func(t *testing.T) {
		root := inTempHome(t)
		t.Setenv("PATH", t.TempDir())
		if err := seedConfig(root, "owner/project", false); err != nil {
			t.Fatal(err)
		}
		c, err := LoadConfig(root)
		if err != nil {
			t.Fatal(err)
		}
		if c.UI != "headless" {
			t.Errorf("ui = %q on a machine with no sc", c.UI)
		}
		if !strings.Contains(storeBody(t), `"ui": "headless"`) {
			t.Error("the choice is not written into the block, which is what makes it inheritance-safe")
		}
	})

	t.Run("sc installed", func(t *testing.T) {
		root := inTempHome(t)
		bin := t.TempDir()
		if err := os.WriteFile(filepath.Join(bin, "sc"), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin)
		if err := seedConfig(root, "owner/project", false); err != nil {
			t.Fatal(err)
		}
		c, err := LoadConfig(root)
		if err != nil {
			t.Fatal(err)
		}
		if c.UI != DefaultConfig().UI {
			t.Errorf("ui = %q, want the template's %q", c.UI, DefaultConfig().UI)
		}
	})
}
