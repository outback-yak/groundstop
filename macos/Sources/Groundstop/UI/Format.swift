import Foundation

/// How numbers, sizes and times are written: the web app's rules, so that the
/// two interfaces never show one figure two ways.
enum Fmt {
    static func int(_ n: Int?) -> String {
        guard let n else { return "–" }
        return n.formatted(.number)
    }

    /// 12.3K, 1.23M, 1.2B; a plain integer below ten thousand.
    static func compact(_ value: Double?) -> String {
        guard let v = value, v.isFinite else { return "–" }
        let a = abs(v)
        if a >= 1e10 { return String(format: "%.0fB", v / 1e9) }
        if a >= 1e9 { return String(format: "%.1fB", v / 1e9) }
        if a >= 1e7 { return String(format: "%.1fM", v / 1e6) }
        if a >= 1e6 { return String(format: "%.2fM", v / 1e6) }
        if a >= 1e4 { return String(format: "%.1fK", v / 1e3) }
        return Int(v.rounded()).formatted(.number)
    }

    static func compact(_ value: Int?) -> String { compact(value.map(Double.init)) }

    static func tokens(_ n: Int?) -> String {
        guard let n else { return "–" }
        if n == 1 { return "1 token" }
        return compact(n) + " tokens"
    }

    static func speed(_ v: Double?) -> String? {
        guard let v, v.isFinite, v > 0 else { return nil }
        if v < 10 { return String(format: "%.1f tok/s", v) }
        return compact(v.rounded()) + " tok/s"
    }

    /// Sizes in decimal units, as models and disks are sold.
    static func bytes(_ value: Int?) -> String {
        guard let value else { return "–" }
        return bytes(Double(value))
    }

    static func bytes(_ value: Int64) -> String { bytes(Double(value)) }

    static func bytes(_ v: Double) -> String {
        let a = abs(v)
        if a >= 1e12 { return String(format: "%.2f TB", v / 1e12) }
        if a >= 1e11 { return String(format: "%.0f GB", v / 1e9) }
        if a >= 1e9 { return String(format: "%.1f GB", v / 1e9) }
        if a >= 1e6 { return String(format: "%.0f MB", v / 1e6) }
        if a >= 1e3 { return String(format: "%.0f kB", v / 1e3) }
        return String(format: "%.0f B", v)
    }

    /// Memory, in the units a Mac states its own in: a Mac sold with 96 GB has
    /// 96 GB here, not the 103 GB it is when counted in thousands. Disk sizes
    /// stay in thousands (`bytes`), as the Finder and download pages give them.
    static func mem(_ v: Double) -> String {
        let gib = v / 1_073_741_824
        if abs(gib) >= 100 { return String(format: "%.0f GB", gib) }
        if abs(gib) >= 1 {
            let text = String(format: "%.1f", gib)
            return (text.hasSuffix(".0") ? String(text.dropLast(2)) : text) + " GB"
        }
        return String(format: "%.0f MB", v / 1_048_576)
    }

    static func mem(_ value: Int?) -> String {
        guard let value else { return "–" }
        return mem(Double(value))
    }

    static func mem(_ value: UInt64) -> String { mem(Double(value)) }

    /// Memory as a bare number of GB, for "54 / 96 GB".
    static func memNumber(_ v: Double) -> String {
        let gib = v / 1_073_741_824
        return gib >= 10 ? String(format: "%.0f", gib) : String(format: "%.1f", gib)
    }

    static func gb(_ value: Int?) -> String {
        guard let value else { return "–" }
        let g = Double(value) / 1e9
        return g >= 100 ? String(format: "%.0f GB", g) : String(format: "%.1f GB", g)
    }

    /// A day written YYYY-MM-DD, as people write it: "18 Dec 2026".
    static func day(_ text: String) -> String {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.dateFormat = "yyyy-MM-dd"
        guard let d = f.date(from: text) else { return text }
        return d.formatted(.dateTime.day().month(.abbreviated).year())
    }

    static func percent(_ fraction: Double?) -> String {
        guard let f = fraction else { return "–" }
        let p = f * 100
        if p > 0, p < 10 { return String(format: "%.1f%%", p) }
        return String(format: "%.0f%%", p)
    }

    /// A length of time from milliseconds: 420 ms, 3.2 s, 4m 05s, 2h 10m, 3d 4h.
    static func duration(ms: Double?) -> String {
        guard let ms, ms.isFinite else { return "–" }
        if ms < 1000 { return String(format: "%.0f ms", ms) }
        let s = ms / 1000
        if s < 10 { return String(format: "%.1f s", s) }
        if s < 60 { return String(format: "%.0f s", s) }
        let total = Int(s)
        if total < 3600 { return String(format: "%dm %02ds", total / 60, total % 60) }
        if total < 86400 { return String(format: "%dh %02dm", total / 3600, (total % 3600) / 60) }
        return String(format: "%dd %dh", total / 86400, (total % 86400) / 3600)
    }

