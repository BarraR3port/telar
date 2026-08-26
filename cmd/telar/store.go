package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"syscall"
	"time"
)

// The config lives here, outside every repository: one file per machine, a block per repo, and a
// `defaults` block they all inherit from.
//
// It used to be <root>/.telar/telar.toml, one per repo and committed. That put a machine's
// operating decisions —how many agents at a time, which endpoint serves which model, how much a
// level is worth spending— inside the tree the agents themselves write to, where a settings window
// produced a diff, a `git pull` could change the loop underneath a running daemon, and a second
// repository meant copying the whole `[[provider]]` block by hand.
//
// The prompts stay in the repo. They are prose about THAT codebase, the agents edit them, and a
// change to one belongs in the pull request it lands with.
const storeVersion = 1

// Blocks are kept raw rather than decoded. A daemon rewrites the whole file to save its own repo,
// and every other repo's block has to come back out byte for byte — including keys written by a
// newer telar than the one doing the writing.
type store struct {
	Version  int
	Defaults json.RawMessage
	Repos    map[string]json.RawMessage
	// The roots whose .telar/telar.toml was already converted, kept apart from the blocks: a block
	// deleted from the store is somebody removing a config on purpose, and without this record the
	// stale committed toml would quietly resurrect it — against the conversion's own printed
	// promise that the file no longer changes anything.
	Migrated map[string]bool
	// Top-level keys written by a newer telar, held raw and written back for the same reason the
	// repo blocks are: an older daemon saving its own repo must not downgrade the file around it.
	rest map[string]json.RawMessage
}

func (s *store) UnmarshalJSON(data []byte) error {
	m := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	take := func(key string, into any) error {
		raw, held := m[key]
		if !held {
			return nil
		}
		delete(m, key)
		return json.Unmarshal(raw, into)
	}
	if err := take("version", &s.Version); err != nil {
		return err
	}
	if err := take("defaults", &s.Defaults); err != nil {
		return err
	}
	if err := take("repos", &s.Repos); err != nil {
		return err
	}
	if err := take("migrated", &s.Migrated); err != nil {
		return err
	}
	s.rest = m
	return nil
}

func (s *store) MarshalJSON() ([]byte, error) {
	m := map[string]json.RawMessage{}
	for k, v := range s.rest {
		m[k] = v
	}
	put := func(key string, v any) error {
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		m[key] = raw
		return nil
	}
	if err := put("version", s.Version); err != nil {
		return nil, err
	}
	if len(s.Defaults) > 0 {
		m["defaults"] = s.Defaults
	}
	if err := put("repos", s.Repos); err != nil {
		return nil, err
	}
	if len(s.Migrated) > 0 {
		if err := put("migrated", s.Migrated); err != nil {
			return nil, err
		}
	}
	return json.Marshal(m)
}

func StorePath() string { return filepath.Join(home(), ".telar", "config.json") }

// ─── reading ─────────────────────────────────────────────────────────────────────────────────────

func readStore() (*store, error) {
	s := &store{Version: storeVersion, Repos: map[string]json.RawMessage{}}
	data, err := os.ReadFile(StorePath())
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", StorePath(), err)
	}
	if err := json.Unmarshal(data, s); err != nil {
		return nil, fmt.Errorf("%s is not readable as JSON: %w", StorePath(), err)
	}
	if s.Repos == nil {
		s.Repos = map[string]json.RawMessage{}
	}
	return s, nil
}

