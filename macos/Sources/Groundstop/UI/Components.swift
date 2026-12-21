import AppKit
import SwiftUI

// MARK: - Colours

/// The accent colours on offer. "Groundstop" is the brand's own; "macOS"
/// follows the colour chosen in System Settings.
enum Accent: String, CaseIterable, Identifiable {
    case indigo, system, blue, green, sun, orange, pink, graphite

    var id: String { rawValue }

    var name: String {
        switch self {
        case .indigo: return "Groundstop"
        case .system: return "macOS"
        case .blue: return "Blue"
        case .green: return "Green"
        case .sun: return "Sun"
        case .orange: return "Orange"
        case .pink: return "Pink"
        case .graphite: return "Graphite"
        }
    }

    var color: Color {
        switch self {
        case .indigo: return Color(light: 0x4753C9, dark: 0x8D98F6)
        case .system: return Color(nsColor: .controlAccentColor)
        case .blue: return Color(light: 0x1D6FE0, dark: 0x5AA2FF)
        case .green: return Color(light: 0x17873A, dark: 0x46C46F)
        case .sun: return Color(light: 0xB48400, dark: 0xFFCC00)
        case .orange: return Color(light: 0xC4521F, dark: 0xF08A5D)
        case .pink: return Color(light: 0xC2378A, dark: 0xF27BBE)
        case .graphite: return Color(light: 0x5B5F66, dark: 0xA6ABB3)
        }
    }
}

/// Light, dark, or as the system is.
enum Appearance {
    static func apply(_ name: String) {
        switch name {
        case "light": NSApp?.appearance = NSAppearance(named: .aqua)
        case "dark": NSApp?.appearance = NSAppearance(named: .darkAqua)
        default: NSApp?.appearance = nil
        }
    }
}

enum Theme {
    /// The accent: the brand's indigo unless the user chose another. Reading it
    /// in a view's body ties that view to the choice, so a change shows at once.
    static var ion: Color { (Accent(rawValue: Prefs.shared.accent) ?? .indigo).color }

    /// The size of a conversation's text.
    static var textSize: CGFloat {
        switch Prefs.shared.textSize {
        case "small": return 12
        case "large": return 15
        default: return 13
        }
    }

    /// Colours for a series of things that are not states: models, in charts.
    static let series: [Color] = [
        Color(light: 0x4753C9, dark: 0x8D98F6), Color(light: 0xC4521F, dark: 0xF08A5D), Color(light: 0x17873A, dark: 0x46C46F),
        Color(light: 0xB48400, dark: 0xFFCC00), Color(light: 0xC2378A, dark: 0xF27BBE), Color(light: 0x1D8A99, dark: 0x5CC8D6),
        Color(light: 0x7A4FC4, dark: 0xB794F6),
    ]
    static let sun = Color(red: 1, green: 0.8, blue: 0)
    static let good = Color(light: 0x17873A, dark: 0x3FBF5A)
    static let warn = Color(light: 0xB7791F, dark: 0xFAB219)
    static let crit = Color(light: 0xB62F2F, dark: 0xEC6B6B)
    static let sealed = Color(light: 0x17873A, dark: 0x46C46F)
    static let gated = Color(light: 0x4753C9, dark: 0x8D98F6)
    static let open = Color(light: 0xC4521F, dark: 0xF08A5D)

    static func net(_ mode: String) -> Color {
        switch mode {
        case "gated": return gated
        case "open": return open
        case "unrestricted": return warn
        default: return sealed
        }
    }

    static let mono = Font.system(.callout, design: .monospaced)
    static let monoSmall = Font.system(.caption, design: .monospaced)
}

extension Color {
    init(hex: UInt32) {
        self.init(
            red: Double((hex >> 16) & 0xFF) / 255, green: Double((hex >> 8) & 0xFF) / 255,
            blue: Double(hex & 0xFF) / 255)
    }

    init(light: UInt32, dark: UInt32) {
        self.init(nsColor: NSColor(name: nil) { appearance in
            let isDark = appearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
            let hex = isDark ? dark : light
            return NSColor(
                red: CGFloat((hex >> 16) & 0xFF) / 255, green: CGFloat((hex >> 8) & 0xFF) / 255,
                blue: CGFloat(hex & 0xFF) / 255, alpha: 1)
        })
    }
}

enum Tone {
    case neutral, accent, good, warn, crit

    var color: Color {
        switch self {
        case .neutral: return .secondary
        case .accent: return Theme.ion
        case .good: return Theme.good
        case .warn: return Theme.warn
        case .crit: return Theme.crit
        }
    }
}

// MARK: - Small pieces

struct Chip: View {
    var text: String
    var tone: Tone = .neutral
    var icon: String?

