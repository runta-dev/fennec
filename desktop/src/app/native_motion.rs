//! FEN-392: on macOS the motion layer's spinners, typing dots and skeleton
//! veils are Core Animation layers over the window's Metal layer, animated
//! by the window server, as a browser runs a CSS animation: the app draws
//! no frames for them at all.
//!
//! Even at 30 fps (`motion_layer::FRAME`), a frame of the motion layer
//! cost a few ms of CPU: gpui replays the whole window's scene, sorts it
//! and encodes it for the GPU whatever changed, so a spinner on screen kept
//! the app at ~10%. Here a frame happens only when something else changes;
//! each draw hands the slots' places to `sync`, which keeps a layer per
//! slot (a layer whose slot didn't move keeps running) and adds, moves or
//! drops the others.
//!
//! The native layers are drawn over everything gpui draws, so they are
//! used only while nothing floats over the panes (`FennecWindow::
//! overlay_open`: menus, dialogs, the Sessions summary panel): then the
//! motion layer paints in gpui again, under them, and `clear` hides these.
//! Animations start at the same phase as the gpui ones (one clock each), so
//! a switch between the two doesn't jump. They keep running while the window
//! is visible (even when unfocused) and pause via `container.speed = 0` when
//! the window is occluded, minimized or in a hidden Space (FEN-634); with
//! Reduce motion the spinner holds still, the dots only brighten and the
//! veils don't breathe, as in gpui.
//!
//! FEN-464: a focused input's caret too (`native_caret`): on for a moment
//! after each keystroke, then 500 ms off, 500 ms on, as gpui's blink. Typing
//! remakes it with a new start; nothing ticks while it blinks.
#![cfg(target_os = "macos")]

use gpui::{Bounds, Hsla, Pixels, Window};
use objc2::encode::{Encode, Encoding, RefEncode};
use objc2::rc::Retained;
use objc2::runtime::{AnyObject, Bool};
use objc2::{class, msg_send};
use objc2_foundation::NSString;
use std::cell::RefCell;
use std::f64::consts::TAU;
use std::ffi::c_void;

/// What a slot shows.
#[derive(Clone, Copy, PartialEq, Debug)]
pub(crate) enum Look {
    /// `programs/activity-spinner.svg`: a faint ring and a quarter arc
    /// turning once per `period` seconds.
    Spinner { color: Hsla, phase: f64, period: f64 },
    /// FEN-372's three typing dots (`bubbles::typing_dots`).
    Dots { color: Hsla, clock: f64, dot: f64, gap: f64 },
    /// FEN-398's skeleton veil: the surface colour breathing over the bars.
    Veil { color: Hsla, radius: f64, low: f64, period: f64, clock: f64 },
    /// FEN-464: an input's caret, on until `solid_at` (`clock_of`), then
    /// blinking. Part of its key: typing remakes it.
    Caret { color: Hsla, solid_at: f64 },
}

/// FEN-464: `at` as seconds on one clock of this process, for a caret's
/// blink start (an `Instant` has no number of its own).
pub(crate) fn clock_of(at: std::time::Instant) -> f64 {
    static ANCHOR: std::sync::OnceLock<std::time::Instant> = std::sync::OnceLock::new();
    let anchor = *ANCHOR.get_or_init(std::time::Instant::now);
    match at.checked_duration_since(anchor) {
        Some(d) => d.as_secs_f64(),
        None => -(anchor - at).as_secs_f64(),
    }
}

#[derive(Clone, Copy, PartialEq, Debug)]
pub(crate) struct Item {
    pub look: Look,
    pub bounds: Bounds<Pixels>,
    pub mask: Bounds<Pixels>,
}

/// An item as a layer is keyed: what it shows and where, not its phase
/// (a running layer keeps its own).
#[derive(Clone, Copy, PartialEq, Debug)]
struct Key {
    kind: u8,
    color: [u32; 4],
    extra: [u32; 2],
    bounds: [i32; 4],
    mask: [i32; 4],
}

