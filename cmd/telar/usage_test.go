package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// One assistant line as Claude Code writes it. The usage of a message is repeated across its lines
// and grows until the last of them: that is the whole reason `since` exists, and every case here
// leans on it.
func assistantLine(at time.Time, id, model string, in, write, read, out int64) string {
	return fmt.Sprintf(`{"type":"assistant","cwd":%q,"gitBranch":"claude/issue-1","timestamp":%q,`+
		`"message":{"id":%q,"model":%q,"usage":{"input_tokens":%d,`+
		`"cache_creation_input_tokens":%d,"cache_read_input_tokens":%d,"output_tokens":%d,`+
		`"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":%d}}}}`+"\n",
		"/work/repo", at.UTC().Format(time.RFC3339), id, model, in, write, read, out, write)
}

// The daemon's own answer about its machine, for a test that owns exactly one directory.
func owners(cwd string) usageOwners {
	return usageOwners{paths: map[string]string{cwd: "here"}, repo: "repo"}
}

func transcript(t *testing.T, lines ...string) (*usageStore, string, string) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", root)
	dir := filepath.Join(root, "projects", "-work-repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "session.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "")), 0o644); err != nil {
		t.Fatal(err)
	}
	return newUsageStore(), path, "/work/repo"
}

// The line count is not the message count and the sum of the lines is not the cost. A message
// written over four lines used to be counted four times, at up to four times the tokens.
func TestAMessageIsCountedOnceHoweverManyLinesItTakes(t *testing.T) {
	now := time.Now().Add(-time.Minute)
	u, _, cwd := transcript(t,
		assistantLine(now, "msg-1", "claude-opus-5", 10, 1000, 50_000, 100),
		assistantLine(now, "msg-1", "claude-opus-5", 10, 1000, 50_000, 400),
		assistantLine(now, "msg-1", "claude-opus-5", 10, 1000, 50_000, 900),
		assistantLine(now, "msg-2", "claude-opus-5", 10, 0, 60_000, 200),
	)
	u.scan(owners(cwd))
	got := u.report(time.Now(), "")

	if got.Total.Output != 1100 {
		t.Errorf("output = %d, want 1100 (900 for the message that grew, 200 for the next)", got.Total.Output)
	}
	if got.Total.CacheRead != 110_000 {
		t.Errorf("cache read = %d, want 110000: one read per message, not one per line", got.Total.CacheRead)
	}
	if got.Total.Messages != 2 {
		t.Errorf("messages = %d, want 2", got.Total.Messages)
	}
}

// The message being written when a pass ends is finished during the next one. Its earlier lines are
// already counted, so the second pass may only add the difference — and a run of telar that read a
// transcript twice must land on the same totals as one that read it once.
func TestASecondPassAddsOnlyWhatGrew(t *testing.T) {
	now := time.Now().Add(-time.Minute)
	u, path, cwd := transcript(t,
		assistantLine(now, "msg-1", "claude-opus-5", 0, 0, 20_000, 300),
	)
	owners := owners(cwd)
	u.scan(owners)

	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(assistantLine(now, "msg-1", "claude-opus-5", 0, 0, 20_000, 950)); err != nil {
		t.Fatal(err)
	}
	f.Close()
	u.scan(owners)

	got := u.report(time.Now(), "")
	if got.Total.Output != 950 {
		t.Errorf("output = %d, want 950: the second pass adds the growth, not the whole message again", got.Total.Output)
	}
	if got.Total.CacheRead != 20_000 {
		t.Errorf("cache read = %d, want 20000: the same message's context is not re-read by telar", got.Total.CacheRead)
	}
}

// Reading a transcript that has not moved must add nothing. Two passes over the same bytes —the
// follower's tick and the first report a client asks for— came back 58% high, which reads exactly
// like a bad week and sends somebody looking for a runaway agent that does not exist.
func TestReadingTheSameTranscriptAgainAddsNothing(t *testing.T) {
	now := time.Now().Add(-time.Minute)
	u, _, cwd := transcript(t,
		assistantLine(now, "msg-1", "claude-opus-5", 0, 5_000, 40_000, 700),
	)
	owners := owners(cwd)
	u.scan(owners)
	first := u.report(time.Now(), "").Total
	for i := 0; i < 3; i++ {
		u.scan(owners)
	}
	if got := u.report(time.Now(), "").Total; got != first {
		t.Errorf("after three more passes: %+v, want %+v", got, first)
	}
}

