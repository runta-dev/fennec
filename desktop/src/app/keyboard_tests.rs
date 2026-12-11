//! FEN-677: the window without the mouse, through the shipped keymap (the
//! same dispatch a real key press takes): Tab through the window's stops,
//! open a thread and Mark done it, switch projects with ⌘1…9 and ⌥↑ / ⌥↓,
//! pick a search result with ↑ / ↓, scroll Settings, ⌘W.

use super::{FennecWindow, Route};
use crate::ui::tab_tier;
use crate::board::{MainChannel, MainEvent, MainMessage, Project, Request};
use gpui::{
    Entity, Focusable as _, KeyUpEvent, Keystroke, TestAppContext, VisualTestContext, px, size,
};

fn request(number: u64, status: &str) -> Request {
    Request { number, title: format!("Request {number}"), status: status.into(), ..Default::default() }
}

fn event(id: u64, number: u64, status: &str) -> MainMessage {
    MainMessage {
        id,
        system: true,
        at: "2026-12-01T03:00:00Z".into(),
        body: format!("FEN-{number} → {status}"),
        event: Some(MainEvent { number, status: status.into(), title: format!("Request {number}"), ..Default::default() }),
        ..Default::default()
    }
}

/// Two projects; Fennec shown, with request 1 running and 2 in review,
/// and one event line (request 2 to review) in its channel.
fn window(cx: &mut TestAppContext) -> (Entity<FennecWindow>, &mut VisualTestContext) {
    cx.update(|cx| {
        gpui_base::init(cx);
        crate::keys::install(crate::keys::parse(crate::keys::DEFAULTS).unwrap(), cx);
    });
    let (app, cx) = cx.add_window_view(|window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.side_tab = super::SideTab::Wakeups;
        app.projects = [("fennec", "Fennec"), ("website", "Website"), ("blog", "Blog")]
            .map(|(id, name)| Project { id: id.into(), name: name.into(), key: "FEN".into(), ..Default::default() })
            .to_vec();
        app.requests.insert("fennec".into(), vec![request(1, "working"), request(2, "review")]);
        app.requests.insert("website".into(), Vec::new());
        app.requests.insert("blog".into(), Vec::new());
        app.route = Some(Route::Project("fennec".into()));
        app.main.project = Some("fennec".into());
        app.main.polling = Some("fennec".into());
        app.main.loaded = true;
        app.main.channel = MainChannel { messages: vec![event(1, 2, "review")], ..Default::default() };
        // No board: a switch would otherwise read an empty one (FEN-629).
        app.board_scope = None;
        app
    });
    cx.simulate_resize(size(px(1200.0), px(800.0)));
    cx.run_until_parked();
    (app, cx)
}

/// A key pressed and let go: a focused button clicks on the release.
fn press(cx: &mut VisualTestContext, key: &str) {
    cx.simulate_keystrokes(key);
    cx.simulate_event(KeyUpEvent { keystroke: Keystroke::parse(key).unwrap() });
    cx.run_until_parked();
}

fn focus_box(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) {
    cx.update(|window, cx| app.read(cx).main.input.read(cx).focus_handle(cx).focus(window, cx));
    cx.run_until_parked();
}

fn box_focused(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) -> bool {
    cx.update(|window, cx| app.read(cx).main.input.read(cx).focus_handle(cx).is_focused(window))
}

/// The tier of what has focus (0 for a text field or nothing).
fn focused_tier(cx: &mut VisualTestContext) -> isize {
    cx.update(|window, cx| window.focused(cx).map_or(0, |f| f.tab_index))
}

fn settle_focus(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) {
    std::thread::sleep(super::motion::FOLLOW);
    for _ in 0..3 {
        cx.update(|window, cx| { window.simulate_next_frame(cx); });
        app.update(cx, |_, cx| cx.notify());
        cx.run_until_parked();
    }
}

