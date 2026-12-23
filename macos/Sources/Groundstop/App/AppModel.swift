import AppKit
import Foundation
import Observation

/// Where the window is.
enum Route: Hashable {
    case overview
    case newSandbox
    case sandbox(String)
    case models
    case resources
    case storage
    case guide
}

struct Toast: Identifiable, Equatable {
    let id = UUID()
    var text: String
    var isError = false
}

struct ConfirmRequest: Identifiable {
    let id = UUID()
    var title: String
    var message: String
    var button: String
    var destructive = false
    var answer: (Bool) -> Void
}

/// One reading of what the model server and the computer are doing, for the
/// small charts.
struct Sample {
    var at: Date
    var writing: Double?
    var reading: Double?
    var tokensOut: Double
    var modelCalls: Double
    var blocked: Double
    var reached: Double = 0
    var memoryUsed: Double
}

/// Everything the app knows of the daemon, kept current by polling, and every
/// action a screen can take. The daemon is the only source of truth: nothing
/// here is remembered between polls but what the daemon said.
@MainActor
@Observable
final class AppModel {
    static let shared = AppModel()

    private(set) var client: DaemonClient

    var route: Route = .overview
    /// Models: what is on this Mac, or the catalog to discover more.
    var modelsTab: ModelsTab = .installed
    /// The catalog entry whose details are open.
    var catalogDetail: String?
    var showGuide = false
    /// The step the guide opens at, when something asks for one.
    var guideStart: Int?
    /// A sandbox whose changes should be opened for review when it is shown.
    var reviewRequest: String?
    /// A seal the start screen should take up when it is shown ("host" only
    /// where agents on this computer are allowed and can run).
    var sealRequest: String?
    /// Raised to have the Settings window opened by a view that can.
    var settingsRequest = 0
    var showShortcuts = false
    var showPalette = false
    /// What is typed in the sidebar's filter.
    var filter = ""
    /// Removing several ended sandboxes at once.
    var showCleanup = false
    /// The sandbox being given another name.
    var renameRequest: Sandbox?

    // What the daemon said.
    private(set) var online = false
    private(set) var loadedOnce = false
    private(set) var offlineReason = ""
    private(set) var version: Version?
    /// The release of the groundstop command this app carries, once read.
    var bundledCommandVersion: String?
    private(set) var sandboxes: [Sandbox] = []
    private(set) var overview: Overview?
    private(set) var modelList: ModelList?
    private(set) var onboarding: Onboarding?
    private(set) var doctor: Doctor?
    var hostSettings: HostSettings?

    // What this app measured.
    private(set) var memory = MemorySnapshot()
    private(set) var disk: DiskUsage.Report?
    private(set) var measuringDisk = false
    private(set) var samples: [Sample] = []
    private(set) var unread: Set<String> = []

    var toasts: [Toast] = []
    var confirmRequest: ConfirmRequest?
    /// Names of things an action is running on, to show them busy.
    private(set) var busy: Set<String> = []

    let dictation = Dictation()
    let ledger = TokenLedger()

    @ObservationIgnored private var sessions: [String: SandboxSession] = [:]
    @ObservationIgnored private var sessionOrder: [String] = []
    @ObservationIgnored private var pollTask: Task<Void, Never>?
    @ObservationIgnored private var tick = 0
    @ObservationIgnored private var seenSeq: [String: Int] = [:]
    @ObservationIgnored private var previous: [String: Sandbox] = [:]
    @ObservationIgnored private var lastMetrics: (name: String, pid: Int?, at: Date, m: ProviderMetrics)?
    @ObservationIgnored private var lastDoctor = Date.distantPast
    @ObservationIgnored private let memoryReader = MemoryReader()
    @ObservationIgnored private var appActive = true
    @ObservationIgnored private var awakeToken: NSObjectProtocol?
    @ObservationIgnored private var ledgerCount = -1
    /// Screens that want the memory picture kept fresh.
    @ObservationIgnored var memoryWatchers = 0

    init() {
        client = DaemonClient(socketPath: Paths.socket)
    }

