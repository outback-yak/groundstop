import SwiftUI

/// Where Groundstop's files are and how much disk each part takes. Nothing is
/// kept anywhere else, and nothing here is hidden: every row opens in the
/// Finder.
struct StorageView: View {
    @Environment(AppModel.self) private var model

    private let colors: [String: Color] = [
        "models": Theme.ion, "sandboxes": Theme.sealed, "scratch": Theme.open, "parts": Theme.sun,
        "state": Color.secondary, "app": Color(hex: 0xB07CC6),
    ]

    var body: some View {
        Page(title: "Storage", lede: "Everything Groundstop keeps is in a few folders in your home folder. This is what is in them.") {
            HStack {
                if model.measuringDisk { ProgressView().controlSize(.small) }
                if let r = model.disk { Text("measured " + r.taken.formatted(date: .omitted, time: .shortened)).font(.caption).foregroundStyle(.secondary) }
                Button("Measure Again") { Task { await model.measureDisk() } }.disabled(model.measuringDisk)
            }
        } content: {
            picture
            places
            if let report = model.disk {
                ForEach(report.categories) { category in
                    if !category.items.isEmpty { CategoryCard(category: category, color: colors[category.id] ?? .secondary) }
                }
            } else {
                Card {
                    HStack {
                        ProgressView().controlSize(.small)
                        Text("Measuring the folders…").foregroundStyle(.secondary)
                    }
                }
            }
            leftovers
        }
        .task {
            if model.disk == nil { await model.measureDisk() }
            await model.loadDoctor()
        }
    }

    private var picture: some View {
        let r = model.disk
        let (free, total) = model.diskSpace
        let ours = Double(r?.total ?? 0)
        var parts: [StackedBar.Part] = (r?.categories ?? []).map {
            .init(name: $0.title, value: Double($0.bytes), color: colors[$0.id] ?? .secondary)
        }
        parts.append(.init(name: "Everything else on this disk", value: max(0, total - free - ours), color: Color.secondary.opacity(0.3)))
        parts.append(.init(name: "Free", value: free, color: Color.primary.opacity(0.08)))
        return Card("This disk", aside: total > 0 ? Fmt.bytes(total) : nil) {
            if free > 0, free < 20e9 { Chip("\(Fmt.bytes(free)) free", tone: free < 8e9 ? .crit : .warn) }
        } content: {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(r == nil ? "…" : Fmt.bytes(ours)).font(.system(size: 30, weight: .semibold, design: .rounded)).monospacedDigit()
                Text("used by Groundstop · \(Fmt.bytes(free)) free").foregroundStyle(.secondary)
            }
            StackedBar(parts: parts, total: max(total, 1), height: 22)
            LazyVGrid(columns: [GridItem(.adaptive(minimum: 210), alignment: .leading)], alignment: .leading, spacing: 8) {
                ForEach(parts) { part in
                    HStack(spacing: 7) {
                        LegendDot(color: part.color)
                        Text(part.name).font(.callout).lineLimit(1)
                        Spacer(minLength: 4)
                        Text(Fmt.bytes(part.value)).font(.callout).foregroundStyle(.secondary).monospacedDigit()
                    }
                }
            }
            Text("A model download needs its size free, and the daemon refuses one that would leave less than 2 GB.")
                .font(.caption)
                .foregroundStyle(.tertiary)
        }
    }

    /// The folders themselves: the answer to "where is all this?".
    private var places: some View {
        Card("Where things are") {
            place("State folder", model.stateDir, "The daemon's socket, config.toml, your recipes, and every sandbox: its disk, its event log, the changes waiting.")
            Divider()
            place("Data folder", Paths.dataDir, "Model weights, the runtimes that serve them, the virtual machine engine, the base disk and the agent. All of it can be downloaded or built again.")
            Divider()
            place("This app", Paths.appSupport, "The speech model for dictation, if you use it. The app's preferences are in the system's own place for them.")
            Divider()
            place("The command", CLI.locate() ?? CLI.installTarget, "The groundstop program: the daemon, and every command.")
            Text("To move the state or data folder, set GROUNDSTOP_STATE_DIR or GROUNDSTOP_DATA_DIR before the daemon starts. To remove Groundstop for good: stop the daemon with “groundstop stop”, then delete these folders.")
                .font(.caption)
                .foregroundStyle(.tertiary)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private func place(_ title: String, _ path: String, _ about: String) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack {
                Text(title).font(.headline)
                Spacer()
                PathLine(path: path)
            }
            Text(about).font(.callout).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
        }
    }

    @ViewBuilder
    private var leftovers: some View {
        let list = model.doctor?.leftovers ?? []
        Card("Left behind", aside: list.isEmpty ? nil : "from earlier runs, used by nothing") {
            if list.isEmpty {
                Label("Nothing left behind.", systemImage: "checkmark.circle.fill").foregroundStyle(Theme.good).font(.callout)
            } else {
                let bytes = list.reduce(0) { $0 + ($1.bytes ?? 0) }
                Text("\(Fmt.plural(list.count, "thing")) from earlier runs that nothing uses\(bytes > 0 ? ", \(Fmt.bytes(bytes)) in all" : ""). Removing one deletes it for good.")
                    .font(.callout)
                    .foregroundStyle(.secondary)
                ForEach(list) { l in
                    Divider()
                    HStack(alignment: .top) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text((l.kind ?? "leftover").replacingOccurrences(of: "_", with: " ") + (l.pid.map { " · process \($0)" } ?? "")).font(.callout.weight(.medium))
                            Text(l.detail ?? "").font(.caption).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                            if let p = l.path { PathLine(path: p) }
                        }
                        Spacer()
                        if let b = l.bytes, b > 0 { Text(Fmt.bytes(b)).font(.callout).monospacedDigit() }
                        Button("Remove…", role: .destructive) { Task { await model.removeLeftover(l) } }
                            .controlSize(.small)
                            .disabled(model.isBusy("left-" + l.id))
                    }
                }
            }
        }
    }
}

