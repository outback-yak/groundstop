import Foundation

/// Release versions as Groundstop stamps them ("v0.1.0", "v0.1.0-rc2"), and
/// whether one is newer than another. A developer's build ("0.1.0-dev+…")
/// is never compared: it is not a release, and the app never offers to
/// replace it.
enum ReleaseVersion {
    struct Parsed {
        var numbers: [Int]
        var pre: String
    }

    static func parse(_ s: String) -> Parsed? {
        var v = s.trimmingCharacters(in: .whitespaces)
        if v.hasPrefix("v") { v.removeFirst() }
        if v.contains("dev") || v.contains("+") || v.isEmpty { return nil }
        let parts = v.split(separator: "-", maxSplits: 1).map(String.init)
        let numbers = parts[0].split(separator: ".").compactMap { Int($0) }
        guard numbers.count == 3 else { return nil }
        return Parsed(numbers: numbers, pre: parts.count > 1 ? parts[1] : "")
    }

    /// Whether a is a newer release than b. False when either is not a release.
    static func newer(_ a: String, than b: String) -> Bool {
        guard let x = parse(a), let y = parse(b) else { return false }
        if x.numbers != y.numbers { return x.numbers.lexicographicallyPrecedes(y.numbers) == false }
        if x.pre == y.pre { return false }
        if x.pre.isEmpty { return true }    // a release is newer than its candidates
        if y.pre.isEmpty { return false }
        return x.pre.compare(y.pre, options: .numeric) == .orderedDescending
    }
}

extension CLI {
    /// The version of the command this app carries, as it prints it.
    static func bundledVersion() async -> String? {
        guard let b = bundled, let r = try? await run(binary: b, ["version"]), r.ok else { return nil }
        // "groundstop v0.1.0-rc2 (API v1, …)"
        let words = r.output.split(whereSeparator: { $0 == " " || $0 == "\n" })
        return words.count > 1 ? String(words[1]) : nil
    }
}

extension AppModel {
    /// The newer release this app carries, when the daemon runs an older one.
    var commandUpdate: String? {
        guard let carried = bundledCommandVersion, let running = version?.daemon,
              ReleaseVersion.newer(carried, than: running) else { return nil }
        return carried
    }

    /// Puts the command this app carries in place of the installed one, and
    /// moves the daemon onto it. Sandboxes keep running (README, "Install in
    /// detail": groundstop start moves a running daemon onto a new version).
    func updateCommand() async {
        _ = await act("cli-update") {
            let binary = try CLI.installFromBundle()
            let r = try await CLI.run(binary: binary, ["start"])
            guard r.ok else { throw CLI.Failure.failed(r.output.isEmpty ? "groundstop start exited \(r.status)" : r.output) }
            toast("The groundstop command and the daemon are now \(bundledCommandVersion ?? "the app's version").")
        }
        reconnect()
        try? await Task.sleep(for: .seconds(1))
        await refresh()
    }
}
