//! FEN-316: there is no thread page. A thread opens as its agent's screen in
//! the session modal, and an In review thread is accepted from under the
//! owner agent's reply about it in the project's channel.

use super::{FennecWindow, Route};
use crate::board::{MainChannel, MainEvent, MainMessage, Project, Request, Run};
use crate::sessions::{Session, State};
use gpui::{px, size, Entity, Modifiers, TestAppContext, VisualTestContext};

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

fn reply(id: u64, body: &str) -> MainMessage {
    MainMessage {
        id,
        agent: true,
        author: "owner agent".into(),
        at: "2026-12-01T03:00:00Z".into(),
        body: body.into(),
        ..Default::default()
    }
}

/// An owner agent's reply that reports `reviews` going to review (FEN-338).
fn review_reply(id: u64, body: &str, reviews: &[u64]) -> MainMessage {
    MainMessage {
        reviews: reviews.to_vec(),
        ..reply(id, body)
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
/// review (reviewed twice, answered each time), request 3 failed to start; the
/// channel holds their event lines and the owner agent's replies.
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
                request(3, "failed", ""),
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
                review_reply(2, "FEN-2 is ready for review.", &[2]),
                event(3, 1, "you"),
                event(4, 2, "review"),
                review_reply(5, "FEN-2 again: fixed. FEN-1 asks which port.", &[2]),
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
            app.session_modal.as_ref().and_then(|m| m.address.as_deref()),
            Some("t1")
        );
        // FEN-330: on the overview first, the terminal one tab away.
        assert_eq!(
            app.session_modal.as_ref().map(|m| m.tab),
            Some(super::session_modal::ModalTab::Overview)
        );
        assert!(
            app.route == Some(Route::Project("fennec".into())),
            "the channel stays behind it"
        );
    });
    // Its header leads with the ticket number (FEN-1 · Request 1).
    cx.update(|window, _| window.refresh());
    cx.run_until_parked();
    assert!(
        cx.debug_bounds("session-modal-ref").is_some(),
        "the modal's title shows FEN-1"
    );
}

#[gpui::test]
fn a_thread_that_never_started_opens_its_overview(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    // FEN-330: the modal opens on what was asked, even before any run; its
    // Session tab says there is no session yet.
    cx.update(|window, cx| {
        app.update(cx, |app, cx| {
            app.open_thread("fennec".into(), 3, window, cx);
            let m = app.session_modal.as_ref().expect("the modal opens");
            assert_eq!(m.thread, Some(("fennec".to_owned(), 3)));
            assert!(m.address.is_none());
            assert_eq!(m.tab, super::session_modal::ModalTab::Overview);
        })
    });
    cx.run_until_parked();
    assert!(cx.debug_bounds("session-modal-overview").is_some());
    let tab = cx.debug_bounds("modal-tab-session").expect("Session tab");
    cx.simulate_click(tab.center(), Modifiers::default());
    cx.run_until_parked();
    assert!(
        cx.debug_bounds("session-modal-not-started").is_some(),
        "the Session tab says FEN-3 hasn't started"
    );
}

#[gpui::test]
fn mark_done_sits_under_the_newest_reply_and_turns_into_done(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    // Request 2 went to review twice: one button, under the reply to the
    // newer event (5), none under the older reply or on any event line.
    let button = cx
        .debug_bounds("reply-mark-done-2")
        .expect("Mark done under the reply");
    let actions = cx
        .debug_bounds("main-actions-5")
        .expect("action row of reply 5");
    assert!(actions.contains(&button.center()));
    // Right-aligned: the last button ends where the bubble's row does.
    assert!(
        (actions.right() - button.right()).abs() < px(1.0),
        "{actions:?} {button:?}"
    );
    assert!(
        cx.debug_bounds("main-actions-2").is_none(),
        "the older reply has none"
    );
    for id in ["main-event-1", "main-event-3", "main-event-4"] {
        let line = cx.debug_bounds(id).expect("event line");
        assert!(!line.contains(&button.center()), "not on {id}");
    }
    assert!(
        cx.debug_bounds("reply-mark-done-1").is_none(),
        "a thread not in review has none"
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
    assert!(cx.debug_bounds("reply-mark-done-2").is_none());
    assert!(
        cx.debug_bounds("reply-marked-done-2").is_some(),
        "the reply now says Done"
    );
    // No toast (FEN-316): the Done badge carries the Undo. FEN-338: the
    // card turns into its one-line Done row on the click, in its place for
    // the Undo window, shorter than the card was.
    assert!(cx.debug_bounds("mark-done-toast").is_none());
    let card_height = cx.debug_bounds("session-card-1").expect("card 1").size.height;
    let done = cx
        .debug_bounds("session-card-done-2")
        .expect("the card is its Done row at once");
    assert!(done.size.height < card_height, "{done:?}");
    assert!(cx.debug_bounds("session-card-2").is_none());
    assert!(cx.debug_bounds("mark-done-2").is_none());
    let undo = cx.debug_bounds("undo-done-2").expect("Undo beside Done");
    cx.simulate_click(undo.center(), Modifiers::default());
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        let status = &app.requests["fennec"]
            .iter()
            .find(|r| r.number == 2)
            .unwrap()
            .status;
        assert_eq!(status, "review", "Undo puts it back");
        assert!(app.session_modal.is_none(), "Undo's click stays on it");
    });
    cx.update(|window, _| window.refresh());
    cx.run_until_parked();
    assert!(
        cx.debug_bounds("reply-mark-done-2").is_some(),
        "Mark done is back"
    );
    assert!(cx.debug_bounds("undo-done-2").is_none());
    assert!(cx.debug_bounds("session-card-2").is_some(), "Undo brings the card back");
    assert!(cx.debug_bounds("session-card-done-2").is_none());
}

