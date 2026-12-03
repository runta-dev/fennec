//! FEN-392: what redraws the cached message list while nobody touches the
//! window. A caret blink in the composer (its input notified twice a
//! second) must not build the list again.
//!
//! FEN-459: nor must a frame asked for inside another pane (a status text
//! swapping on a Sessions card asks the Queue pane for ~40 frames). The
//! app's window is `Root` caching `FennecWindow`, so these tests draw it
//! the same way: inside a cached view that renders again, gpui used to
//! rebuild every cached view nested in it.

use super::request_attachments::main_draft;
use super::motion_layer::PaneId;
use super::root::Root;
use super::{FennecWindow, Route};
use crate::board::{MainChannel, MainMessage, Project, Request};
use gpui::{px, size, AppContext as _, Entity, TestAppContext, VisualTestContext, WindowVisibility};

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
    let (root, cx) = cx.add_window_view(|window, cx| {
        // As `main.rs` opens it: the root view caches the window's view.
        let app = cx.new(|cx| loaded(window, cx));
        Root::new(app)
    });
    let app = root.read_with(cx, |root, _| root.app().clone());
    settle(&app, cx);
    (app, cx)
}

fn loaded(window: &mut gpui::Window, cx: &mut gpui::Context<FennecWindow>) -> FennecWindow {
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
}

fn settle(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) {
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
}


