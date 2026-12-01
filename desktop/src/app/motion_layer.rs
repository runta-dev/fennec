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
use super::*;
use gpui::{ContentMask, Hsla, TransformationMatrix};
use std::cell::RefCell;

/// Which cached pane a slot belongs to.
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub(crate) enum PaneId {
    Rail,
    Channel,
    Queue,
}

#[derive(Clone, Copy)]
enum Kind {
    Spinner(Hsla),
    Painted(fn(Bounds<Pixels>, &mut Window)),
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
}

thread_local! {
    static SLOTS: RefCell<Slots> = RefCell::default();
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

/// A slot of `size` the layer paints `kind` into. Outside a cached pane it
/// is drawn in place (`fallback`), as before.
fn slot(size: Size<Pixels>, kind: Kind, fallback: impl FnOnce() -> AnyElement) -> AnyElement {
    let Some(pane) = SLOTS.with(|s| s.borrow().building) else { return fallback() };
    canvas(
        move |bounds, window, _| {
            let mask = window.content_mask();
            SLOTS.with(|s| s.borrow_mut().slots.push(Slot { pane, kind, bounds, mask }));
        },
        |_, _, _, _| {},
    )
    .w(size.width)
    .h(size.height)
    .flex_none()
    .into_any_element()
}

/// `ui::activity_spinner`, for a cached pane.
pub(crate) fn spinner(id: impl Into<ElementId>) -> AnyElement {
    let id = id.into();
    slot(size(px(ui::SPINNER_SIZE), px(ui::SPINNER_SIZE)), Kind::Spinner(c("working")), move || {
        ui::activity_spinner(id)
    })
}

/// A slot of `size` the layer paints with `paint` on every frame (FEN-372's
/// typing dots); outside a cached pane, `fallback` is drawn in place.
pub(crate) fn painted(
    size: Size<Pixels>,
    paint: fn(Bounds<Pixels>, &mut Window),
    fallback: impl FnOnce() -> AnyElement,
) -> AnyElement {
    slot(size, Kind::Painted(paint), fallback)
}

/// The layer itself: an empty view whose paint draws the slots.
pub(crate) struct MotionLayer;

impl Render for MotionLayer {
    fn render(&mut self, _: &mut Window, _: &mut Context<Self>) -> impl IntoElement {
        canvas(|_, _, _| {}, |_, _, window, cx| paint(window, cx)).absolute().size_full()
    }
}

fn paint(window: &mut Window, cx: &mut App) {
    let still = ui::reduce_motion();
    let mut moving = false;
    SLOTS.with(|s| {
        let s = s.borrow();
        for slot in s.slots.iter().filter(|slot| s.present.contains(&slot.pane)) {
            // A still spinner (Reduce motion) needs no frames; the typing
            // dots pulse their opacity even then (FEN-372).
            moving |= !still || matches!(slot.kind, Kind::Painted(_));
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
                Kind::Painted(paint) => paint(slot.bounds, window),
            });
        }
    });
    if moving {
        window.request_animation_frame();
    }
}
