import Foundation

// What a sandbox's event log looks like on screen (docs/API.md, "Events").
// Messages, the ends of turns and the machine's own states are items of the
// conversation; everything the agent did between them is a step of a group.

struct NetLine: Hashable {
    var method: String
    var url: String
    var allowed: Bool
    var reason: String
}

struct Step: Identifiable, Hashable {
    enum Kind: Hashable { case thinking, tool, approval, network, note }

    var id: Int
    var kind: Kind = .note
    var icon: String = "circle"
    var tone: Tone = .neutral
    /// The host's words for what happened.
    var verb: String
    /// The guest's words: a command, a path, a prompt. Shown as its claim.
    var object: String = ""
    var meta: String = ""
    var time: String?
    var running = false
    /// What opens under the step: a label, then text of the guest's.
    var details: [Detail] = []
    var toolName: String?
    var approvalID: String?
    var changeSet: Int?
    var requests: [NetLine] = []
    var reached = 0
    var blocked = 0
    var hosts: [String] = []

    struct Detail: Hashable {
        var label: String
        var text: String
    }

    var canOpen: Bool { !details.isEmpty || !requests.isEmpty }
}

struct TurnSummary: Hashable {
    var ms: Double
    var aborted: Bool
    var input: Int?
    var output: Int?
    var reasoning: Int?
    var cached: Int?
    var writing: Double?
    var thinking: Double?
    var reading: Double?
    var context: Double?
}

struct TimelineItem: Identifiable, Hashable {
    enum Body: Hashable {
        case user(text: String, images: Int)
        case agent(text: String, truncated: Bool)
        case steps([Step])
        case turn(TurnSummary)
        case rule(text: String, tone: Tone)
    }

    var id: Int
    var time: String?
    var body: Body
}

/// What the agent is writing right now, from GET live. Not part of the log.
struct LiveState: Equatable {
    var text = ""
    var thinking = ""
    var thinkingTokens = 0
    var activity = ""
    var usage: Usage?
    var thinkingSince: Date?
}

/// Turns a tool call into words: what it is doing, what it did, how it failed.
enum ToolWords {
    struct Described {
        var icon: String
        var running: String
        var done: String
        var failed: String
        var object: String
    }

    private static let managers = ["apk", "apt", "apt-get", "pip", "pip3", "uv", "npm", "pnpm", "yarn", "cargo", "go", "gem", "bundle", "poetry", "conda", "brew"]
    private static let installWords: Set<String> = ["add", "install", "i", "get"]

    static func strip(_ path: String) -> String {
        path.hasPrefix("/workspace/") ? String(path.dropFirst("/workspace/".count)) : path
    }

    /// One argument of a tool's input. The input is the guest's JSON, which may
    /// have been cut short; a field is then read from the raw text.
    static func field(_ name: String, in input: String, parsed: JSONValue?) -> String? {
        if let v = parsed?[name] { return v.display }
        guard let r = input.range(of: "\"\(name)\"") else { return nil }
        var rest = input[r.upperBound...].drop { $0 == ":" || $0 == " " }
        guard rest.first == "\"" else { return nil }
        rest = rest.dropFirst()
        var out = ""
        var escaped = false
        for ch in rest {
            if escaped {
                out.append(ch == "n" ? "\n" : ch == "t" ? "\t" : ch)
                escaped = false
            } else if ch == "\\" {
                escaped = true
            } else if ch == "\"" {
                break
            } else {
                out.append(ch)
            }
        }
        return out
    }

