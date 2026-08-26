import SwiftUI

/// The two marks a row on this screen can carry, in the vocabulary the board's rows already use: the
/// row the panel is showing, in neutral grey — which row you are reading is not news about the work
/// — and the row the keyboard is on, inside a 2 pt accent ring drawn on the row's own inset rather
/// than on the button's bounds.
private extension View {
    func queueRowMarks(showing: Bool, hasCursor: Bool, scheme: ColorScheme) -> some View {
        background(showing ? Palette.text(scheme).opacity(0.07) : .clear)
            .overlay {
                RoundedRectangle(cornerRadius: Metrics.controlRadius)
                    .strokeBorder(Palette.accent, lineWidth: 2)
                    .padding(2)
                    .opacity(hasCursor ? 1 : 0)
            }
    }
}

/// The queue, in real dispatch order and numbered, because its value is answering "when does mine
/// come up?". It is also the only screen where a human wins in ten seconds.
struct QueueView: View {
    var repo: RepoModel

    @Environment(ActionCenter.self) private var center
    @Environment(\.colorScheme) private var scheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    /// Which issue the panel is showing, and which row the keyboard is on. Two different things, the
    /// same way the board keeps them apart: walking a list with ↑↓ must not open twenty panels on
    /// the way down.
    @State private var inspecting: Int?
    @State private var cursor: Int?
    /// The issues a reference was followed from, oldest first. A row opens on an empty trail: you
    /// arrived at it, you did not come from anywhere.
    @State private var trail: [Int] = []

