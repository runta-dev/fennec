import SwiftUI

/// Agent replies are Markdown. SwiftUI's Text renders inline Markdown only
/// (bold, code, links), so blocks are laid out here: headings, lists, quotes,
/// fenced code and tables. Tables fit the screen and wrap their cells; code
/// scrolls sideways so lines keep their shape.
struct MarkdownText: View {
    var text: String
    var lineLimit: Int? = nil

    var body: some View {
        if let lineLimit {
            // A folded note: plain inline Markdown, a few lines.
            MarkdownBlock.inlineText(text).lineLimit(lineLimit)
        } else {
            VStack(alignment: .leading, spacing: 12) {
                ForEach(Array(MarkdownBlock.blocks(text).enumerated()), id: \.offset) { _, block in
                    BlockView(block: block)
                }
            }
        }
    }
}

enum MarkdownBlock: Equatable {
    case paragraph(String)
    case heading(Int, String)
    case list([ListItem])
    case quote(String)
    case code(String)
    /// A ```mermaid fence, drawn as its diagram (FEN-264).
    case mermaid(String)
    case table(header: [String], alignments: [HorizontalAlignment], rows: [[String]])
    case rule

    struct ListItem: Equatable {
        var marker: String // "•" or "1."
        var depth: Int
        var text: String
    }

    /// Parsing runs on every redraw (each poll redraws the conversation), so
    /// results are kept per text; replies don't change once written.
    @MainActor private static var inlineCache: [String: AttributedString] = [:]
    @MainActor private static var textCache: [String: Text] = [:]
    @MainActor private static var blockCache: [String: [MarkdownBlock]] = [:]

    @MainActor static func inline(_ text: String) -> AttributedString {
        if let cached = inlineCache[text] { return cached }
        let value = parseInline(text)
        if inlineCache.count > 4000 { inlineCache.removeAll() }
        inlineCache[text] = value
        return value
    }

    /// Fast check for characters that can trigger inline Markdown parsing,
    /// autolinks, or Codex private-use markers. Plain strings (such as numeric
    /// table cells and plain labels) skip CommonMark parsing completely.
    static func needsInlineMarkdownParsing(_ text: String) -> Bool {
        var hasColon = false
        for scalar in text.unicodeScalars {
            switch scalar.value {
            case 0x2A, // *
                 0x5F, // _
                 0x60, // `
                 0x5B, // [
                 0x5D, // ]
                 0x7E, // ~
                 0x5C, // \
                 0x3C, // <
                 0xE200...0xE2FF:
                return true
            case 0x3A: // : (only check for autolinks like http://, https://, mailto:)
                hasColon = true
            default:
                break
            }
        }
        return hasColon && (text.contains("://") || text.contains("mailto:"))
    }

    /// Inline Markdown as Text, with `**bold**` drawn at semibold like the rest of
    /// Fennec (THI-187); SwiftUI would draw the strong intent at full bold.
    @MainActor static func inlineText(_ text: String) -> Text {
        if let cached = textCache[text] { return cached }
        if !needsInlineMarkdownParsing(text) {
            let out = Text(verbatim: text)
            if textCache.count > 4000 { textCache.removeAll() }
            textCache[text] = out
            return out
        }
        let value = inline(text)
        let mayHaveStrong = text.contains("*") || text.contains("_")
        let hasStrong = mayHaveStrong && value.runs.contains { $0.inlinePresentationIntent?.contains(.stronglyEmphasized) == true }
        let out: Text
        if !hasStrong {
            out = Text(value)
        } else {
            var built: Text?
            var plainBuffer = AttributedString()
            func flushPlain() {
                guard !plainBuffer.characters.isEmpty else { return }
                let part = Text(plainBuffer)
                built = built.map { Text("\($0)\(part)") } ?? part
                plainBuffer = AttributedString()
            }
            for run in value.runs {
                if var intent = run.inlinePresentationIntent, intent.contains(.stronglyEmphasized) {
                    flushPlain()
                    var piece = AttributedString(value[run.range])
                    intent.remove(.stronglyEmphasized)
                    piece.inlinePresentationIntent = intent.isEmpty ? nil : intent
                    let part = Text(piece).fontWeight(.semibold)
                    built = built.map { Text("\($0)\(part)") } ?? part
                } else {
                    plainBuffer.append(value[run.range])
                }
            }
            flushPlain()
            out = built ?? Text(verbatim: "")
        }
        if textCache.count > 4000 { textCache.removeAll() }
        textCache[text] = out
        return out
    }

