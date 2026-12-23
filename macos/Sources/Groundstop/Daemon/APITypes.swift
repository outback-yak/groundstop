import Foundation

// The shapes of the daemon's API (docs/API.md). Field names are the wire's own,
// snake_case and all, so that this file can be read beside API.md and
// internal/api without a table of translations. Nearly every field is optional:
// within v1 the daemon only adds fields, and an older daemon lacks some.

struct Version: Codable, Hashable {
    var daemon: String?
    var build: String?
    var api: String?
    var sandbox_file: Int?
    var driver: String?
    var isolation: String?
    var warnings: [String]?
    /// Whether a sandbox may run its agent on this computer itself; absent
    /// from a daemon older than that, which offers nothing of it.
    var host_agents: HostAgents?
}

/// Agents on this computer (SPEC 14.1): the user's setting, whether this Mac
/// has what such an agent needs, and the warning shown before either.
struct HostAgents: Codable, Hashable {
    var allowed: Bool?
    var ready: Bool?
    var problem: String?
    var warning: String?

    var isAllowed: Bool { allowed ?? false }
    var isReady: Bool { isAllowed && (ready ?? false) }
}

/// What the user confirms before an agent starts on this computer: the
/// folder ("" for a new, empty one), the warning, and the token the retried
/// request carries. Asked at every start and never kept.
struct HostConfirmation: Codable, Hashable {
    var folder: String?
    var warning: String?
    var token: String?
    var sandbox: String?
}

struct Approval: Codable, Hashable, Identifiable {
    var id: String
    var prompt: String?
    var asked: String?
}

struct Usage: Codable, Hashable {
    var input_tokens: Int?
    var output_tokens: Int?
    var cached_tokens: Int?
    var context_tokens: Int?
    var context_window: Int?
    var turns: Int?
    var tool_calls: Int?
    var compactions: Int?
    var thinking_ms: Double?
    var reasoning_tokens: Int?
    var output_per_second: Double?
    var reasoning_per_second: Double?
    var prompt_per_second: Double?
    var estimated: Bool?

    /// The share of the context window in use, 0 to 1, or nil when unknown.
    var contextFraction: Double? {
        guard let t = context_tokens, let w = context_window, w > 0 else { return nil }
        return min(1, max(0, Double(t) / Double(w)))
    }
}

struct NetStatus: Codable, Hashable {
    var mode: String?
    var allow: [String]?
    var registries: Bool?
    var reached: Int?
    var blocked: Int?
    var model_calls: Int?
}

struct ChangesStatus: Codable, Hashable {
    var n: Int?
    var collected: String?
    var pending: Int?
    var held: Int?
    var conflicts: Int?
    var applied: Int?
}

struct Sandbox: Codable, Hashable, Identifiable {
    var id: String
    var name: String
    var name_source: String?
    var state: String
    var state_source: String?
    var error: String?
    var machine: String?
    var supervisor: String?
    var supervisor_pid: Int?
    var driver: String?
    var isolation: String?
    var project: String?
    var network_mode: String?
    var pending_changes: Int?
    var created: String?
    var last_seq: Int?
    var last_used: String?
    var warnings: [String]?
    var thinking: String?
    var approval_mode: String?
    var approvals: [Approval]?
    var auto_compaction: Bool?
    var activity: String?
    var usage: Usage?
    var network: NetStatus?
    var provider: String?
    var model_problem: String?
    var changes: ChangesStatus?
    var file: String?
    var accepted_hash: String?
    var spec: JSONValue?

    var isRunning: Bool { machine == "running" }
    /// The latest message, tool call or turn. A daemon older than the field
    /// knows only when it was started.
    var used: String? { last_used ?? created }
    /// An agent on this computer is never sealed, whatever its status says: a
    /// daemon has been seen to store a seal for a stopped one.
    var mode: String { onHost ? "unrestricted" : (network?.mode ?? network_mode ?? "sealed") }
    /// An agent on this computer, not in a sandbox: no seal, no copy, no review.
    var onHost: Bool { driver == "host" }
    var asks: [Approval] { approvals ?? [] }
    var needsYou: Bool { isRunning && (state == "waiting" || !asks.isEmpty) }
    var pending: Int { changes?.pending ?? pending_changes ?? 0 }
    var projectName: String { project.map { ($0 as NSString).lastPathComponent } ?? "" }

    /// What it is at, in the web app's groups.
    var group: SandboxGroup {
        if needsYou { return .needsYou }
        if isRunning && (state == "working" || state == "starting") { return .working }
        if isRunning { return .idle }
        return .ended
    }

