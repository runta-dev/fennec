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

enum OkrInitiativeStatus: Equatable {
    case working, next, done
}

struct OkrThreadItem: Equatable, Identifiable {
    let id: String
    let text: String
    let check: Bool?
    let thread: AgendaThread?
}

struct OkrInitiative: Equatable, Identifiable {
    let id: String
    let krTag: String?
    let title: String
    let status: OkrInitiativeStatus
    let check: Bool?
    let thread: AgendaThread?
    var threads: [OkrThreadItem]
}

struct OkrBacklogItem: Equatable, Identifiable {
    let id: String
    let krTag: String?
    let title: String
}

struct OkrTree: Equatable {
    var objectives: [AgendaObjective]
    var remainder: String
    var byKR: [String: [OkrInitiative]]
    var shippedByKR: [String: [OkrInitiative]]
    var unlinkedActive: [OkrInitiative]
    var unlinkedShipped: [OkrInitiative]
    var backlog: [OkrBacklogItem]
    var hasShipped: Bool

    static func parseKRTag(_ text: String) -> (tag: String?, title: String) {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.hasPrefix("["), let close = trimmed.firstIndex(of: "]") {
            let tag = String(trimmed[trimmed.index(after: trimmed.startIndex)..<close]).trimmingCharacters(in: .whitespaces)
            if !tag.isEmpty {
                let after = String(trimmed[trimmed.index(after: close)...]).trimmingCharacters(in: .whitespaces)
                return (tag, after)
            }
        }
        return (nil, trimmed)
    }

    private static func resolveKRID(_ tag: String?, known: Set<String>) -> String? {
        guard let raw = tag?.trimmingCharacters(in: .whitespaces), !raw.isEmpty else { return nil }
        if known.contains(raw) { return raw }
        let normalized = raw
            .replacingOccurrences(of: ".", with: "·")
            .replacingOccurrences(of: "-", with: "·")
            .replacingOccurrences(of: " ", with: "·")
        if known.contains(normalized) { return normalized }
        if let slash = normalized.firstIndex(of: "/") {
            let primary = String(normalized[..<slash])
            if known.contains(primary) { return primary }
        }
        return nil
    }

    static func build(sections: [AgendaSection]) -> OkrTree? {
        var objectives: [AgendaObjective] = []
        var remainderParts: [String] = []
        for section in sections {
            if let objs = section.objectives, !objs.isEmpty {
                objectives.append(contentsOf: objs)
                if let rem = section.remainder?.trimmingCharacters(in: .whitespacesAndNewlines), !rem.isEmpty {
                    remainderParts.append(rem)
                }
            }
        }
        guard !objectives.isEmpty else { return nil }
        let knownKRs = Set(objectives.flatMap { $0.results.map(\.id) })

        var byKR: [String: [OkrInitiative]] = [:]
        var shippedByKR: [String: [OkrInitiative]] = [:]
        var unlinkedActive: [OkrInitiative] = []
        var unlinkedShipped: [OkrInitiative] = []
        var backlog: [OkrBacklogItem] = []
        var hasShipped = false

        for (secIndex, section) in AgendaSection.ordered(sections).enumerated() {
            if let objs = section.objectives, !objs.isEmpty { continue }
            let role = section.canonicalRole
            let lines = AgendaLine.parse(section.body)
            var current: OkrInitiative?

            func flush() {
                guard let initItem = current else { return }
                current = nil
                let matched = resolveKRID(initItem.krTag, known: knownKRs)
                switch (initItem.status, matched) {
                case (.done, let kr?):
                    hasShipped = true
                    shippedByKR[kr, default: []].append(initItem)
                case (.done, nil):
                    hasShipped = true
                    unlinkedShipped.append(initItem)
                case (_, let kr?):
                    byKR[kr, default: []].append(initItem)
                case (_, nil):
                    unlinkedActive.append(initItem)
                }
            }

            for (lineIndex, line) in lines.enumerated() {
                switch line {
                case let .item(depth, check, rawText):
                    let thread = AgendaThread.parse(rawText)
                    let cleanText = thread?.text ?? rawText
                    if role == "later" {
                        if depth == 0 {
                            let parsed = parseKRTag(cleanText)
                            backlog.append(OkrBacklogItem(id: "b-\(secIndex)-\(lineIndex)", krTag: parsed.tag, title: parsed.title))
                        }
                        continue
                    }
                    let status: OkrInitiativeStatus = switch role {
                    case "next": .next
                    case "done": .done
                    default: .working
                    }
                    if depth == 0 {
                        flush()
                        let parsed = parseKRTag(cleanText)
                        current = OkrInitiative(
                            id: "i-\(secIndex)-\(lineIndex)",
                            krTag: parsed.tag,
                            title: parsed.title,
                            status: status,
                            check: check,
                            thread: thread,
                            threads: []
                        )
                    } else if current != nil {
                        current?.threads.append(OkrThreadItem(
                            id: "t-\(secIndex)-\(lineIndex)",
                            text: cleanText,
                            check: check,
                            thread: thread
                        ))
                    }
                case .text:
                    flush()
                }
            }
            flush()
        }

        // Working initiatives ahead of Next within each KR and unlinked group.
        for key in byKR.keys {
            byKR[key]?.sort { ($0.status == .next ? 1 : 0) < ($1.status == .next ? 1 : 0) }
        }
        unlinkedActive.sort { ($0.status == .next ? 1 : 0) < ($1.status == .next ? 1 : 0) }

        return OkrTree(
            objectives: objectives,
            remainder: remainderParts.joined(separator: "\n"),
            byKR: byKR,
            shippedByKR: shippedByKR,
            unlinkedActive: unlinkedActive,
            unlinkedShipped: unlinkedShipped,
            backlog: backlog,
            hasShipped: hasShipped
        )
    }
}

