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

#[gpui::test]
fn integrations_have_a_chrome_entry_and_three_part_details(cx: &mut TestAppContext) {
    let (app, cx) = window_in(cx, CHROME_PROJECT);
    let list = json!({
        "ingestions": [
            {"name":"bot", "title":"Bot", "builtin":false},
            {"name":"dm", "title":"Messages", "builtin":false},
            {"name":"nightly", "title":"Nightly", "builtin":false}
        ],
        "faces":{"bot":{},"dm":{},"nightly":{}},
        "integrations":[{
            "id":"chat", "title":"Team chat", "members":["bot","dm"], "face":{"what":"Messages", "connection":"connected"},
            "parts":{"credentials":{"state":"connected"},"events":{"state":"connected"},"tools":{"state":"connected","items":["chat read","chat send"]}}
        }]
    });
    // The Integrations page reads the list again when it opens.
    test_board::set(&format!("/v1/projects/{CHROME_PROJECT}/ingestions?include_retired=1&view=summary"), list.clone());
    let feed: IngestionFeed = serde_json::from_value(list).unwrap();
    for name in ["bot", "dm"] {
        test_board::set(&format!("/v1/projects/{CHROME_PROJECT}/ingestions/{name}"), json!({"status":{"name":name,"title":name},"events":[]}));
    }
    cx.update(|_, cx| app.update(cx, |app, cx| {
        app.board_scope = None;
        app.ingestion_feeds.insert(CHROME_PROJECT.into(), feed);
        cx.notify();
    }));
    cx.run_until_parked();
    assert!(cx.debug_bounds("side-group-integrations").is_none());
    assert!(cx.debug_bounds("ingestion-card-integration:chat").is_none());
    assert!(cx.debug_bounds("ingestion-card-bot").is_none());
    assert!(cx.debug_bounds("ingestion-card-dm").is_none());
    assert!(cx.debug_bounds("ingestion-card-nightly").is_some());
    let entry = cx.debug_bounds("side-integrations").unwrap();
    cx.simulate_click(entry.center(), Modifiers::default());
    cx.run_until_parked();
    app.read_with(cx, |app, _| assert!(matches!(app.route, Some(Route::Integrations(ref id)) if id == CHROME_PROJECT)));
    let card = cx.debug_bounds("ingestion-card-integration:chat").unwrap();
    cx.simulate_click(card.center(), Modifiers::default());
    cx.run_until_parked();
    app.update(cx, |app, cx| {
        let modal = app.ingestion_modal.as_mut().unwrap();
        assert_eq!(modal.name, "integration:chat");
        modal.group_details = Some(["bot", "dm"].map(|name| {
            (name.into(), Some(crate::board::IngestionDetail {
                status: crate::board::IngestionStatus { name: name.into(), ..Default::default() },
                ..Default::default()
            }))
        }).to_vec());
        cx.notify();
    });
    assert!(cx.debug_bounds("integration-detail-credentials").is_some());
    assert!(cx.debug_bounds("integration-detail-tools").is_some());
    assert!(cx.debug_bounds("ingestion-card-bot").is_some());
    assert!(cx.debug_bounds("ingestion-card-dm").is_some());
}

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

fn discord_feed(parts: serde_json::Value) -> IngestionFeed {
    serde_json::from_value(json!({
        "ingestions": [{"name": "discord", "builtin": false, "title": "Discord", "health": "ok"}],
        "faces": {"discord": {"what": "Server and DMs", "state": "active", "connection": "reauth", "connection_parts": parts}}
    }))
    .unwrap()
}