    init(_ text: String, tone: Tone = .neutral, icon: String? = nil) {
        self.text = text
        self.tone = tone
        self.icon = icon
    }

    var body: some View {
        HStack(spacing: 4) {
            if let icon { Image(systemName: icon).imageScale(.small) }
            Text(text)
        }
        .font(.caption.weight(.medium))
        .foregroundStyle(tone == .neutral ? AnyShapeStyle(.secondary) : AnyShapeStyle(tone.color))
        .padding(.horizontal, 7)
        .padding(.vertical, 2)
        .background((tone == .neutral ? Color.primary : tone.color).opacity(tone == .neutral ? 0.07 : 0.13), in: Capsule())
        .lineLimit(1)
        .fixedSize()
    }
}

/// A sandbox's seal: the ring's shape is its network mode, its motion and
/// colour are its state.
struct SealGlyph: View {
    var mode: String
    var state: String
    var size: CGFloat = 16

    @State private var spin = false
    @State private var pulse = false

    private var busy: Bool { state == "working" || state == "starting" }

    var body: some View {
        let line = max(1.5, size / 9)
        ZStack {
            switch state {
            case "stopped":
                ring.stroke(Color.secondary.opacity(0.45), style: stroke(line))
            case "failed":
                ring.stroke(Theme.crit.opacity(0.5), style: stroke(line))
                Image(systemName: "xmark")
                    .font(.system(size: size * 0.42, weight: .bold))
                    .foregroundStyle(Theme.crit)
            default:
                ring.stroke(Theme.net(mode).opacity(busy ? 0.3 : 1), style: stroke(line))
                if mode == "gated" && !busy {
                    Circle().fill(Theme.net(mode)).frame(width: size * 0.22, height: size * 0.22)
                }
                if busy {
                    Circle()
                        .trim(from: 0, to: 0.3)
                        .stroke(Theme.net(mode), style: StrokeStyle(lineWidth: line, lineCap: .round))
                        .rotationEffect(.degrees(spin ? 360 : 0))
                        .animation(.linear(duration: 1).repeatForever(autoreverses: false), value: spin)
                        .onAppear { spin = true }
                }
                if state == "waiting" {
                    Circle()
                        .fill(Theme.warn)
                        .frame(width: size * 0.4, height: size * 0.4)
                        .opacity(pulse ? 0.35 : 1)
                        .animation(.easeInOut(duration: 0.9).repeatForever(autoreverses: true), value: pulse)
                        .onAppear { pulse = true }
                }
            }
        }
        .frame(width: size, height: size)
        .accessibilityLabel("\(Words.net(mode).label), \(state)")
    }

    private var ring: some Shape {
        Circle().trim(from: 0, to: mode == "gated" && !busy && state != "stopped" && state != "failed" ? 0.86 : 1)
    }

    private func stroke(_ line: CGFloat) -> StrokeStyle {
        if mode == "open" { return StrokeStyle(lineWidth: line, lineCap: .round, dash: [size / 5, size / 6]) }
        return StrokeStyle(lineWidth: line, lineCap: .round)
    }
}

/// How full an agent's context is.
struct ContextRing: View {
    var fraction: Double?
    var size: CGFloat = 14

    var tone: Color {
        guard let f = fraction else { return .secondary }
        if f > 0.85 { return Theme.crit }
        if f > 0.65 { return Theme.warn }
        return Theme.ion
    }

    var body: some View {
        ZStack {
            Circle().stroke(Color.primary.opacity(0.12), lineWidth: max(2, size / 7))
            Circle()
                .trim(from: 0, to: fraction ?? 0)
                .stroke(tone, style: StrokeStyle(lineWidth: max(2, size / 7), lineCap: .round))
                .rotationEffect(.degrees(-90))
        }
        .frame(width: size, height: size)
    }
}

struct MeterBar: View {
    var fraction: Double
    var tone: Tone = .accent
    var height: CGFloat = 6

    var body: some View {
        GeometryReader { geo in
            ZStack(alignment: .leading) {
                Capsule().fill(Color.primary.opacity(0.1))
                Capsule().fill(tone.color).frame(width: max(0, min(1, fraction)) * geo.size.width)
            }
        }
        .frame(height: height)
    }
}

/// A bar cut into named parts, with its legend: what takes what.
struct StackedBar: View {
    struct Part: Identifiable {
        var id: String { name }
        var name: String
        var value: Double
        var color: Color
    }

    var parts: [Part]
    var total: Double
    var height: CGFloat = 14
    /// How a part's size is written: disk sizes by default, memory where it is memory.
    var format: (Double) -> String = { Fmt.bytes($0) }

