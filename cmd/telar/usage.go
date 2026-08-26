package main

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// What the loop is spending, read from the only place it is written down: the transcripts Claude
// Code keeps of every session on this machine. Nothing else knows — the app reports agents and
// diffs, GitHub reports commits, and neither of them has ever seen a token.
//
// It is measured here rather than left to a human with a spreadsheet because the number that runs
// the quota out is not the one anybody watches. What an agent WRITES is a seventh of the bill; the
// rest is the conversation it re-reads on every single tool call, and that is invisible from
// outside the session — a turn that reads forty files looks exactly like a turn that reads one.

// ─── what a client is answered with ──────────────────────────────────────────────────────────────

// UsageTotals is the four ways a token is billed, kept apart because they are priced apart: an
// input token is the full rate, a cache write 1.25× or 2× depending on how long it is kept, and a
// cache read a tenth. Summing them into "tokens" is what makes a bill impossible to explain.
type UsageTotals struct {
	Input      int64 `json:"input"`
	CacheWrite int64 `json:"cache_write"`
	CacheRead  int64 `json:"cache_read"`
	Output     int64 `json:"output"`
	Messages   int   `json:"messages"`
	// At the published list prices, in dollars. Not a bill: a plan is not billed per token, and this
	// is the same measure Anthropic's own session budgets use to decide when a session has had
	// enough — a number that is comparable across models, which token counts are not.
	Cost float64 `json:"cost"`
}

func (t *UsageTotals) add(o UsageTotals) {
	t.Input += o.Input
	t.CacheWrite += o.CacheWrite
	t.CacheRead += o.CacheRead
	t.Output += o.Output
	t.Messages += o.Messages
	t.Cost += o.Cost
}

// UsageSlice is one named share of the whole: a model, a source, a project. The name is the client's
// to lay out and never a sentence.
type UsageSlice struct {
	Name string `json:"name"`
	UsageTotals
}

// UsagePoint is one bucket of the timeline. `At` is the START of the bucket, so a client draws it as
// a bar from there to the next one rather than as a point in the middle of nothing.
type UsagePoint struct {
	At time.Time `json:"at"`
	UsageTotals
}

// UsageSession is one transcript that has moved lately: what it is spending, and how big the
// conversation it re-reads has become. Context is the one number that predicts the next hour of
// spend — a session at 800k pays sixteen times what the same work costs at 50k, per tool call, for
// the rest of its life.
type UsageSession struct {
	ID string `json:"id"`
	// The directory it is working in, which is the worktree and not the repository.
	Label string `json:"label"`
	// The repository that worktree belongs to: what a report is sectioned by — see projectOf.
	Project string `json:"project"`
	Branch  string `json:"branch,omitempty"`
	// loop | here | elsewhere — see sourceOf.
	Source   string    `json:"source"`
	Model    string    `json:"model"`
	Subagent bool      `json:"subagent"`
	Context  int64     `json:"context"`
	Since    time.Time `json:"since"`
	Last     time.Time `json:"last"`
	UsageTotals
}

// UsagePrice is what the report was costed with. It rides along so a client can say where its
// number came from, and so a rate that has moved is visible instead of quietly wrong.
type UsagePrice struct {
	Model    string `json:"model"`
	Provider string `json:"provider"`
	// Dollars per million. `Input` and `Output` are the PEAK rates for a provider that bills by the
	// clock, and the only rates for everyone else.
	Input  float64 `json:"input"`
	Output float64 `json:"output"`
	// The same two off-peak. Zero means one rate around the clock, which is every Anthropic model.
	OffPeakInput  float64 `json:"off_peak_input,omitempty"`
	OffPeakOutput float64 `json:"off_peak_output,omitempty"`
}

// ratesAt is what a million tokens cost at the instant the message was billed. A provider with no
// off-peak rate answers the same thing all day.
func (p UsagePrice) ratesAt(at time.Time) (in, out float64) {
	if p.OffPeakInput == 0 || peakAt(at) {
		return p.Input, p.Output
	}
	return p.OffPeakInput, p.OffPeakOutput
}

