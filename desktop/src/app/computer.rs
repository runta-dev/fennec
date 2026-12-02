use super::*;

#[cfg(target_os = "macos")]
#[path = "computer_acceptance.rs"]
mod acceptance;

impl FennecWindow {
    pub(super) fn computer_message(&self, computer: &board::ComputerMessage, window: &mut Window) -> AnyElement {
        if computer.state == "done" {
            return self.state_badge(true, t("done"), None, 12.0);
        }
        if computer.state != "active" {
            return self.state_badge(false, t("computer_unavailable"), None, 12.0);
        }
        if self.overlay_open() {
            return div().w_full().h(px(346.0)).into_any_element();
        }
        let id = computer.id.clone();
        let expand_id = id.clone();
        let heading = h_flex().w_full().justify_end().child(
            super::mark_done::quiet_message_button(
                SharedString::from(format!("computer-expand-{id}")), t("computer_expand"), window,
            ).on_click(move |_, _, _| {
                #[cfg(target_os = "macos")]
                native::expand(&expand_id);
                #[cfg(not(target_os = "macos"))]
                let _ = &expand_id;
            }),
        );
        v_flex().w(px(640.0)).max_w_full().min_w(px(320.0)).child(heading).child(
            canvas(move |bounds, window, _| {
                #[cfg(target_os = "macos")]
                native::place(&id, bounds, window);
                #[cfg(not(target_os = "macos"))]
                let _ = (&id, bounds, window);
            }, |_, _, _, _| {}).w_full().aspect_ratio(16.0 / 9.0),
        ).into_any_element()
    }
}

pub(super) fn retain(ids: &[String], inline: &[String]) {
    #[cfg(target_os = "macos")]
    native::retain(ids, inline);
    #[cfg(not(target_os = "macos"))]
    let _ = (ids, inline);
}

pub(super) fn snapshot(id: &str) {
    #[cfg(target_os = "macos")]
    if crate::preview::active() || crate::shot::background() {
        native::snapshot(id);
    }
    #[cfg(not(target_os = "macos"))]
    let _ = id;
}

pub(super) fn probe(id: &str) {
    #[cfg(target_os = "macos")]
    if crate::shot::background() { native::probe(id); }
    #[cfg(not(target_os = "macos"))]
    let _ = id;
}

#[cfg(target_os = "macos")]
mod native {
    use gpui::{Bounds, Pixels, Window};
    use objc2::{class, msg_send, sel};
    use objc2::encode::{Encode, Encoding};
    use objc2::rc::{Allocated, Retained};
    use objc2::runtime::{AnyClass, AnyObject, Bool, ClassBuilder, Sel};
    use objc2_foundation::NSString;
    use raw_window_handle::{HasWindowHandle, RawWindowHandle};
    use std::cell::RefCell;
    use std::collections::HashMap;

    #[link(name = "WebKit", kind = "framework")]
    unsafe extern "C" {}

    #[repr(C)]
    #[derive(Clone, Copy, Default)]
    struct Point { x: f64, y: f64 }
    #[repr(C)]
    #[derive(Clone, Copy, Default)]
    struct Size { width: f64, height: f64 }
    #[repr(C)]
    #[derive(Clone, Copy, Default)]
    struct Rect { origin: Point, size: Size }
    unsafe impl Encode for Point { const ENCODING: Encoding = Encoding::Struct("CGPoint", &[f64::ENCODING, f64::ENCODING]); }
    unsafe impl Encode for Size { const ENCODING: Encoding = Encoding::Struct("CGSize", &[f64::ENCODING, f64::ENCODING]); }
    unsafe impl Encode for Rect { const ENCODING: Encoding = Encoding::Struct("CGRect", &[Point::ENCODING, Size::ENCODING]); }

    struct Surface { container: Retained<AnyObject>, web: Retained<AnyObject>, expanded: Option<Retained<AnyObject>> }
    impl Drop for Surface {
        fn drop(&mut self) { unsafe {
            let _: () = msg_send![&*self.web, stopLoading];
            let _: () = msg_send![&*self.web, removeFromSuperview];
            let _: () = msg_send![&*self.container, removeFromSuperview];
            if let Some(window) = &self.expanded { let _: () = msg_send![&**window, close]; }
        } }
    }
    thread_local! { static SURFACES: RefCell<HashMap<String, Surface>> = RefCell::new(HashMap::new()); }

