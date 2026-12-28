use super::{EventLines, FennecWindow, Route};
use gpui::{Entity, Modifiers, MouseButton, TestAppContext, VisualTestContext};
use serde_json::json;
use std::time::Duration;

fn window(cx: &mut TestAppContext) -> (Entity<FennecWindow>, &mut VisualTestContext) {
    cx.update(gpui_base::init);
    cx.add_window_view(|window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.route = Some(Route::Session("cloud:t1".into()));
        app.events = Some(EventLines::new(&json!({"terminals":[
            {"address":"t2","state":"live","labels":{"fennec.shell-of":"cloud:beta"}}
        ]})));
        app.set_cloud_listing(json!({"runtime_id":"test", "terminals":[
            {"address":"t1","state":"live","labels":{"fennec.session":"alpha"}},
            {"address":"t2","state":"live","title":"Second session","labels":{"fennec.session":"beta"},
                "status":{"app":"codex","state":"working"}},
            {"address":"t3","state":"live","labels":{"fennec.session":"hidden","fennec.background":"1"}}
        ]}), window, cx);
        app
    })
}

fn deliver(app: &Entity<FennecWindow>, cx: &mut VisualTestContext, state: &str, alert: bool) {
    let mut result = json!({"terminals":{
        "cloud:t1":{"state":"idle","group_state":"idle"},
        "cloud:t2":{"state":state,"group_state":state,"program":{"name":"Codex"}}
    }});
    if alert {
        result["alerts"] =
            json!([{"address":"cloud:t2","group":"cloud:t2","kind":state,"visual":true}]);
    }
    cx.update(|window, cx| app.update(cx, |app, cx| app.receive_activity(&result, window, cx)));
    cx.run_until_parked();
}

#[gpui::test]
fn dismissal_and_timeout_leave_the_sidebar_unread(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    crate::sound::CHIMES.set(0);
    deliver(&app, cx, "working", false);
    assert!(cx.debug_bounds("rail-unread").is_none());
    deliver(&app, cx, "done", true);
    assert!(cx.debug_bounds("rail-unread").is_some());
    let dismiss = cx.debug_bounds("dismiss-session-notice").unwrap().center();
    cx.simulate_click(dismiss, Modifiers::default());
    deliver(&app, cx, "done", false);
    assert_eq!(crate::sound::CHIMES.get(), 1);
    assert!(cx.debug_bounds("session-notice").is_none());
    assert!(cx.debug_bounds("rail-unread").is_some());
    app.read_with(cx, |app, _| {
        assert!(app.route == Some(Route::Session("cloud:t1".into())))
    });

    deliver(&app, cx, "working", false);
    deliver(&app, cx, "blocked", true);
    assert!(cx.debug_bounds("rail-unread").is_none());
    cx.executor().advance_clock(Duration::from_secs(4));
    deliver(&app, cx, "done", true);
    cx.executor().advance_clock(Duration::from_secs(4));
    cx.run_until_parked();
    assert!(
        cx.debug_bounds("session-notice").is_some(),
        "older timer dismissed its replacement"
    );
    cx.executor().advance_clock(Duration::from_secs(1));
    cx.run_until_parked();
    assert!(cx.debug_bounds("session-notice").is_none());
    assert!(cx.debug_bounds("rail-unread").is_some());
    deliver(&app, cx, "idle", false);
    assert!(cx.debug_bounds("rail-unread").is_none());
}

#[gpui::test]
fn clicking_a_muted_notice_selects_the_exact_tab(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    crate::sound::CHIMES.set(0);
    cx.update(|_, cx| {
        app.update(cx, |app, _| {
            app.app_preferences.value.notification_sounds = false;
            app.tab.insert("cloud:t2".into(), "local:t2".into());
        })
    });
    deliver(&app, cx, "done", true);
    assert_eq!(crate::sound::CHIMES.get(), 0);
    app.read_with(cx, |app, _| {
        assert_eq!(app.session_notices[0].title, "Second session");
    });
    let body = cx.debug_bounds("session-notice").unwrap().center();
    cx.simulate_click(body, Modifiers::default());
    app.read_with(cx, |app, _| {
        assert!(app.route == Some(Route::Session("cloud:t2".into())));
        assert_eq!(app.shown_tab("cloud:t2"), "cloud:t2");
        assert!(app.session_notices.is_empty());
    });
    deliver(&app, cx, "idle", false);
    assert!(cx.debug_bounds("rail-unread").is_none());
}

