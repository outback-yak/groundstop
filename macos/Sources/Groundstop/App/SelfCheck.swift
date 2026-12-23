import AppKit
import Foundation

/// Checks of a build that run from a terminal and print what they find:
///
///   Groundstop --probe                 read the daemon as the app does, changing nothing
///   Groundstop --exercise              take every action, against a daemon on the fake driver only
///   Groundstop --transcribe file.wav   run the speech model on a recording
///   Groundstop --days                  the sidebar's headings and what the clean-up lists, for fixed dates
///   Groundstop --ledger                which model wrote how many tokens, as the Overview shows it
///   Groundstop --install-cli-to <dir>  install the bundled groundstop command under <dir>, as the guide does under ~/.local
///   Groundstop --install-speech        download the speech model
///
/// (macos/README.md.)
enum SelfCheck {
    static func runIfAsked() -> Bool {
        let args = CommandLine.arguments
        if args.contains("--probe") {
            run { await probe() }
            return true
        }
        if let i = args.firstIndex(of: "--transcribe"), args.count > i + 1 {
            run { await transcribe(args[i + 1]) }
            return true
        }
        if let i = args.firstIndex(of: "--install-cli-to"), args.count > i + 1 {
            do {
                let path = try CLI.installFromBundle(prefix: args[i + 1])
                print("installed", path)
            } catch {
                print("FAILED:", error.words)
                exit(1)
            }
            return true
        }
        if args.contains("--versions") {
            for (a, b, want) in [("v0.1.0-rc2", "v0.1.0-rc1", true), ("v0.1.0-rc1", "v0.1.0-rc2", false), ("v0.1.0", "v0.1.0-rc9", true),
                                 ("v0.1.0-rc10", "v0.1.0-rc9", true), ("v0.2.0-rc1", "v0.1.9", true), ("v0.1.0-rc2", "0.1.0-dev+5946303b9d38", false),
                                 ("v0.1.0-rc2", "v0.1.0-rc2", false), ("v0.1.0-rc2", "v0.1.0", false)] {
                let got = ReleaseVersion.newer(a, than: b)
                print(got == want ? "ok    " : "FAILED", a, "newer than", b, "=", got)
            }
            return true
        }
        if args.contains("--days") {
            // The sidebar's headings, on a Monday, in a zone ahead of the daemon's UTC.
            var cal = Calendar(identifier: .gregorian)
            cal.timeZone = TimeZone(identifier: "Australia/Sydney")!
            let now = Fmt.date("2026-12-20T22:00:00Z")!  // Monday 21 December, 09:00
            for (used, machine, want) in [
                ("2026-12-20T21:59:00.000Z", "off", SandboxDays.today), ("2026-12-20T13:00:00.000Z", "off", .today),
                ("2026-12-20T12:59:59.000Z", "off", .yesterday), ("2026-12-19T13:00:00.000Z", "off", .yesterday),
                ("2026-12-19T12:59:59.000Z", "off", .week), ("2026-12-13T13:00:00.000Z", "off", .week),
                ("2026-12-13T12:59:59.000Z", "off", .older), ("2026-12-13T12:59:59.000Z", "running", .today),
                ("2026-12-21T09:00:00.000Z", "off", .today), ("not a date", "off", .older),
            ] {
                let sb = Sandbox(id: "x", name: "x", state: machine == "running" ? "idle" : "stopped", machine: machine, created: "2026-01-01T00:00:00.000Z", last_used: used)
                let got = SandboxDays.of(sb, now: now, calendar: cal)
                print(got == want ? "ok    " : "FAILED", used, machine, "is", got.title)
            }
            // What the clean-up lists: ended ones only, by the same days; and an
            // older daemon, which gives no last use, counts from the start.
            func sb(_ id: String, _ machine: String, _ used: String?) -> Sandbox {
                Sandbox(id: id, name: id, state: "stopped", machine: machine, created: "2026-12-13T12:00:00.000Z", last_used: used)
            }
            let list = [
                sb("today", "off", "2026-12-20T21:00:00.000Z"), sb("yesterday", "off", "2026-12-19T14:00:00.000Z"),
                sb("week", "off", "2026-12-13T13:00:00.000Z"), sb("older", "off", "2026-12-13T12:59:00.000Z"),
                sb("month", "off", "2026-11-01T00:00:00.000Z"), sb("runs", "running", "2026-11-01T00:00:00.000Z"), sb("unknown", "off", nil),
            ]
            for (days, want) in [(0, "month unknown older week yesterday today"), (1, "month unknown older week yesterday"), (7, "month unknown older"), (30, "month")] {
                let got = CleanupView.unused(list, days: days, now: now, calendar: cal).map(\.id).joined(separator: " ")
                print(got == want ? "ok    " : "FAILED", "unused for", days, "days:", got)
            }
            let order = SandboxDays.latestFirst(list).map(\.id).joined(separator: " ")
            print(order == "runs today yesterday week older unknown month" ? "ok    " : "FAILED", "order:", order)
            return true
        }
        if args.contains("--ledger") {
            run {
                let client = DaemonClient(socketPath: Paths.socket)
                let ledger = TokenLedger()
                let started = Date()
                guard let list = try? await client.sandboxes() else { return print("no daemon") }
                await ledger.refresh(sandboxes: list, client: client)
                print(String(format: "looked at %d sandboxes in %.2f s", list.count, Date().timeIntervalSince(started)))
                let providers = (try? await client.providers()) ?? []
                for row in ledger.rows(sandboxes: list, providers: providers) {
                    print(" ", row.title.padding(toLength: 52, withPad: " ", startingAt: 0), Fmt.compact(row.output).padding(toLength: 8, withPad: " ", startingAt: 0), row.sandboxes, "sandboxes")
                }
            }
            return true
        }
        if args.contains("--exercise") {
            run { await exercise() }
            return true
        }
        if args.contains("--install-speech") {
            run { await installSpeech() }
            return true
        }
        return false
    }

