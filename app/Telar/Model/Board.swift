import Foundation

/// The daemon's answer to `snapshot`, decoded exactly as `view.go` writes it. Every field here
/// exists on the Go side; nothing is derived. If the app needs something that is not in this file,
/// the fix is a field in `view.go`, never a second way into the engine.
struct Board: Codable, Sendable, Equatable {
    var version: String
    var at: Date
    var repo: String
    var base: String
    var root: String
    /// The rules the loop is running by, whole. Optional because a daemon older than 0.11.0 answers
    /// without it, as does every board already in the cache — read it through `settings`.
    var config: Configuration?
    /// True when the stored config is NOT what this daemon is running on. It used to mean "restart
    /// to pick it up"; the daemon reloads on its own now, so the only way to get one is a file it
    /// could not parse — and then the loop carries on with the last config that worked.
    var staleConfig: Bool
    /// Why it could not be adopted, naming the line. Absent whenever `staleConfig` is false.
    var configError: String?
    var maxParallel: Int
    var maxInFlight: Int
    /// A human stopped the dispatcher. The daemon is up and everything else on this board is true —
    /// the queue is real, the PRs are real — and none of it is being launched. Optional because a
    /// daemon older than 0.17.0 answers without it, as does every board already in the cache: read
    /// it through `isPaused`.
    var paused: Bool?
    /// When the pause started. An hour is a coffee; six hours is a loop somebody forgot they
    /// stopped, and only the instant tells them apart.
    var pausedAt: Date?

    var verdictPrefix: String
    /// The verdict that approves. Optional because a daemon older than 0.12.0 answers without it, as
    /// does every cached board. Read it through `approvedVerdict`.
    var approved: String?
    var readyLabel: String
    /// Optional because a daemon older than 0.10.0 answers without it, as does every cached board.
    /// Read it through `request`.
    var requestLabel: String?

    var runs: [Run]
    var foreign: [ForeignBranch]

    var world: World
    var attempts: Counters
    var rounds: Counters
    var cadences: [Cadence]

    var sessions: [Session]
    var scAnswering: Bool

    /// Optional because they are not: a daemon older than 0.5.0 answers without them, and so does
    /// every board already sitting in the cache. Read them through `launchable` and `past`.
    var roles: [RoleView]?
    var history: [Run]?

    enum CodingKeys: String, CodingKey {
        case version, at, repo, base, root
        case config
        case staleConfig = "stale_config"
        case configError = "config_error"
        case maxParallel = "max_parallel"
        case maxInFlight = "max_in_flight"
        case paused
        case pausedAt = "paused_at"
        case verdictPrefix = "verdict_prefix"
        case approved
        case readyLabel = "ready_label"
        case requestLabel = "request_label"
        case runs, foreign, world, attempts, rounds, cadences, sessions
        case scAnswering = "sc_answering"
        case roles, history
    }

    /// The roles worth offering as a plain "run this now": the ones that need nothing from the
    /// caller. Everything else hangs off a PR or an issue and is offered from that row instead.
    var launchable: [RoleView] { (roles ?? []).filter { $0.wants.isEmpty } }

    func role(_ name: String) -> RoleView? { (roles ?? []).first { $0.name == name } }

    /// The recorded runs, newest first. Capped at a hundred by the engine.
    var past: [Run] { history ?? [] }

    /// The config as something to show and edit, or nil when this daemon does not report one.
    /// Answered rather than assumed: a window built on defaults would offer to save a config the
    /// repository never had.
    var settings: Configuration? {
        guard let config, config.isAnswered else { return nil }
        return config
    }

    /// The dispatcher is stopped. A daemon too old to report it is one that cannot be paused either,
    /// so "no answer" is "running" and not "unknown".
    var isPaused: Bool { paused == true }

