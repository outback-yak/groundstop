import SwiftUI

/// A sandbox's details: what it can reach, what it changed, how its agent
/// works, and what it is.
struct InspectorView: View {
    @Environment(AppModel.self) private var model
    @Environment(Prefs.self) private var prefs
    var sandbox: Sandbox
    var session: SandboxSession
    @Binding var reviewing: Bool

    var body: some View {
        @Bindable var prefs = prefs
        VStack(spacing: 0) {
            Picker("", selection: $prefs.inspectorTab) {
                Text("Seal" + badge(sandbox.network?.blocked)).tag("seal")
                Text("Files" + badge(sandbox.pending)).tag("files")
                Text("Agent" + (sandbox.asks.isEmpty ? "" : " !")).tag("agent")
                Text("About" + ((sandbox.warnings ?? []).isEmpty && sandbox.error == nil ? "" : " !")).tag("about")
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            .padding(10)
            Divider()
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    switch prefs.inspectorTab {
                    case "files": FilesTab(sandbox: sandbox, session: session, reviewing: $reviewing)
                    case "agent": AgentTab(sandbox: sandbox, session: session)
                    case "about": AboutTab(sandbox: sandbox, session: session)
                    default: SealTab(sandbox: sandbox, session: session)
                    }
                }
                .padding(14)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
    }

    private func badge(_ n: Int?) -> String {
        guard let n, n > 0 else { return "" }
        return " \(Fmt.compact(n))"
    }
}

// MARK: - Seal

private struct SealTab: View {
    @Environment(AppModel.self) private var model
    var sandbox: Sandbox
    var session: SandboxSession

    @State private var newHost = ""
    @State private var hostProblem = ""
    @State private var showGated = false
    @State private var outcome = ""
    @State private var hostFilter = ""
    @State private var includeModel = false
    @State private var requests: [NetRequest] = []
    @State private var nextBefore: Int?
    @State private var cursors: [Int?] = [nil]
    @State private var allHosts = false
    @State private var loadedKey = ""

    private var allow: [String] { sandbox.network?.allow ?? session.network?.allow ?? [] }
    private var registries: Bool { sandbox.network?.registries ?? false }

    var body: some View {
        if sandbox.onHost {
            hostCard
        } else {
            sealCards
        }
    }

