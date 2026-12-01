//! FEN-392: what redraws the cached message list while nobody touches the
//! window. A caret blink in the composer (its input notified twice a
//! second) must not build the list again.

use super::request_attachments::main_draft;
use super::{FennecWindow, Route};
use crate::board::{MainChannel, MainMessage, Project};
use gpui::{point, px, size, Entity, TestAppContext, VisualTestContext};
use std::sync::atomic::Ordering::Relaxed;

fn message(id: u64, agent: bool) -> MainMessage {
    MainMessage {
        id,
        agent,
        author: if agent { "owner agent" } else { "shiqimei" }.into(),
        at: "2026-12-01T03:00:00Z".into(),
        body: format!("Message {id}"),
        ..Default::default()
    }
}

/// A loaded channel of 40 messages (taller than the window), all handled,
/// scrolled to the bottom. No board scope, so nothing polls.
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
        app.main.loaded = true;
        // As a read brings it, so the list knows message 40 was seen.
        let channel = MainChannel {
            messages: (1..=40).map(|id| message(id, id % 2 == 0)).collect(),
            handled: Some(39),
            next: 41,
            ..Default::default()
        };
        app.show_main(channel, false, cx);
        app
    });
    cx.simulate_resize(size(px(1200.0), px(800.0)));
    cx.run_until_parked();
    // The resize leaves the list where it was; the person is at the end.
    app.update(cx, |app, cx| {
        app.main.scroll.scroll_to_bottom();
        cx.notify();
    });
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        let max = app.main.scroll.max_offset().y;
        assert!(max > px(200.0), "40 messages overflow the window");
        assert_eq!(app.main.scroll.offset().y, -max, "at the bottom, nothing left pending");
    });
    (app, cx)
}


fn list_builds() -> u64 {
    crate::bench::CHANNEL.load(Relaxed)
}

#[gpui::test]
fn a_caret_blink_leaves_the_list_alone(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let before = list_builds();
    for _ in 0..4 {
        cx.update(|_, cx| app.update(cx, |app, cx| app.main.input.update(cx, |_, cx| cx.notify())));
        cx.run_until_parked();
    }
    let input = list_builds() - before;
    let before = list_builds();
    for _ in 0..4 {
        cx.update(|_, cx| app.update(cx, |_, cx| cx.notify()));
        cx.run_until_parked();
    }
    let window = list_builds() - before;
    eprintln!("list builds: 4 input notifies -> {input}, 4 window notifies -> {window}");
    assert_eq!(input, 0, "the composer's input changing builds the list again");
}
