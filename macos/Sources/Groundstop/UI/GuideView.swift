import SwiftUI

/// Setting up a Mac, step by step: the daemon, what sandboxes run on, a model
/// that fits, dictation, and where everything is kept. Every step says where
/// the computer stands before it changes anything, can be skipped, and can be
/// come back to: the guide is in the Help menu.
struct GuideView: View {
    @Environment(AppModel.self) private var model
    @Environment(Prefs.self) private var prefs
    @Environment(\.dismiss) private var dismiss

    enum Step: Int, CaseIterable, Identifiable {
        case welcome, computer, daemon, model, dictation, files, ready
        var id: Int { rawValue }
        var title: String {
            switch self {
            case .welcome: return "Welcome"
            case .computer: return "This Mac"
            case .daemon: return "The daemon"
            case .model: return "A model"
            case .dictation: return "Dictation"
            case .files: return "Your files"
            case .ready: return "Ready"
            }
        }
        var icon: String {
            switch self {
            case .welcome: return "hand.wave"
            case .computer: return "laptopcomputer"
            case .daemon: return "gearshape.2"
            case .model: return "cpu"
            case .dictation: return "mic"
            case .files: return "internaldrive"
            case .ready: return "checkmark.seal"
            }
        }
    }

    @State private var step: Step = .welcome

    var body: some View {
        HStack(spacing: 0) {
            rail
            Divider()
            VStack(spacing: 0) {
                ScrollView {
                    VStack(alignment: .leading, spacing: 16) {
                        switch step {
                        case .welcome: WelcomeStep()
                        case .computer: ComputerStep()
                        case .daemon: DaemonStep()
                        case .model: ModelStep()
                        case .dictation: DictationStep()
                        case .files: FilesStep()
                        case .ready: ReadyStep()
                        }
                    }
                    .padding(28)
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                Divider()
                HStack {
                    Button("Close") { finish(toNew: false) }
                    Spacer()
                    if step != .welcome {
                        Button("Back") { move(-1) }
                    }
                    if step == .ready {
                        Button("Start a First Sandbox") { finish(toNew: true) }
                            .buttonStyle(.borderedProminent)
                            .keyboardShortcut(.defaultAction)
                            .disabled(!model.online)
                    } else {
                        Button("Continue") { move(1) }
                            .buttonStyle(.borderedProminent)
                            .keyboardShortcut(.defaultAction)
                    }
                }
                .padding(16)
            }
        }
        .frame(width: 940, height: 680)
        .onAppear {
            if let asked = model.guideStart, let s = Step(rawValue: asked) {
                model.guideStart = nil
                step = s
                return
            }
            // Open where the first thing is left to do.
            if !model.online {
                step = prefs.welcomed ? .daemon : .welcome
            } else if prefs.welcomed, model.onboarding?.step("model")?.isDone != true {
                step = .model
            }
        }
    }

    private var rail: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 10) {
                BrandMark(size: 34)
                VStack(alignment: .leading, spacing: 0) {
                    Text("Groundstop").font(.headline)
                    Text("Setup guide").font(.caption).foregroundStyle(.secondary)
                }
            }
            .padding(.bottom, 14)
            ForEach(Step.allCases) { s in
                Button {
                    step = s
                } label: {
                    HStack(spacing: 9) {
                        Image(systemName: state(s) == .done ? "checkmark.circle.fill" : s.icon)
                            .foregroundStyle(state(s) == .done ? AnyShapeStyle(Theme.good) : s == step ? AnyShapeStyle(Theme.ion) : AnyShapeStyle(.secondary))
                            .frame(width: 20)
                        Text(s.title).fontWeight(s == step ? .semibold : .regular)
                        Spacer()
                        if state(s) == .todo { Circle().fill(Theme.warn).frame(width: 6, height: 6) }
                    }
                    .padding(.horizontal, 10)
                    .padding(.vertical, 7)
                    .background(s == step ? Theme.ion.opacity(0.13) : .clear, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
            }
            Spacer()
            Text("Everything here can also be done from a terminal:").font(.caption).foregroundStyle(.tertiary)
            Text("groundstop setup").font(Theme.monoSmall).foregroundStyle(.secondary).textSelection(.enabled)
        }
        .padding(18)
        .frame(width: 210)
        .background(.background.secondary)
    }

