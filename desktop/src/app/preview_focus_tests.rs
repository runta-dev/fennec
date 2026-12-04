//! FEN-867: after a few previews were opened and closed (thread Overview,
//! channel cards), typing in the composer went nowhere. Closing a preview
//! must give the keys back to the composer, however many were opened,
//! stacked or closed mid-fade.

use super::{FennecWindow, Route};
use crate::board::Project;
use gpui::{Entity, Focusable as _, TestAppContext, VisualTestContext, px, size};
use std::path::PathBuf;

fn window(cx: &mut TestAppContext) -> (Entity<FennecWindow>, &mut VisualTestContext) {
    cx.update(|cx| {
        gpui_base::init(cx);
        crate::keys::install(crate::keys::parse(crate::keys::DEFAULTS).unwrap(), cx);
    });
    let (app, cx) = cx.add_window_view(|window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.projects = vec![Project { id: "fennec".into(), name: "Fennec".into(), key: "FEN".into(), ..Default::default() }];
        app.requests.insert("fennec".into(), Vec::new());
        app.route = Some(Route::Project("fennec".into()));
        app.main.project = Some("fennec".into());
        app.main.polling = Some("fennec".into());
        app.main.loaded = true;
        app.board_scope = None;
        app
    });
    cx.simulate_resize(size(px(1200.0), px(800.0)));
    cx.run_until_parked();
    (app, cx)
}

fn composer_focused(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) -> bool {
    app.update_in(cx, |app, window, cx| app.main.input.read(cx).focus_handle(cx).is_focused(window))
}

fn open(app: &Entity<FennecWindow>, cx: &mut VisualTestContext, name: &str) {
    let path = PathBuf::from(format!("/nonexistent/fen867/{name}"));
    app.update_in(cx, |app, window, cx| app.open_local_preview(path, window, cx));
    cx.run_until_parked();
    assert!(app.read_with(cx, |app, _| app.image_viewer.is_some()), "{name} did not open");
    assert!(!composer_focused(app, cx), "{name}: the preview takes the keys while it is up");
}

#[gpui::test]
fn composer_types_after_several_previews_open_and_close(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    app.update_in(cx, |app, window, cx| app.main.input.read(cx).focus_handle(cx).focus(window, cx));
    cx.run_until_parked();
    assert!(composer_focused(&app, cx));

    // Image, web page and document, each closed with Esc.
    for name in ["shot.png", "report.html", "notes.pdf"] {
        open(&app, cx, name);
        cx.simulate_keystrokes("escape");
        cx.run_until_parked();
        assert!(app.read_with(cx, |app, _| app.image_viewer.is_none()), "{name} did not close");
        assert!(composer_focused(&app, cx), "{name}: closing must give the keys back to the composer");
    }

    // One preview opened over another (the first still up), then a third
    // while the second is fading out, then closed from its backdrop.
    open(&app, cx, "a.html");
    open(&app, cx, "b.pdf");
    app.update(cx, |app, cx| app.close_image_viewer(cx));
    open(&app, cx, "c.png");
    app.update(cx, |app, cx| app.close_image_viewer(cx));
    cx.run_until_parked();
    assert!(composer_focused(&app, cx), "stacked previews must still hand the keys back");

    cx.simulate_input("hello 中文");
    cx.run_until_parked();
    assert_eq!(app.read_with(cx, |app, cx| app.main.input.read(cx).value().to_string()), "hello 中文");
}

#[gpui::test]
fn closing_a_preview_leaves_a_focus_moved_elsewhere_alone(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    app.update_in(cx, |app, window, cx| app.main.input.read(cx).focus_handle(cx).focus(window, cx));
    open(&app, cx, "page.html");
    // The person clicks the search field before the preview finishes closing.
    app.update_in(cx, |app, window, cx| {
        app.close_image_viewer(cx);
        app.search.read(cx).focus_handle(cx).focus(window, cx);
    });
    cx.run_until_parked();
    assert!(app.update_in(cx, |app, window, cx| app.search.read(cx).focus_handle(cx).is_focused(window)));
    assert!(!composer_focused(&app, cx));
}
