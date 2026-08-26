import AppKit
import SwiftUI
import Testing

@testable import telar

/// The rule `Pane` exists for, on its own: what a hosted tree answers when AppKit asks how small it
/// can be.
///
/// Every case here is a crash somebody shipped. The app went down six times with
/// `NSGenericException` out of `SplitViewChildController.hostingView(_:didUpdateMinSize:maxSize:)`,
/// and six views were each fixed by hand — a floor under one scroller, a line limit on one
/// sentence, 120 pt of hysteresis on one threshold. None of those fixes could be tested, because
/// what they were protecting was a number nothing ever read out loud. This is that number.
@Suite("A pane's minimum is a constant")
struct PaneRuleTests {
    private let floor = CGSize(width: 704, height: 320)

    /// The crash, in one line: a sentence free to wrap, measured at zero width, is four thousand
    /// points tall, and a window asked for a minimum of four thousand points never settles.
    @Test("A subtree that is unbounded at zero width cannot reach the minimum")
    func unboundedContentIsAbsorbed() {
        let answer = Pane.size(for: .zero, floor: floor) { _ in
            CGSize(width: 12, height: 4_000)
        }
        #expect(answer == floor)
    }

    /// The half that `Metrics.trackGiveBackWidth` is holding off with hysteresis: a minimum does not
    /// have to be too TALL to bring the window down, only to disagree with itself between two
    /// passes. An answer that never looks at the content cannot disagree with itself.
    @Test("The minimum is the same answer whatever the content would have said")
    func theMinimumIgnoresTheContent() {
        let measurements: [CGSize] = [
            CGSize(width: 12, height: 4_000),
            CGSize(width: 12, height: 40),
            CGSize(width: 970, height: 612),
            CGSize(width: CGFloat.infinity, height: CGFloat.infinity),
        ]
        for measured in measurements {
            #expect(Pane.size(for: .zero, floor: floor) { _ in measured } == floor)
        }
    }

    @Test("Below the floor the content is not measured at all")
    func theContentIsNeverAsked() {
        var asked = false
        _ = Pane.size(for: .zero, floor: floor) { _ in
            asked = true
            return .zero
        }
        #expect(asked == false)
    }

    /// A proposal is a minimum query at any width under the floor, not only at exactly zero: AppKit
    /// narrows a split view child down to find where it stops fitting.
    @Test("Any width under the floor is the question, not a layout")
    func narrowProposalsAreAllTheQuestion() {
        for width in [CGFloat(0), 1, 100, 703] {
            let answer = Pane.size(for: ProposedViewSize(width: width, height: 400), floor: floor) {
                _ in CGSize(width: width, height: 4_000)
            }
            #expect(answer == floor, "a \(width) pt proposal was laid out instead of answered")
        }
    }

    /// The other side of it: a pane is not a `frame`. At a width it is really drawn at, the content
    /// decides the height, and a board of forty rows is as tall as forty rows.
    @Test("At a real width the content decides the height")
    func realWidthsAreMeasured() {
        let answer = Pane.size(for: ProposedViewSize(width: 970, height: 612), floor: floor) { _ in
            CGSize(width: 970, height: 3_100)
        }
        #expect(answer == CGSize(width: 970, height: 3_100))
    }

    /// An unspecified proposal is the ideal size, and an infinite one the maximum. Neither is the
    /// minimum, so neither may be clamped: a pane that answered the maximum with its floor would
    /// pin the window to 704 pt wide.
    @Test("The ideal and the maximum are the content's own")
    func theIdealAndMaximumPassThrough() {
        let ideal = Pane.size(for: .unspecified, floor: floor) { _ in
            CGSize(width: 500, height: 200)
        }
        #expect(ideal == CGSize(width: 704, height: 200))

        let maximum = Pane.size(for: .infinity, floor: floor) { _ in
            CGSize(width: CGFloat.infinity, height: CGFloat.infinity)
        }
        #expect(maximum.width == .infinity)
        #expect(maximum.height == .infinity)
    }
}

