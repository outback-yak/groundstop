import Foundation
import Observation

/// One open sandbox: its conversation as it arrives, what the agent is writing
/// now, and what the side panels show. The event log is the truth; the live
/// stream only fills the time until the log has the finished piece.
@MainActor
@Observable
final class SandboxSession {
    let id: String
    @ObservationIgnored private let client: DaemonClient

    private(set) var items: [TimelineItem] = []
    private(set) var live = LiveState()
    private(set) var agentState = ""
    private(set) var workingSince: Date?
    private(set) var modelCalls = 0
    /// The log before this event is not loaded; 0 when all of it is.
    private(set) var earliestSeq = 0
    private(set) var loadingEarlier = false
    var hasEarlier: Bool { earliestSeq > 0 }
    /// False until the log's past has been read: nothing counts as new before.
    private(set) var settled = false
    private(set) var connected = false
    private(set) var missing = false

    var detail: Sandbox?
    var changes: ChangeSet?
    var network: NetworkInfo?

    // The composer, kept with the session so that a draft survives a switch.
    var draft: String { didSet { scheduleDraftSave() } }
    var attachments: [DaemonClient.Attachment] = []
    var sending = false

    @ObservationIgnored private var builder = TimelineBuilder()
    @ObservationIgnored private var pending: [LogEvent] = []
    @ObservationIgnored private var flushTask: Task<Void, Never>?
    @ObservationIgnored private var eventsTask: Task<Void, Never>?
    @ObservationIgnored private var liveTask: Task<Void, Never>?
    @ObservationIgnored private var livePublish: Task<Void, Never>?
    @ObservationIgnored private var liveBuffer = LiveState()
    @ObservationIgnored private var draftTask: Task<Void, Never>?
    @ObservationIgnored private var changesKey = ""
    @ObservationIgnored private var networkKey = ""
    @ObservationIgnored private var lastNetworkLoad = Date.distantPast
    /// Called when the log says the sandbox itself changed, to read it again.
    @ObservationIgnored var onStateChange: (() -> Void)?

    init(id: String, client: DaemonClient) {
        self.id = id
        self.client = client
        self.draft = Prefs.shared.draft(id)
    }

    // MARK: Streams

    func open() {
        guard eventsTask == nil else { return }
        eventsTask = Task { [weak self] in
            await self?.loadLatest()
            await self?.follow()
        }
    }

    func close() {
        eventsTask?.cancel()
        eventsTask = nil
        liveTask?.cancel()
        liveTask = nil
        connected = false
        live = LiveState()
        liveBuffer = LiveState()
        Prefs.shared.setDraft(id, draft)
    }

    /// Events after `after`, up to and including `through`, read in one go.
    private func read(after: Int, through: Int) async throws -> [LogEvent] {
        var out: [LogEvent] = []
        guard through > after else { return out }
        let decoder = JSONDecoder()
        for try await message in client.events(id, after: after, follow: false) {
            guard let data = message.data.data(using: .utf8), let event = try? decoder.decode(LogEvent.self, from: data) else { continue }
            if event.seq > through { break }
            out.append(event)
            if event.seq == through { break }
        }
        return out
    }

    /// A conversation opens at its latest messages: the end of the log is read
    /// first, built in one piece and shown once, so nothing grows or moves under
    /// the reader. What came before is read when asked for (loadEarlier).
    private func loadLatest() async {
        guard !settled else { return }
        do {
            var last = detail?.last_seq ?? 0
            if last == 0 {
                let sb = try await client.sandbox(id)
                last = sb.last_seq ?? 0
                take(sb)
            }
            var after = max(0, last - Self.latestWindow)
            for event in try await read(after: after, through: last) { builder.ingest(event) }
            // A log that is mostly network requests holds few messages in its last
            // stretch: reach further back, a few times, until there is something to read.
            var span = Self.latestWindow * 4
            for _ in 0..<3 where builder.messageCount < 8 && after > 0 {
                let from = max(0, after - span)
                builder.prepend(try await read(after: from, through: after))
                after = from
                span *= 2
            }
            earliestSeq = after
        } catch {
            if error.daemonCode == "not_found" { missing = true }
        }
        publish()
        settled = true
        syncLive()
    }