#[gpui::test]
fn runtime_change_drops_notices_before_the_next_activity_reply(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    deliver(&app, cx, "done", true);
    assert!(cx.debug_bounds("session-notice").is_some());
    cx.update(|window, cx| {
        app.update(cx, |app, cx| {
            let mut listing = app.cloud_listing.clone();
            listing["runtime_id"] = json!("new");
            listing["terminals"][1]["status"]["state"] = json!("idle");
            app.set_cloud_listing(listing, window, cx);
        })
    });
    cx.run_until_parked();
    assert!(cx.debug_bounds("session-notice").is_none());
    assert!(cx.debug_bounds("rail-unread").is_none());
}

#[gpui::test]
fn stale_and_hidden_alerts_never_open_a_notice(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    cx.update(|_, cx| {
        app.update(cx, |app, cx| {
            let alerts = json!([
                {"address":"cloud:t2","kind":"done","visual":true},
                {"address":"cloud:t3","kind":"blocked","visual":true},
                {"address":"gone","kind":"done","visual":true}
            ]);
            assert!(!app.update_session_notices(&alerts, "cloud:t2", cx));
            assert!(app.session_notices.is_empty());
        })
    });
}

// Same desktop.layout result as TestDesktopSessionLinks for the beta fixture.
const BETA: &str =
    "fennec://session/open?id=3fcad76f2d9e80f2d5943acfbc7cd19ada59366c8cd8df65f37c3dae0a92e9a7";
const THREAD: &str = "codex://threads/00000000-0000-4000-8000-000000000001";

#[gpui::test]
fn codex_terminal_copies_a_fennec_link_for_the_emitting_tab(cx: &mut TestAppContext) {
    use crate::hc::Stream;
    use base64::Engine;

    let (app, cx) = window(cx);
    let [shell, codex] = cx.update(|window, cx| {
        app.update(cx, |app, cx| {
            app.local = Some(crate::hc::offline());
            ["cloud:t1", "cloud:t2"].map(|key| {
                app.cloud_views.insert(key.into(), format!("view-{key}"));
                app.terminal(key, window, cx).unwrap()
            })
        })
    });
    let mut copy = |view: &Entity<crate::terminal::TerminalView>, text: &str| {
        let encoded = base64::engine::general_purpose::STANDARD.encode(text);
        let bytes = format!("\x1b]52;c;{encoded}\x07").into_bytes();
        view.update(cx, |view, cx| {
            view.ingest(bytes.chunks(13).map(|b| Stream::Data(b.to_vec())), cx);
        });
        cx.run_until_parked();
        cx.read_from_clipboard().unwrap().text().unwrap()
    };
    assert_eq!(copy(&codex, THREAD), BETA);
    assert_eq!(copy(&shell, THREAD), THREAD);
    for text in [
        "normal text",
        "codex://threads/invalid",
        BETA,
        &format!("see {THREAD}"),
        &format!("{THREAD}?x=1"),
    ] {
        assert_eq!(copy(&codex, text), text);
    }
}

#[gpui::test]
fn clicking_copy_replaces_a_codex_thread_url_with_the_fennec_session_link(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    cx.write_to_clipboard(gpui::ClipboardItem::new_string(THREAD.into()));
    app.update(cx, |app, _| {
        app.layout = serde_json::from_value(json!({
            "revision": 1, "session_links": {"test:beta:0": THREAD}
        }))
        .unwrap();
        app.layout_snapshot();
    });
    cx.run_until_parked();
    let row = cx.debug_bounds("rail-session-cloud:t2").unwrap().center();
    cx.simulate_mouse_down(row, MouseButton::Right, Modifiers::default());
    cx.simulate_mouse_up(row, MouseButton::Right, Modifiers::default());
    let copy = cx.debug_bounds("context_copy_deep_link").unwrap().center();
    cx.simulate_click(copy, Modifiers::default());
    cx.run_until_parked();
    let copied = cx.read_from_clipboard().unwrap().text().unwrap();
    assert_eq!(copied, BETA);
    cx.update(|window, cx| {
        app.update(cx, |app, cx| {
            assert!(app.context_menu.is_none());
            app.open_session_link(THREAD.into(), window, cx);
            assert!(app.route == Some(Route::Session("cloud:t1".into())));
            app.open_session_link(copied, window, cx);
            assert!(app.route == Some(Route::Session("cloud:t2".into())));
        })
    });
}