private struct CategoryCard: View {
    @Environment(AppModel.self) private var model
    var category: DiskUsage.Category
    var color: Color
    @State private var all = false

    var body: some View {
        Card {
            HStack(alignment: .firstTextBaseline) {
                LegendDot(color: color)
                Text(category.title).font(.headline)
                Text(Fmt.bytes(category.bytes)).font(.headline).foregroundStyle(.secondary).monospacedDigit()
                Spacer()
                if category.id == "sandboxes" {
                    Button("Clean Up…") { model.showCleanup = true }
                        .controlSize(.small)
                        .disabled(!model.sandboxes.contains { !$0.isRunning })
                        .help("Remove several sandboxes you no longer use")
                }
                PathLine(path: category.path)
            }
            Text(category.about).font(.callout).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            let top = Double(category.items.map(\.bytes).max() ?? 1)
            ForEach(category.items.prefix(all ? 500 : 8)) { item in
                Divider()
                HStack(spacing: 10) {
                    VStack(alignment: .leading, spacing: 1) {
                        Text(item.name).font(.callout).lineLimit(1)
                        if !item.detail.isEmpty { Text(item.detail).font(.caption).foregroundStyle(.tertiary).lineLimit(2) }
                    }
                    Spacer(minLength: 8)
                    MeterBar(fraction: Double(item.bytes) / max(top, 1), tone: .neutral, height: 5).frame(width: 90)
                    Text(Fmt.bytes(item.bytes)).font(.callout).monospacedDigit().frame(width: 76, alignment: .trailing)
                    Button {
                        Finder.reveal(item.path)
                    } label: {
                        Image(systemName: "arrow.up.right.square")
                    }
                    .buttonStyle(.plain)
                    .foregroundStyle(.secondary)
                    .help("Show in the Finder: " + Paths.tilde(item.path))
                    action(item)
                }
            }
            if category.items.count > 8 {
                Button(all ? "Show fewer" : "Show all \(category.items.count)") { all.toggle() }.buttonStyle(.link).font(.caption)
            }
        }
    }

    /// What can be freed from here, with the question asked first.
    @ViewBuilder
    private func action(_ item: DiskUsage.Item) -> some View {
        switch category.id {
        case "models":
            if let m = model.modelList?.models?.first(where: { $0.id == item.ref }) {
                Button("Delete…") { Task { await model.removeModel(m, files: true) } }
                    .controlSize(.small)
                    .disabled(m.provider.isUp)
                    .help(m.provider.isUp ? "Stop the model first" : "Delete this model's files; it can be downloaded again")
            } else {
                Color.clear.frame(width: 62, height: 1)
            }
        case "sandboxes":
            if let sb = model.sandbox(item.ref) {
                Button("Remove…") { Task { await model.removeSandbox(sb); await model.measureDisk() } }
                    .controlSize(.small)
                    .disabled(sb.isRunning)
                    .help(sb.isRunning ? "Stop the sandbox first" : "Delete its disk, its event log and any changes not applied")
            } else {
                Color.clear.frame(width: 70, height: 1)
            }
        case "app":
            if item.ref == "speech" {
                Button("Delete…") {
                    Task {
                        if await model.confirm("Delete the speech model?", "Dictation stops working until you download it again (about 0.6 GB).", button: "Delete", destructive: true) {
                            model.dictation.uninstall()
                            await model.measureDisk()
                        }
                    }
                }
                .controlSize(.small)
            } else {
                Color.clear.frame(width: 62, height: 1)
            }
        default:
            EmptyView()
        }
    }
}
