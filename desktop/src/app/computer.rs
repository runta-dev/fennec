use super::*;

#[cfg(all(target_os = "macos", feature = "qa"))]
#[path = "computer_acceptance.rs"]
mod acceptance;

impl FennecWindow {
    #[cfg(target_os = "macos")]
    pub(super) fn follow_computer_endpoint(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            loop {
                let Ok(active) = this.update(cx, |_, _| native::active()) else { break; };
                if active {
                    let endpoint = cx.background_spawn(async { crate::control::computer_endpoint() }).await;
                    if this.update(cx, |_, cx| {
                        if native::set_endpoint(endpoint) { cx.notify(); }
                    }).is_err() { break; }
                }
                cx.background_executor().timer(Duration::from_secs(1)).await;
            }
        }));
    }

    /// The live frame of a message's screen; `None` once it ended (FEN-769:
    /// the message keeps its own text and ends in `computer_ended` instead).
    pub(super) fn computer_message(&self, computer: &board::ComputerMessage, _window: &mut Window) -> Option<AnyElement> {
        if status(&computer.state) != Status::Live {
            return None;
        }
        if self.covers_inline_computers() {
            return Some(div().w(px(640.0)).max_w_full().aspect_ratio(16.0 / 9.0).rounded(px(12.0)).bg(c("f_line")).into_any_element());
        }
        let id = computer.id.clone();
        let debug_id = computer.id.clone();
        v_flex()
            .debug_selector(move || format!("computer-frame-{debug_id}"))
            .w(px(640.0))
            .max_w_full()
            .min_w_0()
            .rounded(px(12.0))
            .bg(c("f_line"))
            .child(
                canvas(|_, _, _| {}, move |bounds, _, window, cx| {
                    #[cfg(target_os = "macos")]
                    native::place(&id, bounds, window, cx);
                    #[cfg(not(target_os = "macos"))]
                    let _ = (&id, bounds, window, cx);
                })
                .w_full()
                .aspect_ratio(16.0 / 9.0),
            )
            .into_any_element()
            .into()
    }

    /// FEN-769 (#2949): an ended screen leaves one quiet status at the
    /// message's bottom right, like a settled card's, saying what ended
    /// ("Screen sharing ended"), never a bare "✓ Done".
    pub(super) fn computer_ended(&self, label: String) -> AnyElement {
        self.state_badge(false, label, None, 12.0)
    }
}

/// FEN-645: what a browser message shows. `active` is the live frame;
/// `done` is the agent finishing it (the sign-in or task it was for is
/// over); anything else (the browser was closed,
/// its session ended or the cloud computer restarted) is closed for good,
/// since a closed browser can't be reopened.
#[derive(Debug, PartialEq, Eq)]
pub(super) enum Status { Live, Done, Closed }

pub(super) fn status(state: &str) -> Status {
    match state {
        "active" => Status::Live,
        "done" => Status::Done,
        _ => Status::Closed,
    }
}

/// FEN-769: the status an ended screen leaves on its message: the agent
/// finishing it ends the screen sharing; anything else closed the browser
/// (FEN-645). `None` while it is live.
#[cfg(test)]
pub(super) fn ended_label(state: &str) -> Option<String> {
    ended_label_for(state, true)
}

/// FEN-921: like `ended_label`, but treats an earlier `active` screen
/// superseded by a newer one (`!is_live`) as ended so only the latest live
/// screen in the channel renders a frame.
pub(super) fn ended_label_for(state: &str, is_live: bool) -> Option<String> {
    match status(state) {
        Status::Live if is_live => None,
        Status::Live | Status::Done => Some(t("computer_ended")),
        Status::Closed => Some(t("computer_closed")),
    }
}

/// FEN-645: the frame's page while this Mac can't reach the browser yet
/// (no endpoint): the same restrained status as a dropped connection, not a
/// blank box. The text is escaped; the page loads nothing else.
pub(super) fn waiting_page(text: &str) -> String {
    let text = text.replace('&', "&amp;").replace('<', "&lt;").replace('>', "&gt;");
    format!("<!doctype html><html><head><meta charset=\"utf-8\"><style>html,body{{margin:0;height:100%;background:transparent}}#status{{position:absolute;inset:0;background:#8881;color:#888;font:13px system-ui;text-align:center;padding-top:calc(50vh + 24px);box-sizing:border-box}}#status:after{{content:'';position:absolute;left:calc(50% - 9px);top:calc(50% - 9px);width:16px;height:16px;border:2px solid #8884;border-top-color:#888;border-radius:50%;animation:spin 1s linear infinite}}@keyframes spin{{to{{transform:rotate(360deg)}}}}@media(prefers-reduced-motion:reduce){{#status:after{{animation:none}}}}</style></head><body><div id=\"status\" role=\"status\">{text}</div></body></html>")
}

/// FEN-921: only the latest live agent non-system computer message in a
/// channel renders the cloud computer stream; any earlier still-active
/// message is treated as superseded so two identical frames never stack.
pub(super) fn live_message_id(messages: &[&board::MainMessage]) -> Option<u64> {
    messages
        .iter()
        .rev()
        .filter(|message| message.agent && !message.system)
        .find(|message| message.computer.as_ref().is_some_and(|computer| status(&computer.state) == Status::Live))
        .map(|message| message.id)
}

/// FEN-706 / FEN-921: only the single latest live agent non-system message can
/// render an inline computer surface. Keeping retention aligned with the row
/// renderer prevents stale or duplicate native WebViews from surviving.
pub(super) fn active_ids(messages: &[&board::MainMessage]) -> Vec<String> {
    let Some(live_id) = live_message_id(messages) else {
        return Vec::new();
    };
    messages
        .iter()
        .find(|message| message.id == live_id)
        .and_then(|message| message.computer.as_ref())
        .map(|computer| vec![computer.id.clone()])
        .unwrap_or_default()
}

/// FEN-1198: every live (`active`) agent non-system computer screen in the
/// channel. Used by `retain_live` so an already-expanded fullscreen screen the
/// user is operating is never dropped just because another active screen
/// arrived in the same channel.
pub(super) fn all_active_ids(messages: &[&board::MainMessage]) -> Vec<String> {
    messages
        .iter()
        .filter(|message| message.agent && !message.system)
        .filter_map(|message| message.computer.as_ref())
        .filter(|computer| status(&computer.state) == Status::Live)
        .map(|computer| computer.id.clone())
        .collect()
}

/// Pure geometry for an inline native computer surface clipped to the channel
/// scroll viewport (`mask`).
#[derive(Debug, Clone, Copy, PartialEq)]
pub(super) struct InlineGeometry {
    pub container_x: f64,
    pub container_y: f64,
    pub container_w: f64,
    pub container_h: f64,
    pub web_x: f64,
    pub web_y: f64,
    pub web_w: f64,
    pub web_h: f64,
    pub hidden: bool,
}

