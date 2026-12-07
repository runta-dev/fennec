import AppKit
import WebKit

final class PlanPaymentWindow: NSObject, WKNavigationDelegate, WKUIDelegate, NSWindowDelegate {
    private var window: NSWindow?
    private var browser: WKWebView?
    private var address: NSTextField?
    private var checkoutURL: URL?
    var onReturn: ((Bool) -> Void)?
    var onClose: (() -> Void)?
    var returnOrigin = ""

    func open(_ url: URL) {
        guard url.scheme == "https", url.host == "checkout.stripe.com", url.user == nil else { return }
        finish()
        checkoutURL = url
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 520, height: 760), styleMask: [.titled, .closable, .resizable], backing: .buffered, defer: false)
        window.title = "Fennec · Stripe"
        window.isReleasedWhenClosed = false
        window.delegate = self
        let configuration = WKWebViewConfiguration()
        configuration.websiteDataStore = .nonPersistent()
        let browser = WKWebView(frame: .zero, configuration: configuration)
        browser.navigationDelegate = self
        browser.uiDelegate = self
        let address = NSTextField(labelWithString: "checkout.stripe.com")
        address.font = .systemFont(ofSize: 12)
        address.textColor = .secondaryLabelColor
        address.alignment = .center
        let content = NSView()
        window.contentView = content
        for view in [address, browser] as [NSView] { view.translatesAutoresizingMaskIntoConstraints = false; content.addSubview(view) }
        NSLayoutConstraint.activate([
            address.topAnchor.constraint(equalTo: content.topAnchor), address.leadingAnchor.constraint(equalTo: content.leadingAnchor),
            address.trailingAnchor.constraint(equalTo: content.trailingAnchor), address.heightAnchor.constraint(equalToConstant: 30),
            browser.topAnchor.constraint(equalTo: address.bottomAnchor), browser.leadingAnchor.constraint(equalTo: content.leadingAnchor),
            browser.trailingAnchor.constraint(equalTo: content.trailingAnchor), browser.bottomAnchor.constraint(equalTo: content.bottomAnchor)
        ])
        self.window = window; self.browser = browser; self.address = address
        browser.load(URLRequest(url: url))
        window.center(); show()
    }

    func show() {
        if window == nil, let url = checkoutURL { open(url); return }
        NSApp.activate(ignoringOtherApps: true); window?.makeKeyAndOrderFront(nil)
    }
    func finish() { window?.delegate = nil; window?.close(); window = nil; browser = nil; address = nil; checkoutURL = nil }
    func windowWillClose(_ notification: Notification) { window = nil; browser = nil; address = nil; onClose?() }
    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction, decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        guard let url = action.request.url else { decisionHandler(.cancel); return }
        if action.targetFrame?.isMainFrame == true, url.scheme == "https", let origin = URL(string: returnOrigin), url.host == origin.host, url.port == origin.port, url.path == "/billing",
           let outcome = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems?.first(where: { $0.name == "fennec_checkout" })?.value,
           ["success", "cancel"].contains(outcome) {
            decisionHandler(.cancel)
            finish(); onReturn?(outcome == "cancel"); return
        }
        guard url.scheme == "https" || url.absoluteString == "about:blank" else { decisionHandler(.cancel); return }
        if action.targetFrame?.isMainFrame == true { address?.stringValue = url.host ?? "" }
        decisionHandler(.allow)
    }
    func webView(_ webView: WKWebView, createWebViewWith configuration: WKWebViewConfiguration, for action: WKNavigationAction, windowFeatures: WKWindowFeatures) -> WKWebView? {
        if action.targetFrame == nil, action.request.url?.scheme == "https" {
            webView.load(action.request)
        }
        return nil
    }
}

