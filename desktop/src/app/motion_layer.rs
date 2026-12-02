//! FEN-368: what moves while nobody touches the window (activity spinners,
//! the channel's typing dots) is painted by this layer, not by the panes it
//! sits over.
//!
//! The rail, the channel's message list and the project details pane are
//! cached views (`panes.rs`): a frame reuses what they drew unless their
//! state changed. An animation inside one would request a frame for that
//! pane, and notifying a view marks it dirty, so the whole pane would be
//! built, laid out and painted again 120 times a second. Instead a pane
//! draws an empty slot of the right size where a spinner or the dots go,
//! and the slot reports its place when the pane is laid out. This layer, an
//! uncached view painted right after the panes (under menus and dialogs),
//! paints the moving part into each slot and asks for the next frame. Such
//! a frame renders only the window's own view and this layer; the panes are
//! replayed.
//!
//! FEN-398: skeletons' veils (`skeleton.rs`) are painted here too, but they
//! ask for their next frame on a ~30 fps timer, not every display frame.
//!
//! FEN-392: the window's own view is cached too (`root.rs`): with no menu
//! or dialog open, this layer is a child of the root, beside the window, so
//! a frame of it renders nothing but the layer. The window's own spinners
//! (the session tab row) use slots as well (`PaneId::Window`). The layer
//! asks for at most 30 frames a second (a timer, not the display's 120 Hz),
//! and pauses while the window isn't visible at all (hidden, minimized,
//! fully occluded, or in a hidden Space), while continuing to animate when
//! unfocused but still visible on screen (FEN-634).
//!
//! FEN-464: a focused input's blinking caret is drawn here too. On macOS
//! with nothing over the panes the inputs don't paint it (`native_caret`):
//! it is a native layer like the spinners, so its blink draws no frames.
//! When this layer paints in gpui meanwhile, it paints the caret, with a
//! frame only when it turns on or off.
use super::*;
use gpui_base::input::native_caret::{self, Caret};
use gpui::{fill, ContentMask, Hsla, TransformationMatrix, WeakEntity};
use std::cell::RefCell;

/// Which cached pane a slot belongs to.
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub(crate) enum PaneId {
    Rail,
    Channel,
    Queue,
    /// The window's own view (`FennecWindow::render`), cached by the root.
    Window,
}

/// FEN-392: frames of the layer while something moves: 30 a second.
const FRAME: std::time::Duration = std::time::Duration::from_millis(33);

#[derive(Clone, Copy)]
enum Kind {
    Spinner(Hsla),
    /// Painted by its function; the bool: it is the channel's typing dots,
    /// which macOS draws natively (FEN-392).
    Painted(fn(Bounds<Pixels>, &mut Window), bool),
    /// FEN-384: the channel's waiting fox: its paint (whether it wants the
    /// next frame) and whether it can be seen at all.
    Mascot(fn(Bounds<Pixels>, &mut Window) -> bool, fn() -> bool),
    /// FEN-398: a skeleton's veil: the surface colour and corner radius.
    Veil(Hsla, f32),
    /// FEN-410: a watcher card's highlight when the watcher acted: colour,
    /// corner radius, start. Painted for `FLASH`, then nothing.
    Flash(Hsla, f32, std::time::Instant),
}

/// FEN-410: how long a watcher card's highlight lasts.
pub(crate) const FLASH: std::time::Duration = std::time::Duration::from_millis(1000);

/// FEN-410: the highlight's strength `since` its start (0..=1), quick in,
/// eased out; None once it is over.
pub(crate) fn flash_level(since: std::time::Duration) -> Option<f32> {
    let t = since.as_secs_f32() / FLASH.as_secs_f32();
    if t >= 1.0 {
        return None;
    }
    const IN: f32 = 0.12;
    Some(if t < IN { t / IN } else { (1.0 - (t - IN) / (1.0 - IN)).powi(2) })
}

struct Slot {
    pane: PaneId,
    kind: Kind,
    bounds: Bounds<Pixels>,
    mask: ContentMask<Pixels>,
}

