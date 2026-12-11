import SwiftUI

/// 34 Workspace settings: the desktop's settings as a grouped list.
struct WorkspaceSettingsView: View {
    @Environment(WorkspaceStore.self) private var workspaceStore
    @Environment(SessionStore.self) private var sessions
    @Environment(\.dismiss) private var dismiss
    var workspaceID: String
    @Binding var path: [WorkspaceRoute]
    @State private var name = ""
    @State private var summary = ""
    @State private var repository = ""

    var body: some View {
        if let workspace = workspaceStore.workspace(workspaceID) {
            ScrollView {
                VStack(alignment: .leading, spacing: 10) {
                    GroupHeader(title: L10n.text("desktop.general")).padding(.horizontal, -18)
                    ListCard {
                        field(L10n.text("desktop.name"), $name) { save(workspace, ["name": name.trimmingCharacters(in: .whitespaces)]) }
                        ListRow(title: L10n.text("desktop.key")) {
                            Text(workspace.key).font(.system(size: 15, design: .monospaced)).foregroundStyle(Theme.fg3)
                        }
                        field(L10n.text("desktop.description"), $summary) { save(workspace, ["description": summary]) }
                        field(L10n.text("desktop.repository"), $repository, last: true, placeholder: "owner/repo") {
                            save(workspace, ["repository": repository.trimmingCharacters(in: .whitespaces)])
                        }
                    }
                    GroupHeader(title: L10n.text("desktop.execution")).padding(.horizontal, -18)
                    ListCard {
                        Button { path.append(.workers(workspace.id)) } label: {
                            ListRow(title: L10n.text("desktop.agents")) { trailing(workspace.workers.filter(\.on).compactMap { $0.kind?.displayName }.joined(separator: ", ")) }
                        }.buttonStyle(.plain)
                        dispatchRows(workspace)
                    }
                }
                .padding(16)
            }
            .pageBackground()
            .navigationTitle(L10n.text("desktop.project_settings"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar(.hidden, for: .tabBar)
            .onAppear { name = workspace.name; summary = workspace.description ?? ""; repository = workspace.repository ?? "" }
            .task { await sessions.loadCloudAgentsIfStale() }
            .workspaceActionAlert()
        }
    }

    /// FEN-491: one agent for every thread, or several picked by what is
    /// left of each plan among the ones turned on here (#896). The choices
    /// are every agent that can start on the cloud computer.
    @ViewBuilder private func dispatchRows(_ workspace: BoardWorkspace) -> some View {
        let single = workspace.singleAgent
        let pool = workspace.pool
        let agents = sessions.readyAgents + (pool + [single].compactMap { $0 }).filter { !sessions.readyAgents.contains($0) }
        ListRow(title: L10n.text("desktop.dispatch")) {
            Picker("", selection: Binding(
                get: { single != nil },
                set: { one in save(workspace, ["dispatch": one ? "single" : "multiple"]) }
            )) {
                Text(L10n.text("desktop.dispatch_single")).tag(true)
                Text(L10n.text("desktop.dispatch_multiple")).tag(false)
            }.labelsHidden().tint(Theme.fg2)
        }
        if let single {
            ListRow(title: L10n.text("desktop.agent"), showDivider: false) {
                Picker("", selection: Binding(
                    get: { single },
                    set: { kind in save(workspace, ["dispatch": "single", "agent": kind.launcherID]) }
                )) {
                    ForEach(agents) { Text($0.displayName).tag($0) }
                }.labelsHidden().tint(Theme.fg2)
            }
        } else {
            ForEach(Array(agents.enumerated()), id: \.element) { index, kind in
                let on = pool.contains(kind)
                ListRow(title: kind.displayName, showDivider: index < agents.count - 1) {
                    Toggle("", isOn: Binding(
                        get: { on },
                        set: { now in
                            let next = now ? pool + [kind] : pool.filter { $0 != kind }
                            guard !next.isEmpty else { return }
                            save(workspace, ["dispatch": "multiple", "agents": next.map(\.launcherID)])
                        }
                    )).labelsHidden().tint(Theme.accent)
                    // #896: never none; the last one stays on.
                    .disabled(on && pool.count == 1)
                }
            }
        }
    }

    private func trailing(_ text: String) -> some View {
        HStack(spacing: 4) {
            Text(text).lineLimit(1).foregroundStyle(Theme.fg3)
            Image(systemName: "chevron.right").regularIconWeight().font(.system(size: 12)).foregroundStyle(Theme.fg3)
        }
        .font(.system(size: 14))
    }

    private func field(_ title: String, _ value: Binding<String>, last: Bool = false, placeholder: String = "", commit: @escaping () -> Void) -> some View {
        ListRow(title: title, showDivider: !last) {
            TextField(placeholder, text: value)
                .multilineTextAlignment(.trailing)
                .foregroundStyle(Theme.fg2)
                .submitLabel(.done)
                .onSubmit(commit)
                .textInputAutocapitalization(.never)
        }
    }

    private func save(_ workspace: BoardWorkspace, _ change: [String: Any]) {
        Task {
            if !(await workspaceStore.update(workspace.id, change)) {
                name = workspace.name; summary = workspace.description ?? ""; repository = workspace.repository ?? ""
            }
        }
    }
}

/// 35 The workspace's agents, in order; the first enabled one takes new requests.
struct WorkspaceWorkersView: View {
    @Environment(WorkspaceStore.self) private var workspaceStore
    var workspaceID: String

    var body: some View {
        if let workspace = workspaceStore.workspace(workspaceID) {
            List {
                Section {
                    ForEach(Array(workspace.workers.enumerated()), id: \.offset) { index, worker in
                        HStack(spacing: 12) {
                            if let kind = worker.kind { AgentIcon(agent: kind, size: 24) }
                            VStack(alignment: .leading, spacing: 1) {
                                Text(worker.kind?.displayName ?? worker.agent).font(.system(size: 15.5))
                                Text(worker.model.isEmpty ? L10n.text("desktop.default_model") : worker.model)
                                    .font(.caption2Muted).foregroundStyle(Theme.fg3)
                            }
                            Spacer()
                            Toggle("", isOn: Binding(get: { worker.on }, set: { on in
                                var workers = workspace.workers
                                workers[index].on = on
                                guard workers.contains(where: \.on) else { return }
                                Task { await workspaceStore.setWorkers(workspace.id, workers) }
                            }))
                            .labelsHidden().tint(Theme.accent)
                        }
                        .listRowBackground(Theme.surface)
                    }
                    .onMove { from, to in
                        var workers = workspace.workers
                        workers.move(fromOffsets: from, toOffset: to)
                        Task { await workspaceStore.setWorkers(workspace.id, workers) }
                    }
                    .onDelete { offsets in
                        var workers = workspace.workers
                        workers.remove(atOffsets: offsets)
                        guard workers.contains(where: \.on) else { return }
                        Task { await workspaceStore.setWorkers(workspace.id, workers) }
                    }
                } footer: {
                    Text(L10n.text("desktop.agents_hint")).font(.system(size: 12.5)).foregroundStyle(Theme.fg3)
                }
                Section {
                    Menu {
                        ForEach(AgentKind.allCases.filter { kind in !workspace.workers.contains { $0.agent == kind.launcherID } }) { kind in
                            Button { Task { await workspaceStore.setWorkers(workspace.id, workspace.workers + [BoardWorker(agent: kind.launcherID)]) } } label: {
                                Label { Text(kind.displayName) } icon: { AgentIcon(agent: kind, size: 20) }
                            }
                        }
                    } label: { Label { Text(L10n.text("desktop.add_worker")) } icon: { Image(systemName: "plus").regularIconWeight() }.foregroundStyle(Theme.accent) }
                    .disabled(workspace.workers.count >= 12)
                    .listRowBackground(Theme.surface)
                }
            }
            .scrollContentBackground(.hidden)
            .pageBackground()
            .environment(\.editMode, .constant(.active))
            .navigationTitle(L10n.text("desktop.agents"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar(.hidden, for: .tabBar)
            .workspaceActionAlert()
        }
    }
}

/// 36 New workspace.
struct NewWorkspaceSheet: View {
    @Environment(WorkspaceStore.self) private var workspaceStore
    @Environment(\.dismiss) private var dismiss
    @State private var name = ""
    @State private var key = ""
    @State private var keyEdited = false
    @State private var repository = ""
    @State private var org = ""
    @State private var creating = false

    var body: some View {
        let orgs = Array(Set(workspaceStore.workspaces.compactMap(\.org).filter { !$0.isEmpty })).sorted()
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 10) {
                    ListCard {
                        ListRow(title: L10n.text("desktop.name")) {
                            TextField("", text: $name).multilineTextAlignment(.trailing)
                                .onChange(of: name) { _, v in if !keyEdited { key = Self.suggestKey(v) } }
                                .accessibilityIdentifier("new-workspace-name")
                        }
                        ListRow(title: L10n.text("desktop.key")) {
                            TextField("", text: Binding(get: { key }, set: { key = String($0.uppercased().filter { $0.isASCII && ($0.isLetter || $0.isNumber) }.prefix(6)); keyEdited = true }))
                                .multilineTextAlignment(.trailing).font(.system(size: 15, design: .monospaced))
                                .textInputAutocapitalization(.characters)
                        }
                        ListRow(title: L10n.text("desktop.repository"), showDivider: !orgs.isEmpty) {
                            TextField(L10n.text("ios.repository_optional"), text: $repository).multilineTextAlignment(.trailing)
                                .textInputAutocapitalization(.never).autocorrectionDisabled()
                        }
                        if orgs.count > 0 {
                            ListRow(title: L10n.text("desktop.organization"), showDivider: false) {
                                Picker("", selection: $org) {
                                    Text("—").tag("")
                                    ForEach(orgs, id: \.self) { Text($0).tag($0) }
                                }.labelsHidden().tint(Theme.fg2)
                            }
                        }
                    }
                    if !key.isEmpty {
                        Text(L10n.text("desktop.key_hint", values: ["key": key])).font(.system(size: 12.5)).foregroundStyle(Theme.fg3).padding(.horizontal, 4)
                    }
                }
                .padding(16)
            }
            .pageBackground()
            .navigationTitle(L10n.text("desktop.new_project"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button(L10n.text("desktop.cancel")) { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button(L10n.text(creating ? "desktop.creating_project" : "desktop.create")) {
                        guard !creating else { return }
                        creating = true
                        Task {
                            defer { creating = false }
                            if await workspaceStore.create(name: name.trimmingCharacters(in: .whitespaces), key: key,
                                                   repository: repository.trimmingCharacters(in: .whitespaces), org: org) != nil {
                                dismiss()
                            }
                        }
                    }
                    .disabled(creating || name.trimmingCharacters(in: .whitespaces).isEmpty)
                    .accessibilityIdentifier("create-workspace")
                }
            }
            .workspaceActionAlert()
        }
        .onAppear { org = workspaceStore.selected?.org ?? "" }
    }

    /// Initials of the words, or the first letters: "Errand" → "ERR".
    static func suggestKey(_ name: String) -> String {
        let words = name.uppercased().split { !($0.isASCII && ($0.isLetter || $0.isNumber)) }
        if words.count > 1 { return String(words.compactMap(\.first).prefix(6)) }
        return String((words.first ?? "").prefix(3))
    }
}
