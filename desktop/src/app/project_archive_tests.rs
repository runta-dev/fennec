//! FEN-619: project archiving from the sidebar context menu, the
//! Archived footer button, read-only channel view, and
//! unarchiving back to the sidebar.

use super::context_menu::Target;
use super::request_attachments::main_draft;
use super::{FennecWindow, Route};
use crate::board::{test_board, MainChannel, MainMessage, Project};
use gpui::{point, px, size, Entity, Modifiers, TestAppContext, VisualTestContext};
use serde_json::json;

fn test_window(cx: &mut TestAppContext) -> (Entity<FennecWindow>, &mut VisualTestContext) {
    cx.update(gpui_base::init);
    let (app, cx) = cx.add_window_view(|window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.projects = vec![
            Project { id: "alpha".into(), name: "Alpha".into(), key: "ALP".into(), ..Default::default() },
            Project { id: "beta".into(), name: "Beta".into(), key: "BET".into(), ..Default::default() },
        ];
        app.route = Some(Route::Project("alpha".into()));
        app.main.switch_channel(main_draft("alpha"), window, cx);
        app.main.project = Some("alpha".into());
        let msg = MainMessage {
            id: 1,
            agent: false,
            author: "jordanlee".into(),
            at: "2026-12-02T15:00:00Z".into(),
            body: "Hello".into(),
            ..Default::default()
        };
        app.show_main(MainChannel { messages: vec![msg], handled: Some(1), next: 2, ..Default::default() }, false, cx);
        app
    });
    cx.simulate_resize(size(px(1200.0), px(800.0)));
    cx.run_until_parked();
    (app, cx)
}

