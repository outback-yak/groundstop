import AppKit
import SwiftUI

/// One sandbox: its conversation, the composer, and its details beside it.
struct SandboxView: View {
    @Environment(AppModel.self) private var model
    @Environment(Prefs.self) private var prefs
    var id: String

    @State private var session: SandboxSession?
    @State private var renaming = false
    @State private var reviewing = false
    @State private var query = ""
    @State private var searching = false
    @State private var matchIndex = 0

    var body: some View {
        @Bindable var prefs = prefs
        Group {
            if let session, let sb = model.sandbox(id) ?? session.detail, !session.missing {
                content(sb, session)
                    .inspector(isPresented: $prefs.inspectorOpen) {
                        InspectorView(sandbox: sb, session: session, reviewing: $reviewing)
                            .inspectorColumnWidth(min: 300, ideal: 370, max: 560)
                            // The toggle belongs to the details: it sits above them,
                            // at the trailing edge, and stays there when they close.
                            .toolbar {
                                Spacer()
                                Button {
                                    prefs.inspectorOpen.toggle()
                                } label: {
                                    Label("Details", systemImage: "sidebar.trailing")
                                }
                                .help("Show or hide details (⌥⌘I)")
                            }
                    }
                    .navigationTitle(sb.name)
                    .navigationSubtitle(subtitle(sb))
                    .toolbar { toolbar(sb, session) }
                    .sheet(isPresented: $renaming) { RenameSheet(sandbox: sb) }
                    .sheet(isPresented: $reviewing) {
                        ReviewSheet(sandbox: sb, session: session).environment(model)
                    }
            } else if session?.missing == true || (model.loadedOnce && model.sandbox(id) == nil && session?.detail == nil) {
                ContentUnavailableView {
                    Label("This sandbox no longer exists", systemImage: "questionmark.square.dashed")
                } description: {
                    Text("It was removed, here or from the command line.")
                } actions: {
                    Button("Back to the Overview") { model.route = .overview }
                }
            } else {
                ProgressView().controlSize(.small)
            }
        }
        .task(id: id) {
            let s = model.session(for: id)
            session = s
            s.open()
            await s.loadDetail()
            model.markSeen(id)
            if model.reviewRequest == id {
                model.reviewRequest = nil
                reviewing = true
            }
        }
        .onChange(of: model.reviewRequest) { _, new in
            if new == id {
                model.reviewRequest = nil
                reviewing = true
            }
        }
        .onDisappear { session?.close() }
    }

    private func content(_ sb: Sandbox, _ session: SandboxSession) -> some View {
        VStack(spacing: 0) {
            // The sandbox's own warnings and the daemon's are often the same words.
            let warnings = ((sb.warnings ?? []) + (model.version?.warnings ?? [])).reduce(into: [String]()) { if !$0.contains($1) { $0.append($1) } }
            ConversationView(sandbox: sb, session: session, query: $query, matchIndex: $matchIndex, searching: $searching, reviewing: $reviewing)
                // Warnings sit over the top of the conversation, which scrolls under them.
                .safeAreaInset(edge: .top, spacing: 0) {
                    if !warnings.isEmpty || sb.onHost {
                        VStack(spacing: 6) {
                            // Always first, and never scrolled away: it is not a sandbox.
                            if sb.onHost { HostBanner(sandbox: sb) }
                            ForEach(warnings, id: \.self) { Banner($0, compact: true) }
                        }
                            .padding(.horizontal, 16)
                            .padding(.vertical, 8)
                            .background(.bar)
                    }
                }
            if sb.isRunning, sb.approval_mode == "ask", let ask = sb.asks.first {
                ApprovalDock(sandbox: sb, approval: ask)
            }
            if sb.isRunning {
                MessageComposer(sandbox: sb, session: session)
            } else {
                OffCard(sandbox: sb)
            }
        }
        .background(.background)
    }

    /// Its state and its model, under its name: which model answers stays in view.
    private func subtitle(_ sb: Sandbox) -> String {
        let name: String? = sb.providerName
        let title: String? = model.provider(named: name)?.title ?? name
        guard let title else { return sb.stateText }
        return sb.stateText + " · " + title
    }

