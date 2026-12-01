//! FEN-304: the sidebar's right edge drags it wider or narrower, the width is
//! kept, and a double-click goes back to the default.

use super::{FennecWindow, Route, rail::RAIL_WIDTH};
use crate::board::Project;
use gpui::{Entity, Modifiers, MouseButton, TestAppContext, VisualTestContext, point, px};

fn window(cx: &mut TestAppContext) -> (Entity<FennecWindow>, &mut VisualTestContext) {
    cx.update(gpui_base::init);
    let (app, cx) = cx.add_window_view(|window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.projects = vec![Project {
            id: "long".into(),
            key: "LNG".into(),
            name: "A project with a name far too long for any sidebar width".into(),
            description: "And a description that is longer still, so it has to end in an ellipsis".into(),
            ..Default::default()
        }];
        app.requests.insert("long".into(), Vec::new());
        app.route = Some(Route::Project("long".into()));
        app
    });
    cx.simulate_resize(gpui::size(px(1200.0), px(800.0)));
    cx.run_until_parked();
    (app, cx)
}

fn width(cx: &mut VisualTestContext) -> f32 {
    cx.run_until_parked();
    f32::from(cx.debug_bounds("rail").expect("rail").size.width)
}

fn edge(cx: &mut VisualTestContext) -> gpui::Point<gpui::Pixels> {
    cx.run_until_parked();
    let bounds = cx.debug_bounds("rail").unwrap();
    point(bounds.right() - px(2.0), bounds.top() + px(300.0))
}

fn resize_rail(cx: &mut VisualTestContext, delta: f32) {
    let start = edge(cx);
    let end = start + point(px(delta), px(0.0));
    let step = if delta > 0.0 { 10.0 } else { -10.0 };
    cx.simulate_mouse_down(start, MouseButton::Left, Modifiers::default());
    cx.simulate_mouse_move(start + point(px(step), px(0.0)), Some(MouseButton::Left), Modifiers::default());
    cx.simulate_mouse_move(end, Some(MouseButton::Left), Modifiers::default());
    cx.simulate_mouse_up(end, MouseButton::Left, Modifiers::default());
    cx.run_until_parked();
}

#[gpui::test]
fn rail_edge_drag_resizes_clamps_and_queues_one_save(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    assert_eq!(width(cx), RAIL_WIDTH);
    resize_rail(cx, 100.0);
    assert_eq!(width(cx), RAIL_WIDTH + 100.0);
    app.read_with(cx, |app, _| {
        assert_eq!(app.app_preferences.value.rail_width, 380);
        assert_eq!(app.rail_resize_busy(), true);
    });
    // The content panel follows the edge, and the sidebar's search button
    // stays at its right end (FEN-318).
    let panel = cx.debug_bounds("main-panel").unwrap();
    assert_eq!(panel.left(), px(380.0));
    let plus = cx.debug_bounds("rail-new-project").unwrap();
    assert!(plus.right() <= px(380.0) && plus.right() > px(380.0 - 20.0), "top row buttons follow the edge");
    // At least 240, at most 400 (Grok Bot's, FEN-378).
    resize_rail(cx, -1000.0);
    assert_eq!(width(cx), 240.0);
    resize_rail(cx, 2000.0);
    assert_eq!(width(cx), 400.0);
    // A narrow window keeps 600 for the content beside the sidebar without
    // forgetting the saved width.
    cx.simulate_resize(gpui::size(px(900.0), px(800.0)));
    assert_eq!(width(cx), 900.0 - 600.0);
    app.read_with(cx, |app, _| assert_eq!(app.app_preferences.value.rail_width, 400));
}

#[gpui::test]
fn narrow_rail_rows_stay_inside_it(cx: &mut TestAppContext) {
    let (_app, cx) = window(cx);
    resize_rail(cx, -1000.0);
    let rail = cx.debug_bounds("rail").unwrap();
    let row = cx.debug_bounds("rail-queue-long").expect("project row");
    assert!(row.right() <= rail.right(), "the long name is cut off with an ellipsis, not spilled");
}

#[gpui::test]
fn rail_resize_escape_restores_default_width_without_saving(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let start = edge(cx);
    cx.simulate_mouse_down(start, MouseButton::Left, Modifiers::default());
    cx.simulate_mouse_move(start + point(px(10.0), px(0.0)), Some(MouseButton::Left), Modifiers::default());
    cx.simulate_mouse_move(start + point(px(90.0), px(0.0)), Some(MouseButton::Left), Modifiers::default());
    cx.simulate_keystrokes("escape");
    cx.simulate_mouse_up(start + point(px(90.0), px(0.0)), MouseButton::Left, Modifiers::default());
    assert_eq!(width(cx), RAIL_WIDTH);
    app.read_with(cx, |app, _| {
        assert_eq!(app.app_preferences.value.rail_width, 0);
        assert!(!app.rail_resize_busy());
    });
}

#[gpui::test]
fn rail_resize_double_click_returns_to_default_width(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    resize_rail(cx, 80.0);
    let at = edge(cx);
    cx.simulate_event(gpui::MouseDownEvent {
        position: at,
        button: MouseButton::Left,
        modifiers: Modifiers::default(),
        click_count: 2,
        first_mouse: false,
    });
    cx.simulate_mouse_up(at, MouseButton::Left, Modifiers::default());
    assert_eq!(width(cx), RAIL_WIDTH);
    app.read_with(cx, |app, _| assert_eq!(app.app_preferences.value.rail_width, 0));
}
