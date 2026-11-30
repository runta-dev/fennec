import SwiftUI
import WebKit

/// A ```mermaid fence drawn as its diagram (FEN-264). iOS has no native
/// Mermaid or SVG renderer, so one offscreen WKWebView runs the bundled
/// mermaid.js (`Vendor/mermaid/mermaid.html`) and hands back a PNG; the
/// conversation shows that image, never a live web view. Results are kept per
/// source and appearance, since replies don't change once written. A fence
/// that doesn't draw (a typo, or the half a streaming reply has sent so far)
/// stays an ordinary code block.
struct MermaidBlock: View {
    var source: String
    @Environment(\.colorScheme) private var scheme
    @State private var drawn: MermaidRenderer.Drawn?
    @State private var failedKey: MermaidRenderer.Key?

    var body: some View {
        let key = MermaidRenderer.Key(source: source, dark: scheme == .dark)
        let current = drawn?.key == key ? drawn : MermaidRenderer.shared.cached(key)
        Group {
            if let current {
                Image(uiImage: current.image)
                    .resizable()
                    .aspectRatio(current.size, contentMode: .fit)
                    .frame(maxWidth: current.size.width)
                    .padding(12)
                    .frame(maxWidth: .infinity)
                    .background(Theme.surface2, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                    .accessibilityLabel("Mermaid diagram")
            } else if failedKey == key {
                CodeBlock(code: source)
            } else {
                // Drawing takes a moment the first time (mermaid.js loads once).
                ProgressView()
                    .frame(maxWidth: .infinity, minHeight: 120)
                    .background(Theme.surface2, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
            }
        }
        .task(id: key) {
            if current?.key == key { return }
            if let value = await MermaidRenderer.shared.draw(key) {
                drawn = value
            } else {
                failedKey = key
            }
        }
    }
}

/// Code as Markdown shows it: monospaced, scrolling sideways so lines keep their shape.
struct CodeBlock: View {
    var code: String

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            Text(code).font(.system(size: 13, design: .monospaced)).fixedSize().padding(12)
        }
        .background(Theme.surface2, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
    }
}

@MainActor
final class MermaidRenderer {
    static let shared = MermaidRenderer()

    struct Key: Hashable {
        var source: String
        var dark: Bool
    }

    struct Drawn {
        var key: Key
        var image: UIImage
        /// Layout size in points; the PNG has `scale` times as many pixels.
        var size: CGSize
    }

    /// Pixels per point of the PNG, and the longest side it may have.
    private let scale = 3
    private let maxSide = 4096

    private var cache: [Key: Drawn] = [:]
    private var failed: Set<Key> = []
    private var inFlight: [Key: Task<Drawn?, Never>] = [:]
    private var page: Task<WKWebView?, Never>?
    private var loader: PageLoader?

    func cached(_ key: Key) -> Drawn? { cache[key] }

    func draw(_ key: Key) async -> Drawn? {
        if let drawn = cache[key] { return drawn }
        if failed.contains(key) { return nil }
        if let task = inFlight[key] { return await task.value }
        let task = Task { await self.render(key) }
        inFlight[key] = task
        let drawn = await task.value
        inFlight[key] = nil
        if let drawn {
            if cache.count > 200 { cache.removeAll() }
            cache[key] = drawn
        }
        return drawn
    }

    private func render(_ key: Key) async -> Drawn? {
        // Without the page nothing was tried, so the source isn't marked failed.
        guard let web = await loadedPage() else { return nil }
        let drawn = await render(key, in: web)
        if drawn == nil { failed.insert(key) }
        return drawn
    }

    private func render(_ key: Key, in web: WKWebView) async -> Drawn? {
        let value: Any?
        do {
            value = try await web.callAsyncJavaScript(
                "return await fennecMermaid(source, dark, scale, maxSide)",
                arguments: ["source": key.source, "dark": key.dark, "scale": scale, "maxSide": maxSide],
                contentWorld: .page)
        } catch {
            return nil
        }
        guard let result = value as? [String: Any],
              let png = (result["png"] as? String).flatMap({ Data(base64Encoded: $0) }),
              let image = UIImage(data: png),
              let width = (result["width"] as? NSNumber)?.doubleValue,
              let height = (result["height"] as? NSNumber)?.doubleValue,
              width > 0, height > 0
        else { return nil }
        return Drawn(key: key, image: image, size: CGSize(width: width, height: height))
    }

    private func loadedPage() async -> WKWebView? {
        if let page { return await page.value }
        let task = Task { await self.load() }
        page = task
        let web = await task.value
        if web == nil { page = nil }
        return web
    }

    private func load() async -> WKWebView? {
        guard let url = Bundle.main.url(forResource: "mermaid", withExtension: "html") else { return nil }
        let configuration = WKWebViewConfiguration()
        configuration.websiteDataStore = .nonPersistent()
        let web = WKWebView(frame: CGRect(x: 0, y: 0, width: 1024, height: 768), configuration: configuration)
        let loaded = await withCheckedContinuation { (done: CheckedContinuation<Bool, Never>) in
            let loader = PageLoader(done: done) { [weak self] in
                // iOS may end the web content process in the background; load again next time.
                self?.page = nil
            }
            self.loader = loader
            web.navigationDelegate = loader
            web.loadFileURL(url, allowingReadAccessTo: url.deletingLastPathComponent())
        }
        return loaded ? web : nil
    }
}

@MainActor
private final class PageLoader: NSObject, WKNavigationDelegate {
    private var done: CheckedContinuation<Bool, Never>?
    private let terminated: @MainActor () -> Void

    init(done: CheckedContinuation<Bool, Never>, terminated: @escaping @MainActor () -> Void) {
        self.done = done
        self.terminated = terminated
    }

    private func finish(_ ok: Bool) {
        done?.resume(returning: ok)
        done = nil
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) { finish(true) }
    func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) { finish(false) }
    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) { finish(false) }
    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
        finish(false)
        terminated()
    }
}
