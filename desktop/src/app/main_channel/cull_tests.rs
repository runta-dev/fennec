//! FEN-452: a scroll frame builds only the messages in and near the view;
//! the others are spacers of their own height, so nothing moves or jumps.

use super::super::request_attachments::main_draft;
use super::super::{FennecWindow, Route};
use super::super::motion;
use crate::board::{MainChannel, MainMessage, MainQuote, Project};
use gpui::{point, px, size, Entity, Modifiers, Pixels, ScrollDelta, ScrollWheelEvent, TestAppContext, TouchPhase, VisualTestContext};

const N: u64 = 200;

/// Messages of different heights (1 to 9 lines), 20 minutes apart so some
/// get a time divider.
fn message(id: u64) -> MainMessage {
    let lines = 1 + (id * 7 % 9) as usize;
    let mins = id * 20;
    MainMessage {
        id,
        agent: id % 2 == 0,
        author: if id % 2 == 0 { "owner agent" } else { "shiqimei" }.into(),
        at: format!("2026-11-{:02}T{:02}:{:02}:00Z", 1 + mins / 1440, mins / 60 % 24, mins % 60),
        body: (0..lines).map(|l| format!("Message {id}, line {l}")).collect::<Vec<_>>().join("\n\n"),
        ..Default::default()
    }
}

/// A loaded channel of `N` messages, at the bottom, built once in full.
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
        let mut messages: Vec<MainMessage> = (1..=N).map(message).collect();
        // The last one quotes the third: a click on its quote glides there.
        messages[N as usize - 1].quote = Some(MainQuote::of(&messages[2]));
        let channel = MainChannel { messages, handled: Some(N), next: N + 1, ..Default::default() };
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
    notify(&app, cx);
    (app, cx)
}

/// A notify of the window (what a board read or a click does).
fn notify(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) {
    app.update(cx, |_, cx| cx.notify());
    cx.run_until_parked();
}

/// One wheel event over the list, `dy` px (positive: towards the top).
fn wheel(cx: &mut VisualTestContext, dy: f32) {
    let list = cx.debug_bounds("main-list").expect("list drawn");
    cx.simulate_event(ScrollWheelEvent {
        position: list.center(),
        delta: ScrollDelta::Pixels(point(px(0.0), px(dy))),
        modifiers: Modifiers::default(),
        touch_phase: TouchPhase::Moved,
    });
    cx.run_until_parked();
}

/// A message's bubble's debug selector (gpui wants a static one).
fn selector(id: u64) -> &'static str {
    Box::leak(format!("main-message-{id}").into_boxed_str())
}

fn offsets(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) -> (Pixels, Pixels) {
    app.read_with(cx, |app, _| (app.main.scroll.offset().y, app.main.scroll.max_offset().y))
}

fn built(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) -> (usize, usize) {
    app.read_with(cx, |app, _| app.main.cull.borrow().built_counts())
}

fn spacers_in_view(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) -> usize {
    app.read_with(cx, |app, _| app.main.cull.borrow().spacers_in_view(&app.main.scroll))
}

#[gpui::test]
fn a_scroll_frame_builds_only_what_is_near_the_view(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let (full, items) = built(&app, cx);
    assert_eq!(full, items, "a notify of the window builds every message");
    assert!(items as u64 >= N, "{items} items for {N} messages");
    let (_, max) = offsets(&app, cx);
    wheel(cx, 120.0);
    let (full, items) = built(&app, cx);
    eprintln!("a scroll frame built {full} of {items} items");
    assert!(full > 0 && full < items / 3, "a scroll frame built {full} of {items} items");
    assert_eq!(spacers_in_view(&app, cx), 0, "everything in view is built");
    assert_eq!(offsets(&app, cx).1, max, "the list is exactly as tall as with every message built");
}