    /// The state in a word, for a list.
    var stateWord: String {
        if state == "failed" { return "Failed" }
        if !isRunning { return "Ended" }
        if needsYou { return "Waiting for you" }
        switch state {
        case "working": return "Working"
        case "starting": return "Starting"
        default: return "Idle"
        }
    }

    /// What the sandbox is doing, in a line: its question, its error, or what
    /// the agent says it is at.
    var doing: String? {
        if let p = asks.first?.prompt, !p.isEmpty { return "asks: " + p }
        if state == "failed", let e = error, !e.isEmpty { return e }
        if state == "working" || state == "waiting", let a = activity, !a.isEmpty { return a }
        return nil
    }

    /// The state in words. What the agent says of itself is marked as its claim.
    var stateText: String {
        var s = state.prefix(1).uppercased() + state.dropFirst()
        if state_source == "agent" { s += " (agent says)" }
        if supervisor == "unresponsive" { s += " · supervisor not answering" }
        return s
    }
}

enum SandboxGroup: Int, CaseIterable, Identifiable {
    case needsYou, working, idle, ended
    var id: Int { rawValue }
    var title: String {
        switch self {
        case .needsYou: return "Needs you"
        case .working: return "Working"
        case .idle: return "Idle"
        case .ended: return "Ended"
        }
    }
}

struct SandboxList: Codable { var sandboxes: [Sandbox] }

struct WideningField: Codable, Hashable {
    var field: String?
    var value: JSONValue?
    var why: String?
}

struct Acceptance: Codable, Hashable {
    var file: String?
    var hash: String?
    var fields: [WideningField]?
}

struct APIErrorBody: Codable {
    struct Inner: Codable {
        var code: String?
        var message: String?
        var acceptance: Acceptance?
        var host: HostConfirmation?
    }
    var error: Inner?
}

// MARK: - Events

struct LogEvent: Codable, Identifiable, Hashable {
    var seq: Int
    var t: String?
    var type: String
    var data: JSONValue?
    var id: Int { seq }
}

// MARK: - Network

struct HostCount: Codable, Hashable, Identifiable {
    var host: String
    var reached: Int?
    var blocked: Int?
    var id: String { host }
}

struct NetworkInfo: Codable, Hashable {
    var mode: String?
    var allow: [String]?
    var rules: [JSONValue]?
    var registries: Bool?
    var reached: Int?
    var blocked: Int?
    var model_calls: Int?
    var hosts: [HostCount]?
    var registry_hosts: [String]?
}

struct NetRequest: Codable, Hashable, Identifiable {
    var seq: Int
    var t: String?
    var decision: String?
    var model: Bool?
    var reason: String?
    var method: String?
    var url: String?
    var host: String?
    var id: Int { seq }
}

struct NetRequests: Codable {
    var requests: [NetRequest]?
    var next_before: Int?
    var complete: Bool?
}

// MARK: - Workspace

struct ChangeFile: Codable, Hashable, Identifiable {
    var path: String
    var status: String?
    var size: Int?
    var binary: Bool?
    var held: Bool?
    var held_why: String?
    var conflict: Bool?
    var executable: Bool?
    var mode_changed: Bool?
    var id: String { path }

    var isHeld: Bool { held ?? false }
    var isConflict: Bool { conflict ?? false }
    var isImage: Bool {
        let e = (path as NSString).pathExtension.lowercased()
        return ["png", "jpg", "jpeg", "gif", "webp"].contains(e)
    }
}

struct ChangeCounts: Codable, Hashable {
    var added: Int?
    var modified: Int?
    var deleted: Int?
    var held: Int?
    var conflicts: Int?
}

struct ChangeSet: Codable, Hashable {
    var n: Int?
    var collected: String?
    var files: [ChangeFile]?
    var counts: ChangeCounts?
    var truncated: Bool?
}

struct FileDiff: Codable, Hashable {
    var path: String?
    var status: String?
    var binary: Bool?
    var old: String?
    var new: String?
    var truncated: Bool?
    var executable: Bool?
    var mode_changed: Bool?
}

struct ApplyResult: Codable, Hashable {
    var applied: [String]?
    var held: [String]?
    var conflicts: [String]?
    var backup: String?
}

// MARK: - Providers, models, runtimes

struct DownloadState: Codable, Hashable {
    var state: String?
    var bytes_done: Int?
    var bytes_total: Int?
    var bytes_per_second: Double?
    var eta_seconds: Double?
    var error: String?

