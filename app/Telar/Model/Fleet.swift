import Foundation
import Observation

/// One repository's daemon, as the app sees it: the last board it answered, and a subscription that
/// keeps it current. Everything the views read comes from here.
///
/// Two clocks feed it, and that is the whole design of this class. Runs change in seconds and
/// arrive pushed, so they are patched into the board as events land. GitHub changes on its own
/// minute and is far too expensive to poll, so a `world` event is the signal to ask for a fresh
/// snapshot — never a timer.
@MainActor
@Observable
final class RepoModel: Identifiable {
    enum Connection: Equatable {
        case connecting
        case live
        /// The daemon is not running. The last board stays on screen: knowing what was there is
        /// half the answer.
        case down(since: Date)
        case failed(String)
    }

    let client: DaemonClient
    private(set) var board: Board?
    /// The board's work units, assembled when the board changes rather than when a view asks. Two
    /// views ask on every render — the list and whatever the inspector is showing — and assembling
    /// them walks the issues, the PRs and the runs and then sorts the result.
    private(set) var units: [WorkUnit] = []
    /// True while `board` is the one restored from disk rather than one this daemon just answered.
    /// Everything derived from it is shown greyed: it describes a world that has stopped moving.
    var isCached = false
    var connection: Connection = .connecting
    /// Ticks once a minute so ages redraw. Nothing below a minute is worth a redraw of its own.
    var now: Date = .now

    /// `nonisolated` so the `Identifiable` conformance does not drag the protocol across the main
    /// actor. It is safe by construction: the directory is a `let` on a `Sendable` value.
    nonisolated var id: String { client.directory.lastPathComponent }

    /// The repository name comes from the board. With no daemon and no cache there is none, so the
    /// runtime directory stands in — minus the path hash, which identifies an instance to telar and
    /// means nothing to a human.
    var name: String {
        if let repo = board?.repo, !repo.isEmpty { return repo }
        let folder = client.directory.lastPathComponent
        guard let dash = folder.lastIndex(of: "-"),
              folder[folder.index(after: dash)...].count == 8,
              folder[folder.index(after: dash)...].allSatisfy(\.isHexDigit)
        else { return folder }
        return String(folder[folder.startIndex..<dash])
    }

    private var stream: Task<Void, Never>?
    private var reconnectDelay: Duration = .seconds(1)
    /// A daemon that is off is usually off for the rest of the day. The first checks are quick, in
    /// case it is only restarting, and then they space out: this loop otherwise reads a pid file
    /// and signals a process every two seconds, for every stopped repository, forever.
    private var downDelay: Duration = .seconds(2)

    init(client: DaemonClient) {
        self.client = client
        if let cached = BoardCache.load(client.directory.lastPathComponent) {
            install(cached)
            isCached = true
        }
    }

    /// The one place the board is replaced, so the work units cannot be left describing an older
    /// one. Every event that changes the board comes through here.
    private func install(_ fresh: Board?) {
        board = fresh
        units = fresh?.workUnits() ?? []
    }

    func start() {
        guard stream == nil else { return }
        stream = Task { [weak self] in await self?.listen() }
    }

    func stop() {
        stream?.cancel()
        stream = nil
    }

    func tick(_ date: Date) { now = date }

    /// Connects, replays the board, then follows the stream. On a clean drop it retries with a
    /// backoff: a daemon that is restarting comes back in a second, and one the user stopped should
    /// not be hammered.
    private func listen() async {
        while !Task.isCancelled {
            guard client.isRunning else {
                markDown()
                try? await Task.sleep(for: downDelay)
                downDelay = min(downDelay * 2, .seconds(20))
                continue
            }
            do {
                let fresh = try await client.snapshot()
                adopt(fresh)
                connection = .live
                reconnectDelay = .seconds(1)
                downDelay = .seconds(2)
                for try await event in client.events() {
                    if Task.isCancelled { return }
                    await apply(event)
                }
                // The stream ended without an error: the daemon closed it, which means it stopped.
                markDown()
            } catch is CancellationError {
                return
            } catch {
                if client.isRunning {
                    connection = .failed(error.localizedDescription)
                } else {
                    markDown()
                }
            }
            try? await Task.sleep(for: reconnectDelay)
            reconnectDelay = min(reconnectDelay * 2, .seconds(15))
        }
    }

