import AppKit
import SwiftUI

/// The panel a row opens: one work unit, whole. State first — what the row had no width to say —
/// and under it the run the question is usually about, with its log. A unit nothing has ever run
/// still opens here: "there is nothing running" is an answer, and it is given in the same place as
/// every other one.
struct UnitInspector: View {
    var repo: RepoModel
    var unit: WorkUnit
    var board: Board
    var close: () -> Void

    @Environment(\.colorScheme) private var scheme
    @Environment(Navigation.self) private var navigation
    @Environment(ActionCenter.self) private var center
    /// A run the user picked, by key. Empty means "the one this unit is about", which follows the
    /// board: a run that starts while the panel is open becomes the one on show.
    @State private var chosen = ""

    private var runs: [Run] { unit.runs.sorted { $0.started > $1.started } }

    private var selected: Run? {
        runs.first { $0.key == chosen } ?? unit.liveRun ?? runs.first
    }

    /// Nothing here scrolls but the fan-out and the log.
    ///
    /// Everything used to: the unit's facts had a scroller capped at 260, the run's had one capped
    /// at 380, the log had its own with a floor of 200, and the sum of those three constants plus
    /// the two headers and the buttons was a thousand points against a window whose minimum is 560.
    /// A panel taller than its column is clipped at both ends, and what it cut was the issue number
    /// at the top and `Stop this run` at the bottom — with a subagent row sliced in half where the
    /// middle scroller ran out.
    ///
    /// So every fact is pinned and told to fit in one line, and the two things that are lists — the
    /// fan-out, and the log — are the only ones given room to grow. Neither of them asks for a
    /// height: the fan-out is capped by counting its rows against a constant row height, the log
    /// takes what is left, and a stack of one bounded list and one greedy one cannot add up to more
    /// than the column it was proposed.
    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            header
            Hairline()
            state
            Hairline()
            if let run = selected {
                RunInspector(repo: repo, run: run, siblings: runs, chosen: $chosen)
            } else {
                Text("No run has touched this yet")
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                    .lineLimit(2)
                    .padding(Metrics.contentMargin)
                Spacer(minLength: 0)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        .onExitCommand(perform: close)
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 8) {
                Text(unit.number.map { "#\($0)" } ?? unit.branch)
                    .font(Typography.title)
                    .lineLimit(1)
                    .truncationMode(.middle)
                if let complexity = unit.complexity { Tag(text: complexity) }
                Spacer(minLength: 8)
                Button(action: close) {
                    Image(systemName: "xmark").font(.system(size: 10))
                }
                .buttonStyle(.borderless)
                .help("Close the inspector")
                .accessibilityLabel("Close the inspector")
            }
            Text(unit.title).font(Typography.body).lineLimit(2)
            Text(status.text)
                .font(Typography.meta)
                .lineLimit(2)
                .foregroundStyle(status.tone(needsYou: unit.needsYou)?.color(scheme)
                                 ?? .primary.opacity(Typography.metaOpacity))
            resumeButton
        }
        .padding(.horizontal, Metrics.contentMargin)
        .padding(.top, 16)
        .padding(.bottom, 12)
    }

    /// Under the sentence that says telar stopped, because that sentence is the whole reason anybody
    /// opens this panel on a spent branch — and the row it came from is not allowed a button.
    @ViewBuilder
    private var resumeButton: some View {
        if let plan = WorkResume.plan(for: unit, repo: repo) {
            Button(WorkResume.label(plan) + "…") {
                center.ask(WorkResume.confirm(plan, unit: unit, repo: repo))
            }
            .buttonStyle(.bordered)
            .tint(StateTone.spent.color(scheme))
            .padding(.top, 4)
            .disabled(!repo.isRunning)
            .help("Hand the branch its \(plan.counter) back and start \(plan.role) now")
        }
    }

    private var status: WorkUnit.Status { unit.status(at: repo.now, base: board.base) }

    /// The unit in three lines: what it is labelled, where it lives, and how much of its budget it
    /// has spent. The counters used to be a field each — `CI attempts`, `review rounds`, `diff`,
    /// three label columns and three rows of it — which is a paragraph's worth of chrome for three
    /// numbers nobody reads separately.
    private var state: some View {
        VStack(alignment: .leading, spacing: 5) {
            if let tags = tagRow { tags }
            Text(reference)
                .font(Typography.mono)
                .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                .lineLimit(1)
                .truncationMode(.middle)
                .textSelection(.enabled)
                .help(reference)
            if !counters.isEmpty {
                Text(counters)
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                    .lineLimit(1)
            }
            if let attention = unit.session?.attention, !attention.isEmpty {
                InspectorField(name: "waiting on", value: attention)
            }
        }
        .padding(.horizontal, Metrics.contentMargin)
        .padding(.vertical, 10)
    }

    /// The chips carry what the sentence above them does not, and nothing it already said.
    ///
    /// A PR with green CI and no reviewer yet reads `CI green · no verdict yet` under the title and
    /// then, two lines down, `[CI green] [No verdict yet]` — the same two facts twice on a panel
    /// that has no room to say anything once. The sentence is the better rendering of the two: it is
    /// prose, it is the one the board's rows already use, and it is the one that says what the state
    /// MEANS rather than only naming it. So a chip whose word is in that sentence is dropped, and
    /// the rule is a containment rather than a list of precedences: reworded, the sentence loses the
    /// match and the chip comes back — information reappearing is a safe way to be wrong.
    ///
    /// The complexity and the priority are never dropped. They are labels a human put on the issue,
    /// not a state telar derived, and no sentence here is ever going to quote them.
    @ViewBuilder
    private var tagRow: (some View)? {
        let words = chips
        if !words.isEmpty {
            HStack(spacing: 6) {
                ForEach(words, id: \.self) { Tag(text: $0) }
            }
        }
    }

    private var chips: [String] {
        var words: [String] = []
        if let priority = unit.issue?.priority { words.append(priority) }
        guard let pr = unit.pr else { return words }
        let said = status.text.lowercased()
        let ci = ciWord(pr.ci)
        if !said.contains(ci.lowercased()) { words.append(ci) }
        if let verdict = pr.verdict, !verdict.isEmpty {
            if !said.contains(verdict.lowercased()) {
                words.append("\(board.verdictPrefix) \(verdict)")
            }
        } else if !said.contains("no verdict yet") {
            words.append("No verdict yet")
        }
        return words
    }

    /// The three budgets on one line, in the order they run out: CI first, then review, then how
    /// much of the codebase has moved while they did.
    private var counters: String {
        var parts: [String] = []
        if let attempts = unit.attempts, attempts.count > 0 {
            parts.append("CI attempts \(attempts.count) of \(unit.attemptLimit)")
        }
        if let rounds = unit.rounds, rounds.count > 0 {
            parts.append("review rounds \(rounds.count) of \(unit.roundLimit)")
        }
        if let session = unit.session {
            parts.append("+\(session.additions) −\(session.deletions)")
        }
        return parts.joined(separator: " · ")
    }

    private var reference: String {
        var text = unit.branch
        if let pr = unit.pr {
            text += " → PR #\(pr.number)"
            text += pr.conflicting ? " · conflicting" : " · mergeable"
        }
        return text
    }

    private func ciWord(_ ci: CIState) -> String {
        switch ci {
        case .green: "CI green"
        case .red: "CI failing"
        case .running: "CI running"
        case .missing: "No CI reported"
        }
    }
}