    // MARK: - Starting and polling

    func start() {
        guard pollTask == nil else { return }
        Task { bundledCommandVersion = await CLI.bundledVersion() }
        Notifier.shared.setUp()
        Notifier.shared.onOpen = { [weak self] id in self?.route = .sandbox(id) }
        NotificationCenter.default.addObserver(forName: NSApplication.didBecomeActiveNotification, object: nil, queue: .main) { [weak self] _ in
            Task { @MainActor in
                self?.appActive = true
                await self?.refresh()
            }
        }
        NotificationCenter.default.addObserver(forName: NSApplication.didResignActiveNotification, object: nil, queue: .main) { [weak self] _ in
            Task { @MainActor in self?.appActive = false }
        }
        pollTask = Task { [weak self] in
            while !Task.isCancelled {
                await self?.refresh()
                let active = self?.appActive ?? true
                try? await Task.sleep(for: .seconds(active ? 2 : 8))
            }
        }
    }

    /// Points the app at another state directory, or at the same one again
    /// after the daemon was installed.
    func reconnect() {
        client = DaemonClient(socketPath: Paths.socket)
        for s in sessions.values { s.close() }
        sessions.removeAll()
        sessionOrder.removeAll()
        loadedOnce = false
        Task { await refresh() }
    }

    func refresh() async {
        tick += 1
        do {
            let list = try await client.sandboxes()
            take(list)
            online = true
            offlineReason = ""
        } catch {
            online = false
            offlineReason = error.words
            if !loadedOnce, !Prefs.shared.welcomed, !Snapshot.wanted { showGuide = true }
            loadedOnce = true
            if tick % 3 == 1 { await readMemory() }
            return
        }
        let wantsOverview: Bool = {
            switch route {
            case .overview, .models, .resources, .guide: return true
            default: return tick % 3 == 0 || overview == nil
            }
        }()
        let downloading = (overview?.providers ?? []).contains { $0.download?.isRunning == true }
        if wantsOverview || downloading || showGuide {
            if let o = try? await client.overview() {
                overview = o
                sample(o)
            }
        }
        if version == nil || tick % 15 == 0 { version = try? await client.version() }
        let onModels = route == .models || route == .storage || showGuide
        if modelList == nil || (onModels && tick % 2 == 0) || downloading || tick % 20 == 0 {
            if let m = try? await client.models() { modelList = m }
        }
        if onboarding == nil || showGuide || route == .guide || (onboarding?.ready == false && tick % 3 == 0) || tick % 30 == 0 {
            if let o = try? await client.onboarding() { onboarding = o }
        }
        if hostSettings == nil { hostSettings = try? await client.hostSettings() }
        if doctor == nil || ((route == .overview || route == .storage) && Date().timeIntervalSince(lastDoctor) > 60) {
            await loadDoctor()
        }
        if case .sandbox(let id) = route, let s = sessions[id], s.detail?.spec == nil, !s.missing {
            await s.loadDetail()
        }
        if memoryWatchers > 0 || tick % 5 == 0 { await readMemory() }
        // Which model each sandbox started with: looked up apart from any screen,
        // so that leaving a page does not cut it short.
        if tick % 10 == 1 || sandboxes.count != ledgerCount {
            ledgerCount = sandboxes.count
            let list = sandboxes, c = client
            Task { await ledger.refresh(sandboxes: list, client: c) }
        }
        if !loadedOnce {
            loadedOnce = true
            // A computer that was never set up starts at the guide. One that has
            // sandboxes, or a model's files, has been: a model that happens to be
            // stopped is no reason to bring the guide up.
            if !Prefs.shared.welcomed {
                let partsMissing = onboarding.map { $0.step("daemon")?.isDone != true || $0.step("parts")?.isDone != true } ?? false
                let hasModel = (onboarding?.advice?.fits ?? []).contains { $0.installed == true || $0.ready == true }
                    || providers.contains { $0.isUp || $0.state == "remote" }
                if !sandboxes.isEmpty && !partsMissing {
                    Prefs.shared.welcomed = true
                } else if partsMissing || !hasModel, !Snapshot.wanted {
                    showGuide = true
                }
            }
        }
    }