private struct RoadmapQuoteSheet: Identifiable {
    let id = UUID()
    let text: String
}

struct AgendaView: View {
    @Environment(ProjectStore.self) private var projectStore
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var archiveFailed = false
    @State private var failedLong = false
    @State private var quoting: RoadmapQuoteSheet?
    @State private var expanded: Set<String> = []
    @State private var pendingObjectiveOrder: [String]? = nil
    @State private var dropTargetObjectiveID: String? = nil
    @State private var expandedKRs: Set<String> = []
    @State private var expandedInitiatives: Set<String> = []
    @State private var expandedShipped: Set<String> = []
    @State private var unlinkedCollapsed = false
    @State private var backlogExpanded = false
    let projectID: String
    var openThread: ((Int) -> Void)? = nil

    private static let archiveIcon = Bundle.main.url(forResource: "archive", withExtension: "svg")
        .flatMap { try? String(contentsOf: $0, encoding: .utf8) }

    var body: some View {
        ScrollView {
            if let note = projectStore.knowledgeNote(projectID, "AGENDA") {
                if let sections = note.sections, let tree = OkrTree.build(sections: sections) {
                    okrTreeView(tree)
                        .padding(16)
                        .frame(maxWidth: .infinity, alignment: .leading)
                } else {
                    VStack(alignment: .leading, spacing: 18) {
                        if let sections = note.sections {
                            ForEach(Array(AgendaSection.ordered(sections).enumerated()), id: \.offset) { _, section in
                                if !section.body.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || section.objectives?.isEmpty == false {
                                    VStack(alignment: .leading, spacing: 8) {
                                        HStack {
                                            Text(section.displayTitle)
                                                .font(.system(size: 15, weight: .semibold))
                                                .accessibilityIdentifier("agenda-section-\(section.canonicalRole.isEmpty ? "other" : section.canonicalRole)")
                                            Spacer()
                                            if section.canArchive {
                                                archiveButton
                                            }
                                        }
                                        if section.canArchive && archiveFailed {
                                            Text(L10n.text("desktop.agenda_archive_failed"))
                                                .font(.caption).foregroundStyle(.secondary)
                                        }
                                        if let objectives = section.objectives, !objectives.isEmpty {
                                            objectiveContent(objectives)
                                            if let remainder = section.remainder, !remainder.isEmpty {
                                                sectionContent(remainder)
                                            }
                                        } else {
                                            sectionContent(section.body)
                                        }
                                    }
                                    .transition(.opacity.combined(with: .move(edge: .top)))
                                }
                            }
                        } else {
                            sectionContent(note.body ?? "")
                        }
                    }
                    .padding(16).frame(maxWidth: .infinity, alignment: .leading)
                }
            } else if failedLong {
                LoadFailedView()
            } else {
                ListSkeleton().padding(.top, 16)
            }
        }
        .pageBackground()
        .navigationTitle(L10n.text("desktop.agenda"))
        // FEN-764: a failed first read is tried again by itself behind the skeleton.
        .task(id: projectID) {
            await LoadFailure.keepReading({
                await projectStore.loadKnowledgeNote(projectID, "AGENDA")
                return projectStore.knowledgeNote(projectID, "AGENDA") != nil
            }, long: { failedLong = $0 })
        }
        .sheet(item: $quoting) { item in
            RoutineChannelView(projectID: projectID, draft: "", initialQuote: ChannelReplyQuote(text: item.text))
        }
    }

