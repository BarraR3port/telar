import SwiftUI

/// One repository's board. Three groups, always the same three, always in this order — when a group
/// is empty its header disappears and the layout does not move. Inside each group the order is by
/// urgency, not by number or date: the user arrives looking for the worst thing.
struct BoardView: View {
    var repo: RepoModel

    @Environment(\.colorScheme) private var scheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.controlActiveState) private var activeState
    @Environment(ActionCenter.self) private var center
    @Environment(Navigation.self) private var navigation
    @AppStorage(Preference.compactRows) private var compactPreference = false
    @State private var inspecting: Inspection?
    /// The order the rows are in, held still. Urgency changes on every event the daemon pushes, and
    /// a list that reorders itself under the eye is the worst thing a reading app can do — so the
    /// sort is only ever applied when the window comes back to the front. New work still appears
    /// while you read, at the end of its group; it is the places that hold.
    @State private var frozen: [String] = []
    /// Which row the keyboard is on. Its own thing and not the panel's selection: walking a list
    /// with ↑↓ must not open twenty panels on the way down.
    @State private var cursor: String?
    /// Whether the stage track is down to its last three nodes. Held as the ANSWER and not as the
    /// width it was read from: what decides it is the width the split view granted, and clipping
    /// changes the width the row asks for, so the two chase each other. See `settle`.
    @State private var trackClipped = false

    /// What the panel is showing. A row opens its whole work unit; a cadence run has no unit to
    /// open, so it opens itself.
    private enum Inspection: Equatable {
        case unit(String)
        case run(Run)
    }

    var body: some View {
        VStack(spacing: 0) {
            bands

            if let board = repo.board {
                // A cached board describes a world that has stopped moving. It is shown, not
                // hidden — knowing what was there is half the answer — but at 60%, so nobody reads
                // it as current.
                content(board).opacity(repo.isCached ? 0.6 : 1)
            } else if repo.isRunning {
                LoadingBoard()
            } else {
                DaemonStoppedView(repo: repo)
            }

            Hairline()
            StatusBar(repo: repo)
        }
        .background(Palette.bg(scheme))
        .inspector(isPresented: .init(get: { inspecting != nil },
                                      set: { if !$0 { inspecting = nil } })) {
            // Handed in rather than inherited: what the panel reads it from is the window's
            // hierarchy, and how a presentation is hosted is not something to bet a crash on.
            panel
                .environment(center)
                .environment(navigation)
                .pane(.inspector)
                .inspectorColumnWidth(min: Metrics.inspectorMinWidth,
                                      ideal: Metrics.inspectorWidth,
                                      max: Metrics.inspectorMaxWidth)
        }
        .onChange(of: repo.units.map(\.id), initial: true) { _, ids in absorb(ids) }
        .onChange(of: activeState) { _, state in
            // The sort lands here and nowhere else. Coming back to the window is the one moment
            // where reordering costs nothing, because nothing was being read.
            if state.isForeground { frozen = repo.units.map(\.id) }
        }
    }

    /// The bands animate as a stack of their own rather than as part of the window: a band arriving
    /// pushes the board down over 220 ms, and nothing else on screen may move with it. Keyed on
    /// which bands are up, not on the board — otherwise every event the daemon pushes would animate
    /// a window whose bands did not change.
    ///
    /// Every band holds its sentence to a line count it cannot exceed, and that is what keeps the
    /// app up rather than what keeps it tidy. This view is a split view child: AppKit asks its
    /// hosting view for a minimum size, which is this stack measured against a very narrow width,
    /// and a sentence free to wrap answers that with a band hundreds of points tall. A minimum the
    /// window cannot satisfy is a constraint pass that never settles, and AppKit throws over it —
    /// `NSGenericException`, thrown from `SplitViewChildController.hostingView(_:didUpdateMinSize:)`,
    /// once, on the pause that put a second band on screen beside the daemon's own reply. The same
    /// rule the inspector's panel already lives by; see `IssueInspector`.
    private var bands: some View {
        VStack(spacing: 0) {
            ActionReport(repo: repo)
            if case .down(let since) = repo.connection, repo.board != nil {
                DaemonDownBand(repo: repo, since: since, now: repo.now)
                    .transition(.opacity)
            }
            if repo.board?.staleConfig == true {
                StaleConfigBand().transition(.opacity)
            }
            if repo.isPaused {
                PausedBand(repo: repo, since: repo.pausedSince, now: repo.now)
                    .transition(.opacity)
            }
            if let first = repo.waiting.first {
                BoardAttentionBand(repo: repo, session: first, count: repo.waiting.count)
                    .transition(.opacity)
            }
        }
        .clipped()
        .animation(Motion.curve(Motion.band, reduced: reduceMotion), value: showing)
    }

    /// Which bands are up, and nothing about what they say. The attention band's sentence is
    /// rewritten on every tick — the wait gets a minute longer — and a rewrite is not an arrival.
    /// The report is not here: it brings its own, because two other screens show it too.
    private struct Bands: Equatable {
        var down: Bool
        var stale: Bool
        var paused: Bool
        var waiting: Bool
    }

    private var showing: Bands {
        Bands(down: !repo.isRunning && repo.board != nil,
              stale: repo.board?.staleConfig == true,
              paused: repo.isPaused,
              waiting: !repo.waiting.isEmpty)
    }

    /// New work joins the end of the order and finished work leaves it. Neither is a reorder: every
    /// row already on screen keeps its place, which is the whole point of holding the order at all.
    private func absorb(_ ids: [String]) {
        let known = Set(frozen), alive = Set(ids)
        var next = frozen.filter(alive.contains)
        next.append(contentsOf: ids.filter { !known.contains($0) })
        if next != frozen { frozen = next }
    }

    /// Two thresholds and not one, because this decision feeds back into the width it was taken
    /// from — see `Metrics.trackGiveBackWidth` for what a single one costs.
    private func settle(_ board: CGFloat) {
        guard board > 0 else { return }
        if trackClipped {
            if board >= Metrics.trackGiveBackWidth { trackClipped = false }
        } else if board < Metrics.trackFullWidth {
            trackClipped = true
        }
    }

    /// The units in the held order. Anything the order has never seen sorts after everything it
    /// has, in the urgency order it arrived in.
    private func ordered(_ units: [WorkUnit]) -> [WorkUnit] {
        guard !frozen.isEmpty else { return units }
        let rank = Dictionary(frozen.enumerated().map { ($1, $0) },
                              uniquingKeysWith: { first, _ in first })
        return units.enumerated().sorted { a, b in
            let ra = rank[a.element.id], rb = rank[b.element.id]
            if let ra, let rb { return ra < rb }
            if ra != nil { return true }
            if rb != nil { return false }
            return a.offset < b.offset
        }.map(\.element)
    }

    /// The unit is looked up again on every board, never held: the panel has to show what the
    /// daemon last said, not what it said when the row was clicked.
    @ViewBuilder
    private var panel: some View {
        switch inspecting {
        case .unit(let id):
            if let board = repo.board, let unit = repo.units.first(where: { $0.id == id }) {
                UnitInspector(repo: repo, unit: unit, board: board) { inspecting = nil }
            } else {
                Text("That work is no longer on the board")
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                    .padding(Metrics.contentMargin)
            }
        case .run(let run):
            RunInspector(repo: repo, run: run) { inspecting = nil }
        case nil:
            EmptyView()
        }
    }

    private func content(_ board: Board) -> some View {
        let units = ordered(repo.units)
        let given = units.filter(\.isExhausted)
        let flight = units.filter { !$0.isExhausted }
        // Past twenty rows the height drops to 32 pt on its own. Nothing else changes: no alternate
        // view, no table mode, no pagination.
        let compact = compactPreference || units.count > Metrics.compactThreshold

        return ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 0, pinnedViews: [.sectionHeaders]) {
                    // Only once GitHub has actually answered. Before that the queue and the backlog
                    // are both empty for the same reason nothing else is on this board — nobody
                    // could ask — and the design never paints "there is none" and "I don't know"
                    // the same way.
                    if flight.isEmpty && given.isEmpty && board.world.everRead {
                        NothingReady(repo: repo, board: board)
                    }
                    if !flight.isEmpty {
                        Section {
                            ForEach(flight) { unit in row(unit, board: board, compact: compact) }
                        } header: {
                            GroupHeader(title: "Work in flight") { capacity(board) }
                        }
                    }
                    if !given.isEmpty {
                        Section {
                            ForEach(given) { unit in row(unit, board: board, compact: compact) }
                        } header: {
                            GroupHeader(title: "Given up · telar stopped working on these") { EmptyView() }
                        }
                    }
                    if !board.looseRuns.isEmpty || !board.foreign.isEmpty || !board.cadences.isEmpty {
                        Section {
                            ForEach(board.looseRuns) { run in
                                LooseRunRow(run: run, now: repo.now) { show(run) }
                                    .contextMenu { LooseRunMenu(run: run, repo: repo, center: center) }
                            }
                            ForEach(board.cadences.filter { c in
                                !board.looseRuns.contains { $0.role == c.role }
                            }) { cadence in
                                CadenceRow(cadence: cadence, repo: repo, center: center)
                            }
                            ForEach(board.foreign) { branch in
                                ForeignRow(branch: branch, slots: board.maxParallel)
                                    .contextMenu {
                                        Button("Copy branch name") { Clipboard.copy(branch.branch) }
                                        Button("Open the agent's session") {
                                            OpenInApp.session(worktree: branch.branch)
                                        }
                                    }
                            }
                        } header: {
                            GroupHeader(title: "Not tied to an issue") { EmptyView() }
                        }
                    }
                }
                .padding(.bottom, Metrics.groupSpacing)
                // Keyed on the set and not on the sequence: a row arriving or leaving is worth 160 ms,
                // and the sort that lands when the window comes forward is worth none — you were not
                // looking at it, and animating it would be the reorder-under-the-eye by another route.
                .animation(Motion.curve(Motion.row, reduced: reduceMotion), value: Set(units.map(\.id)))
            }
            // The board is one focusable surface and the rows are a cursor inside it, rather than
            // thirty tab stops: walking a list is ↑↓, and Tab is for leaving it. The system's own
            // focus effect is off because the row draws the ring itself, on its own inset.
            .focusable()
            .focusEffectDisabled()
            // The rows in the order they are drawn in, which is not the order the units come in:
            // the exhausted ones are a group of their own, below. Walking a list has to follow the
            // eye, not the array.
            .onMoveCommand { walk($0, through: flight + given) }
            // ⏎ opens the row. ⌘⏎ puts a stopped one back to work — the specification keeps buttons
            // out of the rows, and the keyboard is the channel it leaves open instead.
            .onKeyPress(keys: [.return], phases: .down) { press in
                if press.modifiers.contains(.command) {
                    return resumeCursor(in: flight + given) ? .handled : .ignored
                }
                openCursor(in: flight + given)
                return .handled
            }
            // Escape belongs to the inspector first. It is only taken here when there is a cursor
            // to put away, and given back untouched when there is not.
            .onKeyPress(.escape) {
                guard cursor != nil else { return .ignored }
                cursor = nil
                return .handled
            }
            .onChange(of: cursor) { _, id in
                guard let id else { return }
                withAnimation(Motion.curve(Motion.row, reduced: reduceMotion)) {
                    proxy.scrollTo(id, anchor: .center)
                }
            }
            .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { settle($0) }
            // The track is 148 pt of the row and the title has to live in what is left. Under
            // 1000 pt it keeps only its last three nodes: where the work is, and where it came
            // from. Constant position between rows survives, which is the whole value of it.
            .environment(\.trackIsClipped, trackClipped)
        }
    }

    /// ↑↓ through the rows in the order they are drawn in, and no wrapping: the sidebar is a ring of
    /// four repositories, a board is a document, and running off the end of a document to land back
    /// at the top is how you lose your place.
    private func walk(_ direction: MoveCommandDirection, through units: [WorkUnit]) {
        let ids = units.map(\.id)
        guard !ids.isEmpty else { return }
        switch direction {
        case .up, .down:
            let step = direction == .up ? -1 : 1
            guard let current = cursor, let index = ids.firstIndex(of: current) else {
                cursor = direction == .up ? ids.last : ids.first
                return
            }
            cursor = ids[min(max(0, index + step), ids.count - 1)]
        default:
            break
        }
    }

    /// Return is the same gesture as the click, and it opens the same panel. With no cursor yet it
    /// takes the first row: pressing it on a board you have not walked is a request to start.
    private func openCursor(in units: [WorkUnit]) {
        guard let unit = units.first(where: { $0.id == cursor }) ?? units.first else { return }
        cursor = unit.id
        open(unit)
    }

    /// False when the row under the cursor has nothing to resume, so the key is given back to the
    /// system rather than swallowed on a row where it does nothing.
    private func resumeCursor(in units: [WorkUnit]) -> Bool {
        guard repo.isRunning, let unit = units.first(where: { $0.id == cursor }),
              let plan = WorkResume.plan(for: unit, repo: repo) else { return false }
        center.ask(WorkResume.confirm(plan, unit: unit, repo: repo))
        return true
    }

    private func row(_ unit: WorkUnit, board: Board, compact: Bool) -> some View {
        WorkRow(
            unit: unit, board: board, now: repo.now, compact: compact,
            isSelected: inspecting == .unit(unit.id),
            hasCursor: cursor == unit.id,
            open: { cursor = unit.id; open(unit) })
        .id(unit.id)
        .contextMenu { WorkUnitMenu(unit: unit, repo: repo, center: center) }
        .transition(.opacity)
    }

    /// One click is the whole gesture, and it always lands in the same place: the panel, showing
    /// this unit's state. Nothing opens inside the row any more — a row that grows moves every row
    /// under it, and the answer was never the same size twice.
    private func open(_ unit: WorkUnit) {
        inspecting = inspecting == .unit(unit.id) ? nil : .unit(unit.id)
    }

    private func show(_ run: Run) {
        if case .run(let current) = inspecting, current.key == run.key {
            inspecting = nil
            return
        }
        inspecting = .run(run)
    }

    /// The only "chart" in the app, and it is not a metric: one segment per in-flight slot. An
    /// inventory of places.
    @ViewBuilder
    private func capacity(_ board: Board) -> some View {
        let saturated = board.world.inFlight >= board.maxInFlight && !board.world.issues.isEmpty
        HStack(spacing: 8) {
            Text("\(board.world.inFlight) of \(board.maxInFlight) issues · \(board.runs.count) of \(board.maxParallel) runs")
                .font(Typography.meta)
                .foregroundStyle(saturated ? StateTone.live.color(scheme) : .primary.opacity(Typography.metaOpacity))
            HStack(spacing: 2) {
                ForEach(0..<max(board.maxInFlight, 1), id: \.self) { i in
                    RoundedRectangle(cornerRadius: 1)
                        .fill(i < board.world.inFlight
                              ? StateTone.live.color(scheme)
                              : Palette.text(scheme).opacity(0.16))
                        .frame(width: 20, height: 4)
                }
            }
        }
    }
}

