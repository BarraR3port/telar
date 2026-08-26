import SwiftUI

/// Everything in the app that changes something goes through here, at one of three weights.
///
/// The weights are not a style: they are what the action costs to undo. Reading and refreshing ask
/// nothing. Launching an agent, killing one, pruning a worktree or handing a branch its limits back
/// all spend money or throw work away, and get a sentence and a button. Merging to the base branch
/// is the only one you cannot take back from inside telar, so it asks you to type the repository's
/// name — the same protection GitHub puts on deleting one.
struct Confirm: Identifiable {
    let id = UUID()
    var title: String
    var message: String
    var verb: String
    var destructive: Bool = false
    /// When set, the button stays disabled until this exact text is typed. Reserved for the one
    /// action that merges.
    var typed: String?
    var perform: @MainActor () -> Void
}

@MainActor
@Observable
final class ActionCenter {
    var pending: Confirm?

    /// On the next turn of the run loop, never inside the click. Most of these are asked for from a
    /// context menu, and a menu item's action runs while AppKit is still tearing the menu down
    /// inside the window's display cycle. Presenting the sheet there rebuilds the window's whole
    /// tree — the split view, both scrollers, every embedded control — from inside the layout pass
    /// that is already running, and each view it moves asks the window for another constraints pass
    /// until AppKit runs out of them and throws.
    func ask(_ confirm: Confirm) {
        Task { @MainActor in pending = confirm }
    }
}

/// Presents whatever the action centre is holding. Applied once per window, not per row: a
/// confirmation is about the app, not about the thing that was clicked.
struct ConfirmationHost: ViewModifier {
    @Bindable var center: ActionCenter
    @State private var typed = ""

    func body(content: Content) -> some View {
        content
            .sheet(item: $center.pending) { confirm in
                sheet(confirm)
            }
            .onChange(of: center.pending?.id) { typed = "" }
    }

    private func sheet(_ confirm: Confirm) -> some View {
        VStack(alignment: .leading, spacing: 14) {
            Text(confirm.title).font(Typography.title)
            Text(confirm.message)
                .font(Typography.body)
                .foregroundStyle(.primary.opacity(0.8))
                .fixedSize(horizontal: false, vertical: true)

            if let word = confirm.typed {
                VStack(alignment: .leading, spacing: 6) {
                    Text("Type \(word) to confirm").font(Typography.meta)
                    TextField("", text: $typed)
                        .textFieldStyle(.roundedBorder)
                        .font(Typography.mono)
                }
            }

            HStack {
                Spacer()
                Button("Cancel") { center.pending = nil }
                    .keyboardShortcut(.cancelAction)
                Button(confirm.verb, role: confirm.destructive ? .destructive : nil) {
                    confirm.perform()
                    center.pending = nil
                }
                // Return confirms the reversible ones only. An action that throws work away is not
                // something to finish by pressing the key you were already pressing.
                .keyboardShortcut(confirm.destructive ? nil : KeyboardShortcut.defaultAction)
                .disabled(confirm.typed.map { $0 != typed } ?? false)
            }
        }
        .padding(20)
        .frame(width: 420)
    }
}

extension View {
    func confirmations(_ center: ActionCenter) -> some View {
        modifier(ConfirmationHost(center: center))
    }
}

// MARK: - The menus

/// The roles that can be launched with nothing but their name. Built from the board, so editing
/// the config changes this menu and nobody has to remember to.
struct RunRoleMenu: View {
    var repo: RepoModel
    var center: ActionCenter

    var body: some View {
        let roles = repo.board?.launchable ?? []
        Menu {
            if roles.isEmpty {
                Text("This daemon answered no roles. It predates 0.5.0 — `telar restart`.")
            }
            ForEach(roles) { role in
                Button {
                    center.ask(RoleLaunch.confirm(role: role, repo: repo))
                } label: {
                    Label(title(role), systemImage: Role.symbol(role.name))
                }
                .disabled(repo.isBusyWith(role: role.name))
            }
            if repo.board?.role("triage") != nil {
                Divider()
                Button("Triage the unestimated only") {
                    center.ask(RoleLaunch.confirm(
                        role: repo.board!.role("triage")!, repo: repo, vars: ["SCOPE": "missing"]))
                }
            }
        } label: {
            Label("Run", systemImage: "play")
        }
        .disabled(!repo.isRunning)
        .help("Launch a role now, without waiting for its cadence")
    }