#[gpui::test]
fn tab_reveals_channel_events_in_both_directions(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    app.update(cx, |app, cx| {
        app.main.channel.messages = (1..=40).map(|number| event(number, number, "working")).collect();
        cx.notify();
    });
    cx.run_until_parked();
    app.update(cx, |app, cx| { app.main.scroll.scroll_to_bottom(); cx.notify(); });
    cx.run_until_parked();
    let bottom = app.read_with(cx, |app, _| app.main.scroll.offset());
    focus_box(&app, cx);
    press(cx, "tab");
    settle_focus(&app, cx);
    let viewport = cx.debug_bounds("main-list").unwrap();
    let newest = cx.debug_bounds("main-event-40").unwrap();
    assert!(newest.top() >= viewport.top() && newest.bottom() <= viewport.bottom(), "{newest:?} in {viewport:?}");
    app.read_with(cx, |app, _| assert_eq!(app.main.scroll.offset(), bottom, "first Tab lands on newest without jumping"));
    press(cx, "enter");
    app.read_with(cx, |app, _| {
        assert_eq!(app.session_modal.as_ref().and_then(|m| m.thread.clone()), Some(("fennec".to_owned(), 40)));
    });
    cx.simulate_keystrokes("cmd-w");
    app.read_with(cx, |app, _| assert!(app.session_modal.is_none()));
    for _ in 1..40 { press(cx, "tab"); }
    settle_focus(&app, cx);
    let oldest = cx.debug_bounds("main-event-1").unwrap();
    assert!(oldest.top() >= viewport.top() && oldest.bottom() <= viewport.bottom(), "{oldest:?} in {viewport:?}");
    for _ in 1..40 { press(cx, "shift-tab"); }
    settle_focus(&app, cx);
    let newest = cx.debug_bounds("main-event-40").unwrap();
    assert!(newest.top() >= viewport.top() && newest.bottom() <= viewport.bottom(), "{newest:?} in {viewport:?}");
}

#[gpui::test]
fn tab_reveals_sessions_without_scrolling_the_channel(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    app.update(cx, |app, cx| {
        app.requests.insert("fennec".into(), (1..=40).map(|number| request(number, "working")).collect());
        cx.notify();
    });
    cx.run_until_parked();
    settle_focus(&app, cx);
    focus_box(&app, cx);
    let channel = app.read_with(cx, |app, _| app.main.scroll.offset());
    // Event line, the three tabs, then the 40 cards.
    for _ in 0..44 { press(cx, "tab"); }
    settle_focus(&app, cx);
    let viewport = cx.debug_bounds("side-scroll").unwrap();
    let last = cx.debug_bounds("session-card-40").unwrap();
    assert!(last.top() >= viewport.top() && last.bottom() <= viewport.bottom(), "{last:?} in {viewport:?}");
    app.read_with(cx, |app, _| {
        assert!(app.list_scroll.offset().y < px(0.0));
        assert_eq!(app.main.scroll.offset(), channel);
    });
    for _ in 1..40 { press(cx, "shift-tab"); }
    settle_focus(&app, cx);
    let first = cx.debug_bounds("session-card-1").unwrap();
    assert!(first.top() >= viewport.top() && first.bottom() <= viewport.bottom(), "{first:?} in {viewport:?}");
}

/// From the message box, Tab goes through the channel's buttons, the
/// project pane (its three tabs, then the Activities cards), the sidebar's
/// projects and its Sessions +, its top row, Settings, and back to the box. The box keeps
/// its text (Tab doesn't indent it).
#[gpui::test]
fn tab_walks_the_window_from_the_message_box_and_back(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    focus_box(&app, cx);
    cx.simulate_input("hi");
    let mut tiers = Vec::new();
    for _ in 0..64 {
        cx.simulate_keystrokes("tab");
        if box_focused(&app, cx) {
            break;
        }
        tiers.push(focused_tier(cx));
    }
    assert!(box_focused(&app, cx), "Tab comes back around to the message box: {tiers:?}");
    cx.update(|_, cx| assert_eq!(app.read(cx).main.input.read(cx).value(), "hi"));
    assert!(tiers.windows(2).all(|w| w[0] <= w[1]), "in tier order: {tiers:?}");
    let count = |tier| tiers.iter().filter(|t| **t == tier).count();
    assert!(count(tab_tier::CHANNEL) >= 1, "the channel's event line: {tiers:?}");
    // Three tabs (Activities, Monitors, Usage; FEN-1123 removed Threads), two
    // cards, request 2's Mark done.
    assert_eq!(count(tab_tier::PANE), 6, "{tiers:?}");
    // The Projects label's + (New project), one stop per project, then the
    // Sessions group's + (FEN-749).
    assert_eq!(count(tab_tier::RAIL), 5, "the two +, and the projects: {tiers:?}");
    assert_eq!(count(tab_tier::RAIL_TOP), 1, "search: {tiers:?}");
    // The footer's Archived icon (165c2b3d), then Settings.
    assert_eq!(count(tab_tier::RAIL_FOOT), 2, "Archived and Settings: {tiers:?}");
    // ⇧Tab goes back: from the box to Settings.
    cx.simulate_keystrokes("shift-tab");
    assert_eq!(focused_tier(cx), tab_tier::RAIL_FOOT);
    press(cx, "enter");
    app.read_with(cx, |app, _| assert!(app.route == Some(Route::AppSettings), "Enter presses Settings"));
}