    @ToolbarContentBuilder
    private func toolbar(_ sb: Sandbox, _ session: SandboxSession) -> some ToolbarContent {
        ToolbarItemGroup {
            let usage = session.usageNow ?? sb.usage
            Button {
                show("seal")
            } label: {
                HStack(spacing: 5) {
                    Image(systemName: Words.net(sb.mode).icon).foregroundStyle(Theme.net(sb.mode))
                    Text(Words.net(sb.mode).label)
                    if let b = sb.network?.blocked, b > 0 {
                        Text("\(b)").font(.caption2.weight(.bold)).padding(.horizontal, 5).background(Theme.crit.opacity(0.2), in: Capsule()).foregroundStyle(Theme.crit)
                    }
                }
            }
            .help(sb.onHost ? Words.net(sb.mode).short + " " + HostWords.mark + "." : "\(Words.net(sb.mode).short) \(sb.network?.blocked ?? 0) blocked at the seal.")

            if sb.pending > 0 || (sb.changes?.held ?? 0) > 0 || (sb.changes?.conflicts ?? 0) > 0 {
                Button {
                    show("files")
                } label: {
                    HStack(spacing: 5) {
                        Image(systemName: "doc.on.doc")
                        Text(sb.pending > 0 ? Fmt.plural(sb.pending, "change") : "Files")
                        let flagged = (sb.changes?.held ?? 0) + (sb.changes?.conflicts ?? 0)
                        if flagged > 0 {
                            Text("\(flagged)").font(.caption2.weight(.bold)).padding(.horizontal, 5).background(Theme.warn.opacity(0.25), in: Capsule()).foregroundStyle(Theme.warn)
                        }
                    }
                }
                .help("Changes waiting for your review")
            }

            Button {
                show("agent")
            } label: {
                HStack(spacing: 5) {
                    ContextRing(fraction: usage?.contextFraction, size: 14)
                    Text((usage?.estimated == true ? "≈" : "") + Fmt.percent(usage?.contextFraction)).monospacedDigit()
                    if sb.state == "working", let s = Fmt.speed(usage?.output_per_second) { Text(s).foregroundStyle(.secondary) }
                }
            }
            .help("Context: \(usage?.estimated == true ? "about " : "")\(Fmt.int(usage?.context_tokens)) of \(Fmt.int(usage?.context_window)) tokens, as the agent reports")
        }
        ToolbarItemGroup {
            Menu {
                Button("Stop the Turn") { Task { await model.abort(sb) } }.disabled(sb.state != "working")
                // On this computer the agent works in the folder itself: nothing to collect.
                if !sb.onHost {
                    Button("Collect Changes Now") { Task { await model.collect(sb) } }.disabled(!sb.isRunning)
                }
                Button("Copy the Sandbox ID") { Clipboard.copy(sb.id) }
                Button("Rename…") { renaming = true }
                Button("Open in the Web App") { Task { await model.openWebApp(sandbox: sb.id) } }
                Divider()
                if sb.isRunning {
                    Button("Stop the Sandbox") { Task { await model.stopSandbox(sb) } }
                } else {
                    Button("Start the Sandbox") { Task { await model.startSandbox(sb) } }
                }
                Button("Remove…", role: .destructive) { Task { await model.removeSandbox(sb) } }.disabled(sb.isRunning)
            } label: {
                Label("More", systemImage: "ellipsis.circle")
            }
            .menuIndicator(.hidden)
            .help("More: stop, rename, remove")
            Button {
                searching.toggle()
                if !searching { query = "" }
            } label: {
                Label("Search", systemImage: "magnifyingglass")
            }
            .keyboardShortcut("f", modifiers: .command)
            .help("Search the conversation (⌘F)")
        }
    }

    private func show(_ tab: String) {
        if prefs.inspectorOpen, prefs.inspectorTab == tab {
            prefs.inspectorOpen = false
        } else {
            prefs.inspectorTab = tab
            prefs.inspectorOpen = true
        }
    }
}

// MARK: - The conversation

struct ConversationView: View {
    @Environment(AppModel.self) private var model
    @Environment(Prefs.self) private var prefs
    var sandbox: Sandbox
    var session: SandboxSession
    @Binding var query: String
    @Binding var matchIndex: Int
    @Binding var searching: Bool
    @Binding var reviewing: Bool

    @State private var expanded: Set<Int> = []
    @State private var atBottom = true
    /// Whether there is more than fits: only then is there anything to scroll.
    @State private var overflows = false
    @State private var position = ScrollPosition(edge: .bottom)

