use super::*;
#[cfg(target_os = "macos")]
use std::cell::{Cell, RefCell};
use std::path::PathBuf;
use std::rc::Rc;

fn reference(url: &str) -> Option<(String, String)> {
    let path = url.strip_prefix("fennec-preview://")
        .or_else(|| url.strip_prefix("http://localhost:47823/p/"))
        .or_else(|| url.strip_prefix("http://127.0.0.1:47823/p/"))?;
    let (session, reference) = path.split_once('/')?;
    if !(3..=40).contains(&session.len()) || !session.bytes().all(|byte| byte.is_ascii_lowercase() || byte.is_ascii_digit() || byte == b'-')
        || reference.len() != 35 || !reference.starts_with("pv_") || !reference[3..].bytes().all(|byte| byte.is_ascii_digit() || (b'a'..=b'f').contains(&byte)) { return None; }
    Some((session.to_owned(), reference.to_owned()))
}

#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub(super) struct PreviewMeta {
    pub(super) name: String,
    pub(super) mime: String,
    pub(super) kind: String,
    pub(super) size: u64,
}

fn parse_preview_meta(state: &serde_json::Value) -> Option<PreviewMeta> {
    let meta = &state["metadata"];
    if meta["ref"].as_str().unwrap_or_default().is_empty() {
        return None;
    }
    Some(PreviewMeta {
        name: meta["name"].as_str().unwrap_or_default().to_owned(),
        mime: meta["mime"].as_str().unwrap_or_default().to_owned(),
        kind: meta["kind"].as_str().unwrap_or_default().to_owned(),
        size: meta["size"].as_u64().unwrap_or(0),
    })
}

const MAX_TEXT_PREVIEW_BYTES: usize = 2 * 1024 * 1024;

fn is_html_path(path: &std::path::Path) -> bool {
    path.extension()
        .and_then(|e| e.to_str())
        .is_some_and(|e| matches!(e.to_ascii_lowercase().as_str(), "html" | "htm"))
}

fn is_text_preview(path: &std::path::Path, mime: &str) -> bool {
    if is_html_path(path) {
        return false;
    }
    let media = mime
        .split(';')
        .next()
        .unwrap_or("")
        .trim()
        .to_ascii_lowercase();
    if media == "text/html" || media == "image/svg+xml" || media == "text/svg" {
        return false;
    }
    if let Some(ext) = path.extension().and_then(|e| e.to_str()).map(|e| e.to_ascii_lowercase()) {
        match ext.as_str() {
            "png" | "jpg" | "jpeg" | "gif" | "webp" | "bmp" | "ico" | "tif" | "tiff" | "heic" | "heif"
            | "pdf" | "doc" | "docx" | "xls" | "xlsx" | "ppt" | "pptx" | "rtf" | "pages" | "numbers" | "key"
            | "odt" | "ods" | "odp"
            | "zip" | "tar" | "gz" | "tgz" | "bz2" | "xz" | "7z" | "rar" | "dmg" | "pkg" | "zst"
            | "mp3" | "wav" | "m4a" | "aac" | "flac" | "ogg" | "oga" | "opus" | "aiff" | "aif" | "wma" | "mid" | "midi"
            | "mp4" | "mov" | "mkv" | "webm" | "avi" | "m4v" | "wmv" | "flv" | "mpeg" | "mpg" => return false,
            "txt" | "md" | "markdown" | "rst" | "adoc" | "org" | "log" | "out" | "err" | "csv" | "tsv"
            | "toml" | "yaml" | "yml" | "json" | "jsonl" | "ndjson" | "jsonc" | "json5" | "xml" | "plist"
            | "ini" | "cfg" | "conf" | "env" | "properties" | "dotenv" | "editorconfig" | "gitignore"
            | "gitattributes" | "dockerignore" | "npmrc" | "lock"
            | "diff" | "patch"
            | "go" | "rs" | "py" | "pyi" | "js" | "mjs" | "cjs" | "jsx" | "ts" | "tsx" | "mts" | "cts"
            | "swift" | "m" | "mm" | "c" | "h" | "cc" | "cpp" | "cxx" | "hpp" | "hh" | "cs" | "java"
            | "kt" | "kts" | "scala" | "rb" | "rake" | "php" | "sh" | "bash" | "zsh" | "fish" | "ps1"
            | "bat" | "cmd" | "sql" | "css" | "scss" | "sass" | "less" | "vue" | "svelte" | "astro"
            | "lua" | "zig" | "nix" | "proto" | "graphql" | "gql" | "tf" | "tfvars" | "hcl" | "ex" | "exs"
            | "erl" | "hrl" | "hs" | "ml" | "mli" | "clj" | "cljs" | "el" | "vim" | "r" | "jl" | "dart"
            | "groovy" | "gradle" | "cmake" | "mk" | "make" | "mod" | "sum" | "work" => return true,
            _ => {}
        }
    }
    if let Some(file_name) = path.file_name().and_then(|n| n.to_str()).map(|n| n.to_ascii_lowercase()) {
        if matches!(
            file_name.as_str(),
            "makefile" | "dockerfile" | "procfile" | "justfile" | "gemfile" | "podfile" | "brewfile"
                | "vagrantfile" | "rakefile" | "readme" | "license" | "changelog" | "authors" | "notice"
                | "codeowners" | ".gitignore" | ".env" | ".editorconfig"
        ) {
            return true;
        }
    }
    if media.starts_with("text/")
        || matches!(
            media.as_str(),
            "application/json"
                | "application/xml"
                | "application/toml"
                | "application/yaml"
                | "application/x-yaml"
                | "application/javascript"
                | "application/typescript"
                | "application/sql"
                | "application/x-sh"
                | "application/x-shellscript"
                | "application/x-ndjson"
                | "application/graphql"
        )
        || media.ends_with("+json")
        || media.ends_with("+xml")
    {
        return true;
    }
    sniff_utf8_text(path)
}