// The hours a clock-billing provider charges full price, in UTC. DeepSeek's, and the reason the
// cost of a message is worked out from its own timestamp as the transcripts are read rather than
// from the totals afterwards: the same thousand tokens are priced two ways inside one day.
func peakAt(at time.Time) bool {
	h := at.UTC().Hour()
	return (h >= 1 && h < 4) || (h >= 6 && h < 10)
}

type UsageReport struct {
	At time.Time `json:"at"`
	// The project everything below is cut to, and "" for the whole machine. `ByProject` is the one
	// thing a cut report does NOT filter: it is the catalogue a client sections by, and a list of one
	// entry would leave nowhere to go back to.
	Project string `json:"project,omitempty"`
	// The oldest instant any of this covers. Everything older has been let go — see the retentions.
	Since  time.Time `json:"since"`
	ReadAt time.Time `json:"read_at"`
	// Still reading the transcripts for the first time. The totals below are real but partial, and a
	// client that says so spares somebody the conclusion that their week was free.
	Warming bool `json:"warming"`
	Files   int  `json:"files"`

	// Five-minute buckets over the last twelve hours: the live one.
	Recent []UsagePoint `json:"recent"`
	// Daily buckets over the last thirty: the trend, and the only view that answers "is this week
	// worse than last".
	Daily []UsagePoint `json:"daily"`

	Today  UsageTotals `json:"today"`
	Window UsageTotals `json:"window"`
	Total  UsageTotals `json:"total"`

	// Where the money went, in the three cuts that lead somewhere: which model, whose work, and —
	// the one nobody expects — which of the four billed things.
	ByModel  []UsageSlice `json:"by_model"`
	BySource []UsageSlice `json:"by_source"`
	ByPart   []UsageSlice `json:"by_part"`
	// Whose endpoint served it. One entry on a loop that has only ever talked to Anthropic, and the
	// answer to "did moving the implementing roles somewhere cheaper actually work" on one that has
	// not.
	ByProvider []UsageSlice `json:"by_provider"`
	ByProject  []UsageSlice `json:"by_project"`

	Live []UsageSession `json:"live"`

	Prices []UsagePrice `json:"prices"`
	// The models seen that carry no price. They are counted in the token totals and contribute
	// nothing to the cost, so a report where this is not empty is understating itself and says so.
	Unpriced []string `json:"unpriced"`
}

// ─── the prices ──────────────────────────────────────────────────────────────────────────────────

// Dollars per million tokens, as published. Matched by prefix so a dated id — Claude Code writes
// `claude-haiku-4-5-20251001` — is still priced by the model it names.
//
// The cache multipliers are not here because they are not per-model: a write is 1.25× the input
// rate at the five-minute TTL and 2× at the hour, and a read is 0.1× everywhere. Claude Code writes
// at the hour, and the transcript says which was used per message, so the two are told apart from
// the record rather than assumed.
var usagePrices = []UsagePrice{
	{Model: "claude-fable-5", Provider: "anthropic", Input: 10, Output: 50},
	{Model: "claude-mythos-5", Provider: "anthropic", Input: 10, Output: 50},
	{Model: "claude-opus-5", Provider: "anthropic", Input: 5, Output: 25},
	{Model: "claude-opus-4-8", Provider: "anthropic", Input: 5, Output: 25},
	{Model: "claude-opus-4-7", Provider: "anthropic", Input: 5, Output: 25},
	{Model: "claude-opus-4-6", Provider: "anthropic", Input: 5, Output: 25},
	{Model: "claude-opus-4-5", Provider: "anthropic", Input: 5, Output: 25},
	{Model: "claude-sonnet-5", Provider: "anthropic", Input: 3, Output: 15},
	{Model: "claude-sonnet-4-6", Provider: "anthropic", Input: 3, Output: 15},
	{Model: "claude-sonnet-4-5", Provider: "anthropic", Input: 3, Output: 15},
	{Model: "claude-haiku-4-5", Provider: "anthropic", Input: 1, Output: 5},

	// Peak first, off-peak second: half price outside 01:00–04:00 and 06:00–10:00 UTC. These are the
	// rates from 2026-08-16, when DeepSeek replaced one flat price with the two.
	{Model: "deepseek-v4-pro", Provider: "deepseek",
		Input: 1.32, Output: 3.96, OffPeakInput: 0.66, OffPeakOutput: 1.98},
	{Model: "deepseek-v4-flash", Provider: "deepseek",
		Input: 0.44, Output: 1.32, OffPeakInput: 0.22, OffPeakOutput: 0.66},
}