    func loadDoctor() async {
        lastDoctor = Date()
        if let d = try? await client.doctor() { doctor = d }
    }

    private func take(_ list: [Sandbox]) {
        let viewing: String? = {
            if case .sandbox(let id) = route, appActive { return id }
            return nil
        }()
        for sb in list {
            if let old = previous[sb.id] {
                let asksGrew = sb.asks.count > old.asks.count
                if sb.id != viewing {
                    let prefs = Prefs.shared
                    if asksGrew || (sb.state == "waiting" && old.state != "waiting") {
                        let prompt = sb.asks.last?.prompt ?? ""
                        if prefs.notifyAsk {
                            Notifier.shared.post(sandbox: sb, body: prompt.isEmpty ? "is waiting for you" : "asks: " + String(prompt.prefix(140)))
                        }
                    } else if old.state == "working" && sb.state == "idle" {
                        if prefs.notifyFinish { Notifier.shared.post(sandbox: sb, body: "finished its turn", silent: true) }
                    } else if sb.state == "failed" && old.state != "failed" {
                        if prefs.notifyFail { Notifier.shared.post(sandbox: sb, body: "failed" + (sb.error.map { ": " + $0 } ?? "")) }
                    }
                }
            }
            let seq = sb.last_seq ?? 0
            if sb.id == viewing {
                seenSeq[sb.id] = seq
                unread.remove(sb.id)
            } else if let seen = seenSeq[sb.id] {
                if seq > seen { unread.insert(sb.id) }
            } else {
                seenSeq[sb.id] = seq
            }
            sessions[sb.id]?.take(sb)
        }
        previous = Dictionary(uniqueKeysWithValues: list.map { ($0.id, $0) })
        let ids = Set(list.map(\.id))
        unread = unread.intersection(ids)
        if sandboxes != list { sandboxes = list }
        Notifier.shared.setBadge(list.filter(\.needsYou).count)
        keepAwake(list.contains { $0.isRunning && ($0.state == "working" || $0.state == "starting") })
    }

    /// The speed between two readings of the model server's counters.
    private func sample(_ o: Overview) {
        let providers = o.providers ?? []
        var writing: Double?
        var reading: Double?
        if let p = providers.first(where: { $0.isUp && $0.metrics != nil }), let m = p.metrics {
            if let last = lastMetrics, last.name == p.name, last.pid == p.pid {
                let dt = (m.generation_seconds ?? 0) - (last.m.generation_seconds ?? 0)
                let dn = (m.tokens_generated ?? 0) - (last.m.tokens_generated ?? 0)
                if dt > 0.05, dn > 0 { writing = dn / dt }
                let pt = (m.prompt_seconds ?? 0) - (last.m.prompt_seconds ?? 0)
                let pn = (m.tokens_prompt ?? 0) - (last.m.tokens_prompt ?? 0)
                if pt > 0.05, pn > 0 { reading = pn / pt }
            }
            lastMetrics = (p.name, p.pid, Date(), m)
        } else {
            lastMetrics = nil
        }
        let t = o.totals
        let used: Double = {
            guard let total = o.host?.memory_bytes, let avail = o.host?.memory_available_bytes, total > 0 else { return 0 }
            return 1 - Double(avail) / Double(total)
        }()
        samples.append(Sample(
            at: Date(), writing: writing, reading: reading, tokensOut: Double(t?.output_tokens ?? 0),
            modelCalls: Double(t?.model_calls ?? 0), blocked: Double(t?.requests_blocked ?? 0),
            reached: Double(t?.requests_reached ?? 0), memoryUsed: used))
        if samples.count > 900 { samples.removeFirst(samples.count - 900) }
    }

