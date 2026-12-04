//! FEN-432: a jump to a message glides there (FEN-382's glide, aimed at
//! the message), starting a view away when it is far, then the message's
//! row lights up and fades without moving anything. Scrolling takes over.

use super::super::request_attachments::main_draft;
use super::super::{FennecWindow, Route, motion};
use super::quote::JUMP_TOP;
use super::seek::{FADE, HOLD, Phase};
use crate::board::{MainChannel, MainMessage, MainQuote, Project};
use gpui::{Entity, Modifiers, Pixels, ScrollDelta, ScrollWheelEvent, TestAppContext, VisualTestContext, point, px, size};

fn message(id: u64, agent: bool) -> MainMessage {
    MainMessage {
        id,
        agent,
        author: if agent { "owner agent" } else { "jordanlee" }.into(),
        at: "2026-12-01T03:00:00Z".into(),
        body: format!("Message {id}\n\nwith a second paragraph so the list is long"),
        ..Default::default()
    }
}

/// 60 messages, the last quoting message 3, at the bottom.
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
        let mut messages: Vec<MainMessage> = (1..=60).map(|id| message(id, id % 2 == 0)).collect();
        messages[59].quote = Some(MainQuote::of(&messages[2]));
        let channel = MainChannel { messages, handled: Some(60), next: 61, ..Default::default() };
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
    (app, cx)
}

fn redraw(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) {
    app.update(cx, |_, cx| cx.notify());
    cx.run_until_parked();
}

fn offset(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) -> Pixels {
    app.read_with(cx, |app, _| app.main.scroll.offset().y)
}

fn phase(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) -> Option<Phase> {
    app.read_with(cx, |app, _| app.main.seek.get().map(|s| s.phase))
}

fn click_quote(cx: &mut VisualTestContext) {
    let at = cx.debug_bounds("main-quote-60").expect("the reply draws its quote").center();
    cx.simulate_click(at, Modifiers::none());
    cx.run_until_parked();
}

#[gpui::test]
fn a_far_jump_glides_the_last_view_then_the_light_fades(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let bottom = offset(&app, cx);
    let view = app.read_with(cx, |app, _| app.main.scroll.bounds().size.height);
    click_quote(cx);
    redraw(&app, cx);
    assert!(matches!(phase(&app, cx), Some(Phase::Gliding(_))), "on its way: {:?}", phase(&app, cx));
    assert!(cx.debug_bounds("main-lit").is_some(), "lit while it goes");
    let gliding = offset(&app, cx);
    assert!(gliding > bottom + view, "far: it jumped most of the way at once ({bottom:?} → {gliding:?})");

    std::thread::sleep(motion::SEEK);
    redraw(&app, cx);
    redraw(&app, cx);
    assert!(matches!(phase(&app, cx), Some(Phase::Landed(_))), "landed: {:?}", phase(&app, cx));
    let list = app.read_with(cx, |app, _| app.main.scroll.bounds());
    let landed = cx.debug_bounds("main-message-3").expect("message 3 drawn");
    // The bubble's text sits inside its padding, below the row's top.
    let from_top = f32::from(landed.top() - list.top());
    assert!(from_top >= JUMP_TOP && from_top < JUMP_TOP + 40.0, "near the view's top: {from_top}");
    assert!(offset(&app, cx) > gliding, "the glide covered the rest");

    // The light fades out without moving anything.
    let at = offset(&app, cx);
    std::thread::sleep(HOLD + FADE);
    redraw(&app, cx);
    redraw(&app, cx);
    assert!(phase(&app, cx).is_none(), "over");
    assert!(cx.debug_bounds("main-lit").is_none(), "the light is gone");
    assert_eq!(offset(&app, cx), at);
    assert_eq!(cx.debug_bounds("main-message-3").expect("still drawn").top(), landed.top(), "nothing moved");
}

#[gpui::test]
fn scrolling_takes_over_from_a_jump(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    click_quote(cx);
    redraw(&app, cx);
    assert!(matches!(phase(&app, cx), Some(Phase::Gliding(_))));
    let at = app.read_with(cx, |app, _| app.main.scroll.bounds().center());
    cx.simulate_event(ScrollWheelEvent {
        position: at,
        delta: ScrollDelta::Pixels(point(px(0.0), px(-10.0))),
        ..Default::default()
    });
    cx.run_until_parked();
    assert!(matches!(phase(&app, cx), Some(Phase::Landed(_))), "stopped: {:?}", phase(&app, cx));
    let stopped = offset(&app, cx);
    std::thread::sleep(motion::SEEK);
    redraw(&app, cx);
    assert_eq!(offset(&app, cx), stopped, "the list stays where the person put it");
}

#[gpui::test]
fn a_message_in_view_is_lit_and_the_list_moves_little(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let bottom = offset(&app, cx);
    // Message 59 is on screen near the bottom: the list can't put it at the
    // top (it is clamped to its end), so it hardly moves.
    app.update(cx, |app, cx| app.seek_message(59, cx));
    cx.run_until_parked();
    redraw(&app, cx);
    std::thread::sleep(motion::SEEK);
    redraw(&app, cx);
    redraw(&app, cx);
    assert!(cx.debug_bounds("main-lit").is_some(), "lit");
    let moved = f32::from(offset(&app, cx) - bottom).abs();
    assert!(moved < 400.0, "no long trip for a message close by: {moved}");
}
