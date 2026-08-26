package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// ─── what you see ────────────────────────────────────────────────────────────────────────────────

func renderRuns(v Board) string {
	if len(v.Runs) == 0 && len(v.Foreign) == 0 {
		return "  no live runs\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "  %-24s %-16s %-30s %-14s %-24s %6s  %s\n",
		"ID", "ROLE", "BRANCH", "PHASE", "MODEL", "AGE", "LAST")
	for _, r := range v.Runs {
		fmt.Fprintf(&b, "  %-24s %-16s %-30s %-14s %-24s %6s  %s\n",
			clip(r.ID, 24), clip(r.Role, 16), clip(r.Branch, 30), clip(r.Phase, 14),
			clip(modelEffort(r.Model, r.Effort), 24), round(v.age(r)), clip(r.Event, 40))
	}
	// They hold their branch and their slot without this daemon knowing what they were asked to do:
	// the age and the role belong to whoever started them.
	for _, f := range v.Foreign {
		fmt.Fprintf(&b, "  %-24s %-16s %-30s %-14s %-24s %6s  %s\n",
			"—", "not ours", clip(f.Branch, 30), clip(f.Status, 14), "—", "—", whyForeign(f))
	}
	return b.String()
}

// What an agent was launched with, once the complexity scaling had its say. A dash is the honest
// answer for the two jobs that are not agents —`merge` and `ci`— and for a run recorded before telar
// wrote this down.
func modelEffort(model, effort string) string {
	switch {
	case model == "":
		return "—"
	case effort == "":
		return model
	}
	return model + " · " + effort
}

// The app reports an agent as `working` indefinitely when a turn ends without it noticing, and the
// row that says only "an agent holds this branch" is unreadable in the one case that matters: the
// work is DONE, the PR merged, and the branch is holding a slot for nothing.
func whyForeign(f Foreign) string {
	if f.Done {
		return fmt.Sprintf("PR #%d is %s: finished — freed its slot, prune will clear the worktree",
			f.PR, f.PRState)
	}
	if f.PR > 0 {
		return fmt.Sprintf("an agent in the app holds this branch · PR #%d", f.PR)
	}
	return "an agent in the app holds this branch"
}