// What a provider charges for the cache, as multiples of its own input rate. Not per-model on any
// of them, which is why it is not in the table above.
//
// Anthropic: a write is 1.25× at the five-minute TTL and 2× at the hour, a read a tenth. Claude Code
// writes at the hour, and the transcript says which per message, so the two are told apart from the
// record rather than assumed.
//
// DeepSeek: nothing is charged to WRITE — it caches by prefix on its own, with nothing to ask for —
// and a hit is about a thirtieth of a miss. Its Anthropic-compatible endpoint ignores `cache_control`
// entirely, so a turn that reports no cache at all is reporting the truth and is priced as the full
// input it was.
var providerCache = map[string]struct{ read, write5m, writeHour float64 }{
	"anthropic": {0.10, 1.25, 2.00},
	"deepseek":  {0.033, 0, 0},
}

func priceOf(model string) (UsagePrice, bool) {
	for _, p := range usagePrices {
		if strings.HasPrefix(model, p.Model) {
			return p, true
		}
	}
	return UsagePrice{}, false
}

// The families above, for the models inside them that have no price yet. A report that cannot cost
// a turn can still say whose endpoint it went to, and a model released this morning should not open
// a provider of its own in the breakdown.
var providerFamilies = map[string]string{"claude": "anthropic", "deepseek": "deepseek"}

func providerOf(model string) string {
	if p, known := priceOf(model); known {
		return p.Provider
	}
	family, _, _ := strings.Cut(model, "-")
	return providerFamilies[family]
}

// ─── reading the transcripts ─────────────────────────────────────────────────────────────────────

const (
	usageFine      = 5 * time.Minute
	usageFineFor   = 12 * time.Hour
	usageCoarse    = 24 * time.Hour
	usageCoarseFor = 30 * 24 * time.Hour
	// How long a transcript with nothing new in it still counts as live. A turn is a tool call every
	// few seconds, and a session between turns is not one that has finished.
	usageLiveFor = 10 * time.Minute
	usagePace    = 20 * time.Second
)

// usageKey is one cell of the histogram. Both series carry the project: a report can be cut to one,
// and a timeline that could not be cut would leave the twelve-hour view describing the whole
// machine while every figure above it described one repository.
type usageKey struct {
	at       int64
	model    string
	provider string
	source   string
	project  string
}

// usageCost is one cell's cost, kept apart by billed part. The four are summed as the messages are
// read rather than worked out from the token totals afterwards, because a rate can change between
// two messages that land in the same bucket: a provider billing peak and off-peak prices the same
// thousand tokens two ways inside one day, and a daily bucket cannot say which half they fell in.
type usageCost struct{ input, cacheWrite, cacheRead, output float64 }

func (c *usageCost) add(o usageCost) {
	c.input += o.input
	c.cacheWrite += o.cacheWrite
	c.cacheRead += o.cacheRead
	c.output += o.output
}

func (c usageCost) total() float64 { return c.input + c.cacheWrite + c.cacheRead + c.output }

// fileMark is how far one transcript has been read, and the one thing that makes a second pass
// cheap. `applied` is what has already been counted for the message being written: Claude Code
// writes one content block per line and repeats the message id across them, with the usage growing
// until the last line carries the whole message's. Counting each line would be several times the
// truth, and consolidating at the end of a message cannot work when the message is still being
// written between two passes — so each line adds the DIFFERENCE, which is right whether the message
// finishes in this pass, the next one, or never.
type fileMark struct {
	size    int64
	offset  int64
	lastID  string
	applied UsageTotals
	session UsageSession
}

