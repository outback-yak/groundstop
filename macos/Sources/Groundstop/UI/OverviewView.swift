import SwiftUI

/// Everything at a glance: what waits for you, what has been written and by
/// which model, what runs right now, the computer, the network, every sandbox,
/// and what happened lately.
struct OverviewView: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                Hero()
                alerts
                queue
                HStack(alignment: .top, spacing: 16) {
                    TokensCard().frame(maxWidth: .infinity)
                    RightNowCard().frame(width: 330)
                }
                HStack(alignment: .top, spacing: 16) {
                    ComputerCard().frame(maxWidth: .infinity)
                    NetworkCard().frame(maxWidth: .infinity)
                    ModelCallsCard().frame(maxWidth: .infinity)
                }
                HStack(alignment: .top, spacing: 16) {
                    sandboxList.frame(maxWidth: .infinity)
                    VStack(spacing: 16) {
                        activity
                        HealthCard()
                    }
                    .frame(width: 360)
                }
                footer
            }
            .padding(24)
            .frame(maxWidth: 1240, alignment: .leading)
            .frame(maxWidth: .infinity)
        }
        .background(.background)
        .onAppear { model.memoryWatchers += 1 }
        .onDisappear { model.memoryWatchers -= 1 }
    }

    @ViewBuilder
    private var alerts: some View {
        if let carried = model.commandUpdate {
            HStack(spacing: 10) {
                Banner("This app carries Groundstop \(carried); the daemon runs \(model.version?.daemon ?? "an older one"). Updating installs the new command and moves the daemon onto it. Sandboxes keep running.")
                Button(model.isBusy("cli-update") ? "Updating…" : "Update") { Task { await model.updateCommand() } }
                    .buttonStyle(.borderedProminent)
                    .disabled(model.isBusy("cli-update"))
            }
        }
        if !model.canStartSandboxes {
            Banner("This daemon has no sandbox driver, so it cannot start sandboxes.", tone: .crit)
        }
        ForEach(Array(Set((model.version?.warnings ?? []) + (model.overview?.daemon?.warnings ?? []))).sorted(), id: \.self) {
            Banner($0)
        }
        if model.version?.isolation == "none" {
            Banner("This daemon runs sandboxes without isolation: an agent's commands run on this computer itself. Use it for testing only.", tone: .crit)
        }
    }

    /// What waits for the user, first: a question is answered from here.
    @ViewBuilder
    private var queue: some View {
        let waiting = model.needsYou.prefix(12)
        if !waiting.isEmpty {
            VStack(spacing: 10) {
                ForEach(Array(waiting)) { sb in
                    if sb.asks.isEmpty {
                        QueueCard(sandbox: sb, approval: nil)
                    } else {
                        ForEach(sb.asks.prefix(3)) { a in QueueCard(sandbox: sb, approval: a) }
                    }
                }
            }
        }
    }

    private var sandboxList: some View {
        Card("Sandboxes", aside: model.sandboxes.isEmpty ? nil : "\(model.sandboxes.filter(\.isRunning).count) running of \(model.sandboxes.count)") {
            Button {
                model.route = .newSandbox
            } label: {
                Label("New", systemImage: "plus")
            }
            .controlSize(.small)
        } content: {
            if model.sandboxes.isEmpty {
                HStack(spacing: 14) {
                    Mascot(size: 72)
                    VStack(alignment: .leading, spacing: 4) {
                        Text("No sandboxes yet").font(.headline)
                        Text("Start one and it shows here, with what its agent is doing.").font(.callout).foregroundStyle(.secondary)
                    }
                }
                .padding(.vertical, 8)
            } else {
                VStack(spacing: 0) {
                    let rows = listed
                    ForEach(rows) { sb in
                        if sb.id != rows.first?.id { Divider() }
                        HStack(spacing: 10) {
                            SealGlyph(mode: sb.mode, state: sb.isRunning ? sb.state : (sb.state == "failed" ? "failed" : "stopped"), size: 15)
                            VStack(alignment: .leading, spacing: 1) {
                                HStack(spacing: 5) {
                                    Text(sb.name).lineLimit(1)
                                    if sb.onHost { HostMark(size: 10) }
                                    if model.unread.contains(sb.id) { Circle().fill(Theme.ion).frame(width: 6, height: 6) }
                                }
                                Text(verbatim: sb.doing ?? sb.stateText)
                                    .font(.caption)
                                    .foregroundStyle(sb.state == "failed" ? AnyShapeStyle(Theme.crit) : AnyShapeStyle(.secondary))
                                    .lineLimit(1)
                            }
                            Spacer(minLength: 8)
                            if sb.needsYou {
                                Chip(sb.asks.isEmpty ? "waiting" : "asks", tone: .warn)
                            } else if sb.pending > 0 {
                                Chip(Fmt.plural(sb.pending, "change"), icon: "doc.on.doc")
                            }
                            ContextRing(fraction: sb.usage?.contextFraction, size: 13)
                            Text(Fmt.compact(sb.usage?.output_tokens)).font(.caption).monospacedDigit().foregroundStyle(.secondary).frame(width: 46, alignment: .trailing)
                                .help("Tokens written, as the agent reports")
                            Text(Fmt.ago(sb.used)).font(.caption).foregroundStyle(.tertiary).monospacedDigit().frame(width: 26, alignment: .trailing)
                        }
                        .padding(.vertical, 7)
                        .contentShape(Rectangle())
                        .onTapGesture { model.route = .sandbox(sb.id) }
                        .contextMenu { SandboxMenu(sandbox: sb) }
                    }
                }
                if model.sandboxes.count > listed.count {
                    HStack {
                        Text("The other \(model.sandboxes.count - listed.count) are in the sidebar.").font(.caption).foregroundStyle(.tertiary)
                        Spacer()
                        Button("Clean Up…") { model.showCleanup = true }.controlSize(.small)
                            .help("Remove several sandboxes you no longer use")
                    }
                    .padding(.top, 4)
                }
            }
        }
    }

    /// Every sandbox that runs, those that need the user first, and the latest
    /// used after them up to eight. The sidebar has them all.
    private var listed: [Sandbox] {
        func rank(_ sb: Sandbox) -> Int {
            sb.needsYou ? 0 : sb.state == "working" || sb.state == "starting" ? 1 : 2
        }
        let all = SandboxDays.latestFirst(model.sandboxes)
        let running = all.filter(\.isRunning).enumerated()
            .sorted { (rank($0.element), $0.offset) < (rank($1.element), $1.offset) }.map(\.element)
        return running + all.filter { !$0.isRunning }.prefix(max(0, 8 - running.count))
    }

    private var activity: some View {
        let feed = model.overview?.activity ?? []
        return Card("Activity", aside: feed.isEmpty ? nil : "latest \(min(feed.count, 30))") {
            if feed.isEmpty {
                Text("Nothing has happened yet.").foregroundStyle(.secondary)
            } else {
                VStack(alignment: .leading, spacing: 0) {
                    ForEach(feed.prefix(30)) { a in
                        HStack(alignment: .top, spacing: 8) {
                            Image(systemName: icon(a)).frame(width: 16).foregroundStyle(tone(a).color).imageScale(.small).padding(.top, 2)
                            VStack(alignment: .leading, spacing: 1) {
                                Text(a.name ?? "").font(.caption.weight(.semibold)).lineLimit(1)
                                Text(a.text ?? "").font(.caption).foregroundStyle(.secondary).lineLimit(2)
                                if let g = a.guest_text, !g.isEmpty { GuestText(g, lineLimit: 1) }
                            }
                            Spacer(minLength: 4)
                            Text(Fmt.ago(a.t)).font(.caption2).foregroundStyle(.tertiary).monospacedDigit()
                        }
                        .padding(.vertical, 5)
                        .contentShape(Rectangle())
                        .onTapGesture { if let id = a.sandbox { model.route = .sandbox(id) } }
                    }
                }
            }
        }
    }

    private func icon(_ a: Activity) -> String {
        switch a.type ?? "" {
        case "user.message": return "person"
        case "agent.message": return "text.bubble"
        case "agent.turn": return "clock"
        case "agent.tool", "agent.tool.result": return "wrench.and.screwdriver"
        case "agent.approval", "approval.answered": return "shield.lefthalf.filled"
        case "net.decision": return a.decision == "deny" ? "nosign" : "globe"
        case "policy.changed": return "lock"
        case "limit.hit": return "exclamationmark.triangle"
        case "sandbox.state": return "power"
        default: return (a.type ?? "").hasPrefix("workspace.") ? "arrow.triangle.2.circlepath" : "circle"
        }
    }

    private func tone(_ a: Activity) -> Tone {
        let type = a.type ?? ""
        if type == "limit.hit" || (type == "sandbox.state" && (a.text ?? "").lowercased().contains("fail")) { return .warn }
        if type == "net.decision" && a.decision == "deny" { return .crit }
        if type.hasPrefix("agent.") { return .accent }
        return .neutral
    }

    private var footer: some View {
        let d = model.overview?.daemon
        return Text("Daemon \(d?.version ?? model.version?.daemon ?? "?") · driver \(d?.driver ?? "none") · isolation \(d?.isolation ?? "?") · up \(Fmt.duration(seconds: d?.uptime_seconds))")
            .font(.caption)
            .foregroundStyle(.tertiary)
            .textSelection(.enabled)
    }
}