    static func describe(name: String, input: String) -> Described {
        let parsed = JSONValue.parse(input)
        func arg(_ names: String...) -> String {
            for n in names { if let v = field(n, in: input, parsed: parsed), !v.isEmpty { return v } }
            return ""
        }
        switch name.lowercased() {
        case "bash", "shell", "exec":
            var command = arg("command", "cmd")
            for prefix in ["cd /workspace && ", "cd /workspace; "] where command.hasPrefix(prefix) {
                command = String(command.dropFirst(prefix.count))
            }
            let lines = command.split(whereSeparator: \.isNewline)
            let first = lines.first.map(String.init) ?? ""
            if let install = installed(first) {
                return Described(icon: "shippingbox", running: "Installing", done: "Installed", failed: "Install failed", object: install)
            }
            return Described(
                icon: "terminal", running: "Running", done: "Ran", failed: "Failed",
                object: first + (lines.count > 1 ? " …" : ""))
        case "write":
            return Described(icon: "square.and.pencil", running: "Writing", done: "Wrote", failed: "Could not write", object: strip(arg("path", "file_path")))
        case "edit":
            return Described(icon: "pencil.line", running: "Editing", done: "Edited", failed: "Could not edit", object: strip(arg("path", "file_path")))
        case "read":
            return Described(icon: "doc.text", running: "Reading", done: "Read", failed: "Could not read", object: strip(arg("path", "file_path")))
        case "grep":
            return Described(icon: "magnifyingglass", running: "Searching for", done: "Searched for", failed: "Search failed", object: arg("pattern", "query"))
        case "find":
            return Described(icon: "folder.badge.questionmark", running: "Looking for files", done: "Looked for files", failed: "Look-up failed", object: arg("pattern", "path"))
        case "ls":
            return Described(icon: "list.bullet", running: "Listing", done: "Listed", failed: "Could not list", object: strip(arg("path")))
        default:
            return Described(icon: "wrench.and.screwdriver", running: name, done: name, failed: name + " failed", object: Fmt.oneLine(input, max: 200))
        }
    }

    /// "npm · left-pad lodash" for a command that installs packages, else nil.
    private static func installed(_ command: String) -> String? {
        let words = command.split(separator: " ").map(String.init)
        guard let m = words.first(where: { managers.contains($0) }), let at = words.firstIndex(of: m),
              words.count > at + 1 else { return nil }
        var rest = Array(words[(at + 1)...])
        if m == "uv", rest.first == "pip" { rest.removeFirst() }
        guard let action = rest.first, installWords.contains(action) else { return nil }
        let names = rest.dropFirst().filter { !$0.hasPrefix("-") && !$0.contains("&&") && $0 != "|" }.prefix(6)
        guard !names.isEmpty else { return nil }
        return m + " · " + names.joined(separator: " ")
    }
}

/// Builds the conversation from the event log, one event at a time. Events at
/// or below the last one seen are dropped, so a replay after a reconnect
/// changes nothing.
struct TimelineBuilder {
    /// How many items are kept before the oldest are dropped. Reading earlier
    /// activity on purpose raises it.
    var limit = 1500

    var items: [TimelineItem] = []
    var lastSeq = 0
    var modelCalls = 0
    var droppedEarlier = false
    /// What the agent last said its state is; drives the tail of the conversation.
    var agentState = ""
    var workingSince: Date?
    /// Set when an event means the pending change set should be read again.
    var changesTouched = false
    var stateTouched = false

    private var openTools: [(item: Int, step: Int, name: String)] = []

