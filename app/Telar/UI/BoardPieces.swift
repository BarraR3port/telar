import SwiftUI

/// The band that pushes the board down. Weight 1, solid tint at 13%, never glass — it has to hold
/// at both ends of the transparency slider.
struct BoardAttentionBand: View {
    var repo: RepoModel
    var session: Session
    var count: Int

    @Environment(\.colorScheme) private var scheme
    @Environment(\.colorSchemeContrast) private var contrast

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            AttentionBreath(size: 11).padding(.top, 2)

            VStack(alignment: .leading, spacing: 3) {
                Text(headline).font(Typography.title).lineLimit(1)
                Text(detail)
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(0.8))
                    .lineLimit(1)
                    .help(detail)
            }
            Spacer()
            Button("Open session") { OpenInApp.session(worktree: session.branch) }
                .buttonStyle(.bordered)
        }
        .padding(.horizontal, Metrics.contentMargin)
        .padding(.vertical, 14)
        .background(StateTone.attention.wash(scheme, increased: contrast == .increased, at: 0.13))
        .overlay(alignment: .bottom) { Hairline() }
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isStaticText)
        .accessibilityLabel("\(headline). \(detail)")
        // Keyed on the branch, so it is said once for the agent that started waiting and again only
        // when a different one does. The headline is not in the key: it grows by a minute every
        // tick, and announcing that would be a clock reading itself out loud.
        .task(id: session.branch) { Spoken.announce("\(headline). \(detail)") }
    }

    /// Prose spells the time out; rows abbreviate it. "Waiting" without a duration is not
    /// information.
    private var headline: String {
        guard let run = repo.liveRuns.first(where: { $0.branch == session.branch }) else {
            return count == 1 ? "An agent is waiting for you" : "\(count) agents are waiting for you"
        }
        let waited = WorkUnit.spelled(run.age(at: repo.now))
        return count == 1
            ? "An agent has been waiting for you for \(waited)"
            : "\(count) agents are waiting for you · the oldest for \(waited)"
    }

    /// Any non-empty attention value counts; only the noun changes. The raw word is quoted because
    /// it is another author's. `completion` is the app's word for a turn that ENDED — it was read
    /// here as a request for permission, which sent you to a tab to answer a question nobody asked.
    private var detail: String {
        var parts = [session.branch]
        if let value = session.attention {
            parts.append(value == "completion" ? "finished its turn" : "it says “\(value)”")
        }
        return parts.joined(separator: " · ")
    }
}

/// Weight 2. The content is not cleared: knowing what was there is half the answer.
struct DaemonDownBand: View {
    var repo: RepoModel
    var since: Date
    var now: Date

    @Environment(\.colorScheme) private var scheme
    @Environment(\.colorSchemeContrast) private var contrast

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: "bolt.horizontal.circle")
                .foregroundStyle(StateTone.fail.color(scheme))
            Text("The daemon stopped \(WorkUnit.spelled(max(0, now.timeIntervalSince(since)))) ago. Nothing is running.")
                .font(Typography.body)
                .lineLimit(1)
            Spacer()
            if TelarCLI.path != nil, !(repo.board?.root ?? "").isEmpty {
                Button("Start") { repo.startDaemon() }
                    .buttonStyle(.bordered)
            }
        }
        .padding(.horizontal, Metrics.contentMargin)
        .padding(.vertical, 10)
        .background(StateTone.fail.wash(scheme, increased: contrast == .increased, at: 0.10))
        .overlay(alignment: .bottom) { Hairline() }
    }
}

/// Weight 2, and deliberately not weight 1: nothing is wrong. Everything under this band is true —
/// the queue is real, the PRs are real — and a human decided none of it should be launched. What
/// the band owes is the way back, which is why the button says the verb and not the state.
struct PausedBand: View {
    var repo: RepoModel
    var since: Date?
    var now: Date

    @Environment(\.colorScheme) private var scheme
    @Environment(\.colorSchemeContrast) private var contrast

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: "pause.circle")
                .foregroundStyle(StateTone.conflict.color(scheme))
            Text(sentence)
                .font(Typography.body)
                .lineLimit(1)
                .help(sentence)
            Spacer()
            Button("Resume") { repo.resume() }
                .buttonStyle(.bordered)
                .disabled(!repo.isRunning)
        }
        .padding(.horizontal, Metrics.contentMargin)
        .padding(.vertical, 10)
        .background(StateTone.conflict.wash(scheme, increased: contrast == .increased, at: 0.08))
        .overlay(alignment: .bottom) { Hairline() }
    }

    /// How long it has been paused is the whole of the second half: an hour is a coffee, six hours
    /// is a loop somebody forgot they stopped.
    private var sentence: String {
        let head = since.map { "Paused \(WorkUnit.spelled(max(0, now.timeIntervalSince($0)))) ago" }
                   ?? "Paused"
        return head + " · nothing new is dispatched. Runs already in flight finish their turn"
    }
}

