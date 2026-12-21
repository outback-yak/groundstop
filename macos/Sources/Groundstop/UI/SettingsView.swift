import AVFoundation
import ServiceManagement
import SwiftUI

struct SettingsView: View {
    @AppStorage("settingsTab") private var tab = "general"

    var body: some View {
        TabView(selection: $tab) {
            Tab("General", systemImage: "gearshape", value: "general") { GeneralSettings() }
            Tab("Appearance", systemImage: "paintpalette", value: "appearance") { AppearanceSettings() }
            Tab("Dictation", systemImage: "mic", value: "dictation") { DictationSettings() }
            Tab("Downloads", systemImage: "arrow.down.circle", value: "downloads") { DownloadSettings() }
            Tab("Advanced", systemImage: "wrench.and.screwdriver", value: "advanced") { AdvancedSettings() }
        }
        .frame(width: 660, height: 620)
    }
}

private struct GeneralSettings: View {
    @Environment(AppModel.self) private var model
    @Environment(Prefs.self) private var prefs
    @State private var notificationNote = ""
    @State private var loginItem = LoginItem.isOn
    @State private var loginNote = ""
    /// The warning before agents on this computer are allowed.
    @State private var askHostAgents = false

    var body: some View {
        @Bindable var prefs = prefs
        Form {
            Section {
                Picker("Thinking", selection: $prefs.thinking) {
                    Text("The default (medium)").tag("")
                    ForEach(Words.thinkingLevels, id: \.self) { Text(Words.thinking($0).label).tag($0) }
                }
                Picker("What the agent asks", selection: $prefs.approvals) {
                    Text("Auto-approve").tag("auto")
                    Text("Ask first").tag("ask")
                }
                Picker("Name them by", selection: Binding(
                    get: { model.hostSettings?.naming ?? "task" }, set: { mode in Task { await model.setNaming(mode) } })) {
                    Text("Their model").tag("model")
                    Text("Their first words").tag("task")
                    Text("Their folder").tag("folder")
                }
                .disabled(model.hostSettings == nil)
            } header: {
                Text("New sandboxes start with")
            } footer: {
                Text("\(namingNote) A name you give always stays. The seal is not here on purpose: every sandbox starts sealed unless you choose otherwise as you start it.")
            }

            // Only from a daemon that knows of them.
            if let host = model.hostAgents {
                Section {
                    Toggle(isOn: Binding(
                        get: { host.isAllowed },
                        set: { on in
                            // On only after the warning; off at once.
                            if on { askHostAgents = true } else { Task { await model.setHostAgents(false) } }
                        })) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("Allow agents on this computer")
                            Text("Not a sandbox: the agent runs on this Mac itself. When on, a new sandbox's seal menu offers it, for that sandbox only.").font(.caption).foregroundStyle(.secondary)
                        }
                    }
                    .toggleStyle(.switch)
                    .disabled(model.isBusy("host-agents"))
                    if host.isAllowed, !host.isReady {
                        HStack(alignment: .firstTextBaseline, spacing: 6) {
                            Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(Theme.warn)
                            Text("Allowed, but this Mac cannot run one yet: " + ((host.problem ?? "").isEmpty ? "the daemon did not say why." : (host.problem ?? "")))
                                .font(.caption)
                                .textSelection(.enabled)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                    } else if host.isAllowed {
                        Text("On. Each agent on this computer still asks you to confirm, naming its folder, every time it starts.")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                } header: {
                    Text("Agents on this computer")
                } footer: {
                    Text("Off unless you turn it on. Such an agent acts with your user's rights in the folder itself: no seal, no copy, no review, and Groundstop does not record what it does. Kept in config.toml as [host_agents].")
                }
            }

            Section("Writing to an agent") {
                Picker("Send with", selection: $prefs.sendKey) {
                    Text("Return").tag("return")
                    Text("⌘ Return").tag("cmdReturn")
                }
                .pickerStyle(.segmented)
                Text(prefs.sendKey == "cmdReturn" ? "Return makes a new line; Command-Return sends. For long, careful messages." : "Return sends; Shift-Return makes a new line.")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }

            Section("While agents work") {
                Toggle("Keep this Mac awake", isOn: $prefs.keepAwake)
                Text("Only while an agent is in the middle of a turn, so a long run is not cut short by the Mac dozing off. The display may still sleep." + (model.isKeepingAwake ? " Holding it awake now." : ""))
                    .font(.caption)
                    .foregroundStyle(.secondary)
                Toggle("Notify me", isOn: $prefs.notify)
                    .onChange(of: prefs.notify) { _, on in
                        if on {
                            Task {
                                let ok = await Notifier.shared.requestPermission()
                                notificationNote = ok ? "" : "macOS has notifications off for Groundstop: allow them in System Settings › Notifications."
                            }
                        }
                    }
                if prefs.notify {
                    Toggle("When an agent finishes its turn", isOn: $prefs.notifyFinish).padding(.leading, 18)
                    Toggle("When an agent asks or waits for me", isOn: $prefs.notifyAsk).padding(.leading, 18)
                    Toggle("When a sandbox fails", isOn: $prefs.notifyFail).padding(.leading, 18)
                    Toggle("With a sound", isOn: $prefs.notifySound).padding(.leading, 18)
                }
                Text(notificationNote.isEmpty ? "Only while the app is in the background or on another sandbox. The Dock icon always shows how many wait." : notificationNote)
                    .font(.caption)
                    .foregroundStyle(notificationNote.isEmpty ? AnyShapeStyle(.secondary) : AnyShapeStyle(Theme.warn))
            }

            Section("This app") {
                Toggle("Open Groundstop when I log in", isOn: Binding(
                    get: { loginItem },
                    set: { on in
                        loginNote = LoginItem.set(on) ?? ""
                        loginItem = LoginItem.isOn
                    }))
                    .disabled(!LoginItem.available)
                if !loginNote.isEmpty || !LoginItem.available {
                    Text(LoginItem.available ? loginNote : "Available when the app runs from Groundstop.app.").font(.caption).foregroundStyle(.secondary)
                }
                Toggle("Show Groundstop in the menu bar", isOn: $prefs.showMenuBar)
                Text("With it, closing the window leaves the app running, so it can go on telling you what waits. The daemon and your sandboxes run on either way.")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                HStack {
                    Button("Open the Setup Guide…") { model.showGuide = true }
                    Button("Open the Web App") { Task { await model.openWebApp() } }
                }
            }
        }
        .formStyle(.grouped)
        .alert("Allow agents on this computer?", isPresented: $askHostAgents) {
            Button("Allow agents on this computer", role: .destructive) { Task { await model.setHostAgents(true) } }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text((model.hostAgents?.warning ?? "").isEmpty ? HostWords.warning : (model.hostAgents?.warning ?? ""))
        }
        .task { await model.loadHostSettings() }
    }