pub(super) fn inline_geometry(bounds: Bounds<Pixels>, mask: Bounds<Pixels>, host_height: f64, flipped: bool) -> InlineGeometry {
    let clipped = bounds.intersect(&mask);
    let left = f64::from(f32::from(clipped.left()));
    let top = f64::from(f32::from(clipped.top()));
    let width = f64::from(f32::from(clipped.size.width)).max(0.0);
    let height = f64::from(f32::from(clipped.size.height)).max(0.0);
    let container_y = if flipped { top } else { host_height - top - height };
    let web_x = f64::from(f32::from(bounds.left())) - left;
    let web_y = height - f64::from(f32::from(bounds.bottom())) + top;
    let web_w = f64::from(f32::from(bounds.size.width)).max(0.0);
    let web_h = f64::from(f32::from(bounds.size.height)).max(0.0);
    InlineGeometry {
        container_x: left,
        container_y,
        container_w: width,
        container_h: height,
        web_x,
        web_y,
        web_w,
        web_h,
        hidden: width <= 0.0 || height <= 0.0,
    }
}

pub(super) fn occlude(bounds: Option<Bounds<Pixels>>, window: &Window) {
    #[cfg(target_os = "macos")]
    native::occlude(0, bounds, 12.0, window);
    #[cfg(not(target_os = "macos"))]
    let _ = (bounds, window);
}

/// FEN-706: cuts out the unified message/sidebar context menu from inline
/// computer surfaces so the native WebView never paints over right-click menus.
pub(super) fn occlude_menu(bounds: Option<Bounds<Pixels>>, window: &Window) {
    #[cfg(target_os = "macos")]
    native::occlude(1, bounds, 16.0, window);
    #[cfg(not(target_os = "macos"))]
    let _ = (bounds, window);
}

pub(super) fn retain(ids: &[String]) {
    retain_live(ids, ids);
}

pub(super) fn retain_live(inline_ids: &[String], live_ids: &[String]) {
    #[cfg(target_os = "macos")]
    native::retain_live(inline_ids, live_ids);
    #[cfg(not(target_os = "macos"))]
    let _ = (inline_ids, live_ids);
}

/// FEN-676: hides inline browser surfaces while a modal covers the channel
/// pane without rebuilding the channel list underneath.
pub(super) fn hide_inline() {
    #[cfg(target_os = "macos")]
    native::hide_inline();
}

#[cfg(feature = "qa")]
pub(super) fn snapshot(id: &str) {
    #[cfg(target_os = "macos")]
    if crate::preview::active() || crate::shot::background() {
        native::snapshot(id);
    }
    #[cfg(not(target_os = "macos"))]
    let _ = id;
}

#[cfg(feature = "qa")]
pub(super) fn probe(id: &str) {
    #[cfg(target_os = "macos")]
    if crate::shot::background() { native::probe(id); }
    #[cfg(not(target_os = "macos"))]
    let _ = id;
}

#[cfg(target_os = "macos")]
mod native {
    use gpui::{px, AppContext as _, Bounds, Pixels, Window};
    use objc2::{class, msg_send, sel};
    use objc2::encode::{Encode, Encoding, RefEncode};
    use objc2::rc::{Allocated, Retained};
    use objc2::runtime::{AnyClass, AnyObject, Bool, ClassBuilder, Sel, MessageReceiver};
    use objc2_foundation::NSString;
    use raw_window_handle::{HasWindowHandle, RawWindowHandle};
    use std::cell::RefCell;
    use std::collections::HashMap;

    #[link(name = "WebKit", kind = "framework")]
    unsafe extern "C" {}

    #[repr(C)]
    #[derive(Clone, Copy, Default, PartialEq)]
    struct Point { x: f64, y: f64 }
    #[repr(C)]
    #[derive(Clone, Copy, Default, PartialEq)]
    struct Size { width: f64, height: f64 }
    #[repr(C)]
    #[derive(Clone, Copy, Default, PartialEq)]
    struct Rect { origin: Point, size: Size }
    unsafe impl Encode for Point { const ENCODING: Encoding = Encoding::Struct("CGPoint", &[f64::ENCODING, f64::ENCODING]); }
    unsafe impl Encode for Size { const ENCODING: Encoding = Encoding::Struct("CGSize", &[f64::ENCODING, f64::ENCODING]); }
    unsafe impl Encode for Rect { const ENCODING: Encoding = Encoding::Struct("CGRect", &[Point::ENCODING, Size::ENCODING]); }
    /// Opaque Core Graphics objects, typed so objc2's debug-build checks
    /// match `^{CGColor=}` / `^{CGPath=}` instead of panicking on `^v`.
    #[repr(C)]
    struct CGColor { _private: [u8; 0] }
    #[repr(C)]
    struct CGPath { _private: [u8; 0] }
    unsafe impl RefEncode for CGColor { const ENCODING_REF: Encoding = Encoding::Pointer(&Encoding::Struct("CGColor", &[])); }
    unsafe impl RefEncode for CGPath { const ENCODING_REF: Encoding = Encoding::Pointer(&Encoding::Struct("CGPath", &[])); }

    struct Surface { container: Retained<AnyObject>, web: Retained<AnyObject>, expanded: Option<Retained<AnyObject>>, closing: bool, placed: bool, inline_frame: Rect, clip_frame: Rect, chrome: String }
    impl Drop for Surface {
        fn drop(&mut self) { unsafe {
            restore_focus(&self.web, &self.container);
            let script = NSString::from_str("window.fennecComputerStop?.()");
            let _: () = msg_send![&*self.web, evaluateJavaScript: &*script, completionHandler: std::ptr::null::<AnyObject>()];
            let _: () = msg_send![&*self.web, stopLoading];
            let blank = NSString::from_str("about:blank");
            let url: *mut AnyObject = msg_send![class!(NSURL), URLWithString: &*blank];
            let request: *mut AnyObject = msg_send![class!(NSURLRequest), requestWithURL: url];
            let _: *mut AnyObject = msg_send![&*self.web, loadRequest: request];
            let _: () = msg_send![&*self.web, removeFromSuperview];
            let _: () = msg_send![&*self.container, removeFromSuperview];
            if let Some(overlay) = &self.expanded { let _: () = msg_send![&**overlay, removeFromSuperview]; }
        } }
    }
    thread_local! { static SURFACES: RefCell<HashMap<String, Surface>> = RefCell::new(HashMap::new()); }
    thread_local! { static ENDPOINT: RefCell<Option<String>> = const { RefCell::new(None) }; }
    thread_local! { static OCCLUSION: RefCell<[Option<(Rect, f64)>; 2]> = const { RefCell::new([None, None]) }; }