    var body: some View {
        VStack(spacing: 0) {
            ActionReport(repo: repo)
            if unestimated.count >= 3 { triageBanner }
            list
            if let cut = firstBlocked {
                Text("Nothing below #\(cut) will start until a slot frees up.")
                    .font(Typography.meta)
                    .lineLimit(2)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, Metrics.contentMargin)
                    .padding(.vertical, 10)
            }
        }
        .background(Palette.bg(scheme))
        .inspector(isPresented: .init(get: { inspecting != nil },
                                      set: { if !$0 { inspecting = nil } })) {
            // Handed in rather than inherited, for the same reason the board's panel does it: what
            // the panel reads it from is the window's hierarchy, and how a presentation is hosted is
            // not something to bet a crash on.
            panel
                .environment(center)
                .pane(.inspector)
                .inspectorColumnWidth(min: Metrics.inspectorMinWidth,
                                      ideal: Metrics.inspectorWidth,
                                      max: Metrics.inspectorMaxWidth)
        }
    }

    private var list: some View {
        ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(spacing: 0) {
                    // With the queue empty this screen used to be a blank page under a header, which
                    // answers "when does mine come up?" with silence. The message comes first and the
                    // breakdown under it says what is there instead.
                    if ordered.isEmpty, let board = repo.board, board.world.everRead {
                        NothingReady(repo: repo, board: board)
                    }
                    ForEach(Array(ordered.enumerated()), id: \.element.id) { index, issue in
                        row(index + 1, issue)
                        Hairline().padding(.leading, Metrics.contentMargin)
                    }
                    if let board = repo.board, !board.world.backlog.isEmpty {
                        BacklogSection(repo: repo, board: board, showing: inspecting,
                                       cursor: cursor, open: open)
                    }
                }
            }
            // One focusable surface with a cursor inside it, not one tab stop per issue — the same
            // shape the board has, and the queue is the longer list of the two.
            .focusable()
            .focusEffectDisabled()
            .onMoveCommand { walk($0) }
            .onKeyPress(keys: [.return], phases: .down) { _ in
                openCursor()
                return .handled
            }
            // Escape belongs to the panel first. It is only taken here when there is a cursor to put
            // away, and given back untouched when there is not.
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
        }
    }

    /// The issue is looked up again on every board, never held: the panel has to show what the
    /// daemon last said, not what it said when the row was clicked.
    @ViewBuilder
    private var panel: some View {
        if let number = inspecting, let board = repo.board {
            IssueInspector(
                repo: repo, board: board, number: number,
                position: ordered.firstIndex { $0.number == number }.map { $0 + 1 },
                cameFrom: trail.last,
                follow: follow,
                back: back,
                close: { inspecting = nil; trail = [] })
        } else {
            Text("That issue is no longer open")
                .font(Typography.meta)
                .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                .padding(Metrics.contentMargin)
        }
    }

    /// One click, one panel, and the second click on the same row closes it — the board's gesture,
    /// unchanged, so the two screens open work the same way.
    ///
    /// The panel opens on the next turn of the run loop and never inside the click. Opening it
    /// rebuilds the window's tree — the split item, the list's scroller, the panel's own — and the
    /// click that asks for it lands in the middle of the layout pass already running, which is one
    /// of the two ways this screen managed to ask AppKit for more constraint passes than it has.
    /// The same reason `ActionCenter.ask` defers, and the cross-fade in `Navigation`.
    private func open(_ number: Int) {
        cursor = number
        Task { @MainActor in
            inspecting = inspecting == number ? nil : number
            trail = []
        }
    }

    /// A reference inside a description, answered here instead of in a browser. The issue it points
    /// at need not be in the queue or even open: the panel reads it by number, and what it says
    /// about where it stands is true whichever list it is in, or none.
    ///
    /// Deferred like the click that opens the panel, and for the same reason: this replaces the
    /// panel's whole content — the fields, the body, the height — from inside the click that asked
    /// for it, which is one layout pass the window is already in the middle of.
    private func follow(_ number: Int) {
        Task { @MainActor in
            if let current = inspecting { trail.append(current) }
            inspecting = number
            if walkable.contains(number) { cursor = number }
        }
    }

    private func back() {
        Task { @MainActor in
            guard let previous = trail.popLast() else { return }
            inspecting = previous
            if walkable.contains(previous) { cursor = previous }
        }
    }

    /// Every row on the screen in the order it is drawn in: the queue, then the backlog group by
    /// group. Walking a list has to follow the eye, not the arrays it came from.
    private var walkable: [Int] {
        ordered.map(\.number)
            + (repo.board?.backlogByHold.flatMap { $0.issues.map(\.number) } ?? [])
    }

    /// ↑↓ and no wrapping: a queue is a document, and running off the end of one to land back at the
    /// top is how you lose your place.
    private func walk(_ direction: MoveCommandDirection) {
        let ids = walkable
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

    /// With no cursor yet it takes the first row: pressing ⏎ on a queue you have not walked is a
    /// request to start.
    private func openCursor() {
        guard let number = cursor ?? walkable.first else { return }
        open(number)
    }

    /// Human request first, then priority, then oldest — the dispatcher's own order.
    private var ordered: [QueuedIssue] {
        guard let board = repo.board else { return [] }
        let request = board.request
        return board.world.issues.sorted { a, b in
            let ra = rank(a, request: request), rb = rank(b, request: request)
            if ra.requested != rb.requested { return ra.requested < rb.requested }
            if ra.priority != rb.priority { return ra.priority < rb.priority }
            return a.number < b.number
        }
    }

    /// The dispatcher's own order: what a human asked for first, then priority, then oldest.
    private func rank(_ issue: QueuedIssue, request: String) -> (requested: Int, priority: Int) {
        let requested = issue.isRequested(request) ? 0 : 1
        let priority = ["P0", "P1", "P2"].firstIndex { issue.labels.contains($0) } ?? 3
        return (requested, priority)
    }

    private var unestimated: [QueuedIssue] { ordered.filter { $0.size == nil } }

    private var firstBlocked: Int? {
        guard let board = repo.board, board.world.inFlight >= board.maxInFlight else { return nil }
        let free = max(0, board.maxInFlight - board.world.inFlight)
        return ordered.count > free ? free + 1 : nil
    }

    // Bounded for the reason every band in this app is: a banner is a split view child's own
    // height, measured against a very narrow width, and a sentence free to wrap answers that with
    // a minimum the window cannot satisfy. See `BoardView.bands`.
    private var triageBanner: some View {
        HStack(spacing: 12) {
            VStack(alignment: .leading, spacing: 2) {
                Text("\(unestimated.count) of \(ordered.count) ready issues have no complexity estimate")
                    .font(Typography.body)
                    .lineLimit(2)
                Text("Without one, telar picks the role's default model. triage estimates them all in one pass.")
                    .font(Typography.meta)
                    .lineLimit(3)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
            }
            Spacer()
            if let role = repo.board?.role("triage") {
                Button("Run triage") {
                    center.ask(RoleLaunch.confirm(role: role, repo: repo, vars: ["SCOPE": "missing"]))
                }
                .buttonStyle(.bordered)
                .disabled(!repo.isRunning || repo.isBusyWith(role: "triage"))
            }
        }
        .padding(.horizontal, Metrics.contentMargin)
        .padding(.vertical, 12)
        .background(Palette.surface(scheme))
        .overlay(alignment: .bottom) { Hairline() }
    }

    private func row(_ position: Int, _ issue: QueuedIssue) -> some View {
        Button { open(issue.number) } label: {
            HStack(spacing: 10) {
                Text("\(position)")
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(0.45))
                    .frame(width: 24, alignment: .trailing)
                if let request = repo.board?.request, issue.isRequested(request) { Tag(text: request) }
                if let priority = issue.priority { Tag(text: priority) }
                Text(issue.title).font(Typography.body).lineLimit(1)
                Spacer()
                // A missing estimate is not an error: a dotted circle and a grey word.
                if let size = issue.size {
                    Text(size).font(Typography.meta).foregroundStyle(.primary.opacity(Typography.metaOpacity))
                } else {
                    HStack(spacing: 5) {
                        StateMark(tone: .absent, size: 8)
                        Text("not estimated")
                            .font(Typography.meta)
                            .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                    }
                }
                Text("#\(issue.number)")
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(0.45))
                    .frame(width: 46, alignment: .trailing)
            }
            .padding(.horizontal, Metrics.contentMargin)
            .frame(minHeight: Metrics.workRow)
            .queueRowMarks(showing: inspecting == issue.number,
                           hasCursor: cursor == issue.number, scheme: scheme)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .id(issue.number)
        .accessibilityAddTraits(inspecting == issue.number ? [.isSelected] : [])
        .contextMenu {
            if let board = repo.board {
                IssueCommands(number: issue.number, title: issue.title, labels: issue.labels,
                              repo: repo, board: board, center: center)
                if issue.size == nil, let triage = board.role("triage") {
                    Divider()
                    Button("Estimate the unlabelled issues…") {
                        center.ask(RoleLaunch.confirm(role: triage, repo: repo, vars: ["SCOPE": "missing"]))
                    }
                    .disabled(!repo.isRunning)
                }
            }
        }
    }
}

