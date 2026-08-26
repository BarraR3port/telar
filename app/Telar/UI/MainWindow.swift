import SwiftUI

/// The window answers the third question: "why is this not moving, and what happened overnight?"
/// Sidebar edge-to-edge at 216 pt with colour icons — macOS 27 gave both back — a unified toolbar,
/// and one column of content in three fixed groups.
struct MainWindow: View {
    @Environment(Fleet.self) private var fleet

    @Environment(Navigation.self) private var navigation
    @Environment(\.colorScheme) private var scheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var center = ActionCenter()

    var body: some View {
        @Bindable var fleet = fleet
        NavigationSplitView {
            Sidebar(selection: $fleet.selection, center: center)
                .navigationSplitViewColumnWidth(Metrics.sidebarWidth)
        } detail: {
            // A cross-fade and never a slide: there is no "forward" and no "back" between these
            // views — they are the same object seen differently — so nothing may travel sideways.
            // The stack is what lets the outgoing view and the incoming one overlap for the 150 ms
            // it takes; without it the window shows its own background in between.
            ZStack {
                detail.id(place).transition(.opacity)
            }
            .animation(Motion.curve(Motion.view, reduced: reduceMotion), value: place)
            // Everything the split view measures is inside the pane, and the pane answers from a
            // constant: no screen reachable from here can hand AppKit a minimum the window cannot
            // satisfy, whatever it is holding. See `Pane` — this is the crash that had been fixed
            // six times in six views before there was one place to fix it.
            .pane(.detail)
            // The toolbar draws its own material, and that material is what the header showed
            // whenever nothing was scrolling under it to tint it: a neutral grey strip over a
            // blue-black page. Measured, dark: (34,34,34) against a body of (22,24,38), in
            // exactly the states with no scroll view — Attention with nothing waiting, a
            // history with no runs, a board whose daemon is stopped.
            //
            // Given the page colour rather than hidden, on purpose. Hiding it makes the header
            // match too, but it also takes away the only thing standing between the title and
            // whatever scrolls beneath it: Overnight's scroll view starts at the very top, and
            // its rows would ride up under the title with nothing to obscure them.
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(Palette.bg(scheme).ignoresSafeArea())
            .toolbarBackground(Palette.bg(scheme), for: .windowToolbar)
            .toolbar { toolbar }
            .navigationTitle(title)
            .navigationSubtitle(subtitle)
        }
        .frame(minWidth: Metrics.windowMin.width, minHeight: Metrics.windowMin.height)
        .environment(center)
        .confirmations(center)
    }

    /// Where the window is looking, as one value. Two things change the detail pane — the sidebar
    /// and the view switcher — and both have to cross-fade the same way.
    private var place: String {
        switch navigation.destination {
        case .repo: "repo/\(fleet.selection ?? "none")/\(navigation.view.rawValue)"
        case .attention: "attention"
        case .overnight: "overnight"
        }
    }

    @ViewBuilder
    private var detail: some View {
        switch navigation.destination {
        case .repo:
            if let repo = fleet.repo(fleet.selection) {
                switch navigation.view {
                case .board: BoardView(repo: repo)
                case .queue: QueueView(repo: repo)
                case .history: HistoryView(repo: repo)
                case .usage: UsageView(repo: repo)
                }
            } else {
                EmptyStateView()
            }
        case .attention:
            AttentionView()
        case .overnight:
            OvernightView()
        }
    }

    private var title: String {
        switch navigation.destination {
        case .repo: fleet.repo(fleet.selection)?.name ?? "telar"
        case .attention: "Attention"
        case .overnight: "Overnight"
        }
    }

    private var subtitle: String {
        guard navigation.destination == .repo, let board = fleet.repo(fleet.selection)?.board else { return "" }
        return board.base
    }

    @ToolbarContentBuilder
    private var toolbar: some ToolbarContent {
        @Bindable var navigation = navigation
        // The view switcher is a segmented control in the toolbar and not a sidebar destination:
        // it is a view of the same object, not somewhere else to go.
        ToolbarItem(placement: .principal) {
            if navigation.destination == .repo {
                Picker("View", selection: $navigation.view) {
                    ForEach(Navigation.RepoView.allCases, id: \.self) { Text($0.rawValue).tag($0) }
                }
                .pickerStyle(.segmented)
                .labelsHidden()
            }
        }
        // Two menus and one loose button: the menus launch work and administer the repository, and
        // everything that acts on a single piece of work lives in that row's own context menu, where
        // the thing it acts on is right there to point at. Pause is the exception the rule earns —
        // it is level 1, it acts on the whole loop rather than on any row, and it is the one command
        // reached for while watching the board instead of after deciding something.
        // The slot is always there and the indicator is not: a toolbar item that comes and goes
        // moves the two menus under the pointer mid-click, and an indeterminate indicator left in
        // the toolbar keeps animating forever, in the background, with the window not even
        // frontmost — which is the one thing the marks in this app are careful never to do. No
        // glass of its own either: an empty capsule reads as a third, broken button.
        ToolbarItem(placement: .primaryAction) {
            if navigation.destination == .repo, let repo = fleet.repo(fleet.selection) {
                Color.clear
                    .frame(width: 16, height: 16)
                    .overlay { if repo.working { ProgressView().controlSize(.small) } }
            }
        }
        .sharedBackgroundVisibility(.hidden)
        ToolbarItemGroup(placement: .primaryAction) {
            if navigation.destination == .repo, let repo = fleet.repo(fleet.selection) {
                PauseButton(repo: repo)
                RunRoleMenu(repo: repo, center: center)
                RepoMenu(repo: repo, center: center, fleet: fleet)
            }
        }
    }
}

