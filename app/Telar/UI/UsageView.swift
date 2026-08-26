import SwiftUI

/// What the agents on this machine are spending, and where it actually goes.
///
/// The screen is built around one finding: what an agent WRITES is a small fraction of the bill, and
/// the rest is the conversation it re-reads on every tool call. So the composition bar comes before
/// the timeline, and the timeline before the models — a screen that opened on "opus is 58%" would
/// send you to change a model, which is the smaller half of the answer.
struct UsageView: View {
    var repo: RepoModel

    @Environment(\.colorScheme) private var scheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var model: UsageModel?

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 0) {
                if let report = model?.report {
                    headline(report)
                    composition(report)
                    timeline(report)
                    sources(report)
                    live(report)
                    breakdown(report)
                    footer(report)
                } else {
                    waiting
                }
            }
            .padding(.bottom, Metrics.groupSpacing)
        }
        .background(Palette.bg(scheme))
        .task(id: repo.id) {
            let fresh = UsageModel(client: repo.client)
            model = fresh
            fresh.start()
        }
        .onDisappear { model?.stop() }
    }

    // MARK: - The three figures

    private func headline(_ report: UsageReport) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .top, spacing: 32) {
                figure("Today", report.today.cost)
                figure("Last 12 hours", report.window.cost)
                figure("Last 30 days", report.total.cost)
                Spacer()
                sectionPicker(report)
            }
            Text(caption(report))
                .font(Typography.meta)
                .foregroundStyle(.primary.opacity(Typography.metaOpacity))
        }
        .padding(.horizontal, Metrics.contentMargin)
        .padding(.vertical, 16)
        .overlay(alignment: .bottom) { Hairline() }
    }

    private func figure(_ title: String, _ cost: Double) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(Spend.money(cost))
                .font(Typography.display)
                .monospacedDigit()
            Text(title)
                .font(Typography.label)
                .foregroundStyle(.primary.opacity(Typography.metaOpacity))
        }
    }

    /// The section, as a menu, next to the figures it cuts. The list is the report's own catalogue,
    /// which is never filtered — a picker built from a cut report would have one entry in it and no
    /// way back to the whole machine.
    private func sectionPicker(_ report: UsageReport) -> some View {
        Picker("Project", selection: Binding(
            get: { model?.project ?? "" },
            set: { model?.show(project: $0) })
        ) {
            Text("Everything on this machine").tag("")
            Divider()
            ForEach(report.byProject) { project in
                Text("\(project.name) · \(Spend.money(project.totals.cost))").tag(project.name)
            }
        }
        .pickerStyle(.menu)
        .labelsHidden()
        .frame(width: 260)
    }

    /// Says what the figures are and what they are not: a plan is not billed per token, and a number
    /// that looks like an invoice and is not would be worse than no number at all.
    private func caption(_ report: UsageReport) -> String {
        var line = report.project.map { "Everything below is \($0) alone. " } ?? ""
        line += "At list prices, from \(report.files) transcripts on this machine. "
            + "Your plan is not billed per token — this is the size of the work, not an invoice."
        if report.warming {
            line = "Still reading the transcripts for the first time: these totals are partial. " + line
        }
        if !report.unpriced.isEmpty {
            line += " No published price for \(report.unpriced.joined(separator: ", ")): "
                + "their tokens are counted and their cost is not."
        }
        return line
    }

    // MARK: - Where it goes

    private func composition(_ report: UsageReport) -> some View {
        band("Where it goes") {
            VStack(alignment: .leading, spacing: 12) {
                StackedBar(parts: report.byPart, whole: report.total.cost)
                    .frame(height: 22)

                HStack(spacing: 18) {
                    ForEach(report.byPart) { part in
                        HStack(spacing: 6) {
                            RoundedRectangle(cornerRadius: 2)
                                .fill(Spend.color(part.name, scheme))
                                .frame(width: 10, height: 10)
                            Text(part.name).font(Typography.meta)
                            Text(Spend.percent(part.totals.cost, of: report.total.cost))
                                .font(Typography.meta)
                                .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                        }
                    }
                    Spacer()
                }

                if let ratio = report.total.reread {
                    Text("\(Spend.round(ratio)) tokens re-read for every one written. "
                         + "A conversation is re-sent whole on every tool call, so what a session "
                         + "costs is set by how long it has grown, not by how much it answers.")
                        .font(Typography.body)
                        .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
    }

    // MARK: - The two timelines

    private func timeline(_ report: UsageReport) -> some View {
        band("Last 12 hours") {
            VStack(alignment: .leading, spacing: 6) {
                Bars(points: report.recent, tone: Palette.accent, reduced: reduceMotion)
                    .frame(height: 96)
                axis(from: report.recent.first?.at, to: report.recent.last?.at, format: .hour)
            }
        }
    }

    private func breakdown(_ report: UsageReport) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            band("Last 30 days") {
                VStack(alignment: .leading, spacing: 6) {
                    Bars(points: report.daily, tone: Palette.accent2, reduced: reduceMotion)
                        .frame(height: 72)
                    axis(from: report.daily.first?.at, to: report.daily.last?.at, format: .day)
                }
            }
            // Above the models and on the same terms as "whose work": a loop that has only ever
            // talked to one endpoint says nothing here, and one that has moved its implementing
            // roles somewhere cheaper has this as the first line it wants.
            if let providers = report.byProvider, providers.filter({ $0.totals.cost > 0 }).count > 1 {
                band("By provider") {
                    shares(providers, whole: report.total.cost, limit: 4)
                }
            }
            band("By model") {
                shares(report.byModel, whole: report.total.cost, limit: 6)
            }
            projects(report)
        }
    }

    /// The catalogue, and the way into a section: the picker above is for finding a name you already
    /// know, and this is for the far more common question — which of these is costing me the most,
    /// and what is inside it.
    ///
    /// Measured against the machine and not against the section being shown: a row at 100% under a
    /// cut report is not a reading anybody can use.
    private func projects(_ report: UsageReport) -> some View {
        let whole = report.byProject.reduce(0) { $0 + $1.totals.cost }
        return band("Projects") {
            VStack(alignment: .leading, spacing: 0) {
                ProjectRow(name: "Everything on this machine", cost: whole, whole: whole,
                           chosen: report.project == nil) { model?.show(project: "") }
                ForEach(report.byProject) { project in
                    ProjectRow(name: project.name, cost: project.totals.cost, whole: whole,
                               chosen: report.project == project.name) {
                        model?.show(project: project.name)
                    }
                }
            }
        }
    }

    private enum AxisFormat { case hour, day }

    private func axis(from: Date?, to: Date?, format: AxisFormat) -> some View {
        HStack {
            Text(stamp(from, format)).font(Typography.meta)
            Spacer()
            Text(stamp(to, format)).font(Typography.meta)
        }
        .foregroundStyle(.primary.opacity(Typography.metaOpacity))
    }

    private func stamp(_ date: Date?, _ format: AxisFormat) -> String {
        guard let date else { return "" }
        switch format {
        case .hour: return date.formatted(.dateTime.hour().minute())
        case .day: return date.formatted(.dateTime.month(.abbreviated).day())
        }
    }

    // MARK: - Whose work

    /// Only where the answer is a comparison. Cut to a repository the loop has never touched, the
    /// three rows are one figure and two zeroes, which says nothing and takes a band to say it.
    @ViewBuilder
    private func sources(_ report: UsageReport) -> some View {
        if report.bySource.filter({ $0.totals.cost > 0 }).count > 1 {
            sourceBand(report)
        }
    }

    private func sourceBand(_ report: UsageReport) -> some View {
        band("Whose work") {
            VStack(alignment: .leading, spacing: 10) {
                ForEach(UsageSource.allCases, id: \.self) { source in
                    let totals = report.bySource.first { $0.name == source.rawValue }?.totals ?? .zero
                    HStack(alignment: .firstTextBaseline, spacing: 12) {
                        VStack(alignment: .leading, spacing: 1) {
                            Text(source.title).font(Typography.body)
                            Text(source.explanation)
                                .font(Typography.meta)
                                .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                        }
                        .frame(width: 200, alignment: .leading)
                        Proportion(value: totals.cost, whole: report.total.cost,
                                   tone: source == .loop ? Palette.accent : Palette.text(scheme).opacity(0.3))
                        Text(Spend.money(totals.cost))
                            .font(Typography.meta)
                            .frame(width: 76, alignment: .trailing)
                        Text(Spend.percent(totals.cost, of: report.total.cost))
                            .font(Typography.meta)
                            .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                            .frame(width: 40, alignment: .trailing)
                    }
                }
            }
        }
    }

    // MARK: - Working now

    private func live(_ report: UsageReport) -> some View {
        band("Working now") {
            if report.live.isEmpty {
                Text("No session has written anything in the last ten minutes.")
                    .font(Typography.body)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
            } else {
                VStack(alignment: .leading, spacing: 0) {
                    HStack(spacing: 12) {
                        Text("WHERE").frame(width: 210, alignment: .leading)
                        Text("MODEL").frame(width: 130, alignment: .leading)
                        Text("CONTEXT").frame(width: 80, alignment: .trailing)
                        Text("SPENT").frame(width: 76, alignment: .trailing)
                        Spacer()
                    }
                    .font(Typography.label)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                    .padding(.bottom, 6)

                    ForEach(report.live) { session in
                        LiveRow(session: session, peak: report.live.map(\.context).max() ?? 1,
                                naming: report.project == nil)
                    }
                }
            }
        }
    }

    private func footer(_ report: UsageReport) -> some View {
        Text("Read \(report.readAt.formatted(.dateTime.hour().minute().second())) · "
             + "\(report.total.messages.formatted()) model calls in the last 30 days")
            .font(Typography.meta)
            .foregroundStyle(.primary.opacity(Typography.metaOpacity))
            .padding(.horizontal, Metrics.contentMargin)
            .padding(.top, 4)
    }

    private var waiting: some View {
        VStack(spacing: 8) {
            if let failure = model?.failure {
                Text("The daemon could not answer").font(Typography.title)
                Text(failure)
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
            } else {
                ProgressView().controlSize(.small)
                Text("Reading the transcripts…")
                    .font(Typography.body)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
            }
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 80)
    }

    // MARK: - Pieces

    private func band<Content: View>(_ title: String, @ViewBuilder content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(title.uppercased())
                .font(Typography.label)
                .foregroundStyle(.primary.opacity(Typography.metaOpacity))
            content()
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, Metrics.contentMargin)
        .padding(.vertical, 16)
        .overlay(alignment: .bottom) { Hairline() }
    }

    private func shares(_ slices: [UsageSlice], whole: Double, limit: Int) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            ForEach(slices.prefix(limit)) { slice in
                HStack(spacing: 12) {
                    Text(slice.name)
                        .font(Typography.body)
                        .lineLimit(1)
                        .frame(width: 200, alignment: .leading)
                    Proportion(value: slice.totals.cost, whole: whole,
                               tone: Palette.text(scheme).opacity(0.3))
                    Text(Spend.money(slice.totals.cost))
                        .font(Typography.meta)
                        .frame(width: 76, alignment: .trailing)
                    Text(Spend.percent(slice.totals.cost, of: whole))
                        .font(Typography.meta)
                        .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                        .frame(width: 40, alignment: .trailing)
                }
            }
            if slices.count > limit {
                Text("\(slices.count - limit) more")
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
            }
        }
    }
}