    mutating func ingest(_ e: LogEvent) {
        guard e.seq > lastSeq else { return }
        lastSeq = e.seq
        let d = e.data ?? .null
        let g = d["guest"] ?? .null
        let time = e.t

        switch e.type {
        case "user.message":
            top(TimelineItem(id: e.seq, time: time, body: .user(text: d["text"]?.string ?? "", images: d["images"]?.int ?? 0)))
            workingSince = Fmt.date(time)

        case "agent.message":
            top(TimelineItem(id: e.seq, time: time, body: .agent(text: g["text"]?.string ?? "", truncated: d["truncated"]?.bool ?? false)))

        case "agent.thinking":
            let ms = d["ms"]?.double ?? 0
            let text = g["text"]?.string ?? ""
            var verb = "Thought for " + (ms < 1500 ? "a moment" : Fmt.duration(ms: ms))
            if let tokens = g["tokens"]?.int, tokens > 0 { verb += " · " + Fmt.tokens(tokens) }
            step(Step(
                id: e.seq, kind: .thinking, icon: "sparkle", verb: verb, object: Fmt.oneLine(text, max: 140), time: time,
                details: [.init(label: "", text: text.isEmpty ? "(the agent kept its thinking to itself)" : text)]))

        case "agent.tool":
            let name = g["name"]?.string ?? "tool"
            let input = g["input"]?.string ?? g["input"]?.display ?? ""
            let w = ToolWords.describe(name: name, input: input)
            var s = Step(id: e.seq, kind: .tool, icon: w.icon, verb: w.running, object: w.object, time: time, running: true, toolName: name)
            s.details = inputDetails(input)
            step(s)
            if let at = lastStepIndex() { openTools.append((at.item, at.step, name)) }

        case "agent.tool.result":
            let name = g["name"]?.string ?? ""
            let ok = d["ok"]?.bool ?? true
            let output = g["output"]?.string ?? ""
            let ms = d["ms"]?.double
            if let i = openTools.lastIndex(where: { $0.name == name }) ?? openTools.indices.last {
                let open = openTools.remove(at: i)
                update(open.item, open.step) { s in
                    let input = s.details.first { $0.label != "Output" }?.text ?? ""
                    let w = ToolWords.describe(name: s.toolName ?? name, input: Self.rawInput(s) ?? input)
                    s.running = false
                    s.verb = ok ? w.done : w.failed
                    if !ok {
                        s.tone = .crit
                        s.icon = "xmark.circle"
                    }
                    s.meta = Fmt.duration(ms: ms)
                    s.details.append(.init(label: ok ? "Output" : "Output · failed", text: output))
                }
            } else {
                step(Step(
                    id: e.seq, icon: ok ? "checkmark.circle" : "xmark.circle", tone: ok ? .neutral : .crit,
                    verb: (name.isEmpty ? "A tool" : name) + (ok ? " finished" : " failed"), meta: Fmt.duration(ms: ms), time: time))
            }

        case "agent.approval":
            step(Step(
                id: e.seq, kind: .approval, icon: "shield.lefthalf.filled", tone: .warn, verb: "Asked",
                object: String((g["prompt"]?.string ?? "").prefix(2000)), time: time, approvalID: g["id"]?.string))

        case "approval.answered":
            let approve = d["approve"]?.bool ?? false
            let auto = d["by"]?.string == "auto"
            let verb = auto ? (approve ? "Approved automatically" : "Denied automatically") : (approve ? "You approved" : "You denied")
            let id = g["id"]?.string
            if let id, let at = findStep(where: { $0.approvalID == id && $0.kind == .approval }) {
                update(at.item, at.step) { s in
                    s.verb = verb
                    s.tone = !approve ? .crit : auto ? .neutral : .good
                    s.icon = approve ? "checkmark.shield" : "xmark.shield"
                    s.approvalID = nil
                    // "Approve command? ls" reads "ls" once it is answered.
                    if s.object.hasPrefix("Approve"), let q = s.object.firstIndex(of: "?"), s.object.distance(from: s.object.startIndex, to: q) < 40 {
                        s.details = [.init(label: "What it asked", text: s.object)]
                        s.object = String(s.object[s.object.index(after: q)...]).trimmingCharacters(in: .whitespaces)
                    }
                }
            } else {
                step(Step(id: e.seq, icon: approve ? "checkmark.shield" : "xmark.shield", tone: approve ? .good : .crit, verb: verb, time: time))
            }

        case "agent.turn":
            settleTools()
            top(TimelineItem(id: e.seq, time: time, body: .turn(TurnSummary(
                ms: d["ms"]?.double ?? 0, aborted: d["aborted"]?.bool ?? false,
                input: g["input_tokens"]?.int, output: g["output_tokens"]?.int, reasoning: g["reasoning_tokens"]?.int,
                cached: g["cached_tokens"]?.int, writing: g["output_per_second"]?.double,
                thinking: g["reasoning_per_second"]?.double, reading: g["prompt_per_second"]?.double,
                context: {
                    guard let t = g["context_tokens"]?.double, let w = g["context_window"]?.double, w > 0 else { return nil }
                    return min(1, t / w)
                }()))))
            workingSince = nil
            changesTouched = true

        case "agent.compaction":
            let ok = d["ok"]?.bool ?? true
            let reason = d["reason"]?.string ?? ""
            if !ok {
                step(Step(id: e.seq, icon: "exclamationmark.triangle", tone: .warn, verb: "Compaction failed", object: g["summary"]?.string ?? "", time: time))
            } else {
                let why = reason == "user" ? "you asked" : reason == "auto" ? "context nearly full" : reason
                var s = Step(id: e.seq, icon: "arrow.down.right.and.arrow.up.left", tone: .good, verb: "Compacted the conversation · " + why, time: time)
                s.meta = "\(Fmt.compact(g["tokens_before"]?.int)) → ~\(Fmt.compact(g["tokens_after"]?.int)) tokens"
                s.details = [.init(label: "The summary the agent now works from", text: g["summary"]?.string ?? "")]
                step(s)
            }

        case "agent.told":
            let text = d["text"]?.string ?? ""
            var s = Step(id: e.seq, icon: "info.circle", verb: "Told the agent", object: Fmt.oneLine(text), time: time)
            s.details = [.init(label: "What the agent was told", text: text)]
            step(s)

        case "agent.settings":
            var parts: [String] = []
            if let t = d["thinking"]?.string { parts.append("Thinking set to " + Words.thinking(t).label) }
            if let m = d["approval_mode"]?.string { parts.append(m == "ask" ? "Approvals: ask first" : "Approvals: automatic") }
            if let a = d["auto_compaction"]?.bool { parts.append("Automatic compaction " + (a ? "on" : "off")) }
            if !parts.isEmpty { step(Step(id: e.seq, icon: "slider.horizontal.3", verb: parts.joined(separator: " · "), time: time)) }

        case "net.decision":
            if d["model"]?.bool == true {
                modelCalls += 1
                return
            }
            let allowed = d["decision"]?.string == "allow"
            let line = NetLine(
                method: g["method"]?.string ?? "", url: g["url"]?.string ?? "", allowed: allowed,
                reason: d["reason"]?.string ?? "")
            network(line, seq: e.seq, time: time)

        case "policy.changed":
            let mode = d["mode"]?.string ?? "sealed"
            var text = "Seal changed: " + Words.net(mode).label
            if let n = d["allow"]?.array?.count, n > 0 { text += " · " + Fmt.plural(n, "host") }
            if d["registries"]?.bool == true { text += " · package registries" }
            step(Step(id: e.seq, icon: Words.net(mode).icon, verb: text, time: time))
            stateTouched = true

        case "workspace.changeset":
            let added = d["added"]?.int ?? 0, modified = d["modified"]?.int ?? 0, deleted = d["deleted"]?.int ?? 0
            let held = d["held"]?.int ?? 0, conflicts = d["conflicts"]?.int ?? 0
            let reason = d["reason"]?.string
            var text = "Collected its changes" + (reason == "stopped" ? " when it stopped" : reason == "user" ? " when you asked" : "")
            text += added + modified + deleted == 0 ? ": nothing changed" : ": \(added) added, \(modified) modified, \(deleted) deleted"
            if held + conflicts > 0 {
                text += " · " + [held > 0 ? Fmt.plural(held, "file") + " held" : nil, conflicts > 0 ? Fmt.plural(conflicts, "conflict") : nil]
                    .compactMap { $0 }.joined(separator: ", ")
            }
            var s = Step(id: e.seq, icon: "arrow.triangle.2.circlepath", tone: held + conflicts > 0 ? .warn : .neutral, verb: text, time: time)
            s.changeSet = added + modified + deleted > 0 ? d["n"]?.int : nil
            step(s)
            changesTouched = true

        case "workspace.applied":
            var text = "Applied \(Fmt.plural(d["applied"]?.int ?? 0, "file")) to the project folder" + (d["by"]?.string == "auto" ? " by itself" : "")
            let held = d["held"]?.int ?? 0, conflicts = d["conflicts"]?.int ?? 0
            if held + conflicts > 0 {
                text += " · " + [held > 0 ? Fmt.plural(held, "file") + " held" : nil, conflicts > 0 ? Fmt.plural(conflicts, "conflict") : nil]
                    .compactMap { $0 }.joined(separator: ", ") + " left as they were"
            }
            step(Step(id: e.seq, icon: "checkmark.circle", tone: .good, verb: text, time: time))
            changesTouched = true

        case "workspace.discarded":
            step(Step(id: e.seq, icon: "trash", verb: "Discarded the change set #\(d["n"]?.int ?? 0)", time: time))
            changesTouched = true

        case "limit.hit":
            var text = "A limit was reached; some output was dropped"
            if let b = d["bound"]?.string { text += " · " + b }
            if let c = d["count"]?.int { text += " · count \(c)" }
            if let l = d["limit"]?.int { text += " · limit \(l)" }
            step(Step(id: e.seq, icon: "exclamationmark.triangle", tone: .warn, verb: text, time: time))

        case "sandbox.state":
            if d["source"]?.string == "agent" || g["state"] != nil {
                agentState = g["state"]?.string ?? agentState
                if agentState == "working" {
                    if workingSince == nil { workingSince = Fmt.date(time) }
                } else {
                    workingSince = nil
                }
                return
            }
            let state = d["state"]?.string ?? ""
            let reason = d["reason"]?.string ?? ""
            switch state {
            case "idle", "starting":
                if state == "idle" { top(TimelineItem(id: e.seq, time: time, body: .rule(text: "Started · " + Fmt.clock(time), tone: .neutral))) }
            case "stopped":
                settleTools()
                agentState = ""
                workingSince = nil
                top(TimelineItem(id: e.seq, time: time, body: .rule(text: "Stopped" + (reason.isEmpty ? "" : " · " + reason), tone: .neutral)))
            case "failed":
                settleTools()
                agentState = ""
                workingSince = nil
                let why = d["error"]?.string ?? reason
                top(TimelineItem(id: e.seq, time: time, body: .rule(text: "Failed" + (why.isEmpty ? "" : ": " + why), tone: .crit)))
            default:
                break
            }
            stateTouched = true

        case "sandbox.named":
            if let name = d["name"]?.string, d["source"]?.string == "user" {
                step(Step(id: e.seq, icon: "pencil", verb: "Renamed to " + name, time: time))
            }
            stateTouched = true

        default:
            break
        }
    }

