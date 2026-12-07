//! FEN-764: the right panel's lists showed "Couldn't load. Retrying…" after
//! every restart of the app, while the daemon reconnected to the cloud
//! computer (3-20 s). A failed first read now keeps the skeleton while it is
//! tried again; only reads failing for `skeleton::FAILED_AFTER` show the
//! quiet failed state, and a read that comes in replaces it.

use super::{FennecWindow, Route, SideTab};
use crate::board::{test_board, Project};
use gpui::{px, size, Entity, TestAppContext, VisualTestContext};
use serde_json::json;
use std::time::Duration;

fn sessions_window<'a>(cx: &'a mut TestAppContext, project: &'static str) -> (Entity<FennecWindow>, &'a mut VisualTestContext) {
    cx.update(gpui_base::init);
    let (app, cx) = cx.add_window_view(move |window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.side_tab = SideTab::Wakeups;
        app.projects = vec![Project { id: project.into(), name: "Fennec".into(), key: "FEN".into(), ..Default::default() }];
        app.route = Some(Route::Project(project.into()));
        app.refresh_request_list(project.into(), cx);
        app
    });
    cx.simulate_resize(size(px(1200.0), px(800.0)));
    cx.run_until_parked();
    (app, cx)
}

/// The restart case from the report: the first reads fail with the daemon's
/// "Connecting to the cloud computer"; the list keeps its skeleton, no
/// failure line, and shows as soon as a read is answered.
#[gpui::test]
fn sessions_keep_the_skeleton_while_the_cloud_reconnects(cx: &mut TestAppContext) {
    let project = "fen764-reconnect";
    let index = format!("/v1/projects/{project}/requests/index");
    test_board::set(&index, json!({"test_error": "Connecting to the cloud computer"}));
    let (app, cx) = sessions_window(cx, project);
    cx.update(|_, cx| assert!(app.read(cx).load_failed.contains(&format!("requests:{project}"))));
    assert!(cx.debug_bounds("activities-threads-skeleton").is_some(), "a failed first read keeps the skeleton");
    assert!(cx.debug_bounds("load-failed").is_none(), "no failure line during a reconnect");
    test_board::set(&index, json!({"at": 100, "revision": "one", "items": [{"number": 1, "title": "Back", "status": "working"}]}));
    cx.executor().advance_clock(Duration::from_secs(2));
    cx.run_until_parked();
    cx.update(|_, cx| {
        assert_eq!(app.read(cx).requests[project][0].title, "Back");
        assert!(!app.read(cx).load_failed.contains(&format!("requests:{project}")));
    });
    assert!(cx.debug_bounds("load-failed").is_none());
}

/// Reads failing for `FAILED_AFTER`: one quiet line under a faint icon
/// takes the skeleton's place, and goes when a read succeeds.
#[gpui::test]
fn a_long_failure_shows_the_quiet_state_until_a_read_succeeds(cx: &mut TestAppContext) {
    let project = "fen764-long";
    let index = format!("/v1/projects/{project}/requests/index");
    test_board::set(&index, json!({"test_error": "Offline"}));
    let (app, cx) = sessions_window(cx, project);
    cx.update(|_, cx| app.update(cx, |app, cx| {
        app.load_failed.backdate(&format!("requests:{project}"), super::skeleton::FAILED_AFTER);
        cx.notify();
    }));
    cx.run_until_parked();
    assert!(cx.debug_bounds("load-failed").is_some(), "a long failure says so");
    assert!(cx.debug_bounds("no-sessions").is_none(), "a failure is not an empty list");
    test_board::set(&index, json!({"at": 100, "revision": "one", "items": [{"number": 1, "title": "Back", "status": "working"}]}));
    cx.executor().advance_clock(Duration::from_secs(16));
    cx.run_until_parked();
    // The failed line fades out over the list (`skeleton::reveal`'s 150 ms
    // crossfade, on real time), so check the state rather than the element.
    cx.update(|_, cx| {
        assert_eq!(app.read(cx).requests[project][0].title, "Back");
        assert!(!app.read(cx).load_failed.shown(&format!("requests:{project}")));
    });
}

/// The window is drawn again when a failure becomes long, with nothing else
/// changing (`read_failed`'s timer).
#[gpui::test]
fn a_failure_turning_long_is_drawn_without_another_change(cx: &mut TestAppContext) {
    let project = "fen764-timer";
    cx.update(gpui_base::init);
    let (app, cx) = cx.add_window_view(move |window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.side_tab = SideTab::Wakeups;
        app.projects = vec![Project { id: project.into(), name: "Fennec".into(), key: "FEN".into(), ..Default::default() }];
        app.route = Some(Route::Project(project.into()));
        app
    });
    cx.simulate_resize(size(px(1200.0), px(800.0)));
    cx.update(|_, cx| app.update(cx, |app, cx| { app.read_failed(format!("requests:{project}"), cx); }));
    cx.run_until_parked();
    assert!(cx.debug_bounds("load-failed").is_none());
    cx.update(|_, cx| app.update(cx, |app, _| app.load_failed.backdate(&format!("requests:{project}"), super::skeleton::FAILED_AFTER)));
    cx.executor().advance_clock(super::skeleton::FAILED_AFTER);
    cx.run_until_parked();
    assert!(cx.debug_bounds("load-failed").is_some());
}

/// Roadmap had no retry: a failed first read stayed failed until a channel
/// message or a tab switch read it again. Now it is read again by itself.
#[gpui::test]
fn roadmap_reads_a_failed_first_read_again_by_itself(cx: &mut TestAppContext) {
    let project = "fen764-roadmap";
    let path = format!("/v1/projects/{project}/agenda");
    let (app, cx) = super::agenda_live_tests::window_with(cx, project, json!({"test_error": "Connecting to the cloud computer"}));
    cx.update(|_, cx| assert!(app.read(cx).load_failed.contains(&format!("agenda:{project}"))));
    assert!(cx.debug_bounds("agenda-skeleton").is_some(), "a failed first read keeps the skeleton");
    assert!(cx.debug_bounds("load-failed").is_none());
    test_board::set(&path, json!({"id": "AGENDA", "body": "## Now\n\n- [ ] Keep working\n"}));
    cx.executor().advance_clock(Duration::from_secs(2));
    cx.run_until_parked();
    cx.update(|_, cx| {
        assert!(app.read(cx).agenda[project].doc.is_some(), "read again with no other trigger");
        assert!(!app.read(cx).load_failed.contains(&format!("agenda:{project}")));
    });
}