    /// The one door a whole fresh board comes through. The notification hangs off it rather than off
    /// a view, because an agent waiting at three in the morning has to reach you with the window
    /// closed — which is the only situation where a notification is worth anything.
    private func adopt(_ fresh: Board) {
        install(fresh)
        isCached = false
        BoardCache.save(fresh, instance: id)
        Notifier.announce(repo: name, waiting: fresh.waiting)
    }

    private func markDown() {
        if case .down = connection { return }
        connection = .down(since: .now)
    }

    private func apply(_ event: DaemonEvent) async {
        switch event.kind {
        case .sync:
            // The sync board is the cheap half — runs, capacity, limits — so it must not wipe the
            // GitHub half of a board we already have.
            if let fresh = event.board {
                if var current = board {
                    current.runs = fresh.runs
                    current.foreign = fresh.foreign
                    current.at = fresh.at
                    current.config = fresh.config
                    current.staleConfig = fresh.staleConfig
                    current.configError = fresh.configError
                    current.paused = fresh.paused
                    current.pausedAt = fresh.pausedAt
                    install(current)
                } else {
                    install(fresh)
                }
            }
        case .started, .phase, .event:
            guard let run = event.run else { return }
            upsert(run)
        case .ended:
            guard let run = event.run, var current = board else { return }
            current.runs.removeAll { $0.id == run.id }
            // The daemon records the run the moment it ends, but the board carrying that history
            // only arrives with a snapshot — and a snapshot is only asked for when GitHub moves. A
            // run used to leave the board and reach neither the history nor Overnight until GitHub
            // happened to change, which on a quiet afternoon is hours.
            var history = current.history ?? []
            history.removeAll { $0.key == run.key }
            history.insert(run, at: 0)
            current.history = Array(history.prefix(100))
            install(current)
        case .world:
            // GitHub moved. This is the one thing a snapshot is needed for, and the only reason
            // the app ever asks for one after the first.
            if let fresh = try? await client.snapshot() { adopt(fresh) }
        case .config:
            // The rules changed under the loop — this window saved them, or somebody edited
            // the config. Either way the board is what carries the new ones, and asking for one is
            // what makes an edit made in an editor appear in the settings window while it is open.
            if let fresh = try? await client.snapshot() { adopt(fresh) }
        case .down:
            markDown()
        case .ping:
            break
        }
    }

    private func upsert(_ run: Run) {
        guard var current = board else { return }
        if let i = current.runs.firstIndex(where: { $0.id == run.id }) {
            current.runs[i] = run
        } else {
            current.runs.append(run)
        }
        current.runs.sort { $0.started < $1.started }
        install(current)
    }

    // MARK: - The commands

    /// What the last command answered, kept until the next one replaces it. The sentence is the
    /// daemon's own: it knows what it did, and rewording it here would mean maintaining two
    /// explanations of one event.
    var lastWord: String?
    var lastFault: String?
    var working = false

    func launch(role: String, vars: [String: String] = [:]) {
        act { try await $0.run(role: role, vars: vars) }
    }

    func kill(run: Run) {
        act { try await $0.kill(id: run.id) }
    }

    /// What a human changes about an issue without writing a word on it: the label that puts it in
    /// the queue, the one that orders it, and whether it is still open at all. Awaited rather than
    /// fired off, so whoever asked can read the issue again with the answer in it — the daemon has
    /// GitHub's word for what the issue now says, and this side only has what it asked for.
    @discardableResult
    func label(issue: Int, add: [String] = [], remove: [String] = []) async -> Bool {
        await perform { try await $0.label(issue: issue, add: add, remove: remove) }
    }

