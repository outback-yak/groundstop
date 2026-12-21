import Foundation

/// A failed request, as the daemon words it: {"error": {"code", "message"}}.
struct DaemonError: Error, LocalizedError {
    var status: Int
    var code: String
    var message: String
    var acceptance: Acceptance?
    /// With host_confirmation_required: what the user confirms, and the token.
    var host: HostConfirmation?

    var errorDescription: String? {
        message.isEmpty ? "The daemon answered \(status)." : message.prefix(1).uppercased() + message.dropFirst()
    }

    static func from(status: Int, body: Data) -> DaemonError {
        if let parsed = try? JSONDecoder().decode(APIErrorBody.self, from: body), let e = parsed.error {
            return DaemonError(status: status, code: e.code ?? "", message: e.message ?? "", acceptance: e.acceptance, host: e.host)
        }
        let text = String(decoding: body.prefix(300), as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
        return DaemonError(status: status, code: "http_\(status)", message: text)
    }
}

extension Error {
    /// The daemon's error code, or empty for any other failure.
    var daemonCode: String { (self as? DaemonError)?.code ?? "" }

    /// Whether the daemon could not be reached at all.
    var isOffline: Bool {
        if let f = self as? UnixHTTP.Failure, case .notRunning = f { return true }
        return false
    }

    var words: String { (self as? LocalizedError)?.errorDescription ?? localizedDescription }
}

/// The daemon's API, route by route (docs/API.md).
struct DaemonClient: Sendable {
    let http: UnixHTTP

    init(socketPath: String) { http = UnixHTTP(socketPath: socketPath) }

    // MARK: Plumbing

    private func call(_ method: String, _ path: String, json: [String: Any]? = nil, timeout: TimeInterval = 30) async throws -> Data {
        var body: Data?
        if let json { body = try JSONSerialization.data(withJSONObject: json) }
        let response = try await http.send(method: method, path: path, body: body, timeout: timeout)
        guard (200..<300).contains(response.status) else {
            throw DaemonError.from(status: response.status, body: response.body)
        }
        return response.body
    }

    private func get<T: Decodable>(_ path: String, as type: T.Type = T.self) async throws -> T {
        try decode(try await call("GET", path))
    }

    private func post<T: Decodable>(_ path: String, _ json: [String: Any]? = nil, timeout: TimeInterval = 30, as type: T.Type = T.self) async throws -> T {
        try decode(try await call("POST", path, json: json, timeout: timeout))
    }

    private func decode<T: Decodable>(_ data: Data) throws -> T {
        do {
            return try JSONDecoder().decode(T.self, from: data)
        } catch {
            throw UnixHTTP.Failure.malformed
        }
    }

    private func sb(_ id: String, _ rest: String = "") -> String { "/v1/sandboxes/\(id)\(rest)" }

    private func query(_ items: [String: String?]) -> String {
        var c = URLComponents()
        c.queryItems = items.compactMap { k, v in v.map { URLQueryItem(name: k, value: $0) } }.sorted { $0.name < $1.name }
        guard let q = c.percentEncodedQuery, !q.isEmpty else { return "" }
        return "?" + q.replacingOccurrences(of: "+", with: "%2B")
    }

    // MARK: Host

    func version() async throws -> Version { try await get("/v1/version") }
    func overview() async throws -> Overview { try await get("/v1/overview") }
    func onboarding() async throws -> Onboarding { try await get("/v1/onboarding") }
    func doctor() async throws -> Doctor { try await get("/v1/doctor") }
    func removeLeftover(_ id: String) async throws { _ = try await call("DELETE", "/v1/leftovers/\(id)") }
    func hostSettings() async throws -> HostSettings { try await get("/v1/host/settings") }

    func setHostSettings(naming: String) async throws -> HostSettings {
        try await putHostSettings(["naming": naming])
    }

    /// Agents on this computer, on or off. Only the user's own choice, after
    /// the warning, ever sends true.
    func setHostSettings(hostAgents: Bool) async throws -> HostSettings {
        try await putHostSettings(["host_agents": hostAgents])
    }

    /// A PUT changes only the settings it names; the rest stay as they are.
    private func putHostSettings(_ body: [String: Any]) async throws -> HostSettings {
        try decode(try await call("PUT", "/v1/host/settings", json: body))
    }