    private var namingNote: String {
        switch model.hostSettings?.naming {
        case "model": return "A sandbox's own model gives it a short title from its task."
        case "folder": return "A sandbox keeps its project folder's name."
        default: return "A sandbox is named after the first words of its task."
        }
    }
}

/// Opening the app at login, through the system's own list of login items.
enum LoginItem {
    static var available: Bool { Bundle.main.bundleIdentifier != nil }

    static var isOn: Bool { available && SMAppService.mainApp.status == .enabled }

    /// Turns it on or off; returns what went wrong, if anything did.
    static func set(_ on: Bool) -> String? {
        do {
            if on { try SMAppService.mainApp.register() } else { try SMAppService.mainApp.unregister() }
            return nil
        } catch {
            return "macOS did not change it: \(error.localizedDescription) You can also add Groundstop in System Settings › General › Login Items."
        }
    }
}

// MARK: - Appearance

private struct AppearanceSettings: View {
    @Environment(Prefs.self) private var prefs

    var body: some View {
        @Bindable var prefs = prefs
        Form {
            Section("Theme") {
                HStack(spacing: 14) {
                    theme("system", "As macOS is", top: Color(hex: 0xF2EFE8), bottom: Color(hex: 0x1B1A18))
                    theme("light", "Light", top: Color(hex: 0xF7F5F0), bottom: Color(hex: 0xECE8DF))
                    theme("dark", "Dark", top: Color(hex: 0x23211E), bottom: Color(hex: 0x100F0E))
                }
                .padding(.vertical, 4)
            }
            Section {
                HStack(spacing: 12) {
                    ForEach(Accent.allCases) { accent in
                        Button {
                            prefs.accent = accent.rawValue
                        } label: {
                            VStack(spacing: 5) {
                                ZStack {
                                    Circle().fill(accent.color).frame(width: 30, height: 30)
                                    if prefs.accent == accent.rawValue {
                                        Image(systemName: "checkmark").font(.system(size: 12, weight: .bold)).foregroundStyle(.white)
                                    }
                                }
                                .overlay(Circle().strokeBorder(Color.primary.opacity(prefs.accent == accent.rawValue ? 0.5 : 0), lineWidth: 2).padding(-4))
                                Text(accent.name).font(.caption2).foregroundStyle(prefs.accent == accent.rawValue ? AnyShapeStyle(.primary) : AnyShapeStyle(.secondary))
                            }
                            .frame(width: 62)
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                    }
                }
                .padding(.vertical, 4)
            } header: {
                Text("Accent colour")
            } footer: {
                Text("The colour of buttons, selections and charts in this app only. Groundstop is the brand's own indigo; macOS follows the colour you chose in System Settings › Appearance. What a seal lets through keeps its own colours: green for sealed, orange for open.")
            }
            Section("Conversations") {
                Picker("Text size", selection: $prefs.textSize) {
                    Text("Small").tag("small")
                    Text("Medium").tag("medium")
                    Text("Large").tag("large")
                }
                .pickerStyle(.segmented)
                Text("The quick brown yak cleared the runway before the sandbox opened.")
                    .font(.system(size: Theme.textSize))
                    .padding(.vertical, 2)
                Toggle("Show an agent's thinking as it is written", isOn: $prefs.thinkingExpanded)
                Toggle("Open a sandbox with its details showing", isOn: $prefs.inspectorOpen)
            }
            Section {
                HStack(spacing: 14) {
                    Mascot(size: 64)
                    VStack(alignment: .leading, spacing: 3) {
                        Text("The yak").font(.headline)
                        Text("Outback Yak's yak, in a pilot's cap with the sun over the ground line for a badge. It keeps the runway clear.")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
        }
        .formStyle(.grouped)
    }

    private func theme(_ value: String, _ name: String, top: Color, bottom: Color) -> some View {
        let chosen = prefs.appearance == value
        return Button {
            prefs.appearance = value
        } label: {
            VStack(spacing: 6) {
                ZStack {
                    RoundedRectangle(cornerRadius: 9, style: .continuous).fill(LinearGradient(
                        stops: value == "system" ? [.init(color: top, location: 0.5), .init(color: bottom, location: 0.5)] : [.init(color: top, location: 0), .init(color: bottom, location: 1)],
                        startPoint: value == "system" ? .leading : .top, endPoint: value == "system" ? .trailing : .bottom))
                    VStack(alignment: .leading, spacing: 4) {
                        Capsule().fill(Theme.ion).frame(width: 34, height: 6)
                        Capsule().fill(Color.gray.opacity(0.5)).frame(width: 60, height: 5)
                        Capsule().fill(Color.gray.opacity(0.35)).frame(width: 46, height: 5)
                    }
                }
                .frame(width: 120, height: 70)
                .overlay(RoundedRectangle(cornerRadius: 9, style: .continuous).strokeBorder(chosen ? Theme.ion : Color.primary.opacity(0.12), lineWidth: chosen ? 2.5 : 1))
                Text(name).font(.caption).foregroundStyle(chosen ? AnyShapeStyle(.primary) : AnyShapeStyle(.secondary))
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }
}

// MARK: - Dictation

private struct DictationSettings: View {
    @Environment(AppModel.self) private var model
    @Environment(Prefs.self) private var prefs

    var body: some View {
        @Bindable var prefs = prefs
        Form {
            Section {
                DictationSetup()
            } footer: {
                Text("The speech model is \(Dictation.modelName): Apache 2.0, 450M parameters, the most accurate open model under a billion on the Open ASR Leaderboard when this was built. It runs through FluidAudio's Core ML build on the Neural Engine. The audio stays in memory on this Mac and is dropped after each request.")
            }
            Section("How it listens") {
                Picker("Language", selection: $prefs.dictationLanguage) {
                    Text("Detect it").tag("auto")
                    Divider()
                    ForEach(Dictation.languages, id: \.code) { Text($0.name).tag($0.code) }
                }
                Text("Naming the language is more reliable than detecting it on requests shorter than about four seconds. Nepali and Hindi are not among the fourteen: use the keyboard, or macOS dictation (press the microphone key), for those.")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                Picker("Transcript", selection: $prefs.dictationMode) {
                    Text("Clean").tag("clean")
                    Text("Word for word").tag("verbatim")
                }
                .pickerStyle(.segmented)
                Text(prefs.dictationMode == "clean" ? "Fillers, false starts and repeated words are left out: what you meant to say." : "Every word as it was said.")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                Toggle("Hold Right Option to talk", isOn: $prefs.dictationHoldKey)
                Text("While a composer has the caret. The microphone button in the composer always works: press to talk, press again to stop.")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            Section("Memory") {
                Picker("Unload the speech model", selection: $prefs.dictationIdleMinutes) {
                    Text("After 2 idle minutes").tag(2)
                    Text("After 10 idle minutes").tag(10)
                    Text("After an hour").tag(60)
                    Text("Never").tag(0)
                }
                HStack {
                    Text(model.dictation.loaded ? "Loaded now: " + Dictation.memoryNote + "." : "Not loaded: it takes no memory until you dictate. Loaded, " + Dictation.memoryNote + ".")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    Spacer()
                    if model.dictation.loaded { Button("Unload Now") { model.dictation.unload() }.controlSize(.small) }
                }
            }
        }
        .formStyle(.grouped)
    }
}

/// Turning dictation on: the download, the microphone, and a place to try it.
/// Shared by Settings and the setup guide.
struct DictationSetup: View {
    @Environment(AppModel.self) private var model
    @Environment(Prefs.self) private var prefs
    @State private var mic = AVCaptureDevice.authorizationStatus(for: .audio)
    @State private var heard = ""

    var body: some View {
        @Bindable var prefs = prefs
        let d = model.dictation
        VStack(alignment: .leading, spacing: 10) {
            Toggle(isOn: $prefs.dictationEnabled) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("Dictation").font(.headline)
                    Text("A microphone in every composer. On this Mac only.").font(.caption).foregroundStyle(.secondary)
                }
            }
            .toggleStyle(.switch)

            if prefs.dictationEnabled {
                Divider()
                // 1. The speech model.
                HStack(alignment: .top, spacing: 10) {
                    Image(systemName: d.installed ? "checkmark.circle.fill" : "1.circle").foregroundStyle(d.installed ? Theme.good : Theme.ion).font(.title3)
                    VStack(alignment: .leading, spacing: 4) {
                        Text("The speech model").font(.callout.weight(.medium))
                        if d.downloading {
                            ProgressView(value: d.downloadFraction)
                            Text(d.downloadNote).font(.caption).foregroundStyle(.secondary)
                        } else if d.installed {
                            Text("\(Dictation.modelName), downloaded.").font(.caption).foregroundStyle(.secondary)
                            PathLine(path: Paths.speechDir)
                        } else {
                            Text("\(Dictation.modelName): about \(Fmt.bytes(Dictation.diskBytes)) to download from Hugging Face, once, into this app's own folder.")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                                .fixedSize(horizontal: false, vertical: true)
                            Button("Download the Speech Model") { Task { await d.install() } }
                        }
                        if let e = d.error, !d.busy { Text(e).font(.caption).foregroundStyle(Theme.crit).textSelection(.enabled) }
                    }
                    Spacer()
                    if d.installed, !d.downloading {
                        Button("Delete") {
                            Task {
                                if await model.confirm("Delete the speech model?", "Dictation stops working until you download it again.", button: "Delete", destructive: true) { d.uninstall() }
                            }
                        }
                        .controlSize(.small)
                    }
                }
                // 2. The microphone.
                HStack(alignment: .top, spacing: 10) {
                    Image(systemName: mic == .authorized ? "checkmark.circle.fill" : "2.circle").foregroundStyle(mic == .authorized ? Theme.good : Theme.ion).font(.title3)
                    VStack(alignment: .leading, spacing: 4) {
                        Text("The microphone").font(.callout.weight(.medium))
                        switch mic {
                        case .authorized:
                            Text("Groundstop may use it. It listens only while you hold the key or the button shows red.").font(.caption).foregroundStyle(.secondary)
                        case .notDetermined:
                            Text("macOS asks you once whether Groundstop may use the microphone.").font(.caption).foregroundStyle(.secondary)
                            Button("Allow the Microphone…") {
                                Task {
                                    _ = await AVCaptureDevice.requestAccess(for: .audio)
                                    mic = AVCaptureDevice.authorizationStatus(for: .audio)
                                }
                            }
                        default:
                            Text("macOS does not let Groundstop use the microphone. Allow it in System Settings › Privacy & Security › Microphone.")
                                .font(.caption)
                                .foregroundStyle(Theme.warn)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                    }
                }
                // 3. Try it.
                if d.installed, mic == .authorized {
                    HStack(alignment: .top, spacing: 10) {
                        Image(systemName: heard.isEmpty ? "3.circle" : "checkmark.circle.fill").foregroundStyle(heard.isEmpty ? Theme.ion : Theme.good).font(.title3)
                        VStack(alignment: .leading, spacing: 6) {
                            Text("Try it").font(.callout.weight(.medium))
                            HStack(spacing: 8) {
                                Button {
                                    // What is said here stays here; the composer gets
                                    // the microphone back afterwards.
                                    if d.phase == .idle {
                                        let composer = d.sink
                                        d.sink = { text in
                                            heard = text
                                            d.sink = composer
                                        }
                                    }
                                    d.toggle()
                                } label: {
                                    Label(d.phase == .recording ? "Stop" : "Talk", systemImage: d.phase == .recording ? "stop.circle.fill" : "mic.fill")
                                }
                                .disabled(d.phase == .transcribing)
                                if d.phase == .recording { LevelBars(level: d.level) }
                                if d.phase == .transcribing {
                                    ProgressView().controlSize(.small)
                                    Text(d.loading ? "Loading the speech model…" : "Transcribing…").font(.caption).foregroundStyle(.secondary)
                                }
                                if !d.lastTiming.isEmpty, d.phase == .idle { Text(d.lastTiming).font(.caption).foregroundStyle(.tertiary) }
                            }
                            if !heard.isEmpty {
                                Text(verbatim: heard)
                                    .font(.callout)
                                    .textSelection(.enabled)
                                    .padding(8)
                                    .frame(maxWidth: .infinity, alignment: .leading)
                                    .background(Color.primary.opacity(0.05), in: RoundedRectangle(cornerRadius: 7))
                            }
                        }
                    }
                }
            }
        }
        .onAppear { mic = AVCaptureDevice.authorizationStatus(for: .audio) }
    }
}

// MARK: - Downloads

private struct DownloadSettings: View {
    @AppStorage("catalogURL") private var catalogURL = ""

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                TokenCard()
                Card("What is downloaded, and from where") {
                    row("Models", "From Hugging Face, by the daemon. Every file is checked against the checksum its recipe names.")
                    row("Runtimes", "llama.cpp and Splash releases from GitHub, checked by checksum, when a model that needs one is downloaded.")
                    row("The speech model", "From Hugging Face, by this app, only if you turn dictation on.")
                    row("The model catalog", "One file from Groundstop's GitHub releases, read when the Models screen opens, at most once a minute. Nothing is sent with it.")
                    row("Nothing else", "The app sends no usage data and checks for nothing in the background.")
                }
                Card("The model catalog", aside: "the models the Groundstop team has checked") {
                    TextField("Address", text: $catalogURL, prompt: Text(CatalogStore.defaultURL))
                        .textFieldStyle(.roundedBorder)
                        .font(Theme.monoSmall)
                    Text("Leave it empty for Groundstop's own. Another address must start with https://; the app reads it the next time Discover opens.")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .padding(20)
        }
    }

    private func row(_ title: String, _ text: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            Text(title).font(.callout.weight(.medium)).frame(width: 130, alignment: .leading)
            Text(text).font(.callout).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
        }
    }
}

// MARK: - Advanced

private struct AdvancedSettings: View {
    @Environment(AppModel.self) private var model
    @Environment(Prefs.self) private var prefs
    @State private var stateDir = ""
    @State private var cli = ""

    var body: some View {
        Form {
            Section("The daemon") {
                LabeledContent("Status") {
                    HStack(spacing: 6) {
                        Circle().fill(model.online ? Theme.good : Theme.crit).frame(width: 8, height: 8)
                        Text(model.online ? "answering" : "not answering")
                    }
                }
                LabeledContent("Version", value: model.version?.daemon ?? "–")
                LabeledContent("API", value: model.version?.api ?? "–")
                LabeledContent("Driver", value: (model.version?.driver).flatMap { $0.isEmpty ? nil : $0 } ?? "none")
                LabeledContent("Isolation", value: model.version?.isolation ?? "–")
                LabeledContent("Up", value: Fmt.duration(seconds: model.overview?.daemon?.uptime_seconds))
                LabeledContent("Socket") { PathLine(path: Paths.socket) }
            }
            Section {
                TextField("State folder", text: $stateDir, prompt: Text(Paths.tilde(Paths.stateDir)))
                TextField("groundstop command", text: $cli, prompt: Text(Paths.tilde(CLI.locate() ?? CLI.installTarget)))
                HStack {
                    Button("Apply") {
                        prefs.stateDirOverride = stateDir.trimmingCharacters(in: .whitespaces)
                        prefs.cliOverride = cli.trimmingCharacters(in: .whitespaces)
                        model.reconnect()
                    }
                    Button("Use the Defaults") {
                        stateDir = ""
                        cli = ""
                        prefs.stateDirOverride = nil
                        prefs.cliOverride = nil
                        model.reconnect()
                    }
                }
            } header: {
                Text("Another daemon")
            } footer: {
                Text("Leave these empty to use the daemon of your user: the state folder in ~/.local/state/groundstop, or the one GROUNDSTOP_STATE_DIR names. A second daemon with its own state folder is for trying things out.")
            }
            Section("About") {
                LabeledContent("Groundstop for Mac", value: Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "development build")
                LabeledContent("Speech", value: "FluidAudio 0.18.7 · \(Dictation.modelName)")
                LabeledContent("Licence", value: "Apache 2.0")
            }
        }
        .formStyle(.grouped)
        .onAppear {
            stateDir = prefs.stateDirOverride ?? ""
            cli = prefs.cliOverride ?? ""
        }
    }
}
