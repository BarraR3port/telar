import Foundation

/// The last board each daemon answered, kept on disk.
///
/// It exists for one screen: a daemon that is not running. Showing an empty window there would
/// throw away the more useful half of the answer — what was there when it stopped — and it is what
/// the specification asks for: the last known state, in grey, under a band that says it is old.
/// It is also what lets the app offer to start a daemon at all, since the repository's path only
/// ever arrives inside a board.
enum BoardCache {
    private static var directory: URL {
        let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
        return base.appendingPathComponent("telar", isDirectory: true)
    }

    private static func file(_ instance: String) -> URL {
        directory.appendingPathComponent("\(instance).json")
    }

    static func load(_ instance: String) -> Board? {
        guard let data = try? Data(contentsOf: file(instance)) else { return nil }
        return try? DaemonClient.decoder.decode(Board.self, from: data)
    }

    static func forget(_ instance: String) {
        try? FileManager.default.removeItem(at: file(instance))
    }

    /// Best effort on purpose: a board that fails to cache costs the next launch a greyed screen,
    /// which is not worth surfacing an error over.
    static func save(_ board: Board, instance: String) {
        guard let data = try? encoder.encode(board) else { return }
        try? FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        try? data.write(to: file(instance), options: .atomic)
    }

    private static let encoder: JSONEncoder = {
        let e = JSONEncoder()
        // Written back in the same shape the daemon sends, so the cache can be decoded by the very
        // same decoder — one format, not two. Built from the whole style and not field by field:
        // spelling out `.year().month().day().time(…)` drops the zone designator, and a date with no
        // zone is one `ISO8601FormatStyle` refuses to parse. Every cache written that way failed to
        // decode on the next launch, silently — which is the whole screen this file exists for: a
        // stopped daemon showed nothing at all instead of what was there when it stopped.
        e.dateEncodingStrategy = .custom { date, encoder in
            var c = encoder.singleValueContainer()
            try c.encode(date.formatted(Date.ISO8601FormatStyle(includingFractionalSeconds: true)))
        }
        return e
    }()
}
