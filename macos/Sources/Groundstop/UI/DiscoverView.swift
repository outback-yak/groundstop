import SwiftUI

/// Models › Discover: the catalog of models the Groundstop team ran on real
/// Macs (catalog/README.md), each against this Mac's memory, with the one
/// that suits this Mac best at the top and a button that gets it.
struct DiscoverView: View {
    @Environment(AppModel.self) private var model
    @State private var filter: DiscoverFilter = .all
    @State private var search = ""
    /// The Models screen's own sheets: a GGUF repository, or a server you run.
    var addFromHub: () -> Void = {}
    var addServer: () -> Void = {}
    private var store: CatalogStore { CatalogStore.shared }

    var body: some View {
        let mac = MacFit(model: model)
        let entries = store.entries
        let shown = entries.filter { filter.admits($0, mac: mac) && matches($0) }
        VStack(alignment: .leading, spacing: 16) {
            DiscoverHero(entries: entries, mac: mac)
            if let pick = pick(entries, mac: mac) {
                PickCard(entry: pick, mac: mac)
            }
            HStack(spacing: 10) {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 6) {
                        ForEach(DiscoverFilter.allCases) { f in
                            FilterPill(filter: f, count: entries.filter { f.admits($0, mac: mac) }.count, selected: filter == f) { filter = f }
                        }
                    }
                }
                TextField("Search models", text: $search)
                    .textFieldStyle(.roundedBorder)
                    .frame(width: 200)
            }
            if store.catalog == nil {
                Card {
                    HStack(spacing: 10) {
                        if store.loading { ProgressView().controlSize(.small) }
                        Text(store.loading ? "Reading the catalog…" : "The catalog could not be read: \(store.problem ?? "no copy is at hand").")
                            .foregroundStyle(.secondary)
                    }
                }
            } else if shown.isEmpty {
                Card { Text("No model in the catalog matches.").foregroundStyle(.secondary) }
            }
            // Your own model is always the last card, whatever the filter.
            LazyVGrid(columns: [GridItem(.adaptive(minimum: 310), spacing: 14, alignment: .top)], alignment: .leading, spacing: 14) {
                ForEach(shown) { e in CatalogCard(entry: e, mac: mac) }
                OwnModelTile(addFromHub: addFromHub, addServer: addServer)
            }
        }
        .task { await store.load() }
        .sheet(item: Binding(
            get: { model.catalogDetail.flatMap { id in store.entries.first { $0.id == id } } },
            set: { model.catalogDetail = $0?.id }
        )) { e in
            CatalogDetailSheet(entry: e).environment(model)
        }
    }

    private func matches(_ e: CatalogEntry) -> Bool {
        let q = search.trimmingCharacters(in: .whitespaces).lowercased()
        guard !q.isEmpty else { return true }
        return ([e.name, e.maker, e.summary, e.variant ?? "", e.id, e.parameters ?? ""] + e.allTags)
            .contains { $0.lowercased().contains(q) }
    }

    /// The best model for this Mac: of the verified ones that fit and need
    /// nothing else, the one made for the biggest Mac this one is; the
    /// featured one when two are.
    private func pick(_ entries: [CatalogEntry], mac: MacFit) -> CatalogEntry? {
        let runtimes = Set((model.modelList?.runtimes ?? []).map(\.name))
        let candidates = entries.filter { e in
            e.isVerified && mac.fit(e) != .tooBig && (e.mac_memory_gb ?? 0) <= max(mac.gb, 1)
                && (runtimes.isEmpty || e.runtime.map(runtimes.contains) ?? false)
        }
        // The team's featured model when this Mac is big enough for it, else
        // the one made for the biggest Mac this one is.
        if let featured = candidates.first(where: { $0.featured == true }) { return featured }
        return candidates.max { ($0.mac_memory_gb ?? 0) < ($1.mac_memory_gb ?? 0) }
    }
}

// MARK: - This Mac

/// This Mac's memory, and how a model sits in it, in the sums the Models
/// screen uses: models may use 85% of it, a sandbox takes up to 2.6 GB.
struct MacFit {
    enum Fit { case comfortable, tight, tooBig, unknown }

    var total: Double
    var share: Double

    @MainActor init(model: AppModel) {
        total = Double(model.modelList?.memory_bytes ?? model.overview?.host?.memory_bytes ?? Int(model.memory.system.total))
        share = Double(model.onboarding?.advice?.share_bytes ?? Int(total * 0.85))
    }

    /// The memory the Mac was sold with, in GB.
    var gb: Int { Int((total / 1_073_741_824).rounded()) }