fn sniff_utf8_text(path: &std::path::Path) -> bool {
    use std::io::Read as _;
    let Ok(file) = std::fs::File::open(path) else { return false; };
    let mut buf = Vec::new();
    if file.take(8192).read_to_end(&mut buf).is_err() || buf.is_empty() {
        return false;
    }
    if buf.contains(&0) {
        return false;
    }
    match std::str::from_utf8(&buf) {
        Ok(_) => true,
        Err(err) => err.error_len().is_none() && err.valid_up_to() > 0,
    }
}

fn is_diff_preview(path: &std::path::Path, mime: &str, content: &str) -> bool {
    if path.extension().and_then(|e| e.to_str()).is_some_and(|e| matches!(e.to_ascii_lowercase().as_str(), "diff" | "patch")) {
        return true;
    }
    let media = mime.split(';').next().unwrap_or("").trim().to_ascii_lowercase();
    if matches!(media.as_str(), "text/x-diff" | "text/x-patch") {
        return true;
    }
    let mut has_hunk = false;
    let mut has_git = false;
    let mut has_old = false;
    let mut has_new = false;
    for line in content.lines().take(200) {
        if line.starts_with("@@ ") { has_hunk = true; }
        else if line.starts_with("diff --git ") { has_git = true; }
        else if line.starts_with("--- ") { has_old = true; }
        else if line.starts_with("+++ ") { has_new = true; }
        if has_hunk && (has_git || (has_old && has_new)) {
            return true;
        }
    }
    false
}

fn escape_html(input: &str, out: &mut String) {
    for ch in input.chars() {
        match ch {
            '&' => out.push_str("&amp;"),
            '<' => out.push_str("&lt;"),
            '>' => out.push_str("&gt;"),
            '"' => out.push_str("&quot;"),
            '\'' => out.push_str("&#39;"),
            _ => out.push(ch),
        }
    }
}

