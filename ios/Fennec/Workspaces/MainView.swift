import SwiftUI

/// Home: the workspace and its threads, nothing else (FEN-105, FEN-108). A
/// terminal session is reached only from inside a thread (its live card),
/// the same two levels as the desktop app: workspace → thread.
struct MainView: View {
    @Environment(AppModel.self) private var app

    var body: some View {
        #if DEBUG
        if Telemetry.ownerQABridge != nil {
            RoutineChannelView(workspaceID: "telemetry-qa").environment(app.workspaceStore)
                .task { Telemetry.shared.identify("11111111-2222-4333-8444-555555555555") }
        } else {
            WorkspacesView().environment(app.workspaceStore)
        }
        #else
        WorkspacesView().environment(app.workspaceStore)
        #endif
    }
}