func renderBoard(v Board) string {
	var b strings.Builder
	fmt.Fprintf(&b, "telar %s · %s · %s\n\n", v.Version, v.At.Format(time.RFC3339), v.Repo)
	// The board with the loop stopped is the same board, and it reads as work in progress: a queue,
	// PRs waiting for a review, limits — none of which anything is going to touch. It is answered by
	// the ephemeral daemon on purpose, so that `telar dry` and `telar status` work before you commit
	// to starting anything. Saying so is what keeps the two apart.
	if v.DaemonPID == 0 {
		b.WriteString("⚠️  no daemon: this is what telar WOULD do, not what it is doing. `telar up` to start it\n\n")
	}
	// A different sentence from the one above, for a different state: the daemon is there, it knows
	// all of this, and a human told it to stop launching. Both lines can be true at once — a pause
	// outlives the daemon that was asked for it.
	if v.Paused {
		fmt.Fprintf(&b, "⏸  paused%s: nothing is dispatched. `telar resume` starts the loop again\n\n",
			pausedFor(v))
	}
	// Not "it changed": the daemon reloads on its own. This only ever means the file cannot be
	// parsed, and the loop is going by the last config that could — which is worth a line, because
	// nothing else about the board looks any different.
	if v.StaleConfig {
		fmt.Fprintf(&b, "⚠️  the config cannot be run: %s\n"+
			"    still looping on the last config that worked. `telar config` prints it\n\n",
			orElse(v.ConfigError, "it does not parse"))
	}

	fmt.Fprintf(&b, "── runs (%d/%d)\n", len(v.Runs)+len(v.Foreign), v.MaxParallel)
	b.WriteString(renderRuns(v))
	b.WriteString("\n")

	// No ReadAt is a world nobody has managed to read yet. Falling through would measure the age
	// below from the zero time: a board claiming it read GitHub 2562047 hours ago.
	w := v.World
	switch {
	case w.ReadAt == nil && w.Err != "":
		fmt.Fprintf(&b, "── PRs\n  could not read them: %s\n\n", w.Err)
	case w.ReadAt == nil:
		b.WriteString("── PRs\n  not read yet\n\n")
	default:
		age := fmt.Sprintf(" · read %s ago", round(v.At.Sub(*w.ReadAt)))
		if w.Err != "" {
			age += " · last refresh failed"
		}
		fmt.Fprintf(&b, "── PRs%s\n", age)
		// A bare header over nothing reads as a section that failed to load. An empty repo is the
		// state telar spends most of a quiet afternoon in, and it deserves a sentence.
		if len(w.PRs) == 0 {
			b.WriteString("  none open\n")
		}
		for _, p := range w.PRs {
			verdictText := "no verdict"
			if p.Verdict != "" {
				verdictText = v.VerdictPrefix + " " + p.Verdict
				if p.Addressed {
					verdictText += " (addressed)"
				}
			}
			fmt.Fprintf(&b, "  #%-4d %-12s %-30s %s\n",
				p.Number, paintCI(p.CI), verdictText, clip(p.Title, 48))
		}
		fmt.Fprintf(&b, "\n  in flight: %d/%d\n\n", w.InFlight, v.MaxInFlight)
	}

	if w.ReadAt != nil {
		fmt.Fprintf(&b, "── queue: %d issue(s) labelled %s\n", len(w.Issues), v.ReadyLabel)
		// An empty queue over a backlog is not an empty repository: telling somebody to label an issue
		// without saying there are issues to label sends them to GitHub to find out how many.
		switch {
		case len(w.Issues) == 0 && len(w.Backlog) > 0:
			fmt.Fprintf(&b, "  nothing waiting: label one of the %d issue(s) below %s to queue it\n",
				len(w.Backlog), v.ReadyLabel)
		case len(w.Issues) == 0:
			b.WriteString("  nothing waiting: label an issue " + v.ReadyLabel + " to queue it\n")
		}
		for _, is := range w.Issues {
			// An unestimated issue is not an error —it runs on the role's own model— but it is the
			// one thing on this board a human can fix in ten seconds with `telar triage`.
			fmt.Fprintf(&b, "  #%-4d %-14s %s\n", is.Number, orElse(is.Size, "not sized"), clip(is.Title, 60))
		}
		b.WriteString("\n")
		b.WriteString(renderBacklog(w, v.ReadyLabel))
	}

	// A PR that spends its limits stops producing work entirely and sits here waiting for a human.
	// Nobody gets notified: you have to look at the board.
	for _, pair := range []struct {
		title string
		data  Counters
	}{
		{"CI fix attempts spent", v.Attempts},
		{"review rounds spent", v.Rounds},
	} {
		if len(pair.data.Spent) == 0 {
			continue
		}
		fmt.Fprintf(&b, "── %s (limit %d)\n", pair.title, pair.data.Limit)
		for _, c := range pair.data.Spent {
			warn := ""
			if c.Exhausted {
				warn = "  ⚠️  spent: waiting for a human"
			}
			fmt.Fprintf(&b, "  %-40s %d/%d%s\n", c.Branch, c.Count, pair.data.Limit, warn)
		}
		b.WriteString("\n")
	}

	b.WriteString("── cadences\n")
	if len(v.Cadences) == 0 {
		b.WriteString("  no role runs on a cadence\n")
	}
	for _, c := range v.Cadences {
		// Overdue is the whole reason this section is on the board: a cadence role that has not run
		// is work nothing else in the loop will do.
		due := ""
		if c.Overdue {
			due = "  · due"
		}
		fmt.Fprintf(&b, "  %-20s %-8s last: %s%s\n", c.Role, c.Every, orElse(c.Last, "never"), due)
	}
	b.WriteString("\n")

	b.WriteString("── sessions in super.engineering\n")
	if !v.SCAnswering {
		b.WriteString("  sc is not answering\n")
	}
	for _, s := range v.Sessions {
		// `attention` is how the app marks "waiting for permission or input": the state where an
		// agent looks idle but is actually stuck waiting for you.
		eye := ""
		if s.Attention != "" {
			eye = "  ⚠️  WAITING FOR YOU (" + s.Attention + ")"
		}
		fmt.Fprintf(&b, "  %-30s %-10s +%d/-%d%s\n",
			clip(s.Branch, 30), s.AgentStatus, s.Additions, s.Deletions, eye)
		for _, t := range s.Tabs {
			fmt.Fprintf(&b, "    · %-44s %s\n", clip(t.Title, 44), t.State)
		}
	}
	return b.String()
}

// The open issues the loop is not going to touch, grouped by what is holding each one back. Nothing
// is printed when there are none: the queue above has already said everything there is to say.
//
// The order is the dispatcher's own precedence, and a hold this build has no name for still gets a
// row — a client one version behind a daemon should be missing a heading, never an issue.
func renderBacklog(w World, readyLabel string) string {
	if len(w.Backlog) == 0 {
		return ""
	}
	rows := make([]BacklogIssue, len(w.Backlog))
	copy(rows, w.Backlog)
	sort.SliceStable(rows, func(i, j int) bool { return holdRank(rows[i].Hold) < holdRank(rows[j].Hold) })

	var b strings.Builder
	fmt.Fprintf(&b, "── backlog: %d issue(s) open and not labelled %s\n", len(rows), readyLabel)
	for _, is := range rows {
		fmt.Fprintf(&b, "  #%-4d %-14s %s\n", is.Number, is.Hold, clip(is.Title, 60))
	}
	b.WriteString("\n")
	return b.String()
}

func holdRank(hold string) int {
	for i, known := range backlogHolds {
		if known == hold {
			return i
		}
	}
	return len(backlogHolds)
}