    /// The model server's speed now: the latest measured stretch within a
    /// minute, else its own average since it started.
    func speed(of p: Provider?) -> (writing: Double?, reading: Double?, recent: Bool) {
        let cutoff = Date().addingTimeInterval(-60)
        let recent = samples.last { $0.at > cutoff && $0.writing != nil }
        let recentRead = samples.last { $0.at > cutoff && $0.reading != nil }
        if recent != nil || recentRead != nil {
            return (recent?.writing ?? p?.metrics?.tokens_per_second, recentRead?.reading ?? p?.metrics?.prompt_tokens_per_second, true)
        }
        return (p?.metrics?.tokens_per_second, p?.metrics?.prompt_tokens_per_second, false)
    }

    /// Holds the Mac awake while an agent works, if the user wants that: a long
    /// run should not end because the lid stayed open and the Mac dozed off.
    private func keepAwake(_ working: Bool) {
        let wanted = working && Prefs.shared.keepAwake
        if wanted, awakeToken == nil {
            awakeToken = ProcessInfo.processInfo.beginActivity(
                options: [.idleSystemSleepDisabled, .suddenTerminationDisabled], reason: "An agent is working in a Groundstop sandbox")
        } else if !wanted, let token = awakeToken {
            ProcessInfo.processInfo.endActivity(token)
            awakeToken = nil
        }
    }

    var isKeepingAwake: Bool { awakeToken != nil }

    // MARK: - Lookups

    func sandbox(_ id: String) -> Sandbox? { sandboxes.first { $0.id == id } }

    var providers: [Provider] { overview?.providers ?? modelList?.models?.map(\.provider) ?? [] }

    /// The provider the dock and the overview show: one that runs, else one that
    /// starts, downloads, or is installed.
    var mainProvider: Provider? {
        let p = providers
        return p.first { $0.isUp && $0.isDefault } ?? p.first { $0.isUp } ?? p.first { $0.state == "starting" }
            ?? p.first { $0.download?.isRunning == true } ?? p.first { $0.isDefault }
            ?? p.first { $0.installed == true } ?? p.first
    }

    /// Whether a sandbox works in a folder Groundstop made for it.
    func isScratch(_ sb: Sandbox) -> Bool { sb.project?.hasPrefix(stateDir + "/scratch/") ?? true }

    /// The Mac's memory in one set of figures, for every place that shows it.
    /// "In use" is all but what a program could have now: files the system keeps
    /// in memory and gives up when asked are not in use, as the daemon counts too.
    var memoryUse: (total: Double, used: Double, reclaimable: Double, free: Double, other: Double) {
        let sys = memory.system
        let total = Double(sys.total), free = Double(sys.free)
        let available = overview?.host?.memory_available_bytes.map(Double.init) ?? Double(sys.free + sys.cached)
        // A model's mapped weights can be both a file the system may drop and
        // memory the model holds: they are the model's here.
        let reclaimable = min(max(0, available - free), Double(memory.other))
        return (total, max(0, total - available), reclaimable, free, Double(memory.other) - reclaimable)
    }

    /// The disk's free space and size, as the daemon counts them: it is what a
    /// download is held against.
    var diskSpace: (free: Double, total: Double) {
        let host = overview?.host
        return (Double(host?.disk_free_bytes ?? Int(disk?.diskFree ?? 0)), Double(host?.disk_total_bytes ?? Int(disk?.diskTotal ?? 0)))
    }

    var needsYou: [Sandbox] { sandboxes.filter(\.needsYou) }
    var canStartSandboxes: Bool { !(version?.driver ?? "x").isEmpty }
    /// Agents on this computer: the setting and whether this Mac can run one.
    /// Nil from a daemon older than them, which offers nothing of it.
    var hostAgents: HostAgents? { version?.host_agents ?? hostSettings?.host_agents_status }
    var stateDir: String { overview?.daemon?.state_dir ?? Paths.stateDir }

    func session(for id: String) -> SandboxSession {
        if let s = sessions[id] {
            sessionOrder.removeAll { $0 == id }
            sessionOrder.append(id)
            return s
        }
        let s = SandboxSession(id: id, client: client)
        s.onStateChange = { [weak self] in Task { await self?.refresh() } }
        if let sb = sandbox(id) { s.take(sb) }
        sessions[id] = s
        sessionOrder.append(id)
        // Keep a few conversations in memory; the rest are read again when opened.
        while sessionOrder.count > 4 {
            let old = sessionOrder.removeFirst()
            sessions[old]?.close()
            sessions[old] = nil
        }
        return s
    }

