import SwiftUI

/// Where the window is looking. It lives outside the window because the menu bar owns the keyboard
/// shortcuts, and a `Commands` block cannot reach into a view's `@State`.
@MainActor
@Observable
final class Navigation {
    enum Destination: Hashable { case repo, attention, overnight }
    enum RepoView: String, CaseIterable, Hashable {
        case board = "Board", queue = "Queue", history = "History", usage = "Usage"

        var shortcut: KeyEquivalent {
            switch self {
            case .board: "1"
            case .queue: "2"
            case .history: "3"
            case .usage: "4"
            }
        }
    }

    var destination: Destination = .repo
    var view: RepoView = .board

    /// Choosing a view of a repository also means "look at the repository": arriving from Attention
    /// and pressing ⌘2 should show the queue, not leave you where you were.
    func show(_ view: RepoView) {
        offTheClick {
            $0.view = view
            $0.destination = .repo
        }
    }

    func show(_ destination: Destination) { offTheClick { $0.destination = destination } }

    /// Walks the sidebar. Wraps, because four repositories in a list is a ring, not a document.
    func step(_ offset: Int, in fleet: Fleet) {
        guard !fleet.repos.isEmpty else { return }
        let current = fleet.repos.firstIndex { $0.id == fleet.selection } ?? 0
        let next = (current + offset + fleet.repos.count) % fleet.repos.count
        offTheClick {
            fleet.selection = fleet.repos[next].id
            $0.destination = .repo
        }
    }

    /// Every one of these is a menu item, and each one cross-fades the whole detail pane and
    /// republishes the toolbar. Done inside the item's action, that lands in the middle of the
    /// window's layout pass — which asks the window for another constraints pass from inside the
    /// one it is in, until AppKit runs out of them and throws. A turn of the run loop is invisible
    /// next to the 150 ms the cross-fade takes anyway.
    private func offTheClick(_ change: @escaping @MainActor (Navigation) -> Void) {
        Task { @MainActor in change(self) }
    }
}

/// The app's own menus. Everything here is a shortcut for something that is also a click somewhere
/// visible — the menu bar is a second way in, never the only one.
struct TelarCommands: Commands {
    var fleet: Fleet
    var navigation: Navigation

    var body: some Commands {
        CommandGroup(after: .toolbar) {
            ForEach(Navigation.RepoView.allCases, id: \.self) { view in
                Button(view.rawValue) { navigation.show(view) }
                    .keyboardShortcut(view.shortcut, modifiers: .command)
            }
            Button("Attention") { navigation.show(.attention) }
                .keyboardShortcut("5", modifiers: .command)
            Button("Attention across every repository") { navigation.show(.attention) }
                .keyboardShortcut("a", modifiers: [.command, .shift])
            Button("Overnight") { navigation.show(.overnight) }
                .keyboardShortcut("6", modifiers: .command)

            Divider()

            Button("Previous repository") { navigation.step(-1, in: fleet) }
                .keyboardShortcut(.leftArrow, modifiers: [.option, .shift])
            Button("Next repository") { navigation.step(1, in: fleet) }
                .keyboardShortcut(.rightArrow, modifiers: [.option, .shift])
        }

        CommandGroup(after: .newItem) {
            Button("Read GitHub again") { fleet.repo(fleet.selection)?.refresh() }
                .keyboardShortcut("r", modifiers: .command)
                .disabled(fleet.repo(fleet.selection)?.isRunning != true)
        }
    }
}