    // MARK: Building blocks

    private mutating func top(_ item: TimelineItem) {
        items.append(item)
        trim()
    }

    private mutating func step(_ s: Step) {
        if let last = items.indices.last, case .steps(var steps) = items[last].body {
            steps.append(s)
            items[last].body = .steps(steps)
        } else {
            items.append(TimelineItem(id: s.id, time: s.time, body: .steps([s])))
            trim()
        }
    }

    /// What you and the agent said: the measure of how much conversation is loaded.
    var messageCount: Int {
        items.reduce(0) { n, item in
            switch item.body {
            case .user, .agent: return n + 1
            default: return n
            }
        }
    }

    /// Puts earlier events, all older than anything here, in front.
    mutating func prepend(_ events: [LogEvent]) {
        var older = TimelineBuilder()
        older.limit = .max
        for e in events { older.ingest(e) }
        // A tool whose result is in the part already built never settles there.
        older.settleTools()
        guard !older.items.isEmpty else { return }
        let shift = older.items.count
        items = older.items + items
        openTools = openTools.map { ($0.item + shift, $0.step, $0.name) }
        modelCalls += older.modelCalls
        limit = max(limit, items.count + 500)
    }

    private mutating func trim() {
        guard items.count > limit else { return }
        let drop = items.count - limit
        items.removeFirst(drop)
        droppedEarlier = true
        openTools = openTools.compactMap { $0.item >= drop ? ($0.item - drop, $0.step, $0.name) : nil }
    }