    fn paste(web: &AnyObject, event: &AnyObject) -> bool {
        unsafe {
            let flags: usize = msg_send![event, modifierFlags];
            let code: u16 = msg_send![event, keyCode];
            if flags & (1 << 20) == 0 || flags & ((1 << 17) | (1 << 18) | (1 << 19)) != 0 || code != 9 { return false; }
            let board: Retained<AnyObject> = msg_send![class!(NSPasteboard), generalPasteboard];
            let kind = NSString::from_str("public.utf8-plain-text");
            let text: Option<Retained<NSString>> = msg_send![&*board, stringForType: &*kind];
            if let Some(text) = text {
                let encoded = serde_json::to_string(&text.to_string()).unwrap();
                let script = NSString::from_str(&format!("(()=>{{const data=new DataTransfer();data.setData('text/plain',{encoded});document.dispatchEvent(new ClipboardEvent('paste',{{clipboardData:data,cancelable:true}}));}})()"));
                let _: () = msg_send![web, evaluateJavaScript: &*script, completionHandler: std::ptr::null::<AnyObject>()];
            }
            true
        }
    }

    unsafe extern "C-unwind" fn key_equivalent(web: &AnyObject, _: Sel, event: &AnyObject) -> Bool {
        if paste(web, event) { return Bool::YES; }
        unsafe { msg_send![super(web, class!(WKWebView)), performKeyEquivalent: event] }
    }

    unsafe extern "C-unwind" fn key_down(web: &AnyObject, _: Sel, event: &AnyObject) {
        if !paste(web, event) {
            unsafe { let _: () = msg_send![super(web, class!(WKWebView)), keyDown: event]; }
        }
    }

