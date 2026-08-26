import Foundation

/// This repository's block of ~/.telar/config.json as the daemon answers it, decoded exactly as
/// `view.go` writes it — and encoded back the same way, because this is the one thing in the app
/// that travels in both directions.
///
/// It arrives RESOLVED: the machine's `defaults` are already folded in, so a value here is what the
/// loop runs by and not necessarily what this repo's block says. Saving it back is safe anyway —
/// the engine stores only what differs from what is inherited.
///
/// It is the whole file and not a summary. A settings window that could show half the config and
/// edit a third of it would send you to a terminal for the rest, and then there are two places to
/// change one number, which is the problem it exists to remove.
struct Configuration: Codable, Sendable, Equatable {
    var repo: String
    var base: String
    /// A duration as it is written in the file: "30s", "1m30s". Kept as text on purpose — it is the
    /// number a human types, and turning it into seconds here would mean turning it back to save.
    var interval: String
    var maxParallel: Int
    var maxInFlight: Int
    var ui: String
    var countMain: Bool

    var ciAttempts: Int
    var reviewRounds: Int

    var ciCmd: String
    var ciContext: String
    var ciExclusive: Bool

    var readyLabel: String
    var requestLabel: String

    var verdictPrefix: String
    var approved: String

    var roles: [RoleSetting]
    /// Somewhere other than Anthropic that answers the same API. Empty on most loops, and the whole
    /// point of the switch in the settings window when it is not.
    var providers: [ProviderSetting]
    /// The complexity scale, cheapest first. The level IS the position, so reordering this is a
    /// change to what the levels mean and not a change to how they are listed.
    var levels: [ComplexityLevel]

    /// Why this repository is run the way it is. It carries what the comments of the old
    /// telar.toml carried, which was most of what that file was worth reading for.
    ///
    /// A note the window sends back empty is left ALONE by the daemon, never deleted: a client
    /// that has never heard of a note must not be able to erase one. Emptying it deliberately is
    /// done where it is written.
    var note: String

    enum CodingKeys: String, CodingKey {
        case note
        case repo, base, interval
        case maxParallel = "max_parallel"
        case maxInFlight = "max_in_flight"
        case ui
        case countMain = "count_main"
        case ciAttempts = "ci_attempts"
        case reviewRounds = "review_rounds"
        case ciCmd = "ci_cmd"
        case ciContext = "ci_context"
        case ciExclusive = "ci_exclusive"
        case readyLabel = "ready_label"
        case requestLabel = "request_label"
        case verdictPrefix = "verdict_prefix"
        case approved
        case roles, levels, providers
    }

    init(repo: String, base: String, interval: String, maxParallel: Int, maxInFlight: Int,
         ui: String, countMain: Bool, ciAttempts: Int, reviewRounds: Int,
         ciCmd: String, ciContext: String, ciExclusive: Bool,
         readyLabel: String, requestLabel: String, verdictPrefix: String, approved: String,
         roles: [RoleSetting], levels: [ComplexityLevel],
         providers: [ProviderSetting] = [], note: String = "") {
        self.note = note
        self.repo = repo
        self.base = base
        self.interval = interval
        self.maxParallel = maxParallel
        self.maxInFlight = maxInFlight
        self.ui = ui
        self.countMain = countMain
        self.ciAttempts = ciAttempts
        self.reviewRounds = reviewRounds
        self.ciCmd = ciCmd
        self.ciContext = ciContext
        self.ciExclusive = ciExclusive
        self.readyLabel = readyLabel
        self.requestLabel = requestLabel
        self.verdictPrefix = verdictPrefix
        self.approved = approved
        self.roles = roles
        self.levels = levels
        self.providers = providers
    }

