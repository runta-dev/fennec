import SwiftUI

/// Every live session on the cloud computer, grouped by state. A request's
/// session also opens from its thread; a session started on its own (on the
/// Mac, or with fen launch) has no thread, so this page is where it opens.
struct SessionsView: View {
    @Environment(SessionStore.self) private var store
    @Environment(ProjectStore.self) private var projectStore
    @Binding var path: [ProjectRoute]

    var body: some View {
        List {
            if store.sessions.isEmpty {
                Text(L10n.text("ui.no_active_sessions")).font(.rowBody).foregroundStyle(Theme.fg2)
                    .frame(maxWidth: .infinity).padding(.vertical, 40)
                    .listRowSeparator(.hidden).listRowBackground(Theme.bg)
            }
            ForEach(store.groups, id: \.0) { state, sessions in
                Section {
                    ForEach(sessions) { session in
                        Button { path.append(.chat(session.id)) } label: {
                            SessionListRow(session: session, reference: reference(session))
                        }
                        .buttonStyle(.plain)
                        .listRowInsets(EdgeInsets()).listRowSeparator(.hidden).listRowBackground(Theme.bg)
                    }
                } header: {
                    GroupHeader(title: state.label, count: sessions.count).padding(.horizontal, -18).textCase(nil)
                }
            }
        }
        .listStyle(.plain)
        .listSectionSpacing(0)
        .environment(\.defaultMinListHeaderHeight, 0)
        .environment(\.defaultMinListRowHeight, 0)
        .scrollContentBackground(.hidden)
        .pageBackground()
        .navigationTitle(L10n.text("ui.sessions"))
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await store.refresh() }
        .task {
            // The list and each changed session's latest line, while the page is open.
            while !Task.isCancelled {
                await store.refresh()
                try? await Task.sleep(for: .seconds(4))
            }
        }
        .accessibilityIdentifier("sessions-list")
    }

    /// The request a session works on ("TASK-5"), when its project is known.
    private func reference(_ session: Session) -> String? {
        guard let id = session.boardProject, let number = session.boardRequest,
              let project = projectStore.project(id) else { return nil }
        return "\(project.key)-\(number)"
    }
}

struct SessionListRow: View {
    var session: Session
    var reference: String?

    var body: some View {
        HStack(spacing: 13) {
            AgentIcon(agent: session.agent, size: 30, state: session.state)
            VStack(alignment: .leading, spacing: 2) {
                HStack(alignment: .firstTextBaseline, spacing: 7) {
                    Text(session.title.isEmpty ? session.agent.displayName : session.title).font(.rowTitle).lineLimit(1)
                    Spacer(minLength: 4)
                    Text(shortTime(session.statusSince ?? session.updatedAt))
                        .font(.system(size: 12.5)).foregroundStyle(Theme.fg3).monospacedDigit()
                }
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    if let reference {
                        Text(reference).font(.system(size: 11.5, design: .monospaced)).foregroundStyle(Theme.fg3).fixedSize()
                    }
                    Text(session.preview.isEmpty ? session.agent.displayName : session.preview)
                        .font(.rowBody).foregroundStyle(Theme.fg2).lineLimit(1)
                }
            }
        }
        .padding(.horizontal, 18)
        .padding(.vertical, 9)
        .contentShape(Rectangle())
        .accessibilityIdentifier("session-\(session.id)")
    }
}
