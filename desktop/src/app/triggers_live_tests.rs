//! FEN-457: a trigger the owner agent adds shows in the open Triggers tab
//! at once, without reopening it, and one the person stops leaves it at
//! once. Before, the list only came back on its 9 s background read, and
//! the board left a trigger out until its first check (6 h for #591's).

use super::request_attachments::main_draft;
use super::{FennecWindow, Route, SideTab};
use crate::board::{test_board, IngestionFeed, MainChannel, MainMessage, Project};
use gpui::{px, size, Entity, Modifiers, TestAppContext, VisualTestContext};
use serde_json::json;

const PROJECT: &str = "fen457-live";
const NEW: &str = "ingestion-card-ci-main-standing-fix";

fn list(with_new: bool) -> serde_json::Value {
    let mut rows = vec![json!({"name": "board-patrol", "health": "ok"}), json!({"name": "watcher-review", "health": "ok"})];
    if with_new {
        rows.push(json!({"name": "ci-main-standing-fix", "title": "Fix CI when it breaks", "health": "starting",
            "next": "2026-12-01T17:58:38Z"}));
    }
    json!({"ingestions": rows, "faces": {"ci-main-standing-fix": {"what": "When CI on main fails"}}})
}

fn notice(state: &str) -> serde_json::Value {
    json!({"id": 3, "author": "owner agent", "agent": true, "at": "2026-12-01T11:58:38Z", "body": "From now on I fix CI on main myself when it breaks.",
        "proposal": {"action": "create", "state": state, "watcher": {"name": "ci-main-standing-fix", "title": "Fix CI when it breaks"}}})
}

/// The channel and the Triggers tab open, the list read before the
/// trigger was added.
fn window(cx: &mut TestAppContext) -> (Entity<FennecWindow>, &mut VisualTestContext) {
    cx.update(gpui_base::init);
    let (app, cx) = cx.add_window_view(|window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.projects = vec![Project { id: PROJECT.into(), name: "Fennec".into(), key: "FEN".into(), ..Default::default() }];
        app.route = Some(Route::Project(PROJECT.into()));
        app.main.switch_channel(main_draft(PROJECT), window, cx);
        app.main.project = Some(PROJECT.into());
        app.main.polling = Some(PROJECT.into());
        app.side_tab = SideTab::Ingestions;
        app.ingestion_feeds.insert(PROJECT.into(), serde_json::from_value::<IngestionFeed>(list(false)).unwrap());
        let message = |id: u64, agent: bool| MainMessage {
            id,
            agent,
            author: if agent { "owner agent" } else { "shiqimei" }.into(),
            at: "2026-12-01T11:50:00Z".into(),
            body: format!("Message {id}"),
            ..Default::default()
        };
        app.show_main(MainChannel { messages: vec![message(1, false), message(2, true)], handled: Some(1), next: 3, ..Default::default() }, false, cx);
        app
    });
    cx.simulate_resize(size(px(1200.0), px(800.0)));
    cx.run_until_parked();
    assert!(cx.debug_bounds("routine-builtins").is_some(), "the Routines tab is open");
    assert!(cx.debug_bounds("ingestion-card-board-patrol").is_none());
    assert!(cx.debug_bounds(NEW).is_none());
    (app, cx)
}

#[gpui::test]
fn an_added_trigger_shows_in_the_open_tab_and_a_stopped_one_leaves(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    // The owner agent adds the trigger: the board lists it, and the
    // channel's long-poll brings its "Added a trigger" notice.
    test_board::set(&format!("/v1/projects/{PROJECT}/ingestions?include_retired=1"), list(true));
    let read: MainChannel =
        serde_json::from_value(json!({"messages": [notice("started")], "handled": 2, "next": 4})).unwrap();
    cx.update(|_, cx| app.update(cx, |app, cx| app.show_main(read, true, cx)));
    cx.run_until_parked();
    assert!(cx.debug_bounds(NEW).is_some(), "the new trigger is listed without reopening the tab");

    // The person stops it: it leaves the list at once.
    test_board::set(&format!("/v1/projects/{PROJECT}/ingestions?include_retired=1"), list(false));
    test_board::set(&format!("/v1/projects/{PROJECT}/main/proposals/3"), notice("stopped"));
    cx.update(|window, cx| app.update(cx, |app, cx| app.decide_proposal(PROJECT.into(), 3, "stop", window, cx)));
    cx.run_until_parked();
    assert!(cx.debug_bounds(NEW).is_none(), "the stopped trigger left the list");
    assert!(cx.debug_bounds("ingestion-card-board-patrol").is_none());
}

#[gpui::test]
fn builtins_navigation_uses_flags_and_returns_to_project_routines(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    cx.update(|_, cx| app.update(cx, |app, cx| {
        app.ingestion_feeds.insert(PROJECT.into(), serde_json::from_value(json!({
            "ingestions": [{"name": "renamed-system", "builtin": true}, {"name": "custom", "builtin": false}],
            "faces": {"renamed-system": {"what": "System responsibility"}}
        })).unwrap());
        cx.notify();
    }));
    cx.run_until_parked();
    assert!(cx.debug_bounds("ingestion-card-custom").is_some());
    assert!(cx.debug_bounds("ingestion-card-renamed-system").is_none());
    let link = cx.debug_bounds("routine-builtins").unwrap();
    cx.simulate_click(link.center(), Modifiers::default());
    cx.run_until_parked();
    assert!(cx.debug_bounds("ingestion-card-custom").is_none());
    assert!(cx.debug_bounds("ingestion-card-renamed-system").is_some());
    let back = cx.debug_bounds("routine-builtins-back").unwrap();
    cx.simulate_click(back.center(), Modifiers::default());
    cx.run_until_parked();
    assert!(cx.debug_bounds("ingestion-card-custom").is_some());
    assert!(cx.debug_bounds("ingestion-card-renamed-system").is_none());
}
