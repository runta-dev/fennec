//! FEN-404: the channel's scroll-to-bottom button shows while the list is
//! scrolled up, takes the list down with FEN-382's glide, and dots a
//! message that came in meanwhile.

use super::super::request_attachments::main_draft;
use super::super::{FennecWindow, Route};
use crate::board::{MainChannel, MainMessage, Project};
use gpui::{point, px, size, Entity, Modifiers, Pixels, TestAppContext, VisualTestContext};
use std::time::Duration;

fn message(id: u64, agent: bool) -> MainMessage {
    MainMessage {
        id,
        agent,
        author: if agent { "owner agent" } else { "jordanlee" }.into(),
        at: "2026-12-01T03:00:00Z".into(),
        body: format!("Message {id}"),
        ..Default::default()
    }
}

/// A loaded channel of 40 messages at the bottom; nothing polls.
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
        let channel = MainChannel {
            messages: (1..=40).map(|id| message(id, id % 2 == 0)).collect(),
            handled: Some(40),
            next: 41,
            ..Default::default()
        };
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
    // The resize can leave the list off the bottom for a frame; let any
    // fade that started then finish.
    redraw(&app, cx);
    std::thread::sleep(Duration::from_millis(200));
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

fn scroll_up(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) {
    app.update(cx, |app, cx| {
        app.main.scroll.set_offset(point(px(0.0), px(-200.0)));
        cx.notify();
    });
    cx.run_until_parked();
    // The frame after layout draws what the layout decided.
    redraw(app, cx);
}

fn shown(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) -> bool {
    app.read_with(cx, |app, _| app.main.jump.get().shown)
}

#[gpui::test]
fn at_the_bottom_there_is_no_button(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let (y, max) = scroll(&app, cx);
    assert!(max > px(100.0), "the list scrolls: {max:?}");
    assert_eq!(y, -max);
    assert!(!shown(&app, cx));
    assert!(cx.debug_bounds("main-jump-bottom").is_none());
}

/// Scrolled up: the button shows centred over the bottom of the list, and
/// stays put without asking for frames once faded in.
#[gpui::test]
fn scrolled_up_the_button_shows_centred_above_the_composer(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    scroll_up(&app, cx);
    assert!(shown(&app, cx));
    let button = cx.debug_bounds("main-jump-bottom").expect("button drawn");
    let list = cx.debug_bounds("main-list").expect("list drawn");
    let centre = (button.left() + button.right()) / 2.0;
    let list_centre = (list.left() + list.right()) / 2.0;
    assert!((centre - list_centre).abs() < px(1.0), "centred: {centre:?} vs {list_centre:?}");
    assert!(button.bottom() <= list.bottom() && button.bottom() > list.bottom() - px(30.0), "just above the composer");
    let messages = app.read_with(cx, |app, _| app.main.scroll.bounds());
    assert!(messages.bottom() <= button.top() - px(6.0), "the button stays below the message viewport: {messages:?} vs {button:?}");
    // A little within the threshold still counts as at the bottom.
    let (_, max) = scroll(&app, cx);
    app.update(cx, |app, cx| {
        app.main.scroll.set_offset(point(px(0.0), -max + px(20.0)));
        cx.notify();
    });
    cx.run_until_parked();
    redraw(&app, cx);
    assert!(!shown(&app, cx), "within 32 px of the bottom it goes");
}

/// The click glides the list down (FEN-382's follow) and the button goes.
#[gpui::test]
fn clicking_it_glides_to_the_bottom(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    scroll_up(&app, cx);
    // Let the fade-in finish so the click lands on a resting button.
    std::thread::sleep(Duration::from_millis(200));
    redraw(&app, cx);
    let button = cx.debug_bounds("main-jump-bottom").expect("button drawn");
    cx.simulate_click(button.center(), Modifiers::default());
    cx.run_until_parked();
    app.read_with(cx, |app, _| assert!(app.main.follow.get().is_some(), "gliding, not jumping"));
    redraw(&app, cx);
    assert!(!shown(&app, cx), "hidden while it glides");
    std::thread::sleep(super::super::motion::FOLLOW);
    redraw(&app, cx);
    redraw(&app, cx);
    let (y, max) = scroll(&app, cx);
    assert_eq!(y, -max, "landed at the bottom");
    std::thread::sleep(Duration::from_millis(200));
    redraw(&app, cx);
    assert!(cx.debug_bounds("main-jump-bottom").is_none(), "faded out");
}

/// A message arriving while scrolled up puts a dot on the button; back at
/// the bottom it is gone.
#[gpui::test]
fn a_message_while_scrolled_up_dots_the_button(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    scroll_up(&app, cx);
    assert!(cx.debug_bounds("main-jump-unread").is_none());
    let delta = MainChannel { messages: vec![message(41, true)], handled: Some(40), next: 42, ..Default::default() };
    cx.update(|_, cx| app.update(cx, |app, cx| app.show_main(delta, true, cx)));
    cx.run_until_parked();
    redraw(&app, cx);
    assert!(cx.debug_bounds("main-jump-unread").is_some(), "dot drawn");
    app.update(cx, |app, cx| {
        app.main.scroll.scroll_to_bottom();
        cx.notify();
    });
    cx.run_until_parked();
    redraw(&app, cx);
    app.read_with(cx, |app, _| assert!(!app.main.jump.get().unread));
}

/// At the bottom, a new message's glide doesn't flash the button.
#[gpui::test]
fn a_glide_to_a_new_message_shows_no_button(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let delta = MainChannel { messages: vec![message(41, true)], handled: Some(40), next: 42, ..Default::default() };
    cx.update(|_, cx| app.update(cx, |app, cx| app.show_main(delta, true, cx)));
    cx.run_until_parked();
    for _ in 0..3 {
        redraw(&app, cx);
        assert!(!shown(&app, cx));
    }
}
