import SwiftUI
import UIKit

enum AgendaLine: Equatable {
    case item(depth: Int, check: Bool?, text: String)
    case text(String)

    static func parse(_ body: String) -> [AgendaLine] {
        var result: [AgendaLine] = []
        var paragraph: [String] = []
        func flushParagraph() {
            let joined = paragraph.joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines)
            if !joined.isEmpty { result.append(.text(joined)) }
            paragraph.removeAll()
        }
        for rawLine in body.split(separator: "\n", omittingEmptySubsequences: false) {
            let line = String(rawLine)
            var spaces = 0
            for ch in line {
                if ch == " " { spaces += 1 }
                else if ch == "\t" { spaces += 2 }
                else { break }
            }
            let trimmed = line.drop(while: { $0 == " " || $0 == "\t" })
            if trimmed.hasPrefix("- ") || trimmed.hasPrefix("* ") || trimmed.hasPrefix("+ ") {
                flushParagraph()
                var rest = String(trimmed.dropFirst(2))
                var check: Bool?
                if rest.hasPrefix("[ ] ") {
                    check = false
                    rest = String(rest.dropFirst(4))
                } else if rest.hasPrefix("[x] ") || rest.hasPrefix("[X] ") {
                    check = true
                    rest = String(rest.dropFirst(4))
                }
                let text = rest.trimmingCharacters(in: .whitespacesAndNewlines)
                if !text.isEmpty {
                    result.append(.item(depth: spaces / 2, check: check, text: text))
                }
            } else if trimmed.isEmpty {
                flushParagraph()
            } else {
                paragraph.append(line)
            }
        }
        flushParagraph()
        return result
    }
}

struct AgendaThread: Equatable {
    var text: String
    var reference: String
    var number: Int

    static func parse(_ line: String) -> AgendaThread? {
        guard line.last == ")", let open = line.lastIndex(of: "(") else { return nil }
        let fields = line[line.index(after: open)..<line.index(before: line.endIndex)]
        guard let field = fields.split(whereSeparator: { ",，、".contains($0) }).last else { return nil }
        let reference = String(field).trimmingCharacters(in: .whitespaces)
        let parts = reference.split(separator: "-")
        guard parts.count == 2, !parts[0].isEmpty, let number = Int(parts[1]) else { return nil }
        return AgendaThread(text: String(line[..<open]).trimmingCharacters(in: .whitespaces), reference: reference, number: number)
    }
}

struct AgendaDisplayRow: Equatable {
    var line: AgendaLine
    var isRunning: Bool
    var updatedAt: Date?
    var hasChildren: Bool

