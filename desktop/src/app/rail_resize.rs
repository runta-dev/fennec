//! FEN-304: dragging the sidebar's right edge makes it wider or narrower,
//! as the request list's left edge does (FEN-289, queue_resize.rs). The
//! width persists through the daemon's `desktop.settings` as `rail_width`;
//! 0 is the default width, and double-clicking the edge goes back to it.
use super::*;
use super::rail::RAIL_WIDTH;
use gpui_base::{HandleEdge, resize_handle};
use serde_json::json;

/// The sidebar's narrowest and widest. At the narrowest a row still shows
/// its icon and a few characters of the name before the ellipsis.
pub(crate) const RAIL_MIN: f32 = 180.0;
pub(crate) const RAIL_MAX: f32 = 400.0;
/// Room the content right of the sidebar keeps: the thread's 360 and the
/// request list's 240 (queue_resize.rs).
const CONTENT_MIN: f32 = 600.0;

#[derive(Default)]
pub(crate) struct State {
    /// The pointer's x and the width when the drag started.
    drag: Option<(f32, u16)>,
    /// The drag started from the default width (`rail_width` 0).
    from_default: bool,
    pending: Option<u16>,
    saving: bool,
    focus: Option<FocusHandle>,
}

#[derive(Clone)]
pub(super) struct RailResizeDrag;
impl Render for RailResizeDrag {
    fn render(&mut self, _: &mut Window, _: &mut Context<Self>) -> impl IntoElement {
        div().size(px(0.0))
    }
}

impl FennecWindow {
    fn rail_max(&self, window: &Window) -> f32 {
        (f32::from(window.viewport_size().width) - CONTENT_MIN).clamp(RAIL_MIN, RAIL_MAX)
    }

    /// The sidebar's width now: the dragged one, else the default, kept
    /// narrow enough for the content beside it in a small window.
    pub(crate) fn rail_width(&self, window: &Window) -> f32 {
        match self.app_preferences.value.rail_width {
            0 => RAIL_WIDTH,
            w => w as f32,
        }
        .clamp(RAIL_MIN, self.rail_max(window))
    }

    /// True while the sidebar is dragged or its width is being saved, so a
    /// settings reply doesn't overwrite the width on screen.
    pub(crate) fn rail_resize_busy(&self) -> bool {
        let s = &self.rail_resize;
        s.drag.is_some() || s.saving || s.pending.is_some()
    }

    /// The band along the sidebar's right edge. The sidebar's hairline
    /// (FEN-308) is the only line there, so the handle draws nothing of its own.
    pub(super) fn rail_resize_handle(&self, cx: &Context<Self>) -> impl IntoElement {
        resize_handle("rail-resize", Axis::Horizontal)
            .inside(HandleEdge::Trailing)
            .with_appearance(std::rc::Rc::new(|_, _, _| Some(div().size_full().into_any_element())))
            .debug_selector(|| "rail-resize".into())
            .on_drag(RailResizeDrag, |drag, _, _, cx| cx.new(|_| drag.clone()))
            .on_mouse_down(
                MouseButton::Left,
                cx.listener(move |this, event: &MouseDownEvent, window, cx| {
                    cx.stop_propagation();
                    this.rail_resize.focus = window.focused(cx);
                    this.focus.focus(window, cx);
                    if event.click_count == 2 {
                        this.rail_resize.drag = None;
                        this.app_preferences.value.rail_width = 0;
                        this.save_rail_width(window, cx);
                        this.restore_rail_focus(window, cx);
                    } else {
                        let width = this.rail_width(window).round() as u16;
                        this.rail_resize.from_default = this.app_preferences.value.rail_width == 0;
                        this.rail_resize.drag = Some((f32::from(event.position.x), width));
                    }
                    cx.notify();
                }),
            )
    }

    pub(super) fn drag_rail(
        &mut self,
        event: &DragMoveEvent<RailResizeDrag>,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let Some((start, width)) = self.rail_resize.drag else {
            return;
        };
        let width = (width as f32 + f32::from(event.event.position.x) - start)
            .clamp(RAIL_MIN, self.rail_max(window))
            .round() as u16;
        if width != self.app_preferences.value.rail_width {
            self.app_preferences.value.rail_width = width;
            cx.notify();
        }
    }

    pub(super) fn finish_rail_resize(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if let Some((_, before)) = self.rail_resize.drag.take() {
            // A drag from the default width counts as a change once it moved.
            let before = if self.rail_resize.from_default { 0 } else { before };
            if before != self.app_preferences.value.rail_width {
                self.save_rail_width(window, cx);
            }
            self.restore_rail_focus(window, cx);
        }
        self.rail_resize.from_default = false;
    }

    /// Escape during a drag: put the width back and don't save.
    pub(super) fn cancel_rail_resize(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if let Some((_, width)) = self.rail_resize.drag.take() {
            self.app_preferences.value.rail_width = if self.rail_resize.from_default { 0 } else { width };
            self.restore_rail_focus(window, cx);
        }
        self.rail_resize.from_default = false;
    }

    fn restore_rail_focus(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if let Some(focus) = self.rail_resize.focus.take() {
            focus.focus(window, cx);
        }
    }

    fn save_rail_width(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.rail_resize.pending = Some(self.app_preferences.value.rail_width);
        // The isolated renderer never writes the user's preferences.
        if crate::preview::active() || cfg!(test) || self.rail_resize.saving {
            return;
        }
        self.rail_resize.saving = true;
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            loop {
                let Ok(width) = this.update(cx, |this, _| this.rail_resize.pending.take()) else {
                    return;
                };
                let Some(width) = width else {
                    let _ = this.update(cx, |this, _| this.rail_resize.saving = false);
                    return;
                };
                let saved = cx
                    .background_spawn(async move {
                        crate::control::call("desktop.settings.set", json!({ "rail_width": width }))
                    })
                    .await;
                if this
                    .update(cx, |this, cx| match saved {
                        Ok(value) => {
                            if let Some(revision) = value["revision"].as_u64() {
                                this.app_preferences.value.revision =
                                    this.app_preferences.value.revision.max(revision);
                            }
                        }
                        Err(_) => this.say(t("try_again"), cx),
                    })
                    .is_err()
                {
                    return;
                }
            }
        }));
    }
}
