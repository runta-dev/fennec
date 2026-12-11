//! FEN-926: the Wakeups (Activities) tab in the project right pane.

use super::request_attachments::main_draft;
use super::{FennecWindow, Route, SideTab};
use crate::board::{MainChannel, MainMessage, Project, WakeupsFeed};
use gpui::{px, size, TestAppContext};
use serde_json::json;

const PROJECT: &str = "fen926-wakeups";

#[gpui::test]
fn wakeups_tab_renders_heatmap_and_timeline(cx: &mut TestAppContext) {
    cx.update(gpui_base::init);
    let feed: WakeupsFeed = serde_json::from_value(json!({
        "days": 7,
        "total": 4,
        "max_hour": 3,
        "tz_offset": 480,
        "heatmap": [
            {"date": "2026-12-04", "hours": [
                {"count": 0}, {"count": 0}, {"count": 0}, {"count": 0},
                {"count": 0}, {"count": 0}, {"count": 0}, {"count": 0},
                {"count": 0}, {"count": 0}, {"count": 0}, {"count": 0},
                {"count": 0}, {"count": 0}, {"count": 0}, {"count": 0},
                {"count": 0}, {"count": 0}, {"count": 0}, {"count": 0},
                {"count": 1, "causes": {"monitor": 1}},
                {"count": 3, "causes": {"person": 2, "thread": 1}},
                {"count": 0}, {"count": 0}
            ]}
        ],
        "events": [
            {
                "id": "w-1",
                "at": "2026-12-04T13:30:00Z",
                "causes": ["person"],
                "summary": "Answered your message #4137 · Filed FEN-926",
                "threads": [{"ref": "FEN-926", "number": 926, "title": "Wakeups"}],
                "messages": [4137],
                "outcome": "ok"
            }
        ],
        "has_more": false
    }))
    .unwrap();

    let (_app, cx) = cx.add_window_view(move |window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.projects = vec![Project {
            id: PROJECT.into(),
            name: "Fennec".into(),
            key: "FEN".into(),
            ..Default::default()
        }];
        app.route = Some(Route::Project(PROJECT.into()));
        app.main.switch_channel(main_draft(PROJECT), window, cx);
        app.main.project = Some(PROJECT.into());
        app.main.polling = Some(PROJECT.into());
        app.side_tab = SideTab::Wakeups;
        app.wakeups_feeds.insert(PROJECT.into(), feed);
        app.show_main(
            MainChannel {
                messages: vec![MainMessage {
                    id: 1,
                    author: "jordanlee".into(),
                    at: "2026-12-04T13:30:00Z".into(),
                    body: "Hello".into(),
                    ..Default::default()
                }],
                handled: Some(1),
                next: 2,
                ..Default::default()
            },
            false,
            cx,
        );
        app
    });
    cx.simulate_resize(size(px(1200.0), px(800.0)));
    cx.run_until_parked();

    assert!(cx.debug_bounds("tab-wakeups").is_some(), "Wakeups tab is visible");
    assert!(cx.debug_bounds("tab-monitors").is_some(), "Monitors is a tab of its own (FEN-1322)");
    assert!(cx.debug_bounds("monitors").is_none(), "no monitors under Activities");
    assert!(cx.debug_bounds("wakeups-heatmap").is_some(), "Wakeups heatmap renders");
    assert!(cx.debug_bounds("wakeups-timeline").is_some(), "Wakeups timeline renders");
    assert!(cx.debug_bounds("wake-cell-0-5").is_some(), "Four-hour heatmap cells render");
}

#[gpui::test]
fn wakeups_tab_empty_state(cx: &mut TestAppContext) {
    cx.update(gpui_base::init);
    let feed: WakeupsFeed = serde_json::from_value(json!({
        "days": 30,
        "total": 0,
        "total_24h": 0,
        "max_hour": 0,
        "tz_offset": 480,
        "heatmap": [{"date": "2026-12-06", "hours": [{"count": 0}]}],
        "events": [],
        "next_before": "",
        "has_more": false
    }))
    .unwrap();

    let (_app, cx) = cx.add_window_view(move |window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.projects = vec![Project {
            id: PROJECT.into(),
            name: "Fennec".into(),
            key: "FEN".into(),
            ..Default::default()
        }];
        app.route = Some(Route::Project(PROJECT.into()));
        app.main.switch_channel(main_draft(PROJECT), window, cx);
        app.main.project = Some(PROJECT.into());
        app.main.polling = Some(PROJECT.into());
        app.side_tab = SideTab::Wakeups;
        app.wakeups_feeds.insert(PROJECT.into(), feed);
        // FEN-1121: active threads sit above the timeline, so the empty state
        // needs the thread list read (and empty) too.
        app.requests.insert(PROJECT.into(), Vec::new());
        app
    });
    cx.simulate_resize(size(px(1200.0), px(800.0)));
    cx.run_until_parked();

    assert!(cx.debug_bounds("wakeups-empty").is_some(), "Empty Activities tab shows unified empty state");
    assert!(cx.debug_bounds("wakeups-heatmap").is_none(), "Empty Activities tab hides redundant 0-activity heatmap");
}