/// The autopsy is rare and painful: it deserves room, but not an architecture of its own. 460 pt on
/// the right, with the log inside. Inside a unit's panel it is a section rather than the panel
/// itself, and there `close` is nil: the unit above owns the button and the escape key.
struct RunInspector: View {
    var repo: RepoModel
    var run: Run
    /// Every run this branch has had, newest first, and which one the panel is on. Empty when the
    /// panel is the run's own — a cadence role has no unit and no siblings.
    var siblings: [Run] = []
    var chosen: Binding<String>?
    var close: (() -> Void)?

    @Environment(\.colorScheme) private var scheme
    @Environment(Navigation.self) private var navigation
    @Environment(ActionCenter.self) private var center
    @State private var detail: RunDetail?
    @State private var unreachable = false
    /// Whether the fan-out has more rows than the room it was given. Read from the scroller and used
    /// for nothing but an overlay's presence: it fades the last row out instead of slicing it, and
    /// an opacity cannot feed back into the layout that produced it.
    @State private var fanOutScrolls = false

    private static let phases = ["worktree", "syncing", "launching", "working", "waiting for CI", "CI", "verifying"]

    /// Pinned, pinned, pinned, one bounded list, one greedy one, pinned. Every part of this stack
    /// above the fan-out holds itself to a line count, so the only two heights that vary are the two
    /// that are allowed to: `subagents` is capped by counting rows, and the log takes the remainder
    /// with no floor of its own. Give the log a minimum and the stack can once again ask for more
    /// than the column has, which is the clipping this shape exists to end.
    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            header
            Hairline()
            phaseTrack
            facts
            subagents
            Hairline()
            if let detail {
                LogView(path: detail.logPath, seed: detail.log, missing: detail.logMissing)
            } else {
                // Not an empty box: a panel with nothing under the fields reads as a run that wrote
                // nothing, and the usual reason is that nobody could be asked. It keeps the log's
                // own header, because a section that appears only once its content arrives is a
                // panel that changes shape a second after it opens.
                //
                // In a scroller because the log it stands in for is one. A sentence with padding
                // around it has a minimum height of its own, and the sentence that goes here is the
                // last flexible thing in the stack: a floor there is a stack that can ask for more
                // than the column, which is what clipped `Stop this run` off the bottom edge.
                InspectorSection(title: "Log") {
                    Text(unreachable ? "no answer" : "reading…")
                        .font(Typography.meta)
                        .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                        .lineLimit(1)
                }
                ScrollView {
                    Text(unreachable
                         ? "The daemon did not answer for this run. It may have been restarted since it ran."
                         : "Reading the log…")
                        .font(Typography.meta)
                        .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                        .padding(.horizontal, Metrics.contentMargin)
                        .padding(.vertical, 4)
                        .frame(maxWidth: .infinity, alignment: .topLeading)
                }
                .scrollBounceBehavior(.basedOnSize)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
            Hairline()
            actions
        }
        // The panel's height is the room it is given and never the sum of what it holds, and nothing
        // inside it takes its height from its width. The two are the same rule: a split item is
        // collapsed by animating its width to zero, and a hosting view whose minimum height grows as
        // it narrows hands `SplitViewChildController` a new minimum size from inside the window's own
        // constraints pass — which asks for another one, until AppKit runs out and throws. The crash
        // report says so in one line: the exception is raised under `_collapse:splitViewItem:`, out
        // of `hostingView(_:didUpdateMinSize:)`. See `IssueInspector`, which is this same shape, and
        // `SubagentRow`, which is where the width rule was first paid for.
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        .task(id: run.id) { await load() }
        .onExitCommand(perform: close)
    }

    // MARK: - Identity

    private var header: some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 8) {
                StateMark(tone: mark, size: 9)
                Text(run.id)
                    .font(Typography.title)
                    .lineLimit(1)
                    .truncationMode(.middle)
                Text(stateWord)
                    .font(Typography.meta)
                    .foregroundStyle(mark == .stale ? .primary.opacity(Typography.metaOpacity)
                                     : mark.color(scheme))
                Spacer(minLength: 8)
                runPicker
                if let close {
                    Button(action: close) {
                        Image(systemName: "xmark").font(.system(size: 10))
                    }
                    .buttonStyle(.borderless)
                    .help("Close the inspector")
                    .accessibilityLabel("Close the inspector")
                }
            }
            Text(subtitle)
                .font(Typography.meta)
                .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                .lineLimit(1)
                .truncationMode(.tail)
                .help(subtitle)
        }
        .padding(.horizontal, Metrics.contentMargin)
        .padding(.top, 14)
        .padding(.bottom, 11)
    }

    private var mark: StateTone {
        if run.isLive { return .live }
        if let error = run.error, !error.isEmpty { return .fail }
        return .stale
    }

    private var stateWord: String {
        switch mark {
        case .live: "Running"
        case .fail: "Failed"
        default: "Ended"
        }
    }

    /// The line the specification puts under the run's id: role, what it ran on, and where that came
    /// from. A run with no model — `merge`, `ci`, anything recorded before the engine kept it — keeps
    /// the shorter sentence rather than admitting a gap it cannot fill.
    private var subtitle: String {
        var parts = [run.role]
        if !run.model.isEmpty { parts.append(run.model) }
        if !run.effort.isEmpty { parts.append("effort \(run.effort)") }
        if let complexity = run.complexity { parts.append("from \(complexity)") }
        return parts.joined(separator: " · ")
    }

    /// The chronology, as a control instead of a list. It used to be six rows of timeline pinned
    /// above the log — 148 pt of a panel that had none to spare, and only ever read on the branches
    /// that failed more than once. A menu keeps the same answer, in the same order, and costs one
    /// line whether the branch has been tried twice or six times.
    @ViewBuilder
    private var runPicker: some View {
        if let chosen, siblings.count > 1 {
            Menu {
                ForEach(siblings.prefix(6), id: \.key) { sibling in
                    Button { chosen.wrappedValue = sibling.key } label: {
                        if sibling.key == run.key { Image(systemName: "checkmark") }
                        Text(pickerLine(sibling))
                    }
                }
                if siblings.count > 6 {
                    Divider()
                    Button("Show all in History") { navigation.show(.history) }
                }
            } label: {
                Text(pickerLabel)
            }
            .menuStyle(.borderlessButton)
            .fixedSize()
            .help("The runs this branch has had, newest first")
        }
    }

    private var pickerLabel: String {
        let place = (siblings.firstIndex { $0.key == run.key } ?? 0) + 1
        return "\(place) of \(siblings.count) runs"
    }

    private func pickerLine(_ sibling: Run) -> String {
        let age = WorkUnit.short(repo.now.timeIntervalSince(sibling.started))
        if sibling.isLive { return "\(age) · \(sibling.role) · \(sibling.phase)" }
        if let error = sibling.error, !error.isEmpty { return "\(age) · \(sibling.role) ended · \(error)" }
        return "\(age) · \(sibling.role) ended"
    }

    // MARK: - Phases

    /// Position, not icons — the same rule as the stage track, at run scale. Seven segments of a
    /// rail with the phase named under them, rather than seven labels: at 460 pt each label had 62,
    /// and `waiting for CI` in 9 pt scaled down to fit was the widest thing on the panel and the
    /// least readable. The names are still there — one per segment, in its tooltip — and the one
    /// that matters is spelled out in full.
    ///
    /// A phase this build has never heard of comes from a newer engine, and the rail cannot place
    /// it. The word itself is the honest fallback: a rail with nothing lit says the run is stuck,
    /// which would be a lie.
    ///
    /// A run that has ENDED gets no rail at all when the track cannot place its phase, because the
    /// phase it ends on is `done` — which is not a phase, it is the absence of one. Printing that
    /// word alone spent a whole band of the panel on the one screen where the log is worth the most,
    /// and it said nothing the header did not already say beside the run's id. A run killed part way
    /// through keeps its rail: `working` is a place, and where it stopped is the question.
    @ViewBuilder
    private var phaseTrack: some View {
        if currentPhase >= 0 {
            phaseRail
            Hairline()
        } else if run.isLive, !run.phase.isEmpty {
            Text(run.phase)
                .font(Typography.meta)
                .lineLimit(1)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, Metrics.contentMargin)
                .padding(.vertical, 16)
            Hairline()
        }
    }

    private var phaseRail: some View {
        VStack(alignment: .leading, spacing: 7) {
            HStack(spacing: 4) {
                ForEach(Array(Self.phases.enumerated()), id: \.offset) { index, phase in
                    Capsule()
                        .fill(fill(for: index))
                        .frame(height: 4)
                        .frame(maxWidth: .infinity)
                        .help(phase)
                }
            }
            HStack(spacing: 8) {
                Text(currentPhase < 0 ? "not started" : Self.phases[currentPhase])
                    .font(Typography.meta)
                    .foregroundStyle(currentPhase < 0
                                     ? .primary.opacity(0.45)
                                     : (run.isLive ? StateTone.live.color(scheme) : .primary.opacity(0.75)))
                    .lineLimit(1)
                Spacer(minLength: 6)
                if currentPhase >= 0 {
                    Text("\(currentPhase + 1) of \(Self.phases.count)")
                        .font(Typography.meta)
                        .foregroundStyle(.primary.opacity(0.45))
                }
            }
        }
        .padding(.horizontal, Metrics.contentMargin)
        .padding(.vertical, 12)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(currentPhase < 0
                            ? "Not started"
                            : "Phase \(currentPhase + 1) of \(Self.phases.count), \(Self.phases[currentPhase])")
    }

    private var currentPhase: Int { Self.phases.firstIndex(of: run.phase) ?? -1 }

    private func fill(for index: Int) -> Color {
        if index < currentPhase { return Palette.text(scheme).opacity(0.45) }
        if index == currentPhase { return StateTone.live.color(scheme) }
        return Palette.text(scheme).opacity(0.18)
    }

    // MARK: - Facts

    /// One line each, and the tooltip carries what the line could not. A worktree path, an engine's
    /// error and a run's vars are all long enough to wrap, and a field free to wrap is a field whose
    /// height is its width — which is what a pinned block may not have. `vars` alone took two of the
    /// three lines it used to be allowed.
    private var facts: some View {
        VStack(alignment: .leading, spacing: 5) {
            InspectorField(name: "started", value: started)
            // Once, in the panel. Inside a unit's panel the state block above has already said the
            // branch and the diff, off the same session, and the same two numbers twice on one
            // screen read as two different diffs somebody has to compare.
            if close != nil {
                if !run.branch.isEmpty { InspectorField(name: "branch", value: run.branch) }
                if let session = repo.board?.sessionFor(run.branch) {
                    InspectorField(name: "diff", value: "+\(session.additions) −\(session.deletions)")
                }
            }
            if !run.worktree.isEmpty { InspectorField(name: "worktree", value: run.worktree) }
            if let vars = run.vars, !vars.isEmpty {
                InspectorField(name: "vars", mode: .tail, value: vars.sorted { $0.key < $1.key }
                    .map { "\($0.key)=\($0.value)" }.joined(separator: " "))
            }
            if !run.event.isEmpty { InspectorField(name: "last event", mode: .tail, value: run.event) }
            // The one field allowed to wrap, and it is capped too. An error message from this
            // program is often the only thing a human will see about a failed run.
            if let error = run.error, !error.isEmpty {
                InspectorField(name: "error", lines: 3, mode: .tail, value: error)
            }
        }
        .padding(.horizontal, Metrics.contentMargin)
        .padding(.vertical, 10)
    }

    private var started: String {
        let time = run.started.formatted(date: .omitted, time: .shortened)
        return "\(time) · \(WorkUnit.ago(run.age(at: repo.now)))"
    }

    // MARK: - The fan-out

    /// What the run fanned out onto, under the model it fanned out from. The app shows one agent per
    /// worktree however wide a turn went, so without this the four opus subagents behind a single
    /// `working` row cost real money and appeared nowhere.
    ///
    /// Absent is the ordinary case and gets no empty state, no header and no hairline: a run that
    /// never fanned out gives every point of this to the log.
    ///
    /// The list is the ONE scrolling thing above the log, and it is bounded by arithmetic rather
    /// than by measurement: rows are a fixed height by specification, so the height it may ask for
    /// is the number of them times that constant, and never more than four rows of it. A section
    /// that measures what it holds and hands the answer back to the container it was measured in is
    /// the feedback loop `PanelView` has already paid for once. What it is GIVEN can still be less
    /// — cramped, the list and the log split what the pinned facts left between them — which is why
    /// it scrolls at all.
    @ViewBuilder
    private var subagents: some View {
        if !run.subagents.isEmpty {
            Hairline()
            InspectorSection(title: "Subagents") {
                Text(fanOut)
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                    .lineLimit(1)
            }
            ScrollView {
                VStack(alignment: .leading, spacing: 0) {
                    ForEach(Array(shownSubagents.enumerated()), id: \.offset) { _, agent in
                        SubagentRow(agent: agent, now: repo.now)
                    }
                    if run.subagents.count > shownSubagents.count {
                        Text("\(run.subagents.count - shownSubagents.count) more · telar in \(run.id)")
                            .font(Typography.meta)
                            .lineLimit(1)
                            .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                            .padding(.horizontal, Metrics.contentMargin)
                            .frame(height: Metrics.subagentMoreRow, alignment: .leading)
                    }
                }
            }
            .scrollBounceBehavior(.basedOnSize)
            .frame(maxHeight: min(Metrics.subagentListMax, naturalFanOut))
            .onScrollGeometryChange(for: Bool.self) { geometry in
                geometry.contentSize.height > geometry.containerSize.height + 1
            } action: { _, scrolls in
                fanOutScrolls = scrolls
            }
            // The row at the edge is faded out, never sliced. A list clipped mid-glyph by the
            // hairline under it is the single thing that made this panel look broken: it reads as a
            // rendering fault rather than as "there is more of this".
            .mask(fanOutScrolls ? AnyView(fadeOut) : AnyView(Rectangle()))
            .padding(.bottom, 4)
        }
    }

    private var fadeOut: some View {
        LinearGradient(
            stops: [.init(color: .black, location: 0),
                    .init(color: .black, location: 0.86),
                    .init(color: .black.opacity(0), location: 1)],
            startPoint: .top, endPoint: .bottom)
    }

    /// The height the list would take if nothing bounded it, from the row count and the row's fixed
    /// height. No geometry is read to get it, which is the whole point.
    private var naturalFanOut: CGFloat {
        let rows = CGFloat(shownSubagents.count) * Metrics.subagentRow
        return rows + (run.subagents.count > shownSubagents.count ? Metrics.subagentMoreRow : 0)
    }

    /// The twelve on show are not the first twelve. A turn that fanned out twenty times has its live
    /// ones scattered through the list, and a panel that opens on twelve finished `Explore`s while
    /// four models are burning is answering a question nobody asked. Whatever is still going is kept
    /// first, and the rest of the room goes to what finished most recently — in the order they were
    /// spawned, which is the only order that means anything here.
    private var shownSubagents: [Subagent] {
        let all = run.subagents
        let limit = 12
        guard all.count > limit else { return all }
        var keep = Set(all.indices.filter { all[$0].state != .done }.prefix(limit))
        for index in all.indices.reversed() where keep.count < limit {
            keep.insert(index)
        }
        return all.indices.filter { keep.contains($0) }.map { all[$0] }
    }

    /// How wide the turn went, and how much of it is still going: a fan-out that has finished and
    /// one that is still burning four models cost the same in a count, and are not the same news.
    private var fanOut: String {
        var parts = ["\(run.subagents.count)"]
        let running = run.subagents.filter { $0.state != .done }.count
        if running > 0 { parts.append("\(running) running") }
        let tokens = run.subagents.reduce(0) { $0 + $1.tokens }
        if tokens > 0 { parts.append("\(Subagent.compact(tokens)) out") }
        return parts.joined(separator: " · ")
    }

    // MARK: - Actions

    /// Level 2: irreversible but local. Red border and red text, never a fill, and never a keyboard
    /// shortcut.
    private var actions: some View {
        HStack {
            Button("Reveal worktree") { OpenInApp.reveal(path: run.worktree) }
                .buttonStyle(.bordered)
            Spacer()
            if run.isLive {
                Button("Stop this run…") { center.ask(RunKill.confirm(run: run, repo: repo)) }
                    .buttonStyle(.bordered)
                    .tint(StateTone.fail.color(scheme))
            }
        }
        .padding(.horizontal, Metrics.contentMargin)
        .padding(.vertical, 12)
    }

    /// Asked for more than once. A daemon that was restarting when the panel opened used to leave
    /// it without a log for as long as it stayed open, since nothing ever asked again.
    private func load() async {
        unreachable = false
        for attempt in 0..<5 {
            if let fresh = try? await repo.client.runDetail(id: run.id) {
                // Checked before the write and not only between the retries: the answer arrives on
                // its own schedule, and the one that lands while the panel is being collapsed swaps
                // the placeholder for the log inside the animation's own layout pass.
                if Task.isCancelled { return }
                detail = fresh
                return
            }
            if Task.isCancelled { return }
            try? await Task.sleep(for: .seconds(1 << attempt))
        }
        unreachable = true
    }
}