fn render_text_preview_html(path: &std::path::Path, mime: &str, dark: bool) -> String {
    use std::io::Read as _;
    let total_bytes = std::fs::metadata(path).map(|m| m.len()).unwrap_or(0);
    let mut buf = Vec::new();
    let truncated = if let Ok(file) = std::fs::File::open(path) {
        let _ = file.take((MAX_TEXT_PREVIEW_BYTES + 1) as u64).read_to_end(&mut buf);
        if buf.len() > MAX_TEXT_PREVIEW_BYTES {
            buf.truncate(MAX_TEXT_PREVIEW_BYTES);
            while !buf.is_empty() && (buf[buf.len() - 1] & 0xC0) == 0x80 {
                buf.pop();
            }
            if !buf.is_empty() && buf[buf.len() - 1] >= 0xC0 {
                buf.pop();
            }
            true
        } else {
            false
        }
    } else {
        false
    };
    let text = String::from_utf8_lossy(&buf);
    let is_diff = is_diff_preview(path, mime, &text);
    let (bg, fg, muted, add_bg, add_fg, del_bg, del_fg, hunk_bg, hunk_fg, hdr_fg, border) = if dark {
        ("#161618", "#E6E6EA", "#8E8E96", "rgba(46,160,67,0.16)", "#7EE787", "rgba(248,81,73,0.16)", "#FFA198", "rgba(56,139,253,0.15)", "#79C0FF", "#B4B4BC", "#2A2A2E")
    } else {
        ("#FFFFFF", "#1C1C1E", "#6E6E73", "#E6FFEC", "#116329", "#FFEBE9", "#82071E", "#DDF4FF", "#0550AE", "#57606A", "#E5E5EA")
    };
    let mut body = String::with_capacity(text.len() + 1024);
    body.push_str("<!doctype html><html><head><meta charset=\"utf-8\">");
    body.push_str("<meta http-equiv=\"Content-Security-Policy\" content=\"default-src 'none'; style-src 'unsafe-inline';\">");
    body.push_str("<style>");
    body.push_str(&format!(
        "html,body{{margin:0;padding:0;background:{bg};color:{fg};font-family:ui-monospace,SFMono-Regular,Menlo,Monaco,Consolas,monospace;font-size:12.5px;line-height:1.55;-webkit-font-smoothing:antialiased;}}\
        pre{{margin:0;padding:18px 20px;white-space:pre;overflow-x:auto;tab-size:4;user-select:text;-webkit-user-select:text;}}\
        .d-line{{display:block;padding:0 8px;margin:0 -8px;border-radius:3px;min-height:1.55em;}}\
        .d-add{{background:{add_bg};color:{add_fg};}}\
        .d-del{{background:{del_bg};color:{del_fg};}}\
        .d-hunk{{background:{hunk_bg};color:{hunk_fg};margin-top:4px;}}\
        .d-hdr{{color:{hdr_fg};font-weight:600;}}\
        .truncated{{padding:10px 20px 18px;color:{muted};border-top:1px solid {border};font-family:-apple-system,BlinkMacSystemFont,sans-serif;font-size:12px;}}"
    ));
    body.push_str("</style></head><body><pre>");
    if is_diff {
        for line in text.split('\n') {
            let line = line.strip_suffix('\r').unwrap_or(line);
            let cls = if line.starts_with("+++ ") || line.starts_with("--- ") || line.starts_with("diff --git ") || line.starts_with("index ") || line.starts_with("new file mode ") || line.starts_with("deleted file mode ") || line.starts_with("rename from ") || line.starts_with("rename to ") {
                "d-line d-hdr"
            } else if line.starts_with("@@ ") {
                "d-line d-hunk"
            } else if line.starts_with('+') {
                "d-line d-add"
            } else if line.starts_with('-') {
                "d-line d-del"
            } else {
                "d-line"
            };
            body.push_str("<span class=\"");
            body.push_str(cls);
            body.push_str("\">");
            escape_html(line, &mut body);
            body.push_str("</span>\n");
        }
    } else {
        escape_html(&text, &mut body);
    }
    body.push_str("</pre>");
    if truncated {
        body.push_str(&format!(
            "<div class=\"truncated\">Showing first {} of {}</div>",
            board::format_bytes(MAX_TEXT_PREVIEW_BYTES as u64),
            board::format_bytes(total_bytes),
        ));
    }
    body.push_str("</body></html>");
    body
}

pub(super) struct LocalPreview {
    token: Rc<()>,
    path: Option<PathBuf>,
    kind: String,
    mime: String,
    pub(super) size: (u32, u32),
    progress: u64,
    failed: bool,
    #[cfg(target_os = "macos")]
    surface: Rc<RefCell<Option<native::Surface>>>,
}

