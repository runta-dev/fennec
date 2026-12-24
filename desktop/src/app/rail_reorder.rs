//! Sidebar rows are dragged into an order of the person's choosing. The
//! daemon keeps it with the tab layout (`desktop.layout`, operation
//! `reorder`), by group, so it survives restarts and reconnects. A session
//! that was never placed stays above the placed ones, newest activity first.
use super::rail::{OTHER_ROW_HEIGHT, ROW_GAP};
use super::*;
use serde_json::json;
use std::time::Instant;

/// From one row's top to the next.
const PITCH: f32 = OTHER_ROW_HEIGHT + ROW_GAP;
/// Holding a row this close to the list's top or bottom scrolls it.
const SCROLL_EDGE: f32 = 28.0;
/// Points per second.
const SCROLL_SPEED: f32 = 600.0;

#[derive(Default)]
pub(crate) struct State {
    /// The dragged row and the row it would land before ("" is the end).
    hover: Option<(String, String)>,
    /// The rows as they were committed when the drag came over the list.
    /// Hit testing uses these, never the previewed or gliding rows.
    slots: Vec<String>,
    /// The pointer's distance below the list's top, and the list's height.
    pointer: Option<(f32, f32)>,
    pub(super) scroll: ScrollHandle,
    motion: row_motion::RowMotion,
    gliding: bool,
    frame: Option<Instant>,
}

impl State {
    pub(super) fn cancel(&mut self) {
        self.hover = None;
        self.slots.clear();
        self.pointer = None;
    }

    /// The row being dragged over the list.
    pub(super) fn dragged(&self) -> Option<&String> {
        self.hover.as_ref().map(|(key, _)| key)
    }

    /// How far `key` is drawn from its place while rows make room.
    pub(super) fn offset(&self, key: &str) -> f32 {
        self.motion
            .offset(key, self.frame.unwrap_or_else(Instant::now))
    }

    /// Finds the slot under the pointer. Returns whether it changed.
    fn aim(&mut self, drag: &str) -> bool {
        let Some((y, _)) = self.pointer else {
            return false;
        };
        let y = y - f32::from(self.scroll.offset().y);
        let index = (y.max(0.0) / PITCH).floor() as usize;
        let before = self
            .slots
            .iter()
            .filter(|key| *key != drag)
            .nth(index)
            .cloned()
            .unwrap_or_default();
        let next = Some((drag.to_owned(), before));
        let changed = self.hover != next;
        self.hover = next;
        changed
    }
}

#[derive(Clone)]
pub(super) struct SessionDrag {
    pub key: String,
    pub title: SharedString,
}
impl Render for SessionDrag {
    fn render(&mut self, _: &mut Window, _: &mut Context<Self>) -> impl IntoElement {
        div()
            .px(px(12.0))
            .py(px(7.0))
            .max_w(px(240.0))
            .truncate()
            .rounded(px(7.0))
            .bg(c("f_card"))
            .border_1()
            .border_color(c("f_field"))
            .shadow(ui::selection_shadow())
            .text_size(px(13.0))
            .text_color(c("f_text"))
            .child(self.title.clone())
    }
}

