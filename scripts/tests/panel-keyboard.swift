import AppKit
import WebKit

final class KeyboardProbe: NSObject, WKScriptMessageHandler {
    var messages: [String] = []
    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
        if let action = message.body as? String { messages.append(action) }
    }
}

func pump(_ duration: TimeInterval = 0.15) {
    let deadline = Date().addingTimeInterval(duration)
    while Date() < deadline {
        if let event = NSApp.nextEvent(matching: .any, until: Date().addingTimeInterval(0.01), inMode: .default, dequeue: true) {
            NSApp.sendEvent(event)
        }
        RunLoop.main.run(until: Date().addingTimeInterval(0.001))
    }
}

@discardableResult func evaluate(_ web: WKWebView, _ source: String) -> Any? {
    var finished = false
    var value: Any?
    var failure: Error?
    web.evaluateJavaScript(source) { result, error in
        value = result; failure = error; finished = true
    }
    let deadline = Date().addingTimeInterval(10)
    while !finished && Date() < deadline { pump(0.01) }
    precondition(finished && failure == nil, "JavaScript failed: \(String(describing: failure))")
    return value
}

func press(_ window: NSWindow, _ code: UInt16, _ text: String, shift: Bool = false) {
    for type in [NSEvent.EventType.keyDown, .keyUp] {
        let event = NSEvent.keyEvent(with: type, location: .zero, modifierFlags: shift ? [.shift] : [],
            timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: window.windowNumber,
            context: nil, characters: text, charactersIgnoringModifiers: text, isARepeat: false, keyCode: code)!
        window.sendEvent(event)
        pump()
    }
}

func snapshot(_ web: WKWebView, _ path: String) {
    var finished = false
    web.takeSnapshot(with: nil) { image, error in
        precondition(error == nil && image != nil)
        let bitmap = NSBitmapImageRep(data: image!.tiffRepresentation!)!
        try! bitmap.representation(using: .png, properties: [:])!.write(to: URL(fileURLWithPath: path))
        finished = true
    }
    let deadline = Date().addingTimeInterval(10)
    while !finished && Date() < deadline { pump(0.02) }
    precondition(finished)
}

let app = NSApplication.shared
setbuf(stdout, nil)
let active = CommandLine.arguments.contains("--active")
precondition(!active || ProcessInfo.processInfo.environment["FENNEC_TEST_MODE"] == "1", "Active tests require an isolated test machine")
app.setActivationPolicy(active ? .accessory : .prohibited)
app.finishLaunching()
let foreground = NSWorkspace.shared.frontmostApplication?.processIdentifier
let probe = KeyboardProbe()
let configuration = WKWebViewConfiguration()
configuration.preferences.tabFocusesLinks = true
configuration.websiteDataStore = .nonPersistent()
configuration.userContentController.add(probe, name: "keyboardProbe")
configuration.userContentController.addUserScript(WKUserScript(source:
    "(()=>{const native=window.webkit.messageHandlers.keyboardProbe;addEventListener('DOMContentLoaded',()=>{const original=window.webkit.messageHandlers.fennec.postMessage;window.webkit.messageHandlers.fennec.postMessage=action=>{native.postMessage(action);original(action);};});})();",
    injectionTime: .atDocumentStart, forMainFrameOnly: true))
