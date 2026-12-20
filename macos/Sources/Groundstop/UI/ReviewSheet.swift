import AppKit
import SwiftUI

/// A line-by-line comparison of two texts, as hunks with a few lines of
/// context around each change.
enum LineDiff {
    struct Line: Identifiable, Hashable {
        enum Kind: Hashable { case same, added, removed, fold }
        var id: Int
        var kind: Kind
        var old: Int?
        var new: Int?
        var text: String
    }

    struct Result {
        var lines: [Line]
        var added: Int
        var removed: Int
    }

    static func compute(old: String, new: String, context: Int = 3) -> Result {
        let a = old.isEmpty ? [] : old.split(separator: "\n", omittingEmptySubsequences: false).map(String.init)
        let b = new.isEmpty ? [] : new.split(separator: "\n", omittingEmptySubsequences: false).map(String.init)
        var removedAt = Set<Int>()
        var insertedAt = Set<Int>()
        // Very large files are compared as a whole: the old out, the new in.
        if a.count > 20_000 || b.count > 20_000 {
            removedAt = Set(a.indices)
            insertedAt = Set(b.indices)
        } else {
            for change in b.difference(from: a) {
                switch change {
                case .remove(let offset, _, _): removedAt.insert(offset)
                case .insert(let offset, _, _): insertedAt.insert(offset)
                }
            }
        }
        var all: [Line] = []
        var i = 0, j = 0, id = 0
        while i < a.count || j < b.count {
            if i < a.count, removedAt.contains(i) {
                all.append(Line(id: id, kind: .removed, old: i + 1, new: nil, text: a[i]))
                i += 1
            } else if j < b.count, insertedAt.contains(j) {
                all.append(Line(id: id, kind: .added, old: nil, new: j + 1, text: b[j]))
                j += 1
            } else if i < a.count, j < b.count {
                all.append(Line(id: id, kind: .same, old: i + 1, new: j + 1, text: b[j]))
                i += 1
                j += 1
            } else {
                break
            }
            id += 1
        }
        // Keep the changes and their context; fold the rest.
        var keep = [Bool](repeating: false, count: all.count)
        for (k, line) in all.enumerated() where line.kind != .same {
            for n in max(0, k - context)...min(all.count - 1, k + context) { keep[n] = true }
        }
        var out: [Line] = []
        var k = 0
        while k < all.count {
            if keep[k] {
                out.append(all[k])
                k += 1
            } else {
                var end = k
                while end < all.count, !keep[end] { end += 1 }
                id += 1
                out.append(Line(id: id, kind: .fold, old: nil, new: nil, text: "⋯ \(Fmt.plural(end - k, "unchanged line"))"))
                k = end
            }
        }
        return Result(lines: out, added: insertedAt.count, removed: removedAt.count)
    }
}

