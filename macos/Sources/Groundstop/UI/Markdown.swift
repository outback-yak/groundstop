import SwiftUI

/// Markdown as an agent writes it: paragraphs, headings, lists, quotes, code
/// and tables. The text is the guest's, so nothing in it becomes a link and
/// nothing is fetched: an address stays the plain text it is.
enum MarkdownBlock: Hashable {
    case paragraph(String)
    case heading(Int, String)
    case code(language: String, text: String)
    case list([Item])
    case quote(String)
    case table(header: [String], rows: [[String]])
    case rule

    struct Item: Hashable {
        var marker: String
        var level: Int
        var text: String
    }
}

enum MarkdownParser {
    private static let cache = NSCache<NSString, Box>()

    private final class Box {
        let blocks: [MarkdownBlock]
        init(_ blocks: [MarkdownBlock]) { self.blocks = blocks }
    }

    static func blocks(_ text: String) -> [MarkdownBlock] {
        let key = text as NSString
        if let hit = cache.object(forKey: key) { return hit.blocks }
        let parsed = parse(text)
        cache.countLimit = 400
        cache.setObject(Box(parsed), forKey: key)
        return parsed
    }

    private static func listMarker(_ line: Substring) -> (marker: String, level: Int, rest: Substring)? {
        let indent = line.prefix { $0 == " " || $0 == "\t" }.reduce(0) { $0 + ($1 == "\t" ? 4 : 1) }
        let body = line.drop { $0 == " " || $0 == "\t" }
        if let first = body.first, "-*+".contains(first), body.dropFirst().first == " " {
            return ("•", indent / 2, body.dropFirst(2))
        }
        let digits = body.prefix { $0.isNumber }
        if !digits.isEmpty, digits.count <= 4 {
            let after = body.dropFirst(digits.count)
            if let dot = after.first, dot == "." || dot == ")", after.dropFirst().first == " " {
                return (digits + ".", indent / 2, after.dropFirst(2))
            }
        }
        return nil
    }

    private static func cells(_ line: Substring) -> [String] {
        var t = line.trimmingCharacters(in: .whitespaces)
        if t.hasPrefix("|") { t.removeFirst() }
        if t.hasSuffix("|") { t.removeLast() }
        return t.split(separator: "|", omittingEmptySubsequences: false).map { $0.trimmingCharacters(in: .whitespaces) }
    }

    private static func isTableRule(_ line: Substring) -> Bool {
        let t = line.trimmingCharacters(in: .whitespaces)
        return t.contains("-") && t.contains("|") && t.allSatisfy { "|-: ".contains($0) }
    }

    static func parse(_ text: String) -> [MarkdownBlock] {
        var blocks: [MarkdownBlock] = []
        let lines = text.split(separator: "\n", omittingEmptySubsequences: false)
        var paragraph: [Substring] = []
        var i = 0

        func flush() {
            if !paragraph.isEmpty {
                blocks.append(.paragraph(paragraph.joined(separator: "\n")))
                paragraph.removeAll()
            }
        }

        while i < lines.count {
            let line = lines[i]
            let trimmed = line.trimmingCharacters(in: .whitespaces)

            if trimmed.hasPrefix("```") || trimmed.hasPrefix("~~~") {
                flush()
                let fence = String(trimmed.prefix(3))
                let language = trimmed.dropFirst(3).trimmingCharacters(in: .whitespaces)
                var body: [Substring] = []
                i += 1
                while i < lines.count, !lines[i].trimmingCharacters(in: .whitespaces).hasPrefix(fence) {
                    body.append(lines[i])
                    i += 1
                }
                i += 1
                blocks.append(.code(language: language, text: body.joined(separator: "\n")))
                continue
            }
            if trimmed.isEmpty {
                flush()
                i += 1
                continue
            }
            if trimmed.hasPrefix("#") {
                let level = trimmed.prefix { $0 == "#" }.count
                let rest = trimmed.dropFirst(level)
                if level <= 6, rest.first == " " {
                    flush()
                    blocks.append(.heading(level, rest.trimmingCharacters(in: .whitespaces)))
                    i += 1
                    continue
                }
            }
            if trimmed.count >= 3, trimmed.allSatisfy({ $0 == "-" || $0 == " " }) || trimmed.allSatisfy({ $0 == "*" || $0 == " " }) || trimmed.allSatisfy({ $0 == "_" }),
               trimmed.filter({ $0 != " " }).count >= 3 {
                flush()
                blocks.append(.rule)
                i += 1
                continue
            }
            if trimmed.hasPrefix("|"), i + 1 < lines.count, isTableRule(lines[i + 1]) {
                flush()
                let header = cells(line)
                var rows: [[String]] = []
                i += 2
                while i < lines.count, lines[i].trimmingCharacters(in: .whitespaces).hasPrefix("|") {
                    rows.append(cells(lines[i]))
                    i += 1
                }
                blocks.append(.table(header: header, rows: rows))
                continue
            }
            if trimmed.hasPrefix(">") {
                flush()
                var body: [String] = []
                while i < lines.count, lines[i].trimmingCharacters(in: .whitespaces).hasPrefix(">") {
                    var t = lines[i].trimmingCharacters(in: .whitespaces).dropFirst()
                    if t.first == " " { t = t.dropFirst() }
                    body.append(String(t))
                    i += 1
                }
                blocks.append(.quote(body.joined(separator: "\n")))
                continue
            }
            if listMarker(line) != nil {
                flush()
                var items: [MarkdownBlock.Item] = []
                while i < lines.count {
                    if let m = listMarker(lines[i]) {
                        items.append(.init(marker: m.marker, level: min(m.level, 6), text: String(m.rest)))
                    } else if !lines[i].trimmingCharacters(in: .whitespaces).isEmpty, lines[i].hasPrefix(" "), !items.isEmpty {
                        items[items.count - 1].text += "\n" + lines[i].trimmingCharacters(in: .whitespaces)
                    } else if lines[i].trimmingCharacters(in: .whitespaces).isEmpty, i + 1 < lines.count, listMarker(lines[i + 1]) != nil {
                        // A blank line between items of one list.
                    } else {
                        break
                    }
                    i += 1
                }
                blocks.append(.list(items))
                continue
            }
            paragraph.append(line)
            i += 1
        }
        flush()
        return blocks
    }