    @discardableResult
    func close(issue: Int) async -> Bool {
        await perform { try await $0.close(issue: issue) }
    }

    @discardableResult
    func reopen(issue: Int) async -> Bool {
        await perform { try await $0.reopen(issue: issue) }
    }

    func prune() {
        act { try await $0.prune() }
    }

    func reset(counter: String, key: String) {
        act { try await $0.reset(counter, key: key) }
    }

    /// Hands a stopped branch its counter back and launches what comes next, as one gesture. The
    /// order is load-bearing: `address-review` and `auto-fix-ci` spend the counter as they start, so
    /// launching first would put the branch back where it already was.
    func resume(_ resume: WorkUnit.Resume, branch: String, vars: [String: String]) {
        act {
            _ = try await $0.reset(resume.counter, key: branch)
            return try await $0.run(role: resume.role, vars: vars)
        }
    }

    /// Writes the config and hands it to the loop. The daemon refuses the whole thing on the first
    /// value it cannot run, and `lastFault` is where its sentence lands — it names the field, which
    /// is more than this side could say.
    func save(_ config: Configuration) {
        act { try await $0.configure(config) }
    }

    /// Asks GitHub again rather than waiting out the interval. The refresh only drops the cache;
    /// the snapshot right after it is what pays for the read and brings the board back.
    func refresh() {
        act {
            _ = try await $0.refresh()
            return ""
        }
    }

    /// Stops the dispatcher and leaves everything else where it is. It is the other half of the
    /// stop the sidebar offers: stopping the daemon forgets the snapshot, the cooldowns and the
    /// bookkeeping of the runs in flight, and this forgets nothing — the loop is simply not
    /// launching anything until it is asked to again.
    func pause() {
        act { try await $0.pause() }
    }

    func resume() {
        act { try await $0.resume() }
    }

    func stopDaemon() {
        act { try await $0.stopDaemon() }
    }

    /// The one thing the daemon cannot be asked to do, since there is nobody there to ask.
    ///
    /// Off the click for the same reason as `act`: this one is asked for from the sidebar's context
    /// menu, and tearing the connection down and back up changes the whole detail pane and both
    /// toolbar menus at once.
    func startDaemon() {
        Task { @MainActor [weak self] in
            guard let self else { return }
            guard let root = board?.root, TelarCLI.run(["up"], in: root) else {
                lastFault = "No `telar` binary found. Run `telar up` in the repository yourself."
                return
            }
            lastWord = "starting the daemon…"
            // The listening loop may be deep into its backoff. Restarting it is what makes the
            // window notice the daemon in the second it comes up rather than in twenty.
            downDelay = .seconds(1)
            stop()
            start()
        }
    }

    /// Nothing here touches the model inside the caller's click. Every one of these commands is
    /// reachable from a menu item, and `working` is read by a toolbar item — so setting it in the
    /// action would republish the toolbar from inside the window's own layout pass, which is what
    /// AppKit throws over. The first statement of the task still runs before any `await`, so the
    /// indicator is no later than the next turn of the run loop.
    private func act(_ body: @escaping @Sendable (DaemonClient) async throws -> String) {
        Task { [weak self] in _ = await self?.perform(body) }
    }

    /// The same command, awaited: it answers whether the daemon accepted it, for the caller that has
    /// something to do afterwards. Everything else — the indicator, the daemon's sentence, the board
    /// — is the same in both, because it is the same call.
    private func perform(_ body: @escaping @Sendable (DaemonClient) async throws -> String) async -> Bool {
        let client = client
        working = true
        lastFault = nil
        defer { working = false }
        do {
            let said = try await body(client)
            lastWord = said.isEmpty ? nil : said
            // Launching, killing and pruning all change what a snapshot would say, and only
            // some of them push an event. Asking once afterwards is cheaper than teaching the
            // daemon to announce every command.
            await resync()
            return true
        } catch {
            lastFault = error.localizedDescription
            return false
        }
    }

