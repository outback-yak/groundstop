import SwiftUI

struct RootView: View {
    @Environment(AppModel.self) private var model
    @Environment(Prefs.self) private var prefs
    @Environment(\.openSettings) private var openSettings

    var body: some View {
        @Bindable var model = model
        NavigationSplitView {
            Sidebar()
                .navigationSplitViewColumnWidth(min: 230, ideal: 270, max: 360)
        } detail: {
            detail
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .overlay(alignment: .bottom) { ToastStack() }
        .sheet(isPresented: $model.showGuide) {
            GuideView()
                .environment(model)
                .environment(prefs)
                .tint(Theme.ion)
        }
        .sheet(isPresented: $model.showShortcuts) { ShortcutsSheet() }
        .sheet(isPresented: $model.showPalette) { PaletteView().environment(model) }
        .alert(
            model.confirmRequest?.title ?? "", isPresented: Binding(
                get: { model.confirmRequest != nil },
                set: { if !$0, let r = model.confirmRequest { model.confirmRequest = nil; r.answer(false) } }),
            presenting: model.confirmRequest
        ) { request in
            Button(request.button, role: request.destructive ? .destructive : nil) {
                model.confirmRequest = nil
                request.answer(true)
            }
            Button("Cancel", role: .cancel) {
                model.confirmRequest = nil
                request.answer(false)
            }
        } message: { request in
            Text(request.message)
        }
        .onChange(of: model.route) { _, new in
            if case .sandbox(let id) = new { model.markSeen(id) }
        }
        .onChange(of: model.settingsRequest) { _, _ in openSettings() }
    }

    @ViewBuilder
    private var detail: some View {
        if !model.loadedOnce {
            ProgressView("Looking for the daemon…").controlSize(.small)
        } else if !model.online {
            OfflineView()
        } else {
            switch model.route {
            case .overview: OverviewView()
            case .newSandbox: NewSandboxView()
            case .sandbox(let id): SandboxView(id: id).id(id)
            case .models: ModelsView()
            case .resources: ResourcesView()
            case .storage: StorageView()
            case .guide: OverviewView()
            }
        }
    }
}

// MARK: - Sidebar

struct Sidebar: View {
    @Environment(AppModel.self) private var model
    /// Drawn without the sidebar's glass, for a picture of it (Snapshot).
    var plain = false

    var body: some View {
        @Bindable var model = model
        List(selection: Binding<Route?>(get: { model.route }, set: { if let r = $0 { model.route = r } })) {
            Section {
                Label("Overview", systemImage: "square.grid.2x2").tag(Route.overview)
                SidebarModelsRow().tag(Route.models)
                SidebarMemoryRow().tag(Route.resources)
                SidebarStorageRow().tag(Route.storage)
                Label("New sandbox", systemImage: "plus.circle").tag(Route.newSandbox)
            }
            ForEach(SandboxGroup.allCases) { group in
                let rows = model.sandboxes.filter { $0.group == group }.sorted { ($0.created ?? "") > ($1.created ?? "") }
                if !rows.isEmpty {
                    Section {
                        ForEach(rows.prefix(200)) { sb in
                            SandboxRow(sandbox: sb, unread: model.unread.contains(sb.id))
                                .tag(Route.sandbox(sb.id))
                                .contextMenu { SandboxMenu(sandbox: sb) }
                        }
                    } header: {
                        HStack {
                            Text(group.title)
                            Spacer()
                            Text("\(rows.count)").foregroundStyle(.tertiary).monospacedDigit()
                        }
                    }
                }
            }
            if model.online && model.sandboxes.isEmpty {
                Text("Sandboxes you start appear here, grouped by what their agents need from you.")
                    .font(.callout)
                    .foregroundStyle(.secondary)
                    .padding(.vertical, 6)
            }
        }
        .modifier(SidebarStyle(plain: plain))
        .safeAreaInset(edge: .bottom, spacing: 0) { SidebarDock() }
        .toolbar {
            ToolbarItem {
                Button {
                    model.route = .newSandbox
                } label: {
                    Label("New sandbox", systemImage: "square.and.pencil")
                }
                .help("New sandbox (⌘N)")
            }
        }
    }
}

/// A row of the sidebar with a reading beside its name and, under it, a thin
/// gauge: Memory and Storage are watched, not only visited.
private struct SidebarGaugeRow: View {
    var title: String
    var icon: String
    var value: String
    var fraction: Double?
    var tone: Tone = .accent
    var help: String