    private enum Mark { case done, todo, none }

    /// Where each step stands, from the daemon's own report.
    private func state(_ s: Step) -> Mark {
        let report = model.onboarding
        switch s {
        case .daemon:
            guard model.online else { return .todo }
            return report?.step("daemon")?.isDone == true && report?.step("parts")?.isDone == true ? .done : .todo
        case .model:
            guard model.online else { return .none }
            return report?.step("model")?.isDone == true ? .done : .todo
        case .dictation:
            return prefs.dictationEnabled && model.dictation.installed ? .done : .none
        case .ready:
            return report?.ready == true && report?.step("sandbox")?.isDone == true ? .done : .none
        default:
            return .none
        }
    }

    private func move(_ by: Int) {
        if let next = Step(rawValue: step.rawValue + by) { step = next }
    }

    private func finish(toNew: Bool) {
        prefs.welcomed = true
        dismiss()
        if toNew { model.route = .newSandbox }
    }
}

private struct StepHeader: View {
    var title: String
    var lede: String

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(title).font(.system(size: 28, weight: .semibold, design: .serif))
            Text(lede).font(.title3).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
        }
    }
}

// MARK: - Welcome

private struct WelcomeStep: View {
    private let parts: [(String, String, String)] = [
        ("shippingbox", "A sandbox", "A small virtual machine with a copy of your project folder and a coding agent inside. What the agent does stays in there."),
        ("lock.shield", "The seal", "What a sandbox can reach. Sealed, it reaches the model and nothing else; you can list hosts, or open it. Every request is logged."),
        ("cpu", "The model", "Runs on this Mac. Your code and your conversation do not leave it."),
        ("doc.on.doc", "Changes you review", "The agent's work comes back as a set of changes. Nothing is written to your folder until you apply it, and files that could run code by themselves are held for you."),
        ("gearshape.2", "The daemon", "A small program that runs in the background and looks after the sandboxes. This app, the groundstop command and the web app are three windows onto it."),
    ]

