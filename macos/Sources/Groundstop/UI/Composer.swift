import AppKit
import SwiftUI
import UniformTypeIdentifiers

/// Pictures that go with a message: PNG, JPEG, GIF or WebP, up to 8 of 5 MiB
/// each, which is what the daemon takes.
enum ImageIntake {
    static let maxCount = 8
    static let maxBytes = 5 * 1024 * 1024

    static func mime(for data: Data) -> String? {
        let b = [UInt8](data.prefix(12))
        if b.starts(with: [0x89, 0x50, 0x4E, 0x47]) { return "image/png" }
        if b.starts(with: [0xFF, 0xD8, 0xFF]) { return "image/jpeg" }
        if b.starts(with: [0x47, 0x49, 0x46, 0x38]) { return "image/gif" }
        if b.count >= 12, b[0...3] == [0x52, 0x49, 0x46, 0x46], b[8...11] == [0x57, 0x45, 0x42, 0x50] { return "image/webp" }
        return nil
    }

    /// Adds what it can to the list and returns what it has to say about the rest.
    @MainActor
    static func add(_ data: Data, name: String, to list: inout [DaemonClient.Attachment]) -> String? {
        var data = data
        var type = mime(for: data)
        if type == nil, let rep = NSBitmapImageRep(data: data), let png = rep.representation(using: .png, properties: [:]) {
            // A screenshot on the clipboard is a TIFF; send it as a PNG.
            data = png
            type = "image/png"
        }
        guard let type else { return "\(name) is not a PNG, JPEG, GIF or WebP image." }
        guard data.count <= maxBytes else { return "\(name) is larger than 5 MiB." }
        guard list.count < maxCount else { return "At most 8 images go with one message." }
        list.append(.init(mime: type, data: data, name: name))
        return nil
    }

    @MainActor
    static func add(urls: [URL], to list: inout [DaemonClient.Attachment]) -> [String] {
        var problems: [String] = []
        for url in urls {
            guard let data = try? Data(contentsOf: url) else { continue }
            if let p = add(data, name: url.lastPathComponent, to: &list) { problems.append(p) }
        }
        return problems
    }

    /// An image on the clipboard, if that is what it holds: a copied file or a
    /// screenshot. Text on the clipboard is left to the text field.
    static func fromPasteboard() -> [(Data, String)] {
        let pb = NSPasteboard.general
        if let urls = pb.readObjects(forClasses: [NSURL.self], options: [.urlReadingFileURLsOnly: true]) as? [URL], !urls.isEmpty {
            let images = urls.filter { UTType(filenameExtension: $0.pathExtension)?.conforms(to: .image) ?? false }
            return images.compactMap { url in (try? Data(contentsOf: url)).map { ($0, url.lastPathComponent) } }
        }
        if pb.string(forType: .string) != nil { return [] }
        for type in [NSPasteboard.PasteboardType.png, .tiff] {
            if let data = pb.data(forType: type) { return [(data, "pasted image")] }
        }
        return []
    }

    @MainActor
    static func choose() -> [URL] {
        let panel = NSOpenPanel()
        panel.allowsMultipleSelection = true
        panel.canChooseDirectories = false
        panel.allowedContentTypes = [.png, .jpeg, .gif, .webP]
        panel.message = "PNG, JPEG, GIF or WebP, up to 8 of 5 MiB each"
        return panel.runModal() == .OK ? panel.urls : []
    }
}

struct AttachmentTray: View {
    @Binding var attachments: [DaemonClient.Attachment]
    var note: String

    var body: some View {
        if !attachments.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 8) {
                        ForEach(attachments) { a in
                            ZStack(alignment: .topTrailing) {
                                if let image = NSImage(data: a.data) {
                                    Image(nsImage: image)
                                        .resizable()
                                        .aspectRatio(contentMode: .fill)
                                        .frame(width: 64, height: 64)
                                        .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
                                }
                                Button {
                                    attachments.removeAll { $0.id == a.id }
                                } label: {
                                    Image(systemName: "xmark.circle.fill").symbolRenderingMode(.palette).foregroundStyle(.white, .black.opacity(0.6))
                                }
                                .buttonStyle(.plain)
                                .padding(3)
                            }
                            .help(a.name)
                        }
                    }
                }
                let bytes = attachments.reduce(0) { $0 + $1.data.count }
                Text("\(Fmt.plural(attachments.count, "image")) · \(Fmt.bytes(bytes)) · \(note)").font(.caption).foregroundStyle(.secondary)
            }
        }
    }
}

