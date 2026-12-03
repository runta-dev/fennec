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
    let projectID: String

    private static let archiveIcon = Bundle.main.url(forResource: "archive", withExtension: "svg")
        .flatMap { try? String(contentsOf: $0, encoding: .utf8) }

    var body: some View {
        ScrollView {
            if let note = queues.knowledgeNote(projectID, "AGENDA") {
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
                await queues.loadKnowledgeNote(projectID, "AGENDA")
                return queues.knowledgeNote(projectID, "AGENDA") != nil
            }, long: { failedLong = $0 })
        }
        .sheet(item: $quoting) { item in
            RoutineChannelView(projectID: projectID, draft: "", initialQuote: ChannelReplyQuote(text: item.text))
        }
    }

    @ViewBuilder
    private func sectionContent(_ body: String) -> some View {
        let lines = AgendaLine.parse(body)
        if lines.isEmpty {
            MarkdownText(text: body)
        } else {
            VStack(alignment: .leading, spacing: 6) {
                ForEach(Array(lines.enumerated()), id: \.offset) { _, line in
                    switch line {
                    case let .item(depth, check, text):
                        HStack(alignment: .top, spacing: 8) {
                            itemMark(check)
                            MarkdownText(text: text)
                                .foregroundStyle(check == true ? .secondary : .primary)
                                .frame(maxWidth: .infinity, alignment: .leading)
                        }
                        .padding(.leading, CGFloat(depth) * 18)
                        .padding(.vertical, 2)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .contentShape(Rectangle())
                        .contextMenu {
                            Button {
                                quoting = RoadmapQuoteSheet(text: channelPlainText(text))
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

private struct AgendaArchiveButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .background(configuration.isPressed ? Color.primary.opacity(0.12) : .clear, in: Theme.controlShape(size: 32))
            .contentShape(Theme.controlShape(size: 32))
            .hoverEffect(.highlight)
    }
}