    func fit(_ e: CatalogEntry) -> Fit {
        guard total > 0 else { return .unknown }
        if let need = e.memory_bytes.map(Double.init) {
            if need > share { return .tooBig }
            return share - need >= 4 * 2.6 * 1_073_741_824 ? .comfortable : .tight
        }
        if let g = e.mac_memory_gb { return g <= gb ? .comfortable : .tooBig }
        return .unknown
    }

    func sandboxes(_ e: CatalogEntry) -> Int {
        guard let need = e.memory_bytes else { return 0 }
        return max(0, Int((share - Double(need)) / (2.6 * 1_073_741_824)))
    }
}

enum DiscoverFilter: String, CaseIterable, Identifiable {
    case all, fits, coding, vision, small, testing
    var id: String { rawValue }

    var title: String {
        switch self {
        case .all: return "All"
        case .fits: return "Fits this Mac"
        case .coding: return "Coding"
        case .vision: return "Reads images"
        case .small: return "Small Macs"
        case .testing: return "Being tested"
        }
    }

    var icon: String {
        switch self {
        case .all: return "square.grid.2x2"
        case .fits: return "checkmark.circle"
        case .coding: return "chevron.left.forwardslash.chevron.right"
        case .vision: return "eye"
        case .small: return "laptopcomputer"
        case .testing: return "flask"
        }
    }

    func admits(_ e: CatalogEntry, mac: MacFit) -> Bool {
        switch self {
        case .all: return true
        case .fits: return e.isVerified && mac.fit(e) != .tooBig
        case .coding: return e.allTags.contains("coding")
        case .vision: return e.images == true || e.allTags.contains("vision")
        case .small: return (e.mac_memory_gb ?? 999) <= 32
        case .testing: return !e.isVerified
        }
    }
}

/// What a tag says, and its icon.
enum CatalogTag {
    static func words(_ tag: String) -> String {
        switch tag {
        case "coding": return "coding"
        case "agents": return "agents"
        case "vision": return "reads images"
        case "thinking": return "thinks"
        case "long-context": return "long context"
        case "fast": return "fast"
        case "small": return "small Macs"
        case "big": return "big Macs"
        case "preview": return "preview"
        default: return tag
        }
    }

    static func icon(_ tag: String) -> String {
        switch tag {
        case "coding": return "chevron.left.forwardslash.chevron.right"
        case "agents": return "gearshape.2"
        case "vision": return "eye"
        case "thinking": return "brain"
        case "long-context": return "text.alignleft"
        case "fast": return "hare"
        case "small": return "laptopcomputer"
        case "big": return "mountain.2"
        case "preview": return "sparkles"
        default: return "tag"
        }
    }
}

// MARK: - Where an entry stands on this Mac

/// An entry against what the daemon lists: whether it is here, downloading,
/// running, or has a newer recipe in the catalog.
struct CatalogState {
    enum Kind: Equatable { case testing, tryIt, get, download, downloading, downloaded, running, update, needsRuntime, tooBig }

    var kind: Kind
    var model: Model?

    @MainActor init(_ e: CatalogEntry, app: AppModel, mac: MacFit) {
        let m = app.modelList?.models?.first { $0.id == e.id }
        model = m
        if !e.isVerified && e.recipe == nil {
            kind = .testing
        } else if let m {
            let p = m.provider
            if p.isUp || p.state == "starting" {
                kind = .running
            } else if p.download?.isRunning == true {
                kind = .downloading
            } else if let text = CatalogStore.installedText(m), let want = e.recipe_sha256, CatalogStore.sha256(text) != want, e.builtin != true {
                kind = .update
            } else if p.installed == true {
                kind = .downloaded
            } else {
                kind = mac.fit(e) == .tooBig ? .tooBig : .download
            }
        } else if mac.fit(e) == .tooBig {
            kind = .tooBig
        } else if let rt = e.runtime, !(app.modelList?.runtimes ?? []).contains(where: { $0.name == rt }), app.modelList != nil {
            kind = .needsRuntime
        } else {
            kind = e.isVerified ? .get : .tryIt
        }
    }
}

/// The button that does the next thing for an entry.
struct CatalogAction: View {
    @Environment(AppModel.self) private var model
    var entry: CatalogEntry
    var mac: MacFit
    var large = false
    @State private var askReplace = false
    @State private var askTry = false