impl LocalPreview {
    pub(super) fn is_document(&self) -> bool { self.path.is_some() && self.kind != "image" }
    pub(super) fn is_image(&self) -> bool { self.path.is_some() && self.kind == "image" }

    pub(super) fn close(&self) {
        #[cfg(target_os = "macos")]
        if let Some(surface) = self.surface.borrow().as_ref() { surface.close(); }
    }

    pub(super) fn view(&self, window: &mut Window, cx: &mut Context<FennecWindow>) -> AnyElement {
        if let Some(path) = &self.path {
            if self.kind == "image" {
                return super::motion::image_file(&format!("viewer:{}", path.display()), path.clone(), window, cx)
                    .size_full().object_fit(ObjectFit::Contain).into_any_element();
            }
            // Not in unit tests: WebKit kills a process that starts it off
            // the main thread without an app bundle, as gpui tests paint, and
            // the rest of the Desktop suite never ran (FEN-828).
            #[cfg(all(target_os = "macos", not(test)))]
            {
                let slot = self.surface.clone();
                let path = path.clone();
                let mime = self.mime.clone();
                let web = self.kind == "web" || is_html_path(&path);
                let dark = crate::settings::get().dark;
                return canvas(|bounds, _, _| bounds, move |bounds, _, window, _| {
                    let mut slot = slot.borrow_mut();
                    let surface = slot.get_or_insert_with(|| {
                        if web {
                            native::Surface::new_web(&path)
                        } else if is_text_preview(&path, &mime) {
                            native::Surface::new_text(&render_text_preview_html(&path, &mime, dark))
                        } else {
                            native::Surface::new_quicklook(&path)
                        }
                    });
                    surface.place(bounds, window);
                }).size_full().into_any_element();
            }
        }
        div().text_size(px(13.0)).text_color(hsla(0.0, 0.0, 1.0, 0.7))
            .child(if self.failed { t("request_image_not_ready").to_string() } else { format!("{}%", self.progress) })
            .into_any_element()
    }
}

impl FennecWindow {
    pub(super) fn open_local_preview(&mut self, path: PathBuf, window: &mut Window, cx: &mut Context<Self>) {
        let token = Rc::new(());
        let web = is_html_path(&path);
        let local = LocalPreview {
            token: token.clone(), path: Some(path), kind: if web { "web" } else { "file" }.to_owned(),
            mime: String::new(), size: (0, 0), progress: 100, failed: false,
            #[cfg(target_os = "macos")]
            surface: Rc::default(),
        };
        self.image_viewer = Some(request_attachments::Viewer::local(local));
        self.focus_viewer(window, cx);
        cx.notify();
        self._tasks.push(cx.spawn(async move |this, cx| {
            loop {
                cx.background_executor().timer(Duration::from_millis(50)).await;
                let active = this.update(cx, |this, cx| {
                    let Some(local) = this.image_viewer.as_ref().and_then(|viewer| viewer.local.as_ref())
                        .filter(|local| Rc::ptr_eq(&local.token, &token)) else { return false; };
                    #[cfg(target_os = "macos")]
                    let close = local.surface.borrow().as_ref().is_some_and(|surface| surface.escape.get());
                    #[cfg(not(target_os = "macos"))]
                    let close = false;
                    if close { this.close_image_viewer(cx); return false; }
                    true
                }).unwrap_or(false);
                if !active { break; }
            }
        }));
    }

    pub(super) fn open_file_preview(&mut self, url: &str, window: &mut Window, cx: &mut Context<Self>) -> bool {
        let Some((session, reference)) = reference(url) else { return false; };
        self.open_cached_preview(session, reference, window, cx);
        true
    }