    pub(super) fn occlude(slot: usize, bounds: Option<Bounds<Pixels>>, radius: f64, _window: &Window) {
        let rect = bounds.map(|bounds| (Rect {
            origin: Point { x: f64::from(f32::from(bounds.left())), y: f64::from(f32::from(bounds.top())) },
            size: Size { width: f64::from(f32::from(bounds.size.width)), height: f64::from(f32::from(bounds.size.height)) },
        }, radius));
        OCCLUSION.with(|current| current.borrow_mut()[slot] = rect);
        SURFACES.with(|surfaces| { for surface in surfaces.borrow().values() { apply_mask(surface); } });
    }

    fn apply_mask(surface: &Surface) { unsafe {
        let layer: Retained<AnyObject> = msg_send![&*surface.container, layer];
        let occlusions = OCCLUSION.with(|current| *current.borrow());
        if surface.expanded.is_some() || occlusions.iter().all(Option::is_none) {
            let _: () = msg_send![&*layer, setMask: std::ptr::null::<AnyObject>()];
            return;
        }
        let bounds: Rect = msg_send![&*surface.container, bounds];
        let host: Retained<AnyObject> = msg_send![&*surface.container, superview];
        let host_bounds: Rect = msg_send![&*host, bounds];
        let flipped: Bool = msg_send![&*host, isFlipped];
        let top = if flipped.as_bool() { surface.clip_frame.origin.y } else { host_bounds.size.height - surface.clip_frame.origin.y - surface.clip_frame.size.height };
        let path: Retained<AnyObject> = msg_send![class!(NSBezierPath), bezierPathWithRect: bounds];
        for (occlusion, radius) in occlusions.into_iter().flatten() {
            let hole = Rect { origin: Point { x: occlusion.origin.x - surface.clip_frame.origin.x, y: bounds.size.height - (occlusion.origin.y - top) - occlusion.size.height }, size: occlusion.size };
            let _: () = msg_send![&*path, appendBezierPathWithRoundedRect: hole, xRadius: radius, yRadius: radius];
        }
        let shape: Retained<AnyObject> = msg_send![class!(CAShapeLayer), layer];
        let cg_path: *const CGPath = msg_send![&*path, CGPath];
        let _: () = msg_send![&*shape, setPath: cg_path];
        let rule = NSString::from_str("even-odd");
        let _: () = msg_send![&*shape, setFillRule: &*rule];
        let _: () = msg_send![&*layer, setMask: &*shape];
    } }

    pub(super) fn active() -> bool { SURFACES.with(|surfaces| !surfaces.borrow().is_empty()) }

    pub(super) fn set_endpoint(endpoint: Option<String>) -> bool {
        ENDPOINT.with(|current| {
            if *current.borrow() == endpoint { return false; }
            *current.borrow_mut() = endpoint.clone();
            SURFACES.with(|surfaces| {
                for (id, surface) in surfaces.borrow().iter() { load(&surface.web, id, endpoint.as_deref()); }
            });
            true
        })
    }

    fn load(web: &AnyObject, id: &str, endpoint: Option<&str>) { unsafe {
        let Some(endpoint) = endpoint else {
            let html = NSString::from_str(&super::waiting_page(&super::t("computer_reconnecting")));
            let _: *mut AnyObject = msg_send![web, loadHTMLString: &*html, baseURL: std::ptr::null::<AnyObject>()];
            return;
        };
        let reconnecting = super::t("computer_reconnecting").as_bytes().iter().map(|byte| format!("%{byte:02X}")).collect::<String>();
        let address = NSString::from_str(&format!("{endpoint}/s/{id}?reconnecting={reconnecting}"));
        let url: Retained<AnyObject> = msg_send![class!(NSURL), URLWithString: &*address];
        let request: Retained<AnyObject> = msg_send![class!(NSURLRequest), requestWithURL: &*url];
        let _: *mut AnyObject = msg_send![web, loadRequest: &*request];
    } }

    /// FEN-606: how long a card must be in view and still before its live
    /// browser is made. Making the first WKWebView costs ~100 ms on the main
    /// thread (WebKit's process pool, a web content process, attaching to the
    /// window), which used to land in whatever frame first painted the card:
    /// while scrolling, even one where the card was in the list's margin,
    /// clipped away. Until then the card shows its background.
    const STILL: std::time::Duration = std::time::Duration::from_millis(150);

    /// A card waiting to hold still: where it was painted, since when, and
    /// whether a frame to look again is on its way.
    struct Waiting { bounds: Bounds<Pixels>, since: std::time::Instant, asked: bool }

    thread_local! {
        static WAITING: RefCell<HashMap<String, Waiting>> = RefCell::new(HashMap::new());
        /// Surfaces a `computer-probe` asked for: made at once.
        #[cfg(feature = "qa")]
        static WANTED: RefCell<std::collections::HashSet<String>> = RefCell::new(Default::default());
    }

    /// Whether `id`'s browser may be made in this paint; otherwise asks for
    /// a frame once it may have held still.
    fn ready(id: &str, bounds: Bounds<Pixels>, visible: bool, window: &Window, cx: &mut gpui::App) -> bool {
        #[cfg(feature = "qa")]
        if WANTED.with(|wanted| wanted.borrow().contains(id)) {
            WAITING.with(|waiting| waiting.borrow_mut().remove(id));
            return true;
        }
        if !visible {
            WAITING.with(|waiting| waiting.borrow_mut().remove(id));
            return false;
        }
        let now = std::time::Instant::now();
        let ask = WAITING.with(|waiting| {
            let mut waiting = waiting.borrow_mut();
            let entry = waiting.entry(id.to_owned()).or_insert(Waiting { bounds, since: now, asked: false });
            if entry.bounds != bounds {
                entry.bounds = bounds;
                entry.since = now;
            }
            if now.duration_since(entry.since) >= STILL {
                waiting.remove(id);
                return None;
            }
            let ask = !entry.asked;
            entry.asked = true;
            Some(ask)
        });
        match ask {
            None => true,
            Some(ask) => {
                if ask {
                    let handle = window.window_handle();
                    let id = id.to_owned();
                    cx.spawn(async move |cx| {
                        cx.background_executor().timer(STILL).await;
                        WAITING.with(|waiting| {
                            if let Some(entry) = waiting.borrow_mut().get_mut(&id) {
                                entry.asked = false;
                            }
                        });
                        let _ = cx.update_window(handle, |_, window, _| window.refresh());
                    })
                    .detach();
                }
                false
            }
        }
    }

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