// The config the daemon is actually running on, which is not always the file: a daemon reloads
// ~/.telar/config.json as it changes, and one it could not parse leaves the loop on the last
// config that worked. `telar config` is how you tell the two apart without reading a log — and it
// answers with the daemon stopped too, where it is simply the file.
func renderConfig(c *Config, fault string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n", StorePath())
	if fault != "" {
		fmt.Fprintf(&b, "⚠️  the file changed and cannot be run: %s\n"+
			"    the loop is still going by what is printed below. Fix it and telar picks it up on the next tick\n\n",
			fault)
	}
	fmt.Fprintf(&b, "  %-16s %s\n", "repo", c.Repo)
	fmt.Fprintf(&b, "  %-16s %s\n", "base", c.Base)
	fmt.Fprintf(&b, "  %-16s %s\n", "interval", c.Interval)
	fmt.Fprintf(&b, "  %-16s %d\n", "max_parallel", c.MaxParallel)
	fmt.Fprintf(&b, "  %-16s %d\n", "max_in_flight", c.MaxInFlight)
	fmt.Fprintf(&b, "  %-16s %s\n", "ui", c.UI)
	fmt.Fprintf(&b, "  %-16s %t\n", "count_main", c.CountMain)

	fmt.Fprintf(&b, "\n── limits\n  %-16s %d\n  %-16s %d\n",
		"ci_attempts", c.CIAttempts, "review_rounds", c.ReviewRounds)
	fmt.Fprintf(&b, "\n── ci\n  %-16s %s\n  %-16s %s\n  %-16s %t\n",
		"ci_cmd", orElse(c.CICmd, "(none: nothing publishes a status)"),
		"ci_context", c.CIContext, "ci_exclusive", c.CIExclusive)
	fmt.Fprintf(&b, "\n── labels\n  %-16s %s\n  %-16s %s\n",
		"ready_label", c.ReadyLabel, "request_label", c.RequestLabel)
	fmt.Fprintf(&b, "\n── verdict\n  %-16s %s\n  %-16s %s\n",
		"verdict_prefix", c.VerdictPrefix, "approved", c.Approved)

	// Only when there are any: this whole section is empty on a loop that has only ever talked to
	// Anthropic, which is most of them. When there ARE, it is the first thing somebody checks after
	// a turn came back from the wrong endpoint — and the one place that says whether the key the
	// daemon will actually read is there, which the file itself cannot show.
	if len(c.Providers) > 0 {
		b.WriteString("\n── providers\n")
		for _, p := range c.Providers {
			// The variable is named and not read: this runs in the client, and whether the key is
			// set here says nothing about the daemon's own environment, which is the one a turn is
			// launched from. A run that cannot find it fails saying so.
			window := "context: Claude Code's own assumption"
			if p.ContextTokens > 0 {
				window = fmt.Sprintf("context: %s tokens", compactTokens(int64(p.ContextTokens)))
			}
			fmt.Fprintf(&b, "  %-18s %s  ($%s, %s)\n",
				p.Prefix+"*", p.BaseURL, p.KeyEnv, window)
			if !p.Enabled {
				b.WriteString("     ⏸  off: nothing is routed here, and its models run on the " +
					"Anthropic equivalent below\n")
			}
			// The same pairs mean two things depending on the switch: which name the app is asked
			// for while it is on, and which model actually runs while it is off.
			for _, mine := range sortedKeys(p.SCAlias) {
				if p.Enabled {
					fmt.Fprintf(&b, "     %-15s asked for as %s under ui = \"sc\"\n",
						mine, p.SCAlias[mine])
					continue
				}
				fmt.Fprintf(&b, "     %-15s runs as %s while this is off\n", mine, p.SCAlias[mine])
			}
			if p.Enabled && len(p.SCAlias) == 0 && c.UI != "headless" {
				fmt.Fprintf(&b, "     ⚠️  no sc_alias: with ui = %q these models cannot be launched\n", c.UI)
			}
			b.WriteString(noteBlock(p.Note, "     "))
		}
		// Under `sc` the key can only come from the keychain: the app launches the agent and never
		// sees this daemon's environment, so an exported variable — which is enough headless — is
		// not. Said here because the file cannot show it and the failure is at the launch.
		if c.UI != "headless" {
			b.WriteString("  the key is read from the keychain on this surface: the app launches " +
				"the agent\n  and never sees the daemon's environment\n")
		}
	}

	b.WriteString("\n── roles\n")
	if len(c.Roles) == 0 {
		b.WriteString("  none: nothing would ever be dispatched\n")
	}
	for _, r := range c.Roles {
		fmt.Fprintf(&b, "  %-18s %-16s %-8s %-8s %s\n",
			r.Name, r.Model, r.Effort, r.Cadence, orElse(r.Scales, "—"))
		b.WriteString(noteBlock(r.Note, "     "))
		// The levels that take this role somewhere else entirely. A role's declared model is its
		// fallback for work nobody estimated, so a scaling role reads as "runs on X" while every
		// estimated issue sends it to whatever that level says — and across providers that is a
		// turn leaving for another endpoint with nothing in this block hinting at it. Only the
		// crossings are listed: the levels that keep it at home are what the scale is for.
		elsewhere := map[string][]string{}
		var order []string
		for _, u := range c.Scaled(r) {
			if u.From == "" || !c.Routed(u.Model, r.Model) {
				continue
			}
			if _, seen := elsewhere[u.Model]; !seen {
				order = append(order, u.Model)
			}
			elsewhere[u.Model] = append(elsewhere[u.Model], u.From)
		}
		for _, model := range order {
			fmt.Fprintf(&b, "     ⚠️  %s runs this on %s\n",
				strings.Join(elsewhere[model], ", "), model)
		}
	}

	b.WriteString("\n── complexity, cheapest first\n")
	if len(c.Levels) == 0 {
		b.WriteString("  none: every role runs on its own model\n")
	}
	for _, cx := range c.Levels {
		fmt.Fprintf(&b, "  %d %-14s plan %s %-7s build %s %s\n",
			cx.Level, cx.Label, cx.PlanModel, cx.PlanEffort, cx.Model, cx.Effort)
		fmt.Fprintf(&b, "    %s\n", clip(cx.What, 84))
		b.WriteString(noteBlock(cx.Note, "    "))
	}

	// Last, and in a section of its own. It is the longest thing here by far — the preamble of a
	// config somebody has been running for months — and printed at the top it would push `repo`
	// and `interval` off the first screen, which is what most people opened this to read.
	if note := noteBlock(c.Note, "  "); note != "" {
		b.WriteString("\n── why this repo is set up this way\n" + note)
	}
	return b.String()
}