    fn web_class() -> &'static AnyClass {
        static CLASS: std::sync::OnceLock<&'static AnyClass> = std::sync::OnceLock::new();
        CLASS.get_or_init(|| {
            let mut builder = ClassBuilder::new(c"FennecComputerWebView", class!(WKWebView)).unwrap();
            unsafe {
                builder.add_method(sel!(performKeyEquivalent:), key_equivalent as unsafe extern "C-unwind" fn(_, _, _) -> _);
                builder.add_method(sel!(keyDown:), key_down as unsafe extern "C-unwind" fn(_, _, _));
            }
            builder.register()
        })
    }

    pub(super) fn probe(id: &str) {
        let Some(path) = crate::shot::path() else { return; };
        let input = format!("{}.computer.json", path.display());
        let command: serde_json::Value = match std::fs::read(&input).ok().and_then(|bytes| serde_json::from_slice(&bytes).ok()) {
            Some(command) => command,
            None => return,
        };
        match command["action"].as_str() {
            Some("expand") => expand(id),
            Some("collapse") => SURFACES.with(|surfaces| unsafe {
                if let Some(surface) = surfaces.borrow_mut().get_mut(id) {
                    if let Some(window) = surface.expanded.take() {
                        let _: () = msg_send![&*window, orderOut: std::ptr::null::<AnyObject>()];
                        let _: () = msg_send![&*surface.container, addSubview: &*surface.web];
                        let _: () = msg_send![&*window, close];
                    }
                }
            }),
            _ => {}
        }
        SURFACES.with(|surfaces| {
            let surfaces = surfaces.borrow();
            if let Some(surface) = surfaces.get(id) {
                super::acceptance::perform(&surface.web, &surface.container, &command, &path);
            } else {
                let _ = std::fs::write(format!("{}.computer-result.json", path.display()), "{\"surface\":false}");
            }
        });
    }

    pub(super) fn snapshot(id: &str) {
        let Some(path) = crate::shot::path() else { return; };
        let output = format!("{}.web.png", path.display());
        SURFACES.with(|surfaces| unsafe {
            let surfaces = surfaces.borrow();
            let Some(surface) = surfaces.get(id) else { return; };
            let completion = block2::RcBlock::new(move |image: *mut AnyObject, error: *mut AnyObject| {
                if image.is_null() || !error.is_null() {
                    let _ = std::fs::write(format!("{output}.error"), "Web snapshot failed");
                    return;
                }
                let tiff: Retained<AnyObject> = msg_send![image, TIFFRepresentation];
                let bitmap: Retained<AnyObject> = msg_send![class!(NSBitmapImageRep), imageRepWithData: &*tiff];
                let properties: Retained<AnyObject> = msg_send![class!(NSDictionary), new];
                let data: Retained<AnyObject> = msg_send![&*bitmap, representationUsingType: 4usize, properties: &*properties];
                let path = NSString::from_str(&output);
                let _: Bool = msg_send![&*data, writeToFile: &*path, atomically: Bool::YES];
            });
            let _: () = msg_send![&*surface.web, takeSnapshotWithConfiguration: std::ptr::null::<AnyObject>(), completionHandler: &*completion];
        });
    }

    pub(super) fn retain(ids: &[String], inline: &[String]) {
        SURFACES.with(|surfaces| {
            let mut surfaces = surfaces.borrow_mut();
            surfaces.retain(|id, _| ids.contains(id));
            for (id, surface) in surfaces.iter() {
                unsafe { let _: () = msg_send![&*surface.container, setHidden: Bool::new(!inline.contains(id))]; }
            }
        });
    }

    pub(super) fn place(id: &str, bounds: Bounds<Pixels>, window: &Window) {
        if id.len() != 32 || !id.bytes().all(|value| value.is_ascii_hexdigit()) { return; }
        let Ok(handle) = HasWindowHandle::window_handle(window) else { return; };
        let RawWindowHandle::AppKit(handle) = handle.as_raw() else { return; };
        let host = unsafe { &*(handle.ns_view.as_ptr() as *const AnyObject) };
        let mask = window.content_mask().bounds;
        let clipped = bounds.intersect(&mask);
        SURFACES.with(|surfaces| unsafe {
            let mut surfaces = surfaces.borrow_mut();
            let surface = surfaces.entry(id.to_owned()).or_insert_with(|| {
                let configuration: Retained<AnyObject> = msg_send![class!(WKWebViewConfiguration), new];
                let store: Retained<AnyObject> = msg_send![class!(WKWebsiteDataStore), nonPersistentDataStore];
                let _: () = msg_send![&*configuration, setWebsiteDataStore: &*store];
                let allocated: Allocated<AnyObject> = msg_send![web_class(), alloc];
                let web: Retained<AnyObject> = msg_send![allocated, initWithFrame: Rect::default(), configuration: &*configuration];
                let container: Retained<AnyObject> = msg_send![class!(NSView), new];
                let _: () = msg_send![&*container, setWantsLayer: Bool::YES];
                let layer: Retained<AnyObject> = msg_send![&*container, layer];
                let _: () = msg_send![&*layer, setMasksToBounds: Bool::YES];
                let _: () = msg_send![&*container, addSubview: &*web];
                let address = NSString::from_str(&format!("http://127.0.0.1:47824/s/{id}"));
                let url: Retained<AnyObject> = msg_send![class!(NSURL), URLWithString: &*address];
                let request: Retained<AnyObject> = msg_send![class!(NSURLRequest), requestWithURL: &*url];
                let _: *mut AnyObject = msg_send![&*web, loadRequest: &*request];
                Surface { container, web, expanded: None }
            });
            if let Some(expanded) = &surface.expanded {
                let visible: Bool = msg_send![&**expanded, isVisible];
                if visible.as_bool() { return; }
                surface.expanded = None;
                let _: () = msg_send![&*surface.container, addSubview: &*surface.web];
            }
            let _: () = msg_send![host, addSubview: &*surface.container];
            let _: () = msg_send![&*surface.container, setHidden: Bool::NO];
            let host_bounds: Rect = msg_send![host, bounds];
            let flipped: Bool = msg_send![host, isFlipped];
            let left = f64::from(f32::from(clipped.left()));
            let top = f64::from(f32::from(clipped.top()));
            let width = f64::from(f32::from(clipped.size.width));
            let height = f64::from(f32::from(clipped.size.height));
            let frame = Rect { origin: Point { x: left, y: if flipped.as_bool() { top } else { host_bounds.size.height-top-height } }, size: Size { width, height } };
            let _: () = msg_send![&*surface.container, setFrame: frame];
            let web_frame = Rect { origin: Point { x: f64::from(f32::from(bounds.left()))-left, y: height-f64::from(f32::from(bounds.bottom()))+top }, size: Size { width: f64::from(f32::from(bounds.size.width)), height: f64::from(f32::from(bounds.size.height)) } };
            let _: () = msg_send![&*surface.web, setFrame: web_frame];
        });
    }

    pub(super) fn expand(id: &str) {
        SURFACES.with(|surfaces| unsafe {
            let mut surfaces = surfaces.borrow_mut();
            let Some(surface) = surfaces.get_mut(id) else { return; };
            if surface.expanded.is_some() { return; }
            let allocated: Allocated<AnyObject> = msg_send![class!(NSWindow), alloc];
            let rect = Rect { origin: Point { x: 100.0, y: 100.0 }, size: Size { width: 1024.0, height: 576.0 } };
            let window: Retained<AnyObject> = msg_send![allocated, initWithContentRect: rect, styleMask: 15usize, backing: 2usize, defer: Bool::NO];
            let _: () = msg_send![&*window, setReleasedWhenClosed: Bool::NO];
            let _: () = msg_send![&*window, setContentView: &*surface.web];
            if crate::shot::background() {
                let _: () = msg_send![&*window, orderBack: std::ptr::null::<AnyObject>()];
            } else {
                let _: () = msg_send![&*window, makeKeyAndOrderFront: std::ptr::null::<AnyObject>()];
            }
            surface.expanded = Some(window);
        });
    }
}