/// The same rule, measured through AppKit rather than argued about — the pane is only worth
/// anything if the number it returns is the number `NSHostingView` hands the split view.
@MainActor
@Suite("What AppKit is actually handed")
struct PaneHostingTests {
    /// Two paragraphs that must not be truncated: `fixedSize(horizontal: false, vertical: true)` is
    /// what turns a sentence into an unbounded height, and it is the shape of every band, empty
    /// state and inspector field this crash has come out of. Nine of them are in the app.
    ///
    /// Without it a `Text` reports no minimum at all — it truncates rather than wraps when asked how
    /// small it can be — which is why the plain sentence is measured here too. Getting this wrong is
    /// what a first version of this suite did: it asserted the mechanism on a fixture that never
    /// triggered it, and passed by measuring nothing.
    private var paragraphs: some View {
        VStack(alignment: .leading, spacing: 0) {
            Text(String(repeating: "a sentence nobody thought to bound ", count: 30))
            Text(String(repeating: "and another one under it ", count: 30))
        }
    }

    private var unbounded: some View {
        paragraphs.fixedSize(horizontal: false, vertical: true)
    }

    /// What AppKit reads off a hosting view told to publish its minimum size — the number that
    /// reaches `SplitViewChildController.hostingView(_:didUpdateMinSize:maxSize:)`. It has to be
    /// asked inside a window: outside one there is no layout engine to answer from, and
    /// `NSHostingController.sizeThatFits(in:)` is a different question that measures with truncation
    /// and never sees this at all.
    private func minimum(of view: some View) -> CGSize {
        let host = NSHostingView(rootView: view)
        host.sizingOptions = [.minSize]
        host.translatesAutoresizingMaskIntoConstraints = false
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 900, height: 700),
                              styleMask: [.titled, .resizable], backing: .buffered, defer: true)
        window.contentView = NSView(frame: .zero)
        window.contentView?.addSubview(host)
        window.layoutIfNeeded()
        return host.fittingSize
    }

    /// Not a test of our code: a test of the assumption the whole design rests on. Measured at
    /// 23_520 pt against a window 1_041 pt tall, on macOS 27. If it ever stops being true, `Pane` is
    /// guarding against something that no longer happens, and this is where that shows.
    @Test("Unheld, a fixed-size paragraph reports a minimum no window can satisfy")
    func theMechanismIsReal() {
        let loose = minimum(of: unbounded)
        #expect(loose.height > Metrics.windowMin.height,
                "measured \(loose.height) pt; the mechanism this pane guards against is gone")
    }

    /// The flexible frame the window already had over its detail pane, which looks like it should
    /// bound this and does not. It is here because it is the fix somebody reaches for first.
    @Test("A flexible frame does not absorb it")
    func aFlexibleFrameIsNotEnough() {
        let framed = minimum(of: unbounded.frame(maxWidth: .infinity, maxHeight: .infinity))
        #expect(framed.height > Metrics.windowMin.height)
    }

    @Test("Held, the same tree reports the pane's floor")
    func theFloorIsWhatReachesAppKit() {
        let held = minimum(of: unbounded.pane(.detail))
        #expect(held == PaneFloor.detail.size)
    }

    /// A pane is not a cap on what the view may be, only on what it may DEMAND. A tree that is
    /// perfectly bounded goes through it saying exactly what it said before.
    @Test("A bounded tree is not changed by being held")
    func aBoundedTreeIsUntouched() {
        let bounded = paragraphs.lineLimit(2)
        #expect(minimum(of: bounded).height <= PaneFloor.detail.size.height)
        #expect(minimum(of: bounded.pane(.detail)) == PaneFloor.detail.size)
    }

    /// The floors have to agree with what the window was told elsewhere: a detail pane claiming a
    /// wider minimum than the window's own is two minima contradicting each other, which is the
    /// failure `Pane` exists to end arriving by the door it came in through.
    @Test("Every floor fits inside the window it is hosted in")
    func theFloorsAgreeWithTheWindow() {
        #expect(PaneFloor.detail.size.width + Metrics.sidebarWidth <= Metrics.windowMin.width)
        #expect(PaneFloor.detail.size.height <= Metrics.windowMin.height)
        #expect(PaneFloor.inspector.size.width == Metrics.inspectorMinWidth)
        #expect(PaneFloor.inspector.size.height <= Metrics.windowMin.height)
    }
}