fn list_builds() -> u64 {
    crate::bench::channel_builds_here()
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

/// What `window.request_animation_frame()` inside a pane does on the next
/// frame: notify that pane (gpui's `current_view`).
fn frame_in(app: &Entity<FennecWindow>, pane: PaneId, cx: &mut VisualTestContext) {
    cx.update(|_, cx| {
        let view = app.update(cx, |app, cx| app.pane_view(pane, cx));
        view.update(cx, |_, cx| cx.notify());
    });
    cx.run_until_parked();
}

#[gpui::test]
fn a_status_swap_in_the_queue_pane_leaves_the_list_alone(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let before = list_builds();
    // A 300 ms swap at 120 Hz: ~40 frames.
    for _ in 0..40 {
        frame_in(&app, PaneId::Queue, cx);
    }
    let queue = list_builds() - before;
    let before = list_builds();
    for _ in 0..4 {
        frame_in(&app, PaneId::Rail, cx);
    }
    let rail = list_builds() - before;
    eprintln!("list builds: 40 queue frames -> {queue}, 4 rail frames -> {rail}");
    assert_eq!(queue, 0, "a frame inside the Queue pane builds the message list again");
    assert_eq!(rail, 0, "a frame inside the rail builds the message list again");
    // The list itself still draws again when it is notified.
    let before = list_builds();
    frame_in(&app, PaneId::Channel, cx);
    assert_eq!(list_builds() - before, 1, "the list's own frame draws it");
}

/// FEN-658: while Usages or Roadmap is shown, their relative times are
/// drawn again once a minute. That tick redraws the side panel only: when
/// it notified the window, the idle window built the channel's list and
/// every message's text again (~300 text views on a real account).
#[gpui::test]
fn the_side_panels_minute_tick_leaves_the_list_alone(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    app.update(cx, |app, _| {
        app.requests.insert("alpha".into(), vec![Request { number: 1, status: "working".into(), ..Default::default() }]);
    });
    for tab in [super::local_state::SideTab::Usage, super::local_state::SideTab::Agenda, super::local_state::SideTab::Sessions] {
        app.update(cx, |app, _| {
            app.side_tab = tab;
            app.side_hidden = false;
        });
        cx.run_until_parked();
        let before = list_builds();
        for _ in 0..4 {
            let go_on = cx.update(|_, cx| app.update(cx, |app, cx| app.side_tick_once(cx)));
            assert!(go_on, "the tick keeps going while {tab:?} is shown");
            cx.run_until_parked();
        }
        assert_eq!(list_builds() - before, 0, "the {tab:?} minute tick builds the message list again");
    }
    app.update(cx, |app, cx| {
        app.side_hidden = true;
        assert!(!app.side_tick_once(cx));
        app.side_hidden = false;
        app.requests.clear();
        assert!(!app.side_tick_once(cx));
    });
}

/// FEN-464: on macOS a focused composer's caret is a native layer: its
/// blink notifies nothing, so the window draws no frames for it. Typing
/// restarts the blink with one notify, and nothing after it.
#[cfg(target_os = "macos")]
#[gpui::test]
fn a_native_caret_blinks_without_frames(cx: &mut TestAppContext) {
    use gpui_base::input::native_caret;
    use gpui::Focusable as _;
    use std::{cell::Cell, rc::Rc, time::Duration};
    let (app, cx) = window(cx);
    let input = app.read_with(cx, |app, _| app.main.input.clone());
    cx.update(|window, cx| {
        window.activate_window();
        let focus = input.read(cx).focus_handle(cx);
        focus.focus(window, cx);
    });
    cx.run_until_parked();
    assert!(native_caret::enabled(), "nothing is over the panes, so the host draws carets");
    let carets = native_caret::carets();
    assert_eq!(carets.len(), 1, "the focused composer handed its caret over");
    assert_eq!(carets[0].bounds.len(), 1);
    let solid = carets[0].solid_until;

    let notifies = Rc::new(Cell::new(0usize));
    let count = notifies.clone();
    let _observer = cx.update(|_, cx| cx.observe(&input, move |_, _| count.set(count.get() + 1)));
    cx.executor().advance_clock(Duration::from_secs(3));
    cx.run_until_parked();
    assert_eq!(notifies.get(), 0, "the caret blink notified the composer");

    cx.simulate_keystrokes("a");
    cx.executor().advance_clock(Duration::from_secs(3));
    cx.run_until_parked();
    let typed = notifies.get();
    assert!(typed >= 1);
    // (gpui's test clock doesn't move `Instant`: compare, don't order.)
    assert_ne!(native_caret::carets()[0].solid_until, solid, "typing restarts the blink");
    cx.executor().advance_clock(Duration::from_secs(3));
    cx.run_until_parked();
    assert_eq!(notifies.get(), typed, "after typing, the blink notified again");

    // Something over the panes: gpui blinks the caret again.
    cx.update(|_, cx| app.update(cx, |app, cx| {
        app.prefix = true;
        cx.notify();
    }));
    cx.run_until_parked();
    assert!(!native_caret::enabled());
    assert!(native_caret::carets().is_empty(), "the composer paints its own caret again");
    let before = notifies.get();
    cx.executor().advance_clock(Duration::from_secs(2));
    cx.run_until_parked();
    assert!(notifies.get() >= before + 3, "gpui's blink ticks every 500 ms");
}

/// FEN-634: an unfocused window that is still visible keeps running its
/// spinner; hiding/minimizing/occluding pauses it, and becoming visible again
/// resumes it immediately without needing focus.
#[gpui::test]
fn unfocused_visible_spinner_keeps_running_and_hidden_pauses(cx: &mut TestAppContext) {
    use std::{cell::Cell, rc::Rc, time::Duration};
    let (app, cx) = window(cx);
    cx.update(|window, cx| {
        assert!(!window.is_window_active(), "window starts unfocused");
        assert!(window.is_visible(), "window starts visible");
        app.update(cx, |app, cx| {
            app.requests.insert(
                "alpha".into(),
                vec![Request {
                    number: 1,
                    title: "Running".into(),
                    status: "working".into(),
                    ..Default::default()
                }],
            );
            cx.notify();
        });
    });
    cx.run_until_parked();

    let layer = cx.update(|_, cx| app.update(cx, |app, cx| app.motion_entity(cx)));
    let notifies = Rc::new(Cell::new(0usize));
    let count = notifies.clone();
    let _observer = cx.update(|_, cx| cx.observe(&layer, move |_, _| count.set(count.get() + 1)));

    // Unfocused but visible: spinner keeps ticking without rebuilding the message list.
    let list_before = list_builds();
    for _ in 0..8 {
        cx.executor().advance_clock(Duration::from_millis(40));
        cx.run_until_parked();
    }
    let while_unfocused = notifies.get();
    assert!(
        while_unfocused >= 4,
        "unfocused visible window must keep animating spinners (got {while_unfocused} notifies)"
    );
    assert_eq!(list_builds() - list_before, 0, "spinner ticks must not rebuild the message list");

    // Minimized / occluded / hidden Space: pauses completely.
    cx.simulate_visibility_change(WindowVisibility::Hidden);
    cx.run_until_parked();
    // Drain any single timer that was already in flight when Hidden arrived.
    cx.executor().advance_clock(Duration::from_millis(50));
    cx.run_until_parked();
    let hidden_count = notifies.get();
    for _ in 0..10 {
        cx.executor().advance_clock(Duration::from_millis(100));
        cx.run_until_parked();
    }
    assert_eq!(
        notifies.get(),
        hidden_count,
        "hidden/occluded window must stop scheduling spinner frames"
    );

    // Visible again while still unfocused: immediately resumes.
    cx.simulate_visibility_change(WindowVisibility::Visible);
    cx.run_until_parked();
    let resumed_immediately = notifies.get();
    assert!(
        resumed_immediately > hidden_count,
        "becoming visible again must wake the motion layer immediately"
    );
    for _ in 0..8 {
        cx.executor().advance_clock(Duration::from_millis(40));
        cx.run_until_parked();
    }
    assert!(
        notifies.get() >= resumed_immediately + 4,
        "resumed unfocused window must keep animating spinners"
    );

    // Navigating to a page where the spinner's panel is not shown pauses it.
    cx.update(|_, cx| {
        app.update(cx, |app, cx| {
            app.route = Some(Route::AppSettings);
            cx.notify();
        });
    });
    cx.run_until_parked();
    cx.executor().advance_clock(Duration::from_millis(50));
    cx.run_until_parked();
    let away_count = notifies.get();
    for _ in 0..10 {
        cx.executor().advance_clock(Duration::from_millis(100));
        cx.run_until_parked();
    }
    assert_eq!(
        notifies.get(),
        away_count,
        "switching away from the spinner's panel must stop scheduling spinner frames"
    );
}