    var body: some View {
        let state = CatalogState(entry, app: model, mac: mac)
        let busy = CatalogStore.shared.installing.contains(entry.id) || model.isBusy("download-" + entry.id)
        Group {
            switch state.kind {
            case .testing:
                Label("Being tested", systemImage: "flask").foregroundStyle(.secondary)
            case .running:
                Label("Running", systemImage: "circle.fill").foregroundStyle(Theme.good)
            case .downloaded:
                Label("On this Mac", systemImage: "checkmark.circle.fill").foregroundStyle(Theme.good)
            case .downloading:
                if let d = state.model?.provider.download {
                    HStack(spacing: 6) {
                        ProgressView(value: d.fraction).frame(width: 70)
                        Text(Fmt.percent(d.fraction)).font(.caption).monospacedDigit().foregroundStyle(.secondary)
                    }
                }
            case .tooBig:
                Label("Needs a \(entry.mac_memory_gb ?? 0) GB Mac", systemImage: "memorychip").foregroundStyle(.secondary)
            case .needsRuntime:
                Button { model.catalogDetail = entry.id } label: { Label("Needs a runtime", systemImage: "wrench.and.screwdriver") }
                    .help(entry.requires ?? "This model's runtime is not on this Mac.")
            case .download:
                button("Download", icon: "arrow.down.circle", busy: busy) {
                    if let m = state.model { Task { await model.download(m) } }
                }
            case .update:
                button("Update", icon: "arrow.triangle.2.circlepath", busy: busy) { askReplace = true }
                    .help("The catalog has another version of this recipe than the one in your recipes folder.")
                    .alert("Replace your recipe for \(entry.id)?", isPresented: $askReplace) {
                        Button("Replace") { Task { await CatalogStore.shared.install(entry, replace: true, app: model) } }
                        Button("Cancel", role: .cancel) {}
                    } message: {
                        Text("The catalog's recipe takes the place of \(state.model?.recipeFile.map(Paths.tilde) ?? "yours"), and any change you made to that file is lost. Files already downloaded are kept; any the new recipe names that are missing are downloaded.")
                    }
            case .tryIt:
                button("Try it", icon: "flask", busy: busy) { askTry = true }
                    .help("Not yet run by the Groundstop team. Adds the recipe and downloads \(Fmt.bytes(entry.download_bytes)), each file checked against its checksum.")
                    .alert("Try \(entry.name)?", isPresented: $askTry) {
                        Button("Add and Download") { Task { await CatalogStore.shared.install(entry, app: model) } }
                        Button("Cancel", role: .cancel) {}
                    } message: {
                        Text("Nobody on the Groundstop team has run this recipe yet. Its files are pinned by checksum, but it may not start, call tools or think as an agent needs, and the \(Fmt.mem(entry.memory_bytes)) of memory is an estimate. It downloads \(Fmt.bytes(entry.download_bytes)). Run groundstop model check \(entry.id) before giving it real work.")
                    }
            case .get:
                button("Get", icon: "arrow.down.circle.fill", busy: busy) {
                    Task { await CatalogStore.shared.install(entry, app: model) }
                }
                .help("Adds the recipe with groundstop model add and downloads \(Fmt.bytes(entry.download_bytes)), each file checked against its checksum.")
            }
        }
        .font(large ? .body.weight(.medium) : .callout.weight(.medium))
        .controlSize(large ? .large : .regular)
    }

    private func button(_ title: String, icon: String, busy: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: 5) {
                if busy { ProgressView().controlSize(.mini) } else { Image(systemName: icon) }
                Text(title)
            }
        }
        .buttonStyle(.borderedProminent)
        .disabled(busy)
    }
}

// MARK: - Pieces

/// The maker as a coloured tile with its initial: no logos of other companies.
struct MakerBadge: View {
    var maker: String
    var size: CGFloat = 38

    private var colors: [Color] {
        switch maker.lowercased() {
        case "qwen": return [Color(hex: 0x6F5BF5), Color(hex: 0x9B6BFF)]
        case "mistral": return [Color(hex: 0xF0702C), Color(hex: 0xFFB13B)]
        case "meta": return [Color(hex: 0x1877F2), Color(hex: 0x37B6FF)]
        case "google": return [Color(hex: 0x2F9E57), Color(hex: 0x5CC77F)]
        default:
            // Stable across runs: the sum of the name's letters, not its hash.
            let pairs: [(UInt32, UInt32)] = [(0x3A7D8C, 0x5FB3C4), (0x8C3A6B, 0xC45F9A), (0x6B7A3A, 0x9BAF5C)]
            let n = maker.unicodeScalars.reduce(0) { $0 + Int($1.value) }
            let pair = pairs[n % pairs.count]
            return [Color(hex: pair.0), Color(hex: pair.1)]
        }
    }

    var body: some View {
        RoundedRectangle(cornerRadius: size * 0.28, style: .continuous)
            .fill(LinearGradient(colors: colors, startPoint: .topLeading, endPoint: .bottomTrailing))
            .frame(width: size, height: size)
            .overlay(
                Text(String(maker.prefix(1)).uppercased())
                    .font(.system(size: size * 0.48, weight: .bold, design: .rounded))
                    .foregroundStyle(.white)
            )
            .shadow(color: colors[0].opacity(0.35), radius: 4, y: 2)
            .accessibilityLabel(maker)
    }
}

