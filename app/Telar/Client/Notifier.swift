import AppKit
import UserNotifications

/// The only notification telar sends: an agent stopped and is waiting for a human.
///
/// It is the only one because it is the only event where nothing moves until you act. A run that
/// started, a PR that merged, a CI that went red — all of those resolve themselves or wait for the
/// dispatcher, and a notification for each would train you to dismiss the one that matters.
///
/// It fires once per branch. An agent can sit waiting for hours, and the board is where that lives:
/// repeating the notification every poll would be the same thing as sending none.
/// What VoiceOver is told, as opposed to what it can read off the screen.
///
/// Posted to the application and not to a view. A view only speaks when it is inside the key window,
/// and both of these have to be heard when it is not: the attention band because the specification
/// says so — an agent waiting is the one event that interrupts — and the log because it writes
/// itself while you are reading something else.
@MainActor
enum Spoken {
    /// High priority: it interrupts. Reserved for the band, which is the only thing in the app that
    /// has earned that.
    static func announce(_ text: String) { post(text, at: .high) }

    /// Low priority, so a run that writes continuously never cuts across what is already being
    /// said. The caller is what groups it — line by line, a live log is unlistenable.
    static func murmur(_ text: String) { post(text, at: .low) }

    private static func post(_ text: String, at priority: NSAccessibilityPriorityLevel) {
        guard NSWorkspace.shared.isVoiceOverEnabled, !text.isEmpty else { return }
        NSAccessibility.post(
            element: NSApp as Any,
            notification: .announcementRequested,
            userInfo: [.announcement: text, .priority: priority.rawValue])
    }
}

@MainActor
enum Notifier {
    private static var announced: Set<String> = []
    private static var asked = false

    static var enabled: Bool {
        UserDefaults.standard.object(forKey: Preference.notifyOnAttention) as? Bool ?? true
    }

    static func requestPermission() {
        guard enabled, !asked else { return }
        asked = true
        UNUserNotificationCenter.current().delegate = NotificationDelegate.shared
        UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound]) { _, _ in }
    }

    /// Called with everything that is waiting in one repository, every time its board changes.
    /// Whatever stopped waiting is forgotten, so an agent that asks a second question a day later
    /// gets a second notification.
    static func announce(repo: String, waiting: [Session]) {
        let live = Set(waiting.map { "\(repo)/\($0.branch)" })
        announced = announced.filter { key in
            !key.hasPrefix("\(repo)/") || live.contains(key)
        }
        guard enabled else { return }
        for session in waiting {
            let key = "\(repo)/\(session.branch)"
            guard !announced.contains(key) else { continue }
            announced.insert(key)
            send(repo: repo, session: session, key: key)
        }
    }

    private static func send(repo: String, session: Session, key: String) {
        let content = UNMutableNotificationContent()
        content.title = "An agent is waiting for you"
        content.subtitle = repo
        // The agent's own word, quoted: the set of values belongs to the host app and is not closed,
        // and inventing a friendlier one would be inventing what it asked.
        content.body = session.attention == "completion"
            ? "\(session.branch) finished its turn"
            : "\(session.branch) · “\(session.attention ?? "waiting")”"
        content.sound = .default
        content.userInfo = ["worktree": session.branch]

        UNUserNotificationCenter.current().add(
            UNNotificationRequest(identifier: key, content: content, trigger: nil))
    }
}

/// Clicking the notification lands where the answer is typed: the agent's own session in the host
/// app. Showing it while telar is frontmost is deliberate — the window may be behind something else.
final class NotificationDelegate: NSObject, UNUserNotificationCenterDelegate, @unchecked Sendable {
    // No mutable state of its own: it reads the notification it is handed and hands off to the host
    // app. `@unchecked` is what that sentence buys.
    static let shared = NotificationDelegate()

    func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        willPresent notification: UNNotification
    ) async -> UNNotificationPresentationOptions {
        [.banner, .sound]
    }

    func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        didReceive response: UNNotificationResponse
    ) async {
        guard let worktree = response.notification.request.content.userInfo["worktree"] as? String
        else { return }
        await MainActor.run { OpenInApp.session(worktree: worktree) }
    }
}
