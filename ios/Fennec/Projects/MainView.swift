import SwiftUI

/// Home: the project and its threads, nothing else (FEN-105, FEN-108). A
/// terminal session is reached only from inside a thread (its live card),
/// the same two levels as the desktop app: project → thread.
struct MainView: View {
    @Environment(AppModel.self) private var app

    var body: some View {
        #if DEBUG
        if Telemetry.ownerQABridge != nil {
            RoutineChannelView(projectID: "telemetry-qa").environment(app.projectStore)
                .task { Telemetry.shared.identify("11111111-2222-4333-8444-555555555555") }
        } else {
            ProjectsView().environment(app.projectStore)
        }
        #else
        ProjectsView().environment(app.projectStore)
        #endif
    }
}

enum NotificationPrefs {
    static let notifyKey = "notifyRequestNeedsYou"
    static let messageSoundKey = "messageNotificationSound"
}