    /// The label a human puts on an issue to jump the queue. Configurable, so it is
    /// asked for rather than assumed — the queue's whole claim is that it shows the dispatcher's
    /// real order, and a hardcoded word makes that claim false on any repo that renamed it.
    var request: String { (requestLabel?.isEmpty == false ? requestLabel : nil) ?? "request" }

    /// The engine upper-cases this word when it parses the config, so comparing against a verdict
    /// has to upper-case too — the prefix around it is left as written.
    var approvedVerdict: String {
        ((approved?.isEmpty == false ? approved : nil) ?? "APPROVED").uppercased()
    }
}

/// A role as an operator sees it: what it spends, when it comes due on its own, and what launching
/// it by hand needs. The list comes from the daemon so that editing the config changes the menu.
struct RoleView: Codable, Sendable, Equatable, Identifiable {
    var name: String
    var model: String
    var effort: String
    var cadence: String
    var scales: String
    /// Nothing ever puts it in the queue, which is exactly what makes it worth a menu item.
    var manual: Bool
    /// It merges to the base branch. Launching it deserves a harder question than "are you sure".
    var merges: Bool
    var wants: [String]

    var id: String { name }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.decode(String.self, forKey: .name)
        model = try c.decodeIfPresent(String.self, forKey: .model) ?? ""
        effort = try c.decodeIfPresent(String.self, forKey: .effort) ?? ""
        cadence = try c.decodeIfPresent(String.self, forKey: .cadence) ?? ""
        scales = try c.decodeIfPresent(String.self, forKey: .scales) ?? ""
        manual = try c.decodeIfPresent(Bool.self, forKey: .manual) ?? false
        merges = try c.decodeIfPresent(Bool.self, forKey: .merges) ?? false
        wants = try c.decodeIfPresent([String].self, forKey: .wants) ?? []
    }

    /// What the role costs, in the two words the config uses. Empty when it scales with the issue
    /// instead of carrying a model of its own.
    var spend: String {
        [model, effort].filter { !$0.isEmpty }.joined(separator: " · ")
    }
}

struct Run: Codable, Sendable, Equatable, Identifiable {
    var id: String
    var role: String
    var branch: String
    var worktree: String
    var vars: [String: String]?
    var phase: String
    var event: String
    var error: String?
    var started: Date
    /// Go cannot omit a zero `time.Time`, so a live run arrives carrying year 1. `isLive` is the
    /// only correct way to ask; comparing dates against `Date()` is not.
    var ended: Date?

    /// What this run's own agent was launched with, after the complexity scaling. Empty for `merge`
    /// and `ci`, which are not agents, and for every board cached before 0.14.0.
    var model: String
    var effort: String
    /// Every subagent the run's agent spawned, in the order they appeared. Empty is the ordinary
    /// case: most turns fan out onto nothing.
    var subagents: [Subagent]

    enum CodingKeys: String, CodingKey {
        case id, role, branch, worktree, vars, phase, event, error, started, ended
        case model, effort, subagents
    }

