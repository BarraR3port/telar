import OSLog
import Synchronization
import SwiftUI

/// The floor one hosting boundary reports, and never exceeds.
///
/// One value per boundary: each is asked by a different AppKit container, and each has a different
/// width it will really be drawn at. The width has to agree with what that container was already
/// told elsewhere — a pane that claims a wider minimum than the window's own is two minima
/// contradicting each other, which is the failure this type exists to end, arriving by the door it
/// came in through.
struct PaneFloor: Sendable {
    var label: String
    var size: CGSize

    /// The window's detail column: the window's own minimum width, less the sidebar's fixed 216.
    static let detail = PaneFloor(
        label: "detail",
        size: CGSize(width: Metrics.windowMin.width - Metrics.sidebarWidth, height: 320))

    /// The inspector column, at the narrowest `inspectorColumnWidth` grants it.
    static let inspector = PaneFloor(
        label: "inspector",
        size: CGSize(width: Metrics.inspectorMinWidth, height: 320))
}

/// The one place a SwiftUI tree answers AppKit's question "how small can you be?".
///
/// AppKit asks a split view's child for a minimum size, and SwiftUI answers by measuring the tree
/// against a proposal of zero. Measured that narrow, anything of unbounded height — a sentence free
/// to wrap, a `fixedSize` stack, a scroller with no floor — answers with a height no window can
/// satisfy, and a minimum the window cannot satisfy is a constraint pass that never settles: AppKit
/// runs out of passes and throws `NSGenericException` from
/// `SplitViewChildController.hostingView(_:didUpdateMinSize:maxSize:)`. A minimum that merely
/// DISAGREES with itself between two passes does the same thing one pass at a time, which is what
/// `Metrics.trackGiveBackWidth` is holding off with 120 pt of hysteresis.
///
/// A pane answers that question from a constant, and does not measure its content to do it. So
/// nothing inside a pane can reach the window's minimum, move it, or bring the window down — no
/// matter what anybody adds inside later. That is the whole point of the type. This crash has been
/// fixed six times, in six views, by six different means, and every one of those fixes was a
/// promise that the next `Text` somebody wrote would remember to bound itself.
///
/// It is not a licence to write unbounded text: a sentence with no `lineLimit` still lays out badly
/// at a narrow width, it just no longer takes the window with it. In DEBUG a pane says which one it
/// is holding, once — which is more than the crash can, because the throw happens inside AppKit's
/// own layout pass and its backtrace names no view of ours at all.
struct Pane: Layout {
    var floor: PaneFloor

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let content = subviews.first else { return floor.size }
        audit(proposal, content)
        return Self.size(for: proposal, floor: floor.size) { content.sizeThatFits($0) }
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize,
                       subviews: Subviews, cache: inout ()) {
        subviews.first?.place(at: bounds.origin, proposal: ProposedViewSize(bounds.size))
    }

    /// The rule, with the view tree taken out of it: `content` is only ever called for a proposal a
    /// pane is really drawn at. Split out so it can be read and tested on its own — the type is one
    /// decision, and a decision behind an opaque `Subviews` is a decision no test can reach.
    ///
    /// A width below the floor is not a width to lay out at. It is the question, and the answer to
    /// it is the floor: fixed, so it cannot be too tall, and identical on every pass, so it cannot
    /// oscillate.
    static func size(for proposal: ProposedViewSize, floor: CGSize,
                     content: (ProposedViewSize) -> CGSize) -> CGSize {
        if let width = proposal.width, width < floor.width { return floor }
        let measured = content(proposal)
        return CGSize(width: max(measured.width, floor.width), height: measured.height)
    }

    #if DEBUG
        /// Which panes have already said their piece. Reported once and never again: this runs
        /// inside a layout pass, several times a second.
        private static let named = Mutex<Set<String>>([])

        private func audit(_ proposal: ProposedViewSize, _ content: LayoutSubview) {
            guard let width = proposal.width, width < floor.size.width else { return }
            let unbounded = content.sizeThatFits(.zero)
            guard unbounded.height > floor.size.height else { return }
            guard Self.named.withLock({ $0.insert(floor.label).inserted }) else { return }
            Logger(subsystem: "dev.telar.app", category: "layout").warning("""
                \(floor.label, privacy: .public) holds something \
                \(Int(unbounded.height), privacy: .public) pt tall at zero width, against a floor of \
                \(Int(floor.size.height), privacy: .public). The pane is absorbing it, so the window \
                stays up — but that subtree needs a lineLimit or a bounded frame to lay out at a \
                narrow width.
                """)
        }
    #else
        private func audit(_ proposal: ProposedViewSize, _ content: LayoutSubview) {}
    #endif
}

extension View {
    /// Hands this tree to AppKit through a pane, so the minimum AppKit reads is the pane's floor and
    /// never something the content invented. Every SwiftUI root hosted as a split view child goes
    /// through here; see `Pane` for what happens to the ones that do not.
    func pane(_ floor: PaneFloor) -> some View {
        Pane(floor: floor) { self }
    }
}