    private func resync() async {
        guard let fresh = try? await client.snapshot() else { return }
        adopt(fresh)
    }

    // MARK: - What the views ask

    var isRunning: Bool {
        if case .down = connection { return false }
        return true
    }

    /// The daemon is up and dispatching nothing, because somebody said so. Kept apart from
    /// `isRunning` on purpose: they are two different stops, and a window that folded them into one
    /// would offer "Start" for a loop that never went away.
    var isPaused: Bool { board?.isPaused ?? false }
    var pausedSince: Date? { board?.pausedAt }

    var waiting: [Session] { board?.waiting ?? [] }
    var liveRuns: [Run] { board?.runs ?? [] }
    var past: [Run] { board?.past ?? [] }

    /// The sidebar mark and the overnight report are both built from this, so it has to mean the
    /// same thing a row means: rounds spent on a branch whose objections were already addressed are
    /// not telar giving up — the review of that push is still coming. CI attempts carry no such
    /// caveat; nothing about a verdict brings a red gate back.
    var exhausted: [Counter] {
        guard let board else { return [] }
        let addressed = Set(board.world.prs.filter(\.addressed).map(\.branch))
        let rounds = board.rounds.spent.filter { !addressed.contains($0.branch) }
        return (board.attempts.spent + rounds).filter(\.exhausted)
    }

    /// The single worst thing about this repository, which is what its sidebar mark shows.
    var worst: StateTone? {
        if !waiting.isEmpty { return .attention }
        if !exhausted.isEmpty { return .spent }
        guard let board else { return nil }
        if board.world.prs.contains(where: \.conflicting) { return .conflict }
        if board.world.prs.contains(where: { $0.ci == .red }) { return .fail }
        if !board.runs.isEmpty { return .live }
        return nil
    }

    /// Launching a role that is already in flight is refused by the daemon anyway — exclusion is per
    /// branch — so the menu says so before the click rather than after it.
    func isBusyWith(role: String) -> Bool { liveRuns.contains { $0.role == role } }

    /// The rules the daemon is running by, or nil when it does not report them: a daemon older
    /// than 0.11.0, one that has never answered, or a board restored from the cache.
    var settings: Configuration? { board?.settings }

    /// The config cannot be run, so the loop is going by something that is no longer in the file.
    var configFault: String? {
        guard board?.staleConfig == true else { return nil }
        return board?.configError ?? "the config cannot be read."
    }

    var readyCount: Int { board?.world.issues.count ?? 0 }
    var unestimatedCount: Int { board?.world.issues.filter { $0.size == nil }.count ?? 0 }
}

/// Every repository telar knows about. The app has exactly two cross-repo destinations — Attention
/// and Overnight — because those are the two moments a human actually thinks "across all of them".
@MainActor
@Observable
final class Fleet {
    var repos: [RepoModel] = []
    var selection: RepoModel.ID?
    /// The same minute hand every repository is on, for the views that span the whole fleet. They
    /// used to read the wall clock, which moves inside a single render and between two subviews of
    /// it — so a window's worth of ages could disagree with each other.
    var now: Date = .now

    private var ticker: Task<Void, Never>?

    init() { reload() }

    /// Cheap enough to run on every tick: a `telar init` in a new repository used to stay invisible
    /// until the app was restarted, because nothing ever looked at `~/.telar` a second time.
    func reload() {
        let found = DaemonClient.installed()
        guard found.map(\.id) != repos.map(\.id) else { return }

        let existing = Dictionary(uniqueKeysWithValues: repos.map { ($0.id, $0) })
        let fresh = found.map { existing[$0.id] ?? RepoModel(client: $0) }
        let kept = Set(fresh.map(\.id))
        // A repository that is gone keeps its listening task until it is told to stop.
        for repo in repos where !kept.contains(repo.id) { repo.stop() }

        repos = fresh
        for repo in repos { repo.start() }
        if selection == nil || !kept.contains(selection!) { selection = repos.first?.id }
    }