/// The text field of a composer: Return sends, Shift-Return makes a new line,
/// an image pasted or dropped is attached, and dictated words land at the caret.
struct ComposerField: View {
    @Environment(AppModel.self) private var model
    @Binding var text: String
    @Binding var attachments: [DaemonClient.Attachment]
    var placeholder: String
    var canAttach = true
    var onSubmit: () -> Void
    var onEscape: () -> Bool = { false }

    @State private var selection: TextSelection?
    @State private var monitor: Any?
    @State private var dropping = false
    @FocusState private var focused: Bool

    var body: some View {
        TextField(placeholder, text: $text, selection: $selection, axis: .vertical)
            .textFieldStyle(.plain)
            .font(.body)
            .lineLimit(1...14)
            .focused($focused)
            .onKeyPress(.return, phases: .down) { press in
                // Return sends, or Command-Return does, as the user chose; the
                // other way makes a new line.
                let sends = Prefs.shared.sendKey == "cmdReturn"
                    ? press.modifiers.contains(.command)
                    : !(press.modifiers.contains(.shift) || press.modifiers.contains(.option))
                if sends { onSubmit() } else { insert("\n") }
                return .handled
            }
            .onKeyPress(.escape, phases: .down) { _ in onEscape() ? .handled : .ignored }
            .onSubmit { if Prefs.shared.sendKey != "cmdReturn" { onSubmit() } }
            .onDrop(of: [.fileURL, .image], isTargeted: $dropping) { providers in
                guard canAttach else { return false }
                take(providers)
                return true
            }
            .overlay {
                if dropping && canAttach {
                    RoundedRectangle(cornerRadius: 8, style: .continuous)
                        .strokeBorder(Theme.ion, style: StrokeStyle(lineWidth: 2, dash: [6, 4]))
                        .background(Theme.ion.opacity(0.08), in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                        .overlay(Text("Drop images to attach them").font(.callout).foregroundStyle(Theme.ion))
                }
            }
            .onAppear {
                focused = true
                model.dictation.sink = { said in insert(said, spaced: true) }
                installMonitor()
            }
            .onDisappear {
                if let monitor { NSEvent.removeMonitor(monitor) }
                monitor = nil
            }
    }

    /// Puts text where the caret is, replacing what is selected.
    private func insert(_ new: String, spaced: Bool = false) {
        var piece = new
        var range = text.endIndex..<text.endIndex
        if let s = selection, case .selection(let r) = s.indices, r.lowerBound >= text.startIndex, r.upperBound <= text.endIndex {
            range = r
        }
        if spaced {
            // Dictated words join what is there with a space on either side as needed.
            if range.lowerBound > text.startIndex, !text[text.index(before: range.lowerBound)].isWhitespace { piece = " " + piece }
            if range.upperBound < text.endIndex, !text[range.upperBound].isWhitespace { piece += " " }
        }
        let offset = text.distance(from: text.startIndex, to: range.lowerBound)
        text.replaceSubrange(range, with: piece)
        let caret = text.index(text.startIndex, offsetBy: offset + piece.count)
        selection = TextSelection(insertionPoint: caret)
    }

    private func take(_ providers: [NSItemProvider]) {
        for p in providers {
            if p.hasItemConformingToTypeIdentifier(UTType.fileURL.identifier) {
                _ = p.loadObject(ofClass: URL.self) { url, _ in
                    guard let url else { return }
                    Task { @MainActor in
                        for problem in ImageIntake.add(urls: [url], to: &attachments) { model.toast(problem, error: true) }
                    }
                }
            } else {
                _ = p.loadDataRepresentation(for: .image) { data, _ in
                    guard let data else { return }
                    Task { @MainActor in
                        if let problem = ImageIntake.add(data, name: "dropped image", to: &attachments) { model.toast(problem, error: true) }
                    }
                }
            }
        }
    }

    /// Two things a text field does not do by itself: paste an image, and hold
    /// Right Option to talk.
    private func installMonitor() {
        guard monitor == nil else { return }
        monitor = NSEvent.addLocalMonitorForEvents(matching: [.keyDown, .flagsChanged]) { event in
            // Only for the composer of the main window, and only while it has the caret.
            guard let window = event.window, window == NSApp.mainWindow, window.attachedSheet == nil,
                  window.firstResponder is NSText else { return event }
            if event.type == .keyDown {
                if event.modifierFlags.intersection(.deviceIndependentFlagsMask) == .command,
                   event.charactersIgnoringModifiers == "v", canAttach {
                    let images = ImageIntake.fromPasteboard()
                    if !images.isEmpty {
                        for (data, name) in images {
                            if let problem = ImageIntake.add(data, name: name, to: &attachments) { model.toast(problem, error: true) }
                        }
                        return nil
                    }
                }
                return event
            }
            // Right Option is key code 61.
            if event.keyCode == 61, Prefs.shared.dictationHoldKey, model.dictation.available {
                let down = event.modifierFlags.contains(.option)
                if down, model.dictation.phase == .idle {
                    Task { await model.dictation.begin() }
                } else if !down, model.dictation.phase == .recording {
                    Task { await model.dictation.end() }
                }
            }
            return event
        }
    }
}

/// The microphone of a composer: press to talk, press again to stop; or hold
/// Right Option. It is always there: on a Mac where dictation is not set up
/// yet, it says what dictation is and sets it up.
struct DictationButton: View {
    @Environment(AppModel.self) private var model
    @Environment(Prefs.self) private var prefs
    @State private var setup = false
    @State private var hovering = false

