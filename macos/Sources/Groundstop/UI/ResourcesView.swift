import SwiftUI

/// What takes what memory: each model, each sandbox, Groundstop itself, and
/// everything else on the Mac. Read from the system for the processes
/// themselves, so it is what they hold now, not what they were sized for.
struct ResourcesView: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let snap = model.memory
        let total = Double(snap.system.total)
        Page(title: "Memory", lede: "What each model and each sandbox holds right now, beside everything else on this Mac.") {
            picture(snap, total)
            budget(snap, total)
            models(snap)
            sandboxes(snap)
            own(snap)
            Text("How this is measured: for each process and what it started, the larger of what the system charges it and what it has in memory. A model's weights are a file mapped into memory, which only the second counts; a sandbox's machine holds its guest's memory, which only the first counts. Read every 3 seconds while this page is open.")
                .font(.caption)
                .foregroundStyle(.tertiary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .onAppear { model.memoryWatchers += 1 }
        .onDisappear { model.memoryWatchers -= 1 }
        .every(3) { await model.readMemory() }
    }

    private func picture(_ snap: MemorySnapshot, _ total: Double) -> some View {
        let use = model.memoryUse
        let parts: [StackedBar.Part] = [
            .init(name: "Models", value: Double(snap.total(.model)), color: Theme.ion),
            .init(name: "Sandboxes", value: Double(snap.total(.sandbox)), color: Theme.sealed),
            .init(name: "Groundstop itself", value: Double(snap.total(.groundstop)), color: Theme.sun),
            .init(name: "Everything else", value: use.other, color: Color.secondary.opacity(0.45)),
            .init(name: "Files macOS can drop", value: use.reclaimable, color: Color.secondary.opacity(0.2)),
            .init(name: "Free", value: use.free, color: Color.primary.opacity(0.08)),
        ]
        return Card("This Mac", aside: "\(Fmt.mem(use.used)) of \(Fmt.mem(total)) in use") {
            Chip("pressure: " + snap.system.pressureWords, tone: snap.system.pressure >= 4 ? .crit : snap.system.pressure >= 2 ? .warn : .good)
        } content: {
            StackedBar(parts: parts, total: total, height: 22, format: { Fmt.mem($0) })
            LazyVGrid(columns: [GridItem(.adaptive(minimum: 190), alignment: .leading)], alignment: .leading, spacing: 8) {
                ForEach(parts) { part in
                    HStack(spacing: 7) {
                        LegendDot(color: part.color)
                        VStack(alignment: .leading, spacing: 0) {
                            Text(part.name).font(.callout)
                            Text("\(Fmt.mem(part.value)) · \(Fmt.percent(total > 0 ? part.value / total : 0))").font(.caption).foregroundStyle(.secondary).monospacedDigit()
                        }
                    }
                }
            }
            HStack(spacing: 16) {
                Text("Swap in use: \(Fmt.mem(Double(snap.system.swapUsed)))")
                    .foregroundStyle(snap.system.swapUsed > 1_000_000_000 ? AnyShapeStyle(Theme.warn) : AnyShapeStyle(.secondary))
                Text("Wired: \(Fmt.mem(Double(snap.system.wired)))")
                Text("Compressed: \(Fmt.mem(Double(snap.system.compressed)))")
                Text("Files kept in memory: \(Fmt.mem(Double(snap.system.cached)))")
                    .help("The system gives these up when programs need the room. A model's mapped weights are counted here by the system, and under Models above.")
            }
            .font(.caption)
            .foregroundStyle(.secondary)
            if snap.system.swapUsed > 2_000_000_000 {
                Banner("This Mac is swapping: more is in memory than fits. Models slow down sharply when their weights are paged out. Stop a model or a few sandboxes.", tone: .warn)
            }
        }
    }

    /// The daemon's own rule for what may start, in this Mac's figures.
    private func budget(_ snap: MemorySnapshot, _ total: Double) -> some View {
        let share = Double(model.onboarding?.advice?.share_bytes ?? Int(total * 0.85))
        let running = model.providers.filter { $0.isUp || $0.state == "starting" }
        let sized = running.reduce(0.0) { $0 + Double($1.memory_bytes ?? 0) }
        let room = max(0, share - sized)
        let live = model.sandboxes.filter(\.isRunning).count
        return Card("What still fits") {
            HStack(alignment: .top, spacing: 24) {
                figure("Models' share", Fmt.mem(share), "85% of memory: the daemon starts no model past it")
                figure("Sized for what runs", Fmt.mem(sized), running.isEmpty ? "no model runs" : running.map(\.name).joined(separator: ", "))
                figure("Left for more", Fmt.mem(room), "another model, and sandboxes")
                figure("Sandboxes that fit", "\(Int(room / 2.6e9))", "at their most, 2.6 GB each; \(live) run now")
            }
            Text("A sandbox takes about 0.4 GB when idle, 1.6 GB with its browser open and 2.6 GB at the most with the default setting. The daemon counts a model's size when it starts one; it does not count sandboxes, so this page is where to look before starting many.")
                .font(.caption)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private func figure(_ title: String, _ value: String, _ note: String) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(title).font(.caption).foregroundStyle(.secondary)
            Text(value).font(.system(size: 22, weight: .semibold, design: .rounded)).monospacedDigit()
            Text(note).font(.caption2).foregroundStyle(.tertiary).lineLimit(2)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func models(_ snap: MemorySnapshot) -> some View {
        let rows = snap.entries.filter { $0.kind == .model }
        return Card("Models", aside: rows.isEmpty ? nil : Fmt.mem(Double(snap.total(.model))) + " held") {
            Button("Models") { model.route = .models }.controlSize(.small)
        } content: {
            if rows.isEmpty {
                Text("No model server that Groundstop started is running. A server you run yourself is not measured here.").font(.callout).foregroundStyle(.secondary)
            } else {
                Grid(alignment: .leading, horizontalSpacing: 16, verticalSpacing: 8) {
                    header(["Model", "Holds now", "Sized for", "Processor", ""])
                    ForEach(rows) { e in
                        Divider().gridCellColumns(5)
                        GridRow {
                            VStack(alignment: .leading, spacing: 1) {
                                Text(e.name).lineLimit(1)
                                Text(verbatim: "\(e.detail) · process \(e.pids.first ?? 0)").font(.caption).foregroundStyle(.tertiary)
                            }
                            amount(e)
                            Text(e.planned.map { Fmt.mem(Double($0)) } ?? "–").monospacedDigit().foregroundStyle(.secondary)
                            Text(e.cpu.map { String(format: "%.0f%%", $0 * 100) } ?? "–").monospacedDigit().foregroundStyle(.secondary)
                            if let p = model.providers.first(where: { "model-" + $0.name == e.id }), p.isManaged || p.recipe != nil {
                                Button("Stop") { Task { await model.stopModel(p) } }.controlSize(.small)
                            } else {
                                Text("")
                            }
                        }
                    }
                }
            }
        }
    }

    private func sandboxes(_ snap: MemorySnapshot) -> some View {
        let rows = snap.entries.filter { $0.kind == .sandbox }.sorted { $0.held > $1.held }
        return Card("Sandboxes", aside: rows.isEmpty ? nil : "\(rows.count) running · \(Fmt.mem(Double(snap.total(.sandbox)))) held") {
            if rows.isEmpty {
                Text("No sandbox is running. A stopped sandbox takes no memory; its disk is under Storage.").font(.callout).foregroundStyle(.secondary)
            } else {
                Grid(alignment: .leading, horizontalSpacing: 16, verticalSpacing: 8) {
                    header(["Sandbox", "Holds now", "May use", "Processor", ""])
                    ForEach(rows) { e in
                        let sb = model.sandboxes.first { "sb-" + $0.id == e.id }
                        Divider().gridCellColumns(5)
                        GridRow {
                            HStack(spacing: 8) {
                                if let sb { SealGlyph(mode: sb.mode, state: sb.state, size: 14) }
                                VStack(alignment: .leading, spacing: 1) {
                                    Text(e.name).lineLimit(1)
                                    Text(sb?.stateText ?? e.detail).font(.caption).foregroundStyle(.tertiary)
                                }
                            }
                            .contentShape(Rectangle())
                            .onTapGesture { if let sb { model.route = .sandbox(sb.id) } }
                            amount(e)
                            Text(e.planned.map { Fmt.mem(Double($0)) } ?? "–").monospacedDigit().foregroundStyle(.secondary)
                                .help("The memory its machine may grow to (its sandbox file's resources.memory; 2G by default)")
                            Text(e.cpu.map { String(format: "%.0f%%", $0 * 100) } ?? "–").monospacedDigit().foregroundStyle(.secondary)
                            if let sb {
                                Button("Stop") { Task { await model.stopSandbox(sb) } }.controlSize(.small)
                            } else {
                                Text("")
                            }
                        }
                    }
                }
                Text("Stopping a sandbox frees its memory and keeps its disk, its conversation and any changes waiting.").font(.caption).foregroundStyle(.secondary)
            }
        }
    }

    private func own(_ snap: MemorySnapshot) -> some View {
        let rows = snap.entries.filter { $0.kind == .groundstop }
        let d = model.dictation
        return Card("Groundstop itself", aside: Fmt.mem(Double(snap.total(.groundstop)))) {
            ForEach(rows) { e in
                HStack {
                    Text(e.name)
                    Text(e.detail).font(.caption).foregroundStyle(.tertiary)
                    Spacer()
                    Text(Fmt.mem(Double(e.held))).monospacedDigit()
                }
                .font(.callout)
            }
            Divider()
            HStack(alignment: .firstTextBaseline) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("Speech model for dictation").font(.callout)
                    Text(speechNote(d)).font(.caption).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                }
                Spacer()
                if d.loaded { Button("Unload now") { d.unload() }.controlSize(.small) }
            }
        }
    }

    private func speechNote(_ d: Dictation) -> String {
        if !Prefs.shared.dictationEnabled { return "Dictation is off: nothing is loaded. Turn it on in Settings." }
        if !d.installed { return "Not downloaded." }
        if d.loaded {
            let m = Prefs.shared.dictationIdleMinutes
            return "Loaded: " + Dictation.memoryNote + ". It runs on the Neural Engine, not the GPU. " + (m > 0 ? "Unloaded after \(m) idle minutes." : "Kept loaded until you unload it.")
        }
        return "Not loaded: it takes no memory until you dictate. Loaded, " + Dictation.memoryNote + "."
    }

    private func header(_ titles: [String]) -> some View {
        GridRow {
            ForEach(titles, id: \.self) { Text($0).font(.caption).foregroundStyle(.secondary) }
        }
    }

    private func amount(_ e: MemoryEntry) -> some View {
        HStack(spacing: 8) {
            Text(Fmt.mem(Double(e.held))).monospacedDigit().frame(width: 74, alignment: .trailing)
            MeterBar(fraction: Double(e.held) / Double(max(e.planned ?? e.held, 1)), tone: .accent).frame(width: 70)
        }
        .help("Charged to it by the system: \(Fmt.mem(Double(e.footprint))). In memory, mapped files included: \(Fmt.mem(Double(e.resident))). Over \(e.pids.count) processes.")
    }
}