    var isRunning: Bool { state == "running" }
    var fraction: Double {
        guard let d = bytes_done, let t = bytes_total, t > 0 else { return 0 }
        return min(1, Double(d) / Double(t))
    }
}

struct ProviderMetrics: Codable, Hashable {
    var tokens_generated: Double?
    var tokens_prompt: Double?
    var tokens_cached: Double?
    var generation_seconds: Double?
    var prompt_seconds: Double?
    var tokens_per_second: Double?
    var prompt_tokens_per_second: Double?
    var requests_processing: Double?
    var requests_deferred: Double?
}

struct Provider: Codable, Hashable, Identifiable {
    var name: String
    var kind: String?
    var label: String?
    var note: String?
    var base_url: String?
    var remote: Bool?
    var model: String?
    var secret: String?
    var command: [String]?
    var recipe: String?
    var problem: String?
    var `default`: Bool?
    var state: String?
    var pid: Int?
    var started: String?
    var log: String?
    var log_tail: String?
    var served_by: String?
    var files: [String]?
    var installed: Bool?
    var memory_bytes: Int?
    var downloadable: Bool?
    var download_command: [String]?
    var download: DownloadState?
    var metrics: ProviderMetrics?

    var id: String { name }
    var title: String { label ?? model ?? name }
    var isDefault: Bool { `default` ?? false }
    var isUp: Bool { state == "ready" || state == "external" }
    var isManaged: Bool { !(command ?? []).isEmpty }
    var hasFiles: Bool { !(files ?? []).isEmpty }

    var stateWords: String {
        switch state {
        case "remote": return "remote"
        case "stopped": return "stopped"
        case "starting": return "starting…"
        case "ready": return "ready"
        case "external": return "ready, started outside Groundstop"
        default: return state ?? "unknown"
        }
    }
}

struct ProviderList: Codable { var providers: [Provider] }

struct ProviderLog: Codable, Hashable {
    var path: String?
    var text: String?
    var from: Int?
    var to: Int?
    var size: Int?
    var running: Bool?
}

struct RecipeFile: Codable, Hashable {
    var role: String?
    var repo: String?
    var revision: String?
    var path: String?
    var size: Int?
    var sha256: String?
}

struct MeasuredCheck: Codable, Hashable {
    var name: String?
    var passed: Bool?
    var detail: String?
    var decode_tok_s: Double?
}

struct Measured: Codable, Hashable {
    struct Speeds: Codable, Hashable {
        var decode_tok_s: Double?
        var prefill_tok_s: Double?
    }
    var when: String?
    var runtime: String?
    var passed: Bool?
    var checks: [MeasuredCheck]?
    var footprint_bytes: Int?
    var ready_seconds: Double?
    var speeds: Speeds?
}

struct Recipe: Codable, Hashable {
    var id: String
    var label: String?
    var note: String?
    var model: String?
    var runtime: String?
    var memory: Int?
    var files: [RecipeFile]?
    var serve: JSONValue?
    var shape: JSONValue?
    var agent: JSONValue?
    var source: String?
    var prefer: Int?
    var measured: Measured?
}

struct Model: Codable, Hashable, Identifiable {
    var recipe: Recipe?
    var provider: Provider
    var bytes: Int?
    var memory_bytes: Int?
    var verified: Bool?
    var problem: String?

    var id: String { recipe?.id ?? provider.name }
    var title: String { recipe?.label ?? provider.title }
    var isBuiltin: Bool { recipe != nil && (recipe?.source ?? "builtin") == "builtin" }
    /// The recipe's file, for a recipe of the user's.
    var recipeFile: String? {
        guard let s = recipe?.source, s.hasPrefix("/") else { return nil }
        return s
    }
}

struct Runtime: Codable, Hashable, Identifiable {
    var name: String
    var about: String?
    var kind: String?
    var versions: [String]?
    var installed: [String]?
    var in_use: String?
    var update: String?
    var program: String?
    var trusted: Bool?
    var file: String?
    var id: String { name }
}

struct ModelList: Codable {
    var models: [Model]?
    var invalid: [String: String]?
    var invalid_runtimes: [String: String]?
    var runtimes: [Runtime]?
    var memory_bytes: Int?
    var recipe_dir: String?
}

struct RemovedModel: Codable {
    var id: String?
    var removed: Bool?
    var freed_bytes: Int?
}

// MARK: - Overview