type usageStore struct {
	// Held for the whole of a pass, and never while answering. Two passes at once —the follower's
	// tick and the first `usage` a client asks for— read the same file from the same offset and both
	// count what they find: the totals came back 58% high, which reads exactly like a bad week.
	pass sync.Mutex

	mu     sync.Mutex
	marks  map[string]*fileMark
	fine   map[usageKey]*UsageTotals
	coarse map[usageKey]*UsageTotals
	// The daily cells' cost, split by billed part — what `parts` is summed from.
	split map[usageKey]*usageCost

	readAt   time.Time
	files    int
	warming  bool
	unpriced map[string]bool
}

func newUsageStore() *usageStore {
	return &usageStore{
		marks:    map[string]*fileMark{},
		fine:     map[usageKey]*UsageTotals{},
		coarse:   map[usageKey]*UsageTotals{},
		split:    map[usageKey]*usageCost{},
		unpriced: map[string]bool{},
		warming:  true,
	}
}

// followUsage keeps the store current for as long as the daemon runs. The first pass reads every
// transcript written inside the retention window, which is the expensive one and happens once; every
// pass after it is a stat per file and a read of whatever was appended. Nothing is written to disk:
// a restart pays that first pass again, which is seconds, and the alternative is a second copy of
// the numbers that can disagree with the transcripts they came from.
func (d *Daemon) followUsage() {
	d.usage.scan(d.worktreeOwners())
	tick := time.NewTicker(usagePace)
	defer tick.Stop()
	for {
		select {
		case <-d.stop:
			return
		case <-tick.C:
			d.usage.scan(d.worktreeOwners())
		}
	}
}

// usageOwners is what this daemon knows about its own machine: which paths on it belong to this
// repository, and the name they all report under.
type usageOwners struct {
	paths map[string]string
	repo  string
}

// worktreeOwners is how a session is told from a run: the primary worktree is where a human works,
// every other worktree of this repository is the loop's, and anything else on this machine is
// another repository's business. It is asked of git rather than pattern-matched on the path — the
// app puts its worktrees wherever it likes, and a run in one of them is still this repo's.
func (d *Daemon) worktreeOwners() usageOwners {
	cfg := d.config()
	owners := usageOwners{paths: map[string]string{}, repo: filepath.Base(realPath(cfg.Root))}
	for path := range branchesByPath(cfg.Root) {
		owners.paths[path] = "loop"
	}
	owners.paths[realPath(cfg.Root)] = "here"
	return owners
}

// usageReport answers with what has been read, and reads it first when nothing has. The ephemeral
// daemon that answers with the loop stopped has no follower behind it, and an empty report there
// would say the week cost nothing.
// project is "" for the whole machine, or the name of one of `by_project`'s entries. The catalogue
// travels in every report whichever is asked for, so a client can section by project without
// needing a second question first.
func (d *Daemon) usageReport(project string) UsageReport {
	store := d.usage
	if store == nil {
		store = newUsageStore()
	}
	if store.cold() {
		store.scan(d.worktreeOwners())
	}
	return store.report(time.Now(), project)
}

func (u *usageStore) cold() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.readAt.IsZero()
}

func (u *usageStore) scan(owners usageOwners) {
	root := claudeProjects()
	if root == "" {
		return
	}
	u.pass.Lock()
	defer u.pass.Unlock()
	now := time.Now()
	cutoff := now.Add(-usageCoarseFor)

	u.mu.Lock()
	known := make(map[string]*fileMark, len(u.marks))
	for k, v := range u.marks {
		known[k] = v
	}
	u.mu.Unlock()

	seen := 0
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".jsonl") {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return nil
		}
		seen++
		mark := known[path]
		// A transcript nothing has touched since the retention window opened has nothing left to
		// contribute, and there are thousands of them: skipping before the open is what keeps a pass
		// to a stat per file.
		if mark == nil && info.ModTime().Before(cutoff) {
			return nil
		}
		if mark != nil && info.Size() == mark.size {
			return nil
		}
		u.read(path, info, owners, cutoff)
		return nil
	})

	u.mu.Lock()
	u.readAt = now
	u.files = seen
	u.warming = false
	u.prune(now)
	u.mu.Unlock()
}