    func markSeen(_ id: String) {
        if let sb = sandbox(id) { seenSeq[id] = sb.last_seq ?? 0 }
        unread.remove(id)
    }

    // MARK: - Feedback

    func toast(_ text: String, error: Bool = false) {
        if toasts.contains(where: { $0.text == text }) { return }
        let t = Toast(text: text, isError: error)
        toasts.append(t)
        if toasts.count > 4 { toasts.removeFirst() }
        Task {
            try? await Task.sleep(for: .seconds(error ? 7 : 3.5))
            toasts.removeAll { $0.id == t.id }
        }
    }

    func fail(_ error: Error, _ prefix: String = "") {
        toast(prefix.isEmpty ? error.words : prefix + ": " + error.words, error: true)
    }

    func confirm(_ title: String, _ message: String, button: String, destructive: Bool = false) async -> Bool {
        await withCheckedContinuation { cont in
            confirmRequest = ConfirmRequest(title: title, message: message, button: button, destructive: destructive) {
                cont.resume(returning: $0)
            }
        }
    }

    /// Runs an action, shows what it is running on as busy, and says what failed.
    @discardableResult
    func act(_ key: String = "", _ work: () async throws -> Void) async -> Bool {
        if !key.isEmpty { busy.insert(key) }
        defer { if !key.isEmpty { busy.remove(key) } }
        do {
            try await work()
            return true
        } catch {
            fail(error)
            return false
        }
    }

    func isBusy(_ key: String) -> Bool { busy.contains(key) }

    // MARK: - Sandboxes

    func stopSandbox(_ sb: Sandbox) async {
        if sb.state == "working" {
            guard await confirm(
                "Stop \(sb.name)?",
                sb.onHost
                    ? "The agent is in the middle of a turn. What it changed is already in its folder, and the conversation stays here."
                    : "The agent is in the middle of a turn. Its changes are collected as it stops, and the conversation stays here.",
                button: sb.onHost ? "Stop the agent" : "Stop the sandbox") else { return }
        }
        await act("sb-" + sb.id) { _ = try await client.stop(sb.id) }
        await refresh()
    }

    /// Starts a stopped sandbox. One whose agent runs on this computer asks the
    /// user first, naming the folder, at every start: the daemon answers the
    /// first try with what to confirm, and the confirmed token goes with the
    /// second try only.
    func startSandbox(_ sb: Sandbox) async {
        var asked: HostConfirmation?
        let ok = await act("sb-" + sb.id) {
            do {
                _ = try await client.start(sb.id)
            } catch let e as DaemonError where e.code == "host_confirmation_required" && e.host != nil {
                asked = e.host
            }
        }
        if ok, let asked, await confirmHost(asked) {
            await act("sb-" + sb.id) { _ = try await client.start(sb.id, confirmHost: asked.token) }
        }
        await refresh()
    }

    /// The question asked before an agent runs on this computer, new or started
    /// again: the daemon's warning and the folder. Nothing of the answer is kept.
    func confirmHost(_ h: HostConfirmation) async -> Bool {
        let folder = (h.folder ?? "").isEmpty ? "a new, empty folder" : Paths.tilde(h.folder ?? "")
        let warning = (h.warning ?? "").isEmpty ? HostWords.warning : (h.warning ?? "")
        return await confirm(
            "Run this agent on this computer?",
            warning + "\n\nIt works in " + folder + ".",
            button: "Run on this computer", destructive: true)
    }

    func removeSandbox(_ sb: Sandbox) async {
        guard await confirm(
            "Remove \(sb.name)?",
            sb.onHost
                ? "Its conversation and event log are deleted for good. The folder it worked in is not touched: what the agent changed there stays."
                : "Its disk, its event log and any changes not applied to the project folder are deleted for good.",
            button: "Remove", destructive: true) else { return }
        let ok = await act("sb-" + sb.id) { try await client.remove(sb.id) }
        if ok {
            toast("Sandbox removed")
            forget(sb.id)
        }
        await refresh()
    }

