//! THI-153: the project's request list resizes against the thread beside it and keeps its width.
//! FEN-289: the list is on the right, so its left edge is the one dragged.

use super::{FennecWindow, Route};
use crate::board::{Project, Request};
use gpui::{
    Entity, Modifiers, MouseButton, TestAppContext, VisualTestContext, point, px,
};

fn window(cx: &mut TestAppContext) -> (Entity<FennecWindow>, &mut VisualTestContext) {
    cx.update(gpui_base::init);
    let (app, cx) = cx.add_window_view(|window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.projects = vec![Project {
            id: "this".into(),
            key: "THI".into(),
            name: "Fennec".into(),
            ..Default::default()
        }];
        app.requests.insert(
            "this".into(),
            vec![Request {
                number: 153,
                title: "Resize".into(),
                status: "working".into(),
                ..Default::default()
            }],
        );
        app.route = Some(Route::Project("this".into()));
        app
    });
    cx.simulate_resize(gpui::size(px(1200.0), px(800.0)));
    cx.run_until_parked();
    (app, cx)
}

fn width(cx: &mut VisualTestContext) -> f32 {
    cx.run_until_parked();
    f32::from(cx.debug_bounds("list-column").expect("list column").size.width)
}

fn resize_list(cx: &mut VisualTestContext, delta: f32) {
    cx.run_until_parked();
    let bounds = cx.debug_bounds("list-column").unwrap();
    let start = point(bounds.left() + px(2.0), bounds.top() + px(300.0));
    // FEN-289: the column is on the right; its left edge moves left to widen it.
    let end = start - point(px(delta), px(0.0));
    let step = if delta > 0.0 { -10.0 } else { 10.0 };
    cx.simulate_mouse_down(start, MouseButton::Left, Modifiers::default());
    cx.simulate_mouse_move(start + point(px(step), px(0.0)), Some(MouseButton::Left), Modifiers::default());
    cx.simulate_mouse_move(end, Some(MouseButton::Left), Modifiers::default());
    cx.simulate_mouse_up(end, MouseButton::Left, Modifiers::default());
    cx.run_until_parked();
}

#[gpui::test]
fn list_edge_drag_resizes_clamps_and_saves_once(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    // Automatic: a third of the 880 px beside the 320 px sidebar (FEN-287,
    // FEN-378; FEN-308 dropped the panel's inset) plus 50 px (FEN-906):
    // round(880 / 3) + 50 = 293 + 50 = 343.
    assert_eq!(width(cx), 343.0);
    resize_list(cx, 100.0);
    assert_eq!(width(cx), 443.0);
    app.read_with(cx, |app, _| {
        assert_eq!(app.app_preferences.value.list_width, 443);
        assert_eq!(app.list_resize.pending, Some(443));
    });
    resize_list(cx, -1000.0);
    assert_eq!(width(cx), 240.0);
    // At most 720 px, and the thread keeps 360 px: 880 - 360.
    resize_list(cx, 2000.0);
    assert_eq!(width(cx), 520.0);
    // A narrower window shrinks a saved width without forgetting it: the
    // sidebar narrows to 900 - 600 = 300, which leaves 600 - 360 for the list.
    cx.simulate_resize(gpui::size(px(900.0), px(800.0)));
    assert_eq!(width(cx), 240.0);
    app.read_with(cx, |app, _| assert_eq!(app.app_preferences.value.list_width, 520));
}

#[gpui::test]
fn list_resize_escape_restores_automatic_width_without_saving(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let auto = width(cx);
    let bounds = cx.debug_bounds("list-column").unwrap();
    let start = point(bounds.left() + px(2.0), bounds.top() + px(300.0));
    cx.simulate_mouse_down(start, MouseButton::Left, Modifiers::default());
    cx.simulate_mouse_move(start - point(px(10.0), px(0.0)), Some(MouseButton::Left), Modifiers::default());
    cx.simulate_mouse_move(start - point(px(90.0), px(0.0)), Some(MouseButton::Left), Modifiers::default());
    cx.simulate_keystrokes("escape");
    cx.simulate_mouse_up(start - point(px(90.0), px(0.0)), MouseButton::Left, Modifiers::default());
    assert_eq!(width(cx), auto);
    app.read_with(cx, |app, _| {
        assert_eq!(app.app_preferences.value.list_width, 0);
        assert_eq!(app.list_resize.pending, None);
    });
}

#[gpui::test]
fn list_resize_double_click_returns_to_automatic_width(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let auto = width(cx);
    resize_list(cx, 80.0);
    let bounds = cx.debug_bounds("list-column").unwrap();
    let at = point(bounds.left() + px(2.0), bounds.top() + px(300.0));
    cx.simulate_event(gpui::MouseDownEvent {
        position: at,
        button: MouseButton::Left,
        modifiers: Modifiers::default(),
        click_count: 2,
        first_mouse: false,
    });
    cx.simulate_mouse_up(at, MouseButton::Left, Modifiers::default());
    assert_eq!(width(cx), auto);
    app.read_with(cx, |app, _| assert_eq!(app.list_resize.pending, Some(0)));
}