/// Everything open on GitHub that the dispatcher will not touch, grouped by why. It lives under the
/// queue because the queue's question is "when does mine come up?", and for these the honest answer
/// is "never, until somebody moves them" — which is only an answer if the screen also says what
/// moving them takes, and who has to do it.
struct BacklogSection: View {
    var repo: RepoModel
    var board: Board
    /// The queue owns both marks and the panel: a backlog row opens the same inspector, and the
    /// keyboard walks straight from the last queued issue into the first held one.
    var showing: Int?
    var cursor: Int?
    var open: (Int) -> Void

    @Environment(ActionCenter.self) private var center
    @Environment(\.colorScheme) private var scheme

    /// A plain stack inside the queue's lazy one. Nesting a second lazy container in the first buys
    /// nothing — the outer one has already decided to build this child — and it puts two sizing
    /// passes in the path of every row, which is how a window ends up asking itself for another
    /// constraints pass from inside the one it is running.
    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            GroupHeader(title: "Waiting in GitHub") {
                Text("\(board.world.backlog.count) open · none of them queued")
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
            }
            ForEach(board.backlogByHold, id: \.hold) { group in
                explanation(group.hold, count: group.issues.count)
                ForEach(group.issues) { issue in
                    row(issue, hold: group.hold)
                    Hairline().padding(.leading, Metrics.contentMargin)
                }
            }
        }
    }

    private var ready: String { board.readyLabel.isEmpty ? "ready" : board.readyLabel }

    private func explanation(_ hold: BacklogIssue.Hold, count: Int) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 8) {
                Text(hold.name).font(Typography.title)
                Text("\(count)")
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                Spacer()
                // The one group with a role behind it: what the manager does on its next pass is
                // exactly what these are waiting for, and it is a complete thought without an issue.
                if hold == .untriaged, let manager = board.role("project-manager") {
                    Button("Run project-manager") {
                        center.ask(RoleLaunch.confirm(role: manager, repo: repo))
                    }
                    .buttonStyle(.bordered)
                    .controlSize(.small)
                    .disabled(!repo.isRunning || repo.isBusyWith(role: "project-manager"))
                }
            }
            Text(hold.why(ready: ready))
                .font(Typography.meta)
                .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.horizontal, Metrics.contentMargin)
        .padding(.top, Metrics.groupSpacing)
        .padding(.bottom, 8)
    }

    private func row(_ issue: BacklogIssue, hold: BacklogIssue.Hold) -> some View {
        Button { open(issue.number) } label: {
            HStack(spacing: 10) {
                Text("#\(issue.number)")
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(0.45))
                    .frame(width: 46, alignment: .trailing)
                if let priority = issue.priority { Tag(text: priority) }
                Text(issue.title).font(Typography.body).lineLimit(1)
                Spacer()
                if let size = issue.size {
                    Text(size).font(Typography.meta).foregroundStyle(.primary.opacity(Typography.metaOpacity))
                } else {
                    HStack(spacing: 5) {
                        StateMark(tone: .absent, size: 8)
                        Text("not estimated")
                            .font(Typography.meta)
                            .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                    }
                }
            }
            .padding(.horizontal, Metrics.contentMargin)
            .frame(minHeight: Metrics.workRow)
            .queueRowMarks(showing: showing == issue.number,
                           hasCursor: cursor == issue.number, scheme: scheme)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .id(issue.number)
        .accessibilityAddTraits(showing == issue.number ? [.isSelected] : [])
        .contextMenu { menu(issue, hold: hold) }
    }

    /// Accepting a proposal used to be a menu item that opened a browser tab and told you what to do
    /// in it. It is the label that decides, so it is the label this writes — through the daemon,
    /// which is the only thing here that talks to GitHub.
    @ViewBuilder
    private func menu(_ issue: BacklogIssue, hold: BacklogIssue.Hold) -> some View {
        IssueCommands(number: issue.number, title: issue.title, labels: issue.labels,
                      repo: repo, board: board, center: center)
        if issue.size == nil, let triage = board.role("triage") {
            Divider()
            Button("Estimate the unlabelled issues…") {
                center.ask(RoleLaunch.confirm(role: triage, repo: repo, vars: ["SCOPE": "missing"]))
            }
            .disabled(!repo.isRunning)
        }
    }
}