#[gpui::test]
fn copy_deep_link_targets_the_clicked_row_without_switching(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    app.update(cx, |app, _| {
        app.tab.insert("cloud:t2".into(), "local:t2".into());
    });
    cx.run_until_parked();
    let row = cx.debug_bounds("rail-session-cloud:t2").unwrap().center();
    cx.simulate_mouse_down(row, MouseButton::Right, Modifiers::default());
    cx.simulate_mouse_up(row, MouseButton::Right, Modifiers::default());
    cx.simulate_keystrokes("enter");
    let copied = cx.read_from_clipboard().unwrap().text().unwrap();
    assert_eq!(copied, BETA);
    cx.update(|window, cx| {
        app.update(cx, |app, cx| {
            assert!(app.context_menu.is_none());
            assert!(app.route == Some(Route::Session("cloud:t1".into())));
            app.open_session_link(copied, window, cx);
            assert!(app.route == Some(Route::Session("cloud:t2".into())));
            assert_eq!(app.shown_tab("cloud:t2"), "cloud:t2");
            assert!(app.pending_session_link.is_none());
        })
    });
}

#[gpui::test]
fn deep_link_waits_for_listing_and_rejects_reused_addresses(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    cx.update(|window, cx| {
        app.update(cx, |app, cx| {
            let listing = app.cloud_listing.clone();
            app.set_cloud_listing(json!({"terminals":[]}), window, cx);
            app.open_session_link(BETA.into(), window, cx);
            assert!(app.pending_session_link.is_some());
            app.layout.groups.push(super::tabs::Group {
                id: "merged".into(),
                tabs: vec!["cloud:t1".into(), "cloud:t2".into()],
                active: "cloud:t1".into(),
                custom: true,
            });
            app.set_cloud_listing(listing, window, cx);
            assert_eq!(app.shown_tab("cloud:t1"), "cloud:t2");
            app.set_shown_tab("cloud:t1".into(), "cloud:t1".into(), cx);
            let mut listing = app.cloud_listing.clone();
            listing["runtime_id"] = json!("other");
            app.set_cloud_listing(listing, window, cx);
            app.open_session_link(BETA.into(), window, cx);
            assert_eq!(app.shown_tab("cloud:t1"), "cloud:t1");
        })
    });
    cx.executor().advance_clock(Duration::from_secs(11));
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        assert!(app.pending_session_link.is_none());
        assert!(app.route == Some(Route::Session("cloud:t1".into())));
    });
}

#[gpui::test]
fn deep_link_respects_manual_navigation_while_loading(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    cx.update(|window, cx| {
        app.update(cx, |app, cx| {
            let listing = app.cloud_listing.clone();
            app.set_cloud_listing(json!({"terminals":[]}), window, cx);
            app.open_session_link(BETA.into(), window, cx);
            assert!(app.pending_session_link.is_some());
            app.go(Route::AppSettings, window, cx);
            app.set_cloud_listing(listing, window, cx);
            assert!(app.route == Some(Route::AppSettings));
            assert!(app.pending_session_link.is_none());
            app.open_session_link(format!("{BETA}&id=other"), window, cx);
            assert!(app.route == Some(Route::AppSettings));
        })
    });
}

#[gpui::test]
fn stale_link_at_launch_does_not_pick_the_first_session(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    cx.update(|window, cx| {
        app.update(cx, |app, cx| {
            app.route = None;
            app.open_session_link(super::session_link("test:beta:1"), window, cx);
            app.cloud_listing["loaded"] = json!(true);
            app.terminals_changed(window, cx);
            assert!(app.pending_session_link.is_none());
            assert!(app.route.is_none());
            assert_eq!(app.notice, Some(super::t("session_unavailable")));
        })
    });
}