    var body: some View {
        let d = model.dictation
        let ready = prefs.dictationEnabled && d.installed
        HStack(spacing: 6) {
            switch d.phase {
            case .recording:
                LevelBars(level: d.level)
                TimelineView(.periodic(from: .now, by: 0.5)) { _ in
                    Text(Fmt.elapsed(Date().timeIntervalSince(d.recordingSince ?? Date())))
                        .font(.caption)
                        .monospacedDigit()
                        .foregroundStyle(Theme.crit)
                }
            case .transcribing:
                ProgressView().controlSize(.small)
                Text(d.loading ? "Loading the speech model…" : "Transcribing…").font(.caption).foregroundStyle(.secondary)
            case .idle:
                EmptyView()
            }
            Button {
                if ready { d.toggle() } else { setup = true }
            } label: {
                Image(systemName: d.phase == .recording ? "stop.circle.fill" : "mic")
                    .font(.system(size: 16))
                    .foregroundStyle(d.phase == .recording ? AnyShapeStyle(Theme.crit) : ready ? AnyShapeStyle(.primary.opacity(0.8)) : AnyShapeStyle(.secondary))
                    .frame(width: 32, height: 30)
                    .background(hovering || setup ? Color.primary.opacity(0.1) : .clear, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .onHover { hovering = $0 }
            .disabled(d.phase == .transcribing)
            .help(help(d, ready))
            .popover(isPresented: $setup, arrowEdge: .top) {
                DictationPopover(done: { setup = false })
                    .environment(model)
                    .environment(prefs)
            }
        }
        .onChange(of: d.error) { _, new in
            if let new, !setup {
                model.toast(new, error: true)
                d.error = nil
            }
        }
    }

    private func help(_ d: Dictation, _ ready: Bool) -> String {
        if !ready { return "Dictate instead of typing: set it up" }
        if d.phase == .recording { return "Stop and transcribe" }
        return "Dictate" + (Prefs.shared.dictationHoldKey ? " (or hold Right Option). " : ". ") + "On this Mac only."
            + (d.lastTiming.isEmpty ? "" : " Last: \(d.lastTiming).")
    }
}

/// Setting dictation up from the composer: what it is, in a few lines, and one
/// button.
private struct DictationPopover: View {
    @Environment(AppModel.self) private var model
    @Environment(Prefs.self) private var prefs
    var done: () -> Void

    var body: some View {
        let d = model.dictation
        VStack(alignment: .leading, spacing: 10) {
            Label("Talk instead of typing", systemImage: "mic.fill").font(.headline)
            Text("Hold Right Option, say what the agent should do, and let go: the words land here for you to read before you send them.")
                .font(.callout)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            VStack(alignment: .leading, spacing: 5) {
                point("lock.shield", "On this Mac only. The audio is never stored and never leaves it.")
                point("cpu", "It runs on the Neural Engine, so it does not slow the agent's model.")
                point("internaldrive", d.installed ? "The speech model is already downloaded." : "A speech model of about 0.6 GB is downloaded, once.")
            }
            if d.downloading {
                ProgressView(value: d.downloadFraction)
                Text(d.downloadNote).font(.caption).foregroundStyle(.secondary)
            }
            if let e = d.error { Text(e).font(.caption).foregroundStyle(Theme.crit).fixedSize(horizontal: false, vertical: true) }
            HStack {
                Spacer()
                Button("Not Now") { done() }
                Button(d.installed ? "Turn On Dictation" : d.downloading ? "Downloading…" : "Download and Turn On") {
                    Task {
                        d.error = nil
                        prefs.dictationEnabled = true
                        if !d.installed { await d.install() }
                        if d.installed { done() }
                    }
                }
                .buttonStyle(.borderedProminent)
                .disabled(d.downloading)
            }
        }
        .padding(16)
        .frame(width: 360)
    }

    private func point(_ icon: String, _ text: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Image(systemName: icon).foregroundStyle(Theme.ion).frame(width: 18)
            Text(text).font(.caption).fixedSize(horizontal: false, vertical: true)
        }
    }
}

struct LevelBars: View {
    var level: Float