    private static func run(_ work: @escaping @MainActor () async -> Void) {
        Task { @MainActor in
            await work()
            exit(0)
        }
        dispatchMain()
    }

    @MainActor
    private static func probe() async {
        let client = DaemonClient(socketPath: Paths.socket)
        print("socket", Paths.socket)
        do {
            let v = try await client.version()
            print("daemon", v.daemon ?? "?", "driver", v.driver ?? "?", "isolation", v.isolation ?? "?")
            let list = try await client.sandboxes()
            print("sandboxes", list.count, "running", list.filter(\.isRunning).count)
            let o = try await client.overview()
            print("providers", (o.providers ?? []).map { "\($0.name)=\($0.state ?? "?")" }.joined(separator: " "))
            let m = try await client.models()
            print("models", (m.models ?? []).map(\.id).joined(separator: " "), "runtimes", (m.runtimes ?? []).map(\.name).joined(separator: " "))
            let ob = try await client.onboarding()
            print("onboarding ready", ob.ready ?? false, "pick", ob.advice?.pick ?? "", "steps", (ob.steps ?? []).map { "\($0.id)=\($0.state ?? "")" }.joined(separator: " "))
            let d = try await client.doctor()
            print("doctor checks", d.checks?.count ?? 0, "failing", (d.checks ?? []).filter { $0.ok != true }.count, "leftovers", d.leftovers?.count ?? 0)
            print("settings naming", (try await client.hostSettings()).naming ?? "?")

            // The memory picture.
            var targets: [MemoryReader.Target] = []
            for p in o.providers ?? [] where (p.pid ?? 0) > 0 {
                targets.append(.init(id: p.name, kind: .model, name: p.name, detail: "", pid: Int32(p.pid!), planned: p.memory_bytes.map(UInt64.init)))
            }
            for sb in list where (sb.supervisor_pid ?? 0) > 0 {
                targets.append(.init(id: sb.id, kind: .sandbox, name: sb.name, detail: "", pid: Int32(sb.supervisor_pid!)))
            }
            let snap = await MemoryReader().snapshot(targets: targets, includeSelf: true, speechLoaded: false)
            print("memory total", Fmt.bytes(Double(snap.system.total)), "free", Fmt.bytes(Double(snap.system.free)),
                  "used", Fmt.bytes(Double(snap.system.used)), "cached", Fmt.bytes(Double(snap.system.cached)),
                  "swap", Fmt.bytes(Double(snap.system.swapUsed)), "pressure", snap.system.pressureWords)
            for e in snap.entries {
                print("  ", e.kind.rawValue.padding(toLength: 10, withPad: " ", startingAt: 0),
                      Fmt.bytes(Double(e.held)).padding(toLength: 9, withPad: " ", startingAt: 0), e.name, "(\(e.pids.count) processes)")
            }
            print("  other", Fmt.bytes(Double(snap.other)))

            // One conversation, read from its event log.
            if let sb = list.max(by: { ($0.last_seq ?? 0) < ($1.last_seq ?? 0) }) {
                var builder = TimelineBuilder()
                var count = 0
                let started = Date()
                let stream = client.events(sb.id, after: 0)
                let target = sb.last_seq ?? 0
                for try await message in stream {
                    guard let data = message.data.data(using: .utf8), let e = try? JSONDecoder().decode(LogEvent.self, from: data) else {
                        print("  undecodable event:", message.data.prefix(120))
                        continue
                    }
                    builder.ingest(e)
                    count += 1
                    if e.seq >= target { break }
                }
                var kinds: [String: Int] = [:]
                var steps = 0
                for item in builder.items {
                    switch item.body {
                    case .user: kinds["user", default: 0] += 1
                    case .agent: kinds["agent", default: 0] += 1
                    case .turn: kinds["turn", default: 0] += 1
                    case .rule: kinds["rule", default: 0] += 1
                    case .steps(let s):
                        kinds["groups", default: 0] += 1
                        steps += s.count
                    }
                }
                print("events of \(sb.name): \(count) read in \(String(format: "%.2f", Date().timeIntervalSince(started))) s →", kinds.sorted { $0.key < $1.key }.map { "\($0.key) \($0.value)" }.joined(separator: ", "), "steps", steps, "model calls", builder.modelCalls)
                if case .steps(let s)? = builder.items.last(where: { if case .steps = $0.body { return true } else { return false } })?.body {
                    for step in s.suffix(4) { print("   ", step.verb, "|", step.object.prefix(70), "|", step.meta) }
                }
                let cs = try await client.changes(sb.id)
                print("changes n", cs.n ?? 0, "files", cs.files?.count ?? 0)
                let net = try await client.network(sb.id)
                print("network", net.mode ?? "?", "hosts", net.hosts?.count ?? 0)
                let reqs = try await client.requests(sb.id, outcome: nil, host: nil, model: false, before: nil, limit: 3)
                print("requests", reqs.requests?.count ?? 0, "next", reqs.next_before.map(String.init) ?? "-")
            }
        } catch {
            print("FAILED:", error.words)
            exit(1)
        }
    }