    /// Go's `omitempty` does not omit a zero `time.Time`, so a live run always arrives with
    /// `"ended":"0001-01-01T00:00:00Z"`. Decoded straight, that is a date in year 1 and every age
    /// in the app becomes two thousand years. The zero is turned into absence here, once, so no
    /// view ever has to know.
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        role = try c.decode(String.self, forKey: .role)
        branch = try c.decodeIfPresent(String.self, forKey: .branch) ?? ""
        worktree = try c.decodeIfPresent(String.self, forKey: .worktree) ?? ""
        vars = try c.decodeIfPresent([String: String].self, forKey: .vars)
        phase = try c.decodeIfPresent(String.self, forKey: .phase) ?? ""
        event = try c.decodeIfPresent(String.self, forKey: .event) ?? ""
        error = try c.decodeIfPresent(String.self, forKey: .error)
        started = try c.decode(Date.self, forKey: .started)
        let finished = try c.decodeIfPresent(Date.self, forKey: .ended)
        ended = (finished.map { $0 > Self.goZeroDate } ?? false) ? finished : nil
        model = try c.decodeIfPresent(String.self, forKey: .model) ?? ""
        effort = try c.decodeIfPresent(String.self, forKey: .effort) ?? ""
        subagents = try c.decodeIfPresent([Subagent].self, forKey: .subagents) ?? []
    }

    /// Anything at or before this is Go's zero time, not a real timestamp.
    static let goZeroDate = Date(timeIntervalSince1970: -62_135_596_800 + 1)

    /// The identity a `ForEach` needs, which is NOT `id`. The engine's run ids are deliberately
    /// repeatable — `pm` every day, `cto-209` on every review of that PR, `issue-184` on every
    /// retry — because an id names a log file and is what `telar kill` and `telar in` are read by.
    /// Across a real history that means heavy duplication: measured on one repo, 42 recorded runs
    /// carried 21 distinct ids, with `issue-184` appearing eight times.
    ///
    /// SwiftUI does not warn about a duplicated identity in a lazy stack. It drops rows, leaves
    /// gaps where they were, and reorders them as you scroll — which is exactly what the history
    /// did. `started` is what separates two runs of the same job: the daemon cannot start the same
    /// id twice in the same instant, because the second is refused while the first is live.
    var key: String { "\(id)@\(started.timeIntervalSinceReferenceDate)" }

    var isLive: Bool { ended == nil }

    func age(at now: Date) -> TimeInterval { (ended ?? now).timeIntervalSince(started) }

    /// The issue this run belongs to, read off its branch. The engine puts it in `vars`, but a run
    /// restored from history may predate that, and the branch has carried it since the beginning.
    var issueNumber: Int? {
        if let raw = vars?["ISSUE"], let n = Int(raw) { return n }
        return Self.issueNumber(inBranch: branch)
    }

    static func issueNumber(inBranch branch: String) -> Int? {
        guard branch.hasPrefix("claude/issue-") else { return nil }
        return Int(branch.dropFirst("claude/issue-".count))
    }

    var prNumber: Int? { vars?["PR"].flatMap(Int.init) }
    var complexity: String? { vars?["COMPLEXITY"] }

    /// What the run cost, in the two words the config uses. Empty for the jobs that are not agents,
    /// and for runs recorded before the engine kept it — which is why every caller has to be able to
    /// say nothing at all rather than print a dash.
    var spend: String { [model, effort].filter { !$0.isEmpty }.joined(separator: " · ") }

    /// How wide the turn went, for the rows that have one line and no room for a list. What is
    /// still going is what it says while anything is: four models burning behind a single `working`
    /// row is the fact, and "4 subagents" was as true an hour after they all finished.
    var fanOut: String {
        guard !subagents.isEmpty else { return "" }
        let running = subagents.filter { $0.state != .done }.count
        if running > 0 { return "\(running) subagent\(running == 1 ? "" : "s") working" }
        return "\(subagents.count) subagent\(subagents.count == 1 ? "" : "s")"
    }
}

/// One agent a run's own agent spawned. The engine assembles it from three hooks that share no id,
/// so a record is filled in as it goes: the tool call names the type, `SubagentStart` gives it an
/// id, and `SubagentStop` is the only one that knows which model actually answered.
struct Subagent: Codable, Sendable, Equatable {
    /// Claude Code's `agent_id`, empty while only the tool call has been seen.
    var id: String
    var type: String
    var task: String
    var model: String
    /// Always the run's: the Agent tool takes no effort of its own.
    var effort: String
    /// Nobody picked that model — the subagent got the run's. It is shown rather than smoothed over:
    /// a board that claims a choice nobody made is worse than one that says "inherited".
    var inherited: Bool
    var started: Date
    /// Absent while it runs, and that absence is the signal. `state` is the only correct way to ask;
    /// comparing a date against `Date()` is not.
    var ended: Date?

