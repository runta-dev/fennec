//! FEN-344: a new message rises into place (Grok Bot's 12 px over 240 ms),
//! without moving the list, and the message on its way becoming the stored
//! one neither restarts the rise nor jumps.

use super::super::request_attachments::main_draft;
use super::super::{FennecWindow, Route};
use super::enter::RISE;
use super::PendingMain;
use crate::board::{MainChannel, MainMessage, Project};
use gpui::{px, size, Entity, Pixels, TestAppContext, VisualTestContext};
use std::time::{Duration, Instant};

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

/// A loaded channel of 40 messages, all handled, at the bottom. No board
/// scope, so nothing polls.
fn window(cx: &mut TestAppContext) -> (Entity<FennecWindow>, &mut VisualTestContext) {
    cx.update(gpui_base::init);
    let (app, cx) = cx.add_window_view(|window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.main.motion_time = Some(Instant::now());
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
    (app, cx)
}

fn redraw(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) {
    app.update(cx, |_, cx| cx.notify());
    cx.run_until_parked();
}

fn top(cx: &mut VisualTestContext, selector: &'static str) -> Pixels {
    cx.debug_bounds(selector).unwrap_or_else(|| panic!("{selector} drawn")).top()
}

fn scroll(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) -> (Pixels, Pixels) {
    app.read_with(cx, |app, _| (app.main.scroll.offset().y, app.main.scroll.max_offset().y))
}

fn settle(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) {
    advance(app, cx, super::super::motion::FOLLOW);
}

fn advance(app: &Entity<FennecWindow>, cx: &mut VisualTestContext, duration: Duration) {
    app.update(cx, |app, _| {
        app.main.motion_time = Some(app.main.motion_now() + duration);
    });
    redraw(app, cx);
}

/// The first read is history: nothing in it rises.
#[gpui::test]
fn the_first_read_shows_in_place(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let before = top(cx, "main-message-40");
    settle(&app, cx);
    assert_eq!(top(cx, "main-message-40"), before);
}

/// The owner agent's reply coming in at the bottom rises like the person's
/// message (Grok Bot animates every appended row the same way), and the
/// list glides down to it (FEN-382) rather than jumping.
#[gpui::test]
fn a_reply_rises_into_place_while_the_list_glides_down(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let before = scroll(&app, cx);
    let delta = MainChannel { messages: vec![message(41, true)], handled: Some(40), next: 42, ..Default::default() };
    cx.update(|_, cx| app.update(cx, |app, cx| app.show_main(delta, true, cx)));
    cx.run_until_parked();
    // The frame that first draws it still holds the old bottom; the next
    // knows the new one and the glide is under way, not done.
    redraw(&app, cx);
    let gliding = scroll(&app, cx);
    assert!(gliding.1 > before.1, "the list grew: {before:?} → {gliding:?}");
    assert!(gliding.0 > -gliding.1, "not at the new bottom at once: {gliding:?}");
    app.read_with(cx, |app, _| assert!(app.main.follow.get().is_some(), "gliding"));
    let rising = top(cx, "main-message-41") + (before.0 - gliding.0);
    advance(&app, cx, super::enter::DURATION / 2);
    redraw(&app, cx);
    let midway = scroll(&app, cx);
    assert!(midway.0 < gliding.0 && midway.0 > -midway.1, "partway down: {gliding:?} → {midway:?}");
    let middle = top(cx, "main-message-41") + (before.0 - midway.0);
    assert!(middle < rising, "the reply rises before the glide finishes");
    advance(&app, cx, super::super::motion::FOLLOW - super::enter::DURATION / 2);
    redraw(&app, cx);
    let landed = scroll(&app, cx);
    assert_eq!(landed.0, -landed.1, "it lands at the bottom");
    app.read_with(cx, |app, _| assert!(app.main.follow.get().is_none(), "and stops asking for frames"));
    // In list coordinates (scroll taken out), the row came up by its rise.
    let drop = f32::from(rising - (top(cx, "main-message-41") + (before.0 - landed.0)));
    assert!((drop - RISE).abs() < 0.01, "drawn exactly 12 px low at first: {drop}");
    let remaining = f32::from(middle - (top(cx, "main-message-41") + (before.0 - landed.0)));
    assert!(remaining > 0.0 && remaining < RISE / 2.0, "partway through the rise: {remaining}");
}

/// FEN-382: scrolled up reading history, a new message doesn't pull the
/// list down, and doesn't animate.
#[gpui::test]
fn scrolled_up_a_reply_leaves_the_list_alone(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    app.update(cx, |app, cx| {
        app.main.scroll.set_offset(gpui::point(px(0.0), px(-200.0)));
        cx.notify();
    });
    cx.run_until_parked();
    let before = scroll(&app, cx);
    assert!(before.0 > -before.1 + px(100.0), "scrolled up: {before:?}");
    let delta = MainChannel { messages: vec![message(41, true)], handled: Some(40), next: 42, ..Default::default() };
    cx.update(|_, cx| app.update(cx, |app, cx| app.show_main(delta, true, cx)));
    cx.run_until_parked();
    redraw(&app, cx);
    app.read_with(cx, |app, _| {
        assert!(app.main.follow.get().is_none());
        assert_eq!(app.main.entering.borrow().offset("41", app.main.motion_now()), 0.0);
    });
    assert_eq!(scroll(&app, cx).0, before.0, "the list stays where it was read");
}

/// The person's message rises from Send; the board's copy replacing it
/// (FEN-324: same row once confirmed) neither starts it over nor jumps.
#[gpui::test]
fn the_stored_copy_takes_over_without_a_jump(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let key = app.update(cx, |app, cx| {
        let p = PendingMain { client_message_id: String::new(), token: 7, body: "Message 41".into(), images: Vec::new(), floor: 41, sent: None, failed: None, confirmed: None, quote: None };
        let key = p.row_key();
        let now = app.main.motion_now();
        app.main.entering.get_mut().start(key.clone(), now);
        app.main.pending.push(p);
        app.main.scroll.scroll_to_bottom();
        cx.notify();
        key
    });
    assert_eq!(key, "pending-7");
    cx.run_until_parked();
    let rising = top(cx, "main-message-pending-7");
    settle(&app, cx);
    let landed = top(cx, "main-message-pending-7");
    assert!(f32::from(rising - landed) > RISE / 2.0, "it rose: {rising:?} → {landed:?}");
    // The long-poll brings the stored message: it is drawn where the
    // pending one was, with no new rise.
    let delta = MainChannel { messages: vec![message(41, false)], handled: Some(40), next: 42, ..Default::default() };
    cx.update(|_, cx| app.update(cx, |app, cx| app.show_main(delta, true, cx)));
    cx.run_until_parked();
    assert!(cx.debug_bounds("main-message-pending-7").is_none());
    assert_eq!(top(cx, "main-message-41"), landed);
    app.read_with(cx, |app, _| assert!(app.main.pending.is_empty()));
}

/// Mid-rise, the swap carries the rise on from where it is drawn.
#[gpui::test]
fn a_swap_mid_rise_carries_on(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    app.update(cx, |app, cx| {
        let p = PendingMain { client_message_id: String::new(), token: 8, body: "Message 41".into(), images: Vec::new(), floor: 41, sent: None, failed: None, confirmed: None, quote: None };
        let now = app.main.motion_now();
        app.main.entering.get_mut().start(p.row_key(), now);
        app.main.pending.push(p);
        app.main.scroll.scroll_to_bottom();
        cx.notify();
    });
    cx.run_until_parked();
    advance(&app, cx, super::enter::DURATION / 4);
    let rising = top(cx, "main-message-pending-8");
    let delta = MainChannel { messages: vec![message(41, false)], handled: Some(40), next: 42, ..Default::default() };
    cx.update(|_, cx| app.update(cx, |app, cx| app.show_main(delta, true, cx)));
    cx.run_until_parked();
    let swapped = top(cx, "main-message-41");
    // No restart: never drawn lower than before the swap.
    assert_eq!(swapped, rising, "the swap preserves the exact animation progress");
    settle(&app, cx);
    assert!(top(cx, "main-message-41") < swapped, "the rise went on after the swap");
}