/// Reading what the agent changed, file by file, and choosing what is applied
/// to the project folder.
struct ReviewSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    var sandbox: Sandbox
    var session: SandboxSession

    @State private var filter = ""
    @State private var selected: String?
    @State private var chosen: Set<String> = []
    @State private var opened: Set<String> = []
    @State private var released: Set<String> = []
    @State private var setNumber = 0

    private var files: [ChangeFile] { session.changes?.files ?? [] }

    private var shown: [ChangeFile] {
        let q = filter.lowercased()
        return q.isEmpty ? files : files.filter { $0.path.lowercased().contains(q) }
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack {
                Text("Changes · #\(session.changes?.n ?? 0)").font(.title3.weight(.semibold))
                Text(sandbox.name).foregroundStyle(.secondary)
                Spacer()
                Button("Done") { dismiss() }.keyboardShortcut(.cancelAction)
            }
            .padding(14)
            Divider()
            HSplitView {
                list.frame(minWidth: 260, idealWidth: 340, maxWidth: 480)
                pane.frame(minWidth: 480, maxWidth: .infinity, maxHeight: .infinity)
            }
            Divider()
            footer.padding(12)
        }
        .frame(width: 1240, height: 780)
        .onAppear { reset() }
        .onChange(of: session.changes?.n) { _, _ in reset() }
    }

    private func reset() {
        let n = session.changes?.n ?? 0
        guard n != setNumber else { return }
        setNumber = n
        chosen = Set(files.filter { !$0.isHeld && !$0.isConflict }.map(\.path))
        released = []
        opened = []
        selected = files.first?.path
    }

    private var list: some View {
        VStack(spacing: 0) {
            TextField("Filter files", text: $filter).textFieldStyle(.roundedBorder).padding(8)
            List(selection: $selected) {
                ForEach(shown.prefix(2000)) { f in
                    HStack(spacing: 6) {
                        Toggle("", isOn: Binding(
                            get: { f.isHeld ? released.contains(f.path) : chosen.contains(f.path) },
                            set: { on in
                                if f.isHeld {
                                    if on { released.insert(f.path) } else { released.remove(f.path) }
                                } else if on {
                                    chosen.insert(f.path)
                                } else {
                                    chosen.remove(f.path)
                                }
                            }))
                            .labelsHidden()
                            .toggleStyle(.checkbox)
                            .disabled(f.isConflict || (f.isHeld && !opened.contains(f.path)))
                            .help(f.isConflict ? "A conflict is never applied" : f.isHeld && !opened.contains(f.path) ? "Open it first: a held file can be released only after you have read it" : "")
                        StatusBadge(status: f.status ?? "")
                        Text(verbatim: f.path).font(Theme.monoSmall).lineLimit(1).truncationMode(.head)
                        Spacer(minLength: 2)
                        if f.isHeld { Chip("held", tone: .warn) }
                        if f.isConflict { Chip("conflict", tone: .warn) }
                    }
                    .tag(f.path)
                }
            }
            .listStyle(.inset)
            .onChange(of: selected) { _, new in if let new { opened.insert(new) } }
        }
    }

    @ViewBuilder
    private var pane: some View {
        if let path = selected, let f = files.first(where: { $0.path == path }) {
            FilePane(sandbox: sandbox, n: session.changes?.n ?? 0, file: f).id(path + "#\(session.changes?.n ?? 0)")
        } else {
            ContentUnavailableView("Choose a file", systemImage: "doc.text.magnifyingglass", description: Text("Read what the agent changed before you apply it."))
        }
    }

    private var footer: some View {
        let applicable = files.filter { !$0.isHeld && !$0.isConflict }
        let all = chosen.count == applicable.count
        return HStack {
            Text("\(chosen.count) of \(applicable.count) chosen" + (files.contains(where: \.isHeld) ? " · held files: open one to release it" : ""))
                .font(.caption)
                .foregroundStyle(.secondary)
            Spacer()
            Button("Discard All…", role: .destructive) {
                Task {
                    await ChangeActions.discard(model, sandbox, session)
                    if (session.changes?.n ?? 0) == 0 { dismiss() }
                }
            }
            Button(all ? "Apply All" + (released.isEmpty ? "" : " + \(released.count) released") : "Apply \(Fmt.plural(chosen.count + released.count, "file"))") {
                Task {
                    await ChangeActions.apply(
                        model, sandbox, session, release: Array(released),
                        only: all && released.isEmpty ? nil : Array(chosen) + Array(released))
                    if (session.changes?.files ?? []).isEmpty { dismiss() }
                }
            }
            .buttonStyle(.borderedProminent)
            .disabled(chosen.isEmpty && released.isEmpty)
        }
    }
}

private struct FilePane: View {
    @Environment(AppModel.self) private var model
    var sandbox: Sandbox
    var n: Int
    var file: ChangeFile

