import AppKit
import SwiftUI

/// The loom, drawn into an image.
///
/// A `MenuBarExtra` label renders `Text` and `Image` and nothing else: a `Canvas` there draws
/// nothing, and so do plain shapes. The item spent its life showing a bare count with no icon
/// beside it, because the count was the only `Text` in the label.
enum Loom {
    static let size = NSSize(width: 18, height: 14)

    static func image(filled: Int, silent: Bool, attention: Bool) -> NSImage {
        let image = NSImage(size: size, flipped: false) { _ in
            let resting = silent ? 0.40 : 0.55
            for i in 0..<3 {
                let lit = i < filled
                let line = NSBezierPath()
                line.move(to: NSPoint(x: 1, y: 3.5 * CGFloat(i + 1)))
                line.line(to: NSPoint(x: size.width - 1, y: 3.5 * CGFloat(i + 1)))
                line.lineWidth = lit ? 2 : 1.3
                line.lineCapStyle = .round
                NSColor.labelColor.withAlphaComponent(lit ? 1 : resting).setStroke()
                line.stroke()
            }
            // Nothing answers the socket: not an alarm, an absence.
            if silent {
                let slash = NSBezierPath()
                slash.move(to: NSPoint(x: 1, y: 1))
                slash.line(to: NSPoint(x: size.width - 1, y: size.height - 1))
                slash.lineWidth = 1.3
                slash.lineCapStyle = .round
                NSColor.labelColor.withAlphaComponent(0.55).setStroke()
                slash.stroke()
            }
            if attention {
                let mark = NSBezierPath()
                mark.move(to: NSPoint(x: size.width - 3, y: size.height))
                mark.line(to: NSPoint(x: size.width, y: size.height - 5))
                mark.line(to: NSPoint(x: size.width - 6, y: size.height - 5))
                mark.close()
                NSColor(StateTone.attention.color(.dark)).setFill()
                mark.fill()
            }
            return true
        }
        // A template image takes the menu bar's own colour, which is what keeps it right over any
        // wallpaper. It cannot carry a hue, so the one state that has one opts out — and that state
        // is the only colour in the whole menu bar, which is the point of it.
        image.isTemplate = !attention
        return image
    }
}

/// Three warp threads of a loom, 18 × 14, monochrome, respecting the system tint. Filled threads
/// are live runs, up to three; past that the count carries it.
///
/// It never animates. The menu bar is shared, narrow territory, and an icon that moves there is a
/// rude neighbour — so the one thing this can say is whether you can carry on with what you were
/// doing.
struct MenuBarIcon: View {
    var pulse: Fleet.Pulse

    var body: some View {
        HStack(spacing: 3) {
            // The attention mark no longer fades in over 200 ms: an image swaps, it does not
            // animate. It still holds still once it is there, which was always the point.
            Image(nsImage: Loom.image(filled: filled, silent: isSilent, attention: isWaiting))
            if let count = badge {
                Text("\(count)")
                    .font(.system(size: 11, weight: .medium).monospacedDigit())
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(spoken)
    }

    /// The count only appears from 2 runs: one thread filled already says "one".
    private var badge: Int? {
        switch pulse {
        case .working(let n) where n >= 2: n
        case .needsYou(_, let running) where running >= 2: running
        default: nil
        }
    }

    private var isWaiting: Bool {
        if case .needsYou = pulse { return true }
        return false
    }

    private var filled: Int {
        switch pulse {
        case .working(let n): min(n, 3)
        case .needsYou(_, let running): min(running, 3)
        default: 0
        }
    }

    private var isSilent: Bool {
        switch pulse {
        case .offline, .empty: true
        default: false
        }
    }

    /// VoiceOver hears the state, not the drawing.
    private var spoken: String {
        switch pulse {
        case .empty: "telar, no repositories"
        case .offline: "telar, no daemon running"
        case .resting: "telar, idle"
        case .working(let n): "telar, \(n) run\(n == 1 ? "" : "s")"
        case .needsYou(let waiting, let running):
            "telar, \(running) run\(running == 1 ? "" : "s"), \(waiting) agent\(waiting == 1 ? "" : "s") waiting for you"
        }
    }
}
