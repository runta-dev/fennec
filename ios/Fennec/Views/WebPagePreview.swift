import SwiftUI
import UIKit
import WebKit

/// A web page from the cloud computer, full screen. It runs in a
/// non-persistent web view and can't navigate away from itself; links open
/// in Safari instead.
struct WebPagePreview: View {
    var url: URL
    var title: String
    var onClose: () -> Void

    var body: some View {
        NavigationStack {
            WebPageView(url: url)
                .ignoresSafeArea(edges: .bottom)
                .navigationTitle(title)
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .topBarTrailing) {
                        Button(action: onClose) { Image(systemName: "xmark").regularIconWeight() }
                            .accessibilityLabel(L10n.text("ui.close"))
                    }
                    ToolbarItem(placement: .topBarLeading) {
                        ShareLink(item: url) { Image(systemName: "square.and.arrow.up").regularIconWeight() }
                    }
                }
        }
    }
}

private struct WebPageView: UIViewRepresentable {
    var url: URL

    func makeCoordinator() -> WebPageNavigation { WebPageNavigation(page: url) }

    func makeUIView(context: Context) -> WKWebView {
        let view = WKWebView(frame: .zero, configuration: WebPageNavigation.configuration())
        view.navigationDelegate = context.coordinator
        view.allowsBackForwardNavigationGestures = false
        WebPageNavigation.load(view, url: url)
        return view
    }

    func updateUIView(_ view: WKWebView, context: Context) {}
}

/// Keeps a preview on its own page: the page and its subresources load,
/// any navigation elsewhere opens in Safari.
@MainActor final class WebPageNavigation: NSObject, WKNavigationDelegate {
    let page: URL
    var finished: (() -> Void)?

    init(page: URL) { self.page = page }

    static func configuration() -> WKWebViewConfiguration {
        let configuration = WKWebViewConfiguration()
        configuration.websiteDataStore = .nonPersistent()
        return configuration
    }

    static func load(_ view: WKWebView, url: URL) {
        if TextPreview.isTextFile(url: url) {
            Task {
                guard let html = await Task.detached(operation: { TextPreview.renderHTML(url: url) }).value else { return }
                view.loadHTMLString(html, baseURL: nil)
            }
            return
        }
        let rules = #"[{"trigger":{"url-filter":"^https?:"},"action":{"type":"block"}},{"trigger":{"url-filter":"^wss?:"},"action":{"type":"block"}},{"trigger":{"url-filter":"^ftp:"},"action":{"type":"block"}}]"#
        WKContentRuleListStore.default().compileContentRuleList(forIdentifier: "fennec-offline-preview-v2", encodedContentRuleList: rules) { list, error in
            if let error { NSLog("Offline preview rules: %@", error.localizedDescription) }
            guard let list else { return }
            view.configuration.userContentController.add(list)
            view.loadFileURL(url, allowingReadAccessTo: url)
        }
    }

    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction, decisionHandler: @escaping @MainActor (WKNavigationActionPolicy) -> Void) {
        guard action.targetFrame?.isMainFrame != false else { return decisionHandler(.allow) }
        let target = action.request.url
        if target?.isFileURL == true && target?.path() == page.path() || target?.scheme == "about" {
            return decisionHandler(.allow)
        }
        if let target, ["http", "https"].contains(target.scheme), action.navigationType == .linkActivated {
            UIApplication.shared.open(target)
        }
        decisionHandler(.cancel)
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) { finished?() }
    func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) { finished?() }
    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) { finished?() }
}

/// What the top of a web page looks like, for its card in the conversation.
@MainActor
enum WebPageSnapshot {
    static func render(_ url: URL, size: CGSize = CGSize(width: 390, height: 560)) async -> UIImage? {
        guard let window = UIApplication.shared.connectedScenes.compactMap({ $0 as? UIWindowScene })
            .flatMap(\.windows).first(where: \.isKeyWindow) else { return nil }
        let navigation = WebPageNavigation(page: url)
        let view = WKWebView(frame: CGRect(origin: CGPoint(x: -size.width * 2, y: 0), size: size), configuration: WebPageNavigation.configuration())
        view.navigationDelegate = navigation
        view.isUserInteractionEnabled = false
        // Laid out in the window (off screen) so WebKit actually renders it.
        window.addSubview(view)
        defer { view.removeFromSuperview() }
        await withCheckedContinuation { (done: CheckedContinuation<Void, Never>) in
            var resumed = false
            let finish = {
                guard !resumed else { return }
                resumed = true
                done.resume()
            }
            navigation.finished = finish
            WebPageNavigation.load(view, url: url)
            Task { try? await Task.sleep(for: .seconds(8)); finish() }
        }
        // Scripts that draw charts run after the load event.
        try? await Task.sleep(for: .milliseconds(400))
        let configuration = WKSnapshotConfiguration()
        configuration.rect = CGRect(origin: .zero, size: size)
        return try? await view.takeSnapshot(configuration: configuration)
    }
}