/// Scrolling all the way up a wheel event at a time: every frame shows
/// only built messages, each event moves the list by exactly its delta
/// (a spacer of the wrong height would make what shows jump), and the
/// list's height never changes.
#[gpui::test]
fn scrolling_through_the_channel_shows_built_messages_and_never_jumps(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let (start, max) = offsets(&app, cx);
    assert!(max > px(4000.0), "a long channel: {max:?}");
    assert_eq!(start, -max);
    let step = 90.0;
    let mut y = start;
    let mut frames = 0;
    while y < px(-step) {
        wheel(cx, step);
        let (now, m) = offsets(&app, cx);
        assert_eq!(m, max, "the list's height stays the same (frame {frames})");
        assert!((f32::from(now - y) - step).abs() < 0.01, "moved by the wheel's delta: {y:?} -> {now:?}");
        assert_eq!(spacers_in_view(&app, cx), 0, "a spacer in view at {now:?}");
        let (full, items) = built(&app, cx);
        assert!(full < items / 3, "frame {frames} built {full} of {items}");
        y = now;
        frames += 1;
    }
    // And back down, faster.
    while y > -max + px(400.0) {
        wheel(cx, -400.0);
        let (now, _) = offsets(&app, cx);
        assert!((f32::from(y - now) - 400.0).abs() < 0.01, "moved by the wheel's delta: {y:?} -> {now:?}");
        assert_eq!(spacers_in_view(&app, cx), 0, "a spacer in view at {now:?}");
        y = now;
    }
}

/// FEN-667: a message's Markdown is parsed once, not on every full build.
/// A view keyed by its element id lost its parse whenever the message was
/// a spacer, so each notify of the window (opening the channel, a send,
/// opening a thread) parsed every loaded message again: 176 parses in one
/// send frame of the real channel, whose owner replies have a view per
/// review item. Its parse is kept until its text changes.
#[gpui::test]
fn a_message_keeps_its_parse_while_it_is_a_spacer(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let id = 10;
    let kept = |cx: &mut VisualTestContext| app.read_with(cx, |app, _| app.main.derived.borrow().kept_texts(id));
    let parsed = kept(cx).expect("a full build parses it");
    assert!(parsed.iter().all(Option::is_some), "its text has one parse: {parsed:?}");
    // Far from the view: a spacer on a scroll frame, built again in full
    // by the next notify of the window.
    wheel(cx, 120.0);
    let (full, items) = built(&app, cx);
    assert!(full < items, "the scroll frame made spacers");
    notify(&app, cx);
    let (full, items) = built(&app, cx);
    assert_eq!(full, items, "the notify built every message");
    assert_eq!(kept(cx), Some(parsed.clone()), "the full build parsed it again");
    // A new text is parsed anew.
    app.update(cx, |app, cx| {
        let m = app.main.channel.messages.iter_mut().find(|m| m.id == id).expect("message");
        m.body = "Edited".into();
        cx.notify();
    });
    cx.run_until_parked();
    let edited = kept(cx).expect("parsed again");
    assert_ne!(edited, parsed, "an edited message kept its old parse");
}

/// FEN-667: a send at the bottom builds the bubble and what is near the
/// view, not every message (its notify of the window changes none of
/// them, `cull::keep_shapes`), and the next frame stays culled. Any other
/// notify of the window still builds everything.
#[gpui::test]
fn a_send_at_the_bottom_builds_only_the_view_and_the_bubble(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let (_, max) = offsets(&app, cx);
    app.update(cx, |app, cx| {
        // What `send_main` does at the bottom, without a board to post to.
        let p = super::PendingMain { token: 3, body: "Sent".into(), images: Vec::new(), floor: N + 1, sent: None, failed: None, confirmed: None, quote: None };
        app.main.pending.push(p);
        app.main.follow.set(None);
        app.main.scroll.scroll_to_bottom();
        super::cull::keep_shapes();
        cx.notify();
    });
    cx.run_until_parked();
    let (full, items) = built(&app, cx);
    assert!(full > 0 && full < items / 3, "the send's frame built {full} of {items} items");
    assert!(cx.debug_bounds("main-message-pending-3").is_some(), "the bubble is drawn");
    assert_eq!(spacers_in_view(&app, cx), 0, "everything in view is built");
    let (y, m) = offsets(&app, cx);
    assert!(m > max && y == -m, "at the new bottom: {y:?} of {m:?} (was {max:?})");
    frame(cx);
    let (full, items) = built(&app, cx);
    assert!(full < items / 3, "the frame after built {full} of {items} items");
    notify(&app, cx);
    let (full, items) = built(&app, cx);
    assert_eq!(full, items, "a plain notify of the window builds every message");
}