    static func duration(seconds: Double?) -> String { duration(ms: seconds.map { $0 * 1000 }) }

    /// A running clock: 0:07, 12:40, 1:02:03.
    static func elapsed(_ seconds: TimeInterval) -> String {
        let t = max(0, Int(seconds))
        if t >= 3600 { return String(format: "%d:%02d:%02d", t / 3600, (t % 3600) / 60, t % 60) }
        return String(format: "%d:%02d", t / 60, t % 60)
    }

    private static let isoFractional: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }()

    private static let isoPlain = ISO8601DateFormatter()

    static func date(_ text: String?) -> Date? {
        guard let text, !text.isEmpty else { return nil }
        return isoFractional.date(from: text) ?? isoPlain.date(from: text)
    }

    /// now, 4m, 3h, 2d.
    static func ago(_ text: String?, now: Date = Date()) -> String {
        guard let d = date(text) else { return "" }
        return ago(d, now: now)
    }

    static func ago(_ d: Date, now: Date = Date()) -> String {
        let s = now.timeIntervalSince(d)
        if s < 45 { return "now" }
        if s < 3600 { return "\(max(1, Int(s / 60)))m" }
        if s < 86400 { return "\(Int(s / 3600))h" }
        return "\(Int(s / 86400))d"
    }

    static func agoLong(_ text: String?) -> String {
        let a = ago(text)
        if a.isEmpty { return "" }
        return a == "now" ? "just now" : a + " ago"
    }

    static func clock(_ text: String?, seconds: Bool = false) -> String {
        guard let d = date(text) else { return "" }
        return d.formatted(date: .omitted, time: seconds ? .standard : .shortened)
    }

    static func dateTime(_ text: String?) -> String {
        guard let d = date(text) else { return "" }
        return d.formatted(date: .abbreviated, time: .shortened)
    }

    static func plural(_ n: Int, _ one: String, _ many: String? = nil) -> String {
        "\(n.formatted(.number)) \(n == 1 ? one : (many ?? one + "s"))"
    }

    static func oneLine(_ text: String, max: Int = 160) -> String {
        let line = text.split(whereSeparator: \.isNewline).first.map(String.init) ?? ""
        let trimmed = line.trimmingCharacters(in: .whitespaces)
        return trimmed.count > max ? String(trimmed.prefix(max)) + "…" : trimmed
    }
}

/// The words of the product, shared by every screen: the web app's own.
enum Words {
    struct Net {
        var label: String
        var short: String
        var long: String
        var icon: String
    }

    static func net(_ mode: String) -> Net {
        switch mode {
        case "gated":
            return Net(
                label: "Gated", short: "The model, plus the hosts you list.",
                long: "The model, the hosts you list and, if you allow them, the package registries for downloads. Everything else is blocked at the seal and logged.",
                icon: "line.3.horizontal.decrease.circle")
        case "open":
            return Net(
                label: "Open", short: "The model and any public host.",
                long: "Any public host is reachable, so installs and downloads work, and anything the agent reads can leave. Every request is logged. This computer and private networks stay out of reach.",
                icon: "globe")
        case "unrestricted":
            // An agent on this computer: there is no seal to change.
            return Net(
                label: "Unrestricted", short: "Not a sandbox: the agent reaches anything this computer can.",
                long: "Not a sandbox: the agent reaches anything this computer can, with your user's rights: your files, your accounts and keys, the internet and your network. Nothing it reaches is logged, and there is no seal to change.",
                icon: "exclamationmark.triangle")
        default:
            return Net(
                label: "Sealed", short: "The model and nothing else.",
                long: "Only the model is reachable. Every other request is blocked at the seal and logged, so you can see what the agent tried.",
                icon: "lock.fill")
        }
    }

    static let thinkingLevels = ["off", "low", "medium", "high", "xhigh"]

    static func thinking(_ level: String) -> (label: String, about: String) {
        switch level {
        case "off": return ("Off", "Answers straight away. Fastest.")
        case "low": return ("Low", "A short think before it acts.")
        case "medium": return ("Medium", "Thinks things through first. A good default.")
        case "high": return ("High", "Longer thought for harder problems.")
        case "xhigh": return ("Max", "The model's highest effort. Slowest.")
        default: return ("Default", "Medium, unless its sandbox file says.")
        }
    }

    static func approvals(_ mode: String) -> (label: String, about: String) {
        if mode == "ask" {
            return ("Ask first", "What the agent asks to do waits for you to approve or deny it.")
        }
        return ("Auto", "Everything the agent asks is answered yes. The seal still decides what it can reach.")
    }

    static let registryWarning =
        "Downloads from a registry can carry anything: a package can bring in code or instructions the agent will follow. And a registry is a side channel: what the agent asks for, and when, reaches a public service, which is a way for information to leave."
}