fn key(item: &Item, scale: f32) -> Key {
    let q = |b: Bounds<Pixels>| {
        [
            (f32::from(b.origin.x) * scale).round() as i32,
            (f32::from(b.origin.y) * scale).round() as i32,
            (f32::from(b.size.width) * scale).round() as i32,
            (f32::from(b.size.height) * scale).round() as i32,
        ]
    };
    let c = |h: Hsla| [h.h.to_bits(), h.s.to_bits(), h.l.to_bits(), h.a.to_bits()];
    let (kind, color, extra) = match item.look {
        Look::Spinner { color, period, .. } => (0, c(color), [(period as f32).to_bits(), 0]),
        Look::Dots { color, dot, gap, .. } => (1, c(color), [(dot as f32).to_bits(), (gap as f32).to_bits()]),
        Look::Veil { color, radius, low, .. } => (2, c(color), [(radius as f32).to_bits(), (low as f32).to_bits()]),
        Look::Caret { color, solid_at } => {
            let ms = (solid_at * 1000.0).round() as i64 as u64;
            (3, c(color), [(ms >> 32) as u32, ms as u32])
        }
    };
    Key { kind, color, extra, bounds: q(item.bounds), mask: q(item.mask) }
}

struct Native {
    view: usize,
    container: Retained<AnyObject>,
    layers: Vec<(Key, Retained<AnyObject>)>,
    /// FEN-634: whether the window is visible (not occluded/minimized/hidden).
    /// Flipping this pauses or resumes `container` without remaking layers.
    visible: bool,
    /// What the layers were made for: a change of either remakes them.
    still: bool,
    scale: f32,
}

thread_local! {
    static NATIVE: RefCell<Option<Native>> = const { RefCell::new(None) };
}

fn ns_view(window: &Window) -> Option<usize> {
    use raw_window_handle::{HasWindowHandle, RawWindowHandle};
    match HasWindowHandle::window_handle(window).ok()?.as_raw() {
        RawWindowHandle::AppKit(h) => Some(h.ns_view.as_ptr() as usize),
        _ => None,
    }
}

/// Shows `items` as native layers. `visible`: at least part of the window is
/// presented (otherwise animations pause); `still`: Reduce motion.
pub(crate) fn sync(window: &Window, items: &[Item], visible: bool, still: bool) -> bool {
    let Some(view) = ns_view(window) else { return false };
    let scale = window.scale_factor();
    NATIVE.with(|n| {
        let mut n = n.borrow_mut();
        if n.as_ref().is_some_and(|n| n.view != view) {
            *n = None;
        }
        if n.is_none() {
            *n = unsafe { Native::new(view) };
        }
        let Some(native) = n.as_mut() else { return false };
        unsafe { native.sync(items, visible, still, scale) };
        true
    })
}

/// FEN-634: pauses native animations when the window becomes occluded,
/// minimized or in a hidden Space, and resumes them immediately when visible
/// again without waiting for a full redraw.
pub(crate) fn set_visible(window: &Window, visible: bool) {
    let Some(view) = ns_view(window) else { return };
    NATIVE.with(|n| {
        if let Some(native) = n.borrow_mut().as_mut().filter(|n| n.view == view) {
            unsafe {
                begin();
                native.apply_visible(visible);
                commit();
            }
        }
    });
}

/// No native layers (something floats over the panes, or the gpui layer
/// paints for another reason).
pub(crate) fn clear() {
    NATIVE.with(|n| {
        if let Some(native) = n.borrow_mut().as_mut() {
            unsafe { native.sync(&[], native.visible, native.still, native.scale) };
        }
    });
}

impl Native {
    unsafe fn new(view: usize) -> Option<Native> {
        unsafe {
            let host: Option<Retained<AnyObject>> = msg_send![view as *mut AnyObject, layer];
            let host: Retained<AnyObject> = host?;
            Native::on(&host, view)
        }
    }