    /// Every action the app can take, against a daemon that runs the fake
    /// driver: nothing here is ever sent to a daemon that runs real sandboxes.
    @MainActor
    private static func exercise() async {
        let client = DaemonClient(socketPath: Paths.socket)
        var failures = 0
        func step(_ name: String, _ work: () async throws -> String) async {
            do {
                print("ok  ", name.padding(toLength: 28, withPad: " ", startingAt: 0), try await work())
            } catch {
                failures += 1
                print("FAIL", name.padding(toLength: 28, withPad: " ", startingAt: 0), error.words, "[\(error.daemonCode)]")
            }
        }
        func wait(_ id: String, until: (Sandbox) -> Bool) async throws -> Sandbox {
            for _ in 0..<80 {
                let sb = try await client.sandbox(id)
                if until(sb) { return sb }
                try await Task.sleep(for: .milliseconds(150))
            }
            throw CLI.Failure.failed("timed out waiting on the sandbox")
        }
        do {
            let v = try await client.version()
            guard v.driver == "fake" else {
                print("This daemon's driver is \(v.driver ?? "?"), not fake: nothing was done. Point GROUNDSTOP_STATE_DIR at a throwaway daemon.")
                exit(2)
            }
        } catch {
            print("FAILED:", error.words)
            exit(1)
        }
        var id = ""
        await step("create") {
            var new = DaemonClient.NewSandbox()
            new.task = "hello from the app"
            new.thinking = "high"
            new.approvalMode = "ask"
            new.network = ["mode": "gated", "registries": true]
            let sb = try await client.createSandbox(new)
            id = sb.id
            return "\(sb.id) \(sb.name) state=\(sb.state) mode=\(sb.mode)"
        }
        guard !id.isEmpty else { exit(1) }
        await step("first turn") {
            let sb = try await wait(id) { $0.state == "idle" && ($0.usage?.turns ?? 0) >= 1 }
            return "thinking=\(sb.thinking ?? "") approvals=\(sb.approval_mode ?? "") context=\(Fmt.percent(sb.usage?.contextFraction))"
        }
        // The live stream, read while a slow answer is written.
        let live = Task { () -> String in
            var deltas = 0
            var kinds = Set<String>()
            for try await m in client.live(id) {
                kinds.insert(m.event)
                if m.event == "text" { deltas += 1 }
                if deltas >= 4 { break }
            }
            return "\(deltas) text deltas; events \(kinds.sorted().joined(separator: ","))"
        }
        try? await Task.sleep(for: .milliseconds(300))
        await step("send (slow answer)") {
            _ = try await client.send(id, text: "slow one two three four five six seven")
            return "sent"
        }
        await step("live stream") { try await live.value }
        await step("turn ends") {
            let sb = try await wait(id) { $0.state == "idle" && ($0.usage?.turns ?? 0) >= 2 }
            return "turns=\(sb.usage?.turns ?? 0)"
        }
        await step("send with an image") {
            // A one-pixel PNG.
            let png = Data(base64Encoded: "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")!
            var list: [DaemonClient.Attachment] = []
            if let problem = ImageIntake.add(png, name: "dot.png", to: &list) { throw CLI.Failure.failed(problem) }
            _ = try await client.send(id, text: "look at this", images: list)
            _ = try await wait(id) { $0.state == "idle" && ($0.usage?.turns ?? 0) >= 3 }
            return "sent \(list[0].mime)"
        }
        await step("ask, then approve") {
            _ = try await client.send(id, text: "ask to delete everything")
            let sb = try await wait(id) { !$0.asks.isEmpty }
            let ask = sb.asks[0]
            let after = try await client.answer(id, approval: ask.id, approve: true)
            return "asked \"\(ask.prompt ?? "")\" id=\(ask.id); \(after.asks.count) left"
        }
        await step("ask, then deny") {
            _ = try await wait(id) { $0.state == "idle" }
            _ = try await client.send(id, text: "ask again")
            let sb = try await wait(id) { !$0.asks.isEmpty }
            _ = try await client.answer(id, approval: sb.asks[0].id, approve: false)
            return "denied"
        }
        await step("thinking level") { (try await client.setThinking(id, level: "xhigh")).thinking ?? "" }
        await step("approval mode") { (try await client.setApprovalMode(id, mode: "auto")).approval_mode ?? "" }
        await step("auto compaction") { String(describing: (try await client.setAutoCompaction(id, enabled: false)).auto_compaction) }
        await step("compact") {
            _ = try await wait(id) { $0.state == "idle" }
            _ = try await client.compact(id, keep: "the plan")
            return "asked"
        }
        await step("rename") { (try await client.rename(id, to: "Renamed by the app")).name }
        await step("network: allow hosts") {
            let sb = try await client.setNetwork(id, allow: ["example.com", "*.example.org"])
            return "\(sb.mode) allow=\(sb.network?.allow ?? []) registries=\(sb.network?.registries ?? false)"
        }
        await step("network: open") { (try await client.setNetwork(id, mode: "open")).mode }
        await step("network: sealed") { (try await client.setNetwork(id, mode: "sealed", registries: false)).mode }
        await step("network info") {
            let n = try await client.network(id)
            return "mode=\(n.mode ?? "") registry hosts=\(n.registry_hosts?.count ?? 0)"
        }
        await step("requests") { "\((try await client.requests(id, outcome: "deny", host: nil, model: true, before: nil)).requests?.count ?? 0) listed" }
        await step("collect") {
            do {
                let c = try await client.collect(id)
                return "change set \(c.n ?? 0), \(c.files?.count ?? 0) files"
            } catch let e as DaemonError where e.code == "not_implemented" {
                return "skipped: the fake driver has no workspace to copy out"
            }
        }
        await step("event log") {
            var b = TimelineBuilder()
            let target = try await client.sandbox(id).last_seq ?? 0
            for try await m in client.events(id, after: 0) {
                if let d = m.data.data(using: .utf8), let e = try? JSONDecoder().decode(LogEvent.self, from: d) {
                    b.ingest(e)
                    if e.seq >= target { break }
                }
            }
            var users = 0, agents = 0, turns = 0, steps = 0
            for item in b.items {
                switch item.body {
                case .user: users += 1
                case .agent: agents += 1
                case .turn: turns += 1
                case .steps(let s): steps += s.count
                case .rule: break
                }
            }
            return "\(target) events → \(users) from you, \(agents) answers, \(turns) turns, \(steps) steps"
        }
        await step("stop") { (try await client.stop(id)).state }
        await step("message while off") {
            do {
                _ = try await client.send(id, text: "anyone there?")
                throw CLI.Failure.failed("the daemon took a message for a stopped sandbox")
            } catch let e as DaemonError {
                return "refused as it should be: \(e.code)"
            }
        }
        await step("remove while running") {
            _ = try await client.start(id)
            do {
                try await client.remove(id)
                throw CLI.Failure.failed("the daemon removed a running sandbox")
            } catch let e as DaemonError {
                return "refused as it should be: \(e.code)"
            }
        }
        await step("last used") {
            let sb = try await client.sandbox(id)
            guard let used = sb.last_used, used > (sb.created ?? "") else { throw CLI.Failure.failed("last_used is \(sb.last_used ?? "missing")") }
            _ = try await client.rename(id, to: "renamed-by-the-app")
            let after = try await client.sandbox(id)
            guard after.last_used == used else { throw CLI.Failure.failed("a rename changed last_used") }
            return "\(used); a rename leaves it"
        }
        await step("clean up several") {
            var made: [Sandbox] = []
            for n in 1...3 {
                var new = DaemonClient.NewSandbox()
                new.task = "clean up \(n)"
                made.append(try await client.createSandbox(new))
            }
            for sb in made { _ = try await wait(sb.id) { $0.state == "idle" && ($0.usage?.turns ?? 0) >= 1 } }
            // The third still runs: the daemon refuses it and it stays.
            for sb in made.prefix(2) { _ = try await client.stop(sb.id) }
            let app = AppModel()
            await app.removeSandboxes(made) { _ in }
            let left = Set(try await client.sandboxes().map(\.id))
            guard !left.contains(made[0].id), !left.contains(made[1].id), left.contains(made[2].id) else {
                throw CLI.Failure.failed("left: \(left)")
            }
            _ = try await client.stop(made[2].id)
            try await client.remove(made[2].id)
            return "removed 2 ended; kept the one that runs: " + app.toasts.map(\.text).joined(separator: " | ")
        }
        await step("stop and remove") {
            _ = try await client.stop(id)
            try await client.remove(id)
            return "gone"
        }
        await step("acceptance required") {
            // A folder whose sandbox file asks for an open network.
            let dir = NSTemporaryDirectory() + "groundstop-exercise-\(UUID().uuidString.prefix(8))"
            try FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
            try "spec = 1\n[network]\nmode = \"open\"\n".write(toFile: dir + "/groundstop.toml", atomically: true, encoding: .utf8)
            defer { try? FileManager.default.removeItem(atPath: dir) }
            var new = DaemonClient.NewSandbox()
            new.path = dir
            do {
                let sb = try await client.createSandbox(new)
                _ = try? await client.stop(sb.id)
                try? await client.remove(sb.id)
                throw CLI.Failure.failed("started without asking")
            } catch let e as DaemonError where e.code == "acceptance_required" {
                let fields = (e.acceptance?.fields ?? []).map { "\($0.field ?? "")=\($0.value?.display ?? "")" }.joined(separator: ", ")
                new.accept = e.acceptance?.hash
                let sb = try await client.createSandbox(new)
                _ = try await client.stop(sb.id)
                try await client.remove(sb.id)
                return "asked for [\(fields)]; accepted, started as \(sb.mode), removed"
            }
        }
        await step("host settings") {
            let before = try await client.hostSettings().naming ?? "task"
            let changed = try await client.setHostSettings(naming: before == "folder" ? "task" : "folder").naming ?? ""
            _ = try await client.setHostSettings(naming: before)
            return "\(before) → \(changed) → \(before)"
        }
        await step("agent on this computer") {
            // Only where the user turned them on already: the exercise never
            // does. It starts the agent on this Mac, in a folder of its own.
            guard let status = try await client.hostSettings().host_agents_status else { return "skipped: the daemon is older than them" }
            guard status.isReady else {
                return status.isAllowed ? "skipped: allowed, not ready: \(status.problem ?? "")" : "skipped: off (turn them on to check them)"
            }
            let dir = NSTemporaryDirectory() + "groundstop-exercise-host-\(UUID().uuidString.prefix(8))"
            try FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
            defer { try? FileManager.default.removeItem(atPath: dir) }
            var new = DaemonClient.NewSandbox()
            new.path = dir
            new.driver = "host"
            new.network = ["mode": "open"] // the client must leave it out: the daemon refuses one
            func asked(_ work: () async throws -> Sandbox) async throws -> HostConfirmation {
                do {
                    let sb = try await work()
                    _ = try? await client.stop(sb.id)
                    throw CLI.Failure.failed("started without the user's confirmation")
                } catch let e as DaemonError where e.code == "host_confirmation_required" {
                    guard let h = e.host, !(h.token ?? "").isEmpty else { throw CLI.Failure.failed("asked, but sent nothing to confirm") }
                    return h
                }
            }
            let first = try await asked { try await client.createSandbox(new) }
            new.confirmHost = "not-the-token"
            _ = try await asked { try await client.createSandbox(new) }
            new.confirmHost = first.token
            let made = try await client.createSandbox(new)
            defer { Task { _ = try? await client.stop(made.id); try? await client.remove(made.id) } }
            guard made.onHost, made.mode == "unrestricted" else { throw CLI.Failure.failed("made as driver=\(made.driver ?? "") mode=\(made.mode)") }
            _ = try await wait(made.id) { $0.machine != "starting" && $0.state != "starting" }
            _ = try await client.stop(made.id)
            let again = try await asked { try await client.start(made.id) }
            guard again.sandbox == made.id else { throw CLI.Failure.failed("the start's confirmation names \(again.sandbox ?? "no sandbox")") }
            let started = try await client.start(made.id, confirmHost: again.token)
            let seal: String
            do {
                _ = try await client.setNetwork(made.id, mode: "sealed")
                throw CLI.Failure.failed("the daemon changed the seal of an agent on this computer")
            } catch let e as DaemonError {
                seal = "refused (\(e.code))"
            }
            _ = try await client.stop(made.id)
            try await client.remove(made.id)
            return "asked for \(Paths.tilde(first.folder ?? "")); a wrong token asked again; made \(made.id) \(made.mode), started again after asking: \(started.state); seal change \(seal); removed"
        }
        await step("doctor, onboarding, models") {
            let d = try await client.doctor()
            let o = try await client.onboarding()
            let m = try await client.models()
            return "\(d.checks?.count ?? 0) checks; ready=\(o.ready ?? false), pick=\(o.advice?.pick ?? "none"); \(m.models?.count ?? 0) models"
        }
        print(failures == 0 ? "\nEvery step passed." : "\n\(failures) steps failed.")
        exit(failures == 0 ? 0 : 1)
    }