    var body: some View {
        HStack(alignment: .top, spacing: 16) {
            StepHeader(
                title: "Coding agents, in sandboxes, on your own Mac",
                lede: "Groundstop lets an agent work on a copy of your project inside a sealed virtual machine, with a model that runs here. A few minutes of setup, most of it one download.")
            Mascot(size: 104)
        }
        VStack(alignment: .leading, spacing: 12) {
            ForEach(parts, id: \.1) { icon, title, text in
                HStack(alignment: .top, spacing: 12) {
                    Image(systemName: icon).font(.title3).foregroundStyle(Theme.ion).frame(width: 28)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(title).font(.headline)
                        Text(text).font(.callout).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
        }
        Text("The guide changes nothing without saying so first, and every step can be skipped and come back to from the Help menu.")
            .font(.callout)
            .foregroundStyle(.tertiary)
    }
}

// MARK: - This Mac

private struct ComputerStep: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let memory = Double(ProcessInfo.processInfo.physicalMemory)
        let advice = model.onboarding?.advice
        let free = advice?.disk_free_bytes.map(Double.init) ?? Self.diskFree()
        StepHeader(title: "What this Mac can run", lede: "A model has to fit in memory beside the sandboxes, and its files have to fit on the disk. These two figures decide which.")
        HStack(spacing: 14) {
            tile("memorychip", Fmt.mem(memory), "of memory", "Models may use 85% of it (\(Fmt.mem(memory * 0.85))); the rest is the system's.")
            tile("internaldrive", Fmt.bytes(free), "of disk free", "A model is 25 to 65 GB. The daemon never starts a download that would not fit.")
            tile("cpu", "\(ProcessInfo.processInfo.activeProcessorCount)", "processor cores", Self.chip())
        }
        if let step = model.onboarding?.step("computer") {
            ForEach((step.checks ?? []).filter { $0.name != "memory" && $0.name != "disk space" }) { c in
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Image(systemName: c.ok == true ? "checkmark.circle.fill" : "exclamationmark.triangle.fill").foregroundStyle(c.ok == true ? Theme.good : Theme.warn)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(c.detail ?? c.name).font(.callout).textSelection(.enabled)
                        if let fix = c.fix, !fix.isEmpty { Text(fix).font(.caption).foregroundStyle(.secondary) }
                    }
                }
            }
        }
        Card("By size of Mac") {
            Grid(alignment: .leading, horizontalSpacing: 20, verticalSpacing: 5) {
                ForEach(Self.table, id: \.0) { row in
                    GridRow {
                        Text(row.0).fontWeight(row.3(memory) ? .semibold : .regular)
                        Text(row.1).font(Theme.monoSmall)
                        Text(row.2).foregroundStyle(.secondary)
                        if row.3(memory) { Chip("this Mac", tone: .accent) } else { Text("") }
                    }
                    .font(.callout)
                }
            }
            Text("Sums on each model's measured memory. A sandbox takes about 0.4 GB when idle and 2.6 GB at the most. The next step shows the sums for this Mac, and you are free to choose another model, or your own.")
                .font(.caption)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private static let table: [(String, String, String, (Double) -> Bool)] = [
        ("16 GB", "none built in", "bring a smaller model of your own", { $0 < 20e9 }),
        ("24 GB", "qwen4-iq2xs", "room for one sandbox", { $0 >= 20e9 && $0 < 30e9 }),
        ("32 – 36 GB", "qwen4-iq2xs", "room for four to six", { $0 >= 30e9 && $0 < 44e9 }),
        ("48 GB", "qwen4", "room for three", { $0 >= 44e9 && $0 < 60e9 }),
        ("64 GB", "qwen4s", "room for seven", { $0 >= 60e9 && $0 < 90e9 }),
        ("96 GB and more", "qwen4s", "room for eighteen", { $0 >= 90e9 }),
    ]

    private func tile(_ icon: String, _ value: String, _ unit: String, _ note: String) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Image(systemName: icon).font(.title2).foregroundStyle(Theme.ion)
            Text(value).font(.system(size: 26, weight: .semibold, design: .rounded))
            Text(unit).font(.callout)
            Text(note).font(.caption).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
        }
        .padding(14)
        .frame(maxWidth: .infinity, minHeight: 150, alignment: .topLeading)
        .background(.background.secondary, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
    }

    static func diskFree() -> Double {
        let v = try? URL(fileURLWithPath: Paths.home).resourceValues(forKeys: [.volumeAvailableCapacityForImportantUsageKey])
        return Double(v?.volumeAvailableCapacityForImportantUsage ?? 0)
    }

    static func chip() -> String {
        var size = 0
        sysctlbyname("machdep.cpu.brand_string", nil, &size, nil, 0)
        var buffer = [CChar](repeating: 0, count: max(size, 1))
        sysctlbyname("machdep.cpu.brand_string", &buffer, &size, nil, 0)
        let name = String(cString: buffer)
        return name.isEmpty ? "Apple silicon" : name + ". Sandboxes need Apple silicon."
    }
}

// MARK: - The daemon

private struct DaemonStep: View {
    @Environment(AppModel.self) private var model
    @State private var running = false
    @State private var output: [String] = []
    @State private var problem = ""