// LoadConfig is the config this repository runs by: the built-in defaults, then the machine's
// `defaults` block, then the repo's own, each layer overwriting only the keys it actually names.
//
// A repo with no block yet is migrated from its .telar/telar.toml if it still has one — the daemons
// that were looping before this change keep looping through the upgrade, without anybody having to
// convert anything by hand.
func LoadConfig(root string) (*Config, error) {
	s, err := readStore()
	if err != nil {
		return nil, err
	}
	block, known := s.Repos[root]
	if !known {
		if s.Migrated[root] {
			return nil, fmt.Errorf("%s has no config in %s any more, and its .telar/telar.toml was "+
				"already converted once — that file is no longer read. Run `telar init` there to "+
				"start over", root, StorePath())
		}
		return migrateRepo(root)
	}
	warnUnknownKeys("defaults", s.Defaults)
	warnUnknownKeys("this repo's", block)
	c, err := layered(s.Defaults, block)
	if err != nil {
		return nil, err
	}
	c.Root = root
	if err := c.validate(StorePath()); err != nil {
		return nil, err
	}
	return c, nil
}

// layered is LoadConfig without the disk, which is what lets the writer read back what it is about
// to store before anything reaches the file.
func layered(defaults, block json.RawMessage) (*Config, error) {
	c := DefaultConfig()
	if err := apply(&c, defaults, "defaults"); err != nil {
		return nil, err
	}
	if err := apply(&c, block, "this repo"); err != nil {
		return nil, err
	}
	return &c, nil
}

// apply decodes one layer ON TOP of a config that is already populated. A key the layer does not
// name is left exactly as the layer below left it, which is the whole of the inheritance — and it
// is also what makes `null` and `[]` mean different things on a list: absent inherits, empty
// removes. That distinction used to be a special case written by hand for `providers`, because a
// settings window older than that field would otherwise have deleted the block it never knew about.
func apply(c *Config, layer json.RawMessage, whose string) error {
	if len(bytes.TrimSpace(layer)) == 0 || string(bytes.TrimSpace(layer)) == "null" {
		return nil
	}
	if err := json.Unmarshal(layer, c); err != nil {
		return fmt.Errorf("the %s block in %s cannot be read: %w", whose, StorePath(), err)
	}
	return nil
}

// The TOML parser refused a key it did not know; JSON's decoder ignores one, so a misspelled
// `max_paralell` would leave the default in place with nothing said anywhere. Refusing is not an
// option either — a block has to stay readable by a telar older than the keys in it — so the
// unknown keys are named on stderr and the config is adopted without them.
func warnUnknownKeys(whose string, layer json.RawMessage) {
	keys := unknownConfigKeys(layer)
	if len(keys) == 0 {
		return
	}
	fmt.Fprintf(os.Stderr, "note: the %s block in %s names keys this telar does not know: %s. "+
		"They change nothing — misspelled, or written by a newer telar\n",
		whose, StorePath(), strings.Join(keys, ", "))
}

func unknownConfigKeys(layer json.RawMessage) []string {
	keys := unknownKeysIn(layer, reflect.TypeOf(Config{}), "")
	sort.Strings(keys)
	return keys
}

func unknownKeysIn(raw json.RawMessage, t reflect.Type, at string) []string {
	obj := map[string]json.RawMessage{}
	if json.Unmarshal(raw, &obj) != nil {
		return nil
	}
	known := jsonFields(t)
	var out []string
	for key, val := range obj {
		ft, held := known[key]
		if !held {
			out = append(out, at+key)
			continue
		}
		if ft.Kind() != reflect.Slice || ft.Elem().Kind() != reflect.Struct {
			continue
		}
		var items []json.RawMessage
		if json.Unmarshal(val, &items) != nil {
			continue
		}
		for i, item := range items {
			out = append(out, unknownKeysIn(item, ft.Elem(), fmt.Sprintf("%s%s[%d].", at, key, i))...)
		}
	}
	return out
}

func jsonFields(t reflect.Type) map[string]reflect.Type {
	known := map[string]reflect.Type{}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		if name == "" {
			name = f.Name
		}
		known[name] = f.Type
	}
	return known
}

func carryUnknownKeys(block map[string]json.RawMessage, existing json.RawMessage) {
	old := map[string]json.RawMessage{}
	if json.Unmarshal(existing, &old) != nil {
		return
	}
	known := jsonFields(reflect.TypeOf(Config{}))
	for key, val := range old {
		if _, held := known[key]; !held {
			block[key] = val
		}
	}
}

