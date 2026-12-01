import SwiftUI
import WebKit

struct RoutineIcon: View {
    var source: String?
    @State private var image: UIImage?

    var body: some View {
        Group {
            if let image {
                Image(uiImage: image).renderingMode(.template).resizable()
            } else {
                Image(systemName: "arrow.clockwise").resizable().scaledToFit().fontWeight(.light)
            }
        }
        .frame(width: 16, height: 16).foregroundStyle(.secondary)
        .accessibilityHidden(true)
        .task(id: source) { image = await RoutineIconRenderer.render(source ?? "") }
    }
}

@MainActor
private final class RoutineIconRenderer: NSObject, WKNavigationDelegate {
    private static var cache: [String: UIImage] = [:]
    private var finished: (() -> Void)?

    static func render(_ source: String) async -> UIImage? {
        guard !source.isEmpty else { return nil }
        if let cached = cache[source] { return cached }
        guard let window = UIApplication.shared.connectedScenes.compactMap({ $0 as? UIWindowScene })
            .flatMap(\.windows).first(where: \.isKeyWindow) else { return nil }
        let renderer = RoutineIconRenderer()
        let configuration = WKWebViewConfiguration()
        configuration.defaultWebpagePreferences.allowsContentJavaScript = false
        configuration.websiteDataStore = .nonPersistent()
        let web = WKWebView(frame: CGRect(x: -48, y: 0, width: 24, height: 24), configuration: configuration)
        web.navigationDelegate = renderer
        web.isOpaque = false
        web.backgroundColor = .clear
        web.scrollView.backgroundColor = .clear
        web.scrollView.isScrollEnabled = false
        web.isUserInteractionEnabled = false
        window.addSubview(web)
        defer { web.stopLoading(); web.removeFromSuperview() }
        await withCheckedContinuation { (continuation: CheckedContinuation<Void, Never>) in
            var resumed = false
            let finish = {
                guard !resumed else { return }
                resumed = true
                continuation.resume()
            }
            renderer.finished = finish
            web.loadHTMLString("<meta name='viewport' content='width=device-width,initial-scale=1'><meta http-equiv='Content-Security-Policy' content=\"default-src 'none'; style-src 'unsafe-inline'\"><style>body{margin:0;color:black}svg{width:24px;height:24px}</style>" + source, baseURL: nil)
            Task { try? await Task.sleep(for: .seconds(5)); finish() }
        }
        guard !Task.isCancelled else { return nil }
        let snapshot = WKSnapshotConfiguration()
        snapshot.rect = CGRect(x: 0, y: 0, width: 24, height: 24)
        let image = try? await web.takeSnapshot(configuration: snapshot)
        if let image {
            if cache.count >= 128 { cache.removeAll() }
            cache[source] = image
        }
        return image
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) { finished?() }
    func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) { finished?() }
    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) { finished?() }
}