    var body: some View {
        StepHeader(
            title: "The daemon, and what sandboxes run on",
            lede: "The daemon runs in the background for your user, now and at every login. It needs no administrator rights, and “groundstop stop” removes it again.")
        if model.online {
            ForEach(["daemon", "parts"], id: \.self) { id in
                if let s = model.onboarding?.step(id) { reportStep(s) }
            }
            if model.onboarding?.step("parts")?.isDone == false || model.onboarding?.step("daemon")?.isDone == false {
                Button(running ? "Working…" : "Install What Is Missing") { start() }
                    .buttonStyle(.borderedProminent)
                    .disabled(running)
            }
        } else {
            let cli = CLI.locate()
            Card {
                HStack(alignment: .top, spacing: 12) {
                    Image(systemName: "bolt.slash").font(.title2).foregroundStyle(Theme.warn)
                    VStack(alignment: .leading, spacing: 6) {
                        Text("No daemon is running").font(.headline)
                        if let cli {
                            Text("The groundstop command is installed at \(Paths.tilde(cli)). Starting the daemon installs it as a login service and fetches what is missing: the virtual machine engine, the agent, and the base disk every sandbox starts from. That takes a minute or two the first time.")
                                .font(.callout)
                                .foregroundStyle(.secondary)
                                .fixedSize(horizontal: false, vertical: true)
                        } else if CLI.bundled != nil {
                            Text("This app carries the groundstop command. It is copied to \(Paths.tilde(CLI.installTarget)), with its engine beside it, and the daemon is started from there: a service must not point inside an app that can move.")
                                .font(.callout)
                                .foregroundStyle(.secondary)
                                .fixedSize(horizontal: false, vertical: true)
                        } else {
                            Text("The groundstop command is not on this Mac yet. Install it with this line in Terminal, then come back; it puts two things in ~/.local and changes nothing else:")
                                .font(.callout)
                                .foregroundStyle(.secondary)
                                .fixedSize(horizontal: false, vertical: true)
                            CommandLine_("curl -fsSL https://raw.githubusercontent.com/outback-yak/groundstop/main/scripts/install.sh | sh")
                        }
                        HStack {
                            if cli != nil || CLI.bundled != nil {
                                Button(running ? "Starting…" : cli == nil ? "Install and Start" : "Start the Daemon") { start() }
                                    .buttonStyle(.borderedProminent)
                                    .disabled(running)
                            }
                            Button("Look Again") { model.reconnect() }
                        }
                    }
                }
            }
        }
        if !problem.isEmpty { Banner(problem, tone: .crit) }
        if !output.isEmpty {
            ScrollView {
                VStack(alignment: .leading, spacing: 1) {
                    ForEach(Array(output.enumerated()), id: \.offset) { _, line in
                        Text(verbatim: line).font(Theme.monoSmall).textSelection(.enabled)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(10)
            }
            .defaultScrollAnchor(.bottom)
            .frame(height: 170)
            .background(Color.primary.opacity(0.05), in: RoundedRectangle(cornerRadius: 8))
        }
        VStack(alignment: .leading, spacing: 4) {
            Text("What this does, as commands you could run yourself:").font(.caption).foregroundStyle(.secondary)
            CommandLine_("groundstop start").frame(maxWidth: 300)
        }
    }

    private func reportStep(_ s: OnboardingStep) -> some View {
        Card {
            HStack(alignment: .top, spacing: 12) {
                Image(systemName: s.isDone ? "checkmark.circle.fill" : "circle.dashed")
                    .font(.title2)
                    .foregroundStyle(s.isDone ? Theme.good : Theme.warn)
                VStack(alignment: .leading, spacing: 5) {
                    Text(s.title ?? s.id).font(.headline)
                    Text(s.summary ?? "").font(.callout).foregroundStyle(.secondary)
                    ForEach(s.checks ?? []) { c in
                        HStack(alignment: .firstTextBaseline, spacing: 6) {
                            Image(systemName: c.ok == true ? "checkmark" : "xmark").font(.caption.weight(.bold)).foregroundStyle(c.ok == true ? Theme.good : Theme.crit).frame(width: 14)
                            Text(c.name).font(.caption.weight(.medium)).frame(width: 110, alignment: .leading)
                            Text(verbatim: Paths.tilde(c.detail ?? "")).font(.caption).foregroundStyle(.secondary).lineLimit(2).textSelection(.enabled)
                        }
                        if c.ok != true, let fix = c.fix, !fix.isEmpty { CommandLine_(fix) }
                    }
                }
            }
        }
    }

    private func start() {
        running = true
        problem = ""
        output = []
        Task {
            defer { running = false }
            do {
                var binary = CLI.locate()
                if binary == nil {
                    output.append("Copying the groundstop command to \(Paths.tilde(CLI.installTarget))…")
                    binary = try CLI.installFromBundle()
                } else if binary == CLI.installTarget, let carried = await CLI.bundledVersion(),
                          let have = try? await CLI.run(binary: CLI.installTarget, ["version"]),
                          let installed = have.output.split(separator: " ").dropFirst().first,
                          ReleaseVersion.newer(carried, than: String(installed)) {
                    // An older release from an earlier copy of the app: this one's goes in its place.
                    output.append("Updating the groundstop command from \(installed) to \(carried)…")
                    binary = try CLI.installFromBundle()
                }
                guard let binary else { throw CLI.Failure.notFound }
                output.append("$ groundstop start")
                let r = try await CLI.run(binary: binary, ["start"]) { line in
                    Task { @MainActor in output.append(line) }
                }
                if !r.ok {
                    problem = "groundstop start did not finish (exit \(r.status)). What it printed is below; “groundstop doctor” in Terminal says more."
                    return
                }
                model.reconnect()
                try? await Task.sleep(for: .seconds(1))
                await model.refresh()
            } catch {
                problem = error.words
            }
        }
    }
}

// MARK: - A model

private struct ModelStep: View {
    @Environment(AppModel.self) private var model
    @State private var chosen = ""
    @State private var adding = false
    @State private var addingServer = false

    var body: some View {
        let advice = model.onboarding?.advice
        let fits = advice?.fits ?? []
        StepHeader(
            title: "A model that fits this Mac",
            lede: "The agent's model runs here. Groundstop suggests one from this Mac's memory and free disk, and shows its sums; the choice is yours.")
        if !model.online {
            Banner("Start the daemon first: it is what downloads and runs a model.", tone: .warn)
        } else if fits.isEmpty {
            if let reason = advice?.reason, !reason.isEmpty { Banner(reason + ".", tone: .warn) } else { ProgressView().controlSize(.small) }
        } else {
            if (advice?.pick ?? "").isEmpty, let reason = advice?.reason {
                Banner(reason + ". You can still bring a smaller model of your own, below.", tone: .warn)
            }
            VStack(spacing: 8) {
                ForEach(fits) { fit in
                    FitRow(
                        fit: fit, item: model.modelList?.models?.first { $0.id == fit.id }, suggested: fit.id == advice?.pick,
                        inUse: fit.id == advice?.pick && advice?.have == true, selected: selection(fits, advice) == fit.id
                    ) { chosen = fit.id }
                }
            }
            if let fit = fits.first(where: { $0.id == selection(fits, advice) }),
               let item = model.modelList?.models?.first(where: { $0.id == fit.id }) {
                action(fit, item)
            }
        }
        Card("Or use your own") {
            Text("You are not limited to this list. Add any GGUF model from Hugging Face and Groundstop sizes it for this Mac, or point it at a server you already run, such as Ollama or LM Studio. Both are in Models at any time.")
                .font(.callout)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            HStack {
                Button("From Hugging Face…") { adding = true }.disabled(!model.online)
                Button("A Server I Run…") { addingServer = true }.disabled(!model.online)
            }
        }
        TokenCard()
            .sheet(isPresented: $adding) { AddModelSheet().environment(model) }
            .sheet(isPresented: $addingServer) { AddServerSheet().environment(model) }
    }

    private func selection(_ fits: [ModelFit], _ advice: Advice?) -> String {
        if !chosen.isEmpty { return chosen }
        return advice?.pick.flatMap { $0.isEmpty ? nil : $0 } ?? fits.first?.id ?? ""
    }

    @ViewBuilder
    private func action(_ fit: ModelFit, _ item: Model) -> some View {
        let p = item.provider
        VStack(alignment: .leading, spacing: 8) {
            if let d = p.download, d.isRunning || d.state == "failed" { DownloadLine(download: d) }
            HStack {
                if p.isUp {
                    Label("\(item.title) is running. This step is done.", systemImage: "checkmark.circle.fill").foregroundStyle(Theme.good)
                } else if p.download?.isRunning == true {
                    Button("Stop the Download") { Task { await model.cancelDownload(p) } }
                    Text("It goes on if you close this guide, and picks up where it stopped if interrupted.").font(.caption).foregroundStyle(.secondary)
                } else if p.installed == true {
                    Button(model.isBusy("model-" + p.name) ? "Starting…" : "Start \(item.id)") { Task { await model.startModel(p) } }
                        .buttonStyle(.borderedProminent)
                        .disabled(model.isBusy("model-" + p.name) || fit.starts == false)
                    Text("Its files are here. Starting it loads \(Fmt.mem(fit.memory_bytes)) into memory.").font(.caption).foregroundStyle(.secondary)
                } else {
                    let short = fit.disk_short_bytes ?? 0
                    Button("\((p.download?.bytes_done ?? 0) > 0 ? "Resume" : "Download") \(item.id) · \(Fmt.bytes(fit.download_bytes ?? item.bytes))") {
                        Task { await model.download(item) }
                    }
                    .buttonStyle(.borderedProminent)
                    .disabled(short > 0 || fit.starts == false || model.isBusy("download-" + item.id))
                    if short > 0 {
                        Text("Free \(Fmt.bytes(short)) of disk first: Storage shows what takes the space.").font(.caption).foregroundStyle(Theme.crit)
                    } else {
                        Text("Each file is checked against its checksum as it arrives; its runtime is installed with it.").font(.caption).foregroundStyle(.secondary)
                    }
                }
            }
        }
    }
}

private struct FitRow: View {
    var fit: ModelFit
    var item: Model?
    var suggested: Bool
    var inUse: Bool
    var selected: Bool
    var choose: () -> Void

    var body: some View {
        Button(action: choose) {
            HStack(alignment: .top, spacing: 12) {
                Image(systemName: selected ? "largecircle.fill.circle" : "circle")
                    .foregroundStyle(selected ? AnyShapeStyle(Theme.ion) : AnyShapeStyle(.secondary))
                    .font(.title3)
                VStack(alignment: .leading, spacing: 5) {
                    HStack(spacing: 6) {
                        Text(fit.label ?? fit.id).font(.headline).lineLimit(1)
                        if inUse { Chip("in use", tone: .good) } else if suggested { Chip("suggested for this Mac", tone: .accent, icon: "sparkles") }
                        if fit.ready == true { Chip("running", tone: .good) } else if fit.installed == true { Chip("downloaded") }
                        if fit.starts == false { Chip("does not fit", tone: .crit) }
                        if fit.builtin == false { Chip("yours") }
                    }
                    HStack(spacing: 14) {
                        Label(Fmt.mem(fit.memory_bytes) + " of memory", systemImage: "memorychip")
                        Label((fit.download_bytes ?? 0) > 0 ? Fmt.bytes(fit.download_bytes) + " to download" : Fmt.bytes(fit.bytes) + " on disk", systemImage: "arrow.down.circle")
                        if fit.starts != false { Label("room for \(Fmt.plural(fit.sandboxes ?? 0, "sandbox", "sandboxes"))", systemImage: "shippingbox") }
                        if let s = Fmt.speed(item?.recipe?.measured?.speeds?.decode_tok_s) { Label(s, systemImage: "speedometer") }
                    }
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    Text(fit.words).font(.caption).foregroundStyle(.tertiary)
                    if selected, let note = item?.recipe?.note, !note.isEmpty {
                        Text(note).font(.caption).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                    }
                }
                Spacer(minLength: 0)
            }
            .padding(12)
            .background(selected ? Theme.ion.opacity(0.09) : Color.primary.opacity(0.035), in: RoundedRectangle(cornerRadius: 11, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 11, style: .continuous).strokeBorder(selected ? Theme.ion.opacity(0.5) : .clear))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }
}

// MARK: - Dictation

private struct DictationStep: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        StepHeader(
            title: "Talk instead of typing",
            lede: "Hold a key, say what the agent should do, let go: the words land in the composer for you to read before you send them. Optional, and off until you turn it on.")
        DictationSetup()
        VStack(alignment: .leading, spacing: 8) {
            point("lock.shield", "On this Mac only", "The audio is kept in memory while you talk and dropped after. It goes to no server, not to the daemon, and never into a sandbox.")
            point("memorychip", "What it costs", "About 0.6 GB of disk. In memory, measured on an M2 Max: " + Dictation.memoryNote + ". It loads when you first dictate, in a fifth of a second (about twenty seconds the very first time, while macOS prepares it), and is unloaded again after ten idle minutes.")
            point("bolt", "Quick", "Twenty seconds of speech become text in under a second on an M2 Max. The words appear when you let go, not while you speak.")
            point("cpu", "It does not slow the agent", "The speech model runs on the Neural Engine, which the agent's model does not use: the two never wait for each other.")
            point("globe", "Fourteen languages", Dictation.languages.map(\.name).joined(separator: ", ") + ". Not Nepali or Hindi: no small model that runs on a Mac handles them well yet.")
        }
    }

    private func point(_ icon: String, _ title: String, _ text: String) -> some View {
        HStack(alignment: .top, spacing: 12) {
            Image(systemName: icon).foregroundStyle(Theme.ion).frame(width: 24)
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(.headline)
                Text(text).font(.callout).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            }
        }
    }
}

