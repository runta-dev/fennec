import SwiftUI

enum HomeRoute: Hashable {
    case chat(String)
    case account
    case agents
    case usage
}

struct MainView: View {
    @Environment(SessionStore.self) private var store
    @Environment(RuntaAuth.self) private var auth
    @Environment(\.scenePhase) private var phase
    @State private var path: [HomeRoute] = []
    @State private var starting = false
    @State private var launchError: String?

    var body: some View {
        NavigationStack(path: $path) {
            VStack(spacing: 0) {
                ConnectionIssueBanner(issue: store.issue, onSignIn: { auth.signOut() })
                if !store.loaded && store.sessions.isEmpty && store.issue == nil {
                    ListSkeleton()
                    Spacer()
                } else {
                    SessionsList(path: $path, onStart: start)
                        .refreshable { await store.refresh() }
                }
            }
            .pageBackground()
            .navigationTitle(L10n.text("desktop.rail_sessions"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarLeading) {
                    Button { path.append(.account) } label: {
                        Image(systemName: "person.crop.circle")
                    }
                    .accessibilityLabel(L10n.text("ui.account"))
                    .accessibilityIdentifier("open-account")
                }
                ToolbarItemGroup(placement: .topBarTrailing) {
                    Button { path.append(.usage) } label: {
                        Image(systemName: "gauge.with.dots.needle.67percent")
                    }
                    .accessibilityLabel(L10n.text("desktop.usages"))
                    .accessibilityIdentifier("open-usages")
                    if starting {
                        ProgressView()
                    } else {
                        Menu {
                            ForEach(store.newSessionAgents) { agent in
                                Button(agent.displayName) { start(agent) }
                            }
                        } label: {
                            Image(systemName: "plus")
                        }
                        .disabled(store.newSessionAgents.isEmpty)
                        .accessibilityLabel(L10n.text("desktop.new_session"))
                        .accessibilityIdentifier("new-session")
                    }
                }
            }
            .navigationDestination(for: HomeRoute.self) { route in
                switch route {
                case .chat(let id): ChatView(sessionID: id)
                case .account: AccountView(openAgents: { path.append(.agents) })
                case .agents: AgentsView()
                case .usage: UsagesView()
                }
            }
            .task(id: phase == .active && path.isEmpty) {
                guard phase == .active, path.isEmpty else { return }
                while !Task.isCancelled {
                    await store.refresh()
                    if store.core == nil { break }
                    try? await Task.sleep(for: .seconds(3))
                }
            }
            .alert(L10n.text("desktop.new_session"), isPresented: Binding(
                get: { launchError != nil }, set: { if !$0 { launchError = nil } }
            )) {
                Button(L10n.text("ui.ok")) { launchError = nil }
            } message: { Text(launchError ?? "") }
        }
    }

    private func start(_ agent: AgentKind) {
        guard !starting else { return }
        starting = true
        Task {
            defer { starting = false }
            do {
                let id = try await store.launch(agent: agent)
                if path.isEmpty { path.append(.chat(id)) }
            } catch {
                launchError = error.localizedDescription
            }
        }
    }
}
