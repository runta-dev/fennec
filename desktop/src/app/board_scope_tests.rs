use super::{FennecWindow, Route};
use crate::board::{Attachment, Project, Scope};
use gpui::TestAppContext;

#[gpui::test]
fn computer_switch_isolates_project_views_and_restores_drafts(cx: &mut TestAppContext) {
    cx.update(gpui_base::init);
    let (app, cx) = cx.add_window_view(|window, cx| {
        let (_, receive) = async_channel::unbounded();
        FennecWindow::build(receive, window, cx, false)
    });
    cx.update(|window, cx| {
        app.update(cx, |app, cx| {
            app.switch_board_scope(Scope("a".repeat(64)), window, cx);
            app.projects.push(Project {
                id: "starter".into(),
                ..Default::default()
            });
            app.route = Some(Route::Project("starter".into()));
            app.deleted_projects.insert("old-a".into());
            app.request_images.by_project.insert(
                "starter".into(),
                vec![Attachment {
                    id: "a-image".into(),
                    ..Default::default()
                }],
            );
            app.switch_board_scope(Scope("b".repeat(64)), window, cx);
            assert!(app.projects.is_empty());
            assert!(app.requests.is_empty());
            assert!(app.deleted_projects.is_empty());
            assert!(app.request_images.by_project.is_empty());
            app.switch_board_scope(Scope("a".repeat(64)), window, cx);
            assert_eq!(app.request_images.by_project["starter"][0].id, "a-image");
            assert!(app.route == Some(Route::Project("starter".into())));
        });
    });
}

/// FEN-294: a project channel's unsent text and images survive a restart
/// (the saved profiles as written to desktop-board-state.json, read by a new
/// window), and each project's channel keeps its own text (FEN-298).
#[gpui::test]
fn main_channel_draft_survives_a_restart(cx: &mut TestAppContext) {
    use super::request_attachments::main_draft;
    cx.update(gpui_base::init);
    let (app, vcx) = cx.add_window_view(|window, cx| {
        let (_, receive) = async_channel::unbounded();
        FennecWindow::build(receive, window, cx, false)
    });
    let saved = vcx.update(|window, cx| {
        app.update(cx, |app, cx| {
            app.switch_board_scope(Scope("a".repeat(64)), window, cx);
            app.main.switch_channel(main_draft("alpha"), window, cx);
            app.main
                .input
                .update(cx, |input, cx| input.set_value("Alpha draft", window, cx));
            app.request_images.by_project.insert(
                main_draft("alpha"),
                vec![Attachment { id: "a-image".into(), ..Default::default() }],
            );
            // Another project's channel starts empty and keeps its own text.
            app.main.switch_channel(main_draft("beta"), window, cx);
            assert!(app.main.input.read(cx).value().is_empty());
            app.main
                .input
                .update(cx, |input, cx| input.set_value("Beta draft", window, cx));
            app.main.switch_channel(main_draft("alpha"), window, cx);
            assert_eq!(app.main.input.read(cx).value().as_ref(), "Alpha draft");
            // FEN-989: the cursor waits after the draft, not before it.
            assert_eq!(app.main.input.read(cx).selected_range(), 11..11);
            // Leaving the scope stores its snapshot, as the save loop does.
            app.switch_board_scope(Scope("b".repeat(64)), window, cx);
            assert!(app.main.input.read(cx).value().is_empty());
            serde_json::to_string(&app.local_profiles).unwrap()
        })
    });
    // A new window: what the restarted app reads from disk.
    let (fresh, vcx) = cx.add_window_view(|window, cx| {
        let (_, receive) = async_channel::unbounded();
        FennecWindow::build(receive, window, cx, false)
    });
    vcx.update(|window, cx| {
        fresh.update(cx, |app, cx| {
            app.local_profiles = serde_json::from_str(&saved).unwrap();
            app.switch_board_scope(Scope("a".repeat(64)), window, cx);
            app.main.switch_channel(main_draft("alpha"), window, cx);
            assert_eq!(app.main.input.read(cx).value().as_ref(), "Alpha draft");
            assert_eq!(app.request_images.by_project[&main_draft("alpha")][0].id, "a-image");
            app.main.switch_channel(main_draft("beta"), window, cx);
            assert_eq!(app.main.input.read(cx).value().as_ref(), "Beta draft");
        });
    });
}

/// FEN-464: a sync moving `synced_at` doesn't redraw the window while the
/// project is online; offline, the badge shows it, so it does.
#[test]
fn only_a_shown_project_change_redraws() {
    use super::same_shown;
    let at = |synced: &str, status: &str| Project {
        id: "fennec".into(),
        sync_status: status.into(),
        synced_at: synced.into(),
        ..Default::default()
    };
    let (a, b) = ("2026-12-01T13:00:00Z", "2026-12-01T13:00:04Z");
    assert!(same_shown(&[at(a, "synced")], &[at(b, "synced")]));
    assert!(!same_shown(&[at(a, "offline")], &[at(b, "offline")]));
    assert!(!same_shown(&[at(a, "synced")], &[at(a, "offline")]));
    assert!(!same_shown(&[at(a, "synced")], &[at(a, "synced"), at(a, "synced")]));
    let mut renamed = at(b, "synced");
    renamed.name = "Fennec".into();
    assert!(!same_shown(&[at(a, "synced")], &[renamed]));
}