    /// The cadence belongs on the item: "run the manager" means something different at 9am and at
    /// 9pm, and this is where the app can say which one you are about to pay for.
    private func title(_ role: RoleView) -> String {
        guard let cadence = repo.board?.cadences.first(where: { $0.role == role.name }) else {
            return role.name
        }
        if let last = cadence.last, !last.isEmpty {
            return cadence.overdue ? "\(role.name) — due, last ran \(last)" : "\(role.name) — already ran \(last)"
        }
        return "\(role.name) — never run"
    }
}

/// How a launch is worded. Kept in one place because the sentence is the whole safety mechanism:
/// three of these roles write to GitHub and one of them merges.
@MainActor
enum RoleLaunch {
    static func confirm(role: RoleView, repo: RepoModel, vars: [String: String] = [:]) -> Confirm {
        Confirm(
            title: "Run \(role.name) now?",
            message: message(role, repo: repo, vars: vars),
            verb: role.merges ? "Run and merge" : "Run",
            destructive: role.merges,
            typed: role.merges ? repo.name : nil,
            perform: { repo.launch(role: role.name, vars: vars) })
    }

    private static func message(_ role: RoleView, repo: RepoModel, vars: [String: String]) -> String {
        var lines: [String] = []
        if role.merges {
            lines.append("If it approves, telar merges to \(repo.board?.base ?? "the base branch") "
                         + "on the next tick. There is no undo for that inside telar.")
        } else {
            lines.append(what(role.name))
        }
        if let scope = vars["SCOPE"] {
            lines.append("Scope: \(scope).")
        }
        if !role.spend.isEmpty {
            lines.append("It runs on \(role.spend), in a worktree of its own.")
        }
        if role.cadence == "daily" || role.cadence == "weekly" {
            lines.append("Running it now also marks its \(role.cadence) cadence as done.")
        }
        return lines.joined(separator: " ")
    }

    /// One sentence per role, in the terms of what it leaves behind — the only thing that outlives
    /// the run.
    private static func what(_ role: String) -> String {
        switch role {
        case "project-manager":
            "It reads the repository and writes to GitHub: comments, labels, issues. It never commits."
        case "researcher":
            "It looks outward and opens a PR with what it found."
        case "triage":
            "It estimates the open issues and labels their complexity."
        case "auto-implement":
            "It implements the issue on a branch of its own and opens a PR."
        case "address-review":
            "It answers the review and pushes to the PR's branch."
        case "auto-fix-ci":
            "It tries to make the CI pass, and spends one of the branch's attempts."
        case "resolve-conflicts":
            "It rebuilds the branch against the base and pushes it."
        case "ci":
            "It runs the CI command on the PR's branch."
        default:
            "It runs an agent in a worktree of its own."
        }
    }
}

/// Putting a stopped branch back to work, worded once. Three places offer it — the work unit's
/// menu, the inspector and ⌘⏎ on the row — and the label names the role on purpose: "continue" on
/// its own does not say whether you are about to pay for a review or a CI fix.
///
/// Level 2 by the specification's weights: it launches a role that cannot ship. The one case it
/// refuses to offer is the one that would resume into `cto-review`, whose approval does.
@MainActor
enum WorkResume {
    /// The plan, or nil when there is nothing stopped to resume — and nil, too, when the daemon
    /// answers no such role: the config can rename or drop one, and offering a launch the engine
    /// would refuse is worse than offering nothing.
    static func plan(for unit: WorkUnit, repo: RepoModel) -> WorkUnit.Resume? {
        guard let board = repo.board, let plan = unit.resume(on: board),
              board.role(plan.role) != nil else { return nil }
        return plan
    }

    static func label(_ plan: WorkUnit.Resume) -> String { "Continue · \(plan.role)" }

