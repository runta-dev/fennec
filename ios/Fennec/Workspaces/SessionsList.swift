import SwiftUI

/// Home's list of every live session on the cloud computer, grouped by
/// state. A request's session also opens from its thread; a session started
/// on its own (on the Mac, or with fen launch) has no thread, so it opens here.
/// Home reads the list; this view only shows it.
struct SessionsList: View {
    @Environment(SessionStore.self) private var store
    @Environment(WorkspaceStore.self) private var workspaceStore
    @Binding var path: [WorkspaceRoute]
    var onStartRequest: ((AgentKind) -> Void)? = nil

    var body: some View {
        List {
            if store.loaded, store.issue == nil, store.sessions.isEmpty {
                emptyState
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
        .contentMargins(.top, 0, for: .scrollContent)
        .environment(\.defaultMinListHeaderHeight, 0)
        .environment(\.defaultMinListRowHeight, 0)
        .scrollContentBackground(.hidden)
        .animation(.snappy, value: store.sessions.map(\.id))
        .accessibilityIdentifier("sessions-list")
    }

    private var emptyState: some View {
        let agents = store.newSessionAgents
        let canStart = workspaceStore.selected != nil && !agents.isEmpty && onStartRequest != nil
        return VStack(spacing: 6) {
            Text(L10n.text("ios.sessions_empty_title"))
                .font(.rowTitle)
                .foregroundStyle(Theme.fg)
            Text(L10n.text(canStart ? "ios.sessions_empty_detail_start" : "ios.sessions_empty_detail"))
                .font(.rowBody)
                .foregroundStyle(Theme.fg2)
                .multilineTextAlignment(.center)
            if canStart {
                startButton(agents: agents)
                    .padding(.top, 10)
            }
        }
        .frame(maxWidth: 300)
        .frame(maxWidth: .infinity)
        .padding(.horizontal, 24)
        .padding(.vertical, 48)
        .listRowInsets(EdgeInsets())
        .listRowSeparator(.hidden)
        .listRowBackground(Theme.bg)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("sessions-empty")
    }

    @ViewBuilder
    private func startButton(agents: [AgentKind]) -> some View {
        let label = Text(L10n.text("desktop.new_request"))
            .font(.system(size: 14.5, weight: .medium))
            .foregroundStyle(Theme.fg)
            .padding(.horizontal, 16)
            .padding(.vertical, 9)
            .background(Theme.surface, in: Capsule())
            .contentShape(Capsule())
        if agents.count == 1, let agent = agents.first {
            Button { onStartRequest?(agent) } label: { label }
                .buttonStyle(.plain)
                .accessibilityIdentifier("sessions-empty-start")
        } else {
            Menu {
                ForEach(agents) { agent in
                    Button { onStartRequest?(agent) } label: {
                        Label { Text(agent.displayName) } icon: { AgentIcon(agent: agent, size: 20) }
                    }
                    .accessibilityIdentifier("sessions-empty-agent-\(agent.rawValue)")
                }
            } label: { label }
            .menuOrder(.fixed)
            .buttonStyle(.plain)
            .accessibilityIdentifier("sessions-empty-start")
        }
    }

    /// The request a session works on ("TASK-5"), when its workspace is known.
    private func reference(_ session: Session) -> String? {
        guard let id = session.boardWorkspace, let number = session.boardRequest,
              let workspace = workspaceStore.workspace(id) else { return nil }
        return "\(workspace.key)-\(number)"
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
