//! FEN-316: there is no thread page. A thread opens as its agent's screen in
//! the session modal, and an In review thread is accepted from its "→ review"
//! line in the project's channel.

use super::{FennecWindow, Route};
use crate::board::{MainChannel, MainEvent, MainMessage, Project, Request, Run};
use crate::sessions::{Session, State};
use gpui::{Entity, Modifiers, TestAppContext, VisualTestContext, px, size};

fn request(number: u64, status: &str, session: &str) -> Request {
    Request {
        number,
        title: format!("Request {number}"),
        status: status.into(),
        runs: if session.is_empty() {
            Vec::new()
        } else {
            vec![Run {
                session: session.into(),
                ..Default::default()
            }]
        },
        ..Default::default()
    }
}

fn event(id: u64, number: u64, status: &str) -> MainMessage {
    MainMessage {
        id,
        system: true,
        at: "2026-12-01T03:00:00Z".into(),
        body: format!("FEN-{number} → {status}"),
        event: Some(MainEvent {
            number,
            status: status.into(),
            title: format!("Request {number}"),
        }),
        ..Default::default()
    }
}

/// The Fennec project page: request 1 working in session `t1`, request 2 in
/// review (reviewed twice), request 3 not started; the channel holds their
/// event lines.
fn window(cx: &mut TestAppContext) -> (Entity<FennecWindow>, &mut VisualTestContext) {
    cx.update(gpui_base::init);
    let (app, cx) = cx.add_window_view(|window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.projects = vec![Project {
            id: "fennec".into(),
            name: "Fennec".into(),
            key: "FEN".into(),
            ..Default::default()
        }];
        app.requests.insert(
            "fennec".into(),
            vec![
                request(1, "working", "fen-1"),
                request(2, "review", "fen-2"),
                request(3, "queued", ""),
            ],
        );
        app.sessions = vec![Session {
            address: "t1".into(),
            name: "fen-1".into(),
            agent: "claude".into(),
            title: String::new(),
            directory: String::new(),
            queue: "fennec".into(),
            board_scope: String::new(),
            request: Some(1),
            state: State::Working,
            activity: String::new(),
            since_ms: 0,
        }];
        app.route = Some(Route::Project("fennec".into()));
        // Shown as loaded, so no poll replaces the channel.
        app.main.project = Some("fennec".into());
        app.main.polling = Some("fennec".into());
        app.main.loaded = true;
        app.main.channel = MainChannel {
            messages: vec![
                event(1, 2, "review"),
                event(2, 1, "you"),
                event(3, 2, "review"),
            ],
            ..Default::default()
        };
        app
    });
    cx.simulate_resize(size(px(1200.0), px(800.0)));
    cx.run_until_parked();
    (app, cx)
}

#[gpui::test]
fn a_sessions_card_opens_its_thread_in_the_session_modal(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let card = cx
        .debug_bounds("session-card-1")
        .expect("card of request 1");
    cx.simulate_click(card.center(), Modifiers::default());
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        assert_eq!(
            app.session_modal.as_ref().map(|m| m.address.as_str()),
            Some("t1")
        );
        assert!(
            app.route == Some(Route::Project("fennec".into())),
            "the channel stays behind it"
        );
    });
}

#[gpui::test]
fn a_thread_that_never_started_says_so_instead(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    // Read at once: a failing board call of the test window can replace the
    // notice later.
    cx.update(|window, cx| {
        app.update(cx, |app, cx| {
            app.open_thread("fennec".into(), 3, window, cx);
            assert!(app.session_modal.is_none());
            assert!(
                app.notice.as_deref().is_some_and(|n| n.contains("FEN-3")),
                "{:?}",
                app.notice
            );
        })
    });
}

#[gpui::test]
fn only_the_newest_review_line_offers_mark_done_until_it_is_done(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    // Request 2 was reviewed twice: one button, on the newer line (id 3).
    let button = cx
        .debug_bounds("event-mark-done-2")
        .expect("Mark done on the review line");
    let newer = cx.debug_bounds("main-event-3").expect("newest review line");
    assert!(newer.contains(&button.center()));
    let older = cx.debug_bounds("main-event-1").expect("older review line");
    assert!(!older.contains(&button.center()));
    assert!(
        cx.debug_bounds("event-mark-done-1").is_none(),
        "a working thread has none"
    );

    cx.simulate_click(button.center(), Modifiers::default());
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        let status = &app.requests["fennec"]
            .iter()
            .find(|r| r.number == 2)
            .unwrap()
            .status;
        assert_eq!(status, "resolved");
        assert!(app.session_modal.is_none(), "the click stays on the button");
    });
    cx.update(|window, _| window.refresh());
    cx.run_until_parked();
    assert!(cx.debug_bounds("event-mark-done-2").is_none());
    assert!(
        cx.debug_bounds("marked-done-2").is_some(),
        "the line now says Done"
    );
}
