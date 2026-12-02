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

fn window_with<'a>(cx: &'a mut TestAppContext, project: &'static str, doc: serde_json::Value) -> (Entity<FennecWindow>, &'a mut VisualTestContext) {
    cx.update(gpui_base::init);
    test_board::set(&format!("/v1/projects/{project}/agenda"), doc);
    let (app, cx) = cx.add_window_view(move |window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.side_tab = SideTab::Agenda;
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
fn agenda_event_opens_its_changed_child_and_clears_highlight(cx: &mut TestAppContext) {
    let project = "fen494-click";
    let before = "## Now\n- [ ] Parent\n  - [ ] Old";
    let after = "## Now\n- [ ] Parent\n  - [ ] Updated";
    let current = format!("{after}\n  - [ ] Second update");
    test_board::set(&format!("/v1/projects/{project}/agenda/updates/2"), json!({"available": true, "before": before, "after": after}));
    test_board::set(&format!("/v1/projects/{project}/agenda/updates/3"), json!({"available": true, "before": after, "after": current}));
    let (app, cx) = window_with(cx, project, json!({"id": "AGENDA", "body": current}));
    cx.update(|_, cx| app.update(cx, |app, cx| {
        app.side_tab = SideTab::Sessions;
        app.side_hidden = true;
        let event = |id| MainMessage { id, author: "agenda".into(), agent: true, system: true, body: "Agenda updated".into(), ..Default::default() };
        app.show_main(MainChannel { messages: vec![event(2), event(3), message(4), event(5)], next: 6, ..Default::default() }, false, cx);
    }));
    cx.run_until_parked();
    let event = cx.debug_bounds("main-event-2").expect("agenda event drawn");
    assert!(cx.debug_bounds("main-event-3").is_none(), "consecutive update merged");
    assert!(cx.debug_bounds("main-event-5").is_some(), "intervening message separates groups");
    cx.simulate_click(event.center(), Modifiers::default());
    cx.run_until_parked();
    for _ in 0..2 {
        cx.update(|window, cx| { window.simulate_next_frame(cx); });
        cx.run_until_parked();
    }
    cx.update(|_, cx| {
        assert_eq!(app.read(cx).side_tab, SideTab::Agenda);
        assert!(!app.read(cx).side_hidden, "click opens a hidden sidebar");
    });
    assert!(cx.debug_bounds("agenda-change-2").is_some(), "changed child expanded and highlighted");
    assert!(cx.debug_bounds("agenda-change-3").is_some(), "both updates contribute their changes");
    assert!(cx.debug_bounds("agenda-change-1").is_none(), "parent is unchanged");
    cx.executor().advance_clock(std::time::Duration::from_secs(5));
    cx.run_until_parked();
    assert!(cx.debug_bounds("agenda-change-2").is_none(), "highlight expires");
}

#[gpui::test]
fn agenda_event_scrolls_to_changed_content_and_legacy_does_not_guess(cx: &mut TestAppContext) {
    let project = "fen494-scroll";
    let prefix: String = (0..40).map(|index| format!("- [ ] Unchanged item {index}\n")).collect();
    let before = format!("{prefix}- [ ] Parent\n  - [ ] Before");
    let after = format!("{prefix}- [ ] Parent\n  - [ ] After");
    test_board::set(&format!("/v1/projects/{project}/agenda/updates/2"), json!({"available": true, "before": before, "after": after}));
    test_board::set(&format!("/v1/projects/{project}/agenda/updates/1"), json!({"available": false}));
    let (app, cx) = window_with(cx, project, json!({"id": "AGENDA", "body": after}));
    cx.update(|window, cx| app.update(cx, |app, cx| app.open_agenda_update(project.into(), 2, window, cx)));
    cx.run_until_parked();
    for _ in 0..2 {
        cx.update(|window, cx| { window.simulate_next_frame(cx); });
        cx.run_until_parked();
    }
    let changed = cx.debug_bounds("agenda-change-41").expect("changed child rendered");
    let viewport = cx.debug_bounds("side-scroll").expect("agenda viewport");
    assert!(changed.origin.y >= viewport.origin.y && changed.bottom() <= viewport.bottom(), "changed child must be visible: {changed:?}, {viewport:?}");
    cx.update(|window, cx| app.update(cx, |app, cx| app.open_agenda_update(project.into(), 1, window, cx)));
    cx.run_until_parked();
    assert!(cx.debug_bounds("agenda-change-41").is_none(), "legacy event must not reuse last highlight");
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
    for width in [1200.0, 1600.0, 1200.0] {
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
    assert!(head.bottom() <= pane.top(), "the tabs are above the scrolled part");
    app.update(cx, |app, cx| {
        app.queue_scroll.set_offset(point(px(0.0), px(-300.0)));
        cx.notify();
    });
    cx.run_until_parked();
    assert_eq!(cx.debug_bounds("side-head").unwrap(), head, "the tabs didn't move");
    assert_eq!(cx.debug_bounds("agenda").unwrap().top(), doc.top() - px(300.0), "the agenda did");
}