    /// FEN-934: computes parent spinner propagation and Working section ordering
    /// (running/spinner items first, then newest last-updated time, ties in written order;
    /// Goals and Next keep written order).
    static func build(
        lines: [AgendaLine],
        role: String,
        requests: [BoardRequest],
        lineTimes: [String: String]
    ) -> [AgendaDisplayRow] {
        let byNumber = Dictionary(requests.map { ($0.number, $0) }, uniquingKeysWith: { first, _ in first })
        var running = Array(repeating: false, count: lines.count)
        var times: [Date?] = Array(repeating: nil, count: lines.count)
        var stack: [(depth: Int, index: Int, canRun: Bool)] = []
        var openTop: (index: Int, newestThread: Date?, newestLine: Date?)?

        func closeTop() {
            if let top = openTop {
                times[top.index] = top.newestThread ?? top.newestLine
                openTop = nil
            }
        }

        for (i, line) in lines.enumerated() {
            switch line {
            case let .item(depth, check, text):
                while let last = stack.last, last.depth >= depth {
                    stack.removeLast()
                }
                let req = AgendaThread.parse(text).flatMap { byNumber[$0.number] }
                let selfResolved = check == true || req?.status_ == .resolved
                let selfRunning = check == false && !selfResolved && req?.status_.running == true
                running[i] = selfRunning
                if selfRunning {
                    for ancestor in stack where ancestor.canRun {
                        running[ancestor.index] = true
                    }
                }
                stack.append((depth: depth, index: i, canRun: check == false && !selfResolved))

                let threadTime = req?.updated.flatMap(boardDate)
                let lineTime = lineTimes[text].flatMap(boardDate)
                if depth == 0 {
                    closeTop()
                    openTop = (index: i, newestThread: threadTime, newestLine: lineTime)
                } else {
                    times[i] = threadTime ?? lineTime
                    if var top = openTop {
                        if let t = threadTime, top.newestThread.map({ t > $0 }) ?? true {
                            top.newestThread = t
                        }
                        if let l = lineTime, top.newestLine.map({ l > $0 }) ?? true {
                            top.newestLine = l
                        }
                        openTop = top
                    }
                }
            case .text:
                stack.removeAll()
                closeTop()
            }
        }
        closeTop()

        func sortRun(_ run: [Int], depth: Int) -> [Int] {
            var groups: [[Int]] = []
            for idx in run {
                if case let .item(d, _, _) = lines[idx], d <= depth || groups.isEmpty {
                    groups.append([idx])
                } else if !groups.isEmpty {
                    groups[groups.count - 1].append(idx)
                }
            }
            let sorted = groups.enumerated().sorted { lhs, rhs in
                let li = lhs.element[0], ri = rhs.element[0]
                if running[li] != running[ri] { return running[li] }
                switch (times[li], times[ri]) {
                case let (lt?, rt?) where lt != rt: return lt > rt
                case (_?, nil): return true
                case (nil, _?): return false
                default: return lhs.offset < rhs.offset
                }
            }.map(\.element)
            return sorted.flatMap { group -> [Int] in
                var out = [group[0]]
                if depth == 0 {
                    out.append(contentsOf: sortRun(Array(group.dropFirst()), depth: 1))
                } else {
                    out.append(contentsOf: group.dropFirst())
                }
                return out
            }
        }

        var order: [Int] = []
        order.reserveCapacity(lines.count)
        var i = 0
        while i < lines.count {
            if role == "working", case .item = lines[i] {
                let start = i
                while i < lines.count, case .item = lines[i] { i += 1 }
                order.append(contentsOf: sortRun(Array(start..<i), depth: 0))
            } else {
                order.append(i)
                i += 1
            }
        }

        return order.enumerated().map { pos, idx in
            var hasKids = false
            if case let .item(depth, _, _) = lines[idx], depth == 0, pos + 1 < order.count,
               case let .item(nextDepth, _, _) = lines[order[pos + 1]], nextDepth > 0 {
                hasKids = true
            }
            return AgendaDisplayRow(line: lines[idx], isRunning: running[idx], updatedAt: times[idx], hasChildren: hasKids)
        }
    }
}

private struct RoadmapQuoteSheet: Identifiable {
    let id = UUID()
    let text: String
}

struct AgendaView: View {
    @Environment(WorkspaceStore.self) private var workspaceStore
    @State private var failedLong = false
    @State private var quoting: RoadmapQuoteSheet?
    @State private var expanded: Set<String> = []
    let workspaceID: String
    var openThread: ((Int) -> Void)? = nil