    /// Over `host`, the view's layer.
    unsafe fn on(host: &AnyObject, view: usize) -> Option<Native> {
        unsafe {
            let container: Retained<AnyObject> = msg_send![class!(CALayer), new];
            // Top-left origin, as gpui's coordinates.
            let flipped: Bool = msg_send![host, contentsAreFlipped];
            let _: () = msg_send![&*container, setGeometryFlipped: Bool::new(!flipped.as_bool())];
            let _: () = msg_send![&*container, setZPosition: 1.0f64];
            let _: () = msg_send![host, addSublayer: &*container];
            Some(Native { view, container, layers: Vec::new(), visible: true, still: false, scale: 1.0 })
        }
    }

    unsafe fn apply_visible(&mut self, visible: bool) {
        if visible == self.visible {
            return;
        }
        self.visible = visible;
        unsafe {
            if visible {
                let _: () = msg_send![&*self.container, setSpeed: 1.0f32];
                let _: () = msg_send![&*self.container, setTimeOffset: 0.0f64];
            } else {
                let now = CACurrentMediaTime();
                let _: () = msg_send![&*self.container, setSpeed: 0.0f32];
                let _: () = msg_send![&*self.container, setTimeOffset: now];
            }
        }
    }

    unsafe fn sync(&mut self, items: &[Item], visible: bool, still: bool, scale: f32) {
        unsafe {
            begin();
            let host: Option<Retained<AnyObject>> = msg_send![&*self.container, superlayer];
            if let Some(host) = host {
                let bounds: CGRect = msg_send![&*host, bounds];
                let _: () = msg_send![&*self.container, setFrame: bounds];
            }
            if still != self.still || scale != self.scale {
                for (_, layer) in self.layers.drain(..) {
                    let _: () = msg_send![&*layer, removeFromSuperlayer];
                }
                (self.still, self.scale) = (still, scale);
            }
            self.apply_visible(visible);
            let keys: Vec<Key> = items.iter().map(|i| key(i, scale)).collect();
            let mut kept = Vec::with_capacity(items.len());
            for (k, layer) in self.layers.drain(..) {
                match keys.iter().position(|x| *x == k) {
                    Some(_) if !kept.iter().any(|(x, _): &(Key, _)| *x == k) => kept.push((k, layer)),
                    _ => {
                        let _: () = msg_send![&*layer, removeFromSuperlayer];
                    }
                }
            }
            for (item, k) in items.iter().zip(&keys) {
                if kept.iter().any(|(x, _)| x == k) {
                    continue;
                }
                let layer = make(item, still, scale);
                let _: () = msg_send![&*self.container, addSublayer: &*layer];
                kept.push((*k, layer));
            }
            self.layers = kept;
            commit();
        }
    }
}

// --- Core Animation by hand -------------------------------------------------

#[repr(C)]
#[derive(Clone, Copy, Debug, Default)]
struct CGPoint {
    x: f64,
    y: f64,
}
#[repr(C)]
#[derive(Clone, Copy, Debug, Default)]
struct CGSize {
    width: f64,
    height: f64,
}
#[repr(C)]
#[derive(Clone, Copy, Debug, Default)]
struct CGRect {
    origin: CGPoint,
    size: CGSize,
}
unsafe impl Encode for CGPoint {
    const ENCODING: Encoding = Encoding::Struct("CGPoint", &[f64::ENCODING, f64::ENCODING]);
}
unsafe impl Encode for CGSize {
    const ENCODING: Encoding = Encoding::Struct("CGSize", &[f64::ENCODING, f64::ENCODING]);
}
unsafe impl Encode for CGRect {
    const ENCODING: Encoding = Encoding::Struct("CGRect", &[CGPoint::ENCODING, CGSize::ENCODING]);
}

#[repr(C)]
struct CGColor(c_void);
#[repr(C)]
struct CGPath(c_void);
unsafe impl RefEncode for CGColor {
    const ENCODING_REF: Encoding = Encoding::Pointer(&Encoding::Struct("CGColor", &[]));
}
unsafe impl RefEncode for CGPath {
    const ENCODING_REF: Encoding = Encoding::Pointer(&Encoding::Struct("CGPath", &[]));
}

