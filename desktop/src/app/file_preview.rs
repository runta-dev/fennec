use super::*;

fn reference(url: &str) -> Option<(String, String)> {
    let path = url.strip_prefix("fennec-preview://")
        .or_else(|| url.strip_prefix("http://localhost:47823/p/"))
        .or_else(|| url.strip_prefix("http://127.0.0.1:47823/p/"))?;
    let (session, reference) = path.split_once('/')?;
    if !(3..=40).contains(&session.len()) || !session.bytes().all(|byte| byte.is_ascii_lowercase() || byte.is_ascii_digit() || byte == b'-')
        || reference.len() != 35 || !reference.starts_with("pv_") || !reference[3..].bytes().all(|byte| byte.is_ascii_digit() || (b'a'..=b'f').contains(&byte)) { return None; }
    Some((session.to_owned(), reference.to_owned()))
}

impl FennecWindow {
    pub(super) fn open_file_preview(&mut self, url: &str, window: &mut Window, cx: &mut Context<Self>) -> bool {
        let Some((session, reference)) = reference(url) else { return false; };
        #[cfg(target_os = "macos")]
        {
            let generation = native::open(window);
            self._tasks.push(cx.spawn(async move |this, cx| {
                loop {
                    let params = serde_json::json!({"session": session, "ref": reference, "foreground": true});
                    let result = cx.background_spawn(async move {
                        crate::preview::call("GET", &format!("/previews/{}/{}", params["session"].as_str().unwrap_or_default(), params["ref"].as_str().unwrap_or_default()))
                            .unwrap_or_else(|| crate::control::call("preview.cache", params))
                    }).await;
                    let done = result.as_ref().map_or(true, |state| state["ready"] == true || state["failed"] == true);
                    let active = this.update(cx, |_, _| native::update(generation, result.ok())).unwrap_or(false);
                    if done || !active { break; }
                    cx.background_executor().timer(Duration::from_millis(100)).await;
                }
            }));
        }
        #[cfg(not(target_os = "macos"))]
        let _ = (session, reference, window, cx);
        true
    }
}

pub(super) fn prefetch(text: &str) {
    if crate::preview::active() { return; }
    let requests: Vec<_> = text.split(|character: char| character.is_whitespace() || matches!(character, '(' | ')' | '<' | '>'))
        .filter_map(reference).collect();
    if requests.is_empty() { return; }
    std::thread::spawn(move || {
        for (session, reference) in requests.into_iter().take(32) {
            let _ = crate::control::call("preview.cache", serde_json::json!({"session": session, "ref": reference, "foreground": false}));
        }
    });
}

pub(super) fn snapshot() {
    #[cfg(target_os = "macos")]
    if crate::preview::active() { native::snapshot(); }
}

#[cfg(target_os = "macos")]
mod native {
    use gpui::Window;
    use objc2::{class, msg_send, sel};
    use objc2::runtime::{AnyClass, ClassBuilder, Sel};
    use objc2::rc::{Allocated, Retained};
    use objc2::runtime::{AnyObject, Bool};
    use objc2_foundation::{NSRect, NSPoint, NSSize, NSString};
    use raw_window_handle::{HasWindowHandle, RawWindowHandle};
    use std::cell::RefCell;

    #[link(name = "WebKit", kind = "framework")]
    unsafe extern "C" {}
    #[link(name = "Quartz", kind = "framework")]
    unsafe extern "C" {}

    struct Panel { generation: u64, window: Retained<AnyObject>, container: Retained<AnyObject>, label: Retained<AnyObject>, _handler: Retained<AnyObject>, content: Option<Retained<AnyObject>> }
    thread_local! { static PANEL: RefCell<Option<Panel>> = const { RefCell::new(None) }; }

    unsafe extern "C-unwind" fn close_preview(_: &AnyObject, _: Sel, sender: &AnyObject) {
        unsafe {
            let sheet: Retained<AnyObject> = msg_send![sender, window];
            let parent: Option<Retained<AnyObject>> = msg_send![&*sheet, sheetParent];
            if let Some(parent) = parent { let _: () = msg_send![&*parent, endSheet: &*sheet]; }
            let _: () = msg_send![&*sheet, orderOut: std::ptr::null::<AnyObject>()];
        }
    }

