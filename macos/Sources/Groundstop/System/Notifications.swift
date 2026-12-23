import AppKit
import Foundation
import UserNotifications

/// Tells the user when a sandbox finished, failed, or waits for them, while
/// they are looking at something else.
@MainActor
final class Notifier: NSObject, UNUserNotificationCenterDelegate {
    static let shared = Notifier()

    /// Called with a sandbox's identifier when its notification is clicked.
    var onOpen: ((String) -> Void)?

    private var available: Bool { Bundle.main.bundleIdentifier != nil }

    func setUp() {
        guard available else { return }
        UNUserNotificationCenter.current().delegate = self
    }

    /// Asks once. The answer is the system's to keep.
    func requestPermission() async -> Bool {
        guard available else { return false }
        return (try? await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .badge])) ?? false
    }

    func status() async -> UNAuthorizationStatus {
        guard available else { return .denied }
        return await UNUserNotificationCenter.current().notificationSettings().authorizationStatus
    }

    func post(sandbox: Sandbox, body: String, silent: Bool = false) {
        guard available, Prefs.shared.notify else { return }
        let content = UNMutableNotificationContent()
        content.title = sandbox.name
        content.body = body
        content.userInfo = ["sandbox": sandbox.id]
        if !silent, Prefs.shared.notifySound { content.sound = .default }
        let request = UNNotificationRequest(identifier: "groundstop-" + sandbox.id, content: content, trigger: nil)
        Task {
            // macOS asks the user once, the first time there is something to
            // tell them: in context, and not at launch.
            if await status() == .notDetermined { _ = await requestPermission() }
            try? await UNUserNotificationCenter.current().add(request)
        }
    }

    func setBadge(_ count: Int) {
        // The checks run without an application.
        NSApp?.dockTile.badgeLabel = count > 0 ? String(count) : nil
    }

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse
    ) async {
        guard let id = response.notification.request.content.userInfo["sandbox"] as? String else { return }
        await MainActor.run {
            NSApp.activate(ignoringOtherApps: true)
            Notifier.shared.onOpen?(id)
        }
    }

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter, willPresent notification: UNNotification
    ) async -> UNNotificationPresentationOptions {
        [.banner, .sound]
    }
}
