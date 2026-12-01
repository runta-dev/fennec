//! FEN-470: the pane beside the channel opens on Agenda (#659): the
//! project's AGENDA.md read when the channel shows, its newest edits and
//! the threads done lately under it, and read again when the channel moves
//! (the agent edits it as it works).

use super::request_attachments::main_draft;
use super::{FennecWindow, Route, SideTab};
use crate::board::{test_board, MainChannel, MainMessage, Project, Request};
use gpui::{px, size, Entity, TestAppContext, VisualTestContext};
use serde_json::json;

const PROJECT: &str = "fen470-agenda";

fn agenda(focus: &str) -> serde_json::Value {
    json!({"id": "AGENDA", "title": "AGENDA.md", "fixed": true,
        "body": format!("\n# Agenda\n\n## Direction\n\n- Hand work to agents (FEN-7)\n\n## Focus\n\n- {focus}\n\n## Routines\n\n## Dirty work\n\n## Not now\n"),
        "changes": [{"at": "2026-12-01T14:41:00Z", "by": "owner agent", "action": "append", "section": "Focus", "summary": format!("- {focus}"), "why": "#652"}]})
}

fn message(id: u64) -> MainMessage {
    MainMessage { id, agent: true, author: "owner agent".into(), at: "2026-12-01T14:50:00Z".into(), body: format!("Message {id}"), ..Default::default() }
}

fn window(cx: &mut TestAppContext) -> (Entity<FennecWindow>, &mut VisualTestContext) {
    window_with(cx, agenda("Idle CPU: 5% → under 1%"))
}

fn window_with(cx: &mut TestAppContext, doc: serde_json::Value) -> (Entity<FennecWindow>, &mut VisualTestContext) {
    cx.update(gpui_base::init);
    test_board::set(&format!("/v1/projects/{PROJECT}/agenda"), doc);
    let (app, cx) = cx.add_window_view(|window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.side_tab = Default::default();
        app.projects = vec![Project { id: PROJECT.into(), name: "Fennec".into(), key: "FEN".into(), ..Default::default() }];
        let done = |n: u64, updated: &str| Request { number: n, title: format!("Done {n}"), status: "resolved".into(), updated: updated.into(), ..Default::default() };
        app.requests.insert(PROJECT.into(), vec![done(5, "2026-12-01T10:00:00Z"), done(6, "2026-12-01T12:00:00Z")]);
        app.route = Some(Route::Project(PROJECT.into()));
        app.main.switch_channel(main_draft(PROJECT), window, cx);
        app.main.project = Some(PROJECT.into());
        app.main.polling = Some(PROJECT.into());
        app.show_main(MainChannel { messages: vec![message(1)], handled: Some(1), next: 2, ..Default::default() }, false, cx);
        app
    });
    cx.simulate_resize(size(px(1200.0), px(800.0)));
    cx.run_until_parked();
    (app, cx)
}

#[gpui::test]
fn the_pane_opens_on_the_agenda_and_follows_the_channel(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    cx.update(|_, cx| assert_eq!(app.read(cx).side_tab, SideTab::Agenda, "Agenda is the pane's main view"));
    assert!(cx.debug_bounds("tab-agenda").is_some());
    assert!(cx.debug_bounds("agenda").is_some(), "the agenda is read when the channel shows");
    assert!(cx.debug_bounds("agenda-changes").is_some(), "its edits are listed");
    assert!(cx.debug_bounds("agenda-done-6").is_some() && cx.debug_bounds("agenda-done-5").is_some(), "the threads done lately");

    // The agent changes the focus and says so in the channel: read again.
    test_board::set(&format!("/v1/projects/{PROJECT}/agenda"), agenda("Send latency: under 200 ms"));
    let read: MainChannel = serde_json::from_value(json!({"messages": [{"id": 2, "agent": true, "author": "owner agent",
        "at": "2026-12-01T14:55:00Z", "body": "Focus changed"}], "handled": 1, "next": 3})).unwrap();
    cx.update(|_, cx| app.update(cx, |app, cx| app.show_main(read, true, cx)));
    cx.run_until_parked();
    cx.update(|_, cx| {
        let body = app.read(cx).agenda.get(PROJECT).and_then(|a| a.doc.as_ref()).map(|d| d.body.clone()).unwrap_or_default();
        assert!(body.contains("Send latency"), "{body}");
    });
}

/// FEN-482: an agenda with Direction, Dirty work and Not now but nothing in
/// Focus or Routines is shown (those two sections hidden), not the empty
/// state; the empty state is only for an agenda with nothing in it.
#[gpui::test]
fn an_agenda_without_focus_is_shown(cx: &mut TestAppContext) {
    let body = "\n# Agenda\n\n## Direction\n\n- Hand work to agents, one channel per project (FEN-298, #53)\n- Lower the cost of review (#53, #150)\n\n## Focus\n\n## Routines\n\n## Dirty work\n\n- [ ] TestOverheadUnderTenMilliseconds times out at times (FEN-471)\n\n## Not now\n\n- Keep the owner agent's model for now (#85)\n";
    let doc = json!({"id": "AGENDA", "title": "AGENDA.md", "fixed": true, "body": body,
        "changes": [{"at": "2026-12-01T15:19:00Z", "by": "owner agent", "action": "append", "section": "Dirty work", "summary": "- [ ] TestOverheadUnderTenMilliseconds", "why": "FEN-471"}]});
    let (app, cx) = window_with(cx, doc);
    assert!(cx.debug_bounds("agenda").is_some());
    assert!(cx.debug_bounds("agenda-empty").is_none(), "Direction has entries: not \"No agenda yet\"");
    assert!(cx.debug_bounds("agenda-changes").is_some(), "its edits are listed");
    cx.update(|_, cx| {
        let shown = super::agenda::shown_body(&app.read(cx).agenda.get(PROJECT).and_then(|a| a.doc.as_ref()).unwrap().body);
        assert!(shown.contains("## Direction") && shown.contains("## Dirty work") && shown.contains("## Not now"), "{shown}");
        assert!(!shown.contains("## Focus") && !shown.contains("## Routines"), "{shown}");
    });
}
