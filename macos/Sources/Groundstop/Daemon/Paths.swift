import Foundation

/// Where Groundstop keeps things on this computer. The rules are the daemon's
/// own (internal/statedir, internal/hostconfig): an environment variable, then
/// the XDG folder, then ~/.local.
enum Paths {
    static let home = FileManager.default.homeDirectoryForCurrentUser.path

    private static func env(_ name: String) -> String? {
        guard let v = ProcessInfo.processInfo.environment[name], !v.isEmpty else { return nil }
        return v
    }

    /// The state directory: the socket, the configuration, the sandboxes.
    static var stateDir: String {
        if let v = Prefs.shared.stateDirOverride, !v.isEmpty { return (v as NSString).expandingTildeInPath }
        if let v = env("GROUNDSTOP_STATE_DIR") { return v }
        if let xdg = env("XDG_STATE_HOME"), xdg.hasPrefix("/") { return xdg + "/groundstop" }
        return home + "/.local/state/groundstop"
    }

    /// The data directory: model files, runtimes, the engine and the base disk.
    static var dataDir: String {
        if let v = env("GROUNDSTOP_DATA_DIR") { return v }
        if let xdg = env("XDG_DATA_HOME"), xdg.hasPrefix("/") { return xdg + "/groundstop" }
        return home + "/.local/share/groundstop"
    }

    static var socket: String { stateDir + "/groundstop.sock" }
    static var configFile: String { stateDir + "/config.toml" }
    static var recipesDir: String { stateDir + "/recipes" }
    static var weightsDir: String { dataDir + "/weights" }

    /// What the app itself keeps: the speech model, nothing else.
    static var appSupport: String {
        let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first?.path
            ?? home + "/Library/Application Support"
        return base + "/Groundstop"
    }

    static var speechDir: String { appSupport + "/Speech" }

    /// A path with the home folder written as "~".
    static func tilde(_ path: String) -> String {
        if path == home { return "~" }
        if path.hasPrefix(home + "/") { return "~" + path.dropFirst(home.count) }
        return path
    }

    static func exists(_ path: String) -> Bool { FileManager.default.fileExists(atPath: path) }
}