    /// Inline Markdown without the cache, for callers off the main actor.
    static func parseInline(_ text: String) -> AttributedString {
        let clean = stripAgentMarkers(text)
        let (masked, restore) = maskPunctuationAtDelimiters(clean)
        guard let value = try? AttributedString(markdown: masked, options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace)) else {
            return AttributedString(clean)
        }
        return unmask(value, restore)
    }

    /// Codex marks web citations and named entities with private-use
    /// characters: U+E200 opens one, U+E202 separates its fields and U+E201
    /// closes it, e.g. "\u{E200}cite\u{E202}turn5search2\u{E201}". Its own
    /// apps hide them; iOS fonts have no glyph, so replies showed boxes around
    /// "cite turn…search2" (FEN-85). Citations are dropped, with the spaces
    /// before them; an entity keeps its display name.
    static func stripAgentMarkers(_ text: String) -> String {
        let marker: ClosedRange<UInt32> = 0xE200...0xE2FF
        guard text.unicodeScalars.contains(where: { marker.contains($0.value) }) else { return text }
        let scalars = Array(text.unicodeScalars)
        var out = String.UnicodeScalarView()
        var i = 0
        while i < scalars.count {
            let scalar = scalars[i]
            if scalar.value == 0xE200, let end = scalars[(i + 1)...].firstIndex(where: { $0.value == 0xE201 }) {
                let fields = String(String.UnicodeScalarView(scalars[(i + 1)..<end])).components(separatedBy: "\u{E202}")
                if fields.first == "entity", fields.count > 1, let name = entityName(fields[1]) {
                    out.append(contentsOf: name.unicodeScalars)
                } else {
                    while let last = out.last, last == " " || last == "\t" { out.removeLast() }
                }
                i = end + 1
                continue
            }
            if !marker.contains(scalar.value) { out.append(scalar) }
            i += 1
        }
        return String(out)
    }

    /// `["company","OpenAI",…]` → "OpenAI".
    private static func entityName(_ field: String) -> String? {
        guard let array = try? JSONSerialization.jsonObject(with: Data(field.utf8)) as? [Any], array.count > 1 else { return nil }
        return array[1] as? String
    }

    /// CommonMark won't close `**` that follows punctuation when a letter comes
    /// next, so bold CJK text ending in a full stop (U+3002) or colon (U+FF1A)
    /// and followed by more CJK text showed raw asterisks (FEN-85; the desktop
    /// has the same fix, FEN-43). Punctuation such as U+3002, U+FF1A and U+FF08
    /// touching a `*`/`~` run, with a letter on the run's other side, is swapped
    /// for a private-use character (U+E000+n) before parsing and put back after.
    /// Skipped when the text already holds such characters.
    static func maskPunctuationAtDelimiters(_ text: String) -> (String, [Character: Character]) {
        guard text.contains("*") || text.contains("~"),
              !text.unicodeScalars.contains(where: { (0xE000...0xE0FF).contains($0.value) }) else { return (text, [:]) }
        let chars = Array(text)
        var out = chars
        var masks: [Character: Character] = [:] // original -> mask
        func mask(_ index: Int) {
            let original = chars[index]
            if masks[original] == nil {
                guard masks.count < 256, let scalar = Unicode.Scalar(0xE000 + UInt32(masks.count)) else { return }
                masks[original] = Character(scalar)
            }
            out[index] = masks[original]!
        }
        var i = 0
        while i < chars.count {
            guard isDelimiter(chars[i]) else { i += 1; continue }
            var j = i
            while j < chars.count, chars[j] == chars[i] { j += 1 }
            let before: Character? = i > 0 ? chars[i - 1] : nil
            let after: Character? = j < chars.count ? chars[j] : nil
            if let before, isWidePunctuation(before), let after, isLetterLike(after) { mask(i - 1) }
            if let after, isWidePunctuation(after), let before, isLetterLike(before) { mask(j) }
            i = j
        }
        guard !masks.isEmpty else { return (text, [:]) }
        return (String(out), Dictionary(uniqueKeysWithValues: masks.map { ($0.value, $0.key) }))
    }

    private static func isDelimiter(_ c: Character) -> Bool { c == "*" || c == "~" }
    private static func isLetterLike(_ c: Character) -> Bool { !c.isWhitespace && !c.isPunctuation && !isDelimiter(c) }
    /// Non-ASCII punctuation: CJK and full-width marks, curly quotes, dashes, ….
    private static func isWidePunctuation(_ c: Character) -> Bool {
        guard c.unicodeScalars.count == 1, let scalar = c.unicodeScalars.first, scalar.value > 0x7F else { return false }
        return c.isPunctuation
    }

    private static func unmask(_ value: AttributedString, _ restore: [Character: Character]) -> AttributedString {
        guard !restore.isEmpty else { return value }
        var out = AttributedString()
        for run in value.runs {
            let text = String(value[run.range].characters.map { restore[$0] ?? $0 })
            out.append(AttributedString(text, attributes: run.attributes))
        }
        return out
    }

    @MainActor static func blocks(_ text: String) -> [MarkdownBlock] {
        if let cached = blockCache[text] { return cached }
        let value = parse(text)
        if blockCache.count > 1000 { blockCache.removeAll() }
        blockCache[text] = value
        return value
    }

    private static func parseHeading(_ trimmed: String) -> (Int, String)? {
        guard trimmed.first == "#" else { return nil }
        var level = 0
        var idx = trimmed.startIndex
        while idx < trimmed.endIndex, trimmed[idx] == "#", level < 6 {
            level += 1
            idx = trimmed.index(after: idx)
        }
        guard level > 0, idx < trimmed.endIndex, trimmed[idx].isWhitespace else { return nil }
        while idx < trimmed.endIndex, trimmed[idx].isWhitespace { idx = trimmed.index(after: idx) }
        var end = trimmed.endIndex
        while end > idx, trimmed[trimmed.index(before: end)] == "#" { end = trimmed.index(before: end) }
        while end > idx, trimmed[trimmed.index(before: end)].isWhitespace { end = trimmed.index(before: end) }
        return (level, String(trimmed[idx..<end]))
    }

    private static func parseListItem(_ line: String) -> ListItem? {
        var idx = line.startIndex
        var indent = 0
        while idx < line.endIndex, line[idx] == " " || line[idx] == "\t" {
            indent += line[idx] == "\t" ? 2 : 1
            idx = line.index(after: idx)
        }
        guard idx < line.endIndex else { return nil }
        let ch = line[idx]
        if ch == "-" || ch == "*" || ch == "+" {
            let afterMarker = line.index(after: idx)
            guard afterMarker < line.endIndex, line[afterMarker].isWhitespace else { return nil }
            var textStart = afterMarker
            while textStart < line.endIndex, line[textStart].isWhitespace { textStart = line.index(after: textStart) }
            return ListItem(marker: "•", depth: min(indent / 2, 3), text: String(line[textStart...]))
        }
        if ch.isASCII && ch.isNumber {
            let markerStart = idx
            var digits = 0
            while idx < line.endIndex, line[idx].isASCII && line[idx].isNumber, digits < 3 {
                digits += 1
                idx = line.index(after: idx)
            }
            guard digits > 0, idx < line.endIndex, line[idx] == "." || line[idx] == ")" else { return nil }
            let markerEnd = line.index(after: idx)
            guard markerEnd < line.endIndex, line[markerEnd].isWhitespace else { return nil }
            var textStart = markerEnd
            while textStart < line.endIndex, line[textStart].isWhitespace { textStart = line.index(after: textStart) }
            let marker = String(line[markerStart..<idx]) + "."
            return ListItem(marker: marker, depth: min(indent / 2, 3), text: String(line[textStart...]))
        }
        return nil
    }

    static func cells(_ line: String) -> [String] {
        var row = line.trimmingCharacters(in: .whitespaces)
        if row.hasPrefix("|") { row.removeFirst() }
        if row.hasSuffix("|") && !row.hasSuffix("\\|") { row.removeLast() }
        return row.split(separator: "|", omittingEmptySubsequences: false).map { $0.trimmingCharacters(in: .whitespaces) }
    }

    private static func isDividerCell(_ cell: String) -> Bool {
        guard !cell.isEmpty else { return false }
        var start = cell.startIndex
        var end = cell.endIndex
        if cell[start] == ":" { start = cell.index(after: start) }
        if start < end, cell[cell.index(before: end)] == ":" { end = cell.index(before: end) }
        guard start < end else { return false }
        for c in cell[start..<end] where c != "-" { return false }
        return true
    }

    private static func isDivider(_ line: String) -> Bool {
        guard line.contains("-") else { return false }
        let cells = cells(line)
        return !cells.isEmpty && cells.allSatisfy(isDividerCell)
    }

    private static func isHorizontalRule(_ trimmed: String) -> Bool {
        guard let first = trimmed.first, first == "-" || first == "*" || first == "_" else { return false }
        var count = 0
        for c in trimmed {
            if c == first { count += 1 }
            else if !c.isWhitespace { return false }
        }
        return count >= 3
    }

    static func parse(_ text: String) -> [MarkdownBlock] {
        let lines = stripAgentMarkers(text).replacingOccurrences(of: "\r\n", with: "\n").components(separatedBy: "\n")
        var blocks: [MarkdownBlock] = []
        var paragraph: [String] = []
        var items: [ListItem] = []
        var i = 0

        func flush() {
            if !paragraph.isEmpty { blocks.append(.paragraph(paragraph.joined(separator: "\n"))); paragraph = [] }
            if !items.isEmpty { blocks.append(.list(items)); items = [] }
        }

        while i < lines.count {
            let line = lines[i]
            let trimmed = line.trimmingCharacters(in: .whitespaces)
            if trimmed.hasPrefix("```") || trimmed.hasPrefix("~~~") {
                flush()
                let fence = String(trimmed.prefix(3))
                let language = trimmed.dropFirst(3).split(separator: " ").first.map { $0.lowercased() } ?? ""
                var code: [String] = []
                i += 1
                while i < lines.count, !lines[i].trimmingCharacters(in: .whitespaces).hasPrefix(fence) {
                    code.append(lines[i]); i += 1
                }
                // An unclosed fence (a reply still streaming in) stays code until it's whole.
                let closed = i < lines.count
                let body = code.joined(separator: "\n")
                blocks.append(language == "mermaid" && closed ? .mermaid(body) : .code(body))
                i += 1
                continue
            }
            if trimmed.hasPrefix("|") || (trimmed.contains("|") && i + 1 < lines.count && isDivider(lines[i + 1])),
               i + 1 < lines.count, isDivider(lines[i + 1]) {
                flush()
                let header = cells(line)
                let alignments: [HorizontalAlignment] = cells(lines[i + 1]).map {
                    $0.hasPrefix(":") && $0.hasSuffix(":") ? .center : $0.hasSuffix(":") ? .trailing : .leading
                }
                var rows: [[String]] = []
                i += 2
                while i < lines.count, lines[i].contains("|"), !lines[i].trimmingCharacters(in: .whitespaces).isEmpty {
                    rows.append(cells(lines[i])); i += 1
                }
                blocks.append(.table(header: header, alignments: alignments, rows: rows))
                continue
            }
            if trimmed.isEmpty { flush(); i += 1; continue }
            if isHorizontalRule(trimmed) {
                flush(); blocks.append(.rule); i += 1; continue
            }
            if let (level, title) = parseHeading(trimmed) {
                flush(); blocks.append(.heading(level, title)); i += 1; continue
            }
            if trimmed.hasPrefix(">") {
                flush()
                var quote: [String] = []
                while i < lines.count, lines[i].trimmingCharacters(in: .whitespaces).hasPrefix(">") {
                    quote.append(String(lines[i].trimmingCharacters(in: .whitespaces).dropFirst()).trimmingCharacters(in: .whitespaces))
                    i += 1
                }
                blocks.append(.quote(quote.joined(separator: "\n")))
                continue
            }
            if let item = parseListItem(line) {
                if !paragraph.isEmpty { blocks.append(.paragraph(paragraph.joined(separator: "\n"))); paragraph = [] }
                items.append(item)
                i += 1
                continue
            }
            if !items.isEmpty, line.hasPrefix("  ") {
                // A wrapped list item continues on an indented line.
                items[items.count - 1].text += " " + trimmed
                i += 1
                continue
            }
            if !items.isEmpty { blocks.append(.list(items)); items = [] }
            paragraph.append(line)
            i += 1
        }
        flush()
        return blocks
    }
}