    /// Every field is optional on the wire: a daemon older than 0.11.0 answers a board with no
    /// config at all, and one field this app predates must not cost the whole window.
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        note = try c.decodeIfPresent(String.self, forKey: .note) ?? ""
        repo = try c.decodeIfPresent(String.self, forKey: .repo) ?? ""
        base = try c.decodeIfPresent(String.self, forKey: .base) ?? "main"
        interval = try c.decodeIfPresent(String.self, forKey: .interval) ?? "30s"
        maxParallel = try c.decodeIfPresent(Int.self, forKey: .maxParallel) ?? 1
        maxInFlight = try c.decodeIfPresent(Int.self, forKey: .maxInFlight) ?? 1
        ui = try c.decodeIfPresent(String.self, forKey: .ui) ?? "sc"
        countMain = try c.decodeIfPresent(Bool.self, forKey: .countMain) ?? false
        ciAttempts = try c.decodeIfPresent(Int.self, forKey: .ciAttempts) ?? 3
        reviewRounds = try c.decodeIfPresent(Int.self, forKey: .reviewRounds) ?? 3
        ciCmd = try c.decodeIfPresent(String.self, forKey: .ciCmd) ?? ""
        ciContext = try c.decodeIfPresent(String.self, forKey: .ciContext) ?? ""
        ciExclusive = try c.decodeIfPresent(Bool.self, forKey: .ciExclusive) ?? true
        readyLabel = try c.decodeIfPresent(String.self, forKey: .readyLabel) ?? "ready"
        requestLabel = try c.decodeIfPresent(String.self, forKey: .requestLabel) ?? "request"
        verdictPrefix = try c.decodeIfPresent(String.self, forKey: .verdictPrefix) ?? "VERDICT:"
        approved = try c.decodeIfPresent(String.self, forKey: .approved) ?? "APPROVED"
        roles = try c.decodeIfPresent([RoleSetting].self, forKey: .roles) ?? []
        levels = try c.decodeIfPresent([ComplexityLevel].self, forKey: .levels) ?? []
        providers = try c.decodeIfPresent([ProviderSetting].self, forKey: .providers) ?? []
    }

    /// A board that carried no config at all — a daemon older than 0.11.0, or one of the boards
    /// already sitting in the cache. Told apart from a real one by having no repository, which is
    /// the one field telar refuses to run without.
    var isAnswered: Bool { !repo.isEmpty }

    /// What the engine will refuse, said before the round trip so a typo is answered where it was
    /// typed. It is deliberately NOT the whole of `validate` in Go: that one is the authority and
    /// this one only saves a trip for the mistakes somebody makes while typing.
    var complaint: String? {
        if repo.isEmpty { return "A repository is required: owner/project." }
        if !repo.contains("/") { return "The repository is owner/project, with the slash." }
        if Self.seconds(interval) == nil { return "The interval is a duration: 30s, 2m, 1h." }
        if Self.seconds(interval) == 0 { return "An interval of zero would take the daemon down on its first tick." }
        if maxInFlight < 1 { return "With no issue in flight, nothing would ever be dispatched." }
        if ciAttempts < 1 || reviewRounds < 1 {
            return "A limit of zero retires a branch before its first try."
        }
        if verdictPrefix.isEmpty { return "With no prefix, every comment reads as a verdict." }
        if approved.isEmpty { return "With no approving word, no review could ever approve anything." }
        if roles.contains(where: { $0.name.isEmpty }) { return "A role with no name." }
        if levels.contains(where: { $0.label.isEmpty }) { return "A level with no label." }
        if let duplicate = Self.duplicate(roles.map(\.name)) {
            return "Two roles are called \(duplicate). Only the first would ever be read."
        }
        if let duplicate = Self.duplicate(levels.map(\.label)) {
            return "Two levels are labelled \(duplicate)."
        }
        if providers.contains(where: { $0.prefix.isEmpty }) {
            return "A provider with no prefix: nothing would ever be routed to it."
        }
        if let duplicate = Self.duplicate(providers.map(\.prefix)) {
            return "Two providers claim \(duplicate)."
        }
        if let bad = providers.first(where: {
            !$0.baseURL.hasPrefix("http://") && !$0.baseURL.hasPrefix("https://")
        }) {
            return "\(bad.prefix): the endpoint is a URL, starting with https://."
        }
        if let bad = providers.first(where: { $0.keyEnv.isEmpty }) {
            return "\(bad.prefix): name the variable its key is stored under. The key itself "
                + "belongs in the keychain, never in the config."
        }
        if let bad = providers.first(where: { $0.contextTokens < 0 }) {
            return "\(bad.prefix): a negative context window would fail every turn on it."
        }
        if let bad = providers.first(where: { !ProviderSetting.aliasLineIsReadable($0.aliasLine) }) {
            return "\(bad.prefix): the equivalents are `mine=theirs` pairs, separated by commas."
        }
        // A value carrying a quote or a line break used to be refused here, because the engine
        // wrote a TOML it read back by taking everything between one quote and the next. The config
        // is JSON now and quotes it properly, so the restriction went with the format — and it had
        // to: a note is prose, and prose has both.
        return nil
    }

    private static func duplicate(_ names: [String]) -> String? {
        var seen = Set<String>()
        for name in names where !seen.insert(name).inserted { return name }
        return nil
    }

    /// Go's own duration grammar, enough of it to catch a typo before the round trip. Nil is "not a
    /// duration at all"; the engine is what actually parses it.
    static func seconds(_ text: String) -> Double? {
        let trimmed = text.trimmingCharacters(in: .whitespaces)
        guard !trimmed.isEmpty else { return nil }
        var total = 0.0
        var number = ""
        var unit = ""
        var sawUnit = false
        for character in trimmed {
            if character.isNumber || character == "." {
                if sawUnit {
                    guard let scale = factor(unit), let value = Double(number) else { return nil }
                    total += value * scale
                    number = ""
                    unit = ""
                    sawUnit = false
                }
                number.append(character)
            } else {
                sawUnit = true
                unit.append(character)
            }
        }
        guard sawUnit, let scale = factor(unit), let value = Double(number) else { return nil }
        return total + value * scale
    }

    private static func factor(_ unit: String) -> Double? {
        switch unit {
        case "ns": 1e-9
        case "us", "µs": 1e-6
        case "ms": 0.001
        case "s": 1
        case "m": 60
        case "h": 3600
        default: nil
        }
    }
}