    var body: some View {
        HStack(spacing: 0) {
            Label {
                VStack(alignment: .leading, spacing: 3) {
                    HStack(spacing: 6) {
                        Text(title)
                        Spacer(minLength: 4)
                        Text(value).font(.caption).monospacedDigit().foregroundStyle(tone == .accent ? AnyShapeStyle(.secondary) : AnyShapeStyle(tone.color))
                    }
                    if let fraction {
                        GeometryReader { geo in
                            ZStack(alignment: .leading) {
                                Capsule().fill(Color.primary.opacity(0.1))
                                Capsule().fill(tone.color.gradient).frame(width: max(3, geo.size.width * min(1, max(0, fraction))))
                            }
                        }
                        .frame(height: 3.5)
                    }
                }
            } icon: {
                Image(systemName: icon)
            }
        }
        .padding(.vertical, 1)
        .help(help)
    }
}

/// Models, with the one that runs.
private struct SidebarModelsRow: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let running = (model.modelList?.models ?? []).filter { $0.provider.isUp || $0.provider.state == "starting" }
        Label {
            HStack(spacing: 6) {
                Text("Models")
                Spacer(minLength: 4)
                if let m = running.first {
                    HStack(spacing: 4) {
                        Circle().fill(m.provider.isUp ? Theme.good : Theme.warn).frame(width: 6, height: 6)
                        Text(verbatim: running.count > 1 ? "\(running.count) running" : m.id)
                            .font(.caption).foregroundStyle(.secondary).lineLimit(1)
                    }
                }
            }
        } icon: {
            Image(systemName: "cpu")
        }
    }
}

/// Memory: what is in use of the Mac's, as the Memory screen counts it.
private struct SidebarMemoryRow: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let sys = model.memory.system
        let total = Double(sys.total)
        let used = total - Double(sys.free)
        let fraction = total > 0 ? used / total : nil
        let tone: Tone = sys.pressure >= 4 ? .crit : sys.pressure >= 2 ? .warn : .accent
        SidebarGaugeRow(
            title: "Memory", icon: "memorychip",
            value: total > 0 ? "\(Fmt.memNumber(used)) / \(Fmt.mem(total))" : "",
            fraction: fraction, tone: tone,
            help: total > 0 ? "\(Fmt.mem(used)) of this Mac's \(Fmt.mem(total)) in use" + (sys.pressure >= 2 ? ", and macOS reports memory pressure" : "") : "This Mac's memory"
        )
    }
}

/// Storage: the disk's free space, and Groundstop's share when measured.
private struct SidebarStorageRow: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let host = model.overview?.host
        let free = Double(host?.disk_free_bytes ?? Int(model.disk?.diskFree ?? 0))
        let total = Double(host?.disk_total_bytes ?? Int(model.disk?.diskTotal ?? 0))
        let fraction = total > 0 ? (total - free) / total : nil
        let tone: Tone = total > 0 && free < 20e9 ? .crit : total > 0 && free < 60e9 ? .warn : .accent
        SidebarGaugeRow(
            title: "Storage", icon: "internaldrive",
            value: total > 0 ? "\(Fmt.bytes(free)) free" : "",
            fraction: fraction, tone: tone,
            help: total > 0 ? "\(Fmt.bytes(free)) free of \(Fmt.bytes(total))" + (model.disk.map { "; Groundstop's files take \(Fmt.bytes($0.total))" } ?? "") : "Where Groundstop's files are"
        )
    }
}

private struct SidebarStyle: ViewModifier {
    var plain: Bool

    func body(content: Content) -> some View {
        if plain {
            content.listStyle(.inset)
        } else {
            content.listStyle(.sidebar)
        }
    }
}

struct SandboxRow: View {
    var sandbox: Sandbox
    var unread: Bool

    var body: some View {
        HStack(spacing: 8) {
            SealGlyph(mode: sandbox.mode, state: sandbox.isRunning ? sandbox.state : (sandbox.state == "failed" ? "failed" : "stopped"), size: 15)
            VStack(alignment: .leading, spacing: 1) {
                HStack(spacing: 4) {
                    Text(sandbox.name).lineLimit(1).fontWeight(unread ? .semibold : .regular)
                    if sandbox.onHost { HostMark(size: 10) }
                }
                Text(verbatim: sandbox.doing ?? sandbox.projectName)
                    .font(.caption)
                    .foregroundStyle(sandbox.state == "failed" ? AnyShapeStyle(Theme.crit) : AnyShapeStyle(.secondary))
                    .lineLimit(1)
            }
            Spacer(minLength: 4)
            if unread { Circle().fill(Theme.ion).frame(width: 7, height: 7) }
            Text(meta)
                .font(.caption)
                .foregroundStyle(sandbox.needsYou ? AnyShapeStyle(Theme.warn) : AnyShapeStyle(.tertiary))
                .monospacedDigit()
        }
        .padding(.vertical, 2)
        .help("\(sandbox.name)\(sandbox.onHost ? "\n" + HostWords.mark : "")\n\(sandbox.stateText)\n\(sandbox.project ?? "")\nStarted \(Fmt.dateTime(sandbox.created))")
    }