/// A section header inside an inspector: the board's `GroupHeader` without its opaque ground and
/// without its 24 pt of air above. That ground is there so the board's pinned headers do not show
/// rows sliding under them; in a panel it is the page colour painted over a surface that is not the
/// page, and it read as a dark strip across the middle of the inspector.
struct InspectorSection<Trailing: View>: View {
    var title: String
    @ViewBuilder var trailing: Trailing

    var body: some View {
        HStack {
            Text(title).font(Typography.label).textCase(.uppercase).kerning(0.6)
                .foregroundStyle(.primary.opacity(0.55))
            Spacer()
            trailing
        }
        .padding(.horizontal, Metrics.contentMargin)
        .padding(.top, 11)
        .padding(.bottom, 6)
    }
}

/// One spawned agent. A fixed height, the same state vocabulary as the rest of the app — the mark
/// carries the state and the word repeats it, so the row survives both shape-only marks and a
/// screen reader.
struct SubagentRow: View {
    var agent: Subagent
    var now: Date

    @Environment(\.colorScheme) private var scheme

    var body: some View {
        // Everything a row had to leave out, in full: an `Explore` reading for ten minutes has a
        // task, an answer and a model, and only one of them fits. Only when there is something to
        // say, since an empty `help` still opens a bubble.
        if held.isEmpty {
            row
        } else {
            row.help(held)
        }
    }