/// One role: what it costs, when it comes due, and which half of an issue's estimate it is paid
/// from. Identified by name — a role missing from the file is simply never dispatched, which is how
/// you turn one off.
/// One endpoint that is not Anthropic, and the models it serves.
///
/// The whole block is editable here — the endpoint, the name its key is stored under, the context
/// window, the aliases — because before this a second repository could only be given a provider by
/// hand, in a file nobody can fill without reading the engine's docs. The switch is still the part
/// somebody reaches for daily.
///
/// Off does not stop the loop: every model this claims runs on the Anthropic equivalent its own
/// `sc_alias` declares, so the roles and the levels keep saying `deepseek-v4-pro` and nothing has to
/// be edited back when it is turned on again.
struct ProviderSetting: Codable, Sendable, Equatable, Identifiable {
    var id: String { prefix }
    var prefix: String
    var enabled: Bool
    var baseURL: String
    var keyEnv: String
    var contextTokens: Int
    var scAlias: [String: String]
    /// Why this provider is here and what it is for. See `Configuration.note`.
    var note: String

    enum CodingKeys: String, CodingKey {
        case prefix, enabled, note
        case baseURL = "base_url"
        case keyEnv = "key_env"
        case contextTokens = "context_tokens"
        case scAlias = "sc_alias"
    }

    /// A new one, filled in with the only provider telar has been used against. The point is that
    /// adding DeepSeek to a repository is a click and not a form: every value here is the one that
    /// works, and the prefix is what routes `deepseek-*` models to it.
    init(prefix: String = "deepseek-",
         enabled: Bool = true,
         baseURL: String = "https://api.deepseek.com/anthropic",
         keyEnv: String = "DEEPSEEK_API_KEY",
         contextTokens: Int = 1_000_000,
         scAlias: [String: String] = ["deepseek-v4-pro": "claude-opus-5",
                                      "deepseek-v4-flash": "claude-sonnet-5"],
         note: String = "") {
        self.prefix = prefix
        self.enabled = enabled
        self.baseURL = baseURL
        self.keyEnv = keyEnv
        self.contextTokens = contextTokens
        self.scAlias = scAlias
        self.note = note
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        prefix = try c.decodeIfPresent(String.self, forKey: .prefix) ?? ""
        enabled = try c.decodeIfPresent(Bool.self, forKey: .enabled) ?? true
        baseURL = try c.decodeIfPresent(String.self, forKey: .baseURL) ?? ""
        keyEnv = try c.decodeIfPresent(String.self, forKey: .keyEnv) ?? ""
        contextTokens = try c.decodeIfPresent(Int.self, forKey: .contextTokens) ?? 0
        scAlias = try c.decodeIfPresent([String: String].self, forKey: .scAlias) ?? [:]
        note = try c.decodeIfPresent(String.self, forKey: .note) ?? ""
    }

