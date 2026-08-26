import Foundation

/// An issue, its branch, its PR, its CI, its verdict and its runs are one object: the work unit.
/// It is what the user means when they say "the 118". The engine reports those six things in six
/// different places, and assembling them is this file's whole job.
struct WorkUnit: Identifiable, Sendable, Equatable {
    enum Anchor: Sendable, Equatable {
        case issue(Int)
        /// A PR that came from no issue — release-please, the researcher's branch.
        case branch(String)
        /// A cadence role, or another daemon's branch: not work, but it occupies the board.
        case role(String)
    }

    var anchor: Anchor
    var title: String
    var branch: String
    var pr: PullRequest?
    var issue: QueuedIssue?
    var runs: [Run]
    var session: Session?
    var attempts: Counter?
    var rounds: Counter?
    var attemptLimit: Int
    var roundLimit: Int
    /// Set for a queued issue that nothing has started because every slot is taken.
    var waitingForSlot: Bool = false

    var id: String {
        switch anchor {
        case .issue(let n): "issue-\(n)"
        case .branch(let b): "branch-\(b)"
        case .role(let r): "role-\(r)"
        }
    }

    var number: Int? {
        if case .issue(let n) = anchor { return n }
        return pr?.number
    }

    var liveRun: Run? { runs.first { $0.isLive } }
    var needsYou: Bool { session?.needsYou ?? false }
    var isExhausted: Bool { (attempts?.exhausted ?? false) || roundsRanOut }

    /// Rounds spent AND the verdict still describing the code. Once a push has addressed it the
    /// branch is not something telar walked away from — the dispatcher reviews what that push left,
    /// whatever the counter says — so the board must not file it under "given up" and stop looking.
    var roundsRanOut: Bool { (rounds?.exhausted ?? false) && !(pr?.addressed ?? false) }
    var complexity: String? { issue?.size ?? liveRun?.complexity }

    /// Green, approved, no conflict and nothing left to address: the merge is the only thing left,
    /// and telar makes that call itself on the tick after the verdict. It is the same condition the
    /// track already resolves for the sixth node, asked once so the sentence and the dots cannot
    /// disagree.
    var readyToLand: Bool { track[Stage.merge.rawValue] == .present }

    /// The moment this unit last changed hands. It is what every "nothing has touched it for…"
    /// string measures against, and the only honest answer when nothing is running.
    var lastTouched: Date? { runs.map(\.started).max() }
}

// MARK: - The stage track

/// Six fixed nodes, always the same, always in the same place. The value is that position is
/// constant between rows: the eye compares columns, not text.
enum Stage: Int, CaseIterable, Sendable {
    case issue, branch, pr, ci, review, merge

    var label: String {
        switch self {
        case .issue: "Issue"
        case .branch: "Branch"
        case .pr: "PR"
        case .ci: "CI"
        case .review: "Review"
        case .merge: "Merge"
        }
    }
}

enum StageState: Sendable, Equatable {
    /// Done with. A filled neutral dot — it no longer matters.
    case past
    /// Where the work is right now. One per row at most.
    case present
    /// Pending. A dotted circle: not dead, not empty.
    case future
    /// A square, so it breaks the round silhouette of the track and shows up peripherally.
    case failed
    /// A hollow diamond on the PR node. Everything after it dims to 30%.
    case conflict

    /// The state as a status mark, which is both what the node is drawn as and what VoiceOver
    /// reads. `past` has none: a node that no longer matters is a neutral dot and says nothing.
    var tone: StateTone? {
        switch self {
        case .past: nil
        case .present: .live
        case .future: .absent
        case .failed: .fail
        case .conflict: .conflict
        }
    }
}