private struct BlockView: View {
    var block: MarkdownBlock

    var body: some View {
        switch block {
        case .paragraph(let text):
            MarkdownBlock.inlineText(text).lineSpacing(3)
        case .heading(let level, let text):
            MarkdownBlock.inlineText(text)
                .font(.system(size: level == 1 ? 20 : level == 2 ? 18 : 16, weight: .semibold))
                .padding(.top, 4)
        case .list(let items):
            VStack(alignment: .leading, spacing: 6) {
                ForEach(Array(items.enumerated()), id: \.offset) { _, item in
                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                        Text(item.marker).foregroundStyle(Theme.fg2).monospacedDigit()
                            .frame(minWidth: 14, alignment: .trailing)
                        MarkdownBlock.inlineText(item.text).lineSpacing(3)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .padding(.leading, CGFloat(item.depth) * 18)
                }
            }
        case .quote(let text):
            MarkdownBlock.inlineText(text).foregroundStyle(Theme.fg2).lineSpacing(3)
                .padding(.leading, 12)
                .overlay(alignment: .leading) { Rectangle().fill(Theme.line).frame(width: 2) }
        case .code(let code):
            CodeBlock(code: code)
        case .mermaid(let source):
            MermaidBlock(source: source)
        case .table(let header, let alignments, let rows):
            // A table that fits keeps the screen's width; a wider one scrolls
            // inside its own block instead of widening the conversation.
            ScrollingTable(header: header, alignments: alignments, rows: rows)
        case .rule:
            Rectangle().fill(Theme.line).frame(height: 1)
        }
    }
}