#[link(name = "CoreGraphics", kind = "framework")]
unsafe extern "C" {
    fn CGColorCreateSRGB(r: f64, g: f64, b: f64, a: f64) -> *mut CGColor;
    fn CGColorRelease(color: *mut CGColor);
    fn CGPathCreateMutable() -> *mut CGPath;
    fn CGPathAddArc(path: *mut CGPath, m: *const c_void, x: f64, y: f64, r: f64, start: f64, end: f64, clockwise: bool);
    fn CGPathAddEllipseInRect(path: *mut CGPath, m: *const c_void, rect: CGRect);
    fn CGPathRelease(path: *mut CGPath);
}

#[link(name = "QuartzCore", kind = "framework")]
unsafe extern "C" {
    fn CACurrentMediaTime() -> f64;
}

fn rect(x: f64, y: f64, w: f64, h: f64) -> CGRect {
    CGRect { origin: CGPoint { x, y }, size: CGSize { width: w, height: h } }
}

fn frame_of(b: Bounds<Pixels>) -> CGRect {
    rect(
        f32::from(b.origin.x) as f64,
        f32::from(b.origin.y) as f64,
        f32::from(b.size.width) as f64,
        f32::from(b.size.height) as f64,
    )
}

unsafe fn begin() {
    unsafe {
        let _: () = msg_send![class!(CATransaction), begin];
        // Placed, not animated there.
        let _: () = msg_send![class!(CATransaction), setDisableActions: Bool::YES];
    }
}

unsafe fn commit() {
    unsafe {
        let _: () = msg_send![class!(CATransaction), commit];
    }
}

unsafe fn set_color(layer: &AnyObject, setter: &str, color: Hsla) {
    let rgba = color.to_rgb();
    unsafe {
        let c = CGColorCreateSRGB(rgba.r as f64, rgba.g as f64, rgba.b as f64, rgba.a as f64);
        match setter {
            "fill" => {
                let _: () = msg_send![layer, setFillColor: c];
            }
            "stroke" => {
                let _: () = msg_send![layer, setStrokeColor: c];
            }
            _ => {
                let _: () = msg_send![layer, setBackgroundColor: c];
            }
        }
        CGColorRelease(c);
    }
}

unsafe fn number(v: f64) -> Retained<AnyObject> {
    unsafe { msg_send![class!(NSNumber), numberWithDouble: v] }
}

unsafe fn array(items: &[Retained<AnyObject>]) -> Retained<AnyObject> {
    let ptrs: Vec<*const AnyObject> = items.iter().map(|i| &**i as *const AnyObject).collect();
    unsafe { msg_send![class!(NSArray), arrayWithObjects: ptrs.as_ptr(), count: ptrs.len()] }
}

unsafe fn timing(name: &str) -> Retained<AnyObject> {
    unsafe { msg_send![class!(CAMediaTimingFunction), functionWithName: &*NSString::from_str(name)] }
}

/// A repeating keyframe animation of `path`, `offset` seconds into its cycle
/// now (so it runs in step with gpui's clock for the same thing).
unsafe fn keyframes(path: &str, times: &[f64], values: &[f64], ease: &str, duration: f64, offset: f64) -> Retained<AnyObject> {
    unsafe {
        let a: Retained<AnyObject> =
            msg_send![class!(CAKeyframeAnimation), animationWithKeyPath: &*NSString::from_str(path)];
        let times: Vec<_> = times.iter().map(|t| number(*t)).collect();
        let values: Vec<_> = values.iter().map(|v| number(*v)).collect();
        let eases: Vec<_> = (1..values.len()).map(|_| timing(ease)).collect();
        let _: () = msg_send![&*a, setKeyTimes: &*array(&times)];
        let _: () = msg_send![&*a, setValues: &*array(&values)];
        let _: () = msg_send![&*a, setTimingFunctions: &*array(&eases)];
        let _: () = msg_send![&*a, setDuration: duration];
        let _: () = msg_send![&*a, setRepeatCount: f32::INFINITY];
        let _: () = msg_send![&*a, setBeginTime: CACurrentMediaTime() - offset.rem_euclid(duration)];
        let _: () = msg_send![&*a, setRemovedOnCompletion: Bool::NO];
        a
    }
}

