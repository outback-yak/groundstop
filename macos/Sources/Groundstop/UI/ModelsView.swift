import SwiftUI

/// The models on this Mac: what each needs, whether it fits, what it holds
/// now, and the programs that serve them. And the way to bring a model of
/// your own.
enum ModelsTab: String, CaseIterable, Identifiable {
    case installed, discover
    var id: String { rawValue }
    var title: String { self == .installed ? "On this Mac" : "Discover" }
}

struct ModelsView: View {
    @Environment(AppModel.self) private var model
    @State private var adding = false
    @State private var addingServer = false
    @State private var logOf: Provider?

    var body: some View {
        @Bindable var model = model
        Page(title: "Models", lede: model.modelsTab == .discover
             ? "Models the Groundstop team has run on real Macs, ready to get."
             : "What is here, what runs, what each needs and takes, and the way to bring your own.") {
            Picker("", selection: $model.modelsTab) {
                ForEach(ModelsTab.allCases) { t in
                    Label(t.title, systemImage: t == .installed ? "internaldrive" : "sparkle.magnifyingglass").tag(t)
                }
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            .fixedSize()
            .controlSize(.large)
            Menu {
                Button("From Hugging Face…") { adding = true }
                Button("A Server I Run…") { addingServer = true }
            } label: {
                Label("Add a model", systemImage: "plus")
            }
            .menuStyle(.button)
            .buttonStyle(.borderedProminent)
            .controlSize(.large)
            .fixedSize()
        } content: {
            if model.modelsTab == .discover {
                DiscoverView(addFromHub: { adding = true }, addServer: { addingServer = true })
            } else {
                installed
            }
        }
        .sheet(isPresented: $adding) { AddModelSheet().environment(model) }
        .sheet(isPresented: $addingServer) { AddServerSheet().environment(model) }
        .sheet(item: $logOf) { p in ProviderLogSheet(provider: p).environment(model) }
        .onAppear { model.memoryWatchers += 1 }
        .onDisappear { model.memoryWatchers -= 1 }
        .task { await CatalogStore.shared.load() }
    }

    @ViewBuilder
    private var installed: some View {
            ModelsSummary()
            ModelsChart()
            ForEach(Array((model.modelList?.invalid ?? [:]).sorted { $0.key < $1.key }), id: \.key) { id, why in
                Banner("The recipe \(id) could not be used: \(why)")
            }
            ForEach(Array((model.modelList?.invalid_runtimes ?? [:]).sorted { $0.key < $1.key }), id: \.key) { id, why in
                Banner("The runtime file \(id) could not be used: \(why)")
            }
            if model.modelList == nil {
                ProgressView().controlSize(.small)
            }
            ForEach(sortedModels) { m in
                ModelCard(item: m, fit: model.onboarding?.advice?.fits?.first { $0.id == m.id }, showLog: { logOf = $0 })
            }
            ForEach(otherProviders) { p in
                ProviderCard(provider: p, showLog: { logOf = $0 })
            }
            if sortedModels.isEmpty, otherProviders.isEmpty, model.modelList != nil {
                Card {
                    Text("No models yet. Add one from Hugging Face, or point Groundstop at a server you run.").foregroundStyle(.secondary)
                }
            }
            DiscoverTeaser()
            OwnModelCard(adding: $adding, addingServer: $addingServer)
            RuntimesCard()
            TokenCard()
    }

    /// Running first, then downloading, installed, and the rest; the default
    /// before the others.
    private var sortedModels: [Model] {
        func rank(_ m: Model) -> Int {
            if m.provider.isUp || m.provider.state == "starting" { return 0 }
            if m.provider.download?.isRunning == true { return 1 }
            if m.provider.installed == true { return m.provider.isDefault ? 2 : 3 }
            return 4
        }
        return (model.modelList?.models ?? []).sorted {
            let a = rank($0), b = rank($1)
            return a != b ? a < b : $0.title < $1.title
        }
    }

    /// Providers that are not recipes: a server the user runs, a remote one.
    private var otherProviders: [Provider] {
        let ids = Set((model.modelList?.models ?? []).map(\.provider.name))
        return model.providers.filter { !ids.contains($0.name) }
    }
}

/// The models in four figures, and the yak.
private struct ModelsSummary: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let models = model.modelList?.models ?? []
        let running = models.filter { $0.provider.isUp || $0.provider.state == "starting" }
        let here = models.filter { $0.provider.installed == true }
        let disk = here.reduce(0) { $0 + ($1.bytes ?? 0) }
        let written = model.sandboxes.reduce(0) { $0 + ($1.usage?.output_tokens ?? 0) }
        HStack(alignment: .center, spacing: 18) {
            VStack(alignment: .leading, spacing: 14) {
                Text(running.isEmpty ? "No model is running." : running.count == 1 ? "\(running[0].title) is running." : "\(running.count) models are running.")
                    .font(.system(size: 22, weight: .semibold, design: .serif))
                    .lineLimit(2)
                HStack(alignment: .top, spacing: 0) {
                    figure("\(running.count)", "running", running.isEmpty ? Color.secondary : Theme.good)
                    figure("\(here.count)", "downloaded", Theme.ion)
                    figure(Fmt.bytes(disk), "on disk", Theme.ion)
                    figure("\(models.count - here.count)", "to download", Color.secondary)
                    figure(Fmt.compact(written), "tokens written", Theme.sun)
                }
            }
            Spacer(minLength: 8)
            Mascot(size: 118)
        }
        .padding(.horizontal, 22)
        .padding(.vertical, 16)
        .background {
            ZStack {
                RoundedRectangle(cornerRadius: 18, style: .continuous).fill(.background.secondary)
                RadialGradient(colors: [Theme.sun.opacity(0.18), .clear], center: UnitPoint(x: 0.94, y: 0.4), startRadius: 10, endRadius: 320)
                RadialGradient(colors: [Theme.ion.opacity(0.16), .clear], center: UnitPoint(x: 0.0, y: 0.0), startRadius: 10, endRadius: 460)
            }
            .clipShape(RoundedRectangle(cornerRadius: 18, style: .continuous))
        }
        .overlay(RoundedRectangle(cornerRadius: 18, style: .continuous).strokeBorder(Color.primary.opacity(0.07)))
    }

    private func figure(_ value: String, _ name: String, _ color: Color) -> some View {
        VStack(alignment: .leading, spacing: 1) {
            Text(value).font(.system(size: 26, weight: .semibold, design: .rounded)).monospacedDigit().foregroundStyle(color)
            Text(name).font(.caption).foregroundStyle(.secondary)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// Every model side by side: the memory it needs against this Mac's, the disk
/// it takes, and the tokens it wrote.
private struct ModelsChart: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let models = (model.modelList?.models ?? []).sorted { ($0.memory_bytes ?? 0) > ($1.memory_bytes ?? 0) }
        let total = Double(model.modelList?.memory_bytes ?? model.overview?.host?.memory_bytes ?? 0)
        let share = Double(model.onboarding?.advice?.share_bytes ?? Int(total * 0.85))
        let topDisk = Double(models.map { $0.bytes ?? 0 }.max() ?? 1)
        let written = models.map { model.ledger.output(of: $0.provider.name, sandboxes: model.sandboxes) }
        let topWritten = Double(written.max() ?? 0)
        if !models.isEmpty, total > 0 {
            Card("Side by side", aside: "memory against this Mac's \(Fmt.mem(total))") {
                Button("Memory") { model.route = .resources }.controlSize(.small)
            } content: {
                Grid(alignment: .leading, horizontalSpacing: 16, verticalSpacing: 9) {
                    GridRow {
                        Text("Model")
                        Text("Memory it needs")
                        Text("On disk")
                        Text("Tokens written")
                    }
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    ForEach(Array(models.enumerated()), id: \.element.id) { i, m in
                        let need = Double(m.memory_bytes ?? m.provider.memory_bytes ?? 0)
                        let up = m.provider.isUp || m.provider.state == "starting"
                        GridRow {
                            HStack(spacing: 7) {
                                Circle().fill(up ? Theme.good : m.provider.installed == true ? Color.secondary.opacity(0.6) : Color.secondary.opacity(0.25)).frame(width: 8, height: 8)
                                Text(m.id).font(Theme.monoSmall).lineLimit(1)
                            }
                            .frame(width: 150, alignment: .leading)
                            .help(m.title)
                            // The whole track is this Mac's memory; the line is the share models may use.
                            HStack(spacing: 8) {
                                GeometryReader { geo in
                                    ZStack(alignment: .leading) {
                                        Capsule().fill(Color.primary.opacity(0.08))
                                        Capsule()
                                            .fill(need > share ? Theme.crit : up ? Theme.good : Theme.ion.opacity(m.provider.installed == true ? 0.85 : 0.4))
                                            .frame(width: max(4, geo.size.width * min(1, need / total)))
                                        Rectangle().fill(Color.primary.opacity(0.45)).frame(width: 1.5).offset(x: geo.size.width * share / total)
                                    }
                                }
                                .frame(height: 9)
                                Text(Fmt.mem(need)).font(.caption).monospacedDigit().foregroundStyle(.secondary).frame(width: 58, alignment: .trailing)
                            }
                            .help("The line is the share of memory models may use: \(Fmt.mem(share)), 85% of this Mac's.")
                            HStack(spacing: 8) {
                                GeometryReader { geo in
                                    ZStack(alignment: .leading) {
                                        Capsule().fill(Color.primary.opacity(0.08))
                                        Capsule().fill(Theme.sealed.opacity(m.provider.installed == true ? 0.85 : 0.3))
                                            .frame(width: max(4, geo.size.width * Double(m.bytes ?? 0) / max(topDisk, 1)))
                                    }
                                }
                                .frame(height: 9)
                                Text(Fmt.bytes(m.bytes)).font(.caption).monospacedDigit().foregroundStyle(.secondary).frame(width: 62, alignment: .trailing)
                            }
                            .frame(width: 210)
                            .help(m.provider.installed == true ? "Downloaded" : "Not downloaded: this is what it would take")
                            HStack(spacing: 8) {
                                GeometryReader { geo in
                                    ZStack(alignment: .leading) {
                                        Capsule().fill(Color.primary.opacity(0.08))
                                        if written[i] > 0 {
                                            Capsule().fill(Theme.sun.opacity(0.9)).frame(width: max(4, geo.size.width * Double(written[i]) / max(topWritten, 1)))
                                        }
                                    }
                                }
                                .frame(height: 9)
                                Text(written[i] > 0 ? Fmt.compact(written[i]) : "–").font(.caption).monospacedDigit().foregroundStyle(.secondary).frame(width: 48, alignment: .trailing)
                            }
                            .frame(width: 170)
                        }
                    }
                }
                HStack(spacing: 14) {
                    legend(Theme.good, "running")
                    legend(Theme.ion, "downloaded")
                    legend(Theme.ion.opacity(0.4), "not downloaded")
                    HStack(spacing: 5) {
                        Rectangle().fill(Color.primary.opacity(0.45)).frame(width: 1.5, height: 11)
                        Text("what models may use: \(Fmt.mem(share))").font(.caption).foregroundStyle(.secondary)
                    }
                    Spacer()
                }
                Text("Each model has an address of its own; one that does not fit beside those running asks to stop them. A sandbox that names no model uses the one that runs, or the default when none or several run. A sandbox takes about 0.4 GB when idle and 2.6 GB at the most.")
                    .font(.caption)
                    .foregroundStyle(.tertiary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private func legend(_ color: Color, _ text: String) -> some View {
        HStack(spacing: 5) {
            LegendDot(color: color)
            Text(text).font(.caption).foregroundStyle(.secondary)
        }
    }
}

struct ModelCard: View {
    @Environment(AppModel.self) private var model
    var item: Model
    var fit: ModelFit?
    var showLog: (Provider) -> Void
    @State private var open = false

    private var p: Provider { item.provider }
    private var busy: Bool { model.isBusy("model-" + p.name) || model.isBusy("model-" + item.id) }

    var body: some View {
        Card {
            HStack(alignment: .top, spacing: 12) {
                Circle()
                    .fill(p.isUp ? Theme.good : p.state == "starting" ? Theme.warn : Color.secondary.opacity(0.35))
                    .frame(width: 10, height: 10)
                    .padding(.top, 6)
                VStack(alignment: .leading, spacing: 6) {
                    HStack(alignment: .firstTextBaseline) {
                        Text(item.title).font(.title3.weight(.semibold)).textSelection(.enabled)
                        Spacer()
                        buttons
                    }
                    Text("\(item.id) · \(item.recipe?.runtime ?? p.kind ?? "")\(p.model.map { " · serves " + $0 } ?? "")")
                        .font(Theme.monoSmall)
                        .foregroundStyle(.secondary)
                        .textSelection(.enabled)
                    chips
                    if let note = item.recipe?.note ?? p.note, !note.isEmpty {
                        Text(note).font(.callout).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                    }
                    if let problem = item.problem ?? p.problem, !problem.isEmpty, p.installed == true {
                        Label("Can't start: " + problem, systemImage: "exclamationmark.triangle.fill").font(.callout).foregroundStyle(Theme.crit)
                    }
                    memoryLine
                    if let d = p.download, d.state != "idle", d.state != "done" || p.installed != true { DownloadLine(download: d) }
                    if p.isUp { stateLine }
                    DisclosureGroup("Files, settings and checks", isExpanded: $open) { details.padding(.top, 6) }
                        .font(.callout)
                }
            }
        }
    }

    @ViewBuilder
    private var chips: some View {
        FlowRow(spacing: 6) {
            if p.isUp { Chip(p.state == "external" ? "running, started outside Groundstop" : "running", tone: .good) }
            if p.state == "starting" { Chip("starting…", tone: .warn) }
            if p.isDefault {
                Chip("default", tone: .accent)
                    .help("A sandbox that names no model uses this one when none, or several, run ([models] default in config.toml)")
            }
            if p.hasFiles || p.downloadable == true {
                Chip(p.installed == true ? "downloaded" : "not downloaded", tone: p.installed == true ? .neutral : .warn)
            }
            fitChip
            if let m = item.recipe?.measured {
                if m.passed == true {
                    Chip("checked" + (Fmt.speed(m.speeds?.decode_tok_s).map { " · " + $0 } ?? ""), tone: .good, icon: "checkmark")
                        .help("Checked \(Fmt.dateTime(m.when)) on \(m.runtime ?? "its runtime"): it answers, calls tools and thinks as an agent needs.")
                } else {
                    Chip("check failed", tone: .crit)
                        .help("Failed: " + (m.checks ?? []).filter { $0.passed != true }.compactMap(\.name).joined(separator: ", "))
                }
            }
            Chip(item.isBuiltin ? "built in" : "yours")
            if item.verified == true { Chip("checksums match", icon: "checkmark.seal") }
        }
    }

    /// Whether it fits this Mac, in the daemon's own sums when it gave them.
    @ViewBuilder
    private var fitChip: some View {
        if let fit {
            if fit.starts == false {
                Chip("too big for this Mac", tone: .crit).help(fit.words)
            } else if fit.comfortable == true {
                Chip("fits · room for \(fit.sandboxes ?? 0) sandboxes", tone: .good).help(fit.words)
            } else {
                Chip("tight · room for \(fit.sandboxes ?? 0)", tone: .warn).help(fit.words)
            }
        }
    }

    private var memoryLine: some View {
        let need = Double(item.memory_bytes ?? p.memory_bytes ?? 0)
        let total = Double(model.modelList?.memory_bytes ?? 0)
        let held = model.memory.entries.first { $0.id == "model-" + p.name }
        return VStack(alignment: .leading, spacing: 3) {
            if need > 0, total > 0 {
                HStack(spacing: 8) {
                    MeterBar(fraction: need / total, tone: need > total * 0.85 ? .crit : need > total * 0.6 ? .warn : .accent).frame(maxWidth: 220)
                    Text("needs about \(Fmt.mem(need)) of memory" + (held.map { " · holds \(Fmt.mem($0.held)) now" } ?? ""))
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    Text("· \(Fmt.bytes(item.bytes)) on disk").font(.caption).foregroundStyle(.tertiary)
                }
            }
        }
    }

    private var stateLine: some View {
        let m = p.metrics
        var parts: [String] = [p.base_url ?? ""]
        if let pid = p.pid { parts.append("process \(pid)") }
        if let s = p.started { parts.append("up " + Fmt.ago(s)) }
        if let w = Fmt.speed(m?.tokens_per_second) { parts.append("writes " + w) }
        if let r = Fmt.speed(m?.prompt_tokens_per_second) { parts.append("reads prompts at " + r) }
        if let m {
            parts.append("\(Fmt.compact(m.tokens_generated)) generated")
            parts.append("\(Int(m.requests_processing ?? 0)) running, \(Int(m.requests_deferred ?? 0)) waiting")
        }
        return Text(parts.filter { !$0.isEmpty }.joined(separator: " · ")).font(.caption).foregroundStyle(.secondary).textSelection(.enabled)
    }

    @ViewBuilder
    private var buttons: some View {
        HStack(spacing: 6) {
            if p.download?.isRunning == true {
                Button("Stop download") { Task { await model.cancelDownload(p) } }
            } else if p.installed != true, p.downloadable == true || item.recipe != nil {
                let resume = (p.download?.bytes_done ?? 0) > 0
                Button("\(resume ? "Resume" : "Download") · \(Fmt.bytes(item.bytes ?? p.download?.bytes_total))") { Task { await model.download(item) } }
                    .buttonStyle(.borderedProminent)
                    .disabled(model.isBusy("download-" + item.id))
            }
            if p.isManaged || item.recipe != nil {
                if p.isUp || p.state == "starting" {
                    Button(busy ? "Stopping…" : "Stop") { Task { await model.stopModel(p) } }.disabled(busy)
                } else if p.installed == true {
                    Button(busy ? "Starting…" : p.served_by != nil ? "Switch to this" : "Start") { Task { await model.startModel(p) } }
                        .buttonStyle(.borderedProminent)
                        .disabled(busy || p.download?.isRunning == true)
                }
            }
            Menu {
                Button("Show the Log") { showLog(p) }.disabled(p.log == nil && !p.isUp)
                if let f = p.files?.first { Button("Show Its Files in Finder") { Finder.reveal(f) } }
                if let s = item.recipeFile { Button("Show Its Recipe in Finder") { Finder.reveal(s) } }
                Button("Copy: groundstop model check \(item.id)") { Clipboard.copy("groundstop model check \(item.id)") }
                Divider()
                if p.installed == true || (p.download?.bytes_done ?? 0) > 0 {
                    Button("Delete Its Files…", role: .destructive) { Task { await model.removeModel(item, files: true) } }.disabled(p.isUp)
                }
                if !item.isBuiltin, item.recipe != nil {
                    Button("Remove the Recipe…", role: .destructive) { Task { await model.removeModel(item, files: false) } }.disabled(p.isUp)
                }
            } label: {
                Image(systemName: "ellipsis")
            }
            .menuIndicator(.hidden)
            .fixedSize()
        }
        .controlSize(.small)
    }

    @ViewBuilder
    private var details: some View {
        VStack(alignment: .leading, spacing: 12) {
            if let files = item.recipe?.files, !files.isEmpty {
                VStack(alignment: .leading, spacing: 4) {
                    SectionTitle("Files", aside: "each checked against its checksum as it arrives")
                    ForEach(Array(files.enumerated()), id: \.offset) { _, f in
                        HStack(alignment: .firstTextBaseline, spacing: 8) {
                            Text(f.role ?? "file").font(.caption).foregroundStyle(.secondary).frame(width: 56, alignment: .leading)
                            VStack(alignment: .leading, spacing: 1) {
                                Text(verbatim: "\(f.repo ?? "")/\(f.path ?? "")").font(Theme.monoSmall).lineLimit(1).truncationMode(.middle).textSelection(.enabled)
                                Text("sha256 \((f.sha256 ?? "").prefix(16))… · revision \((f.revision ?? "").prefix(10))").font(.caption2).foregroundStyle(.tertiary)
                            }
                            Spacer()
                            Text(Fmt.bytes(f.size)).font(.caption).monospacedDigit()
                        }
                    }
                    if let dir = p.files?.first.map({ ($0 as NSString).deletingLastPathComponent }) { PathLine(path: dir) }
                }
            }
            if let serve = item.recipe?.serve {
                VStack(alignment: .leading, spacing: 4) {
                    SectionTitle("How it is served")
                    FlowRow(spacing: 6) {
                        if let c = serve["context"]?.int { Chip("\(Fmt.compact(c)) tokens of context") }
                        if let l = serve["lanes"]?.int { Chip("\(l) conversations at once") }
                        if let pool = serve["pool"]?.int { Chip("pool of \(Fmt.compact(pool))") }
                        if let kv = serve["kv"]?.string { Chip("KV " + kv) }
                        if let d = serve["draft"]?.string, !d.isEmpty { Chip("drafting: " + d) }
                        if serve["images"]?.bool == true { Chip("reads images", icon: "photo") }
                    }
                }
            }
            if let m = item.recipe?.measured {
                VStack(alignment: .leading, spacing: 4) {
                    SectionTitle("Last check", aside: "\(Fmt.dateTime(m.when)) on \(m.runtime ?? "")")
                    ForEach(Array((m.checks ?? []).enumerated()), id: \.offset) { _, c in
                        HStack(alignment: .firstTextBaseline, spacing: 6) {
                            Image(systemName: c.passed == true ? "checkmark.circle.fill" : "xmark.circle.fill")
                                .foregroundStyle(c.passed == true ? Theme.good : Theme.crit)
                                .imageScale(.small)
                            Text(c.name ?? "").font(.callout).frame(width: 150, alignment: .leading)
                            Text(verbatim: c.detail ?? "").font(Theme.monoSmall).foregroundStyle(.secondary).lineLimit(1)
                        }
                    }
                    if let ready = m.ready_seconds { Text("Ready \(String(format: "%.1f", ready)) s after it starts.").font(.caption).foregroundStyle(.secondary) }
                }
            } else if item.recipe != nil {
                VStack(alignment: .leading, spacing: 4) {
                    Text("Not checked yet. A check tries it as an agent would: tools, thinking, images, speed and memory.").font(.caption).foregroundStyle(.secondary)
                    CommandLine_("groundstop model check \(item.id)")
                }
            }
            if let command = p.command, !command.isEmpty {
                VStack(alignment: .leading, spacing: 4) {
                    SectionTitle("The command that serves it")
                    Text(verbatim: command.joined(separator: " ")).font(Theme.monoSmall).foregroundStyle(.secondary).textSelection(.enabled).lineLimit(6)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// A provider that is not a recipe: a server the user runs, or a remote one.
private struct ProviderCard: View {
    @Environment(AppModel.self) private var model
    var provider: Provider
    var showLog: (Provider) -> Void

    var body: some View {
        let p = provider
        Card {
            HStack(alignment: .top, spacing: 12) {
                Circle().fill(p.isUp || p.state == "remote" ? Theme.good : Color.secondary.opacity(0.35)).frame(width: 10, height: 10).padding(.top, 6)
                VStack(alignment: .leading, spacing: 5) {
                    HStack {
                        Text(p.title).font(.title3.weight(.semibold))
                        Spacer()
                        if p.isManaged {
                            if p.isUp || p.state == "starting" {
                                Button("Stop") { Task { await model.stopModel(p) } }
                            } else {
                                Button("Start") { Task { await model.startModel(p) } }.buttonStyle(.borderedProminent)
                            }
                            Button("Log") { showLog(p) }
                        }
                    }
                    .controlSize(.small)
                    Text("\(p.name) · \(p.base_url ?? "")\(p.model.map { " · " + $0 } ?? "")").font(Theme.monoSmall).foregroundStyle(.secondary).textSelection(.enabled)
                    FlowRow(spacing: 6) {
                        Chip(p.standing, tone: p.counts ? .good : p.isOutside ? .warn : .neutral)
                        if p.remote == true { Chip("remote: conversations leave this Mac", tone: .warn) }
                        if p.isOutside { Chip("a server you run: Groundstop never starts or stops it") }
                        if p.isDefault { Chip("default", tone: .accent) }
                    }
                    if let note = p.note, !note.isEmpty { Text(note).font(.callout).foregroundStyle(.secondary) }
                    if p.isOutside {
                        Text(p.counts
                            ? "Nothing to start: it already answers. A new sandbox uses it when you choose it on the start screen, or on Automatic while it is the only model that runs."
                            : "Nothing to start here: Groundstop does not start a server you run. Open it (Ollama, LM Studio…), and it is used as it is.")
                            .font(.callout).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                    }
                    HStack(spacing: 8) {
                        if p.remote != true {
                            Button("New Sandbox with It") {
                                Prefs.shared.newModel = p.name
                                model.route = .newSandbox
                            }
                            .buttonStyle(.borderedProminent)
                        }
                        if p.isOutside, !p.counts {
                            Button("Check Again") { Task { await model.refresh() } }
                        }
                    }
                    .controlSize(.small)
                    CommandLine_("groundstop provider rm \(p.name)").frame(maxWidth: 320)
                }
            }
        }
    }
}

struct DownloadLine: View {
    var download: DownloadState

    var body: some View {
        VStack(alignment: .leading, spacing: 3) {
            if download.isRunning {
                ProgressView(value: download.fraction)
                Text("\(Fmt.bytes(download.bytes_done)) of \(Fmt.bytes(download.bytes_total)) · \(Fmt.percent(download.fraction))"
                    + (download.bytes_per_second.map { " · \(Fmt.bytes($0))/s" } ?? "")
                    + (download.eta_seconds.map { " · \(Fmt.duration(seconds: $0)) left" } ?? ""))
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .monospacedDigit()
            } else if download.state == "failed" {
                Label("Failed: \(download.error ?? "") · \(Fmt.bytes(download.bytes_done)) kept; Resume picks up from there", systemImage: "exclamationmark.triangle.fill")
                    .font(.caption)
                    .foregroundStyle(Theme.crit)
            } else if download.state == "done" {
                Text("Downloaded · \(Fmt.bytes(download.bytes_total))").font(.caption).foregroundStyle(.secondary)
            }
        }
    }
}

/// You do not have to pick from the list: any GGUF model on Hugging Face, or
/// any server you already run.
private struct OwnModelCard: View {
    @Environment(AppModel.self) private var model
    @Binding var adding: Bool
    @Binding var addingServer: Bool

    var body: some View {
        Card("Bring your own") {
            Text("The built-in models are a starting point, not a limit.").font(.callout).foregroundStyle(.secondary)
            HStack(alignment: .top, spacing: 12) {
                option(
                    icon: "square.and.arrow.down", title: "Any GGUF model on Hugging Face",
                    text: "Groundstop reads the repository, picks the largest quantization that fits this Mac, sizes its context, and writes a recipe you can edit.",
                    button: "Add from Hugging Face…") { adding = true }
                option(
                    icon: "server.rack", title: "A model server you run",
                    text: "Ollama, LM Studio or llama-server on this Mac: Groundstop talks to it and never starts or stops it.",
                    button: "Add a server…") { addingServer = true }
            }
            if let dir = model.modelList?.recipe_dir {
                HStack(spacing: 6) {
                    Text("Your recipes are files you can read and edit, in").font(.caption).foregroundStyle(.secondary)
                    PathLine(path: dir)
                }
            }
        }
    }

    private func option(icon: String, title: String, text: String, button: String, action: @escaping () -> Void) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Label(title, systemImage: icon).font(.headline)
            Text(text).font(.callout).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            Button(button, action: action)
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .topLeading)
        .background(Color.primary.opacity(0.04), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
    }
}

private struct RuntimesCard: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let runtimes = model.modelList?.runtimes ?? []
        if !runtimes.isEmpty {
            Card("Runtimes", aside: "the programs that serve models") {
                ForEach(runtimes) { r in
                    VStack(alignment: .leading, spacing: 4) {
                        HStack(spacing: 6) {
                            Text(r.name).font(.headline)
                            Chip(r.kind == "builtin" ? "built in" : r.kind == "user" ? "yours" : "external")
                            if let v = r.in_use, !v.isEmpty { Chip("in use: " + v, tone: .accent) }
                            if let u = r.update, !u.isEmpty { Chip("update: " + u, tone: .warn).help("groundstop runtime update \(r.name)") }
                            if r.trusted == false { Chip("not trusted", tone: .crit) }
                            Spacer()
                        }
                        if let about = r.about { Text(about).font(.callout).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true) }
                        if let inst = r.installed, !inst.isEmpty {
                            Text("Installed: " + inst.joined(separator: ", ")).font(.caption).foregroundStyle(.secondary)
                        }
                        if let prog = r.program ?? r.file { PathLine(path: prog) }
                    }
                    if r.id != runtimes.last?.id { Divider() }
                }
            }
        }
    }
}

/// The Hugging Face token: why one helps, where it is kept, and whether
/// downloads carry it.
struct TokenCard: View {
    @Environment(Prefs.self) private var prefs
    @State private var store = HFTokenStore.shared
    @State private var editing = false
    @State private var entry = ""

    var body: some View {
        @Bindable var prefs = prefs
        Card("Hugging Face token", aside: "optional") {
            Text("Models download from Hugging Face. A token is needed for repositories that ask you to accept their terms, and downloads without one are slower when the Hub is busy. It is sent with the request that starts a download and nowhere else; the daemon keeps it nowhere.")
                .font(.callout)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            HStack(spacing: 8) {
                Image(systemName: store.source == .none ? "key" : "key.fill").foregroundStyle(store.source == .none ? AnyShapeStyle(.secondary) : AnyShapeStyle(Theme.good))
                Text(store.source.words + (store.hint.isEmpty ? "" : " (\(store.hint))")).font(.callout)
                Spacer()
                if store.source != .none {
                    Toggle("Use it for downloads", isOn: $prefs.useHFToken).toggleStyle(.switch).controlSize(.small)
                }
                Button(store.source == .keychain ? "Change…" : "Enter a token…") { editing = true }.controlSize(.small)
                if store.source == .keychain {
                    Button("Forget") { store.set("") }.controlSize(.small)
                }
            }
            if editing {
                HStack {
                    SecureField("hf_…", text: $entry).textFieldStyle(.roundedBorder).onSubmit { save() }
                    Button("Save in Keychain") { save() }.disabled(entry.trimmingCharacters(in: .whitespaces).isEmpty)
                    Button("Cancel") {
                        editing = false
                        entry = ""
                    }
                }
                Text("Make a token with read access at huggingface.co/settings/tokens.").font(.caption).foregroundStyle(.secondary).textSelection(.enabled)
            }
        }
        .task { store.load() }
    }

    private func save() {
        store.set(entry)
        entry = ""
        editing = false
    }
}

// MARK: - Sheets

/// A recipe from a GGUF repository of Hugging Face, made by the command line:
/// the daemon takes a new model from a terminal only, and the app runs that
/// command for the user, who sees what it printed.
struct AddModelSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    @State private var repo = ""
    @State private var quant = ""
    @State private var context = ""
    @State private var name = ""
    @State private var pull = true
    @State private var running = false
    @State private var output = ""
    @State private var done = false

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Add a model from Hugging Face").font(.title2.weight(.semibold))
            Text("Give a repository that holds GGUF files. Groundstop lists its files with their checksums, reads the model's header to size its memory, picks the largest quantization that fits this Mac, and works out how an agent turns its thinking on and off.")
                .font(.callout)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            Form {
                TextField("Repository", text: $repo, prompt: Text("owner/name, such as unsloth/Qwen4-35B-A3B-GGUF"))
                TextField("Quantization", text: $quant, prompt: Text("the largest that fits (or Q4_K_M, UD-Q4_K_XL…)"))
                TextField("Context per conversation", text: $context, prompt: Text("65536 tokens, or less if the model was trained for less"))
                TextField("Name in Groundstop", text: $name, prompt: Text("from the repository and quantization"))
                Toggle("Download it at once", isOn: $pull)
            }
            .formStyle(.columns)
            if !output.isEmpty {
                ScrollView {
                    Text(verbatim: output).font(Theme.monoSmall).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading).padding(8)
                }
                .frame(height: 170)
                .background(Color.primary.opacity(0.05), in: RoundedRectangle(cornerRadius: 8))
            }
            Text("Runs: " + command.joined(separator: " ")).font(Theme.monoSmall).foregroundStyle(.tertiary).textSelection(.enabled).lineLimit(2)
            HStack {
                if running { ProgressView().controlSize(.small) }
                Spacer()
                Button(done ? "Close" : "Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
                if !done {
                    Button("Add the Model") { add() }
                        .buttonStyle(.borderedProminent)
                        .keyboardShortcut(.defaultAction)
                        .disabled(running || !validRepo)
                }
            }
        }
        .padding(22)
        .frame(width: 640)
    }

    private var validRepo: Bool {
        cleanRepo.range(of: #"^[A-Za-z0-9][A-Za-z0-9._-]*/[A-Za-z0-9][A-Za-z0-9._-]*$"#, options: .regularExpression) != nil
    }

    /// The repository, also when a whole address was pasted.
    private var cleanRepo: String {
        var r = repo.trimmingCharacters(in: .whitespacesAndNewlines)
        for prefix in ["https://huggingface.co/", "http://huggingface.co/", "huggingface.co/", "hf.co/"] where r.hasPrefix(prefix) {
            r = String(r.dropFirst(prefix.count))
        }
        return r.split(separator: "/").prefix(2).joined(separator: "/")
    }

    private var command: [String] {
        var c = ["groundstop", "model", "add", cleanRepo.isEmpty ? "<owner/repo>" : cleanRepo, "--yes"]
        if !quant.trimmingCharacters(in: .whitespaces).isEmpty { c += ["--quant", quant.trimmingCharacters(in: .whitespaces)] }
        if let n = Int(context.trimmingCharacters(in: .whitespaces)), n > 0 { c += ["--context", String(n)] }
        if !name.trimmingCharacters(in: .whitespaces).isEmpty { c += ["--id", name.trimmingCharacters(in: .whitespaces)] }
        if pull { c.append("--pull") }
        return c
    }

    private func add() {
        running = true
        output = ""
        Task {
            defer { running = false }
            do {
                var env: [String: String] = [:]
                if let token = HFTokenStore.shared.current() { env["HF_TOKEN"] = token }
                let r = try await CLI.run(Array(command.dropFirst()), extraEnv: env) { line in
                    Task { @MainActor in output += line + "\n" }
                }
                if output.isEmpty { output = r.output }
                done = r.ok
                if r.ok {
                    model.toast(pull ? "Added. Its download is under way." : "Added. Download it from the list.")
                    await model.refresh()
                }
            } catch {
                output += error.words + "\n"
            }
        }
    }
}

/// A server the user already runs. Its address is on this Mac, so nothing
/// leaves it; a remote address is for the command line, which says what that
/// means before it adds one.
struct AddServerSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    @State private var name = "mine"
    @State private var url = "http://127.0.0.1:11434"
    @State private var served = ""
    @State private var output = ""
    @State private var running = false

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Add a model server you run").font(.title2.weight(.semibold))
            Text("For Ollama, LM Studio, llama-server or anything else that speaks the OpenAI chat API on this Mac. Groundstop asks it for answers and never starts or stops it.")
                .font(.callout)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            Form {
                TextField("Name", text: $name, prompt: Text("a short name, such as ollama"))
                TextField("Address", text: $url, prompt: Text("http://127.0.0.1:11434"))
                TextField("Model to ask for", text: $served, prompt: Text("as the server names it, such as qwen4:35b"))
            }
            .formStyle(.columns)
            HStack(spacing: 8) {
                ForEach([("Ollama", "http://127.0.0.1:11434"), ("LM Studio", "http://127.0.0.1:1234"), ("llama-server", "http://127.0.0.1:8080")], id: \.0) { preset in
                    Button(preset.0) { url = preset.1 }.controlSize(.small)
                }
            }
            if !isLocal {
                Banner("This address is not on this Mac. A provider anywhere else sends the conversation off this computer, and is added from a terminal, which explains what that means: groundstop provider add", tone: .warn)
            }
            if !output.isEmpty { Text(verbatim: output).font(Theme.monoSmall).textSelection(.enabled) }
            HStack {
                if running { ProgressView().controlSize(.small) }
                Spacer()
                Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
                Button("Add the Server") { add() }
                    .buttonStyle(.borderedProminent)
                    .keyboardShortcut(.defaultAction)
                    .disabled(running || !isLocal || name.isEmpty || served.isEmpty)
            }
        }
        .padding(22)
        .frame(width: 560)
    }

    private var isLocal: Bool {
        guard let host = URL(string: url.trimmingCharacters(in: .whitespaces))?.host else { return false }
        return host == "127.0.0.1" || host == "localhost" || host == "::1" || host == "[::1]"
    }

    private func add() {
        running = true
        Task {
            defer { running = false }
            do {
                let r = try await CLI.run(["provider", "add", name, "--url", url.trimmingCharacters(in: .whitespaces), "--model", served])
                output = r.output.trimmingCharacters(in: .whitespacesAndNewlines)
                if r.ok {
                    model.toast("Added \(name).")
                    await model.refresh()
                    dismiss()
                }
            } catch {
                output = error.words
            }
        }
    }
}