    private func lastStepIndex() -> (item: Int, step: Int)? {
        guard let last = items.indices.last, case .steps(let steps) = items[last].body, !steps.isEmpty else { return nil }
        return (last, steps.count - 1)
    }

    private func findStep(where match: (Step) -> Bool) -> (item: Int, step: Int)? {
        for i in items.indices.reversed() {
            guard case .steps(let steps) = items[i].body else { continue }
            if let j = steps.lastIndex(where: match) { return (i, j) }
        }
        return nil
    }

    private mutating func update(_ item: Int, _ step: Int, _ change: (inout Step) -> Void) {
        guard items.indices.contains(item), case .steps(var steps) = items[item].body, steps.indices.contains(step) else { return }
        change(&steps[step])
        items[item].body = .steps(steps)
    }

    /// A turn ended or the machine went off: no tool is still running.
    mutating func settleTools() {
        for open in openTools {
            update(open.item, open.step) { s in
                guard s.running else { return }
                s.running = false
                let w = ToolWords.describe(name: s.toolName ?? "", input: Self.rawInput(s) ?? "")
                s.verb = w.done
            }
        }
        openTools.removeAll()
    }

    private static func rawInput(_ s: Step) -> String? {
        s.details.first { $0.label == "Input, as received" || $0.label == "Input, as received (not complete JSON)" }?.text
    }

