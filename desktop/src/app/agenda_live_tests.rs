//! FEN-470: the pane beside the channel opens on Agenda (#659): the
//! project's AGENDA.md read when the channel shows, its newest edits and
//! the threads done lately under it, and read again when the channel moves
//! (the agent edits it as it works).

use super::request_attachments::main_draft;
use super::{FennecWindow, Route, SideTab};
use crate::board::{test_board, MainChannel, MainMessage, Project, Request};
use gpui::{px, size, Entity, Modifiers, TestAppContext, VisualTestContext};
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
    window_with(cx, PROJECT, agenda("Idle CPU: 5% → under 1%"))
}

fn window_with<'a>(cx: &'a mut TestAppContext, project: &'static str, doc: serde_json::Value) -> (Entity<FennecWindow>, &'a mut VisualTestContext) {
    cx.update(gpui_base::init);
    test_board::set(&format!("/v1/projects/{project}/agenda"), doc);
    let (app, cx) = cx.add_window_view(move |window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.side_tab = Default::default();
        app.projects = vec![Project { id: project.into(), name: "Fennec".into(), key: "FEN".into(), ..Default::default() }];
        let done = |n: u64, updated: &str| Request { number: n, title: format!("Done {n}"), status: "resolved".into(), updated: updated.into(), ..Default::default() };
        app.requests.insert(project.into(), vec![done(5, "2026-12-01T10:00:00Z"), done(6, "2026-12-01T12:00:00Z")]);
        app.route = Some(Route::Project(project.into()));
        app.main.switch_channel(main_draft(project), window, cx);
        app.main.project = Some(project.into());
        app.main.polling = Some(project.into());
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

// Each test reads its own project's agenda: the test board's answers are
// shared by tests running at once.

/// FEN-482: an agenda with Direction, Dirty work and Not now but nothing in
/// Focus or Routines is shown (those two sections hidden), not the empty
/// state; the empty state is only for an agenda with nothing in it.
#[gpui::test]
fn an_agenda_without_focus_is_shown(cx: &mut TestAppContext) {
    let body = "\n# Agenda\n\n## Direction\n\n- Hand work to agents, one channel per project (FEN-298, #53)\n- Lower the cost of review (#53, #150)\n\n## Focus\n\n## Routines\n\n## Dirty work\n\n- [ ] TestOverheadUnderTenMilliseconds times out at times (FEN-471)\n\n## Not now\n\n- Keep the owner agent's model for now (#85)\n";
    let doc = json!({"id": "AGENDA", "title": "AGENDA.md", "fixed": true, "body": body,
        "changes": [{"at": "2026-12-01T15:19:00Z", "by": "owner agent", "action": "append", "section": "Dirty work", "summary": "- [ ] TestOverheadUnderTenMilliseconds", "why": "FEN-471"}]});
    let (app, cx) = window_with(cx, "fen482-no-focus", doc);
    assert!(cx.debug_bounds("agenda").is_some());
    assert!(cx.debug_bounds("agenda-empty").is_none(), "Direction has entries: not \"No agenda yet\"");
    assert!(cx.debug_bounds("agenda-changes").is_some(), "its edits are listed");
    cx.update(|_, cx| {
        let shown = super::agenda::shown_body(&app.read(cx).agenda.get("fen482-no-focus").and_then(|a| a.doc.as_ref()).unwrap().body);
        assert!(shown.contains("## Direction") && shown.contains("## Dirty work") && shown.contains("## Not now"), "{shown}");
        assert!(!shown.contains("## Focus") && !shown.contains("## Routines"), "{shown}");
    });
}

/// FEN-482 (#766): nested task lists draw as a tree. Each level steps in by
/// the same amount; every mark sits in a one-line gutter level with its
/// text's first line, inside the pane (not clipped at its left edge); and a
/// long item wraps under its own first line, not under the checkbox.
#[gpui::test]
fn nested_task_lists_draw_as_a_tree(cx: &mut TestAppContext) {
    let long = "TestOverheadUnderTenMilliseconds times out when the whole suite runs on a busy machine, because it judges by elapsed time; it should count work instead of timing it, so a loaded CI host does not fail it (FEN-471)";
    let body = format!("\n# Agenda\n\n## Direction\n\n- [ ] Hand work to agents (FEN-7)\n  - [x] One channel per project\n    - [ ] Its owner agent follows up\n  - [ ] Review costs less\n\n## Focus\n\n## Dirty work\n\n- [ ] {long}\n\n## Not now\n\n- Another model (#85)\n");
    let (_app, cx) = window_with(cx, "fen482-tree", json!({"id": "AGENDA", "title": "AGENDA.md", "fixed": true, "body": body, "changes": []}));
    // Blocks: 0 Direction, 1–4 items, 5 Dirty work, 6 the long one, 7 Not now, 8 the bullet.
    let mark = |cx: &mut VisualTestContext, s: &'static str| cx.debug_bounds(s).unwrap_or_else(|| panic!("{s} drawn"));
    let (m1, m2, m3, m4) = (mark(cx, "agenda-mark-1"), mark(cx, "agenda-mark-2"), mark(cx, "agenda-mark-3"), mark(cx, "agenda-mark-4"));
    let step = |a: gpui::Bounds<gpui::Pixels>, b: gpui::Bounds<gpui::Pixels>| f32::from(b.origin.x - a.origin.x);
    assert_eq!(step(m1, m2), 20.0, "a child steps in one level");
    assert_eq!(step(m2, m3), 20.0, "a grandchild steps in again");
    assert_eq!(step(m1, m4), 20.0, "a sibling of the child lines up with it");
    let page = mark(cx, "agenda");
    let (m6, t6, m8) = (mark(cx, "agenda-mark-6"), mark(cx, "agenda-text-6"), mark(cx, "agenda-mark-8"));
    assert!(m6.origin.x >= page.origin.x && m6.origin.x == m1.origin.x, "the checkbox is inside the pane: {m6:?} {page:?}");
    assert_eq!(m8.origin.x, m1.origin.x, "a plain bullet follows the same rule");
    for (m, t) in [(m1, mark(cx, "agenda-text-1")), (m3, mark(cx, "agenda-text-3")), (m6, t6)] {
        assert_eq!(f32::from(m.size.height), 20.0, "the mark's gutter is one line tall");
        assert_eq!(m.origin.y, t.origin.y, "the mark is level with the first line");
    }
    assert!(f32::from(t6.size.height) >= 40.0, "the long item wraps: {t6:?}");
    assert!(t6.origin.x >= m6.origin.x + m6.size.width, "its lines start right of the checkbox, all of them");
    assert!(cx.debug_bounds("agenda-mark-5").is_none(), "a heading has no mark");
}

/// FEN-482 (#775, #776): no numbers in the text; an item linked to a thread
/// opens it from anywhere on its row and is ticked once the thread is done
/// (request 6 is resolved in `window_with`); a plain list (the goals) keeps
/// its dots and gets no checkbox.
#[gpui::test]
fn thread_items_open_their_thread_and_tick_when_done(cx: &mut TestAppContext) {
    let body = "\n# Agenda\n\n## Goal\n\n- Hand work to agents (FEN-298, #53)\n\n## Now\n\n- [ ] Milestone: the side pane shows the agenda\n  - [ ] [Show the agenda as a tree](thread:FEN-6)\n  - [ ] [Load knowledge as needed](thread:FEN-9)\n";
    let (app, cx) = window_with(cx, "fen482-links", json!({"id": "AGENDA", "title": "AGENDA.md", "fixed": true, "body": body, "changes": []}));
    // Blocks: 0 Goal, 1 the goal, 2 Now, 3 milestone, 4 thread 6 (done), 5 thread 9.
    assert!(cx.debug_bounds("agenda-mark-1").is_some() && cx.debug_bounds("agenda-ticked-1").is_none());
    assert!(cx.debug_bounds("agenda-ticked-4").is_some(), "thread 6 is done: its item is ticked");
    assert!(cx.debug_bounds("agenda-ticked-5").is_none(), "thread 9 is not");
    assert!(cx.debug_bounds("agenda-ticked-3").is_none());
    let row = cx.debug_bounds("agenda-item-4").expect("thread 6's row");
    let far_right = gpui::point(row.origin.x + row.size.width - px(4.0), row.center().y);
    cx.simulate_click(far_right, Modifiers::default());
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        assert_eq!(app.session_modal.as_ref().and_then(|m| m.thread.clone()), Some(("fen482-links".to_owned(), 6)));
    });
}
