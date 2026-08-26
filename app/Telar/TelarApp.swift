import SwiftUI

enum TelarWindow {
    static let main = "board"
}

/// What this build calls itself, read from the bundle so there is one number and not a second copy
/// of it in the source. The engine carries its own, and the board is where that one arrives.
enum AppBuild {
    static var version: String {
        Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "unknown"
    }
}

@main
struct TelarApp: App {
    @State private var fleet = Fleet()
    @State private var navigation = Navigation()

    var body: some Scene {
        Window("telar", id: TelarWindow.main) {
            MainWindow()
                .environment(fleet)
                .environment(navigation)
                .task {
                    fleet.start()
                    Notifier.requestPermission()
                }
        }
        .defaultSize(width: Metrics.windowIdeal.width, height: Metrics.windowIdeal.height)
        .windowResizability(.contentMinSize)
        .commands { TelarCommands(fleet: fleet, navigation: navigation) }

        MenuBarExtra {
            PanelView()
                .environment(fleet)
                .environment(navigation)
                .task { fleet.start() }
        } label: {
            MenuBarIcon(pulse: fleet.pulse)
        }
        .menuBarExtraStyle(.window)

        Settings {
            PreferencesView().environment(fleet)
        }
    }
}