    /// Removes ended sandboxes, already asked about, one after another. One that
    /// was started again meanwhile is left: the daemon refuses it.
    func removeSandboxes(_ list: [Sandbox], progress: (Int) -> Void) async {
        var removed = 0
        var problems: [String] = []
        for (i, sb) in list.enumerated() {
            progress(i)
            do {
                try await client.remove(sb.id)
                forget(sb.id)
                removed += 1
            } catch let e as DaemonError where e.status == 404 {
                forget(sb.id) // removed elsewhere meanwhile
            } catch {
                problems.append("\(sb.name): \(error.words)")
            }
        }
        progress(list.count)
        if removed > 0 { toast("Removed \(Fmt.plural(removed, "sandbox", "sandboxes")).") }
        if !problems.isEmpty {
            toast("\(Fmt.plural(problems.count, "sandbox", "sandboxes")) could not be removed. " + problems.prefix(2).joined(separator: " "), error: true)
        }
        await refresh()
        await measureDisk()
    }

    /// Drops what the app kept of a sandbox that is gone.
    private func forget(_ id: String) {
        Prefs.shared.setDraft(id, "")
        sessions[id]?.close()
        sessions[id] = nil
        sessionOrder.removeAll { $0 == id }
        if route == .sandbox(id) { route = .overview }
    }

    func answer(_ sb: Sandbox, _ approval: Approval, approve: Bool) async {
        do {
            _ = try await client.answer(sb.id, approval: approval.id, approve: approve)
        } catch {
            if (error as? DaemonError)?.status == 404 {
                toast("That question no longer waits.")
            } else {
                fail(error)
            }
        }
        await refresh()
    }

    func setThinking(_ sb: Sandbox, _ level: String) async {
        Prefs.shared.thinking = level
        await act { _ = try await client.setThinking(sb.id, level: level) }
        await refresh()
    }

    func setApprovals(_ sb: Sandbox, _ mode: String) async {
        if mode == "auto", !sb.asks.isEmpty {
            guard await confirm(
                "Answer yes to what waits?",
                "Switching to automatic approves the \(Fmt.plural(sb.asks.count, "question")) waiting now, and everything the agent asks from here on.",
                button: "Switch to automatic") else { return }
        }
        Prefs.shared.approvals = mode
        await act { _ = try await client.setApprovalMode(sb.id, mode: mode) }
        await refresh()
    }

    func abort(_ sb: Sandbox) async {
        if await act("", { _ = try await self.client.abort(sb.id) }) { toast("Stopped the turn.") }
        await refresh()
    }

    func collect(_ sb: Sandbox) async {
        if await act("collect-" + sb.id, { sessions[sb.id]?.changes = try await client.collect(sb.id) }) {
            toast("Collected the agent's changes.")
        }
        await refresh()
    }

    /// Changes what a sandbox can reach, asking first before it is opened wider.
    func setNetwork(_ sb: Sandbox, mode: String? = nil, allow: [String]? = nil, registries: Bool? = nil) async {
        // An agent on this computer has no seal to change; the daemon refuses.
        if sb.onHost {
            toast("This agent runs on this computer, not in a sandbox: there is no seal to change.", error: true)
            return
        }
        if mode == "open", sb.mode != "open" {
            guard await confirm(
                "Open the seal?",
                "The agent will reach any public host, so anything it reads can leave. Every request is logged, and this computer and private networks stay out of reach.",
                button: "Open the seal") else { return }
        }
        if registries == true, sb.network?.registries != true {
            guard await confirm(
                "Let the package registries through?", "For downloads only. " + Words.registryWarning,
                button: "Allow registries") else { return }
        }
        let ok = await act { _ = try await client.setNetwork(sb.id, mode: mode, allow: allow, registries: registries) }
        if ok {
            toast(sb.isRunning ? "Seal changed. The agent is told." : "Seal changed. It takes effect at the next start.")
            await sessions[sb.id]?.loadNetwork()
        }
        await refresh()
    }

