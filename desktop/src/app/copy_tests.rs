//! THI-169: message text can be selected with the mouse and copied with ⌘C.
//! FEN-316: the thread page is gone; the channel's bubbles are where it is read.

use super::{FennecWindow, Route};
use crate::board::{MainChannel, MainMessage, Project};
use gpui::{
    Entity, Focusable, Modifiers, MouseButton, TestAppContext, VisualTestContext, point, px,
};

const BODY: &str = "Selectable channel message body";

fn window(cx: &mut TestAppContext) -> (Entity<FennecWindow>, &mut VisualTestContext) {
    cx.update(|cx| {
        gpui_base::init(cx);
        crate::keys::install(crate::keys::parse(crate::keys::DEFAULTS).unwrap(), cx);
    });
    let (app, cx) = cx.add_window_view(|window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        let project = Project {
            id: "this".into(),
            key: "THI".into(),
            name: "Fennec".into(),
            ..Default::default()
        };
        app.projects = vec![project];
        app.requests.insert("this".into(), Vec::new());
        app.route = Some(Route::Project("this".into()));
        // Shown as loaded, so no poll replaces the channel.
        app.main.project = Some("this".into());
        app.main.polling = Some("this".into());
        app.main.loaded = true;
        app.main.channel = MainChannel {
            messages: vec![MainMessage {
                id: 1,
                author: "owner agent".into(),
                agent: true,
                body: BODY.into(),
                at: "2026-11-25T08:47:12Z".into(),
                ..Default::default()
            }],
            ..Default::default()
        };
        app
    });
    cx.run_until_parked();
    cx.update(|window, _| window.refresh());
    cx.run_until_parked();
    (app, cx)
}

fn copied(cx: &mut VisualTestContext) -> String {
    cx.update(|_, cx| cx.read_from_clipboard())
        .and_then(|item| item.text())
        .unwrap_or_default()
}

#[gpui::test]
fn dragging_over_a_message_selects_it_and_cmd_c_copies_it(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    // The channel's box has focus, as after typing: ⌘C must still copy the message text.
    cx.update(|window, cx| {
        let input = app.read(cx).main.input.clone();
        input.read(cx).focus_handle(cx).focus(window, cx);
    });
    let bounds = cx
        .debug_bounds("main-message-1")
        .expect("channel message is rendered");
    let y = bounds.top() + px(8.);
    let start = point(bounds.left() + px(1.), y);
    let end = point(bounds.right() - px(1.), y);
    cx.simulate_mouse_down(start, MouseButton::Left, Modifiers::default());
    cx.simulate_mouse_move(end, Some(MouseButton::Left), Modifiers::default());
    cx.simulate_mouse_up(end, MouseButton::Left, Modifiers::default());
    cx.run_until_parked();

    cx.simulate_keystrokes("cmd-c");
    let text = copied(cx);
    assert!(
        text.starts_with("Selectable") && BODY.contains(text.as_str()),
        "copied {text:?}"
    );
}

#[gpui::test]
fn cmd_c_in_the_channel_box_still_copies_its_own_selection(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    cx.update(|window, cx| {
        let input = app.read(cx).main.input.clone();
        input.update(cx, |s, cx| s.set_value("draft message", window, cx));
        input.read(cx).focus_handle(cx).focus(window, cx);
    });
    cx.simulate_keystrokes("cmd-a cmd-c");
    assert_eq!(copied(cx), "draft message");
}

#[gpui::test]
fn right_click_on_selected_text_offers_copy(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let bounds = cx
        .debug_bounds("main-message-1")
        .expect("channel message is rendered");
    let y = bounds.top() + px(8.);
    let start = point(bounds.left() + px(1.), y);
    let end = point(bounds.left() + bounds.size.width / 2.0, y);

    // Nothing selected: a right-click opens the message's own menu (FEN-366:
    // Reply, Copy); Esc closes it.
    cx.simulate_mouse_down(start, MouseButton::Right, Modifiers::default());
    cx.simulate_mouse_up(start, MouseButton::Right, Modifiers::default());
    cx.run_until_parked();
    assert_eq!(app.read_with(cx, |app, _| app.message_menu_open()), Some(1));
    cx.simulate_keystrokes("escape");
    cx.run_until_parked();
    assert!(app.read_with(cx, |app, _| app.context_menu.is_none()));

    cx.simulate_mouse_down(start, MouseButton::Left, Modifiers::default());
    cx.simulate_mouse_move(end, Some(MouseButton::Left), Modifiers::default());
    cx.simulate_mouse_up(end, MouseButton::Left, Modifiers::default());
    cx.run_until_parked();

    let selected = cx.update(|window, cx| gpui_base::TextSelection::selected_text(window, cx));
    assert!(!selected.is_empty() && selected.len() < BODY.len());

    let at = point(bounds.left() + px(20.), y);
    cx.simulate_mouse_down(at, MouseButton::Right, Modifiers::default());
    cx.simulate_mouse_up(at, MouseButton::Right, Modifiers::default());
    cx.run_until_parked();
    assert_eq!(app.read_with(cx, |app, _| app.message_menu_open()), Some(1));

    let item = cx.debug_bounds("message-menu-item-1").unwrap().center();
    cx.simulate_mouse_down(item, MouseButton::Left, Modifiers::default());
    cx.simulate_mouse_up(item, MouseButton::Left, Modifiers::default());
    cx.run_until_parked();
    assert!(app.read_with(cx, |app, _| app.context_menu.is_none()));
    let text = copied(cx);
    assert_eq!(text, selected);
    assert!(
        text.starts_with("Selectable") && BODY.contains(text.trim_end()),
        "copied {text:?}"
    );
}