// MARK: - The hero

/// The top of the overview: a greeting, the state of things in a sentence, and
/// the yak.
private struct Hero: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        HStack(alignment: .center, spacing: 20) {
            VStack(alignment: .leading, spacing: 8) {
                Text(greeting).font(.system(size: 32, weight: .semibold, design: .serif))
                Text(sentence).font(.title3).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                HStack(spacing: 10) {
                    Button {
                        model.route = .newSandbox
                    } label: {
                        Label("New sandbox", systemImage: "plus").padding(.horizontal, 4)
                    }
                    .buttonStyle(.borderedProminent)
                    .controlSize(.large)
                    Button("Models") { model.route = .models }.controlSize(.large)
                    if model.isKeepingAwake {
                        Label("Keeping this Mac awake while an agent works", systemImage: "cup.and.saucer.fill")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .help("Turn this off in Settings › General")
                    }
                }
                .padding(.top, 6)
            }
            Spacer(minLength: 12)
            Mascot(size: 150)
        }
        .padding(.horizontal, 26)
        .padding(.vertical, 20)
        .background {
            ZStack {
                RoundedRectangle(cornerRadius: 20, style: .continuous).fill(.background.secondary)
                RadialGradient(colors: [Theme.sun.opacity(0.22), .clear], center: UnitPoint(x: 0.92, y: 0.35), startRadius: 10, endRadius: 380)
                RadialGradient(colors: [Theme.ion.opacity(0.20), .clear], center: UnitPoint(x: 0.0, y: 0.0), startRadius: 10, endRadius: 520)
                // The ground line the sun stands over.
                VStack {
                    Spacer()
                    Rectangle().fill(Color.primary.opacity(0.07)).frame(height: 1).padding(.bottom, 18)
                }
            }
            .clipShape(RoundedRectangle(cornerRadius: 20, style: .continuous))
        }
        .overlay(RoundedRectangle(cornerRadius: 20, style: .continuous).strokeBorder(Color.primary.opacity(0.07)))
    }

    private var greeting: String {
        switch Calendar.current.component(.hour, from: Date()) {
        case 5..<12: return "Good morning."
        case 12..<18: return "Good afternoon."
        case 18..<23: return "Good evening."
        default: return "Still up?"
        }
    }

    private var sentence: String {
        let all = model.sandboxes
        if all.isEmpty { return "Nothing is running. Start a sandbox and give an agent something to do." }
        let running = all.filter(\.isRunning)
        let working = running.filter { $0.state == "working" || $0.state == "starting" }.count
        let waiting = model.needsYou.count
        var parts: [String] = []
        parts.append(running.isEmpty ? "No sandbox is running" : "\(Fmt.plural(running.count, "sandbox", "sandboxes")) \(running.count == 1 ? "is" : "are") running")
        if working > 0 { parts.append("\(working) at work") }
        parts.append(waiting == 0 ? "none needs you" : "\(waiting) \(waiting == 1 ? "needs" : "need") you")
        let pending = model.overview?.totals?.changes_pending ?? all.reduce(0) { $0 + $1.pending }
        var text = parts.joined(separator: ", ") + "."
        if pending > 0 { text += " \(Fmt.plural(pending, "change")) wait for your review." }
        return text
    }
}