    /// Nothing here may take its height from its width. Left free to wrap, the state word and the
    /// clock grow a second line whenever the row runs out of room — and the room changes on every
    /// daemon push and again the second `just now` becomes `1m`. A row that resizes itself once a
    /// second sits above a log whose scroller AppKit owns, and moving that scroller during the
    /// layout pass asks the window for another constraints pass from inside the one it is in, until
    /// it runs out of passes and throws. So: one line each, an explicit height for the two of them
    /// together, and a column of fixed width for the clock — the same 52 pt the board's rows give
    /// it.
    ///
    /// The height is exact and not a minimum, because the list above the log now counts these rows
    /// to work out how tall it may ask to be. A row that is sometimes a point taller than the
    /// constant would put the arithmetic a point short per row, and the last one back under the
    /// hairline it was moved out from under.
    private var row: some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 8) {
                // The live ring turns here like it does everywhere else. It used to be the one place
                // in the app holding a static three-quarter ring beside the word `running`, which
                // reads as a spinner that has hung rather than as a state.
                StateMark(tone: tone, size: 9)
                Text(agent.type).font(Typography.body).lineLimit(1).fixedSize()
                Text(word)
                    .font(Typography.meta)
                    .foregroundStyle(tone.color(scheme))
                    .lineLimit(1)
                    .fixedSize()
                // Tail, not middle: the front of a model name is what tells it apart, and cutting
                // the middle out turned `claude-opus-5 · medium` into `claude-opus-5…dium`.
                Text(cost)
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                    .lineLimit(1)
                    .truncationMode(.tail)
                Spacer(minLength: 6)
                Text(elapsed)
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                    .lineLimit(1)
                    .frame(width: 52, alignment: .trailing)
            }
            // The second line is the whole point of the row: four `revisor`s on the same model at
            // the same effort are told apart by what each of them is doing, and by nothing else.
            HStack(spacing: 8) {
                Text(agent.saying.isEmpty ? "—" : agent.saying)
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(agent.saying.isEmpty ? 0.3 : 0.62))
                    .lineLimit(1)
                    .truncationMode(.tail)
                Spacer(minLength: 6)
                if !agent.work.isEmpty {
                    Text(agent.work)
                        .font(Typography.meta)
                        .foregroundStyle(.primary.opacity(0.45))
                        .lineLimit(1)
                        .fixedSize()
                }
            }
            .padding(.leading, 17)
        }
        .padding(.horizontal, Metrics.contentMargin)
        .frame(height: Metrics.subagentRow)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(spoken)
    }

    /// The tooltip: what was asked for and what came back, which are two different things and are
    /// both worth reading in full. Verbatim, like every other piece of somebody else's text in this
    /// app — the row truncated it, this does not.
    private var held: String {
        var parts: [String] = []
        if !agent.task.isEmpty { parts.append("Asked: \(agent.task)") }
        if !agent.result.isEmpty { parts.append("Answered: \(agent.result)") }
        else if !agent.activity.isEmpty { parts.append("Now: \(agent.activity)") }
        if agent.turns > 0 { parts.append("\(agent.turns) turn\(agent.turns == 1 ? "" : "s")") }
        return parts.joined(separator: "\n")
    }

    private var tone: StateTone {
        switch agent.state {
        case .queued: .absent
        case .running: .live
        case .done: .stale
        }
    }

    private var word: String {
        switch agent.state {
        case .queued: "queued"
        case .running: "running"
        case .done: "done"
        }
    }

    /// `inherited` is said, never smoothed over: nobody picked that model, the subagent simply got
    /// the run's, and a panel that prints it like a decision claims one that was never made.
    private var cost: String {
        guard !agent.spend.isEmpty else { return "" }
        return agent.inherited ? "\(agent.spend) · inherited" : agent.spend
    }

    private var elapsed: String {
        agent.age(at: now).map(WorkUnit.short) ?? ""
    }

    private var spoken: String {
        var parts = [agent.type, word]
        if !cost.isEmpty { parts.append(cost) }
        if !elapsed.isEmpty { parts.append(elapsed) }
        if !agent.task.isEmpty { parts.append(agent.task) }
        if !agent.saying.isEmpty, agent.saying != agent.task { parts.append(agent.saying) }
        if !agent.work.isEmpty { parts.append(agent.work) }
        return parts.joined(separator: ". ")
    }
}