    static func confirm(_ plan: WorkUnit.Resume, unit: WorkUnit, repo: RepoModel) -> Confirm {
        Confirm(
            title: "Continue \(unit.number.map { "#\($0)" } ?? unit.branch) with \(plan.role)?",
            message: message(plan, unit: unit),
            verb: "Continue",
            perform: {
                repo.resume(plan, branch: unit.branch,
                            vars: unit.pr.map { ["PR": "\($0.number)"] } ?? [:])
            })
    }

    private static func message(_ plan: WorkUnit.Resume, unit: WorkUnit) -> String {
        let limit = plan.counter == "rounds" ? unit.roundLimit : unit.attemptLimit
        var lines = [
            "telar stopped after \(plan.spent.count) of \(limit). Continuing hands the branch its "
            + "\(plan.counter) back and starts \(plan.role) now, rather than at the next tick.",
            what(plan.role),
        ]
        if let pr = unit.pr {
            var state = ["PR #\(pr.number)"]
            state.append(pr.conflicting ? "conflicting" : "mergeable")
            state.append(ciSentence(pr.ci))
            state.append(pr.verdict.map { "verdict \($0)" } ?? "no verdict yet")
            lines.append(state.joined(separator: " · "))
        }
        return lines.joined(separator: " ")
    }

    private static func what(_ role: String) -> String {
        switch role {
        case "address-review":
            "It answers the review and pushes to the PR's branch, and the count starts over from one."
        case "auto-fix-ci":
            "It tries to make the CI pass, and the count starts over from one."
        case "resolve-conflicts":
            "It rebuilds the branch against the base and pushes it, and the count starts over from one."
        default:
            "It runs an agent in a worktree of its own, and the count starts over from one."
        }
    }

    private static func ciSentence(_ ci: CIState) -> String {
        switch ci {
        case .green: "CI green"
        case .red: "CI failing"
        case .running: "CI running"
        case .missing: "no CI reported"
        }
    }
}

/// Stopping a run, worded once. Three places offer it — a work unit's menu, a cadence run's menu
/// and the inspector — and the sentence is the whole warning: what telar frees, and what it cannot
/// reach.
@MainActor
enum RunKill {
    static func confirm(run: Run, repo: RepoModel) -> Confirm {
        Confirm(
            title: "Stop \(run.id)?",
            message: "The run ends and its branch is free for the dispatcher. The agent's turn lives "
                   + "in the host app, not in telar: its tab stays open, and whatever it had already "
                   + "written stays written.",
            verb: "Stop it",
            destructive: true,
            perform: { repo.kill(run: run) })
    }
}

/// The commands that act on one piece of work. A context menu rather than buttons in the row: the
/// row's job is to be read in one pass, and a row full of controls stops being readable.
/// Everything a human can do to an issue without writing a word on it, in one list, so the queue's
/// rows, the backlog's rows and the panel all offer the same gestures in the same order.
///
/// These are the app's first writes to GitHub, and they are deliberate: the label that queues an
/// issue, the one that orders it, the estimate an agent would otherwise have to be launched for, and
/// closing a proposal that is not going to happen. All four are a human's decision about the loop
/// rather than work on the repository — nothing here writes code, opens a PR or leaves a comment,
/// and every one of them is one click to undo. Anything an agent should decide is still an agent's:
/// this menu launches roles, it does not do their job.
///
/// The write itself goes through the daemon, never from here: it holds the repository, the token and
/// the label vocabulary, and it is what re-reads GitHub afterwards so every client agrees.
struct IssueCommands: View {
    var number: Int
    var title: String
    var labels: [String]
    var repo: RepoModel
    var board: Board
    var center: ActionCenter
    /// The issue is closed on GitHub. Only the panel knows this — the board carries open issues
    /// only — so a row leaves it false and never offers to reopen what it cannot see is shut.
    var closed: Bool = false
    /// Called after a write lands, for a view holding its own copy of the issue. The board comes
    /// back on its own; the panel's reading of GitHub does not.
    var wrote: () -> Void = {}