#[gpui::test]
fn archive_and_unarchive_project_flow(cx: &mut TestAppContext) {
    let (app, cx) = test_window(cx);

    assert!(cx.debug_bounds("rail-archived-section").is_none());
    let empty_toggle = cx.debug_bounds("rail-archived-toggle").expect("archive button remains visible");
    cx.simulate_click(empty_toggle.center(), Modifiers::none());
    cx.run_until_parked();
    assert!(cx.debug_bounds("rail-archived-list").is_none());
    assert!(cx.debug_bounds("rail-project-alpha").is_some());
    assert!(cx.debug_bounds("rail-project-beta").is_some());

    // Right-click menu on active project offers Archive project and no Delete.
    app.update_in(cx, |app, window, cx| {
        app.open_context_menu(Target::Project("beta".into()), point(px(100.0), px(100.0)), window, cx);
    });
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        let labels = app.context_menu_labels();
        assert!(labels.contains(&"archive_project"), "expected archive_project in {labels:?}");
        assert!(!labels.contains(&"delete_project"), "delete_project must be removed: {labels:?}");
    });

    test_board::set("/v1/projects/beta", json!({"id": "beta", "name": "Beta", "key": "BET", "archived": true}));
    test_board::set("/v1/projects", json!([
        {"id": "alpha", "name": "Alpha", "key": "ALP", "archived": false},
        {"id": "beta", "name": "Beta", "key": "BET", "archived": true}
    ]));
    app.update_in(cx, |app, window, cx| {
        app.set_project_archived("beta".into(), true, window, cx);
    });
    cx.run_until_parked();
    assert!(cx.debug_bounds("rail-project-alpha").is_some());
    assert!(cx.debug_bounds("rail-project-beta").is_none());
    assert!(cx.debug_bounds("rail-archived-section").is_none());
    assert!(cx.debug_bounds("rail-archived-label").is_none());
    assert!(cx.debug_bounds("rail-archived-chevron").is_none());
    assert!(cx.debug_bounds("rail-archived-count").is_none());
    let toggle = cx.debug_bounds("rail-archived-toggle").expect("archive button rendered");
    let settings = cx.debug_bounds("rail-settings").expect("settings button rendered");
    let footer = cx.debug_bounds("rail-footer").expect("footer rendered");
    assert_eq!(toggle.size, settings.size);
    assert_eq!(toggle.size.width, px(28.0));
    assert_eq!(toggle.size.width, toggle.size.height);
    assert_eq!(toggle.center().y, settings.center().y);
    assert_eq!(toggle.center().y, footer.center().y);
    assert_eq!(settings.origin.x - toggle.right(), px(10.0));
    assert_eq!(toggle, empty_toggle);
    cx.simulate_mouse_move(toggle.center(), None, Modifiers::none());
    cx.run_until_parked();
    assert_eq!(cx.debug_bounds("rail-archived-toggle").unwrap(), toggle);
    assert!(cx.debug_bounds("rail-archived-list").is_none());

    // Last active project (Alpha) cannot be archived and hides Archive in menu.
    app.update_in(cx, |app, window, cx| {
        app.open_context_menu(Target::Project("alpha".into()), point(px(100.0), px(100.0)), window, cx);
    });
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        let labels = app.context_menu_labels();
        assert!(!labels.contains(&"archive_project"), "last active project cannot be archived: {labels:?}");
    });
    app.update_in(cx, |app, window, cx| {
        app.set_project_archived("alpha".into(), true, window, cx);
    });
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        assert_eq!(app.visible_projects().len(), 1);
        assert_eq!(app.visible_projects()[0].id, "alpha");
    });

    // Expand Archived section in sidebar.
    let toggle = cx.debug_bounds("rail-archived-toggle").unwrap();
    cx.simulate_click(toggle.center(), Modifiers::none());
    cx.run_until_parked();
    assert!(cx.debug_bounds("rail-archived-list").is_some());
    assert!(cx.debug_bounds("rail-archived-project-beta").is_some());
    assert_eq!(cx.debug_bounds("rail-archived-toggle").unwrap(), toggle);
    cx.simulate_click(toggle.center(), Modifiers::none());
    cx.run_until_parked();
    assert!(cx.debug_bounds("rail-archived-list").is_none());
    cx.simulate_click(toggle.center(), Modifiers::none());
    cx.run_until_parked();
    assert!(cx.debug_bounds("rail-archived-list").is_some());

    // Open archived project: shows read-only bar with Unarchive button.
    let archived_project = cx.debug_bounds("rail-archived-project-beta").unwrap();
    cx.simulate_click(archived_project.center(), Modifiers::none());
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        assert_eq!(app.main.project.as_deref(), Some("beta"));
        assert!(app.route == Some(Route::Project("beta".into())));
    });
    assert!(cx.debug_bounds("archived-project-bar").is_some());
    assert!(cx.debug_bounds("archived-unarchive-btn").is_some());

    // Click Unarchive button: Beta returns to active sidebar and Archived hides.
    test_board::set("/v1/projects/beta", json!({"id": "beta", "name": "Beta", "key": "BET", "archived": false}));
    test_board::set("/v1/projects", json!([
        {"id": "alpha", "name": "Alpha", "key": "ALP", "archived": false},
        {"id": "beta", "name": "Beta", "key": "BET", "archived": false}
    ]));
    let btn = cx.debug_bounds("archived-unarchive-btn").unwrap();
    cx.simulate_click(btn.center(), Modifiers::none());
    cx.run_until_parked();
    assert!(cx.debug_bounds("rail-project-beta").is_some());
    assert!(cx.debug_bounds("rail-archived-section").is_none());
    assert!(cx.debug_bounds("archived-project-bar").is_none());

    // Archive the currently open project (Beta): both route and main channel
    // switch to Alpha and no archived bar is shown.
    test_board::set("/v1/projects/beta", json!({"id": "beta", "name": "Beta", "key": "BET", "archived": true}));
    test_board::set("/v1/projects", json!([
        {"id": "alpha", "name": "Alpha", "key": "ALP", "archived": false},
        {"id": "beta", "name": "Beta", "key": "BET", "archived": true}
    ]));
    app.update_in(cx, |app, window, cx| {
        app.set_project_archived("beta".into(), true, window, cx);
    });
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        assert!(app.route == Some(Route::Project("alpha".into())));
        assert_eq!(app.main.project.as_deref(), Some("alpha"));
    });
    assert!(cx.debug_bounds("archived-project-bar").is_none());
    assert!(cx.debug_bounds("rail-archived-section").is_none());
    assert!(cx.debug_bounds("rail-archived-toggle").is_some());
}