    private var archiveButton: some View {
        Button {
            archiveFailed = false
            Task {
                do { try await projectStore.archiveAgenda(projectID, reduceMotion: reduceMotion) }
                catch { archiveFailed = true }
            }
        } label: {
            RoutineIcon(source: Self.archiveIcon)
                .frame(width: 32, height: 32)
        }
        .buttonStyle(AgendaArchiveButtonStyle())
        .disabled(projectStore.agendaArchiving.contains(projectID))
        .accessibilityLabel(L10n.text("desktop.agenda_archive"))
        .accessibilityIdentifier("agenda-archive")
        .help(L10n.text("desktop.agenda_archive"))
    }

    private func outlineTag(_ text: String) -> some View {
        Text(text)
            .font(.system(size: 10, weight: .medium, design: .monospaced))
            .foregroundStyle(Theme.fg2)
            .padding(.horizontal, 5)
            .frame(height: 18)
            .overlay(
                RoundedRectangle(cornerRadius: 4, style: .continuous)
                    .strokeBorder(Theme.line, lineWidth: 1)
            )
            .fixedSize()
    }

    private func initiativeRunning(_ initItem: OkrInitiative) -> Bool {
        let requests = projectStore.list(projectID)
        func isRunning(_ check: Bool?, _ thread: AgendaThread?) -> Bool {
            guard check == false, let ref = thread else { return false }
            return requests.first(where: { $0.number == ref.number })?.status_.running == true
        }
        return isRunning(initItem.check, initItem.thread) || initItem.threads.contains(where: { isRunning($0.check, $0.thread) })
    }

    private func orderedObjectives(_ objectives: [AgendaObjective]) -> [AgendaObjective] {
        guard let pending = pendingObjectiveOrder else { return objectives }
        return objectives.sorted { a, b in
            let ia = pending.firstIndex(of: a.id) ?? Int.max
            let ib = pending.firstIndex(of: b.id) ?? Int.max
            return ia < ib
        }
    }

    private func moveObjective(_ draggedID: String, to targetID: String, in objectives: [AgendaObjective]) {
        guard draggedID != targetID else { return }
        var ids = orderedObjectives(objectives).map(\.id)
        guard let from = ids.firstIndex(of: draggedID), let to = ids.firstIndex(of: targetID) else { return }
        let moved = ids.remove(at: from)
        ids.insert(moved, at: to)
        pendingObjectiveOrder = ids
        Task {
            do {
                try await projectStore.reorderAgendaObjectives(projectID, order: ids, reduceMotion: reduceMotion)
            } catch {
                // Keep server state on next load.
            }
            if pendingObjectiveOrder == ids {
                pendingObjectiveOrder = nil
            }
        }
    }