    var body: some View {
        // Every write here is the daemon's — it holds the token — so with the daemon stopped these
        // are not offered rather than offered and refused.
        Group {
            if closed {
                Button("Reopen it") { act { await repo.reopen(issue: number) } }
            } else if carries(ready) {
                Button("Take it out of the queue") { act { await repo.label(issue: number, remove: [ready]) } }
            } else {
                // The first item, and the only one most rows are opened for: this is how work
                // enters the loop. The dispatcher picks it up on the tick right after.
                Button("Put it in the queue") { act { await repo.label(issue: number, add: [ready]) } }
            }
        }
        .disabled(!repo.isRunning)
        Button("Start work on it now…") {
            guard let role = board.role("auto-implement") else { return }
            center.ask(RoleLaunch.confirm(
                role: role, repo: repo, vars: ["ISSUE": "\(number)", "TITLE": title]))
        }
        .disabled(!repo.isRunning || board.role("auto-implement") == nil)

        Divider()

        Group {
            Menu("Priority") {
                ForEach(Self.priorities, id: \.self) { level in
                    Button(mark(level, on: carries(level))) { set(level, among: Self.priorities) }
                }
                Button(mark("None", on: priority == nil)) {
                    act { await repo.label(issue: number, remove: Self.priorities) }
                }
            }
            if !levels.isEmpty {
                Menu("Complexity") {
                    ForEach(levels, id: \.self) { level in
                        Button(mark(level, on: carries(level))) { set(level, among: levels) }
                    }
                    Button(mark("Not estimated", on: !levels.contains(where: carries))) {
                        act { await repo.label(issue: number, remove: levels) }
                    }
                }
            }
        }
        .disabled(!repo.isRunning)

        Divider()

        Button("Open issue #\(number) on GitHub") { GitHub.open(repo: repo, issue: number) }
        Button("Copy the branch it would get") { Clipboard.copy("claude/issue-\(number)") }

        if !closed {
            Divider()
            Button("Cancel it…") { center.ask(cancel) }
                .disabled(!repo.isRunning)
        }
    }

    private static let priorities = ["P0", "P1", "P2"]

    private var ready: String { board.readyLabel.isEmpty ? "ready" : board.readyLabel }
    private var levels: [String] { (board.settings?.levels ?? []).map(\.label) }
    private var priority: String? { labels.first { Self.priorities.contains($0) } }

    private func carries(_ label: String) -> Bool { labels.contains(label) }

    /// A tick and not a highlighted row: these are menus a human reads once and closes, and the mark
    /// has to survive being read out loud as well as looked at.
    private func mark(_ label: String, on: Bool) -> String { on ? "✓ \(label)" : "   \(label)" }

    /// One of a set: what it is now comes off in the same call that puts the new one on, so an issue
    /// never carries two priorities for the second it takes GitHub to answer twice.
    private func set(_ label: String, among family: [String]) {
        act { await repo.label(issue: number, add: [label], remove: family.filter { $0 != label }) }
    }

    /// Closing an issue is the one gesture here that somebody else will notice, and the only one
    /// this menu asks about. It says what telar stops doing and what it does not stop.
    private var cancel: Confirm {
        Confirm(
            title: "Close #\(number) as not planned?",
            message: "It leaves the backlog and stops being work telar can pick up. GitHub records "
                   + "who closed it, and reopening it here brings it back. A branch already open on "
                   + "it keeps going — closing the issue does not stop a run.",
            verb: "Close it",
            destructive: true,
            perform: { act { await repo.close(issue: number) } })
    }

    /// Off the click, like everything else that changes the model: these are menu items, and AppKit
    /// is still tearing the menu down inside the window's layout pass when the action fires.
    private func act(_ body: @escaping @MainActor () async -> Void) {
        Task { @MainActor in
            await body()
            wrote()
        }
    }
}

struct WorkUnitMenu: View {
    var unit: WorkUnit
    var repo: RepoModel
    var center: ActionCenter

