import SwiftUI

/// The design system, as specified. Colours are kept in OKLCH rather than converted to hex once and
/// pasted, because that is the space the specification reasons in: every state sits on one shared
/// lightness (L .66–.76) and one chroma range, which is what stops any one of them from outweighing
/// the others by optical accident. Retuning a hue here keeps that property; a hand-picked hex does
/// not.
enum Palette {
    // Nocturne's ground, carried in unchanged.
    static let bgDark = Color(hex: 0x161826)
    static let surfaceDark = Color(hex: 0x232532)
    static let textDark = Color(hex: 0xE9E9ED)
    static let bgLight = Color(hex: 0xF3F5FE)
    static let surfaceLight = Color(hex: 0xFFFFFF)
    static let textLight = Color(hex: 0x292B31)

    /// The accent is "alive", not "good". Nothing healthy is painted with it.
    static let accent = Color(hex: 0x9184D9)
    static let accent2 = Color(hex: 0xA7A1DB)

    static let neutral500 = Color(hex: 0x9397AB)
    static let neutral600 = Color(hex: 0x75798C)

    static func bg(_ scheme: ColorScheme) -> Color { scheme == .dark ? bgDark : bgLight }
    static func surface(_ scheme: ColorScheme) -> Color { scheme == .dark ? surfaceDark : surfaceLight }
    static func text(_ scheme: ColorScheme) -> Color { scheme == .dark ? textDark : textLight }

    /// Hairlines are solid, not the document's fading rules: a gradient divider in a list of thirty
    /// rows reads as a rendering fault. 16% normally, 34% under Increase Contrast.
    static func divider(_ scheme: ColorScheme, increased: Bool = false) -> Color {
        text(scheme).opacity(increased ? 0.34 : 0.16)
    }
}

/// The specification's hairline, and not the system's `Divider`, which cannot be told about
/// Increase Contrast — where the rule is 16 % → 34 %. Menu separators stay `Divider`: those belong
/// to the menu, not to this design.
struct Hairline: View {
    @Environment(\.colorScheme) private var scheme
    @Environment(\.colorSchemeContrast) private var contrast

    var body: some View {
        Rectangle()
            .fill(Palette.divider(scheme, increased: contrast == .increased))
            .frame(height: 1)
    }
}

/// The seven states, and the one rule that governs them: colour encodes how much a state is asking
/// of you, never what it is. Identity is carried by the shape and the word.
enum StateTone: Sendable, CaseIterable {
    case attention      // weight 1 — an agent is waiting for a human
    case spent          // weight 1 — telar gave up and told nobody
    case fail           // weight 2 — CI is red
    case conflict       // weight 2 — the branch cannot land
    case live           // weight 3 — something is running
    case pass           // weight 3 — CI green, approved
    case absent         // weight 4 — nobody reported
    case stale          // weight 4 — superseded, old

    var weight: Int {
        switch self {
        case .attention, .spent: 1
        case .fail, .conflict: 2
        case .live, .pass: 3
        case .absent, .stale: 4
        }
    }

    func color(_ scheme: ColorScheme) -> Color {
        let dark = scheme == .dark
        switch self {
        case .attention: return dark ? Color(oklch: (0.76, 0.145, 72)) : Color(oklch: (0.58, 0.15, 68))
        case .spent:     return dark ? Color(oklch: (0.72, 0.13, 42)) : Color(oklch: (0.55, 0.14, 40))
        case .fail:      return dark ? Color(oklch: (0.66, 0.155, 25)) : Color(oklch: (0.52, 0.17, 27))
        case .conflict:  return dark ? Color(oklch: (0.72, 0.13, 42)) : Color(oklch: (0.55, 0.14, 40))
        case .live:      return dark ? Palette.accent : Color(oklch: (0.50, 0.13, 289))
        case .pass:      return dark ? Color(oklch: (0.74, 0.12, 155)) : Color(oklch: (0.52, 0.12, 155))
        case .absent, .stale: return dark ? Palette.neutral600 : Palette.neutral500
        }
    }

    /// A tinted ground: the band behind a weight-1 row, the attention band, the report line. Under
    /// Increase Contrast the specification doubles it — 9 % becomes 18 % — and each site keeps its
    /// own weight relative to the others.
    func wash(_ scheme: ColorScheme, increased: Bool, at base: Double) -> Color {
        color(scheme).opacity(increased ? min(1, base * 2) : base)
    }

    /// With "Shape only" set in Preferences, weights 2 and 3 lose their hue and the amber of
    /// weight 1 becomes the app's single chromatic signal.
    func color(_ scheme: ColorScheme, shapeOnly: Bool) -> Color {
        guard shapeOnly, weight >= 2 else { return color(scheme) }
        return Palette.text(scheme).opacity(0.62)
    }

    /// What VoiceOver says, and what a row prints when Dynamic Type grows past the point where the
    /// track can survive: the signal degrades to a word, never to nothing.
    var label: String {
        switch self {
        case .attention: "Needs you"
        case .spent: "Given up"
        case .fail: "CI failing"
        case .conflict: "Conflicting"
        case .live: "Running"
        case .pass: "Passed"
        case .absent: "Not reported"
        case .stale: "Superseded"
        }
    }
}

/// Six sizes in the whole app. Everything that changes on its own is monospaced-digit so the widths
/// do not dance.
enum Typography {
    /// The panel's headline figures, and the one line on the board that has to be readable from
    /// across the room: that nothing is labelled ready and nothing new will start.
    static let display = Font.system(size: 22, weight: .semibold)
    static let title = Font.system(size: 15, weight: .semibold)
    static let body = Font.system(size: 13, weight: .regular)
    static let meta = Font.system(size: 11, weight: .regular).monospacedDigit()
    static let label = Font.system(size: 10, weight: .semibold)
    static let mono = Font.system(size: 11.5, design: .monospaced)

