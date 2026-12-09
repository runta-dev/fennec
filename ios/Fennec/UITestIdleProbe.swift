import UIKit

#if DEBUG
/// Diagnostics for XCTest's "App animations complete notification not
/// received" 60-second waits in Nightly UI tests (FEN-1251). Every 5 seconds
/// it logs each layer that still has Core Animation animations attached, with
/// the owning view and its ancestors, so scripts/ios-idle-diag.sh can print
/// what kept the app from going idle. It only reads the layer tree. It runs
/// only in Debug builds, only when scripts/verify-ios.sh set the simulator's
/// global FennecUITestIdleProbe default, and never inside a unit-test host.
@MainActor enum UITestIdleProbe {
    static let key = "FennecUITestIdleProbe"
    private static var started = false

    static func startIfRequested() {
        guard !started, UserDefaults.standard.bool(forKey: key), NSClassFromString("XCTestCase") == nil else { return }
        started = true
        Task { @MainActor in
            var seq = 0
            while true {
                try? await Task.sleep(for: .seconds(5))
                seq += 1
                var lines: [String] = []
                for scene in UIApplication.shared.connectedScenes {
                    guard let windowScene = scene as? UIWindowScene else { continue }
                    for window in windowScene.windows { collect(window.layer, into: &lines) }
                }
                NSLog("FENNEC_IDLE_PROBE seq=%d animating_layers=%d", seq, lines.count)
                for line in lines.prefix(40) { NSLog("FENNEC_IDLE_PROBE seq=%d %@", seq, line) }
            }
        }
    }

    private static func collect(_ layer: CALayer, into lines: inout [String]) {
        if let keys = layer.animationKeys(), !keys.isEmpty {
            let view = layer.delegate as? UIView
            let owner = view.map { String(describing: type(of: $0)) } ?? String(describing: type(of: layer))
            let animations = keys.map { key -> String in
                let animation = layer.animation(forKey: key)
                let repeats = animation?.repeatCount ?? 0
                return "\(key)[repeat=\(repeats == .infinity ? "inf" : String(repeats)) dur=\(animation?.duration ?? 0)]"
            }
            var ancestors: [String] = []
            var current = view
            for _ in 0..<8 {
                guard let parent = current?.superview else { break }
                ancestors.append(String(describing: type(of: parent)))
                current = parent
            }
            let id = view?.accessibilityIdentifier.map { " id=\($0)" } ?? ""
            lines.append("\(owner)\(id) hidden=\(layer.isHidden) opacity=\(layer.opacity) \(animations.joined(separator: ",")) ancestors=\(ancestors.joined(separator: "<"))")
        }
        for sublayer in layer.sublayers ?? [] { collect(sublayer, into: &lines) }
    }
}
#endif