/// Verified or being tested, as a seal.
struct CatalogSeal: View {
    var entry: CatalogEntry

    private var verifiedWords: String {
        var s = "Run with Groundstop"
        if let on = entry.check?.on { s += " on an " + on }
        if let d = entry.check?.date { s += ", " + Fmt.day(d) }
        return s + ", and passed groundstop model check."
    }

    var body: some View {
        if entry.isVerified {
            Label("Verified", systemImage: "checkmark.seal.fill")
                .font(.caption.weight(.semibold))
                .foregroundStyle(Theme.good)
                .help(verifiedWords)
        } else {
            Label("Testing", systemImage: "flask.fill")
                .font(.caption.weight(.semibold))
                .foregroundStyle(Theme.warn)
                .help("The Groundstop team is trying it. It is offered once it passes.")
        }
    }
}

/// This Mac's memory with the model's need laid on it.
struct FitMeter: View {
    var entry: CatalogEntry
    var mac: MacFit

    var body: some View {
        let need = Double(entry.memory_bytes ?? 0)
        let fit = mac.fit(entry)
        let tone: Color = fit == .tooBig ? Theme.crit : fit == .tight ? Theme.warn : Theme.good
        VStack(alignment: .leading, spacing: 4) {
            GeometryReader { geo in
                ZStack(alignment: .leading) {
                    Capsule().fill(Color.primary.opacity(0.08))
                    if mac.total > 0, need > 0 {
                        Capsule().fill(tone.gradient).frame(width: max(5, geo.size.width * min(1, need / mac.total)))
                        Rectangle().fill(Color.primary.opacity(0.4)).frame(width: 1.5).offset(x: geo.size.width * mac.share / mac.total)
                    }
                }
            }
            .frame(height: 7)
            Text(words(fit: fit, need: need))
                .font(.caption)
                .foregroundStyle(fit == .tooBig ? AnyShapeStyle(Theme.crit) : AnyShapeStyle(.secondary))
                .lineLimit(1)
        }
        .help("The bar is this Mac's \(Fmt.mem(mac.total)); the line is what models may use, \(Fmt.mem(mac.share)).")
    }

    private func words(fit: MacFit.Fit, need: Double) -> String {
        let needs = need > 0 ? "Needs \(Fmt.mem(need))" : "For a \(entry.mac_memory_gb ?? 0) GB Mac"
        switch fit {
        case .comfortable: return "\(needs) · fits your \(mac.gb) GB, room for \(mac.sandboxes(entry)) sandboxes"
        case .tight: return "\(needs) · tight on your \(mac.gb) GB"
        case .tooBig: return "\(needs) · too big for your \(mac.gb) GB"
        case .unknown: return needs
        }
    }
}

private struct Stat: View {
    var value: String
    var name: String
    var icon: String

    var body: some View {
        VStack(alignment: .leading, spacing: 1) {
            HStack(spacing: 4) {
                Image(systemName: icon).font(.caption2).foregroundStyle(.tertiary)
                Text(value).font(.system(.callout, design: .rounded).weight(.semibold)).monospacedDigit()
            }
            Text(name).font(.caption2).foregroundStyle(.secondary)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

private struct FilterPill: View {
    var filter: DiscoverFilter
    var count: Int
    var selected: Bool
    var action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack(spacing: 5) {
                Image(systemName: filter.icon).imageScale(.small)
                Text(filter.title)
                Text("\(count)").monospacedDigit().foregroundStyle(selected ? AnyShapeStyle(.white.opacity(0.8)) : AnyShapeStyle(.tertiary))
            }
            .font(.callout.weight(.medium))
            .padding(.horizontal, 11)
            .padding(.vertical, 5)
            .foregroundStyle(selected ? AnyShapeStyle(.white) : AnyShapeStyle(.primary))
            .background(selected ? AnyShapeStyle(Theme.ion) : AnyShapeStyle(Color.primary.opacity(0.06)), in: Capsule())
            .contentShape(Capsule())
        }
        .buttonStyle(.plain)
    }
}

// MARK: - The hero

private struct DiscoverHero: View {
    var entries: [CatalogEntry]
    var mac: MacFit
    private var store: CatalogStore { CatalogStore.shared }

