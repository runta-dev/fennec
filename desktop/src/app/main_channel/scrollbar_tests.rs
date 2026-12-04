//! FEN-416: the channel's scrollbar follows the list, and a press or a drag
//! on it scrolls the list like the terminal's.

use super::super::request_attachments::main_draft;
use super::super::{FennecWindow, Route};
use crate::board::{MainChannel, MainMessage, Project};
use gpui::{point, px, size, Entity, Modifiers, MouseButton, Pixels, TestAppContext, VisualTestContext};

fn message(id: u64) -> MainMessage {
    MainMessage {
        id,
        agent: id % 2 == 0,
        author: "jordanlee".into(),
        at: "2026-12-01T03:00:00Z".into(),
        body: format!("Message {id}"),
        ..Default::default()
    }
}

/// A loaded channel of 40 messages, at the bottom.
fn window(cx: &mut TestAppContext) -> (Entity<FennecWindow>, &mut VisualTestContext) {
    cx.update(gpui_base::init);
    let (app, cx) = cx.add_window_view(|window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.board_scope = None;
        app.projects = vec![Project { id: "alpha".into(), name: "alpha".into(), key: "AL".into(), ..Default::default() }];
        app.route = Some(Route::Project("alpha".into()));
        app.main.switch_channel(main_draft("alpha"), window, cx);
        app.main.project = Some("alpha".into());
        app.main.polling = Some("alpha".into());
        let channel = MainChannel { messages: (1..=40).map(message).collect(), handled: Some(40), next: 41, ..Default::default() };
        app.show_main(channel, false, cx);
        app
    });
    cx.simulate_resize(size(px(1200.0), px(800.0)));
    cx.run_until_parked();
    app.update(cx, |app, cx| {
        app.main.scroll.scroll_to_bottom();
        cx.notify();
    });
    cx.run_until_parked();
    redraw(&app, cx);
    (app, cx)
}

fn redraw(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) {
    app.update(cx, |_, cx| cx.notify());
    cx.run_until_parked();
}

fn scroll(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) -> (Pixels, Pixels) {
    app.read_with(cx, |app, _| (app.main.scroll.offset().y, app.main.scroll.max_offset().y))
}

/// A press on the rail above the thumb takes the list there; dragging the
/// thumb down takes it back to the bottom.
#[gpui::test]
fn pressing_and_dragging_the_bar_scrolls_the_list(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let (y, max) = scroll(&app, cx);
    assert!(max > px(100.0), "the list scrolls: {max:?}");
    assert_eq!(y, -max);
    let list = cx.debug_bounds("main-list").expect("list drawn");
    let x = list.right() - px(6.0);
    let top = point(x, list.top() + px(8.0));
    cx.simulate_mouse_down(top, MouseButton::Left, Modifiers::default());
    cx.simulate_mouse_up(top, MouseButton::Left, Modifiers::default());
    cx.run_until_parked();
    assert_eq!(scroll(&app, cx).0, px(0.0), "a press at the rail's top goes to the top");
    app.read_with(cx, |app, _| assert!(app.main.scrollbar_grab.get().is_none(), "released"));

    // The thumb is at the top now: grab it and drag it to the bottom.
    cx.simulate_mouse_down(top, MouseButton::Left, Modifiers::default());
    let bottom = point(x, list.bottom());
    cx.simulate_mouse_move(bottom, MouseButton::Left, Modifiers::default());
    cx.simulate_mouse_up(bottom, MouseButton::Left, Modifiers::default());
    cx.run_until_parked();
    redraw(&app, cx);
    let (y, max) = scroll(&app, cx);
    assert_eq!(y, -max, "dragged to the bottom");
}

/// A press away from the bar's strip (on the messages) doesn't scroll.
#[gpui::test]
fn a_press_on_the_messages_leaves_the_list(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let before = scroll(&app, cx).0;
    let list = cx.debug_bounds("main-list").expect("list drawn");
    let p = point(list.right() - px(40.0), list.top() + px(8.0));
    cx.simulate_mouse_down(p, MouseButton::Left, Modifiers::default());
    cx.simulate_mouse_up(p, MouseButton::Left, Modifiers::default());
    cx.run_until_parked();
    assert_eq!(scroll(&app, cx).0, before);
    app.read_with(cx, |app, _| assert!(app.main.scrollbar_grab.get().is_none()));
}