    func webSignin(sandbox: String? = nil) async throws -> Signin {
        try await post("/v1/web/signin", sandbox.map { ["sandbox": $0] } ?? [:])
    }

    // MARK: Sandboxes

    func sandboxes() async throws -> [Sandbox] { try await get("/v1/sandboxes", as: SandboxList.self).sandboxes }
    func sandbox(_ id: String) async throws -> Sandbox { try await get(sb(id)) }

    struct NewSandbox {
        var path: String?
        var task: String?
        var until: String?
        var thinking: String?
        var approvalMode: String?
        var network: [String: Any]?
        var accept: String?
        var allowTags = false
        /// A local model provider by name; nil for the daemon's choice.
        var provider: String?
        /// "host" runs the agent on this computer, not in a sandbox; nil for
        /// the daemon's own driver.
        var driver: String?
        /// The token of a host_confirmation_required answer the user confirmed.
        var confirmHost: String?

        var onHost: Bool { driver == "host" }
    }

    func createSandbox(_ new: NewSandbox) async throws -> Sandbox {
        var body: [String: Any] = [:]
        if let p = new.path, !p.isEmpty { body["path"] = p } else { body["scratch"] = true }
        if let t = new.task, !t.isEmpty { body["task"] = t }
        if let u = new.until, !u.isEmpty { body["until"] = u }
        if let t = new.thinking, !t.isEmpty { body["thinking"] = t }
        if let a = new.approvalMode, !a.isEmpty { body["approval_mode"] = a }
        // An agent on this computer has no network policy: the daemon refuses one.
        if let n = new.network, !new.onHost { body["network"] = n }
        if let a = new.accept, !a.isEmpty { body["accept"] = a }
        if new.allowTags { body["allow_tags"] = true }
        if let p = new.provider, !p.isEmpty { body["provider"] = p }
        if let d = new.driver, !d.isEmpty { body["driver"] = d }
        if let c = new.confirmHost, !c.isEmpty { body["confirm_host"] = c }
        return try await post("/v1/sandboxes", body, timeout: 120)
    }

    func stop(_ id: String) async throws -> Sandbox { try await post(sb(id, "/stop"), timeout: 120) }

    /// Starts a stopped sandbox. One whose agent runs on this computer needs the
    /// token of the confirmation the user gave for this start.
    func start(_ id: String, confirmHost: String? = nil) async throws -> Sandbox {
        guard let c = confirmHost, !c.isEmpty else { return try await post(sb(id, "/start"), timeout: 120) }
        return try await post(sb(id, "/start"), ["confirm_host": c], timeout: 120)
    }
    func remove(_ id: String) async throws { _ = try await call("DELETE", sb(id), timeout: 120) }
    func rename(_ id: String, to name: String) async throws -> Sandbox { try await post(sb(id, "/name"), ["name": name]) }

    // MARK: The agent channel

    struct Attachment: Identifiable, Hashable {
        let id = UUID()
        var mime: String
        var data: Data
        var name: String
    }

    func send(_ id: String, text: String, images: [Attachment] = []) async throws -> Sandbox {
        var body: [String: Any] = ["text": text]
        if !images.isEmpty {
            body["images"] = images.map { ["mime": $0.mime, "data": $0.data.base64EncodedString()] }
        }
        return try await post(sb(id, "/messages"), body, timeout: 60)
    }

    func abort(_ id: String) async throws -> Sandbox { try await post(sb(id, "/abort")) }
    func setThinking(_ id: String, level: String) async throws -> Sandbox { try await post(sb(id, "/thinking"), ["level": level]) }
    func setApprovalMode(_ id: String, mode: String) async throws -> Sandbox { try await post(sb(id, "/approval-mode"), ["mode": mode]) }

    func answer(_ id: String, approval: String, approve: Bool) async throws -> Sandbox {
        try await post(sb(id, "/approvals/\(approval)"), ["approve": approve])
    }

    func compact(_ id: String, keep: String) async throws -> Sandbox {
        try await post(sb(id, "/compact"), keep.isEmpty ? [:] : ["keep": keep])
    }

    func setAutoCompaction(_ id: String, enabled: Bool) async throws -> Sandbox {
        try await post(sb(id, "/auto-compaction"), ["enabled": enabled])
    }

