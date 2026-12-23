import SwiftUI

/// Removing the sandboxes that are no longer used, several at once. Only ended
/// ones are listed. Those whose changes were never applied are not chosen until
/// the user chooses them: removing them loses that work.
struct CleanupView: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss

    @State private var days = 7
    @State private var chosen: Set<String> = []
    @State private var asking = false
    /// How many are done, while they are removed.
    @State private var done: Int?
    @State private var total = 0

    private static let periods = [(0, "Any time"), (1, "Before today"), (7, "Over a week ago"), (30, "Over a month ago")]

    /// The ended sandboxes last used before the period, the longest unused first.
    static func unused(_ list: [Sandbox], days: Int, now: Date = Date(), calendar: Calendar = .current) -> [Sandbox] {
        list.filter { !$0.isRunning && (days == 0 || SandboxDays.age($0, now: now, calendar: calendar) >= (days == 1 ? 1 : days + 1)) }
            .sorted { ($0.used ?? "") < ($1.used ?? "") }
    }

    private var rows: [Sandbox] { Self.unused(model.sandboxes, days: days) }
    private var picked: [Sandbox] { rows.filter { chosen.contains($0.id) } }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: 10) {
                Text("Clean up sandboxes").font(.title2.weight(.semibold))
                Text("Removing a sandbox deletes its disk, its conversation and any changes you did not apply. Your project folders are not touched.")
                    .font(.callout).foregroundStyle(.secondary).lineLimit(3)
                HStack {
                    Picker("Last used", selection: $days) {
                        ForEach(Self.periods, id: \.0) { Text($0.1).tag($0.0) }
                    }
                    .pickerStyle(.menu)
                    .fixedSize()
                    Spacer()
                    Button("Choose All") { chosen = Set(rows.map(\.id)) }.disabled(picked.count == rows.count)
                    Button("Choose None") { chosen = [] }.disabled(picked.isEmpty)
                }
                .controlSize(.small)
            }
            .padding(20)
            .disabled(done != nil)
            Divider()
            if rows.isEmpty {
                ContentUnavailableView {
                    Label("Nothing to clean up", systemImage: "checkmark.circle")
                } description: {
                    Text(days == 0 ? "No sandbox has ended." : "Every ended sandbox was used more recently than this.")
                }
                .frame(maxHeight: .infinity)
            } else {
                ScrollView {
                    LazyVStack(spacing: 0) {
                        ForEach(rows) { sb in
                            row(sb)
                            Divider().padding(.leading, 46)
                        }
                    }
                }
                .disabled(done != nil)
            }
            Divider()
            HStack(spacing: 10) {
                if let done {
                    ProgressView(value: Double(done), total: Double(max(total, 1))).frame(width: 140)
                    Text("Removing \(min(done + 1, total)) of \(total)…").font(.callout).foregroundStyle(.secondary).monospacedDigit()
                } else {
                    Text(summary).font(.callout).foregroundStyle(.secondary).monospacedDigit()
                        .help("What their folders take. A sandbox's disk shares space with the base disk, so the space freed can be less.")
                    if model.measuringDisk { ProgressView().controlSize(.mini) }
                }
                Spacer()
                Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction).disabled(done != nil)
                Button(picked.isEmpty ? "Remove…" : "Remove \(Fmt.plural(picked.count, "Sandbox", "Sandboxes"))…", role: .destructive) { asking = true }
                    .disabled(picked.isEmpty || done != nil)
            }
            .padding(16)
        }
        .frame(width: 620, height: 520)
        .interactiveDismissDisabled(done != nil)
        .onAppear {
            // Start where there is something to do.
            if rows.isEmpty { days = Self.unused(model.sandboxes, days: 1).isEmpty ? 0 : 1 }
            choose()
        }
        .onChange(of: days) { _, _ in choose() }
        .task { await model.measureDisk() }
        .alert("Remove \(Fmt.plural(picked.count, "sandbox", "sandboxes"))?", isPresented: $asking) {
            Button("Remove", role: .destructive) { remove() }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text(warning)
        }
    }

    private func row(_ sb: Sandbox) -> some View {
        HStack(spacing: 10) {
            Toggle("", isOn: Binding(
                get: { chosen.contains(sb.id) },
                set: { if $0 { chosen.insert(sb.id) } else { chosen.remove(sb.id) } }))
                .labelsHidden()
                .accessibilityLabel(sb.name)
            VStack(alignment: .leading, spacing: 1) {
                HStack(spacing: 5) {
                    Text(sb.name).lineLimit(1)
                    if sb.onHost { HostMark(size: 10) }
                }
                Text(verbatim: "Last used " + Self.when(sb) + (model.isScratch(sb) ? "" : " · " + sb.projectName))
                    .font(.caption).foregroundStyle(.secondary).lineLimit(1)
            }
            Spacer(minLength: 8)
            if sb.pending > 0 {
                Chip(Fmt.plural(sb.pending, "change") + " not applied", tone: .warn)
            }
            Text(size(sb).map { Fmt.bytes($0) } ?? "").font(.callout).foregroundStyle(.secondary).monospacedDigit().frame(width: 72, alignment: .trailing)
        }
        .padding(.horizontal, 20)
        .padding(.vertical, 7)
        .contentShape(Rectangle())
        .onTapGesture { if chosen.remove(sb.id) == nil { chosen.insert(sb.id) } }
        .help("\(sb.stateText)\n\(sb.project ?? "")\nLast used \(Fmt.dateTime(sb.used))\nStarted \(Fmt.dateTime(sb.created))")
    }

    /// In days, as the periods count them.
    private static func when(_ sb: Sandbox) -> String {
        switch SandboxDays.age(sb) {
        case ...0: return "today"
        case 1: return "yesterday"
        case .max: return "at an unknown time"
        case let d: return "\(d) days ago"
        }
    }

    private func size(_ sb: Sandbox) -> Int64? {
        model.disk?.category("sandboxes")?.items.first { $0.ref == sb.id }?.bytes
    }

    private var summary: String {
        if picked.isEmpty { return "\(Fmt.plural(rows.count, "sandbox", "sandboxes")), none chosen" }
        let bytes = picked.compactMap(size).reduce(0, +)
        return "\(picked.count) of \(rows.count) chosen" + (bytes > 0 ? " · up to \(Fmt.bytes(bytes))" : "")
    }

    private var warning: String {
        let unapplied = picked.filter { $0.pending > 0 }
        var text = "Their disks and conversations are deleted for good."
        if !unapplied.isEmpty {
            let files = unapplied.reduce(0) { $0 + $1.pending }
            text += "\n\n" + (unapplied.count == 1 ? "\(unapplied[0].name) has" : "\(unapplied.count) of them have")
                + " \(Fmt.plural(files, "changed file")) you never applied. That work is lost."
        }
        return text + "\n\nThis cannot be undone."
    }

    private func choose() { chosen = Set(rows.filter { $0.pending == 0 }.map(\.id)) }

    private func remove() {
        let list = picked
        total = list.count
        done = 0
        Task {
            await model.removeSandboxes(list) { done = $0 }
            done = nil
            chosen = []
            dismiss()
        }
    }
}