    /// An agent on this computer: no seal to choose, and no gateway that logs.
    private var hostCard: some View {
        let net = Words.net("unrestricted")
        return VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 10) {
                Image(systemName: net.icon + ".fill").foregroundStyle(Theme.warn).frame(width: 20)
                VStack(alignment: .leading, spacing: 1) {
                    Text(net.label).fontWeight(.semibold)
                    Text(net.short).font(.caption).foregroundStyle(.secondary)
                }
                Spacer()
            }
            .padding(10)
            .background(Theme.warn.opacity(0.12), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 10, style: .continuous).strokeBorder(Theme.warn.opacity(0.5)))
            Text(net.long + " The agent runs on this computer, not in a sandbox, so there is no network log either.")
                .font(.caption)
                .foregroundStyle(.secondary)
        }
    }

    @ViewBuilder
    private var sealCards: some View {
        let mode = sandbox.mode
        VStack(alignment: .leading, spacing: 8) {
            modeButton("sealed", current: mode)
            modeButton("open", current: mode)
            DisclosureGroup(isExpanded: Binding(get: { showGated || mode == "gated" }, set: { showGated = $0 })) {
                gated(mode)
            } label: {
                HStack {
                    Image(systemName: Words.net("gated").icon).foregroundStyle(Theme.gated)
                    VStack(alignment: .leading) {
                        Text(mode == "gated" ? "Gated" : "In between: Gated, only what you list").fontWeight(mode == "gated" ? .semibold : .regular)
                        if mode == "gated" {
                            Text(gatedSummary).font(.caption).foregroundStyle(.secondary)
                        }
                    }
                }
            }
            .padding(10)
            .background(mode == "gated" ? Theme.gated.opacity(0.1) : Color.primary.opacity(0.04), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            Text(Words.net(mode).long + (sandbox.isRunning ? "" : " Stopped: a change takes effect at its next start."))
                .font(.caption)
                .foregroundStyle(.secondary)
        }

        Divider()
        networkLog
            .task(id: logKey) { await loadRequests(reset: loadedKey != filterKey) }
    }

    private func modeButton(_ m: String, current: String) -> some View {
        Button {
            Task { await model.setNetwork(sandbox, mode: m) }
        } label: {
            HStack(spacing: 10) {
                Image(systemName: Words.net(m).icon).foregroundStyle(Theme.net(m)).frame(width: 20)
                VStack(alignment: .leading, spacing: 1) {
                    Text(Words.net(m).label).fontWeight(.semibold)
                    Text(Words.net(m).short).font(.caption).foregroundStyle(.secondary)
                }
                Spacer()
                if m == current { Image(systemName: "checkmark.circle.fill").foregroundStyle(Theme.net(m)) }
            }
            .padding(10)
            .background(m == current ? Theme.net(m).opacity(0.12) : Color.primary.opacity(0.04), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 10, style: .continuous).strokeBorder(m == current ? Theme.net(m).opacity(0.5) : .clear))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(m == current)
    }

    private var gatedSummary: String {
        var parts: [String] = []
        if registries { parts.append("package registries") }
        if !allow.isEmpty { parts.append(Fmt.plural(allow.count, "host")) }
        return parts.isEmpty ? "nothing allowed yet" : parts.joined(separator: " + ")
    }

    @ViewBuilder
    private func gated(_ mode: String) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            if mode != "gated" {
                Button("Use Gated") { Task { await model.setNetwork(sandbox, mode: "gated") } }
                Text("With the hosts and the registries below.").font(.caption).foregroundStyle(.secondary)
            }
            Toggle(isOn: Binding(get: { registries }, set: { on in Task { await model.setNetwork(sandbox, registries: on) } })) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("Allow the package registries")
                    Text("For downloads only (GET and HEAD): " + (session.network?.registry_hosts ?? []).prefix(6).joined(separator: ", ")
                        + ((session.network?.registry_hosts?.count ?? 0) > 6 ? " and \((session.network?.registry_hosts?.count ?? 0) - 6) more." : "."))
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }
            .toggleStyle(.checkbox)
            Text("Hosts it may reach").font(.caption.weight(.medium)).foregroundStyle(.secondary)
            FlowRow(spacing: 6) {
                ForEach(allow, id: \.self) { host in
                    HStack(spacing: 4) {
                        Text(host).font(Theme.monoSmall)
                        if narrowed(host) { Text("lim").font(.caption2).foregroundStyle(Theme.warn).help("The sandbox file narrows this host: ports, methods or paths.") }
                        Button {
                            Task { await model.setNetwork(sandbox, allow: allow.filter { $0 != host }) }
                        } label: {
                            Image(systemName: "xmark").font(.caption2)
                        }
                        .buttonStyle(.plain)
                    }
                    .padding(.horizontal, 7)
                    .padding(.vertical, 3)
                    .background(Color.primary.opacity(0.08), in: Capsule())
                }
            }
            HStack {
                TextField(mode == "gated" ? "add a host: example.com" : "use Gated to list hosts", text: $newHost)
                    .textFieldStyle(.roundedBorder)
                    .font(Theme.monoSmall)
                    .onSubmit { addHost() }
                Button("Add") { addHost() }.disabled(newHost.isEmpty)
            }
            Text(hostProblem.isEmpty ? "*.example.com covers its subdomains, not example.com itself." : hostProblem)
                .font(.caption)
                .foregroundStyle(hostProblem.isEmpty ? AnyShapeStyle(.tertiary) : AnyShapeStyle(Theme.crit))
        }
        .padding(.top, 8)
    }

    private func narrowed(_ host: String) -> Bool {
        (session.network?.rules ?? []).contains { $0["host"]?.string == host }
    }

    private func addHost() {
        let host = newHost.trimmingCharacters(in: .whitespaces).lowercased()
        guard !host.isEmpty else { return }
        guard host.range(of: #"^(\*\.)?[a-z0-9-]+(\.[a-z0-9-]+)+$"#, options: .regularExpression) != nil else {
            hostProblem = "Not a host name: \(host). Use example.com or *.example.com."
            return
        }
        hostProblem = ""
        newHost = ""
        guard !allow.contains(host) else { return }
        Task { await model.setNetwork(sandbox, mode: sandbox.mode == "gated" ? nil : "gated", allow: allow + [host]) }
    }

    // MARK: The network log

    private var filterKey: String { "\(outcome)/\(hostFilter)/\(includeModel)" }
    private var logKey: String { "\(filterKey)/\(cursors.count)/\((sandbox.network?.reached ?? 0) + (sandbox.network?.blocked ?? 0))" }

    private var networkLog: some View {
        VStack(alignment: .leading, spacing: 10) {
            SectionTitle("Network log", aside: "plus \(Fmt.compact(sandbox.network?.model_calls)) model calls")
            Picker("", selection: $outcome) {
                Text("All \(Fmt.compact((sandbox.network?.reached ?? 0) + (sandbox.network?.blocked ?? 0)))").tag("")
                Text("Reached \(Fmt.compact(sandbox.network?.reached))").tag("allow")
                Text("Blocked \(Fmt.compact(sandbox.network?.blocked))").tag("deny")
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            .onChange(of: outcome) { _, _ in cursors = [nil] }
            Toggle("Include model calls", isOn: $includeModel)
                .toggleStyle(.checkbox)
                .font(.caption)
                .onChange(of: includeModel) { _, _ in cursors = [nil] }

            let hosts = session.network?.hosts ?? []
            if !hosts.isEmpty {
                Text("Hosts, busiest first").font(.caption.weight(.medium)).foregroundStyle(.secondary)
                let top = Double(hosts.map { ($0.reached ?? 0) + ($0.blocked ?? 0) }.max() ?? 1)
                ForEach(hosts.prefix(allHosts ? 100 : 6)) { h in
                    Button {
                        hostFilter = hostFilter == h.host ? "" : h.host
                        cursors = [nil]
                    } label: {
                        VStack(alignment: .leading, spacing: 2) {
                            HStack {
                                Text(verbatim: h.host).font(Theme.monoSmall).lineLimit(1)
                                Spacer()
                                Text("\(h.reached ?? 0)").font(.caption2).foregroundStyle(.secondary)
                                if (h.blocked ?? 0) > 0 { Text("\(h.blocked ?? 0) blocked").font(.caption2).foregroundStyle(Theme.crit) }
                            }
                            GeometryReader { geo in
                                HStack(spacing: 0) {
                                    Rectangle().fill(Theme.ion.opacity(0.6)).frame(width: geo.size.width * Double(h.reached ?? 0) / top)
                                    Rectangle().fill(Theme.crit.opacity(0.7)).frame(width: geo.size.width * Double(h.blocked ?? 0) / top)
                                }
                            }
                            .frame(height: 3)
                        }
                        .padding(4)
                        .background(hostFilter == h.host ? Theme.ion.opacity(0.12) : .clear, in: RoundedRectangle(cornerRadius: 5))
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                }
                if hosts.count > 6 {
                    Button(allHosts ? "Fewer hosts" : "All \(hosts.count) hosts") { allHosts.toggle() }.buttonStyle(.link).font(.caption)
                }
            }

            if !hostFilter.isEmpty {
                HStack {
                    Chip(hostFilter, tone: .accent)
                    Button("Clear") {
                        hostFilter = ""
                        cursors = [nil]
                    }
                    .buttonStyle(.link)
                    .font(.caption)
                }
            }

            if requests.isEmpty {
                Text(outcome.isEmpty && hostFilter.isEmpty
                    ? "Nothing yet. Every request the agent makes outside the model is listed here, reached or blocked."
                    : "No \(outcome == "allow" ? "requests reached" : outcome == "deny" ? "blocked requests" : "requests")\(hostFilter.isEmpty ? "" : " to \(hostFilter)") yet.")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            ForEach(requests) { r in
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Image(systemName: r.model == true ? "cpu" : r.decision == "deny" ? "nosign" : "globe")
                        .imageScale(.small)
                        .foregroundStyle(r.decision == "deny" ? AnyShapeStyle(Theme.crit) : AnyShapeStyle(.tertiary))
                        .frame(width: 14)
                    VStack(alignment: .leading, spacing: 1) {
                        Text(verbatim: (r.method ?? "") + " " + (r.url ?? "")).font(Theme.monoSmall).lineLimit(2).truncationMode(.middle).textSelection(.enabled)
                        Text(Fmt.clock(r.t, seconds: true) + (r.decision == "deny" ? " · Blocked" + (r.reason.map { " · " + $0 } ?? "") : r.model == true ? " · model call" : ""))
                            .font(.caption2)
                            .foregroundStyle(r.decision == "deny" ? AnyShapeStyle(Theme.crit) : AnyShapeStyle(.tertiary))
                    }
                }
            }
            HStack {
                Button("Newer") { if cursors.count > 1 { cursors.removeLast() } }.disabled(cursors.count <= 1)
                Button("Older") { cursors.append(nextBefore) }.disabled(nextBefore == nil)
                Spacer()
                Text(cursors.count > 1 ? "page \(cursors.count), newest first" : "newest first").font(.caption2).foregroundStyle(.tertiary)
            }
            .controlSize(.small)
        }
    }

    private func loadRequests(reset: Bool) async {
        loadedKey = filterKey
        guard let page = try? await model.client.requests(
            sandbox.id, outcome: outcome.isEmpty ? nil : outcome, host: hostFilter.isEmpty ? nil : hostFilter,
            model: includeModel, before: cursors.last ?? nil) else { return }
        requests = page.requests ?? []
        nextBefore = page.next_before
        if session.network == nil { await session.loadNetwork() }
    }
}

// MARK: - Files

private struct FilesTab: View {
    @Environment(AppModel.self) private var model
    var sandbox: Sandbox
    var session: SandboxSession
    @Binding var reviewing: Bool

    var body: some View {
        let set = session.changes
        let files = set?.files ?? []
        SectionTitle(sandbox.onHost ? "Changes" : "Changes waiting")
        if !sandbox.onHost, sandbox.spec?["workspace"]?["apply"]?.string == "auto" || session.detail?.spec?["workspace"]?["apply"]?.string == "auto" {
            Banner("This sandbox applies its changes to the project folder by itself as they are collected. Held files and conflicts still wait for you here.", tone: .accent, icon: "info.circle.fill")
        }
        if sandbox.onHost {
            // Nothing is copied, so nothing comes back for review.
            VStack(alignment: .leading, spacing: 6) {
                Text("Nothing to review").font(.headline)
                Text("This agent runs on this computer, not in a sandbox. It works in the folder itself, so what it changes lands there at once: there is no copy, no change set and nothing to apply.")
                    .font(.callout)
                    .foregroundStyle(.secondary)
                if let p = sandbox.project {
                    Text("It works in").font(.caption).foregroundStyle(.secondary)
                    PathLine(path: p)
                }
            }
        } else if (set?.n ?? 0) == 0 || files.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                Text("Nothing waiting").font(.headline)
                Text("When the agent finishes a turn, what it changed in its copy of the folder is collected here. You read it, then apply it to the project folder.")
                    .font(.callout)
                    .foregroundStyle(.secondary)
                Button("Collect now") { Task { await model.collect(sandbox) } }
                    .disabled(!sandbox.isRunning || model.isBusy("collect-" + sandbox.id))
                    .help(sandbox.isRunning ? "Collect what the agent changed so far" : "The sandbox is stopped")
            }
        } else if let set {
            let c = set.counts
            VStack(alignment: .leading, spacing: 8) {
                HStack {
                    Text("Change set #\(set.n ?? 0)").font(.headline)
                    Text("collected " + Fmt.agoLong(set.collected)).font(.caption).foregroundStyle(.secondary)
                }
                FlowRow(spacing: 6) {
                    if (c?.added ?? 0) > 0 { Chip("\(Fmt.int(c?.added)) added", tone: .good) }
                    if (c?.modified ?? 0) > 0 { Chip("\(Fmt.int(c?.modified)) modified", tone: .accent) }
                    if (c?.deleted ?? 0) > 0 { Chip("\(Fmt.int(c?.deleted)) deleted", tone: .crit) }
                    if (c?.held ?? 0) > 0 { Chip("\(Fmt.int(c?.held)) held", tone: .warn) }
                    if (c?.conflicts ?? 0) > 0 { Chip("\(Fmt.int(c?.conflicts)) conflicts", tone: .warn) }
                }
                if set.truncated == true { Text("Only the first 2,000 files are listed.").font(.caption).foregroundStyle(.secondary) }
                HStack {
                    Button("Review") { reviewing = true }.buttonStyle(.borderedProminent)
                    Button("Apply all") { Task { await ChangeActions.apply(model, sandbox, session, release: [], only: nil) } }
                    Menu {
                        Button("Collect Now") { Task { await model.collect(sandbox) } }.disabled(!sandbox.isRunning)
                        Button("Discard…", role: .destructive) { Task { await ChangeActions.discard(model, sandbox, session) } }
                    } label: {
                        Image(systemName: "ellipsis")
                    }
                    .menuIndicator(.hidden)
                    .fixedSize()
                }
                if let p = sandbox.project {
                    HStack(spacing: 4) {
                        Text("Applies to").font(.caption).foregroundStyle(.secondary)
                        PathLine(path: p)
                    }
                }
            }
            let held = files.filter(\.isHeld)
            if !held.isEmpty {
                VStack(alignment: .leading, spacing: 5) {
                    SectionTitle("Held for you")
                    Text("These can run code on this computer by themselves (git hooks, editor and agent settings, .envrc). They are applied only if you open them and release them.")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    ForEach(held.prefix(50)) { f in
                        HStack {
                            Image(systemName: "hand.raised.fill").foregroundStyle(Theme.warn).imageScale(.small)
                            VStack(alignment: .leading) {
                                Text(verbatim: f.path).font(Theme.monoSmall).lineLimit(1).truncationMode(.head)
                                Text(f.held_why ?? "a protected path").font(.caption2).foregroundStyle(.secondary)
                            }
                            Spacer()
                            Button("Review") { reviewing = true }.controlSize(.small)
                        }
                    }
                }
            }
            let conflicts = files.filter(\.isConflict)
            if !conflicts.isEmpty {
                VStack(alignment: .leading, spacing: 5) {
                    SectionTitle("Conflicts")
                    Text("The project folder changed these since they were copied in. They are not applied; the files in the folder stay as they are.")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    ForEach(conflicts.prefix(50)) { f in Text(verbatim: f.path).font(Theme.monoSmall).lineLimit(1).truncationMode(.head) }
                }
            }
            ForEach(["added", "modified", "deleted"], id: \.self) { status in
                let group = files.filter { $0.status == status && !$0.isHeld && !$0.isConflict }
                if !group.isEmpty {
                    VStack(alignment: .leading, spacing: 3) {
                        SectionTitle(status.capitalized + " · \(group.count)")
                        ForEach(group.prefix(150)) { f in FileLine(file: f) }
                        if group.count > 150 {
                            Button("and \(group.count - 150) more: review them all") { reviewing = true }.buttonStyle(.link).font(.caption)
                        }
                    }
                }
            }
        }
    }
}