// noteBlock is a block's `note`, wrapped and set apart from the values above it.
//
// Printed whole and not clipped: this is the one screen somebody opens to read the config rather
// than to check a number, and the notes are the part that cannot be reconstructed from anywhere
// else — an incident that bought a limit, a deliberate exception, a measurement. Clipping them
// would leave every one of them ending mid-sentence, which is the same as not printing them.
func noteBlock(note, indent string) string {
	if strings.TrimSpace(note) == "" {
		return ""
	}
	var b strings.Builder
	// Re-flowed, not printed as it is stored. A note converted from a telar.toml carries that
	// file's own hard wraps at whatever width its author was typing to, and re-wrapping those
	// lines one by one produces a column of three-word orphans. A paragraph is the unit; a blank
	// line is what ends one.
	for _, para := range strings.Split(strings.TrimSpace(note), "\n\n") {
		flowed := strings.Join(strings.Fields(para), " ")
		if flowed == "" {
			continue
		}
		for i, line := range wrapped(flowed, 84-len(indent)) {
			lead := indent + "· "
			if i > 0 {
				lead = indent + "  "
			}
			b.WriteString(lead + line + "\n")
		}
	}
	return b.String()
}

// Wrapping on spaces, and never mid-word: a note is prose somebody wrote to be read.
func wrapped(text string, width int) []string {
	if text == "" {
		return []string{""}
	}
	var out []string
	line := ""
	for _, word := range strings.Fields(text) {
		switch {
		case line == "":
			line = word
		case len(line)+1+len(word) <= width:
			line += " " + word
		default:
			out = append(out, line)
			line = word
		}
	}
	return append(out, line)
}

// The history was collected from the first version —a hundred runs, in state.json, restored across
// restarts— and the terminal had no way to read it: a run that failed overnight left a line in the
// daemon log and an id you had to already know to pass to `telar in`. This is that list.
func renderHistory(v Board, n int) string {
	if len(v.History) == 0 {
		return "  no runs recorded yet\n"
	}
	past := v.History
	if n > 0 && n < len(past) {
		past = past[:n]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "  %-19s %-24s %-16s %8s  %s\n", "ENDED", "ID", "ROLE", "TOOK", "RESULT")
	for _, r := range past {
		fmt.Fprintf(&b, "  %-19s %-24s %-16s %8s  %s\n",
			ended(r), clip(r.ID, 24), clip(r.Role, 16), round(age(r, v.At)), clip(outcome(r), 60))
	}
	if len(past) < len(v.History) {
		fmt.Fprintf(&b, "\n  %d more · telar history -n %d\n", len(v.History)-len(past), len(v.History))
	}
	return b.String()
}

