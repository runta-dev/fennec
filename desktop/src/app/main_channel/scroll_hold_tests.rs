//! FEN-693: the channel stays where the person scrolled it while the
//! request list changes underneath (running threads report output every
//! few seconds), and a list at the bottom stays at the bottom.

use super::super::request_attachments::main_draft;
use super::super::{FennecWindow, Route};
use super::cull;
use crate::board::{test_board, MainChannel, MainMessage, Project, Request};
use gpui::{px, size, Entity, Pixels, TestAppContext, VisualTestContext};
use serde_json::json;

/// Messages of 1 to 9 lines, some by the owner agent.
fn message(id: u64) -> MainMessage {
    let lines = 1 + (id * 7 % 9) as usize;
    let mins = id * 20;
    MainMessage {
        id,
        agent: id % 2 == 0,
        author: if id % 2 == 0 { "owner agent" } else { "jordanlee" }.into(),
        at: format!("2026-11-{:02}T{:02}:{:02}:00Z", 1 + mins / 1440, mins / 60 % 24, mins % 60),
        body: (0..lines).map(|l| format!("Message {id}, line {l}")).collect::<Vec<_>>().join("\n\n"),
        ..Default::default()
    }
}

/// A long channel of `project`, shown and scrolled to the bottom; its
/// request list is read from the test board (`refresh_request_list`).
fn window<'a>(project: &'static str, cx: &'a mut TestAppContext) -> (Entity<FennecWindow>, &'a mut VisualTestContext) {
    cx.update(gpui_base::init);
    let (app, cx) = cx.add_window_view(|window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.projects = vec![Project { id: project.into(), name: "Fennec".into(), key: "FEN".into(), ..Default::default() }];
        app.route = Some(Route::Project(project.into()));
        app.main.switch_channel(main_draft(project), window, cx);
        app.main.project = Some(project.into());
        app.main.polling = Some(project.into());
        app.main.loaded = true;
        let messages: Vec<MainMessage> = (1..=120).map(message).collect();
        app.show_main(MainChannel { messages, handled: Some(120), next: 121, ..Default::default() }, false, cx);
        app
    });
    cx.simulate_resize(size(px(1200.0), px(800.0)));
    cx.run_until_parked();
    (app, cx)
}

fn to_bottom(app: &Entity<FennecWindow>, cx: &mut VisualTestContext, up: f32) {
    app.update(cx, |app, cx| {
        let max = app.main.scroll.max_offset().y;
        app.main.scroll.set_offset(gpui::point(px(0.0), -max + px(up)));
        cx.notify();
    });
    cx.run_until_parked();
}

fn running(app: &Entity<FennecWindow>, cx: &mut VisualTestContext, project: &str) -> Vec<u64> {
    app.read_with(cx, |app, _| {
        app.requests[project].iter().filter(|r| r.status == "working").map(|r| r.number).collect()
    })
}

fn row(number: u64, status: &str, created: &str, updated: &str) -> serde_json::Value {
    json!({"number": number, "title": format!("Thread {number}"), "status": status, "created": created, "updated": updated})
}