/// One row of the catalogue, and the control that sections the screen. A whole row and not a link:
/// the target is the row, so the pointer lands on it wherever it is on the way down the list.
private struct ProjectRow: View {
    var name: String
    var cost: Double
    var whole: Double
    var chosen: Bool
    var choose: () -> Void

    @Environment(\.colorScheme) private var scheme

    var body: some View {
        Button(action: choose) {
            HStack(spacing: 12) {
                Text(name)
                    .font(Typography.body)
                    .fontWeight(chosen ? .semibold : .regular)
                    .lineLimit(1)
                    .frame(width: 200, alignment: .leading)
                Proportion(value: cost, whole: whole,
                           tone: chosen ? Palette.accent : Palette.text(scheme).opacity(0.3))
                Text(Spend.money(cost))
                    .font(Typography.meta)
                    .frame(width: 76, alignment: .trailing)
                Text(Spend.percent(cost, of: whole))
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                    .frame(width: 40, alignment: .trailing)
            }
            .padding(.horizontal, 6)
            .frame(height: Metrics.secondaryRow)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(chosen ? Palette.accent.opacity(0.10) : .clear,
                        in: .rect(cornerRadius: Metrics.tagRadius))
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
    }
}

/// One session that is working right now. The context bar is the point of the row: it is what the
/// next tool call will be charged for, and the only number here that says what the next hour will
/// cost rather than what the last one did.
private struct LiveRow: View {
    var session: UsageSession
    var peak: Int
    /// True in the general view, where a worktree name on its own —`claude-issue-306`— does not say
    /// which repository it belongs to.
    var naming: Bool