extension WorkUnit {
    /// The state of each of the six nodes. A conflicting PR poisons everything downstream: its CI
    /// can be green and its reviewer can approve, and the merge still fails.
    var track: [StageState] {
        var states = [StageState](repeating: .future, count: Stage.allCases.count)

        let hasBranch = !branch.isEmpty
        let hasPR = pr != nil
        states[Stage.issue.rawValue] = .past

        guard hasBranch else { return present(states, at: .issue) }
        states[Stage.branch.rawValue] = hasPR ? .past : .present

        guard let pr else {
            // No PR yet: the work is in the branch, and that is where the live run sits.
            return states
        }
        if pr.conflicting {
            states[Stage.pr.rawValue] = .conflict
            return states
        }
        states[Stage.pr.rawValue] = .past

        switch pr.ci {
        case .red:
            states[Stage.ci.rawValue] = .failed
            return states
        case .running:
            states[Stage.ci.rawValue] = .present
            return states
        case .missing:
            states[Stage.ci.rawValue] = .future
            return states
        case .green:
            states[Stage.ci.rawValue] = .past
        }

        guard let verdict = pr.verdict, !verdict.isEmpty else {
            states[Stage.review.rawValue] = .present
            return states
        }
        if pr.addressed {
            // The verdict no longer describes the code: review is live again, not done.
            states[Stage.review.rawValue] = .present
            return states
        }
        if verdict == "APPROVED" {
            states[Stage.review.rawValue] = .past
            states[Stage.merge.rawValue] = .present
            return states
        }
        states[Stage.review.rawValue] = .present
        return states
    }

    private func present(_ states: [StageState], at stage: Stage) -> [StageState] {
        var out = states
        out[stage.rawValue] = .present
        return out
    }

    /// The node the live ring sits on, for VoiceOver's "stage 4 of 6".
    var currentStage: Stage? {
        let states = track
        if let i = states.firstIndex(where: { $0 == .present || $0 == .failed || $0 == .conflict }) {
            return Stage(rawValue: i)
        }
        return nil
    }
}

// MARK: - The status phrase

/// The second line of a row is one sentence, not a list of fields. Only the first rule that applies
/// is ever shown — that ordering is the design, not a convenience.
enum StatusPrecedence: Int {
    case waitingForYou = 1
    case conflicting
    case gaveUp
    case running
    case readyToLand
    case reviewAddressed
    case waitingForReview
    case queued
}

extension WorkUnit {
    /// What it would take to put a stopped branch back to work: the counter to hand back, and the
    /// role the dispatcher picks once it has it.
    ///
    /// The app has to work this out rather than ask, and that is not an oversight: a branch with its
    /// counter spent produces no job at all, so there is nothing in the board for telar to name. The
    /// three cases below are the same three the switch in `dispatch.go` reads, in its order.
    struct Resume: Sendable, Equatable {
        var counter: String
        var role: String
        var spent: Counter
    }

    /// Nil is the common answer: most work is not stopped, and one stopped shape is deliberately
    /// left out. A spent branch whose reviewer already approved resumes into `cto-review`, and an
    /// approval is what releases the merge telar runs a tick later — the specification puts
    /// shipping behind the role sheet and nowhere else.
    func resume(on board: Board) -> Resume? {
        guard let pr else { return nil }
        if pr.conflicting {
            guard let attempts, attempts.exhausted else { return nil }
            return Resume(counter: "attempts", role: "resolve-conflicts", spent: attempts)
        }
        if roundsRanOut, let rounds, wantsChanges(board) {
            return Resume(counter: "rounds", role: "address-review", spent: rounds)
        }
        if let attempts, attempts.exhausted, pr.ci == .red {
            return Resume(counter: "attempts", role: "auto-fix-ci", spent: attempts)
        }
        return nil
    }

    private func wantsChanges(_ board: Board) -> Bool {
        guard let verdict = pr?.verdict, !verdict.isEmpty else { return false }
        return verdict.uppercased() != board.approvedVerdict
    }

    struct Status: Sendable, Equatable {
        var precedence: Int
        var text: String
        /// Weight 1 shouts, 2 speaks, 3 whispers, 4 is quiet. It decides the visual weight, not
        /// the colour: the colour only ever says how much this is asking of you.
        var weight: Int
    }

