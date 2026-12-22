//! Both sidebars resize from their inner edge. A saved width of zero uses
//! the default. Resizing the window never overwrites a preferred width.
use super::rail::RAIL_WIDTH;
use super::*;
use gpui_base::{HandleEdge, resize_handle};
use serde_json::{Value, json};

pub(crate) const RAIL_MIN: f32 = 240.0;
pub(crate) const RAIL_MAX: f32 = 400.0;
const CONTENT_MIN: f32 = 600.0;
const SUBAGENTS_WIDTH: f32 = 264.0;

#[derive(Clone, Copy)]
pub(super) enum Side {
    Sessions,
    Subagents,
}

impl Side {
    fn setting(self, app: &mut FennecWindow) -> &mut u16 {
        let prefs = &mut app.app_preferences.value;
        match self {
            Self::Sessions => &mut prefs.rail_width,
            Self::Subagents => &mut prefs.subagents_width,
        }
    }

    fn max_width(self, app: &FennecWindow, window: &Window) -> f32 {
        let width = f32::from(window.viewport_size().width);
        match self {
            Self::Sessions => (width - CONTENT_MIN).clamp(RAIL_MIN, RAIL_MAX),
            Self::Subagents => ((width - app.rail_width(window)) * 0.42).clamp(0.0, RAIL_MAX),
        }
    }
}

#[derive(Clone, Copy)]
struct Drag {
    side: Side,
    x: f32,
    displayed: f32,
    original: u16,
}

#[derive(Default)]
pub(crate) struct State {
    drag: Option<Drag>,
    pending: Value,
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
    pub(crate) fn rail_width(&self, window: &Window) -> f32 {
        match self.app_preferences.value.rail_width {
            0 => RAIL_WIDTH,
            w => w as f32,
        }
        .clamp(RAIL_MIN, Side::Sessions.max_width(self, window))
    }

    pub(super) fn subagents_width(&self, window: &Window) -> f32 {
        match self.app_preferences.value.subagents_width {
            0 => SUBAGENTS_WIDTH,
            w => w as f32,
        }
        .min(Side::Subagents.max_width(self, window))
    }

    pub(crate) fn rail_resize_busy(&self) -> bool {
        let s = &self.rail_resize;
        s.drag.is_some() || s.saving || !s.pending.is_null()
    }

    pub(super) fn rail_resize_handle(&self, side: Side, cx: &Context<Self>) -> impl IntoElement {
        let (id, edge) = match side {
            Side::Sessions => ("rail-resize", HandleEdge::Trailing),
            Side::Subagents => ("subagents-resize", HandleEdge::Leading),
        };
        resize_handle(id, Axis::Horizontal)
            .inside(edge)
            .with_appearance(std::rc::Rc::new(|_, _, _| {
                Some(div().size_full().into_any_element())
            }))
            .debug_selector(|| id.into())
            .on_drag(RailResizeDrag, |drag, _, _, cx| cx.new(|_| drag.clone()))
            .on_mouse_down(
                MouseButton::Left,
                cx.listener(move |this, event: &MouseDownEvent, window, cx| {
                    cx.stop_propagation();
                    this.rail_resize.focus = window.focused(cx);
                    this.focus.focus(window, cx);
                    if event.click_count == 2 {
                        this.rail_resize.drag = None;
                        *side.setting(this) = 0;
                        this.save_rail_width(side, window, cx);
                        this.restore_rail_focus(window, cx);
                    } else {
                        let displayed = match side {
                            Side::Sessions => this.rail_width(window),
                            Side::Subagents => this.subagents_width(window),
                        };
                        this.rail_resize.drag = Some(Drag {
                            side,
                            x: f32::from(event.position.x),
                            displayed,
                            original: *side.setting(this),
                        });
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
        let Some(drag) = self.rail_resize.drag else {
            return;
        };
        let delta = f32::from(event.event.position.x) - drag.x;
        let max = drag.side.max_width(self, window);
        if max < RAIL_MIN {
            return;
        }
        let width = match drag.side {
            Side::Sessions => drag.displayed + delta,
            Side::Subagents => drag.displayed - delta,
        }
        .clamp(RAIL_MIN, max)
        .round() as u16;
        let setting = drag.side.setting(self);
        if width != *setting {
            *setting = width;
            cx.notify();
        }
    }

    pub(super) fn finish_rail_resize(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if let Some(drag) = self.rail_resize.drag.take() {
            if drag.original != *drag.side.setting(self) {
                self.save_rail_width(drag.side, window, cx);
            }
            self.restore_rail_focus(window, cx);
        }
    }

    pub(super) fn cancel_rail_resize(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if let Some(drag) = self.rail_resize.drag.take() {
            *drag.side.setting(self) = drag.original;
            self.restore_rail_focus(window, cx);
        }
    }

    fn restore_rail_focus(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if let Some(focus) = self.rail_resize.focus.take() {
            focus.focus(window, cx);
        }
    }

    fn save_rail_width(&mut self, side: Side, window: &mut Window, cx: &mut Context<Self>) {
        let key = match side {
            Side::Sessions => "rail_width",
            Side::Subagents => "subagents_width",
        };
        let width = *side.setting(self);
        self.rail_resize.pending[key] = json!(width);
        if crate::preview::active() || cfg!(test) || self.rail_resize.saving {
            return;
        }
        self.rail_resize.saving = true;
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            loop {
                let Ok(change) = this.update(cx, |this, _| {
                    let change = this.rail_resize.pending.take();
                    this.rail_resize.saving = !change.is_null();
                    change
                }) else {
                    return;
                };
                if change.is_null() {
                    return;
                }
                let saved = cx
                    .background_spawn(async move {
                        crate::control::call("desktop.settings.set", change)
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
