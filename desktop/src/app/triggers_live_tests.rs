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
const CHROME_PROJECT: &str = "fen780-chrome";
const ROWS_PROJECT: &str = "fen780-rows";

#[test]
fn monitor_summary_and_detail_decode_independently() {
    let feed: IngestionFeed = serde_json::from_value(json!({
        "ingestions": [{"name":"ci","title":"CI","builtin":false,"health":"ok"}],
        "faces": {"ci":{"what":"Watch CI","state":"active"}},
        "caught": {"ci":{"finding":{"id":42},"action":{"id":43}}}
    })).unwrap();
    assert_eq!(feed.ingestions.len(), 1);
    assert!(feed.faces["ci"].script.is_empty());
    assert_eq!(feed.caught["ci"].action.as_ref().unwrap().id, 43);
    let detail: crate::board::IngestionDetail = serde_json::from_value(json!({
        "status":{"name":"ci","logs":["finished"]},
        "face":{"script":"run-ci","state":"active"},"events":[]
    })).unwrap();
    assert_eq!(detail.face.unwrap().script, "run-ci");
    assert_eq!(detail.status.logs, vec!["finished"]);
    let legacy: crate::board::IngestionDetail = serde_json::from_value(json!({"status":{"name":"ci"}})).unwrap();
    assert!(legacy.face.is_none());
}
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
    window_in(cx, PROJECT)
}

