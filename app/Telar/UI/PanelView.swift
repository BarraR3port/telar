import SwiftUI

/// The menu bar panel: 360 pt wide, 560 pt tall at most. It answers one question — "what is it
/// doing and what needs me?" — and refuses the other two. No history, no issue queue, no logs.
///
/// It also does nothing destructive. It kills no runs, launches no roles, prunes nothing. Anything
/// irreversible belongs in a window with focus.
struct PanelView: View {
    @Environment(Fleet.self) private var fleet
    @Environment(Navigation.self) private var navigation
    @Environment(\.colorScheme) private var scheme
    @Environment(\.openWindow) private var openWindow
    /// The chrome around the middle, measured. A scroll view is a flexible view and the menu bar's
    /// window has no height of its own to propose to one — it sizes itself to whatever it contains
    /// — so unbounded the scroll view took the whole panel and left only the band, the commands and
    /// the clock on screen. The ceiling that fixed that was measured off the scroll view's own
    /// CONTENT, and a scroll view is not the same height as what it holds: on macOS 26 it insets
    /// its content, so the ceiling came out short by that inset every time and the running list
    /// arrived as a sliver of one header under the band. These two are what the middle is not, and
    /// neither one's height depends on it, so measuring them feeds nothing back into itself.
    @State private var bandHeight: CGFloat = 0
    @State private var footerHeight: CGFloat = 0

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if !fleet.waitingEverywhere.isEmpty {
                VStack(alignment: .leading, spacing: 0) {
                    AttentionBand(entries: fleet.waitingEverywhere)
                    Hairline()
                }
                .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { bandHeight = $0 }
            }

            ScrollView {
                VStack(alignment: .leading, spacing: 0) {
                    running
                    quietBlock
                    if fleet.repos.count > 1 || fleet.repos.first?.board == nil { repoList }
                }
            }
            .scrollBounceBehavior(.basedOnSize)
            // Never taller than the room it has, and then never taller than what it holds.
            .frame(maxHeight: middleCeiling)
            .fixedSize(horizontal: false, vertical: true)

