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
        .sheet(isPresented: $model.showCleanup) { CleanupView().environment(model) }
        .sheet(item: $model.renameRequest) { RenameSheet(sandbox: $0).environment(model) }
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
    @Environment(Prefs.self) private var prefs
    /// Drawn without the sidebar's glass, for a picture of it (Snapshot).
    var plain = false
    /// Changed at midnight, when what was today's becomes yesterday's.
    @State private var today = Date()

    var body: some View {
        @Bindable var model = model
        let words = model.filter.trimmingCharacters(in: .whitespaces)
        let shown = words.isEmpty ? model.sandboxes : model.sandboxes.filter { SandboxDays.matches($0, words) }
        List(selection: Binding<Route?>(get: { model.route }, set: { if let r = $0 { model.route = r } })) {
            Section {
                Label("Overview", systemImage: "square.grid.2x2").tag(Route.overview)
                SidebarModelsRow().tag(Route.models)
                SidebarMemoryRow().tag(Route.resources)
                SidebarStorageRow().tag(Route.storage)
                Label("New sandbox", systemImage: "plus.circle").tag(Route.newSandbox)
            }
            ForEach(SandboxDays.grouped(shown, now: max(today, Date())), id: \.days) { days, rows in
                // A filter looks everywhere, closed headings too.
                let closed = words.isEmpty && prefs.closedDays.contains(days.rawValue)
                Section {
                    // A closed heading still shows the sandbox that is open, so
                    // that the selection is never out of sight.
                    ForEach(closed ? rows.filter { model.route == .sandbox($0.id) } : rows) { sb in
                        SandboxRow(sandbox: sb, unread: model.unread.contains(sb.id))
                            .tag(Route.sandbox(sb.id))
                            .contextMenu { SandboxMenu(sandbox: sb) }
                    }
                } header: {
                    DaysHeader(title: days.title, count: rows.count, closed: closed, cleanUp: days == .older ? { model.showCleanup = true } : nil) {
                        withAnimation(.easeOut(duration: 0.18)) { prefs.toggleDays(days) }
                    }
                }
            }
            if model.online && model.sandboxes.isEmpty {
                Text("Sandboxes you start appear here, the last used first.")
                    .font(.callout)
                    .foregroundStyle(.secondary)
                    .padding(.vertical, 6)
            } else if shown.isEmpty, !words.isEmpty {
                Text("No sandbox matches “\(words)”.").font(.callout).foregroundStyle(.secondary).padding(.vertical, 6)
            }
        }
        .searchable(text: $model.filter, placement: .sidebar, prompt: "Filter sandboxes")
        .modifier(SidebarStyle(plain: plain))
        .onReceive(NotificationCenter.default.publisher(for: .NSCalendarDayChanged).receive(on: DispatchQueue.main)) { _ in today = Date() }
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

/// A heading over the sandboxes of some days. All of it opens and closes them.
private struct DaysHeader: View {
    var title: String
    var count: Int
    var closed: Bool
    /// Offers to remove unused sandboxes, on the heading that has them.
    var cleanUp: (() -> Void)?
    var toggle: () -> Void

    var body: some View {
        HStack(spacing: 8) {
            Button(action: toggle) {
                HStack(spacing: 5) {
                    Text(title)
                    Image(systemName: "chevron.right")
                        .font(.system(size: 9, weight: .bold))
                        .foregroundStyle(.tertiary)
                        .rotationEffect(.degrees(closed ? 0 : 90))
                    Spacer()
                }
                .contentShape(Rectangle())
            }
            .help(closed ? "Show these sandboxes" : "Hide these sandboxes")
            .accessibilityLabel("\(title), \(Fmt.plural(count, "sandbox", "sandboxes"))")
            .accessibilityValue(closed ? "closed" : "open")
            if let cleanUp {
                Button("Clean up", action: cleanUp)
                    .font(.caption)
                    .foregroundStyle(Theme.ion)
                    .help("Remove several sandboxes you no longer use")
            }
            Text("\(count)").foregroundStyle(.tertiary).monospacedDigit()
        }
        .buttonStyle(.plain)
        .padding(.trailing, 12)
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
        let use = model.memoryUse
        let total = use.total, used = use.used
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
        let (free, total) = model.diskSpace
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
    @Environment(AppModel.self) private var model
    var sandbox: Sandbox
    var unread: Bool

    var body: some View {
        HStack(spacing: 8) {
            SealGlyph(mode: sandbox.mode, state: sandbox.isRunning ? sandbox.state : (sandbox.state == "failed" ? "failed" : "stopped"), size: 15)
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 5) {
                    Text(sandbox.name)
                        .lineLimit(1)
                        .fontWeight(unread ? .semibold : .regular)
                        .foregroundStyle(sandbox.isRunning || unread ? .primary : .secondary)
                    if sandbox.onHost { HostMark(size: 10) }
                    if unread { Circle().fill(Theme.ion).frame(width: 6, height: 6).accessibilityLabel("New activity") }
                }
                HStack(spacing: 5) {
                    StateDot(sandbox: sandbox)
                    Text(verbatim: line).lineLimit(1)
                }
                .font(.caption)
                .foregroundStyle(tone)
            }
            Spacer(minLength: 4)
            // Read again each minute: a list that does not change still ages.
            TimelineView(.everyMinute) { now in
                Text(Fmt.ago(sandbox.used, now: now.date)).font(.caption).foregroundStyle(.tertiary).monospacedDigit()
            }
        }
        .padding(.vertical, 2)
        .help("\(sandbox.name)\(sandbox.onHost ? "\n" + HostWords.mark : "")\n\(sandbox.stateText)\n\(sandbox.project ?? "")\nLast used \(Fmt.dateTime(sandbox.used))\nStarted \(Fmt.dateTime(sandbox.created))")
    }

    /// Its state in a word, then what it is at, or the folder it works in. A
    /// folder Groundstop made for it only repeats its name, and is left out.
    private var line: String {
        let more = sandbox.doing ?? (model.isScratch(sandbox) ? "" : sandbox.projectName)
        // A question says "asks: …" itself.
        if sandbox.needsYou, !sandbox.asks.isEmpty, !more.isEmpty { return more.prefix(1).uppercased() + more.dropFirst() }
        return more.isEmpty ? sandbox.stateWord : sandbox.stateWord + " · " + more
    }

    private var tone: AnyShapeStyle {
        if sandbox.needsYou { return AnyShapeStyle(Theme.warn) }
        if sandbox.state == "failed" { return AnyShapeStyle(Theme.crit) }
        return AnyShapeStyle(sandbox.isRunning ? .secondary : .tertiary)
    }
}