    private var meta: String {
        if sandbox.needsYou { return sandbox.asks.isEmpty ? "waiting" : "asks" }
        if sandbox.state == "starting" { return "starting" }
        if sandbox.state == "failed" { return "failed" }
        return Fmt.ago(sandbox.created)
    }
}

/// What can be done to a sandbox from anywhere it is listed.
struct SandboxMenu: View {
    @Environment(AppModel.self) private var model
    var sandbox: Sandbox

    var body: some View {
        if sandbox.state == "working" {
            Button("Stop the Turn") { Task { await model.abort(sandbox) } }
        }
        if sandbox.isRunning {
            Button("Stop the Sandbox") { Task { await model.stopSandbox(sandbox) } }
        } else {
            Button("Start the Sandbox") { Task { await model.startSandbox(sandbox) } }
        }
        Divider()
        Button("Copy the Sandbox ID") { Clipboard.copy(sandbox.id) }
        if let p = sandbox.project {
            Button("Show the Project Folder in Finder") { Finder.reveal(p) }
        }
        Button("Open in the Web App") { Task { await model.openWebApp(sandbox: sandbox.id) } }
        Divider()
        Button("Remove…", role: .destructive) { Task { await model.removeSandbox(sandbox) } }
            .disabled(sandbox.isRunning)
    }
}

/// The foot of the sidebar: the model that runs, and the daemon.
struct SidebarDock: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Divider()
            if model.online {
                Button {
                    model.route = .models
                } label: {
                    modelCard
                }
                .buttonStyle(.plain)
                .padding(.horizontal, 12)
                .padding(.bottom, 10)
                .padding(.top, 4)
            } else {
                HStack(spacing: 6) {
                    Circle().fill(Theme.crit).frame(width: 7, height: 7)
                    Text("The daemon is not answering").font(.caption).foregroundStyle(.secondary)
                }
                .padding(12)
            }
        }
        .background(.bar)
    }

    @ViewBuilder
    private var modelCard: some View {
        let p = model.mainProvider
        let speed = model.speed(of: p)
        HStack(spacing: 9) {
            Circle()
                .fill(p == nil ? Color.secondary : p!.isUp || p!.state == "remote" ? Theme.good : p!.state == "starting" ? Theme.warn : Color.secondary.opacity(0.5))
                .frame(width: 8, height: 8)
            VStack(alignment: .leading, spacing: 1) {
                Text(p?.title ?? "No model yet").font(.callout.weight(.medium)).lineLimit(1)
                Text(line2(p, speed.writing)).font(.caption).foregroundStyle(.secondary).lineLimit(1)
            }
            Spacer(minLength: 4)
            if p?.isUp == true {
                Sparkline(values: model.samples.suffix(24).map { $0.writing ?? 0 }, color: Theme.ion, bars: true)
                    .frame(width: 44, height: 16)
            }
        }
        .contentShape(Rectangle())
        .help("Models (⌘2)")
    }

    private func line2(_ p: Provider?, _ writing: Double?) -> String {
        guard let p else { return "Choose one in Models" }
        if let d = p.download, d.isRunning { return "downloading · " + Fmt.percent(d.fraction) }
        let others = model.providers.filter { $0.isUp && $0.name != p.name }.count
        let state = p.isUp ? (Fmt.speed(writing) ?? p.standing) : p.standing
        return p.name + " · " + state + (others > 0 ? " · \(others) more" : "")
    }
}

// MARK: - Offline