/// The output of a model server, followed while the sheet is open.
struct ProviderLogSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    var provider: Provider
    @State private var text = ""
    @State private var path = ""
    @State private var offset: Int?
    @State private var running = false
    @State private var missing = false
    @State private var position = ScrollPosition(edge: .bottom)

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack {
                VStack(alignment: .leading, spacing: 2) {
                    Text("Log of \(provider.title)").font(.title3.weight(.semibold))
                    if !path.isEmpty { PathLine(path: path) }
                }
                Spacer()
                if !running, !text.isEmpty { Chip("not running: this is the output of its last run") }
                Button("Done") { dismiss() }.keyboardShortcut(.cancelAction)
            }
            .padding(14)
            Divider()
            ScrollView {
                Text(verbatim: missing ? "Groundstop has not started this model's server yet, so there is no log." : text.isEmpty ? "No output yet." : text)
                    .font(Theme.monoSmall)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(12)
            }
            .defaultScrollAnchor(.bottom)
            .scrollPosition($position)
            .onChange(of: text.count) { _, _ in position.scrollTo(edge: .bottom) }
            .background(Color(nsColor: .textBackgroundColor))
        }
        .frame(width: 900, height: 600)
        .every(2) { await load() }
    }

    private func load() async {
        do {
            let log = try await model.client.providerLog(provider.name, after: offset)
            path = log.path ?? path
            running = log.running ?? false
            if let t = log.text, !t.isEmpty {
                text += t
                if text.count > 600_000 { text = String(text.suffix(400_000)) }
            }
            offset = log.to ?? offset
        } catch {
            if error.daemonCode == "not_found" { missing = true }
        }
    }
}