    var body: some View {
        HStack(spacing: 2) {
            ForEach(0..<5, id: \.self) { i in
                let threshold = Float(i) / 5
                Capsule()
                    .fill(Theme.crit.opacity(level > threshold ? 1 : 0.25))
                    .frame(width: 3, height: 6 + CGFloat(i) * 2.5)
            }
        }
        .animation(.linear(duration: 0.08), value: level)
    }
}

/// A button of a composer's bar: an icon that opens a small menu, where each
/// choice has a name and a line about what it means.
struct IconMenu<Label: View, Content: View>: View {
    var help: String
    var width: CGFloat = 330
    @ViewBuilder var label: () -> Label
    @ViewBuilder var content: () -> Content

    @State private var open = false
    @State private var hovering = false

    var body: some View {
        Button {
            open.toggle()
        } label: {
            label()
                .frame(minWidth: 26, minHeight: 30)
                .padding(.horizontal, 5)
                .background(hovering || open ? Color.primary.opacity(0.1) : .clear, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hovering = $0 }
        .help(help)
        .popover(isPresented: $open, arrowEdge: .top) {
            VStack(alignment: .leading, spacing: 2) { content() }
                .padding(8)
                .frame(width: width)
        }
    }
}

struct MenuHeading: View {
    var text: String
    init(_ text: String) { self.text = text }

    var body: some View {
        Text(text.uppercased())
            .font(.caption2.weight(.semibold))
            .foregroundStyle(.tertiary)
            .kerning(0.4)
            .padding(.horizontal, 8)
            .padding(.top, 6)
            .padding(.bottom, 3)
    }
}

/// One choice of an IconMenu.
struct MenuRow: View {
    var icon: String
    var tint: Color = .secondary
    var title: String
    var about: String = ""
    var selected = false
    var disabled = false
    var action: () -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var hovering = false