// read takes the part of one transcript that has not been read yet. Whole lines only: the file is
// appended to while it is read, and half a line of JSON is a line that has not finished being
// written, not an error.
func (u *usageStore) read(path string, info os.FileInfo, owners usageOwners, cutoff time.Time) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	u.mu.Lock()
	mark := u.marks[path]
	if mark == nil {
		mark = &fileMark{session: UsageSession{ID: sessionOf(path), Subagent: isSubagent(path)}}
		u.marks[path] = mark
	}
	local := *mark
	u.mu.Unlock()

	// Shorter than what was read: this is not the same file any more, so everything counted from it
	// came from a file that is gone and it is read again from the top.
	if info.Size() < local.offset {
		local.offset, local.lastID, local.applied = 0, "", UsageTotals{}
	}
	if _, err := f.Seek(local.offset, io.SeekStart); err != nil {
		return
	}

	var batch []struct {
		key usageKey
		t   UsageTotals
		c   usageCost
	}
	counted := local.lastID != ""
	reader := bufio.NewReader(f)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			break
		}
		local.offset += int64(len(line))
		entry, ok := parseUsageLine(line)
		if !ok {
			continue
		}
		if entry.at.Before(cutoff) {
			continue
		}

		if entry.id != local.lastID {
			local.lastID = entry.id
			local.applied = UsageTotals{}
			counted = false
		}
		delta := entry.totals.since(local.applied)
		local.applied = entry.totals
		if delta.empty() {
			continue
		}
		// One message, counted on the first line of it that carries anything. A count per line would
		// be the same overcount the tokens used to have, and a count per id would miss the message
		// that spans two passes.
		if !counted {
			delta.Messages, counted = 1, true
		}

		local.session.Model = entry.model
		local.session.Last = entry.at
		if local.session.Since.IsZero() {
			local.session.Since = entry.at
		}
		if entry.branch != "" {
			local.session.Branch = entry.branch
		}
		if entry.cwd != "" {
			local.session.Label = filepath.Base(entry.cwd)
			local.session.Source = sourceOf(entry.cwd, owners)
			local.session.Project = projectOf(entry.cwd, owners)
		}
		// The size of the conversation as the model sees it, which is what the next tool call will
		// be charged for. Read off the message rather than accumulated: it is a fact of that request.
		local.session.Context = entry.context

		split := u.cost(entry, delta)
		delta.Cost = split.total()
		batch = append(batch, struct {
			key usageKey
			t   UsageTotals
			c   usageCost
		}{usageKey{model: entry.model, provider: providerOf(entry.model),
			source: local.session.Source, project: local.session.Project,
			at: entry.at.Unix()}, delta, split})
	}
	local.size = info.Size()

	u.mu.Lock()
	defer u.mu.Unlock()
	// Checked BEFORE anything is added: a pass that has been overtaken has already read those bytes
	// under another mark, and adding them first and dropping the mark afterwards counts them twice.
	if held := u.marks[path]; held != nil && held.offset > local.offset {
		return
	}
	for _, b := range batch {
		local.session.UsageTotals.add(b.t)
		at := time.Unix(b.key.at, 0)
		fine, coarse := b.key, b.key
		fine.at = bucketOf(at, usageFine).Unix()
		coarse.at = bucketOf(at, usageCoarse).Unix()
		into(u.fine, fine, b.t)
		into(u.coarse, coarse, b.t)
		cell := u.split[coarse]
		if cell == nil {
			cell = &usageCost{}
			u.split[coarse] = cell
		}
		cell.add(b.c)
	}
	u.marks[path] = &local
}

func into[K comparable](m map[K]*UsageTotals, k K, t UsageTotals) {
	cell := m[k]
	if cell == nil {
		cell = &UsageTotals{}
		m[k] = cell
	}
	cell.add(t)
}