#[derive(Default)]
struct Slots {
    slots: Vec<Slot>,
    /// The panes the window drew this frame: a pane left out (another
    /// route, the details pane closed) keeps its slots until it draws
    /// again, but they aren't painted.
    present: Vec<PaneId>,
    /// The pane being built now, which the slots made meanwhile belong to.
    building: Option<PaneId>,
    /// FEN-392: when the next frame is asked for, if it is.
    tick: Option<std::time::Instant>,
    /// The root draws the layer, beside the window's view (`root.rs`).
    /// Otherwise (a dialog or menu is open: the layer has to stay under it;
    /// or no root, as in tests) the window's own view draws it.
    at_root: bool,
}

thread_local! {
    static SLOTS: RefCell<Slots> = RefCell::default();
    /// The layer, for skeletons' pulse timer to notify (`handle`).
    static LAYER: RefCell<Option<WeakEntity<MotionLayer>>> = const { RefCell::new(None) };
}

/// The layer drawn in the window, to notify for a frame of it alone.
pub(crate) fn handle() -> Option<WeakEntity<MotionLayer>> {
    LAYER.with(|l| l.borrow().clone())
}

/// The window starts a frame: no pane is drawn yet.
pub(crate) fn begin_frame() {
    SLOTS.with(|s| s.borrow_mut().present.clear());
}

/// The window draws `pane` this frame.
pub(crate) fn present(pane: PaneId) {
    SLOTS.with(|s| {
        let mut s = s.borrow_mut();
        if !s.present.contains(&pane) {
            s.present.push(pane);
        }
    });
}

/// `pane` is built again: its old slots go, the new build lays out its own.
pub(crate) fn building(pane: Option<PaneId>) {
    SLOTS.with(|s| {
        let mut s = s.borrow_mut();
        if let Some(pane) = pane {
            s.slots.retain(|slot| slot.pane != pane);
        }
        s.building = pane;
    });
}

/// The root draws the layer (`true`), or the window's view does.
pub(crate) fn set_at_root(at_root: bool) {
    SLOTS.with(|s| s.borrow_mut().at_root = at_root);
}

pub(crate) fn at_root() -> bool {
    SLOTS.with(|s| s.borrow().at_root)
}

/// A slot of `size` the layer paints `kind` into. Outside a cached pane it
/// is drawn in place (`fallback`), as before.
fn slot(size: Size<Pixels>, kind: Kind, fallback: impl FnOnce() -> AnyElement) -> AnyElement {
    let Some(pane) = SLOTS.with(|s| s.borrow().building) else { return fallback() };
    slot_canvas(pane, kind).w(size.width).h(size.height).flex_none().into_any_element()
}

/// An empty element that, once laid out, hands its place to the layer.
fn slot_canvas(pane: PaneId, kind: Kind) -> impl Styled + IntoElement {
    canvas(
        move |bounds, window, _| {
            let mask = window.content_mask();
            SLOTS.with(|s| s.borrow_mut().slots.push(Slot { pane, kind, bounds, mask }));
        },
        |_, _, _, _| {},
    )
}

/// FEN-398: a skeleton's veil over the whole of its parent (`skeleton::pulse`),
/// painted by the layer in a cached pane, in place elsewhere.
pub(crate) fn veil(surface: Hsla, radius: f32) -> AnyElement {
    let Some(pane) = SLOTS.with(|s| s.borrow().building) else {
        return super::skeleton::veil_in_place(surface, radius);
    };
    slot_canvas(pane, Kind::Veil(surface, radius)).absolute().inset_0().into_any_element()
}

/// FEN-410: a watcher card's highlight over the whole of its parent, from
/// `start`. Only in a cached pane (the Watchers list is one); elsewhere,
/// and under Reduce motion, nothing.
pub(crate) fn flash(color: Hsla, radius: f32, start: std::time::Instant) -> Option<AnyElement> {
    let pane = SLOTS.with(|s| s.borrow().building)?;
    if ui::reduce_motion() || flash_level(start.elapsed()).is_none() {
        return None;
    }
    Some(slot_canvas(pane, Kind::Flash(color, radius, start)).absolute().inset_0().into_any_element())
}