/// FEN-693 (#2415): running threads report output every few seconds. Their
/// cards keep their places in Running, and the channel is neither built
/// again nor moved: scrolled up it stays where it is, at the bottom it stays
/// at the bottom. A status change still reaches the channel.
#[gpui::test]
fn running_threads_output_moves_neither_the_sessions_nor_the_channel(cx: &mut TestAppContext) {
    let project = "fen693-output";
    let index = format!("/v1/projects/{project}/requests/index");
    test_board::set(&index, json!({"at": 100, "revision": "one", "items": [
        row(7, "review", "2026-12-03T00:00:00Z", "2026-12-03T00:30:00Z"),
        row(9, "working", "2026-12-03T01:00:00Z", "2026-12-03T01:10:00Z"),
        row(8, "working", "2026-12-03T00:50:00Z", "2026-12-03T01:20:00Z"),
        row(6, "working", "2026-12-03T00:40:00Z", "2026-12-03T01:30:00Z"),
    ]}));
    let (app, cx) = window(project, cx);
    app.update(cx, |app, cx| app.refresh_request_list_now(project.into(), cx));
    cx.run_until_parked();
    assert_eq!(running(&app, cx, project), vec![9, 8, 6], "Running is newest filed first");
    let output = |at: i64, number: u64, updated: &str| {
        let created = match number { 9 => "2026-12-03T01:00:00Z", 8 => "2026-12-03T00:50:00Z", _ => "2026-12-03T00:40:00Z" };
        test_board::set(
            &format!("/v1/projects/{project}/requests/changes/{at}"),
            json!({"at": at + 100, "revision": "one", "ids": [7, 9, 8, 6],
                "items": [row(number, "working", created, updated)]}),
        );
    };
    for (label, up) in [("scrolled up", 900.0), ("at the bottom", 0.0)] {
        to_bottom(&app, cx, up);
        let before = app.read_with(cx, |app, _| (app.main.scroll.offset().y, app.main.scroll.max_offset().y));
        let notifies = cull::window_generation();
        // The oldest running thread reports output, then the middle one.
        for (number, minute) in [(6u64, 40), (8, 41), (6, 42)] {
            let at = app.read_with(cx, |app, _| app.request_lists[project].at.unwrap());
            output(at, number, &format!("2026-12-03T02:{minute}:00Z"));
            app.update(cx, |app, cx| app.refresh_request_list(project.into(), cx));
            cx.run_until_parked();
        }
        let after = app.read_with(cx, |app, _| (app.main.scroll.offset().y, app.main.scroll.max_offset().y));
        let updated = app.read_with(cx, |app, _| app.requests[project].iter().find(|r| r.number == 6).unwrap().updated.clone());
        assert_eq!(updated, "2026-12-03T02:42:00Z", "{label}: the output came in");
        assert_eq!(running(&app, cx, project), vec![9, 8, 6], "{label}: output moved a running card");
        assert_eq!(cull::window_generation(), notifies, "{label}: output rebuilt every message of the channel");
        assert_eq!(after, before, "{label}: the channel moved");
    }
    // A thread going to review changes its event lines and Mark done: the
    // channel is built again for that.
    let notifies = cull::window_generation();
    let at = app.read_with(cx, |app, _| app.request_lists[project].at.unwrap());
    test_board::set(
        &format!("/v1/projects/{project}/requests/changes/{at}"),
        json!({"at": at + 100, "revision": "two", "ids": [7, 9, 8, 6],
            "items": [row(8, "review", "2026-12-03T00:50:00Z", "2026-12-03T02:50:00Z")]}),
    );
    app.update(cx, |app, cx| app.refresh_request_list(project.into(), cx));
    cx.run_until_parked();
    assert_eq!(running(&app, cx, project), vec![9, 6]);
    assert!(cull::window_generation() > notifies, "a status change reaches the channel");
}

/// FEN-693: a whole read of a long list comes a page at a time. While it
/// reads, the rows already shown stay (the channel's Mark done and Done
/// rows depend on them); the finished read replaces them.
#[gpui::test]
fn a_whole_read_keeps_the_shown_rows_until_it_is_done(cx: &mut TestAppContext) {
    let project = "fen693-pages";
    let (app, cx) = window(project, cx);
    let shown = |app: &Entity<FennecWindow>, cx: &mut VisualTestContext| -> Vec<(u64, String)> {
        let mut rows: Vec<(u64, String)> =
            app.read_with(cx, |app, _| app.requests[project].iter().map(|r| (r.number, r.title.clone())).collect());
        rows.sort();
        rows
    };
    app.update(cx, |app, cx| {
        let old = |n: u64| Request { number: n, title: format!("Old {n}"), status: "resolved".into(), ..Default::default() };
        app.requests.insert(project.into(), vec![old(1), old(2), old(3)]);
        cx.notify();
    });
    cx.run_until_parked();
    let index = format!("/v1/projects/{project}/requests/index");
    let rest = format!("/v1/projects/{project}/requests/index/1/one");
    test_board::set(&index, json!({"at": 100, "revision": "one", "next": 1, "items": [{"number": 1, "title": "New 1", "status": "resolved"}]}));
    test_board::set(&rest, json!({"test_error": "Conflict"}));
    app.update(cx, |app, cx| app.refresh_request_list_now(project.into(), cx));
    cx.run_until_parked();
    assert_eq!(
        shown(&app, cx),
        vec![(1, "New 1".into()), (2, "Old 2".into()), (3, "Old 3".into())],
        "a read cut short shows its page over the rows, and drops none"
    );
    test_board::set(&rest, json!({"at": 101, "revision": "one", "items": [{"number": 2, "title": "New 2", "status": "resolved"}]}));
    app.update(cx, |app, cx| app.refresh_request_list_now(project.into(), cx));
    cx.run_until_parked();
    assert_eq!(shown(&app, cx), vec![(1, "New 1".into()), (2, "New 2".into())], "the finished read is the list");
}