    @Environment(\.colorScheme) private var scheme

    var body: some View {
        HStack(spacing: 12) {
            HStack(spacing: 4) {
                if session.subagent {
                    Image(systemName: "arrow.turn.down.right")
                        .font(.system(size: 9))
                        .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                }
                Text(where_)
                    .font(Typography.body)
                    .lineLimit(1)
                    .help(session.label)
                StateMark(tone: session.source == "loop" ? .live : .absent, size: 7)
            }
            .frame(width: 210, alignment: .leading)

            Text(session.model)
                .font(Typography.meta)
                .lineLimit(1)
                .frame(width: 130, alignment: .leading)

            HStack(spacing: 6) {
                Proportion(value: Double(session.context), whole: Double(max(peak, 1)),
                           tone: context(session.context))
                    .frame(width: 44)
                Text(Spend.tokens(session.context))
                    .font(Typography.meta)
                    .frame(width: 46, alignment: .trailing)
            }
            .frame(width: 80 + 16, alignment: .trailing)

            Text(Spend.money(session.totals.cost))
                .font(Typography.meta)
                .frame(width: 76, alignment: .trailing)
            Spacer()
        }
        .frame(height: Metrics.secondaryRow)
    }

    private var where_: String {
        let name = session.branch ?? session.label
        guard naming, session.project != name, !session.project.isEmpty else { return name }
        return "\(session.project) · \(name)"
    }

