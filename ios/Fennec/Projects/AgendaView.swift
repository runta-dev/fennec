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
    let projectID: String
    var openThread: ((Int) -> Void)? = nil

    private static let archiveIcon = Bundle.main.url(forResource: "archive", withExtension: "svg")
        .flatMap { try? String(contentsOf: $0, encoding: .utf8) }

    var body: some View {
        ScrollView {
            if let note = projectStore.knowledgeNote(projectID, "AGENDA") {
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
                                        if section.canArchive {
                                            archiveButton
                                        }
                                    }
                                    if section.canArchive && archiveFailed {
                                        Text(L10n.text("desktop.agenda_archive_failed"))
                                            .font(.caption).foregroundStyle(.secondary)
                                    }
                                    sectionContent(section.body)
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
                            MarkdownText(text: thread?.text ?? text)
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
