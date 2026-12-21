import AppKit
import SwiftUI

/// Starting a sandbox: say what the agent should do, in a folder of yours or a
/// new one. Its work comes back as changes you review.
struct NewSandboxView: View {
    @Environment(AppModel.self) private var model
    @Environment(Prefs.self) private var prefs

    @State private var task = Prefs.shared.draft("new")
    @State private var folder = ""
    @State private var attachments: [DaemonClient.Attachment] = []
    /// The seal is never remembered: every sandbox starts sealed unless told.
    /// "host" is no seal at all: the agent runs on this computer, chosen for
    /// this one sandbox only.
    @State private var seal = "sealed"
    @State private var thinking = Prefs.shared.thinking
    @State private var approvals = Prefs.shared.approvals
    @State private var until = ""
    @State private var starting = false
    @State private var acceptance: Acceptance?
    @State private var acceptanceMessage = ""
    @State private var modelChoice = Prefs.shared.newModel
    @State private var problem = ""
    @State private var headline = Headlines.pick()

    var body: some View {
        ZStack {
            StartBackdrop()
            ScrollView {
                VStack(spacing: 0) {
                    Spacer(minLength: 34)
                    Horizon()
                    Text(headline)
                        .font(.system(size: 38, weight: .semibold, design: .serif))
                        .multilineTextAlignment(.center)
                        .padding(.top, 18)
                    Text(onHost
                        ? "On this computer, not in a sandbox: the agent works in the folder itself.\nIts changes land there at once, with no review."
                        : "Say what the agent should do, in a folder of yours or a new one.\nIts work comes back as changes you review.")
                        .font(.title3)
                        .foregroundStyle(onHost ? AnyShapeStyle(Theme.warn) : AnyShapeStyle(.secondary))
                        .multilineTextAlignment(.center)
                        .lineSpacing(2)
                        .padding(.top, 8)

                    composer.padding(.top, 26)
                    // Under the box, out of the way of the text: which model and how
                    // hard it thinks, each a menu, with room for their names.
                    HStack(spacing: 2) {
                        ModelMenu(choice: validChoice) { modelChoice = $0 }
                        ThinkingMenu(level: thinking, offersDefault: true, showsLabel: true) { thinking = $0 }
                        Spacer(minLength: 0)
                    }
                    .padding(.horizontal, 10)
                    .padding(.top, 6)

                    VStack(alignment: .leading, spacing: 12) {
                        if let acceptance { acceptanceTray(acceptance) }
                        if !problem.isEmpty { Banner(problem, tone: .crit) }
                        ModelNotice(choice: validChoice)
                    }
                    .padding(.top, 14)

                    starters.padding(.top, 22)
                    recents.padding(.top, 20)

                    HStack(spacing: 6) {
                        Image(systemName: onHost ? "exclamationmark.triangle.fill" : "lock.shield").foregroundStyle(onHost ? Theme.warn : Theme.sealed)
                        Text(onHost
                            ? "This agent runs on this computer, with your rights, in the folder itself: nothing is copied, what it reaches on the network is not recorded, and nothing waits for review. You confirm it, naming the folder, before it starts and at every start after."
                            : "Every sandbox starts sealed. A folder you attach is copied in, and nothing is written back to it until you apply the changes.")
                    }
                    .font(.callout)
                    .foregroundStyle(onHost ? AnyShapeStyle(.secondary) : AnyShapeStyle(.tertiary))
                    .multilineTextAlignment(.center)
                    .padding(.top, 26)
                }
                .padding(.horizontal, 32)
                .padding(.bottom, 40)
                .frame(maxWidth: 800)
                .frame(maxWidth: .infinity)
            }
        }
        .onChange(of: task) { _, new in Prefs.shared.setDraft("new", new) }
        .onChange(of: folder) { _, _ in acceptance = nil }
        .onChange(of: seal) { old, new in
            acceptance = nil
            // An agent on this computer asks first by default, as the daemon's
            // own default for it; the remembered choice comes back with a seal.
            if new == "host" { approvals = "ask" } else if old == "host" { approvals = prefs.approvals }
        }
        // Switched off in Settings meanwhile: back to a sandbox.
        .onChange(of: model.hostAgents?.isAllowed ?? false) { _, allowed in
            if !allowed, seal == "host" { seal = "sealed" }
        }
        .task {
            await model.loadHostSettings()
            takeSealRequest()
        }
        .onChange(of: model.sealRequest) { _, _ in takeSealRequest() }
    }