    /// `base` is the repository's base branch, quoted by name because "conflicts with main" is
    /// concrete and "has conflicts" is not.
    func status(at now: Date, base: String) -> Status {
        // A branch one call away from landing is not asking you for anything, whoever left a tab
        // open on it: the verdict is in, the merge is telar's, and the row has one last thing worth
        // saying. Anything earlier than that, the question comes first.
        if let session, session.needsYou, !readyToLand {
            let waited = age(of: session, at: now)
            return Status(precedence: StatusPrecedence.waitingForYou.rawValue,
                          text: "Waiting for you · \(Self.short(waited))", weight: 1)
        }
        if pr?.conflicting == true {
            return Status(precedence: StatusPrecedence.conflicting.rawValue,
                          text: "Branch conflicts with \(base) · CI results don't matter yet", weight: 2)
        }
        if let attempts, attempts.exhausted {
            return Status(precedence: StatusPrecedence.gaveUp.rawValue,
                          text: "Gave up after \(attempts.count) CI attempts\(Self.untouched(self, now))",
                          weight: 1)
        }
        if roundsRanOut, let rounds {
            return Status(precedence: StatusPrecedence.gaveUp.rawValue,
                          text: "Gave up after \(rounds.count) review rounds\(Self.untouched(self, now))",
                          weight: 1)
        }
        if let run = liveRun {
            var parts = [run.role]
            if let attempts, attempts.count > 0, run.role == "auto-fix-ci" {
                parts.append("attempt \(attempts.count) of \(attemptLimit)")
            }
            if !run.phase.isEmpty { parts.append(run.phase) }
            parts.append(Self.short(run.age(at: now)))
            return Status(precedence: StatusPrecedence.running.rawValue,
                          text: parts.joined(separator: " · "), weight: 3)
        }
        // Before the verdict rules below, which all read as "somebody still has to look at this".
        // An approved PR used to fall past every one of them and land on the CI sentence, so the one
        // row on the board with nothing left to decide announced "no verdict yet".
        if readyToLand, let pr {
            return Status(precedence: StatusPrecedence.readyToLand.rawValue,
                          text: pr.protected == true
                              ? "Approved · telar reviews this branch and leaves the merge to you"
                              : "Approved · waiting for the merge",
                          weight: 3)
        }
        if let pr, let verdict = pr.verdict, !verdict.isEmpty {
            if pr.addressed {
                return Status(precedence: StatusPrecedence.reviewAddressed.rawValue,
                              text: "Changes requested, then addressed · verdict is out of date", weight: 3)
            }
            if verdict != "APPROVED" {
                return Status(precedence: StatusPrecedence.reviewAddressed.rawValue,
                              text: "Changes requested · waiting for a run", weight: 3)
            }
        }
        if let pr {
            switch pr.ci {
            case .green:
                return Status(precedence: StatusPrecedence.waitingForReview.rawValue,
                              text: "CI green · no verdict yet", weight: 3)
            case .red:
                return Status(precedence: StatusPrecedence.waitingForReview.rawValue,
                              text: "CI failing · waiting for a run", weight: 2)
            case .running:
                return Status(precedence: StatusPrecedence.waitingForReview.rawValue,
                              text: "CI running", weight: 3)
            case .missing:
                return Status(precedence: StatusPrecedence.waitingForReview.rawValue,
                              text: "No local CI has reported on this branch", weight: 3)
            }
        }
        if waitingForSlot {
            return Status(precedence: StatusPrecedence.queued.rawValue,
                          text: "Ready · waiting for a free slot", weight: 4)
        }
        return Status(precedence: StatusPrecedence.queued.rawValue, text: "Ready", weight: 4)
    }

