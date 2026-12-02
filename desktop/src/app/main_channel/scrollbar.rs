//! FEN-416: the channel's scrollbar, in Fennec's one look
//! (`crate::scrollbar`: Grok Bot's 6 px thumb, text color at 14%, no
//! track), at the right edge of the message list, in the list's 22 px
//! side padding so it never covers a bubble. It shows whenever the list is
//! taller than its view, and it can be dragged or pressed like the
//! terminal's.
//!
//! A zero-size canvas placed after the list draws it, as FEN-404's watcher
//! does: its prepaint runs after the list's, so it reads the offsets as
//! laid out this frame (a new message, an image or a Mermaid diagram that
//! grew the list, a FEN-382 glide step), and the thumb is always the list
//! drawn under it. It paints only on frames the pane draws anyway (scroll,
//! state changes) and asks for none (FEN-392): no fade, no hover motion.
use super::*;
use crate::scrollbar;

/// The rail's distance from the list's top and bottom edges.
const TRACK_INSET: f32 = 6.0;
/// The strip at the list's right edge that takes presses and drags; inside
/// the list's 22 px padding.
const LANE: f32 = 12.0;
/// The shortest thumb, so a long channel's stays grabbable.
const MIN_THUMB: f32 = 24.0;

/// The bar as laid out this frame.
pub(super) struct Bar {
    lane: Bounds<Pixels>,
    hitbox: Hitbox,
    /// The list's content and view heights and its offset from the top.
    total: f32,
    len: f32,
    offset: f32,
    thumb: (f32, f32),
}

impl Bar {
    fn track(&self) -> f32 {
        f32::from(self.lane.size.height)
    }

    /// The list's offset with the thumb dragged so its top is at `top`.
    fn offset_for(&self, top: f32) -> Pixels {
        -px(scrollbar::offset_at(self.total, self.len, self.track(), MIN_THUMB, top))
    }
}

/// The list's scrollbar for this frame, or None when it all fits.
pub(super) fn layout(scroll: &ScrollHandle, window: &mut Window) -> Option<Bar> {
    let view = scroll.bounds();
    let len = f32::from(view.size.height);
    let max = f32::from(scroll.max_offset().y).max(0.0);
    let total = len + max;
    let track = len - TRACK_INSET * 2.0;
    let offset = -f32::from(scroll.offset().y);
    let thumb = scrollbar::thumb(total, offset, len, track, MIN_THUMB)?;
    let lane = Bounds::new(
        point(view.right() - px(LANE), view.top() + px(TRACK_INSET)),
        size(px(LANE), px(track)),
    );
    let hitbox = window.insert_hitbox(lane, HitboxBehavior::Normal);
    Some(Bar { lane, hitbox, total, len, offset, thumb })
}

impl FennecWindow {
    /// FEN-416: draws the channel's scrollbar after the list is laid out,
    /// and takes presses and drags on it.
    pub(super) fn main_scrollbar(&self, cx: &mut Context<Self>) -> impl IntoElement {
        // The person takes over from a FEN-382 glide or a FEN-432 seek.
        list_scrollbar(
            self.main.scroll.clone(),
            self.main.scrollbar_grab.clone(),
            |this| {
                this.main.follow.set(None);
                this.main.stop_seek();
            },
            cx,
        )
    }
}

/// FEN-416's scrollbar for any list scrolled by `scroll`, with 22 px side
/// padding (FEN-440: the thread modal's conversation too). `grab` holds
/// where the thumb is held while dragged; `took_over` runs when the person
/// presses or drags it.
pub(in crate::app) fn list_scrollbar(
    scroll: ScrollHandle,
    grab: std::rc::Rc<std::cell::Cell<Option<f32>>>,
    took_over: fn(&mut FennecWindow),
    cx: &mut Context<FennecWindow>,
) -> impl IntoElement {
    let laid_out = scroll.clone();
    let this = cx.weak_entity();
    canvas(
        move |_, window, _| layout(&laid_out, window),
        move |_, bar, window, _| {
            let Some(bar) = bar else {
                grab.set(None);
                return;
            };
            let scale = window.scale_factor();
            let snap = |b: Bounds<Pixels>| {
                let s = |v: Pixels| px((f32::from(v) * scale).round() / scale);
                let (x0, x1) = (s(b.origin.x), s(b.origin.x + b.size.width));
                let (y0, y1) = (s(b.origin.y), s(b.origin.y + b.size.height));
                Bounds::new(point(x0, y0), size(x1 - x0, y1 - y0))
            };
            scrollbar::paint(window, bar.lane.right(), bar.lane.top(), bar.thumb, grab.get().is_some(), snap);
            // The pane draws again when the offset changes (only it, as
            // on a wheel scroll).
            let pane = window.current_view();
            let bar = std::rc::Rc::new(bar);
            {
                let (bar, grab, scroll, this) = (bar.clone(), grab.clone(), scroll.clone(), this.clone());
                window.on_mouse_event(move |ev: &MouseDownEvent, phase, window, cx| {
                    if phase != DispatchPhase::Bubble || ev.button != MouseButton::Left || !bar.hitbox.is_hovered(window) {
                        return;
                    }
                    let (top, len) = bar.thumb;
                    let y = f32::from(ev.position.y - bar.lane.top());
                    let held = scrollbar::grab_at(top, len, y);
                    grab.set(Some(held));
                    if !(y >= top && y < top + len) {
                        scroll.set_offset(point(px(0.0), bar.offset_for(y - held)));
                    }
                    let _ = this.update(cx, |this, _| took_over(this));
                    cx.stop_propagation();
                    cx.notify(pane);
                });
            }
            {
                let (bar, grab, this) = (bar.clone(), grab.clone(), this.clone());
                window.on_mouse_event(move |ev: &MouseMoveEvent, phase, _, cx| {
                    let Some(held) = grab.get() else { return };
                    if phase != DispatchPhase::Capture {
                        return;
                    }
                    if ev.pressed_button != Some(MouseButton::Left) {
                        grab.set(None);
                        cx.notify(pane);
                        return;
                    }
                    let y = f32::from(ev.position.y - bar.lane.top());
                    let to = bar.offset_for(y - held);
                    if (f32::from(to) + bar.offset).abs() >= 0.5 {
                        scroll.set_offset(point(px(0.0), to));
                        let _ = this.update(cx, |this, _| took_over(this));
                        cx.notify(pane);
                    }
                    cx.stop_propagation();
                });
            }
            window.on_mouse_event(move |ev: &MouseUpEvent, phase, _, cx| {
                if phase == DispatchPhase::Capture && ev.button == MouseButton::Left && grab.take().is_some() {
                    cx.stop_propagation();
                    // Back to the resting shade.
                    cx.notify(pane);
                }
            });
        },
    )
    .absolute()
    .size_0()
}