/// The last hundred runs the daemon recorded, newest first. Grouped by day, because the question
/// this view answers is always "what happened while I wasn't looking".
struct HistoryView: View {
    var repo: RepoModel

    @Environment(\.colorScheme) private var scheme
    @State private var onlyFailures = false
    @State private var role: String?

    var body: some View {
        // Grouped once per render and read twice. `runs` filters the whole history and `days`
        // walked it again, so a body that only asks "is it empty?" and then draws it cost three
        // passes over a hundred runs — on every board the daemon pushes.
        let groups = days
        let choices = roles
        VStack(spacing: 0) {
            ActionReport(repo: repo)
            filters(choices)
            if groups.isEmpty {
                VStack(spacing: 6) {
                    Text(empty.headline).font(Typography.title).lineLimit(2)
                    Text(empty.detail)
                        .font(Typography.meta)
                        .lineLimit(3)
                        .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 0, pinnedViews: [.sectionHeaders]) {
                        ForEach(groups, id: \.day) { group in
                            Section {
                                // Keyed on `key` and not on the run's `id`: the engine's ids repeat
                                // across a history by design, and a duplicated identity is what made
                                // rows vanish and reappear while scrolling.
                                ForEach(group.runs, id: \.key) { run in
                                    HistoryRow(run: run, repo: repo, now: repo.now)
                                    Hairline().padding(.leading, Metrics.contentMargin)
                                }
                            } header: {
                                GroupHeader(title: group.day) {
                                    Text(summary(group.runs))
                                        .font(Typography.meta)
                                        .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                                }
                            }
                        }
                    }
                    .padding(.bottom, Metrics.groupSpacing)
                }
            }
        }
        .background(Palette.bg(scheme))
    }

    private func filters(_ roles: [String]) -> some View {
        HStack(spacing: 10) {
            Picker("Role", selection: $role) {
                Text("Every role").tag(String?.none)
                ForEach(roles, id: \.self) { Text($0).tag(String?.some($0)) }
            }
            .pickerStyle(.menu)
            .labelsHidden()
            .frame(width: 190)

            Toggle("Only the ones that ended badly", isOn: $onlyFailures)
                .toggleStyle(.checkbox)
                .font(Typography.meta)
            Spacer()
            Text("\(repo.board?.past.count ?? 0) recorded · the engine keeps the last hundred")
                .font(Typography.meta)
                .foregroundStyle(.primary.opacity(0.45))
        }
        .padding(.horizontal, Metrics.contentMargin)
        .padding(.vertical, 8)
        .overlay(alignment: .bottom) { Hairline() }
    }

    private var roles: [String] {
        Array(Set((repo.board?.past ?? []).map(\.role))).sorted()
    }

    private var runs: [Run] {
        (repo.board?.past ?? []).filter { run in
            if onlyFailures && (run.error ?? "").isEmpty { return false }
            if let role, run.role != role { return false }
            return true
        }
    }

    /// Grouped by the day the run started, in the viewer's own calendar — the engine records UTC,
    /// and a run at one in the morning belongs to the night the user remembers.
    private var days: [(day: String, runs: [Run])] {
        var order: [String] = []
        var byDay: [String: [Run]] = [:]
        for run in runs {
            let key = HistoryRow.day(run.started)
            if byDay[key] == nil { order.append(key) }
            byDay[key, default: []].append(run)
        }
        return order.map { ($0, byDay[$0] ?? []) }
    }

    private func summary(_ runs: [Run]) -> String {
        let failed = runs.filter { !($0.error ?? "").isEmpty }.count
        if failed == 0 { return "\(runs.count) run\(runs.count == 1 ? "" : "s")" }
        return "\(runs.count) run\(runs.count == 1 ? "" : "s") · \(failed) ended badly"
    }

    private var empty: (headline: String, detail: String) {
        if repo.board == nil {
            return ("Nothing to show", "The daemon has not answered yet.")
        }
        if (repo.board?.history) == nil {
            return ("This daemon does not report its history",
                    "It predates 0.5.0. `telar restart` in the repository picks up the new build.")
        }
        if (repo.board?.past ?? []).isEmpty {
            return ("No runs recorded yet", "A run is recorded when it ends, and the engine keeps the last hundred.")
        }
        return ("Nothing matches", "No run in the history is both of those things.")
    }
}

