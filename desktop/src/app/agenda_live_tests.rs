//! FEN-470: the pane's Agenda tab (#659): the project's AGENDA.md read when
//! the channel shows, and read again when the channel moves (the agent edits
//! it as it works). Nothing under it (#782). Since FEN-489 the pane opens on
//! Sessions; these tests pick Agenda.

use super::request_attachments::main_draft;
use super::{FennecWindow, Route, SideTab};
use crate::board::{test_board, MainChannel, MainMessage, Project, Request};
use gpui::{point, px, size, Entity, Modifiers, TestAppContext, VisualTestContext};
use serde_json::json;

const PROJECT: &str = "fen470-agenda";

#[gpui::test]
fn okr_tree_nests_initiatives_threads_shipped_unlinked_and_backlog(cx: &mut TestAppContext) {
    let body = "\
## OKR
- [ ] O1 Reliable work
  - [ ] KR1 Rescues: 3 → 1
  - [x] KR2 Recovery verified
## Working
- [ ] [O1·KR1] Retry work
  - [ ] Implement retry (FEN-6)
- [ ] Orphan initiative
  - [ ] Track orphan work (FEN-5)
## Next
- [ ] [O1·KR1] Add monitor
## Backlog
- [ ] [O1·KR2] Later polish
## Shipped
- [x] [O1·KR1] First recovery fix
  - [x] Shipped thread (FEN-6)
";
    let (app, cx) = window_with(cx, "fen866-okr", json!({"id":"AGENDA", "body":body,
        "sections":[{"title":"OKR", "role":"now", "body":"", "objectives":[{
            "id":"O1", "title":"Reliable work", "results":[
                {"id":"O1·KR1", "title":"Rescues", "line":"KR1 Rescues: 3 → 1", "current":"3", "target":"1", "progress":0.5, "done":false},
                {"id":"O1·KR2", "title":"Recovery verified", "line":"KR2 Recovery verified", "done":true}
            ]
        }]}]}));
    assert!(cx.debug_bounds("agenda-okr-tree").is_some(), "nested OKR tree renders");
    let obj = cx.debug_bounds("agenda-objective-O1").expect("objective O1 visible");
    assert!(cx.debug_bounds("agenda-objective-grip-O1").is_some(), "objective O1 has drag grip");
    // Clicking an objective header does not collapse its KRs.
    cx.simulate_click(obj.center(), Modifiers::default());
    cx.run_until_parked();
    let kr1 = cx.debug_bounds("agenda-kr-O1·KR1").expect("KR1 stays visible under O1");
    let kr2 = cx.debug_bounds("agenda-kr-O1·KR2").expect("KR2 visible under O1");
    assert!(cx.debug_bounds("agenda-kr-done-O1·KR2").is_some(), "done KR shows check");
    assert!(obj.top() < kr1.top() && kr1.top() < kr2.top());
    // Initiatives under KR1 start folded until KR1 is clicked.
    assert!(cx.debug_bounds("agenda-init-5").is_none(), "initiatives start folded under KR");
    // Unlinked group is visible so unmatched items are never dropped.
    assert!(cx.debug_bounds("agenda-unlinked").is_some(), "unlinked group visible");
    // Backlog footer starts collapsed as a one-liner.
    assert!(cx.debug_bounds("agenda-backlog-toggle").is_some(), "backlog one-liner");
    assert!(cx.debug_bounds("agenda-backlog-12").is_none(), "backlog items start collapsed");

    // Expand KR1 to reveal its Working, Next, and Shipped fold.
    cx.simulate_click(kr1.center(), Modifiers::default());
    cx.run_until_parked();
    let init = cx.debug_bounds("agenda-init-5").expect("Working initiative under KR1");
    let next_init = cx.debug_bounds("agenda-init-10").expect("Next initiative under KR1");
    let shipped_fold = cx.debug_bounds("agenda-shipped-O1·KR1").expect("Shipped fold under KR1");
    assert!(init.top() < next_init.top() && next_init.top() < shipped_fold.top());
    assert!(cx.debug_bounds("agenda-item-6").is_none(), "threads start folded under initiative");

    // Expand initiative to reveal its second-level thread FEN-6 and click to open it.
    cx.simulate_click(init.center(), Modifiers::default());
    cx.run_until_parked();
    let thread_ref = cx.debug_bounds("agenda-ref-6").expect("FEN-6 ref visible");

    // Expand the backlog one-liner. Its place is read again: the expanded
    // KR and initiative pushed it down, and the thread opened below covers
    // the panel (FEN-828).
    let backlog_toggle = cx.debug_bounds("agenda-backlog-toggle").expect("backlog one-liner");
    cx.simulate_click(backlog_toggle.center(), Modifiers::default());
    cx.run_until_parked();
    assert!(cx.debug_bounds("agenda-backlog-12").is_some(), "backlog item visible after expand");

    cx.simulate_click(thread_ref.center(), Modifiers::default());
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        assert_eq!(app.session_modal.as_ref().and_then(|m| m.thread.clone()), Some(("fen866-okr".to_owned(), 6)));
    });
}