// MARK: - Tokens

/// Every token written, and which model wrote how many.
private struct TokensCard: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let t = model.overview?.totals
        let rows = model.ledger.rows(sandboxes: model.sandboxes, providers: model.providers)
        let total = rows.reduce(0) { $0 + $1.output }
        Card("Tokens written", aside: "by the model each sandbox started with") {
            Text("the agents' claim").font(.caption2).foregroundStyle(.tertiary)
        } content: {
            HStack(alignment: .lastTextBaseline, spacing: 10) {
                Text(Fmt.compact(t?.output_tokens ?? total))
                    .font(.system(size: 44, weight: .semibold, design: .rounded))
                    .monospacedDigit()
                    .contentTransition(.numericText())
                VStack(alignment: .leading, spacing: 1) {
                    Text("tokens written").font(.callout)
                    Text("\(Fmt.compact(t?.input_tokens)) read · \(Fmt.compact(t?.cached_tokens)) from cache").font(.caption).foregroundStyle(.secondary)
                }
                Spacer()
                Sparkline(values: deltas, color: Theme.ion, bars: true).frame(width: 120, height: 34)
                    .help("Tokens written since this window opened")
            }
            if rows.isEmpty {
                Text("Nothing written yet. When agents work, this shows which model wrote what.").font(.callout).foregroundStyle(.secondary)
            } else {
                if model.ledger.working {
                    HStack(spacing: 6) {
                        ProgressView().controlSize(.mini)
                        Text("Reading which model each sandbox started with…").font(.caption).foregroundStyle(.secondary)
                    }
                }
                // One bar, cut by model.
                GeometryReader { geo in
                    HStack(spacing: 2) {
                        ForEach(rows) { row in
                            RoundedRectangle(cornerRadius: 3)
                                .fill(row.color)
                                .frame(width: max(3, (geo.size.width - CGFloat(rows.count - 1) * 2) * CGFloat(row.output) / CGFloat(max(total, 1))))
                                .help("\(row.title): \(Fmt.int(row.output)) tokens")
                        }
                    }
                }
                .frame(height: 16)
                VStack(spacing: 6) {
                    ForEach(rows) { row in
                        HStack(spacing: 8) {
                            LegendDot(color: row.color)
                            Text(row.title).font(.callout).lineLimit(1)
                            if !row.known, row.id != "?" { Chip("removed") }
                            Spacer(minLength: 8)
                            Text(Fmt.plural(row.sandboxes, "sandbox", "sandboxes")).font(.caption).foregroundStyle(.tertiary)
                            Text(Fmt.compact(row.output)).font(.callout.weight(.medium)).monospacedDigit().frame(width: 64, alignment: .trailing)
                            Text(Fmt.percent(Double(row.output) / Double(max(total, 1)))).font(.caption).foregroundStyle(.secondary).monospacedDigit().frame(width: 40, alignment: .trailing)
                        }
                    }
                }
                Text("The daemon keeps each sandbox's totals, not the model of each call: a sandbox's tokens are counted for the model it started with. Sandboxes you removed are not counted.")
                    .font(.caption2)
                    .foregroundStyle(.tertiary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private var deltas: [Double] {
        let recent = Array(model.samples.suffix(90))
        return zip(recent.dropFirst(), recent).map { max(0, $0.tokensOut - $1.tokensOut) }
    }
}

// MARK: - Right now

/// What runs at this moment: the sandboxes, as a fleet, and the model.
private struct RightNowCard: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let running = model.sandboxes.filter(\.isRunning)
        let ended = model.sandboxes.count - running.count
        let p = model.mainProvider
        let up = model.providers.filter { $0.isUp || $0.state == "starting" }
        let speed = model.speed(of: p)
        Card("Right now") {
            HStack(alignment: .lastTextBaseline, spacing: 8) {
                Text("\(running.count)").font(.system(size: 44, weight: .semibold, design: .rounded)).monospacedDigit().contentTransition(.numericText())
                VStack(alignment: .leading, spacing: 1) {
                    Text(running.count == 1 ? "sandbox running" : "sandboxes running").font(.callout)
                    Text("\(running.filter { $0.state == "working" }.count) at work · \(ended) ended").font(.caption).foregroundStyle(.secondary)
                }
            }
            if !running.isEmpty {
                FlowRow(spacing: 7) {
                    ForEach(running.prefix(40)) { sb in
                        SealGlyph(mode: sb.mode, state: sb.state, size: 20)
                            .help("\(sb.name)\(sb.onHost ? "\n" + HostWords.mark : "")\n\(sb.stateText)")
                            .onTapGesture { model.route = .sandbox(sb.id) }
                    }
                }
            }
            Divider()
            HStack(spacing: 9) {
                Circle().fill(up.isEmpty ? Color.secondary.opacity(0.4) : p?.isUp == true ? Theme.good : Theme.warn).frame(width: 9, height: 9)
                VStack(alignment: .leading, spacing: 1) {
                    Text(up.isEmpty ? "No model is running" : (p?.title ?? "")).font(.callout.weight(.medium)).lineLimit(1)
                    Text(modelLine(p, up, speed.writing, speed.reading)).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                }
                Spacer(minLength: 4)
                if p?.isUp == true {
                    Sparkline(values: model.samples.suffix(60).map { $0.writing ?? 0 }).frame(width: 56, height: 22)
                }
            }
            HStack {
                if let p, p.isManaged || p.recipe != nil {
                    if p.isUp || p.state == "starting" {
                        Button("Stop") { Task { await model.stopModel(p) } }.disabled(model.isBusy("model-" + p.name))
                    } else if p.installed == true {
                        Button(model.isBusy("model-" + p.name) ? "Starting…" : "Start \(p.name)") { Task { await model.startModel(p) } }
                            .disabled(model.isBusy("model-" + p.name))
                    }
                }
                Button("Models") { model.route = .models }
            }
            .controlSize(.small)
        }
    }

    private func modelLine(_ p: Provider?, _ up: [Provider], _ writing: Double?, _ reading: Double?) -> String {
        guard let p else { return "Choose one in Models" }
        if up.isEmpty { return "\(p.name) is \(p.stateWords)" }
        var parts: [String] = []
        if let w = Fmt.speed(writing) { parts.append("writes " + w) }
        if let r = Fmt.speed(reading) { parts.append("reads " + r) }
        if parts.isEmpty { parts.append(p.stateWords) }
        if up.count > 1 { parts.append("\(up.count - 1) more") }
        return parts.joined(separator: " · ")
    }
}