    /// FEN-1199: the cloud browser runs on Linux, where copy is Ctrl+C. noVNC
    /// forwards ⌘ as Super, so ⌘C/⌘X/⌘A never reached Chromium as a copy,
    /// cut or select-all. While the screen is open for input these become
    /// the remote Ctrl shortcut; the copied text comes back as a `clipboard`
    /// script message.
    fn shortcut(web: &AnyObject, event: &AnyObject) -> bool {
        let (flags, code): (usize, u16) = unsafe { (msg_send![event, modifierFlags], msg_send![event, keyCode]) };
        if flags & (1 << 20) == 0 || flags & ((1 << 17) | (1 << 18) | (1 << 19)) != 0 { return false; }
        let key = match code { 8 => "c", 7 => "x", 0 => "a", _ => return false };
        let Some(id) = surface_id(web) else { return false; };
        let interactive = SURFACES.with(|surfaces| surfaces.borrow().get(&id).is_some_and(|surface| surface.expanded.is_some() && !surface.closing));
        if !interactive { return false; }
        unsafe {
            let script = NSString::from_str(&format!("window.fennecComputerShortcut?.('{key}')"));
            let _: () = msg_send![web, evaluateJavaScript: &*script, completionHandler: std::ptr::null::<AnyObject>()];
        }
        true
    }

    /// FEN-1199: text the remote browser copied, written to the Mac
    /// pasteboard as plain text only. The text is never logged.
    fn copy_to_pasteboard(body: &AnyObject) {
        unsafe {
            let is_dictionary: Bool = msg_send![body, isKindOfClass: class!(NSDictionary)];
            if !is_dictionary.as_bool() { return; }
            let key = NSString::from_str("clipboard");
            let text: Option<Retained<AnyObject>> = msg_send![body, objectForKey: &*key];
            let Some(text) = text else { return; };
            let is_string: Bool = msg_send![&*text, isKindOfClass: class!(NSString)];
            let length: usize = if is_string.as_bool() { msg_send![&*text, length] } else { 0 };
            if length == 0 { return; }
            let board: Retained<AnyObject> = msg_send![class!(NSPasteboard), generalPasteboard];
            let _: isize = msg_send![&*board, clearContents];
            let kind = NSString::from_str("public.utf8-plain-text");
            let _: Bool = msg_send![&*board, setString: &*text, forType: &*kind];
        }
    }

    unsafe extern "C-unwind" fn key_equivalent(web: &AnyObject, _: Sel, event: &AnyObject) -> Bool {
        if escape(web, event) { return Bool::YES; }
        if paste(web, event) { return Bool::YES; }
        if shortcut(web, event) { return Bool::YES; }
        unsafe { msg_send![super(web, class!(WKWebView)), performKeyEquivalent: event] }
    }

    unsafe extern "C-unwind" fn local_key_equivalent(web: &AnyObject, _: Sel, event: &AnyObject) -> Bool {
        Bool::new(escape(web, event) || paste(web, event) || shortcut(web, event))
    }

