import SwiftUI

/// Home: the queue and its threads, nothing else (FEN-105, FEN-108). A
/// terminal session is reached only from inside a thread (its live card),
/// the same two levels as the desktop app: queue → thread.
struct MainView: View {
    @Environment(AppModel.self) private var app

    var body: some View {
        #if DEBUG
        if Telemetry.ownerQABridge != nil {
            RoutineChannelView(projectID: "telemetry-qa").environment(app.queues)
                .task { Telemetry.shared.identify("11111111-2222-4333-8444-555555555555") }
        } else {
            QueuesView().environment(app.queues)
        }
        #else
        QueuesView().environment(app.queues)
        #endif
    }
}

enum QueueSettings {
    static let notifyKey = "notifyRequestNeedsYou"
    static let messageSoundKey = "messageNotificationSound"
}