    /// What it is doing right now, in the words of its own last tool call — `Read export.go`,
    /// `Bash go test ./…` — read by the engine out of the subagent's transcript. Nothing else says
    /// it: between the start and the stop of a subagent, Claude Code fires no hook at all.
    var activity: String
    /// How many answers it has given, how many tools it has spent, and what it has cost in output
    /// tokens. Zero is "not known yet", which is also what a board from an older engine says.
    var turns: Int
    var tools: Int
    var tokens: Int
    /// Its answer to the orchestrator, once it has one. This is the line that says whether the
    /// fan-out was worth what it cost.
    var result: String

    enum CodingKeys: String, CodingKey {
        case id, type, task, model, effort, inherited, started, ended
        case activity, turns, tools, tokens, result
    }

    /// Everything but the type can be missing while the record is still being assembled, and a whole
    /// list of them can be missing from a board cached before 0.14.0.
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
        type = try c.decodeIfPresent(String.self, forKey: .type) ?? ""
        task = try c.decodeIfPresent(String.self, forKey: .task) ?? ""
        model = try c.decodeIfPresent(String.self, forKey: .model) ?? ""
        effort = try c.decodeIfPresent(String.self, forKey: .effort) ?? ""
        inherited = try c.decodeIfPresent(Bool.self, forKey: .inherited) ?? false
        started = try c.decodeIfPresent(Date.self, forKey: .started) ?? .distantPast
        ended = try c.decodeIfPresent(Date.self, forKey: .ended)
        activity = try c.decodeIfPresent(String.self, forKey: .activity) ?? ""
        turns = try c.decodeIfPresent(Int.self, forKey: .turns) ?? 0
        tools = try c.decodeIfPresent(Int.self, forKey: .tools) ?? 0
        tokens = try c.decodeIfPresent(Int.self, forKey: .tokens) ?? 0
        result = try c.decodeIfPresent(String.self, forKey: .result) ?? ""
    }

    /// The same three states the engine reads off the same two facts, in `Subagent.State()`. Derived
    /// rather than carried so the two cannot drift.
    enum State: Sendable {
        case queued, running, done
    }

    var state: State {
        if id.isEmpty { return .queued }
        return ended == nil ? .running : .done
    }

    var spend: String { [model, effort].filter { !$0.isEmpty }.joined(separator: " · ") }

    /// The subagent's own words: its answer once it has one, what it is doing until then, and —for
    /// one that has not started, or an engine too old to follow it— what it was asked for. A row
    /// that says nothing about four identical `revisor`s is a row that cannot be read.
    var saying: String {
        if !result.isEmpty { return result }
        if !activity.isEmpty { return activity }
        return task
    }

    /// What it has spent so far. Output tokens only: they are the ones billed at the rate anybody
    /// notices, and a fan-out multiplies them.
    var work: String {
        var parts: [String] = []
        if tools > 0 { parts.append("\(tools) tool\(tools == 1 ? "" : "s")") }
        if tokens > 0 { parts.append("\(Subagent.compact(tokens)) out") }
        return parts.joined(separator: " · ")
    }

    static func compact(_ n: Int) -> String {
        if n >= 1_000_000 { return String(format: "%.1fM", Double(n) / 1_000_000) }
        if n >= 1_000 { return String(format: "%.1fk", Double(n) / 1_000) }
        return "\(n)"
    }

    /// How long it took, or how long it has been going. Nothing for one that has not started: its
    /// `started` is when the tool call was seen, and calling that elapsed work would be a lie.
    ///
    /// `started` is a plain `time.Time` on the Go side, so an unset one arrives as year 1 rather
    /// than as absence — the same trap `Run.ended` documents, and here it would read as a subagent
    /// that has been running for two thousand years.
    func age(at now: Date) -> TimeInterval? {
        guard state != .queued, started > Run.goZeroDate else { return nil }
        return (ended ?? now).timeIntervalSince(started)
    }
}