let web = WKWebView(frame: NSRect(x: 0, y: 0, width: 480, height: 510), configuration: configuration)
let window = NSWindow(contentRect: web.frame, styleMask: [.titled], backing: .buffered, defer: false)
window.contentView = web
window.orderBack(nil)
window.makeKey()
window.makeFirstResponder(web)
if active { app.activate(ignoringOtherApps: true); window.makeKeyAndOrderFront(nil) }
web.load(URLRequest(url: URL(string: CommandLine.arguments[1])!))
let deadline = Date().addingTimeInterval(20)
while Date() < deadline {
    pump()
    if evaluate(web, "document.readyState === 'complete' && typeof tab === 'function'") as? Bool == true { break }
}
pump(1)
let output = CommandLine.arguments[2]
try! FileManager.default.createDirectory(atPath: output, withIntermediateDirectories: true)
let before = CommandLine.arguments.contains("--before")
evaluate(web, "tab('preferences'); document.querySelector('#settings').focus();")
press(window, 48, "\t")
let first = evaluate(web, "document.activeElement.id || document.activeElement.dataset.tab || document.activeElement.className")
print("Tab from Settings: \(String(describing: first))")
precondition(first as? String == "agents", "Tab follows header controls into navigation")
press(window, 48, "\t", shift: true)
precondition(evaluate(web, "document.activeElement.id") as? String == "settings", "Shift-Tab must return to Settings")
snapshot(web, output + "/settings-focus.png")
print("Focus style: \(String(describing: evaluate(web, "[document.hasFocus(), document.activeElement.id, document.documentElement.dataset.keyboard, document.activeElement.matches(':focus'), document.activeElement.matches(':focus-visible'), getComputedStyle(document.activeElement).outlineWidth, document.styleSheets.length]")))")
if !before {
    precondition(evaluate(web, "getComputedStyle(document.activeElement).outlineWidth") as? String == "1px")
    precondition(evaluate(web, "getComputedStyle(document.activeElement).boxShadow") as? String == "none")
}
evaluate(web, "tab('agents'); document.querySelector('#settings').focus();")
press(window, 36, "\r")
precondition(evaluate(web, "document.querySelector('#preferences').hidden") as? Bool == false, "Enter activates Settings")
evaluate(web, "document.querySelector('[data-tab=agents]').focus();")
press(window, 49, " ")
precondition(evaluate(web, "document.querySelector('#agents').hidden") as? Bool == false, "Space activates Agents")
evaluate(web, "tab('preferences'); document.querySelector('#language').parentElement.querySelector('button').focus();")
press(window, 36, "\r")
precondition(evaluate(web, "currentMenu !== null") as? Bool == true, "Enter opens language menu")
let menuCount = probe.messages.filter { $0 == "close-panel" }.count
snapshot(web, output + "/language-menu.png")
press(window, 53, "\u{1b}")
precondition(evaluate(web, "currentMenu === null && document.activeElement.classList.contains('choice-trigger')") as? Bool == true, "Escape closes menu and restores trigger")
precondition(probe.messages.filter { $0 == "close-panel" }.count == menuCount, "Menu Escape must not close panel")
press(window, 49, " ")
precondition(evaluate(web, "currentMenu !== null") as? Bool == true, "Space opens language menu")
press(window, 125, "\u{f701}")
press(window, 36, "\r")
precondition(evaluate(web, "currentMenu === null") as? Bool == true, "Arrow and Enter choose a language")
press(window, 36, "\r")
press(window, 48, "\t")
precondition(evaluate(web, "currentMenu === null") as? Bool == true, "Tab closes menu and continues navigation")
evaluate(web, "document.querySelector('#settings').focus();")
let count = probe.messages.filter { $0 == "close-panel" }.count
press(window, 53, "\u{1b}")
if !before { precondition(probe.messages.filter { $0 == "close-panel" }.count == count + 1, "Escape closes panel") }
evaluate(web, "document.querySelector('#get-ios-app').click();")
pump(0.4)
let dialogCount = probe.messages.filter { $0 == "close-panel" }.count
press(window, 53, "\u{1b}")
precondition(evaluate(web, "document.querySelector('dialog[open]') === null") as? Bool == true, "Escape closes dialog")
precondition(probe.messages.filter { $0 == "close-panel" }.count == dialogCount, "Dialog Escape must not close panel")
evaluate(web, "document.querySelector('#settings').focus();")
press(window, 48, "\t")
let rect = evaluate(web, "(()=>{const rect=document.querySelector('#settings').getBoundingClientRect();return [rect.x+rect.width/2,rect.y+rect.height/2];})()") as! [Double]
let mousePoint = NSPoint(x: rect[0], y: Double(web.bounds.height) - rect[1])
for type in [NSEvent.EventType.leftMouseDown, .leftMouseUp] {
    window.sendEvent(NSEvent.mouseEvent(with: type, location: mousePoint, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
        windowNumber: window.windowNumber, context: nil, eventNumber: 0, clickCount: 1, pressure: 1)!)
    pump()
}
if !before { precondition(evaluate(web, "document.documentElement.dataset.keyboard === undefined && getComputedStyle(document.querySelector('#settings')).outlineStyle === 'none'") as? Bool == true, "Mouse hides keyboard ring") }
window.orderOut(nil)
precondition(active || NSWorkspace.shared.frontmostApplication?.processIdentifier == foreground, "Foreground application must remain unchanged")
print("PASS panel real NSEvent Tab, Shift-Tab, Enter, Space, Escape and focus style")
