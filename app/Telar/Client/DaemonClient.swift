import Darwin
import Foundation

/// One event pushed by the daemon over the open connection, mirroring `events.go`.
struct DaemonEvent: Decodable, Sendable {
    enum Kind: String, Decodable, Sendable {
        case sync, started, phase, event, ended, world, config, ping, down
    }

    var at: Date
    var kind: Kind
    var run: Run?
    /// Only on `sync`: what was in flight the moment we connected.
    var board: Board?
    var text: String?

    private enum CodingKeys: String, CodingKey { case at, kind, run, board, text }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        at = try c.decode(Date.self, forKey: .at)
        // A kind this build does not know is not a failure — a newer daemon may push events this
        // app predates. It decodes as a ping: something happened, nothing to interpret.
        kind = (try? c.decode(Kind.self, forKey: .kind)) ?? .ping
        run = try c.decodeIfPresent(Run.self, forKey: .run)
        board = try c.decodeIfPresent(Board.self, forKey: .board)
        text = try c.decodeIfPresent(String.self, forKey: .text)
    }
}

/// What the daemon expects on the wire: `{"cmd":"snapshot","args":[]}`.
private struct Request<Body: Encodable>: Encodable {
    var cmd: String
    var args: [String] = []
    /// The commands that carry a whole document rather than a handful of words. Omitted entirely
    /// when there is none, so every command that predates it goes out exactly as it always did.
    var body: Body?
}

/// A body for the commands that have none. `Request` is generic over what it carries, and Swift
/// needs a type to stand in — `Never` cannot be `Encodable` here without inventing one.
private struct NoBody: Encodable {}

/// The daemon's reply envelope. `text` is for a terminal; the app only ever reads `data`.
private struct Reply: Decodable {
    var text: String?
    var data: Data?
    var error: String?

    private enum CodingKeys: String, CodingKey { case text, data, error }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        text = try c.decodeIfPresent(String.self, forKey: .text)
        error = try c.decodeIfPresent(String.self, forKey: .error)
        // `data` is raw JSON, not a string: decode it back to bytes without interpreting it here.
        if let raw = try? c.decodeIfPresent(JSONValue.self, forKey: .data) {
            data = try? JSONEncoder().encode(raw)
        }
    }
}

/// Just enough of a JSON tree to carry `Reply.data` through untouched.
private enum JSONValue: Codable {
    case null, bool(Bool), number(Double), string(String)
    case array([JSONValue]), object([String: JSONValue])

    init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        if c.decodeNil() { self = .null }
        else if let v = try? c.decode(Bool.self) { self = .bool(v) }
        else if let v = try? c.decode(Double.self) { self = .number(v) }
        else if let v = try? c.decode(String.self) { self = .string(v) }
        else if let v = try? c.decode([JSONValue].self) { self = .array(v) }
        else { self = .object(try c.decode([String: JSONValue].self)) }
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        switch self {
        case .null: try c.encodeNil()
        case .bool(let v): try c.encode(v)
        case .number(let v): try c.encode(v)
        case .string(let v): try c.encode(v)
        case .array(let v): try c.encode(v)
        case .object(let v): try c.encode(v)
        }
    }
}

/// Talks to one daemon: the request/response commands, and the event stream.
///
/// Every method is blocking work moved onto a detached task, because the socket API is blocking and
/// the answers arrive in microseconds. The one long-lived call is `events`, which holds its
/// connection open for as long as the daemon lives.
struct DaemonClient: Sendable {
    /// The runtime directory, `~/.telar/<repo>-<hash>`.
    let directory: URL

    /// The runtime directory's name: `<repo>-<hash of its path>`, which is what identifies an
    /// instance to telar. The readable name comes from the board.
    var id: String { directory.lastPathComponent }

    var socketPath: String { directory.appendingPathComponent("sock").path }