    /// A seal asked for from elsewhere (Snapshot's "new:host"): a wider seal is
    /// asked about as from the menu, and this computer only where it is offered.
    private func takeSealRequest() {
        guard let wanted = model.sealRequest else { return }
        model.sealRequest = nil
        switch wanted {
        case "host": if model.hostAgents?.isReady == true { seal = "host" }
        case "gated", "open": chooseSeal(wanted)
        default: seal = "sealed"
        }
    }

    /// Whether this one sandbox's agent is to run on this computer.
    private var onHost: Bool { seal == "host" }

    /// The model chosen, if this Mac still has it; else automatic.
    private var validChoice: String {
        model.provider(named: modelChoice).map { $0.remote == true ? "" : $0.name } ?? ""
    }

    // MARK: The composer

    private var composer: some View {
        VStack(alignment: .leading, spacing: 10) {
            if !folder.isEmpty {
                HStack(spacing: 8) {
                    Image(systemName: "folder.fill").foregroundStyle(Theme.ion)
                    Text(Paths.tilde(folder)).font(Theme.mono).lineLimit(1).truncationMode(.middle)
                    Spacer()
                    Button {
                        folder = ""
                    } label: {
                        Image(systemName: "xmark.circle.fill").foregroundStyle(.secondary)
                    }
                    .buttonStyle(.plain)
                    .help("Start in a new, empty folder instead")
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 7)
                .background((onHost ? Theme.warn : Theme.ion).opacity(0.1), in: RoundedRectangle(cornerRadius: 9, style: .continuous))
                .help(onHost ? "The folder the agent works in, on this computer: it is not copied, and its changes land in it at once." : "The folder the agent works on, copied into its sandbox.")
            }
            AttachmentTray(attachments: $attachments, note: "sent with the task")
            ComposerField(
                text: $task, attachments: $attachments,
                placeholder: "Describe the task. You can keep talking to the agent afterwards.",
                onSubmit: { start() })
                .font(.title3)
                .frame(minHeight: 74, alignment: .topLeading)
            HStack(spacing: 4) {
                attachMenu
                sealMenu
                ApprovalsMenu(mode: approvals) { approvals = $0 }
                deadlineMenu
                Text(summary).font(.caption).foregroundStyle(.tertiary).lineLimit(1).padding(.leading, 6)
                Spacer(minLength: 8)
                DictationButton()
                Button {
                    start()
                } label: {
                    Group {
                        if starting {
                            ProgressView().controlSize(.small)
                        } else {
                            Image(systemName: "arrow.up").font(.system(size: 15, weight: .bold))
                        }
                    }
                    .foregroundStyle(.white)
                    .frame(width: 34, height: 34)
                    .background(model.canStartSandboxes ? Theme.ion : Color.secondary, in: Circle())
                }
                .buttonStyle(.plain)
                .disabled(starting || !model.canStartSandboxes)
                .help(hint)
                .padding(.leading, 4)
            }
        }
        .padding(.horizontal, 18)
        .padding(.top, 16)
        .padding(.bottom, 12)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 22, style: .continuous).strokeBorder(Color.primary.opacity(0.1)))
        .shadow(color: .black.opacity(0.12), radius: 24, y: 10)
    }

    private var attachMenu: some View {
        IconMenu(help: "Attach a folder of yours, or images") {
            BarIcon("paperclip", tint: folder.isEmpty && attachments.isEmpty ? nil : Theme.ion)
        } content: {
            MenuHeading("Attach")
            MenuRow(icon: "folder", tint: Theme.ion, title: folder.isEmpty ? "Sandbox folder…" : "Change the sandbox folder…", about: onHost ? "A folder of yours: the agent works in it itself, not in a copy." : "A folder of yours, copied into the sandbox.") { chooseFolder() }
            MenuRow(icon: "photo", tint: Theme.ion, title: "Images…", about: "PNG, JPEG, GIF or WebP, up to 8 of 5 MiB each. Or paste or drop them.", disabled: attachments.count >= ImageIntake.maxCount) {
                attach(ImageIntake.choose())
            }
            if !folder.isEmpty {
                MenuRow(icon: "folder.badge.minus", title: "Remove the folder", about: "Start in a new, empty folder.") { folder = "" }
            }
            if !recentFolders.isEmpty {
                MenuHeading("Recent folders")
                ForEach(recentFolders.prefix(5), id: \.self) { f in
                    MenuRow(icon: "clock.arrow.circlepath", title: (f as NSString).lastPathComponent, about: Paths.tilde(f), selected: f == folder) { folder = f }
                }
            }
        }
    }

    private var sealMenu: some View {
        IconMenu(help: onHost
            ? "On this computer, not a sandbox: the agent works in the folder itself, with your rights, and its changes land at once with no review. For this sandbox only."
            : sealLabel + ". What the sandbox can reach from its first moment; you can change it later, in its details.") {
            if onHost {
                HStack(spacing: 4) {
                    BarIcon("exclamationmark.triangle.fill", tint: Theme.warn)
                    Text("On this computer").font(.caption.weight(.semibold)).foregroundStyle(Theme.warn)
                }
            } else {
                BarIcon(Words.net(seal).icon, tint: Theme.net(seal))
            }
        } content: {
            MenuHeading("The seal at the start")
            MenuRow(
                icon: Words.net("sealed").icon, tint: Theme.sealed, title: "Sealed",
                about: folder.isEmpty ? "The model and nothing else." : "The model and nothing else, unless the folder's sandbox file asks for more: you are asked first.",
                selected: seal == "sealed") { seal = "sealed" }
            MenuRow(
                icon: Words.net("gated").icon, tint: Theme.gated, title: "Gated: package registries",
                about: "The model and package downloads." + (folder.isEmpty ? "" : " Used in place of what the folder's sandbox file asks."),
                selected: seal == "gated") { chooseSeal("gated") }
            MenuRow(
                icon: Words.net("open").icon, tint: Theme.open, title: "Open",
                about: "The model and any public host." + (folder.isEmpty ? "" : " Used in place of what the folder's sandbox file asks."),
                selected: seal == "open") { chooseSeal("open") }
            // Only where the user turned it on in Settings, after the warning.
            if let host = model.hostAgents, host.isAllowed {
                Divider().padding(.vertical, 4)
                MenuRow(
                    icon: "exclamationmark.triangle.fill", tint: Theme.warn, title: "On this computer — not a sandbox",
                    about: host.isReady
                        ? "The agent works in the folder itself, with your rights: no seal, no copy, no review. You confirm it, naming the folder, at every start."
                        : "Not available: " + ((host.problem ?? "").isEmpty ? "this Mac cannot run an agent itself yet." : (host.problem ?? "")),
                    selected: onHost, disabled: !host.isReady) { seal = "host" }
            }
        }
    }

    private var deadlineMenu: some View {
        IconMenu(help: until.isEmpty ? "No deadline. Keep the agent working until a time: it is told to go on when it stops early." : "Keeps working until " + until, width: 300) {
            HStack(spacing: 3) {
                BarIcon(until.isEmpty ? "clock" : "clock.fill", tint: until.isEmpty ? nil : Theme.ion)
                if !until.isEmpty { Text(until).font(.caption.weight(.semibold)).foregroundStyle(Theme.ion) }
            }
        } content: {
            MenuHeading("Keep working until")
            MenuRow(icon: "clock", title: "No deadline", about: "The agent stops when it thinks it is done.", selected: until.isEmpty) { until = "" }
            ForEach([("30m", "Half an hour"), ("1h", "An hour"), ("2h", "Two hours"), ("4h", "Four hours"), ("8h", "Eight hours")], id: \.0) { value, name in
                MenuRow(icon: "timer", tint: Theme.ion, title: name, selected: until == value) { until = value }
            }
            MenuRow(icon: "sunrise", tint: Theme.sun, title: "Tomorrow morning", about: "Until 07:30: told to go on if it stops early.", selected: until == "07:30") { until = "07:30" }
        }
    }

    /// The choices in words, beside the icons that stand for them.
    private var summary: String {
        if starting { return "Starting the sandbox…" }
        if !model.canStartSandboxes { return "The daemon cannot start sandboxes" }
        if !attachments.isEmpty, task.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return "Say what to do with the images" }
        var parts = [folder.isEmpty ? "New folder" : (folder as NSString).lastPathComponent, onHost ? "On this computer" : Words.net(seal).label]
        if !thinking.isEmpty { parts.append(Words.thinking(thinking).label + " thinking") }
        if approvals == "ask" { parts.append("asks first") }
        if !until.isEmpty { parts.append("until " + until) }
        return parts.joined(separator: " · ")
    }

    private var sealLabel: String {
        switch seal {
        case "gated": return "Gated"
        case "open": return "Open"
        default: return folder.isEmpty ? "Sealed" : "Sealed unless the folder asks"
        }
    }

    private var hint: String {
        if starting { return "Starting the sandbox…" }
        if !model.canStartSandboxes { return "The daemon cannot start sandboxes" }
        return "Start (Return). Shift-Return makes a new line."
    }

    private var recentFolders: [String] {
        var seen = Set<String>()
        let scratch = model.stateDir + "/scratch/"
        return (prefs.recentFolders + model.sandboxes.compactMap(\.project).filter { !$0.hasPrefix(scratch) })
            .filter { seen.insert($0).inserted && Paths.exists($0) }
    }

    /// Ways to begin, for a page that would otherwise be blank.
    private var starters: some View {
        VStack(spacing: 10) {
            Text("Or begin with one of these").font(.caption).foregroundStyle(.tertiary)
            FlowRow(spacing: 8, centered: true) {
                ForEach(Starter.all) { starter in
                    Button {
                        task = starter.text
                    } label: {
                        Label(starter.title, systemImage: starter.icon)
                            .font(.callout)
                            .padding(.horizontal, 12)
                            .padding(.vertical, 7)
                            .background(.regularMaterial, in: Capsule())
                            .overlay(Capsule().strokeBorder(Color.primary.opacity(0.08)))
                            .contentShape(Capsule())
                    }
                    .buttonStyle(.plain)
                    .help(starter.text)
                }
            }
            .frame(maxWidth: 736)
        }
    }

    @ViewBuilder
    private var recents: some View {
        if folder.isEmpty, !recentFolders.isEmpty {
            HStack(spacing: 8) {
                Text("In a recent folder").font(.caption).foregroundStyle(.tertiary)
                ForEach(recentFolders.prefix(4), id: \.self) { f in
                    Button {
                        folder = f
                    } label: {
                        Label((f as NSString).lastPathComponent, systemImage: "folder")
                            .font(.callout)
                            .foregroundStyle(Theme.ion)
                            .padding(.horizontal, 10)
                            .padding(.vertical, 5)
                            .background(Theme.ion.opacity(0.1), in: Capsule())
                            .contentShape(Capsule())
                    }
                    .buttonStyle(.plain)
                    .help(f)
                }
            }
        }
    }

    // MARK: Acceptance

    /// A folder whose sandbox file asks for more than a sealed sandbox: every
    /// field it asks for, and why, before anything starts.
    private func acceptanceTray(_ a: Acceptance) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Label("This folder asks for more than a sealed sandbox", systemImage: "exclamationmark.shield.fill")
                .font(.headline)
                .foregroundStyle(Theme.warn)
            if !acceptanceMessage.isEmpty { Text(acceptanceMessage).font(.callout) }
            if let f = a.file, !f.isEmpty { PathLine(path: f) }
            VStack(alignment: .leading, spacing: 6) {
                ForEach(Array((a.fields ?? []).prefix(50).enumerated()), id: \.offset) { _, field in
                    VStack(alignment: .leading, spacing: 2) {
                        Text(verbatim: "\(field.field ?? "") = \(field.value?.display ?? "")").font(Theme.mono).textSelection(.enabled)
                        if let why = field.why, !why.isEmpty { Text(why).font(.caption).foregroundStyle(.secondary) }
                    }
                }
            }
            HStack {
                Button("Accept and Start") { start(accept: a.hash) }
                    .buttonStyle(.borderedProminent)
                    .disabled((a.hash ?? "").isEmpty || starting)
                Button("Cancel") { acceptance = nil }
                Text("Nothing starts until you accept.").font(.caption).foregroundStyle(.secondary)
            }
        }
        .padding(14)
        .background(Theme.warn.opacity(0.09), in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).strokeBorder(Theme.warn.opacity(0.35)))
    }

    // MARK: Actions

    private func chooseFolder() {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.allowsMultipleSelection = false
        panel.prompt = "Use This Folder"
        panel.message = onHost
            ? "The agent works in this folder itself, on this computer: its changes land in it at once, with no review."
            : "The folder is copied into the sandbox. Nothing is written back until you apply the changes."
        if let last = recentFolders.first { panel.directoryURL = URL(fileURLWithPath: last).deletingLastPathComponent() }
        if panel.runModal() == .OK, let url = panel.url { folder = url.path }
    }

    private func attach(_ urls: [URL]) {
        for p in ImageIntake.add(urls: urls, to: &attachments) { model.toast(p, error: true) }
    }

    private func chooseSeal(_ mode: String) {
        Task {
            let ok: Bool
            if mode == "gated" {
                ok = await model.confirm(
                    "Let the package registries through?",
                    "For downloads only, from the first moment of this sandbox. Hosts of your own are added in its details once it runs. " + Words.registryWarning,
                    button: "Allow registries")
            } else {
                ok = await model.confirm(
                    "Start with the seal open?",
                    "The agent will reach any public host from its first moment, so anything it reads can leave. Every request is logged, and this computer and private networks stay out of reach.",
                    button: "Use Open")
            }
            if ok { seal = mode }
        }
    }

    /// `confirmHost` is the token of the confirmation the user just gave for an
    /// agent on this computer; it goes with this one request and is kept nowhere.
    private func start(accept: String? = nil, confirmHost: String? = nil) {
        guard !starting, model.canStartSandboxes else { return }
        let words = task.trimmingCharacters(in: .whitespacesAndNewlines)
        if !attachments.isEmpty, words.isEmpty {
            problem = "Say what the agent should do with the images."
            return
        }
        problem = ""
        starting = true
        let images = attachments
        var new = DaemonClient.NewSandbox()
        new.path = folder.isEmpty ? nil : folder
        // With images, the task goes as the first message: a task carries no pictures.
        new.task = images.isEmpty ? words : nil
        new.until = until
        new.thinking = thinking
        new.approvalMode = approvals
        new.accept = accept
        new.provider = validChoice.isEmpty ? nil : validChoice
        switch seal {
        case "gated": new.network = ["mode": "gated", "registries": true]
        case "open": new.network = ["mode": "open"]
        case "host":
            // No network policy: there is no seal around an agent on this computer.
            new.driver = "host"
            new.confirmHost = confirmHost
        default: break
        }
        let host = onHost
        Task {
            var asked: HostConfirmation?
            do {
                let sb = try await model.client.createSandbox(new)
                if !folder.isEmpty { prefs.rememberFolder(folder) }
                prefs.thinking = thinking
                // An agent on this computer asks first unless told; that is not
                // the user's choice for the sandboxes after it.
                if !host { prefs.approvals = approvals }
                prefs.newModel = validChoice
                Prefs.shared.setDraft("new", "")
                task = ""
                attachments = []
                acceptance = nil
                await model.refresh()
                model.route = .sandbox(sb.id)
                if !images.isEmpty { await sendFirst(sb.id, words, images) }
            } catch let e as DaemonError where e.code == "acceptance_required" {
                acceptance = e.acceptance
                acceptanceMessage = e.errorDescription ?? ""
            } catch let e as DaemonError where e.code == "host_confirmation_required" && e.host != nil && confirmHost == nil {
                asked = e.host
            } catch where error.daemonCode == "host_agents_off" {
                problem = "Agents on this computer are switched off. Turn them on in Settings › General, or choose a seal for a sandbox."
                await model.loadHostSettings()
            } catch let e as DaemonError where e.status == 400 && e.message.contains("unknown field \"provider\"") {
                problem = "This daemon is older than the app and cannot start a sandbox on a model you chose. Choose Automatic, or move the daemon to this version: groundstop stop, then groundstop start."
            } catch let e as DaemonError where e.status == 400 && e.message.contains("unknown field \"network\"") {
                problem = "This daemon is older than the app and cannot start a sandbox with a seal you chose. Start it sealed and change the seal in its details, or move the daemon to this version: groundstop stop, then groundstop start."
            } catch {
                problem = error.words
            }
            starting = false
            // The daemon wants the user's word first: its warning and the
            // folder. Confirmed, the same request goes again with the token.
            if let asked, let token = asked.token, !token.isEmpty, await model.confirmHost(asked) {
                start(accept: accept, confirmHost: token)
            }
        }
    }

    /// The first message, with its pictures, once the machine takes messages.
    private func sendFirst(_ id: String, _ text: String, _ images: [DaemonClient.Attachment]) async {
        let deadline = Date().addingTimeInterval(90)
        while true {
            do {
                _ = try await model.client.send(id, text: text, images: images)
                return
            } catch {
                let state = model.sandbox(id)?.state
                if error.daemonCode == "sandbox_stopped", Date() < deadline, state != "failed", state != "stopped" {
                    try? await Task.sleep(for: .seconds(1))
                    continue
                }
                Prefs.shared.setDraft(id, text)
                model.session(for: id).draft = text
                model.toast(
                    error.daemonCode == "too_large"
                        ? "The first message was not sent: at most 8 images of 5 MiB each go with one message. Its text is in the composer."
                        : "The first message was not sent (its text is in the composer): " + error.words, error: true)
                return
            }
        }
    }
}