/// It does not interrupt: the daemon is still working, just with the file it read at startup.
struct StaleConfigBand: View {
    @Environment(\.colorScheme) private var scheme
    @Environment(\.colorSchemeContrast) private var contrast

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: "arrow.clockwise.circle")
                .foregroundStyle(StateTone.conflict.color(scheme))
            Text("Running with an older config · it changed since the daemon started")
                .font(Typography.meta)
                .lineLimit(1)
            Spacer()
        }
        .padding(.horizontal, Metrics.contentMargin)
        .padding(.vertical, 8)
        .background(StateTone.conflict.wash(scheme, increased: contrast == .increased, at: 0.08))
        .overlay(alignment: .bottom) { Hairline() }
    }
}

/// Structure in grey at 8%, no spinner. Past 600 ms it says so in words.
struct LoadingBoard: View {
    @State private var slow = false

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(0..<5, id: \.self) { _ in
                RoundedRectangle(cornerRadius: 3)
                    .fill(.primary.opacity(0.08))
                    .frame(height: 14)
                    .padding(.horizontal, Metrics.contentMargin)
                    .padding(.vertical, 15)
            }
            if slow {
                Text("Still connecting to the daemon…")
                    .font(Typography.meta)
                    .lineLimit(1)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                    .padding(.horizontal, Metrics.contentMargin)
            }
            Spacer()
        }
        .task {
            try? await Task.sleep(for: .milliseconds(600))
            slow = true
        }
    }
}

/// The only place in the window where the age of the data lives, "unestimated" included — it is
/// fixed in ten seconds, so it belongs where it is seen without getting in the way.
struct StatusBar: View {
    var repo: RepoModel

    @Environment(\.colorScheme) private var scheme

    var body: some View {
        HStack(spacing: 14) {
            Text(clock)
                .foregroundStyle(stale ? StateTone.fail.color(scheme) : .primary.opacity(0.5))
            Spacer()
            if repo.unestimatedCount > 0 {
                Text("\(repo.readyCount) ready · \(repo.unestimatedCount) unestimated")
                    .foregroundStyle(.primary.opacity(0.5))
            } else if repo.readyCount > 0 {
                Text("\(repo.readyCount) ready").foregroundStyle(.primary.opacity(0.5))
            }
        }
        .font(.system(size: 10.5).monospacedDigit())
        .lineLimit(1)
        .padding(.horizontal, Metrics.contentMargin)
        .padding(.vertical, 7)
    }

    private var stale: Bool { repo.board?.world.isStale ?? false }

    private var clock: String {
        guard let world = repo.board?.world else { return "" }
        guard let read = world.readAt else {
            return world.error == nil ? "GitHub not read yet" : "Couldn't read GitHub"
        }
        let ago = WorkUnit.ago(repo.now.timeIntervalSince(read))
        return stale ? "Last read \(ago) · GitHub unreachable. Showing what we had."
                     : "GitHub read \(ago)"
    }
}

/// A cadence role that is running. 28 pt, because it is not a unit of work.
struct LooseRunRow: View {
    var run: Run
    var now: Date
    var inspect: () -> Void

    var body: some View {
        Button(action: inspect) {
            HStack(spacing: 10) {
                StateMark(tone: .live, size: 9)
                Image(systemName: Role.symbol(run.role))
                    .font(.system(size: 11))
                    .foregroundStyle(.primary.opacity(0.7))
                Text(run.role).font(Typography.body).lineLimit(1)
                Text(detail)
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                    .lineLimit(1)
                Spacer()
                // Its own column, like the board's rows: the line to its left is three times longer
                // than it was, and a clock free to wrap takes a second line off whatever width that
                // leaves it — which is a row that changes height on the tick, under a scrolling list.
                Text(WorkUnit.short(run.age(at: now)))
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                    .lineLimit(1)
                    .frame(width: 52, alignment: .trailing)
            }
            .padding(.horizontal, Metrics.contentMargin)
            .frame(minHeight: Metrics.secondaryRow)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
    }

    /// The phase first, because it is the only part that changes on its own. What it costs follows
    /// it in the same quiet line: a fan-out onto four subagents used to be invisible from outside
    /// the session, and the count is here so it is not — the panel is where the list of them lives.
    private var detail: String {
        var parts: [String] = []
        if !run.phase.isEmpty { parts.append(run.phase) }
        if !run.spend.isEmpty { parts.append(run.spend) }
        if !run.fanOut.isEmpty { parts.append(run.fanOut) }
        return parts.joined(separator: " · ")
    }
}

struct CadenceRow: View {
    var cadence: Cadence
    var repo: RepoModel
    var center: ActionCenter

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: Role.symbol(cadence.role))
                .font(.system(size: 11))
                .foregroundStyle(.primary.opacity(0.7))
            Text(cadence.role).font(Typography.body)
            Spacer()
            Text(mark)
                .font(Typography.meta)
                .foregroundStyle(.primary.opacity(Typography.metaOpacity))
            // A cadence role is the only row where "do it now" is a complete thought — it needs no
            // issue, no PR and no argument — so it is the only one that earns a permanent button.
            if let role = repo.board?.role(cadence.role) {
                Button("Run now") { center.ask(RoleLaunch.confirm(role: role, repo: repo)) }
                    .buttonStyle(.bordered)
                    .controlSize(.small)
                    .disabled(!repo.isRunning || repo.isBusyWith(role: cadence.role))
            }
        }
        .padding(.horizontal, Metrics.contentMargin)
        .frame(minHeight: Metrics.workRow)
        .contentShape(.rect)
        .help("A cadence role marks itself run whether or not it published anything.")
        .contextMenu {
            if let role = repo.board?.role(cadence.role) {
                Button("Run \(cadence.role) now…") {
                    center.ask(RoleLaunch.confirm(role: role, repo: repo))
                }
                .disabled(!repo.isRunning)
            }
            if let last = cadence.last, !last.isEmpty {
                Button("Forget that it ran on \(last)") {
                    center.ask(Confirm(
                        title: "Put \(cadence.role) back in the queue?",
                        message: "Clearing its cadence mark makes it due again, so the dispatcher "
                               + "launches it on one of the next ticks. It does not run it now.",
                        verb: "Put it back",
                        perform: { repo.reset(counter: "cadence", key: cadence.role) }))
                }
            }
        }
    }

    /// "ran today" does not mean it did anything: cadence roles mark themselves either way, and
    /// saying so is the honest version.
    private var mark: String {
        guard let last = cadence.last, !last.isEmpty else { return "never run" }
        return cadence.overdue ? "last ran \(last) · due" : "ran \(last)"
    }
}