    var body: some View {
        Button {
            dismiss()
            // After the menu has closed: a choice may open a panel or a question.
            DispatchQueue.main.async { action() }
        } label: {
            HStack(alignment: .top, spacing: 10) {
                Image(systemName: icon).font(.system(size: 15)).foregroundStyle(tint).frame(width: 22, height: 20)
                VStack(alignment: .leading, spacing: 1) {
                    Text(title).font(.callout.weight(.medium))
                    if !about.isEmpty {
                        Text(about).font(.caption).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                    }
                }
                Spacer(minLength: 6)
                if selected { Image(systemName: "checkmark").font(.caption.weight(.bold)).foregroundStyle(Theme.ion).padding(.top, 3) }
            }
            .padding(.horizontal, 8)
            .padding(.vertical, 6)
            .background(hovering && !disabled ? Color.primary.opacity(0.08) : .clear, in: RoundedRectangle(cornerRadius: 7, style: .continuous))
            .contentShape(Rectangle())
            .opacity(disabled ? 0.45 : 1)
        }
        .buttonStyle(.plain)
        .disabled(disabled)
        .onHover { hovering = $0 }
    }
}

/// The icon of a composer's bar, a little larger than a toolbar's.
struct BarIcon: View {
    var name: String
    var tint: Color?

    init(_ name: String, tint: Color? = nil) {
        self.name = name
        self.tint = tint
    }

    var body: some View {
        Image(systemName: name)
            .font(.system(size: 16))
            .foregroundStyle(tint.map { AnyShapeStyle($0) } ?? AnyShapeStyle(.primary.opacity(0.75)))
    }
}

/// How hard the model thinks, as a glance: a spark and four bars.
struct ThinkingGlyph: View {
    /// A thinking level, or empty for the default.
    var level: String

    private var bars: Int {
        switch level {
        case "off": return 0
        case "low": return 1
        case "high": return 3
        case "xhigh": return 4
        default: return 2
        }
    }

    var body: some View {
        HStack(alignment: .center, spacing: 4) {
            BarIcon(level == "off" ? "sparkle" : "sparkles", tint: level.isEmpty ? nil : Theme.ion)
            HStack(alignment: .bottom, spacing: 1.5) {
                ForEach(0..<4, id: \.self) { i in
                    RoundedRectangle(cornerRadius: 0.8)
                        .fill(i < bars ? (level.isEmpty ? AnyShapeStyle(.primary.opacity(0.6)) : AnyShapeStyle(Theme.ion)) : AnyShapeStyle(.primary.opacity(0.18)))
                        .frame(width: 2.5, height: 4 + CGFloat(i) * 2.5)
                }
            }
        }
    }
}

/// The menus every composer shares.
struct ThinkingMenu: View {
    /// The level in use; empty where the default is a choice of its own.
    var level: String
    var offersDefault = false
    /// The level's name beside the glyph, where there is room for it.
    var showsLabel = false
    var pick: (String) -> Void

    var body: some View {
        IconMenu(help: "Thinking: " + (level.isEmpty ? "the default" : Words.thinking(level).label) + ". How hard the model thinks before it acts.") {
            HStack(spacing: 6) {
                ThinkingGlyph(level: level)
                if showsLabel {
                    Text(level.isEmpty ? "Default" : Words.thinking(level).label)
                        .font(.callout.weight(.medium))
                        .lineLimit(1)
                }
            }
            .fixedSize()
        } content: {
            MenuHeading(offersDefault ? "Thinking at the start" : "Thinking")
            if offersDefault {
                MenuRow(icon: "sparkles", title: "The default", about: "Medium, unless its sandbox file says.", selected: level.isEmpty) { pick("") }
            }
            ForEach(Words.thinkingLevels, id: \.self) { l in
                MenuRow(icon: l == "off" ? "sparkle" : "sparkles", tint: Theme.ion, title: Words.thinking(l).label, about: Words.thinking(l).about, selected: level == l) { pick(l) }
            }
        }
    }
}

struct ApprovalsMenu: View {
    var mode: String
    var pick: (String) -> Void

    var body: some View {
        IconMenu(help: (mode == "ask" ? "Ask first. " : "Auto-approve. ") + Words.approvals(mode).about) {
            BarIcon(mode == "ask" ? "hand.raised.fill" : "checkmark.shield", tint: mode == "ask" ? Theme.warn : nil)
        } content: {
            MenuHeading("What the agent asks")
            MenuRow(icon: "checkmark.shield", title: "Auto", about: Words.approvals("auto").about, selected: mode != "ask") { pick("auto") }
            MenuRow(icon: "hand.raised.fill", tint: Theme.warn, title: "Ask first", about: Words.approvals("ask").about, selected: mode == "ask") { pick("ask") }
        }
    }
}