/// A branch with an agent this daemon did not launch — normally because it was restarted while the
/// run was working. telar knows neither what it was asked to do nor for how long.
struct ForeignBranch: Codable, Sendable, Equatable, Identifiable {
    var branch: String
    var status: String

    /// The PR the host app reports on that branch and its state: open | merged | closed. Optional
    /// because a daemon older than 0.6.1 answers without them, as does every cached board.
    var pr: Int?
    var prState: String?

    /// True once that PR is merged or closed. The host app reports an agent as `working`
    /// indefinitely when a turn ends without it noticing, and a branch stuck that way used to spend
    /// a slot and block its own cleanup — this row is on the board to say so, and nothing else.
    var done: Bool?

    var isDone: Bool { done ?? false }

    var id: String { branch }

    enum CodingKeys: String, CodingKey {
        case branch, status, pr, done
        case prState = "pr_state"
    }
}

struct World: Codable, Sendable, Equatable {
    /// Absent until GitHub has been read once. That is the difference between "there are no PRs"
    /// and "nobody could ask", and the design never paints them the same.
    var readAt: Date?
    var error: String?
    var prs: [PullRequest]
    /// The queue: the open issues carrying the ready label, in no particular order.
    var issues: [QueuedIssue]
    /// The open issues that carry no ready label, each with the reason it is being held out of the
    /// queue. Without it an empty queue and an empty repository look the same on screen, which is
    /// exactly the case that went wrong: thirteen issues open on GitHub, a board with nothing on it,
    /// and no way to tell that telar was waiting for a human rather than out of work.
    var backlog: [BacklogIssue]
    var inFlight: Int

    enum CodingKeys: String, CodingKey {
        case readAt = "read_at"
        case error, prs, issues, backlog
        case inFlight = "in_flight"
    }

    /// Decoded field by field so that a board written before any of this — every one already in the
    /// cache, and every answer from an older daemon — still decodes. A cache that stops decoding is
    /// a window that comes up blank on launch, which is a worse failure than a missing list.
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        readAt = try c.decodeIfPresent(Date.self, forKey: .readAt)
        error = try c.decodeIfPresent(String.self, forKey: .error)
        prs = try c.decodeIfPresent([PullRequest].self, forKey: .prs) ?? []
        issues = try c.decodeIfPresent([QueuedIssue].self, forKey: .issues) ?? []
        backlog = try c.decodeIfPresent([BacklogIssue].self, forKey: .backlog) ?? []
        inFlight = try c.decodeIfPresent(Int.self, forKey: .inFlight) ?? 0
    }

    var everRead: Bool { readAt != nil }
    var isStale: Bool { readAt != nil && error != nil }
}

struct PullRequest: Codable, Sendable, Equatable, Identifiable {
    var number: Int
    var title: String
    var branch: String
    var draft: Bool
    var mergeable: String
    var ci: CIState
    var verdict: String?
    /// Commits landed after the verdict, so it no longer describes the code.
    var addressed: Bool
    /// telar reviews this branch and never merges it — release-please's, whose merge is how a human
    /// tags a release. Optional because a board cached before 0.17.0 carries no such field, and
    /// absent reads as false: the merge being telar's was the only case the app knew about.
    var protected: Bool?

    var id: Int { number }
    var conflicting: Bool { mergeable == "CONFLICTING" }
}

enum CIState: String, Codable, Sendable {
    case green, red, running, missing

    /// An unknown value from a newer daemon reads as "nobody reported", which is the honest
    /// fallback: it paints a dotted circle rather than inventing a pass or a failure.
    init(from decoder: Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self = CIState(rawValue: raw) ?? .missing
    }
}

struct QueuedIssue: Codable, Sendable, Equatable, Identifiable {
    var number: Int
    var title: String
    /// The complexity label, when somebody estimated it. Absent is not an error — it is the one
    /// thing on the board a human fixes in ten seconds.
    var size: String?
    var labels: [String]