struct FileLine: View {
    var file: ChangeFile

    var body: some View {
        HStack(spacing: 6) {
            StatusBadge(status: file.status ?? "")
            Text(verbatim: file.path).font(Theme.monoSmall).lineLimit(1).truncationMode(.head)
            Spacer(minLength: 4)
            if file.mode_changed == true {
                Text(file.executable == true ? "made executable" : "no longer executable").font(.caption2).foregroundStyle(Theme.warn)
            }
            Text(file.binary == true ? "binary" : Fmt.bytes(file.size)).font(.caption2).foregroundStyle(.tertiary)
        }
    }
}

struct StatusBadge: View {
    var status: String

    var body: some View {
        let (letter, color): (String, Color) = status == "added" ? ("A", Theme.good) : status == "deleted" ? ("D", Theme.crit) : ("M", Theme.ion)
        Text(letter)
            .font(.system(size: 9, weight: .bold, design: .monospaced))
            .foregroundStyle(color)
            .frame(width: 14, height: 14)
            .background(color.opacity(0.15), in: RoundedRectangle(cornerRadius: 3))
    }
}

/// Applying and discarding a change set, with the questions asked first.
enum ChangeActions {
    @MainActor
    static func apply(_ model: AppModel, _ sandbox: Sandbox, _ session: SandboxSession, release: [String], only: [String]?) async {
        guard let set = session.changes, let n = set.n, n > 0 else { return }
        let applicable = (set.files ?? []).filter { !$0.isHeld && !$0.isConflict }.count
        let count = only?.count ?? (applicable + release.count)
        var message = "The files in the folder are replaced; what they held is copied to a backup first."
        if !release.isEmpty { message += " \(Fmt.plural(release.count, "held file")) you released \(release.count == 1 ? "is" : "are") included." }
        message += " Nothing under .git is ever applied."
        guard await model.confirm("Apply \(Fmt.plural(count, "file")) to the project folder?", message, button: "Apply") else { return }
        do {
            let r = try await model.client.apply(sandbox.id, n: n, release: release, only: only)
            var text = "Applied \(Fmt.plural(r.applied?.count ?? 0, "file"))."
            if let h = r.held?.count, h > 0 { text += " \(h) held." }
            if let c = r.conflicts?.count, c > 0 { text += " \(Fmt.plural(c, "conflict")) left as they were." }
            if let b = r.backup, !b.isEmpty { text += " What it replaced was copied to \(Paths.tilde(b))." }
            model.toast(text)
        } catch {
            if error.daemonCode == "stale_change_set" {
                model.toast("The change set was collected again since you looked. Here is the new one.", error: true)
            } else {
                model.fail(error)
            }
        }
        await session.loadChanges(force: true)
        await model.refresh()
    }