// MARK: - The computer

/// A gauge: how much of something is in use.
struct RingGauge: View {
    var fraction: Double
    var tone: Color
    var center: String
    var caption: String
    var size: CGFloat = 92

    var body: some View {
        VStack(spacing: 6) {
            ZStack {
                Circle().stroke(Color.primary.opacity(0.1), lineWidth: 9)
                Circle()
                    .trim(from: 0, to: max(0.004, min(1, fraction)))
                    .stroke(tone, style: StrokeStyle(lineWidth: 9, lineCap: .round))
                    .rotationEffect(.degrees(-90))
                    .animation(.easeOut(duration: 0.6), value: fraction)
                Text(center).font(.system(size: 19, weight: .semibold, design: .rounded)).monospacedDigit()
            }
            .frame(width: size, height: size)
            Text(caption).font(.caption).foregroundStyle(.secondary).multilineTextAlignment(.center).lineLimit(2)
        }
    }
}

/// This Mac, live: memory and disk as gauges, and who holds the memory.
private struct ComputerCard: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let h = model.overview?.host
        let snap = model.memory
        let use = model.memoryUse
        let used = use.total > 0 ? use.used / use.total : 0
        let (free, disk) = model.diskSpace
        let diskUsed = disk > 0 ? 1 - free / disk : 0
        Card("This Mac", aside: "live") {
            Chip("pressure " + snap.system.pressureWords, tone: snap.system.pressure >= 4 ? .crit : snap.system.pressure >= 2 ? .warn : .good)
        } content: {
            HStack(alignment: .top, spacing: 0) {
                Spacer(minLength: 0)
                RingGauge(
                    fraction: used, tone: used > 0.92 ? Theme.crit : used > 0.8 ? Theme.warn : Theme.ion,
                    center: Fmt.percent(used), caption: "memory in use\n\(Fmt.mem(use.used)) of \(Fmt.mem(use.total))")
                Spacer(minLength: 12)
                RingGauge(
                    fraction: diskUsed, tone: diskUsed > 0.92 ? Theme.crit : diskUsed > 0.8 ? Theme.warn : Theme.sealed,
                    center: Fmt.percent(diskUsed), caption: "disk in use\n\(Fmt.bytes(free)) free")
                Spacer(minLength: 0)
            }
            Divider()
            Text("Who holds memory").font(.caption).foregroundStyle(.tertiary)
            Grid(alignment: .leading, horizontalSpacing: 18, verticalSpacing: 5) {
                GridRow {
                    holder("Models", snap.total(.model), Theme.ion)
                    holder("Sandboxes", snap.total(.sandbox), Theme.sealed)
                }
                GridRow {
                    holder("Groundstop", snap.total(.groundstop), Theme.sun)
                    holder("Everything else", UInt64(use.other), Color.secondary.opacity(0.5))
                }
            }
            HStack {
                Button("Memory") { model.route = .resources }
                Button("Storage") { model.route = .storage }
                Spacer()
                Text("\(h?.cpus ?? ProcessInfo.processInfo.activeProcessorCount) cores").font(.caption).foregroundStyle(.tertiary)
            }
            .controlSize(.small)
        }
    }

    private func holder(_ name: String, _ bytes: UInt64, _ color: Color) -> some View {
        HStack(spacing: 6) {
            LegendDot(color: color)
            Text(name).font(.caption).lineLimit(1).fixedSize()
            Spacer(minLength: 4)
            Text(Fmt.mem(bytes)).font(.caption).monospacedDigit().foregroundStyle(.secondary).lineLimit(1).fixedSize()
        }
        .frame(maxWidth: .infinity)
    }
}

