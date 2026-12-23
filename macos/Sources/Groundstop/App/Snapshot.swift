import AppKit
import SwiftUI

/// Pictures of the app's own windows, for checking a build without a person at
/// the screen (macos/README.md):
///
///   GROUNDSTOP_SNAPSHOT=<folder> GROUNDSTOP_SNAPSHOT_STEPS=overview,models,sandbox:<id>:files Groundstop
///
/// Each step shows a screen, waits for it to settle, and writes every window
/// of the app as a PNG. The views draw themselves into the picture, so nothing
/// else on the screen is captured and no permission is asked for.
@MainActor
enum Snapshot {
    static var folder: String? { ProcessInfo.processInfo.environment["GROUNDSTOP_SNAPSHOT"] }
    nonisolated static var wanted: Bool { ProcessInfo.processInfo.environment["GROUNDSTOP_SNAPSHOT"] != nil }

    nonisolated static func runIfAsked() {
        guard wanted else { return }
        Task { @MainActor in await run() }
    }

    private static func run() async {
        guard let folder else { return }
        let env = ProcessInfo.processInfo.environment
        try? FileManager.default.createDirectory(atPath: folder, withIntermediateDirectories: true)
        switch env["GROUNDSTOP_APPEARANCE"] {
        case "dark": NSApp.appearance = NSAppearance(named: .darkAqua)
        case "light": NSApp.appearance = NSAppearance(named: .aqua)
        default: break
        }
        let model = AppModel.shared
        model.start()
        for _ in 0..<40 where !model.loadedOnce { try? await Task.sleep(for: .milliseconds(250)) }
        try? await Task.sleep(for: .seconds(2))
        if let w = mainWindow {
            let size = (env["GROUNDSTOP_SNAPSHOT_SIZE"] ?? "1320x860").split(separator: "x").compactMap { Double($0) }
            if size.count == 2 { w.setFrame(NSRect(x: 60, y: 60, width: size[0], height: size[1]), display: true) }
        }
        let steps = (env["GROUNDSTOP_SNAPSHOT_STEPS"] ?? "overview,new,models,resources,storage").split(separator: ",").map(String.init)
        for (i, step) in steps.enumerated() {
            let parts = step.split(separator: ":").map(String.init)
            var wait = 2.5
            model.showGuide = false
            model.catalogDetail = nil
            switch parts.first ?? "" {
            case "overview": model.route = .overview
            case "new":
                // "new:host" shows the start screen with its seal chosen.
                if parts.count > 1 { model.sealRequest = parts[1] }
                model.route = .newSandbox
            case "models":
                model.modelsTab = .installed
                model.route = .models
            case "discover":
                model.modelsTab = .discover
                model.route = .models
                wait = 4
            case "catalog":
                model.modelsTab = .discover
                model.route = .models
                if parts.count > 1 { model.catalogDetail = parts[1] }
                wait = 4
            case "resources": model.route = .resources
            case "storage":
                model.route = .storage
                wait = 8
            case "sandbox":
                if parts.count > 2 {
                    Prefs.shared.inspectorTab = parts[2]
                    Prefs.shared.inspectorOpen = parts[2] != "none"
                }
                if parts.count > 1 { model.route = .sandbox(resolve(parts[1], model)) }
                wait = 5
            case "review":
                if parts.count > 1 {
                    let id = resolve(parts[1], model)
                    model.reviewRequest = id
                    model.route = .sandbox(id)
                }
                wait = 6
            case "guide":
                model.guideStart = parts.count > 1 ? Int(parts[1]) : 0
                model.showGuide = true
                wait = parts.count > 1 && parts[1] == "5" ? 8 : 3
            case "settings":
                model.settingsRequest += 1
                if parts.count > 1 { UserDefaults.standard.set(parts[1], forKey: "settingsTab") }
            case "palette": model.showPalette = true
            case "cleanup":
                model.showCleanup = true
                wait = 6
            case "filter": model.filter = parts.count > 1 ? parts[1] : ""
            case "rename":
                if parts.count > 1 { model.renameRequest = model.sandbox(resolve(parts[1], model)) }
            case "type":
                // Text typed into whatever has the caret, then Return if asked:
                // "type:hello there:return".
                if let w = mainWindow {
                    w.makeKey()
                    try? await Task.sleep(for: .milliseconds(400))
                    for ch in (parts.count > 1 ? parts[1] : "") { key(String(ch), code: 0, in: w) }
                    if parts.count > 2, parts[2] == "return" {
                        try? await Task.sleep(for: .milliseconds(300))
                        key("\r", code: 36, in: w)
                    }
                }
            case "click":
                // A click at a point of the main window, counted from its top left:
                // "click:120:400".
                if let w = mainWindow, parts.count > 2, let x = Double(parts[1]), let y = Double(parts[2]) {
                    w.makeKey()
                    let at = NSPoint(x: x, y: Double(w.frame.height) - y)
                    for type in [NSEvent.EventType.leftMouseDown, .leftMouseUp] {
                        if let e = NSEvent.mouseEvent(
                            with: type, location: at, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                            windowNumber: w.windowNumber, context: nil, eventNumber: 0, clickCount: 1, pressure: 1) {
                            NSApp.postEvent(e, atStart: false)
                        }
                    }
                }
            case "menubar": showMenuBar(model)
            case "sidebar": showSidebar(model)
            case "days":
                // Opens or closes a heading of the sidebar: "days:older".
                if parts.count > 1, let d = SandboxDays(rawValue: parts[1]) { Prefs.shared.toggleDays(d) }
            default: break
            }
            try? await Task.sleep(for: .seconds(wait))
            capture(folder, String(format: "%02d-%@", i + 1, step.replacingOccurrences(of: ":", with: "-")))
            model.showPalette = false
            model.showCleanup = false
            model.renameRequest = nil
        }
        exit(0)
    }