// Opens upstream licenses of integrated projects on GitHub, and shows the
// third-party notices bundled in Contents/Resources/licenses. Each bundled
// document opens in its own window with a WKWebView, whose web content
// process renders it without blocking the menu-bar UI. Only the documents named here can be opened.
final class LicenseViewer: NSObject, WKNavigationDelegate, NSWindowDelegate {
    private struct Document {
        let file: String
        let titleKey: String
    }
    private static let documents: [String: Document] = [
        "fennec": Document(file: "THIRD_PARTY_NOTICES.md", titleKey: "ui.third_party_notices"),
    ]
    // Open-source projects Fennec integrates. Each opens the project's own
    // LICENSE on GitHub (default branch) in the browser, so the text shown is
    // always upstream's rather than a copy pinned in the app.
    private static let upstreamLicenses: [String: URL] = [
        "magpie": URL(string: "https://github.com/yetone/magpie/blob/main/LICENSE")!,
        "herdr-app": URL(string: "https://github.com/herdrdev/herdr-app/blob/master/LICENSE")!,
        "herdr-core": URL(string: "https://github.com/herdrdev/herdr-core/blob/master/LICENSE")!,
        "ghostty": URL(string: "https://github.com/ghostty-org/ghostty/blob/main/LICENSE")!,
        "xterm": URL(string: "https://github.com/xtermjs/xterm.js/blob/master/LICENSE")!,
        "codex": URL(string: "https://github.com/openai/codex/blob/main/LICENSE")!,
    ]
    private var windows: [String: NSWindow] = [:]

    static func directory() -> URL? {
        Bundle.main.resourceURL?.appendingPathComponent("licenses", isDirectory: true)
    }

    /// Opens (or brings forward) one bundled notice. Answers false when the
    /// name is unknown or the file is not in this bundle.
    @discardableResult
    func open(_ name: String, language: String) -> Bool {
        if let url = Self.upstreamLicenses[name] {
            return NSWorkspace.shared.open(url)
        }
        guard let document = Self.documents[name], let directory = Self.directory() else { return false }
        let url = directory.appendingPathComponent(document.file)
        guard FileManager.default.isReadableFile(atPath: url.path) else { return false }
        let title = L10n.text(document.titleKey, language: language)
        if let window = windows[name] {
            window.title = title
            show(window)
            return true
        }
        let configuration = WKWebViewConfiguration()
        configuration.websiteDataStore = .nonPersistent()
        let web = WKWebView(frame: NSRect(x: 0, y: 0, width: 760, height: 640), configuration: configuration)
        web.navigationDelegate = self
        if url.pathExtension == "html" {
            web.loadFileURL(url, allowingReadAccessTo: directory)
        } else {
            // Plain text and Markdown are shown verbatim.
            guard let data = try? Data(contentsOf: url) else { return false }
            web.load(data, mimeType: "text/plain", characterEncodingName: "utf-8", baseURL: url)
        }
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 760, height: 640),
                              styleMask: [.titled, .closable, .miniaturizable, .resizable],
                              backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.title = title
        window.contentView = web
        window.minSize = NSSize(width: 420, height: 320)
        window.delegate = self
        window.center()
        windows[name] = window
        show(window)
        return true
    }

    private func show(_ window: NSWindow) {
        NSApp.activate(ignoringOtherApps: true)
        window.makeKeyAndOrderFront(nil)
    }

    func windowWillClose(_ notification: Notification) {
        guard let window = notification.object as? NSWindow else { return }
        windows = windows.filter { $0.value !== window }
    }

    // The notices stay local: in-page anchors and the bundled files load in
    // place, project homepages open in the default browser, and nothing else
    // navigates.
    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction, decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        guard let url = action.request.url else { decisionHandler(.cancel); return }
        if url.isFileURL, let directory = Self.directory(), url.standardizedFileURL.path.hasPrefix(directory.standardizedFileURL.path + "/") {
            decisionHandler(.allow)
            return
        }
        if url.scheme == "about" {
            decisionHandler(.allow)
            return
        }
        if action.navigationType == .linkActivated, url.scheme == "https" || url.scheme == "http" {
            NSWorkspace.shared.open(url)
        }
        decisionHandler(.cancel)
    }
}