struct ForeignRow: View {
    var branch: ForeignBranch
    var slots: Int

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: branch.isDone ? "checkmark.circle" : "person.crop.circle.badge.questionmark")
                .font(.system(size: 11))
                .foregroundStyle(.primary.opacity(0.55))
            Text(branch.branch).font(Typography.body)
            Text(explanation)
                .font(Typography.meta)
                .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                .lineLimit(1)
            Spacer()
        }
        .padding(.horizontal, Metrics.contentMargin)
        .frame(minHeight: Metrics.secondaryRow)
    }

    /// A row nobody can act on has to at least say why it is there. "Held by an agent telar didn't
    /// start" was true and useless in the one case that mattered: the PR had already merged, the
    /// host app was still reporting its agent as working, and the branch sat there for hours.
    private var explanation: String {
        if branch.isDone {
            let state = branch.prState ?? "finished"
            let pr = branch.pr.map { "PR #\($0)" } ?? "Its PR"
            return "\(pr) is \(state) — this is done. It holds no slot; telar clears the worktree on its next prune"
        }
        if let pr = branch.pr {
            return "Held by an agent telar didn't start, on PR #\(pr) · it holds one of your \(slots) slots"
        }
        return "Held by an agent telar didn't start · it holds one of your \(slots) slots"
    }
}

/// Handing off to the host app and to Finder. telar competes with neither: it gets you there in one
/// click and stops.
enum OpenInApp {
    static func session(worktree: String) {
        // The app registers a URL scheme; if it is not installed the open simply fails, which is
        // the same outcome as a broken deep link and needs no error of its own.
        guard let url = URL(string: "superconductor://worktree/\(worktree)") else { return }
        NSWorkspace.shared.open(url)
    }

    static func reveal(path: String) {
        guard !path.isEmpty else { return }
        NSWorkspace.shared.activateFileViewerSelecting([URL(fileURLWithPath: path)])
    }
}


/// A daemon this app has never seen answer. There is no cached board to grey out, so the screen
/// says what is true and how to change it — the same shape as the empty state, one level down.
struct DaemonStoppedView: View {
    var repo: RepoModel

    var body: some View {
        VStack(spacing: 12) {
            Text("\(repo.name) is not running").font(Typography.title).lineLimit(2)
            Text("telar keeps one daemon per repository. Start it from the repository's directory:")
                .font(Typography.meta)
                .lineLimit(3)
                .foregroundStyle(.primary.opacity(Typography.metaOpacity))
            CopyableCommand(text: "telar up")
            // Truncated in the middle, and never wrapped: a path breaks at every slash, so this is
            // the one string on this screen whose height is unbounded at a narrow width — which is
            // a minimum the split view cannot satisfy. See `BoardView.bands`.
            Text(repo.client.directory.path)
                .font(Typography.mono)
                .lineLimit(1)
                .truncationMode(.middle)
                .help(repo.client.directory.path)
                .foregroundStyle(.primary.opacity(0.4))
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

struct CopyableCommand: View {
    var text: String

    var body: some View {
        HStack(spacing: 8) {
            Text(text).font(Typography.mono)
            Button {
                NSPasteboard.general.clearContents()
                NSPasteboard.general.setString(text, forType: .string)
            } label: {
                Image(systemName: "doc.on.doc")
            }
            .buttonStyle(.borderless)
            .help("Copy")
        }
        .padding(10)
        .background(.quaternary, in: .rect(cornerRadius: Metrics.controlRadius))
    }
}