    private func age(of session: Session, at now: Date) -> TimeInterval {
        // The app is never told when attention started — only that it is happening. The live run's
        // age is the closest honest bound, and it is the one the design asks for. With no run live
        // the turn that stopped is the one that just ended, and reading zero there printed "just
        // now" against a question that had been waiting since whenever that run finished.
        if let run = liveRun { return run.age(at: now) }
        if let ended = runs.compactMap(\.ended).max() { return now.timeIntervalSince(ended) }
        return 0
    }

    private static func untouched(_ unit: WorkUnit, _ now: Date) -> String {
        guard let last = unit.runs.map(\.started).max() else { return "" }
        return " · nothing has touched it for \(short(now.timeIntervalSince(last)))"
    }

    /// Row format: `just now`, `41m`, `1h04`, `2d 4h`. Prose spells it out; rows abbreviate.
    static func short(_ seconds: TimeInterval) -> String {
        let s = max(0, Int(seconds))
        if s < 60 { return "just now" }
        if s < 3600 { return "\(s / 60)m" }
        if s < 86_400 { return String(format: "%dh%02d", s / 3600, (s % 3600) / 60) }
        return "\(s / 86_400)d \((s % 86_400) / 3600)h"
    }

    /// The same clock inside a sentence. Under a minute `short` already reads as one — "just now
    /// ago" is not English — so this is the form anything that says "ago" has to use.
    static func ago(_ seconds: TimeInterval) -> String {
        let text = short(seconds)
        return text == "just now" ? text : "\(text) ago"
    }

    /// Prose form, for the attention band and anywhere a sentence carries the time.
    static func spelled(_ seconds: TimeInterval) -> String {
        let s = max(0, Int(seconds))
        if s < 60 { return "less than a minute" }
        if s < 3600 {
            let m = s / 60
            return "\(m) minute\(m == 1 ? "" : "s")"
        }
        if s < 86_400 {
            let h = s / 3600
            return "\(h) hour\(h == 1 ? "" : "s")"
        }
        let d = s / 86_400
        return "\(d) day\(d == 1 ? "" : "s")"
    }
}

// MARK: - Assembling them from a board