    var body: some View {
        if let issue = unit.issue {
            Button("Open issue #\(issue.number) on GitHub") { GitHub.open(repo: repo, issue: issue.number) }
        }
        if let pr = unit.pr {
            Button("Open PR #\(pr.number) on GitHub") { GitHub.open(repo: repo, pull: pr.number) }
        }
        Button("Copy branch name") { Clipboard.copy(unit.branch) }
        if repo.board?.sessions.contains(where: { $0.branch == unit.branch }) == true {
            Button("Open the agent's session") { OpenInApp.session(worktree: unit.branch) }
        }

        Divider()

        // First, and by itself: when a unit is stopped this is the only thing anybody came here to
        // do, and the rest of the menu is what you reach for when it is not what you wanted.
        if let plan = WorkResume.plan(for: unit, repo: repo) {
            Button(WorkResume.label(plan)) {
                center.ask(WorkResume.confirm(plan, unit: unit, repo: repo))
            }
            .disabled(!repo.isRunning)
        }
        if let run = unit.liveRun {
            Button("Stop this run") { center.ask(RunKill.confirm(run: run, repo: repo)) }
        }
        Menu("Run on this branch") {
            ForEach(applicable) { role in
                Button(role.name) {
                    center.ask(RoleLaunch.confirm(role: role, repo: repo, vars: vars(for: role)))
                }
            }
        }
        .disabled(applicable.isEmpty || !repo.isRunning)

        if let counter = repo.board?.attempts.forBranch(unit.branch), counter.count > 0 {
            Divider()
            Button(attemptsLabel(counter)) { center.ask(reset("attempts", counter)) }
        }
        if let counter = repo.board?.rounds.forBranch(unit.branch), counter.count > 0 {
            Button(roundsLabel(counter)) { center.ask(reset("rounds", counter)) }
        }
    }

    /// A role belongs on this menu when the work has what it asks for. `auto-implement` needs an
    /// issue; everything else on a branch needs its PR.
    private var applicable: [RoleView] {
        (repo.board?.roles ?? []).filter { role in
            if role.wants.contains("ISSUE") { return unit.issue != nil && unit.pr == nil }
            if role.wants.contains("PR") { return unit.pr != nil }
            return false
        }
    }

    private func vars(for role: RoleView) -> [String: String] {
        if role.wants.contains("ISSUE"), let issue = unit.issue {
            return ["ISSUE": "\(issue.number)"]
        }
        if role.wants.contains("PR"), let pr = unit.pr {
            return ["PR": "\(pr.number)"]
        }
        return [:]
    }

    private func reset(_ counter: String, _ spent: Counter) -> Confirm {
        Confirm(
            title: "Give \(spent.branch) its \(counter) back?",
            message: spent.exhausted
                ? "telar stopped working on this branch after \(spent.count) tries. Clearing the "
                + "counter puts it back in the queue, and it will try again on the next tick — including "
                + "whatever it was failing at."
                : "It has spent \(spent.count). Clearing the counter starts the count over.",
            verb: "Clear it",
            perform: { repo.reset(counter: counter, key: spent.branch) })
    }

    private func attemptsLabel(_ c: Counter) -> String {
        c.exhausted ? "Give back its CI attempts (all \(c.count) spent)" : "Reset CI attempts (\(c.count) spent)"
    }

    private func roundsLabel(_ c: Counter) -> String {
        c.exhausted ? "Give back its review rounds (all \(c.count) spent)" : "Reset review rounds (\(c.count) spent)"
    }
}

/// A run that hangs off no issue: the cadence roles, and triage.
struct LooseRunMenu: View {
    var run: Run
    var repo: RepoModel
    var center: ActionCenter

    var body: some View {
        Button("Copy branch name") { Clipboard.copy(run.branch) }
        Button("Open the agent's session") { OpenInApp.session(worktree: run.branch) }
        Button("Show the worktree in Finder") { OpenInApp.reveal(path: run.worktree) }
            .disabled(run.worktree.isEmpty)
        Divider()
        Button("Stop this run") { center.ask(RunKill.confirm(run: run, repo: repo)) }
    }
}

/// The one loose button in the toolbar, and the reason it is allowed to be one: pausing is level 1
/// — reversible, local, and it touches nothing that is already running — and it is the only command
/// in the app a human reaches for while watching the board, rather than after deciding something.
/// Buried in a menu it is a setting; here it is a switch.
///
/// The symbol is the verb and never the state. A button showing a pause bar while the loop is
/// already paused cannot be told from a badge, and the two readings ask for opposite clicks.
///
/// The glyph is boxed at a fixed size, for the same reason the activity indicator beside it keeps
/// an empty slot: a toolbar item that changes size republishes the toolbar from inside the window's
/// own layout pass, and AppKit throws over that — the constraint pass never settles and the app
/// dies. `pause.fill` and `play.fill` are not the same width, so swapping them freely is exactly
/// that crash, once per press. Measured: it took the window down on the first pause.
struct PauseButton: View {
    var repo: RepoModel