    var body: some View {
        let hits = matches
        ScrollView {
                LazyVStack(alignment: .leading, spacing: 14) {
                    if session.hasEarlier {
                        HStack {
                            Spacer()
                            Button {
                                let top = session.items.first?.id
                                Task {
                                    await session.loadEarlier()
                                    // Stay on what was being read: the earlier part goes above it.
                                    if let top { position.scrollTo(id: top, anchor: .top) }
                                }
                            } label: {
                                if session.loadingEarlier {
                                    ProgressView().controlSize(.small)
                                } else {
                                    Label("Show earlier activity", systemImage: "arrow.up.to.line")
                                }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(.small)
                            .disabled(session.loadingEarlier)
                            .help("This conversation opened at its latest messages. Read the stretch before them.")
                            Spacer()
                        }
                        .padding(.bottom, 4)
                    }
                    ForEach(session.items) { item in
                        ItemView(
                            item: item, expanded: $expanded, highlight: hits.isEmpty ? nil : hits[matchIndex % hits.count],
                            onReview: { reviewing = true }, pendingSet: session.changes?.n)
                            .id(item.id)
                    }
                    LiveView(session: session)
                    TailView(sandbox: sandbox, session: session)
                    Color.clear.frame(height: 1).id("tail")
                }
                .scrollTargetLayout()
                .padding(.horizontal, 28)
                .padding(.vertical, 18)
                .frame(maxWidth: 900, alignment: .leading)
                .frame(maxWidth: .infinity)
            }
            .defaultScrollAnchor(.bottom)
            .scrollPosition($position)
            // Room for the find bar, so that a match at the very top shows under it.
            .contentMargins(.top, searching ? 58 : 0, for: .scrollContent)
            .onScrollGeometryChange(for: ScrollSpot.self) { geo in
                ScrollSpot(
                    height: geo.contentSize.height, container: geo.containerSize.height, offset: geo.contentOffset.y,
                    nearEnd: geo.contentOffset.y + geo.containerSize.height >= geo.contentSize.height - 80)
            } action: { old, new in
                // Content that grows, or a window that changes size, under a view
                // that follows is not the user scrolling away: only a move with
                // both unchanged is.
                let sameSize = abs(old.height - new.height) < 1 && abs(old.container - new.container) < 1
                overflows = new.height > new.container + 1
                if sameSize, session.settled {
                    if abs(old.offset - new.offset) > 0.5 { atBottom = new.nearEnd }
                } else if atBottom, !new.nearEnd {
                    toEnd()
                }
            }
            .onChange(of: session.items.last?.id) { _, _ in if atBottom { toEnd() } }
            .onChange(of: session.items.count) { _, _ in if atBottom { toEnd() } }
            .onChange(of: session.settled) { _, _ in
                // A conversation opens at its latest message.
                atBottom = true
                toEnd()
                Task {
                    try? await Task.sleep(for: .milliseconds(150))
                    toEnd()
                }
            }
            .onChange(of: session.live.text.count) { _, _ in if atBottom { toEnd() } }
            .onChange(of: session.live.thinking.count) { _, _ in if atBottom { toEnd() } }
            .onChange(of: matchIndex) { _, _ in jump(hits) }
            .onChange(of: query) { _, _ in jump(matches) }
            .overlay(alignment: .bottom) {
                if !atBottom, overflows {
                    Button {
                        atBottom = true
                        withAnimation { position.scrollTo(edge: .bottom) }
                    } label: {
                        Label("Latest", systemImage: "arrow.down").font(.callout).padding(.horizontal, 12).padding(.vertical, 6)
                    }
                    .buttonStyle(.plain)
                    .glassEffect(.regular.interactive(), in: Capsule())
                    .padding(.bottom, 10)
                }
            }
            .overlay(alignment: .top) {
                if searching {
                    FindBar(
                        query: $query,
                        status: query.count < 2 ? "" : hits.isEmpty ? "No matches" : "\(matchIndex % hits.count + 1) of \(hits.count)",
                        next: { matchIndex += 1 },
                        previous: { matchIndex = max(0, matchIndex + max(hits.count, 1) - 1) },
                        close: {
                            searching = false
                            query = ""
                        })
                        .padding(.top, 10)
                        .transition(.move(edge: .top).combined(with: .opacity))
                }
            }
            .animation(.easeOut(duration: 0.15), value: searching)
    }

    /// To the latest message. This moves the conversation's own scroll view and
    /// nothing else: ScrollViewReader's scrollTo also shifts the window's whole
    /// content on macOS when there is nothing to scroll.
    private func toEnd() {
        guard overflows else { return }
        position.scrollTo(edge: .bottom)
    }

    private func jump(_ hits: [Int]) {
        guard !hits.isEmpty else { return }
        let target = hits[matchIndex % hits.count]
        expanded.insert(target)
        guard overflows, let item = session.items.first(where: { contains($0, id: target) }) else { return }
        atBottom = false
        withAnimation { position.scrollTo(id: item.id, anchor: .center) }
    }

    private func contains(_ item: TimelineItem, id: Int) -> Bool {
        if item.id == id { return true }
        if case .steps(let steps) = item.body { return steps.contains { $0.id == id } }
        return false
    }

    /// The identifiers of the messages and steps that hold the words searched for.
    private var matches: [Int] {
        let q = query.lowercased()
        guard q.count >= 2 else { return [] }
        var out: [Int] = []
        for item in session.items {
            switch item.body {
            case .user(let text, _): if text.lowercased().contains(q) { out.append(item.id) }
            case .agent(let text, _): if text.lowercased().contains(q) { out.append(item.id) }
            case .rule(let text, _): if text.lowercased().contains(q) { out.append(item.id) }
            case .turn: break
            case .steps(let steps):
                for s in steps where s.verb.lowercased().contains(q) || s.object.lowercased().contains(q)
                    || s.details.contains(where: { $0.text.lowercased().contains(q) }) {
                    out.append(s.id)
                }
            }
        }
        return out
    }
}

/// Searching the conversation: a field over its top, the count of matches,
/// and the way to the next and the one before.
private struct FindBar: View {
    @Binding var query: String
    var status: String
    var next: () -> Void
    var previous: () -> Void
    var close: () -> Void
    @FocusState private var focused: Bool