/// FEN-689 / FEN-722: a service's connection status renders as a right-aligned
/// badge: Connected is quiet and non-actionable; reauth/disconnected/error are
/// actionable and split by part when a service has multiple parts.
#[test]
fn connection_status_names_each_part() {
    use super::ingestions::connection_badge;
    use crate::i18n::tf;
    let feed = discord_feed(json!([{"name": "Bot", "state": "connected"}, {"name": "Personal DMs", "state": "reauth"}]));
    let badge = connection_badge(&feed.faces["discord"]).expect("partial login shows a badge");
    assert_eq!(
        badge.label,
        format!(
            "{}{}{}",
            tf("connection_part_connected", &[("name", "Bot")]),
            crate::i18n::t("connection_part_separator"),
            tf("connection_part_reauth", &[("name", "Personal DMs")])
        )
    );
    assert_eq!(badge.state, "reauth");
    assert!(badge.actionable);
    assert_eq!(crate::i18n::text_in("connection_part_connected", "zh-CN"), "{name}\u{5728}\u{7ebf}");
    assert_eq!(crate::i18n::text_in("connection_part_reauth", "zh-CN"), "{name}\u{5f85}\u{767b}\u{5f55}");
    let whole = discord_feed(json!([]));
    let whole_badge = connection_badge(&whole.faces["discord"]).unwrap();
    assert_eq!(whole_badge.label, crate::i18n::t("connection_reauth"));
    assert!(whole_badge.actionable);

    let mut online = discord_feed(json!([{"name": "Bot", "state": "connected"}]));
    online.faces.get_mut("discord").unwrap().connection = "connected".into();
    let online_badge = connection_badge(&online.faces["discord"]).expect("connected shows a quiet badge");
    assert_eq!(online_badge.label, crate::i18n::t("connection_connected"));
    assert_eq!(online_badge.state, "connected");
    assert!(!online_badge.actionable);

    let mut errored = discord_feed(json!([]));
    errored.faces.get_mut("discord").unwrap().connection = "error".into();
    let error_badge = connection_badge(&errored.faces["discord"]).expect("error shows a badge");
    assert_eq!(error_badge.label, crate::i18n::t("connection_error"));
    assert_eq!(error_badge.state, "error");
    assert!(error_badge.actionable);

    let mut none = discord_feed(json!([]));
    none.faces.get_mut("discord").unwrap().connection.clear();
    assert!(connection_badge(&none.faces["discord"]).is_none());
    // FEN-730: Connected is quiet text; states needing the person stay badges.
    use super::ingestions::connection_badge_quiet;
    assert!(connection_badge_quiet(online_badge.state, false), "connected is plain text");
    assert!(!connection_badge_quiet(online_badge.state, true), "a failed login request is a badge");
    for state in ["reauth", "disconnected", "error"] {
        assert!(!connection_badge_quiet(state, false), "{state} stays a badge");
    }
}

/// FEN-722: integration rows show their connection status as a right-aligned
/// badge; FEN-730 then dropped the description line, so a row is a single
/// line with icon, name and badge centred on it. Tapping an actionable badge
/// requests login for the member that needs it, while tapping Connected opens
/// the integration detail.
#[gpui::test]
fn integration_rows_right_align_connection_badges_and_keep_login_tap(cx: &mut TestAppContext) {
    let (app, cx) = window_in(cx, ROWS_PROJECT);
    let list = json!({
        "ingestions": [
            {"name": "discord-bot", "title": "Bot", "builtin": false},
            {"name": "discord-dm", "title": "Personal DMs", "builtin": false},
            {"name": "linear", "title": "Linear", "builtin": false},
            {"name": "ci", "title": "Keep CI healthy", "builtin": false}
        ],
        "faces": {
            "ci": {"what": "Check failing builds"},
            "discord-bot": {"what": "Server and DMs", "connection": "connected"},
            "discord-dm": {"what": "Personal DMs", "connection": "reauth"},
            "linear": {"what": "New issues and comments", "connection": "connected"}
        },
        "integrations": [
            {
                "id": "discord",
                "title": "Discord",
                "members": ["discord-bot", "discord-dm"],
                "face": {
                    "what": "Server and DMs",
                    "connection": "reauth",
                    "connection_parts": [
                        {"name": "Bot", "state": "connected"},
                        {"name": "Personal DMs", "state": "reauth"}
                    ]
                }
            },
            {
                "id": "linear",
                "title": "Linear",
                "members": ["linear"],
                "face": {
                    "what": "New issues and comments",
                    "connection": "connected"
                }
            }
        ]
    });
    // The Integrations page reads the list again when it opens.
    test_board::set(&format!("/v1/projects/{ROWS_PROJECT}/ingestions?include_retired=1&view=summary"), list.clone());
    let feed: IngestionFeed = serde_json::from_value(list).unwrap();
    let dm_login = format!("/v1/projects/{ROWS_PROJECT}/ingestions/discord-dm/login");
    test_board::set(&dm_login, json!({"requested": true}));
    test_board::set(&format!("/v1/projects/{ROWS_PROJECT}/ingestions/linear"), json!({"status": {"name": "linear", "title": "Linear"}, "events": []}));
    cx.update(|_, cx| app.update(cx, |app, cx| {
        app.board_scope = None;
        app.ingestion_feeds.insert(ROWS_PROJECT.into(), feed);
        cx.notify();
    }));
    cx.run_until_parked();
    assert!(cx.debug_bounds("ingestion-card-integration:linear").is_none(), "Monitors contains no integration rows");
    assert!(cx.debug_bounds("ingestion-what-ci").is_some(), "routine row keeps its description");
    let routine_height = cx.debug_bounds("ingestion-card-ci").expect("routine row").size.height;
    let entry = cx.debug_bounds("side-integrations").expect("Integrations chrome entry");
    cx.simulate_click(entry.center(), Modifiers::default());
    cx.run_until_parked();

    let linear_card = cx.debug_bounds("ingestion-card-integration:linear").expect("linear integration row");
    let linear_badge = cx.debug_bounds("ingestion-connection-integration:linear").expect("connected badge on linear");
    assert!(linear_badge.left() > linear_card.center().x, "badge is right-aligned on the row");
    // FEN-730: integration rows are a single line: no description under
    // the name, and icon, name and badge share the row's vertical centre.
    assert!(cx.debug_bounds("ingestion-what-integration:linear").is_none(), "integration row has no description line");
    assert!(cx.debug_bounds("ingestion-what-integration:discord").is_none(), "integration row has no description line");
    let linear_icon = cx.debug_bounds("ingestion-icon-integration:linear").expect("linear icon");
    let row_mid = linear_card.center().y;
    for (what, bounds) in [("icon", linear_icon), ("badge", linear_badge)] {
        assert!((bounds.center().y - row_mid).abs() <= px(1.0), "{what} is vertically centred on the row");
    }
    let discord_card = cx.debug_bounds("ingestion-card-integration:discord").expect("discord integration row");
    assert!(discord_card.size.height < routine_height, "integration row is shorter than a two-line routine row");

    // Clicking the non-actionable Connected badge opens the integration detail.
    cx.simulate_click(linear_badge.center(), Modifiers::default());
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        assert_eq!(app.ingestion_modal.as_ref().map(|m| m.name.as_str()), Some("integration:linear"));
    });
    cx.update(|_, cx| app.update(cx, |app, cx| { app.close_ingestion_modal(cx); }));
    cx.run_until_parked();

    // Clicking the actionable Discord badge requests login for discord-dm without opening detail.
    app.update(cx, |app, _| app.board_scope = Some(crate::board::Scope::default()));
    let discord_badge = cx.debug_bounds("ingestion-connection-integration:discord").expect("reauth badge on discord");
    cx.simulate_click(discord_badge.center(), Modifiers::default());
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        assert!(app.ingestion_modal.is_none(), "actionable badge should not open detail");
        assert!(app.routine_login.is_none(), "login request should succeed against discord-dm");
    });
}