// MARK: - The work row

/// The unit of work: one row, 44 pt, with the stage track. The compressed timeline is what lets the
/// eye compare where two pieces of work are without reading a word.
struct WorkRow: View {
    var unit: WorkUnit
    var board: Board
    var now: Date
    var compact: Bool
    var isSelected: Bool
    var hasCursor: Bool = false
    var open: () -> Void

    @Environment(\.colorScheme) private var scheme
    @Environment(\.colorSchemeContrast) private var contrast

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Button(action: open) {
                row
            }
            .buttonStyle(.plain)
            // One element with a complete sentence, and a button rather than a tap gesture: a
            // gesture is reachable by pointer only, and opening a row is the whole screen.
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(spoken)
            .accessibilityAddTraits(isSelected ? [.isSelected] : [])

            Hairline().padding(.leading, Metrics.rowLeading)
        }
    }

    private var row: some View {
        HStack(spacing: 10) {
                Text(unit.number.map(String.init) ?? "—")
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                    .frame(width: 34, alignment: .trailing)

                VStack(alignment: .leading, spacing: 1) {
                    Text(unit.title).font(Typography.body).lineLimit(1)
                    HStack(spacing: 5) {
                        Text(status.text)
                            .font(Typography.meta)
                            .foregroundStyle(phraseColor)
                        if !cost.isEmpty {
                            Text("· \(cost)")
                                .font(Typography.meta)
                                .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                        }
                    }
                    .lineLimit(1)
                }

                Spacer(minLength: 12)

                if let complexity = unit.complexity {
                    Tag(text: complexity)
                }
                StageTrack(unit: unit)
                Text(age)
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                    .frame(width: 52, alignment: .trailing)
            }
        .padding(.leading, Metrics.rowLeading)
        .padding(.trailing, Metrics.rowTrailing)
        // A minimum and not a height: at the larger Dynamic Type sizes 44 pt is not enough for two
        // lines of text, and the row is what has to give. Below that nothing moves — the content of
        // an ordinary row is well inside it.
        .frame(minHeight: compact ? Metrics.workRowCompact : Metrics.workRow)
        .background(rowTint)
        .overlay { focusRing }
        .contentShape(.rect)
    }

    /// 2 pt in the accent, inset by 2 pt from the row. Drawn here rather than left to the system
    /// because the system's ring hugs a button's own bounds, and what the eye needs to find is the
    /// row — including the tinted ground that says why it matters.
    private var focusRing: some View {
        RoundedRectangle(cornerRadius: Metrics.controlRadius)
            .strokeBorder(Palette.accent, lineWidth: 2)
            .padding(2)
            .opacity(hasCursor ? 1 : 0)
    }

    private var status: WorkUnit.Status { unit.status(at: now, base: board.base) }

    /// Only weight 1 gets a tinted row. At most a band and its rows: if more than six wanted one at
    /// once, they would collapse into a single summary instead. The row the panel is showing is
    /// marked in neutral grey, over that tint: which row you are reading is not news about the work.
    private var rowTint: Color {
        let selection = isSelected ? Palette.text(scheme).opacity(0.07) : .clear
        guard status.weight == 1 else { return selection }
        let tone: StateTone = unit.needsYou ? .attention : .spent
        return tone.wash(scheme, increased: contrast == .increased, at: isSelected ? 0.16 : 0.09)
    }

    private var phraseColor: Color {
        status.tone(needsYou: unit.needsYou)?.color(scheme)
            ?? Palette.text(scheme).opacity(Typography.metaOpacity)
    }

    private var age: String {
        if let run = unit.liveRun { return WorkUnit.short(run.age(at: now)) }
        if let last = unit.runs.map(\.started).max() { return WorkUnit.short(now.timeIntervalSince(last)) }
        return "—"
    }

    /// What the agent working on this unit is costing, beside the phrase and never instead of it: a
    /// row where nothing is running says nothing, and so does one running `merge` or `ci`, which are
    /// not agents. The count is here because the fan-out behind a single `working` row was invisible
    /// from outside the session; the list of them lives in the panel.
    private var cost: String {
        guard let run = unit.liveRun else { return "" }
        var parts: [String] = []
        if !run.spend.isEmpty { parts.append(run.spend) }
        let fanned = run.subagents.count
        if fanned > 0 { parts.append("\(fanned) subagent\(fanned == 1 ? "" : "s")") }
        return parts.joined(separator: " · ")
    }

    /// One element with a complete sentence, not six nodes read one at a time.
    private var spoken: String {
        var parts: [String] = []
        if let n = unit.number { parts.append("Issue \(n)") }
        parts.append(unit.title)
        parts.append(status.text)
        if !cost.isEmpty { parts.append(cost) }
        if let stage = unit.currentStage {
            parts.append("stage \(stage.rawValue + 1) of \(Stage.allCases.count), \(stage.label)")
        }
        return parts.joined(separator: ". ")
    }
}