/// FEN-693: the owner agent starting work while the list rests a few px
/// short of the bottom (within FEN-382's following range) keeps the list
/// at the bottom with the typing bubble in view, so the scroll-to-bottom
/// button doesn't flash each time the agent starts and stops.
#[gpui::test]
fn the_typing_bubble_keeps_a_list_near_the_bottom_there(cx: &mut TestAppContext) {
    let (app, cx) = window("fen693-typing", cx);
    let working = |app: &Entity<FennecWindow>, cx: &mut VisualTestContext, on: bool| {
        app.update(cx, |app, cx| {
            let read = MainChannel { next: app.main.channel.next, handled: app.main.channel.handled, working: on, ..Default::default() };
            app.show_main(read, true, cx);
            cx.notify();
        });
        cx.run_until_parked();
    };
    to_bottom(&app, cx, 12.0);
    for _ in 0..3 {
        working(&app, cx, true);
        let (y, max) = app.read_with(cx, |app, _| (app.main.scroll.offset().y, app.main.scroll.max_offset().y));
        assert_eq!(y + max, px(0.0), "the bubble came in below the view");
        assert!(cx.debug_bounds("main-jump-bottom").is_none(), "the scroll-to-bottom button showed");
        working(&app, cx, false);
        let (y, max) = app.read_with(cx, |app, _| (app.main.scroll.offset().y, app.main.scroll.max_offset().y));
        assert_eq!(y + max, px(0.0), "the list left the bottom when the bubble went");
    }
}

fn offsets(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) -> (Pixels, Pixels) {
    app.read_with(cx, |app, _| (app.main.scroll.offset().y, app.main.scroll.max_offset().y))
}