    var id: Int { number }

    var priority: String? { labels.first { $0 == "P0" || $0 == "P1" || $0 == "P2" } }
    func isRequested(_ requestLabel: String) -> Bool { labels.contains(requestLabel) }
}

/// An open issue the dispatcher will not touch, and the reason it will not. It is the answer to the
/// only question an empty board raises — "is there really nothing to do?" — so the reason travels
/// with it rather than being guessed from the labels here.
struct BacklogIssue: Codable, Sendable, Equatable, Identifiable {
    var number: Int
    var title: String
    /// The complexity label, when somebody estimated it. Nothing outside the queue has to have one.
    var size: String?
    var labels: [String]
    var hold: Hold

    var id: Int { number }

    var priority: String? { labels.first { $0 == "P0" || $0 == "P1" || $0 == "P2" } }

    enum CodingKeys: String, CodingKey {
        case number, title, size, labels, hold
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        number = try c.decode(Int.self, forKey: .number)
        title = try c.decodeIfPresent(String.self, forKey: .title) ?? ""
        size = try c.decodeIfPresent(String.self, forKey: .size)
        labels = try c.decodeIfPresent([String].self, forKey: .labels) ?? []
        hold = try c.decodeIfPresent(Hold.self, forKey: .hold) ?? .untriaged
    }

    /// Why the issue is not in the queue. A newer daemon may hold work for a reason this build has
    /// never heard of, and the app has to survive that twice over: the board must still decode, and
    /// the issue must still appear — grouped under the engine's own word, quoted, the same way an
    /// unknown `attention` value is. Dropping it would hide open work behind an app update.
    enum Hold: Codable, Sendable, Equatable, Hashable {
        case blocked
        case needsSpec
        case proposal
        case untriaged
        case other(String)

        init(from decoder: Decoder) throws {
            self = Hold(slug: try decoder.singleValueContainer().decode(String.self))
        }

        init(slug: String) {
            switch slug {
            case "blocked": self = .blocked
            case "needs-spec": self = .needsSpec
            case "proposal": self = .proposal
            case "untriaged": self = .untriaged
            default: self = .other(slug)
            }
        }

        func encode(to encoder: Encoder) throws {
            var c = encoder.singleValueContainer()
            try c.encode(slug)
        }

        var slug: String {
            switch self {
            case .blocked: "blocked"
            case .needsSpec: "needs-spec"
            case .proposal: "proposal"
            case .untriaged: "untriaged"
            case .other(let raw): raw
            }
        }

        /// The order the reasons are read in: what only a human can move first, what an agent will
        /// get to on its own last. The same order in the board's message and in the queue's
        /// breakdown, so the counts line up with the groups under it.
        var rank: Int {
            switch self {
            case .blocked: 0
            case .proposal: 1
            case .needsSpec: 2
            case .untriaged: 3
            case .other: 4
            }
        }
    }
}

/// One issue read whole, asked for by number when a row is opened. It is not part of the board:
/// the board carries every open issue there is, and a body is kilobytes of prose per issue.
struct IssueDetail: Codable, Sendable, Equatable, Identifiable {
    var number: Int
    var title: String
    var body: String
    var labels: [String]
    var size: String?
    /// Why the loop is leaving it alone, and nil for an issue the queue holds.
    var hold: BacklogIssue.Hold?
    var state: String
    var url: String
    var author: String?
    var createdAt: Date?
    var updatedAt: Date?
    var comments: Int

    var id: Int { number }

    var priority: String? { labels.first { $0 == "P0" || $0 == "P1" || $0 == "P2" } }