struct HistoryRow: View {
    var run: Run
    var repo: RepoModel
    var now: Date

    @Environment(ActionCenter.self) private var center
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        HStack(spacing: 10) {
            StateMark(tone: failed ? .fail : .stale, size: 9)
            Text(Self.clock(run.started))
                .font(Typography.meta)
                .foregroundStyle(.primary.opacity(0.45))
                .frame(width: 44, alignment: .trailing)
            Image(systemName: Role.symbol(run.role))
                .font(.system(size: 11))
                .foregroundStyle(.primary.opacity(0.7))
            VStack(alignment: .leading, spacing: 1) {
                Text(run.role).font(Typography.body)
                Text(subtitle)
                    .font(Typography.meta)
                    .foregroundStyle(failed ? StateTone.fail.color(scheme) : .primary.opacity(Typography.metaOpacity))
                    .lineLimit(1)
            }
            Spacer(minLength: 12)
            Text(WorkUnit.short(run.age(at: now)))
                .font(Typography.meta)
                .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                .frame(width: 52, alignment: .trailing)
        }
        .padding(.horizontal, Metrics.contentMargin)
        .frame(minHeight: Metrics.workRow)
        .contentShape(.rect)
        .contextMenu {
            Button("Copy branch name") { Clipboard.copy(run.branch) }
            if let issue = run.issueNumber {
                Button("Open issue #\(issue) on GitHub") { GitHub.open(repo: repo, issue: issue) }
            }
            if let pr = run.prNumber {
                Button("Open PR #\(pr) on GitHub") { GitHub.open(repo: repo, pull: pr) }
            }
            if let role = repo.board?.role(run.role) {
                Divider()
                Button("Run \(run.role) again on this branch…") {
                    center.ask(RoleLaunch.confirm(role: role, repo: repo, vars: again))
                }
                .disabled(!repo.isRunning)
            }
        }
    }

    private var failed: Bool { !(run.error ?? "").isEmpty }

    private var subtitle: String {
        var parts: [String] = []
        if !run.branch.isEmpty { parts.append(run.branch) }
        if let error = run.error, !error.isEmpty {
            parts.append(error)
        } else if !run.phase.isEmpty {
            parts.append(run.phase)
        }
        return parts.joined(separator: " · ")
    }

    /// Enough to put the run back where it was: the branch, and whatever number it hung off.
    private var again: [String: String] {
        var vars: [String: String] = [:]
        if !run.branch.isEmpty { vars["BRANCH"] = run.branch }
        if let pr = run.prNumber { vars["PR"] = "\(pr)" }
        if let issue = run.issueNumber { vars["ISSUE"] = "\(issue)" }
        return vars
    }

    static func day(_ date: Date) -> String {
        let calendar = Calendar.current
        if calendar.isDateInToday(date) { return "Today" }
        if calendar.isDateInYesterday(date) { return "Yesterday" }
        return date.formatted(.dateTime.weekday(.wide).day().month(.wide))
    }

    static func clock(_ date: Date) -> String {
        date.formatted(.dateTime.hour().minute())
    }
}