/// FEN-676: while a thread modal covers the channel, window notifies (detail
/// load, reveal/swap animations) do not rebuild the channel pane underneath.
/// Once the modal closes, the channel catches up with any deferred changes.
#[gpui::test]
fn opening_a_thread_modal_does_not_rebuild_the_channel_underneath(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    cx.update(|window, cx| {
        app.update(cx, |app, cx| {
            app.open_thread("alpha".into(), 1, window, cx);
            cx.notify();
        });
    });
    cx.run_until_parked();
    // Focusing the modal triggers one window refresh, which must stay culled
    // rather than doing a full rebuild of every loaded message.
    let (full, items) = built(&app, cx);
    assert!(full < items / 3, "opening thread modal triggered a full channel rebuild: {full} of {items}");
    // Subsequent window notifies while the modal is open (detail load, reveal,
    // backdrop blur, animations) must not rebuild the channel pane at all.
    let after_open = crate::bench::channel_builds_here();
    for _ in 0..5 {
        notify(&app, cx);
    }
    assert_eq!(
        crate::bench::channel_builds_here() - after_open,
        0,
        "channel pane must not rebuild while covered by the thread modal"
    );
    // Closing the modal lets the channel catch up on the deferred notify.
    let before_close = crate::bench::channel_builds_here();
    cx.update(|window, cx| {
        app.update(cx, |app, cx| {
            app.close_session_modal(window, cx);
        });
    });
    cx.run_until_parked();
    assert!(
        crate::bench::channel_builds_here() > before_close,
        "channel pane should rebuild after the thread modal closes"
    );
}

/// FEN-676: returning to a channel from Settings reuses previously measured
/// heights and builds only the messages near the viewport, not every loaded
/// message.
#[gpui::test]
fn returning_from_settings_builds_only_the_view(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let (_, max) = offsets(&app, cx);
    cx.update(|window, cx| {
        app.update(cx, |app, cx| {
            app.go(Route::Settings("alpha".into(), crate::project_settings::Tab::General), window, cx);
        });
    });
    cx.run_until_parked();
    cx.update(|window, cx| {
        app.update(cx, |app, cx| {
            app.go(Route::Project("alpha".into()), window, cx);
        });
    });
    cx.run_until_parked();
    let (full, items) = built(&app, cx);
    assert!(full > 0 && full < items / 3, "reopening from Settings built {full} of {items} items");
    assert_eq!(spacers_in_view(&app, cx), 0, "everything in view is built");
    let (y, m) = offsets(&app, cx);
    assert_eq!(m, max, "list height matches the full build");
    assert_eq!(y, -m, "reopened channel sits at the bottom");
}

/// FEN-676: switching away to another project and returning to a kept channel
/// reuses its measured heights and builds only the messages near the viewport.
#[gpui::test]
fn switching_back_to_a_kept_project_builds_only_the_view(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let (_, max) = offsets(&app, cx);
    app.update(cx, |app, _| {
        app.projects.push(Project { id: "beta".into(), name: "beta".into(), key: "BE".into(), ..Default::default() });
    });
    cx.update(|window, cx| {
        app.update(cx, |app, cx| {
            app.go(Route::Project("beta".into()), window, cx);
            let messages: Vec<MainMessage> = (1..=10).map(message).collect();
            app.show_main(MainChannel { messages, handled: Some(10), next: 11, ..Default::default() }, false, cx);
        });
    });
    cx.run_until_parked();
    cx.update(|window, cx| {
        app.update(cx, |app, cx| {
            app.go(Route::Project("alpha".into()), window, cx);
        });
    });
    cx.run_until_parked();
    let (full, items) = built(&app, cx);
    assert!(full > 0 && full < items / 3, "switching back built {full} of {items} items");
    assert_eq!(spacers_in_view(&app, cx), 0, "everything in view is built");
    let (y, m) = offsets(&app, cx);
    assert_eq!(m, max, "list height matches the full build");
    assert_eq!(y, -m, "returned channel sits at the bottom");
}

