use super::*;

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
        v_flex().w_full().min_w(px(320.0)).child(heading).child(
            canvas(move |bounds, window, _| {
                #[cfg(target_os = "macos")]
                native::place(&id, bounds, window);
                #[cfg(not(target_os = "macos"))]
                let _ = (&id, bounds, window);
            }, |_, _, _, _| {}).w_full().h(px(320.0)),
        ).into_any_element()
    }
}

pub(super) fn retain(ids: &[String]) {
    #[cfg(target_os = "macos")]
    native::retain(ids);
    #[cfg(not(target_os = "macos"))]
    let _ = ids;
}

pub(super) fn snapshot(id: &str) {
    #[cfg(target_os = "macos")]
    if crate::preview::active() {
        native::snapshot(id);
    }
    #[cfg(not(target_os = "macos"))]
    let _ = id;
}

#[cfg(target_os = "macos")]
mod native {
    use gpui::{Bounds, Pixels, Window};
    use objc2::{class, msg_send};
    use objc2::encode::{Encode, Encoding};
    use objc2::rc::{Allocated, Retained};
    use objc2::runtime::{AnyObject, Bool};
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

    pub(super) fn retain(ids: &[String]) {
        SURFACES.with(|surfaces| surfaces.borrow_mut().retain(|id, _| ids.contains(id)));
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
                let allocated: Allocated<AnyObject> = msg_send![class!(WKWebView), alloc];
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
            let _: () = msg_send![&*window, makeKeyAndOrderFront: std::ptr::null::<AnyObject>()];
            surface.expanded = Some(window);
        });
    }
}