    @MainActor
    private static func installSpeech() async {
        let d = Dictation()
        print("speech folder", Paths.speechDir, "installed", d.installed)
        if !d.installed {
            let watch = Task { @MainActor in
                while !Task.isCancelled {
                    try? await Task.sleep(for: .seconds(2))
                    print(String(format: "  %3.0f%%", d.downloadFraction * 100), d.downloadNote)
                }
            }
            await d.install()
            watch.cancel()
        }
        print("installed", d.installed, d.error ?? "", Dictation.modelDirectory()?.path ?? "")
        let size = DiskUsage.size(of: Paths.speechDir)
        print("on disk", Fmt.bytes(Double(size.bytes)), "in", size.files, "files")
    }

    @MainActor
    private static func transcribe(_ path: String) async {
        let d = Dictation()
        guard d.installed else {
            print("The speech model is not downloaded. Run: Groundstop --install-speech")
            exit(1)
        }
        do {
            let before = ProcessInfoReader.usage(getpid())?.footprint ?? 0
            var started = Date()
            try await d.load()
            print(String(format: "loaded in %.2f s", Date().timeIntervalSince(started)))
            for round in 1...3 {
                started = Date()
                let text = try await d.transcribe(file: URL(fileURLWithPath: path))
                print("round \(round):", d.lastTiming, String(format: "(%.2f s in all)", Date().timeIntervalSince(started)))
                if round == 1 { print("text:", text) }
            }
            let after = ProcessInfoReader.usage(getpid())?.footprint ?? 0
            print("memory: \(Fmt.bytes(Double(before))) before the model, \(Fmt.bytes(Double(after))) with it loaded")
        } catch {
            print("FAILED:", error.localizedDescription)
            exit(1)
        }
    }
}