    var body: some View {
        Button {
            if repo.isPaused { repo.resume() } else { repo.pause() }
        } label: {
            Image(systemName: repo.isPaused ? "play.fill" : "pause.fill")
                .frame(width: 16, height: 16)
        }
        .disabled(!repo.isRunning)
        // The word survives the glyph going icon-only: it is what VoiceOver reads, and what the
        // tooltip says to anybody who cannot tell two triangles apart at 13 pt.
        .accessibilityLabel(repo.isPaused ? "Resume" : "Pause")
        .help(repo.isPaused
              ? "Start dispatching again"
              : "Stop dispatching. The daemon stays up, the runs in flight finish their turn, and "
              + "launching a role by hand still works")
    }
}

/// The commands that act on the repository rather than on one piece of work. A view of its own so
/// the toolbar menu and the sidebar's context menu are the same list, and cannot drift apart.
struct RepoCommands: View {
    var repo: RepoModel
    var center: ActionCenter
    /// Handed in rather than read from the environment: a context menu is its own presentation, and
    /// the list this removes a row from is not something to look up hopefully.
    var fleet: Fleet

    var body: some View {
        Group {
            Button("Read GitHub again") { repo.refresh() }
                .keyboardShortcut("r")
                .disabled(!repo.isRunning)

            // The same command as the toolbar's button, because a context menu opened on a
            // repository nobody is looking at is the other way to reach it. One button whose title
            // changes, and never two in a branch: this list is also the toolbar's menu, and a row
            // that is a different view depending on the state takes the whole menu with it when it
            // flips.
            Button(repo.isPaused ? "Start dispatching again" : "Pause dispatching") {
                if repo.isPaused { repo.resume() } else { repo.pause() }
            }
            .keyboardShortcut("p")
            .disabled(!repo.isRunning)

            Divider()

            Button("Remove worktrees with no task…") { center.ask(prune) }
                .disabled(!repo.isRunning)
            Button("Give every branch its CI attempts back…") { center.ask(resetAll("attempts")) }
                .disabled(repo.board?.attempts.spent.isEmpty ?? true)
            Button("Give every branch its review rounds back…") { center.ask(resetAll("rounds")) }
                .disabled(repo.board?.rounds.spent.isEmpty ?? true)

            Divider()

            Button("Open the repository in Finder") { OpenInApp.reveal(path: repo.board?.root ?? "") }
                .disabled((repo.board?.root ?? "").isEmpty)
            Button("Open the runtime directory") { OpenInApp.reveal(path: repo.client.directory.path) }
            if let url = GitHub.url(repo: repo) {
                Button("Open the repository on GitHub") { NSWorkspace.shared.open(url) }
            }

            Divider()

            if repo.isRunning {
                Button("Stop the daemon…") { center.ask(stop) }
            } else {
                Button("Start the daemon") { repo.startDaemon() }
                    .disabled(TelarCLI.path == nil)
                // Only with the daemon stopped, next to the command that starts it again: removing
                // a repository is the other end of that same decision.
                Button("Remove \(repo.name) from telar…") { center.ask(forget) }
            }
        }
    }

    private var prune: Confirm {
        Confirm(
            title: "Remove the worktrees with no task?",
            message: "Only worktrees no run and no agent is using are removed, along with their "
                   + "branches when they are already merged. Uncommitted work in one of them is lost.",
            verb: "Remove them",
            destructive: true,
            perform: { repo.prune() })
    }

    private func resetAll(_ counter: String) -> Confirm {
        Confirm(
            title: "Clear every \(counter) counter?",
            message: "Every branch that had spent its limit goes back in the queue, and the "
                   + "dispatcher will try each of them again — including the ones that were failing "
                   + "for a reason.",
            verb: "Clear them all",
            destructive: true,
            perform: { repo.reset(counter: counter, key: "") })
    }