/// Renders plain text, config, source code, and unified diffs into a sandboxed,
/// selectable, monospace HTML document for in-app modal preview (FEN-900).
enum TextPreview {
    static let maxBytes = 2 * 1024 * 1024

    private static let nonTextExtensions: Set<String> = [
        "html", "htm",
        "png", "jpg", "jpeg", "gif", "webp", "bmp", "ico", "tif", "tiff", "heic", "heif",
        "pdf", "doc", "docx", "xls", "xlsx", "ppt", "pptx", "rtf", "pages", "numbers", "key",
        "odt", "ods", "odp",
        "zip", "tar", "gz", "tgz", "bz2", "xz", "7z", "rar", "dmg", "pkg", "zst",
        "mp3", "wav", "m4a", "aac", "flac", "ogg", "oga", "opus", "aiff", "aif", "wma", "mid", "midi",
        "mp4", "mov", "mkv", "webm", "avi", "m4v", "wmv", "flv", "mpeg", "mpg"
    ]

    private static let textExtensions: Set<String> = [
        "txt", "md", "markdown", "rst", "adoc", "org", "log", "out", "err", "csv", "tsv",
        "toml", "yaml", "yml", "json", "jsonl", "ndjson", "jsonc", "json5", "xml", "plist",
        "ini", "cfg", "conf", "env", "properties", "dotenv", "editorconfig", "gitignore",
        "gitattributes", "dockerignore", "npmrc", "lock",
        "diff", "patch",
        "go", "rs", "py", "pyi", "js", "mjs", "cjs", "jsx", "ts", "tsx", "mts", "cts",
        "swift", "m", "mm", "c", "h", "cc", "cpp", "cxx", "hpp", "hh", "cs", "java",
        "kt", "kts", "scala", "rb", "rake", "php", "sh", "bash", "zsh", "fish", "ps1",
        "bat", "cmd", "sql", "css", "scss", "sass", "less", "vue", "svelte", "astro",
        "lua", "zig", "nix", "proto", "graphql", "gql", "tf", "tfvars", "hcl", "ex", "exs",
        "erl", "hrl", "hs", "ml", "mli", "clj", "cljs", "el", "vim", "r", "jl", "dart",
        "groovy", "gradle", "cmake", "mk", "make", "mod", "sum", "work"
    ]

    private static let textFileNames: Set<String> = [
        "makefile", "dockerfile", "procfile", "justfile", "gemfile", "podfile", "brewfile",
        "vagrantfile", "rakefile", "readme", "license", "changelog", "authors", "notice",
        "codeowners", ".gitignore", ".env", ".editorconfig"
    ]

    static func isWebOrTextFile(url: URL, mime: String? = nil, isWebPage: Bool = false) -> Bool {
        if isWebPage { return true }
        let ext = url.pathExtension.lowercased()
        if ext == "html" || ext == "htm" { return true }
        if let mime, mime.lowercased().hasPrefix("text/html") { return true }
        return isTextFile(url: url, mime: mime)
    }

    static func isTextFile(url: URL, mime: String? = nil) -> Bool {
        let ext = url.pathExtension.lowercased()
        if nonTextExtensions.contains(ext) { return false }
        let media = (mime ?? "").split(separator: ";").first.map { $0.trimmingCharacters(in: .whitespaces).lowercased() } ?? ""
        if media == "text/html" || media == "image/svg+xml" || media == "text/svg" { return false }
        if textExtensions.contains(ext) { return true }
        if textFileNames.contains(url.lastPathComponent.lowercased()) { return true }
        if media.hasPrefix("text/")
            || ["application/json", "application/xml", "application/toml", "application/yaml",
                "application/x-yaml", "application/javascript", "application/typescript",
                "application/sql", "application/x-sh", "application/x-shellscript",
                "application/x-ndjson", "application/graphql"].contains(media)
            || media.hasSuffix("+json") || media.hasSuffix("+xml") {
            return true
        }
        return sniffUTF8(url: url)
    }

    private static func sniffUTF8(url: URL) -> Bool {
        guard let handle = try? FileHandle(forReadingFrom: url) else { return false }
        defer { try? handle.close() }
        guard let data = try? handle.read(upToCount: 8192), !data.isEmpty else { return false }
        if data.contains(0) { return false }
        if String(data: data, encoding: .utf8) != nil { return true }
        // Trim up to 3 trailing bytes in case the 8 KiB read split a multi-byte UTF-8 sequence.
        if data.count > 1 {
            for trim in 1...min(3, data.count - 1) {
                if String(data: data.dropLast(trim), encoding: .utf8) != nil { return true }
            }
        }
        return false
    }