    var body: some View {
        HStack(spacing: 8) {
            Image(systemName: "magnifyingglass").foregroundStyle(.secondary)
            TextField("Search the conversation", text: $query)
                .textFieldStyle(.plain)
                .focused($focused)
                .frame(width: 240)
                .onSubmit { next() }
                .onKeyPress(.escape) {
                    close()
                    return .handled
                }
            if !status.isEmpty { Text(status).font(.caption).foregroundStyle(.secondary).monospacedDigit() }
            Divider().frame(height: 16)
            Button(action: previous) { Image(systemName: "chevron.up") }.help("The match before")
            Button(action: next) { Image(systemName: "chevron.down") }.help("The next match (Return)")
            Button(action: close) { Image(systemName: "xmark") }.help("Done (Esc)")
        }
        .buttonStyle(.plain)
        .padding(.horizontal, 14)
        .padding(.vertical, 8)
        .glassEffect(.regular, in: Capsule())
        .shadow(color: .black.opacity(0.15), radius: 10, y: 4)
        .onAppear { focused = true }
    }
}

private struct ScrollSpot: Equatable {
    var height: CGFloat
    var container: CGFloat
    var offset: CGFloat
    var nearEnd: Bool
}

private struct ItemView: View {
    @Environment(AppModel.self) private var model
    var item: TimelineItem
    @Binding var expanded: Set<Int>
    var highlight: Int?
    var onReview: () -> Void
    var pendingSet: Int?

    @State private var hovering = false

    var body: some View {
        switch item.body {
        case .user(let text, let images):
            HStack {
                Spacer(minLength: 80)
                VStack(alignment: .trailing, spacing: 4) {
                    VStack(alignment: .leading, spacing: 6) {
                        Text(verbatim: text.count > 300_000 ? String(text.prefix(300_000)) + "…" : text)
                            .font(.system(size: Theme.textSize))
                            .textSelection(.enabled)
                            .lineSpacing(3)
                        if images > 0 {
                            Label(Fmt.plural(images, "image"), systemImage: "photo").font(.caption).foregroundStyle(.secondary)
                        }
                    }
                    .padding(.horizontal, 13)
                    .padding(.vertical, 9)
                    .background(Theme.ion.opacity(0.14), in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                    .overlay(highlightRing(item.id, radius: 14))
                    Text(Fmt.clock(item.time)).font(.caption2).foregroundStyle(.tertiary)
                }
            }
        case .agent(let text, let truncated):
            VStack(alignment: .leading, spacing: 5) {
                MarkdownView(text: text)
                if truncated { Text("This message was cut short.").font(.caption).foregroundStyle(Theme.warn) }
                HStack(spacing: 8) {
                    Text(Fmt.clock(item.time)).font(.caption2).foregroundStyle(.tertiary)
                    CopyButton(text: text, help: "Copy the message")
                }
                .opacity(hovering ? 1 : 0)
            }
            .padding(6)
            .overlay(highlightRing(item.id, radius: 8))
            .onHover { hovering = $0 }
        case .steps(let steps):
            VStack(alignment: .leading, spacing: 1) {
                ForEach(steps) { step in
                    StepRow(
                        step: step, open: expanded.contains(step.id), highlighted: highlight == step.id,
                        toggle: { if expanded.contains(step.id) { expanded.remove(step.id) } else { expanded.insert(step.id) } },
                        onReview: step.changeSet != nil && step.changeSet == pendingSet ? onReview : nil)
                }
            }
            .padding(.leading, 2)
        case .turn(let t):
            TurnFooter(turn: t)
        case .rule(let text, let tone):
            RuleLine(text: text, tone: tone)
        }
    }

    @ViewBuilder
    private func highlightRing(_ id: Int, radius: CGFloat) -> some View {
        if highlight == id {
            RoundedRectangle(cornerRadius: radius, style: .continuous).strokeBorder(Theme.sun, lineWidth: 2)
        }
    }
}

/// One thing the agent did: an icon, the host's words for it, the guest's own
/// words in the monospaced face, and what opens under it.
private struct StepRow: View {
    var step: Step
    var open: Bool
    var highlighted: Bool
    var toggle: () -> Void
    var onReview: (() -> Void)?

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Group {
                    if step.running {
                        ProgressView().controlSize(.mini)
                    } else {
                        Image(systemName: step.icon).imageScale(.small)
                    }
                }
                .frame(width: 16)
                .foregroundStyle(step.tone.color)
                Text(step.verb)
                    .font(.callout)
                    .foregroundStyle(step.tone == .neutral ? AnyShapeStyle(.secondary) : AnyShapeStyle(step.tone.color))
                    .layoutPriority(1)
                    .lineLimit(2)
                if !step.object.isEmpty {
                    Text(verbatim: step.object).font(Theme.monoSmall).foregroundStyle(.primary.opacity(0.8)).lineLimit(1).truncationMode(.tail)
                }
                if step.kind != .network, step.reached + step.blocked > 0 {
                    if step.reached > 0 { Label("\(step.reached)", systemImage: "globe").font(.caption2).foregroundStyle(.tertiary) }
                    if step.blocked > 0 { Label("\(step.blocked)", systemImage: "nosign").font(.caption2).foregroundStyle(Theme.warn) }
                }
                Spacer(minLength: 6)
                if let onReview {
                    Button("Review", action: onReview).controlSize(.mini)
                }
                if !step.meta.isEmpty { Text(step.meta).font(.caption2).foregroundStyle(.tertiary).monospacedDigit() }
                if step.canOpen {
                    Image(systemName: "chevron.right").font(.caption2).foregroundStyle(.tertiary).rotationEffect(.degrees(open ? 90 : 0))
                }
            }
            .padding(.vertical, 3)
            .padding(.horizontal, 6)
            .background(highlighted ? Theme.sun.opacity(0.2) : .clear, in: RoundedRectangle(cornerRadius: 6, style: .continuous))
            .contentShape(Rectangle())
            .onTapGesture { if step.canOpen { toggle() } }
            .help(Fmt.clock(step.time, seconds: true))