    @ViewBuilder
    private func okrTreeView(_ tree: OkrTree) -> some View {
        let objectives = orderedObjectives(tree.objectives)
        VStack(alignment: .leading, spacing: 0) {
            ForEach(objectives) { objective in
                VStack(alignment: .leading, spacing: 4) {
                    HStack(alignment: .top, spacing: 8) {
                        Image(systemName: "line.3.horizontal")
                            .font(.system(size: 10.5, weight: .medium))
                            .foregroundStyle(Theme.fg3.opacity(0.6))
                            .frame(width: 14, height: 20)
                        outlineTag(objective.id)
                            .padding(.top, 1)
                        Text(objective.title)
                            .font(.system(size: 14, weight: .medium))
                            .foregroundStyle(Theme.fg)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    .padding(.vertical, 4)
                    .contentShape(Rectangle())
                    .accessibilityElement(children: .combine)
                    .accessibilityIdentifier("agenda-objective-\(objective.id)")
                    .draggable(objective.id)
                    .contextMenu {
                        let quoted = "\(objective.id) \(objective.title)"
                        Button { quoting = RoadmapQuoteSheet(text: quoted) } label: {
                            Label(L10n.text("desktop.main_quote_reply"), systemImage: "arrowshape.turn.up.left")
                        }
                        Button { UIPasteboard.general.string = quoted } label: {
                            Label(L10n.text("desktop.context_copy_text"), systemImage: "doc.on.doc")
                        }
                    }

                    VStack(alignment: .leading, spacing: 2) {
                        ForEach(objective.results) { result in
                            okrKeyResultRow(result, inits: tree.byKR[result.id] ?? [], shipped: tree.shippedByKR[result.id] ?? [])
                        }
                    }
                    .padding(.leading, 14)
                }
                .padding(.vertical, 10)
                .overlay(alignment: .top) {
                    if dropTargetObjectiveID == objective.id {
                        Rectangle().fill(Theme.accent).frame(height: 2)
                    }
                }
                .dropDestination(for: String.self) { items, _ in
                    dropTargetObjectiveID = nil
                    guard let draggedID = items.first else { return false }
                    moveObjective(draggedID, to: objective.id, in: objectives)
                    return true
                } isTargeted: { targeted in
                    if targeted {
                        dropTargetObjectiveID = objective.id
                    } else if dropTargetObjectiveID == objective.id {
                        dropTargetObjectiveID = nil
                    }
                }
                Divider()
            }

            if !tree.unlinkedActive.isEmpty || !tree.unlinkedShipped.isEmpty {
                VStack(alignment: .leading, spacing: 4) {
                    Button {
                        unlinkedCollapsed.toggle()
                    } label: {
                        HStack(spacing: 8) {
                            Image(systemName: unlinkedCollapsed ? "chevron.right" : "chevron.down")
                                .font(.system(size: 10.5, weight: .medium))
                                .foregroundStyle(Theme.fg3)
                                .frame(width: 14, height: 20)
                            outlineTag(L10n.text("desktop.agenda_unlinked"))
                            Spacer()
                            Text("\(tree.unlinkedActive.count + tree.unlinkedShipped.count)")
                                .font(.system(size: 11).monospacedDigit())
                                .foregroundStyle(Theme.fg3)
                        }
                        .padding(.vertical, 4)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("agenda-unlinked")

                    if !unlinkedCollapsed {
                        okrInitiativeList(scope: "unlinked", inits: tree.unlinkedActive, shipped: tree.unlinkedShipped)
                    }
                }
                .padding(.vertical, 10)
                Divider()
            }

            if !tree.remainder.isEmpty {
                MarkdownText(text: tree.remainder)
                    .padding(.top, 8)
            }

            if !tree.backlog.isEmpty || tree.hasShipped {
                VStack(alignment: .leading, spacing: 4) {
                    HStack(spacing: 8) {
                        if !tree.backlog.isEmpty {
                            Button {
                                backlogExpanded.toggle()
                            } label: {
                                HStack(spacing: 8) {
                                    Image(systemName: backlogExpanded ? "chevron.down" : "chevron.right")
                                        .font(.system(size: 10.5, weight: .medium))
                                        .foregroundStyle(Theme.fg3)
                                        .frame(width: 14, height: 20)
                                    Text(L10n.text("desktop.agenda_section_later"))
                                        .font(.system(size: 13))
                                        .foregroundStyle(Theme.fg2)
                                    Text("\(tree.backlog.count)")
                                        .font(.system(size: 11).monospacedDigit())
                                        .foregroundStyle(Theme.fg3)
                                    Spacer()
                                }
                                .padding(.vertical, 6)
                                .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .accessibilityIdentifier("agenda-backlog-toggle")
                        } else {
                            Spacer()
                        }
                        if tree.hasShipped {
                            archiveButton
                        }
                    }
                    if tree.hasShipped && archiveFailed {
                        Text(L10n.text("desktop.agenda_archive_failed"))
                            .font(.caption).foregroundStyle(.secondary)
                    }
                    if backlogExpanded && !tree.backlog.isEmpty {
                        VStack(alignment: .leading, spacing: 6) {
                            ForEach(tree.backlog) { item in
                                HStack(alignment: .top, spacing: 7) {
                                    if let tag = item.krTag {
                                        outlineTag(tag).padding(.top, 1)
                                    }
                                    Text(item.title)
                                        .font(.system(size: 12.5))
                                        .foregroundStyle(Theme.fg2)
                                        .frame(maxWidth: .infinity, alignment: .leading)
                                        .fixedSize(horizontal: false, vertical: true)
                                }
                                .contextMenu {
                                    let quoted = item.krTag.map { "[\($0)] \(item.title)" } ?? item.title
                                    Button { quoting = RoadmapQuoteSheet(text: quoted) } label: {
                                        Label(L10n.text("desktop.main_quote_reply"), systemImage: "arrowshape.turn.up.left")
                                    }
                                    Button { UIPasteboard.general.string = quoted } label: {
                                        Label(L10n.text("desktop.context_copy_text"), systemImage: "doc.on.doc")
                                    }
                                }
                            }
                        }
                        .padding(.leading, 22)
                        .padding(.bottom, 6)
                    }
                }
                .padding(.top, 8)
            }
        }
    }

    @ViewBuilder
    private func okrKeyResultRow(_ result: AgendaKeyResult, inits: [OkrInitiative], shipped: [OkrInitiative]) -> some View {
        let hasChildren = !inits.isEmpty || !shipped.isEmpty
        let krOpen = hasChildren && expandedKRs.contains(result.id)
        let krRunning = !krOpen && inits.contains(where: initiativeRunning)
        let text = result.cleanText

        VStack(alignment: .leading, spacing: 2) {
            Button {
                guard hasChildren else { return }
                if expandedKRs.contains(result.id) {
                    expandedKRs.remove(result.id)
                } else {
                    expandedKRs.insert(result.id)
                }
            } label: {
                HStack(alignment: .top, spacing: 7) {
                    Group {
                        if hasChildren {
                            Image(systemName: krOpen ? "chevron.down" : "chevron.right")
                                .font(.system(size: 10.5, weight: .medium))
                                .foregroundStyle(Theme.fg3)
                        }
                    }
                    .frame(width: 14, height: 20)

                    if krRunning {
                        ProgressView()
                            .controlSize(.mini)
                            .tint(Theme.accent)
                            .frame(width: 14, height: 14)
                            .padding(.top, 3)
                            .accessibilityIdentifier("agenda-kr-spinner-\(result.id)")
                    } else {
                        ZStack {
                            RoundedRectangle(cornerRadius: 3.5, style: .continuous)
                                .fill(result.done ? Theme.working.opacity(0.14) : .clear)
                                .overlay(
                                    RoundedRectangle(cornerRadius: 3.5, style: .continuous)
                                        .strokeBorder(result.done ? Theme.working : Theme.fg3.opacity(0.55), lineWidth: 1)
                                )
                            if result.done {
                                Image(systemName: "checkmark")
                                    .font(.system(size: 9, weight: .semibold))
                                    .foregroundStyle(Theme.working)
                                    .accessibilityIdentifier("agenda-kr-done-\(result.id)")
                            }
                        }
                        .frame(width: 14, height: 14)
                        .padding(.top, 3)
                    }

                    outlineTag(result.localID)
                        .padding(.top, 1)

                    Text(text)
                        .font(.system(size: 13))
                        .foregroundStyle(result.done ? Theme.fg2 : Theme.fg)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .fixedSize(horizontal: false, vertical: true)

                    if hasChildren {
                        Text("\(!inits.isEmpty ? inits.count : shipped.count)")
                            .font(.system(size: 11).monospacedDigit())
                            .foregroundStyle(Theme.fg3)
                            .padding(.top, 2)
                            .fixedSize()
                    }
                }
                .padding(.vertical, 4)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("agenda-kr-\(result.id)")
            .contextMenu {
                let quoted = "\(result.id) \(text)"
                Button { quoting = RoadmapQuoteSheet(text: quoted) } label: {
                    Label(L10n.text("desktop.main_quote_reply"), systemImage: "arrowshape.turn.up.left")
                }
                Button { UIPasteboard.general.string = quoted } label: {
                    Label(L10n.text("desktop.context_copy_text"), systemImage: "doc.on.doc")
                }
            }

            if krOpen {
                okrInitiativeList(scope: result.id, inits: inits, shipped: shipped)
            }
        }
    }

    @ViewBuilder
    private func okrInitiativeList(scope: String, inits: [OkrInitiative], shipped: [OkrInitiative]) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            ForEach(inits) { initItem in
                okrInitiativeRow(initItem)
            }
            if !shipped.isEmpty {
                okrShippedFold(scope: scope, shipped: shipped)
            }
        }
        .padding(.leading, 12)
        .overlay(alignment: .leading) {
            Rectangle().fill(Theme.line).frame(width: 1)
        }
        .padding(.leading, 14)
        .padding(.top, 2)
    }

    @ViewBuilder
    private func okrInitiativeRow(_ initItem: OkrInitiative) -> some View {
        let hasThreads = !initItem.threads.isEmpty
        let isOpen = hasThreads && expandedInitiatives.contains(initItem.id)
        let isRunning = initiativeRunning(initItem)

        VStack(alignment: .leading, spacing: 2) {
            Button {
                if hasThreads {
                    if expandedInitiatives.contains(initItem.id) {
                        expandedInitiatives.remove(initItem.id)
                    } else {
                        expandedInitiatives.insert(initItem.id)
                    }
                } else if let ref = initItem.thread {
                    openThread?(ref.number)
                }
            } label: {
                HStack(alignment: .top, spacing: 6) {
                    Group {
                        if hasThreads {
                            Image(systemName: isOpen ? "chevron.down" : "chevron.right")
                                .font(.system(size: 10, weight: .medium))
                                .foregroundStyle(Theme.fg3)
                        }
                    }
                    .frame(width: 14, height: 19)

                    if isRunning {
                        ProgressView().controlSize(.mini).tint(Theme.accent)
                            .frame(width: 14, height: 19)
                    }

                    Text(initItem.title)
                        .font(.system(size: 13))
                        .foregroundStyle(Theme.fg)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .fixedSize(horizontal: false, vertical: true)

                    if initItem.status == .next {
                        Text(L10n.text("desktop.agenda_section_next"))
                            .font(.system(size: 10.5))
                            .foregroundStyle(Theme.fg3)
                            .padding(.horizontal, 4)
                            .padding(.vertical, 1)
                            .overlay(
                                RoundedRectangle(cornerRadius: 4, style: .continuous)
                                    .strokeBorder(Theme.line, lineWidth: 1)
                            )
                            .fixedSize()
                    }
                }
                .padding(.vertical, 3.5)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(initItem.title)
            .accessibilityIdentifier("agenda-init-\(initItem.id)")
            .contextMenu {
                AgendaItemMenu(text: initItem.title) { quoting = RoadmapQuoteSheet(text: $0) }
            }

            if isOpen {
                VStack(alignment: .leading, spacing: 2) {
                    ForEach(initItem.threads) { th in
                        okrThreadRow(th)
                    }
                }
                .padding(.leading, 16)
            }
        }
    }

    @ViewBuilder
    private func okrThreadRow(_ th: OkrThreadItem) -> some View {
        let request = th.thread.flatMap { ref in projectStore.list(projectID).first { $0.number == ref.number } }
        let isRunning = th.check == false && request?.status_.running == true
        let isDone = th.check == true || request?.status_ == .resolved

        Button {
            if let ref = th.thread { openThread?(ref.number) }
        } label: {
            HStack(alignment: .top, spacing: 6) {
                Group {
                    if isRunning {
                        ProgressView().controlSize(.mini).tint(Theme.accent)
                            .accessibilityIdentifier("agenda-running-\(request?.number ?? 0)")
                    } else if isDone {
                        Image(systemName: "checkmark")
                            .font(.system(size: 10, weight: .medium))
                            .foregroundStyle(Theme.fg3)
                    } else {
                        Circle()
                            .strokeBorder(Theme.fg3, lineWidth: 1.2)
                            .frame(width: 5, height: 5)
                    }
                }
                .frame(width: 14, height: 18)

                Text(th.text)
                    .font(.system(size: 12.5))
                    .foregroundStyle(isDone ? Theme.fg3 : Theme.fg2)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .fixedSize(horizontal: false, vertical: true)

                if let ref = th.thread {
                    Text(ref.reference)
                        .font(.system(size: 11, design: .monospaced))
                        .foregroundStyle(Theme.fg3)
                        .fixedSize()
                        .accessibilityIdentifier("agenda-thread-\(ref.reference)")
                }
            }
            .padding(.vertical, 3)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .contextMenu {
            AgendaItemMenu(text: th.text) { quoting = RoadmapQuoteSheet(text: $0) }
        }
    }

    @ViewBuilder
    private func okrShippedFold(scope: String, shipped: [OkrInitiative]) -> some View {
        let isOpen = expandedShipped.contains(scope)
        VStack(alignment: .leading, spacing: 2) {
            Button {
                if expandedShipped.contains(scope) {
                    expandedShipped.remove(scope)
                } else {
                    expandedShipped.insert(scope)
                }
            } label: {
                HStack(spacing: 6) {
                    Image(systemName: isOpen ? "chevron.down" : "chevron.right")
                        .font(.system(size: 10, weight: .medium))
                        .foregroundStyle(Theme.fg3)
                        .frame(width: 14, height: 18)
                    Text("\(L10n.text("desktop.agenda_section_done")) \(shipped.count)")
                        .font(.system(size: 12))
                        .foregroundStyle(Theme.fg3)
                    Spacer()
                }
                .padding(.vertical, 3)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("agenda-shipped-\(scope)")

            if isOpen {
                VStack(alignment: .leading, spacing: 2) {
                    ForEach(shipped) { initItem in
                        let topThread = initItem.thread ?? (initItem.threads.count == 1 ? initItem.threads[0].thread : nil)
                        okrThreadRow(OkrThreadItem(id: "s-\(initItem.id)", text: initItem.title, check: true, thread: topThread))
                        if initItem.threads.count > 1 || (initItem.threads.count == 1 && initItem.thread != nil) {
                            VStack(alignment: .leading, spacing: 2) {
                                ForEach(initItem.threads) { th in
                                    okrThreadRow(th)
                                }
                            }
                            .padding(.leading, 14)
                        }
                    }
                }
                .padding(.leading, 16)
            }
        }
    }

    @ViewBuilder
    private func objectiveContent(_ objectives: [AgendaObjective]) -> some View {
        VStack(alignment: .leading, spacing: 18) {
            ForEach(objectives) { objective in
                VStack(alignment: .leading, spacing: 12) {
                    Text("\(objective.id)  \(objective.title)")
                        .font(.system(size: 15, weight: .medium))
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .accessibilityIdentifier("agenda-objective-\(objective.id)")
                    ForEach(objective.results) { result in
                        HStack(alignment: .top, spacing: 8) {
                            Group {
                                if result.done {
                                    Image(systemName: "checkmark")
                                        .font(.system(size: 12, weight: .medium))
                                        .foregroundStyle(.secondary)
                                        .accessibilityIdentifier("agenda-kr-done-\(result.id)")
                                }
                            }
                            .frame(width: 14, height: 20)
                            Text(result.displayLine)
                                .font(.system(size: 13))
                                .foregroundStyle(result.done ? .secondary : .primary)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                        .padding(.vertical, 3)
                        .contextMenu {
                            Button { quoting = RoadmapQuoteSheet(text: result.displayLine) } label: {
                                Label(L10n.text("desktop.main_quote_reply"), systemImage: "arrowshape.turn.up.left")
                            }
                            Button { UIPasteboard.general.string = result.displayLine } label: {
                                Label(L10n.text("desktop.context_copy_text"), systemImage: "doc.on.doc")
                            }
                        }
                    }
                    Divider()
                }
            }
        }
    }

    private func visibleLines(_ lines: [AgendaLine]) -> [(offset: Int, element: AgendaLine)] {
        var parent: String?
        return lines.enumerated().filter { entry in
            switch entry.element {
            case let .item(depth, _, text):
                if depth == 0 { parent = text; return true }
                return parent.map { expanded.contains($0) } ?? true
            case .text:
                parent = nil
                return true
            }
        }
    }

    private func hasChildren(_ lines: [AgendaLine], at index: Int) -> Bool {
        guard index + 1 < lines.count, case .item(let depth, _, _) = lines[index], depth == 0,
              case .item(let nextDepth, _, _) = lines[index + 1] else { return false }
        return nextDepth > 0
    }

    @ViewBuilder
    private func initiativeText(_ text: String) -> some View {
        if text.hasPrefix("[O"), let end = text.range(of: "] "), text[..<end.lowerBound].contains("·KR") {
            HStack(alignment: .top, spacing: 8) {
                Text(String(text[text.index(after: text.startIndex)..<end.lowerBound]))
                    .font(.system(size: 11, weight: .medium)).foregroundStyle(.secondary)
                    .padding(.top, 2).fixedSize()
                MarkdownText(text: String(text[end.upperBound...]))
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
        } else {
            MarkdownText(text: text)
        }
    }

    @ViewBuilder
    private func sectionContent(_ body: String) -> some View {
        let lines = AgendaLine.parse(body)
        if lines.isEmpty {
            MarkdownText(text: body)
        } else {
            VStack(alignment: .leading, spacing: 6) {
                ForEach(visibleLines(lines), id: \.offset) { index, line in
                    switch line {
                    case let .item(depth, check, text):
                        let thread = depth > 0 ? AgendaThread.parse(text) : nil
                        let request = thread.flatMap { ref in projectStore.list(projectID).first { $0.number == ref.number } }
                        HStack(alignment: .top, spacing: 8) {
                            if hasChildren(lines, at: index) {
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
                            itemMark(check, request: request)
                            initiativeText(thread?.text ?? text)
                                .foregroundStyle(check == true || request?.status_ == .resolved ? .secondary : .primary)
                                .frame(maxWidth: .infinity, alignment: .leading)
                            if let thread {
                                Spacer(minLength: 4)
                                Text(thread.reference)
                                    .font(.system(size: 12)).foregroundStyle(.secondary)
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
    private func itemMark(_ check: Bool?, request: BoardRequest? = nil) -> some View {
        if check != nil {
            if check == false, request?.status_.running == true {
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

private struct AgendaArchiveButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .background(configuration.isPressed ? Color.primary.opacity(0.12) : .clear, in: Theme.controlShape(size: 32))
            .contentShape(Theme.controlShape(size: 32))
            .hoverEffect(.highlight)
    }
}