    /// 62% and not 50%: below that the 11 pt meta line stops clearing 4.5:1 on surface.
    static let metaOpacity: Double = 0.62
}

/// The measurements the specification fixes, on its 4 pt grid.
enum Metrics {
    static let workRow: CGFloat = 44
    static let workRowCompact: CGFloat = 32
    static let secondaryRow: CGFloat = 28
    /// Rows switch to compact automatically past this many, or by hand.
    static let compactThreshold = 20

    static let rowLeading: CGFloat = 14
    static let rowTrailing: CGFloat = 12
    static let contentMargin: CGFloat = 20
    static let groupSpacing: CGFloat = 24

    static let controlRadius: CGFloat = 6
    static let tagRadius: CGFloat = 4

    static let sidebarWidth: CGFloat = 216
    static let inspectorWidth: CGFloat = 460
    /// Named rather than written into `inspectorColumnWidth` alone, because `PaneFloor.inspector`
    /// has to report the same number: a pane whose floor disagrees with the column it is hosted in
    /// is the contradiction `Pane` exists to prevent.
    static let inspectorMinWidth: CGFloat = 360
    static let inspectorMaxWidth: CGFloat = 620
    static let panelWidth: CGFloat = 360
    static let panelMaxHeight: CGFloat = 560

    /// A subagent's row, fixed by the specification and then relied on as arithmetic: the fan-out
    /// list is bounded by counting its rows against this, rather than by measuring what it holds.
    /// A section that measures itself and hands the answer back to the container it was measured in
    /// is the feedback loop `_NSDetectedLayoutRecursion` reports, and `PanelView` has already paid
    /// for it once.
    static let subagentRow: CGFloat = 46
    static let subagentMoreRow: CGFloat = 24
    /// Four rows of fan-out before the list scrolls. A ceiling and not a height: what the list is
    /// GIVEN can be less, because the log under it is the other flexible thing in that stack and
    /// the two split whatever the pinned facts left between them.
    static let subagentListMax: CGFloat = subagentRow * 4

    static let windowMin = CGSize(width: 920, height: 560)
    static let windowIdeal = CGSize(width: 1180, height: 760)

    static let trackWidth: CGFloat = 148
    static let trackNode: CGFloat = 9
    static let trackRail: CGFloat = 14
    /// Below this width of board the track is clipped to its last three nodes.
    static let trackFullWidth: CGFloat = 1000
    static let trackShortWidth: CGFloat = 66
    /// And it takes this much to give the nodes back — 120 pt above the other threshold, which is
    /// more than the 82 pt the clip itself frees. The two are not one number because the decision
    /// is taken from the width the split view granted, and it changes the width the row asks for:
    /// clipping wins 82 pt, and at a single threshold those 82 pt are enough to unclip, which asks
    /// for them back. AppKit aborts a constraint pass that alternates like that, and the app goes
    /// down with `NSGenericException` from `SplitViewChildController.hostingView(_:didUpdateMinSize:maxSize:)`.
    /// Measured: a 1646 pt window with the inspector open leaves the board at 970, thirty short.
    static let trackGiveBackWidth: CGFloat = 1120
}

private struct ClippedTrackKey: EnvironmentKey { static let defaultValue = false }

extension EnvironmentValues {
    /// True below `Metrics.trackFullWidth` of board, where the stage track gives up all but its
    /// last three nodes. Read from the environment rather than measured per row: thirty geometry
    /// readers on one screen all answering the same question is twenty-nine answers nobody needs,
    /// and what decides it is the board's width, not the row's.
    var trackIsClipped: Bool {
        get { self[ClippedTrackKey.self] }
        set { self[ClippedTrackKey.self] = newValue }
    }
}

// MARK: - Colour conversion

extension Color {
    init(hex: UInt32) {
        self.init(
            .sRGB,
            red: Double((hex >> 16) & 0xFF) / 255,
            green: Double((hex >> 8) & 0xFF) / 255,
            blue: Double(hex & 0xFF) / 255,
            opacity: 1)
    }

    /// OKLCH → sRGB, so the specification's own numbers survive into the code. Out-of-gamut values
    /// are clipped per channel rather than gamut-mapped: every colour specified here is inside sRGB
    /// by construction, and a silent hue shift would be worse than a clip nobody can trigger.
    init(oklch: (l: Double, c: Double, h: Double)) {
        let hr = oklch.h * .pi / 180
        let a = oklch.c * cos(hr)
        let b = oklch.c * sin(hr)

        let l_ = oklch.l + 0.3963377774 * a + 0.2158037573 * b
        let m_ = oklch.l - 0.1055613458 * a - 0.0638541728 * b
        let s_ = oklch.l - 0.0894841775 * a - 1.2914855480 * b

        let l3 = l_ * l_ * l_, m3 = m_ * m_ * m_, s3 = s_ * s_ * s_

        let lr = 4.0767416621 * l3 - 3.3077115913 * m3 + 0.2309699292 * s3
        let lg = -1.2684380046 * l3 + 2.6097574011 * m3 - 0.3413193965 * s3
        let lb = -0.0041960863 * l3 - 0.7034186147 * m3 + 1.7076147010 * s3

        func gamma(_ v: Double) -> Double {
            let x = max(0, min(1, v))
            return x <= 0.0031308 ? 12.92 * x : 1.055 * pow(x, 1 / 2.4) - 0.055
        }
        self.init(.sRGB, red: gamma(lr), green: gamma(lg), blue: gamma(lb), opacity: 1)
    }
}