/// `ui::activity_spinner`, for a cached pane.
pub(crate) fn spinner(id: impl Into<ElementId>) -> AnyElement {
    let id = id.into();
    slot(size(px(ui::SPINNER_SIZE), px(ui::SPINNER_SIZE)), Kind::Spinner(c("working")), move || {
        ui::activity_spinner(id)
    })
}

/// FEN-372's typing dots (`bubbles::typing_dots`): painted by `paint` on every frame,
/// or drawn natively on macOS (`native_motion.rs`).
pub(crate) fn typing_dots(
    size: Size<Pixels>,
    paint: fn(Bounds<Pixels>, &mut Window),
    fallback: impl FnOnce() -> AnyElement,
) -> AnyElement {
    slot(size, Kind::Painted(paint, true), fallback)
}

/// FEN-384: the channel's waiting fox (`main_channel/waiting.rs`), painted
/// by `paint` on the layer's frames while it says it moves; `shown` is
/// false once it has faded out, so it then holds back nothing (macOS's
/// native spinners). Outside a cached pane, `fallback` is drawn in place.
pub(crate) fn mascot(
    size: Size<Pixels>,
    paint: fn(Bounds<Pixels>, &mut Window) -> bool,
    shown: fn() -> bool,
    fallback: impl FnOnce() -> AnyElement,
) -> AnyElement {
    slot(size, Kind::Mascot(paint, shown), fallback)
}

/// The layer itself: an empty view whose paint draws the slots.
pub(crate) struct MotionLayer;

impl Render for MotionLayer {
    fn render(&mut self, _: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let layer = cx.weak_entity();
        LAYER.with(|l| *l.borrow_mut() = Some(layer.clone()));
        canvas(|_, _, _| {}, move |_, _, window, cx| paint(&layer, window, cx)).absolute().size_full()
    }
}

/// FEN-464: the carets of this window's focused inputs that the inputs
/// left to the host; none in an inactive window (gpui shows none there).
fn carets(window: &Window) -> Vec<Caret> {
    if !window.is_window_active() {
        return Vec::new();
    }
    let id = window.window_handle().window_id();
    native_caret::carets().into_iter().filter(|c| c.window == id && c.focus.is_focused(window)).collect()
}

fn in_viewport(bounds: Bounds<Pixels>, mask: Bounds<Pixels>) -> bool {
    !bounds.intersect(&mask).is_empty()
}

fn paint(layer: &WeakEntity<MotionLayer>, window: &mut Window, cx: &mut App) {
    // FEN-634: keep animating whenever the window is visible (even when
    // unfocused); pause only when minimized, fully occluded or hidden.
    let visible = window.is_visible() || crate::shot::background();
    let still = ui::reduce_motion();
    let carets = carets(window);
    // FEN-392: with nothing floating over the panes, macOS animates them
    // natively and this layer asks for no frames at all.
    #[cfg(target_os = "macos")]
    if at_root() && !crate::bench::old_idle() && !crate::bench::no_native() {
        if let Some(mut items) = native_items() {
            items.extend(caret_items(&carets));
            if super::native_motion::sync(window, &items, visible, still) {
                return;
            }
        }
    }
    #[cfg(target_os = "macos")]
    super::native_motion::clear();
    let mut moving = false;
    let mut veiled = false;
    let mut flashing = false;
    SLOTS.with(|s| {
        let s = s.borrow();
        for slot in s
            .slots
            .iter()
            .filter(|slot| s.present.contains(&slot.pane) && in_viewport(slot.bounds, slot.mask.bounds))
        {
            // A still spinner (Reduce motion) needs no frames; the typing
            // dots pulse their opacity even then (FEN-372).
            // The waiting fox says itself (FEN-384: still with Reduce motion).
            moving |= !still && !matches!(slot.kind, Kind::Flash(..) | Kind::Mascot(..))
                || matches!(slot.kind, Kind::Painted(..));
            window.with_content_mask(Some(slot.mask.clone()), |window| match slot.kind {
                Kind::Spinner(color) => {
                    let turn = if still { 0.0 } else { ui::spinner_phase() };
                    let (center, scale) = (slot.bounds.center(), window.scale_factor());
                    let matrix = TransformationMatrix::unit()
                        .translate(center.scale(scale))
                        .rotate(radians(turn * std::f32::consts::TAU))
                        .translate(center.scale(-scale));
                    let _ = window.paint_svg(
                        slot.bounds,
                        "programs/activity-spinner.svg".into(),
                        None,
                        matrix,
                        color,
                        cx,
                    );
                }
                Kind::Painted(paint, _) => paint(slot.bounds, window),
                Kind::Mascot(paint, _) => moving |= paint(slot.bounds, window),
                Kind::Veil(color, radius) => {
                    veiled = true;
                    crate::bench::cause("skeleton");
                    let alpha = super::skeleton::veil_alpha();
                    window.paint_quad(fill(slot.bounds, color.opacity(alpha)).corner_radii(px(radius)));
                }
                Kind::Flash(color, radius, start) => {
                    if let Some(level) = flash_level(start.elapsed()) {
                        flashing = true;
                        crate::bench::cause("flash");
                        window.paint_quad(fill(slot.bounds, color.opacity(color.a * level)).corner_radii(px(radius)));
                    }
                }
            });
        }
    });
    // FEN-464: carets the inputs didn't paint, blinking on their own clock.
    let now = std::time::Instant::now();
    for caret in &carets {
        if caret.on_at(now) {
            window.with_content_mask(Some(ContentMask { bounds: caret.mask }), |window| {
                for bounds in &caret.bounds {
                    window.paint_quad(fill(*bounds, caret.color));
                }
            });
        }
    }
    if (moving || flashing) && crate::bench::old_idle() {
        window.request_animation_frame();
    } else if (moving || flashing) && visible {
        next_frame(layer, cx);
    } else if veiled && visible && !still {
        // FEN-398: a skeleton breathes on the same 30 fps frames.
        next_frame(layer, cx);
    } else if let Some(change) = carets.iter().map(|c| c.next_change(now)).min() {
        frame_in(layer, change, cx);
    }
}