    /// The event log after `after`. With `follow` it stays open for what comes;
    /// without, it ends at the log's end.
    func events(_ id: String, after: Int, follow: Bool = true) -> AsyncThrowingStream<UnixHTTP.ServerEvent, Error> {
        // The daemon follows unless told not to, so "false" is said outright.
        http.events(path: sb(id, "/events?after=\(after)&follow=\(follow ? "true" : "false")"))
    }

    func live(_ id: String) -> AsyncThrowingStream<UnixHTTP.ServerEvent, Error> {
        http.events(path: sb(id, "/live"))
    }

    // MARK: The network

    func network(_ id: String) async throws -> NetworkInfo { try await get(sb(id, "/network")) }

    func setNetwork(_ id: String, mode: String? = nil, allow: [String]? = nil, registries: Bool? = nil) async throws -> Sandbox {
        var body: [String: Any] = [:]
        if let mode { body["mode"] = mode }
        if let allow { body["allow"] = allow }
        if let registries { body["registries"] = registries }
        return try await post(sb(id, "/network"), body)
    }

    func requests(_ id: String, outcome: String?, host: String?, model: Bool, before: Int?, limit: Int = 50) async throws -> NetRequests {
        try await get(sb(id, "/requests") + query([
            "outcome": outcome, "host": host, "model": model ? "true" : nil,
            "before": before.map(String.init), "limit": String(limit),
        ]))
    }

    // MARK: The workspace

    func changes(_ id: String) async throws -> ChangeSet { try await get(sb(id, "/changes")) }
    func collect(_ id: String) async throws -> ChangeSet { try await post(sb(id, "/collect"), timeout: 300) }

    func diff(_ id: String, n: Int, path: String) async throws -> FileDiff {
        try await get(sb(id, "/changes/\(n)/diff") + query(["path": path]))
    }

    func file(_ id: String, n: Int, path: String, side: String) async throws -> Data {
        try await call("GET", sb(id, "/changes/\(n)/file") + query(["path": path, "side": side]))
    }

    func apply(_ id: String, n: Int, release: [String], only: [String]?) async throws -> ApplyResult {
        var body: [String: Any] = [:]
        if !release.isEmpty { body["release"] = release }
        if let only { body["only"] = only }
        return try await post(sb(id, "/changes/\(n)/apply"), body, timeout: 300)
    }

    func discard(_ id: String, n: Int) async throws { _ = try await call("POST", sb(id, "/changes/\(n)/discard")) }

    // MARK: Providers and models

    func providers() async throws -> [Provider] { try await get("/v1/providers", as: ProviderList.self).providers }
    func provider(_ name: String) async throws -> Provider { try await get("/v1/providers/\(name)") }
    func models() async throws -> ModelList { try await get("/v1/models") }

    func startProvider(_ name: String, switching: Bool = false) async throws -> Provider {
        try await post("/v1/providers/\(name)/start" + (switching ? "?switch=true" : ""), timeout: 600)
    }

    func stopProvider(_ name: String) async throws -> Provider { try await post("/v1/providers/\(name)/stop", timeout: 120) }

    func providerLog(_ name: String, after: Int? = nil) async throws -> ProviderLog {
        try await get("/v1/providers/\(name)/log" + query(["after": after.map(String.init), "max": after == nil ? "131072" : nil]))
    }

    /// Starts, or resumes, a model's download. The token goes to that one
    /// download; the daemon keeps it nowhere.
    func pull(model id: String, hfToken: String?) async throws -> Provider {
        try await post("/v1/models/\(id)/pull", tokenBody(hfToken), timeout: 120)
    }

    func download(provider name: String, hfToken: String?) async throws -> Provider {
        try await post("/v1/providers/\(name)/download", tokenBody(hfToken), timeout: 120)
    }

    func cancelDownload(provider name: String) async throws -> Provider {
        try await post("/v1/providers/\(name)/download/cancel")
    }

    func removeModel(_ id: String, files: Bool) async throws -> RemovedModel {
        try decode(try await call("DELETE", "/v1/models/\(id)" + (files ? "?files=true" : ""), timeout: 120))
    }

    private func tokenBody(_ token: String?) -> [String: Any] {
        guard let token, !token.isEmpty else { return [:] }
        return ["hf_token": token]
    }
}
