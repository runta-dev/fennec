//! FEN-336: after a send, the typing bubble shows below the person's last
//! message, whole and above the box, and stays until the owner agent
//! answers: while the message is on its way, while no owner agent has taken
//! it (`handled`), and while one works.

use super::request_attachments::main_draft;
use super::{FennecWindow, Route};
use crate::board::{MainChannel, MainMessage, Project};
use gpui::{point, px, size, Entity, Focusable as _, TestAppContext, VisualTestContext};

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

/// A read of the channel as the board answers it (a delta after 40). A new
/// message starts FEN-382's glide down to it, timed on the real clock, so the
/// list is let land (and the message finish its rise) before it is measured.
fn read(app: &Entity<FennecWindow>, cx: &mut VisualTestContext, delta: MainChannel) {
    cx.update(|_, cx| app.update(cx, |app, cx| app.show_main(delta, true, cx)));
    cx.run_until_parked();
    std::thread::sleep(super::motion::FOLLOW);
    for _ in 0..2 {
        app.update(cx, |_, cx| cx.notify());
        cx.run_until_parked();
    }
}

/// The bubble is drawn, below `last` and whole above the box.
fn assert_typing_in_view(cx: &mut VisualTestContext, last: &'static str) {
    let typing = cx.debug_bounds("main-typing").expect("typing bubble");
    let last = cx.debug_bounds(last).expect("last message");
    let input = cx.debug_bounds("main-input").expect("box");
    assert!(typing.top() >= last.bottom(), "below the last message");
    assert!(typing.bottom() <= input.top(), "whole above the box: {typing:?} vs box top {:?}", input.top());
}

/// The screenshot in FEN-336: the owner agent starts working with no new
/// message, and the bubble used to land below the list's end, peeking out
/// under the box.
#[gpui::test]
fn the_bubble_shows_whole_when_the_owner_agent_starts(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    assert!(cx.debug_bounds("main-typing").is_none());
    read(&app, cx, MainChannel { working: true, handled: Some(39), next: 41, ..Default::default() });
    assert_typing_in_view(cx, "main-message-40");
}

/// From the send to the owner agent's reply, the bubble never drops out.
#[gpui::test]
fn the_bubble_stays_from_the_send_until_the_reply(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    // Posted, nobody has taken it yet (the runner hasn't started).
    read(&app, cx, MainChannel { messages: vec![message(41, false)], handled: Some(39), next: 42, ..Default::default() });
    assert_typing_in_view(cx, "main-message-41");
    // The owner agent took it and works.
    read(&app, cx, MainChannel { working: true, handled: Some(41), next: 42, ..Default::default() });
    assert_typing_in_view(cx, "main-message-41");
    // Its reply is in: no bubble.
    read(&app, cx, MainChannel { messages: vec![message(42, true)], handled: Some(41), next: 43, ..Default::default() });
    assert!(cx.debug_bounds("main-typing").is_none());
}

/// A board that doesn't report `handled` shows the bubble only while
/// `working`, as before: an unanswered old message keeps no bubble up.
#[gpui::test]
fn no_bubble_for_an_old_board_without_handled(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    read(&app, cx, MainChannel { messages: (1..=41).map(|id| message(id, id % 2 == 0)).collect(), next: 42, ..Default::default() });
    assert!(cx.debug_bounds("main-typing").is_none());
}

/// Someone scrolled up to read stays where they are when the bubble comes.
#[gpui::test]
fn a_list_scrolled_up_stays_put(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let y = app.read_with(cx, |app, _| {
        let y = -(app.main.scroll.max_offset().y - px(150.0));
        app.main.scroll.set_offset(point(px(0.0), y));
        y
    });
    app.update(cx, |_, cx| cx.notify());
    cx.run_until_parked();
    app.read_with(cx, |app, _| assert_eq!(app.main.scroll.offset().y, y));
    read(&app, cx, MainChannel { working: true, handled: Some(39), next: 41, ..Default::default() });
    assert!(cx.debug_bounds("main-typing").is_some());
    app.read_with(cx, |app, _| assert_eq!(app.main.scroll.offset().y, y));
}