/// Every agent waiting for a human, across every daemon, so nobody has to visit four boards.
struct AttentionView: View {
    @Environment(Fleet.self) private var fleet
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        let entries = fleet.waitingEverywhere
        Group {
            if entries.isEmpty {
                VStack(spacing: 6) {
                    Text("Nothing is waiting for you").font(Typography.title).lineLimit(2)
                    Text("Every agent is either working or done.")
                        .font(Typography.meta)
                        .lineLimit(2)
                        .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                ScrollView {
                    LazyVStack(spacing: 0) {
                        ForEach(entries) { entry in
                            HStack(spacing: 10) {
                                StateMark(tone: .attention, size: 10)
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(entry.session.branch).font(Typography.body)
                                    Text(entry.repo.name)
                                        .font(Typography.meta)
                                        .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                                }
                                Spacer()
                                Button("Open session") { OpenInApp.session(worktree: entry.session.branch) }
                                    .buttonStyle(.bordered)
                            }
                            .padding(.horizontal, Metrics.contentMargin)
                            .frame(minHeight: Metrics.workRow)
                            Hairline().padding(.leading, Metrics.contentMargin)
                        }
                    }
                }
            }
        }
        .background(Palette.bg(scheme))
    }
}

/// The morning question, across every daemon at once: what did it get through, what did it break,
/// and what is it holding that only you can unblock. Not a report — a list of what to do first.
struct OvernightView: View {
    @Environment(Fleet.self) private var fleet
    @Environment(\.colorScheme) private var scheme
    @AppStorage("overnightHours") private var hours = 12