/// A task to begin from.
struct Starter: Identifiable {
    var id: String { title }
    var icon: String
    var title: String
    var text: String

    static let all: [Starter] = [
        Starter(icon: "book", title: "Explain a project", text: "Read this project and explain how it is put together: the main parts, how they talk to each other, and where to start reading."),
        Starter(icon: "ladybug", title: "Find and fix a bug", text: "Run the tests. If any fail, find out why, fix the cause, and run them again. Tell me what you changed."),
        Starter(icon: "checklist", title: "Write tests", text: "Find the part of this project with the fewest tests, write tests for it, run them, and tell me what they found."),
        Starter(icon: "paintbrush", title: "Build a small site", text: "Build a single-page website for a small bakery: one HTML file, one stylesheet, no build step. Make it look good on a phone."),
        Starter(icon: "wand.and.stars", title: "Tidy something up", text: "Find one thing in this project that is harder to read than it needs to be, propose a simpler version, and make the change if the tests still pass."),
    ]
}

/// The start screen's sky: the brand's colours as light, behind everything.
struct StartBackdrop: View {
    var body: some View {
        ZStack {
            Rectangle().fill(.background)
            RadialGradient(colors: [Theme.sun.opacity(0.14), .clear], center: UnitPoint(x: 0.5, y: 0.02), startRadius: 10, endRadius: 460)
            RadialGradient(colors: [Theme.ion.opacity(0.17), .clear], center: UnitPoint(x: 0.05, y: 0.0), startRadius: 10, endRadius: 620)
            RadialGradient(colors: [Theme.open.opacity(0.09), .clear], center: UnitPoint(x: 1.0, y: 0.05), startRadius: 10, endRadius: 560)
        }
        .ignoresSafeArea()
    }
}

