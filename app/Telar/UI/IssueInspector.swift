import SwiftUI

/// The panel a queue row opens: the issue itself, as GitHub has it. The board's rows open a work
/// unit — its runs, its PR, its log — and an issue in the queue has none of that yet. The question
/// here is the one before all of those: what does this actually say, and should it go next?
///
/// The body is not in the board and never will be: the board carries every open issue there is and
/// is pushed on every event. It is asked for by number, once, when a row is opened.
struct IssueInspector: View {
    var repo: RepoModel
    var board: Board
    var number: Int
    /// Its place in the dispatch order, and nil for an issue the queue does not hold.
    var position: Int?
    /// A reference in the description was followed here, and this is the issue it was followed from.
    var cameFrom: Int?
    /// Show another issue of this repository in this same panel.
    var follow: (Int) -> Void
    var back: () -> Void
    var close: () -> Void

    @Environment(\.colorScheme) private var scheme
    @Environment(ActionCenter.self) private var center
    @State private var detail: IssueDetail?
    @State private var failure: String?

    /// The shape is the run panel's, node for node, and that is not a coincidence: header, fields,
    /// ONE scroller with a floor under it, and the actions after it. A panel whose own height is its
    /// content's — a scroller with no minimum, or a stack that grows as the issue arrives — hands the
    /// split item a new minimum size on every pass, and the window runs out of constraint passes and
    /// throws on the click that opened it. The log learnt this first; see `RunInspector`.
    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            header
            Hairline()
            facts
            Hairline()
            description
            Hairline()
            actions
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        // A reference to an issue of this repository is answered here rather than by the browser:
        // the panel can already show any issue by number, and the question a reference raises —
        // "what is #35?" — is the question this panel exists for. Everything else, including an
        // issue in somebody else's repository, is the system's to open.
        .environment(\.openURL, OpenURLAction { url in
            guard let referenced = Self.issue(in: url, of: board.repo), referenced != number else {
                return .systemAction
            }
            follow(referenced)
            return .handled
        })
        .task(id: number) { await load() }
        .onExitCommand(perform: close)
    }

    /// The number in `https://github.com/owner/repo/issues/123`, and only for THIS repository: a
    /// reference to another one is a place telar cannot show.
    static func issue(in url: URL, of slug: String) -> Int? {
        guard url.host == "github.com", !slug.isEmpty else { return nil }
        let parts = url.path.split(separator: "/")
        guard parts.count == 4, "\(parts[0])/\(parts[1])" == slug,
              parts[2] == "issues" || parts[2] == "pull"
        else { return nil }
        return Int(parts[3])
    }

    // MARK: - What the row already knew

    /// The queue's own row, when the board still carries it. The panel opens off the board and the
    /// detail arrives a moment later, so everything the row could show is shown from the start and
    /// only the issue's own text waits.
    private var queued: QueuedIssue? { board.world.issues.first { $0.number == number } }
    private var held: BacklogIssue? { board.world.backlog.first { $0.number == number } }

    private var title: String {
        detail?.title ?? queued?.title ?? held?.title ?? ""
    }

    private var size: String? { detail?.size ?? queued?.size ?? held?.size }
    private var priority: String? { detail?.priority ?? queued?.priority ?? held?.priority }
    private var hold: BacklogIssue.Hold? { detail?.hold ?? held?.hold }
    private var labels: [String] { detail?.labels ?? queued?.labels ?? held?.labels ?? [] }

    private var header: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 8) {
                // Only when a reference brought you here. Following one is the one gesture in this
                // panel that replaces what you were reading, so it is also the only one that owes
                // you the way back.
                if let cameFrom {
                    Button(action: back) {
                        Image(systemName: "chevron.left").font(.system(size: 11, weight: .medium))
                    }
                    .buttonStyle(.borderless)
                    .help("Back to #\(cameFrom)")
                    .accessibilityLabel("Back to issue \(cameFrom)")
                }
                Text("#\(number)").font(Typography.title)
                if !board.request.isEmpty, labels.contains(board.request) { Tag(text: board.request) }
                if let priority { Tag(text: priority) }
                if let size { Tag(text: size) }
                Spacer()
                Button(action: close) {
                    Image(systemName: "xmark").font(.system(size: 10))
                }
                .buttonStyle(.borderless)
                .help("Close the inspector")
                .accessibilityLabel("Close the inspector")
            }
            Text(title).font(Typography.body).lineLimit(2)
            Text(standing)
                .font(Typography.meta)
                .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                .lineLimit(2)
        }
        .padding(.horizontal, Metrics.contentMargin)
        .padding(.top, 16)
        .padding(.bottom, 12)
    }

    /// Where it stands, in one sentence: its turn if it has one, and otherwise the reason nothing is
    /// coming for it — which is the whole question a backlog row raises.
    private var standing: String {
        if let position {
            return "Ready · \(Self.ordinal(position)) in the dispatch order"
        }
        if let hold {
            return "\(hold.name) · \(hold.why(ready: board.readyLabel.isEmpty ? "ready" : board.readyLabel))"
        }
        if detail?.state == "closed" { return "Closed on GitHub" }
        return "Not in the queue"
    }

    private var facts: some View {
        VStack(alignment: .leading, spacing: 7) {
            InspectorField(name: "branch", value: "claude/issue-\(number)")
            // The PR this issue already has, when it has one. It is the one link this panel can
            // offer that the issue's own text never carries: the branch was named by telar, and the
            // PR opened on it days after whoever wrote the issue stopped reading.
            if let pull {
                LinkField(name: "pull request", label: "#\(pull.number)") {
                    GitHub.open(repo: repo, pull: pull.number)
                }
            }
            if !otherLabels.isEmpty {
                InspectorField(name: "labels", value: otherLabels.joined(separator: " "))
            }
            if let detail {
                if let author = detail.author, !author.isEmpty {
                    InspectorField(name: "opened by", value: author)
                }
                if let created = detail.createdAt {
                    InspectorField(name: "opened", value: created.formatted(date: .abbreviated, time: .omitted))
                }
                if let updated = detail.updatedAt {
                    InspectorField(name: "updated", value: WorkUnit.ago(repo.now.timeIntervalSince(updated)))
                }
                if detail.comments > 0 {
                    InspectorField(
                        name: "comments",
                        value: "\(detail.comments)")
                }
            }
        }
        .padding(.horizontal, Metrics.contentMargin)
        .padding(.vertical, 14)
    }

    private var pull: PullRequest? {
        board.world.prs.first { $0.branch == "claude/issue-\(number)" }
    }

    /// The labels the header is not already wearing. The same word twice on one panel — once as a
    /// tag and again in a list under it — reads as two different facts about the issue.
    private var otherLabels: [String] {
        let worn = Set([priority, size, board.request, board.readyLabel]
            .compactMap { $0 }
            .filter { !$0.isEmpty })
        return labels.filter { !worn.contains($0) }
    }

    // MARK: - The issue's own text

    private var description: some View {
        VStack(alignment: .leading, spacing: 0) {
            InspectorSection(title: "Description") { EmptyView() }
            ScrollView {
                Group {
                    if let detail {
                        if detail.body.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                            quiet("This issue has no description. Whatever it needs to say is in its comments, on GitHub.")
                        } else {
                            IssueProse(text: detail.body, slug: board.repo)
                        }
                    } else if let failure {
                        // The daemon's own sentence, not a rewrite of it: a rate limit, a repository
                        // nobody is logged into and an issue that has been deleted are three
                        // different answers.
                        VStack(alignment: .leading, spacing: 8) {
                            quiet("Couldn't read #\(number) from GitHub. \(failure)")
                            // Only for a number somebody followed here. A reference is written the
                            // same way whether it points at an issue or at the pull request that
                            // closed it, and only one of the two is a thing this panel can read.
                            if cameFrom != nil {
                                quiet("If that number is a pull request, Open on GitHub is where it lives.")
                            }
                        }
                    } else {
                        quiet("Reading the issue…")
                    }
                }
                .padding(.horizontal, Metrics.contentMargin)
                .padding(.top, 2)
                .padding(.bottom, 16)
            }
            // No floor. It is the last flexible thing in this stack, so it already takes
            // everything the pinned blocks above it did not — and a minimum here is what lets the
            // stack ask for more than the column has, which clips the buttons under it off the
            // bottom edge. See `RunInspector`, where that was paid for in full.
            .frame(maxHeight: .infinity)
        }
    }

    private func quiet(_ text: String) -> some View {
        Text(text)
            .font(Typography.meta)
            .foregroundStyle(.primary.opacity(Typography.metaOpacity))
            .frame(maxWidth: .infinity, alignment: .leading)
    }

    // MARK: - Actions

    /// One decision on the right, everything else behind the menu on the left. The decision is
    /// whichever one this issue is actually waiting for: an issue outside the queue is waiting to be
    /// let in, and one already in it is only ever brought forward.
    ///
    /// The door to GitHub moved into the menu, and that is the point of this panel: what used to
    /// send you to a browser tab to add a label is now the label being added.
    private var actions: some View {
        HStack(spacing: 10) {
            Menu {
                IssueCommands(number: number, title: title, labels: labels, repo: repo, board: board,
                              center: center, closed: detail?.state == "closed",
                              wrote: { reload() })
            } label: {
                Image(systemName: "ellipsis")
            }
            .menuStyle(.borderlessButton)
            .menuIndicator(.hidden)
            .frame(width: 28)
            .help("Everything else this issue can be")
            .accessibilityLabel("More actions for issue \(number)")

            Spacer(minLength: 0)

            if queuedHere {
                Button("Start work on it now…") {
                    guard let role = board.role("auto-implement") else { return }
                    center.ask(RoleLaunch.confirm(
                        role: role, repo: repo, vars: ["ISSUE": "\(number)", "TITLE": title]))
                }
                .buttonStyle(.bordered)
                .disabled(!repo.isRunning || board.role("auto-implement") == nil)
            } else if detail?.state == "closed" {
                Button("Reopen it") { write { await repo.reopen(issue: number) } }
                    .buttonStyle(.bordered)
                    .disabled(!repo.isRunning)
            } else {
                Button("Put it in the queue") {
                    write { await repo.label(issue: number, add: [readyLabel]) }
                }
                .buttonStyle(.bordered)
                .disabled(!repo.isRunning)
                .help("Adds the \(readyLabel) label. The dispatcher picks it up on the next tick")
            }
        }
        .padding(Metrics.contentMargin)
    }

    private var readyLabel: String { board.readyLabel.isEmpty ? "ready" : board.readyLabel }
    private var queuedHere: Bool { labels.contains(readyLabel) }

    private func write(_ body: @escaping @MainActor () async -> Void) {
        Task { @MainActor in
            await body()
            await load()
        }
    }

    private func reload() { Task { @MainActor in await load() } }

    /// Asked for more than once, the same as a run's log: a daemon that was restarting when the
    /// panel opened would otherwise leave it on "Reading the issue…" for as long as it stays open.
    /// A refusal is not one of those cases — it is an answer, and asking again gets the same one.
    private func load() async {
        detail = nil
        failure = nil
        for attempt in 0..<3 {
            do {
                detail = try await repo.client.issueDetail(number: number)
                return
            } catch let refusal as DaemonError {
                failure = Self.reason(refusal)
                return
            } catch {
                if Task.isCancelled { return }
                failure = error.localizedDescription
                try? await Task.sleep(for: .seconds(1 << attempt))
            }
        }
    }

    /// A daemon from before 0.18.0 has no answer for an issue at all, and its refusal is the word
    /// `issue` in a sentence about commands. Said plainly here, because "unknown command" reads as a
    /// bug in the app rather than as the one thing that fixes it.
    private static func reason(_ error: DaemonError) -> String {
        let said = error.localizedDescription
        guard said.contains("unknown command") else { return said }
        return "This daemon is older than the app and cannot read an issue yet. "
             + "`telar restart` in the repository picks up the new build."
    }

    private static func ordinal(_ n: Int) -> String {
        let suffix: String
        switch (n % 100, n % 10) {
        case (11...13, _): suffix = "th"
        case (_, 1): suffix = "st"
        case (_, 2): suffix = "nd"
        case (_, 3): suffix = "rd"
        default: suffix = "th"
        }
        return "\(n)\(suffix)"
    }
}