// What the agents on this machine are spending. The composition is the point of the whole screen:
// what an agent WRITES is a seventh of it, and the rest is the conversation it re-reads on every
// tool call — which is why a long session is expensive whatever it is doing.
func renderUsage(u UsageReport) string {
	var b strings.Builder
	where := "everything on this machine"
	if u.Project != "" {
		where = u.Project
	}
	fmt.Fprintf(&b, "usage · %s · read %s · %d transcripts\n",
		where, u.ReadAt.Format(time.RFC3339), u.Files)
	if u.Warming {
		b.WriteString("  still reading the transcripts for the first time: these totals are partial\n")
	}
	fmt.Fprintf(&b, "\n  today          %12s   %s written · %s re-read\n",
		money(u.Today.Cost), compactTokens(u.Today.Output), compactTokens(u.Today.CacheRead))
	fmt.Fprintf(&b, "  last 12 hours  %12s   %s\n", money(u.Window.Cost), sparkline(u.Recent, 48))
	fmt.Fprintf(&b, "  last 30 days   %12s   %s\n", money(u.Total.Cost), sparkline(u.Daily, 30))

	b.WriteString("\n  WHERE IT GOES\n")
	for _, part := range u.ByPart {
		fmt.Fprintf(&b, "    %-14s %10s  %4s   %s tokens\n",
			part.Name, money(part.Cost), percent(part.Cost, u.Total.Cost),
			compactTokens(part.Input+part.CacheWrite+part.CacheRead+part.Output))
	}
	// Only where the answer is a comparison. Cut to a repository the loop has never touched, this is
	// one figure and a 100% beside it, which says nothing and takes four lines to say it.
	if worthComparing(u.BySource) {
		writeShares(&b, "WHOSE WORK", u.BySource, u.Total.Cost, 4)
	}
	// Above the models, and on the same terms: a loop that has only ever talked to one endpoint says
	// nothing here, and one that has split its roles across two has this as the first line it wants.
	if worthComparing(u.ByProvider) {
		writeShares(&b, "BY PROVIDER", u.ByProvider, u.Total.Cost, 4)
	}
	writeShares(&b, "BY MODEL", u.ByModel, u.Total.Cost, 6)
	// The catalogue, never cut, and measured against the machine rather than against the section
	// being shown: a column of 100% under one project is not a reading anybody can use.
	writeProjects(&b, u.ByProject, u.Project)

	if len(u.Live) > 0 {
		b.WriteString("\n  WORKING NOW\n")
		fmt.Fprintf(&b, "    %-28s %-10s %-18s %9s %9s\n",
			"WHERE", "SOURCE", "MODEL", "CONTEXT", "SPENT")
		for _, s := range u.Live {
			// The worktree, with its repository in front of it whenever the two differ and nothing
			// above has already said which repository this is.
			where := s.Label
			if u.Project == "" && s.Project != "" && s.Project != s.Label {
				where = s.Project + "/" + where
			}
			if s.Subagent {
				where = "↳ " + where
			}
			fmt.Fprintf(&b, "    %-28s %-10s %-18s %9s %9s\n",
				clip(where, 28), s.Source, clip(s.Model, 18),
				compactTokens(s.Context), money(s.Cost))
		}
	}
	// A model nobody priced is counted in the tokens and adds nothing to the dollars, so the total
	// under it is lower than the truth. Said out loud rather than quietly folded in at zero.
	if len(u.Unpriced) > 0 {
		fmt.Fprintf(&b, "\n  no published price for %s: their tokens are counted, their cost is not\n",
			strings.Join(u.Unpriced, ", "))
	}
	return b.String()
}

func worthComparing(shares []UsageSlice) bool {
	spent := 0
	for _, s := range shares {
		if s.Cost > 0 {
			spent++
		}
	}
	return spent > 1
}

func writeProjects(b *strings.Builder, projects []UsageSlice, chosen string) {
	if len(projects) == 0 {
		return
	}
	whole := 0.0
	for _, p := range projects {
		whole += p.Cost
	}
	b.WriteString("\n  PROJECTS\n")
	const shown = 8
	hidden := 0
	for i, p := range projects {
		// The one being shown is always printed, however far down the list it is: a section whose
		// own row is missing reads as a section of something else.
		if i >= shown && p.Name != chosen {
			hidden++
			continue
		}
		mark := " "
		if p.Name == chosen {
			mark = "›"
		}
		fmt.Fprintf(b, "  %s %-28s %10s  %4s\n", mark, clip(p.Name, 28), money(p.Cost),
			percent(p.Cost, whole))
	}
	if hidden > 0 {
		fmt.Fprintf(b, "    %d more · telar usage <project> cuts everything above to one\n", hidden)
	}
}

func writeShares(b *strings.Builder, title string, shares []UsageSlice, whole float64, n int) {
	if len(shares) == 0 {
		return
	}
	fmt.Fprintf(b, "\n  %s\n", title)
	for i, s := range shares {
		if i == n {
			fmt.Fprintf(b, "    %d more\n", len(shares)-n)
			return
		}
		fmt.Fprintf(b, "    %-28s %10s  %4s\n", clip(s.Name, 28), money(s.Cost), percent(s.Cost, whole))
	}
}

// One line of history in eight rows of resolution, folded into `width` columns. It is a shape and
// never a reading: the numbers are on the rows above it, and this is here to show where the spikes
// were. Folded rather than truncated — the last twelve hours are 144 buckets and a terminal that
// showed the first 48 of them would be drawing this morning and calling it now.
func sparkline(points []UsagePoint, width int) string {
	if len(points) == 0 || width <= 0 {
		return ""
	}
	per := max(1, len(points)/width)
	var columns []float64
	for i := 0; i < len(points); i += per {
		sum := 0.0
		for _, p := range points[i:min(i+per, len(points))] {
			sum += p.Cost
		}
		columns = append(columns, sum)
	}
	steps := []rune("▁▂▃▄▅▆▇█")
	peak := 0.0
	for _, c := range columns {
		peak = max(peak, c)
	}
	var line strings.Builder
	for _, c := range columns {
		if peak == 0 || c == 0 {
			line.WriteRune(' ')
			continue
		}
		line.WriteRune(steps[int(c/peak*float64(len(steps)-1))])
	}
	return line.String()
}

// Dollars, with the cents that matter and the thousands separator that stops $11570 from being read
// as $1157 by somebody scanning a column.
func money(v float64) string {
	if v < 100 {
		return fmt.Sprintf("$%.2f", v)
	}
	digits := strconv.FormatInt(int64(v+0.5), 10)
	var out strings.Builder
	out.WriteRune('$')
	for i, r := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			out.WriteRune(',')
		}
		out.WriteRune(r)
	}
	return out.String()
}