    private var forget: Confirm {
        Confirm(
            title: "Remove \(repo.name) from telar?",
            message: "Its runtime directory goes, and everything the daemon had counted in it: the "
                   + "run history, the CI attempts, the review rounds and the cadence marks. The "
                   + "repository itself is not touched, and its block in ~/.telar/config.json "
                   + "stays — `telar up` there puts it back on this list with the settings it "
                   + "always had, starting from fresh counters.",
            verb: "Remove it",
            destructive: true,
            perform: { fleet.forget(repo) })
    }

    private var stop: Confirm {
        Confirm(
            title: "Stop the daemon for \(repo.name)?",
            message: "Runs already in flight finish their turn. Nothing new is dispatched until it "
                   + "is started again, and telar stops noticing issues, reviews and red CI.",
            verb: "Stop it",
            destructive: true,
            perform: { repo.stopDaemon() })
    }
}

struct RepoMenu: View {
    var repo: RepoModel
    var center: ActionCenter
    var fleet: Fleet

    var body: some View {
        Menu {
            RepoCommands(repo: repo, center: center, fleet: fleet)
        } label: {
            Label("Repository", systemImage: "ellipsis.circle")
        }
    }
}

// MARK: - Leaving the app

@MainActor
enum GitHub {
    static func url(repo: RepoModel) -> URL? {
        guard let slug = repo.board?.repo, slug.contains("/") else { return nil }
        return URL(string: "https://github.com/\(slug)")
    }

    static func open(repo: RepoModel, issue: Int) {
        guard let base = url(repo: repo) else { return }
        NSWorkspace.shared.open(base.appendingPathComponent("issues/\(issue)"))
    }

    static func open(repo: RepoModel, pull: Int) {
        guard let base = url(repo: repo) else { return }
        NSWorkspace.shared.open(base.appendingPathComponent("pull/\(pull)"))
    }
}

enum Clipboard {
    static func copy(_ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
    }
}

/// What the daemon said about the last command, and what it refused. It appears under the toolbar
/// and goes away on its own: a command that worked does not deserve a dialog, and one that failed
/// deserves its own words rather than "something went wrong".
struct ActionReport: View {
    var repo: RepoModel

    @Environment(\.colorScheme) private var scheme
    @Environment(\.colorSchemeContrast) private var contrast
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    /// The report carries its own arrival: three screens show it, and a line that appears out of
    /// nowhere on one of them and pushes the content down on another is not one component.
    var body: some View {
        Group {
            if let fault = repo.lastFault {
                line(fault, tone: .fail, symbol: "exclamationmark.triangle")
            } else if let word = repo.lastWord {
                line(word, tone: .live, symbol: "checkmark")
                    .task(id: word) {
                        try? await Task.sleep(for: .seconds(8))
                        if repo.lastWord == word { repo.lastWord = nil }
                    }
            }
        }
        .animation(Motion.curve(Motion.band, reduced: reduceMotion), value: repo.lastFault ?? repo.lastWord)
    }

    private func line(_ text: String, tone: StateTone, symbol: String) -> some View {
        HStack(alignment: .top, spacing: 8) {
            Image(systemName: symbol)
                .font(.system(size: 11))
                .foregroundStyle(tone.color(scheme))
            // Bounded, and never `fixedSize` vertically: the report is a band inside a split view's
            // detail pane, and a band whose height is whatever its text wraps to at the width it is
            // asked about is a band whose minimum height explodes when the split view asks about a
            // narrow one. Two sentences is what the daemon says; the rest is in the tooltip.
            Text(text)
                .font(Typography.meta)
                .lineLimit(2)
                .help(text)
            Spacer()
            Button {
                repo.lastWord = nil
                repo.lastFault = nil
            } label: {
                Image(systemName: "xmark").font(.system(size: 9))
            }
            .buttonStyle(.borderless)
        }
        .padding(.horizontal, Metrics.contentMargin)
        .padding(.vertical, 8)
        .background(tone.wash(scheme, increased: contrast == .increased, at: 0.10))
        .overlay(alignment: .bottom) { Hairline() }
        .transition(.opacity)
    }
}