private struct ScrollingTable: View {
    var header: [String]
    var alignments: [HorizontalAlignment]
    var rows: [[String]]
    @State private var availableWidth: CGFloat = 0
    @State private var contentWidth: CGFloat = 0
    @State private var expanded = false

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
          if rows.count > 10 && !expanded {
            Button("Show table (\(rows.count) rows × \(header.count) columns)") {
                expanded = true
            }
            .font(.system(size: 14))
          } else {
            ScrollView(.horizontal, showsIndicators: false) {
                TableWidthLayout(minimumWidth: availableWidth) {
                    TableBlock(header: header, alignments: alignments, rows: rows)
                }
                .onGeometryChange(for: CGFloat.self) { proxy in
                    proxy.size.width
                } action: { width in
                    contentWidth = width
                }
            }
            .scrollClipDisabled(contentWidth <= availableWidth)
            .onGeometryChange(for: CGFloat.self) { proxy in
                proxy.size.width
            } action: { width in
                availableWidth = width
            }
            if rows.count > 10 {
                Button(expanded ? "Show fewer rows" : "Show all \(rows.count) rows") {
                    expanded.toggle()
                }
                .font(.system(size: 14))
            }
          }
        }
    }
}

private struct TableWidthLayout: Layout {
    var minimumWidth: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let table = subviews.first else { return .zero }
        let ideal = table.sizeThatFits(.unspecified)
        if ideal.width > minimumWidth { return ideal }
        return table.sizeThatFits(ProposedViewSize(width: minimumWidth, height: proposal.height))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        guard let table = subviews.first else { return }
        let ideal = table.sizeThatFits(.unspecified)
        let proposedSize = ideal.width > minimumWidth ? ProposedViewSize.unspecified : ProposedViewSize(bounds.size)
        table.place(at: bounds.origin, proposal: proposedSize)
    }
}