/// A field whose value goes somewhere. The name column is the inspector's own, so a link and a fact
/// line up down the same panel — and it is a button and never a tinted word, because the only thing
/// that says a word is clickable is that it behaves like one.
struct LinkField: View {
    var name: String
    var label: String
    var open: () -> Void

    @Environment(\.colorScheme) private var scheme

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            Text(name)
                .font(Typography.meta)
                .foregroundStyle(.primary.opacity(0.45))
                .frame(width: 74, alignment: .leading)
            Button(action: open) {
                Text(label)
                    .font(Typography.mono)
                    .foregroundStyle(Palette.accent)
            }
            .buttonStyle(.plain)
            .pointerStyle(.link)
            Spacer(minLength: 0)
        }
    }
}

/// Somebody else's Markdown, shown as what it is. Not a renderer: it keeps the line breaks that were
/// typed, resolves the inline marks a sentence carries, gives a heading its weight and leaves a
/// fenced block in the same monospace the log uses. Everything it does not know stays on screen as
/// the characters it is — the app never rewrites another author's text.
struct IssueProse: View {
    var text: String
    /// `owner/repo`, so a `#123` in somebody's issue points at the right repository. Empty means the
    /// board has not said which one it is, and then a reference stays the text it was.
    var slug: String

    @Environment(\.colorScheme) private var scheme