/// Raw engine values are shown verbatim: they are another author's text, never rewritten.
struct InspectorField: View {
    var name: String
    /// One line, and the tooltip holds the rest. Only the error field asks for more: it is the one
    /// value a human reads instead of the run.
    var lines: Int = 1
    /// Middle for anything that is a path or an identifier — both ends of those carry meaning — and
    /// tail for prose, where only the front does.
    var mode: Text.TruncationMode = .middle
    var value: String

    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            Text(name)
                .font(Typography.meta)
                .foregroundStyle(.primary.opacity(0.45))
                .lineLimit(1)
                .frame(width: 74, alignment: .leading)
            Text(value)
                .font(Typography.mono)
                .lineLimit(lines)
                .truncationMode(mode)
                .textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading)
                .help(value)
                // A cross-fade and explicitly not the numeric default: the diff counts change while
                // the agent works, and a rolling counter would turn the panel into a slot machine.
                .contentTransition(.opacity)
                .animation(Motion.curve(Motion.figure, reduced: reduceMotion), value: value)
        }
    }
}

/// Plain text on a plain background: no bezel, no green cursor, no fake title bar. Time in grey,
/// the body at 60%, and no syntax colouring — we do not know what format it carries.
struct LogView: View {
    var path: String?
    var seed: [String]
    var missing: Bool