    var body: some View {
        ScrollView {
            if let note = workspaceStore.knowledgeNote(workspaceID, "AGENDA") {
                VStack(alignment: .leading, spacing: 18) {
                    if let sections = note.sections {
                        ForEach(Array(AgendaSection.ordered(sections).enumerated()), id: \.offset) { _, section in
                            if !section.body.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                                VStack(alignment: .leading, spacing: 8) {
                                    HStack {
                                        Text(section.displayTitle)
                                            .font(.system(size: 15, weight: .semibold))
                                            .accessibilityIdentifier("agenda-section-\(section.canonicalRole.isEmpty ? "other" : section.canonicalRole)")
                                        Spacer()
                                    }
                                    sectionContent(section.body, role: section.canonicalRole, lineTimes: note.line_times ?? [:])
                                }
                                .transition(.opacity.combined(with: .move(edge: .top)))
                            }
                        }
                    } else {
                        sectionContent(note.body ?? "", role: "", lineTimes: note.line_times ?? [:])
                    }
                }
                .padding(16).frame(maxWidth: .infinity, alignment: .leading)
            } else if failedLong {
                LoadFailedView()
            } else {
                ListSkeleton().padding(.top, 16)
            }
        }
        .pageBackground()
        .navigationTitle(L10n.text("desktop.agenda"))
        // FEN-764: a failed first read is tried again by itself behind the skeleton.
        .task(id: workspaceID) {
            await LoadFailure.keepReading({
                await workspaceStore.loadKnowledgeNote(workspaceID, "AGENDA")
                return workspaceStore.knowledgeNote(workspaceID, "AGENDA") != nil
            }, long: { failedLong = $0 })
        }
        .sheet(item: $quoting) { item in
            RoutineChannelView(workspaceID: workspaceID, draft: "", initialQuote: ChannelReplyQuote(text: item.text))
        }
    }

    private func visibleRows(_ rows: [AgendaDisplayRow]) -> [(offset: Int, element: AgendaDisplayRow)] {
        var parent: String?
        return rows.enumerated().filter { entry in
            switch entry.element.line {
            case let .item(depth, _, text):
                if depth == 0 { parent = text; return true }
                return parent.map { expanded.contains($0) } ?? true
            case .text:
                parent = nil
                return true
            }
        }
    }

    @ViewBuilder
    private func sectionContent(_ body: String, role: String, lineTimes: [String: String]) -> some View {
        let lines = AgendaLine.parse(body)
        if lines.isEmpty {
            MarkdownText(text: body)
        } else {
            let rows = AgendaDisplayRow.build(
                lines: lines,
                role: role,
                requests: workspaceStore.list(workspaceID),
                lineTimes: lineTimes
            )
            VStack(alignment: .leading, spacing: 6) {
                ForEach(visibleRows(rows), id: \.offset) { _, row in
                    switch row.line {
                    case let .item(depth, check, text):
                        let thread = depth > 0 ? AgendaThread.parse(text) : nil
                        let request = thread.flatMap { ref in workspaceStore.list(workspaceID).first { $0.number == ref.number } }
                        HStack(alignment: .center, spacing: 8) {
                            if row.hasChildren {
                                Button {
                                    if expanded.contains(text) { expanded.remove(text) } else { expanded.insert(text) }
                                } label: {
                                    Image(systemName: expanded.contains(text) ? "chevron.down" : "chevron.right")
                                        .font(.system(size: 11, weight: .medium)).frame(width: 16, height: 20)
                                }
                                .buttonStyle(.plain)
                                .accessibilityLabel(text)
                                .accessibilityValue(L10n.text(expanded.contains(text) ? "desktop.agenda_expanded" : "desktop.agenda_collapsed"))
                            }
                            itemMark(check, running: row.isRunning, request: request)
                            Text(channelPlainText(thread?.text ?? text))
                                .font(.system(size: 15))
                                .lineLimit(1)
                                .truncationMode(.tail)
                                .foregroundStyle(check == true || request?.status_ == .resolved ? .secondary : .primary)
                                .frame(maxWidth: .infinity, alignment: .leading)
                            if let thread {
                                Text(thread.reference)
                                    .font(.system(size: 12)).foregroundStyle(.secondary)
                                    .lineLimit(1)
                                    .fixedSize()
                                    .accessibilityIdentifier("agenda-thread-\(thread.reference)")
                            }
                        }
                        .padding(.leading, CGFloat(depth) * 18)
                        .padding(.vertical, 2)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .contentShape(Rectangle())
                        .contextMenu {
                            AgendaItemMenu(text: text) { quoting = RoadmapQuoteSheet(text: $0) }
                        }
                    case .text(let text):
                        MarkdownText(text: text)
                    }
                }
            }
        }
    }

    @ViewBuilder
    private func itemMark(_ check: Bool?, running: Bool, request: BoardRequest? = nil) -> some View {
        if check != nil {
            if running {
                ProgressView().controlSize(.mini).tint(Theme.accent)
                    .frame(width: 16, height: 20)
                    .accessibilityIdentifier("agenda-running-\(request?.number ?? 0)")
            } else {
                let checked = check == true || request?.status_ == .resolved
                Image(systemName: checked ? "checkmark.square.fill" : "square")
                    .font(.system(size: 13))
                    .foregroundStyle(.secondary)
                    .frame(width: 16, height: 20)
            }
        } else {
            Circle()
                .fill(.secondary)
                .frame(width: 4, height: 4)
                .frame(width: 16, height: 20)
        }
    }
}

/// A Roadmap row's menu. Its own view so link detection runs when the menu is
/// built, not for every row each time the Roadmap renders (FEN-835).
private struct AgendaItemMenu: View {
    let text: String
    let quote: (String) -> Void

    var body: some View {
        Button {
            quote(channelPlainText(text))
        } label: {
            Label(L10n.text("desktop.main_quote_reply"), systemImage: "arrowshape.turn.up.left")
        }
        Button {
            UIPasteboard.general.string = channelPlainText(text)
        } label: {
            Label(L10n.text("desktop.context_copy_text"), systemImage: "doc.on.doc")
        }
        ForEach(channelLinks(text), id: \.self) { link in
            Button { UIPasteboard.general.url = link } label: {
                Label(L10n.text("desktop.context_copy_link"), systemImage: "link")
            }
        }
    }
}
