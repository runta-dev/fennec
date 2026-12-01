use super::{FennecWindow, Route};
use crate::board::{Attachment, Project, Request, Scope};
use gpui::TestAppContext;

#[gpui::test]
fn computer_switch_isolates_queue_views_and_restores_drafts(cx: &mut TestAppContext) {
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
            app.open = Some(1);
            app.thread = Some(Request {
                number: 1,
                title: "Private A".into(),
                ..Default::default()
            });
            app.thread_cache
                .insert(("starter".into(), 1), app.thread.clone().unwrap());
            app.deleted_projects.insert("old-a".into());
            app.composer
                .update(cx, |input, cx| input.set_value("A draft", window, cx));
            app.reply
                .update(cx, |input, cx| input.set_value("A reply", window, cx));
            app.request_images.by_queue.insert(
                "starter".into(),
                vec![Attachment {
                    id: "a-image".into(),
                    ..Default::default()
                }],
            );
            app.switch_board_scope(Scope("b".repeat(64)), window, cx);
            assert!(app.projects.is_empty());
            assert!(app.requests.is_empty());
            assert!(app.thread_cache.is_empty());
            assert!(app.deleted_projects.is_empty());
            assert!(app.thread.is_none() && app.open.is_none());
            assert!(app.composer.read(cx).value().is_empty());
            assert!(app.reply.read(cx).value().is_empty());
            assert!(app.request_images.by_queue.is_empty());
            app.composer
                .update(cx, |input, cx| input.set_value("B draft", window, cx));
            app.switch_board_scope(Scope("a".repeat(64)), window, cx);
            assert_eq!(app.composer.read(cx).value().as_ref(), "A draft");
            assert_eq!(app.reply_drafts["reply:starter:1"], "A reply");
            assert_eq!(app.request_images.by_queue["starter"][0].id, "a-image");
            assert!(app.route == Some(Route::Project("starter".into())));
            app.switch_board_scope(Scope("b".repeat(64)), window, cx);
            assert_eq!(app.composer.read(cx).value().as_ref(), "B draft");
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
            app.request_images.by_queue.insert(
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
            assert_eq!(app.request_images.by_queue[&main_draft("alpha")][0].id, "a-image");
            app.main.switch_channel(main_draft("beta"), window, cx);
            assert_eq!(app.main.input.read(cx).value().as_ref(), "Beta draft");
        });
    });
}