unsafe fn add(layer: &AnyObject, animation: &AnyObject, name: &str) {
    unsafe {
        let _: () = msg_send![layer, addAnimation: animation, forKey: &*NSString::from_str(name)];
    }
}

/// The layer for `item`: a clip of the slot's content mask holding it.
unsafe fn make(item: &Item, still: bool, scale: f32) -> Retained<AnyObject> {
    unsafe {
        let clip: Retained<AnyObject> = msg_send![class!(CALayer), new];
        let _: () = msg_send![&*clip, setFrame: frame_of(item.mask)];
        let _: () = msg_send![&*clip, setMasksToBounds: Bool::YES];
        let mut inner = frame_of(item.bounds);
        inner.origin.x -= f32::from(item.mask.origin.x) as f64;
        inner.origin.y -= f32::from(item.mask.origin.y) as f64;
        let moving = !still;
        match item.look {
            Look::Spinner { color, phase, period } => {
                // The svg's 24-unit box: ring r 9.4, stroke 3.2, the arc
                // from 12 o'clock a quarter turn clockwise.
                let side = inner.size.width;
                let u = side / 24.0;
                let shape = shape_layer(inner, scale);
                let ring: Retained<AnyObject> = msg_send![class!(CAShapeLayer), new];
                let arc: Retained<AnyObject> = msg_send![class!(CAShapeLayer), new];
                for (layer, opacity) in [(&ring, 0.24f32), (&arc, 1.0)] {
                    let _: () = msg_send![&**layer, setFrame: rect(0.0, 0.0, side, side)];
                    let _: () = msg_send![&**layer, setContentsScale: scale as f64];
                    let _: () = msg_send![&**layer, setLineWidth: 3.2 * u];
                    let _: () = msg_send![&**layer, setLineCap: &*NSString::from_str("round")];
                    let _: () = msg_send![&**layer, setFillColor: std::ptr::null_mut::<CGColor>()];
                    set_color(layer, "stroke", color.opacity(color.a * opacity));
                    let _: () = msg_send![&*shape, addSublayer: &**layer];
                }
                let c = side / 2.0;
                let ring_path = CGPathCreateMutable();
                CGPathAddArc(ring_path, std::ptr::null(), c, c, 9.4 * u, 0.0, TAU, false);
                let _: () = msg_send![&*ring, setPath: ring_path];
                CGPathRelease(ring_path);
                let arc_path = CGPathCreateMutable();
                // y down: -90° is 12 o'clock, increasing angles turn clockwise.
                CGPathAddArc(arc_path, std::ptr::null(), c, c, 9.4 * u, -TAU / 4.0, 0.0, false);
                let _: () = msg_send![&*arc, setPath: arc_path];
                CGPathRelease(arc_path);
                if moving {
                    let a = keyframes("transform.rotation.z", &[0.0, 1.0], &[0.0, TAU], "linear", period, phase * period);
                    add(&shape, &a, "turn");
                }
                let _: () = msg_send![&*clip, addSublayer: &*shape];
            }
            Look::Dots { color, clock, dot, gap } => {
                let period = if still { 1.6 } else { 1.4 };
                for (i, lead) in [0.32f64, 0.16, 0.0].into_iter().enumerate() {
                    let frame = rect(inner.origin.x + i as f64 * (dot + gap), inner.origin.y, dot, dot);
                    let layer = shape_layer(frame, scale);
                    let path = CGPathCreateMutable();
                    CGPathAddEllipseInRect(path, std::ptr::null(), rect(0.0, 0.0, dot, dot));
                    let _: () = msg_send![&*layer, setPath: path];
                    CGPathRelease(path);
                    set_color(&layer, "fill", color);
                    // Keyframes 0/30/60/100%: .35 / 1 / .35 / .35, rising 2 px at 30%.
                    let times = [0.0, 0.3, 0.6, 1.0];
                    let offset = clock + lead;
                    let o = keyframes("opacity", &times, &[0.35, 1.0, 0.35, 0.35], "easeInEaseOut", period, offset);
                    add(&layer, &o, "pulse");
                    if !still {
                        let y = keyframes("transform.translation.y", &times, &[0.0, -2.0, 0.0, 0.0], "easeInEaseOut", period, offset);
                        add(&layer, &y, "lift");
                    }
                    let _: () = msg_send![&*layer, setOpacity: 0.35f32];
                    let _: () = msg_send![&*clip, addSublayer: &*layer];
                }
            }
            Look::Veil { color, radius, low, period, clock } => {
                let layer: Retained<AnyObject> = msg_send![class!(CALayer), new];
                let _: () = msg_send![&*layer, setFrame: inner];
                let _: () = msg_send![&*layer, setCornerRadius: radius];
                set_color(&layer, "background", color);
                let top = 1.0 - low;
                if moving {
                    // `skeleton::veil_alpha`: 0 → 1 − LOW → 0, eased, one breath per period.
                    let a = keyframes("opacity", &[0.0, 0.5, 1.0], &[0.0, top, 0.0], "easeInEaseOut", period, clock);
                    add(&layer, &a, "breathe");
                }
                let _: () = msg_send![&*layer, setOpacity: (top / 2.0) as f32];
                let _: () = msg_send![&*clip, addSublayer: &*layer];
            }
            Look::Caret { color, solid_at } => {
                let layer: Retained<AnyObject> = msg_send![class!(CALayer), new];
                let _: () = msg_send![&*layer, setFrame: inner];
                set_color(&layer, "background", color);
                // Before `solid_at` the layer shows as it is (on); from then
                // a cycle of off, then on, each `INTERVAL`, held per step.
                let step = gpui_base::input::native_caret::INTERVAL.as_secs_f64();
                let a: Retained<AnyObject> =
                    msg_send![class!(CAKeyframeAnimation), animationWithKeyPath: &*NSString::from_str("opacity")];
                let _: () = msg_send![&*a, setCalculationMode: &*NSString::from_str("discrete")];
                let _: () = msg_send![&*a, setKeyTimes: &*array(&[number(0.0), number(0.5), number(1.0)])];
                let _: () = msg_send![&*a, setValues: &*array(&[number(0.0), number(1.0)])];
                let _: () = msg_send![&*a, setDuration: 2.0 * step];
                let _: () = msg_send![&*a, setRepeatCount: f32::INFINITY];
                let begin = CACurrentMediaTime() + (solid_at - clock_of(std::time::Instant::now()));
                let _: () = msg_send![&*a, setBeginTime: begin];
                let _: () = msg_send![&*a, setRemovedOnCompletion: Bool::NO];
                add(&layer, &a, "blink");
                let _: () = msg_send![&*clip, addSublayer: &*layer];
            }
        }
        clip
    }
}