            VStack(alignment: .leading, spacing: 0) {
                Hairline()
                actions
                Hairline()
                clock
            }
            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { footerHeight = $0 }
        }
        .frame(width: Metrics.panelWidth)
        .frame(maxHeight: Metrics.panelMaxHeight)
    }

    /// Read through the band's presence rather than off `bandHeight` alone: the measurement is not
    /// told when the band it belongs to leaves, and a stale one would shorten the panel for as long
    /// as it lived.
    private var middleCeiling: CGFloat {
        let band = fleet.waitingEverywhere.isEmpty ? 0 : bandHeight
        return max(Metrics.workRowCompact * 2, Metrics.panelMaxHeight - band - footerHeight)
    }

    // MARK: - Running

    @ViewBuilder
    private var running: some View {
        let runs = fleet.repos.flatMap { repo in repo.liveRuns.map { FleetRun(repo: repo, run: $0) } }
        if runs.isEmpty {
            resting
        } else {
            SectionHeader(title: "Running") { capacity }
            // Six rows at most; the rest collapses. The question here is "what is it doing", not
            // "where is #118", so these are runs and not work units.
            ForEach(runs.prefix(6)) { entry in
                RunLine(run: entry.run, now: entry.repo.now)
            }
            if runs.count > 6 {
                MoreLine(text: "+\(runs.count - 6) more running")
            }
        }
    }

    /// The state seen almost always. It is not celebrated: no illustration, no green tick, no
    /// "all clear!". It is stated, and you leave.
    private var resting: some View {
        VStack(alignment: .leading, spacing: 3) {
            Text("Nothing running").font(Typography.title)
            Text(restingDetail)
                .font(Typography.meta)
                .foregroundStyle(.primary.opacity(Typography.metaOpacity))
        }
        .padding(.horizontal, Metrics.contentMargin)
        .padding(.vertical, 14)
    }

    private var restingDetail: String {
        let ready = fleet.repos.reduce(0) { $0 + $1.readyCount }
        if fleet.repos.allSatisfy({ !$0.isRunning }) { return "No daemon is running" }
        return ready == 0 ? "Queue is empty" : "\(ready) ready in the queue"
    }

    /// Capacity is only tinted when the queue is also waiting: saturated with an empty queue is
    /// health, not a problem.
    @ViewBuilder
    private var capacity: some View {
        if let board = fleet.repos.first(where: { $0.isRunning })?.board {
            let runs = fleet.repos.reduce(0) { $0 + $1.liveRuns.count }
            let saturated = runs >= board.maxParallel && fleet.repos.contains { $0.readyCount > 0 }
            Text("\(runs) of \(board.maxParallel) · in flight \(board.world.inFlight) of \(board.maxInFlight)")
                .font(Typography.meta)
                .foregroundStyle(saturated ? StateTone.live.color(scheme) : .primary.opacity(Typography.metaOpacity))
        }
    }

    // MARK: - The quiet block

    /// Spent ceilings and foreign branches, as one summary line with its age. Not actionable from
    /// here: it leads to the window.
    @ViewBuilder
    private var quietBlock: some View {
        let spent = fleet.allExhausted
        let foreign = fleet.repos.flatMap { $0.board?.foreign ?? [] }
        if !spent.isEmpty || !foreign.isEmpty {
            Hairline().padding(.vertical, 6)
            if !spent.isEmpty {
                QuietLine(
                    tone: .spent,
                    text: "\(spent.count) branch\(spent.count == 1 ? "" : "es") given up",
                    action: { Reveal.window(openWindow) })
            }
            if !foreign.isEmpty {
                QuietLine(
                    tone: .absent,
                    text: "\(foreign.count) branch\(foreign.count == 1 ? "" : "es") held by another agent",
                    action: { Reveal.window(openWindow) })
            }
        }
    }

    // MARK: - Repositories

    /// Last, not first: in 90% of cases there is exactly one and it would be header noise.
    private var repoList: some View {
        VStack(alignment: .leading, spacing: 0) {
            Hairline().padding(.vertical, 6)
            ForEach(fleet.repos) { repo in
                Button {
                    fleet.selection = repo.id
                    navigation.show(.repo)
                    Reveal.window(openWindow)
                } label: {
                    HStack {
                        Text(repo.name).font(Typography.body)
                        Spacer()
                        Text(repoSummary(repo))
                            .font(Typography.meta)
                            .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                    }
                    .padding(.horizontal, Metrics.contentMargin)
                    .frame(minHeight: Metrics.secondaryRow)
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .opacity(repo.isRunning ? 1 : 0.62)
            }
        }
    }

    private func repoSummary(_ repo: RepoModel) -> String {
        guard repo.isRunning else { return "not running" }
        let runs = repo.liveRuns.count
        // Said here and not acted on: the panel is doors, not controls. "idle" over a paused loop
        // is the one summary that would be a lie — nothing is coming.
        if repo.isPaused {
            return runs == 0 ? "paused" : "paused · \(runs) finishing"
        }
        if runs == 0 { return repo.readyCount == 0 ? "idle" : "idle · \(repo.readyCount) ready" }
        return "\(runs) running · \(repo.readyCount) ready"
    }

    // MARK: - Actions and clock

    /// Doors, not controls. The panel still launches nothing and stops nothing: every item here
    /// either takes you to the window, on the screen that answers the question, or asks GitHub
    /// again — which costs nothing and undoes nothing.
    ///
    /// The shortcuts used to be printed and not bound: the row said ⌘O and the key did nothing,
    /// because the label was the only thing that knew about it.
    private var actions: some View {
        VStack(spacing: 0) {
            PanelCommand(title: "Open telar", shortcut: "⌘O", key: "o") { reveal(.repo) }
            PanelCommand(title: "Attention", shortcut: "⇧⌘A", key: "a",
                         modifiers: [.command, .shift], badge: waitingBadge) { reveal(.attention) }
            PanelCommand(title: "Overnight", shortcut: "⌘5", key: "5") { reveal(.overnight) }

            separator

            PanelCommand(title: "Read GitHub again", shortcut: "⌘R", key: "r") {
                for repo in fleet.repos where repo.isRunning { repo.refresh() }
            }
            .disabled(!fleet.repos.contains(where: \.isRunning))

            separator

            SettingsLink { PanelCommandLabel(title: "Preferences…", shortcut: "⌘,") }
                .buttonStyle(.plain)
                .keyboardShortcut(",", modifiers: .command)
            PanelCommand(title: "Quit telar", shortcut: "⌘Q", key: "q") {
                NSApplication.shared.terminate(nil)
            }
        }
        .padding(.vertical, 4)
    }

    private var separator: some View {
        Hairline().padding(.horizontal, 8).padding(.vertical, 4)
    }

    private var waitingBadge: String? {
        let waiting = fleet.waitingEverywhere.count
        return waiting == 0 ? nil : "\(waiting)"
    }

    /// Where the window should be looking when it comes forward. Choosing the screen before
    /// activating is what stops it arriving on whatever it last happened to show.
    private func reveal(_ destination: Navigation.Destination) {
        navigation.show(destination)
        Reveal.window(openWindow)
    }

    /// One clock, at the very bottom, said once and never repeated per row. If the last read
    /// failed it rises to weight 2.
    @ViewBuilder
    private var clock: some View {
        let boards = fleet.repos.compactMap(\.board)
        let newest = boards.compactMap(\.world.readAt).max()
        let failed = boards.contains { $0.world.isStale }
        let now = fleet.now
        HStack {
            if let newest {
                Text(failed
                     ? "Last read \(WorkUnit.short(now.timeIntervalSince(newest))) ago · GitHub unreachable"
                     : "GitHub read \(WorkUnit.ago(now.timeIntervalSince(newest)))")
            } else {
                Text("GitHub not read yet")
            }
            Spacer()
        }
        .font(.system(size: 10.5))
        .foregroundStyle(failed ? StateTone.fail.color(scheme) : .primary.opacity(0.5))
        .padding(.horizontal, Metrics.contentMargin)
        .padding(.vertical, 7)
    }
}