func percent(part, whole float64) string {
	if whole == 0 {
		return "—"
	}
	return fmt.Sprintf("%.0f%%", part/whole*100)
}

func compactTokens(n int64) string {
	switch {
	case n >= 1e9:
		return fmt.Sprintf("%.1fB", float64(n)/1e9)
	case n >= 1e6:
		return fmt.Sprintf("%.0fM", float64(n)/1e6)
	case n >= 1e3:
		return fmt.Sprintf("%.0fk", float64(n)/1e3)
	}
	return strconv.FormatInt(n, 10)
}

// A run the daemon died in the middle of was never recorded as ended, and saying "—" is the honest
// answer: nobody was there to close it.
func ended(r Run) string {
	if r.Ended.IsZero() {
		return "—"
	}
	return r.Ended.UTC().Format("2006-01-02 15:04:05")
}

func outcome(r Run) string {
	switch {
	case r.Error != "":
		return "⚠️  " + firstLine(r.Error)
	case r.Phase == "killed":
		return "killed"
	}
	return "ok"
}

func renderDetail(r RunDetail) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s · %s\n", r.ID, r.Role)
	fmt.Fprintf(&b, "  branch    %s\n", orElse(r.Branch, "(primary)"))
	fmt.Fprintf(&b, "  worktree  %s\n", r.Worktree)
	fmt.Fprintf(&b, "  phase     %s\n", r.Phase)
	// `merge` and `ci` are not agents and have nothing to say here. A dash would be a fact of its
	// own — "this ran on nothing" — where the honest answer is that the question does not apply.
	if r.Model != "" {
		fmt.Fprintf(&b, "  model     %s\n", modelEffort(r.Model, r.Effort))
	}
	fmt.Fprintf(&b, "  age       %s\n", round(r.age()))
	if r.Event != "" {
		fmt.Fprintf(&b, "  last      %s\n", r.Event)
	}
	if r.Error != "" {
		fmt.Fprintf(&b, "  error     %s\n", r.Error)
	}
	for _, k := range sortedKeys(r.Vars) {
		if k == "BRANCH" {
			continue // already shown above as a field of its own
		}
		fmt.Fprintf(&b, "  %-9s %s\n", strings.ToLower(k), r.Vars[k])
	}
	if r.Agent != "" {
		fmt.Fprintf(&b, "  agent     %s\n", r.Agent)
	}
	// The app shows one agent per worktree however wide the turn fanned out, so this is the only
	// place a human can see what the subagents cost. `inherited` is printed rather than smoothed
	// over: it says nobody chose that model, the subagent simply got the run's.
	if len(r.Subagents) > 0 {
		fmt.Fprintf(&b, "\n── subagents (%s)\n", fanOut(r.Subagents))
		for _, s := range r.Subagents {
			model := modelEffort(s.Model, s.Effort)
			if s.Inherited {
				model += " (inherited)"
			}
			row := fmt.Sprintf("  %-18s %-8s %-44s %8s  %s",
				clip(s.Type, 18), s.State(), clip(model, 44), subagentAge(s, r.At), work(s))
			b.WriteString(strings.TrimRight(row, " ") + "\n")
			// Indented under the row rather than in a column of its own: both are somebody else's
			// prose, of no width anybody chose, and a table that wraps is a table that has stopped
			// being one.
			if s.Task != "" {
				fmt.Fprintf(&b, "    task  %s\n", clip(s.Task, 96))
			}
			if said := saying(s); said != "" {
				fmt.Fprintf(&b, "    %-5s %s\n", sayingWord(s), clip(said, 96))
			}
		}
	}
	fmt.Fprintf(&b, "\n── last lines of %s\n", r.LogPath)
	if r.LogMissing {
		b.WriteString("  (no log yet)\n")
		return b.String()
	}
	b.WriteString("  " + strings.Join(r.Log, "\n  ") + "\n")
	return b.String()
}

// ─── the commands ────────────────────────────────────────────────────────────────────────────────

func cmdUp(dir string, cfg *Config, launchd bool) error {
	if launchd {
		return installLaunchd(dir, cfg)
	}
	if pid, alive := DaemonAlive(dir); alive {
		fmt.Printf("this project already has a daemon (pid %d)\n", pid)
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// `telar up` right after `telar init` is the first thing anyone runs, and nothing has created
	// the runtime directory yet.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	logFile, err := os.OpenFile(filepath.Join(dir, "daemon.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer logFile.Close()
	c := exec.Command(exe, "serve")
	c.Dir = cfg.Root
	c.Stdout, c.Stderr = logFile, logFile
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		return err
	}
	fmt.Printf("telar up (pid %d) · %s · tick %s · up to %d runs\n",
		c.Process.Pid, cfg.Repo, cfg.Interval, cfg.MaxParallel)
	fmt.Printf("  log:   %s\n  watch: telar status\n", filepath.Join(dir, "daemon.log"))
	return nil
}