    /// The stretch of the log before what is shown, put in front of it.
    func loadEarlier() async {
        guard earliestSeq > 0, !loadingEarlier else { return }
        loadingEarlier = true
        defer { loadingEarlier = false }
        let from = max(0, earliestSeq - Self.latestWindow * 4)
        guard let older = try? await read(after: from, through: earliestSeq) else { return }
        builder.prepend(older)
        earliestSeq = from
        publish()
    }

    private static let latestWindow = 2500

    private func follow() async {
        while !Task.isCancelled, !missing {
            do {
                let stream = client.events(id, after: builder.lastSeq)
                connected = true
                for try await message in stream {
                    guard let data = message.data.data(using: .utf8),
                          let event = try? JSONDecoder().decode(LogEvent.self, from: data) else { continue }
                    pending.append(event)
                    if pending.count >= 400 { flush() } else { scheduleFlush() }
                }
            } catch {
                if error.daemonCode == "not_found" {
                    missing = true
                    connected = false
                    return
                }
            }
            flush()
            connected = false
            if Task.isCancelled { return }
            try? await Task.sleep(for: .seconds(3))
        }
    }

    private func scheduleFlush() {
        guard flushTask == nil else { return }
        flushTask = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(40))
            self?.flush()
        }
    }

    private func flush() {
        flushTask?.cancel()
        flushTask = nil
        guard !pending.isEmpty else { return }
        for event in pending {
            builder.ingest(event)
            switch event.type {
            case "agent.message":
                liveBuffer.text = ""
            case "agent.thinking":
                liveBuffer.thinking = ""
                liveBuffer.thinkingTokens = 0
                liveBuffer.thinkingSince = nil
            default:
                break
            }
        }
        pending.removeAll(keepingCapacity: true)
        publish()
        live = liveBuffer
        if builder.changesTouched {
            builder.changesTouched = false
            if settled { Task { await self.loadChanges(force: true) } }
        }
        if builder.stateTouched {
            builder.stateTouched = false
            if settled { onStateChange?() }
        }
    }

    /// Shows what the builder holds.
    private func publish() {
        if builder.droppedEarlier {
            // The oldest items were let go to keep the conversation light: they
            // are earlier activity now, there to be read again.
            builder.droppedEarlier = false
            earliestSeq = max(earliestSeq, (builder.items.first?.id ?? 1) - 1)
        }
        items = builder.items
        agentState = builder.agentState
        workingSince = builder.workingSince
        modelCalls = builder.modelCalls
    }

    // MARK: The live stream

    /// Follows what the agent writes, while the sandbox runs and the log's past
    /// has been read.
    func syncLive() {
        let wanted = settled && eventsTask != nil && (detail?.isRunning ?? false)
        if wanted, liveTask == nil {
            liveTask = Task { [weak self] in await self?.runLive() }
        } else if !wanted, liveTask != nil {
            liveTask?.cancel()
            liveTask = nil
            liveBuffer = LiveState()
            live = LiveState()
        }
    }

    private func runLive() async {
        var failures = 0
        while !Task.isCancelled {
            do {
                for try await message in client.live(id) {
                    failures = 0
                    guard let data = JSONValue.parse(message.data) else { continue }
                    apply(live: message.event, data)
                }
            } catch {
                let code = error.daemonCode
                if code == "not_found" || code == "not_implemented" || code == "method_not_allowed" { return }
                failures += 1
            }
            if Task.isCancelled { return }
            try? await Task.sleep(for: .seconds(failures > 2 ? 15 : 3))
        }
    }

    private func apply(live event: String, _ d: JSONValue) {
        var now = false
        switch event {
        case "snapshot":
            liveBuffer.text = d["text"]?.string ?? ""
            liveBuffer.thinking = d["thinking"]?.string ?? ""
            liveBuffer.thinkingTokens = d["thinking_tokens"]?.int ?? 0
            liveBuffer.activity = d["activity"]?.string ?? ""
            liveBuffer.usage = usage(d["usage"])
            liveBuffer.thinkingSince = liveBuffer.thinking.isEmpty ? nil : (liveBuffer.thinkingSince ?? Date())
            now = true
        case "text":
            liveBuffer.text += d["delta"]?.string ?? ""
        case "thinking":
            if liveBuffer.thinkingSince == nil { liveBuffer.thinkingSince = Date() }
            liveBuffer.thinking += d["delta"]?.string ?? ""
            if liveBuffer.thinking.count > 80_000 { liveBuffer.thinking = String(liveBuffer.thinking.suffix(60_000)) }
            if let t = d["tokens"]?.int, t > 0 { liveBuffer.thinkingTokens = t }
        case "activity":
            liveBuffer.activity = d["text"]?.string ?? ""
        case "usage":
            liveBuffer.usage = usage(d)
        case "reset":
            liveBuffer.text = ""
            liveBuffer.thinking = ""
            liveBuffer.thinkingTokens = 0
            liveBuffer.thinkingSince = nil
            now = true
        default:
            return
        }
        if now {
            livePublish?.cancel()
            livePublish = nil
            live = liveBuffer
        } else if livePublish == nil {
            livePublish = Task { [weak self] in
                try? await Task.sleep(for: .milliseconds(120))
                guard let self, !Task.isCancelled else { return }
                self.livePublish = nil
                self.live = self.liveBuffer
            }
        }
    }

    private func usage(_ value: JSONValue?) -> Usage? {
        guard let value, value != .null, let data = try? JSONEncoder().encode(value) else { return nil }
        return try? JSONDecoder().decode(Usage.self, from: data)
    }

    /// The usage to show: the live one while the agent writes, else the last
    /// the sandbox reported.
    var usageNow: Usage? {
        if let u = live.usage, (u.context_tokens ?? 0) > 0 || (u.output_tokens ?? 0) > 0 { return u }
        return detail?.usage
    }

    // MARK: What the side panels show

    /// Takes the sandbox as the poll last saw it, and reads again what changed.
    func take(_ sandbox: Sandbox) {
        let hadSpec = detail?.spec
        detail = sandbox
        if detail?.spec == nil { detail?.spec = hadSpec }
        syncLive()
        let c = sandbox.changes
        let key = "\(c?.n ?? 0)/\(c?.pending ?? sandbox.pending)/\(c?.held ?? 0)/\(c?.conflicts ?? 0)/\(c?.collected ?? "")/\(sandbox.machine ?? "")"
        if key != changesKey {
            changesKey = key
            Task { await loadChanges(force: true) }
        }
        let n = sandbox.network
        let netKey = "\(n?.mode ?? "")/\(n?.allow?.joined(separator: ",") ?? "")/\(n?.registries ?? false)/\(n?.reached ?? 0)/\(n?.blocked ?? 0)"
        if netKey != networkKey, Date().timeIntervalSince(lastNetworkLoad) > 1.5 {
            networkKey = netKey
            Task { await loadNetwork() }
        }
    }

    func loadDetail() async {
        do {
            let s = try await client.sandbox(id)
            take(s)
        } catch {
            if error.daemonCode == "not_found" { missing = true }
        }
    }

    func loadChanges(force: Bool = false) async {
        guard force || changes == nil else { return }
        if let c = try? await client.changes(id) { changes = c }
    }

    func loadNetwork() async {
        lastNetworkLoad = Date()
        if let n = try? await client.network(id) { network = n }
    }

    // MARK: Drafts

    private func scheduleDraftSave() {
        draftTask?.cancel()
        draftTask = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(400))
            guard let self, !Task.isCancelled else { return }
            Prefs.shared.setDraft(self.id, self.draft)
        }
    }
}