    /// The pairs as a single line. Edited as text on purpose:
    /// it is two pairs on the only provider anybody has, and a row-per-pair editor would be more
    /// window than the thing it edits. A malformed line is caught by `complaint` before the save.
    var aliasLine: String {
        get { equivalents.map { "\($0.mine)=\($0.theirs)" }.joined(separator: ", ") }
        set {
            var pairs: [String: String] = [:]
            for chunk in newValue.split(separator: ",") {
                let halves = chunk.split(separator: "=", maxSplits: 1)
                guard halves.count == 2 else { continue }
                let mine = halves[0].trimmingCharacters(in: .whitespaces)
                let theirs = halves[1].trimmingCharacters(in: .whitespaces)
                guard !mine.isEmpty, !theirs.isEmpty else { continue }
                pairs[mine] = theirs
            }
            scAlias = pairs
        }
    }

    /// Whether the line above says something this can be read back from — an empty line is fine
    /// (the provider simply has no equivalents), a line with no `=` in it is not.
    static func aliasLineIsReadable(_ line: String) -> Bool {
        let chunks = line.split(separator: ",").map { $0.trimmingCharacters(in: .whitespaces) }
        return chunks.allSatisfy { chunk in
            let halves = chunk.split(separator: "=", maxSplits: 1)
            return halves.count == 2
                && !halves[0].trimmingCharacters(in: .whitespaces).isEmpty
                && !halves[1].trimmingCharacters(in: .whitespaces).isEmpty
        }
    }

    /// What this provider swaps in while it is off, for the window to show without the reader
    /// having to know what `sc_alias` is.
    var equivalents: [(mine: String, theirs: String)] {
        scAlias.sorted { $0.key < $1.key }.map { (mine: $0.key, theirs: $0.value) }
    }
}

struct RoleSetting: Codable, Sendable, Equatable, Identifiable {
    /// Identity for the list on screen, and nothing else: it is not in the config and never leaves
    /// this process.
    ///
    /// The name cannot be it, however much it looks like the natural key. A `ForEach` keyed on
    /// something the row itself edits changes identity on every keystroke, so SwiftUI tears the row
    /// down and builds another one mid-word — and it does that while the text field being typed
    /// into is the first responder, which took AppKit down with an exception. Two roles added in a
    /// row would also share a name, and a duplicated identity is its own kind of wrong.
    let id = UUID()

    var name: String
    var model: String
    var effort: String
    /// always | daily | weekly.
    var cadence: String
    /// plan | implement, or empty for a role that always runs on its own model.
    var scales: String
    /// Why this role is set up the way it is. See `Configuration.note`.
    var note: String

    /// What the file holds, and not the identity above it: two decodes of the same config are the
    /// same config, and a draft is only unsaved when a VALUE differs from what it was taken from.
    static func == (a: RoleSetting, b: RoleSetting) -> Bool {
        a.name == b.name && a.model == b.model && a.effort == b.effort
            && a.cadence == b.cadence && a.scales == b.scales && a.note == b.note
    }

    /// Declared rather than synthesised, so the identity above stays out of the JSON that goes back
    /// to the daemon.
    enum CodingKeys: String, CodingKey {
        case name, model, effort, cadence, scales, note
    }

