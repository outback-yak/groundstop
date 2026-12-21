import SwiftUI

// Which model a sandbox talks to: chosen on the start screen, and shown with
// every sandbox, in its composer and under its title.

extension Provider {
    /// A server the user runs, such as Ollama or LM Studio: Groundstop
    /// cannot start or stop it, and uses it while it answers.
    var isOutside: Bool { remote != true && !isManaged && (recipe ?? "").isEmpty }

    /// Whether a sandbox can count on it now: a model Groundstop runs, or a
    /// server the user runs that answers. The daemon's rule (SPEC 8).
    var counts: Bool {
        state == "ready" || state == "starting" || (isOutside && state == "external")
    }

    /// A model made from a recipe whose files are not all here.
    var notDownloaded: Bool { !(recipe ?? "").isEmpty && hasFiles && installed == false }

    var dot: Color {
        if state == "ready" || (isOutside && state == "external") { return Theme.good }
        if state == "starting" { return Theme.warn }
        return Color.secondary.opacity(0.5)
    }

    /// Where it stands, said for a person.
    var standing: String {
        if isOutside {
            return state == "external" ? "answering, run outside Groundstop" : "not answering at \(base_url ?? "its address")"
        }
        if notDownloaded { return "not downloaded" }
        if let d = download, d.isRunning { return "downloading · " + Fmt.percent(d.fraction) }
        return stateWords
    }
}

extension Sandbox {
    /// The provider it uses: as the daemon recorded it, else as its sandbox file named it.
    var providerName: String? {
        if let p = provider, !p.isEmpty { return p }
        if let named = spec?["model"]?["provider"]?.string, !named.isEmpty { return named }
        return nil
    }
}

extension AppModel {
    /// The providers a sandbox can use: the local ones, those that run first.
    var localProviders: [Provider] {
        providers.filter { $0.remote != true }.sorted {
            if $0.counts != $1.counts { return $0.counts }
            if $0.isDefault != $1.isDefault { return $0.isDefault }
            if $0.notDownloaded != $1.notDownloaded { return !$0.notDownloaded }
            return $0.title.localizedStandardCompare($1.title) == .orderedAscending
        }
    }

    func provider(named name: String?) -> Provider? {
        guard let name, !name.isEmpty else { return nil }
        return providers.first { $0.name == name }
    }

    /// The provider a sandbox that names none gets now, as the daemon picks
    /// it (SPEC 8), and why when there is none.
    var automaticProvider: (provider: Provider?, why: String) {
        let local = providers.filter { $0.remote != true }
        let up = local.filter(\.counts)
        let def = local.first(where: \.isDefault)
        if local.isEmpty { return (nil, "This Mac has no model yet.") }
        if local.count == 1 { return (local[0], "") }
        if up.count == 1 { return (up[0], "") }
        if up.isEmpty, let def { return (def, "") }
        if up.isEmpty { return (nil, "Several models and none running: start one, or choose one here.") }
        if let def, up.contains(where: { $0.name == def.name }) { return (def, "") }
        return (nil, "\(up.map(\.name).joined(separator: " and ")) both run: choose one here.")
    }
}

// MARK: - The start screen's choice

/// The model a new sandbox will use: "Automatic" (the daemon's rule) or one
/// by name. Shown as the model's name, not an icon: which model answers is
/// the first thing to know about a sandbox.
struct ModelMenu: View {
    @Environment(AppModel.self) private var model
    /// A provider's name; empty for automatic.
    var choice: String
    var pick: (String) -> Void

    var body: some View {
        let chosen = model.provider(named: choice)
        let auto = model.automaticProvider
        let shown = chosen ?? auto.provider
        IconMenu(help: "Model: " + (shown?.title ?? "none") + (chosen == nil ? " (automatic)" : "") + ". The model this sandbox will talk to.", width: 380) {
            ModelLabel(provider: shown, automatic: chosen == nil)
        } content: {
            MenuHeading("Model")
            MenuRow(
                icon: "wand.and.stars", tint: Theme.ion, title: "Automatic",
                about: auto.provider.map { "Now \($0.title). The model that runs, or the default." } ?? auto.why,
                selected: chosen == nil) { pick("") }
            ForEach(model.localProviders) { p in
                MenuRow(
                    icon: p.isOutside ? "server.rack" : "cpu", tint: p.counts ? Theme.good : .secondary,
                    title: p.title,
                    about: p.name + " · " + p.standing + (p.isDefault ? " · default" : ""),
                    selected: chosen?.name == p.name,
                    disabled: p.notDownloaded) { pick(p.name) }
            }
            Divider().padding(.vertical, 4)
            MenuRow(icon: "slider.horizontal.3", title: "Models…", about: "Download, start and stop models, or add one of your own.") { model.route = .models }
        }
    }
}

/// A model's name with a dot for whether it answers.
struct ModelLabel: View {
    var provider: Provider?
    /// Said when there is no provider by the name a sandbox recorded.
    var name: String? = nil
    var automatic = false

