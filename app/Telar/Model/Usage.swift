import Foundation
import Observation

/// The daemon's answer to `usage`, decoded exactly as `usage.go` writes it: what every agent on this
/// machine has spent, read from Claude Code's own transcripts.
///
/// The one thing this view exists to say is in `byPart`. What an agent writes is a seventh of the
/// bill; the rest is the conversation it re-reads on every tool call — so the lever is the length of
/// a session, not the length of its answers.
struct UsageReport: Decodable, Sendable, Equatable {
    var at: Date
    /// The project everything below is cut to, and nil for the whole machine. `byProject` is the one
    /// list a cut report does not filter: it is the catalogue the section picker is built from.
    var project: String?
    var since: Date
    var readAt: Date
    /// Still reading the transcripts for the first time: the totals are real but partial.
    var warming: Bool
    var files: Int

    var recent: [UsagePoint]
    var daily: [UsagePoint]

    var today: UsageTotals
    var window: UsageTotals
    var total: UsageTotals

    var byModel: [UsageSlice]
    var bySource: [UsageSlice]
    var byPart: [UsageSlice]
    /// Whose endpoint served it. One entry on a loop that has only ever talked to Anthropic, which
    /// is why the section is hidden below two — a lone 100% is not a reading anybody can use.
    ///
    /// Optional on purpose: a daemon keeps answering from the build it started with until
    /// `telar restart`, so an app newer than the loop it is watching would otherwise fail to decode
    /// every report it is sent.
    var byProvider: [UsageSlice]?
    var byProject: [UsageSlice]

    var live: [UsageSession]
    var prices: [UsagePrice]
    /// Models seen with no published price. Their tokens are counted and their cost is not, so the
    /// total under them is lower than the truth — the view says so rather than rounding it away.
    var unpriced: [String]

    enum CodingKeys: String, CodingKey {
        case at, project, since, warming, files, recent, daily, today, window, total, live, prices, unpriced
        case readAt = "read_at"
        case byModel = "by_model"
        case bySource = "by_source"
        case byPart = "by_part"
        case byProvider = "by_provider"
        case byProject = "by_project"
    }
}

struct UsageTotals: Decodable, Sendable, Equatable {
    var input: Int
    var cacheWrite: Int
    var cacheRead: Int
    var output: Int
    var messages: Int
    /// At list prices. Not a bill — a plan is not billed per token — but the one number that is
    /// comparable across models, which token counts are not.
    var cost: Double

    enum CodingKeys: String, CodingKey {
        case input, output, messages, cost
        case cacheWrite = "cache_write"
        case cacheRead = "cache_read"
    }

    static let zero = UsageTotals(input: 0, cacheWrite: 0, cacheRead: 0, output: 0, messages: 0, cost: 0)

    var tokens: Int { input + cacheWrite + cacheRead + output }

    /// How many tokens were re-read for each one written. The ratio nobody expects: three digits is
    /// normal, and it is what makes a long session expensive whatever it is doing.
    var reread: Double? {
        guard output > 0, cacheRead > 0 else { return nil }
        return Double(cacheRead) / Double(output)
    }
}

struct UsageSlice: Decodable, Sendable, Equatable, Identifiable {
    var name: String
    var totals: UsageTotals

    var id: String { name }

    init(from decoder: Decoder) throws {
        name = try decoder.container(keyedBy: NameKey.self).decode(String.self, forKey: .name)
        totals = try UsageTotals(from: decoder)
    }

    private enum NameKey: String, CodingKey { case name }
}

struct UsagePoint: Decodable, Sendable, Equatable, Identifiable {
    /// The START of the bucket, so it is drawn as a bar from there to the next one.
    var at: Date
    var totals: UsageTotals

    var id: Date { at }

    init(from decoder: Decoder) throws {
        at = try decoder.container(keyedBy: AtKey.self).decode(Date.self, forKey: .at)
        totals = try UsageTotals(from: decoder)
    }

    private enum AtKey: String, CodingKey { case at }
}