extension WorkUnit.Status {
    /// The colour only ever says how much this is asking of you — nil is "nothing, right now", and
    /// reads as ordinary text wherever the phrase is printed.
    func tone(needsYou: Bool) -> StateTone? {
        switch weight {
        case 1: needsYou ? .attention : .spent
        case 2: .fail
        default: nil
        }
    }
}

/// Six fixed nodes: Issue → Branch → PR → CI → Review → Merge. 148 pt, and the value is that the
/// position is constant between rows.
struct StageTrack: View {
    var unit: WorkUnit

    @Environment(\.colorScheme) private var scheme
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.trackIsClipped) private var clipped

    var body: some View {
        let states = unit.track
        // Past two Dynamic Type steps the track stops scaling and gives way to its own status word:
        // the signal degrades to language, never to nothing.
        if typeSize >= .accessibility1 {
            Text(unit.currentStage?.label ?? "—")
                .font(Typography.meta)
                .frame(width: Metrics.trackWidth, alignment: .leading)
        } else {
            // Below 1000 pt of board the track keeps its last three nodes only. The indices stay
            // absolute so the conflict rule still dims everything after the diamond, whether or not
            // the diamond itself is one of the three still on screen.
            let visible = Array(clipped ? states.indices.suffix(3) : states.indices[...])
            HStack(spacing: 0) {
                ForEach(visible, id: \.self) { index in
                    node(states[index], dimmed: dimmed(states, index))
                    if index != visible.last {
                        Rectangle()
                            .fill(Palette.text(scheme).opacity(dimmed(states, index + 1) ? 0.06 : 0.16))
                            .frame(width: Metrics.trackRail, height: 1)
                    }
                }
            }
            .frame(width: clipped ? Metrics.trackShortWidth : Metrics.trackWidth, alignment: .leading)
            // The node fills and the ring moves on to the next one. 180 ms and no bounce: a stage
            // advancing is a step, not an achievement.
            .animation(Motion.curve(Motion.phase, reduced: reduceMotion), value: states)
            .accessibilityElement(children: .ignore)
            .accessibilityValue(spokenStage)
        }
    }

    /// "stage 4 of 6, CI failing" — the node's own state, not the node's name, which is what tells
    /// somebody who cannot see the track what the track is showing.
    private var spokenStage: String {
        guard let stage = unit.currentStage else { return "not started" }
        let word = unit.track[stage.rawValue].tone?.label ?? stage.label
        return "stage \(stage.rawValue + 1) of \(Stage.allCases.count), \(word)"
    }

    /// Everything after a conflict fades to 30%: a conflicting PR is dead even with a green CI.
    private func dimmed(_ states: [StageState], _ index: Int) -> Bool {
        guard let conflict = states.firstIndex(of: .conflict) else { return false }
        return index > conflict
    }

    @ViewBuilder
    private func node(_ state: StageState, dimmed: Bool) -> some View {
        Group {
            switch state {
            case .past: Circle().fill(Palette.text(scheme).opacity(0.45))
            case .present: StateMark(tone: .live, size: Metrics.trackNode)
            case .future: StateMark(tone: .absent, size: Metrics.trackNode)
            case .failed: StateMark(tone: .fail, size: Metrics.trackNode)
            case .conflict: StateMark(tone: .conflict, size: Metrics.trackNode)
            }
        }
        .frame(width: Metrics.trackNode, height: Metrics.trackNode)
        .opacity(dimmed ? 0.3 : 1)
    }
}