/// FEN-634: pauses native animations when the window becomes occluded,
/// minimized or in a hidden Space, and resumes them immediately when visible
/// again. Also wakes the gpui fallback layer on reveal so overlays and
/// non-native spinners resume without waiting for another state change.
pub(crate) fn on_visibility_change(window: &Window, visibility: gpui::WindowVisibility, cx: &mut App) {
    let visible = visibility.is_visible() || crate::shot::background();
    #[cfg(target_os = "macos")]
    super::native_motion::set_visible(window, visible);
    #[cfg(not(target_os = "macos"))]
    let _ = window;
    if visible {
        if let Some(layer) = handle() {
            let _ = layer.update(cx, |_, cx| {
                crate::bench::cause("motion");
                cx.notify()
            });
        }
    }
}

/// FEN-464: the carets as native layers.
#[cfg(target_os = "macos")]
fn caret_items(carets: &[Caret]) -> Vec<super::native_motion::Item> {
    use super::native_motion::{clock_of, Item, Look};
    carets
        .iter()
        .flat_map(|c| {
            let look = Look::Caret { color: c.color, solid_at: clock_of(c.solid_until) };
            c.bounds.iter().map(move |b| Item { look, bounds: *b, mask: c.mask })
        })
        .collect()
}

/// FEN-398: a skeleton painted outside the layer (in a dialog) asks for the
/// layer's next frame, which draws the window's view with it.
pub(crate) fn tick(window: &Window, cx: &mut App) {
    if !(window.is_visible() || crate::shot::background()) || ui::reduce_motion() {
        return;
    }
    if let Some(layer) = handle() {
        next_frame(&layer, cx);
    }
}

/// Asks for the layer's next frame in `FRAME`. Only the layer is notified:
/// with the layer under the root that frame renders nothing else, and the
/// display link sleeps in between. A window that isn't drawn meanwhile
/// (hidden, minimized, covered) doesn't paint the layer, so it stops asking.
fn next_frame(layer: &WeakEntity<MotionLayer>, cx: &mut App) {
    frame_in(layer, FRAME, cx);
}