// The four things are billed at four different rates, and the whole point of the report is that the
// cheapest-looking one is the largest bill. Opus: $5/M in, $25/M out, 2× on an hour-long cache
// write, a tenth on a read.
func TestCostIsTheFourRatesAndNotTheTokenCount(t *testing.T) {
	now := time.Now().Add(-time.Minute)
	u, _, cwd := transcript(t,
		assistantLine(now, "msg-1", "claude-opus-5", 1_000_000, 1_000_000, 1_000_000, 1_000_000),
	)
	u.scan(owners(cwd))
	got := u.report(time.Now(), "")

	want := 5.0 + 10.0 + 0.5 + 25.0
	if diff := got.Total.Cost - want; diff > 0.001 || diff < -0.001 {
		t.Errorf("cost = %.3f, want %.3f", got.Total.Cost, want)
	}
	parts := map[string]float64{}
	for _, p := range got.ByPart {
		parts[p.Name] = p.Cost
	}
	if parts["cache read"] != 0.5 || parts["output"] != 25 {
		t.Errorf("parts = %v, want a cache read of 0.5 and an output of 25", parts)
	}
}

// A model telar has no price for is still work somebody paid for. Its tokens are counted and its
// cost is left at zero, and the report says so rather than quietly reading as cheaper.
func TestAnUnpricedModelIsCountedAndDeclared(t *testing.T) {
	now := time.Now().Add(-time.Minute)
	u, _, cwd := transcript(t,
		assistantLine(now, "msg-1", "claude-something-9", 0, 0, 1_000_000, 1000),
	)
	u.scan(owners(cwd))
	got := u.report(time.Now(), "")

	if got.Total.CacheRead != 1_000_000 {
		t.Errorf("cache read = %d, want the tokens counted", got.Total.CacheRead)
	}
	if got.Total.Cost != 0 {
		t.Errorf("cost = %f, want 0: telar must not invent a rate", got.Total.Cost)
	}
	if len(got.Unpriced) != 1 || got.Unpriced[0] != "claude-something-9" {
		t.Errorf("unpriced = %v, want the model named", got.Unpriced)
	}
}

// Three kinds of session on one machine, and the answer comes from the transcript's own cwd: the
// directory name Claude Code derives from it flattens every character that is not a letter or a
// digit and cannot be turned back into a path.
func TestSourceIsTakenFromTheWorkingDirectory(t *testing.T) {
	owners := usageOwners{
		paths: map[string]string{"/repo": "here", "/worktrees/issue-1": "loop"},
		repo:  "repo",
	}
	for cwd, want := range map[string]string{
		"/repo":               "here",
		"/worktrees/issue-1":  "loop",
		"/somewhere/else":     "elsewhere",
		"/repo-but-not-quite": "elsewhere",
	} {
		if got := sourceOf(cwd, owners); got != want {
			t.Errorf("sourceOf(%q) = %q, want %q", cwd, got, want)
		}
	}
}

// A worktree is not a project of its own. The app keeps one per branch, so a loop that has opened
// forty of them would fill the list with forty entries and hide the one name they all belong to.
func TestAWorktreeReportsUnderItsRepository(t *testing.T) {
	owners := usageOwners{paths: map[string]string{"/repo/main": "here"}, repo: "telar"}
	for cwd, want := range map[string]string{
		"/repo/main": "telar",
		"/Users/x/.superconductor/worktrees/acme/claude-issue-306": "acme",
		"/Users/x/Projects/widgets":                                "widgets",
		"/Users/x/worktrees/gizmo":                                 "gizmo",
	} {
		if got := projectOf(cwd, owners); got != want {
			t.Errorf("projectOf(%q) = %q, want %q", cwd, got, want)
		}
	}
}

