//! FEN-428: the composer's height eases to its content's, and the list
//! above stays at the bottom while it does (or where it was, scrolled up).

use super::super::request_attachments::main_draft;
use super::super::{FennecWindow, Route};
use super::grow;
use crate::board::{MainChannel, MainMessage, Project};
use gpui::{point, px, size, Bounds, Entity, Pixels, TestAppContext, VisualTestContext};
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

/// A loaded channel of 40 messages at the bottom, the composer at rest.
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
    settle(&app, cx);
    (app, cx)
}

fn redraw(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) {
    app.update(cx, |_, cx| cx.notify());
    cx.run_until_parked();
}

/// Lets any ease finish and draws its last frame.
fn settle(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) {
    redraw(app, cx);
    std::thread::sleep(grow::DURATION + Duration::from_millis(50));
    redraw(app, cx);
    redraw(app, cx);
}

fn type_text(app: &Entity<FennecWindow>, cx: &mut VisualTestContext, text: &str) {
    let text = text.to_owned();
    cx.update(|window, cx| {
        app.update(cx, |app, cx| app.main.input.update(cx, |input, cx| input.set_value(text, window, cx)));
    });
    cx.run_until_parked();
}

fn bounds(cx: &mut VisualTestContext, selector: &'static str) -> Bounds<Pixels> {
    cx.debug_bounds(selector).unwrap_or_else(|| panic!("{selector} drawn"))
}

fn scroll(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) -> (Pixels, Pixels) {
    app.read_with(cx, |app, _| (app.main.scroll.offset().y, app.main.scroll.max_offset().y))
}

#[gpui::test]
fn new_lines_ease_the_composer_taller_and_the_list_stays_at_the_bottom(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let rest = bounds(cx, "main-composer-box").size.height;
    assert_eq!(rest, bounds(cx, "main-composer-content").size.height, "at rest the box is its content's height");

    type_text(&app, cx, "one\ntwo\nthree\nfour");
    redraw(&app, cx);
    let content = bounds(cx, "main-composer-content").size.height;
    assert!(content > rest + px(40.0), "three more lines: {rest:?} → {content:?}");
    let early = bounds(cx, "main-composer-box").size.height;
    assert!(early < content, "not there at once: {early:?} of {content:?}");
    let (y, max) = scroll(&app, cx);
    assert_eq!(y, -max, "the list stays at the bottom while it grows");
    app.read_with(cx, |app, _| assert!(app.main.grow.get().height(std::time::Instant::now()).1, "easing"));

    settle(&app, cx);
    assert_eq!(bounds(cx, "main-composer-box").size.height, content, "landed");
    let (y, max) = scroll(&app, cx);
    assert_eq!(y, -max, "and still at the bottom");
    app.read_with(cx, |app, _| assert!(!app.main.grow.get().height(std::time::Instant::now()).1, "no frames at rest"));

    // Sending empties it: back to one line, the same way.
    type_text(&app, cx, "");
    settle(&app, cx);
    assert_eq!(bounds(cx, "main-composer-box").size.height, rest);
    let (y, max) = scroll(&app, cx);
    assert_eq!(y, -max);
}

#[gpui::test]
fn scrolled_up_the_list_holds_still_while_the_composer_grows(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    app.update(cx, |app, cx| {
        app.main.scroll.set_offset(point(px(0.0), px(-200.0)));
        cx.notify();
    });
    cx.run_until_parked();
    redraw(&app, cx);
    type_text(&app, cx, "one\ntwo\nthree");
    settle(&app, cx);
    assert_eq!(scroll(&app, cx).0, px(-200.0), "what was read stays where it was");
}