unsafe fn shape_layer(frame: CGRect, scale: f32) -> Retained<AnyObject> {
    unsafe {
        let layer: Retained<AnyObject> = msg_send![class!(CAShapeLayer), new];
        let _: () = msg_send![&*layer, setFrame: frame];
        let _: () = msg_send![&*layer, setContentsScale: scale as f64];
        layer
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use gpui::{hsla, point, px, size};

    /// Every look as a layer, moving, still and inactive, then moved and
    /// dropped: debug builds check each message's argument types, so a
    /// wrong selector or encoding fails here, not in the app.
    #[test]
    fn every_look_makes_and_drops_its_layers() {
        unsafe {
            let host: Retained<AnyObject> = msg_send![class!(CALayer), new];
            let _: () = msg_send![&*host, setFrame: rect(0.0, 0.0, 800.0, 600.0)];
            let mut native = Native::on(&host, 1).expect("container");
            let color = hsla(0.1, 0.6, 0.6, 1.0);
            let at = |x: f32, w: f32| Bounds::new(point(px(x), px(20.0)), size(px(w), px(12.0)));
            let items = |dx: f32| {
                vec![
                    Item { look: Look::Spinner { color, phase: 0.3, period: 0.9 }, bounds: at(10.0 + dx, 12.0), mask: at(0.0, 400.0) },
                    Item { look: Look::Dots { color, clock: 3.2, dot: 6.0, gap: 4.0 }, bounds: at(40.0 + dx, 26.0), mask: at(0.0, 400.0) },
                    Item {
                        look: Look::Veil { color, radius: 4.0, low: 0.45, period: 1.6, clock: 2.0 },
                        bounds: at(90.0 + dx, 120.0),
                        mask: at(0.0, 400.0),
                    },
                    Item {
                        look: Look::Caret { color, solid_at: clock_of(std::time::Instant::now()) + 0.3 },
                        bounds: at(220.0 + dx, 1.5),
                        mask: at(0.0, 400.0),
                    },
                ]
            };
            for (visible, still) in [(true, false), (true, true), (false, false)] {
                native.sync(&items(0.0), visible, still, 2.0);
                assert_eq!(native.layers.len(), 4);
                let kept = native.layers[0].1.clone();
                native.sync(&items(0.0), visible, still, 2.0);
                assert!(std::ptr::eq(&*kept, &*native.layers[0].1), "an unmoved slot keeps its layer");
                native.sync(&items(5.0), visible, still, 2.0);
                assert!(!std::ptr::eq(&*kept, &*native.layers[0].1), "a moved slot gets a new layer");
            }
            native.sync(&[], true, false, 2.0);
            assert!(native.layers.is_empty());
            let subs: Option<Retained<AnyObject>> = msg_send![&*native.container, sublayers];
            let count: usize = subs.map_or(0, |s| msg_send![&*s, count]);
            assert_eq!(count, 0, "dropped layers leave the container");
        }
    }

    /// FEN-634: hiding/occluding pauses the container layer via `speed = 0`
    /// without tearing down spinner layers, and becoming visible again resumes
    /// them immediately with `speed = 1, timeOffset = 0`.
    #[test]
    fn visibility_pauses_and_resumes_without_remaking_layers() {
        unsafe {
            let host: Retained<AnyObject> = msg_send![class!(CALayer), new];
            let _: () = msg_send![&*host, setFrame: rect(0.0, 0.0, 800.0, 600.0)];
            let mut native = Native::on(&host, 1).expect("container");
            let spinner = Item {
                look: Look::Spinner { color: hsla(0.1, 0.6, 0.6, 1.0), phase: 0.25, period: 0.9 },
                bounds: Bounds::new(point(px(10.0), px(20.0)), size(px(12.0), px(12.0))),
                mask: Bounds::new(point(px(0.0), px(0.0)), size(px(400.0), px(200.0))),
            };
            native.sync(&[spinner], true, false, 2.0);
            let clip = native.layers[0].1.clone();
            let speed: f32 = msg_send![&*native.container, speed];
            let offset: f64 = msg_send![&*native.container, timeOffset];
            assert_eq!(speed, 1.0);
            assert_eq!(offset, 0.0);

            // Spinner sublayer carries the repeating turn animation.
            let subs: Retained<AnyObject> = msg_send![&*clip, sublayers];
            let shape: Retained<AnyObject> = msg_send![&*subs, objectAtIndex: 0usize];
            let anim: Option<Retained<AnyObject>> =
                msg_send![&*shape, animationForKey: &*NSString::from_str("turn")];
            assert!(anim.is_some(), "spinner layer must carry its turn animation");

            // Occluded / minimized: pauses container, keeps the exact layer.
            native.sync(&[spinner], false, false, 2.0);
            assert!(std::ptr::eq(&*clip, &*native.layers[0].1), "hiding keeps the spinner layer");
            let speed: f32 = msg_send![&*native.container, speed];
            let offset: f64 = msg_send![&*native.container, timeOffset];
            assert_eq!(speed, 0.0);
            assert!(offset > 0.0);

            // Visible again: immediately resumes without remaking the layer.
            begin();
            native.apply_visible(true);
            commit();
            let speed: f32 = msg_send![&*native.container, speed];
            let offset: f64 = msg_send![&*native.container, timeOffset];
            assert_eq!(speed, 1.0);
            assert_eq!(offset, 0.0);
            let anim_after: Option<Retained<AnyObject>> =
                msg_send![&*shape, animationForKey: &*NSString::from_str("turn")];
            assert!(anim_after.is_some(), "turn animation stays attached across pause/resume");
        }
    }
}