    @State private var lines: [String] = []
    @State private var offset: UInt64 = 0
    @State private var following = true
    @State private var pending = 0
    /// Whether the log has ever been put at its end. The first fill arrives all at once and is
    /// taller than the view the moment it lands, so the scroller reports "not at the end" before
    /// anybody has scrolled anything — which switched the follow OFF on open and left a log sitting
    /// at line one with a "jump to end" button over it. Until the first jump has happened, that
    /// report is the view catching up, not a reader moving.
    @State private var settled = false
    /// How far VoiceOver has been read, and when. A live log arrives a line at a time and hearing it
    /// that way is impossible: what is spoken is a second's worth at once.
    @State private var spokenTo = 0
    @State private var spokenAt = Date.distantPast

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            InspectorSection(title: "Log") {
                Text(standing)
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                    .lineLimit(1)
            }
            body_
        }
    }

    /// What the header says on the right: how much there is, and whether the view is still moving
    /// with it. Said once, in the section's own line, rather than left for the reader to work out
    /// from whether the pill is up — the pill is the way BACK, not the state.
    private var standing: String {
        if missing, lines.isEmpty { return "no log yet" }
        var parts = ["\(lines.count) line\(lines.count == 1 ? "" : "s")"]
        parts.append(following ? "following" : "not following")
        return parts.joined(separator: " · ")
    }

    private var body_: some View {
        ZStack(alignment: .bottom) {
            ScrollViewReader { proxy in
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 3) {
                        ForEach(lines.indices, id: \.self) { index in
                            LogLine(text: lines[index]).id(index)
                        }
                    }
                    .padding(.horizontal, Metrics.contentMargin)
                    .padding(.top, 4)
                    .padding(.bottom, 12)
                }
                // The only scroll rule in the app: never yank the view back while somebody is
                // reading. Scrolling away stops the follow, and reaching the end resumes it —
                // which is the gesture people already make without being told.
                .onScrollGeometryChange(for: Bool.self) { geometry in
                    geometry.contentOffset.y + geometry.containerSize.height
                        >= geometry.contentSize.height - 8
                } action: { _, atEnd in
                    guard settled else { return }
                    following = atEnd
                    if atEnd { pending = 0 }
                }
                .onChange(of: lines.count, initial: true) { _, count in
                    speak(upTo: count)
                    guard count > 0 else { return }
                    guard following || !settled else { return }
                    proxy.scrollTo(count - 1, anchor: .bottom)
                    settled = true
                }
            }
            .accessibilityLabel("Run log")
            .accessibilityAddTraits(.updatesFrequently)

            if !following && pending > 0 {
                Button("\(pending) new line\(pending == 1 ? "" : "s") · Jump to end") {
                    following = true
                    pending = 0
                }
                .buttonStyle(.borderedProminent)
                .font(Typography.meta)
                .padding(.bottom, 10)
            }
        }
        // The log takes whatever the facts above it did not, and asks for no floor of its own: it is
        // the last flexible thing in a stack that must never total more than the column it is given,
        // and a minimum here is what let that stack overflow and clip its own buttons off the bottom
        // edge. It is still what the panel is for — it is simply the part that yields, rather than
        // the part that pushes.
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .task(id: path) { await follow() }
    }

    /// The log as a live region: polite, and grouped into a second's worth of lines. It only speaks
    /// while the view is following, which is the same rule the scrolling obeys — somebody reading
    /// further up has left the end of the log, and having it read to them anyway is the audible
    /// version of yanking the scroll back.
    private func speak(upTo count: Int) {
        let now = Date.now
        // The first fill is the log that was already there, however many hundreds of lines. It is
        // read by moving through the region, not by having it recited on arrival.
        guard spokenAt != .distantPast else {
            spokenTo = count
            spokenAt = now
            return
        }
        guard count >= spokenTo else {
            spokenTo = count
            return
        }
        guard following, count > spokenTo, now.timeIntervalSince(spokenAt) >= 1 else { return }
        let fresh = lines[spokenTo..<count].joined(separator: ". ")
        spokenTo = count
        spokenAt = now
        Spoken.murmur(fresh)
    }

    /// The log is read from its file rather than asked for over the socket: `in` answers with the
    /// last twenty lines, and following a live run needs all of them.
    ///
    /// Only what is new is read, and never on the main actor: an agent's log reaches megabytes, and
    /// re-reading and re-splitting the whole file once a second is a second of the main thread the
    /// window spends not drawing.
    private func follow() async {
        lines = seed
        offset = 0
        guard let path, !path.isEmpty else { return }
        var opened = false
        while !Task.isCancelled {
            let from = offset
            let chunk = await Task.detached(priority: .utility) {
                LogTail.read(path: path, from: from)
            }.value
            if let chunk {
                offset = chunk.offset
                if !opened || chunk.restarted {
                    opened = true
                    lines = chunk.lines
                } else if !chunk.lines.isEmpty {
                    lines += chunk.lines
                    if !following { pending += chunk.lines.count }
                }
            }
            try? await Task.sleep(for: .seconds(1))
        }
    }
}

