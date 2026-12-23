import AppKit
import SwiftUI

@main
enum Main {
    static func main() {
        // Tools for checking a build from a terminal; see macos/README.md.
        if SelfCheck.runIfAsked() { return }
        GroundstopApp.main()
    }
}

struct GroundstopApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var delegate
    @State private var model = AppModel.shared
    @State private var prefs = Prefs.shared

    var body: some Scene {
        Window("Groundstop", id: "main") {
            RootView()
                .environment(model)
                .environment(prefs)
                .tint(Theme.ion)
                .frame(minWidth: 940, minHeight: 580)
                .task { model.start() }
        }
        .defaultSize(width: 1320, height: 860)
        .commands { AppCommands(model: model) }

        MenuBarExtra(isInserted: $prefs.showMenuBar) {
            MenuBarView()
                .environment(model)
                .environment(prefs)
                .tint(Theme.ion)
        } label: {
            MenuBarLabel().environment(model)
        }
        .menuBarExtraStyle(.window)

        Settings {
            SettingsView()
                .environment(model)
                .environment(prefs)
                .tint(Theme.ion)
        }
    }
}

final class AppDelegate: NSObject, NSApplicationDelegate {
    func applicationDidFinishLaunching(_ notification: Notification) {
        // Run from a terminal, outside a bundle, the app still gets a window and
        // a place in the Dock.
        if Bundle.main.bundleIdentifier == nil {
            NSApp.setActivationPolicy(.regular)
            if !Snapshot.wanted { NSApp.activate(ignoringOtherApps: true) }
        }
        Appearance.apply(Prefs.shared.appearance)
        Snapshot.runIfAsked()
    }

    /// Closing the window leaves the app in the menu bar, where it goes on
    /// telling you what waits; without the menu bar item it quits.
    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool {
        !Prefs.shared.showMenuBar
    }

    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool { true }
}

/// The menus: everything the window does has a place here and a key.
struct AppCommands: Commands {
    let model: AppModel

    var body: some Commands {
        CommandGroup(replacing: .newItem) {
            Button("New Sandbox") { model.route = .newSandbox }
                .keyboardShortcut("n", modifiers: .command)
        }
        CommandGroup(after: .sidebar) {
            Button("Overview") { model.route = .overview }.keyboardShortcut("1", modifiers: .command)
            Button("Models") { model.route = .models }.keyboardShortcut("2", modifiers: .command)
            Button("Memory") { model.route = .resources }.keyboardShortcut("3", modifiers: .command)
            Button("Storage") { model.route = .storage }.keyboardShortcut("4", modifiers: .command)
            Divider()
            Button("Go To or Do…") { model.showPalette = true }.keyboardShortcut("k", modifiers: .command)
            Button("Previous Sandbox") { step(-1) }.keyboardShortcut("[", modifiers: .command)
            Button("Next Sandbox") { step(1) }.keyboardShortcut("]", modifiers: .command)
            Divider()
        }
        CommandMenu("Sandbox") {
            let sb = current
            Button("Stop the Turn") { if let sb { Task { await model.abort(sb) } } }
                .keyboardShortcut(".", modifiers: .command)
                .disabled(sb?.state != "working")
            Button("Collect Changes Now") { if let sb { Task { await model.collect(sb) } } }
                .keyboardShortcut("r", modifiers: [.command, .shift])
                .disabled(!(sb?.isRunning ?? false))
            Button("Show or Hide Details") { Prefs.shared.inspectorOpen.toggle() }
                .keyboardShortcut("i", modifiers: [.command, .option])
            Divider()
            Menu("Thinking") {
                ForEach(Words.thinkingLevels, id: \.self) { level in
                    Button(Words.thinking(level).label) { if let sb { Task { await model.setThinking(sb, level) } } }
                }
            }
            .disabled(!(sb?.isRunning ?? false))
            Divider()
            if sb?.isRunning ?? false {
                Button("Stop the Sandbox") { if let sb { Task { await model.stopSandbox(sb) } } }
            } else {
                Button("Start the Sandbox") { if let sb { Task { await model.startSandbox(sb) } } }.disabled(sb == nil)
            }
            Button("Rename…") { model.renameRequest = sb }.disabled(sb == nil)
            Button("Open in the Web App") { if let sb { Task { await model.openWebApp(sandbox: sb.id) } } }.disabled(sb == nil)
            Button("Remove…") { if let sb { Task { await model.removeSandbox(sb) } } }
                .disabled(sb == nil || (sb?.isRunning ?? false))
            Divider()
            Button("Clean Up Sandboxes…") { model.showCleanup = true }
                .disabled(!model.sandboxes.contains { !$0.isRunning })
        }
        CommandGroup(replacing: .help) {
            Button("Setup Guide") { model.showGuide = true }
            Button("Keyboard Shortcuts") { model.showShortcuts = true }.keyboardShortcut("/", modifiers: .command)
            Button("Open the Web App") { Task { await model.openWebApp() } }
        }
    }

    private var current: Sandbox? {
        if case .sandbox(let id) = model.route { return model.sandbox(id) }
        return nil
    }

    /// Moves through the sandboxes in the sidebar's order.
    private func step(_ by: Int) {
        let ordered = SandboxDays.grouped(model.sandboxes).flatMap(\.rows)
        guard !ordered.isEmpty else { return }
        var index = by > 0 ? -1 : ordered.count
        if case .sandbox(let id) = model.route, let i = ordered.firstIndex(where: { $0.id == id }) { index = i }
        let next = (index + by + ordered.count) % ordered.count
        model.route = .sandbox(ordered[next].id)
    }
}