/// A project row focused from the keyboard opens with Enter, and Esc on a
/// focused button gives the cursor back to the message box.
#[gpui::test]
fn enter_on_a_project_row_opens_it_and_escape_returns_to_the_box(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let row = app.read_with(cx, |app, _| app.rail_stops.borrow().get("website").cloned().expect("website's stop"));
    cx.update(|window, cx| row.focus(window, cx));
    cx.run_until_parked();
    press(cx, "enter");
    app.read_with(cx, |app, _| assert!(app.route == Some(Route::Project("website".into()))));
    let row = app.read_with(cx, |app, _| app.rail_stops.borrow().get("blog").cloned().unwrap());
    cx.update(|window, cx| row.focus(window, cx));
    cx.run_until_parked();
    cx.simulate_keystrokes("escape");
    assert!(box_focused(&app, cx));
}

/// From the channel: Tab to the event line, Enter opens its thread, and
/// Tab stays inside the open thread. ⌘W closes it and returns focus to the
/// event line; Esc returns to the message box.
#[gpui::test]
fn a_thread_opens_from_the_channel_and_keeps_tab_inside(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    focus_box(&app, cx);
    cx.simulate_keystrokes("tab");
    assert_eq!(focused_tier(cx), tab_tier::CHANNEL);
    let opener = cx.update(|window, cx| window.focused(cx)).expect("event line focused");
    press(cx, "enter");
    app.read_with(cx, |app, _| {
        assert_eq!(app.session_modal.as_ref().and_then(|m| m.thread.clone()), Some(("fennec".to_owned(), 2)));
    });
    assert!(cx.debug_bounds("session-modal-done").is_some(), "request 2 is in review");
    for _ in 0..10 {
        cx.simulate_keystrokes("tab");
        let inside = cx.update(|window, cx| app.read(cx).overlay_focus.contains_focused(window, cx));
        assert!(inside, "Tab stays in the open thread");
        assert_eq!(focused_tier(cx), tab_tier::OVERLAY);
    }
    cx.simulate_keystrokes("cmd-w");
    app.read_with(cx, |app, _| assert!(app.session_modal.is_none(), "⌘W closes the thread"));
    assert!(cx.update(|window, _| opener.is_focused(window)), "focus returns to the event line");
    cx.simulate_keystrokes("escape");
    assert!(box_focused(&app, cx), "Esc returns to the message box");
    // Nothing open: ⌘W leaves the project as it is.
    cx.simulate_keystrokes("cmd-w");
    app.read_with(cx, |app, _| assert!(app.route == Some(Route::Project("fennec".into()))));
}

/// FEN-1080: closing New project returns focus to the sidebar `+` when
/// opened from it via keyboard; otherwise falls back to the message box on
/// a project or the window root outside a project (FEN-1066).
#[gpui::test]
fn closing_new_project_returns_focus_to_opener_or_fallback(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    focus_box(&app, cx);
    // 1 channel event + 6 pane stops -> next Tab lands on the rail `+` button.
    for _ in 0..8 {
        cx.simulate_keystrokes("tab");
    }
    assert_eq!(focused_tier(cx), tab_tier::RAIL);
    let plus = cx.update(|window, cx| window.focused(cx)).expect("new project button focused");
    press(cx, "enter");
    app.read_with(cx, |app, _| assert!(app.new_project.is_some()));
    cx.simulate_keystrokes("escape");
    app.read_with(cx, |app, _| assert!(app.new_project.is_none()));
    assert!(cx.update(|window, _| plus.is_focused(window)), "focus returns to sidebar +");

    // Opened without a button (e.g. shortcut/mouse): returns to message box.
    cx.update(|window, cx| app.update(cx, |app, cx| app.open_new_project(window, cx)));
    cx.run_until_parked();
    cx.simulate_keystrokes("escape");
    assert!(box_focused(&app, cx), "fallback to message box on a project");

    // Outside a project page: falls back to the window root.
    cx.update(|window, cx| app.update(cx, |app, cx| {
        app.open_app_settings(window, cx);
        app.open_new_project(window, cx);
    }));
    cx.run_until_parked();
    cx.simulate_keystrokes("escape");
    assert!(cx.update(|window, cx| app.read(cx).focus.is_focused(window)), "fallback to window root");
}

/// FEN-1080: when the event line that opened a thread is no longer drawn,
/// closing the thread falls back to the channel's message box.
#[gpui::test]
fn closing_thread_modal_falls_back_when_opener_is_gone(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    focus_box(&app, cx);
    cx.simulate_keystrokes("tab");
    press(cx, "enter");
    app.update(cx, |app, cx| {
        app.main.channel.messages.clear();
        cx.notify();
    });
    cx.run_until_parked();
    cx.simulate_keystrokes("cmd-w");
    assert!(box_focused(&app, cx), "fallback to message box when opener disappeared");
}