/// Runs or has ended: filled while it runs (amber when it waits for the user),
/// red when it failed, an empty ring once it has ended.
struct StateDot: View {
    var sandbox: Sandbox

    var body: some View {
        Group {
            if sandbox.state == "failed" {
                Circle().fill(Theme.crit)
            } else if sandbox.isRunning {
                Circle().fill(sandbox.needsYou ? Theme.warn : Theme.good)
            } else {
                Circle().strokeBorder(Color.secondary.opacity(0.7), lineWidth: 1)
            }
        }
        .frame(width: 6, height: 6)
        .accessibilityHidden(true)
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
        Button("Rename…") { model.renameRequest = sandbox }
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
            Entry(id: "cleanup", title: "Clean up sandboxes", hint: "", icon: "trash") { model.showCleanup = true },
            Entry(id: "guide", title: "Setup guide", hint: "", icon: "map") { model.showGuide = true },
            Entry(id: "web", title: "Open the web app", hint: "", icon: "safari") { Task { await model.openWebApp() } },
        ]
        if case .sandbox(let id) = model.route, let sb = model.sandbox(id) {
            out.append(Entry(id: "rename", title: "Rename this sandbox", hint: "", icon: "pencil") { model.renameRequest = sb })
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
        for sb in SandboxDays.latestFirst(model.sandboxes) {
            out.append(Entry(id: "sb-" + sb.id, title: sb.name, hint: sb.stateWord + (model.isScratch(sb) ? "" : " · " + sb.projectName), icon: Words.net(sb.mode).icon) {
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