/// Shown when no daemon answers: say so, and offer the way on.
struct OfflineView: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        VStack(spacing: 18) {
            BrandMark(size: 64)
            Text("The daemon is not running").font(.title.weight(.semibold))
            Text("Groundstop's daemon starts and watches your sandboxes. This app is a window onto it, and it looked for it at:")
                .foregroundStyle(.secondary)
                .multilineTextAlignment(.center)
                .frame(maxWidth: 460)
            PathLine(path: Paths.socket)
            if !model.offlineReason.isEmpty {
                Text(model.offlineReason).font(.caption).foregroundStyle(.tertiary).multilineTextAlignment(.center).frame(maxWidth: 460)
            }
            HStack {
                Button("Set Up Groundstop…") { model.showGuide = true }
                    .buttonStyle(.borderedProminent)
                    .controlSize(.large)
                Button("Try Again") { Task { await model.refresh() } }
                    .controlSize(.large)
            }
            VStack(spacing: 6) {
                Text("Or start it from a terminal:").font(.caption).foregroundStyle(.secondary)
                CommandLine_("groundstop start").frame(maxWidth: 260)
            }
            .padding(.top, 6)
        }
        .padding(40)
    }
}

// MARK: - Toasts

struct ToastStack: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        VStack(spacing: 8) {
            ForEach(model.toasts) { toast in
                HStack(spacing: 8) {
                    Image(systemName: toast.isError ? "exclamationmark.triangle.fill" : "checkmark.circle.fill")
                        .foregroundStyle(toast.isError ? Theme.crit : Theme.good)
                    Text(toast.text).font(.callout).lineLimit(4).textSelection(.enabled)
                }
                .padding(.horizontal, 14)
                .padding(.vertical, 9)
                .glassEffect(.regular, in: Capsule())
                .transition(.move(edge: .bottom).combined(with: .opacity))
                .onTapGesture { model.toasts.removeAll { $0.id == toast.id } }
            }
        }
        .padding(.bottom, 18)
        .animation(.spring(duration: 0.3), value: model.toasts)
        .frame(maxWidth: 560)
    }
}

// MARK: - Go to, or do