/// FEN-609: when no cloud agent is signed in, a sent message shows no typing
/// bubble and instead renders a restrained menu-bar sign-in notice whole above
/// the composer; once an agent is ready, the notice gives way to the typing
/// bubble.
#[gpui::test]
fn no_typing_bubble_when_no_agent_signed_in(cx: &mut TestAppContext) {
    use super::main_channel::readiness::AgentReadiness;

    let (app, cx) = window(cx);
    app.update(cx, |app, cx| {
        app.main.agent_readiness = AgentReadiness::SignInRequired;
        cx.notify();
    });
    cx.run_until_parked();
    read(&app, cx, MainChannel { messages: vec![message(41, false)], handled: Some(39), next: 42, ..Default::default() });
    assert!(cx.debug_bounds("main-typing").is_none(), "typing bubble must not spin when no agent is signed in");
    let notice = cx.debug_bounds("main-agent-notice").expect("sign-in notice bubble");
    assert!(cx.debug_bounds("main-agent-open-menubar").is_some(), "open menu bar action");
    let last = cx.debug_bounds("main-message-41").expect("last message");
    let input = cx.debug_bounds("main-input").expect("box");
    assert!(notice.top() >= last.bottom(), "notice sits below the last message");
    assert!(notice.bottom() <= input.top(), "notice sits whole above the box");

    // FEN-1129: Tab from the box reaches the notice's action first (the
    // channel has no other stop here; before, Tab skipped to the pane tabs).
    cx.update(|window, cx| app.read(cx).main.input.read(cx).focus_handle(cx).focus(window, cx));
    cx.run_until_parked();
    cx.simulate_keystrokes("tab");
    cx.run_until_parked();
    let tier = cx.update(|window, cx| window.focused(cx).map_or(0, |f| f.tab_index));
    assert_eq!(tier, crate::ui::tab_tier::CHANNEL, "Tab lands on Open menu bar");

    // Once an agent becomes ready, the notice clears and typing resumes.
    app.update(cx, |app, cx| {
        app.main.agent_readiness = AgentReadiness::ReadyOrUnknown;
        cx.notify();
    });
    cx.run_until_parked();
    assert!(cx.debug_bounds("main-agent-notice").is_none());
    assert_typing_in_view(cx, "main-message-41");
}

/// FEN-609 / FEN-596: when an agent still needs a model, show the "Choose a
/// model" action instead of the typing bubble; if the owner agent actually
/// starts working, the typing bubble takes precedence.
#[gpui::test]
fn model_selection_required_shows_choose_model_action(cx: &mut TestAppContext) {
    use super::main_channel::readiness::AgentReadiness;

    let (app, cx) = window(cx);
    app.update(cx, |app, cx| {
        app.main.agent_readiness = AgentReadiness::ModelSelectionRequired { agent: "codex".into() };
        cx.notify();
    });
    cx.run_until_parked();
    read(&app, cx, MainChannel { messages: vec![message(41, false)], handled: Some(39), next: 42, ..Default::default() });
    assert!(cx.debug_bounds("main-typing").is_none());
    assert!(cx.debug_bounds("main-agent-notice").is_some());
    assert!(cx.debug_bounds("main-agent-choose-model").is_some());

    // If the cloud computer's owner agent is actually working, show typing.
    read(&app, cx, MainChannel { working: true, handled: Some(41), next: 42, ..Default::default() });
    assert!(cx.debug_bounds("main-agent-notice").is_none());
    assert_typing_in_view(cx, "main-message-41");
}

/// FEN-1078: with no agent ready, the New project dialog carries the
/// channel's sign-in hint and its Open menu bar action; with one ready the
/// dialog is as before.
#[gpui::test]
fn new_project_dialog_hints_when_no_agent_ready(cx: &mut TestAppContext) {
    use super::main_channel::readiness::AgentReadiness;

    let (app, cx) = window(cx);
    app.update_in(cx, |app, window, cx| {
        app.main.agent_readiness = AgentReadiness::SignInRequired;
        app.open_new_project(window, cx);
    });
    cx.run_until_parked();
    assert!(cx.debug_bounds("np-agent-hint").is_some(), "no-agent hint in the dialog");
    assert!(cx.debug_bounds("np-open-menubar").is_some(), "Open menu bar action");

    app.update(cx, |app, cx| {
        app.main.agent_readiness = AgentReadiness::ReadyOrUnknown;
        cx.notify();
    });
    cx.run_until_parked();
    assert!(cx.debug_bounds("np-agent-hint").is_none(), "unchanged dialog with an agent ready");
    assert!(cx.debug_bounds("np-open-menubar").is_none());
}