/// A message in view keeps its place on screen across a notify of the
/// window (everything built again) and a scroll back and forth.
#[gpui::test]
fn a_message_in_view_stays_put(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    for _ in 0..30 {
        wheel(cx, 100.0);
    }
    // Some message near the middle of the view.
    let list = cx.debug_bounds("main-list").expect("list drawn");
    let id = (1..=N)
        .find(|&id| cx.debug_bounds(selector(id)).is_some_and(|b| b.top() > list.top() + px(100.0)))
        .expect("a message in view");
    let at = |cx: &mut VisualTestContext| cx.debug_bounds(selector(id)).expect("still drawn").top();
    let before = at(cx);
    notify(&app, cx);
    assert_eq!(at(cx), before, "a full build moved it");
    wheel(cx, 50.0);
    assert_eq!(at(cx), before + px(50.0));
    wheel(cx, -50.0);
    assert_eq!(at(cx), before);
    let (full, items) = built(&app, cx);
    assert!(full < items, "scroll frames are culled");
}


/// FEN-606: an earlier page coming in near the top (FEN-358) builds that
/// page and what is near the view, not every message loaded; what is in
/// view stays put, and the next scroll frame is culled again. Before, that
/// frame built every message (56-70 ms with 424 of them), more each page.
#[gpui::test]
fn an_earlier_page_builds_only_itself_and_the_view(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    // Loaded so far: messages 31 to 200, the board has more.
    app.update(cx, |app, cx| {
        app.main.channel.messages.drain(..30);
        app.main.channel.older = true;
        cx.notify();
    });
    cx.run_until_parked();
    // Up to the top, where the earlier page is read.
    while offsets(&app, cx).0 < px(-300.0) {
        wheel(cx, 1500.0);
    }
    let list = cx.debug_bounds("main-list").expect("list drawn");
    let id = (31..=N)
        .find(|&id| cx.debug_bounds(selector(id)).is_some_and(|b| b.top() > list.top() + px(100.0)))
        .expect("a message in view");
    let before = cx.debug_bounds(selector(id)).expect("drawn").top();
    let (_, items_before) = built(&app, cx);
    // What `load_older_main` does with the page it read.
    app.update(cx, |app, cx| {
        let messages = (1..=30).map(message).collect();
        app.main.put_older(MainChannel { messages, older: true, ..Default::default() });
        app.notify_channel_pane(cx);
    });
    cx.run_until_parked();
    let (full, items) = built(&app, cx);
    eprintln!("an earlier page: built {full} of {items} items (was {items_before})");
    assert!(items > items_before + 30, "the page is in the list: {items_before} -> {items}");
    assert!(full < items / 2, "the page's frame built {full} of {items}");
    assert_eq!(spacers_in_view(&app, cx), 0, "everything in view is built");
    assert_eq!(cx.debug_bounds(selector(id)).expect("still drawn").top(), before, "no jump");
    assert!(cx.debug_bounds(selector(30)).is_some(), "the page's last message is built");
    // The new page's heights are known now: the next scroll frame is
    // culled, and moves the list by exactly the wheel's delta.
    let (y, max) = offsets(&app, cx);
    wheel(cx, -100.0);
    let (now, m) = offsets(&app, cx);
    assert_eq!(m, max);
    assert!((f32::from(y - now) - 100.0).abs() < 0.01, "moved by the wheel's delta: {y:?} -> {now:?}");
    let (full, items) = built(&app, cx);
    assert!(full < items / 3, "the next scroll frame built {full} of {items}");
    assert_eq!(spacers_in_view(&app, cx), 0);
}

/// A frame the window didn't ask for (a glide's, a hover's): everything
/// is drawn again, but only what is near the view is built.
fn frame(cx: &mut VisualTestContext) {
    cx.update(|window, _| window.refresh());
    cx.run_until_parked();
}

