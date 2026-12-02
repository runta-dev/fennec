import SwiftUI

struct AgendaView: View {
    @Environment(QueueStore.self) private var queues
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var archiveFailed = false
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
                                    MarkdownText(text: section.body)
                                }
                                .transition(.opacity.combined(with: .move(edge: .top)))
                            }
                        }
                    } else {
                        MarkdownText(text: note.body ?? "")
                    }
                }
                .padding(16).frame(maxWidth: .infinity, alignment: .leading)
            } else if queues.knowledgeNoteFailed.contains("\(projectID)/AGENDA") {
                Button(L10n.text("desktop.k_open_failed")) {
                    Task { await queues.loadKnowledgeNote(projectID, "AGENDA") }
                }.padding(16)
            } else {
                ListSkeleton().padding(.top, 16)
            }
        }
        .pageBackground()
        .navigationTitle(L10n.text("desktop.agenda"))
        .task(id: projectID) { await queues.loadKnowledgeNote(projectID, "AGENDA") }
    }
}

private struct AgendaArchiveButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .background(configuration.isPressed ? Color.primary.opacity(0.12) : .clear, in: Circle())
            .contentShape(Circle())
            .hoverEffect(.highlight)
    }
}