    @MainActor
    static func discard(_ model: AppModel, _ sandbox: Sandbox, _ session: SandboxSession) async {
        guard let n = session.changes?.n, n > 0 else { return }
        guard await model.confirm(
            "Discard change set #\(n)?",
            "What the agent changed is dropped from this computer. Its own copy in the sandbox keeps the changes, so the next collection may bring them back. The project folder is not touched.",
            button: "Discard", destructive: true) else { return }
        await model.act { try await model.client.discard(sandbox.id, n: n) }
        await session.loadChanges(force: true)
        await model.refresh()
    }
}

// MARK: - Agent

private struct AgentTab: View {
    @Environment(AppModel.self) private var model
    var sandbox: Sandbox
    var session: SandboxSession
    @State private var keep = ""

    var body: some View {
        let usage = session.usageNow ?? sandbox.usage
        VStack(alignment: .leading, spacing: 8) {
            SectionTitle("How it works")
            Text("Model").font(.caption).foregroundStyle(.secondary)
            SandboxModelBadge(sandbox: sandbox)
            Text("Thinking").font(.caption).foregroundStyle(.secondary).padding(.top, 4)
            Picker("", selection: Binding(get: { sandbox.thinking ?? "medium" }, set: { level in Task { await model.setThinking(sandbox, level) } })) {
                ForEach(Words.thinkingLevels, id: \.self) { Text(Words.thinking($0).label).tag($0) }
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            .disabled(!sandbox.isRunning)
            Text(Words.thinking(sandbox.thinking ?? "medium").about).font(.caption).foregroundStyle(.secondary)
            Text("What it asks").font(.caption).foregroundStyle(.secondary).padding(.top, 4)
            Picker("", selection: Binding(get: { sandbox.approval_mode ?? "auto" }, set: { mode in Task { await model.setApprovals(sandbox, mode) } })) {
                Text("Ask first").tag("ask")
                Text("Auto").tag("auto")
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            .disabled(!sandbox.isRunning)
            Text(Words.approvals(sandbox.approval_mode ?? "auto").about).font(.caption).foregroundStyle(.secondary)
        }

        VStack(alignment: .leading, spacing: 8) {
            SectionTitle("Context", aside: "as the agent reports")
            HStack(spacing: 14) {
                ContextRing(fraction: usage?.contextFraction, size: 58)
                VStack(alignment: .leading, spacing: 2) {
                    Text((usage?.estimated == true ? "≈ " : "") + Fmt.percent(usage?.contextFraction))
                        .font(.system(size: 26, weight: .semibold, design: .rounded))
                        .help(usage?.estimated == true ? "The model server counts the context after each model call; until then this adds an estimate of what was read and written since." : "")
                    Text(usage?.context_tokens == nil ? "No model calls yet" : "\(usage?.estimated == true ? "≈ " : "")\(Fmt.int(usage?.context_tokens)) of \(Fmt.int(usage?.context_window)) tokens")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }
            Toggle("Automatic compaction", isOn: Binding(
                get: { sandbox.auto_compaction ?? true },
                set: { on in Task { await setAuto(on) } }))
                .disabled(!sandbox.isRunning)
            Text(sandbox.auto_compaction == nil ? "The agent has not said yet."
                : sandbox.auto_compaction == true ? "When the context is nearly full, older turns are summarised and the latest kept word for word."
                : "Off: when the context fills, model calls fail until you compact.")
                .font(.caption)
                .foregroundStyle(.secondary)
            TextField("What the summary must keep (optional)", text: $keep).textFieldStyle(.roundedBorder).font(.callout)
            Button("Compact now") {
                Task {
                    if await model.act("", { _ = try await model.client.compact(sandbox.id, keep: keep) }) {
                        model.toast("Compacting. The result shows in the conversation.")
                        keep = ""
                    }
                }
            }
            .disabled(!sandbox.isRunning || sandbox.state == "working" || sandbox.state == "starting")
            .help(!sandbox.isRunning ? "The sandbox is stopped" : sandbox.state == "working" ? "Wait until the agent's turn ends" : "Summarise the conversation so far")
        }

        VStack(alignment: .leading, spacing: 6) {
            SectionTitle("Usage", aside: "the agent's claim")
            KV("Tokens in", Fmt.int(usage?.input_tokens))
            KV("Tokens out", Fmt.int(usage?.output_tokens))
            KV("Cached", Fmt.compact(usage?.cached_tokens))
            KV("Turns", Fmt.int(usage?.turns))
            KV("Tool calls", Fmt.int(usage?.tool_calls))
            KV("Compactions", Fmt.int(usage?.compactions))
            KV("Thinking time", Fmt.duration(ms: usage?.thinking_ms))
            KV("Thinking tokens", Fmt.int(usage?.reasoning_tokens))
            KV("Writing", Fmt.speed(usage?.output_per_second) ?? "–")
            KV("Thinking speed", Fmt.speed(usage?.reasoning_per_second) ?? "–")
            KV("Reading the prompt", Fmt.speed(usage?.prompt_per_second) ?? "–")
        }
    }

    private func setAuto(_ on: Bool) async {
        if !on {
            guard await model.confirm(
                "Turn off automatic compaction?",
                "When the context fills up, the agent's model calls fail until you compact by hand.", button: "Turn off") else { return }
        }
        await model.act { _ = try await model.client.setAutoCompaction(sandbox.id, enabled: on) }
        await model.refresh()
    }
}

// MARK: - About

private struct AboutTab: View {
    @Environment(AppModel.self) private var model
    var sandbox: Sandbox
    var session: SandboxSession

    var body: some View {
        let detail = session.detail ?? sandbox
        let spec = detail.spec
        if let e = sandbox.error, !e.isEmpty { Banner(e, tone: .crit) }
        ForEach(sandbox.warnings ?? [], id: \.self) { Banner($0) }
        if sandbox.isolation == "none" {
            Banner("No isolation: this sandbox's commands run on this computer itself.", tone: .crit)
        }

        VStack(alignment: .leading, spacing: 6) {
            KV("State", sandbox.stateText)
            KV("Machine", sandbox.machine ?? "–")
            if !sandbox.isRunning { KV("Supervisor", sandbox.supervisor ?? "–") }
            KV("Isolation", "\(sandbox.isolation ?? "?") (\(sandbox.driver ?? "?"))")
            KV("Created", Fmt.dateTime(sandbox.created))
            KV("Named by", sandbox.name_source == "generated" ? "the model" : sandbox.name_source == "user" ? "you" : sandbox.name_source == "file" ? "its sandbox file" : "its task")
            KV("Events", Fmt.int(sandbox.last_seq))
            KV("Model calls", Fmt.int(sandbox.network?.model_calls))
            HStack {
                Text("ID").foregroundStyle(.secondary).font(.callout)
                Spacer()
                Text(sandbox.id).font(Theme.monoSmall).textSelection(.enabled)
                CopyButton(text: sandbox.id)
            }
        }

        if let e = model.memory.entries.first(where: { $0.id == "sb-" + sandbox.id }) {
            VStack(alignment: .leading, spacing: 6) {
                SectionTitle("On this Mac now")
                KV("Memory held", Fmt.mem(e.held))
                if let cpu = e.cpu { KV("Processor", String(format: "%.0f%% of a core", cpu * 100)) }
                KV("Processes", "\(e.pids.count)")
            }
        }

        VStack(alignment: .leading, spacing: 6) {
            SectionTitle("Folders")
            if let p = sandbox.project {
                Text("Project folder").font(.caption).foregroundStyle(.secondary)
                PathLine(path: p)
            }
            if let f = detail.file, !f.isEmpty {
                Text("Sandbox file").font(.caption).foregroundStyle(.secondary)
                PathLine(path: f)
            }
            Text("Its disk and event log").font(.caption).foregroundStyle(.secondary)
            PathLine(path: model.stateDir + "/sandboxes/" + sandbox.id)
        }

        if let spec {
            VStack(alignment: .leading, spacing: 6) {
                SectionTitle("From its sandbox file")
                if let ref = spec["image"]?["ref"]?.string, !ref.isEmpty { KV("Image", ref, mono: true) }
                let r = spec["resources"]
                KV("Resources", "\(r?["cpus"]?.int ?? 0) CPUs · \(r?["memory"]?.string ?? "?") memory · \(r?["disk"]?.string ?? "?") disk")
                KV("Workspace", "\(spec["workspace"]?["mode"]?.string ?? "?") · apply \(spec["workspace"]?["apply"]?.string ?? "?")")
                if let ex = spec["workspace"]?["exclude"]?.array, !ex.isEmpty {
                    KV("Left out", ex.prefix(20).compactMap(\.string).joined(separator: ", "), mono: true)
                }
                KV("Model provider", (spec["model"]?["provider"]?.string).flatMap { $0.isEmpty ? nil : $0 } ?? "the one that runs, or the default")
                KV("Agent", spec["agent"]?["adapter"]?.string ?? "–")
                if let until = spec["agent"]?["until"]?.string, !until.isEmpty { KV("Works until", until) }
            }
        }

        HStack {
            if sandbox.isRunning {
                Button("Stop the Sandbox") { Task { await model.stopSandbox(sandbox) } }
            } else {
                Button("Start") { Task { await model.startSandbox(sandbox) } }
            }
            Button("Remove…", role: .destructive) { Task { await model.removeSandbox(sandbox) } }
                .disabled(sandbox.isRunning)
                .help(sandbox.isRunning ? "Stop it first" : "")
        }
    }
}