    /// Bold, italics and code within a line. Links lose their targets.
    static func inline(_ text: String) -> AttributedString {
        let options = AttributedString.MarkdownParsingOptions(
            allowsExtendedAttributes: false, interpretedSyntax: .inlineOnlyPreservingWhitespace,
            failurePolicy: .returnPartiallyParsedIfPossible)
        guard var s = try? AttributedString(markdown: text, options: options) else { return AttributedString(text) }
        for run in s.runs where run.link != nil {
            s[run.range].link = nil
        }
        for run in s.runs {
            if let intent = run.inlinePresentationIntent, intent.contains(.code) {
                s[run.range].font = .system(.callout, design: .monospaced)
                s[run.range].backgroundColor = Color.primary.opacity(0.07)
            }
        }
        return s
    }
}

struct MarkdownView: View {
    var text: String
    /// Above this length a message is shown as plain text: it is a file, not prose.
    static let plainAbove = 200_000

    var body: some View {
        if text.count > Self.plainAbove {
            Text(verbatim: String(text.prefix(Self.plainAbove)) + "\n… (\(text.count - Self.plainAbove) more characters not shown)")
                .font(Theme.mono)
                .textSelection(.enabled)
        } else {
            VStack(alignment: .leading, spacing: 9) {
                ForEach(Array(MarkdownParser.blocks(text).enumerated()), id: \.offset) { _, block in
                    BlockView(block: block)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }
}

private struct BlockView: View {
    var block: MarkdownBlock

    var body: some View {
        switch block {
        case .paragraph(let t):
            Text(MarkdownParser.inline(t)).font(.system(size: Theme.textSize)).textSelection(.enabled).lineSpacing(3).fixedSize(horizontal: false, vertical: true)
        case .heading(let level, let t):
            Text(MarkdownParser.inline(t))
                .font(level <= 1 ? .title2.weight(.semibold) : level == 2 ? .title3.weight(.semibold) : .headline)
                .padding(.top, level <= 2 ? 6 : 2)
                .textSelection(.enabled)
        case .code(let language, let t):
            CodeBlock(language: language, text: t)
        case .list(let items):
            VStack(alignment: .leading, spacing: 4) {
                ForEach(Array(items.enumerated()), id: \.offset) { _, item in
                    HStack(alignment: .firstTextBaseline, spacing: 7) {
                        Text(item.marker).foregroundStyle(.secondary).monospacedDigit().frame(minWidth: 14, alignment: .trailing)
                        Text(MarkdownParser.inline(item.text)).font(.system(size: Theme.textSize)).textSelection(.enabled).lineSpacing(3).fixedSize(horizontal: false, vertical: true)
                    }
                    .padding(.leading, CGFloat(item.level) * 18)
                }
            }
        case .quote(let t):
            HStack(spacing: 10) {
                RoundedRectangle(cornerRadius: 1.5).fill(Color.primary.opacity(0.2)).frame(width: 3)
                Text(MarkdownParser.inline(t)).foregroundStyle(.secondary).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
            }
        case .table(let header, let rows):
            ScrollView(.horizontal) {
                let columns = max(1, min(40, header.count))
                TableLayout(columns: columns) {
                    Rectangle().fill(Color.primary.opacity(0.15))
                    ForEach(0..<columns, id: \.self) { c in
                        Text(MarkdownParser.inline(header[safe: c])).fontWeight(.semibold)
                    }
                    ForEach(0..<(rows.count * columns), id: \.self) { i in
                        Text(MarkdownParser.inline(rows[i / columns][safe: i % columns])).textSelection(.enabled)
                    }
                }
                .font(.callout)
                .padding(10)
            }
            .background(Color.primary.opacity(0.04), in: RoundedRectangle(cornerRadius: 8, style: .continuous))
        case .rule:
            Divider().padding(.vertical, 4)
        }
    }
}

private extension Array where Element == String {
    /// A row can have fewer cells than the header.
    subscript(safe i: Int) -> String { indices.contains(i) ? self[i] : "" }
}

/// A table: first the line under the header, then the cells row by row. Each
/// column is as wide as its widest cell up to a limit, and each row as high as
/// its highest cell once wrapped to that width. (SwiftUI's Grid measures a cell
/// before it wraps, and rows of long cells were drawn over each other.)
struct TableLayout: Layout {
    var columns: Int
    var maxColumn: CGFloat = 380
    var gap = CGSize(width: 16, height: 6)

    struct Cache {
        var widths: [CGFloat] = []
        var heights: [CGFloat] = []
    }

    func makeCache(subviews: Subviews) -> Cache { measure(subviews) }
    func updateCache(_ cache: inout Cache, subviews: Subviews) { cache = measure(subviews) }

    private func measure(_ subviews: Subviews) -> Cache {
        let cells = subviews.dropFirst()
        var c = Cache(widths: Array(repeating: 0, count: columns), heights: Array(repeating: 0, count: (cells.count + columns - 1) / columns))
        for (i, cell) in cells.enumerated() {
            c.widths[i % columns] = max(c.widths[i % columns], min(maxColumn, cell.sizeThatFits(.unspecified).width.rounded(.up)))
        }
        for (i, cell) in cells.enumerated() {
            let size = cell.sizeThatFits(ProposedViewSize(width: c.widths[i % columns], height: nil))
            c.heights[i / columns] = max(c.heights[i / columns], size.height.rounded(.up))
        }
        return c
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout Cache) -> CGSize {
        CGSize(
            width: cache.widths.reduce(0, +) + gap.width * CGFloat(max(0, columns - 1)),
            // The line under the header takes a gap of its own.
            height: cache.heights.reduce(0, +) + gap.height * CGFloat(cache.heights.count))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout Cache) {
        var y = bounds.minY
        for (r, height) in cache.heights.enumerated() {
            var x = bounds.minX
            for (c, width) in cache.widths.enumerated() {
                let i = 1 + r * columns + c
                if i < subviews.count {
                    subviews[i].place(at: CGPoint(x: x, y: y), anchor: .topLeading, proposal: ProposedViewSize(width: width, height: height))
                }
                x += width + gap.width
            }
            y += height + gap.height
            if r == 0 {
                subviews.first?.place(at: CGPoint(x: bounds.minX, y: y - 1), anchor: .topLeading, proposal: ProposedViewSize(width: bounds.width, height: 1))
                y += gap.height
            }
        }
    }
}

struct CodeBlock: View {
    var language: String
    var text: String
    var maxHeight: CGFloat?

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack {
                Text(language.isEmpty ? "code" : language).font(.caption).foregroundStyle(.tertiary)
                Spacer()
                CopyButton(text: text)
            }
            .padding(.horizontal, 10)
            .padding(.top, 6)
            ScrollView(.horizontal, showsIndicators: false) {
                Text(verbatim: text)
                    .font(.system(.callout, design: .monospaced))
                    .textSelection(.enabled)
                    .padding(.horizontal, 10)
                    .padding(.vertical, 8)
                    .fixedSize(horizontal: true, vertical: true)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color.primary.opacity(0.05), in: RoundedRectangle(cornerRadius: 8, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 8, style: .continuous).strokeBorder(Color.primary.opacity(0.06)))
    }
}