    var body: some View {
        GeometryReader { geo in
            HStack(spacing: 1.5) {
                ForEach(parts.filter { $0.value > 0 }) { part in
                    Rectangle()
                        .fill(part.color)
                        .frame(width: max(2, geo.size.width * part.value / max(total, 1)))
                        .help("\(part.name): \(format(part.value))")
                }
                Spacer(minLength: 0)
            }
            .frame(width: geo.size.width, alignment: .leading)
            .background(Color.primary.opacity(0.08))
            .clipShape(RoundedRectangle(cornerRadius: height / 3, style: .continuous))
        }
        .frame(height: height)
    }
}

struct LegendDot: View {
    var color: Color
    var body: some View {
        RoundedRectangle(cornerRadius: 2.5).fill(color).frame(width: 10, height: 10)
    }
}

struct Sparkline: View {
    var values: [Double]
    var color: Color = Theme.ion
    var bars = false

    var body: some View {
        Canvas { context, size in
            guard values.count > 1, let top = values.max(), top > 0 else { return }
            let step = size.width / CGFloat(values.count - (bars ? 0 : 1))
            if bars {
                for (i, v) in values.enumerated() where v > 0 {
                    let h = max(1, size.height * CGFloat(v / top))
                    let rect = CGRect(x: CGFloat(i) * step, y: size.height - h, width: max(1, step - 1), height: h)
                    context.fill(Path(roundedRect: rect, cornerRadius: 1), with: .color(color.opacity(0.8)))
                }
            } else {
                var path = Path()
                for (i, v) in values.enumerated() {
                    let point = CGPoint(x: CGFloat(i) * step, y: size.height - (size.height - 2) * CGFloat(v / top) - 1)
                    if i == 0 { path.move(to: point) } else { path.addLine(to: point) }
                }
                context.stroke(path, with: .color(color), lineWidth: 1.5)
            }
        }
    }
}

/// A titled panel: the unit a page is made of.
struct Card<Content: View, Trailing: View>: View {
    var title: String?
    var aside: String?
    @ViewBuilder var trailing: () -> Trailing
    @ViewBuilder var content: () -> Content

    init(_ title: String? = nil, aside: String? = nil,
         @ViewBuilder trailing: @escaping () -> Trailing,
         @ViewBuilder content: @escaping () -> Content) {
        self.title = title
        self.aside = aside
        self.trailing = trailing
        self.content = content
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            if title != nil || aside != nil {
                HStack(alignment: .firstTextBaseline) {
                    if let title { Text(title).font(.headline) }
                    if let aside { Text(aside).font(.caption).foregroundStyle(.secondary) }
                    Spacer()
                    trailing()
                }
            }
            content()
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(.background.secondary, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).strokeBorder(Color.primary.opacity(0.06)))
    }
}

extension Card where Trailing == EmptyView {
    init(_ title: String? = nil, aside: String? = nil, @ViewBuilder content: @escaping () -> Content) {
        self.init(title, aside: aside, trailing: { EmptyView() }, content: content)
    }
}

struct KV: View {
    var key: String
    var value: String
    var mono = false

    init(_ key: String, _ value: String, mono: Bool = false) {
        self.key = key
        self.value = value
        self.mono = mono
    }

    var body: some View {
        HStack(alignment: .firstTextBaseline) {
            Text(key).foregroundStyle(.secondary)
            Spacer(minLength: 12)
            Text(value)
                .font(mono ? Theme.monoSmall : .callout)
                .multilineTextAlignment(.trailing)
                .textSelection(.enabled)
        }
        .font(.callout)
    }
}

struct CopyButton: View {
    var text: String
    var help = "Copy"
    @State private var copied = false

    var body: some View {
        Button {
            Clipboard.copy(text)
            copied = true
            Task {
                try? await Task.sleep(for: .seconds(1.2))
                copied = false
            }
        } label: {
            Image(systemName: copied ? "checkmark" : "doc.on.doc")
                .imageScale(.small)
                .foregroundStyle(copied ? AnyShapeStyle(Theme.good) : AnyShapeStyle(.secondary))
        }
        .buttonStyle(.plain)
        .help(help)
    }
}

enum Clipboard {
    static func copy(_ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
    }
}

enum Finder {
    static func reveal(_ path: String) {
        let url = URL(fileURLWithPath: path)
        if FileManager.default.fileExists(atPath: path) {
            NSWorkspace.shared.activateFileViewerSelecting([url])
        } else {
            NSWorkspace.shared.open(url.deletingLastPathComponent())
        }
    }
}

/// A folder or file on this computer: its path, with ways to copy it and to
/// show it in the Finder.
struct PathLine: View {
    var path: String
    var body: some View {
        HStack(spacing: 6) {
            Text(Paths.tilde(path))
                .font(Theme.monoSmall)
                .foregroundStyle(.secondary)
                .lineLimit(1)
                .truncationMode(.middle)
                .textSelection(.enabled)
                .help(path)
            CopyButton(text: path, help: "Copy the path")
            Button {
                Finder.reveal(path)
            } label: {
                Image(systemName: "arrow.up.right.square").imageScale(.small).foregroundStyle(.secondary)
            }
            .buttonStyle(.plain)
            .help("Show in the Finder")
        }
    }
}