/// The mark, alive: the sun over the ground line, breathing slowly.
struct Horizon: View {
    @State private var up = false

    var body: some View {
        VStack(spacing: 9) {
            Circle()
                .fill(Theme.sun)
                .frame(width: 44, height: 44)
                .shadow(color: Theme.sun.opacity(up ? 0.7 : 0.4), radius: up ? 30 : 16)
                .offset(y: up ? -3 : 2)
            Capsule().fill(Color.primary.opacity(0.8)).frame(width: 104, height: 5)
        }
        .frame(height: 76, alignment: .bottom)
        .onAppear { withAnimation(.easeInOut(duration: 3.6).repeatForever(autoreverses: true)) { up = true } }
        .accessibilityHidden(true)
    }
}

/// A line to greet the user with, by the time of day.
enum Headlines {
    static func pick() -> String {
        let hour = Calendar.current.component(.hour, from: Date())
        let lines: [String]
        switch hour {
        case 5..<12: lines = ["Good morning. What should get done?", "What are we building this morning?", "A fresh sandbox for a fresh day."]
        case 12..<18: lines = ["What should the agent do?", "What needs doing this afternoon?", "Hand it something to work on."]
        case 18..<23: lines = ["One more thing before the day ends?", "What should it work on tonight?", "Leave it something for the evening."]
        default: lines = ["Something for it to do while you sleep?", "A task for the small hours.", "What should be done by morning?"]
        }
        return lines.randomElement() ?? "What should the agent do?"
    }
}