    /// A sandbox by identifier, by the start of one, or "busiest" for the one
    /// with the longest log.
    private static func resolve(_ text: String, _ model: AppModel) -> String {
        if text == "busiest" { return model.sandboxes.max { ($0.last_seq ?? 0) < ($1.last_seq ?? 0) }?.id ?? text }
        if text == "running" { return model.sandboxes.first { $0.isRunning }?.id ?? text }
        return model.sandboxes.first { $0.id.hasPrefix(text) }?.id ?? text
    }

    private static var mainWindow: NSWindow? {
        NSApp.windows.filter { $0.isVisible && $0.canBecomeMain }.max { $0.frame.width < $1.frame.width }
    }

    private static var menuBarWindow: NSWindow?

    /// The menu bar item's content, in a window of its own: the item itself
    /// opens only under the pointer.
    private static func showMenuBar(_ model: AppModel) {
        let host = NSHostingView(rootView: MenuBarView().environment(model).environment(Prefs.shared).tint(Theme.ion))
        let w = NSWindow(contentRect: NSRect(x: 80, y: 80, width: 380, height: 520), styleMask: [.titled], backing: .buffered, defer: false)
        w.title = "menubar"
        w.contentView = host
        w.setContentSize(host.fittingSize)
        w.orderFront(nil)
        menuBarWindow = w
    }

    /// The window as the window server draws it, glass and all. Only this
    /// app's own window is asked for, which needs no screen-recording
    /// permission. The call is no longer in the SDK's headers, so it is looked
    /// up by name; without it, the views draw themselves instead.
    private static func composited(_ window: NSWindow) -> CGImage? {
        guard ProcessInfo.processInfo.environment["GROUNDSTOP_SNAPSHOT_PLAIN"] == nil else { return nil }
        typealias Create = @convention(c) (CGRect, UInt32, UInt32, UInt32) -> Unmanaged<CGImage>?
        guard let symbol = dlsym(UnsafeMutableRawPointer(bitPattern: -2), "CGWindowListCreateImage") else { return nil }
        let create = unsafeBitCast(symbol, to: Create.self)
        // optionIncludingWindow = 8; boundsIgnoreFraming | bestResolution = 1 | 8.
        return create(.null, 8, UInt32(window.windowNumber), 9)?.takeRetainedValue()
    }

    private static func key(_ characters: String, code: UInt16, in window: NSWindow) {
        for type in [NSEvent.EventType.keyDown, .keyUp] {
            if let e = NSEvent.keyEvent(
                with: type, location: .zero, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                windowNumber: window.windowNumber, context: nil, characters: characters,
                charactersIgnoringModifiers: characters, isARepeat: false, keyCode: code) {
                window.sendEvent(e)
            }
        }
    }

    private static var sidebarWindow: NSWindow?

    /// The sidebar in a window of its own, without its glass: the glass is
    /// drawn by the window server and does not come out in these pictures.
    private static func showSidebar(_ model: AppModel) {
        let host = NSHostingView(rootView: Sidebar(plain: true).environment(model).environment(Prefs.shared).tint(Theme.ion).frame(width: 280, height: 760))
        let w = NSWindow(contentRect: NSRect(x: 80, y: 80, width: 280, height: 760), styleMask: [.titled], backing: .buffered, defer: false)
        w.title = "sidebar"
        w.contentView = host
        w.orderFront(nil)
        sidebarWindow = w
    }

    private static func capture(_ folder: String, _ name: String) {
        var index = 0
        for window in NSApp.windows where window.isVisible {
            guard let view = window.contentView?.superview ?? window.contentView, view.bounds.width > 100 else { continue }
            var data: Data?
            if let image = composited(window) {
                data = NSBitmapImageRep(cgImage: image).representation(using: .png, properties: [:])
            } else if let rep = view.bitmapImageRepForCachingDisplay(in: view.bounds) {
                view.cacheDisplay(in: view.bounds, to: rep)
                data = rep.representation(using: .png, properties: [:])
            }
            guard let data else { continue }
            let suffix = index == 0 ? "" : "-\(index)"
            let label = window.title.isEmpty ? "" : "-" + window.title.lowercased().filter { $0.isLetter || $0.isNumber }.prefix(16)
            try? data.write(to: URL(fileURLWithPath: "\(folder)/\(name)\(suffix)\(label).png"))
            index += 1
        }
    }
}
