import Foundation
import Testing

@testable import telar

/// Which folders under `~/.telar` are repositories, and which are only folders.
///
/// Every case here was on one machine at once: two live runtimes, one that had come up and never
/// worked, a CI script keeping its logs and database dumps in a folder of its own, and the store
/// the config moved into. The sidebar listed four repositories and the user had two.
@Suite("Only a runtime is a repository")
struct InstalledTests {
    private func home(_ build: (URL) throws -> Void) throws -> URL {
        let root = URL(fileURLWithPath: NSTemporaryDirectory())
            .appendingPathComponent("telar-runtimes-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        try build(root)
        return root
    }

    private func runtime(_ root: URL, _ name: String) throws {
        let dir = root.appendingPathComponent(name)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        try Data("{}".utf8).write(to: dir.appendingPathComponent("state.json"))
    }

    private func folder(_ root: URL, _ name: String, holding: [String]) throws {
        let dir = root.appendingPathComponent(name)
        for child in holding {
            try FileManager.default.createDirectory(
                at: dir.appendingPathComponent(child), withIntermediateDirectories: true)
        }
    }

    @Test("A folder with no state.json is not a repository")
    func onlyRuntimesCount() throws {
        let root = try home { root in
            try runtime(root, "acme-c07633ec")
            try runtime(root, "widgets-dc968a8c")
            try runtime(root, "telar-check-327b0a03")
            try folder(root, "ci-acme", holding: ["logs", "db-backups"])
        }
        defer { try? FileManager.default.removeItem(at: root) }

        let found = DaemonClient.runtimes(in: root).map(\.id)
        #expect(found == ["acme-c07633ec", "telar-check-327b0a03", "widgets-dc968a8c"])
    }

    /// A runtime that has only just come up has counters and nothing else — no log, no pid, no
    /// socket until the daemon binds one. It is still a repository, and reading liveness or history
    /// as the mark would have hidden it for as long as it took to do something.
    @Test("A runtime that has never worked still counts")
    func anEmptyRuntimeCounts() throws {
        let root = try home { try runtime($0, "fresh-00000000") }
        defer { try? FileManager.default.removeItem(at: root) }

        #expect(DaemonClient.runtimes(in: root).map(\.id) == ["fresh-00000000"])
    }

    /// The store and its lock sit beside the runtimes since the config moved into `~/.telar`. They
    /// are files, so the directory filter already held them out — this is here so that stays true.
    @Test("The config store beside them is not a repository")
    func theStoreIsNotARepository() throws {
        let root = try home { root in
            try runtime(root, "acme-c07633ec")
            try Data("{}".utf8).write(to: root.appendingPathComponent("config.json"))
            try Data().write(to: root.appendingPathComponent("config.lock"))
        }
        defer { try? FileManager.default.removeItem(at: root) }

        #expect(DaemonClient.runtimes(in: root).map(\.id) == ["acme-c07633ec"])
    }

    @Test("A home with nothing in it is not an error")
    func anEmptyHomeIsEmpty() throws {
        let root = try home { _ in }
        defer { try? FileManager.default.removeItem(at: root) }

        #expect(DaemonClient.runtimes(in: root).isEmpty)
    }
}