    // MARK: - Models

    func startModel(_ p: Provider) async {
        await act("model-" + p.name) {
            do {
                _ = try await client.startProvider(p.name)
            } catch let e as DaemonError where e.code == "address_in_use" || e.code == "not_enough_memory" {
                let other = p.served_by ?? "another model"
                let title = e.code == "address_in_use" ? "Switch models?" : "Not enough memory beside what runs"
                let message = e.code == "address_in_use"
                    ? "The model server of \(other) runs at \(p.base_url ?? "its address"). Switching stops it and starts \(p.name) there. Agents that are working lose their model until it has loaded."
                    : (e.errorDescription ?? "") + "\n\nStarting it anyway stops the models that have run longest first. Agents that are working lose their model until this one has loaded."
                guard await confirm(title, message, button: e.code == "address_in_use" ? "Switch" : "Stop them and start") else { return }
                _ = try await client.startProvider(p.name, switching: true)
            }
        }
        await refresh()
    }

    func stopModel(_ p: Provider) async {
        let users = sandboxes.filter { $0.isRunning && $0.state == "working" }.count
        if users > 0 {
            guard await confirm(
                "Stop \(p.title)?",
                "\(Fmt.plural(users, "sandbox", "sandboxes")) \(users == 1 ? "is" : "are") working. An agent whose model stops fails its next call until a model runs again.",
                button: "Stop the model") else { return }
        }
        await act("model-" + p.name) { _ = try await client.stopProvider(p.name) }
        await refresh()
    }

    /// Downloads a model's files and its runtime. The Hugging Face token, if the
    /// user has one in use, goes with this one request.
    func download(_ model: Model) async {
        let token = HFTokenStore.shared.current()
        await act("download-" + model.id) {
            do {
                if model.recipe != nil {
                    _ = try await client.pull(model: model.id, hfToken: token)
                } else {
                    _ = try await client.download(provider: model.provider.name, hfToken: token)
                }
            } catch let e as DaemonError where e.code == "not_enough_space" {
                throw CLI.Failure.failed((e.errorDescription ?? "Not enough disk space.") + " Free some space in Storage and try again.")
            } catch let e as DaemonError where e.code == "not_downloadable" {
                throw CLI.Failure.failed("This provider has no download command in the host configuration.")
            }
        }
        await refresh()
    }

    func cancelDownload(_ p: Provider) async {
        await act("download-" + p.name) { _ = try await client.cancelDownload(provider: p.name) }
        await refresh()
    }

    func removeModel(_ model: Model, files: Bool) async {
        let size = Fmt.bytes(model.bytes)
        let title = files ? "Delete the files of \(model.title)?" : "Remove \(model.title)?"
        let message: String
        if model.isBuiltin {
            message = "Its files (\(size)) are deleted from this Mac, except those another model uses. The model stays in the list, and you can download it again."
        } else if files {
            message = "Its recipe and its files (\(size)) are deleted from this Mac, except files another model uses."
        } else {
            message = "Its recipe is removed. Its files stay on disk."
        }
        guard await confirm(title, message, button: files ? "Delete files" : "Remove", destructive: true) else { return }
        await act("model-" + model.id) {
            let r = try await client.removeModel(model.id, files: files)
            toast(r.freed_bytes.map { "Freed " + Fmt.bytes($0) + "." } ?? "Removed.")
        }
        await refresh()
        if disk != nil { await measureDisk() }
    }

    // MARK: - Memory and disk

    func readMemory() async {
        var targets: [MemoryReader.Target] = []
        for p in providers where (p.pid ?? 0) > 0 {
            targets.append(.init(
                id: "model-" + p.name, kind: .model, name: p.title, detail: p.name, pid: Int32(p.pid ?? 0),
                planned: p.memory_bytes.map(UInt64.init)))
        }
        for sb in sandboxes where (sb.supervisor_pid ?? 0) > 0 {
            targets.append(.init(
                id: "sb-" + sb.id, kind: .sandbox, name: sb.name, detail: sb.state, pid: Int32(sb.supervisor_pid ?? 0),
                planned: sessions[sb.id]?.detail?.spec?["resources"]?["memory"]?.string.flatMap(Self.parseSize) ?? 2_147_483_648))
        }
        memory = await memoryReader.snapshot(targets: targets, includeSelf: true, speechLoaded: dictation.loaded)
    }