    /// One block per argument of a tool's input, with the raw input kept last
    /// so that the step can be described again when its result arrives.
    private func inputDetails(_ input: String) -> [Step.Detail] {
        var out: [Step.Detail] = []
        if let obj = JSONValue.parse(input)?.object {
            for key in obj.keys.sorted() {
                guard let v = obj[key] else { continue }
                out.append(.init(label: key, text: v.display))
            }
            out.append(.init(label: "Input, as received", text: input))
        } else if !input.isEmpty {
            out.append(.init(label: "Input, as received (not complete JSON)", text: input))
        }
        return out
    }

    /// A request outside the model joins the tool that made it, or a run of
    /// requests of its own.
    private mutating func network(_ line: NetLine, seq: Int, time: String?) {
        let host = URL(string: line.url)?.host ?? line.url
        func add(_ s: inout Step) {
            s.requests.append(line)
            if s.requests.count > 60 { s.requests.removeFirst(s.requests.count - 60) }
            if line.allowed { s.reached += 1 } else { s.blocked += 1 }
            if !s.hosts.contains(host) { s.hosts.append(host) }
            if s.kind == .network {
                let n = s.reached + s.blocked
                if n > 1 {
                    s.verb = s.blocked == 0 ? "\(n) requests" : s.reached == 0 ? "Blocked \(n) requests at the seal" : "\(n) requests, some blocked"
                    s.object = s.hosts.prefix(3).joined(separator: ", ") + (s.hosts.count > 3 ? " +\(s.hosts.count - 3)" : "")
                }
                if s.blocked > 0 { s.tone = .warn }
            }
        }
        if let open = openTools.last {
            update(open.item, open.step, add)
            return
        }
        if let at = lastStepIndex(), case .steps(let steps) = items[at.item].body, steps[at.step].kind == .network {
            update(at.item, at.step, add)
            return
        }
        var s = Step(
            id: seq, kind: .network, icon: line.allowed ? "globe" : "nosign", tone: line.allowed ? .neutral : .warn,
            verb: line.allowed ? "Reached" : "Blocked at the seal", object: line.method + " " + line.url, time: time)
        s.requests = [line]
        s.hosts = [host]
        if line.allowed { s.reached = 1 } else { s.blocked = 1 }
        step(s)
    }
}