    /// Every block carries the air above it rather than the stack spacing it evenly: a paragraph is
    /// separated from the last one, a line that had to be split out of a paragraph is not.
    private enum Block {
        case heading(String, gap: CGFloat)
        case code([String], gap: CGFloat)
        case prose(AttributedString, gap: CGFloat, references: Bool)
    }

    /// The air between paragraphs, and the far smaller one between two lines of the same paragraph —
    /// the one the text engine would have put there itself if the lines had stayed together.
    private static let paragraphGap: CGFloat = 10
    private static let lineGap: CGFloat = 3
    private static let headingGap: CGFloat = 16

    var body: some View {
        // Blocks and not lines: a blank line in Markdown is a paragraph break, and drawing it as a
        // gap of its own left the panel with a ladder of loose sentences. Here the break IS the
        // spacing, and the lines somebody typed inside a paragraph stay together.
        let blocks = Self.parse(text, repo: slug)
        VStack(alignment: .leading, spacing: 0) {
            ForEach(blocks.indices, id: \.self) { index in
                view(blocks[index], first: index == 0)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .tint(Palette.accent)
        .textSelection(.enabled)
    }

    @ViewBuilder
    private func view(_ block: Block, first: Bool) -> some View {
        switch block {
        case .heading(let words, let gap):
            Text(words)
                .font(Typography.body.weight(.semibold))
                .padding(.top, first ? 0 : gap)
        case .code(let lines, let gap):
            code(lines).padding(.top, first ? 0 : gap)
        case .prose(let paragraph, let gap, let references):
            // The pointing hand, on the one line that carries a reference. SwiftUI cannot give a
            // cursor to a RUN of text — a pointer style belongs to a view — so the line a reference
            // sits on is a view of its own, and the hand covers that line and nothing above or below
            // it. Splitting it out costs the paragraph nothing: it carries its own air, so the text
            // reads exactly as it did when the whole paragraph was one block.
            Text(paragraph)
                .font(Typography.body)
                .lineSpacing(3)
                .padding(.top, first ? 0 : gap)
                .pointerStyle(references ? .link : nil)
        }
    }

    /// A fenced block is one object, not a run of loose lines: given a ground of its own it reads as
    /// a listing even where the panel is too narrow to hold it and the lines wrap.
    private func code(_ lines: [String]) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            ForEach(lines.indices, id: \.self) { index in
                Text(lines[index])
                    .font(Typography.mono)
                    .foregroundStyle(.primary.opacity(0.72))
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Palette.text(scheme).opacity(0.06), in: .rect(cornerRadius: Metrics.tagRadius))
    }

    private static func parse(_ text: String, repo: String) -> [Block] {
        var blocks: [Block] = []
        var paragraph: [AttributedString] = []
        var listing: [String] = []
        var fenced = false
        /// The air owed to whatever is emitted next.
        var gap = paragraphGap

        func closeParagraph() {
            guard !paragraph.isEmpty else { return }
            var joined = AttributedString()
            for (index, line) in paragraph.enumerated() {
                if index > 0 { joined.append(AttributedString("\n")) }
                joined.append(line)
            }
            blocks.append(.prose(joined, gap: gap, references: false))
            paragraph = []
            gap = lineGap
        }

        for raw in text.replacingOccurrences(of: "\r\n", with: "\n").components(separatedBy: "\n") {
            let trimmed = raw.trimmingCharacters(in: .whitespaces)
            if trimmed.hasPrefix("```") {
                fenced.toggle()
                if !fenced {
                    blocks.append(.code(listing, gap: paragraphGap))
                    listing = []
                    gap = paragraphGap
                } else {
                    closeParagraph()
                    gap = paragraphGap
                }
                continue
            }
            if fenced {
                listing.append(raw)
            } else if trimmed.isEmpty {
                closeParagraph()
                gap = paragraphGap
            } else if trimmed.hasPrefix("#") {
                closeParagraph()
                blocks.append(.heading(String(trimmed.drop(while: { $0 == "#" })
                    .trimmingCharacters(in: .whitespaces)), gap: headingGap))
                gap = paragraphGap
            } else {
                let line = inline(raw, repo: repo)
                // A line that carries a reference leaves the paragraph and becomes a block of its
                // own, so the pointer can change over it and only over it.
                if line.runs.contains(where: { $0.link != nil }) {
                    closeParagraph()
                    blocks.append(.prose(line, gap: gap, references: true))
                    gap = lineGap
                } else {
                    paragraph.append(line)
                }
            }
        }
        // A fence somebody never closed is still a listing, and dropping it would drop the half of
        // the issue under it.
        if !listing.isEmpty { blocks.append(.code(listing, gap: paragraphGap)) }
        closeParagraph()
        return blocks
    }

    /// Inline only, and whitespace preserved: the full syntax reflows a document into paragraphs of
    /// its own, and an issue body is a list of bullets and indented lines far more often than it is
    /// prose. A body Markdown cannot parse is shown verbatim rather than dropped.
    private static func inline(_ line: String, repo: String) -> AttributedString {
        let source = linked(line, repo: repo)
        return (try? AttributedString(
            markdown: source,
            options: .init(allowsExtendedAttributes: false,
                           interpretedSyntax: .inlineOnlyPreservingWhitespace,
                           failurePolicy: .returnPartiallyParsedIfPossible)))
            ?? AttributedString(line)
    }

    /// The two links GitHub writes into every issue, made real: `#123`, which is that issue or the
    /// pull request it became — one URL answers for both — and a bare address, which Markdown on its
    /// own leaves as text.
    ///
    /// Done to the Markdown before it is parsed, so the parser stays the only thing here that has to
    /// understand a link. Never inside a code span: between backticks a `#123` is somebody writing
    /// ABOUT a reference, and a link there would be one the author did not make.
    private static func linked(_ line: String, repo: String) -> String {
        guard repo.contains("/") else { return line }
        return line.components(separatedBy: "`")
            .enumerated()
            .map { index, piece in index.isMultiple(of: 2) ? addresses(references(piece, repo: repo)) : piece }
            .joined(separator: "`")
    }

    /// Not every `#` before digits is a reference: `claude/issue-57#2` and `#2` inside a word are
    /// not, and neither is the `&#8212;` of an escaped entity. What comes before is matched and
    /// written back rather than looked behind at — Swift's regexes have no lookbehind.
    private static func references(_ piece: String, repo: String) -> String {
        piece.replacing(/([^A-Za-z0-9_\/&]|^)#([0-9]+)/) { match in
            "\(match.1)[#\(match.2)](https://github.com/\(repo)/issues/\(match.2))"
        }
    }

    /// A bare address, which Markdown leaves as text. Anything already inside a link — the `(` of a
    /// destination, an autolink's `<` — is left alone, including the links the pass above just wrote.
    private static func addresses(_ piece: String) -> String {
        piece.replacing(/([^(<\[]|^)(https?:\/\/[^\s)>\]]+)/) { match in "\(match.1)<\(match.2)>" }
    }
}
