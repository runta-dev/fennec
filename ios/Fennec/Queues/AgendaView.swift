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

private struct RoadmapQuoteSheet: Identifiable {
    let id = UUID()
    let text: String
}

struct AgendaView: View {
    @Environment(QueueStore.self) private var queues
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var archiveFailed = false
    @State private var failedLong = false
    @State private var quoting: RoadmapQuoteSheet?
    @State private var expanded: Set<String> = []
    let projectID: String

    private static let archiveIcon = Bundle.main.url(forResource: "archive", withExtension: "svg")
        .flatMap { try? String(contentsOf: $0, encoding: .utf8) }

    var body: some View {
        ScrollView {
            if let note = queues.knowledgeNote(projectID, "AGENDA") {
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
                                            Button {
                                                archiveFailed = false
                                                Task {
                                                    do { try await queues.archiveAgenda(projectID, reduceMotion: reduceMotion) }
                                                    catch { archiveFailed = true }
                                                }
                                            } label: {
                                                RoutineIcon(source: Self.archiveIcon)
                                                    .frame(width: 32, height: 32)
                                            }
                                            .buttonStyle(AgendaArchiveButtonStyle())
                                            .disabled(queues.agendaArchiving.contains(projectID))
                                            .accessibilityLabel(L10n.text("desktop.agenda_archive"))
                                            .accessibilityIdentifier("agenda-archive")
                                            .help(L10n.text("desktop.agenda_archive"))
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
                await queues.loadKnowledgeNote(projectID, "AGENDA")
                return queues.knowledgeNote(projectID, "AGENDA") != nil
            }, long: { failedLong = $0 })
        }
        .sheet(item: $quoting) { item in
            RoutineChannelView(projectID: projectID, draft: "", initialQuote: ChannelReplyQuote(text: item.text))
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
                        VStack(alignment: .leading, spacing: 6) {
                            HStack(alignment: .firstTextBaseline, spacing: 8) {
                                Text(result.id).font(.system(size: 11, weight: .medium)).foregroundStyle(.secondary)
                                Text(result.title).font(.system(size: 13)).frame(maxWidth: .infinity, alignment: .leading)
                            }
                            HStack(spacing: 6) {
                                if let current = result.current, let target = result.target {
                                    Text(current).monospacedDigit()
                                    Text("→").foregroundStyle(.secondary)
                                    Text(target).monospacedDigit().fontWeight(.medium)
                                }
                                Spacer(minLength: 0)
                                if let progress = result.progress {
                                    Text(progress, format: .percent.precision(.fractionLength(0))).monospacedDigit()
                                } else {
                                    Text(L10n.text(result.done ? "desktop.agenda_kr_done" : "desktop.agenda_kr_pending"))
                                }
                            }
                            .font(.system(size: 12)).foregroundStyle(.secondary)
                            if let progress = result.progress {
                                GeometryReader { geometry in
                                    ZStack(alignment: .leading) {
                                        Capsule().fill(Color.primary.opacity(0.08))
                                        Capsule().fill(Color.primary.opacity(0.5))
                                            .frame(width: geometry.size.width * min(1, max(0, progress)))
                                    }
                                }.frame(height: 3)
                                .accessibilityValue(Text(progress, format: .percent))
                            }
                        }
                        .padding(.vertical, 3)
                        .contextMenu {
                            Button { quoting = RoadmapQuoteSheet(text: "\(result.id) \(result.line)") } label: {
                                Label(L10n.text("desktop.main_quote_reply"), systemImage: "arrowshape.turn.up.left")
                            }
                            Button { UIPasteboard.general.string = "\(result.id) \(result.line)" } label: {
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
            VStack(alignment: .leading, spacing: 2) {
                Text(String(text[text.index(after: text.startIndex)..<end.lowerBound]))
                    .font(.system(size: 11, weight: .medium)).foregroundStyle(.secondary)
                MarkdownText(text: String(text[end.upperBound...]))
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
                            itemMark(check)
                            initiativeText(text)
                                .foregroundStyle(check == true ? .secondary : .primary)
                                .frame(maxWidth: .infinity, alignment: .leading)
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
    private func itemMark(_ check: Bool?) -> some View {
        if let checked = check {
            Image(systemName: checked ? "checkmark.square.fill" : "square")
                .font(.system(size: 13))
                .foregroundStyle(.secondary)
                .frame(width: 16, height: 20)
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