/// From the message box: the event line, the three tabs, request 2's card
/// (In review comes first), then its Mark done; Enter marks it done.
#[gpui::test]
fn mark_done_from_the_keyboard(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    focus_box(&app, cx);
    for _ in 0..6 {
        cx.simulate_keystrokes("tab");
    }
    assert_eq!(focused_tier(cx), tab_tier::PANE);
    press(cx, "enter");
    app.read_with(cx, |app, _| {
        assert_eq!(app.status_override.get(&("fennec".to_owned(), 2)).map(String::as_str), Some("resolved"));
        assert!(app.session_modal.is_none(), "the button, not its card");
    });
}

/// FEN-621: a running thread opened from its Sessions card (Tab, Enter)
/// has no Mark done.
#[gpui::test]
fn a_running_thread_opened_from_sessions_has_no_mark_done(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    focus_box(&app, cx);
    // Event line, the three tabs, request 2's card and its Mark done; then
    // request 1's card (running).
    for _ in 0..7 {
        cx.simulate_keystrokes("tab");
    }
    assert_eq!(focused_tier(cx), tab_tier::PANE);
    press(cx, "enter");
    app.read_with(cx, |app, _| {
        assert_eq!(app.session_modal.as_ref().and_then(|m| m.thread.clone()), Some(("fennec".to_owned(), 1)));
    });
    assert!(cx.debug_bounds("session-modal-done").is_none());
}

/// ⌘1…⌘9 open the sidebar's projects by place; ⌥↑ / ⌥↓ step through them,
/// around at the ends; the cursor lands in the project's message box.
#[gpui::test]
fn cmd_digits_and_option_arrows_switch_projects(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    focus_box(&app, cx);
    let shown = |app: &Entity<FennecWindow>, cx: &mut VisualTestContext| app.read_with(cx, |app, _| app.route.clone());
    cx.simulate_keystrokes("cmd-2");
    assert!(shown(&app, cx) == Some(Route::Project("website".into())));
    assert!(box_focused(&app, cx));
    cx.simulate_keystrokes("cmd-9");
    assert!(shown(&app, cx) == Some(Route::Project("website".into())), "no ninth project: stays");
    cx.simulate_keystrokes("alt-down");
    assert!(shown(&app, cx) == Some(Route::Project("blog".into())));
    cx.simulate_keystrokes("alt-down");
    assert!(shown(&app, cx) == Some(Route::Project("fennec".into())), "around to the first");
    cx.simulate_keystrokes("alt-up");
    assert!(shown(&app, cx) == Some(Route::Project("blog".into())));
    assert!(box_focused(&app, cx));
    // Settings lists them, with arrows written as arrows.
    assert_eq!(crate::keys::shortcut_range("workspace.select:1", "workspace.select:9"), "⌘1 … ⌘9");
    assert_eq!(crate::keys::shortcut_pair("workspace.prev", "workspace.next"), "⌥↑ / ⌥↓");
}

/// With several results, ↓ / ↑ pick which one Enter opens.
#[gpui::test]
fn arrows_pick_the_search_result_enter_opens(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    cx.update(|window, cx| app.update(cx, |app, cx| app.focus_search(window, cx)));
    cx.run_until_parked();
    // "b" keeps Website and Blog, in sidebar order.
    cx.simulate_input("b");
    cx.simulate_keystrokes("down");
    cx.simulate_keystrokes("enter");
    app.read_with(cx, |app, _| assert!(app.route == Some(Route::Project("blog".into()))));
    cx.update(|window, cx| app.update(cx, |app, cx| app.focus_search(window, cx)));
    cx.run_until_parked();
    cx.simulate_input("b");
    cx.simulate_keystrokes("down down down up");
    cx.simulate_keystrokes("enter");
    app.read_with(cx, |app, _| assert!(app.route == Some(Route::Project("website".into())), "↓ stops at the last, ↑ goes back"));
}

/// Settings scrolls with Page Down, ↓ and Space, and Home goes back up.
#[gpui::test]
fn settings_scroll_from_the_keyboard(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    cx.simulate_resize(size(px(1200.0), px(500.0)));
    cx.update(|window, cx| app.update(cx, |app, cx| app.open_app_settings(window, cx)));
    cx.run_until_parked();
    let offset = |cx: &mut VisualTestContext| app.read_with(cx, |app, _| f32::from(app.settings_scroll.offset().y));
    assert_eq!(offset(cx), 0.0);
    cx.simulate_keystrokes("down");
    let line = offset(cx);
    assert!(line < 0.0, "↓ scrolls a line: {line}");
    cx.simulate_keystrokes("pagedown");
    let page = offset(cx);
    assert!(page < line - 100.0, "Page Down scrolls a page: {page}");
    cx.simulate_keystrokes("space");
    assert!(offset(cx) < page, "Space scrolls on");
    cx.simulate_keystrokes("home");
    assert_eq!(offset(cx), 0.0);
    cx.simulate_keystrokes("escape");
    app.read_with(cx, |app, _| assert!(app.route == Some(Route::Project("fennec".into())), "Esc still leaves"));
}