            if open {
                VStack(alignment: .leading, spacing: 8) {
                    ForEach(Array(step.details.enumerated()), id: \.offset) { _, d in
                        if !d.label.hasPrefix("Input, as received") || step.details.count == 1 || d.label.contains("not complete") {
                            VStack(alignment: .leading, spacing: 3) {
                                if !d.label.isEmpty { Text(d.label).font(.caption).foregroundStyle(.secondary) }
                                DetailText(text: d.text)
                            }
                        }
                    }
                    if step.running, step.kind == .tool { Text("Running…").font(.caption).foregroundStyle(.secondary) }
                    if !step.requests.isEmpty {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("Network · \(Fmt.plural(step.reached + step.blocked, "request"))" + (step.reached + step.blocked > step.requests.count ? ", latest \(step.requests.count) below" : ""))
                                .font(.caption)
                                .foregroundStyle(.secondary)
                            ForEach(Array(step.requests.enumerated()), id: \.offset) { _, r in
                                HStack(alignment: .firstTextBaseline, spacing: 6) {
                                    Image(systemName: r.allowed ? "globe" : "nosign").imageScale(.small).foregroundStyle(r.allowed ? AnyShapeStyle(.tertiary) : AnyShapeStyle(Theme.crit))
                                    Text(verbatim: r.method + " " + r.url + (r.reason.isEmpty ? "" : " · " + r.reason))
                                        .font(Theme.monoSmall)
                                        .lineLimit(1)
                                        .truncationMode(.middle)
                                        .textSelection(.enabled)
                                }
                            }
                        }
                    }
                }
                .padding(.leading, 30)
                .padding(.trailing, 6)
                .padding(.bottom, 6)
            }
        }
    }
}

/// Text of the guest's under a step: as it is, cut where it gets long.
private struct DetailText: View {
    var text: String
    @State private var all = false

    var body: some View {
        let limit = 20_000
        let shown = all || text.count <= limit ? text : String(text.prefix(limit))
        VStack(alignment: .leading, spacing: 4) {
            ScrollView(.horizontal, showsIndicators: false) {
                Text(verbatim: shown.isEmpty ? "(nothing)" : shown)
                    .font(Theme.monoSmall)
                    .textSelection(.enabled)
                    .padding(8)
                    .fixedSize(horizontal: true, vertical: true)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Color.primary.opacity(0.045), in: RoundedRectangle(cornerRadius: 7, style: .continuous))
            if text.count > limit, !all {
                Button("Show the remaining \(text.count - limit) characters") { all = true }.buttonStyle(.link).font(.caption)
            }
        }
    }
}

private struct TurnFooter: View {
    var turn: TurnSummary

    var body: some View {
        HStack(spacing: 8) {
            Image(systemName: turn.aborted ? "stop.circle" : "clock").imageScale(.small)
            Text(turn.aborted ? "Stopped by you after \(Fmt.duration(ms: turn.ms))" : "Turn took \(Fmt.duration(ms: turn.ms))")
            Text(parts).foregroundStyle(.tertiary)
            Spacer()
        }
        .font(.caption)
        .foregroundStyle(.secondary)
        .help("What the agent reports. Writing: output tokens over the time the model spent writing them. Thinking: thinking tokens over the time spent thinking. Reading: prompt tokens the server had not cached, over the time to the first token.")
    }