/// Opening the window from the menu bar is two things and not one: the window has to exist, and
/// the app has to come forward. `openWindow` only does the first, and the panel is opened from the
/// menu bar — which means something else is frontmost every single time. Without the activation
/// the window appears behind whatever you were looking at, which reads as the command doing
/// nothing at all.
@MainActor
enum Reveal {
    static func window(_ open: OpenWindowAction) {
        open(id: TelarWindow.main)
        NSApp.activate()
        // Ordered front on the next turn of the run loop: the window may not exist yet when
        // `openWindow` returns, and the one being created is the one that has to end up on top.
        Task { @MainActor in
            NSApp.windows
                .first { $0.identifier?.rawValue.hasPrefix(TelarWindow.main) == true }?
                .makeKeyAndOrderFront(nil)
        }
    }
}

// MARK: - Pieces

/// First in the panel, and it pushes everything else down — the displacement is what gets noticed
/// out of the corner of an eye. Solid tinted background, never glass: it has to read the same at
/// both ends of the transparency slider.
struct AttentionBand: View {
    var entries: [WaitingAgent]

    @Environment(\.colorScheme) private var scheme
    @Environment(\.colorSchemeContrast) private var contrast
    @Environment(\.openWindow) private var openWindow

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 7) {
                AttentionBreath(size: 10)
                Text(title).font(Typography.title)
            }
            ForEach(entries.prefix(4)) { entry in
                Text(line(entry))
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(0.8))
            }
            if entries.count > 4 {
                Button("+\(entries.count - 4) more") { Reveal.window(openWindow) }
                    .buttonStyle(.link)
                    .font(Typography.meta)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, Metrics.contentMargin)
        .padding(.vertical, 12)
        .background(StateTone.attention.wash(scheme, increased: contrast == .increased, at: 0.15))
        .accessibilityElement(children: .combine)
        .accessibilityLabel(title)
    }

    private var title: String {
        entries.count == 1
            ? "1 agent is waiting for you"
            : "\(entries.count) agents are waiting for you"
    }

    /// The raw `attention` value is quoted, never rewritten: it is another author's word, and it
    /// may be one this build has never seen.
    private func line(_ entry: WaitingAgent) -> String {
        var parts = [entry.repo.name, entry.session.branch]
        if let value = entry.session.attention, value != "completion" {
            parts.append("it says “\(value)”")
        }
        return parts.joined(separator: " · ")
    }
}