    var body: some View {
        let verified = entries.filter(\.isVerified)
        let fits = verified.filter { mac.fit($0) != .tooBig }
        let testing = entries.count - verified.count
        HStack(alignment: .center, spacing: 20) {
            VStack(alignment: .leading, spacing: 10) {
                Text("Models we have tried")
                    .font(.system(size: 26, weight: .semibold, design: .serif))
                Text("Every verified model here was run with Groundstop on a real Mac and passed its checks: tool calls, a thinking budget, images. Each comes as a recipe with its files pinned by checksum, so what downloads is what was tried. Models being tested are marked, and say so before they download.")
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: 560, alignment: .leading)
                HStack(spacing: 22) {
                    figure("\(verified.count)", "verified", Theme.good)
                    figure("\(fits.count)", "fit your \(mac.gb) GB", Theme.ion)
                    figure("\(testing)", "being tested", Theme.warn)
                }
                .padding(.top, 2)
                HStack(spacing: 8) {
                    Image(systemName: originIcon).foregroundStyle(.tertiary)
                    Text(originWords).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                    Button {
                        Task { await store.load(force: true) }
                    } label: {
                        if store.loading { ProgressView().controlSize(.mini) } else { Image(systemName: "arrow.clockwise") }
                    }
                    .buttonStyle(.borderless)
                    .help("Read the catalog again from GitHub")
                }
            }
            Spacer(minLength: 8)
            Mascot(size: 150)
                .padding(.trailing, 6)
        }
        .padding(.horizontal, 24)
        .padding(.vertical, 20)
        .background {
            ZStack {
                RoundedRectangle(cornerRadius: 20, style: .continuous).fill(.background.secondary)
                // A horizon: dawn over the ground line, the brand's own picture.
                LinearGradient(colors: [Theme.sun.opacity(0.0), Theme.sun.opacity(0.14)], startPoint: .top, endPoint: .bottom)
                RadialGradient(colors: [Theme.sun.opacity(0.32), .clear], center: UnitPoint(x: 0.9, y: 0.55), startRadius: 10, endRadius: 300)
                RadialGradient(colors: [Theme.ion.opacity(0.18), .clear], center: UnitPoint(x: 0.0, y: 0.0), startRadius: 10, endRadius: 520)
                VStack {
                    Spacer()
                    Rectangle().fill(Color.primary.opacity(0.08)).frame(height: 1.5)
                        .padding(.bottom, 22)
                }
            }
            .clipShape(RoundedRectangle(cornerRadius: 20, style: .continuous))
        }
        .overlay(RoundedRectangle(cornerRadius: 20, style: .continuous).strokeBorder(Color.primary.opacity(0.07)))
    }

    private var originIcon: String {
        switch store.origin {
        case .network: return "checkmark.icloud"
        case .cached: return "clock.arrow.circlepath"
        case .bundled: return "shippingbox"
        case .none: return "icloud.slash"
        }
    }

    private var originWords: String {
        var s: String
        switch store.origin {
        case .network: s = "From GitHub, read \(store.fetched.map { Fmt.ago($0) } ?? "now")"
        case .cached: s = "The copy read from GitHub \(store.fetched.map { Fmt.ago($0) + " ago" } ?? "earlier")"
        case .bundled: s = "The copy that came with this app"
        case .none: s = "No catalog yet"
        }
        if store.origin != .network, let p = store.problem { s += " · GitHub could not be reached: \(p)" }
        return s
    }

    private func figure(_ value: String, _ name: String, _ color: Color) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            Text(value).font(.system(size: 24, weight: .semibold, design: .rounded)).monospacedDigit().foregroundStyle(color)
            Text(name).font(.caption).foregroundStyle(.secondary)
        }
    }
}

// MARK: - Our pick

private struct PickCard: View {
    @Environment(AppModel.self) private var model
    var entry: CatalogEntry
    var mac: MacFit

    var body: some View {
        HStack(alignment: .center, spacing: 16) {
            MakerBadge(maker: entry.maker, size: 52)
            VStack(alignment: .leading, spacing: 5) {
                HStack(spacing: 8) {
                    Label("Our pick for your \(mac.gb) GB Mac", systemImage: "star.fill")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(Theme.sun.mix(with: .orange, by: 0.35))
                    CatalogSeal(entry: entry)
                }
                Text(entry.title).font(.title3.weight(.semibold))
                Text(entry.summary).foregroundStyle(.secondary).lineLimit(2)
                HStack(spacing: 16) {
                    if let s = Fmt.speed(entry.check?.decode_tok_s) { tiny("hare", "writes " + s) }
                    tiny("memorychip", "needs \(Fmt.mem(entry.memory_bytes))")
                    tiny("arrow.down.circle", Fmt.bytes(entry.download_bytes))
                }
                .padding(.top, 2)
            }
            Spacer(minLength: 8)
            VStack(alignment: .trailing, spacing: 8) {
                CatalogAction(entry: entry, mac: mac, large: true)
                Button("Details") { model.catalogDetail = entry.id }.buttonStyle(.link)
            }
        }
        .padding(16)
        .background {
            RoundedRectangle(cornerRadius: 14, style: .continuous)
                .fill(LinearGradient(colors: [Theme.ion.opacity(0.10), Theme.sun.opacity(0.08)], startPoint: .leading, endPoint: .trailing))
        }
        .overlay(RoundedRectangle(cornerRadius: 14, style: .continuous).strokeBorder(Theme.ion.opacity(0.25)))
    }