func cmdDown(dir string) error {
	pid, alive := DaemonAlive(dir)
	if !alive {
		fmt.Println("no daemon was running")
		return nil
	}
	if _, err := Ask(dir, Request{Cmd: "down"}); err != nil {
		// The socket may be orphaned; the signal always gets through.
		if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
			return err
		}
	}
	for i := 0; i < 50; i++ {
		if _, alive := DaemonAlive(dir); !alive {
			fmt.Println("telar down")
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("the daemon (pid %d) did not exit; it may be waiting on an agent", pid)
}

func cmdLs(dir string, all bool) error {
	if !all {
		return show(dir, Request{Cmd: "ls"})
	}
	for _, inst := range Instances() {
		pid, alive := DaemonAlive(inst)
		state := "stopped"
		if alive {
			state = fmt.Sprintf("pid %d", pid)
		}
		root := filepath.Base(inst)
		if r, err := Ask(inst, Request{Cmd: "root"}); err == nil {
			root = r.Text
		}
		fmt.Printf("── %s (%s)\n", root, state)
		if alive {
			_ = show(inst, Request{Cmd: "ls"})
		}
	}
	return nil
}

func cmdIn(dir, id string, follow bool) error {
	for {
		reply, err := Ask(dir, Request{Cmd: "in", Args: []string{id}})
		if err != nil {
			return err
		}
		if reply.Error != "" {
			return fmt.Errorf("%s", reply.Error)
		}
		if !follow {
			fmt.Print(reply.Text)
			return nil
		}
		// Leaving this view does NOT kill the run: it only watches.
		fmt.Print("\033[H\033[J", reply.Text)
		// A run that has ended never changes again, and following it redrew the same frame every two
		// seconds until somebody noticed and interrupted it.
		var detail RunDetail
		if json.Unmarshal(reply.Data, &detail) == nil && !detail.Live {
			fmt.Println("\n(this run has ended — nothing left to follow)")
			return nil
		}
		time.Sleep(2 * time.Second)
	}
}

// Logs are read straight off disk: they work with the daemon stopped, which is exactly when you
// need them most.
func cmdLogs(dir, id string, follow bool) error {
	path := filepath.Join(dir, "runs", id, "output.log")
	f, err := os.Open(path)
	if err != nil {
		// The id is the one thing a human has to get exactly right here, and the runs directory
		// already knows every one that exists. Saying which is cheaper than another round of `ls`.
		if known := loggedRuns(dir); len(known) > 0 {
			return fmt.Errorf("no log for %q. There are logs for: %s", id, strings.Join(known, " "))
		}
		return fmt.Errorf("no log for %q at %s", id, path)
	}
	defer f.Close()
	if _, err := io.Copy(os.Stdout, f); err != nil {
		return err
	}
	if !follow {
		return nil
	}
	for {
		time.Sleep(500 * time.Millisecond)
		if _, err := io.Copy(os.Stdout, f); err != nil {
			return err
		}
	}
}

func show(dir string, req Request) error {
	reply, err := Ask(dir, req)
	if err != nil {
		return err
	}
	return emit(reply)
}

// A reply carries text for a terminal or data for a program. `snapshot` is the one command that
// only ever carries the second, and it prints as it came: whatever reads it is not a human.
func emit(reply Reply) error {
	if reply.Error != "" {
		return fmt.Errorf("%s", reply.Error)
	}
	if reply.Text == "" && len(reply.Data) > 0 {
		fmt.Println(string(reply.Data))
		return nil
	}
	fmt.Print(reply.Text)
	if !strings.HasSuffix(reply.Text, "\n") {
		fmt.Println()
	}
	return nil
}

// Redraws one frame a second. Two things keep it from flickering: the board is built before the
// screen is touched, and the clear is home-plus-erase written in the same call as the text, so the
// terminal never shows an empty screen between frames. With no daemon running, the ephemeral one is
// built once and reused — a fresh one per frame would carry an empty snapshot and query GitHub
// every two seconds.
func watch(dir string, cfg *Config, req Request) error {
	var ephemeral *Daemon
	for {
		var reply Reply
		if _, alive := DaemonAlive(dir); alive {
			r, err := Ask(dir, req)
			if err != nil {
				return err
			}
			reply = r
		} else {
			if ephemeral == nil {
				d, err := NewDaemon(cfg)
				if err != nil {
					return err
				}
				ephemeral = d
			}
			reply = ephemeral.answer(req)
		}
		if reply.Error != "" {
			return fmt.Errorf("%s", reply.Error)
		}
		fmt.Print("\033[H\033[J" + reply.Text)
		time.Sleep(time.Second)
	}
}

// Newest first: the run somebody is looking for right after it failed is the last one, and a list
// sorted by name puts `cto-9` after `cto-118`.
func loggedRuns(dir string) []string {
	entries, err := os.ReadDir(filepath.Join(dir, "runs"))
	if err != nil {
		return nil
	}
	type seen struct {
		id string
		at time.Time
	}
	var runs []seen
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		runs = append(runs, seen{e.Name(), info.ModTime()})
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].at.After(runs[j].at) })
	var ids []string
	for _, r := range runs {
		ids = append(ids, r.id)
	}
	return ids
}