    static func isDiffFile(url: URL, content: String) -> Bool {
        let ext = url.pathExtension.lowercased()
        if ext == "diff" || ext == "patch" { return true }
        var hasHunk = false
        var hasGit = false
        var hasOld = false
        var hasNew = false
        var count = 0
        for line in content.split(separator: "\n", omittingEmptySubsequences: false) {
            if count >= 200 { break }
            count += 1
            if line.hasPrefix("@@ ") { hasHunk = true }
            else if line.hasPrefix("diff --git ") { hasGit = true }
            else if line.hasPrefix("--- ") { hasOld = true }
            else if line.hasPrefix("+++ ") { hasNew = true }
            if hasHunk && (hasGit || (hasOld && hasNew)) { return true }
        }
        return false
    }

    private static func escapeHTML(_ text: Substring) -> String {
        var out = ""
        out.reserveCapacity(text.count)
        for ch in text {
            switch ch {
            case "&": out.append("&amp;")
            case "<": out.append("&lt;")
            case ">": out.append("&gt;")
            case "\"": out.append("&quot;")
            case "'": out.append("&#39;")
            default: out.append(ch)
            }
        }
        return out
    }

    static func renderHTML(url: URL) -> String? {
        guard let handle = try? FileHandle(forReadingFrom: url) else { return nil }
        defer { try? handle.close() }
        let totalSize = Int64((try? url.resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? 0)
        guard var data = try? handle.read(upToCount: maxBytes + 1) else { return nil }
        var truncated = false
        if data.count > maxBytes {
            data = data.prefix(maxBytes)
            truncated = true
            while let last = data.last, (last & 0xC0) == 0x80 { data.removeLast() }
            if let last = data.last, last >= 0xC0 { data.removeLast() }
        }
        let text = String(decoding: data, as: UTF8.self)
        let isDiff = isDiffFile(url: url, content: text)
        var html = """
        <!doctype html><html><head><meta charset="utf-8">
        <meta name="viewport" content="width=device-width, initial-scale=1">
        <meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline';">
        <style>
        :root{color-scheme:light dark;--bg:#FFFFFF;--fg:#1C1C1E;--muted:#6E6E73;--border:#E5E5EA;--add-bg:#E6FFEC;--add-fg:#116329;--del-bg:#FFEBE9;--del-fg:#82071E;--hunk-bg:#DDF4FF;--hunk-fg:#0550AE;--hdr-fg:#57606A;}
        @media(prefers-color-scheme:dark){:root{--bg:#161618;--fg:#E6E6EA;--muted:#8E8E96;--border:#2A2A2E;--add-bg:rgba(46,160,67,0.16);--add-fg:#7EE787;--del-bg:rgba(248,81,73,0.16);--del-fg:#FFA198;--hunk-bg:rgba(56,139,253,0.15);--hunk-fg:#79C0FF;--hdr-fg:#B4B4BC;}}
        html,body{margin:0;padding:0;background:var(--bg);color:var(--fg);font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:13px;line-height:1.55;-webkit-text-size-adjust:100%;}
        pre{margin:0;padding:14px 16px;white-space:pre;overflow-x:auto;tab-size:4;-webkit-user-select:text;user-select:text;}
        .d-line{display:block;padding:0 6px;margin:0 -6px;border-radius:3px;min-height:1.55em;}
        .d-add{background:var(--add-bg);color:var(--add-fg);}
        .d-del{background:var(--del-bg);color:var(--del-fg);}
        .d-hunk{background:var(--hunk-bg);color:var(--hunk-fg);margin-top:4px;}
        .d-hdr{color:var(--hdr-fg);font-weight:600;}
        .truncated{padding:10px 16px 18px;color:var(--muted);border-top:1px solid var(--border);font-family:-apple-system,sans-serif;font-size:12px;}
        </style></head><body><pre>
        """
        if isDiff {
            for rawLine in text.split(separator: "\n", omittingEmptySubsequences: false) {
                let line = rawLine.hasSuffix("\r") ? rawLine.dropLast() : rawLine
                let cls: String
                if line.hasPrefix("+++ ") || line.hasPrefix("--- ") || line.hasPrefix("diff --git ")
                    || line.hasPrefix("index ") || line.hasPrefix("new file mode ")
                    || line.hasPrefix("deleted file mode ") || line.hasPrefix("rename from ")
                    || line.hasPrefix("rename to ") {
                    cls = "d-line d-hdr"
                } else if line.hasPrefix("@@ ") {
                    cls = "d-line d-hunk"
                } else if line.hasPrefix("+") {
                    cls = "d-line d-add"
                } else if line.hasPrefix("-") {
                    cls = "d-line d-del"
                } else {
                    cls = "d-line"
                }
                html.append("<span class=\"\(cls)\">\(escapeHTML(line))</span>\n")
            }
        } else {
            html.append(escapeHTML(text[...]))
        }
        html.append("</pre>")
        if truncated {
            let shown = ByteCountFormatter.string(fromByteCount: Int64(maxBytes), countStyle: .file)
            let total = ByteCountFormatter.string(fromByteCount: totalSize, countStyle: .file)
            html.append("<div class=\"truncated\">Showing first \(shown) of \(total)</div>")
        }
        html.append("</body></html>")
        return html
    }
}