    enum CodingKeys: String, CodingKey {
        case number, title, body, labels, size, hold, state, url, author, comments
        case createdAt = "created_at"
        case updatedAt = "updated_at"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        number = try c.decode(Int.self, forKey: .number)
        title = try c.decodeIfPresent(String.self, forKey: .title) ?? ""
        body = try c.decodeIfPresent(String.self, forKey: .body) ?? ""
        labels = try c.decodeIfPresent([String].self, forKey: .labels) ?? []
        size = try c.decodeIfPresent(String.self, forKey: .size)
        hold = try c.decodeIfPresent(BacklogIssue.Hold.self, forKey: .hold)
        state = try c.decodeIfPresent(String.self, forKey: .state) ?? ""
        url = try c.decodeIfPresent(String.self, forKey: .url) ?? ""
        author = try c.decodeIfPresent(String.self, forKey: .author)
        createdAt = try c.decodeIfPresent(Date.self, forKey: .createdAt)
        updatedAt = try c.decodeIfPresent(Date.self, forKey: .updatedAt)
        comments = try c.decodeIfPresent(Int.self, forKey: .comments) ?? 0
    }
}

/// A count means nothing without its limit: 3 is healthy under a limit of 5 and terminal under 3.
struct Counters: Codable, Sendable, Equatable {
    var limit: Int
    var spent: [Counter]

    func forBranch(_ branch: String) -> Counter? { spent.first { $0.branch == branch } }
}

struct Counter: Codable, Sendable, Equatable, Identifiable {
    var branch: String
    var count: Int
    /// telar has stopped working on this branch and told nobody. Days can pass.
    var exhausted: Bool

    var id: String { branch }
}

struct Cadence: Codable, Sendable, Equatable, Identifiable {
    var role: String
    var every: String
    var last: String?
    var overdue: Bool

    var id: String { role }
}

/// One worktree as the host app sees it. `attention` is why it is on the board at all.
struct Session: Codable, Sendable, Equatable, Identifiable {
    var branch: String
    var agentStatus: String
    /// Any non-empty value means the agent stopped to ask a human something. The set of values is
    /// not ours and not closed: an unknown one is still attention, and the word is quoted verbatim.
    var attention: String?
    var additions: Int
    var deletions: Int
    var tabs: [Tab]

    enum CodingKeys: String, CodingKey {
        case branch
        case agentStatus = "agent_status"
        case attention, additions, deletions, tabs
    }

    var id: String { branch }
    var needsYou: Bool { !(attention ?? "").isEmpty }
}

struct Tab: Codable, Sendable, Equatable {
    var title: String
    var state: String
}

/// One run inspected: everything `Run` carries, plus the log and what the host app says about it.
struct RunDetail: Codable, Sendable, Equatable {
    var run: Run
    var at: Date
    var live: Bool
    var agent: String?
    var logPath: String
    var log: [String]
    var logMissing: Bool

    enum CodingKeys: String, CodingKey {
        case at, live, agent
        case logPath = "log_path"
        case log
        case logMissing = "log_missing"
    }

    /// The run is inlined into the same object on the Go side, not nested under a key.
    init(from decoder: Decoder) throws {
        run = try Run(from: decoder)
        let c = try decoder.container(keyedBy: CodingKeys.self)
        at = try c.decode(Date.self, forKey: .at)
        live = try c.decode(Bool.self, forKey: .live)
        agent = try c.decodeIfPresent(String.self, forKey: .agent)
        logPath = try c.decode(String.self, forKey: .logPath)
        log = try c.decodeIfPresent([String].self, forKey: .log) ?? []
        logMissing = try c.decodeIfPresent(Bool.self, forKey: .logMissing) ?? false
    }

    func encode(to encoder: Encoder) throws {
        try run.encode(to: encoder)
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(at, forKey: .at)
        try c.encode(live, forKey: .live)
        try c.encodeIfPresent(agent, forKey: .agent)
        try c.encode(logPath, forKey: .logPath)
        try c.encode(log, forKey: .log)
        try c.encode(logMissing, forKey: .logMissing)
    }
}