/// A command the user can run in a terminal, with a button to copy it.
struct CommandLine_: View {
    var command: String
    init(_ command: String) { self.command = command }

    var body: some View {
        HStack(spacing: 8) {
            Text(command).font(Theme.monoSmall).textSelection(.enabled).lineLimit(2)
            Spacer(minLength: 4)
            CopyButton(text: command, help: "Copy the command")
        }
        .padding(.horizontal, 9)
        .padding(.vertical, 6)
        .background(Color.primary.opacity(0.06), in: RoundedRectangle(cornerRadius: 7, style: .continuous))
    }
}

struct Banner: View {
    var text: String
    var tone: Tone = .warn
    var icon: String?
    /// For a banner outside a scroll view: at most three lines. Text that takes
    /// whatever height it needs would, at the narrowest width the window may
    /// have, ask for more height than the window has, and push the rest out.
    var compact = false

    init(_ text: String, tone: Tone = .warn, icon: String? = nil, compact: Bool = false) {
        self.text = text
        self.tone = tone
        self.icon = icon
        self.compact = compact
    }

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Image(systemName: icon ?? (tone == .crit ? "exclamationmark.octagon.fill" : tone == .good ? "checkmark.circle.fill" : "exclamationmark.triangle.fill"))
                .foregroundStyle(tone.color)
            if compact {
                Text(text).font(.callout).textSelection(.enabled).lineLimit(3).help(text)
            } else {
                Text(text).font(.callout).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 0)
        }
        .padding(10)
        .background(tone.color.opacity(0.1), in: RoundedRectangle(cornerRadius: 9, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 9, style: .continuous).strokeBorder(tone.color.opacity(0.3)))
    }
}

/// Text that the guest wrote: shown as it is, never as markup, in the
/// monospaced face that marks it as another's words.
struct GuestText: View {
    var text: String
    var lineLimit: Int?

    init(_ text: String, lineLimit: Int? = nil) {
        self.text = text
        self.lineLimit = lineLimit
    }

    var body: some View {
        Text(verbatim: text)
            .font(Theme.monoSmall)
            .foregroundStyle(.secondary)
            .lineLimit(lineLimit)
            .textSelection(.enabled)
    }
}

struct SectionTitle: View {
    var text: String
    var aside: String?
    init(_ text: String, aside: String? = nil) {
        self.text = text
        self.aside = aside
    }

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Text(text.uppercased()).font(.caption.weight(.semibold)).foregroundStyle(.secondary).kerning(0.4)
            if let aside { Text(aside).font(.caption).foregroundStyle(.tertiary) }
            Spacer()
        }
    }
}

/// A page: a title, a line under it, and its cards, scrolling.
struct Page<Content: View, Actions: View>: View {
    var title: String
    var lede: String?
    @ViewBuilder var actions: () -> Actions
    @ViewBuilder var content: () -> Content

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                HStack(alignment: .firstTextBaseline) {
                    VStack(alignment: .leading, spacing: 4) {
                        Text(title).font(.largeTitle.weight(.semibold))
                        if let lede {
                            Text(lede).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                        }
                    }
                    Spacer()
                    actions()
                }
                content()
            }
            .padding(24)
            .frame(maxWidth: 1100, alignment: .leading)
            .frame(maxWidth: .infinity)
        }
        .background(.background)
    }
}

extension Page where Actions == EmptyView {
    init(title: String, lede: String? = nil, @ViewBuilder content: @escaping () -> Content) {
        self.init(title: title, lede: lede, actions: { EmptyView() }, content: content)
    }
}

/// The app's mark: the sun over the ground line.
struct BrandMark: View {
    var size: CGFloat = 28

    var body: some View {
        ZStack {
            RoundedRectangle(cornerRadius: size * 0.234, style: .continuous).fill(Color(hex: 0x100F0E))
            Circle().fill(Theme.sun).frame(width: size * 0.4375, height: size * 0.4375).offset(y: -size * 0.086)
            Rectangle().fill(Color(hex: 0xECE8DF)).frame(width: size * 0.72, height: size * 0.1).offset(y: size * 0.23)
        }
        .frame(width: size, height: size)
    }
}

extension View {
    /// Runs an action every `seconds` while the view is on screen.
    func every(_ seconds: Double, perform action: @escaping @MainActor () async -> Void) -> some View {
        task {
            while !Task.isCancelled {
                await action()
                try? await Task.sleep(for: .seconds(seconds))
            }
        }
    }
}