    private var parts: String {
        var p: [String] = []
        if let i = turn.input { p.append(Fmt.compact(i) + " in") }
        if let o = turn.output {
            p.append(Fmt.compact(o) + " out" + ((turn.reasoning ?? 0) > 0 ? " (\(Fmt.compact(turn.reasoning)) thinking)" : ""))
        }
        if let c = turn.cached, c > 0 { p.append(Fmt.compact(c) + " cached") }
        if let s = Fmt.speed(turn.writing) { p.append(s + " writing") }
        if let s = Fmt.speed(turn.thinking) { p.append(s + " thinking") }
        if let s = Fmt.speed(turn.reading) { p.append(s + " reading") }
        if let c = turn.context { p.append("context " + Fmt.percent(c)) }
        return p.joined(separator: " · ")
    }
}

struct RuleLine: View {
    var text: String
    var tone: Tone

    var body: some View {
        HStack(spacing: 10) {
            VStack { Divider() }
            Text(text).font(.caption).foregroundStyle(tone == .neutral ? AnyShapeStyle(.secondary) : AnyShapeStyle(tone.color)).lineLimit(2)
            VStack { Divider() }
        }
        .padding(.vertical, 2)
    }
}

/// What the agent is writing right now. It is replaced by the finished piece
/// when the event log has it.
private struct LiveView: View {
    @Environment(Prefs.self) private var prefs
    var session: SandboxSession

    var body: some View {
        let live = session.live
        if !live.thinking.isEmpty {
            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 8) {
                    Image(systemName: "sparkle").imageScale(.small).foregroundStyle(Theme.ion).symbolEffect(.pulse)
                    TimelineView(.periodic(from: .now, by: 1)) { _ in
                        Text("Thinking " + Fmt.elapsed(Date().timeIntervalSince(live.thinkingSince ?? Date()))
                            + (live.thinkingTokens > 0 ? " · " + Fmt.tokens(live.thinkingTokens) : ""))
                            .font(.callout)
                            .foregroundStyle(.secondary)
                    }
                    if !prefs.thinkingExpanded {
                        Text(verbatim: preview(live.thinking)).font(Theme.monoSmall).foregroundStyle(.tertiary).lineLimit(1)
                    }
                    Spacer()
                    Image(systemName: "chevron.right").font(.caption2).foregroundStyle(.tertiary).rotationEffect(.degrees(prefs.thinkingExpanded ? 90 : 0))
                }
                .contentShape(Rectangle())
                .onTapGesture { prefs.thinkingExpanded.toggle() }
                if prefs.thinkingExpanded {
                    Text(verbatim: String(live.thinking.suffix(60_000)))
                        .font(Theme.monoSmall)
                        .foregroundStyle(.secondary)
                        .textSelection(.enabled)
                        .padding(.leading, 24)
                }
            }
            .padding(.horizontal, 8)
        }
        if !live.text.isEmpty {
            VStack(alignment: .leading) {
                if live.text.count < 40_000 {
                    MarkdownView(text: live.text)
                } else {
                    Text(verbatim: live.text).textSelection(.enabled)
                }
            }
            .padding(6)
        }
    }

    /// The line before the one being written: the last finished thought.
    private func preview(_ thinking: String) -> String {
        let lines = thinking.split(whereSeparator: \.isNewline).suffix(2)
        return String(lines.first ?? "")
    }
}

/// Below the last item: what the sandbox is doing now.
private struct TailView: View {
    @Environment(AppModel.self) private var model
    var sandbox: Sandbox
    var session: SandboxSession

    var body: some View {
        let working = sandbox.isRunning && (sandbox.state == "working" || session.agentState == "working")
        if !session.connected, session.settled {
            Label("The live connection dropped. Reconnecting…", systemImage: "wifi.slash").font(.callout).foregroundStyle(Theme.warn)
        } else if sandbox.state == "starting" {
            HStack(spacing: 8) {
                SealGlyph(mode: sandbox.mode, state: "starting", size: 16)
                Text("Starting the sandbox").foregroundStyle(.secondary)
            }
        } else if working {
            HStack(spacing: 9) {
                SealGlyph(mode: sandbox.mode, state: "working", size: 16)
                Text(verbatim: activity).foregroundStyle(.secondary).lineLimit(1)
                TimelineView(.periodic(from: .now, by: 1)) { _ in
                    if let since = session.workingSince {
                        Text(Fmt.elapsed(Date().timeIntervalSince(since))).monospacedDigit().foregroundStyle(.tertiary)
                    }
                }
                Button("Stop turn") { Task { await model.abort(sandbox) } }.controlSize(.small)
            }
            .font(.callout)
        } else if sandbox.isRunning, sandbox.state == "waiting" {
            Label(sandbox.asks.isEmpty ? "Waiting (agent says)" : "Waiting for your answer", systemImage: "hourglass")
                .font(.callout)
                .foregroundStyle(Theme.warn)
        } else if sandbox.isRunning, session.settled, session.items.allSatisfy({ if case .rule = $0.body { return true } else { return false } }) {
            VStack(spacing: 10) {
                SealGlyph(mode: sandbox.mode, state: "idle", size: 44)
                Text("\(sandbox.name) is ready").font(.title2.weight(.semibold))
                Text(sandbox.onHost
                    ? "It runs on this computer, not in a sandbox, with your rights. It works in its folder itself: what it changes lands there at once, and nothing it does is logged or held for review. Say what it should do below."
                    : "It can reach \(Words.net(sandbox.mode).short.prefix(1).lowercased() + Words.net(sandbox.mode).short.dropFirst()) Every request outside the model is logged. Say what it should do below.")
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
                    .frame(maxWidth: 440)
            }
            .frame(maxWidth: .infinity)
            .padding(.vertical, 60)
        }
    }

