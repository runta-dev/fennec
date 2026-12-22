use super::{EventLines, FennecWindow, Route};
use gpui::{Entity, Modifiers, TestAppContext, VisualTestContext};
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
