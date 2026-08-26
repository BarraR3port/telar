import Foundation

/// Starting a daemon is the one thing the app cannot ask the daemon to do. It shells out to the
/// same `telar` binary the user already has, in the repository's own root — which is why the board
/// carries `root` at all.
///
/// If the binary cannot be found the app says so and shows the command instead of failing silently:
/// whoever runs a daemon per repository can paste a line into a terminal.
enum TelarCLI {
    /// launchd and a GUI app both start with a minimal PATH that has none of these in it, so the
    /// usual install locations are searched by hand rather than trusted to `which`.
    static var path: String? {
        let home = FileManager.default.homeDirectoryForCurrentUser.path
        let candidates = [
            "\(home)/.local/bin/telar",
            "/opt/homebrew/bin/telar",
            "/usr/local/bin/telar",
            "\(home)/go/bin/telar",
        ]
        return candidates.first { FileManager.default.isExecutableFile(atPath: $0) }
    }

    static func command(_ verb: String) -> String { "telar \(verb)" }

    /// Returns false when there is no binary to run, so the caller can offer the command instead.
    @discardableResult
    static func run(_ arguments: [String], in root: String) -> Bool {
        guard let path, !root.isEmpty else { return false }
        let process = Process()
        process.executableURL = URL(fileURLWithPath: path)
        process.arguments = arguments
        process.currentDirectoryURL = URL(fileURLWithPath: root)
        // `telar up` detaches its own daemon and returns; nothing here waits for it, and the
        // reconnect loop notices the socket coming up on its own.
        try? process.run()
        return true
    }
}