    var body: some View {
        HStack(spacing: 6) {
            Circle().fill(provider?.dot ?? Color.secondary.opacity(0.5)).frame(width: 7, height: 7)
            Image(systemName: provider?.isOutside == true ? "server.rack" : "cpu").font(.system(size: 13)).foregroundStyle(.secondary)
            Text(Self.short(provider?.title ?? name ?? (automatic ? "Choose a model" : "No model"))).font(.callout.weight(.medium)).lineLimit(1)
            if automatic { Text("auto").font(.caption2.weight(.semibold)).foregroundStyle(.tertiary) }
        }
        .fixedSize()
    }

    /// A model name cut to its first ten characters, so that a composer keeps
    /// its shape in a narrow window. The whole name is in the menu's help and
    /// in the menu itself.
    static func short(_ s: String, limit: Int = 10) -> String {
        guard s.count > limit + 1 else { return s }
        var head = String(s.prefix(limit))
        while let last = head.last, " -·._,".contains(last) { head.removeLast() }
        return head + "…"
    }
}

/// Said under the start screen's composer when the model the sandbox would
/// use does not answer, with the way on.
struct ModelNotice: View {
    @Environment(AppModel.self) private var model
    var choice: String

    var body: some View {
        let chosen = model.provider(named: choice)
        let p = chosen ?? model.automaticProvider.provider
        if let p, !p.counts {
            HStack(spacing: 10) {
                if p.isOutside {
                    Banner("\(p.title) does not answer at \(p.base_url ?? "its address"). Groundstop does not start a server you run: open it (Ollama, LM Studio…) and it is used as it is.", tone: .warn)
                    Button("Check Again") { Task { await model.refresh() } }
                } else if p.notDownloaded {
                    Banner("\(p.title) is not downloaded yet. A sandbox starts all the same, and its agent waits until the model answers.", tone: .warn)
                    Button("Open Models") { model.route = .models }
                } else if p.isManaged {
                    Banner("\(p.title) is not running. A sandbox starts all the same, and its agent waits until the model answers.", tone: .warn)
                    Button(model.isBusy("model-" + p.name) ? "Starting…" : "Start It") { Task { await model.startModel(p) } }
                        .disabled(model.isBusy("model-" + p.name) || p.state == "starting")
                }
            }
        } else if p == nil, !model.providers.isEmpty {
            HStack(spacing: 10) {
                Banner(model.automaticProvider.why, tone: .warn)
                Button("Open Models") { model.route = .models }
            }
        }
    }
}

// MARK: - A sandbox's model, always in view

/// The model a sandbox talks to, in its composer: always in view while you
/// read and write the conversation.
struct SandboxModelBadge: View {
    @Environment(AppModel.self) private var model
    var sandbox: Sandbox

    var body: some View {
        let name = sandbox.providerName
        let p = model.provider(named: name)
        let guessed = name == nil ? model.automaticProvider.provider : nil
        IconMenu(help: "Model: " + (p?.title ?? guessed?.title ?? name ?? "not known") + ". The model this sandbox talks to.", width: 360) {
            ModelLabel(provider: p ?? guessed, name: name)
        } content: {
            MenuHeading("This sandbox's model")
            VStack(alignment: .leading, spacing: 6) {
                if let shown = p ?? guessed {
                    HStack(spacing: 8) {
                        Circle().fill(shown.dot).frame(width: 9, height: 9)
                        Text(shown.title).font(.headline)
                    }
                    Text(shown.name + " · " + (shown.base_url ?? "") + (shown.model.map { " · asks for " + $0 } ?? ""))
                        .font(Theme.monoSmall).foregroundStyle(.secondary).textSelection(.enabled)
                    Text(shown.standing.prefix(1).uppercased() + shown.standing.dropFirst()).font(.callout)
                    if guessed != nil {
                        Text("This daemon does not say which model a sandbox uses; this is the one it would choose now.").font(.caption).foregroundStyle(.secondary)
                    }
                    if !shown.counts {
                        if shown.isOutside {
                            Text("Groundstop does not start a server you run: open it, and the agent's next call reaches it.").font(.caption).foregroundStyle(.secondary)
                        } else if shown.isManaged, !shown.notDownloaded {
                            Button(model.isBusy("model-" + shown.name) ? "Starting…" : "Start \(shown.name)") { Task { await model.startModel(shown) } }
                                .disabled(model.isBusy("model-" + shown.name) || shown.state == "starting")
                        }
                    }
                } else if let name {
                    Text(name).font(.headline)
                    Text("This Mac has no model by that name any more.").font(.callout).foregroundStyle(.secondary)
                } else {
                    Text(sandbox.model_problem ?? "No model").font(.callout)
                }
                if let problem = sandbox.model_problem, !problem.isEmpty, p != nil || guessed != nil {
                    Label(problem, systemImage: "exclamationmark.triangle.fill").font(.caption).foregroundStyle(Theme.warn)
                }
                Text("To use another model, start a new sandbox and choose it there.")
                    .font(.caption).foregroundStyle(.tertiary).fixedSize(horizontal: false, vertical: true)
            }
            .padding(.horizontal, 8)
            .padding(.bottom, 4)
            Divider().padding(.vertical, 4)
            MenuRow(icon: "slider.horizontal.3", title: "Models…", about: "Start, stop and add models.") { model.route = .models }
        }
    }
}