// Each test that reads the board on its own gets its own project: test_board
// answers are shared by every test running at the same time (FEN-801).
fn window_in<'a>(cx: &'a mut TestAppContext, project: &'static str) -> (Entity<FennecWindow>, &'a mut VisualTestContext) {
    cx.update(gpui_base::init);
    let (app, cx) = cx.add_window_view(move |window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.projects = vec![Project { id: project.into(), name: "Fennec".into(), key: "FEN".into(), ..Default::default() }];
        app.route = Some(Route::Project(project.into()));
        app.main.switch_channel(main_draft(project), window, cx);
        app.main.project = Some(project.into());
        app.main.polling = Some(project.into());
        app.side_tab = SideTab::Ingestions;
        app.ingestion_feeds.insert(project.into(), serde_json::from_value::<IngestionFeed>(list(false)).unwrap());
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
    test_board::set(&format!("/v1/projects/{PROJECT}/ingestions?include_retired=1&view=summary"), list(true));
    let read: MainChannel =
        serde_json::from_value(json!({"messages": [notice("started")], "handled": 2, "next": 4})).unwrap();
    cx.update(|_, cx| app.update(cx, |app, cx| app.show_main(read, true, cx)));
    cx.run_until_parked();
    assert!(cx.debug_bounds(NEW).is_some(), "the new trigger is listed without reopening the tab");

    // The person stops it: it leaves the list at once.
    test_board::set(&format!("/v1/projects/{PROJECT}/ingestions?include_retired=1&view=summary"), list(false));
    test_board::set(&format!("/v1/projects/{PROJECT}/main/forms/3"), notice("stopped"));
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

#[gpui::test]
fn retired_routines_fold_into_archived_and_open_detail_when_expanded(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    // Without retired routines, the Archived group is not shown.
    cx.update(|_, cx| app.update(cx, |app, cx| {
        app.ingestion_feeds.insert(PROJECT.into(), serde_json::from_value(json!({
            "ingestions": [
                {"name": "ci", "builtin": false, "title": "Fix CI", "health": "ok"},
                {"name": "discord", "builtin": false, "title": "Discord", "health": "ok"}
            ],
            "faces": {
                "ci": {"what": "When CI fails", "state": "active"},
                "discord": {"what": "Server and DMs", "state": "active", "connection": "reauth"}
            }
        })).unwrap());
        cx.notify();
    }));
    cx.run_until_parked();
    assert!(cx.debug_bounds("ingestion-card-ci").is_some());
    assert!(cx.debug_bounds("ingestion-card-discord").is_some());
    assert!(cx.debug_bounds("ingestion-connection-discord").is_some(), "re-login routine stays in active list");
    assert!(cx.debug_bounds("routine-archived").is_none(), "no archived group when none are retired");

    // Add two retired routines (goal reached / stopped by person): they fold into Archived by default.
    cx.update(|_, cx| app.update(cx, |app, cx| {
        app.ingestion_feeds.insert(PROJECT.into(), serde_json::from_value(json!({
            "ingestions": [
                {"name": "ci", "builtin": false, "title": "Fix CI", "health": "ok"},
                {"name": "discord", "builtin": false, "title": "Discord", "health": "ok"},
                {"name": "pr-2183", "builtin": false, "title": "Apple PR 2183", "health": "retired"},
                {"name": "ios-blockers", "builtin": false, "title": "iOS blockers", "health": "ok"}
            ],
            "faces": {
                "ci": {"what": "When CI fails", "state": "active"},
                "discord": {"what": "Server and DMs", "state": "active", "connection": "reauth"},
                "pr-2183": {"what": "When PR 2183 merges", "state": "retired"},
                "ios-blockers": {"what": "Apple login PRs", "state": "retired", "connection": "reauth"}
            }
        })).unwrap());
        cx.notify();
    }));
    cx.run_until_parked();
    assert!(cx.debug_bounds("ingestion-card-ci").is_some());
    assert!(cx.debug_bounds("ingestion-card-discord").is_some());
    assert!(cx.debug_bounds("routine-archived").is_some(), "Archived group appears");
    assert!(cx.debug_bounds("routine-archived-count").is_some(), "Archived count appears");
    assert!(cx.debug_bounds("ingestion-card-pr-2183").is_none(), "archived routines are collapsed by default");
    assert!(cx.debug_bounds("ingestion-card-ios-blockers").is_none(), "archived routines are collapsed by default");

    // Expanding Archived reveals the retired routines without extra connection badges.
    let toggle = cx.debug_bounds("routine-archived").unwrap();
    cx.simulate_click(toggle.center(), Modifiers::default());
    cx.run_until_parked();
    assert!(cx.debug_bounds("ingestion-card-pr-2183").is_some());
    assert!(cx.debug_bounds("ingestion-card-ios-blockers").is_some());
    assert!(cx.debug_bounds("ingestion-connection-ios-blockers").is_none(), "retired routine does not show re-login badge");

    // Collapsing Archived hides them again.
    let toggle = cx.debug_bounds("routine-archived").unwrap();
    cx.simulate_click(toggle.center(), Modifiers::default());
    cx.run_until_parked();
    assert!(cx.debug_bounds("ingestion-card-pr-2183").is_none(), "collapsing hides archived routines again");

    // Re-expand and click an archived routine to open its detail modal and recent events.
    let toggle = cx.debug_bounds("routine-archived").unwrap();
    cx.simulate_click(toggle.center(), Modifiers::default());
    cx.run_until_parked();
    test_board::set(
        &format!("/v1/projects/{PROJECT}/ingestions/pr-2183"),
        json!({
            "status": {"name": "pr-2183", "title": "Apple PR 2183", "health": "retired"},
            "events": [{"id": 1, "at": "2026-12-02T10:00:00Z", "kind": "health", "health": "retired", "code": "retired", "text": "PR merged"}],
            "more": false
        }),
    );
    let card = cx.debug_bounds("ingestion-card-pr-2183").unwrap();
    cx.simulate_click(card.center(), Modifiers::default());
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        assert_eq!(app.ingestion_modal.as_ref().map(|m| m.name.as_str()), Some("pr-2183"));
    });
}

#[gpui::test]
fn service_monitors_remain_visible_without_integrations(cx: &mut TestAppContext) {
    let (app, cx) = window_in(cx, CHROME_PROJECT);
    let feed: IngestionFeed = serde_json::from_value(json!({
        "ingestions": [
            {"name":"bot", "title":"Server messages", "builtin":false},
            {"name":"dm", "title":"Personal messages", "builtin":false}
        ],
        "faces":{"bot":{"connection":"connected"},"dm":{"connection":"reauth"}},
        "integrations":[{"id":"chat","members":["bot","dm"]}]
    })).unwrap();
    cx.update(|_, cx| app.update(cx, |app, cx| {
        app.board_scope = None;
        app.ingestion_feeds.insert(CHROME_PROJECT.into(), feed);
        cx.notify();
    }));
    cx.run_until_parked();
    assert!(cx.debug_bounds("side-integrations").is_none());
    assert!(cx.debug_bounds("ingestion-card-bot").is_some());
    assert!(cx.debug_bounds("ingestion-card-dm").is_some());
    assert!(cx.debug_bounds("ingestion-connection-dm").is_none());
}
