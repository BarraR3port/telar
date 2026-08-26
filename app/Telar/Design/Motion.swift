import SwiftUI

/// The specification's motion table, in one place.
///
/// The rule it encodes: what animates is the transition, never the state. Three clocks share this
/// screen — GitHub every thirty seconds, the phases in seconds, the diff continuously — and if all
/// three animated the window would be unreadable. So the durations here are short and few, and the
/// only two loops in the app belong to the one state that is meant to interrupt.
enum Motion {
    /// A band arriving, pushing the content under it down.
    static let band = 0.22
    /// A stage node filling and the ring moving on. Short and without a bounce: it is a step, not
    /// an achievement.
    static let phase = 0.18
    /// A row entering or leaving the list.
    static let row = 0.16
    /// Changing view or repository. A cross-fade: there is no "forward" and no "back" between them.
    static let view = 0.15
    /// A figure that rewrites itself — the diff counts. Cross-fade, never a rolling counter.
    static let figure = 0.12
    /// One turn of the live ring. Deliberately slow: it is a heartbeat, not a loader.
    static let ringTurn = 1.6
    /// One breath of the attention mark, .55 → 1 → .55.
    static let breathCycle = 3.0

    /// With Reduce Motion every transition becomes a 100 ms fade. Not zero: a hard cut is its own
    /// kind of jolt, and the setting asks for less movement, not for none.
    static func curve(_ seconds: Double, reduced: Bool) -> Animation {
        .easeInOut(duration: reduced ? 0.1 : seconds)
    }

    /// The breath, as a sine so neither end of it is a corner.
    static func breath(_ phase: Double) -> Double {
        0.55 + 0.45 * (1 - cos(2 * .pi * phase)) / 2
    }
}

/// The driver behind both loops in the app: it hands its content where the cycle has reached, from
/// 0 to 1, read off the clock.
///
/// Off the clock, and not from a `repeatForever` hung on a flag an `onAppear` sets. That animation
/// starts once and is lost whenever the view is rebuilt — which the board does on every event the
/// daemon pushes, and the lazy stack does again on every scroll — and a turn that restarts from
/// zero reads as a stutter rather than as motion. It is also what makes the marks agree with each
/// other: eight rings derived from one clock turn as one, instead of eight of them out of step.
struct MotionLoop<Content: View>: View {
    var period: Double
    /// False stops the clock and leaves the content wherever the cycle had reached — a window in
    /// the background is still on screen, so freezing it in place is what it must do rather than
    /// snap back to the start.
    var running: Bool
    @ViewBuilder var content: (Double) -> Content

    var body: some View {
        TimelineView(.animation(minimumInterval: 1.0 / 30, paused: !running)) { context in
            let turns = context.date.timeIntervalSinceReferenceDate / period
            content(turns - turns.rounded(.down))
        }
    }
}

extension ControlActiveState {
    /// Every loop in the app is gated on this. A window that is not the one being used has no
    /// business keeping a display link alive, and a mark that moves in the corner of a screen
    /// nobody is looking at is the exact rudeness this design spends its restraint avoiding.
    var isForeground: Bool { self != .inactive }
}
