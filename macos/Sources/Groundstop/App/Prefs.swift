import Foundation
import Observation

/// The app's own preferences and drafts, kept in its defaults. Nothing here is
/// the daemon's: what every interface must agree on lives in config.toml.
@Observable
final class Prefs {
    static let shared = Prefs()

    @ObservationIgnored private let d = UserDefaults.standard

    private func string(_ key: String) -> String? { d.string(forKey: key) }

    var stateDirOverride: String? { didSet { d.set(stateDirOverride, forKey: "stateDir") } }
    var cliOverride: String? { didSet { d.set(cliOverride, forKey: "cliPath") } }

    /// Whether the first-run guide was finished or set aside.
    var welcomed: Bool { didSet { d.set(welcomed, forKey: "welcomed") } }

    var notify: Bool { didSet { d.set(notify, forKey: "notify") } }
    var showMenuBar: Bool { didSet { d.set(showMenuBar, forKey: "menuBar") } }

    /// What a new sandbox starts with: the last choice made. The seal is
    /// deliberately not remembered: every sandbox starts sealed unless told.
    var thinking: String { didSet { d.set(thinking, forKey: "thinking") } }
    var approvals: String { didSet { d.set(approvals, forKey: "approvals") } }
    /// The model the last new sandbox was started with; empty for automatic.
    var newModel: String { didSet { d.set(newModel, forKey: "newModel") } }

    var recentFolders: [String] { didSet { d.set(recentFolders, forKey: "folders") } }

    var inspectorOpen: Bool { didSet { d.set(inspectorOpen, forKey: "inspector") } }
    var inspectorTab: String { didSet { d.set(inspectorTab, forKey: "inspectorTab") } }
    /// The sidebar's headings that are closed (SandboxDays): Older, until opened.
    var closedDays: [String] { didSet { d.set(closedDays, forKey: "closedDays") } }
    var thinkingExpanded: Bool { didSet { d.set(thinkingExpanded, forKey: "thinkOpen") } }

    // Dictation
    var dictationEnabled: Bool { didSet { d.set(dictationEnabled, forKey: "dictation") } }
    /// "auto", or one of the model's language codes.
    var dictationLanguage: String { didSet { d.set(dictationLanguage, forKey: "dictationLanguage") } }
    /// "clean" drops fillers and repeats; "verbatim" keeps every word.
    var dictationMode: String { didSet { d.set(dictationMode, forKey: "dictationMode") } }
    var dictationIdleMinutes: Int { didSet { d.set(dictationIdleMinutes, forKey: "dictationIdle") } }
    var dictationHoldKey: Bool { didSet { d.set(dictationHoldKey, forKey: "dictationHold") } }

    // Appearance
    /// "system", "light" or "dark".
    var appearance: String { didSet { d.set(appearance, forKey: "appearance"); Appearance.apply(appearance) } }
    /// The accent colour's name (Accent).
    var accent: String { didSet { d.set(accent, forKey: "accent") } }
    /// "small", "medium" or "large": the size of a conversation's text.
    var textSize: String { didSet { d.set(textSize, forKey: "textSize") } }

    // Habits
    /// "return" sends with Return; "cmdReturn" sends with Command-Return and
    /// leaves Return for a new line.
    var sendKey: String { didSet { d.set(sendKey, forKey: "sendKey") } }
    /// Keep the Mac from sleeping while an agent works.
    var keepAwake: Bool { didSet { d.set(keepAwake, forKey: "keepAwake") } }
    var notifyFinish: Bool { didSet { d.set(notifyFinish, forKey: "notifyFinish") } }
    var notifyAsk: Bool { didSet { d.set(notifyAsk, forKey: "notifyAsk") } }
    var notifyFail: Bool { didSet { d.set(notifyFail, forKey: "notifyFail") } }
    var notifySound: Bool { didSet { d.set(notifySound, forKey: "notifySound") } }

    /// Whether downloads carry the user's Hugging Face token. Off until the user
    /// saves a token here or says the one Hugging Face's tools keep may be used.
    var useHFToken: Bool { didSet { d.set(useHFToken, forKey: "useHFToken") } }

    private init() {
        d.register(defaults: [
            "notify": true, "menuBar": true, "thinking": "", "approvals": "auto", "inspector": true,
            "inspectorTab": "seal", "dictationLanguage": "en", "dictationMode": "clean", "dictationIdle": 10,
            "dictationHold": true, "appearance": "system", "accent": "indigo", "textSize": "medium",
            "sendKey": "return", "keepAwake": true, "notifyFinish": true, "notifyAsk": true, "notifyFail": true,
            "notifySound": true, "closedDays": [SandboxDays.older.rawValue],
        ])
        stateDirOverride = d.string(forKey: "stateDir")
        cliOverride = d.string(forKey: "cliPath")
        welcomed = d.bool(forKey: "welcomed")
        notify = d.bool(forKey: "notify")
        showMenuBar = d.bool(forKey: "menuBar")
        thinking = d.string(forKey: "thinking") ?? ""
        newModel = d.string(forKey: "newModel") ?? ""
        approvals = d.string(forKey: "approvals") ?? "auto"
        recentFolders = d.stringArray(forKey: "folders") ?? []
        inspectorOpen = d.bool(forKey: "inspector")
        inspectorTab = d.string(forKey: "inspectorTab") ?? "seal"
        closedDays = d.stringArray(forKey: "closedDays") ?? []
        thinkingExpanded = d.bool(forKey: "thinkOpen")
        dictationEnabled = d.bool(forKey: "dictation")
        dictationLanguage = d.string(forKey: "dictationLanguage") ?? "en"
        dictationMode = d.string(forKey: "dictationMode") ?? "clean"
        dictationIdleMinutes = d.integer(forKey: "dictationIdle")
        dictationHoldKey = d.bool(forKey: "dictationHold")
        useHFToken = d.bool(forKey: "useHFToken")
        appearance = d.string(forKey: "appearance") ?? "system"
        accent = d.string(forKey: "accent") ?? "indigo"
        textSize = d.string(forKey: "textSize") ?? "medium"
        sendKey = d.string(forKey: "sendKey") ?? "return"
        keepAwake = d.bool(forKey: "keepAwake")
        notifyFinish = d.bool(forKey: "notifyFinish")
        notifyAsk = d.bool(forKey: "notifyAsk")
        notifyFail = d.bool(forKey: "notifyFail")
        notifySound = d.bool(forKey: "notifySound")
    }

    func toggleDays(_ days: SandboxDays) {
        if closedDays.contains(days.rawValue) {
            closedDays.removeAll { $0 == days.rawValue }
        } else {
            closedDays.append(days.rawValue)
        }
    }

    func rememberFolder(_ path: String) {
        var list = recentFolders.filter { $0 != path }
        list.insert(path, at: 0)
        recentFolders = Array(list.prefix(8))
    }

    // Drafts: what was typed and not yet sent, per sandbox.
    func draft(_ key: String) -> String { d.string(forKey: "draft-" + key) ?? "" }

    func setDraft(_ key: String, _ text: String) {
        if text.isEmpty {
            d.removeObject(forKey: "draft-" + key)
        } else {
            d.set(String(text.prefix(20000)), forKey: "draft-" + key)
        }
    }
}
