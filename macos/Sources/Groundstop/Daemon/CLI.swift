import Foundation

/// The `groundstop` command. The app does through it what the daemon takes from
/// the command line only: starting the daemon itself, and writing a model's
/// recipe or a provider into this computer's configuration.
enum CLI {
    struct Result: Sendable {
        var status: Int32
        var output: String
        var ok: Bool { status == 0 }
    }

    enum Failure: Error, LocalizedError {
        case notFound
        case failed(String)

        var errorDescription: String? {
            switch self {
            case .notFound: return "The groundstop command is not installed on this computer."
            case .failed(let why): return why
            }
        }
    }

    /// The command that comes inside the app bundle, if this build has one.
    static var bundled: String? {
        guard let dir = Bundle.main.resourceURL?.appendingPathComponent("cli/bin/groundstop").path,
              FileManager.default.isExecutableFile(atPath: dir) else { return nil }
        return dir
    }

    static var installTarget: String { Paths.home + "/.local/bin/groundstop" }

    /// The installed command: the one the user named, else the usual places.
    static func locate() -> String? {
        let fm = FileManager.default
        var candidates: [String] = []
        if let o = Prefs.shared.cliOverride, !o.isEmpty { candidates.append((o as NSString).expandingTildeInPath) }
        candidates += [installTarget, "/opt/homebrew/bin/groundstop", "/usr/local/bin/groundstop"]
        for dir in (ProcessInfo.processInfo.environment["PATH"] ?? "").split(separator: ":") {
            candidates.append(String(dir) + "/groundstop")
        }
        return candidates.first { fm.isExecutableFile(atPath: $0) }
    }

    /// Copies the bundled command and its engine to ~/.local, as install.sh does:
    /// the service the daemon runs as must not point inside an app that can move.
    @discardableResult
    static func installFromBundle(prefix: String = Paths.home + "/.local") throws -> String {
        guard let source = bundled else { throw Failure.notFound }
        let fm = FileManager.default
        let root = URL(fileURLWithPath: source).deletingLastPathComponent().deletingLastPathComponent()
        let prefix = URL(fileURLWithPath: prefix)
        try fm.createDirectory(at: prefix.appendingPathComponent("bin"), withIntermediateDirectories: true)
        let target = prefix.appendingPathComponent("bin/groundstop")
        let staged = target.appendingPathExtension("new")
        try? fm.removeItem(at: staged)
        try fm.copyItem(at: URL(fileURLWithPath: source), to: staged)
        try fm.setAttributes([.posixPermissions: 0o755], ofItemAtPath: staged.path)
        _ = try fm.replaceItemAt(target, withItemAt: staged)
        let engine = root.appendingPathComponent("libexec/groundstop/engine")
        if fm.fileExists(atPath: engine.path) {
            let lib = prefix.appendingPathComponent("libexec/groundstop")
            try fm.createDirectory(at: lib, withIntermediateDirectories: true)
            let dest = lib.appendingPathComponent("engine")
            let stagedEngine = lib.appendingPathComponent("engine.new")
            try? fm.removeItem(at: stagedEngine)
            try fm.copyItem(at: engine, to: stagedEngine)
            if fm.fileExists(atPath: dest.path) {
                _ = try fm.replaceItemAt(dest, withItemAt: stagedEngine)
            } else {
                try fm.moveItem(at: stagedEngine, to: dest)
            }
            clearDownloadMark(dest.path)
        }
        clearDownloadMark(target.path)
        return target.path
    }

    /// An app that came through a browser or AirDrop carries macOS's download
    /// mark, and so does every file copied out of it; macOS refuses to run a
    /// marked program from a terminal or a login service. The user opened the
    /// app and asked it to install its command, so the copies it installs are
    /// cleared of the mark, as the installer's own are never marked at all
    /// (README, "Install in detail").
    private static func clearDownloadMark(_ path: String) {
        removexattr(path, "com.apple.quarantine", XATTR_NOFOLLOW)
        guard let walker = FileManager.default.enumerator(atPath: path) else { return }
        for case let name as String in walker {
            removexattr(path + "/" + name, "com.apple.quarantine", XATTR_NOFOLLOW)
        }
    }

    /// Runs the command and gathers what it prints. `onLine` gets each line as
    /// it arrives, for a step the user watches.
    static func run(
        _ arguments: [String], extraEnv: [String: String] = [:], onLine: (@Sendable (String) -> Void)? = nil
    ) async throws -> Result {
        guard let binary = locate() else { throw Failure.notFound }
        return try await run(binary: binary, arguments, extraEnv: extraEnv, onLine: onLine)
    }

    static func run(
        binary: String, _ arguments: [String], extraEnv: [String: String] = [:],
        onLine: (@Sendable (String) -> Void)? = nil
    ) async throws -> Result {
        try await withCheckedThrowingContinuation { cont in
            let process = Process()
            process.executableURL = URL(fileURLWithPath: binary)
            process.arguments = arguments
            var env = ProcessInfo.processInfo.environment
            // An app started from the Finder has a bare PATH; the command looks
            // for git and cargo when it builds parts from source.
            let extra = [Paths.home + "/.local/bin", Paths.home + "/.cargo/bin", "/opt/homebrew/bin", "/usr/local/bin"]
            env["PATH"] = (extra + [env["PATH"] ?? "/usr/bin:/bin:/usr/sbin:/sbin"]).joined(separator: ":")
            if let o = Prefs.shared.stateDirOverride, !o.isEmpty {
                env["GROUNDSTOP_STATE_DIR"] = (o as NSString).expandingTildeInPath
            }
            for (k, v) in extraEnv { env[k] = v }
            process.environment = env
            let pipe = Pipe()
            process.standardOutput = pipe
            process.standardError = pipe
            process.standardInput = FileHandle.nullDevice
            let collected = OutputBox()
            pipe.fileHandleForReading.readabilityHandler = { handle in
                let data = handle.availableData
                guard !data.isEmpty else { return }
                for line in collected.append(data) { onLine?(line) }
            }
            process.terminationHandler = { p in
                pipe.fileHandleForReading.readabilityHandler = nil
                let rest = pipe.fileHandleForReading.readDataToEndOfFile()
                for line in collected.append(rest, flush: true) { onLine?(line) }
                cont.resume(returning: Result(status: p.terminationStatus, output: collected.text))
            }
            do {
                try process.run()
            } catch {
                pipe.fileHandleForReading.readabilityHandler = nil
                cont.resume(throwing: Failure.failed("Could not run \(binary): \(error.localizedDescription)"))
            }
        }
    }
}

private final class OutputBox: @unchecked Sendable {
    private let lock = NSLock()
    private var all = Data()
    private var partial = ""

    var text: String {
        lock.lock()
        defer { lock.unlock() }
        return String(decoding: all, as: UTF8.self)
    }

    func append(_ data: Data, flush: Bool = false) -> [String] {
        lock.lock()
        defer { lock.unlock() }
        all.append(data)
        partial += String(decoding: data, as: UTF8.self)
        var lines = partial.components(separatedBy: "\n")
        partial = flush ? "" : (lines.popLast() ?? "")
        if flush, lines.last == "" { lines.removeLast() }
        return lines
    }
}