// prune lets go of what is older than each series keeps, and of the transcripts that have gone
// quiet: a machine accumulates thousands of them, and a mark per file is what a long-lived daemon
// would otherwise carry forever.
func (u *usageStore) prune(now time.Time) {
	fineCut := now.Add(-usageFineFor).Unix()
	for k := range u.fine {
		if k.at < fineCut {
			delete(u.fine, k)
		}
	}
	coarseCut := now.Add(-usageCoarseFor).Unix()
	for k := range u.coarse {
		if k.at < coarseCut {
			delete(u.coarse, k)
			delete(u.split, k)
		}
	}
	for path, mark := range u.marks {
		if !mark.session.Last.IsZero() && mark.session.Last.Unix() < coarseCut {
			delete(u.marks, path)
		}
	}
}

// cost is what this message's GROWTH costs, at the rates in force when it was billed.
//
// The delta and not the message's running total: Claude Code repeats a message's usage across its
// lines, growing until the last one carries the whole message's, so pricing the total on every line
// charged a four-line message four times over. That is the same overcount the token totals had
// before `since` existed, arriving by the other door — the tokens were right and the dollars were
// not, which is the harder half to notice.
func (u *usageStore) cost(e usageEntry, delta UsageTotals) usageCost {
	p, known := priceOf(e.model)
	if !known {
		if e.model != "" {
			u.unpriced[e.model] = true
		}
		return usageCost{}
	}
	cache := providerCache[p.Provider]
	in, out := p.ratesAt(e.at)
	perM := in / 1e6
	// Which TTL a write was at is only ever reported on the message's running total, so the growth
	// is split the way that total is. The two are the same number whenever the write does not grow
	// after the first line, which is every ordinary message.
	write5m, writeHour := float64(e.write5m), float64(e.writeHour)
	if whole := write5m + writeHour; whole > 0 {
		share := float64(delta.CacheWrite) / whole
		write5m, writeHour = write5m*share, writeHour*share
	}
	return usageCost{
		input:      float64(delta.Input) * perM,
		cacheWrite: (write5m*cache.write5m + writeHour*cache.writeHour) * perM,
		cacheRead:  float64(delta.CacheRead) * perM * cache.read,
		output:     float64(delta.Output) * out / 1e6,
	}
}

// ─── one line of a transcript ────────────────────────────────────────────────────────────────────

type usageEntry struct {
	id     string
	model  string
	cwd    string
	branch string
	at     time.Time
	totals UsageTotals
	// The two cache writes apart, because they are priced apart. Claude Code writes at the hour.
	write5m   int64
	writeHour int64
	context   int64
}

func parseUsageLine(line string) (usageEntry, bool) {
	if !strings.Contains(line, "\"usage\"") {
		return usageEntry{}, false
	}
	var raw struct {
		Type      string `json:"type"`
		Cwd       string `json:"cwd"`
		GitBranch string `json:"gitBranch"`
		Timestamp string `json:"timestamp"`
		Message   struct {
			ID    string `json:"id"`
			Model string `json:"model"`
			Usage struct {
				Input      int64 `json:"input_tokens"`
				CacheWrite int64 `json:"cache_creation_input_tokens"`
				CacheRead  int64 `json:"cache_read_input_tokens"`
				Output     int64 `json:"output_tokens"`
				Creation   struct {
					FiveMinute int64 `json:"ephemeral_5m_input_tokens"`
					Hour       int64 `json:"ephemeral_1h_input_tokens"`
				} `json:"cache_creation"`
			} `json:"usage"`
		} `json:"message"`
	}
	if json.Unmarshal([]byte(line), &raw) != nil || raw.Type != "assistant" {
		return usageEntry{}, false
	}
	u := raw.Message.Usage
	if u.Input == 0 && u.CacheWrite == 0 && u.CacheRead == 0 && u.Output == 0 {
		return usageEntry{}, false
	}
	at, err := time.Parse(time.RFC3339, raw.Timestamp)
	if err != nil {
		return usageEntry{}, false
	}
	e := usageEntry{
		id: raw.Message.ID, model: raw.Message.Model, cwd: raw.Cwd, branch: raw.GitBranch,
		at: at.UTC(), write5m: u.Creation.FiveMinute, writeHour: u.Creation.Hour,
		context: u.Input + u.CacheWrite + u.CacheRead,
		totals: UsageTotals{Input: u.Input, CacheWrite: u.CacheWrite,
			CacheRead: u.CacheRead, Output: u.Output},
	}
	// Builds before the split reported one cache-write number and nothing about its TTL. Priced at
	// the hour, which is what Claude Code asks for, rather than dropped.
	if e.write5m+e.writeHour == 0 {
		e.writeHour = u.CacheWrite
	}
	if e.id == "" {
		e.id = raw.Timestamp
	}
	return e, true
}