/// Every row the sidebar can highlight. The list needs one type it can select across both sections:
/// with the repositories tagged and the cross-repo rows not, choosing Attention left the highlight
/// on a repository nobody was looking at.
private enum SidebarItem: Hashable {
    case repo(RepoModel.ID)
    case attention
    case overnight
}

/// Two groups and no more: one item per daemon, and the two cross-repo destinations that match the
/// two moments a human actually thinks "across all of them".
struct Sidebar: View {
    @Binding var selection: RepoModel.ID?
    var center: ActionCenter

    @Environment(Navigation.self) private var navigation
    @Environment(Fleet.self) private var fleet
    @Environment(\.colorScheme) private var scheme

    /// The highlight follows where the window is looking, and choosing a row is what sends it there.
    /// Deselecting keeps the destination: an empty sidebar and a full detail pane is not a state the
    /// window has anything to show for.
    private var highlight: Binding<SidebarItem?> {
        Binding(
            get: {
                switch navigation.destination {
                case .repo: selection.map(SidebarItem.repo)
                case .attention: .attention
                case .overnight: .overnight
                }
            },
            set: { choice in
                switch choice {
                case .repo(let id): selection = id; navigation.show(.repo)
                case .attention: navigation.show(.attention)
                case .overnight: navigation.show(.overnight)
                case nil: break
                }
            })
    }

    var body: some View {
        List(selection: highlight) {
            Section("Repositories") {
                ForEach(fleet.repos) { repo in
                    HStack(spacing: 8) {
                        Image(systemName: "cube")
                            .foregroundStyle(StateTone.live.color(scheme))
                        Text(repo.name).font(Typography.body).lineLimit(1)
                        Spacer(minLength: 4)
                        // The mark is this repository's worst news, in the same shape the row uses.
                        // Never a red notification count.
                        // Beside the mark and not instead of it: a paused loop still has whatever
                        // news the mark carries, and it is the pause that explains why none of it
                        // is moving.
                        if repo.isPaused, repo.isRunning {
                            Text("paused")
                                .font(Typography.meta)
                                .foregroundStyle(.primary.opacity(0.45))
                        }
                        if let worst = repo.worst {
                            StateMark(tone: worst, size: 9)
                        } else if !repo.isRunning {
                            Text("off")
                                .font(Typography.meta)
                                .foregroundStyle(.primary.opacity(0.45))
                        }
                    }
                    .tag(SidebarItem.repo(repo.id))
                    .opacity(repo.isRunning ? 1 : 0.62)
                    // The menu acts on the row it was opened on, not on the selected one, so a
                    // right-click on a repository you are not looking at still stops that one.
                    .contextMenu { RepoCommands(repo: repo, center: center, fleet: fleet) }
                }
            }

            Section("Across all") {
                Label {
                    HStack {
                        Text("Attention").font(Typography.body)
                        Spacer()
                        if !fleet.waitingEverywhere.isEmpty {
                            Text("\(fleet.waitingEverywhere.count)")
                                .font(Typography.meta)
                                .foregroundStyle(StateTone.attention.color(scheme))
                        }
                    }
                } icon: {
                    Image(systemName: "hand.raised")
                        .foregroundStyle(StateTone.attention.color(scheme))
                }
                .tag(SidebarItem.attention)

                Label {
                    Text("Overnight").font(Typography.body)
                } icon: {
                    Image(systemName: "moon").foregroundStyle(Palette.accent2)
                }
                .tag(SidebarItem.overnight)
            }
        }
        .listStyle(.sidebar)
        .safeAreaInset(edge: .bottom) {
            let off = fleet.repos.filter { !$0.isRunning }.count
            Text(off == 0
                 ? "\(fleet.repos.count) daemon\(fleet.repos.count == 1 ? "" : "s")"
                 : "\(fleet.repos.count) daemons · \(off) off")
                .font(Typography.meta)
                .foregroundStyle(.primary.opacity(0.45))
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, 14)
                .padding(.vertical, 8)
        }
    }
}

/// The one screen in the app that centres anything and offers a primary action: a copyable command
/// line. Whoever runs a Go daemon per repository has already been to the terminal.
struct EmptyStateView: View {
    var body: some View {
        VStack(spacing: 14) {
            Text("No repositories yet").font(Typography.title).lineLimit(2)
            Text("telar keeps one daemon per repository. Run this inside one:")
                .font(Typography.body)
                .lineLimit(3)
                .foregroundStyle(.primary.opacity(Typography.metaOpacity))
            HStack(spacing: 8) {
                Text("telar init && telar up").font(Typography.mono)
                Button {
                    NSPasteboard.general.clearContents()
                    NSPasteboard.general.setString("telar init && telar up", forType: .string)
                } label: {
                    Image(systemName: "doc.on.doc")
                }
                .buttonStyle(.borderless)
                .help("Copy")
            }
            .padding(10)
            .background(.quaternary, in: .rect(cornerRadius: Metrics.controlRadius))
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}