/// Lays its children out in rows, wrapping to the width.
struct FlowRow: Layout {
    var spacing: CGFloat = 8
    /// Each row in the middle of the width, instead of at its leading edge.
    var centered = false

    private func rows(_ width: CGFloat, _ subviews: Subviews) -> [(items: [(Int, CGSize)], width: CGFloat, height: CGFloat)] {
        var out: [(items: [(Int, CGSize)], width: CGFloat, height: CGFloat)] = []
        var current: [(Int, CGSize)] = []
        var x: CGFloat = 0, height: CGFloat = 0
        for (i, v) in subviews.enumerated() {
            let s = v.sizeThatFits(.unspecified)
            if !current.isEmpty, x + s.width > width {
                out.append((current, x - spacing, height))
                current = []
                x = 0
                height = 0
            }
            current.append((i, s))
            x += s.width + spacing
            height = max(height, s.height)
        }
        if !current.isEmpty { out.append((current, x - spacing, height)) }
        return out
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let width = proposal.width ?? .infinity
        let laid = rows(width, subviews)
        let height = laid.reduce(0) { $0 + $1.height } + spacing * CGFloat(max(0, laid.count - 1))
        let widest = laid.map(\.width).max() ?? 0
        return CGSize(width: centered && width.isFinite ? width : min(widest, width), height: height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var y = bounds.minY
        for row in rows(bounds.width, subviews) {
            var x = bounds.minX + (centered ? max(0, (bounds.width - row.width) / 2) : 0)
            for (i, s) in row.items {
                subviews[i].place(at: CGPoint(x: x, y: y), proposal: ProposedViewSize(s))
                x += s.width + spacing
            }
            y += row.height + spacing
        }
    }
}