/// One transcript that has moved in the last ten minutes. `context` is the size of the conversation
/// the next tool call will be charged for, and it is the number that predicts the next hour.
struct UsageSession: Decodable, Sendable, Equatable, Identifiable {
    var id: String
    /// The directory it works in, which is the worktree; `project` is the repository that worktree
    /// belongs to, and the two differ for every agent the loop launches.
    var label: String
    var project: String
    var branch: String?
    var source: String
    var model: String
    var subagent: Bool
    var context: Int
    var since: Date
    var last: Date
    var totals: UsageTotals

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        label = try c.decode(String.self, forKey: .label)
        project = try c.decodeIfPresent(String.self, forKey: .project) ?? label
        branch = try c.decodeIfPresent(String.self, forKey: .branch)
        source = try c.decode(String.self, forKey: .source)
        model = try c.decode(String.self, forKey: .model)
        subagent = try c.decode(Bool.self, forKey: .subagent)
        context = try c.decode(Int.self, forKey: .context)
        since = try c.decode(Date.self, forKey: .since)
        last = try c.decode(Date.self, forKey: .last)
        totals = try UsageTotals(from: decoder)
    }

    private enum CodingKeys: String, CodingKey {
        case id, label, project, branch, source, model, subagent, context, since, last
    }
}

struct UsagePrice: Decodable, Sendable, Equatable, Identifiable {
    var model: String
    var input: Double
    var output: Double

    var id: String { model }
}

/// The three kinds of session on one machine. The loop's own agents, your hands in this repository,
/// and everything else you had open today — which is usually most of it, and is exactly the
/// comparison somebody opening this screen came for.
enum UsageSource: String, CaseIterable {
    case loop, here, elsewhere

    var title: String {
        switch self {
        case .loop: "The loop"
        case .here: "You, here"
        case .elsewhere: "Everything else"
        }
    }

    var explanation: String {
        switch self {
        case .loop: "agents telar launched in this repository's worktrees"
        case .here: "your own sessions in this repository"
        case .elsewhere: "other repositories and other windows on this machine"
        }
    }
}

/// Keeps the report current for as long as somebody is looking at it. It is a poll and not the push
/// stream on purpose: the board is pushed on every event, several times a second while a fan-out
/// works, and this carries two timelines and a row per live session. Nobody watches it with the
/// window closed.
@MainActor
@Observable
final class UsageModel {
    private(set) var report: UsageReport?
    private(set) var failure: String?
    /// The section being shown, and "" for the whole machine. Held here rather than in the view so
    /// that the poll and the picker cannot disagree about which report is on screen.
    private(set) var project = ""
    private var poll: Task<Void, Never>?
    private let client: DaemonClient

    /// Five seconds: the finest bucket is five minutes, and a screen that redraws faster than the
    /// data it draws is an animation, not a reading.
    private let every: Duration = .seconds(5)

    init(client: DaemonClient) {
        self.client = client
    }

    func start() {
        guard poll == nil else { return }
        poll = Task { [weak self] in
            while !Task.isCancelled {
                await self?.read()
                try? await Task.sleep(for: self?.every ?? .seconds(5))
            }
        }
    }

    func stop() {
        poll?.cancel()
        poll = nil
    }

    /// Sections the report, and asks for the new one at once rather than at the next tick: five
    /// seconds of the previous project's figures under the new project's name is a screen that lies.
    func show(project: String) {
        guard project != self.project else { return }
        self.project = project
        poll?.cancel()
        poll = Task { [weak self] in
            while !Task.isCancelled {
                await self?.read()
                try? await Task.sleep(for: self?.every ?? .seconds(5))
            }
        }
    }

    private func read() async {
        let asked = project
        do {
            let fresh = try await client.usage(project: asked)
            // The answer to a question nobody is asking any more: the picker moved while this was
            // in flight, and the reply that is about to land describes the project it left.
            guard asked == project else { return }
            report = fresh
            failure = nil
        } catch is CancellationError {
            return
        } catch {
            // The last report stays on screen: knowing what it was is half the answer, and the
            // first read of a cold daemon takes seconds while it walks the transcripts.
            failure = error.localizedDescription
        }
    }
}