// MARK: - Your files

private struct FilesStep: View {
    @Environment(AppModel.self) private var model
    @Environment(Prefs.self) private var prefs
    @State private var notifications = ""

    var body: some View {
        @Bindable var prefs = prefs
        StepHeader(
            title: "Where everything is kept",
            lede: "Groundstop keeps its files in a few folders in your home folder, and nowhere else. Storage shows what each takes, at any time.")
        Card {
            row("State folder", model.stateDir, "config.toml, your recipes, and every sandbox: its disk, its event log, the changes waiting for you.", "state", extra: ["sandboxes", "scratch"])
            Divider()
            row("Data folder", Paths.dataDir, "Model weights (by far the largest), runtimes, the engine, the base disk and the agent.", "models", extra: ["parts"])
            Divider()
            row("This app", Paths.appSupport, "The speech model, if you use dictation.", "app", extra: [])
            HStack {
                if model.measuringDisk {
                    ProgressView().controlSize(.small)
                    Text("Measuring…").font(.caption).foregroundStyle(.secondary)
                } else if let r = model.disk {
                    Text("\(Fmt.bytes(r.total)) in all, \(Fmt.bytes(Double(r.diskFree))) of disk free.").font(.callout.weight(.medium))
                }
                Spacer()
            }
        }
        Text("Your project folders are yours: a sandbox works on a copy, and nothing is written back until you apply its changes. A sandbox started without a folder gets one in the state folder, under scratch.")
            .font(.callout)
            .foregroundStyle(.secondary)
            .fixedSize(horizontal: false, vertical: true)
        Card("While you are away") {
            Toggle(isOn: $prefs.notify) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("Tell me when an agent finishes or asks")
                    Text("A notification while this app is in the background or on another sandbox. " + notifications).font(.caption).foregroundStyle(.secondary)
                }
            }
            .onChange(of: prefs.notify) { _, on in if on { Task { await ask() } } }
            Toggle(isOn: $prefs.showMenuBar) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("Keep Groundstop in the menu bar")
                    Text("What waits for you, what runs and what memory it takes, without opening the window.").font(.caption).foregroundStyle(.secondary)
                }
            }
        }
        .task {
            if model.disk == nil { await model.measureDisk() }
            if prefs.notify { await ask() }
        }
    }

    private func ask() async {
        let ok = await Notifier.shared.requestPermission()
        notifications = ok ? "" : "macOS has notifications off for Groundstop: allow them in System Settings › Notifications."
    }

    private func row(_ title: String, _ path: String, _ about: String, _ category: String, extra: [String]) -> some View {
        let bytes = ([category] + extra).reduce(Int64(0)) { $0 + (model.disk?.category($1)?.bytes ?? 0) }
        return VStack(alignment: .leading, spacing: 3) {
            HStack {
                Text(title).font(.headline)
                if model.disk != nil { Text(Fmt.bytes(bytes)).foregroundStyle(.secondary).monospacedDigit() }
                Spacer()
                PathLine(path: path)
            }
            Text(about).font(.callout).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
        }
    }
}