    unsafe extern "C-unwind" fn key_down(web: &AnyObject, _: Sel, event: &AnyObject) {
        if escape(web, event) { return; }
        if !paste(web, event) && !shortcut(web, event) {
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

    #[cfg(feature = "qa")]
    pub(super) fn probe(id: &str) {
        WANTED.with(|wanted| wanted.borrow_mut().insert(id.to_owned()));
        let id = id.to_owned();
        let block = block2::RcBlock::new(move |_: *mut AnyObject| run_probe(&id));
        unsafe {
            let _: Retained<AnyObject> = msg_send![class!(NSTimer), scheduledTimerWithTimeInterval: 0.0f64, repeats: Bool::NO, block: &*block];
        }
    }

    #[cfg(feature = "qa")]
    fn run_probe(id: &str) {
        // FEN-606: not made yet: the next paint makes it and probes again.
        if !SURFACES.with(|surfaces| surfaces.borrow().contains_key(id)) { return; }
        WANTED.with(|wanted| wanted.borrow_mut().remove(id));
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

    #[cfg(feature = "qa")]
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

    /// FEN-706 / FEN-1198: drops inactive surfaces and hides every non-expanded
    /// surface before paint. An expanded fullscreen surface stays alive as long
    /// as its screen is still `active` on the board (`live_ids`), even if a
    /// newer active screen arrived in the channel.
    pub(super) fn retain_live(inline_ids: &[String], live_ids: &[String]) {
        WAITING.with(|waiting| waiting.borrow_mut().retain(|id, _| inline_ids.contains(id)));
        SURFACES.with(|surfaces| {
            let mut surfaces = surfaces.borrow_mut();
            surfaces.retain(|id, surface| {
                if surface.expanded.is_some() {
                    live_ids.contains(id)
                } else {
                    inline_ids.contains(id)
                }
            });
            for surface in surfaces.values_mut() {
                surface.placed = false;
                if surface.expanded.is_none() {
                    set_hidden(&surface.container, true);
                }
            }
        });
    }

    pub(super) fn hide_inline() {
        SURFACES.with(|surfaces| {
            for surface in surfaces.borrow().values() {
                if surface.expanded.is_none() {
                    set_hidden(&surface.container, true);
                }
            }
        });
    }

    pub(super) fn place(id: &str, bounds: Bounds<Pixels>, window: &Window, cx: &mut gpui::App) {
        if id.len() != 32 || !id.bytes().all(|value| value.is_ascii_hexdigit()) { return; }
        let Ok(handle) = HasWindowHandle::window_handle(window) else { return; };
        let RawWindowHandle::AppKit(handle) = handle.as_raw() else { return; };
        let host = unsafe { &*(handle.ns_view.as_ptr() as *const AnyObject) };
        let mask = window.content_mask().bounds;
        let clipped = bounds.intersect(&mask);
        let made = SURFACES.with(|surfaces| surfaces.borrow().contains_key(id));
        let visible = clipped.size.width > px(0.0) && clipped.size.height > px(0.0);
        if !made && !ready(id, bounds, visible, window, cx) { return; }
        #[cfg(feature = "qa")]
        let probing = !made && WANTED.with(|wanted| wanted.borrow().contains(id));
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
                let key = NSString::from_str("drawsBackground");
                let no: Retained<AnyObject> = msg_send![class!(NSNumber), numberWithBool: Bool::NO];
                let _: () = msg_send![&*web, setValue: &*no, forKey: &*key];
                let _: () = msg_send![&*web, setHidden: Bool::YES];
                let container: Retained<AnyObject> = msg_send![preview_class(), new];
                let _: () = msg_send![&*container, setWantsLayer: Bool::YES];
                let layer: Retained<AnyObject> = msg_send![&*container, layer];
                let _: () = msg_send![&*layer, setMasksToBounds: Bool::YES];
                let _: () = msg_send![&*layer, setCornerRadius: 12.0f64];
                let _: () = msg_send![&*layer, setBorderWidth: 1.0f64];
                let color: Retained<AnyObject> = msg_send![class!(NSColor), separatorColor];
                let color: *const CGColor = msg_send![&*color, CGColor];
                let _: () = msg_send![&*layer, setBorderColor: color];
                let _: () = msg_send![&*container, addSubview: &*web];
                ENDPOINT.with(|endpoint| load(&web, id, endpoint.borrow().as_deref()));
                let _: () = msg_send![host, addSubview: &*container];
                Surface { container, web, expanded: None, closing: false, placed: false, inline_frame: Rect::default(), clip_frame: Rect::default(), chrome: String::new() }
            });
            let chrome = chrome_options();
            if surface.chrome != chrome {
                install_chrome(&surface.web);
                surface.chrome = chrome;
            }
            let host_bounds: Rect = msg_send![host, bounds];
            let flipped: Bool = msg_send![host, isFlipped];
            let geo = super::inline_geometry(bounds, mask, host_bounds.size.height, flipped.as_bool());
            let frame = Rect { origin: Point { x: geo.container_x, y: geo.container_y }, size: Size { width: geo.container_w, height: geo.container_h } };
            let web_frame = Rect { origin: Point { x: geo.web_x, y: geo.web_y }, size: Size { width: geo.web_w, height: geo.web_h } };
            surface.placed = true;
            surface.inline_frame = web_frame;
            surface.clip_frame = frame;
            if let Some(overlay) = &surface.expanded {
                set_frame(overlay, host_bounds);
            } else {
                set_frame(&surface.container, frame);
                set_frame(&surface.web, web_frame);
                set_hidden(&surface.container, geo.hidden);
            }
            apply_mask(surface);
        });
        #[cfg(feature = "qa")]
        if probing {
            probe(id);
        }
    }

    pub(super) fn expand(id: &str) {
        SURFACES.with(|surfaces| unsafe {
            let mut surfaces = surfaces.borrow_mut();
            let Some(surface) = surfaces.get_mut(id) else { return; };
            if surface.expanded.is_some() { return; }
            let host: Retained<AnyObject> = msg_send![&*surface.container, superview];
            let rect: Rect = msg_send![&*host, bounds];
            let overlay = surface.container.clone();
            let identifier = NSString::from_str("fennec-computer-expanded");
            let _: () = msg_send![&*overlay, setIdentifier: &*identifier];
            set_frame(&overlay, rect);
            let _: () = msg_send![&*overlay, setAutoresizingMask: 18usize];
            let _: () = msg_send![&*overlay, setWantsLayer: Bool::YES];
            let layer: Retained<AnyObject> = msg_send![&*overlay, layer];
            let background: gpui::Rgba = crate::ui::c("f_bg").into();
            let color: Retained<AnyObject> = msg_send![class!(NSColor), colorWithSRGBRed: background.r as f64, green: background.g as f64, blue: background.b as f64, alpha: 1.0f64];
            let color: *const CGColor = msg_send![&*color, CGColor];
            let _: () = msg_send![&*layer, setBackgroundColor: color];
            let _: () = msg_send![&*layer, setCornerRadius: 0.0f64];
            let _: () = msg_send![&*layer, setBorderWidth: 0.0f64];
            let _: () = msg_send![&*layer, setZPosition: 2.0f64];
            let _: () = msg_send![&*layer, setMask: std::ptr::null::<AnyObject>()];
            let frame = Rect { origin: Point { x: 12.0, y: 12.0 }, size: Size { width: (rect.size.width-24.0).max(1.0), height: (rect.size.height-24.0).max(1.0) } };
            let _: () = msg_send![&*surface.web, setFrame: frame];
            let _: () = msg_send![&*surface.web, setAutoresizingMask: 18usize];
            let _: () = msg_send![&*surface.web, setWantsLayer: Bool::YES];
            let web_layer: Retained<AnyObject> = msg_send![&*surface.web, layer];
            let _: () = msg_send![&*web_layer, setCornerRadius: 12.0f64];
            let _: () = msg_send![&*web_layer, setMasksToBounds: Bool::YES];
            let _: () = msg_send![&*host, addSubview: &*overlay];
            let window: Retained<AnyObject> = msg_send![&*host, window];
            let _: Bool = msg_send![&*window, makeFirstResponder: &*surface.web];
            let _: () = msg_send![&*window, invalidateCursorRectsForView: &*host];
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
            restore_focus(&surface.web, &surface.container);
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
            let is_dictionary: Bool = msg_send![&*body, isKindOfClass: class!(NSDictionary)];
            if is_dictionary.as_bool() { copy_to_pasteboard(&body); return; }
            let body: Retained<NSString> = msg_send![&*body, description];
            match body.to_string().as_str() {
                "ready" => {
                    install_chrome(&web);
                    set_hidden(&web, false);
                    if let Some(id) = surface_id(&web) {
                        let interactive = SURFACES.with(|surfaces| surfaces.borrow().get(&id).is_some_and(|surface| surface.expanded.is_some() && !surface.closing));
                        mode(&web, interactive);
                    }
                }
                "close" => { if let Some(id) = surface_id(&web) { collapse(&id); } }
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
        if let Some(id) = surface_id(web) {
            let expanded = SURFACES.with(|surfaces| surfaces.borrow().get(&id).is_some_and(|surface| surface.expanded.is_some()));
            if expanded { collapse(&id); return true; }
        }
        false
    }

    unsafe extern "C-unwind" fn preview_hit(view: &AnyObject, _: Sel, point: Point) -> *mut AnyObject {
        let hit: *mut AnyObject = unsafe { msg_send![super(view, class!(NSView)), hitTest: point] };
        let identifier: Option<Retained<NSString>> = unsafe { msg_send![view, identifier] };
        let expanded = identifier.is_some_and(|identifier| identifier.to_string() == "fennec-computer-expanded");
        let app: Retained<AnyObject> = unsafe { msg_send![class!(NSApplication), sharedApplication] };
        let event: Option<Retained<AnyObject>> = unsafe { msg_send![&*app, currentEvent] };
        if !expanded && event.is_some_and(|event| unsafe {
            let kind: usize = msg_send![&*event, type];
            let modifiers: usize = msg_send![&*event, modifierFlags];
            matches!(kind, 3 | 4) || (matches!(kind, 1 | 2) && modifiers & (1 << 18) != 0)
        }) { return std::ptr::null_mut(); }
        if hit.is_null() || expanded { hit } else { view as *const AnyObject as *mut AnyObject }
    }

    unsafe extern "C-unwind" fn preview_click(view: &AnyObject, _: Sel, _: &AnyObject) {
        if let Some(id) = surface_id(view) {
            // FEN-1198: clicking the 12px margin around an expanded fullscreen
            // screen must not collapse it; only the explicit Minimize button
            // (or Escape) minimizes an expanded screen.
            let expanded = SURFACES.with(|surfaces| surfaces.borrow().get(&id).is_some_and(|surface| surface.expanded.is_some()));
            if !expanded { expand(&id); }
        }
    }

    unsafe extern "C-unwind" fn finish_close(view: &AnyObject, _: Sel, _: *mut AnyObject) {
        let Some(id) = surface_id(view) else { return; };
        SURFACES.with(|surfaces| unsafe {
            let mut surfaces = surfaces.borrow_mut();
            let Some(surface) = surfaces.get_mut(&id) else { return; };
            let identifier = NSString::from_str("fennec-computer-preview");
            let _: () = msg_send![&*surface.container, setIdentifier: &*identifier];
            let _: () = msg_send![&*surface.web, setAutoresizingMask: 0usize];
            let _: () = msg_send![&*surface.container, setAutoresizingMask: 0usize];
            set_frame(&surface.web, surface.inline_frame);
            set_frame(&surface.container, surface.clip_frame);
            let script = NSString::from_str("window.fennecComputerInline?.()");
            let _: () = msg_send![&*surface.web, evaluateJavaScript: &*script, completionHandler: std::ptr::null::<AnyObject>()];
            let layer: Retained<AnyObject> = msg_send![&*surface.container, layer];
            let color: Retained<AnyObject> = msg_send![class!(NSColor), clearColor];
            let color: *const CGColor = msg_send![&*color, CGColor];
            let _: () = msg_send![&*layer, setBackgroundColor: color];
            let _: () = msg_send![&*layer, setCornerRadius: 12.0f64];
            let _: () = msg_send![&*layer, setBorderWidth: 1.0f64];
            let _: () = msg_send![&*layer, setZPosition: 0.0f64];
            let _: () = msg_send![&*layer, setOpacity: 1.0f32];
            set_hidden(&surface.container, !surface.placed || surface.clip_frame.size.width <= 0.0 || surface.clip_frame.size.height <= 0.0);
            surface.expanded = None;
            surface.closing = false;
            apply_mask(surface);
        });
    }

    fn preview_class() -> &'static AnyClass {
        static CLASS: std::sync::OnceLock<&'static AnyClass> = std::sync::OnceLock::new();
        CLASS.get_or_init(|| {
            let mut builder = ClassBuilder::new(c"FennecComputerPreview", class!(NSView)).unwrap();
            unsafe {
                builder.add_method(sel!(hitTest:), preview_hit as unsafe extern "C-unwind" fn(_, _, _) -> _);
                builder.add_method(sel!(mouseDown:), preview_click as unsafe extern "C-unwind" fn(_, _, _));
                builder.add_method(sel!(finishClose:), finish_close as unsafe extern "C-unwind" fn(_, _, _));
            }
            builder.register()
        })
    }

    fn set_frame(view: &AnyObject, frame: Rect) { unsafe {
        let current: Rect = msg_send![view, frame];
        if current != frame { let _: () = msg_send![view, setFrame: frame]; }
    } }

    fn set_hidden(view: &AnyObject, hidden: bool) { unsafe {
        let current: Bool = msg_send![view, isHidden];
        if current.as_bool() != hidden { let _: () = msg_send![view, setHidden: Bool::new(hidden)]; }
    } }

    fn restore_focus(web: &AnyObject, container: &AnyObject) { unsafe {
        let window: Option<Retained<AnyObject>> = msg_send![container, window];
        let host: Option<Retained<AnyObject>> = msg_send![container, superview];
        if let (Some(window), Some(host)) = (window, host) {
            let responder: Option<Retained<AnyObject>> = msg_send![&*window, firstResponder];
            if let Some(responder) = responder {
                let is_view: Bool = msg_send![&*responder, isKindOfClass: class!(NSView)];
                if is_view.as_bool() {
                    let inside: Bool = msg_send![&*responder, isDescendantOf: web];
                    if inside.as_bool() {
                        let _: Bool = msg_send![&*window, makeFirstResponder: &*host];
                        let _: () = msg_send![&*window, invalidateCursorRectsForView: &*host];
                    }
                }
            }
        }
    } }

    fn chrome_options() -> String {
        // FEN-769 (#3044): minimize, not ×: it only puts the screen back in
        // its message (`collapse`); the session keeps running and a click on
        // the message opens it again.
        let icon = crate::ui::FILES.iter().find(|(path, _)| *path == "icons/minimize.svg").unwrap().1;
        let color = |name| {
            let color: gpui::Rgba = crate::ui::c(name).into();
            format!("rgba({},{},{},{})", color.r * 255.0, color.g * 255.0, color.b * 255.0, color.a)
        };
        let options = serde_json::json!({"icon": String::from_utf8_lossy(icon), "label": super::t("computer_minimize"), "muted": color("f_muted"), "text": color("f_text"), "hover": color("f_line"), "background": color("f_bg")});
        options.to_string()
    }

    fn install_chrome(web: &AnyObject) { unsafe {
        let options = chrome_options();
        let script = NSString::from_str(&format!("({})({options})", include_str!("computer_chrome.js")));
        let _: () = msg_send![web, evaluateJavaScript: &*script, completionHandler: std::ptr::null::<AnyObject>()];
    } }
}

#[cfg(test)]
mod tests {
    use super::{active_ids, all_active_ids, ended_label, ended_label_for, inline_geometry, live_message_id, status, waiting_page, Status};
    use crate::app::request_attachments::main_draft;
    use crate::app::{FennecWindow, Route};
    use crate::board::{ComputerMessage, MainChannel, MainMessage, MessageForm, Project};
    use gpui::{point, px, size, Bounds, TestAppContext};

    #[test]
    fn closed_browser_is_a_quiet_status_not_an_error() {
        assert_eq!(status("active"), Status::Live);
        assert_eq!(status("done"), Status::Done);
        for state in ["failed", "closed", ""] { assert_eq!(status(state), Status::Closed, "{state}"); }
        let file: serde_json::Value = serde_json::from_str(include_str!("../../../native/macos/UI/translations.json")).unwrap();
        let rows = &file["messages"];
        let closed = &rows["desktop.computer_closed"];
        assert_eq!(closed["en-US"], "Browser closed");
        // "Browser closed" in Chinese, escaped to keep source English.
        assert_eq!(closed["zh-CN"], "\u{6d4f}\u{89c8}\u{5668}\u{5df2}\u{5173}\u{95ed}");
        assert!(rows.get("desktop.computer_unavailable").is_none());
        // Distinct from the temporary state, which reconnects by itself.
        assert_ne!(closed["en-US"], rows["desktop.computer_reconnecting"]["en-US"]);
    }

    #[test]
    fn ended_screen_says_what_ended_not_a_bare_done() {
        assert_eq!(ended_label("active"), None);
        let file: serde_json::Value = serde_json::from_str(include_str!("../../../native/macos/UI/translations.json")).unwrap();
        let ended = &file["messages"]["desktop.computer_ended"];
        assert_eq!(ended["en-US"], "Screen sharing ended");
        // "Screen sharing ended" in Chinese, escaped to keep source English.
        assert_eq!(ended["zh-CN"], "\u{5c4f}\u{5e55}\u{5171}\u{4eab}\u{5df2}\u{7ed3}\u{675f}");
        assert_eq!(crate::i18n::text_in("computer_ended", "en-US"), "Screen sharing ended");
        assert_eq!(ended_label("done"), Some(crate::i18n::t("computer_ended")));
        for state in ["failed", "closed", ""] { assert_eq!(ended_label(state), Some(crate::i18n::t("computer_closed")), "{state}"); }
    }

    /// FEN-769 (#3044): the expanded screen's corner button minimizes.
    #[test]
    fn expanded_screen_minimizes_instead_of_closing() {
        let file: serde_json::Value = serde_json::from_str(include_str!("../../../native/macos/UI/translations.json")).unwrap();
        let rows = &file["messages"];
        assert_eq!(rows["desktop.computer_minimize"]["en-US"], "Minimize");
        // "Minimize" in Chinese, escaped to keep source English.
        assert_eq!(rows["desktop.computer_minimize"]["zh-CN"], "\u{6700}\u{5c0f}\u{5316}");
        assert!(rows.get("desktop.computer_close").is_none());
        let icon = crate::ui::FILES.iter().find(|(path, _)| *path == "icons/minimize.svg").expect("minimize icon").1;
        let icon = String::from_utf8_lossy(icon);
        assert!(icon.contains("M6 12h12") && !icon.contains("M18 6"), "a single horizontal line, not a cross");
        let source = include_str!("computer.rs");
        assert!(!source.contains(concat!("\"icons/close", ".svg\"")), "the corner button no longer draws ×");
    }

    #[test]
    fn unreachable_frame_says_reconnecting_and_escapes_it() {
        let page = waiting_page("Reconnecting…");
        assert!(page.contains(">Reconnecting…</div>"));
        assert!(!page.contains("<script"));
        assert!(waiting_page("<b>&").contains("&lt;b&gt;&amp;"));
    }

    #[test]
    fn active_ids_only_include_latest_live_agent_non_system_message() {
        let msg = |id, agent, system, cid: &str, state: &str| MainMessage {
            id,
            agent,
            system,
            computer: Some(ComputerMessage { id: cid.into(), state: state.into() }),
            ..Default::default()
        };
        let list = [
            msg(1, true, false, "older-live", "active"),
            msg(2, false, false, "live-user", "active"),
            msg(3, true, true, "live-system", "active"),
            msg(4, true, false, "done-agent", "done"),
            msg(5, true, false, "latest-live", "active"),
            msg(6, true, false, "closed-agent", "closed"),
        ];
        let refs: Vec<&MainMessage> = list.iter().collect();
        assert_eq!(live_message_id(&refs), Some(5));
        assert_eq!(active_ids(&refs), vec!["latest-live".to_owned()]);
        assert_eq!(all_active_ids(&refs), vec!["older-live".to_owned(), "latest-live".to_owned()]);
        assert_eq!(ended_label_for("active", true), None);
        assert_eq!(ended_label_for("active", false), Some(crate::i18n::t("computer_ended")));
    }

    #[test]
    fn inline_geometry_clips_strictly_inside_scroll_viewport_above_composer() {
        let mask = Bounds::new(point(px(260.0), px(0.0)), size(px(800.0), px(620.0)));
        let host_h = 800.0;

        // Fully visible inside the scroll viewport.
        let inside = Bounds::new(point(px(300.0), px(200.0)), size(px(640.0), px(360.0)));
        let geo = inline_geometry(inside, mask, host_h, false);
        assert!(!geo.hidden);
        assert_eq!((geo.container_x, geo.container_y, geo.container_w, geo.container_h), (300.0, 240.0, 640.0, 360.0));
        assert_eq!((geo.web_x, geo.web_y, geo.web_w, geo.web_h), (0.0, 0.0, 640.0, 360.0));

        // Extending past the bottom of the scroll viewport (where the composer sits):
        // container must clip at mask.bottom() (620) and never overlap the composer (620..800).
        let over_composer = Bounds::new(point(px(300.0), px(420.0)), size(px(640.0), px(360.0)));
        let geo = inline_geometry(over_composer, mask, host_h, false);
        assert!(!geo.hidden);
        assert_eq!(geo.container_h, 200.0);
        // AppKit bottom-up y = host_h - mask.bottom() = 800 - 620 = 180.
        assert_eq!(geo.container_y, 180.0);
        assert_eq!(geo.web_y, -160.0);

        // Completely scrolled below the composer: must hide.
        let below = Bounds::new(point(px(300.0), px(650.0)), size(px(640.0), px(360.0)));
        let geo = inline_geometry(below, mask, host_h, false);
        assert!(geo.hidden);
        assert_eq!(geo.container_h, 0.0);

        // Completely scrolled above the top: must hide.
        let above = Bounds::new(point(px(300.0), px(-400.0)), size(px(640.0), px(360.0)));
        let geo = inline_geometry(above, mask, host_h, false);
        assert!(geo.hidden);
        assert_eq!(geo.container_h, 0.0);
    }

    /// FEN-769 (#2949): an ended screen right after an unrelated reply keeps
    /// its own text, draws no frame, and ends in its own status row.
    #[gpui::test]
    fn ended_screen_keeps_its_text_and_status_in_its_own_message(cx: &mut TestAppContext) {
        let computer_id = "c8f11913ae965463e4a2a8d5485a6b41";
        cx.update(gpui_base::init);
        let (app, cx) = cx.add_window_view(move |window, cx| {
            let (_, receive) = async_channel::unbounded();
            let mut app = FennecWindow::build(receive, window, cx, false);
            app.board_scope = None;
            app.projects = vec![Project { id: "alpha".into(), name: "Fennec".into(), key: "FEN".into(), ..Default::default() }];
            app.route = Some(Route::Project("alpha".into()));
            app.main.switch_channel(main_draft("alpha"), window, cx);
            app.main.project = Some("alpha".into());
            app.main.polling = Some("alpha".into());
            let messages = vec![
                MainMessage { id: 2944, agent: true, author: "owner agent".into(), at: "2026-12-03T11:21:25Z".into(), body: "Both are scheduled.".into(), ..Default::default() },
                MainMessage {
                    id: 2946,
                    agent: true,
                    author: "owner agent".into(),
                    at: "2026-12-03T11:24:41Z".into(),
                    body: "Please sign in to Z.ai to authorize ZCode CLI on the cloud computer.".into(),
                    computer: Some(ComputerMessage { id: computer_id.into(), state: "done".into() }),
                    ..Default::default()
                },
            ];
            app.show_main(MainChannel { messages, handled: Some(2946), next: 2947, ..Default::default() }, false, cx);
            app
        });
        cx.simulate_resize(size(px(1200.0), px(800.0)));
        cx.run_until_parked();
        app.update(cx, |app, cx| {
            app.main.scroll.scroll_to_bottom();
            cx.notify();
        });
        cx.run_until_parked();

        let reply = cx.debug_bounds("main-message-2944").expect("previous reply drawn");
        let text = cx.debug_bounds("main-message-2946").expect("ended screen keeps its text");
        let status = cx.debug_bounds("main-actions-2946").expect("ended screen shows its status");
        assert!(cx.debug_bounds("computer-frame-c8f11913ae965463e4a2a8d5485a6b41").is_none(), "no frame once ended");
        assert!(text.top() >= reply.bottom(), "the status's message stands on its own below the reply");
        assert!(status.top() >= text.bottom(), "status sits under the message's own text");
    }

    #[gpui::test]
    fn inline_computer_sits_below_text_and_above_composer_at_wide_and_narrow_widths(cx: &mut TestAppContext) {
        let computer_id = "0123456789abcdef0123456789abcdef";
        cx.update(gpui_base::init);
        let (app, cx) = cx.add_window_view(|window, cx| {
            let (_, receive) = async_channel::unbounded();
            let mut app = FennecWindow::build(receive, window, cx, false);
            app.board_scope = None;
            app.projects = vec![Project { id: "alpha".into(), name: "Fennec".into(), key: "FEN".into(), ..Default::default() }];
            app.route = Some(Route::Project("alpha".into()));
            app.main.switch_channel(main_draft("alpha"), window, cx);
            app.main.project = Some("alpha".into());
            app.main.polling = Some("alpha".into());
            let mut messages: Vec<MainMessage> = (1..=12)
                .map(|id| MainMessage {
                    id,
                    agent: id % 2 == 1,
                    author: if id % 2 == 1 { "owner agent" } else { "jordanlee" }.into(),
                    at: "2026-12-03T04:00:00Z".into(),
                    body: format!("Earlier message {id}"),
                    ..Default::default()
                })
                .collect();
            messages.push(MainMessage {
                id: 2517,
                agent: true,
                author: "owner agent".into(),
                at: "2026-12-03T04:43:00Z".into(),
                body: "Please sign in directly below with email and password, then click Done when finished.".into(),
                computer: Some(ComputerMessage { id: computer_id.into(), state: "active".into() }),
                form: Some(MessageForm {
                    kind: "task".into(),
                    state: "pending".into(),
                    ..Default::default()
                }),
                ..Default::default()
            });
            app.show_main(MainChannel { messages, handled: Some(2517), next: 2518, ..Default::default() }, false, cx);
            app
        });

        for width in [1200.0f32, 760.0f32] {
            cx.simulate_resize(size(px(width), px(800.0)));
            cx.run_until_parked();
            app.update(cx, |app, cx| {
                app.main.scroll.scroll_to_bottom();
                cx.notify();
            });
            cx.run_until_parked();

            let text_bounds = cx.debug_bounds("main-message-2517").expect("message text drawn");
            let frame_bounds = cx.debug_bounds("computer-frame-0123456789abcdef0123456789abcdef").expect("computer frame drawn");
            let composer_bounds = cx.debug_bounds("main-composer-box").expect("composer drawn");

            assert!(
                frame_bounds.top() >= text_bounds.bottom(),
                "width={width}: computer frame top ({:?}) must sit below message text bottom ({:?})",
                frame_bounds.top(),
                text_bounds.bottom()
            );
            assert!(
                frame_bounds.bottom() <= composer_bounds.top(),
                "width={width}: computer frame bottom ({:?}) must sit above composer top ({:?})",
                frame_bounds.bottom(),
                composer_bounds.top()
            );
            assert!(frame_bounds.size.width > px(100.0) && frame_bounds.size.height > px(50.0));
            let ratio = f32::from(frame_bounds.size.width) / f32::from(frame_bounds.size.height);
            assert!((ratio - 16.0 / 9.0).abs() < 0.05, "width={width}: expected 16:9 ratio, got {ratio}");
        }
    }

    /// FEN-921: when two active computer messages exist in one channel, only
    /// the latest renders a live frame and the earlier one collapses to a compact
    /// ended status line.
    #[gpui::test]
    fn only_latest_active_computer_renders_live_frame_in_channel(cx: &mut TestAppContext) {
        let older_id = "11111111111111111111111111111111";
        let latest_id = "22222222222222222222222222222222";
        cx.update(gpui_base::init);
        let (app, cx) = cx.add_window_view(move |window, cx| {
            let (_, receive) = async_channel::unbounded();
            let mut app = FennecWindow::build(receive, window, cx, false);
            app.board_scope = None;
            app.projects = vec![Project { id: "alpha".into(), name: "Fennec".into(), key: "FEN".into(), ..Default::default() }];
            app.route = Some(Route::Project("alpha".into()));
            app.main.switch_channel(main_draft("alpha"), window, cx);
            app.main.project = Some("alpha".into());
            app.main.polling = Some("alpha".into());
            let messages = vec![
                MainMessage {
                    id: 4112,
                    agent: true,
                    author: "owner agent".into(),
                    at: "2026-12-04T13:00:02Z".into(),
                    body: "Sign in to Stripe.".into(),
                    computer: Some(ComputerMessage { id: older_id.into(), state: "active".into() }),
                    ..Default::default()
                },
                MainMessage {
                    id: 4115,
                    agent: true,
                    author: "owner agent".into(),
                    at: "2026-12-04T13:00:25Z".into(),
                    body: "Sign in to Metronome.".into(),
                    computer: Some(ComputerMessage { id: latest_id.into(), state: "active".into() }),
                    ..Default::default()
                },
            ];
            app.show_main(MainChannel { messages, handled: Some(4115), next: 4116, ..Default::default() }, false, cx);
            app
        });
        cx.simulate_resize(size(px(1200.0), px(800.0)));
        cx.run_until_parked();
        app.update(cx, |app, cx| {
            app.main.scroll.scroll_to_bottom();
            cx.notify();
        });
        cx.run_until_parked();

        assert!(cx.debug_bounds("computer-frame-11111111111111111111111111111111").is_none(), "earlier active screen must not render a live frame");
        assert!(cx.debug_bounds("main-actions-4112").is_some(), "earlier active screen must show compact ended status");
        assert!(cx.debug_bounds("computer-frame-22222222222222222222222222222222").is_some(), "latest active screen must render the live frame");
    }
}