struct Tag: View {
    var text: String

    @Environment(\.colorScheme) private var scheme

    var body: some View {
        Text(text)
            .font(Typography.label)
            .foregroundStyle(.primary.opacity(0.75))
            .padding(.horizontal, 6)
            .padding(.vertical, 2)
            .background(Palette.text(scheme).opacity(0.08), in: .rect(cornerRadius: Metrics.tagRadius))
    }
}

// MARK: - Nothing to start

/// What the board says when no issue carries the ready label. The only piece of the app that is
/// deliberately large without being an alarm: nothing is wrong, telar has simply run out of work it
/// is allowed to start, and a board that goes blank says that so quietly it reads as "all done" —
/// with thirteen issues open on GitHub. So it says the three things a blank screen cannot: that
/// nothing is labelled, what else is open and why none of it counts, and which role moves it.
struct NothingReady: View {
    var repo: RepoModel
    var board: Board

    @Environment(ActionCenter.self) private var center
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(headline).font(Typography.display)
            Text(sentence)
                .font(Typography.body)
                .foregroundStyle(.primary.opacity(0.8))
                .fixedSize(horizontal: false, vertical: true)
            if !groups.isEmpty {
                Text(breakdown)
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                    .fixedSize(horizontal: false, vertical: true)
                exits
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, Metrics.contentMargin)
        .padding(.vertical, 20)
        .background(Palette.surface(scheme))
        .overlay(alignment: .bottom) { Hairline() }
        .accessibilityElement(children: .contain)
    }

    private var groups: [(hold: BacklogIssue.Hold, issues: [BacklogIssue])] { board.backlogByHold }

    private var ready: String { board.readyLabel.isEmpty ? "ready" : board.readyLabel }

    private var headline: String {
        groups.isEmpty ? "Nothing left to work on" : "Nothing is ready to work on"
    }

    private var sentence: String {
        groups.isEmpty
            ? "No open issue carries the \(ready) label, and nothing else is open on GitHub either. "
            + "telar starts nothing until somebody files work."
            : "No open issue carries the \(ready) label, so telar will not start any new work."
    }

    /// The counts and the reason for each, in one line: the point is not the total but that every
    /// one of them is held for something a human recognises.
    private var breakdown: String {
        let count = board.world.backlog.count
        let reasons = groups.map { $0.hold.short($0.issues.count) }.joined(separator: " · ")
        return "\(count) open issue\(count == 1 ? "" : "s") \(count == 1 ? "is" : "are") "
             + "waiting outside the queue — \(reasons)."
    }

    /// The way out, and only the roles that are actually a way out of what is on screen: triage
    /// appears when what the backlog is missing is estimates, and not otherwise.
    @ViewBuilder
    private var exits: some View {
        let unestimated = board.world.backlog.filter { $0.size == nil }.count
        VStack(alignment: .leading, spacing: 8) {
            Text("project-manager labels \(ready) every issue that is unblocked and has acceptance "
                 + "criteria a command can check. It runs once a day on its own."
                 + (unestimated >= 3
                    ? " \(unestimated) of them have no complexity estimate either, which triage does in one pass."
                    : ""))
                .font(Typography.meta)
                .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                .fixedSize(horizontal: false, vertical: true)
            HStack(spacing: 8) {
                if let manager = board.role("project-manager") {
                    Button("Run project-manager") {
                        center.ask(RoleLaunch.confirm(role: manager, repo: repo))
                    }
                    .buttonStyle(.bordered)
                    .disabled(!repo.isRunning || repo.isBusyWith(role: "project-manager"))
                }
                if unestimated >= 3, let triage = board.role("triage") {
                    Button("Run triage") {
                        center.ask(RoleLaunch.confirm(role: triage, repo: repo, vars: ["SCOPE": "missing"]))
                    }
                    .buttonStyle(.bordered)
                    .disabled(!repo.isRunning || repo.isBusyWith(role: "triage"))
                }
            }
            .padding(.top, 2)
        }
    }
}