/// FEN-432's glide to a quoted message 200 messages up: its frames build
/// only what is on the way, and it lands on that message, built and lit.
#[gpui::test]
fn a_glide_to_a_far_message_lands_on_it_built(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let quote = cx.debug_bounds("main-quote-200").expect("the reply draws its quote").center();
    cx.simulate_click(quote, Modifiers::none());
    cx.run_until_parked();
    let end = std::time::Instant::now() + motion::SEEK + std::time::Duration::from_millis(100);
    let mut frames = 0;
    while std::time::Instant::now() < end {
        std::thread::sleep(std::time::Duration::from_millis(16));
        frame(cx);
        assert_eq!(spacers_in_view(&app, cx), 0, "a spacer in view on glide frame {frames}");
        frames += 1;
    }
    frame(cx);
    let (full, items) = built(&app, cx);
    eprintln!("glide: {frames} frames; the last built {full} of {items}");
    assert!(full < items / 2, "the glide's frames are culled: {full} of {items}");
    let list = app.read_with(cx, |app, _| app.main.scroll.bounds());
    let landed = cx.debug_bounds("main-message-3").expect("message 3 drawn");
    assert!(landed.top() >= list.top() && landed.top() < list.bottom(), "landed in view: {landed:?} in {list:?}");
}

/// FEN-452's numbers: main-thread time per wheel frame over a real channel
/// (`FEN452_CHANNEL=<a /main read's JSON>`), every message built vs culled.
/// Display-free, so a covered window or a busy screen doesn't skew it.
/// `cargo test -p fennec-desktop --bin fennec-desktop cull_bench -- --ignored --nocapture`
#[gpui::test]
#[ignore]
fn cull_bench(cx: &mut TestAppContext) {
    let Ok(path) = std::env::var("FEN452_CHANNEL") else { return };
    let channel: MainChannel = serde_json::from_str(&std::fs::read_to_string(path).unwrap()).unwrap();
    let count = channel.messages.len();
    cx.update(gpui_base::init);
    let (app, cx) = cx.add_window_view(|window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.board_scope = None;
        app.projects = vec![Project { id: "fennec".into(), name: "Fennec".into(), key: "FEN".into(), ..Default::default() }];
        app.route = Some(Route::Project("fennec".into()));
        app.main.switch_channel(main_draft("fennec"), window, cx);
        app.main.project = Some("fennec".into());
        app.main.polling = Some("fennec".into());
        app.main.loaded = true;
        app.show_main(channel, false, cx);
        app
    });
    cx.simulate_resize(size(px(1400.0), px(900.0)));
    cx.run_until_parked();
    app.update(cx, |app, cx| {
        app.main.scroll.scroll_to_bottom();
        cx.notify();
    });
    cx.run_until_parked();
    for no_cull in [true, false, true, false] {
        crate::bench::NO_CULL.store(no_cull, std::sync::atomic::Ordering::Relaxed);
        notify(&app, cx);
        let mut times = Vec::new();
        // 120 frames of a brisk swipe up, 120 back down.
        for i in 0..240 {
            let t = std::time::Instant::now();
            wheel(cx, if i < 120 { 24.0 } else { -24.0 });
            times.push(t.elapsed().as_secs_f64() * 1000.0);
        }
        times.sort_by(|a, b| a.partial_cmp(b).unwrap());
        let mean = times.iter().sum::<f64>() / times.len() as f64;
        let over = times.iter().filter(|t| **t > 8.33).count();
        let (full, items) = built(&app, cx);
        eprintln!(
            "FEN452 {} messages, {}: frame mean {mean:.2} ms, p50 {:.2}, p95 {:.2}, max {:.2}, over 8.3 ms {over}/240; last frame built {full}/{items} items",
            count,
            if no_cull { "every message built" } else { "culled" },
            times[120],
            times[228],
            times[239],
        );
    }
    crate::bench::NO_CULL.store(false, std::sync::atomic::Ordering::Relaxed);
}