/// One line of the log: the time in its own column, the body in a column that wraps under itself.
///
/// Flat, the wrapped half of a long line started back at the left margin, directly under the next
/// line's timestamp — so a continuation and a new entry looked identical and the column of times
/// stopped being a column at all. That is the whole reason this is two views and not one `Text`.
///
/// The brackets go with the split. They are telar's own framing around its own timestamp, and once
/// the time has a column and a colour of its own they are punctuation carrying nothing — which is
/// how the specification prints it too. Nothing else is touched: a line the engine did not stamp,
/// which is anything the agent itself wrote, keeps every character it came with and simply starts
/// where the other bodies do.
struct LogLine: View {
    var text: String

    var body: some View {
        let line = LogLine.split(text)
        HStack(alignment: .top, spacing: 8) {
            Text(line.time)
                .font(Typography.mono)
                .foregroundStyle(.primary.opacity(0.4))
                .lineLimit(1)
                .frame(width: LogLine.timeWidth, alignment: .leading)
            Text(line.body)
                .font(Typography.mono)
                .foregroundStyle(.primary.opacity(0.72))
                .frame(maxWidth: .infinity, alignment: .leading)
                // The engine's own nesting, as an offset rather than as the spaces it was written
                // with. Left in the string it only indents the FIRST line: everything a long entry
                // wrapped onto came back out to the column and sat a step to the left of the line it
                // belongs to, which is the same confusion the time column was split off to end.
                .padding(.leading, CGFloat(line.indent) * LogLine.charWidth)
        }
        .textSelection(.enabled)
    }