// since is what this line adds over what has already been counted for the same message. Never
// negative: a line arriving out of order must not undo what the message already cost.
func (t UsageTotals) since(applied UsageTotals) UsageTotals {
	grew := func(now, was int64) int64 {
		if now > was {
			return now - was
		}
		return 0
	}
	return UsageTotals{
		Input:      grew(t.Input, applied.Input),
		CacheWrite: grew(t.CacheWrite, applied.CacheWrite),
		CacheRead:  grew(t.CacheRead, applied.CacheRead),
		Output:     grew(t.Output, applied.Output),
	}
}

func (t UsageTotals) empty() bool {
	return t.Input == 0 && t.CacheWrite == 0 && t.CacheRead == 0 && t.Output == 0
}

// ─── where the transcripts are ───────────────────────────────────────────────────────────────────

func claudeProjects() string {
	root := os.Getenv("CLAUDE_CONFIG_DIR")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		root = filepath.Join(home, ".claude")
	}
	return filepath.Join(root, "projects")
}

func isSubagent(path string) bool { return filepath.Base(filepath.Dir(path)) == "subagents" }

func sessionOf(path string) string {
	name := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	if isSubagent(path) {
		return filepath.Base(filepath.Dir(filepath.Dir(path))) + "/" + name
	}
	return name
}

// The three kinds of session on one machine, and the only classification that answers the question
// somebody actually has: the loop's own agents, your hands in this repository, and everything else
// you were doing today. It is taken from the transcript's own `cwd` rather than from the directory
// name Claude Code derives from it — that name flattens every character that is not a letter or a
// digit, and cannot be turned back into a path.
func sourceOf(cwd string, owners usageOwners) string {
	if owner, ours := owners.paths[realPath(cwd)]; ours {
		return owner
	}
	return "elsewhere"
}

// What a report can be sectioned by, and it is the REPOSITORY rather than the directory: the app
// keeps a worktree per branch, so a loop that has opened forty of them would otherwise fill the
// list with forty entries and hide the one name they all belong to.
//
// This daemon's own paths answer exactly, from git. Everything else is read off the path, by the
// layout every worktree manager shares — `…/worktrees/<repo>/<branch>` — and falls back to the
// directory's own name, which is right for a repository somebody is simply working in.
func projectOf(cwd string, owners usageOwners) string {
	if _, ours := owners.paths[realPath(cwd)]; ours && owners.repo != "" {
		return owners.repo
	}
	parts := strings.Split(filepath.Clean(cwd), string(filepath.Separator))
	for i, part := range parts {
		if part == "worktrees" && i+1 < len(parts)-1 {
			return parts[i+1]
		}
	}
	return filepath.Base(cwd)
}

func bucketOf(t time.Time, size time.Duration) time.Time {
	return t.UTC().Truncate(size)
}

// ─── the report ──────────────────────────────────────────────────────────────────────────────────