    private func tiny(_ icon: String, _ text: String) -> some View {
        Label(text, systemImage: icon).font(.caption).foregroundStyle(.secondary).labelStyle(.titleAndIcon)
    }
}

// MARK: - A card

struct CatalogCard: View {
    @Environment(AppModel.self) private var model
    var entry: CatalogEntry
    var mac: MacFit
    @State private var hover = false

    var body: some View {
        VStack(alignment: .leading, spacing: 11) {
            HStack(alignment: .top, spacing: 11) {
                MakerBadge(maker: entry.maker)
                VStack(alignment: .leading, spacing: 1) {
                    Text(entry.name).font(.headline).lineLimit(1)
                    if let v = entry.variant {
                        Text(v).font(.callout.weight(.medium)).foregroundStyle(Theme.ion).lineLimit(1)
                    }
                    Text([entry.maker, entry.parameters].compactMap { $0 }.joined(separator: " · "))
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }
                Spacer(minLength: 4)
                CatalogSeal(entry: entry)
            }
            Text(entry.summary)
                .font(.callout)
                .foregroundStyle(.secondary)
                .lineLimit(3, reservesSpace: true)
            if entry.recipe != nil {
                HStack(spacing: 6) {
                    Stat(value: (entry.isVerified ? "" : "~") + Fmt.mem(entry.memory_bytes), name: entry.isVerified ? "memory" : "est. memory", icon: "memorychip")
                    Stat(value: Fmt.bytes(entry.download_bytes), name: "download", icon: "arrow.down.circle")
                    if entry.isVerified, let s = entry.check?.decode_tok_s {
                        Stat(value: "\(Int(s.rounded()))", name: "tokens a second", icon: "hare")
                    } else {
                        Stat(value: "\(entry.mac_memory_gb ?? 0) GB", name: "Mac, at least", icon: "laptopcomputer")
                    }
                }
                FitMeter(entry: entry, mac: mac)
            } else {
                Label(entry.check?.result ?? "Not yet run with Groundstop on this generation of Mac.", systemImage: "hourglass")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(2, reservesSpace: true)
            }
            FlowRow(spacing: 5) {
                ForEach(entry.allTags, id: \.self) { t in Chip(CatalogTag.words(t), icon: CatalogTag.icon(t)) }
            }
            Spacer(minLength: 0)
            HStack {
                Button("Details") { model.catalogDetail = entry.id }
                    .buttonStyle(.link)
                Spacer()
                CatalogAction(entry: entry, mac: mac)
            }
        }
        .padding(14)
        .frame(maxWidth: .infinity, minHeight: 268, alignment: .topLeading)
        .background(.background.secondary, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 14, style: .continuous)
                .strokeBorder(hover ? Theme.ion.opacity(0.45) : Color.primary.opacity(0.07), lineWidth: hover ? 1.5 : 1)
        )
        .shadow(color: .black.opacity(hover ? 0.12 : 0), radius: 10, y: 4)
        .scaleEffect(hover ? 1.006 : 1)
        .animation(.easeOut(duration: 0.15), value: hover)
        .onHover { hover = $0 }
        .contentShape(RoundedRectangle(cornerRadius: 14))
        .onTapGesture(count: 2) { model.catalogDetail = entry.id }
    }
}

// MARK: - The details