// Instances lists the runtime directories of every project, running or not.
func Instances() []string {
	root := filepath.Join(home(), ".telar")
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, filepath.Join(root, e.Name()))
		}
	}
	sort.Strings(dirs)
	return dirs
}

// The scheduler is launchd, not cron, and not by taste: on modern macOS writing the crontab needs
// Full Disk Access, and without it `crontab -` does not fail — it hangs waiting for a dialog a
// headless process cannot answer. A LaunchAgent asks nobody for permission and runs INSIDE the
// graphical session; cron ran outside it, which is what broke gh's keychain access.
func installLaunchd(dir string, cfg *Config) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	label := "dev.telar." + filepath.Base(dir)
	plist := filepath.Join(home(), "Library", "LaunchAgents", label+".plist")
	if err := os.MkdirAll(filepath.Dir(plist), 0o755); err != nil {
		return err
	}
	// KeepAlive and not StartInterval: telar is not a pass that starts and dies, it is a daemon in
	// a loop. If it crashes, launchd brings it back.
	body := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>%s</string>
	<key>ProgramArguments</key>
	<array><string>%s</string><string>serve</string></array>
	<key>WorkingDirectory</key><string>%s</string>
	<key>EnvironmentVariables</key>
	<dict><key>PATH</key><string>%s</string></dict>
	<key>RunAtLoad</key><true/>
	<key>KeepAlive</key><true/>
	<key>StandardOutPath</key><string>%s</string>
	<key>StandardErrorPath</key><string>%s</string>
</dict>
</plist>
`, label, exe, cfg.Root, launchdPath(), filepath.Join(dir, "daemon.log"), filepath.Join(dir, "daemon.log"))

	if err := os.WriteFile(plist, []byte(body), 0o644); err != nil {
		return err
	}
	uid := strconv.Itoa(os.Getuid())
	_ = exec.Command("launchctl", "bootout", "gui/"+uid+"/"+label).Run()
	if out, err := exec.Command("launchctl", "bootstrap", "gui/"+uid, plist).CombinedOutput(); err != nil {
		return fmt.Errorf("launchctl bootstrap: %s", strings.TrimSpace(string(out)))
	}
	fmt.Printf("installed %s\n  plist:  %s\n  remove: launchctl bootout gui/%s/%s\n", label, plist, uid, label)
	fmt.Println("\nThe Mac has to stay awake. To keep it from sleeping: caffeinate -s &")
	return nil
}

// launchd starts with a minimal PATH, without the app's CLI, without gh, and without whatever the
// repo's gate needs: calling telar from there dies on the first external command.
func launchdPath() string {
	parts := []string{
		filepath.Join(home(), ".superconductor", "bin"),
		filepath.Join(home(), ".bun", "bin"),
		"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin",
	}
	if current := os.Getenv("PATH"); current != "" {
		parts = append(parts, current)
	}
	return strings.Join(parts, ":")
}

// ─── presentation helpers ────────────────────────────────────────────────────────────────────────

// Measured against the board's own instant and never against a clock, like every other age here. A
// board carrying no instant —a pause from a daemon older than this one— still says it is paused.
func pausedFor(v Board) string {
	if v.PausedAt == nil {
		return ""
	}
	return " for " + round(v.At.Sub(*v.PausedAt)).String()
}

func paintCI(state string) string {
	switch state {
	case "red":
		return "🔴 red"
	case "running":
		return "🟡 running"
	case "green":
		return "🟢 green"
	}
	return "no CI"
}

// How wide the turn went, and how much of it is still going: a fan-out that has finished and one
// that is still burning four models cost the same in a count and are not the same news.
func fanOut(ss []Subagent) string {
	running := 0
	for _, s := range ss {
		if s.State() == "running" {
			running++
		}
	}
	if running == 0 {
		return strconv.Itoa(len(ss))
	}
	return fmt.Sprintf("%d · %d running", len(ss), running)
}

// Nothing for one that has not started: its clock is when the tool call was seen, and calling that
// elapsed work would be a lie.
func subagentAge(s Subagent, at time.Time) string {
	if s.State() == "queued" {
		return ""
	}
	ended := at
	if s.Ended != nil {
		ended = *s.Ended
	}
	return round(ended.Sub(s.Started)).String()
}

// What it has done, from its own transcript. Output tokens only: they are the ones billed at the
// rate anybody notices, and a fan-out multiplies them.
func work(s Subagent) string {
	var parts []string
	if s.Tools > 0 {
		parts = append(parts, fmt.Sprintf("%d tools", s.Tools))
	}
	if s.Tokens > 0 {
		parts = append(parts, compact(s.Tokens)+" out")
	}
	return strings.Join(parts, " · ")
}

// The subagent's own words: its answer once it has one, and until then whatever it is doing.
func saying(s Subagent) string {
	if s.Result != "" {
		return s.Result
	}
	return s.Activity
}

func sayingWord(s Subagent) string {
	if s.Result != "" {
		return "said"
	}
	return "now"
}

func compact(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000)
	}
	return strconv.Itoa(n)
}

func clip(s string, n int) string {
	if n < 1 {
		return ""
	}
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// A table cell is one line: an error that wrapped onto a second one used to break the columns of
// every row under it.
func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

func orElse(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func sortedIntKeys(m map[string]int) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