#[gpui::test]
fn an_event_line_opens_the_thread_and_has_no_button(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let line = cx.debug_bounds("main-event-3").expect("FEN-1 event line");
    cx.simulate_click(line.center(), Modifiers::default());
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        assert_eq!(
            app.session_modal.as_ref().and_then(|m| m.address.as_deref()),
            Some("t1")
        );
    });
}

#[test]
fn one_reply_covering_several_threads_gets_a_button_for_each() {
    use super::main_channel::review_replies;
    let messages = vec![
        event(1, 7, "review"),
        event(2, 8, "review"),
        event(3, 9, "review"),
        // Names FEN-7, FEN-8 and FEN-9, but reports only 7 and 8 in review.
        review_reply(4, "FEN-7 and FEN-8 are done; FEN-9 is related.", &[7, 8]),
        event(10, 11, "review"),
    ];
    let map = review_replies(&messages);
    assert_eq!(map.get(&4), Some(&vec![7, 8]));
    // FEN-9 is only mentioned and FEN-11 has no reply yet: no buttons.
    assert_eq!(map.values().flatten().count(), 2);
}

/// FEN-338: the reply to a thread's review event gets its Mark done.
#[test]
fn a_review_event_reply_gets_mark_done() {
    use super::main_channel::review_replies;
    let messages = vec![
        event(1, 324, "review"),
        review_reply(2, "**FEN-324 → in review**: fixed in abb733e.", &[324]),
    ];
    assert_eq!(review_replies(&messages).get(&2), Some(&vec![324]));
}

/// FEN-338: the user's report. A reply that only mentions a thread in
/// review (a possible cause), after the reply that reported it, gets
/// nothing, and doesn't take the button from the real one.
#[test]
fn a_passing_mention_gets_no_mark_done() {
    use super::main_channel::review_replies;
    let messages = vec![
        event(130, 324, "review"),
        review_reply(131, "**FEN-324 → in review**", &[324]),
        reply(137, "loading dots missing"),
        reply(139, "Opened FEN-336 for the loading dots; FEN-324's send change may be the cause. FEN-334 goes ahead as agreed."),
    ];
    let map = review_replies(&messages);
    assert!(map.get(&139).is_none(), "{map:?}");
    assert_eq!(map.get(&131), Some(&vec![324]));
    // A mention with no review reply at all: nothing anywhere.
    let messages = vec![event(1, 5, "review"), reply(2, "FEN-5 may explain it.")];
    assert!(review_replies(&messages).is_empty());
}

/// FEN-338: a review list (FEN-334's reminder) splits at its items' ends,
/// so each item's Mark done follows that item.
#[test]
fn a_review_list_splits_after_each_item() {
    use super::main_channel::split_items;
    use crate::board::ReviewItem;
    let a = "Awaiting your review:\n\n**FEN-7** · Toast removed";
    let b = "**FEN-8** · Tags removed";
    let body = format!("{a}\n\n{b}\n\nReply here if one is wrong.");
    let mut m = review_reply(9, &body, &[7, 8]);
    m.review_items = vec![
        ReviewItem { number: 7, end: a.len() },
        ReviewItem { number: 8, end: a.len() + 2 + b.len() },
    ];
    let (parts, rest) = split_items(&m, &[7, 8]);
    assert_eq!(parts, vec![(a, 7), (b, 8)]);
    assert_eq!(rest, "Reply here if one is wrong.");
    // A thread whose button a newer reply carries isn't split out here.
    let (parts, _) = split_items(&m, &[8]);
    assert_eq!(parts.iter().map(|p| p.1).collect::<Vec<_>>(), vec![8]);
    // A bad anchor is ignored (its button goes under the message).
    m.review_items[0].end = body.len() + 5;
    let (parts, rest) = split_items(&m, &[7, 8]);
    assert_eq!(parts.len(), 1);
    assert_eq!(parts[0].1, 8);
    assert_eq!(parts[0].0, format!("{a}\n\n{b}"));
    assert_eq!(rest, "Reply here if one is wrong.");
}

#[gpui::test]
fn each_review_item_gets_its_mark_done_right_after_it(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let a = "Awaiting your review:\n\n**FEN-2** · request two";
    let b = "**FEN-4** · request four";
    let body = format!("{a}\n\n{b}\n\nAnything else, just say.");
    app.update(cx, |app, cx| {
        app.requests.get_mut("fennec").unwrap().push(request(4, "review", ""));
        let mut m = review_reply(6, &body, &[2, 4]);
        m.review_items = vec![
            crate::board::ReviewItem { number: 2, end: a.len() },
            crate::board::ReviewItem { number: 4, end: a.len() + 2 + b.len() },
        ];
        app.main.channel.messages.push(m);
        cx.notify();
    });
    cx.run_until_parked();
    let first = cx.debug_bounds("main-item-actions-6-0").expect("row after item 1");
    let second = cx.debug_bounds("main-item-actions-6-1").expect("row after item 2");
    let two = cx.debug_bounds("reply-mark-done-2").expect("FEN-2's button");
    let four = cx.debug_bounds("reply-mark-done-4").expect("FEN-4's button");
    assert!(first.contains(&two.center()) && second.contains(&four.center()));
    assert!(first.bottom() <= second.top(), "{first:?} {second:?}");
    let message = cx.debug_bounds("main-message-6").expect("message 6");
    assert!(second.bottom() < message.bottom(), "the closing text follows the items");
    assert!(cx.debug_bounds("main-actions-6").is_none(), "no row under the message");
    assert!(cx.debug_bounds("main-actions-5").is_none(), "the newer list carries FEN-2");
}
