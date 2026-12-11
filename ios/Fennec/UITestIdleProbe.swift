import ObjectiveC
import UIKit

#if DEBUG
/// Diagnostics for XCTest's "App animations complete notification not
/// received" 60-second waits in Nightly UI tests (FEN-1251, FEN-1317). Every
/// 5 seconds it logs animating layers across all windows (including internal
/// windows such as UITextEffectsWindow), main-runloop wakeup counts, keyboard
/// lifecycle state, active first responder, and active transition coordinators,
/// so scripts/ios-idle-diag.sh can print what kept the app from going idle.
/// Read-only; runs only in Debug builds when scripts/verify-ios.sh sets the
/// simulator's global FennecUITestIdleProbe default, never in unit-test hosts.
@MainActor enum UITestIdleProbe {
    static let key = "FennecUITestIdleProbe"
    private static var started = false
    private static var rlTimers = 0
    private static var rlSources = 0
    private static var rlWaiting = 0
    private static var lastKeyboardEvent = "none"

    static func startIfRequested() {
        guard !started, UserDefaults.standard.bool(forKey: key), NSClassFromString("XCTestCase") == nil else { return }
        started = true
        installRunLoopObserver()
        installKeyboardObservers()
        Task { @MainActor in
            var seq = 0
            while true {
                try? await Task.sleep(for: .seconds(5))
                seq += 1
                let timers = rlTimers; let sources = rlSources; let waiting = rlWaiting
                rlTimers = 0; rlSources = 0; rlWaiting = 0

                let allWindows = fetchAllWindows()
                var lines: [String] = []
                var transitions: [String] = []
                var responders: [String] = []
                var windowNames: [String] = []
                for window in allWindows {
                    let wName = String(describing: type(of: window))
                    windowNames.append("\(wName)(h=\(window.isHidden ? 1 : 0))")
                    collect(window.layer, windowName: wName, into: &lines)
                    if let root = window.rootViewController { collectTransitions(root, into: &transitions) }
                    collectFirstResponder(window, into: &responders)
                }
                NSLog("FENNEC_IDLE_PROBE seq=%d animating_layers=%d rl_t=%d rl_s=%d rl_w=%d kb=%@ wins=[%@] fr=[%@] trans=[%@]",
                      seq, lines.count, timers, sources, waiting, lastKeyboardEvent,
                      windowNames.joined(separator: ","),
                      responders.joined(separator: ","),
                      transitions.joined(separator: ","))
                for line in lines.prefix(40) { NSLog("FENNEC_IDLE_PROBE seq=%d %@", seq, line) }
            }
        }
    }

    private static func installRunLoopObserver() {
        let activities: CFRunLoopActivity = [.beforeTimers, .beforeSources, .beforeWaiting]
        if let obs = CFRunLoopObserverCreateWithHandler(kCFAllocatorDefault, activities.rawValue, true, 0, { _, activity in
            if activity.contains(.beforeTimers) { MainActor.assumeIsolated { rlTimers += 1 } }
            if activity.contains(.beforeSources) { MainActor.assumeIsolated { rlSources += 1 } }
            if activity.contains(.beforeWaiting) { MainActor.assumeIsolated { rlWaiting += 1 } }
        }) {
            CFRunLoopAddObserver(CFRunLoopGetMain(), obs, .commonModes)
        }
    }

    private static func installKeyboardObservers() {
        let nc = NotificationCenter.default
        let names: [(Notification.Name, String)] = [
            (UIResponder.keyboardWillShowNotification, "willShow"),
            (UIResponder.keyboardDidShowNotification, "didShow"),
            (UIResponder.keyboardWillHideNotification, "willHide"),
            (UIResponder.keyboardDidHideNotification, "didHide"),
        ]
        for (name, label) in names {
            nc.addObserver(forName: name, object: nil, queue: .main) { _ in
                MainActor.assumeIsolated { lastKeyboardEvent = "\(label)@\(Int(Date().timeIntervalSince1970) % 10000)" }
            }
        }
    }

    private static func fetchAllWindows() -> [UIWindow] {
        let sel = NSSelectorFromString("_allWindowsIncludingInternalWindows:onlyVisibleWindows:")
        if let method = class_getClassMethod(UIWindow.self, sel) {
            typealias Fn = @convention(c) (AnyClass, Selector, ObjCBool, ObjCBool) -> Unmanaged<NSArray>?
            let fn = unsafeBitCast(method_getImplementation(method), to: Fn.self)
            if let arr = fn(UIWindow.self, sel, true, false)?.takeUnretainedValue() as? [UIWindow] {
                return arr
            }
        }
        var result: [UIWindow] = []
        for scene in UIApplication.shared.connectedScenes {
            guard let windowScene = scene as? UIWindowScene else { continue }
            result.append(contentsOf: windowScene.windows)
        }
        return result
    }

    private static func collectTransitions(_ vc: UIViewController, into out: inout [String]) {
        if let tc = vc.transitionCoordinator {
            out.append("\(type(of: vc))(anim=\(tc.isAnimated),inter=\(tc.isInteractive))")
        }
        for child in vc.children { collectTransitions(child, into: &out) }
        if let presented = vc.presentedViewController { collectTransitions(presented, into: &out) }
    }

    private static func collectFirstResponder(_ view: UIView, into out: inout [String]) {
        if view.isFirstResponder {
            let id = view.accessibilityIdentifier ?? ""
            out.append("\(type(of: view))(\(id))")
        }
        for sub in view.subviews { collectFirstResponder(sub, into: &out) }
    }

    private static func collect(_ layer: CALayer, windowName: String, into lines: inout [String]) {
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
            lines.append("win=\(windowName) \(owner)\(id) hidden=\(layer.isHidden) opacity=\(layer.opacity) \(animations.joined(separator: ",")) ancestors=\(ancestors.joined(separator: "<"))")
        }
        for sublayer in layer.sublayers ?? [] { collect(sublayer, windowName: windowName, into: &lines) }
    }
}
#endif