// ─── the JSON edge ───────────────────────────────────────────────────────────────────────────────

// `interval` is written the way somebody would type it —"30s"— and not as the count of nanoseconds
// Go marshals a duration into. The rest of the struct goes through the encoder untouched: shadowing
// one field on an embedded alias is what keeps these two methods from being a hand-written copy of
// forty keys that would drift the first time one was added.
func (c *Config) MarshalJSON() ([]byte, error) {
	type plain Config
	return json.Marshal(struct {
		*plain
		Interval string `json:"interval,omitempty"`
	}{plain: (*plain)(c), Interval: durationText(c.Interval)})
}

// Decoding happens ON TOP of a config that is already populated — that is the inheritance — so
// every field here has to be left alone when the layer does not name it. `Interval` is a pointer
// for exactly that reason: absent and "0s" are different answers.
func (c *Config) UnmarshalJSON(data []byte) error {
	type plain Config
	aux := struct {
		*plain
		Interval *string `json:"interval"`
		// The lists are decoded into fresh slices, never on top of the layer below: json reuses a
		// populated slice's same-index elements, so a layer's entry would silently inherit every
		// field it omits from whatever entry sat at its position underneath — cto-review picking
		// up another role's model and cadence. A layer that names a list replaces it whole.
		Roles     *[]Role       `json:"roles"`
		Levels    *[]Complexity `json:"levels"`
		Providers *[]Provider   `json:"providers"`
	}{plain: (*plain)(c)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	if aux.Interval != nil {
		d, err := time.ParseDuration(*aux.Interval)
		if err != nil {
			return fmt.Errorf("interval %q is not a duration: use 30s, 2m, 1h", *aux.Interval)
		}
		c.Interval = d
	}
	if aux.Roles != nil {
		c.Roles = *aux.Roles
	}
	if aux.Levels != nil {
		c.Levels = *aux.Levels
	}
	if aux.Providers != nil {
		c.Providers = *aux.Providers
	}
	// Upper-cased at the decode edge and not only in validate: save() diffs a config against a base
	// built through this decoder, and a base left as typed froze a defaults' lowercase `approved`
	// into every repo block on any save — killing that key's inheritance in silence.
	c.Approved = strings.ToUpper(c.Approved)
	return nil
}

func durationText(d time.Duration) string {
	if d == 0 {
		return ""
	}
	return d.String()
}

// A provider with no `enabled` key is ON. Absent means nobody asked to switch it off, and somebody
// wrote the block down on purpose — the same answer the TOML parser gave, kept here so a config
// converted from one to the other does not quietly stop routing. A Provider built in Go rather than
// decoded is still off unless it says so: the default lives in the decoder, which is why the tests
// construct providers with the field set.
func (p *Provider) UnmarshalJSON(data []byte) error {
	type plain Provider
	aux := struct {
		*plain
		Enabled *bool `json:"enabled"`
	}{plain: (*plain)(p)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	p.Enabled = aux.Enabled == nil || *aux.Enabled
	return nil
}

// ─── writing ─────────────────────────────────────────────────────────────────────────────────────

// Save stores this config as the repo's block, keeping only what it does not already inherit.
//
// The diff is not a tidiness: a client sends back the config it was given, which is every value
// RESOLVED through the layers, and storing that whole answer would freeze forty inherited values
// into the repo's block on the first save from the settings window. The inheritance would still be
// there in the file and mean nothing — a change to `defaults` would stop reaching the repo that
// silently copied it.
func (c *Config) Save(root string) error {
	_, err := c.save(root)
	return err
}

// save answers with the written file's mtime, read before the flock is released: a stat taken
// after the unlock can land on another daemon's save and hand the caller a stamp that absorbs it.
func (c *Config) save(root string) (time.Time, error) {
	if err := c.validate(StorePath()); err != nil {
		return time.Time{}, err
	}
	unlock, err := lockStore()
	if err != nil {
		return time.Time{}, err
	}
	defer unlock()

	s, err := readStore()
	if err != nil {
		return time.Time{}, err
	}
	base, err := layered(s.Defaults, nil)
	if err != nil {
		return time.Time{}, err
	}
	block, err := onlyWhatDiffers(c, base)
	if err != nil {
		return time.Time{}, err
	}
	// The saved repo's block is the one block rebuilt from this build's Config rather than carried
	// raw, so a key a newer telar wrote into it would vanish on an older daemon's save — right
	// after warnUnknownKeys promised it changes nothing. Only what this build cannot rebuild is
	// carried; every key it knows, the diff decides.
	carryUnknownKeys(block, s.Repos[root])
	body, err := json.Marshal(block)
	if err != nil {
		return time.Time{}, err
	}
	// Read back through the same layers before anything is committed to disk. What must never
	// happen is a block that no longer means what the caller meant, found hours later by a daemon
	// nobody is watching.
	back, err := layered(s.Defaults, body)
	if err != nil {
		return time.Time{}, err
	}
	if changed, err := whatChanged(c, back); err != nil || len(changed) > 0 {
		return time.Time{}, fmt.Errorf("the config would not have survived being written to %s: %s "+
			"came back different. Nothing was saved", StorePath(), keysOf(changed))
	}
	s.Repos[root] = body
	return writeStore(s)
}

// markMigrated records that a repo's telar.toml has been converted, and the record outlives the
// block it came with — see store.Migrated for why deletion must not undo it.
func markMigrated(root string) error {
	unlock, err := lockStore()
	if err != nil {
		return err
	}
	defer unlock()
	s, err := readStore()
	if err != nil {
		return err
	}
	if s.Migrated == nil {
		s.Migrated = map[string]bool{}
	}
	s.Migrated[root] = true
	_, err = writeStore(s)
	return err
}

// The repo's identity is written even when it matches what it inherits: a block that says which
// GitHub repository it is about can be read on its own, and `repos` keyed by a path on this machine
// is not something to make anybody decode twice.
var alwaysWritten = map[string]bool{"repo": true}

func onlyWhatDiffers(full, base *Config) (map[string]json.RawMessage, error) {
	out, err := whatChanged(full, base)
	if err != nil {
		return nil, err
	}
	keep, err := fields(full)
	if err != nil {
		return nil, err
	}
	for k := range alwaysWritten {
		out[k] = keep[k]
	}
	return out, nil
}

// whatChanged is the same comparison with nothing forced into it, which is what the read-back gate
// needs: `repo` is written whether or not it differs, so asking that gate for "what differs" would
// have it report a difference on every save and refuse all of them.
func whatChanged(a, b *Config) (map[string]json.RawMessage, error) {
	x, err := fields(a)
	if err != nil {
		return nil, err
	}
	y, err := fields(b)
	if err != nil {
		return nil, err
	}
	out := map[string]json.RawMessage{}
	for k, v := range x {
		if !bytes.Equal(v, y[k]) {
			out[k] = v
		}
	}
	// `omitempty` makes a difference invisible from one side: a `note` deleted from a config drops
	// its key entirely, and a diff read only off the first map would report it as unchanged. The
	// decoder skips `null`, so what lands in the diff is the zero of the value's own JSON type —
	// the one thing that still overrides a layer that has a value.
	for k, v := range y {
		if _, named := x[k]; !named {
			out[k] = emptied(v)
		}
	}
	return out, nil
}

func emptied(v json.RawMessage) json.RawMessage {
	v = bytes.TrimSpace(v)
	if len(v) == 0 {
		return json.RawMessage("null")
	}
	switch v[0] {
	case '"':
		return json.RawMessage(`""`)
	case '[':
		return json.RawMessage(`[]`)
	case '{':
		return json.RawMessage(`{}`)
	case 't', 'f':
		return json.RawMessage(`false`)
	default:
		return json.RawMessage(`0`)
	}
}

func fields(c *Config) (map[string]json.RawMessage, error) {
	data, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	var out map[string]json.RawMessage
	return out, json.Unmarshal(data, &out)
}

func keysOf(m map[string]json.RawMessage) string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return fmt.Sprint(ks)
}

func writeStore(s *store) (time.Time, error) {
	// The version rides through as it was read, never forced down to this build's: a file ahead of
	// this telar carries decisions only the newer one understands, and rewriting it as version 1
	// would tell that telar its own format is gone.
	if s.Version > storeVersion {
		return time.Time{}, fmt.Errorf("%s is version %d and this telar writes version %d: the file "+
			"belongs to a newer telar. Nothing was saved — save from the newer binary, or reinstall "+
			"telar here first", StorePath(), s.Version, storeVersion)
	}
	body, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return time.Time{}, err
	}
	path := StorePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return time.Time{}, fmt.Errorf("cannot prepare %s: %w", filepath.Dir(path), err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(body, '\n'), 0o600); err != nil {
		return time.Time{}, fmt.Errorf("cannot write %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return time.Time{}, err
	}
	fi, err := os.Stat(path)
	if err != nil {
		return time.Time{}, fmt.Errorf("wrote %s but cannot read its time back: %w", path, err)
	}
	return fi.ModTime(), nil
}

// One file, one daemon per repository, and all of them writing to it. The lock is a separate file
// rather than the config itself: the write is a rename, so a lock held on the old inode would
// protect nothing the moment the first save landed.
func lockStore() (func(), error) {
	path := filepath.Join(home(), ".telar", "config.lock")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("cannot prepare %s: %w", filepath.Dir(path), err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("cannot open %s: %w", path, err)
	}
	done := make(chan error, 1)
	go func() { done <- syscall.Flock(int(f.Fd()), syscall.LOCK_EX) }()
	select {
	case err := <-done:
		if err != nil {
			f.Close()
			return nil, fmt.Errorf("cannot lock %s: %w", path, err)
		}
	case <-time.After(5 * time.Second):
		f.Close()
		return nil, fmt.Errorf("%s has been held for 5s by another telar. Nothing was saved", path)
	}
	return func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}

// keepNotes puts back every note the caller did not send one for. It is the same rule that keeps a
// window older than `providers` from deleting the block — generalised, because the notes are now
// the part of a config that cannot be reconstructed from anywhere else.
//
// A client that never learned about notes sends none, and reading that as "delete them" would trade
// a repository's whole operating memory —every incident that bought a limit, every deliberate
// exception— for one save about the interval. So an empty note is always "unchanged", and never
// "remove it": erasing one is done where it is written, which is the only place it is deliberate.
//
// Matched by identity and not by position: a window that reorders the roles or drops one is
// changing the config, and a note that followed a position would end up explaining another role.
func keepNotes(fresh, current *Config) {
	if fresh.Note == "" {
		fresh.Note = current.Note
	}
	roles := map[string]string{}
	for _, r := range current.Roles {
		roles[r.Name] = r.Note
	}
	for i := range fresh.Roles {
		if fresh.Roles[i].Note == "" {
			fresh.Roles[i].Note = roles[fresh.Roles[i].Name]
		}
	}
	levels := map[string]string{}
	for _, l := range current.Levels {
		levels[l.Label] = l.Note
	}
	for i := range fresh.Levels {
		if fresh.Levels[i].Note == "" {
			fresh.Levels[i].Note = levels[fresh.Levels[i].Label]
		}
	}
	providers := map[string]string{}
	for _, p := range current.Providers {
		providers[p.Prefix] = p.Note
	}
	for i := range fresh.Providers {
		if fresh.Providers[i].Note == "" {
			fresh.Providers[i].Note = providers[fresh.Providers[i].Prefix]
		}
	}
}