#[gpui::test]
fn legacy_headings_render_in_roadmap_order_with_archive_on_shipped(cx: &mut TestAppContext) {
    let body = "\n# Agenda\n\n## 目标\n\n- Keep things fast\n\n## 最近完成\n\n- [x] Shipped item\n\n## 现在\n\n- [ ] Current priority\n\n## 进行中\n\n- [ ] Agent-driven work\n\n## 后续里程碑\n\n- [ ] Legacy milestone\n\n## 以后\n\n- Deferred idea\n";
    let (_, cx) = window_with(cx, "fen557-order", json!({"id": "AGENDA", "title": "AGENDA.md", "fixed": true, "body": body}));
    // Blocks: 0 Goal, 1 item, 2 Done, 3 item, 4 Now, 5 item, 6 Working, 7 item, 8 Next, 9 item, 10 Later, 11 item.
    let goal = cx.debug_bounds("agenda-heading-0").expect("goal heading");
    let now = cx.debug_bounds("agenda-heading-4").expect("now heading");
    let working = cx.debug_bounds("agenda-heading-6").expect("working heading");
    let next = cx.debug_bounds("agenda-heading-8").expect("next heading");
    let later = cx.debug_bounds("agenda-heading-10").expect("later heading");
    let done = cx.debug_bounds("agenda-heading-2").expect("done heading");
    let archive = cx.debug_bounds("agenda-archive").expect("archive button on Shipped");
    assert!(now.origin.y < goal.origin.y, "OKR before legacy objective drafts");
    assert!(now.origin.y < working.origin.y, "Priorities before Working");
    assert!(working.origin.y < next.origin.y, "Working before Next");
    assert!(next.origin.y < later.origin.y, "Next before Backlog");
    assert!(later.origin.y < done.origin.y, "Backlog before Shipped");
    assert!(archive.center().y >= done.top() && archive.center().y <= done.bottom(), "archive button sits on Shipped heading");
}

#[gpui::test]
fn archive_button_clears_only_after_confirmation(cx: &mut TestAppContext) {
    let project = "fen528-archive";
    let before = json!({"id":"AGENDA", "body":"## Recently done\n\n- [x] Shipped\n\n## Now\n\n- [ ] Keep working\n"});
    let after = json!({"id":"AGENDA", "body":"## Recently done\n\n## Now\n\n- [ ] Keep working\n"});
    let (app, cx) = window_with(cx, project, before);
    let button = cx.debug_bounds("agenda-archive").expect("archive button");
    assert_eq!(button.size.width, button.size.height);
    test_board::set(&format!("/v1/projects/{project}/agenda/archive"), json!({"test_error":"offline"}));
    cx.simulate_click(button.center(), Modifiers::default());
    cx.run_until_parked();
    cx.update(|_, cx| assert!(app.read(cx).agenda.get(project).unwrap().doc.as_ref().unwrap().body.contains("Shipped")));
    assert!(cx.debug_bounds("agenda-archive").is_some());
    test_board::set(&format!("/v1/projects/{project}/agenda/archive"), after.clone());
    test_board::set(&format!("/v1/projects/{project}/agenda"), after);
    let button = cx.debug_bounds("agenda-archive").unwrap();
    cx.simulate_click(button.center(), Modifiers::default());
    cx.run_until_parked();
    cx.executor().advance_clock(std::time::Duration::from_millis(250));
    cx.run_until_parked();
    cx.update(|_, cx| {
        let body = &app.read(cx).agenda.get(project).unwrap().doc.as_ref().unwrap().body;
        assert!(!body.contains("Shipped"));
        assert!(body.contains("Keep working"));
        assert!(body.contains("## Recently done"));
    });
    assert!(cx.debug_bounds("agenda-archive").is_none());
}

fn agenda(focus: &str) -> serde_json::Value {
    json!({"id": "AGENDA", "title": "AGENDA.md", "fixed": true,
        "body": format!("\n# Agenda\n\n## Direction\n\n- Hand work to agents (FEN-7)\n\n## Focus\n\n- {focus}\n\n## Routines\n\n## Dirty work\n\n## Not now\n")})
}

fn message(id: u64) -> MainMessage {
    MainMessage { id, agent: true, author: "owner agent".into(), at: "2026-12-01T14:50:00Z".into(), body: format!("Message {id}"), ..Default::default() }
}

fn window(cx: &mut TestAppContext) -> (Entity<FennecWindow>, &mut VisualTestContext) {
    window_with(cx, PROJECT, agenda("Idle CPU: 5% → under 1%"))
}