    init(name: String = "", model: String = "claude-sonnet-5", effort: String = "medium",
         cadence: String = "always", scales: String = "", note: String = "") {
        self.name = name
        self.model = model
        self.effort = effort
        self.cadence = cadence
        self.scales = scales
        self.note = note
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        model = try c.decodeIfPresent(String.self, forKey: .model) ?? ""
        effort = try c.decodeIfPresent(String.self, forKey: .effort) ?? "medium"
        cadence = try c.decodeIfPresent(String.self, forKey: .cadence) ?? "always"
        scales = try c.decodeIfPresent(String.self, forKey: .scales) ?? ""
        note = try c.decodeIfPresent(String.self, forKey: .note) ?? ""
    }
}

/// One level of the complexity scale. `level` is written by the engine from the position, so it is
/// decoded and never sent back as anything a client chose.
struct ComplexityLevel: Codable, Sendable, Equatable, Identifiable {
    /// The same as a role's, and for the same reason: the label is a field on this row, so it
    /// cannot also be what identifies it. See `RoleSetting.id`.
    let id = UUID()

    var level: Int
    var label: String
    /// The definition every estimating agent reads, substituted into their prompts. It is the only
    /// thing keeping two agents from calling the same issue different sizes.
    var what: String
    var planModel: String
    var planEffort: String
    var model: String
    var effort: String
    /// Why this level is priced the way it is. See `Configuration.note`.
    var note: String

    static func == (a: ComplexityLevel, b: ComplexityLevel) -> Bool {
        a.level == b.level && a.label == b.label && a.what == b.what
            && a.planModel == b.planModel && a.planEffort == b.planEffort
            && a.model == b.model && a.effort == b.effort && a.note == b.note
    }

    enum CodingKeys: String, CodingKey {
        case level, label, what
        case planModel = "plan_model"
        case planEffort = "plan_effort"
        case model, effort, note
    }

    init(level: Int = 0, label: String = "", what: String = "",
         planModel: String = "claude-sonnet-5", planEffort: String = "medium",
         model: String = "claude-sonnet-5", effort: String = "medium", note: String = "") {
        self.level = level
        self.label = label
        self.what = what
        self.planModel = planModel
        self.planEffort = planEffort
        self.model = model
        self.effort = effort
        self.note = note
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        level = try c.decodeIfPresent(Int.self, forKey: .level) ?? 0
        label = try c.decodeIfPresent(String.self, forKey: .label) ?? ""
        what = try c.decodeIfPresent(String.self, forKey: .what) ?? ""
        planModel = try c.decodeIfPresent(String.self, forKey: .planModel) ?? ""
        planEffort = try c.decodeIfPresent(String.self, forKey: .planEffort) ?? "medium"
        model = try c.decodeIfPresent(String.self, forKey: .model) ?? ""
        effort = try c.decodeIfPresent(String.self, forKey: .effort) ?? "medium"
        note = try c.decodeIfPresent(String.self, forKey: .note) ?? ""
    }
}

/// The words the engine accepts, so the window offers a menu instead of a text field somebody can
/// typo into a daemon that refuses to start. Models are NOT one of these: the catalog belongs to
/// the agent surface, not to telar, and a fixed list here would go stale on the next model.
enum ConfigChoices {
    static let efforts = ["low", "medium", "high", "xhigh", "max"]
    static let cadences = ["always", "daily", "weekly"]
    static let scales = ["", "plan", "implement"]
    static let surfaces = ["sc", "headless"]

    /// Offered as suggestions beside a free text field: what telar's own defaults use, plus
    /// whatever this config already names, so a repo on a model this build never heard of still
    /// sees its own in the list.
    static func models(in config: Configuration) -> [String] {
        let known = ["claude-opus-5", "claude-sonnet-5", "claude-haiku-4-5-20251001"]
        let used = config.roles.map(\.model)
            + config.levels.flatMap { [$0.planModel, $0.model] }
        return known + used.filter { !$0.isEmpty && !known.contains($0) }.sorted().uniqued()
    }

    static func label(forScales scales: String) -> String {
        switch scales {
        case "plan": "plan — it decides"
        case "implement": "implement — it executes"
        default: "neither — always its own model"
        }
    }
}

extension Array where Element: Hashable {
    func uniqued() -> [Element] {
        var seen = Set<Element>()
        return filter { seen.insert($0).inserted }
    }
}