/// ⌘K: every sandbox and every place, by name.
struct PaletteView: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    @State private var query = ""
    @State private var index = 0
    @State private var position = ScrollPosition(edge: .top)
    @FocusState private var focused: Bool

    struct Entry: Identifiable {
        var id: String
        var title: String
        var hint: String
        var icon: String
        var run: () -> Void
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack {
                Image(systemName: "magnifyingglass").foregroundStyle(.secondary)
                TextField("Type a sandbox or an action", text: $query)
                    .textFieldStyle(.plain)
                    .font(.title3)
                    .focused($focused)
                    .onSubmit { pick() }
            }
            .padding(14)
            Divider()
            ScrollView {
                    LazyVStack(spacing: 0) {
                        ForEach(Array(matches.enumerated()), id: \.element.id) { i, entry in
                            HStack(spacing: 10) {
                                Image(systemName: entry.icon).frame(width: 18).foregroundStyle(.secondary)
                                Text(entry.title).lineLimit(1)
                                Spacer()
                                Text(entry.hint).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                            }
                            .padding(.horizontal, 14)
                            .padding(.vertical, 7)
                            .background(i == index ? Theme.ion.opacity(0.18) : .clear)
                            .contentShape(Rectangle())
                            .id(i)
                            .onTapGesture {
                                index = i
                                pick()
                            }
                        }
                        if matches.isEmpty {
                            Text("Nothing matches.").foregroundStyle(.secondary).padding(20)
                        }
                    }
                    .scrollTargetLayout()
            }
            .scrollPosition($position)
            .onChange(of: index) { _, new in if matches.count > 9 { position.scrollTo(id: new) } }
            Divider()
            Text("↑↓ to move · Return to pick · Esc to close").font(.caption).foregroundStyle(.tertiary).padding(8)
        }
        .frame(width: 560, height: 420)
        .onAppear { focused = true }
        .onChange(of: query) { _, _ in index = 0 }
        .onKeyPress(.downArrow) {
            index = min(index + 1, max(0, matches.count - 1))
            return .handled
        }
        .onKeyPress(.upArrow) {
            index = max(index - 1, 0)
            return .handled
        }
    }

    private func pick() {
        guard matches.indices.contains(index) else { return }
        let entry = matches[index]
        dismiss()
        entry.run()
    }

    private var entries: [Entry] {
        var out: [Entry] = [
            Entry(id: "overview", title: "Overview", hint: "⌘1", icon: "square.grid.2x2") { model.route = .overview },
            Entry(id: "new", title: "New sandbox", hint: "⌘N", icon: "plus.circle") { model.route = .newSandbox },
            Entry(id: "models", title: "Models", hint: "⌘2", icon: "cpu") { model.route = .models },
            Entry(id: "memory", title: "Memory", hint: "⌘3", icon: "memorychip") { model.route = .resources },
            Entry(id: "storage", title: "Storage", hint: "⌘4", icon: "internaldrive") { model.route = .storage },
            Entry(id: "guide", title: "Setup guide", hint: "", icon: "map") { model.showGuide = true },
            Entry(id: "web", title: "Open the web app", hint: "", icon: "safari") { Task { await model.openWebApp() } },
        ]
        if case .sandbox(let id) = model.route, let sb = model.sandbox(id) {
            if sb.state == "working" {
                out.append(Entry(id: "abort", title: "Stop the turn", hint: "⌘.", icon: "stop.circle") { Task { await model.abort(sb) } })
            }
            if let a = sb.asks.first {
                out.append(Entry(id: "approve", title: "Approve what it asks", hint: "", icon: "checkmark.shield") { Task { await model.answer(sb, a, approve: true) } })
                out.append(Entry(id: "deny", title: "Deny what it asks", hint: "", icon: "xmark.shield") { Task { await model.answer(sb, a, approve: false) } })
            }
            if sb.isRunning {
                out.append(Entry(id: "collect", title: "Collect changes now", hint: "⇧⌘R", icon: "arrow.triangle.2.circlepath") { Task { await model.collect(sb) } })
                for level in Words.thinkingLevels where level != sb.thinking {
                    out.append(Entry(id: "think-" + level, title: "Thinking: " + Words.thinking(level).label, hint: "", icon: "sparkle") {
                        Task { await model.setThinking(sb, level) }
                    })
                }
                out.append(Entry(id: "stop", title: "Stop the sandbox", hint: "", icon: "power") { Task { await model.stopSandbox(sb) } })
            } else {
                out.append(Entry(id: "start", title: "Start the sandbox", hint: "", icon: "power") { Task { await model.startSandbox(sb) } })
            }
        }
        for sb in model.sandboxes.sorted(by: { ($0.created ?? "") > ($1.created ?? "") }) {
            out.append(Entry(id: "sb-" + sb.id, title: sb.name, hint: sb.group.title + " · " + sb.projectName, icon: Words.net(sb.mode).icon) {
                model.route = .sandbox(sb.id)
            })
        }
        return out
    }

    private var matches: [Entry] {
        let q = query.lowercased().trimmingCharacters(in: .whitespaces)
        guard !q.isEmpty else { return Array(entries.prefix(40)) }
        let scored: [(Entry, Int)] = entries.compactMap { entry in
            let t = entry.title.lowercased()
            if let r = t.range(of: q) { return (entry, 1000 - t.distance(from: t.startIndex, to: r.lowerBound)) }
            // The letters in order, with gaps.
            var at = t.startIndex
            var gaps = 0
            for ch in q {
                guard let found = t[at...].firstIndex(of: ch) else { return nil }
                gaps += t.distance(from: at, to: found)
                at = t.index(after: found)
            }
            return (entry, 500 - gaps)
        }
        return scored.sorted { $0.1 > $1.1 }.prefix(40).map(\.0)
    }
}

struct ShortcutsSheet: View {
    @Environment(\.dismiss) private var dismiss

    private let rows: [(String, String)] = [
        ("⌘K", "Go to a sandbox, or run an action"),
        ("⌘N", "New sandbox"),
        ("⌘1 – ⌘4", "Overview, Models, Memory, Storage"),
        ("⌘[  ⌘]", "Previous or next sandbox"),
        ("Return", "Send the message; Shift-Return for a new line"),
        ("⌘.", "Stop the agent's turn"),
        ("Esc", "Stop the turn, from an empty composer"),
        ("Hold Right ⌥", "Dictate into the composer; let go to transcribe"),
        ("⌘F", "Search the conversation"),
        ("⌥⌘I", "Show or hide a sandbox's details"),
        ("⇧⌘R", "Collect the agent's changes now"),
        ("⌘,", "Settings"),
    ]

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text("Keyboard shortcuts").font(.title2.weight(.semibold))
            Grid(alignment: .leading, horizontalSpacing: 18, verticalSpacing: 8) {
                ForEach(rows, id: \.0) { row in
                    GridRow {
                        Text(row.0).font(Theme.mono).foregroundStyle(.secondary)
                        Text(row.1)
                    }
                }
            }
            HStack {
                Spacer()
                Button("Done") { dismiss() }.keyboardShortcut(.defaultAction)
            }
        }
        .padding(24)
        .frame(width: 520)
    }
}