pub(super) fn window_with<'a>(cx: &'a mut TestAppContext, project: &'static str, doc: serde_json::Value) -> (Entity<FennecWindow>, &'a mut VisualTestContext) {
    cx.update(gpui_base::init);
    test_board::set(&format!("/v1/projects/{project}/agenda"), doc);
    let (app, cx) = cx.add_window_view(move |window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.side_tab = SideTab::Agenda;
        app.projects = vec![Project { id: project.into(), name: "Fennec".into(), key: "FEN".into(), ..Default::default() }];
        let now = chrono::Utc::now();
        let done = |n: u64, updated: chrono::DateTime<chrono::Utc>| Request {
            number: n,
            title: format!("Done {n}"),
            status: "resolved".into(),
            updated: updated.to_rfc3339(),
            ..Default::default()
        };
        app.requests.insert(
            project.into(),
            vec![
                done(5, now - chrono::Duration::days(2) - chrono::Duration::hours(2)),
                done(6, now - chrono::Duration::days(2)),
            ],
        );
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
fn the_agenda_tab_follows_the_channel(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    cx.update(|_, cx| assert_eq!(app.read(cx).side_tab, SideTab::Agenda));
    assert!(cx.debug_bounds("tab-agenda").is_some());
    assert!(cx.debug_bounds("agenda").is_some(), "the agenda is read when the channel shows");
    // #782: no list of threads done lately and no edit log under it.
    assert!(cx.debug_bounds("agenda-done").is_none() && cx.debug_bounds("agenda-changes").is_none());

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

fn open_fold(cx: &mut VisualTestContext, selector: &'static str) {
    let fold = cx.debug_bounds(selector).unwrap_or_else(|| panic!("{selector} drawn"));
    cx.simulate_click(fold.center(), Modifiers::default());
    cx.run_until_parked();
}

#[gpui::test]
fn agenda_events_are_hidden_in_history_and_live_updates(cx: &mut TestAppContext) {
    let (app, cx) = window_with(cx, "fen494-hidden", agenda("Current agenda"));
    for live in [false, true] {
        let read: MainChannel = serde_json::from_value(json!({"messages": [
            {"id": 2, "author": "agenda", "system": true, "body": "Agenda updated"},
            {"id": 3, "author": "agenda", "system": true, "body": "Agenda updated"},
            {"id": 4, "author": "system", "system": true, "body": "Agenda updated", "event": {"number": 0, "state": "agenda_updated"}},
            {"id": 5, "author": "system", "system": true, "body": "Thread ended", "event": {"number": 7, "title": "Real thread", "status": "done"}}
        ], "next": 6})).unwrap();
        cx.update(|_, cx| app.update(cx, |app, cx| app.show_main(read, live, cx)));
        cx.run_until_parked();
        for selector in ["main-event-2", "main-event-3", "main-event-4"] {
            assert!(cx.debug_bounds(selector).is_none());
        }
        assert!(cx.debug_bounds("main-event-5").is_some(), "thread events remain visible");
        assert!(cx.debug_bounds("agenda").is_some(), "agenda remains available");
    }
}

// Each test reads its own project's agenda: the test board's answers are
// shared by tests running at once.

/// FEN-482: an agenda with Direction, Dirty work and Not now but nothing in
/// Focus or Routines is shown (those two sections hidden), not the empty
/// state; the empty state is only for an agenda with nothing in it.
#[gpui::test]
fn an_agenda_without_focus_is_shown(cx: &mut TestAppContext) {
    let body = "\n# Agenda\n\n## Direction\n\n- Hand work to agents, one channel per project (FEN-298, #53)\n- Lower the cost of review (#53, #150)\n\n## Focus\n\n## Routines\n\n## Dirty work\n\n- [ ] TestOverheadUnderTenMilliseconds times out at times (FEN-471)\n\n## Not now\n\n- Keep the owner agent's model for now (#85)\n";
    let doc = json!({"id": "AGENDA", "title": "AGENDA.md", "fixed": true, "body": body});
    let (app, cx) = window_with(cx, "fen482-no-focus", doc);
    assert!(cx.debug_bounds("agenda").is_some());
    assert!(cx.debug_bounds("agenda-empty").is_none(), "Direction has entries: not \"No agenda yet\"");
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
    let (_app, cx) = window_with(cx, "fen482-tree", json!({"id": "AGENDA", "title": "AGENDA.md", "fixed": true, "body": body}));
    // Blocks: 0 Direction, 1–4 items, 5 Dirty work, 6 the long one, 7 Not now, 8 the bullet.
    // #786: the sub-items are folded until item 1 is opened.
    assert!(cx.debug_bounds("agenda-mark-2").is_none(), "folded by default");
    open_fold(cx, "agenda-fold-1");
    let mark = |cx: &mut VisualTestContext, s: &'static str| cx.debug_bounds(s).unwrap_or_else(|| panic!("{s} drawn"));
    let (m1, m2, m3, m4) = (mark(cx, "agenda-mark-1"), mark(cx, "agenda-mark-2"), mark(cx, "agenda-mark-3"), mark(cx, "agenda-mark-4"));
    let step = |a: gpui::Bounds<gpui::Pixels>, b: gpui::Bounds<gpui::Pixels>| f32::from(b.origin.x - a.origin.x);
    assert_eq!(step(m1, m2), 22.0, "a child steps in one level");
    assert_eq!(step(m2, m3), 22.0, "a grandchild steps in again");
    assert_eq!(step(m1, m4), 22.0, "a sibling of the child lines up with it");
    assert_eq!(m2.origin.x, mark(cx, "agenda-text-1").origin.x, "a child's checkbox starts under its parent's text");
    let page = mark(cx, "agenda");
    let (m6, t6, m8) = (mark(cx, "agenda-mark-6"), mark(cx, "agenda-text-6"), mark(cx, "agenda-mark-8"));
    let fold = mark(cx, "agenda-fold-1");
    assert!(fold.origin.x >= page.origin.x && m6.origin.x >= page.origin.x, "nothing is clipped at the pane's edge: {m6:?} {page:?}");
    assert_eq!(f32::from(m1.origin.x - m6.origin.x), 28.0, "a section that folds keeps a column for the control");
    assert_eq!(fold.size.width, fold.size.height, "the control is square (#794)");
    assert_eq!(fold.origin.y, mark(cx, "agenda-text-1").origin.y, "and one line tall, level with the text");
    assert_eq!(m8.origin.x, m6.origin.x, "a plain bullet follows the same rule");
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
    let (app, cx) = window_with(cx, "fen482-links", json!({"id": "AGENDA", "title": "AGENDA.md", "fixed": true, "body": body}));
    // Blocks: 0 Goal, 1 the goal, 2 Now, 3 milestone, 4 thread 6 (done), 5 thread 9.
    open_fold(cx, "agenda-fold-3");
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

/// FEN-482 (#786): sub-items are folded by default. Only a top-level item
/// with sub-items has the control; it opens and folds them, the opened
/// ones are kept with the window's saved state, and the click doesn't
/// open the row's thread.
#[gpui::test]
fn sub_items_are_folded_until_opened(cx: &mut TestAppContext) {
    let body = "\n# Agenda\n\n## Now\n\n- [ ] [Milestone: the side pane](thread:FEN-6)\n  - [ ] Agenda as a tree\n    - [ ] Fold the sub-items\n  - [x] Hide the numbers\n- [ ] Idle CPU near 0\n";
    let (app, cx) = window_with(cx, "fen482-fold", json!({"id": "AGENDA", "title": "AGENDA.md", "fixed": true, "body": body}));
    // Blocks: 0 Now, 1 milestone, 2 sub, 3 sub-sub, 4 sub, 5 lone item.
    assert!(cx.debug_bounds("agenda-fold-1").is_some(), "the milestone folds");
    assert!(cx.debug_bounds("agenda-fold-5").is_none(), "a lone item has no control");
    for s in ["agenda-item-2", "agenda-item-3", "agenda-item-4"] {
        assert!(cx.debug_bounds(s).is_none(), "{s} folded");
    }
    open_fold(cx, "agenda-fold-1");
    for s in ["agenda-item-2", "agenda-item-3", "agenda-item-4"] {
        assert!(cx.debug_bounds(s).is_some(), "{s} shown once opened");
    }
    app.read_with(cx, |app, _| {
        assert!(app.session_modal.is_none(), "the control doesn't open the thread");
        let open = app.agenda_open.get("fen482-fold").cloned().unwrap_or_default();
        assert_eq!(open.into_iter().collect::<Vec<_>>(), vec![super::agenda::fold_key("Now", "Milestone: the side pane")]);
    });
    open_fold(cx, "agenda-fold-1");
    assert!(cx.debug_bounds("agenda-item-2").is_none(), "folded again");
    app.read_with(cx, |app, _| assert!(app.agenda_open.get("fen482-fold").is_none_or(|o| o.is_empty())));
}

/// FEN-482 (#790): a sub-item shows its thread's number at the end of its
/// row (from "(FEN-n)" at the end of its line), muted; the number or the
/// row opens the thread, and a done thread ticks it. A top-level item shows
/// no number, though its row still opens its thread.
#[gpui::test]
fn sub_items_show_their_thread_number(cx: &mut TestAppContext) {
    let body = "\n# Agenda\n\n## Goal\n\n- Hand work to agents\n\n## Recently done\n\n- [x] The channel is accurate (FEN-9)\n  - [ ] Event lines follow the thread (FEN-6, #757)\n  - [ ] Buttons match Mark done (FEN-5)\n";
    let (app, cx) = window_with(cx, "fen482-refs", json!({"id": "AGENDA", "title": "AGENDA.md", "fixed": true, "body": body}));
    // Blocks: 0 Goal, 1 goal, 2 Recently done, 3 parent, 4 thread 6, 5 thread 5.
    assert!(cx.debug_bounds("agenda-ref-3").is_none(), "no number on a top-level item");
    open_fold(cx, "agenda-fold-3");
    let (row, number) = (cx.debug_bounds("agenda-item-4").expect("row"), cx.debug_bounds("agenda-ref-4").expect("FEN-6 shown"));
    assert!(cx.debug_bounds("agenda-ref-5").is_some());
    // #796: a sub-item that opens a thread keeps its indent.
    let parent_text = cx.debug_bounds("agenda-text-3").expect("parent");
    assert_eq!(cx.debug_bounds("agenda-mark-4").unwrap().origin.x, parent_text.origin.x, "indented under its parent's text");
    assert_eq!(cx.debug_bounds("agenda-mark-5").unwrap().origin.x, parent_text.origin.x);
    assert!(number.right() <= row.right() && number.left() > cx.debug_bounds("agenda-text-4").unwrap().left(), "at the row's end");
    assert!(cx.debug_bounds("agenda-ticked-4").is_some() && cx.debug_bounds("agenda-ticked-5").is_some(), "threads 6 and 5 are done");
    cx.simulate_click(number.center(), Modifiers::default());
    cx.run_until_parked();
    app.read_with(cx, |app, _| assert_eq!(app.session_modal.as_ref().and_then(|m| m.thread.clone()), Some(("fen482-refs".to_owned(), 6))));
}

/// FEN-492 (#847): every row with a time ends with it, right of its thread
/// number: a top-level item the newest of its threads', a thread's row its
/// thread's, a row without a thread when its line last changed; a row with
/// none shows nothing.
#[gpui::test]
fn rows_end_with_how_long_ago(cx: &mut TestAppContext) {
    let body = "\n# Agenda\n\n## Recently done\n\n- [x] The channel is accurate\n  - [x] Event lines follow the thread (FEN-6)\n  - [x] Buttons match Mark done (FEN-5)\n- [ ] No time anywhere\n";
    let (_, cx) = window_with(cx, "fen492-times", json!({"id": "AGENDA", "title": "AGENDA.md", "fixed": true, "body": body,
        "line_times": {"The channel is accurate": "2026-11-01T00:00:00Z"}}));
    // Blocks: 0 Recently done, 1 parent, 2 thread 6, 3 thread 5, 4 no time.
    assert!(cx.debug_bounds("agenda-time-1").is_some(), "the parent shows its threads' newest time");
    assert!(cx.debug_bounds("agenda-time-4").is_none(), "nothing without a time");
    open_fold(cx, "agenda-fold-1");
    let (row, number, time) = (
        cx.debug_bounds("agenda-item-2").expect("row"),
        cx.debug_bounds("agenda-ref-2").expect("FEN-6"),
        cx.debug_bounds("agenda-time-2").expect("thread 6's time"),
    );
    assert!(time.left() >= number.right() && time.right() <= row.right(), "after the number, at the row's end");
    assert!(cx.debug_bounds("agenda-time-3").is_some());
}

#[gpui::test]
fn narrow_rows_keep_text_and_metadata_readable(cx: &mut TestAppContext) {
    let body = "\n# Agenda\n\n## Now\n\n- [ ] Keep the agenda readable\n  - [x] Event lines follow the request and remain readable in a narrow sidebar (FEN-6)\n  - [x] 议程文字在窄侧栏里保持可读，编号与相对时间完整显示 (FEN-5)\n";
    let (_, cx) = window_with(cx, "fen496-layout", json!({"id": "AGENDA", "body": body}));
    open_fold(cx, "agenda-fold-1");
    // At 1200px the nested sub-item content box is ~168.5px (below the 180px
    // preferred body basis), so metadata wraps cleanly below the text. At
    // 1800px it is ~369px, leaving clear room for the 180px body basis plus
    // "FEN-6" and "2 days ago" inline (1600px sits at ~302.5px, just 3.5px
    // shy of keeping "2 days ago" inline).
    for width in [1200.0, 1800.0, 1200.0] {
        cx.simulate_resize(size(px(width), px(1000.0)));
        cx.run_until_parked();
        for (row, text, number, time) in [
            ("agenda-item-2", "agenda-text-2", "agenda-ref-2", "agenda-time-2"),
            ("agenda-item-3", "agenda-text-3", "agenda-ref-3", "agenda-time-3"),
        ] {
            let row = cx.debug_bounds(row).unwrap();
            let text = cx.debug_bounds(text).unwrap();
            let number = cx.debug_bounds(number).unwrap();
            let time = cx.debug_bounds(time).unwrap();
            assert!(text.size.width >= px(150.0), "body squeezed at {width}: {text:?}");
            assert!(number.left() >= text.left() && time.right() <= row.right(), "metadata stays inside the row");
            assert_eq!(number.top(), time.top(), "number and time share a line");
            assert!(time.left() >= number.right(), "metadata does not overlap");
            if width == 1200.0 {
                assert!(number.top() >= text.bottom(), "narrow metadata follows the body");
            } else {
                assert_eq!(number.top(), text.top(), "wide rows keep metadata inline");
            }
        }
    }
}

/// FEN-482 (#791): the pane's tabs stay put; only the agenda under them
/// scrolls.
#[gpui::test]
fn only_the_content_scrolls(cx: &mut TestAppContext) {
    let items: String = (1..=60).map(|n| format!("- Goal number {n}\n")).collect();
    let body = format!("\n# Agenda\n\n## Goal\n\n{items}");
    let (app, cx) = window_with(cx, "fen482-scroll", json!({"id": "AGENDA", "title": "AGENDA.md", "fixed": true, "body": body}));
    let (head, doc) = (cx.debug_bounds("side-head").expect("tabs"), cx.debug_bounds("agenda").expect("agenda"));
    let pane = cx.debug_bounds("side-scroll").expect("the scrolled part");
    let tab = cx.debug_bounds("tab-agenda").expect("Roadmap tab");
    assert_eq!(head.bottom(), pane.top(), "the fixed gap is above the scrolled part");
    assert_eq!(tab.bottom() + px(super::SIDE_LIST_TOP), head.bottom());
    assert_eq!(doc.top(), pane.top(), "the document has no scrolling top gap of its own");
    app.update(cx, |app, cx| {
        app.list_scroll.set_offset(point(px(0.0), px(-300.0)));
        cx.notify();
    });
    cx.run_until_parked();
    assert_eq!(cx.debug_bounds("side-head").unwrap(), head, "the tabs and their bottom gap didn't move");
    assert_eq!(cx.debug_bounds("side-scroll").unwrap(), pane, "the scroll viewport stays below the gap");
    assert_eq!(cx.debug_bounds("agenda").unwrap().top(), doc.top() - px(300.0), "the agenda did");
}

/// FEN-630: unchecked items linked to a running thread show the activity
/// spinner aligned with sibling checkboxes, non-running states keep their
/// checkbox, checked items stay ticked, and live thread status changes update
/// without a manual refresh.
#[gpui::test]
fn running_thread_items_show_spinner_and_update_live(cx: &mut TestAppContext) {
    let project = "fen630-spinner";
    let body = "\n# Agenda\n\n## Priorities\n\n- [ ] Ship login\n  - [ ] Fix iOS email scope (FEN-10)\n  - [ ] Verify release notes (FEN-11)\n  - [ ] Confirm billing test (FEN-12)\n  - [x] Already checked item (FEN-13)\n  - [ ] Resolved thread item (FEN-6)\n";
    let (app, cx) = window_with(cx, project, json!({"id": "AGENDA", "title": "AGENDA.md", "fixed": true, "body": body}));
    let req = |number: u64, status: &str| Request {
        number,
        title: format!("Req {number}"),
        status: status.into(),
        updated: "2026-12-02T16:00:00Z".into(),
        ..Default::default()
    };
    app.update(cx, |app, cx| {
        app.requests.insert(
            project.into(),
            vec![
                req(10, "working"),
                req(11, "review"),
                req(12, "needs_you"),
                req(13, "working"),
                req(6, "resolved"),
            ],
        );
        cx.notify();
    });
    cx.run_until_parked();
    // Blocks: 0 Priorities, 1 Ship login, 2 FEN-10, 3 FEN-11, 4 FEN-12, 5 FEN-13, 6 FEN-6.
    open_fold(cx, "agenda-fold-1");

    let spinner = cx.debug_bounds("agenda-running-2").expect("working thread shows spinner");
    assert_eq!(spinner.size, size(px(crate::ui::SPINNER_SIZE), px(crate::ui::SPINNER_SIZE)));
    let mark_running = cx.debug_bounds("agenda-mark-2").expect("running mark gutter");
    let mark_review = cx.debug_bounds("agenda-mark-3").expect("review mark gutter");
    assert_eq!(mark_running.origin.x, mark_review.origin.x, "spinner aligns with sibling checkboxes");
    assert_eq!(spinner.center(), mark_running.center(), "spinner sits centered in the mark gutter");

    assert!(cx.debug_bounds("agenda-running-3").is_none() && cx.debug_bounds("agenda-ticked-3").is_none(), "review stays unchecked");
    assert!(cx.debug_bounds("agenda-running-4").is_none() && cx.debug_bounds("agenda-ticked-4").is_none(), "needs_you stays unchecked");
    assert!(cx.debug_bounds("agenda-running-5").is_none() && cx.debug_bounds("agenda-ticked-5").is_some(), "checked item stays ticked even if working");
    assert!(cx.debug_bounds("agenda-running-6").is_none() && cx.debug_bounds("agenda-ticked-6").is_some(), "resolved thread is ticked");

    // Live status updates: FEN-10 stops running, FEN-11 starts running, FEN-12 resolves.
    app.update(cx, |app, cx| {
        app.requests.insert(
            project.into(),
            vec![
                req(10, "review"),
                req(11, "working"),
                req(12, "resolved"),
                req(13, "working"),
                req(6, "resolved"),
            ],
        );
        cx.notify();
    });
    cx.run_until_parked();

    assert!(cx.debug_bounds("agenda-running-2").is_none(), "FEN-10 left running -> back to checkbox");
    assert!(cx.debug_bounds("agenda-running-3").is_some(), "FEN-11 started running -> spinner");
    assert!(cx.debug_bounds("agenda-ticked-4").is_some() && cx.debug_bounds("agenda-running-4").is_none(), "FEN-12 resolved -> ticked");
}

/// FEN-646: Roadmap items, goals, headings and plain text are read-only and
/// non-selectable (so hovering never switches to an I-beam cursor), while fold
/// chevrons, thread rows and inline links remain clickable.
#[gpui::test]
fn roadmap_text_is_not_selectable_while_interactive_controls_keep_working(cx: &mut TestAppContext) {
    let project = "fen646-cursor";
    let body = "\n# Agenda\n\n## Goals\n\n- Keep desktop fast and quiet\n\nRead-only summary paragraph.\n\n## Priorities\n\n- [ ] Ship pricing validation\n  - [x] Merge starter and pro plan changes (FEN-6)\n  - [ ] Verify sandbox renewal and bonus checks (FEN-10)\n  - [ ] Follow up with [inline thread](thread:FEN-5)\n";
    let (app, cx) = window_with(cx, project, json!({"id": "AGENDA", "title": "AGENDA.md", "fixed": true, "body": body}));
    app.update(cx, |app, cx| {
        app.requests.entry(project.into()).or_default().push(Request {
            number: 10,
            title: "Sandbox billing".into(),
            status: "working".into(),
            updated: chrono::Utc::now().to_rfc3339(),
            ..Default::default()
        });
        cx.notify();
    });
    cx.run_until_parked();
    // Blocks: 0 Goals, 1 goal bullet, 2 paragraph, 3 Priorities, 4 parent, 5 FEN-6, 6 FEN-10 (spinner), 7 inline FEN-5.
    open_fold(cx, "agenda-fold-4");
    assert!(cx.debug_bounds("agenda-running-6").is_some(), "spinner row is rendered");

    for selector in [
        "agenda-text-1",
        "agenda-block-text-2",
        "agenda-text-5",
        "agenda-text-6",
        "agenda-text-4",
    ] {
        let bounds = cx.debug_bounds(selector).unwrap_or_else(|| panic!("{selector} drawn"));
        let start = point(bounds.left() + px(2.0), bounds.top() + px(10.0));
        let end = point(bounds.right() - px(2.0), bounds.top() + px(10.0));
        cx.simulate_mouse_down(start, gpui::MouseButton::Left, Modifiers::default());
        cx.simulate_mouse_move(end, Some(gpui::MouseButton::Left), Modifiers::default());
        cx.simulate_mouse_up(end, gpui::MouseButton::Left, Modifiers::default());
        cx.run_until_parked();
    }

    app.read_with(cx, |app, cx| {
        let states = app.agenda.get(project).expect("agenda state").text_states();
        assert!(!states.is_empty(), "roadmap text views were created");
        for (i, state) in states {
            assert!(state.read(cx).selected_text().is_empty(), "block {i} must not select text");
        }
    });

    // Re-open the parent fold if the drag-release on agenda-text-4 toggled it closed,
    // close any thread modal opened by releasing on a thread-linked row, then verify clicking the thread key opens FEN-10.
    app.update(cx, |app, cx| {
        app.session_modal = None;
        cx.notify();
    });
    cx.run_until_parked();
    if cx.debug_bounds("agenda-ref-6").is_none() {
        open_fold(cx, "agenda-fold-4");
    }
    let ref_bounds = cx.debug_bounds("agenda-ref-6").expect("FEN-10 ref");
    cx.simulate_click(ref_bounds.center(), Modifiers::default());
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        assert_eq!(app.session_modal.as_ref().and_then(|m| m.thread.clone()), Some((project.to_owned(), 10)));
    });
}

/// FEN-646: three-line mixed Latin/CJK items keep their full height inside
/// their row without clipping the final line or colliding with the next section.
#[gpui::test]
fn multiline_roadmap_items_keep_full_height_without_clipping(cx: &mut TestAppContext) {
    let project = "fen646-multiline";
    let body = "\n# Agenda\n\n## Priorities\n\n- [ ] Starter / Pro 套餐在 Integration 端到端验证通过\n  - [ ] sandbox $30/$50 已生效；首购及升级付款、额度与扩容通过，续费、赠金漏洞、发票抬头、退款回滚、团队席位迁移和生产只读核查待完成 (FEN-10)\n\n## Working\n\n- [ ] Next section item\n";
    let (app, cx) = window_with(cx, project, json!({"id": "AGENDA", "title": "AGENDA.md", "fixed": true, "body": body}));
    app.update(cx, |app, cx| {
        app.requests.entry(project.into()).or_default().push(Request {
            number: 10,
            title: "Sandbox billing".into(),
            status: "working".into(),
            updated: chrono::Utc::now().to_rfc3339(),
            ..Default::default()
        });
        cx.notify();
    });
    cx.run_until_parked();
    // Blocks: 0 Priorities, 1 parent, 2 long 3+ line item, 3 Working, 4 next item.
    open_fold(cx, "agenda-fold-1");

    for width in [1200.0, 1600.0] {
        cx.simulate_resize(size(px(width), px(900.0)));
        cx.run_until_parked();
        let row = cx.debug_bounds("agenda-item-2").expect("multiline item row");
        let text = cx.debug_bounds("agenda-text-2").expect("multiline item text");
        let next_heading = cx.debug_bounds("agenda-heading-3").expect("next section heading");
        assert!(f32::from(text.size.height) >= 60.0, "expected >= 3 lines at width {width}, got {text:?}");
        assert!(row.top() <= text.top() && row.bottom() >= text.bottom(), "row must enclose full text at width {width}: row={row:?} text={text:?}");
        assert!(next_heading.top() >= row.bottom(), "next section must not overlap multiline row at width {width}: row={row:?} next={next_heading:?}");
        app.read_with(cx, |app, cx| {
            let states = app.agenda.get(project).expect("agenda state").text_states();
            let (_, state) = states.into_iter().find(|(i, _)| *i == 2).expect("text state for block 2");
            let tv_bounds = state.read(cx).bounds();
            assert!(
                tv_bounds.bottom() <= text.bottom() + px(1.0),
                "TextView content must not overflow container at width {width}: tv={tv_bounds:?} text={text:?}"
            );
        });
    }
}

/// FEN-728: top-level foldable Roadmap rows toggle on click, and both top-level
/// and sub-level items open the unified Quote / Copy context menu on right-click
/// (and Ctrl+click) without toggling folds or opening threads.
#[gpui::test]
fn roadmap_top_level_clicks_fold_and_right_click_quotes_or_copies(cx: &mut TestAppContext) {
    let project = "fen728-roadmap-menu";
    let body = "\n# Agenda\n\n## Priorities\n\n- [ ] Ship Apple Sign-In in production\n  - [ ] Verify native login on [docs](https://example.com/apple) (FEN-6)\n";
    let (app, cx) = window_with(cx, project, json!({"id": "AGENDA", "title": "AGENDA.md", "fixed": true, "body": body}));
    // Blocks: 0 Priorities, 1 parent, 2 sub-item (FEN-6).
    assert!(cx.debug_bounds("agenda-item-2").is_none(), "sub-item starts folded");

    // Clicking the top-level row text toggles the fold open.
    let parent_text = cx.debug_bounds("agenda-text-1").expect("top-level item text");
    cx.simulate_click(parent_text.center(), Modifiers::default());
    cx.run_until_parked();
    assert!(cx.debug_bounds("agenda-item-2").is_some(), "clicking top-level row expands sub-items");

    // Right-clicking the top-level row opens the unified message menu without folding it closed.
    let parent_row = cx.debug_bounds("agenda-item-1").expect("top-level row");
    cx.simulate_mouse_down(parent_row.center(), gpui::MouseButton::Right, Modifiers::default());
    cx.simulate_mouse_up(parent_row.center(), gpui::MouseButton::Right, Modifiers::default());
    cx.run_until_parked();
    assert!(cx.debug_bounds("agenda-item-2").is_some(), "right-click must not fold row");
    assert!(cx.debug_bounds("message-context-menu").is_some(), "unified message menu opens");
    app.read_with(cx, |app, _| {
        assert_eq!(app.context_menu_labels(), vec!["main_quote_reply", "context_copy_text"]);
    });

    // Clicking Quote puts the top-level item text into the main composer quote pill.
    let quote_item = cx.debug_bounds("message-menu-item-0").expect("Quote menu item");
    cx.simulate_mouse_down(quote_item.center(), gpui::MouseButton::Left, Modifiers::default());
    cx.simulate_mouse_up(quote_item.center(), gpui::MouseButton::Left, Modifiers::default());
    cx.run_until_parked();
    assert!(cx.debug_bounds("main-reply-quote").is_some(), "composer quote pill is shown");
    app.read_with(cx, |app, _| {
        let q = app.main.replying.as_ref().expect("replying quote");
        assert_eq!(q.id, 0);
        assert_eq!(q.body, "Ship Apple Sign-In in production");
    });

    // Ctrl+click on a sub-item opens the menu (with Copy link) without opening its thread modal.
    let sub_row = cx.debug_bounds("agenda-item-2").expect("sub-item row");
    cx.simulate_mouse_down(sub_row.center(), gpui::MouseButton::Left, Modifiers::control());
    cx.simulate_mouse_up(sub_row.center(), gpui::MouseButton::Left, Modifiers::control());
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        assert!(app.session_modal.is_none(), "Ctrl+click must not open thread");
        assert_eq!(app.context_menu_labels(), vec!["main_quote_reply", "context_copy_text", "context_copy_link"]);
    });

    // Clicking Copy text copies the plain item text to the clipboard.
    let copy_item = cx.debug_bounds("message-menu-item-1").expect("Copy text menu item");
    cx.simulate_mouse_down(copy_item.center(), gpui::MouseButton::Left, Modifiers::default());
    cx.simulate_mouse_up(copy_item.center(), gpui::MouseButton::Left, Modifiers::default());
    cx.run_until_parked();
    assert_eq!(
        cx.read_from_clipboard().and_then(|item| item.text()),
        Some("Verify native login on docs".to_owned()),
    );
}
