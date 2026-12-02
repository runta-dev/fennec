import SwiftUI
import WebKit

struct RoutineIcon: View {
    var source: String?
    var fallback = "arrow.clockwise"
    @State private var image: UIImage?

    var body: some View {
        Group {
            if let image {
                Image(uiImage: image).renderingMode(.template).resizable()
            } else {
                Image(systemName: fallback).resizable().scaledToFit().fontWeight(.light)
            }
        }
        .frame(width: 16, height: 16).foregroundStyle(.secondary)
        .accessibilityHidden(true)
        .task(id: source) { image = await RoutineIconRenderer.render(source ?? "") }
    }
}

@MainActor
final class RoutineIconRenderer: NSObject, WKNavigationDelegate {
    private static var cache: [String: UIImage] = [:]
    private var finished: (() -> Void)?

    static func render(_ source: String) async -> UIImage? {
        guard !source.isEmpty else { return nil }
        if let cached = cache[source] { return cached }
        let renderer = RoutineIconRenderer()
        let configuration = WKWebViewConfiguration()
        configuration.websiteDataStore = .nonPersistent()
        let web = WKWebView(frame: CGRect(x: 0, y: 0, width: 24, height: 24), configuration: configuration)
        web.navigationDelegate = renderer
        web.isOpaque = false
        web.backgroundColor = .clear
        web.scrollView.backgroundColor = .clear
        web.scrollView.isScrollEnabled = false
        web.isUserInteractionEnabled = false
        defer { web.stopLoading() }
        await withCheckedContinuation { (continuation: CheckedContinuation<Void, Never>) in
            var resumed = false
            let finish = {
                guard !resumed else { return }
                resumed = true
                continuation.resume()
            }
            renderer.finished = finish
            web.loadHTMLString("<meta http-equiv='Content-Security-Policy' content=\"default-src 'none'; img-src data:\"><body></body>", baseURL: nil)
            Task { try? await Task.sleep(for: .seconds(5)); finish() }
        }
        guard !Task.isCancelled else { return nil }
        let value = try? await web.callAsyncJavaScript("""
            return await new Promise(resolve => {
                const image = new Image();
                const timeout = setTimeout(() => resolve(null), 3000);
                image.onerror = () => { clearTimeout(timeout); resolve(null); };
                image.onload = () => {
                    clearTimeout(timeout);
                    try {
                        const canvas = document.createElement('canvas');
                        canvas.width = canvas.height = 72;
                        canvas.getContext('2d').drawImage(image, 0, 0, 72, 72);
                        resolve(canvas.toDataURL('image/png').split(',')[1]);
                    } catch { resolve(null); }
                };
                const svg = new DOMParser().parseFromString(source, 'image/svg+xml').documentElement;
                svg.setAttribute('width', '72');
                svg.setAttribute('height', '72');
                image.src = 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(new XMLSerializer().serializeToString(svg));
            });
            """, arguments: ["source": source], contentWorld: .defaultClient)
        let image = (value as? String).flatMap { Data(base64Encoded: $0) }.flatMap { UIImage(data: $0) }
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
