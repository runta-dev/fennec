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

pub(super) struct LocalPreview {
    token: Rc<()>,
    path: Option<PathBuf>,
    kind: String,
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
                let web = self.kind == "web";
                return canvas(|bounds, _, _| bounds, move |bounds, _, window, _| {
                    let mut slot = slot.borrow_mut();
                    let surface = slot.get_or_insert_with(|| native::Surface::new(&path, web));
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
        let web = path.extension().and_then(|extension| extension.to_str()).is_some_and(|extension| matches!(extension.to_ascii_lowercase().as_str(), "html" | "htm"));
        let local = LocalPreview {
            token: token.clone(), path: Some(path), kind: if web { "web" } else { "file" }.to_owned(),
            size: (0, 0), progress: 100, failed: false,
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
            token: token.clone(), path: None, kind: String::new(), size: (0, 0), progress: 0, failed: false,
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
                        local.failed = state["failed"] == true;
                        let size = state["metadata"]["size"].as_u64().unwrap_or(0);
                        local.progress = if size > 0 { state["received"].as_u64().unwrap_or(0).saturating_mul(100) / size } else { 0 };
                        finished = local.failed || state["ready"] == true;
                        if state["ready"] == true {
                            local.path = state["path"].as_str().map(PathBuf::from);
                            local.kind = state["metadata"]["kind"].as_str().unwrap_or("file").to_owned();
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
}

pub(super) fn prefetch(text: &str, attachments: &[board::Attachment]) {
    if crate::preview::active() { return; }
    let mut requests: Vec<_> = text.split(|character: char| character.is_whitespace() || matches!(character, '(' | ')' | '<' | '>'))
        .filter_map(reference).collect();
    requests.extend(attachments.iter().filter_map(|attachment| attachment.preview.as_ref()).map(|preview| (preview.session.clone(), preview.r#ref.clone())));
    if requests.is_empty() { return; }
    std::thread::spawn(move || {
        for (session, reference) in requests.into_iter().take(32) {
            let _ = crate::control::call("preview.cache", serde_json::json!({"session": session, "ref": reference, "foreground": false}));
        }
    });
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
        pub(super) fn new(path: &std::path::Path, web: bool) -> Self {
            unsafe {
                let url: Retained<AnyObject> = msg_send![class!(NSURL), fileURLWithPath: &*NSString::from_str(&path.to_string_lossy())];
                let view: Retained<AnyObject> = if web {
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
                    view
                } else {
                    let allocated: Allocated<AnyObject> = msg_send![class!(QLPreviewView), alloc];
                    let view: Retained<AnyObject> = msg_send![allocated, initWithFrame: NSRect::default() style: 0isize];
                    let _: () = msg_send![&*view, setPreviewItem: &*url];
                    view
                };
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
    use super::reference;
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
}