struct SectionHeader<Trailing: View>: View {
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
        .padding(.top, 12)
        .padding(.bottom, 5)
    }
}

struct RunLine: View {
    var run: Run
    var now: Date

    var body: some View {
        HStack(spacing: 8) {
            StateMark(tone: .live, size: 9)
            Image(systemName: Role.symbol(run.role))
                .font(.system(size: 11))
                .foregroundStyle(.primary.opacity(0.7))
                .frame(width: 14)
            Text(run.role).font(Typography.body).lineLimit(1)
            Text(run.phase)
                .font(Typography.meta)
                .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                .lineLimit(1)
            Spacer(minLength: 6)
            Text(WorkUnit.short(run.age(at: now)))
                .font(Typography.meta)
                .foregroundStyle(.primary.opacity(Typography.metaOpacity))
        }
        .padding(.horizontal, Metrics.contentMargin)
        .frame(minHeight: Metrics.workRowCompact)
    }
}

struct QuietLine: View {
    var tone: StateTone
    var text: String
    var action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack(spacing: 8) {
                StateMark(tone: tone, size: 9)
                Text(text).font(Typography.body)
                Spacer()
            }
            .padding(.horizontal, Metrics.contentMargin)
            .frame(minHeight: Metrics.secondaryRow)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
    }
}

struct MoreLine: View {
    var text: String

    var body: some View {
        Text(text)
            .font(Typography.meta)
            .foregroundStyle(.primary.opacity(Typography.metaOpacity))
            .padding(.horizontal, Metrics.contentMargin)
            .frame(minHeight: Metrics.secondaryRow, alignment: .leading)
    }
}

struct PanelCommandLabel: View {
    var title: String
    var shortcut: String
    /// A count that belongs to the destination, in the one colour the panel uses for it.
    var badge: String?

    @Environment(\.colorScheme) private var scheme
    @Environment(\.isEnabled) private var isEnabled
    @State private var hovering = false

    var body: some View {
        HStack(spacing: 8) {
            Text(title).font(Typography.body)
            if let badge {
                Text(badge)
                    .font(Typography.meta)
                    .foregroundStyle(StateTone.attention.color(scheme))
            }
            Spacer()
            Text(shortcut)
                .font(Typography.meta)
                .foregroundStyle(.primary.opacity(0.45))
        }
        // The highlight is inset from the panel's edge, the way a menu's is, while the text stays
        // on the same margin as every other row: 8 outside the shape and 12 inside it.
        .padding(.horizontal, Metrics.contentMargin - 8)
        .frame(minHeight: 26)
        .contentShape(.rect)
        .background(hovering && isEnabled ? Palette.text(scheme).opacity(0.09) : .clear,
                    in: .rect(cornerRadius: Metrics.controlRadius))
        .padding(.horizontal, 8)
        .opacity(isEnabled ? 1 : 0.4)
        .onHover { hovering = $0 }
    }
}

struct PanelCommand: View {
    var title: String
    var shortcut: String
    var key: KeyEquivalent
    var modifiers: EventModifiers = .command
    var badge: String?
    var action: () -> Void

    var body: some View {
        Button(action: action) {
            PanelCommandLabel(title: title, shortcut: shortcut, badge: badge)
        }
        .buttonStyle(.plain)
        .keyboardShortcut(key, modifiers: modifiers)
    }
}

/// The roles, with the symbols the specification fixes. Monochrome at 70%: a role icon is never
/// coloured by state, or every row would carry two competing chromatic signals.
///
/// `merge` is not an agent and shows for a second at most — one API call — but it is a row like any
/// other while it runs, and the fallback dash would be the only row on the board that never says
/// what it is.
enum Role {
    static func symbol(_ role: String) -> String {
        switch role {
        case "auto-implement": "hammer"
        case "cto-review": "checkmark.seal"
        case "merge": "flag.checkered"
        case "address-review": "arrow.uturn.backward"
        case "auto-fix-ci": "wrench.adjustable"
        case "resolve-conflicts": "arrow.triangle.merge"
        case "project-manager": "list.clipboard"
        case "researcher": "binoculars"
        case "triage": "scalemass"
        default: "circle.dashed"
        }
    }
}
