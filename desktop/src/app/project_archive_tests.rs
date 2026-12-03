//! FEN-619: project archiving from the sidebar context menu, the collapsible
//! Archived section above the sidebar footer, read-only channel view, and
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
            author: "shiqimei".into(),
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

    // No archived section when 0 projects are archived.
    assert!(cx.debug_bounds("rail-archived-section").is_none());
    assert!(cx.debug_bounds("rail-queue-alpha").is_some());
    assert!(cx.debug_bounds("rail-queue-beta").is_some());

    // Right-click menu on active project offers Archive project and no Delete.
    app.update_in(cx, |app, window, cx| {
        app.open_context_menu(Target::Project("beta".into()), point(px(100.0), px(100.0)), window, cx);
    });
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        let labels = app.context_menu_labels();
        assert!(labels.contains(&"archive_project"), "expected archive_project in {labels:?}");
        assert!(!labels.contains(&"delete_queue"), "delete_queue must be removed: {labels:?}");
    });

    // Archive Beta: leaves main list, Archived section appears above footer.
    test_board::set("/v1/projects/beta", json!({"id": "beta", "name": "Beta", "key": "BET", "archived": true}));
    test_board::set("/v1/projects", json!([
        {"id": "alpha", "name": "Alpha", "key": "ALP", "archived": false},
        {"id": "beta", "name": "Beta", "key": "BET", "archived": true}
    ]));
    app.update_in(cx, |app, window, cx| {
        app.set_project_archived("beta".into(), true, window, cx);
    });
    cx.run_until_parked();
    assert!(cx.debug_bounds("rail-queue-alpha").is_some());
    assert!(cx.debug_bounds("rail-queue-beta").is_none());
    assert!(cx.debug_bounds("rail-archived-section").is_some());
    let toggle_bounds = cx.debug_bounds("rail-archived-toggle").expect("archived toggle rendered");
    let section_bounds = cx.debug_bounds("rail-archived-section").expect("archived section rendered");
    // FEN-699: sidebar Archived row omits the archived count while keeping its
    // full-width clickable row and height intact.
    assert!(cx.debug_bounds("rail-archived-count").is_none());
    let label = cx.debug_bounds("rail-archived-label").expect("archived label rendered");
    let chevron = cx.debug_bounds("rail-archived-chevron").expect("archived chevron rendered");
    assert_eq!(chevron.origin.x - label.right(), px(6.0));
    assert_eq!(chevron.size.width, chevron.size.height);
    assert_eq!(chevron.size.width, px(18.0));
    let (optical_offset, pixel_tolerance) = app.update_in(cx, |_, window, _| {
        (
            super::rail::archived_label_optical_offset(crate::i18n::t("archived_projects").into(), window),
            px(0.5 / window.scale_factor() + 0.001),
        )
    });
    assert!((chevron.center().y - label.center().y - optical_offset).abs() <= pixel_tolerance);
    cx.simulate_mouse_move(toggle_bounds.center(), None, Modifiers::none());
    cx.run_until_parked();
    assert_eq!(cx.debug_bounds("rail-archived-chevron").unwrap(), chevron);
    assert!(toggle_bounds.size.height >= px(28.0), "archived toggle row height kept: {:?}", toggle_bounds.size);
    assert!(
        toggle_bounds.size.width >= section_bounds.size.width - px(24.0),
        "archived toggle spans sidebar row width: {:?} vs {:?}",
        toggle_bounds.size,
        section_bounds.size
    );
    assert!(cx.debug_bounds("rail-archived-list").is_none(), "collapsed by default");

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
    assert!(cx.debug_bounds("rail-archived-queue-beta").is_some());
    let expanded_label = cx.debug_bounds("rail-archived-label").unwrap();
    let expanded_chevron = cx.debug_bounds("rail-archived-chevron").unwrap();
    assert!((expanded_chevron.center().y - expanded_label.center().y - optical_offset).abs() <= pixel_tolerance);
    let expanded_toggle = cx.debug_bounds("rail-archived-toggle").unwrap();
    cx.simulate_click(expanded_toggle.center(), Modifiers::none());
    cx.run_until_parked();
    assert!(cx.debug_bounds("rail-archived-list").is_none());
    let collapsed_chevron = cx.debug_bounds("rail-archived-chevron").unwrap();
    cx.simulate_click(collapsed_chevron.center(), Modifiers::none());
    cx.run_until_parked();
    assert!(cx.debug_bounds("rail-archived-list").is_some());

    // Open archived project: shows read-only bar with Unarchive button.
    app.update_in(cx, |app, window, cx| {
        app.route = Some(Route::Project("beta".into()));
        app.main.project = Some("beta".into());
        cx.notify();
        let _ = window;
    });
    cx.run_until_parked();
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
    assert!(cx.debug_bounds("rail-queue-beta").is_some());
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
    assert!(cx.debug_bounds("rail-archived-section").is_some());
}

#[cfg(target_os = "macos")]
#[test]
fn archived_arrow_uses_native_x_height_instead_of_line_box_center() {
    let mut test_cx = TestAppContext::build_with_text_system(
        gpui::TestDispatcher::new(0),
        Some("archived_arrow_uses_native_x_height_instead_of_line_box_center"),
        std::sync::Arc::new(gpui_macos::MacTextSystem::new()),
    );
    let (app, cx) = test_window(&mut test_cx);
    app.update_in(cx, |_, window, _| {
        let text_system = window.text_system();
        let font_id = text_system.resolve_font(&gpui::font(crate::settings::get().ui_font_family.clone()));
        let font_size = px(13.0);
        let expected = (text_system.ascent(font_id, font_size)
            + text_system.descent(font_id, font_size)
            - text_system.x_height(font_id, font_size)) / 2.0;
        let offset = super::rail::archived_label_optical_offset("Archived".into(), window);
        assert!(expected > px(0.25), "the native lowercase centre is below the line centre");
        assert!((offset - expected).abs() < px(0.01));
    });
}
