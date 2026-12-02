use super::*;

#[cfg(target_os = "macos")]
#[path = "computer_acceptance.rs"]
mod acceptance;

impl FennecWindow {
    pub(super) fn computer_message(&self, computer: &board::ComputerMessage, _window: &mut Window) -> AnyElement {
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
        v_flex().w(px(640.0)).max_w_full().min_w(px(320.0)).child(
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
    use objc2::runtime::{AnyClass, AnyObject, Bool, ClassBuilder, Sel, MessageReceiver};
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

    struct Surface { container: Retained<AnyObject>, web: Retained<AnyObject>, expanded: Option<Retained<AnyObject>>, closing: bool, inline_frame: Rect }
    impl Drop for Surface {
        fn drop(&mut self) { unsafe {
            let _: () = msg_send![&*self.web, stopLoading];
            let _: () = msg_send![&*self.web, removeFromSuperview];
            let _: () = msg_send![&*self.container, removeFromSuperview];
            if let Some(overlay) = &self.expanded { let _: () = msg_send![&**overlay, removeFromSuperview]; }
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
        if escape(web, event) { return Bool::YES; }
        if paste(web, event) { return Bool::YES; }
        unsafe { msg_send![super(web, class!(WKWebView)), performKeyEquivalent: event] }
    }

    unsafe extern "C-unwind" fn local_key_equivalent(web: &AnyObject, _: Sel, event: &AnyObject) -> Bool {
        Bool::new(escape(web, event) || paste(web, event))
    }

    unsafe extern "C-unwind" fn key_down(web: &AnyObject, _: Sel, event: &AnyObject) {
        if escape(web, event) { return; }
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
                builder.add_method(sel!(fennecPerformKeyEquivalent:), local_key_equivalent as unsafe extern "C-unwind" fn(_, _, _) -> _);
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
            Some("collapse") => collapse(id),
            _ => {}
        }
        let views = SURFACES.with(|surfaces| {
            let surfaces = surfaces.borrow();
            surfaces.get(id).map(|surface| (surface.web.clone(), surface.expanded.as_ref().unwrap_or(&surface.container).clone()))
        });
        if let Some((web, container)) = views {
            super::acceptance::perform(&web, &container, &command, &path);
        } else {
            let _ = std::fs::write(format!("{}.computer-result.json", path.display()), "{\"surface\":false}");
        }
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
                let controller: Retained<AnyObject> = msg_send![&*configuration, userContentController];
                let handler: Retained<AnyObject> = msg_send![handler_class(), new];
                let handler_name = NSString::from_str("computer");
                let _: () = msg_send![&*controller, addScriptMessageHandler: &*handler, name: &*handler_name];
                let store: Retained<AnyObject> = msg_send![class!(WKWebsiteDataStore), nonPersistentDataStore];
                let _: () = msg_send![&*configuration, setWebsiteDataStore: &*store];
                let allocated: Allocated<AnyObject> = msg_send![web_class(), alloc];
                let web: Retained<AnyObject> = msg_send![allocated, initWithFrame: Rect::default(), configuration: &*configuration];
                let container: Retained<AnyObject> = msg_send![preview_class(), new];
                let _: () = msg_send![&*container, setWantsLayer: Bool::YES];
                let layer: Retained<AnyObject> = msg_send![&*container, layer];
                let _: () = msg_send![&*layer, setMasksToBounds: Bool::YES];
                let _: () = msg_send![&*layer, setCornerRadius: 12.0f64];
                let _: () = msg_send![&*layer, setBorderWidth: 1.0f64];
                let color: Retained<AnyObject> = msg_send![class!(NSColor), separatorColor];
                let color: *const std::ffi::c_void = msg_send![&*color, CGColor];
                let _: () = msg_send![&*layer, setBorderColor: color];
                let _: () = msg_send![&*container, addSubview: &*web];
                let reconnecting = super::t("computer_reconnecting").as_bytes().iter().map(|byte| format!("%{byte:02X}")).collect::<String>();
                let address = NSString::from_str(&format!("http://127.0.0.1:47824/s/{id}?reconnecting={reconnecting}"));
                let url: Retained<AnyObject> = msg_send![class!(NSURL), URLWithString: &*address];
                let request: Retained<AnyObject> = msg_send![class!(NSURLRequest), requestWithURL: &*url];
                let _: *mut AnyObject = msg_send![&*web, loadRequest: &*request];
                Surface { container, web, expanded: None, closing: false, inline_frame: Rect::default() }
            });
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
            surface.inline_frame = web_frame;
            if let Some(overlay) = &surface.expanded {
                let _: () = msg_send![host, addSubview: &**overlay];
            } else {
                let _: () = msg_send![&*surface.web, setFrame: web_frame];
            }
        });
    }

    pub(super) fn expand(id: &str) {
        SURFACES.with(|surfaces| unsafe {
            let mut surfaces = surfaces.borrow_mut();
            let Some(surface) = surfaces.get_mut(id) else { return; };
            if surface.expanded.is_some() { return; }
            let host: Retained<AnyObject> = msg_send![&*surface.container, superview];
            let rect: Rect = msg_send![&*host, bounds];
            let allocated: Allocated<AnyObject> = msg_send![overlay_class(), alloc];
            let overlay: Retained<AnyObject> = msg_send![allocated, initWithFrame: rect];
            let _: () = msg_send![&*overlay, setAutoresizingMask: 18usize];
            let _: () = msg_send![&*overlay, setWantsLayer: Bool::YES];
            let layer: Retained<AnyObject> = msg_send![&*overlay, layer];
            let color: Retained<AnyObject> = msg_send![class!(NSColor), colorWithWhite: 0.0f64, alpha: 0.86f64];
            let color: *const std::ffi::c_void = msg_send![&*color, CGColor];
            let _: () = msg_send![&*layer, setBackgroundColor: color];
            let frame = Rect { origin: Point { x: 12.0, y: 12.0 }, size: Size { width: (rect.size.width-24.0).max(1.0), height: (rect.size.height-64.0).max(1.0) } };
            let _: () = msg_send![&*overlay, addSubview: &*surface.web];
            let _: () = msg_send![&*surface.web, setFrame: frame];
            let _: () = msg_send![&*surface.web, setAutoresizingMask: 18usize];
            let _: () = msg_send![&*surface.web, setWantsLayer: Bool::YES];
            let web_layer: Retained<AnyObject> = msg_send![&*surface.web, layer];
            let _: () = msg_send![&*web_layer, setCornerRadius: 12.0f64];
            let _: () = msg_send![&*web_layer, setMasksToBounds: Bool::YES];
            let title = NSString::from_str("×");
            let button: Retained<AnyObject> = msg_send![class!(NSButton), buttonWithTitle: &*title, target: &*overlay, action: sel!(closeComputer:)];
            let button_frame = Rect { origin: Point { x: rect.size.width-48.0, y: rect.size.height-44.0 }, size: Size { width: 32.0, height: 32.0 } };
            let _: () = msg_send![&*button, setFrame: button_frame];
            let _: () = msg_send![&*button, setAutoresizingMask: 9usize];
            let _: () = msg_send![&*button, setBordered: Bool::NO];
            let white: Retained<AnyObject> = msg_send![class!(NSColor), whiteColor];
            let _: () = msg_send![&*button, setContentTintColor: &*white];
            let label = NSString::from_str(&super::t("close"));
            let _: () = msg_send![&*button, setAccessibilityLabel: &*label];
            let _: () = msg_send![&*button, setToolTip: &*label];
            let _: () = msg_send![&*overlay, addSubview: &*button];
            let _: () = msg_send![&*host, addSubview: &*overlay];
            let window: Retained<AnyObject> = msg_send![&*host, window];
            let _: Bool = msg_send![&*window, makeFirstResponder: &*surface.web];
            mode(&surface.web, true);
            fade(&overlay, true);
            surface.expanded = Some(overlay);
        });
    }

    fn fade(view: &AnyObject, entering: bool) {
        unsafe {
            let key = NSString::from_str("opacity");
            let animation: Retained<AnyObject> = msg_send![class!(CABasicAnimation), animationWithKeyPath: &*key];
            let from: Retained<AnyObject> = msg_send![class!(NSNumber), numberWithDouble: if entering { 0.0f64 } else { 1.0f64 }];
            let to: Retained<AnyObject> = msg_send![class!(NSNumber), numberWithDouble: if entering { 1.0f64 } else { 0.0f64 }];
            let _: () = msg_send![&*animation, setFromValue: &*from];
            let _: () = msg_send![&*animation, setToValue: &*to];
            let curve = if entering { super::super::motion::DIALOG_CURVE } else { super::super::motion::EXIT };
            let timing: *mut AnyObject = class!(CAMediaTimingFunction).send_message(Sel::register(c"functionWithControlPoints::::"), (curve.0, curve.1, curve.2, curve.3));
            let timing = Retained::retain(timing).unwrap();
            let _: () = msg_send![&*animation, setTimingFunction: &*timing];
            let duration = super::super::motion::exit_duration(if entering { super::super::motion::DIALOG.duration } else { super::super::motion::DIALOG_OUT });
            let _: () = msg_send![&*animation, setDuration: duration.as_secs_f64()];
            let layer: Retained<AnyObject> = msg_send![view, layer];
            let _: () = msg_send![&*layer, setOpacity: if entering { 1.0f32 } else { 0.0f32 }];
            let _: () = msg_send![&*layer, addAnimation: &*animation, forKey: &*key];
        }
    }

    fn collapse(id: &str) {
        SURFACES.with(|surfaces| unsafe {
            let mut surfaces = surfaces.borrow_mut();
            let Some(surface) = surfaces.get_mut(id) else { return; };
            let Some(overlay) = &surface.expanded else { return; };
            if surface.closing { return; }
            surface.closing = true;
            mode(&surface.web, false);
            fade(overlay, false);
            let _: () = msg_send![&**overlay, performSelector: sel!(finishClose:), withObject: std::ptr::null::<AnyObject>(), afterDelay: super::super::motion::exit_duration(super::super::motion::DIALOG_OUT).as_secs_f64()];
        });
    }

    fn surface_id(view: &AnyObject) -> Option<String> {
        SURFACES.with(|surfaces| surfaces.borrow().iter().find(|(_, surface)| {
            std::ptr::eq(&*surface.web, view) || std::ptr::eq(&*surface.container, view) || surface.expanded.as_ref().is_some_and(|overlay| std::ptr::eq(&**overlay, view))
        }).map(|(id, _)| id.clone()))
    }

    fn mode(web: &AnyObject, interactive: bool) {
        unsafe {
            let script = NSString::from_str(if interactive { "window.fennecComputerMode?.(true)" } else { "window.fennecComputerMode?.(false)" });
            let _: () = msg_send![web, evaluateJavaScript: &*script, completionHandler: std::ptr::null::<AnyObject>()];
        }
    }

    unsafe extern "C-unwind" fn script_message(_: &AnyObject, _: Sel, _: &AnyObject, message: &AnyObject) {
        unsafe {
            let web: Option<Retained<AnyObject>> = msg_send![message, webView];
            let Some(web) = web else { return; };
            let body: Retained<AnyObject> = msg_send![message, body];
            let body: Retained<NSString> = msg_send![&*body, description];
            match body.to_string().as_str() {
                "ready" => {
                    if let Some(id) = surface_id(&web) {
                        let interactive = SURFACES.with(|surfaces| surfaces.borrow().get(&id).is_some_and(|surface| surface.expanded.is_some() && !surface.closing));
                        mode(&web, interactive);
                    }
                }
                "close" => { if let Some(id) = surface_id(&web) { collapse(&id); } }
                "blur" => {
                    let window: Option<Retained<AnyObject>> = msg_send![&*web, window];
                    if let Some(window) = window {
                        let host: Retained<AnyObject> = msg_send![&*window, contentView];
                        let _: Bool = msg_send![&*window, makeFirstResponder: &*host];
                    }
                }
                _ => {}
            }
        }
    }

    fn handler_class() -> &'static AnyClass {
        static CLASS: std::sync::OnceLock<&'static AnyClass> = std::sync::OnceLock::new();
        CLASS.get_or_init(|| {
            let mut builder = ClassBuilder::new(c"FennecComputerMessages", class!(NSObject)).unwrap();
            unsafe { builder.add_method(sel!(userContentController:didReceiveScriptMessage:), script_message as unsafe extern "C-unwind" fn(_, _, _, _)); }
            builder.register()
        })
    }

    fn escape(web: &AnyObject, event: &AnyObject) -> bool {
        let code: u16 = unsafe { msg_send![event, keyCode] };
        if code != 53 { return false; }
        if let Some(id) = surface_id(web) { collapse(&id); return true; }
        false
    }

    unsafe extern "C-unwind" fn preview_hit(view: &AnyObject, _: Sel, point: Point) -> *mut AnyObject {
        let hit: *mut AnyObject = unsafe { msg_send![super(view, class!(NSView)), hitTest: point] };
        if hit.is_null() { hit } else { view as *const AnyObject as *mut AnyObject }
    }

    unsafe extern "C-unwind" fn preview_click(view: &AnyObject, _: Sel, _: &AnyObject) {
        if let Some(id) = surface_id(view) { expand(&id); }
    }

    unsafe extern "C-unwind" fn overlay_close(view: &AnyObject, _: Sel, _: *mut AnyObject) {
        if let Some(id) = surface_id(view) { collapse(&id); }
    }

    unsafe extern "C-unwind" fn finish_close(view: &AnyObject, _: Sel, _: *mut AnyObject) {
        let Some(id) = surface_id(view) else { return; };
        SURFACES.with(|surfaces| unsafe {
            let mut surfaces = surfaces.borrow_mut();
            let Some(surface) = surfaces.get_mut(&id) else { return; };
            let _: () = msg_send![&*surface.web, setAutoresizingMask: 0usize];
            let _: () = msg_send![&*surface.container, addSubview: &*surface.web];
            let _: () = msg_send![&*surface.web, setFrame: surface.inline_frame];
            let window: Retained<AnyObject> = msg_send![&*surface.container, window];
            let host: Retained<AnyObject> = msg_send![&*surface.container, superview];
            let _: Bool = msg_send![&*window, makeFirstResponder: &*host];
            let _: () = msg_send![view, removeFromSuperview];
            surface.expanded = None;
            surface.closing = false;
        });
    }

    fn preview_class() -> &'static AnyClass {
        static CLASS: std::sync::OnceLock<&'static AnyClass> = std::sync::OnceLock::new();
        CLASS.get_or_init(|| {
            let mut builder = ClassBuilder::new(c"FennecComputerPreview", class!(NSView)).unwrap();
            unsafe {
                builder.add_method(sel!(hitTest:), preview_hit as unsafe extern "C-unwind" fn(_, _, _) -> _);
                builder.add_method(sel!(mouseDown:), preview_click as unsafe extern "C-unwind" fn(_, _, _));
            }
            builder.register()
        })
    }

    fn overlay_class() -> &'static AnyClass {
        static CLASS: std::sync::OnceLock<&'static AnyClass> = std::sync::OnceLock::new();
        CLASS.get_or_init(|| {
            let mut builder = ClassBuilder::new(c"FennecComputerModal", class!(NSView)).unwrap();
            unsafe {
                builder.add_method(sel!(mouseDown:), overlay_close as unsafe extern "C-unwind" fn(_, _, _));
                builder.add_method(sel!(closeComputer:), overlay_close as unsafe extern "C-unwind" fn(_, _, _));
                builder.add_method(sel!(finishClose:), finish_close as unsafe extern "C-unwind" fn(_, _, _));
            }
            builder.register()
        })
    }
}