struct Overview: Codable {
    struct Host: Codable, Hashable {
        var os: String?
        var arch: String?
        var cpus: Int?
        var memory_bytes: Int?
        var memory_available_bytes: Int?
        var disk_free_bytes: Int?
        var disk_total_bytes: Int?
    }
    struct Daemon: Codable, Hashable {
        var version: String?
        var api: String?
        var driver: String?
        var isolation: String?
        var warnings: [String]?
        var started: String?
        var uptime_seconds: Double?
        var state_dir: String?
    }
    struct Sandboxes: Codable, Hashable {
        var total: Int?
        var running: Int?
        var by_state: [String: Int]?
    }
    struct Totals: Codable, Hashable {
        var requests_reached: Int?
        var requests_blocked: Int?
        var model_calls: Int?
        var input_tokens: Int?
        var output_tokens: Int?
        var cached_tokens: Int?
        var turns: Int?
        var tool_calls: Int?
        var changes_pending: Int?
        var changes_held: Int?
        var approvals_waiting: Int?
    }
    var host: Host?
    var daemon: Daemon?
    var sandboxes: Sandboxes?
    var totals: Totals?
    var providers: [Provider]?
    var activity: [Activity]?
}

struct Activity: Codable, Hashable, Identifiable {
    var t: String?
    var sandbox: String?
    var name: String?
    var type: String?
    var text: String?
    var guest_text: String?
    var decision: String?
    var id: String { (t ?? "") + (sandbox ?? "") + (type ?? "") + (text ?? "") + (guest_text ?? "") }
}

// MARK: - Doctor and onboarding

struct Check: Codable, Hashable, Identifiable {
    var name: String
    var ok: Bool?
    var detail: String?
    var fix: String?
    var id: String { name }
}

struct Leftover: Codable, Hashable, Identifiable {
    var id: String
    var kind: String?
    var detail: String?
    var path: String?
    var pid: Int?
    var bytes: Int?
}

struct Doctor: Codable {
    var checks: [Check]?
    var leftovers: [Leftover]?
}

struct OnboardingStep: Codable, Hashable, Identifiable {
    var id: String
    var title: String?
    var state: String?
    var summary: String?
    var `do`: String?
    var checks: [Check]?
    var isDone: Bool { state == "done" }
}

struct ModelFit: Codable, Hashable, Identifiable {
    var id: String
    var label: String?
    var bytes: Int?
    var have_bytes: Int?
    var memory_bytes: Int?
    var builtin: Bool?
    var `default`: Bool?
    var prefer: Int?
    var installed: Bool?
    var ready: Bool?
    var starts: Bool?
    var room_bytes: Int?
    var sandboxes: Int?
    var comfortable: Bool?
    var download_bytes: Int?
    var disk_short_bytes: Int?
    var why: String?

    /// Whether it fits, in a sentence, with memory written the Mac's way.
    var words: String {
        if starts == false { return "Needs \(Fmt.mem(memory_bytes)) of memory, more than models may use on this Mac." }
        var s = "Leaves about \(Fmt.mem(room_bytes)) for sandboxes: room for \(sandboxes ?? 0) at their most"
        if ready == true {
            s += "; it is running."
        } else if installed == true {
            s += "; its files are here."
        } else if (disk_short_bytes ?? 0) > 0 {
            s += "; \(Fmt.bytes(disk_short_bytes)) of disk is missing for its download."
        } else {
            s += "; \(Fmt.bytes(download_bytes ?? bytes)) to download."
        }
        return s
    }

    /// The reason without its "id: " prefix.
    var whyText: String {
        guard let w = why else { return "" }
        let prefix = id + ": "
        return w.hasPrefix(prefix) ? String(w.dropFirst(prefix.count)) : w
    }
}

struct Advice: Codable, Hashable {
    var memory_bytes: Int?
    var share_bytes: Int?
    var disk_free_bytes: Int?
    var pick: String?
    var reason: String?
    var have: Bool?
    var fits: [ModelFit]?
}

struct Onboarding: Codable {
    var steps: [OnboardingStep]?
    var advice: Advice?
    var ready: Bool?

    func step(_ id: String) -> OnboardingStep? { steps?.first { $0.id == id } }
}

struct HostSettings: Codable, Hashable {
    var naming: String?
    /// The [host_agents] setting, and what it means on this Mac now.
    var host_agents: Bool?
    var host_agents_status: HostAgents?
}

struct Signin: Codable {
    var url: String?
    var expires_in: Int?
    var web: String?
    var sandbox: String?
}

struct ChosenFolder: Codable { var path: String? }