    private var activity: String {
        if !session.live.text.isEmpty { return "Writing" }
        let a = session.live.activity.isEmpty ? (sandbox.activity ?? "") : session.live.activity
        return a.isEmpty ? "Working" : a
    }
}

// MARK: - Answering and writing

/// A question of the agent's that waits: the prompt in its own words, and the
/// two answers. Nothing but these buttons answers it.
struct ApprovalDock: View {
    @Environment(AppModel.self) private var model
    var sandbox: Sandbox
    var approval: Approval

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Label("\(sandbox.name) asks", systemImage: "shield.lefthalf.filled").font(.headline).foregroundStyle(Theme.warn)
                Text("asked " + Fmt.agoLong(approval.asked)).font(.caption).foregroundStyle(.secondary)
                Spacer()
                if sandbox.asks.count > 1 { Text("\(sandbox.asks.count - 1) more waiting.").font(.caption).foregroundStyle(.secondary) }
            }
            ScrollView {
                Text(verbatim: (approval.prompt ?? "").isEmpty ? "(no words given)" : String(approval.prompt!.prefix(8000)))
                    .font(Theme.mono)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            // As tall as the question, up to a few lines; a longer one scrolls.
            .frame(maxHeight: 160)
            .fixedSize(horizontal: false, vertical: true)
            HStack {
                Button("Approve everything from now on") { Task { await model.setApprovals(sandbox, "auto") } }.buttonStyle(.link)
                Spacer()
                Button("Deny") { Task { await model.answer(sandbox, approval, approve: false) } }.controlSize(.large)
                Button("Approve") { Task { await model.answer(sandbox, approval, approve: true) } }
                    .buttonStyle(.borderedProminent)
                    .controlSize(.large)
            }
        }
        .padding(14)
        .background(Theme.warn.opacity(0.1))
        .overlay(alignment: .top) { Divider() }
    }
}

struct MessageComposer: View {
    @Environment(AppModel.self) private var model
    var sandbox: Sandbox
    var session: SandboxSession

    var body: some View {
        @Bindable var session = session
        let working = sandbox.state == "working"
        let empty = session.draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && session.attachments.isEmpty
        VStack(alignment: .leading, spacing: 4) {
        VStack(alignment: .leading, spacing: 8) {
            AttachmentTray(attachments: $session.attachments, note: "sent with the message")
            ComposerField(
                text: $session.draft, attachments: $session.attachments,
                placeholder: sandbox.state == "starting" ? "Starting…" : working ? "Add a follow-up; it reads it after the current step" : "Message the agent",
                onSubmit: { send() },
                onEscape: {
                    // Esc in an empty composer ends the turn.
                    guard working, empty else { return false }
                    Task { await model.abort(sandbox) }
                    return true
                })
            HStack(spacing: 4) {
                Button {
                    for p in ImageIntake.add(urls: ImageIntake.choose(), to: &session.attachments) { model.toast(p, error: true) }
                } label: {
                    BarIcon("paperclip").frame(width: 32, height: 30).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .help("Attach images (or paste, or drop them here)")
                ApprovalsMenu(mode: sandbox.approval_mode ?? "auto") { mode in Task { await model.setApprovals(sandbox, mode) } }
                Text(hint(working)).font(.caption).foregroundStyle(.tertiary).lineLimit(1).padding(.leading, 6)
                Spacer()
                DictationButton()
                if working && empty {
                    Button {
                        Task { await model.abort(sandbox) }
                    } label: {
                        Image(systemName: "stop.fill").font(.system(size: 11, weight: .bold)).frame(width: 22, height: 22)
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(Theme.crit)
                    .clipShape(Circle())
                    .help("Stop the turn (Esc)")
                } else {
                    Button {
                        send()
                    } label: {
                        if session.sending {
                            ProgressView().controlSize(.small).frame(width: 22, height: 22)
                        } else {
                            Image(systemName: "arrow.up").font(.system(size: 13, weight: .bold)).frame(width: 22, height: 22)
                        }
                    }
                    .buttonStyle(.borderedProminent)
                    .clipShape(Circle())
                    .disabled(empty || session.sending || sandbox.state == "starting")
                    .help("Send (Return)")
                }
            }
        }
        .padding(12)
        .background(.background.secondary, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 16, style: .continuous).strokeBorder(Color.primary.opacity(0.1)))
            // Under the box, out of the way of the text: the model it talks to and
            // how hard it thinks, each a menu.
            HStack(spacing: 2) {
                SandboxModelBadge(sandbox: sandbox)
                ThinkingMenu(level: sandbox.thinking ?? "medium", showsLabel: true) { level in Task { await model.setThinking(sandbox, level) } }
                Spacer(minLength: 0)
            }
            .controlSize(.small)
            .padding(.horizontal, 4)
        }
        .padding(.horizontal, 20)
        .padding(.bottom, 8)
        .padding(.top, 6)
        .frame(maxWidth: 940)
    }

    private func hint(_ working: Bool) -> String {
        if session.sending { return "Sending…" }
        if working { return session.draft.isEmpty ? "Working · Esc stops the turn" : "Return queues it after the current step" }
        return ""
    }

    private func send() {
        let text = session.draft.trimmingCharacters(in: .whitespacesAndNewlines)
        let images = session.attachments
        guard !session.sending, !(text.isEmpty && images.isEmpty), sandbox.state != "starting" else { return }
        if text.isEmpty {
            model.toast("Say what the agent should do with the images.", error: true)
            return
        }
        session.sending = true
        let wasWorking = sandbox.state == "working"
        Task {
            defer { session.sending = false }
            do {
                _ = try await model.client.send(sandbox.id, text: text, images: images)
                session.draft = ""
                session.attachments = []
                Prefs.shared.setDraft(sandbox.id, "")
                if wasWorking { model.toast("Queued: the agent reads it after its current step.") }
                await model.refresh()
            } catch {
                model.toast(
                    error.daemonCode == "too_large" ? "Too large: at most 8 images of 5 MiB each go with one message." : error.words,
                    error: true)
            }
        }
    }
}

/// A sandbox whose machine is off: say so, and offer to start it.
struct OffCard: View {
    @Environment(AppModel.self) private var model
    var sandbox: Sandbox