// MARK: - Ready

private struct ReadyStep: View {
    @Environment(AppModel.self) private var model
    @Environment(Prefs.self) private var prefs

    var body: some View {
        let report = model.onboarding
        let ready = model.online && report?.ready == true
        StepHeader(
            title: ready ? "This Mac is ready" : "Almost there",
            lede: ready ? "Start a sandbox whenever you like: say what the agent should do, in a folder of yours or a new one." : "What is left to do is marked below. The guide stays in the Help menu.")
        Card {
            line(model.online && report?.step("daemon")?.isDone == true, "The daemon runs", report?.step("daemon")?.summary ?? "not running")
            line(report?.step("parts")?.isDone == true, "Sandboxes have what they run on", report?.step("parts")?.summary ?? "")
            line(report?.step("model")?.isDone == true, "A model answers", report?.step("model")?.summary ?? "none yet: a sandbox starts without one, and its agent waits")
            line(prefs.dictationEnabled && model.dictation.installed, "Dictation", prefs.dictationEnabled && model.dictation.installed ? "on: hold Right Option in a composer" : "off (optional)", optional: true)
        }
        Card("Good to know") {
            tip("lock.fill", "Every sandbox starts sealed", "It reaches the model and nothing else until you say otherwise, per sandbox.")
            tip("doc.on.doc", "Work comes back as changes", "Review them in a sandbox's Files, then apply them to your folder.")
            tip("command", "⌘K goes anywhere", "And ⌘N starts a sandbox. The full list is in Help › Keyboard Shortcuts.")
            tip("terminal", "The command line does everything too", "groundstop help tour explains the parts in two minutes.")
        }
    }

    private func line(_ done: Bool, _ title: String, _ detail: String, optional: Bool = false) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            Image(systemName: done ? "checkmark.circle.fill" : optional ? "circle" : "exclamationmark.circle.fill")
                .foregroundStyle(done ? AnyShapeStyle(Theme.good) : optional ? AnyShapeStyle(.tertiary) : AnyShapeStyle(Theme.warn))
            Text(title).font(.callout.weight(.medium))
            Text(detail).font(.callout).foregroundStyle(.secondary).lineLimit(2)
            Spacer()
        }
    }

    private func tip(_ icon: String, _ title: String, _ text: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            Image(systemName: icon).foregroundStyle(Theme.ion).frame(width: 20)
            Text(title).font(.callout.weight(.medium))
            Text(text).font(.callout).foregroundStyle(.secondary)
            Spacer()
        }
    }
}