    var body: some View {
        // Gathered once and read six times. Each of these lists used to walk every repository's
        // history and sort it again — four times over, plus once more for the headline.
        let report = report()
        let (waiting, exhausted, failures, finished) =
            (report.waiting, report.exhausted, report.failures, report.finished)
        ScrollView {
            VStack(alignment: .leading, spacing: 0) {
                header(report)

                if !waiting.isEmpty {
                    band("Waiting for you", tone: .attention) {
                        ForEach(waiting) { entry in
                            OvernightRow(
                                mark: .attention, title: entry.session.branch,
                                detail: "\(entry.repo.name) · the agent stopped to ask something",
                                action: ("Open session", { OpenInApp.session(worktree: entry.session.branch) }))
                        }
                    }
                }

                if !exhausted.isEmpty {
                    band("Given up on", tone: .spent) {
                        ForEach(exhausted, id: \.counter.branch) { entry in
                            OvernightRow(
                                mark: .spent, title: entry.counter.branch,
                                detail: "\(entry.repo.name) · spent all \(entry.counter.count) of its tries. "
                                      + "telar has stopped working on it")
                        }
                    }
                }

                if !failures.isEmpty {
                    band("Ended badly", tone: .fail) {
                        ForEach(failures, id: \.run.id) { entry in
                            OvernightRow(
                                mark: .fail, title: "\(entry.run.role) · \(entry.run.branch)",
                                detail: "\(entry.repo.name) · \(entry.run.error ?? "")")
                        }
                    }
                }

                if !finished.isEmpty {
                    band("Got through", tone: .pass) {
                        ForEach(finished, id: \.run.id) { entry in
                            OvernightRow(
                                mark: .stale, title: "\(entry.run.role) · \(entry.run.branch)",
                                detail: "\(entry.repo.name) · \(HistoryRow.clock(entry.run.started))")
                        }
                    }
                }

                if waiting.isEmpty && exhausted.isEmpty && failures.isEmpty && finished.isEmpty {
                    VStack(spacing: 6) {
                        Text("Nothing happened in the last \(hours) hours").font(Typography.title)
                        Text(fleet.repos.contains { $0.board?.history != nil }
                             ? "No run started, and nothing is waiting for you."
                             : "No daemon here reports its history yet. `telar restart` picks up the new build.")
                            .font(Typography.meta)
                            .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                    }
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 60)
                }
            }
            .padding(.bottom, Metrics.groupSpacing)
        }
        .background(Palette.bg(scheme))
    }

    private func header(_ report: Report) -> some View {
        HStack {
            Text(headline(report)).font(Typography.body)
            Spacer()
            Picker("Since", selection: $hours) {
                Text("last 8 hours").tag(8)
                Text("last 12 hours").tag(12)
                Text("last 24 hours").tag(24)
                Text("last 3 days").tag(72)
            }
            .pickerStyle(.menu)
            .labelsHidden()
            .frame(width: 150)
        }
        .padding(.horizontal, Metrics.contentMargin)
        .padding(.vertical, 12)
        .overlay(alignment: .bottom) { Hairline() }
    }

    private func headline(_ report: Report) -> String {
        let counts = [
            report.finished.count > 0
                ? "\(report.finished.count) run\(report.finished.count == 1 ? "" : "s") finished" : nil,
            report.failures.count > 0 ? "\(report.failures.count) ended badly" : nil,
            report.waiting.count > 0 ? "\(report.waiting.count) waiting for you" : nil,
            report.exhausted.count > 0 ? "\(report.exhausted.count) given up on" : nil,
        ].compactMap { $0 }
        return counts.isEmpty ? "Nothing to report" : counts.joined(separator: " · ")
    }

    private struct Report {
        var waiting: [WaitingAgent]
        var exhausted: [(repo: RepoModel, counter: Counter)]
        var failures: [(repo: RepoModel, run: Run)]
        var finished: [(repo: RepoModel, run: Run)]
    }

    /// One pass over every repository's history, split as it goes. The window is cut from the
    /// fleet's own minute hand, so every band on the screen agrees about where the night begins.
    private func report() -> Report {
        let since = fleet.now.addingTimeInterval(-Double(hours) * 3600)
        var failures: [(repo: RepoModel, run: Run)] = []
        var finished: [(repo: RepoModel, run: Run)] = []
        for repo in fleet.repos {
            for run in repo.past where run.started > since {
                if (run.error ?? "").isEmpty {
                    finished.append((repo, run))
                } else {
                    failures.append((repo, run))
                }
            }
        }
        let newestFirst: ((repo: RepoModel, run: Run), (repo: RepoModel, run: Run)) -> Bool = {
            $0.run.started > $1.run.started
        }
        return Report(
            waiting: fleet.waitingEverywhere,
            exhausted: fleet.allExhausted,
            failures: failures.sorted(by: newestFirst),
            finished: finished.sorted(by: newestFirst))
    }

    private func band<Content: View>(
        _ title: String, tone: StateTone, @ViewBuilder rows: () -> Content
    ) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 8) {
                StateMark(tone: tone, size: 9)
                Text(title)
                    .font(Typography.label).textCase(.uppercase).kerning(0.6)
                    .foregroundStyle(.primary.opacity(0.55))
            }
            .padding(.horizontal, Metrics.contentMargin)
            .padding(.top, Metrics.groupSpacing)
            .padding(.bottom, 6)
            rows()
        }
    }
}

struct OvernightRow: View {
    var mark: StateTone
    var title: String
    var detail: String
    var action: (label: String, run: () -> Void)?

    var body: some View {
        HStack(spacing: 10) {
            StateMark(tone: mark, size: 9)
            VStack(alignment: .leading, spacing: 1) {
                Text(title).font(Typography.body).lineLimit(1)
                Text(detail)
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                    .lineLimit(1)
            }
            Spacer(minLength: 12)
            if let action {
                Button(action.label) { action.run() }
                    .buttonStyle(.bordered)
                    .controlSize(.small)
            }
        }
        .padding(.horizontal, Metrics.contentMargin)
        .frame(minHeight: Metrics.workRow)
        Hairline().padding(.leading, Metrics.contentMargin)
    }
}