/// FEN-689: tapping the status asks for the login (the row's detail does
/// not open) and shows the channel; from the detail it closes the detail.
/// A failed request says so on the status and can be tapped again.
#[gpui::test]
fn tapping_connection_status_asks_for_the_login(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let login = format!("/v1/projects/{PROJECT}/ingestions/discord/login");
    cx.update(|_, cx| app.update(cx, |app, cx| {
        app.board_scope = Some(crate::board::Scope::default());
        app.ingestion_feeds.insert(PROJECT.into(), discord_feed(json!([{"name": "Bot", "state": "connected"}, {"name": "Personal DMs", "state": "reauth"}])));
        cx.notify();
    }));
    cx.run_until_parked();

    test_board::set(&login, json!({"test_error": "offline"}));
    let status = cx.debug_bounds("ingestion-connection-discord").expect("status in the row");
    cx.simulate_click(status.center(), Modifiers::default());
    cx.run_until_parked();
    cx.update(|_, cx| {
        let app = app.read(cx);
        assert!(app.ingestion_modal.is_none(), "the status's click opened the detail");
        assert!(app.routine_login.as_ref().is_some_and(|l| l.failed && l.name == "discord"), "failure not shown");
    });

    test_board::set(&login, json!({"requested": true}));
    let status = cx.debug_bounds("ingestion-connection-discord").expect("status still there");
    cx.simulate_click(status.center(), Modifiers::default());
    cx.run_until_parked();
    cx.update(|_, cx| {
        let app = app.read(cx);
        assert!(app.ingestion_modal.is_none());
        assert!(app.routine_login.is_none(), "request not finished");
        assert_eq!(app.main.project.as_deref(), Some(PROJECT), "channel not shown");
    });

    let card = cx.debug_bounds("ingestion-card-discord").unwrap();
    cx.simulate_click(point_left_of(card), Modifiers::default());
    cx.run_until_parked();
    cx.update(|_, cx| app.update(cx, |app, cx| {
        let m = app.ingestion_modal.as_mut().expect("the row opens the detail");
        m.detail = Some(crate::board::IngestionDetail {
            status: crate::board::IngestionStatus { builtin: Some(false), name: "discord".into(), title: "Discord".into(), health: "ok".into(), ..Default::default() },
            ..Default::default()
        });
        cx.notify();
    }));
    cx.run_until_parked();
    let status = cx.debug_bounds("ingestion-detail-connection").expect("status in the detail");
    cx.simulate_click(status.center(), Modifiers::default());
    cx.run_until_parked();
    cx.update(|_, cx| assert!(app.read(cx).ingestion_modal.is_none(), "detail stayed over the channel"));
}

/// A point on the row away from its status (the icon side).
fn point_left_of(bounds: gpui::Bounds<gpui::Pixels>) -> gpui::Point<gpui::Pixels> {
    gpui::point(bounds.left() + px(20.0), bounds.center().y)
}