    pub(super) fn open_cached_preview(&mut self, session: String, reference: String, window: &mut Window, cx: &mut Context<Self>) {
        let token = Rc::new(());
        let local = LocalPreview {
            token: token.clone(), path: None, kind: String::new(), mime: String::new(), size: (0, 0), progress: 0, failed: false,
            #[cfg(target_os = "macos")]
            surface: Rc::default(),
        };
        self.image_viewer = Some(request_attachments::Viewer::local(local));
        self.focus_viewer(window, cx);
        cx.notify();
        self._tasks.push(cx.spawn(async move |this, cx| {
            let mut finished = false;
            loop {
                let result = if finished { None } else {
                    let params = serde_json::json!({"session": session, "ref": reference, "foreground": true});
                    Some(cx.background_spawn(async move {
                        let result = crate::preview::call("GET", &format!("/previews/{}/{}", params["session"].as_str().unwrap_or_default(), params["ref"].as_str().unwrap_or_default()))
                            .unwrap_or_else(|| crate::control::call("preview.cache", params));
                        let size = result.as_ref().ok().filter(|state| state["ready"] == true && state["metadata"]["kind"] == "image")
                            .and_then(|state| state["path"].as_str()).and_then(|path| image::image_dimensions(path).ok()).unwrap_or_default();
                        (result, size)
                    }).await)
                };
                let active = this.update(cx, |this, cx| {
                    let Some(local) = this.image_viewer.as_mut().and_then(|viewer| viewer.local.as_mut())
                        .filter(|local| Rc::ptr_eq(&local.token, &token)) else { return false; };
                    #[cfg(target_os = "macos")]
                    let close = local.surface.borrow().as_ref().is_some_and(|surface| surface.escape.get());
                    #[cfg(not(target_os = "macos"))]
                    let close = false;
                    if close { this.close_image_viewer(cx); return false; }
                    if let Some((result, size)) = result {
                        local.size = size;
                        let state = result.unwrap_or_else(|_| serde_json::json!({"failed": true}));
                        if let Some(meta) = parse_preview_meta(&state) {
                            this.preview_metadata.insert((session.clone(), reference.clone()), meta);
                        }
                        local.failed = state["failed"] == true;
                        let size = state["metadata"]["size"].as_u64().unwrap_or(0);
                        local.progress = if size > 0 { state["received"].as_u64().unwrap_or(0).saturating_mul(100) / size } else { 0 };
                        finished = local.failed || state["ready"] == true;
                        if state["ready"] == true {
                            local.path = state["path"].as_str().map(PathBuf::from);
                            local.kind = state["metadata"]["kind"].as_str().unwrap_or("file").to_owned();
                            local.mime = state["metadata"]["mime"].as_str().unwrap_or_default().to_owned();
                            local.failed = local.path.is_none();
                        }
                        cx.notify();
                    }
                    true
                }).unwrap_or(false);
                if !active { break; }
                cx.background_executor().timer(Duration::from_millis(50)).await;
            }
        }));
    }
    pub(super) fn prefetch_previews(&mut self, text: &str, attachments: &[board::Attachment], cx: &mut Context<Self>) {
        if crate::preview::active() { return; }
        let mut requests: Vec<(String, String)> = text
            .split(|character: char| character.is_whitespace() || matches!(character, '(' | ')' | '<' | '>'))
            .filter_map(reference)
            .collect();
        requests.extend(
            attachments
                .iter()
                .filter_map(|attachment| attachment.preview.as_ref())
                .map(|preview| (preview.session.clone(), preview.r#ref.clone())),
        );
        self.fetch_preview_metadata(requests, cx);
    }

    pub(super) fn fetch_preview_metadata(&mut self, requests: Vec<(String, String)>, cx: &mut Context<Self>) {
        if crate::preview::active() { return; }
        let pending: Vec<(String, String)> = requests
            .into_iter()
            .filter(|pair| !self.preview_metadata.contains_key(pair) && self.preview_metadata_loading.insert(pair.clone()))
            .take(32)
            .collect();
        if pending.is_empty() { return; }
        self._tasks.push(cx.spawn(async move |this, cx| {
            for (session, reference) in pending {
                let mut meta = None;
                for attempt in 0..10 {
                    if attempt > 0 {
                        cx.background_executor().timer(Duration::from_millis(250)).await;
                    }
                    let s = session.clone();
                    let r = reference.clone();
                    let result = cx.background_spawn(async move {
                        crate::control::call("preview.cache", serde_json::json!({"session": s, "ref": r, "foreground": false}))
                    }).await;
                    let Ok(state) = result else { break; };
                    if let Some(parsed) = parse_preview_meta(&state) {
                        meta = Some(parsed);
                        break;
                    }
                    if state["failed"] == true {
                        break;
                    }
                }
                let _ = this.update(cx, |this, cx| {
                    this.preview_metadata_loading.remove(&(session.clone(), reference.clone()));
                    if let Some(parsed) = meta {
                        this.preview_metadata.insert((session, reference), parsed);
                        cx.notify();
                    }
                });
            }
        }));
    }
}

#[cfg(target_os = "macos")]
mod native {
    use super::*;
    use std::time::Instant;
    use objc2::{class, msg_send};
    use objc2::rc::{Allocated, Retained};
    use objc2::runtime::{AnyObject, Bool};
    use objc2_foundation::{NSRect, NSPoint, NSSize, NSString};
    use raw_window_handle::{HasWindowHandle, RawWindowHandle};

    #[link(name = "WebKit", kind = "framework")]
    unsafe extern "C" {}
    #[link(name = "Quartz", kind = "framework")]
    unsafe extern "C" {}

    pub(super) struct Surface {
        view: Retained<AnyObject>,
        /// A `WKWebView` (HTML) rather than a `QLPreviewView` (everything else).
        web: bool,
        monitor: Retained<AnyObject>,
        pub(super) escape: Rc<Cell<bool>>,
        entered: Instant,
        closed: Cell<Option<Instant>>,
    }

    impl Surface {
        pub(super) fn new_web(path: &std::path::Path) -> Self {
            unsafe {
                let url: Retained<AnyObject> = msg_send![class!(NSURL), fileURLWithPath: &*NSString::from_str(&path.to_string_lossy())];
                let config: Retained<AnyObject> = msg_send![class!(WKWebViewConfiguration), new];
                let store: Retained<AnyObject> = msg_send![class!(WKWebsiteDataStore), nonPersistentDataStore];
                let _: () = msg_send![&*config, setWebsiteDataStore: &*store];
                let allocated: Allocated<AnyObject> = msg_send![class!(WKWebView), alloc];
                let view: Retained<AnyObject> = msg_send![allocated, initWithFrame: NSRect::default() configuration: &*config];
                let load_view = view.clone();
                let completion = block2::RcBlock::new(move |rules: *mut AnyObject, _: *mut AnyObject| {
                    if rules.is_null() { return; }
                    let configuration: Retained<AnyObject> = msg_send![&*load_view, configuration];
                    let controller: Retained<AnyObject> = msg_send![&*configuration, userContentController];
                    let _: () = msg_send![&*controller, addContentRuleList: rules];
                    let _: *mut AnyObject = msg_send![&*load_view, loadFileURL: &*url allowingReadAccessToURL: &*url];
                });
                let rules = NSString::from_str(r#"[{"trigger":{"url-filter":"^https?:"},"action":{"type":"block"}},{"trigger":{"url-filter":"^wss?:"},"action":{"type":"block"}},{"trigger":{"url-filter":"^ftp:"},"action":{"type":"block"}}]"#);
                let store: Retained<AnyObject> = msg_send![class!(WKContentRuleListStore), defaultStore];
                let _: () = msg_send![&*store, compileContentRuleListForIdentifier: &*NSString::from_str("fennec-offline-preview-v2") encodedContentRuleList: &*rules completionHandler: &*completion];
                Self::wrap(view, true)
            }
        }

        pub(super) fn new_text(html: &str) -> Self {
            unsafe {
                let config: Retained<AnyObject> = msg_send![class!(WKWebViewConfiguration), new];
                let store: Retained<AnyObject> = msg_send![class!(WKWebsiteDataStore), nonPersistentDataStore];
                let _: () = msg_send![&*config, setWebsiteDataStore: &*store];
                let allocated: Allocated<AnyObject> = msg_send![class!(WKWebView), alloc];
                let view: Retained<AnyObject> = msg_send![allocated, initWithFrame: NSRect::default() configuration: &*config];
                let html_ns = NSString::from_str(html);
                let base_url: *const AnyObject = std::ptr::null();
                let _: *mut AnyObject = msg_send![&*view, loadHTMLString: &*html_ns baseURL: base_url];
                Self::wrap(view, true)
            }
        }

        pub(super) fn new_quicklook(path: &std::path::Path) -> Self {
            unsafe {
                let url: Retained<AnyObject> = msg_send![class!(NSURL), fileURLWithPath: &*NSString::from_str(&path.to_string_lossy())];
                let allocated: Allocated<AnyObject> = msg_send![class!(QLPreviewView), alloc];
                let view: Retained<AnyObject> = msg_send![allocated, initWithFrame: NSRect::default() style: 0isize];
                let _: () = msg_send![&*view, setPreviewItem: &*url];
                Self::wrap(view, false)
            }
        }

        unsafe fn wrap(view: Retained<AnyObject>, web: bool) -> Self {
            unsafe {
                let escape = Rc::new(Cell::new(false));
                let pressed = escape.clone();
                let content = view.clone();
                let handler = block2::RcBlock::new(move |event: *mut AnyObject| -> *mut AnyObject {
                    let key: u16 = msg_send![event, keyCode];
                    let event_window: *mut AnyObject = msg_send![event, window];
                    let window: *mut AnyObject = msg_send![&*content, window];
                    if key == 53 && !window.is_null() && window == event_window {
                        pressed.set(true);
                        std::ptr::null_mut()
                    } else { event }
                });
                let monitor: Retained<AnyObject> = msg_send![class!(NSEvent), addLocalMonitorForEventsMatchingMask: 1024usize handler: &*handler];
                Self { view, web, monitor, escape, entered: Instant::now(), closed: Cell::new(None) }
            }
        }

        /// The preview starts fading out. Keyboard focus goes back to the
        /// window's GPUI view at once, so typing works during the fade.
        pub(super) fn close(&self) {
            self.closed.set(Some(Instant::now()));
            unsafe {
                let window: Option<Retained<AnyObject>> = msg_send![&*self.view, window];
                let host: Option<Retained<AnyObject>> = msg_send![&*self.view, superview];
                if let (Some(window), Some(host)) = (window, host) { reclaim_focus(&window, &host, Some(&self.view)); }
            }
        }

        pub(super) fn place(&self, bounds: Bounds<Pixels>, window: &mut Window) {
            let Ok(handle) = HasWindowHandle::window_handle(window) else { return; };
            let RawWindowHandle::AppKit(handle) = handle.as_raw() else { return; };
            unsafe {
                let host = &*(handle.ns_view.as_ptr() as *const AnyObject);
                let host_bounds: NSRect = msg_send![host, bounds];
                let flipped: Bool = msg_send![host, isFlipped];
                let x = f64::from(f32::from(bounds.origin.x));
                let y = f64::from(f32::from(bounds.origin.y));
                let width = f64::from(f32::from(bounds.size.width));
                let height = f64::from(f32::from(bounds.size.height));
                let y = if flipped.as_bool() { y } else { host_bounds.size.height - y - height };
                let _: () = msg_send![&*self.view, setFrame: NSRect::new(NSPoint::new(x, y), NSSize::new(width, height))];
                let parent: *mut AnyObject = msg_send![&*self.view, superview];
                if parent.is_null() { let _: () = msg_send![host, addSubview: &*self.view]; }
                let motion = super::super::motion::DIALOG.effective();
                let alpha = if let Some(closed) = self.closed.get() {
                    super::super::motion::leaving_opacity(closed.elapsed(), super::super::motion::exit_duration(super::super::motion::DIALOG_OUT))
                } else { motion.curve.at(self.entered.elapsed().as_secs_f32() / motion.duration.as_secs_f32()) };
                let _: () = msg_send![&*self.view, setAlphaValue: alpha as f64];
                if self.entered.elapsed() < motion.duration { window.request_animation_frame(); }
            }
        }
    }

    /// FEN-867: GPUI's window view takes AppKit's first responder once, when
    /// the window is made, and does not accept it on a click (`NSView`'s
    /// default `acceptsFirstResponder` is NO). A click into a web or Quick
    /// Look preview makes that preview the first responder; removing it then
    /// leaves the bare window as first responder, and no later click on the
    /// composer gives the key events back to GPUI. Typing went nowhere and
    /// the input method drew its candidates at the window's origin (its
    /// bottom-left corner). Hand the first responder back to the GPUI view
    /// whenever the preview, or the bare window, holds it.
    pub(super) fn reclaim_focus(window: &AnyObject, host: &AnyObject, preview: Option<&AnyObject>) {
        unsafe {
            let responder: Option<Retained<AnyObject>> = msg_send![window, firstResponder];
            let reclaim = match &responder {
                None => true,
                Some(responder) if std::ptr::eq(&**responder, window) => true,
                Some(responder) => preview.is_some_and(|preview| {
                    let is_view: Bool = msg_send![&**responder, isKindOfClass: class!(NSView)];
                    is_view.as_bool() && { let inside: Bool = msg_send![&**responder, isDescendantOf: preview]; inside.as_bool() }
                }),
            };
            if reclaim {
                let _: Bool = msg_send![window, makeFirstResponder: host];
                let _: () = msg_send![window, invalidateCursorRectsForView: host];
            }
        }
    }

    impl Drop for Surface {
        fn drop(&mut self) {
            unsafe {
                let _: () = msg_send![class!(NSEvent), removeMonitor: &*self.monitor];
                let window: Option<Retained<AnyObject>> = msg_send![&*self.view, window];
                let host: Option<Retained<AnyObject>> = msg_send![&*self.view, superview];
                if let (Some(window), Some(host)) = (&window, &host) { reclaim_focus(window, host, Some(&self.view)); }
                // A Quick Look view not closed keeps its out-of-process
                // preview (and that process's text input session) alive
                // until the window closes; a web view keeps loading.
                if self.web {
                    let _: () = msg_send![&*self.view, stopLoading];
                } else {
                    let _: () = msg_send![&*self.view, close];
                }
                let _: () = msg_send![&*self.view, removeFromSuperview];
                // Removing a view that still held the focus leaves the window
                // as first responder.
                if let (Some(window), Some(host)) = (&window, &host) { reclaim_focus(window, host, None); }
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::{is_diff_preview, is_text_preview, reference, render_text_preview_html};
    use std::path::Path;

    #[test]
    fn resolves_new_and_old_links_without_a_local_server() {
        let reference_id = format!("pv_{}", "a".repeat(32));
        for prefix in ["fennec-preview://", "http://localhost:47823/p/", "http://127.0.0.1:47823/p/"] {
            assert_eq!(reference(&format!("{prefix}amber-cedar/{reference_id}")), Some(("amber-cedar".into(), reference_id.clone())));
        }
        for prefix in ["http://evil.example/p/", "file://", "fennec-preview://../"] {
            assert!(reference(&format!("{prefix}amber-cedar/{reference_id}")).is_none());
        }
    }

    #[test]
    fn detects_text_and_diff_previews() {
        assert!(is_text_preview(Path::new("production-billing.toml"), "text/plain; charset=utf-8"));
        assert!(is_text_preview(Path::new("production-billing.diff"), "application/octet-stream"));
        assert!(is_text_preview(Path::new("config.yaml"), ""));
        assert!(is_text_preview(Path::new("main.rs"), ""));
        assert!(!is_text_preview(Path::new("report.html"), "text/html"));
        assert!(!is_text_preview(Path::new("photo.png"), "image/png"));
        assert!(!is_text_preview(Path::new("doc.pdf"), "application/pdf"));

        let diff = "diff --git a/billing.toml b/billing.toml\n--- a/billing.toml\n+++ b/billing.toml\n@@ -1,2 +1,2 @@\n-old = 1\n+new = 2\n";
        assert!(is_diff_preview(Path::new("changes.diff"), "", diff));
        assert!(is_diff_preview(Path::new("changes.txt"), "text/plain", diff));
        assert!(!is_diff_preview(Path::new("billing.toml"), "text/plain", "[plans]\nstarter = 3000\n"));

        let dir = std::env::temp_dir().join(format!("fennec-text-preview-test-{}", std::process::id()));
        let _ = std::fs::create_dir_all(&dir);
        let diff_path = dir.join("sample.diff");
        std::fs::write(&diff_path, diff).unwrap();
        let html = render_text_preview_html(&diff_path, "text/plain", true);
        assert!(html.contains("d-add"));
        assert!(html.contains("d-del"));
        assert!(html.contains("d-hunk"));
        assert!(html.contains("+new = 2"));
        let _ = std::fs::remove_dir_all(&dir);
    }
}