private struct TableBlock: View {
    var header: [String]
    var alignments: [HorizontalAlignment]
    var rows: [[String]]

    private func cell(_ row: [String], _ column: Int) -> String { column < row.count ? row[column] : "" }
    private func alignment(_ column: Int) -> Alignment {
        switch column < alignments.count ? alignments[column] : .leading {
        case .trailing: .trailing
        case .center: .center
        default: .leading
        }
    }

    var body: some View {
        Grid(alignment: .leading, horizontalSpacing: 0, verticalSpacing: 0) {
                GridRow {
                    ForEach(header.indices, id: \.self) { column in
                        MarkdownBlock.inlineText(header[column]).font(.system(size: 14, weight: .semibold))
                            .padding(.horizontal, 10).padding(.vertical, 8)
                            .fixedSize(horizontal: false, vertical: true)
                            .frame(maxWidth: column == header.count - 1 ? .infinity : nil, alignment: alignment(column))
                            .gridColumnAlignment(column < alignments.count ? alignments[column] : .leading)
                    }
                }
                ForEach(rows.indices, id: \.self) { index in
                    Divider().gridCellUnsizedAxes(.horizontal)
                    GridRow {
                        ForEach(header.indices, id: \.self) { column in
                            MarkdownBlock.inlineText(cell(rows[index], column)).font(.system(size: 14))
                                .padding(.horizontal, 10).padding(.vertical, 8)
                                .fixedSize(horizontal: false, vertical: true)
                                // Columns take their content's width; the last one takes the rest.
                                .frame(maxWidth: column == header.count - 1 ? .infinity : nil, alignment: alignment(column))
                        }
                    }
                }
            }
        .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).strokeBorder(Theme.line))
    }
}