// MARK: - The network

/// What sandboxes asked for outside the model, in one place: allowed,
/// blocked, or both.
private struct NetworkCard: View {
    @Environment(AppModel.self) private var model
    @State private var show = "both"

    var body: some View {
        let t = model.overview?.totals
        let reached = Double(t?.requests_reached ?? 0), blocked = Double(t?.requests_blocked ?? 0)
        let all = reached + blocked
        Card("Network", aside: "requests outside the model") {
            Picker("", selection: $show) {
                Text("Both").tag("both")
                Text("Allowed").tag("allowed")
                Text("Blocked").tag("blocked")
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            .controlSize(.small)
            HStack(alignment: .lastTextBaseline, spacing: 8) {
                Text(Fmt.compact(show == "allowed" ? reached : show == "blocked" ? blocked : all))
                    .font(.system(size: 36, weight: .semibold, design: .rounded))
                    .monospacedDigit()
                    .foregroundStyle(show == "blocked" && blocked > 0 ? AnyShapeStyle(Theme.crit) : AnyShapeStyle(.primary))
                    .contentTransition(.numericText())
                Text(show == "allowed" ? "allowed through the seal" : show == "blocked" ? "blocked at the seal" : "requests in all").font(.callout).foregroundStyle(.secondary).lineLimit(1)
            }
            // Allowed against blocked. Blocked is given a sliver even when it is
            // a handful among thousands: it is the part worth seeing.
            GeometryReader { geo in
                let blockedWidth = blocked > 0 ? max(8, geo.size.width * blocked / max(all, 1)) : 0
                HStack(spacing: 2) {
                    RoundedRectangle(cornerRadius: 3).fill(Theme.sealed.opacity(show == "blocked" ? 0.25 : 0.9)).frame(width: max(0, geo.size.width - blockedWidth - (blocked > 0 ? 2 : 0)))
                    if blocked > 0 { RoundedRectangle(cornerRadius: 3).fill(Theme.crit.opacity(show == "allowed" ? 0.25 : 0.95)).frame(width: blockedWidth) }
                }
            }
            .frame(height: 14)
            HStack(spacing: 14) {
                HStack(spacing: 5) {
                    LegendDot(color: Theme.sealed)
                    Text("\(Fmt.compact(reached)) allowed").font(.caption)
                }
                HStack(spacing: 5) {
                    LegendDot(color: Theme.crit)
                    Text("\(Fmt.int(Int(blocked))) blocked").font(.caption)
                }
                Spacer()
                Sparkline(values: recent, color: show == "blocked" ? Theme.crit : Theme.sealed, bars: true).frame(width: 80, height: 20)
                    .help("Requests since this window opened")
            }
            Text("Every request a sandbox makes outside the model is decided at its seal and logged. The model's own calls are counted apart.")
                .font(.caption2)
                .foregroundStyle(.tertiary)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var recent: [Double] {
        let samples = Array(model.samples.suffix(90))
        return zip(samples.dropFirst(), samples).map { now, before in
            let allowed = max(0, now.reached - before.reached), denied = max(0, now.blocked - before.blocked)
            return show == "allowed" ? allowed : show == "blocked" ? denied : allowed + denied
        }
    }
}

/// How often agents called the model, and what they did with the answers.
private struct ModelCallsCard: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let t = model.overview?.totals
        Card("Model calls") {
            HStack(alignment: .lastTextBaseline, spacing: 8) {
                Text(Fmt.compact(t?.model_calls)).font(.system(size: 36, weight: .semibold, design: .rounded)).monospacedDigit().contentTransition(.numericText())
                Text("calls to the model").font(.callout).foregroundStyle(.secondary)
            }
            Sparkline(values: deltas, color: Theme.ion, bars: true).frame(height: 30)
                .help("Calls since this window opened")
            HStack(spacing: 0) {
                figure(Fmt.int(t?.turns), "turns")
                figure(Fmt.compact(t?.tool_calls), "tool calls")
                figure(Fmt.int(t?.approvals_waiting), "questions waiting")
            }
            Text("A turn is one answer to you; an agent calls the model many times in a turn, once for each step it takes.")
                .font(.caption2)
                .foregroundStyle(.tertiary)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private func figure(_ value: String, _ name: String) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            Text(value).font(.system(size: 17, weight: .semibold, design: .rounded)).monospacedDigit()
            Text(name).font(.caption).foregroundStyle(.secondary)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var deltas: [Double] {
        let recent = Array(model.samples.suffix(90))
        return zip(recent.dropFirst(), recent).map { max(0, $0.modelCalls - $1.modelCalls) }
    }
}

/// A sandbox that waits: its question, and the two answers.
struct QueueCard: View {
    @Environment(AppModel.self) private var model
    var sandbox: Sandbox
    var approval: Approval?

    var body: some View {
        HStack(alignment: .top, spacing: 12) {
            Image(systemName: "shield.lefthalf.filled").foregroundStyle(Theme.warn).font(.title3)
            VStack(alignment: .leading, spacing: 6) {
                if let approval {
                    Text("\(sandbox.name) asks · \(Fmt.agoLong(approval.asked))").font(.headline)
                    Text(verbatim: (approval.prompt ?? "").isEmpty ? "(no words given)" : String(approval.prompt!.prefix(2000)))
                        .font(Theme.monoSmall)
                        .textSelection(.enabled)
                        .lineLimit(8)
                } else {
                    Text("\(sandbox.name) is waiting for you").font(.headline)
                }
                if sandbox.onHost {
                    HStack(spacing: 5) {
                        HostMark(size: 10)
                        Text(HostWords.mark + ": what you approve runs with your rights.").font(.caption).foregroundStyle(Theme.warn)
                    }
                }
            }
            Spacer()
            Button("Open") { model.route = .sandbox(sandbox.id) }
            if let approval {
                Button("Deny") { Task { await model.answer(sandbox, approval, approve: false) } }
                Button("Approve") { Task { await model.answer(sandbox, approval, approve: true) } }
                    .buttonStyle(.borderedProminent)
            }
        }
        .padding(14)
        .background(Theme.warn.opacity(0.09), in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).strokeBorder(Theme.warn.opacity(0.35)))
    }
}

/// The doctor's checks: what fails, with its fix, and how many pass.
struct HealthCard: View {
    @Environment(AppModel.self) private var model
    @State private var showPassing = false

    var body: some View {
        let checks = model.doctor?.checks ?? []
        let failing = checks.filter { $0.ok != true }
        Card("Health") {
            Button("Check again") { Task { await model.loadDoctor() } }.controlSize(.small)
        } content: {
            if model.doctor == nil {
                Text("Checking…").foregroundStyle(.secondary)
            } else if failing.isEmpty {
                Label("Every check passes.", systemImage: "checkmark.circle.fill").foregroundStyle(Theme.good).font(.callout)
            }
            ForEach(failing) { c in
                VStack(alignment: .leading, spacing: 4) {
                    Label(c.name, systemImage: "xmark.circle.fill").foregroundStyle(Theme.crit).font(.callout.weight(.medium))
                    Text(c.detail ?? "").font(.caption).foregroundStyle(.secondary).textSelection(.enabled)
                    if let fix = c.fix, !fix.isEmpty { CommandLine_(fix) }
                }
            }
            if !checks.isEmpty {
                DisclosureGroup("\(checks.count - failing.count) checks pass", isExpanded: $showPassing) {
                    VStack(alignment: .leading, spacing: 5) {
                        ForEach(checks.filter { $0.ok == true }) { c in
                            VStack(alignment: .leading, spacing: 1) {
                                Text(c.name).font(.caption.weight(.medium))
                                Text(c.detail ?? "").font(.caption2).foregroundStyle(.secondary).lineLimit(2)
                            }
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.top, 4)
                }
                .font(.caption)
            }
            let leftovers = model.doctor?.leftovers ?? []
            if !leftovers.isEmpty {
                Divider()
                HStack {
                    Text("\(Fmt.plural(leftovers.count, "thing")) left behind by earlier runs").font(.caption).foregroundStyle(.secondary)
                    Spacer()
                    Button("Review") { model.route = .storage }.controlSize(.small)
                }
            }
        }
    }
}