/// Asks for the layer's frame `after` from now, unless one is asked for
/// by then already (FEN-464: a caret's next blink is 500 ms away, a
/// spinner's frame 33 ms).
fn frame_in(layer: &WeakEntity<MotionLayer>, after: std::time::Duration, cx: &mut App) {
    let at = std::time::Instant::now() + after;
    let asked = SLOTS.with(|s| {
        let mut s = s.borrow_mut();
        if s.tick.is_some_and(|t| t <= at) {
            return true;
        }
        s.tick = Some(at);
        false
    });
    if asked {
        return;
    }
    let layer = layer.clone();
    cx.spawn(async move |cx| {
        cx.background_executor().timer(after).await;
        SLOTS.with(|s| {
            let mut s = s.borrow_mut();
            if s.tick == Some(at) {
                s.tick = None;
            }
        });
        let _ = layer.update(cx, |_, cx| {
            crate::bench::cause("motion");
            cx.notify()
        });
    })
    .detach();
}

/// The present slots as native layers, or None when one can't be (a
/// painted slot other than the typing dots).
#[cfg(target_os = "macos")]
fn native_items() -> Option<Vec<super::native_motion::Item>> {
    use super::native_motion::{Item, Look};
    use super::main_channel::bubbles;
    SLOTS.with(|s| {
        let s = s.borrow();
        s.slots
            .iter()
            .filter(|slot| s.present.contains(&slot.pane) && in_viewport(slot.bounds, slot.mask.bounds))
            // FEN-410: a highlight that is over is nothing to draw.
            .filter(|slot| !matches!(slot.kind, Kind::Flash(_, _, start) if flash_level(start.elapsed()).is_none()))
            // FEN-384: nor is a waiting fox that has faded out.
            .filter(|slot| !matches!(slot.kind, Kind::Mascot(_, shown) if !shown()))
            .map(|slot| {
                let look = match slot.kind {
                    Kind::Spinner(color) => Look::Spinner { color, phase: ui::spinner_phase() as f64, period: 0.9 },
                    Kind::Painted(_, true) => Look::Dots {
                        color: c("f_muted"),
                        clock: bubbles::typing_clock() as f64,
                        dot: bubbles::DOT as f64,
                        gap: bubbles::DOT_GAP as f64,
                    },
                    // FEN-410: a live highlight: the layer draws this second.
                    // FEN-384: the waiting fox too.
                    Kind::Painted(_, false) | Kind::Flash(..) | Kind::Mascot(..) => return None,
                    Kind::Veil(color, radius) => Look::Veil {
                        color,
                        radius: radius as f64,
                        low: super::skeleton::VEIL_LOW,
                        period: super::skeleton::VEIL_PERIOD,
                        clock: super::skeleton::veil_clock(),
                    },
                };
                Some(Item { look, bounds: slot.bounds, mask: slot.mask.bounds })
            })
            .collect()
    })
}

#[cfg(test)]
mod tests {
    use super::in_viewport;
    use gpui::{point, px, size, Bounds};

    #[test]
    fn offscreen_slots_are_filtered_out_of_viewport() {
        let viewport = Bounds::new(point(px(0.0), px(100.0)), size(px(300.0), px(400.0)));
        // Fully inside viewport.
        assert!(in_viewport(Bounds::new(point(px(10.0), px(150.0)), size(px(12.0), px(12.0))), viewport));
        // Partially visible at top edge.
        assert!(in_viewport(Bounds::new(point(px(10.0), px(94.0)), size(px(12.0), px(12.0))), viewport));
        // Scrolled completely above viewport.
        assert!(!in_viewport(Bounds::new(point(px(10.0), px(80.0)), size(px(12.0), px(12.0))), viewport));
        // Touching edge only (zero overlap).
        assert!(!in_viewport(Bounds::new(point(px(10.0), px(500.0)), size(px(12.0), px(12.0))), viewport));
        // Scrolled completely below viewport.
        assert!(!in_viewport(Bounds::new(point(px(10.0), px(520.0)), size(px(12.0), px(12.0))), viewport));
        // Empty viewport (collapsed panel).
        assert!(!in_viewport(
            Bounds::new(point(px(10.0), px(150.0)), size(px(12.0), px(12.0))),
            Bounds::new(point(px(0.0), px(100.0)), size(px(0.0), px(400.0))),
        ));
    }
}