/// The real channel and request list (`FEN693_CHANNEL`, a `/main` read's
/// JSON; `FEN693_REQUESTS`, a `/requests/index` page): a list at the
/// bottom and one scrolled up, while the running threads' `updated` moves
/// on every read. Prints every offset; display-free.
/// `cargo test -p fennec-desktop --bin fennec-desktop fen693_repro -- --ignored --nocapture`
#[gpui::test]
#[ignore]
fn fen693_repro(cx: &mut TestAppContext) {
    let Ok(path) = std::env::var("FEN693_CHANNEL") else { return };
    let channel: MainChannel = serde_json::from_str(&std::fs::read_to_string(path).unwrap()).unwrap();
    #[derive(serde::Deserialize)]
    struct Page {
        items: Vec<Request>,
    }
    let requests: Vec<Request> = std::env::var("FEN693_REQUESTS")
        .ok()
        .map(|p| serde_json::from_str::<Page>(&std::fs::read_to_string(p).unwrap()).unwrap().items)
        .unwrap_or_default();
    cx.update(gpui_base::init);
    let (app, cx) = cx.add_window_view(|window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.board_scope = None;
        app.projects = vec![Project { id: "fennec".into(), name: "Fennec".into(), key: "FEN".into(), ..Default::default() }];
        app.route = Some(Route::Project("fennec".into()));
        app.main.switch_channel(main_draft("fennec"), window, cx);
        app.main.project = Some("fennec".into());
        app.main.polling = Some("fennec".into());
        app.main.loaded = true;
        app.requests.insert("fennec".into(), requests.clone());
        app.show_main(channel, false, cx);
        app
    });
    cx.simulate_resize(size(px(1400.0), px(900.0)));
    cx.run_until_parked();
    app.update(cx, |app, cx| {
        app.main.scroll.scroll_to_bottom();
        cx.notify();
    });
    cx.run_until_parked();
    let ids: Vec<u64> = app.read_with(cx, |app, _| app.main.channel.messages.iter().map(|m| m.id).collect());
    // The screen top of a message in view, to see content move while the
    // offset stays.
    let anchor = |cx: &mut VisualTestContext| -> Option<(u64, Pixels)> {
        let list = cx.debug_bounds("main-list")?;
        ids.iter().rev().find_map(|id| {
            let b = cx.debug_bounds(Box::leak(format!("main-message-{id}").into_boxed_str()))?;
            (b.top() > list.top() && b.bottom() < list.bottom()).then(|| (*id, b.top()))
        })
    };
    let next = std::cell::Cell::new(ids.last().copied().unwrap_or(0) + 1);
    let scenarios: [(&str, &dyn Fn(&Entity<FennecWindow>, &mut VisualTestContext, u32)); 4] = [
        ("requests", &|app, cx, tick| {
            app.update(cx, |app, cx| {
                let mut list = app.requests.get("fennec").cloned().unwrap_or_default();
                for r in list.iter_mut().filter(|r| r.status == "working") {
                    r.updated = format!("2026-12-03T03:{:02}:{:02}Z", tick / 60 % 60, (tick * 7 + r.number as u32) % 60);
                }
                app.requests.insert("fennec".into(), list);
                cx.notify();
            });
        }),
        ("working", &|app, cx, tick| {
            app.update(cx, |app, cx| {
                let mut read = MainChannel { next: app.main.channel.next, handled: app.main.channel.handled, ..Default::default() };
                read.working = tick % 2 == 1;
                app.show_main(read, true, cx);
                cx.notify();
            });
        }),
        ("event", &|app, cx, tick| {
            let id = next.get();
            next.set(id + 1);
            app.update(cx, |app, cx| {
                let n = [672u64, 684, 692, 668][tick as usize % 4];
                let message = crate::board::MainMessage {
                    id,
                    system: true,
                    author: "system".into(),
                    at: format!("2026-12-03T03:{:02}:00Z", tick % 60),
                    body: format!("FEN-{n} -> working"),
                    event: Some(crate::board::MainEvent { number: n, status: "working".into(), title: format!("thread {n}"), ..Default::default() }),
                    ..Default::default()
                };
                let read = MainChannel { messages: vec![message], next: id + 1, handled: app.main.channel.handled, working: app.main.channel.working, ..Default::default() };
                app.show_main(read, true, cx);
                cx.notify();
            });
        }),
        ("notify", &|app, cx, _| app.update(cx, |_, cx| cx.notify())),
    ];
    let mut tick = 0u32;
    for (name, beat) in scenarios {
        for (label, up) in [("bottom", 0.0f32), ("up 1200", 1200.0)] {
            app.update(cx, |app, cx| {
                let max = app.main.scroll.max_offset().y;
                app.main.scroll.set_offset(gpui::point(px(0.0), -max + px(up)));
                cx.notify();
            });
            cx.run_until_parked();
            let (y0, m0) = offsets(&app, cx);
            let a0 = anchor(cx);
            eprintln!("FEN693 {name} {label}: start offset {y0:?} max {m0:?} anchor {a0:?}");
            for i in 0..8 {
                tick += 1;
                beat(&app, cx, tick);
                cx.run_until_parked();
                let (y, m) = offsets(&app, cx);
                let a = a0.and_then(|(id, _)| cx.debug_bounds(Box::leak(format!("main-message-{id}").into_boxed_str())).map(|b| b.top()));
                eprintln!("FEN693 {name} {label} beat {i}: from bottom {:?} offset moved {:?} anchor moved {:?}", y + m, y - y0, a.zip(a0).map(|(a, (_, a0))| a - a0));
            }
        }
    }
}