// Sectioning by project cuts every figure and both timelines — and leaves the catalogue whole, so
// there is somewhere to go back to. A list of one entry is a dead end.
func TestAReportCutToAProjectKeepsTheWholeCatalogue(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", root)
	now := time.Now().Add(-time.Minute)
	write := func(slug, cwd, id string, out int64) {
		t.Helper()
		dir := filepath.Join(root, "projects", slug)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		line := strings.Replace(assistantLine(now, id, "claude-opus-5", 0, 0, 100_000, out),
			`"cwd":"/work/repo"`, `"cwd":`+fmt.Sprintf("%q", cwd), 1)
		if err := os.WriteFile(filepath.Join(dir, id+".jsonl"), []byte(line), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("-work-alpha", "/work/alpha", "alpha-1", 1000)
	write("-work-beta", "/work/beta", "beta-1", 3000)

	u := newUsageStore()
	u.scan(usageOwners{paths: map[string]string{"/work/alpha": "here"}, repo: "alpha"})

	whole := u.report(time.Now(), "")
	if whole.Total.Output != 4000 {
		t.Fatalf("the whole machine wrote %d, want 4000", whole.Total.Output)
	}
	cut := u.report(time.Now(), "alpha")
	if cut.Total.Output != 1000 {
		t.Errorf("alpha wrote %d, want 1000", cut.Total.Output)
	}
	if cut.Project != "alpha" {
		t.Errorf("the report says it is %q, want alpha", cut.Project)
	}
	if len(cut.ByProject) != len(whole.ByProject) {
		t.Errorf("the catalogue lost entries when cut: %d, want %d",
			len(cut.ByProject), len(whole.ByProject))
	}
	spent := 0.0
	for _, p := range cut.Recent {
		spent += p.Cost
	}
	if spent != cut.Total.Cost {
		t.Errorf("the timeline totals %.4f and the figures %.4f: one of them is not cut", spent, cut.Total.Cost)
	}
	if len(cut.Live) != 1 || cut.Live[0].Project != "alpha" {
		t.Errorf("live = %v, want only alpha's session", cut.Live)
	}
}

// An hour with nothing in it is the loop asleep, and a timeline drawn from the buckets that happen
// to exist would show yesterday's spike sitting next to this morning's.
func TestTheTimelineKeepsItsEmptyBuckets(t *testing.T) {
	now := time.Now().Add(-time.Minute)
	u, _, cwd := transcript(t, assistantLine(now, "msg-1", "claude-opus-5", 0, 0, 1000, 10))
	u.scan(owners(cwd))
	got := u.report(time.Now(), "")

	if len(got.Recent) < int(usageFineFor/usageFine) {
		t.Errorf("recent has %d buckets, want the whole window", len(got.Recent))
	}
	spent := 0
	for _, p := range got.Recent {
		if p.Cost > 0 {
			spent++
		}
	}
	if spent != 1 {
		t.Errorf("%d buckets carry a cost, want exactly the one that was worked in", spent)
	}
}

// The tokens of a message were already counted once however many lines it took; its dollars were
// not. Pricing the running total on every line charged a three-line message three times over, so
// the tokens read right and the bill beside them read triple.
func TestCostIsCountedOnceHoweverManyLinesAMessageTakes(t *testing.T) {
	now := time.Now().Add(-time.Minute)
	u, _, cwd := transcript(t,
		assistantLine(now, "msg-1", "claude-opus-5", 0, 0, 0, 1_000_000),
		assistantLine(now, "msg-1", "claude-opus-5", 0, 0, 0, 2_000_000),
		assistantLine(now, "msg-1", "claude-opus-5", 0, 0, 0, 3_000_000),
	)
	u.scan(owners(cwd))
	got := u.report(time.Now(), "")

	if got.Total.Output != 3_000_000 {
		t.Errorf("output = %d, want 3000000", got.Total.Output)
	}
	// Three million output tokens at opus rates, and not one token more.
	if diff := got.Total.Cost - 75.0; diff > 0.001 || diff < -0.001 {
		t.Errorf("cost = %.2f, want 75.00: the message was priced more than once", got.Total.Cost)
	}
}

// A provider that bills peak and off-peak prices the same tokens two ways inside one day, so the
// rate has to come from each message's own timestamp. Averaged over the day, or taken from the hour
// the report was asked for, a night of work reads as a day of it.
func TestAClockBillingProviderIsPricedByTheHourItRanIn(t *testing.T) {
	day := time.Now().UTC().Add(-24 * time.Hour).Truncate(24 * time.Hour)
	peak, offPeak := day.Add(2*time.Hour), day.Add(12*time.Hour)
	if !peakAt(peak) || peakAt(offPeak) {
		t.Fatal("the fixture no longer straddles the peak window")
	}
	u, _, cwd := transcript(t,
		assistantLine(peak, "msg-1", "deepseek-v4-pro", 0, 0, 0, 1_000_000),
		assistantLine(offPeak, "msg-2", "deepseek-v4-pro", 0, 0, 0, 1_000_000),
	)
	u.scan(owners(cwd))
	got := u.report(time.Now(), "")

	// 3.96 at peak and half of it outside, rather than 7.92 or 3.96 for the pair.
	if diff := got.Total.Cost - 5.94; diff > 0.001 || diff < -0.001 {
		t.Errorf("cost = %.2f, want 5.94 (one million at peak plus one off-peak)", got.Total.Cost)
	}
}

// Nothing in a transcript records the endpoint a turn was served by — the model name is the only
// thing that does, which is why a routed role is configured by model and not by role.
func TestProvidersAreKeptApart(t *testing.T) {
	now := time.Now().Add(-time.Minute)
	u, _, cwd := transcript(t,
		assistantLine(now, "msg-1", "claude-opus-5", 0, 0, 0, 1_000_000),
		assistantLine(now, "msg-2", "deepseek-v4-pro", 0, 0, 0, 1_000_000),
	)
	u.scan(owners(cwd))
	got := u.report(time.Now(), "")

	by := map[string]float64{}
	for _, s := range got.ByProvider {
		by[s.Name] = s.Cost
	}
	if len(by) != 2 {
		t.Fatalf("by provider = %v, want anthropic and deepseek apart", by)
	}
	if diff := by["anthropic"] - 25.0; diff > 0.001 || diff < -0.001 {
		t.Errorf("anthropic = %.2f, want 25.00", by["anthropic"])
	}
	if by["deepseek"] >= by["anthropic"] || by["deepseek"] == 0 {
		t.Errorf("deepseek = %.2f, want a fraction of anthropic's %.2f", by["deepseek"], by["anthropic"])
	}
}