    /// The gutter every body hangs off: exactly eight digits of the app's own monospaced face,
    /// measured rather than guessed. Guessed at 56 it came out a point short and every timestamp in
    /// the log rendered as `19:04:…`, which is the one string in this view that must never be
    /// abbreviated. A constant here also goes stale the day the type scale moves.
    static let timeWidth: CGFloat = {
        let font = NSFont.monospacedSystemFont(ofSize: 11.5, weight: .regular)
        return ceil(("00:00:00" as NSString).size(withAttributes: [.font: font]).width)
    }()

    static let charWidth: CGFloat = timeWidth / 8

    struct Parts: Equatable {
        var time: String
        /// How many spaces the engine wrote in front of this entry, taken out of the string so the
        /// whole line can be offset by them instead of only its first row.
        var indent: Int
        var body: String
    }

    /// Only an exact `[hh:mm:ss]` at the very front, and only one space after it. Anything else is
    /// somebody else's text and is left whole — a line that merely happens to start with a bracket
    /// must not lose it, and neither may an unstamped line lose the spaces it was written with.
    static func split(_ line: String) -> Parts {
        let c = Array(line)
        guard c.count >= 10, c[0] == "[", c[9] == "]",
              c[3] == ":", c[6] == ":",
              c[1].isNumber, c[2].isNumber, c[4].isNumber,
              c[5].isNumber, c[7].isNumber, c[8].isNumber
        else { return Parts(time: "", indent: 0, body: line) }
        var rest = line.index(line.startIndex, offsetBy: 10)
        if rest < line.endIndex, line[rest] == " " { rest = line.index(after: rest) }
        var indent = 0
        while rest < line.endIndex, line[rest] == " " {
            indent += 1
            rest = line.index(after: rest)
        }
        return Parts(time: String(c[1..<9]), indent: indent, body: String(line[rest...]))
    }
}

/// Reading the tail of a file that is being written to at the same time.
enum LogTail {
    struct Chunk: Sendable {
        var lines: [String]
        var offset: UInt64
        /// The file is shorter than what has already been read — it was truncated or replaced, and
        /// what is held is no longer a prefix of it.
        var restarted: Bool
    }

    /// Whole lines only. A log being appended to ends mid-line often enough that emitting the tail
    /// as it is would show half a line and then show it again complete; the offset stops at the
    /// last newline instead, and the rest arrives on the next read.
    static func read(path: String, from offset: UInt64) -> Chunk? {
        guard let handle = FileHandle(forReadingAtPath: path) else { return nil }
        defer { try? handle.close() }
        guard let end = try? handle.seekToEnd() else { return nil }
        let restarted = end < offset
        let start = restarted ? 0 : offset
        guard end > start, (try? handle.seek(toOffset: start)) != nil,
              let data = try? handle.read(upToCount: Int(end - start)),
              let last = data.lastIndex(of: 0x0A)
        else { return Chunk(lines: [], offset: start, restarted: restarted) }

        let whole = data[data.startIndex...last]
        let lines = String(decoding: whole, as: UTF8.self)
            .split(separator: "\n", omittingEmptySubsequences: false)
            .dropLast()
            .map(String.init)
        return Chunk(lines: lines, offset: start + UInt64(whole.count), restarted: restarted)
    }
}