    static let decoder: JSONDecoder = {
        let d = JSONDecoder()
        // Go writes RFC 3339 with a variable fractional part, and `.iso8601` rejects fractions
        // outright. Both shapes appear in one board: `at` carries microseconds, a cadence mark does
        // not. `ISO8601FormatStyle` and not `ISO8601DateFormatter` because the strategy closure is
        // `@Sendable` and the old formatter class is not.
        let withFraction = Date.ISO8601FormatStyle(includingFractionalSeconds: true)
        let plain = Date.ISO8601FormatStyle(includingFractionalSeconds: false)
        d.dateDecodingStrategy = .custom { decoder in
            let raw = try decoder.singleValueContainer().decode(String.self)
            if let date = try? withFraction.parse(raw) { return date }
            if let date = try? plain.parse(raw) { return date }
            throw DecodingError.dataCorrupted(
                .init(codingPath: decoder.codingPath, debugDescription: "not an RFC 3339 date: \(raw)"))
        }
        return d
    }()

    // MARK: - Request and response

    func snapshot() async throws -> Board {
        try await ask(Board.self, command: "snapshot")
    }

    /// Writes the repo's block in ~/.telar/config.json and puts the new rules in front of the
    /// loop, in that order and in one step. The daemon refuses the whole thing on the first value it cannot run: there is no
    /// half-applied config, and a save that failed says so instead of leaving one behind.
    ///
    /// Runs already in flight finish on the config they started with — the answer says how many.
    @discardableResult
    func configure(_ config: Configuration) async throws -> String {
        try await tell("configure", body: config)
    }

    func runDetail(id: String) async throws -> RunDetail {
        try await ask(RunDetail.self, command: "in", args: [id])
    }

    /// One issue read whole. The daemon goes to GitHub for it, so it is asked for when a row is
    /// opened and never on a tick: the board already carries the number, the title and the labels.
    func issueDetail(number: Int) async throws -> IssueDetail {
        try await ask(IssueDetail.self, command: "issue", args: ["\(number)"])
    }

    /// What every agent on this machine is spending. Not part of the board and not pushed: it
    /// carries two timelines and a row per live session, and the board goes out on every event.
    /// The daemon's first answer walks every transcript, which takes seconds — see UsageModel.
    /// `project` is one of the names in the report's own `by_project`, or "" for the whole machine.
    func usage(project: String = "") async throws -> UsageReport {
        try await ask(UsageReport.self, command: "usage", args: [project])
    }

    // MARK: - The commands that change something

    /// Launches a role. The daemon fills in the branch a role needs, so a caller that knows only
    /// "run the researcher" is enough.
    @discardableResult
    func run(role: String, vars: [String: String] = [:]) async throws -> String {
        try await tell("run", args: [role] + vars.keys.sorted().map { "\($0)=\(vars[$0]!)" })
    }

    /// The one thing the app changes on GitHub without an agent, and it goes through the daemon like
    /// everything else: it holds the repository, the token and the vocabulary. Each label is `+name`
    /// to add or `-name` to take off, and the daemon reads the issue before it writes.
    @discardableResult
    func label(issue: Int, add: [String], remove: [String]) async throws -> String {
        try await tell("label", args: ["\(issue)"] + add.map { "+\($0)" } + remove.map { "-\($0)" })
    }

    @discardableResult
    func close(issue: Int) async throws -> String { try await tell("close", args: ["\(issue)"]) }

    @discardableResult
    func reopen(issue: Int) async throws -> String { try await tell("reopen", args: ["\(issue)"]) }

    @discardableResult
    func kill(id: String) async throws -> String { try await tell("kill", args: [id]) }

    @discardableResult
    func prune() async throws -> String { try await tell("prune") }

    /// Gives a branch back its CI attempts or its review rounds, or clears a role's cadence mark so
    /// it comes due again. `key` empty means all of them.
    @discardableResult
    func reset(_ counter: String, key: String) async throws -> String {
        try await tell("reset", args: key.isEmpty ? [counter] : [counter, key])
    }

