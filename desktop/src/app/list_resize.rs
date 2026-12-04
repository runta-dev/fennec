//! Resizing the project's request list against the thread left of it (FEN-289), using the
//! same GPUI resize band as Herdr. The width persists through the daemon's
//! `desktop.settings` as `list_width` (THI-153). FEN-106 replaced the sidebar
//! (whose width used to be resized here too) with a fixed rail; FEN-304
//! made the rail resizable again (rail_resize.rs).
use super::*;
use gpui_base::{HandleEdge, resize_handle};
use serde_json::json;

/// The request list keeps at least this much, and the thread beside it
/// keeps at least `THREAD_MIN`.
pub(crate) const LIST_MIN: f32 = 240.0;
pub(crate) const LIST_MAX: f32 = 720.0;
/// Added to the automatic 1/3 split for the right pane's default width (FEN-906).
pub(crate) const LIST_DEFAULT_EXTRA: f32 = 50.0;
const THREAD_MIN: f32 = 360.0;

#[derive(Default)]
pub(crate) struct State {
    pub drag: Option<(f32, u16)>,
    pub pending: Option<u16>,
    pub saving: bool,
    focus: Option<FocusHandle>,
}
#[derive(Clone)]
pub(super) struct ListDrag;
impl Render for ListDrag {
    fn render(&mut self, _: &mut Window, _: &mut Context<Self>) -> impl IntoElement {
        div().size(px(0.0))
    }
}
impl FennecWindow {
    /// Width left for the request list and the thread, right of the rail.
    fn main_width(&self, window: &Window) -> f32 {
        f32::from(window.viewport_size().width) - self.rail_width(window)
    }
    fn list_max(&self, window: &Window) -> f32 {
        (self.main_width(window) - THREAD_MIN).clamp(LIST_MIN, LIST_MAX)
    }
    /// 0 is the automatic width: a third of the main area (FEN-209) plus
    /// `LIST_DEFAULT_EXTRA` (FEN-906), clamped so the thread keeps `THREAD_MIN`.
    pub(super) fn list_width(&self, window: &Window) -> f32 {
        match self.app_preferences.value.list_width {
            0 => ((self.main_width(window) / 3.0).round() + LIST_DEFAULT_EXTRA)
                .clamp(LIST_MIN, self.list_max(window)),
            w => (w as f32).clamp(LIST_MIN, self.list_max(window)),
        }
    }
    /// True while the column is being dragged or its width is being saved,
    /// so a settings reply doesn't overwrite the width on screen.
    pub(crate) fn column_resize_busy(&self) -> bool {
        let s = &self.list_resize;
        s.drag.is_some() || s.saving || s.pending.is_some()
    }
    pub(super) fn list_resize_handle(&self, cx: &Context<Self>) -> impl IntoElement {
        resize_handle("list-resize", Axis::Horizontal)
            .inside(HandleEdge::Leading)
            // The column already paints its themed hairline. Reuse only the
            // handle's hit area and cursor, without a second default-theme line.
            .with_appearance(std::rc::Rc::new(|_, _, _| {
                Some(div().size_full().into_any_element())
            }))
            .debug_selector(|| "list-resize".into())
            .on_drag(ListDrag, |drag, _, _, cx| cx.new(|_| drag.clone()))
            .on_mouse_down(
                MouseButton::Left,
                cx.listener(move |this, event: &MouseDownEvent, window, cx| {
                    cx.stop_propagation();
                    this.list_resize.focus = window.focused(cx);
                    this.focus.focus(window, cx);
                    if event.click_count == 2 {
                        this.list_resize.drag = None;
                        this.app_preferences.value.list_width = 0;
                        this.save_list_width(window, cx);
                        this.restore_column_focus(window, cx);
                    } else {
                        let width = this.list_width(window).round() as u16;
                        this.list_resize_from_auto = this.app_preferences.value.list_width == 0;
                        this.list_resize.drag = Some((f32::from(event.position.x), width));
                    }
                    cx.notify();
                }),
            )
    }
    pub(super) fn drag_list(
        &mut self,
        event: &DragMoveEvent<ListDrag>,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let Some((start, width)) = self.list_resize.drag else {
            return;
        };
        // FEN-289: the column sits on the right, so dragging its left edge
        // leftwards widens it.
        let width = (width as f32 + start - f32::from(event.event.position.x))
            .clamp(LIST_MIN, self.list_max(window))
            .round() as u16;
        if width != self.app_preferences.value.list_width {
            self.app_preferences.value.list_width = width;
            cx.notify();
        }
    }
    pub(super) fn finish_list_resize(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if let Some((_, before)) = self.list_resize.drag.take() {
            // A drag from the automatic width counts as a change once it
            // moved, so the width stops following the window.
            let before = if self.list_resize_from_auto { 0 } else { before };
            if before != self.app_preferences.value.list_width {
                self.save_list_width(window, cx);
            }
        }
        self.restore_column_focus(window, cx);
        self.list_resize_from_auto = false;
    }
    /// Escape during a drag: put the width back and don't save.
    pub(super) fn cancel_list_resize(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if let Some((_, width)) = self.list_resize.drag.take() {
            self.app_preferences.value.list_width =
                if self.list_resize_from_auto { 0 } else { width };
            self.restore_column_focus(window, cx);
        }
        self.list_resize_from_auto = false;
    }
    fn restore_column_focus(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if let Some(focus) = self.list_resize.focus.take() {
            focus.focus(window, cx);
        }
    }
    fn save_list_width(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let width = self.app_preferences.value.list_width;
        self.list_resize.pending = Some(width);
        // The isolated renderer never writes the user's preferences.
        if crate::preview::active() || cfg!(test) || self.list_resize.saving {
            return;
        }
        self.list_resize.saving = true;
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            loop {
                let Ok(width) = this.update(cx, |this, _| this.list_resize.pending.take()) else {
                    return;
                };
                let Some(width) = width else {
                    let _ = this.update(cx, |this, _| this.list_resize.saving = false);
                    return;
                };
                let saved = cx
                    .background_spawn(async move {
                        crate::control::call("desktop.settings.set", json!({ "list_width": width }))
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