/// FEN-693 with the real channel (`FEN693_CHANNEL`) and the real request
/// list (`FEN693_ALL`, a `/requests` read) served as the index's 20-row
/// pages: a whole read whose second page conflicts (the order changed while
/// it read), as happens while threads run, then one that completes. Prints
/// how far the channel moved; display-free.
/// `cargo test -p fennec-desktop --bin fennec-desktop fen693_paged -- --ignored --nocapture`
#[gpui::test]
#[ignore]
fn fen693_paged_repro(cx: &mut TestAppContext) {
    let (Ok(channel), Ok(all)) = (std::env::var("FEN693_CHANNEL"), std::env::var("FEN693_ALL")) else { return };
    let channel: MainChannel = serde_json::from_str(&std::fs::read_to_string(channel).unwrap()).unwrap();
    let all: Vec<serde_json::Value> = serde_json::from_str(&std::fs::read_to_string(all).unwrap()).unwrap();
    let project = "fennec";
    let base = format!("/v1/projects/{project}/requests/index");
    let serve = |conflict: bool| {
        for (k, rows) in all.chunks(20).enumerate() {
            let next = if (k + 1) * 20 < all.len() { (k + 1) * 20 } else { 0 };
            let page = json!({"at": 100, "revision": "r1", "next": next, "items": rows});
            let path = if k == 0 { base.clone() } else { format!("{base}/{}/r1", k * 20) };
            test_board::set(&path, if conflict && k == 1 { json!({"test_error": "Conflict"}) } else { page });
        }
    };
    cx.update(gpui_base::init);
    let (app, cx) = cx.add_window_view(|window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.projects = vec![Project { id: project.into(), name: "Fennec".into(), key: "FEN".into(), ..Default::default() }];
        app.route = Some(Route::Project(project.into()));
        app.main.switch_channel(main_draft(project), window, cx);
        app.main.project = Some(project.into());
        app.main.polling = Some(project.into());
        app.main.loaded = true;
        app.show_main(channel, false, cx);
        app
    });
    cx.simulate_resize(size(px(1400.0), px(900.0)));
    serve(false);
    app.update(cx, |app, cx| app.refresh_request_list_now(project.into(), cx));
    cx.run_until_parked();
    let ids: Vec<u64> = app.read_with(cx, |app, _| app.main.channel.messages.iter().map(|m| m.id).collect());
    let top_of = |cx: &mut VisualTestContext, id: u64| cx.debug_bounds(Box::leak(format!("main-message-{id}").into_boxed_str())).map(|b| b.top());
    for (label, up) in [("bottom", 0.0f32), ("up 1200", 1200.0)] {
        to_bottom(&app, cx, up);
        let list = cx.debug_bounds("main-list").unwrap();
        let anchor = ids.iter().rev().copied().find(|id| top_of(cx, *id).is_some_and(|y| y > list.top() && y < list.bottom())).unwrap();
        let y0 = top_of(cx, anchor).unwrap();
        for (step, conflict) in [("read cut short", true), ("read cut short", true), ("whole read", false)] {
            serve(conflict);
            app.update(cx, |app, cx| {
                app.request_lists.get_mut(project).unwrap().at = None;
                app.refresh_request_list_now(project.into(), cx);
            });
            cx.run_until_parked();
            let (y, max) = app.read_with(cx, |app, _| (app.main.scroll.offset().y, app.main.scroll.max_offset().y));
            let rows = app.read_with(cx, |app, _| app.requests[project].len());
            eprintln!(
                "FEN693 paged {label} {step}: {rows} requests shown, message {anchor} moved {:?}, from bottom {:?}",
                top_of(cx, anchor).map(|y| y - y0),
                y + max
            );
        }
    }
}