    /// Amber past 300k. Not a state and not an error — nothing is broken — but it is the one reading
    /// on this screen that a human can act on while it is still true: split the session, or watch it
    /// cost six times as much per call for the rest of the afternoon.
    private func context(_ tokens: Int) -> Color {
        tokens >= 300_000 ? StateTone.attention.color(scheme) : Palette.text(scheme).opacity(0.3)
    }
}

/// The composition of one whole, in one bar. Parts under a pixel are dropped rather than rounded up:
/// a sliver that cannot be seen still moves everything after it.
private struct StackedBar: View {
    var parts: [UsageSlice]
    var whole: Double

    @Environment(\.colorScheme) private var scheme

    var body: some View {
        GeometryReader { geometry in
            HStack(spacing: 1) {
                ForEach(parts) { part in
                    let share = whole > 0 ? part.totals.cost / whole : 0
                    let width = geometry.size.width * share
                    if width >= 1 {
                        Rectangle()
                            .fill(Spend.color(part.name, scheme))
                            .frame(width: width)
                    }
                }
            }
            .clipShape(RoundedRectangle(cornerRadius: Metrics.tagRadius))
        }
    }
}

/// One value against a whole, as a track. The rail is always drawn: a row with nothing in it has to
/// stay a row, or the column stops being readable as a column.
private struct Proportion: View {
    var value: Double
    var whole: Double
    var tone: Color

    @Environment(\.colorScheme) private var scheme

    var body: some View {
        GeometryReader { geometry in
            ZStack(alignment: .leading) {
                RoundedRectangle(cornerRadius: 2)
                    .fill(Palette.text(scheme).opacity(0.08))
                RoundedRectangle(cornerRadius: 2)
                    .fill(tone)
                    .frame(width: max(0, min(1, whole > 0 ? value / whole : 0)) * geometry.size.width)
            }
        }
        .frame(height: 6)
    }
}

/// A timeline as bars. Every bucket is drawn, including the empty ones: an hour with nothing in it
/// is the loop asleep, and it has to be as visible as an hour on fire.
private struct Bars: View {
    var points: [UsagePoint]
    var tone: Color
    var reduced: Bool

    @Environment(\.colorScheme) private var scheme

    var body: some View {
        let peak = points.map(\.totals.cost).max() ?? 0
        GeometryReader { geometry in
            HStack(alignment: .bottom, spacing: 1) {
                ForEach(points) { point in
                    let share = peak > 0 ? point.totals.cost / peak : 0
                    RoundedRectangle(cornerRadius: 1)
                        .fill(point.totals.cost > 0 ? tone : Palette.text(scheme).opacity(0.06))
                        .frame(height: max(1, geometry.size.height * share))
                        .help("\(point.at.formatted(.dateTime.month().day().hour().minute())) · "
                              + Spend.money(point.totals.cost))
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .bottom)
            .animation(reduced ? nil : .easeOut(duration: 0.2), value: peak)
        }
    }
}

/// How money, tokens and shares are written, in one place: three views print each of them and a
/// column where the same number is formatted two ways is unreadable as a column.
enum Spend {
    static func money(_ value: Double) -> String {
        if value >= 100 { return "$\(Int(value.rounded()).formatted())" }
        if value >= 1 { return String(format: "$%.2f", value) }
        return value > 0 ? String(format: "$%.3f", value) : "$0"
    }

    static func tokens(_ value: Int) -> String {
        switch value {
        case 1_000_000_000...: return String(format: "%.1fB", Double(value) / 1e9)
        case 1_000_000...: return String(format: "%.0fM", Double(value) / 1e6)
        case 1_000...: return String(format: "%.0fk", Double(value) / 1e3)
        default: return "\(value)"
        }
    }

    static func percent(_ part: Double, of whole: Double) -> String {
        guard whole > 0 else { return "—" }
        let share = part / whole * 100
        return share < 1 && share > 0 ? "<1%" : "\(Int(share.rounded()))%"
    }

    static func round(_ value: Double) -> String { "\(Int(value.rounded()))" }

    /// The accent is what the agents actually produced; everything else is the toll paid to send the
    /// conversation again, and it is painted in the page's own ink so the bar reads at a glance as
    /// mostly toll. Colour carries no state here — nothing on this screen is asking anything of you.
    static func color(_ part: String, _ scheme: ColorScheme) -> Color {
        switch part {
        case "output": return Palette.accent
        case "cache read": return Palette.text(scheme).opacity(0.34)
        case "cache write": return Palette.text(scheme).opacity(0.20)
        default: return Palette.text(scheme).opacity(0.10)
        }
    }
}