    func start() {
        guard ticker == nil else { return }
        // Ages refresh once a minute, not once a second: there is nothing to animate, and a row
        // that rewrites itself every second is a row nobody can read.
        ticker = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(60))
                guard let self else { return }
                let now = Date.now
                self.now = now
                for repo in self.repos { repo.tick(now) }
                self.reload()
            }
        }
    }

    /// Takes a repository off the list for good: its runtime directory under `~/.telar`, and the
    /// board cached from it.
    ///
    /// The repository itself is not touched, and neither is its block in `~/.telar/config.json`:
    /// `telar up` there puts it back on this list, with the settings it always had — starting from
    /// nothing only in what the daemon had COUNTED, which is what lives in the directory being
    /// removed: the run history, the CI attempts, the review rounds and the cadence marks.
    ///
    /// Refused while the daemon is running: that directory is the one it is writing to, and a
    /// half-removed runtime is a worse thing to own than a stale row in a list.
    func forget(_ repo: RepoModel) {
        guard !repo.client.isRunning else {
            repo.lastFault = "\(repo.name) is still running. Stop its daemon before removing it."
            selection = repo.id
            return
        }
        do {
            try FileManager.default.removeItem(at: repo.client.directory)
        } catch {
            repo.lastFault = "Could not remove \(repo.client.directory.path). \(error.localizedDescription)"
            selection = repo.id
            return
        }
        repo.stop()
        BoardCache.forget(repo.id)
        repos.removeAll { $0.id == repo.id }
        if selection == repo.id { selection = repos.first?.id }
    }

    func repo(_ id: RepoModel.ID?) -> RepoModel? {
        guard let id else { return nil }
        return repos.first { $0.id == id }
    }

    // MARK: - The menu bar's whole vocabulary

    /// Four shapes and no more. The icon codes one thing — whether you can carry on with what you
    /// were doing — plus a number.
    enum Pulse: Equatable {
        case empty          // no daemon configured at all
        case offline        // none of them answers
        case resting(Int)   // alive, nothing running
        case working(Int)
        case needsYou(waiting: Int, running: Int)
    }

    var pulse: Pulse {
        if repos.isEmpty { return .empty }
        let live = repos.filter(\.isRunning)
        if live.isEmpty { return .offline }
        let running = live.reduce(0) { $0 + $1.liveRuns.count }
        let waiting = live.reduce(0) { $0 + $1.waiting.count }
        if waiting > 0 { return .needsYou(waiting: waiting, running: running) }
        return running > 0 ? .working(running) : .resting(running)
    }

    /// Every agent waiting for a human, across every daemon, so nobody has to visit four boards to
    /// find out whether something is stuck on them.
    var waitingEverywhere: [WaitingAgent] {
        repos.flatMap { repo in repo.waiting.map { WaitingAgent(repo: repo, session: $0) } }
    }

    var allExhausted: [(repo: RepoModel, counter: Counter)] {
        repos.flatMap { repo in repo.exhausted.map { (repo, $0) } }
    }
}

/// One agent waiting for a human, and the daemon it belongs to. A struct rather than a tuple
/// because every view that lists these needs an identity, and a branch name is only unique inside
/// one repository: two daemons on the same day both have a `claude/pm-2026-08-07`, and keying a
/// `ForEach` on the branch alone silently drops one of the two.
struct WaitingAgent: Identifiable {
    let repo: RepoModel
    let session: Session

    var id: String { "\(repo.id)/\(session.branch)" }
}

/// A live run and the daemon running it, for the lists that span the whole fleet. Same reason: a
/// run id is unique inside one daemon and nothing more — two repos both dispatching
/// `project-manager` produce two runs called `pm`.
struct FleetRun: Identifiable {
    let repo: RepoModel
    let run: Run

    var id: String { "\(repo.id)/\(run.key)" }
}