struct CatalogDetailSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    var entry: CatalogEntry
    @State private var showRecipe = false

    var body: some View {
        let mac = MacFit(model: model)
        let log = CatalogStore.shared.logs[entry.id] ?? ""
        VStack(alignment: .leading, spacing: 0) {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    HStack(alignment: .top, spacing: 14) {
                        MakerBadge(maker: entry.maker, size: 56)
                        VStack(alignment: .leading, spacing: 4) {
                            Text(entry.name).font(.title2.weight(.semibold))
                            Text([entry.maker, entry.variant, entry.parameters, entry.license].compactMap { $0 }.joined(separator: " · "))
                                .foregroundStyle(.secondary)
                            CatalogSeal(entry: entry)
                        }
                        Spacer()
                    }
                    Text(entry.about ?? entry.summary)
                        .fixedSize(horizontal: false, vertical: true)
                        .textSelection(.enabled)
                    if let req = entry.requires, !req.isEmpty {
                        HStack(alignment: .top, spacing: 8) {
                            Image(systemName: "wrench.and.screwdriver").foregroundStyle(Theme.warn)
                            VStack(alignment: .leading, spacing: 4) {
                                Text(req).fixedSize(horizontal: false, vertical: true)
                                if let u = entry.requires_url, let url = URL(string: u) {
                                    Link("The steps", destination: url).font(.callout)
                                }
                            }
                        }
                        .padding(10)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(Theme.warn.opacity(0.1), in: RoundedRectangle(cornerRadius: 8))
                    }
                    if entry.recipe != nil {
                        FitMeter(entry: entry, mac: mac)
                        Grid(alignment: .leading, horizontalSpacing: 18, verticalSpacing: 7) {
                            fact("For a Mac with", "\(entry.mac_memory_gb ?? 0) GB or more")
                            fact("Memory when served", entry.isVerified ? Fmt.mem(entry.memory_bytes) : "about \(Fmt.mem(entry.memory_bytes)), estimated: not yet measured")
                            fact("Download", "\(Fmt.bytes(entry.download_bytes)) in \(entry.files ?? 0) files, from \((entry.repos ?? []).joined(separator: ", "))")
                            fact("Runtime", entry.runtime ?? "")
                            fact("Reads images", entry.images == true ? "yes" : "no")
                            fact("Thinks", entry.thinking == true ? "yes, with a budget per turn" : entry.allTags.contains("thinking") ? "on every turn; its template has no switch" : "no")
                        }
                        .font(.callout)
                    }
                    if let c = entry.check {
                        VStack(alignment: .leading, spacing: 6) {
                            Text(entry.isVerified ? "How it was checked" : "So far").font(.headline)
                            Grid(alignment: .leading, horizontalSpacing: 18, verticalSpacing: 7) {
                                if let d = c.date { fact("When", Fmt.day(d)) }
                                if let on = c.on { fact("On", on) }
                                if let rt = c.runtime { fact("Served by", rt) }
                                if let s = Fmt.speed(c.decode_tok_s) { fact("Writing", s) }
                                if let s = Fmt.speed(c.prefill_tok_s) { fact("Reading a prompt", s) }
                            }
                            .font(.callout)
                            if let r = c.result { Label(r, systemImage: "checkmark.seal").font(.callout).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true) }
                        }
                    }
                    HStack(spacing: 14) {
                        if let u = entry.homepage, let url = URL(string: u) { Link("On Hugging Face", destination: url) }
                        if let u = entry.license_url, let url = URL(string: u) { Link("Licence", destination: url) }
                    }
                    .font(.callout)
                    if let text = entry.recipe {
                        DisclosureGroup("The recipe", isExpanded: $showRecipe) {
                            VStack(alignment: .leading, spacing: 6) {
                                ScrollView {
                                    Text(verbatim: text).font(Theme.monoSmall).textSelection(.enabled)
                                        .frame(maxWidth: .infinity, alignment: .leading).padding(8)
                                }
                                .frame(height: 200)
                                .background(Color.primary.opacity(0.05), in: RoundedRectangle(cornerRadius: 8))
                                Text(verbatim: "SHA-256 \(entry.recipe_sha256 ?? "")").font(Theme.monoSmall).foregroundStyle(.tertiary).textSelection(.enabled)
                            }
                            .padding(.top, 6)
                        }
                        .font(.callout)
                    }
                    if !log.isEmpty {
                        ScrollView {
                            Text(verbatim: log).font(Theme.monoSmall).textSelection(.enabled)
                                .frame(maxWidth: .infinity, alignment: .leading).padding(8)
                        }
                        .frame(height: 150)
                        .background(Color.primary.opacity(0.05), in: RoundedRectangle(cornerRadius: 8))
                    }
                }
                .padding(22)
            }
            Divider()
            HStack {
                if entry.builtin != true, [.get, .tryIt].contains(CatalogState(entry, app: model, mac: mac).kind) {
                    Text("Runs: groundstop model add \(entry.id).toml --yes --pull").font(Theme.monoSmall).foregroundStyle(.tertiary).lineLimit(1)
                }
                Spacer()
                Button("Close") { dismiss() }.keyboardShortcut(.cancelAction)
                CatalogAction(entry: entry, mac: mac, large: true)
            }
            .padding(16)
        }
        .frame(width: 640, height: 640)
    }

    @ViewBuilder
    private func fact(_ name: String, _ value: String) -> some View {
        GridRow {
            Text(name).foregroundStyle(.secondary).gridColumnAlignment(.trailing)
            Text(value).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
        }
    }
}

/// The last card of the grid: a model the catalog does not have.
private struct OwnModelTile: View {
    var addFromHub: () -> Void
    var addServer: () -> Void
    @State private var hover = false

