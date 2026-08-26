import AppKit
import SwiftUI
import Testing

@testable import telar

/// The two numbers the inspector's new shape rests on, read out loud.
///
/// The panel used to be a sum of constants — 260 pt of unit facts, 380 of run facts, a 200 pt floor
/// under the log, two headers and a button bar — against a column that is 508 pt at the window's
/// minimum. A stack taller than the column it is given is clipped at both ends: the issue number
/// went up behind the toolbar, `Stop this run` went off the bottom edge, and where the middle
/// scroller ran out a subagent row was sliced through the middle of its own text.
///
/// What replaced it has exactly two things that may grow — the fan-out list and the log — and the
/// list is bounded by counting its rows rather than by measuring what it holds, because a section
/// that measures itself and hands the answer back to the container it was measured in is the
/// feedback loop `PanelView` has already paid for. Arithmetic over a constant is only honest while
/// the row really is that constant, and a stack only fits while the last flexible thing in it has no
/// floor. Neither of those is visible in a diff; both are here.
@MainActor
@Suite("The inspector's stack fits the column it is given")
struct InspectorLayoutTests {
    /// The height a tree asks for when it is offered exactly this much. Asked of a real hosting
    /// controller rather than argued about: this is the question `NSSplitView` puts to the column,
    /// and an answer larger than the proposal is the overflow that does the clipping.
    private func asks(_ view: some View, given room: CGSize) -> CGFloat {
        NSHostingController(rootView: view).sizeThatFits(in: room).height
    }

    /// Everything above the fan-out, at the heights those blocks really come out at: an identity
    /// block, the unit's state, the run's own line, the phase rail and five one-line facts. Rigid on
    /// purpose — that is the whole point of pinning them.
    private func pinned(_ height: CGFloat) -> some View {
        Color.clear.frame(height: height)
    }

    private func fanOut(rows: Int) -> some View {
        ScrollView {
            VStack(spacing: 0) {
                ForEach(0..<rows, id: \.self) { _ in
                    Color.clear.frame(height: Metrics.subagentRow)
                }
            }
        }
        .frame(maxHeight: min(Metrics.subagentListMax, CGFloat(rows) * Metrics.subagentRow))
    }

    /// The log: the last flexible thing in the stack, and the one that yields. A `ScrollView` is
    /// greedy, so with no floor of its own it takes whatever is left and nothing more. Its own
    /// header is the one rigid point in it, and it is measured here because it is a floor — a small
    /// one, and the only one this stack is allowed.
    private var log: some View {
        VStack(spacing: 0) {
            pinned(31)
            ScrollView { Color.clear.frame(height: 4_000) }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }

    private func stack(rows: Int, logFloor: CGFloat?) -> some View {
        VStack(spacing: 0) {
            pinned(96)   // the unit's identity
            pinned(70)   // its state
            pinned(58)   // the run's line
            pinned(48)   // the phase rail
            pinned(104)  // five facts, one line each
            pinned(31)   // the fan-out's header
            fanOut(rows: rows)
            log.frame(minHeight: logFloor ?? 0)
            pinned(56)   // the buttons
        }
    }

    /// The rule, at every height a column can really be: the window's own minimum, its ideal, and a
    /// screen somebody has actually maximised.
    @Test("However tall the column, the stack asks for exactly it and never more")
    func theStackNeverOverflows() {
        for room in [CGFloat(508), 560, 708, 900, 1_200] {
            for rows in [1, 2, 4, 6, 20] {
                let asked = asks(stack(rows: rows, logFloor: nil),
                                 given: CGSize(width: Metrics.inspectorWidth, height: room))
                #expect(asked <= room + 0.5,
                        "\(rows) subagents in a \(Int(room)) pt column asked for \(Int(asked))")
            }
        }
    }

    /// Not a test of the stack: a test of the assumption it rests on. The floor under the log is
    /// exactly what the old panel had, and it is what made every one of those sums overflow. If this
    /// ever stops overflowing, the rule above is guarding against something that no longer happens
    /// and it is passing by measuring nothing.
    @Test("The floor the log used to have is what made it overflow")
    func theFloorIsTheMechanism() {
        let asked = asks(stack(rows: 4, logFloor: 200),
                         given: CGSize(width: Metrics.inspectorWidth, height: 508))
        #expect(asked > 508,
                "measured \(Int(asked)) pt; the overflow this shape was built to end is gone")
    }

    /// The cap is a whole number of rows. A ceiling that lands between two of them is a list that
    /// ends mid-glyph even when nothing is squeezing it, which is the exact fault the fan-out's
    /// fade-out was added to stop reading as a rendering bug.
    @Test("The fan-out's ceiling is a whole number of rows")
    func theCeilingIsRowAligned() {
        let rows = Metrics.subagentListMax / Metrics.subagentRow
        #expect(rows == rows.rounded())
        #expect(rows >= 3, "fewer than three rows of fan-out is not a list, it is a preview")
    }

    /// The log's own framing, off the log's own lines. Everything the engine writes is stamped
    /// `[hh:mm:ss] `, and splitting that off is what gives the body a column to wrap inside instead
    /// of restarting at the margin under the next line's timestamp. It is presentation of telar's
    /// own punctuation and not a reading of somebody else's text, which is why the match is exact:
    /// an agent's own line that merely happens to open with a bracket keeps every character.
    @Test("Only telar's own timestamp is taken off a log line")
    func onlyTheStampIsSplit() {
        #expect(LogLine.split("[17:05:37] · launching")
                == LogLine.Parts(time: "17:05:37", indent: 0, body: "· launching"))

        // The engine's own nesting, counted rather than carried: it becomes an offset that the
        // wrapped rows of a long entry hang from too.
        #expect(LogLine.split("[19:04:54]   worktree: /Users/…")
                == LogLine.Parts(time: "19:04:54", indent: 2, body: "worktree: /Users/…"))

        // No space after the bracket, which the engine does write on its rule lines.
        #expect(LogLine.split("[20:31:28]done in 1h26m34s").body == "done in 1h26m34s")

        for foreign in ["[warn] could not read the lockfile",
                        "[17:05] half a stamp",
                        "[1a:05:37] not a time",
                        "   indented by the agent, not by telar",
                        "no stamp at all",
                        "",
                        "[17:05:37"] {
            #expect(LogLine.split(foreign) == LogLine.Parts(time: "", indent: 0, body: foreign),
                    "rewrote “\(foreign)”")
        }
    }

    /// And the row really is that height. Two lines of the app's own type, with the row's own
    /// spacing between them: if either size grows past what the constant holds, the arithmetic that
    /// counts rows goes short by a point on every one of them and the last row lands back under the
    /// hairline it was moved out from under.
    @Test("Two lines of the app's type fit inside a subagent row")
    func theRowHoldsWhatItSays() {
        let lines = VStack(alignment: .leading, spacing: 3) {
            Text("general-purpose").font(Typography.body).lineLimit(1)
            Text("Edit export/stream.go").font(Typography.meta).lineLimit(1)
        }
        let needed = asks(lines, given: CGSize(width: 320, height: CGFloat.greatestFiniteMagnitude))
        #expect(needed <= Metrics.subagentRow,
                "two lines measured \(needed) pt against a row of \(Metrics.subagentRow)")
    }
}