    /// "2G", "512M": a sandbox file's size as bytes.
    static func parseSize(_ text: String) -> UInt64? {
        let t = text.trimmingCharacters(in: .whitespaces).uppercased()
        guard let unit = t.last else { return nil }
        let scale: Double
        switch unit {
        case "G": scale = 1_073_741_824
        case "M": scale = 1_048_576
        case "K": scale = 1024
        default: return UInt64(t)
        }
        guard let n = Double(t.dropLast()) else { return nil }
        return UInt64(n * scale)
    }

    func measureDisk() async {
        guard !measuringDisk else { return }
        measuringDisk = true
        defer { measuringDisk = false }
        if modelList == nil { modelList = try? await client.models() }
        let models = (modelList?.models ?? []).map { m in
            (id: m.id, title: m.title, files: m.provider.files ?? [])
        }
        let input = DiskUsage.Inputs(
            stateDir: stateDir, dataDir: Paths.dataDir, appSupport: Paths.appSupport,
            appBundle: Bundle.main.bundlePath.hasSuffix(".app") ? Bundle.main.bundlePath : "",
            sandboxNames: Dictionary(uniqueKeysWithValues: sandboxes.map { ($0.id, $0.name) }), models: models)
        disk = await Task.detached(priority: .utility) { DiskUsage.measure(input) }.value
    }

    func removeLeftover(_ l: Leftover) async {
        let kind = (l.kind ?? "leftover").replacingOccurrences(of: "_", with: " ")
        var message = "The \(kind)"
        if let p = l.path { message += " at \(Paths.tilde(p))" }
        if let b = l.bytes, b > 0 { message += " (\(Fmt.bytes(b)))" }
        message += " is deleted for good"
        if l.pid != nil { message += ", and the process still running on it is stopped" }
        message += ". This cannot be undone."
        guard await confirm("Remove this \(kind)?", message, button: "Remove", destructive: true) else { return }
        if await act("left-" + l.id, { try await client.removeLeftover(l.id) }) { toast("Removed.") }
        await loadDoctor()
    }

    // MARK: - The web app and the Finder

    func openWebApp(sandbox: String? = nil) async {
        await act {
            let s = try await client.webSignin(sandbox: sandbox)
            guard let text = s.url, let url = URL(string: text) else { throw CLI.Failure.failed("The web app gave no address.") }
            NSWorkspace.shared.open(url)
        }
    }

    /// Reads the host's settings again, and with them whether agents on this
    /// computer are allowed and can run: Settings and the start screen ask on
    /// opening rather than wait for the next reading of the version.
    func loadHostSettings() async {
        guard let s = try? await client.hostSettings() else { return }
        hostSettings = s
        if let status = s.host_agents_status { version?.host_agents = status }
    }

    /// Turns agents on this computer on or off. The caller has shown the
    /// daemon's warning before it turns them on.
    func setHostAgents(_ on: Bool) async {
        await act("host-agents") {
            let s = try await client.setHostSettings(hostAgents: on)
            hostSettings = s
            if let status = s.host_agents_status { version?.host_agents = status }
            toast(on
                ? "Agents on this computer are allowed. Each still asks you, naming its folder, every time it starts."
                : "Agents on this computer are off. New sandboxes no longer offer it.")
        }
    }

    func setNaming(_ mode: String) async {
        await act {
            hostSettings = try await client.setHostSettings(naming: mode)
            switch mode {
            case "model": toast("New sandboxes are named by their model.")
            case "task": toast("New sandboxes are named after their first words.")
            default: toast("New sandboxes keep their folder's name.")
            }
        }
    }
}
