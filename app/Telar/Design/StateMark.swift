import SwiftUI

/// The status marks. Each state has a distinct silhouette at 11 pt — filled circle, square, open
/// ring, dotted circle, diamond, triangle, bar — so red and green are never the only signal. With
/// the hue switched off in Preferences, the track is still readable.
struct StateMark: View {
    var tone: StateTone
    var size: CGFloat = 11
    /// The live ring turns; nothing else moves. Off when the window is not frontmost.
    ///
    /// On by default, because a three-quarter ring that does not turn is not a state, it is a
    /// spinner that has hung — and half the live marks in the app were drawn that way: the fan-out's
    /// rows beside the word `running`, the sidebar's worst-news mark, a live session in the usage
    /// report. The reason it was ever off is gone: `MotionLoop` stops itself with the window in the
    /// background, so a ring nobody is looking at costs nothing.
    var animated: Bool = true

    @Environment(\.colorScheme) private var scheme
    @Environment(\.colorSchemeContrast) private var contrast
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.controlActiveState) private var activeState
    @AppStorage(Preference.shapeOnly) private var shapeOnly = false

    /// Resolved once and passed into each shape: `.tint` inside a `fill` reads the environment's
    /// tint, not this view's foreground style, and would quietly paint every mark the same colour.
    private var color: Color { tone.color(scheme, shapeOnly: shapeOnly) }

    var body: some View {
        shape
            .frame(width: size, height: size)
            .accessibilityHidden(true)
    }

    @ViewBuilder
    private var shape: some View {
        switch tone {
        case .attention:
            filled(Triangle())
        case .spent:
            // A horizontal bar: not a cross and not a warning. Abandonment, not failure.
            filled(RoundedRectangle(cornerRadius: size * 0.12))
                .frame(height: max(2, size * 0.28))
        case .fail:
            filled(RoundedRectangle(cornerRadius: size * 0.14))
        case .conflict:
            Diamond().stroke(color, lineWidth: 1.4)
        case .live:
            liveRing
        case .pass:
            filled(Circle())
        case .absent:
            Circle().strokeBorder(color, style: StrokeStyle(lineWidth: 1.2, dash: [1.6, 1.8]))
        case .stale:
            Circle().strokeBorder(color, lineWidth: 1.2)
        }
    }

    /// A solid mark, and under Increase Contrast a 1 pt ring just outside it — these are 9 pt shapes
    /// and half of them sit on a tinted ground, where 3:1 against the surface is not the ratio that
    /// decides whether they can be seen. The ring follows the mark's own outline rather than being
    /// a circle around everything: the silhouette is what carries the state's identity.
    ///
    /// The three marks that are already outlines — the live ring, the dotted circle and the thin
    /// one — get nothing. A ring around a ring is not contrast.
    private func filled<S: Shape>(_ silhouette: S) -> some View {
        silhouette
            .fill(color)
            .overlay {
                if contrast == .increased {
                    silhouette
                        .stroke(Palette.text(scheme).opacity(0.7), lineWidth: 1)
                        .padding(-1)
                }
            }
    }

    /// A heartbeat, not a spinner: 1.6 s a turn, deliberately slow. With reduced motion it becomes
    /// a static three-quarter ring, which is still distinct from both the filled and dotted circles.
    ///
    /// The turn is read off the clock — see `MotionLoop` for why — and it stops with the window in
    /// the background, which the specification asks for and nothing here used to do: `animated` was
    /// hard-coded true at all four call sites, so every ring on every screen kept turning behind
    /// whatever the user had moved on to.
    @ViewBuilder
    private var liveRing: some View {
        if reduceMotion || !animated {
            ring
        } else {
            MotionLoop(period: Motion.ringTurn, running: activeState.isForeground) { phase in
                ring.rotationEffect(.degrees(phase * 360))
            }
        }
    }

    private var ring: some View {
        Circle()
            .trim(from: 0, to: 0.75)
            .stroke(color, style: StrokeStyle(lineWidth: 1.5, lineCap: .round))
    }
}

/// The attention mark, breathing: the one looping animation in the app, and it belongs to the one
/// state that has to interrupt. It lives in the two attention bands — the window's and the panel's —
/// and nowhere else: a list of breathing triangles is a list nobody can read, and in the menu bar it
/// is forbidden outright.
///
/// With Reduce Motion it rests at full opacity rather than disappearing. The most important signal
/// in the app is not the one that gets to fade out.
struct AttentionBreath: View {
    var size: CGFloat = 11

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.controlActiveState) private var activeState

    var body: some View {
        if reduceMotion {
            StateMark(tone: .attention, size: size)
        } else {
            MotionLoop(period: Motion.breathCycle, running: activeState.isForeground) { phase in
                StateMark(tone: .attention, size: size).opacity(Motion.breath(phase))
            }
        }
    }
}

struct Triangle: Shape {
    func path(in rect: CGRect) -> Path {
        var p = Path()
        p.move(to: CGPoint(x: rect.midX, y: rect.minY))
        p.addLine(to: CGPoint(x: rect.maxX, y: rect.maxY))
        p.addLine(to: CGPoint(x: rect.minX, y: rect.maxY))
        p.closeSubpath()
        return p
    }
}

/// The menu bar's "nothing is answering": a stroke from corner to corner, inset by a point so the
/// round caps stay inside the icon's box.
struct Slash: Shape {
    func path(in rect: CGRect) -> Path {
        var p = Path()
        p.move(to: CGPoint(x: rect.minX + 1, y: rect.maxY - 1))
        p.addLine(to: CGPoint(x: rect.maxX - 1, y: rect.minY + 1))
        return p
    }
}

struct Diamond: Shape {
    func path(in rect: CGRect) -> Path {
        var p = Path()
        p.move(to: CGPoint(x: rect.midX, y: rect.minY))
        p.addLine(to: CGPoint(x: rect.maxX, y: rect.midY))
        p.addLine(to: CGPoint(x: rect.midX, y: rect.maxY))
        p.addLine(to: CGPoint(x: rect.minX, y: rect.midY))
        p.closeSubpath()
        return p
    }
}

/// The app's own settings, and only those: what belongs to this Mac rather than to a repository.
/// A daemon's settings live in `~/.telar/config.json`, one block per project, read by every
/// agent it launches — they are edited in the Projects tab and written through the daemon, never
/// stored here.
enum Preference {
    static let shapeOnly = "statusMarksShapeOnly"
    static let notifyOnAttention = "notifyWhenAgentWaits"
    static let compactRows = "compactRows"
}