impl FennecWindow {
    /// Puts the placed sessions in their saved order, below the others.
    pub(super) fn placed<'a>(&self, mut rows: Vec<&'a Session>) -> Vec<&'a Session> {
        let order = &self.layout.order;
        if !order.is_empty() {
            // Stable: sessions that were never placed keep their order on top.
            rows.sort_by_cached_key(|s| {
                self.session_group(&s.address)
                    .and_then(|id| order.iter().position(|placed| placed == id))
                    .map_or(0, |at| at + 1)
            });
        }
        rows
    }

    fn session_group(&self, address: &str) -> Option<&String> {
        self.layout
            .groups
            .iter()
            .find(|g| g.tabs.iter().any(|key| key == address))
            .map(|g| &g.id)
    }

    /// The sidebar's rows, with a dragged row shown where it would land.
    pub(super) fn rail_rows(&self, query: &str) -> Vec<&Session> {
        let mut rows = self.search_hits(query);
        if query.is_empty() && self.rail_reorder.hover.is_some() {
            let keys = tabs::preview_keys(
                rows.iter().map(|s| s.address.clone()).collect(),
                &self.rail_reorder.hover,
            );
            rows.sort_by_cached_key(|s| keys.iter().position(|key| key == &s.address));
        }
        rows
    }

    pub(super) fn reorder_pending(&self) -> bool {
        self.layout
            .pending
            .as_ref()
            .is_some_and(|request| request["operation"] == "reorder")
    }

    pub(super) fn drag_session(
        &mut self,
        event: &DragMoveEvent<SessionDrag>,
        _: &mut Window,
        cx: &mut Context<Self>,
    ) {
        if !event.bounds.contains(&event.event.position) {
            // Outside the list the rows return; dropping there changes nothing.
            if self.rail_reorder.hover.is_some() {
                self.rail_reorder.cancel();
                cx.notify();
            }
            return;
        }
        let drag = event.drag(cx).key.clone();
        let keys: Vec<String> = self
            .search_hits("")
            .iter()
            .map(|s| s.address.clone())
            .collect();
        if !keys.contains(&drag) {
            return;
        }
        let state = &mut self.rail_reorder;
        state.slots = keys;
        state.pointer = Some((
            f32::from(event.event.position.y - event.bounds.top()),
            f32::from(event.bounds.size.height),
        ));
        if state.aim(&drag) {
            cx.notify();
        }
    }

    pub(super) fn drop_session(
        &mut self,
        drag: &SessionDrag,
        _: &mut Window,
        cx: &mut Context<Self>,
    ) {
        cx.stop_propagation();
        let hover = self.rail_reorder.hover.clone();
        let slots = std::mem::take(&mut self.rail_reorder.slots);
        self.rail_reorder.cancel();
        cx.notify();
        if hover.as_ref().is_none_or(|(key, _)| key != &drag.key) || self.layout.pending.is_some()
        {
            return;
        }
        let rows = tabs::preview_keys(slots.clone(), &hover);
        if rows == slots {
            return;
        }
        // Show the new order now; the daemon's answer replaces it.
        let mut order: Vec<String> = rows
            .iter()
            .filter_map(|key| self.session_group(key).cloned())
            .collect();
        let rest: Vec<String> = self
            .layout
            .order
            .iter()
            .filter(|id| !order.contains(id))
            .cloned()
            .collect();
        order.extend(rest);
        self.layout.order = order;
        self.layout.pending = Some(json!({"operation": "reorder", "tab": drag.key, "order": rows}));
    }

    /// Each frame: scrolls the list under a row held at its edge, and lets
    /// the rows glide as they make room for it.
    pub(super) fn step_rail(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let now = Instant::now();
        let elapsed = self
            .rail_reorder
            .frame
            .map_or(0.0, |last| now.duration_since(last).as_secs_f32().min(0.05));
        self.rail_reorder.frame = Some(now);
        let dragging = cx.has_active_drag();
        if !dragging {
            self.rail_reorder.cancel();
        }
        let state = &mut self.rail_reorder;
        if let (Some(drag), Some((y, height))) = (state.dragged().cloned(), state.pointer) {
            let direction = if y < SCROLL_EDGE {
                1.0
            } else if y > height - SCROLL_EDGE {
                -1.0
            } else {
                0.0
            };
            let offset = state.scroll.offset();
            let top = f32::from(offset.y);
            let lowest = -f32::from(state.scroll.max_offset().y).max(0.0);
            let next = (top + direction * SCROLL_SPEED * elapsed).clamp(lowest, 0.0);
            if direction != 0.0 {
                if next != top {
                    state.scroll.set_offset(point(offset.x, px(next)));
                    state.aim(&drag);
                }
                // Keep going while the row is held there.
                window.request_animation_frame();
            }
        }
        // Rows glide only around a drag; a change of activity still moves
        // its row at once.
        if !dragging && !self.rail_reorder.gliding {
            self.rail_reorder.motion = Default::default();
            return;
        }
        let query = self.query(cx);
        let positions: Vec<(String, f32)> = self
            .rail_rows(&query)
            .iter()
            .enumerate()
            .map(|(index, s)| (s.address.clone(), index as f32 * PITCH))
            .collect();
        let state = &mut self.rail_reorder;
        state.gliding = state.motion.update(&positions, &query, now);
        if state.gliding {
            window.request_animation_frame();
        }
    }
}

#[cfg(test)]
mod tests {
    use super::{EventLines, FennecWindow, Route, json, sessions, tabs};
    use gpui::{Entity, Modifiers, MouseButton, TestAppContext, VisualTestContext, point, px};

    fn window(cx: &mut TestAppContext) -> (Entity<FennecWindow>, &mut VisualTestContext) {
        cx.update(gpui_base::init);
        cx.add_window_view(|window, cx| {
            let (_, receive) = async_channel::unbounded();
            let mut app = FennecWindow::build(receive, window, cx, false);
            let record = |address: &str, name: &str, ms: u64| {
                json!({"address": address, "state": "live", "title": name,
                    "labels": {"fennec.session": name, "fennec.agent": "codex"},
                    "status": {"app": "codex", "state": "idle"}, "created_ms": ms, "status_ms": ms})
            };
            let records = json!([
                record("cloud:a", "alpha", 30),
                record("cloud:b", "beta", 20),
                record("cloud:c", "gamma", 10),
            ]);
            app.events = Some(EventLines::new(&json!({"terminals": records, "seq": 1})));
            app.sessions = sessions::from_terminals(records.as_array().unwrap());
            app.layout_snapshot();
            app.layout.groups = ["a", "b", "c"]
                .iter()
                .map(|key| tabs::Group {
                    id: format!("group-{key}"),
                    tabs: vec![format!("cloud:{key}")],
                    active: format!("cloud:{key}"),
                    custom: false,
                })
                .collect();
            app.route = Some(Route::Session("cloud:a".into()));
            app.apply_layout();
            app
        })
    }