extension Board {
    /// Every unit of work this board knows about, in the design's order of urgency: attention →
    /// conflict → red CI → live → stopped. An order that changes on its own is acceptable here
    /// because the user arrives looking for the worst thing, not for a particular row.
    func workUnits() -> [WorkUnit] {
        var units: [Int: WorkUnit] = [:]
        var byBranch: [String: WorkUnit] = [:]

        func counter(_ branch: String) -> (Counter?, Counter?) {
            (attempts.forBranch(branch), rounds.forBranch(branch))
        }

        for issue in world.issues {
            let branch = "claude/issue-\(issue.number)"
            let (a, r) = counter(branch)
            units[issue.number] = WorkUnit(
                anchor: .issue(issue.number), title: issue.title, branch: branch,
                pr: nil, issue: issue, runs: [], session: sessionFor(branch),
                attempts: a, rounds: r, attemptLimit: attempts.limit, roundLimit: rounds.limit)
        }

        for pr in world.prs {
            let (a, r) = counter(pr.branch)
            if let n = Run.issueNumber(inBranch: pr.branch) {
                if var existing = units[n] {
                    existing.pr = pr
                    // The PR's title is the one the agent wrote and the one on GitHub now; the
                    // issue's is what a human typed first. The PR wins once it exists.
                    existing.title = pr.title
                    units[n] = existing
                } else {
                    units[n] = WorkUnit(
                        anchor: .issue(n), title: pr.title, branch: pr.branch, pr: pr, issue: nil,
                        runs: [], session: sessionFor(pr.branch), attempts: a, rounds: r,
                        attemptLimit: attempts.limit, roundLimit: rounds.limit)
                }
            } else {
                byBranch[pr.branch] = WorkUnit(
                    anchor: .branch(pr.branch), title: pr.title, branch: pr.branch, pr: pr,
                    issue: nil, runs: [], session: sessionFor(pr.branch), attempts: a, rounds: r,
                    attemptLimit: attempts.limit, roundLimit: rounds.limit)
            }
        }

        for run in runs {
            if let n = run.issueNumber, units[n] != nil {
                units[n]?.runs.append(run)
            } else if !run.branch.isEmpty, byBranch[run.branch] != nil {
                byBranch[run.branch]?.runs.append(run)
            } else if let n = run.issueNumber {
                let (a, r) = counter(run.branch)
                units[n] = WorkUnit(
                    anchor: .issue(n), title: run.vars?["TITLE"] ?? "Issue \(n)", branch: run.branch,
                    pr: nil, issue: nil, runs: [run], session: sessionFor(run.branch),
                    attempts: a, rounds: r, attemptLimit: attempts.limit, roundLimit: rounds.limit)
            }
        }

        // Deduplicated by key: the daemon records a run the instant it ends and drops it from the
        // live list a moment later, so one board can carry the same turn in both — and two rows of
        // one identity is what makes a lazy stack drop rows rather than warn.
        func attach(_ run: Run, to unit: inout WorkUnit?) {
            guard var u = unit, !u.runs.contains(where: { $0.key == run.key }) else { return }
            u.runs.append(run)
            unit = u
        }
        // The history attaches to work that is already on the board and never anchors any of its
        // own: a run of an issue closed last week must not put that row back. What it buys is the
        // panel of a unit whose turn has just ended — a PR reviewed two minutes ago used to open on
        // "no run has touched this yet", with the log of the review that approved it one board away.
        for run in past {
            if let n = run.issueNumber, units[n] != nil {
                attach(run, to: &units[n])
            } else if !run.branch.isEmpty, byBranch[run.branch] != nil {
                attach(run, to: &byBranch[run.branch])
            }
        }

        // A queued issue nothing has started, with every slot spent, is not idle — it is waiting,
        // and saying so is the difference between "telar ignored it" and "telar has no room". Asked
        // of the live run and not of the list, which now carries every attempt that has ended too.
        let saturated = world.inFlight >= maxInFlight
        var all = Array(units.values) + Array(byBranch.values)
        for i in all.indices where all[i].pr == nil && all[i].liveRun == nil {
            all[i].waitingForSlot = saturated
        }
        // The status is worked out once per unit and carried through the sort. Asking for it inside
        // the comparator meant assembling the same sentence O(n log n) times — forty units cost
        // upwards of two hundred, on every board the daemon pushed.
        return all
            .map { (unit: $0, precedence: $0.status(at: at, base: base).precedence) }
            .sorted { lhs, rhs in
                if lhs.precedence != rhs.precedence { return lhs.precedence < rhs.precedence }
                return (lhs.unit.number ?? 0) < (rhs.unit.number ?? 0)
            }
            .map(\.unit)
    }

    func sessionFor(_ branch: String) -> Session? {
        sessions.first { $0.branch == branch }
    }

    /// Runs that hang off no issue: the cadence roles. They go in their own group at 28 pt because
    /// they are not units of work.
    var looseRuns: [Run] {
        runs.filter { $0.issueNumber == nil }
    }

    /// Every agent waiting for a human, across this board.
    var waiting: [Session] { sessions.filter(\.needsYou) }

    /// The backlog by the reason each issue is held out of the queue, reasons in their own order and
    /// issues by number inside each. Assembled once, here, because two screens read it — the board's
    /// message counts these groups and the queue prints them — and a count that disagreed with the
    /// list under it would be worse than either on its own.
    var backlogByHold: [(hold: BacklogIssue.Hold, issues: [BacklogIssue])] {
        Dictionary(grouping: world.backlog, by: \.hold)
            .map { (hold: $0.key, issues: $0.value.sorted { $0.number < $1.number }) }
            .sorted { a, b in
                if a.hold.rank != b.hold.rank { return a.hold.rank < b.hold.rank }
                return a.hold.slug < b.hold.slug
            }
    }
}