func (u *usageStore) report(now time.Time, project string) UsageReport {
	u.mu.Lock()
	defer u.mu.Unlock()

	r := UsageReport{
		At: now.UTC(), Project: project, ReadAt: u.readAt.UTC(),
		Warming: u.warming, Files: u.files, Prices: usagePrices,
	}
	// Every cell of a cut report is the project's, so `Total` is summed from the cells rather than
	// carried alongside them: one running total per project is a second place for the same number to
	// be wrong in.
	mine := func(k usageKey) bool { return project == "" || k.project == project }

	models := map[string]*UsageTotals{}
	providers := map[string]*UsageTotals{}
	sources := map[string]*UsageTotals{}
	projects := map[string]*UsageTotals{}
	fine := map[int64]*UsageTotals{}
	daily := map[int64]*UsageTotals{}

	today := bucketOf(now, usageCoarse).Unix()
	for k, t := range u.coarse {
		// The catalogue is never cut: it is what a client sections by, and one entry leaves nowhere
		// to go back to.
		into(projects, k.project, *t)
		if !mine(k) {
			continue
		}
		into(daily, k.at, *t)
		into(models, k.model, *t)
		into(providers, k.provider, *t)
		into(sources, k.source, *t)
		r.Total.add(*t)
		if k.at == today {
			r.Today.add(*t)
		}
		if r.Since.IsZero() || k.at < r.Since.Unix() {
			r.Since = time.Unix(k.at, 0).UTC()
		}
	}
	for k, t := range u.fine {
		if !mine(k) {
			continue
		}
		into(fine, k.at, *t)
		r.Window.add(*t)
	}

	r.Recent = series(fine, now.Add(-usageFineFor), now, usageFine)
	r.Daily = series(daily, now.Add(-usageCoarseFor), now, usageCoarse)
	r.ByModel = shares(models)
	r.ByProvider = shares(providers)
	r.BySource = shares(sources)
	r.ByProject = shares(projects)
	r.ByPart = u.parts(project)
	r.Live = u.liveSessions(now, project)
	for model := range u.unpriced {
		r.Unpriced = append(r.Unpriced, model)
	}
	sort.Strings(r.Unpriced)
	if r.Unpriced == nil {
		r.Unpriced = []string{}
	}
	return r
}

// parts is the cut nobody expects and the only one that changes what you do about it: what the loop
// GENERATED against what it re-read to generate it. The cost of each is priced per model, so it is
// summed as the messages are read rather than derived from the totals here.
func (u *usageStore) parts(project string) []UsageSlice {
	var in, cw, cr, out UsageTotals
	for k, t := range u.coarse {
		if project != "" && k.project != project {
			continue
		}
		// Tokens from the histogram, dollars from what was worked out per message. An unpriced
		// model contributes the first and not the second, exactly as it does everywhere else —
		// dropping it from this cut entirely used to make the four parts add up to less than the
		// tokens above them, with nothing to say why.
		in.Input += t.Input
		cw.CacheWrite += t.CacheWrite
		cr.CacheRead += t.CacheRead
		out.Output += t.Output
		if c := u.split[k]; c != nil {
			in.Cost += c.input
			cw.Cost += c.cacheWrite
			cr.Cost += c.cacheRead
			out.Cost += c.output
		}
	}
	return []UsageSlice{
		{Name: "cache read", UsageTotals: cr},
		{Name: "cache write", UsageTotals: cw},
		{Name: "output", UsageTotals: out},
		{Name: "input", UsageTotals: in},
	}
}

// Every bucket in the window, including the empty ones. A timeline drawn from the buckets that
// happen to exist is a lie about the ones that do not: an hour with nothing in it is the loop
// asleep, and it has to be as visible as an hour on fire.
func series(cells map[int64]*UsageTotals, from, to time.Time, size time.Duration) []UsagePoint {
	out := []UsagePoint{}
	for at := bucketOf(from, size); !at.After(bucketOf(to, size)); at = at.Add(size) {
		p := UsagePoint{At: at}
		if cell := cells[at.Unix()]; cell != nil {
			p.UsageTotals = *cell
		}
		out = append(out, p)
	}
	return out
}

func shares(cells map[string]*UsageTotals) []UsageSlice {
	out := []UsageSlice{}
	for name, t := range cells {
		if name == "" {
			name = "unknown"
		}
		out = append(out, UsageSlice{Name: name, UsageTotals: *t})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Cost != out[j].Cost {
			return out[i].Cost > out[j].Cost
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func (u *usageStore) liveSessions(now time.Time, project string) []UsageSession {
	out := []UsageSession{}
	for _, mark := range u.marks {
		if now.Sub(mark.session.Last) > usageLiveFor {
			continue
		}
		if project != "" && mark.session.Project != project {
			continue
		}
		out = append(out, mark.session)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Cost != out[j].Cost {
			return out[i].Cost > out[j].Cost
		}
		return out[i].ID < out[j].ID
	})
	return out
}