extension BacklogIssue.Hold {
    /// The vocabulary of the backlog, in one place: the board's message counts these reasons and the
    /// queue prints them in full, and two screens that named the same state differently would be two
    /// states as far as anybody reading them is concerned.
    var name: String {
        switch self {
        case .blocked: "Blocked"
        case .proposal: "Proposed by the researcher"
        case .needsSpec: "No verifiable acceptance criteria"
        case .untriaged: "Not judged yet"
        case .other(let raw): "Held as “\(raw)”"
        }
    }

    func short(_ count: Int) -> String {
        switch self {
        case .blocked: "\(count) blocked on a decision"
        case .proposal: "\(count) waiting for you to approve"
        case .needsSpec: "\(count) without verifiable acceptance criteria"
        case .untriaged: "\(count) nobody has judged yet"
        case .other(let raw): "\(count) held as “\(raw)”"
        }
    }

    /// What the state means, why the dispatcher passes over it, and what it takes to reach the ready
    /// label — which for a proposal is the user themselves, and for nothing else is telar.
    func why(ready: String) -> String {
        switch self {
        case .blocked:
            "A decision no agent can make is missing. telar leaves these alone until a human answers "
            + "on the issue; once it is answered, the next project-manager pass can label it \(ready)."
        case .proposal:
            "The researcher opened these and is not allowed to queue its own work — a proposal "
            + "becomes work when you say so. Add the \(ready) label on GitHub and the dispatcher "
            + "picks it up on the next tick."
        case .needsSpec:
            "Nothing here can be checked with a command, so no agent can tell whether it finished. "
            + "Write acceptance criteria something can verify and the next project-manager pass "
            + "labels it \(ready)."
        case .untriaged:
            "The project-manager has not judged these yet. It runs once a day and labels \(ready) "
            + "everything that is unblocked and verifiable — running it now does the same pass."
        case .other(let raw):
            "This daemon holds these for a reason this build of the app does not know. “\(raw)” is "
            + "the engine's own word, quoted as it came."
        }
    }
}

struct GroupHeader<Trailing: View>: View {
    var title: String
    @ViewBuilder var trailing: Trailing

    @Environment(\.colorScheme) private var scheme

    var body: some View {
        HStack {
            Text(title)
                .font(Typography.label).textCase(.uppercase).kerning(0.6)
                .foregroundStyle(.primary.opacity(0.55))
            Spacer()
            trailing
        }
        .padding(.horizontal, Metrics.contentMargin)
        .padding(.top, Metrics.groupSpacing)
        .padding(.bottom, 6)
        .background(Palette.bg(scheme))
    }
}