    /// Drops the daemon's cached read of GitHub. What refreshes the board is the snapshot after it.
    @discardableResult
    func refresh() async throws -> String { try await tell("refresh") }

    /// Stops the dispatcher without stopping the daemon: the runs in flight finish their turn, the
    /// board goes on being read, and launching a role by hand still works. The pause is written to
    /// state.json, so it outlives the daemon that was asked for it.
    @discardableResult
    func pause() async throws -> String { try await tell("pause") }

    @discardableResult
    func resume() async throws -> String { try await tell("resume") }

    @discardableResult
    func stopDaemon() async throws -> String { try await tell("down") }

    /// The commands that answer in prose. The text is the daemon's own sentence about what it did,
    /// and it is what the app shows: rewording it here would mean maintaining two explanations of
    /// the same event.
    private func tell(_ command: String, args: [String] = []) async throws -> String {
        try await tell(command, args: args, body: NoBody?.none)
    }

    private func tell<Body: Encodable & Sendable>(
        _ command: String, args: [String] = [], body: Body?
    ) async throws -> String {
        let path = socketPath
        return try await Task.detached(priority: .userInitiated) {
            let socket = try UnixSocket(path: path)
            defer { socket.shutdownNow() }
            var request = try JSONEncoder().encode(Request(cmd: command, args: args, body: body))
            request.append(0x0A)
            try socket.write(request)
            let raw = try socket.readToEnd()
            guard !raw.isEmpty else { throw UnixSocket.Failure.closed }
            let reply = try Self.decoder.decode(Reply.self, from: raw)
            if let message = reply.error, !message.isEmpty { throw DaemonError.refused(message) }
            return (reply.text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        }.value
    }

    private func ask<T: Decodable & Sendable>(
        _ type: T.Type, command: String, args: [String] = []
    ) async throws -> T {
        let path = socketPath
        return try await Task.detached(priority: .userInitiated) {
            let socket = try UnixSocket(path: path)
            defer { socket.shutdownNow() }
            var request = try JSONEncoder().encode(Request(cmd: command, args: args, body: NoBody?.none))
            request.append(0x0A)
            try socket.write(request)
            let raw = try socket.readToEnd()
            guard !raw.isEmpty else { throw UnixSocket.Failure.closed }
            let reply = try Self.decoder.decode(Reply.self, from: raw)
            if let message = reply.error, !message.isEmpty { throw DaemonError.refused(message) }
            guard let data = reply.data else { throw DaemonError.noData(command: command) }
            return try Self.decoder.decode(T.self, from: data)
        }.value
    }

    // MARK: - The push stream

    /// Yields events until the connection drops. Reconnection is the caller's business: only it
    /// knows whether a dropped daemon means "retry" or "the user quit it".
    func events() -> AsyncThrowingStream<DaemonEvent, Error> {
        let path = socketPath
        return AsyncThrowingStream { continuation in
            // The reader spends its life blocked inside `read`, where a cancellation it never gets
            // to check does nothing. Closing the socket is what unblocks it, so the connection is
            // held somewhere the termination handler can reach — otherwise a cancelled stream keeps
            // its thread and its descriptor until the daemon happens to write again.
            let held = HeldSocket()
            let task = Task.detached(priority: .utility) {
                do {
                    let connection = try UnixSocket(path: path)
                    guard held.adopt(connection) else { return }
                    var request = try JSONEncoder().encode(Request(cmd: "events", body: NoBody?.none))
                    request.append(0x0A)
                    try connection.write(request)

                    // The daemon writes one JSON object per line. Frame on newlines and keep the
                    // tail: a board is far larger than one read.
                    var buffer = Data()
                    while let chunk = try connection.read() {
                        buffer.append(chunk)
                        while let nl = buffer.firstIndex(of: 0x0A) {
                            let line = buffer[buffer.startIndex..<nl]
                            buffer = buffer[buffer.index(after: nl)...]
                            guard !line.isEmpty else { continue }
                            if let event = try? Self.decoder.decode(DaemonEvent.self, from: Data(line)) {
                                continuation.yield(event)
                            }
                        }
                        if Task.isCancelled { break }
                    }
                    continuation.finish()
                } catch {
                    continuation.finish(throwing: error)
                }
                held.close()
            }
            continuation.onTermination = { _ in
                task.cancel()
                held.close()
            }
        }
    }

    // MARK: - Liveness

    /// A SIGKILL or a reboot does not remove the pid file, so the process is asked, not the file —
    /// the same rule the CLI follows.
    var isRunning: Bool {
        guard let raw = try? String(contentsOf: directory.appendingPathComponent("daemon.pid"), encoding: .utf8),
              let pid = pid_t(raw.trimmingCharacters(in: .whitespacesAndNewlines))
        else { return false }
        // Qualified: this type has a `kill(id:)` of its own, and an unqualified call resolves to it.
        return Darwin.kill(pid, 0) == 0
    }

    var pid: pid_t? {
        guard let raw = try? String(contentsOf: directory.appendingPathComponent("daemon.pid"), encoding: .utf8),
              let pid = pid_t(raw.trimmingCharacters(in: .whitespacesAndNewlines)), Darwin.kill(pid, 0) == 0
        else { return nil }
        return pid
    }

    /// Every project telar knows about, running or not. The directory name is a hash of the repo
    /// path, so the readable name comes from the board, never from here.
    static func installed() -> [DaemonClient] {
        runtimes(in: FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent(".telar"))
    }

    /// The runtime directories under `~/.telar`, and nothing else that happens to be in there.
    ///
    /// Every subdirectory used to count as a repository, which was true while that folder held
    /// nothing but runtimes. It is telar's home now — `config.json` and `config.lock` live beside
    /// them — and a folder somebody else writes into is not a repository: one machine had a CI
    /// script keeping its logs and its database dumps in `~/.telar/ci-acme`, and the sidebar
    /// listed it as a project whose daemon was off, with a name and a row and a context menu.
    ///
    /// `state.json` is the mark, and it is there from the first instant: `LoadState` writes one
    /// when it finds none, before the daemon answers anything, so a repository that has only just
    /// come up is not hidden by this.
    static func runtimes(in root: URL) -> [DaemonClient] {
        let found = (try? FileManager.default.contentsOfDirectory(
            at: root, includingPropertiesForKeys: [.isDirectoryKey], options: [.skipsHiddenFiles])) ?? []
        return found
            .filter { (try? $0.resourceValues(forKeys: [.isDirectoryKey]).isDirectory) == true }
            .filter { FileManager.default.fileExists(
                atPath: $0.appendingPathComponent("state.json").path) }
            .sorted { $0.lastPathComponent < $1.lastPathComponent }
            .map { DaemonClient(directory: $0) }
    }
}

/// A connection two threads share: the one reading it, and whoever cancels the stream. Adopting is
/// what closes the race — a stream cancelled while the connect is still in flight would otherwise
/// hand the reader a socket nobody is left to close.
private final class HeldSocket: @unchecked Sendable {
    private let lock = NSLock()
    private var socket: UnixSocket?
    private var closed = false

    /// False when the stream is already over, and the connection has been closed here.
    func adopt(_ connection: UnixSocket) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        guard !closed else {
            connection.shutdownNow()
            return false
        }
        socket = connection
        return true
    }

    func close() {
        lock.lock()
        let connection = socket
        socket = nil
        closed = true
        lock.unlock()
        connection?.shutdownNow()
    }
}

enum DaemonError: Error, LocalizedError {
    case refused(String)
    case noData(command: String)

    var errorDescription: String? {
        switch self {
        case .refused(let message): message
        case .noData(let command):
            // Almost always a daemon older than the app: `snapshot` did not exist before 0.4.0.
            "The daemon answered \(command) without data. It may be older than this app — `telar restart` to pick up the new build."
        }
    }
}