    @State private var diff: LineDiff.Result?
    @State private var raw: FileDiff?
    @State private var before: NSImage?
    @State private var after: NSImage?
    @State private var problem = ""
    @State private var showAll = false

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 8) {
                StatusBadge(status: file.status ?? "")
                Text(verbatim: file.path).font(Theme.mono).lineLimit(1).truncationMode(.head).textSelection(.enabled)
                CopyButton(text: file.path, help: "Copy the path")
                Spacer()
                if let d = diff {
                    Text("+\(d.added)").foregroundStyle(Theme.good).font(Theme.monoSmall)
                    Text("−\(d.removed)").foregroundStyle(Theme.crit).font(Theme.monoSmall)
                }
                Text(Fmt.bytes(file.size)).font(.caption).foregroundStyle(.secondary)
            }
            .padding(10)
            VStack(spacing: 6) {
                if file.isHeld {
                    Banner("Held: \(file.held_why ?? "a protected path"). Read it: once applied, tools on this computer may run what it says. Tick it in the list to release it with the others.")
                }
                if file.isConflict {
                    Banner("Conflict: the project folder changed this file since it was copied in. It is not applied; the file in the folder stays as it is.")
                }
                if file.mode_changed == true {
                    Banner(
                        file.status == "added" ? "This new file is executable, and is applied as one."
                            : file.executable == true ? "The agent made this file executable. Applying it sets that in your folder too."
                            : "The agent took away this file's executable bit. Applying it does the same in your folder.",
                        tone: .accent, icon: "terminal")
                }
                if raw?.truncated == true { Banner("Cut at 256 KiB a side: the rest of this file is not shown.", tone: .accent, icon: "scissors") }
            }
            .padding(.horizontal, 10)
            Divider().padding(.top, 6)
            content
        }
        .task { await load() }
    }

    @ViewBuilder
    private var content: some View {
        if !problem.isEmpty {
            ContentUnavailableView("Not shown", systemImage: "eye.slash", description: Text(problem))
        } else if file.isImage, before != nil || after != nil {
            ScrollView {
                HStack(alignment: .top, spacing: 16) {
                    if let before { imageSide("Before", before) }
                    if let after { imageSide("After", after) }
                }
                .padding(16)
            }
        } else if let d = diff {
            if d.lines.isEmpty || (d.added == 0 && d.removed == 0) {
                ContentUnavailableView(
                    "No line differs", systemImage: "equal",
                    description: Text(file.mode_changed == true ? "Only whether the file can be run." : "A change of line endings, or nothing a line shows."))
            } else {
                let limit = showAll ? d.lines.count : min(d.lines.count, 3000)
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 0) {
                        ForEach(d.lines.prefix(limit)) { line in DiffLine(line: line) }
                        if d.lines.count > limit {
                            Button("Show the remaining \(d.lines.count - limit) lines") { showAll = true }.padding(10)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                .background(Color(nsColor: .textBackgroundColor))
            }
        } else if raw?.binary == true || file.binary == true {
            ContentUnavailableView("A binary file of \(Fmt.bytes(file.size))", systemImage: "doc.zipper", description: Text("Not shown."))
        } else {
            ProgressView().controlSize(.small).frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }

    private func imageSide(_ label: String, _ image: NSImage) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(label).font(.caption).foregroundStyle(.secondary)
            Image(nsImage: image)
                .resizable()
                .aspectRatio(contentMode: .fit)
                .frame(maxWidth: 520, maxHeight: 520)
                .background(Color.primary.opacity(0.05))
                .clipShape(RoundedRectangle(cornerRadius: 6))
            Text("\(Int(image.size.width)) × \(Int(image.size.height))").font(.caption2).foregroundStyle(.tertiary)
        }
    }

    private func load() async {
        if file.isImage {
            // The bytes are the guest's: they are decoded as a bitmap and drawn, nothing more.
            if file.status != "added", let d = try? await model.client.file(sandbox.id, n: n, path: file.path, side: "old") { before = NSImage(data: d) }
            if file.status != "deleted", let d = try? await model.client.file(sandbox.id, n: n, path: file.path, side: "new") { after = NSImage(data: d) }
            if before != nil || after != nil { return }
        }
        do {
            let r = try await model.client.diff(sandbox.id, n: n, path: file.path)
            raw = r
            guard r.binary != true else { return }
            let old = r.old ?? "", new = r.new ?? ""
            diff = await Task.detached(priority: .userInitiated) { LineDiff.compute(old: old, new: new) }.value
        } catch {
            problem = error.daemonCode == "stale_change_set"
                ? "The change set was collected again since you looked. Close this and review the new one."
                : error.words
        }
    }
}

private struct DiffLine: View {
    var line: LineDiff.Line

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 0) {
            if line.kind == .fold {
                Text(line.text).font(Theme.monoSmall).foregroundStyle(.tertiary).padding(.vertical, 3).padding(.leading, 96)
            } else {
                Text(verbatim: line.old.map(String.init) ?? "").frame(width: 44, alignment: .trailing).foregroundStyle(.tertiary)
                Text(verbatim: line.new.map(String.init) ?? "").frame(width: 44, alignment: .trailing).foregroundStyle(.tertiary)
                Text(line.kind == .added ? "+" : line.kind == .removed ? "−" : " ")
                    .frame(width: 22)
                    .foregroundStyle(line.kind == .added ? Theme.good : Theme.crit)
                // Long lines wrap: nothing of a change is off the screen.
                Text(verbatim: line.text.isEmpty ? " " : line.text).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 0)
        }
        .font(Theme.monoSmall)
        .foregroundStyle(line.kind == .same ? AnyShapeStyle(.primary.opacity(0.75)) : AnyShapeStyle(.primary))
        .padding(.vertical, 1.5)
        .padding(.trailing, 12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(line.kind == .added ? Theme.good.opacity(0.13) : line.kind == .removed ? Theme.crit.opacity(0.12) : .clear)
    }
}