    var body: some View {
        HStack(spacing: 14) {
            Image(systemName: sandbox.state == "failed" ? "exclamationmark.octagon.fill" : "power")
                .font(.title2)
                .foregroundStyle(sandbox.state == "failed" ? Theme.crit : .secondary)
            VStack(alignment: .leading, spacing: 3) {
                Text(sandbox.state == "failed" ? "This sandbox failed" : sandbox.onHost ? "This agent is stopped" : "This sandbox is stopped").font(.headline)
                Text(verbatim: sandbox.state == "failed" ? (sandbox.error ?? "")
                    : sandbox.onHost ? "Start it to keep talking. It runs on this computer, not in a sandbox, so you are asked to confirm first, every time."
                    : "Start it to keep talking. Its disk, its conversation and any changes waiting are kept until you remove it.")
                    .font(.callout)
                    .foregroundStyle(.secondary)
                    .textSelection(.enabled)
                    .lineLimit(4)
            }
            Spacer()
            Button("Remove…") { Task { await model.removeSandbox(sandbox) } }
            Button(model.isBusy("sb-" + sandbox.id) ? "Starting…" : "Start") { Task { await model.startSandbox(sandbox) } }
                .buttonStyle(.borderedProminent)
                .disabled(model.isBusy("sb-" + sandbox.id))
        }
        .padding(16)
        .background(.background.secondary, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
        .padding(.horizontal, 20)
        .padding(.bottom, 14)
        .frame(maxWidth: 940)
    }
}

struct RenameSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    var sandbox: Sandbox
    @State private var name = ""
    @State private var problem = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Rename this sandbox").font(.title3.weight(.semibold))
            TextField("Name", text: $name)
                .textFieldStyle(.roundedBorder)
                .onSubmit { save() }
            Text(note).font(.caption).foregroundStyle(problem.isEmpty ? AnyShapeStyle(.secondary) : AnyShapeStyle(Theme.crit))
            HStack {
                Spacer()
                Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
                Button("Rename") { save() }.keyboardShortcut(.defaultAction)
            }
        }
        .padding(20)
        .frame(width: 440)
        .onAppear { name = sandbox.name }
    }

    private var note: String {
        if !problem.isEmpty { return problem }
        if name.range(of: "^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$", options: .regularExpression) == nil {
            return "Commands cannot take a name with spaces or other characters; use the ID there: \(sandbox.id)."
        }
        return "Groundstop keeps a name you give and never replaces it with one of its own."
    }

    private func save() {
        let trimmed = String(name.trimmingCharacters(in: .whitespaces).prefix(128))
        guard !trimmed.isEmpty else {
            problem = "A name cannot be empty."
            return
        }
        Task {
            do {
                _ = try await model.client.rename(sandbox.id, to: trimmed)
                model.toast("Renamed to \(trimmed)")
                await model.refresh()
                dismiss()
            } catch {
                problem = error.words
            }
        }
    }
}
