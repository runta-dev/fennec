//! FEN-483: the Knowledge page reads its list a page at a time, a note's
//! text only when it is opened, and on a later open only what changed. A
//! note that can't be read says so in the reader; the list stays.

use super::{FennecWindow, Route};
use crate::board::{test_board, Project};
use crate::knowledge_kept::Note;
use gpui::{px, size, Entity, TestAppContext, VisualTestContext};
use serde_json::{json, Value};

const NOTES: usize = 120;

fn entry(i: usize, v: &str) -> Value {
    json!({"id": format!("note-{i:03}"), "title": format!("Note {i}"), "description": "One line",
        "generated_at": format!("2026-11-{:02}T10:00:00Z", 1 + i % 28), "sources": [format!("FEN-{i}")], "v": v})
}

fn path(project: &str, rest: &str) -> String {
    format!("/v1/projects/{project}/knowledge/{rest}")
}

/// 120 notes in three pages, the first holding a note that can't be read.
fn board(project: &str) {
    let mut all: Vec<Value> = vec![json!({"id": "broken", "title": "Broken note", "generated_at": "2026-12-01T10:00:00Z", "v": "1"})];
    all.extend((0..NOTES - 1).map(|i| entry(i, "1")));
    for offset in [0, 40, 80] {
        let next = if offset + 40 < NOTES { offset + 40 } else { 0 };
        let page = json!({"at": 100, "total": NOTES, "deprecated": 0, "items": all[offset..offset + 40], "next": next});
        test_board::set(&if offset == 0 { path(project, "index") } else { path(project, &format!("index/{offset}")) }, page);
    }
    test_board::set(&path(project, "doc/broken"), json!({"test_error": "too large"}));
    for i in 0..NOTES - 1 {
        let id = format!("note-{i:03}");
        test_board::set(&path(project, &format!("doc/{id}")), json!({"id": id, "title": format!("Note {i}"), "body": format!("Text of {id}\n"), "v": "1"}));
    }
}

fn window<'a>(cx: &'a mut TestAppContext, project: &'static str) -> (Entity<FennecWindow>, &'a mut VisualTestContext) {
    cx.update(gpui_base::init);
    board(project);
    let (app, cx) = cx.add_window_view(|window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.projects = vec![Project { id: project.into(), name: "Fennec".into(), key: "FEN".into(), ..Default::default() }];
        app.route = Some(Route::Knowledge(project.into()));
        app.open_settings(project.into(), window, cx);
        app
    });
    cx.simulate_resize(size(px(1200.0), px(800.0)));
    cx.run_until_parked();
    (app, cx)
}

fn opened(app: &Entity<FennecWindow>, project: &str, cx: &mut VisualTestContext) -> Vec<(String, &'static str)> {
    cx.update(|_, cx| {
        let mut notes: Vec<_> = app.read(cx).settings.kept[project]
            .notes
            .iter()
            .map(|(id, n)| (id.clone(), match n { Note::Ready(_) => "ready", Note::Failed => "failed", Note::Loading => "loading" }))
            .collect();
        notes.sort();
        notes
    })
}

#[gpui::test]
fn a_damaged_note_fails_alone_and_the_rest_reads_in_pages(cx: &mut TestAppContext) {
    const PROJECT: &str = "fen483-damaged";
    let (app, cx) = window(cx, PROJECT);
    cx.update(|_, cx| {
        let kept = &app.read(cx).settings.kept[PROJECT];
        assert!(kept.complete() && kept.entries.len() == NOTES, "every page was read: {}", kept.entries.len());
    });
    assert!(cx.debug_bounds("knowledge-skeleton").is_none(), "the page left its skeleton");
    assert!(cx.debug_bounds("knowledge-list").is_some());
    // The reader opened the first note listed (the newest), and only it.
    assert_eq!(opened(&app, PROJECT, cx), [("broken".to_owned(), "failed")]);
    assert!(cx.debug_bounds("knowledge-note-retry").is_some(), "the broken note says so in the reader");
    assert!(cx.debug_bounds("knowledge-list-retry").is_none(), "the list is not affected");

    // Another note opens; the broken one doesn't hold it up.
    cx.update(|window, cx| app.update(cx, |app, cx| {
        app.settings.concept = "note-005".into();
        app.open_current_note(window, cx);
    }));
    cx.run_until_parked();
    assert_eq!(opened(&app, PROJECT, cx), [("broken".to_owned(), "failed"), ("note-005".to_owned(), "ready")]);
    assert!(cx.debug_bounds("knowledge-note-retry").is_none());
}

#[gpui::test]
fn a_second_open_reads_only_what_changed(cx: &mut TestAppContext) {
    const PROJECT: &str = "fen483-since";
    let (app, cx) = window(cx, PROJECT);
    cx.update(|window, cx| app.update(cx, |app, cx| {
        app.settings.concept = "note-001".into();
        app.open_current_note(window, cx);
    }));
    cx.run_until_parked();
    // The board would now give other text for both notes; only note-001
    // changed (v2), and only its text is read again when it is opened.
    test_board::set(&path(PROJECT, "doc/note-001"), json!({"id": "note-001", "title": "Note 1, edited", "body": "New text\n", "v": "2"}));
    test_board::set(&path(PROJECT, "doc/note-002"), json!({"id": "note-002", "body": "Should not be read", "v": "1"}));
    test_board::set(&path(PROJECT, "since/100"), json!({"at": 200, "total": NOTES, "deprecated": 0,
        "items": [{"id": "note-001", "title": "Note 1, edited", "generated_at": "2026-11-02T10:00:00Z", "v": "2"}],
        "ids": (std::iter::once("broken".to_owned()).chain((0..NOTES - 1).map(|i| format!("note-{i:03}")))).collect::<Vec<_>>()}));
    // Pages are not read again: a second full read would fail here.
    test_board::set(&path(PROJECT, "index"), json!({"test_error": "no full read expected"}));
    cx.update(|window, cx| app.update(cx, |app, cx| app.load_knowledge(window, cx)));
    cx.run_until_parked();
    cx.update(|_, cx| {
        let kept = &app.read(cx).settings.kept[PROJECT];
        assert_eq!(kept.at, 200);
        assert!(kept.entries.iter().any(|e| e.title == "Note 1, edited"));
        let text = |id: &str| match kept.notes.get(id) { Some(Note::Ready(c)) => c.body.clone(), _ => String::new() };
        assert_eq!(text("note-001"), "New text\n", "the shown note changed, so it was read again");
        assert!(!kept.notes.contains_key("note-002"));
    });
}

#[gpui::test]
fn a_list_that_cannot_be_read_says_so(cx: &mut TestAppContext) {
    const PROJECT: &str = "fen483-unreadable";
    cx.update(gpui_base::init);
    test_board::set(&path(PROJECT, "index"), json!({"test_error": "control operation failed"}));
    let (_app, cx) = cx.add_window_view(|window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.projects = vec![Project { id: PROJECT.into(), name: "Fennec".into(), key: "FEN".into(), ..Default::default() }];
        app.route = Some(Route::Knowledge(PROJECT.into()));
        app.open_settings(PROJECT.into(), window, cx);
        app
    });
    cx.run_until_parked();
    assert!(cx.debug_bounds("knowledge-skeleton").is_none(), "no skeleton forever");
    assert!(cx.debug_bounds("knowledge-list-retry").is_some());
}
