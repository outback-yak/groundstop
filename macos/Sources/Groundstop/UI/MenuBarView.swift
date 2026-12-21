import AppKit
import SwiftUI

/// The menu bar item: the sun over the ground line, and how many sandboxes
/// wait for the user.
struct MenuBarLabel: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let waiting = model.needsYou.count
        let working = model.sandboxes.contains { $0.isRunning && $0.state == "working" }
        HStack(spacing: 3) {
            Image(systemName: !model.online && model.loadedOnce ? "sun.horizon" : working ? "sun.horizon.fill" : "sun.horizon")
            if waiting > 0 { Text("\(waiting)") }
        }
        .task { model.start() }
    }
}

/// What the menu bar item opens: what waits, what runs, what it takes.
struct MenuBarView: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openWindow) private var openWindow
    @Environment(\.openSettings) private var openSettings

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 8) {
                BrandMark(size: 22)
                Text("Groundstop").font(.headline)
                Spacer()
                Circle().fill(model.online ? Theme.good : Theme.crit).frame(width: 7, height: 7)
                Text(model.online ? "daemon running" : "daemon not running").font(.caption).foregroundStyle(.secondary)
            }

            if !model.online {
                Text("No daemon answers. Open Groundstop to set it up, or run “groundstop start” in a terminal.")
                    .font(.callout)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            } else {
                waitingSection
                runningSection
                modelSection
                memorySection
            }

            Divider()
            HStack {
                Button("New Sandbox") { open(.newSandbox) }
                Button("Open Groundstop") { open(nil) }
                Spacer()
                Menu {
                    Button("Settings…") {
                        NSApp.activate(ignoringOtherApps: true)
                        openSettings()
                    }
                    Button("Setup Guide") {
                        open(nil)
                        model.showGuide = true
                    }
                    Divider()
                    Button("Quit Groundstop") { NSApp.terminate(nil) }
                } label: {
                    Image(systemName: "ellipsis.circle")
                }
                .menuStyle(.borderlessButton)
                .menuIndicator(.hidden)
                .fixedSize()
            }
            .controlSize(.small)
            Text("Quitting the app stops nothing: the daemon and your sandboxes run on.").font(.caption2).foregroundStyle(.tertiary)
        }
        .padding(14)
        .frame(width: 380)
        .onAppear { model.memoryWatchers += 1 }
        .onDisappear { model.memoryWatchers -= 1 }
    }

    private func open(_ route: Route?) {
        if let route { model.route = route }
        openWindow(id: "main")
        NSApp.activate(ignoringOtherApps: true)
    }

    @ViewBuilder
    private var waitingSection: some View {
        let waiting = model.needsYou
        if !waiting.isEmpty {
            VStack(alignment: .leading, spacing: 8) {
                SectionTitle("Needs you")
                ForEach(waiting.prefix(4)) { sb in
                    VStack(alignment: .leading, spacing: 5) {
                        Button {
                            open(.sandbox(sb.id))
                        } label: {
                            HStack(spacing: 7) {
                                SealGlyph(mode: sb.mode, state: "waiting", size: 13)
                                Text(sb.name).lineLimit(1).fontWeight(.medium)
                                if sb.onHost { HostMark(size: 10) }
                                Spacer()
                            }
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        if let ask = sb.asks.first {
                            Text(verbatim: String((ask.prompt ?? "(no words given)").prefix(300)))
                                .font(Theme.monoSmall)
                                .foregroundStyle(.secondary)
                                .lineLimit(3)
                            HStack {
                                Button("Deny") { Task { await model.answer(sb, ask, approve: false) } }
                                Button("Approve") { Task { await model.answer(sb, ask, approve: true) } }.buttonStyle(.borderedProminent)
                            }
                            .controlSize(.small)
                        }
                    }
                    .padding(9)
                    .background(Theme.warn.opacity(0.1), in: RoundedRectangle(cornerRadius: 9, style: .continuous))
                }
            }
        }
    }

    @ViewBuilder
    private var runningSection: some View {
        let running = model.sandboxes.filter { $0.isRunning && !$0.needsYou }
            .sorted { ($0.state == "working" ? 0 : 1, $1.created ?? "") < ($1.state == "working" ? 0 : 1, $0.created ?? "") }
        VStack(alignment: .leading, spacing: 5) {
            SectionTitle("Sandboxes", aside: "\(model.sandboxes.filter(\.isRunning).count) running of \(model.sandboxes.count)")
            if running.isEmpty, model.needsYou.isEmpty {
                Text("None is running.").font(.callout).foregroundStyle(.secondary)
            }
            ForEach(running.prefix(6)) { sb in
                Button {
                    open(.sandbox(sb.id))
                } label: {
                    HStack(spacing: 7) {
                        SealGlyph(mode: sb.mode, state: sb.state, size: 13)
                        Text(sb.name).lineLimit(1)
                        if sb.onHost { HostMark(size: 10) }
                        Spacer()
                        Text(verbatim: sb.state == "working" ? (sb.activity ?? "working") : sb.state).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                        if let e = model.memory.entries.first(where: { $0.id == "sb-" + sb.id }) {
                            Text(Fmt.mem(Double(e.held))).font(.caption).foregroundStyle(.tertiary).monospacedDigit()
                        }
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
            }
            if running.count > 6 { Text("and \(running.count - 6) more").font(.caption).foregroundStyle(.tertiary) }
        }
    }

    @ViewBuilder
    private var modelSection: some View {
        let up = model.providers.filter { $0.isUp || $0.state == "starting" }
        VStack(alignment: .leading, spacing: 5) {
            SectionTitle("Model")
            if up.isEmpty {
                HStack {
                    Text("None is running.").font(.callout).foregroundStyle(.secondary)
                    Spacer()
                    if let p = model.mainProvider, p.installed == true, p.isManaged || p.recipe != nil {
                        Button("Start \(p.name)") { Task { await model.startModel(p) } }.controlSize(.small)
                    } else {
                        Button("Models") { open(.models) }.controlSize(.small)
                    }
                }
            }
            ForEach(up) { p in
                HStack(spacing: 7) {
                    Circle().fill(p.isUp ? Theme.good : Theme.warn).frame(width: 7, height: 7)
                    Text(p.title).lineLimit(1)
                    Spacer()
                    if let s = Fmt.speed(model.speed(of: p).writing) { Text(s).font(.caption).foregroundStyle(.secondary) }
                    if let e = model.memory.entries.first(where: { $0.id == "model-" + p.name }) {
                        Text(Fmt.mem(Double(e.held))).font(.caption).foregroundStyle(.tertiary).monospacedDigit()
                    }
                }
            }
        }
    }

    private var memorySection: some View {
        let snap = model.memory
        let total = Double(snap.system.total)
        return VStack(alignment: .leading, spacing: 5) {
            SectionTitle("Memory", aside: "pressure " + snap.system.pressureWords)
            StackedBar(parts: [
                .init(name: "Models", value: Double(snap.total(.model)), color: Theme.ion),
                .init(name: "Sandboxes", value: Double(snap.total(.sandbox)), color: Theme.sealed),
                .init(name: "Groundstop itself", value: Double(snap.total(.groundstop)), color: Theme.sun),
                .init(name: "Everything else", value: Double(snap.other), color: Color.secondary.opacity(0.45)),
            ], total: max(total, 1), height: 10, format: { Fmt.mem($0) })
            HStack(spacing: 10) {
                legend(Theme.ion, "models " + Fmt.mem(Double(snap.total(.model))))
                legend(Theme.sealed, "sandboxes " + Fmt.mem(Double(snap.total(.sandbox))))
                legend(Color.primary.opacity(0.15), "free " + Fmt.mem(Double(snap.system.free)))
                Spacer()
                Button("Details") { open(.resources) }.buttonStyle(.link).font(.caption)
            }
        }
    }

    private func legend(_ color: Color, _ text: String) -> some View {
        HStack(spacing: 4) {
            LegendDot(color: color).scaleEffect(0.8)
            Text(text).font(.caption).foregroundStyle(.secondary)
        }
    }
}