    fn rows(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) -> Vec<String> {
        app.read_with(cx, |app, _| {
            app.rail_rows("")
                .iter()
                .map(|s| s.address.clone())
                .collect()
        })
    }

    fn center(cx: &mut VisualTestContext, key: &str) -> gpui::Point<gpui::Pixels> {
        cx.run_until_parked();
        cx.debug_bounds(Box::leak(format!("rail-session-{key}").into_boxed_str()))
            .unwrap_or_else(|| panic!("missing row {key}"))
            .center()
    }

    fn drag(cx: &mut VisualTestContext, from: &str, to: &str, release: bool) {
        let start = center(cx, from);
        let end = center(cx, to);
        cx.simulate_mouse_move(start, None, Modifiers::default());
        cx.simulate_mouse_down(start, MouseButton::Left, Modifiers::default());
        cx.simulate_mouse_move(
            start + point(px(0.0), px(12.0)),
            Some(MouseButton::Left),
            Modifiers::default(),
        );
        cx.simulate_mouse_move(end, Some(MouseButton::Left), Modifiers::default());
        if release {
            cx.simulate_mouse_up(end, MouseButton::Left, Modifiers::default());
        }
        cx.run_until_parked();
    }

    #[gpui::test]
    fn dragging_a_row_saves_the_new_order(cx: &mut TestAppContext) {
        let (app, cx) = window(cx);
        assert_eq!(rows(&app, cx), ["cloud:a", "cloud:b", "cloud:c"]);
        drag(cx, "cloud:c", "cloud:a", true);
        app.read_with(cx, |app, _| {
            let request = app.layout.pending.as_ref().expect("drop must save the order");
            assert_eq!(request["operation"], "reorder");
            assert_eq!(request["order"], json!(["cloud:c", "cloud:a", "cloud:b"]));
            assert_eq!(app.layout.order, ["group-c", "group-a", "group-b"]);
            assert!(
                app.route == Some(Route::Session("cloud:a".into())),
                "a drag is not a click"
            );
        });
        assert_eq!(rows(&app, cx), ["cloud:c", "cloud:a", "cloud:b"]);
    }

    #[gpui::test]
    fn first_row_can_land_in_the_last_place(cx: &mut TestAppContext) {
        let (app, cx) = window(cx);
        drag(cx, "cloud:a", "cloud:c", true);
        assert_eq!(rows(&app, cx), ["cloud:b", "cloud:c", "cloud:a"]);
    }

    #[gpui::test]
    fn rows_preview_the_drop_and_return_when_it_is_cancelled(cx: &mut TestAppContext) {
        let (app, cx) = window(cx);
        cx.update(|window, cx| {
            let focus = app.read(cx).focus.clone();
            focus.focus(window, cx)
        });
        drag(cx, "cloud:c", "cloud:a", false);
        assert_eq!(rows(&app, cx), ["cloud:c", "cloud:a", "cloud:b"]);
        cx.simulate_keystrokes("escape");
        cx.run_until_parked();
        assert_eq!(rows(&app, cx), ["cloud:a", "cloud:b", "cloud:c"]);
        app.read_with(cx, |app, _| {
            assert!(app.layout.pending.is_none());
            assert!(app.layout.order.is_empty());
        });
    }

    #[gpui::test]
    fn dropping_outside_the_list_changes_nothing(cx: &mut TestAppContext) {
        let (app, cx) = window(cx);
        let start = center(cx, "cloud:c");
        let outside = point(px(700.0), px(350.0));
        cx.simulate_mouse_down(start, MouseButton::Left, Modifiers::default());
        cx.simulate_mouse_move(
            start - point(px(0.0), px(40.0)),
            Some(MouseButton::Left),
            Modifiers::default(),
        );
        cx.simulate_mouse_move(outside, Some(MouseButton::Left), Modifiers::default());
        cx.simulate_mouse_up(outside, MouseButton::Left, Modifiers::default());
        cx.run_until_parked();
        assert_eq!(rows(&app, cx), ["cloud:a", "cloud:b", "cloud:c"]);
        app.read_with(cx, |app, _| assert!(app.layout.pending.is_none()));
    }

    #[gpui::test]
    fn unplaced_sessions_stay_above_the_placed_ones(cx: &mut TestAppContext) {
        let (app, cx) = window(cx);
        app.update(cx, |app, _| {
            app.layout.order = vec!["group-c".into(), "group-gone".into(), "group-a".into()];
        });
        assert_eq!(rows(&app, cx), ["cloud:b", "cloud:c", "cloud:a"]);
    }
}