    var body: some View {
        VStack(alignment: .leading, spacing: 11) {
            HStack(alignment: .top, spacing: 11) {
                RoundedRectangle(cornerRadius: 38 * 0.28, style: .continuous)
                    .strokeBorder(Theme.ion.opacity(0.6), style: StrokeStyle(lineWidth: 1.5, dash: [4, 3]))
                    .background(Theme.ion.opacity(0.08), in: RoundedRectangle(cornerRadius: 38 * 0.28, style: .continuous))
                    .frame(width: 38, height: 38)
                    .overlay(Image(systemName: "plus").font(.system(size: 17, weight: .semibold)).foregroundStyle(Theme.ion))
                VStack(alignment: .leading, spacing: 1) {
                    Text("Bring your own model").font(.headline)
                    Text("Not in the catalog").font(.callout.weight(.medium)).foregroundStyle(Theme.ion)
                    Text("Hugging Face, or a server you run").font(.caption).foregroundStyle(.secondary)
                }
                Spacer(minLength: 4)
            }
            Text("Any GGUF repository on Hugging Face: Groundstop pins its files by checksum, picks the largest quant that fits this Mac, and works out how its thinking is turned on. Or point it at Ollama, LM Studio or another server on this Mac.")
                .font(.callout)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            Label("A model joins this catalog once the team has run it on a Mac and it passed groundstop model check.", systemImage: "checkmark.seal")
                .font(.caption)
                .foregroundStyle(.tertiary)
                .fixedSize(horizontal: false, vertical: true)
            if let url = URL(string: CatalogStore.readmeURL) {
                Link("How the catalog is made", destination: url).font(.caption)
            }
            Spacer(minLength: 0)
            HStack(spacing: 8) {
                Spacer()
                Button("Your Server…", action: addServer)
                    .help("Ollama, LM Studio or another server you run on this Mac")
                    .fixedSize()
                Button(action: addFromHub) {
                    Label("Hugging Face…", systemImage: "arrow.down.circle.fill")
                }
                .buttonStyle(.borderedProminent)
                .help("Make a recipe from a GGUF repository on Hugging Face")
                .fixedSize()
            }
            .font(.callout.weight(.medium))
        }
        .padding(14)
        .frame(maxWidth: .infinity, minHeight: 268, alignment: .topLeading)
        .background(Theme.ion.opacity(hover ? 0.07 : 0.04), in: RoundedRectangle(cornerRadius: 14, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 14, style: .continuous)
                .strokeBorder(Theme.ion.opacity(hover ? 0.55 : 0.3), style: StrokeStyle(lineWidth: 1.5, dash: [6, 4]))
        )
        .animation(.easeOut(duration: 0.15), value: hover)
        .onHover { hover = $0 }
    }
}

/// On the Models screen's own tab: what the catalog has that this Mac does not.
struct DiscoverTeaser: View {
    @Environment(AppModel.self) private var model
    private var store: CatalogStore { CatalogStore.shared }

    var body: some View {
        let have = Set((model.modelList?.models ?? []).filter { $0.provider.installed == true }.map(\.id))
        let more = store.entries.filter { $0.isVerified && !have.contains($0.id) }
        let testing = store.entries.filter { !$0.isVerified }
        if !store.entries.isEmpty {
            Button {
                model.modelsTab = .discover
            } label: {
                HStack(spacing: 14) {
                    HStack(spacing: -10) {
                        ForEach(Array(Set(store.entries.map(\.maker))).sorted().prefix(4), id: \.self) { m in
                            MakerBadge(maker: m, size: 32)
                                .overlay(RoundedRectangle(cornerRadius: 9, style: .continuous).strokeBorder(Color(nsColor: .windowBackgroundColor), lineWidth: 2))
                        }
                    }
                    VStack(alignment: .leading, spacing: 2) {
                        Text(more.isEmpty ? "Discover models" : "\(more.count) more verified \(more.count == 1 ? "model" : "models") to discover")
                            .font(.headline)
                        Text("Run by the Groundstop team on real Macs" + (testing.isEmpty ? "." : ", and \(testing.count) being tested now."))
                            .font(.callout)
                            .foregroundStyle(.secondary)
                    }
                    Spacer()
                    Image(systemName: "chevron.right").foregroundStyle(.tertiary)
                }
                .padding(14)
                .background(
                    LinearGradient(colors: [Theme.ion.opacity(0.10), Theme.sun.opacity(0.10)], startPoint: .leading, endPoint: .trailing),
                    in: RoundedRectangle(cornerRadius: 12, style: .continuous)
                )
                .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).strokeBorder(Theme.ion.opacity(0.2)))
                .contentShape(RoundedRectangle(cornerRadius: 12))
            }
            .buttonStyle(.plain)
        }
    }
}