    fn handler_class() -> &'static AnyClass {
        static CLASS: std::sync::OnceLock<&'static AnyClass> = std::sync::OnceLock::new();
        CLASS.get_or_init(|| {
            let mut builder = ClassBuilder::new(c"FennecFilePreviewActions", class!(NSObject)).unwrap();
            unsafe { builder.add_method(sel!(closePreview:), close_preview as unsafe extern "C-unwind" fn(_, _, _)); }
            builder.register()
        })
    }

    pub(super) fn open(window: &Window) -> u64 {
        PANEL.with(|slot| unsafe {
            let mut slot = slot.borrow_mut();
            let generation = slot.as_ref().map_or(1, |panel| panel.generation + 1);
            if let Some(previous) = slot.as_ref() {
                let sheet = previous.window.clone();
                let parent: Option<Retained<AnyObject>> = msg_send![&*sheet, sheetParent];
                if let Some(parent) = parent { let _: () = msg_send![&*parent, endSheet: &*sheet]; }
                let _: () = msg_send![&*sheet, orderOut: std::ptr::null::<AnyObject>()];
            }
            let Ok(handle) = HasWindowHandle::window_handle(window) else { return generation; };
            let RawWindowHandle::AppKit(handle) = handle.as_raw() else { return generation; };
            let view = &*(handle.ns_view.as_ptr() as *const AnyObject);
            let parent: Retained<AnyObject> = msg_send![view, window];
            let panel_frame = NSRect::new(NSPoint::new(0.0, 0.0), NSSize::new(720.0, 570.0));
            let allocated: Allocated<AnyObject> = msg_send![class!(NSPanel), alloc];
            let sheet: Retained<AnyObject> = msg_send![allocated, initWithContentRect: panel_frame styleMask: 1usize backing: 2usize defer: Bool::NO];
            let _: () = msg_send![&*sheet, setTitle: &*NSString::from_str("Fennec")];
            let _: () = msg_send![&*sheet, setReleasedWhenClosed: Bool::NO];
            let label: Retained<AnyObject> = msg_send![class!(NSTextField), labelWithString: &*NSString::from_str("0%")];
            let frame = NSRect::new(NSPoint::new(16.0, 280.0), NSSize::new(688.0, 24.0));
            let _: () = msg_send![&*label, setFrame: frame];
            let allocated: Allocated<AnyObject> = msg_send![class!(NSView), alloc];
            let container: Retained<AnyObject> = msg_send![allocated, initWithFrame: panel_frame];
            let _: () = msg_send![&*container, setWantsLayer: Bool::YES];
            let _: () = msg_send![&*container, addSubview: &*label];
            let handler: Retained<AnyObject> = msg_send![handler_class(), new];
            let button: Retained<AnyObject> = msg_send![class!(NSButton), buttonWithTitle: &*NSString::from_str(&crate::i18n::t("preview_close")) target: &*handler action: sel!(closePreview:)];
            let _: () = msg_send![&*button, setFrame: NSRect::new(NSPoint::new(604.0, 10.0), NSSize::new(100.0, 30.0))];
            let _: () = msg_send![&*button, setKeyEquivalent: &*NSString::from_str("\u{1b}")];
            let _: () = msg_send![&*container, addSubview: &*button];
            let _: () = msg_send![&*sheet, setContentView: &*container];
            let _: () = msg_send![&*parent, beginSheet: &*sheet completionHandler: std::ptr::null::<AnyObject>()];
            *slot = Some(Panel { generation, window: sheet, container, label, _handler: handler, content: None });
            generation
        })
    }

    pub(super) fn update(generation: u64, state: Option<serde_json::Value>) -> bool {
        PANEL.with(|slot| unsafe {
            let mut slot = slot.borrow_mut();
            let Some(panel) = slot.as_mut().filter(|panel| panel.generation == generation) else { return false; };
            let visible: Bool = msg_send![&*panel.window, isVisible];
            if !visible.as_bool() { return false; }
            let state = state.unwrap_or_else(|| serde_json::json!({"failed": true}));
            if state["failed"] == true {
                let _: () = msg_send![&*panel.label, setStringValue: &*NSString::from_str(&crate::i18n::t("usage_unreadable"))];
                return false;
            }
            let size = state["metadata"]["size"].as_u64().unwrap_or(0);
            let received = state["received"].as_u64().unwrap_or(0);
            let percent = if size > 0 { received.saturating_mul(100) / size } else { 0 };
            let _: () = msg_send![&*panel.label, setStringValue: &*NSString::from_str(&format!("{percent}%"))];
            if state["ready"] != true { return true; }
            let Some(path) = state["path"].as_str() else { return false; };
            let url: Retained<AnyObject> = msg_send![class!(NSURL), fileURLWithPath: &*NSString::from_str(path)];
            let frame = NSRect::new(NSPoint::new(0.0, 50.0), NSSize::new(720.0, 520.0));
            let content: Retained<AnyObject> = if state["metadata"]["kind"] == "web" {
                let config: Retained<AnyObject> = msg_send![class!(WKWebViewConfiguration), new];
                let store: Retained<AnyObject> = msg_send![class!(WKWebsiteDataStore), nonPersistentDataStore];
                let _: () = msg_send![&*config, setWebsiteDataStore: &*store];
                let allocated: Allocated<AnyObject> = msg_send![class!(WKWebView), alloc];
                let web: Retained<AnyObject> = msg_send![allocated, initWithFrame: frame configuration: &*config];
                let _: () = msg_send![&*web, setWantsLayer: Bool::YES];
                let load_web = web.clone();
                let load_url = url.clone();
                let completion = block2::RcBlock::new(move |rules: *mut AnyObject, error: *mut AnyObject| {
                    if rules.is_null() {
                        if !error.is_null() {
                            let description: Retained<NSString> = msg_send![error, localizedDescription];
                            tracing::error!("offline preview rules: {}", description);
                        }
                        return;
                    }
                    let configuration: Retained<AnyObject> = msg_send![&*load_web, configuration];
                    let controller: Retained<AnyObject> = msg_send![&*configuration, userContentController];
                    let _: () = msg_send![&*controller, addContentRuleList: rules];
                    let _: *mut AnyObject = msg_send![&*load_web, loadFileURL: &*load_url allowingReadAccessToURL: &*load_url];
                });
                let rules = NSString::from_str(r#"[{"trigger":{"url-filter":"^https?:"},"action":{"type":"block"}},{"trigger":{"url-filter":"^wss?:"},"action":{"type":"block"}},{"trigger":{"url-filter":"^ftp:"},"action":{"type":"block"}}]"#);
                let store: Retained<AnyObject> = msg_send![class!(WKContentRuleListStore), defaultStore];
                let _: () = msg_send![&*store, compileContentRuleListForIdentifier: &*NSString::from_str("fennec-offline-preview-v2") encodedContentRuleList: &*rules completionHandler: &*completion];
                web
            } else {
                let allocated: Allocated<AnyObject> = msg_send![class!(QLPreviewView), alloc];
                let quick: Retained<AnyObject> = msg_send![allocated, initWithFrame: frame style: 0isize];
                let _: () = msg_send![&*quick, setPreviewItem: &*url];
                quick
            };
            let title = state["metadata"]["title"].as_str().filter(|title| !title.is_empty()).or(state["metadata"]["name"].as_str()).unwrap_or("Fennec");
            let _: () = msg_send![&*panel.window, setTitle: &*NSString::from_str(title)];
            let _: () = msg_send![&*panel.label, removeFromSuperview];
            let _: () = msg_send![&*panel.container, addSubview: &*content];
            panel.content = Some(content);
            true
        })
    }

    pub(super) fn snapshot() {
        let Some(path) = std::env::var_os("FENNEC_DESKTOP_SHOT") else { return; };
        PANEL.with(|slot| unsafe {
            let slot = slot.borrow();
            let Some(panel) = slot.as_ref() else { return; };
            if let Some(content) = panel.content.as_ref() {
                let web: Bool = msg_send![&**content, isKindOfClass: class!(WKWebView)];
                if web.as_bool() {
                    let completion = block2::RcBlock::new(|result: *mut AnyObject, error: *mut AnyObject| {
                        for value in [result, error] {
                            if !value.is_null() {
                                let description: Retained<NSString> = msg_send![value, description];
                                tracing::info!("fixture preview document: {}", description);
                            }
                        }
                    });
                    let _: () = msg_send![&**content, evaluateJavaScript: &*NSString::from_str("JSON.stringify({text:document.body.innerText,width:innerWidth,height:innerHeight,visibility:document.visibilityState})") completionHandler: &*completion];
                }
            }
            let view: Retained<AnyObject> = msg_send![&*panel.window, contentView];
            let bounds: NSRect = msg_send![&*view, bounds];
            let bitmap: Option<Retained<AnyObject>> = msg_send![&*view, bitmapImageRepForCachingDisplayInRect: bounds];
            let Some(bitmap) = bitmap else { return; };
            let _: () = msg_send![&*view, cacheDisplayInRect: bounds toBitmapImageRep: &*bitmap];
            let properties: Retained<AnyObject> = msg_send![class!(NSDictionary), new];
            let data: Option<Retained<AnyObject>> = msg_send![&*bitmap, representationUsingType: 4usize properties: &*properties];
            if let Some(data) = data {
                let path = NSString::from_str(&format!("{}.preview.png", path.to_string_lossy()));
                let _: Bool = msg_send![&*data, writeToFile: &*path atomically: Bool::YES];
            }
        });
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
