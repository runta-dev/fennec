//! FEN-316: there is no thread page. A thread opens as its agent's screen in
//! the session modal, and an In review thread is accepted from under the
//! owner agent's reply about it in the project's channel.

use super::{FennecWindow, Route};
use crate::board::{MainChannel, MainEvent, MainMessage, Project, Request, Run};
use crate::sessions::{Session, State};
use gpui::{px, size, Context, Entity, Modifiers, TestAppContext, VisualTestContext};

/// A debug selector built at run time (`debug_bounds` takes `&'static str`).
fn sel(s: String) -> &'static str {
    s.leak()
}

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
            ..Default::default()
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
        // FEN-470: the pane opens on Agenda; these look at Sessions.
        app.side_tab = super::SideTab::Wakeups;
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
            project: "fennec".into(),
            board_scope: String::new(),
            request: Some(1),
            internal: false,
            state: State::Working,
            activity: String::new(),
            since_ms: 0,
            runtime_id: String::new(),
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
        // FEN-1175: even a running thread opens on Overview.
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
fn mark_done_sits_under_every_reply_that_reports_it_and_turns_into_done(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    // Request 2 went to review twice, answered each time (2 and 5). FEN-412:
    // both replies carry its button; none on any event line.
    let button = cx
        .debug_bounds("reply-mark-done-5-2")
        .expect("Mark done under the newer reply");
    let actions = cx
        .debug_bounds("main-actions-5")
        .expect("action row of reply 5");
    assert!(actions.contains(&button.center()));
    // Right-aligned: the last button ends where the bubble's row does.
    assert!(
        (actions.right() - button.right()).abs() < px(1.0),
        "{actions:?} {button:?}"
    );
    let older = cx
        .debug_bounds("reply-mark-done-2-2")
        .expect("the older reply reports it too");
    assert!(cx.debug_bounds("main-actions-2").expect("reply 2's row").contains(&older.center()));
    for id in ["main-event-1", "main-event-3", "main-event-4"] {
        let line = cx.debug_bounds(id).expect("event line");
        assert!(!line.contains(&button.center()), "not on {id}");
    }
    assert!(
        cx.debug_bounds("reply-mark-done-5-1").is_none(),
        "a thread not in review has none"
    );

    // FEN-342: Mark done writes at once now. No board scope, so the write
    // stays in the window: with Fennec running, `board::call` would reach
    // the machine's real board.
    app.update(cx, |app, _| app.board_scope = None);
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
    // FEN-412: marked from one reply, every reply that lists it says Done.
    for m in [2, 5] {
        assert!(cx.debug_bounds(sel(format!("reply-mark-done-{m}-2"))).is_none(), "reply {m}");
        assert!(
            cx.debug_bounds(sel(format!("reply-marked-done-{m}-2"))).is_some(),
            "reply {m} now says Done"
        );
    }
    // No toast (FEN-316). FEN-338: the card turns into its one-line Done
    // row on the click, in its place, shorter than the card was. FEN-342:
    // no Undo anywhere; the row leaves on its own a moment later.
    assert!(cx.debug_bounds("mark-done-toast").is_none());
    let card_height = cx.debug_bounds("session-card-1").expect("card 1").size.height;
    let done = cx
        .debug_bounds("session-card-done-2")
        .expect("the card is its Done row at once");
    assert!(done.size.height < card_height, "{done:?}");
    assert!(cx.debug_bounds("session-card-2").is_none());
    assert!(cx.debug_bounds("mark-done-2").is_none());
    assert!(cx.debug_bounds("undo-done-2").is_none(), "no Undo");
    cx.executor().advance_clock(std::time::Duration::from_secs(2));
    cx.run_until_parked();
    cx.update(|window, _| window.refresh());
    cx.run_until_parked();
    // FEN-430: it fades out where it was (240 ms, on the real clock).
    std::thread::sleep(std::time::Duration::from_secs_f32(super::glide::LEAVE_SECONDS + 0.05));
    cx.update(|window, _| window.refresh());
    cx.run_until_parked();
    assert!(cx.debug_bounds("session-card-done-2").is_none(), "the Done row leaves");
    assert!(cx.debug_bounds("session-card-2").is_none(), "a done thread is off the list");
    assert!(
        cx.debug_bounds("reply-marked-done-5-2").is_some(),
        "the reply still says Done"
    );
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

/// FEN-629: the project's requests as the request index read leaves them
/// (`request_list.rs`). Since FEN-590 the list `board_loaded` carries is
/// only a fallback for boards without the index, and the test window has
/// no board to read the index from.
fn requests_read(app: &mut FennecWindow, requests: Vec<Request>, cx: &mut Context<FennecWindow>) {
    app.requests.insert("fennec".into(), requests);
    cx.notify();
}

/// A quiet owner-agent/API close changes requests, not channel history.
#[gpui::test]
fn event_lines_follow_board_status_without_a_channel_message(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    app.update(cx, |app, _| app.board_scope = None);
    for status in ["review", "resolved", "you", "working"] {
        app.update(cx, |app, cx| {
            let mut requests = app.requests["fennec"].clone();
            requests.iter_mut().find(|r| r.number == 2).unwrap().status = status.into();
            requests_read(app, requests, cx);
        });
        cx.run_until_parked();
        for id in [1, 4] {
            assert!(cx.debug_bounds(sel(format!("main-event-status-{id}-{status}"))).is_some(),
                "every event for the thread follows its current status: {status}");
        }
        app.read_with(cx, |app, _| {
            assert_eq!(app.main.channel.messages.len(), 5);
            assert_eq!(app.main.channel.messages[0].event.as_ref().unwrap().status, "review");
        });
    }
    // An unavailable request retains the historical state instead of hiding
    // the event or starting a separate fetch.
    app.update(cx, |app, cx| {
        requests_read(app, Vec::new(), cx);
    });
    cx.run_until_parked();
    assert!(cx.debug_bounds("main-event-status-1-review").is_some());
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
        ReviewItem { number: 7, end: a.len(), reopen: false },
        ReviewItem { number: 8, end: a.len() + 2 + b.len(), reopen: false },
    ];
    let (parts, rest) = split_items(&m, &[7, 8]);
    assert_eq!(parts, vec![(a, 7, false), (b, 8, false)]);
    assert_eq!(rest, "Reply here if one is wrong.");
    // A thread this reply doesn't carry isn't split out here.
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
            crate::board::ReviewItem { number: 2, end: a.len(), reopen: false },
            crate::board::ReviewItem { number: 4, end: a.len() + 2 + b.len(), reopen: false },
        ];
        app.main.channel.messages.push(m);
        cx.notify();
    });
    cx.run_until_parked();
    let first = cx.debug_bounds("main-item-actions-6-0").expect("row after item 1");
    let second = cx.debug_bounds("main-item-actions-6-1").expect("row after item 2");
    let two = cx.debug_bounds("reply-mark-done-6-2").expect("FEN-2's button");
    let four = cx.debug_bounds("reply-mark-done-6-4").expect("FEN-4's button");
    assert!(first.contains(&two.center()) && second.contains(&four.center()));
    assert!(first.bottom() <= second.top(), "{first:?} {second:?}");
    let message = cx.debug_bounds("main-message-6").expect("message 6");
    assert!(second.bottom() < message.bottom(), "the closing text follows the items");
    assert!(cx.debug_bounds("main-actions-6").is_none(), "no row under the message");
    assert!(cx.debug_bounds("reply-mark-done-5-2").is_some(), "FEN-412: the earlier reply keeps FEN-2 too");
}

#[gpui::test]
fn daily_summary_reopen_item_renders_reopen_button(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let a = "Daily self-accepted summary.\n\n**FEN-6** · Auto accepted";
    app.update(cx, |app, cx| {
        app.requests.get_mut("fennec").unwrap().push(request(6, "resolved", ""));
        let mut m = review_reply(12, a, &[6]);
        m.review_items = vec![crate::board::ReviewItem { number: 6, end: a.len(), reopen: true }];
        app.main.channel.messages.push(m);
        cx.notify();
    });
    cx.run_until_parked();
    // Collapsed by default: only the summary text and "View 1 item" toggle show.
    assert!(cx.debug_bounds("reopen-row-12-6").is_none(), "reopen rows collapsed by default");
    assert!(cx.debug_bounds("reply-reopen-12-6").is_none());
    assert!(cx.debug_bounds("reopen-summary-more-12").is_some(), "collapsed toggle shown");

    // Expanding shows the compact single-line row with Reopen on the right.
    app.update(cx, |app, cx| {
        app.main.reopen_expanded.insert(("fennec".into(), 12));
        cx.notify();
    });
    cx.run_until_parked();
    let row = cx.debug_bounds("reopen-row-12-6").expect("compact reopen row");
    let button = cx.debug_bounds("reply-reopen-12-6").expect("resolved summary item shows Reopen button");
    assert!(row.contains(&button.center()), "Reopen button sits on the same line as the title: row={row:?} button={button:?}");
    assert!(f32::from(row.size.height) <= 28.0, "compact reopen row height should be single-line, got {:?}", row.size.height);
    assert!(button.right() <= row.right() && button.left() > row.left(), "Reopen button sits on the right");

    // Once reopened, the right side switches to the Reopened status label on the same row.
    app.update(cx, |app, cx| {
        app.requests.get_mut("fennec").unwrap().iter_mut().find(|r| r.number == 6).unwrap().status = "you".into();
        cx.notify();
    });
    cx.run_until_parked();
    assert!(cx.debug_bounds("reply-reopen-12-6").is_none(), "Reopen button disappears once reopened");
    let reopened = cx.debug_bounds("reply-reopened-12-6").expect("Reopened label shown on right");
    let row = cx.debug_bounds("reopen-row-12-6").expect("compact reopen row");
    assert!(row.contains(&reopened.center()), "Reopened label stays on the same compact row");
}

#[gpui::test]
fn daily_summary_reopen_list_collapses_by_default_and_expands(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let intro = "Bilingual /zh/ pages and social preview images are live on main.";
    let mut body = intro.to_owned();
    let mut numbers = Vec::new();
    let mut items = Vec::new();
    for n in 10..=21 {
        let line = format!("FEN-{n} Compact result line number {n} with extra details to test single-line truncation");
        body.push_str("\n\n");
        body.push_str(&line);
        numbers.push(n);
        items.push(crate::board::ReviewItem { number: n, end: body.len(), reopen: true });
    }
    app.update(cx, |app, cx| {
        let reqs = app.requests.get_mut("fennec").unwrap();
        for &n in &numbers {
            reqs.push(request(n, "resolved", ""));
        }
        let mut m = review_reply(13, &body, &numbers);
        m.review_items = items;
        app.main.channel.messages.push(m);
        cx.notify();
    });
    cx.run_until_parked();
    for n in 10..=21 {
        assert!(cx.debug_bounds(sel(format!("reopen-row-13-{n}"))).is_none(), "all rows collapsed by default: {n}");
    }
    let list = cx.debug_bounds("reopen-list-13").expect("reopen list container");
    let more = cx.debug_bounds("reopen-summary-more-13").expect("shows 'View all N items' toggle");
    assert!(
        (f32::from(more.right()) - f32::from(list.right())).abs() <= 1.0 && more.left() > list.left(),
        "collapsed toggle is right-aligned: list={list:?} more={more:?}"
    );
    assert!(cx.debug_bounds("reopen-summary-less-13").is_none());

    // Expand all rows.
    app.update(cx, |app, cx| {
        app.main.reopen_expanded.insert(("fennec".into(), 13));
        cx.notify();
    });
    cx.run_until_parked();
    for n in 10..=21 {
        assert!(cx.debug_bounds(sel(format!("reopen-row-13-{n}"))).is_some(), "all 12 rows visible after expand: {n}");
    }
    assert!(cx.debug_bounds("reopen-summary-more-13").is_none());
    let list = cx.debug_bounds("reopen-list-13").expect("reopen list container");
    let less = cx.debug_bounds("reopen-summary-less-13").expect("shows 'Show less' toggle when expanded");
    assert!(
        (f32::from(less.right()) - f32::from(list.right())).abs() <= 1.0 && less.left() > list.left(),
        "expanded toggle is right-aligned: list={list:?} less={less:?}"
    );
}

/// FEN-412: the user's report. A review list (#348) whose item is a thread
/// already done shows "✓ Done FEN-n" right after that item; an item whose
/// thread is working again shows nothing; the same thread listed in two
/// messages shows the same state in both, and reopening it brings the
/// button back in both.
#[gpui::test]
fn a_review_list_item_for_a_done_thread_says_done(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let a = "Ready:\n\n**FEN-4** · request four";
    let b = "**FEN-6** · request six";
    let d = "**FEN-1** · request one";
    let e = "**FEN-8** · request eight";
    let body = format!("{a}\n\n{b}\n\n{d}\n\n{e}");
    app.update(cx, |app, cx| {
        let requests = app.requests.get_mut("fennec").unwrap();
        requests.push(request(4, "review", ""));
        requests.push(request(6, "resolved", ""));
        requests.push(request(8, "review", ""));
        // #346: FEN-6 reported alone, marked done from here.
        app.main.channel.messages.push(review_reply(7, "**FEN-6** · request six", &[6]));
        // #348: a list with FEN-4, FEN-6 (done), FEN-1 (working) and FEN-8.
        let mut m = review_reply(8, &body, &[4, 6, 1, 8]);
        let mut end = a.len();
        m.review_items = vec![crate::board::ReviewItem { number: 4, end, reopen: false }];
        for (n, part) in [(6, b), (1, d), (8, e)] {
            end += 2 + part.len();
            m.review_items.push(crate::board::ReviewItem { number: n, end, reopen: false });
        }
        app.main.channel.messages.push(m);
        cx.notify();
    });
    cx.run_until_parked();
    let mut after = |i: usize| cx.debug_bounds(sel(format!("main-item-actions-8-{i}"))).expect("row after item");
    let (four, six, eight) = (after(0), after(1), after(3));
    let done = cx.debug_bounds("reply-marked-done-8-6").expect("✓ Done FEN-6 in the list");
    assert!(six.contains(&done.center()), "right after FEN-6's item");
    assert!(cx.debug_bounds("reply-mark-done-8-6").is_none(), "no button for a done thread");
    assert!(four.contains(&cx.debug_bounds("reply-mark-done-8-4").expect("FEN-4").center()));
    assert!(eight.contains(&cx.debug_bounds("reply-mark-done-8-8").expect("FEN-8").center()));
    assert!(
        cx.debug_bounds("reply-mark-done-8-1").is_none() && cx.debug_bounds("reply-marked-done-8-1").is_none(),
        "a working thread's item shows nothing"
    );
    assert!(cx.debug_bounds("reply-marked-done-7-6").is_some(), "#346 says Done too");

    // Reopened (working again): nothing in either; back in review: the
    // button in both, and Mark done from the list turns both Done.
    app.update(cx, |app, cx| {
        app.requests.get_mut("fennec").unwrap().iter_mut().find(|r| r.number == 6).unwrap().status = "working".into();
        cx.notify();
    });
    cx.run_until_parked();
    for m in [7, 8] {
        assert!(cx.debug_bounds(sel(format!("reply-marked-done-{m}-6"))).is_none(), "#{m}");
        assert!(cx.debug_bounds(sel(format!("reply-mark-done-{m}-6"))).is_none(), "#{m}");
    }
    app.update(cx, |app, cx| {
        app.requests.get_mut("fennec").unwrap().iter_mut().find(|r| r.number == 6).unwrap().status = "review".into();
        app.board_scope = None;
        cx.notify();
    });
    cx.run_until_parked();
    assert!(cx.debug_bounds("reply-mark-done-7-6").is_some());
    let button = cx.debug_bounds("reply-mark-done-8-6").expect("FEN-6's button in the list");
    cx.simulate_click(button.center(), Modifiers::default());
    cx.run_until_parked();
    cx.update(|window, _| window.refresh());
    cx.run_until_parked();
    for m in [7, 8] {
        assert!(cx.debug_bounds(sel(format!("reply-marked-done-{m}-6"))).is_some(), "#{m} says Done");
        assert!(cx.debug_bounds(sel(format!("reply-mark-done-{m}-6"))).is_none(), "#{m}");
    }
}

/// FEN-412: every reply listing a thread carries it, not only the newest.
#[test]
fn every_reply_listing_a_thread_carries_it() {
    use super::main_channel::review_replies;
    let messages = vec![
        review_reply(346, "**FEN-406** · input corners", &[406]),
        review_reply(348, "**FEN-404**\n\n**FEN-406**\n\n**FEN-408**", &[404, 406, 408]),
    ];
    let map = review_replies(&messages);
    assert_eq!(map.get(&346), Some(&vec![406]));
    assert_eq!(map.get(&348), Some(&vec![404, 406, 408]));
}

/// The modal's tab, if it is open.
fn tab_of(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) -> Option<super::session_modal::ModalTab> {
    app.read_with(cx, |app, _| app.session_modal.as_ref().map(|m| m.tab))
}

fn open(app: &Entity<FennecWindow>, cx: &mut VisualTestContext, n: u64) {
    cx.update(|window, cx| app.update(cx, |app, cx| app.open_thread("fennec".into(), n, window, cx)));
    cx.run_until_parked();
}

fn close(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) {
    cx.update(|window, cx| app.update(cx, |app, cx| app.close_session_modal(window, cx)));
    cx.run_until_parked();
}

fn set_status(app: &Entity<FennecWindow>, cx: &mut VisualTestContext, n: u64, status: &str) {
    app.update(cx, |app, cx| {
        let r = app.requests.get_mut("fennec").unwrap().iter_mut().find(|r| r.number == n).unwrap();
        r.status = status.into();
        r.updated = format!("{status}-now");
        cx.notify();
    });
    cx.update(|window, _| window.refresh());
    cx.run_until_parked();
}

#[gpui::test]
fn mark_done_visibility_follows_live_status_on_every_surface(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    app.update(cx, |app, _| app.board_scope = None);
    for (status, visible) in [("working", false), ("review", true), ("unknown", false), ("you", true), ("working", false), ("failed", true)] {
        set_status(&app, cx, 2, status);
        assert_eq!(cx.debug_bounds("mark-done-2").is_some(), visible, "list: {status}");
        assert_eq!(cx.debug_bounds("reply-mark-done-5-2").is_some(), visible, "channel: {status}");
        open(&app, cx, 2);
        assert_eq!(cx.debug_bounds("session-modal-done").is_some(), visible, "detail: {status}");
        close(&app, cx);
    }
}

#[gpui::test]
fn every_open_lands_on_overview(cx: &mut TestAppContext) {
    use super::session_modal::ModalTab::Overview;
    let (app, cx) = window(cx);
    app.update(cx, |app, _| app.board_scope = None);
    // FEN-1175: running (1), in review (2) and failed (3) all open on Overview.
    for n in [1, 2, 3] {
        open(&app, cx, n);
        assert_eq!(tab_of(&app, cx), Some(Overview), "thread {n}");
        assert!(cx.debug_bounds("session-modal-overview").is_some(), "thread {n}");
        close(&app, cx);
    }
}

#[gpui::test]
fn the_session_pick_is_not_remembered_across_opens(cx: &mut TestAppContext) {
    use super::session_modal::ModalTab::{Overview, Session};
    let (app, cx) = window(cx);
    // No board scope: resuming must not reach the machine's real board.
    app.update(cx, |app, _| app.board_scope = None);
    open(&app, cx, 1);
    assert_eq!(tab_of(&app, cx), Some(Overview));
    let tab = cx.debug_bounds("modal-tab-session").expect("Session tab");
    cx.simulate_click(tab.center(), Modifiers::default());
    cx.run_until_parked();
    assert_eq!(tab_of(&app, cx), Some(Session));
    // A status change while it shows doesn't switch.
    set_status(&app, cx, 1, "review");
    assert_eq!(tab_of(&app, cx), Some(Session), "a status change doesn't switch");
    // Opening it again, while shown or later, lands on Overview.
    open(&app, cx, 1);
    assert_eq!(tab_of(&app, cx), Some(Overview), "open again while shown");
    let tab = cx.debug_bounds("modal-tab-session").expect("Session tab");
    cx.simulate_click(tab.center(), Modifiers::default());
    cx.run_until_parked();
    close(&app, cx);
    set_status(&app, cx, 1, "working");
    open(&app, cx, 1);
    assert_eq!(tab_of(&app, cx), Some(Overview), "the next open");
}

#[gpui::test]
fn the_overview_peek_shows_the_agents_lines_and_opens_session(cx: &mut TestAppContext) {
    use super::session_modal::ModalTab::{Overview, Session};
    use super::thread_peek::{Peek, Run};
    let (app, cx) = window(cx);
    app.update(cx, |app, _| app.board_scope = None);
    open(&app, cx, 1);
    let detail = detailed_request(1, "working", vec![thread_msg(1, "", "Brief.".into())]);
    app.update(cx, |app, cx| {
        app.session_modal.as_mut().unwrap().detail = Some(detail);
        let line = |t: &str| vec![Run { text: t.into(), ..Run::default() }];
        app.thread_peek.insert(
            "t1".into(),
            Peek { address: "t1".into(), lines: vec![line("● Reading files"), line("  ⎿ Read 40 lines")], bg: None },
        );
        cx.notify();
    });
    cx.run_until_parked();
    assert!(cx.debug_bounds("overview-working").is_some(), "working line");
    let peek = cx.debug_bounds("overview-peek").expect("peek under the working line");
    let working = cx.debug_bounds("overview-working").unwrap();
    assert!(peek.top() >= working.bottom(), "peek sits under the working line");
    assert_eq!(tab_of(&app, cx), Some(Overview));
    cx.simulate_click(peek.center(), Modifiers::default());
    cx.run_until_parked();
    assert_eq!(tab_of(&app, cx), Some(Session), "a click on the peek opens Session");
    // Not running: no peek.
    close(&app, cx);
    set_status(&app, cx, 1, "review");
    open(&app, cx, 1);
    let detail = detailed_request(1, "review", vec![thread_msg(1, "", "Brief.".into())]);
    app.update(cx, |app, cx| {
        app.session_modal.as_mut().unwrap().detail = Some(detail);
        cx.notify();
    });
    cx.run_until_parked();
    assert!(cx.debug_bounds("overview-peek").is_none(), "no peek once in review");
}

/// FEN-548: render-layer deduplicates by message id, hides routine-opened
/// thread events, and collapses consecutive same-thread same-status events.
#[test]
fn visible_channel_messages_dedups_collapses_and_hides_routine_events() {
    use super::main_channel::visible_channel_messages;
    let mut routine_ev = event(11, 543, "unknown");
    routine_ev.event.as_mut().unwrap().trigger = "ci-main-standing-fix".into();
    let legacy_routine_ev = event(12, 544, "unknown");
    let requests = vec![
        Request { number: 1, status: "resolved".into(), ..Default::default() },
        Request { number: 544, status: "resolved".into(), trigger: "ci-main-standing-fix".into(), ..Default::default() },
    ];
    let messages = vec![
        // Consecutive events for thread 1 (even with different stored statuses)
        // both resolve to "resolved" (Done) and collapse to the latest one (id 2).
        event(1, 1, "unknown"),
        event(2, 1, "review"),
        // Duplicate message id is skipped.
        event(2, 1, "review"),
        // Routine-opened thread events (both explicit trigger and request trigger) are hidden.
        routine_ev,
        legacy_routine_ev,
        // Another consecutive event for thread 1 right after hidden routine events
        // still collapses with id 2, keeping id 13.
        event(13, 1, "resolved"),
        // Non-consecutive event after a reply stays visible.
        reply(14, "Done"),
        event(15, 1, "resolved"),
    ];
    let got: Vec<u64> = visible_channel_messages(&messages, Some(&requests))
        .into_iter()
        .map(|m| m.id)
        .collect();
    assert_eq!(got, vec![13, 14, 15]);

    // FEN-548 follow-up: within a contiguous run of thread-event rows, each
    // thread appears only once at its newest position even when another thread's
    // event sits between its failed and retried/working events.
    let interleaved = vec![
        event(201, 627, "failed"),
        event(202, 647, "failed"),
        event(203, 559, "review"),
        event(204, 647, "working"),
        event(205, 627, "working"),
    ];
    let interleaved_reqs = vec![
        Request { number: 627, status: "working".into(), ..Default::default() },
        Request { number: 647, status: "working".into(), ..Default::default() },
        Request { number: 559, status: "review".into(), ..Default::default() },
    ];
    let got: Vec<u64> = visible_channel_messages(&interleaved, Some(&interleaved_reqs))
        .into_iter()
        .map(|m| m.id)
        .collect();
    assert_eq!(got, vec![203, 204, 205]);
}

#[test]
fn visible_channel_messages_hide_cached_reply_failures() {
    let messages = vec![
        MainMessage { id: 1, agent: true, author: "owner".into(), notice: "reply_failed".into(), ..Default::default() },
        MainMessage { id: 2, agent: true, author: "owner".into(), notice: "reply_retrying".into(), ..Default::default() },
        MainMessage { id: 3, agent: false, author: "owner".into(), notice: "reply_failed".into(), ..Default::default() },
        reply(4, "Recovered reply"),
    ];
    let visible: Vec<u64> = super::main_channel::visible_channel_messages(&messages, None)
        .into_iter().map(|message| message.id).collect();
    assert_eq!(visible, vec![3, 4]);
}

#[test]
fn sign_in_notices_for_unanswered_messages_hide_under_the_local_hint() {
    // FEN-922: the owner's notice after the person's waiting message and the
    // channel's own "Sign in to an agent" hint said the same thing twice.
    let sign_in = |id| MainMessage { id, agent: true, author: "owner".into(), notice: "agent_sign_in".into(), ..Default::default() };
    let person = |id| MainMessage { id, author: "Fennec Patrol QA".into(), body: "hello".into(), ..Default::default() };
    let messages = vec![sign_in(1), reply(2, "Answered"), person(3), sign_in(4)];
    let mut visible = super::main_channel::visible_channel_messages(&messages, None);
    super::main_channel::hide_sign_in_notices_under_hint(&mut visible, Some(2));
    let ids: Vec<u64> = visible.into_iter().map(|message| message.id).collect();
    // The notice before the last answer stays as history.
    assert_eq!(ids, vec![1, 2, 3]);
    let mut visible = super::main_channel::visible_channel_messages(&messages, None);
    super::main_channel::hide_sign_in_notices_under_hint(&mut visible, None);
    let ids: Vec<u64> = visible.into_iter().map(|message| message.id).collect();
    assert_eq!(ids, vec![2, 3]);
}

#[test]
fn main_channel_prepend_deduplicates_ids() {
    let mut ch = MainChannel {
        messages: vec![reply(10, "newer")],
        ..Default::default()
    };
    ch.prepend(MainChannel {
        messages: vec![reply(5, "older"), reply(5, "dup"), reply(10, "overlap"), reply(3, "earliest")],
        older: true,
        ..Default::default()
    });
    let ids: Vec<u64> = ch.messages.iter().map(|m| m.id).collect();
    assert_eq!(ids, vec![3, 5, 10]);
    assert!(ch.older);
}

#[gpui::test]
fn duplicate_and_routine_thread_events_do_not_render_twice(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    app.update(cx, |app, _| app.board_scope = None);
    app.update(cx, |app, cx| {
        let mut reqs = app.requests["fennec"].clone();
        reqs.push(Request {
            number: 543,
            title: "CI fix".into(),
            status: "resolved".into(),
            trigger: "ci-main-standing-fix".into(),
            ..Default::default()
        });
        reqs.iter_mut().find(|r| r.number == 2).unwrap().status = "resolved".into();
        requests_read(app, reqs, cx);
        app.main.channel.messages = vec![
            event(100, 2, "unknown"),
            event(101, 2, "unknown"),
            event(102, 543, "unknown"),
            event(103, 543, "unknown"),
        ];
        cx.notify();
    });
    cx.run_until_parked();
    assert!(cx.debug_bounds("main-event-100").is_none(), "earlier consecutive duplicate collapsed");
    assert!(cx.debug_bounds("main-event-101").is_some(), "latest human thread event shown once");
    assert!(cx.debug_bounds("main-event-102").is_none(), "routine thread event hidden");
    assert!(cx.debug_bounds("main-event-103").is_none(), "routine thread event hidden");
}

/// FEN-548 follow-up: a thread with failed -> retry/working events separated by
/// another thread's event in the same consecutive event run renders only once,
/// at its newest position, showing its current board status.
#[gpui::test]
fn interleaved_thread_events_collapse_to_newest_row(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    app.update(cx, |app, _| app.board_scope = None);
    app.update(cx, |app, cx| {
        let mut reqs = app.requests["fennec"].clone();
        reqs.push(Request {
            number: 627,
            title: "Plan verification".into(),
            status: "working".into(),
            ..Default::default()
        });
        reqs.push(Request {
            number: 647,
            title: "Cloud browser profile".into(),
            status: "working".into(),
            ..Default::default()
        });
        reqs.push(Request {
            number: 559,
            title: "Embedded VNC".into(),
            status: "review".into(),
            ..Default::default()
        });
        requests_read(app, reqs, cx);
        app.main.channel.messages = vec![
            event(201, 627, "failed"),
            event(202, 647, "failed"),
            event(203, 559, "review"),
            event(204, 647, "working"),
            event(205, 627, "working"),
        ];
        cx.notify();
    });
    cx.run_until_parked();
    assert!(cx.debug_bounds("main-event-201").is_none(), "earlier FEN-627 row collapsed");
    assert!(cx.debug_bounds("main-event-202").is_none(), "earlier FEN-647 row collapsed");
    let b559 = cx.debug_bounds("main-event-203").expect("FEN-559 stays visible");
    let b647 = cx.debug_bounds("main-event-204").expect("newest FEN-647 stays visible");
    let b627 = cx.debug_bounds("main-event-205").expect("newest FEN-627 stays visible");
    assert!(b559.origin.y < b647.origin.y && b647.origin.y < b627.origin.y, "rows stay in newest-event order");
    assert!(cx.debug_bounds("main-event-status-203-review").is_some());
    assert!(cx.debug_bounds("main-event-status-204-working").is_some());
    assert!(cx.debug_bounds("main-event-status-205-working").is_some());
}

/// FEN-584: helper to build a detailed thread with `origin`, a folded brief,
/// earlier messages, and a final report.
fn detailed_request(number: u64, status: &str, messages: Vec<crate::board::Message>) -> Request {
    Request {
        number,
        title: format!("Request {number}"),
        status: status.into(),
        agent: "claude".into(),
        origin: Some(crate::board::Origin {
            author: "jordanlee".into(),
            body: "Please fix this issue and report back.".into(),
            at: "2026-12-02T08:00:00Z".into(),
            ..Default::default()
        }),
        messages,
        ..Default::default()
    }
}

fn thread_msg(id: u64, agent: &str, body: String) -> crate::board::Message {
    crate::board::Message {
        id,
        author: if agent.is_empty() { "jordanlee".into() } else { agent.into() },
        agent: agent.into(),
        at: "2026-12-02T08:10:00Z".into(),
        body,
        ..Default::default()
    }
}

fn long_markdown(heading: &str, lines: usize) -> String {
    let mut s = format!("{heading}\n\n");
    for i in 1..=lines {
        s.push_str(&format!("- Line {i}: details about the change and verification step.\n"));
    }
    s
}

#[gpui::test]
fn overview_opens_at_start_of_long_final_report(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    app.update(cx, |app, _| {
        app.board_scope = None;
        app.requests.get_mut("fennec").unwrap().push(request(4, "resolved", ""));
    });
    for (n, status) in [(2, "review"), (4, "resolved")] {
        open(&app, cx, n);
        let detail = detailed_request(
            n,
            status,
            vec![
                thread_msg(1, "", "Owner agent brief for the worker.".into()),
                thread_msg(2, "claude", long_markdown("Earlier progress update", 30)),
                thread_msg(3, "claude", long_markdown("Final report first line", 60)),
            ],
        );
        app.update(cx, |app, cx| {
            app.session_modal.as_mut().unwrap().detail = Some(detail);
            cx.notify();
        });
        cx.run_until_parked();

        let view = cx.debug_bounds("overview-conversation").expect("overview list");
        let last = cx.debug_bounds("main-message-m3").expect("final report bubble");
        let (offset, max) = app.read_with(cx, |app, _| {
            let s = &app.session_modal.as_ref().unwrap().scroll;
            (s.offset().y, s.max_offset().y)
        });
        assert!(max > px(200.0), "conversation should scroll ({status})");
        assert!(offset < px(-10.0), "should not stop at top of conversation ({status}): offset={offset:?}");
        assert!(offset > -max + px(50.0), "should not jump to bottom of long report ({status}): offset={offset:?}, max={max:?}");
        assert!(
            last.top() >= view.top() && last.top() - view.top() < px(80.0),
            "final report should start near top of overview ({status}): last.top={:?}, view.top={:?}",
            last.top(),
            view.top()
        );
        assert!(
            last.bottom() > view.bottom(),
            "long final report should extend past the viewport ({status})"
        );
        // FEN-584: after `skeleton::reveal`'s 150 ms crossfade finishes, the
        // scroll position must stay anchored at the start of the final report
        // (not reset to 0 when the swap's leaving overlay disappears).
        std::thread::sleep(std::time::Duration::from_millis(200));
        cx.update(|window, _| window.refresh());
        cx.run_until_parked();
        let after_reveal = app.read_with(cx, |app, _| {
            app.session_modal.as_ref().unwrap().scroll.offset().y
        });
        assert!(
            (after_reveal - offset).abs() <= px(1.0),
            "scroll offset must survive skeleton::reveal completion ({status}): before={offset:?}, after={after_reveal:?}"
        );
        close(&app, cx);
    }
}

#[gpui::test]
fn overview_clamps_to_bottom_for_short_final_report(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    app.update(cx, |app, _| app.board_scope = None);
    open(&app, cx, 2);
    let detail = detailed_request(
        2,
        "review",
        vec![
            thread_msg(1, "", "Owner agent brief.".into()),
            thread_msg(2, "claude", long_markdown("Earlier long investigation", 50)),
            thread_msg(3, "claude", "Done, fixed in main.".into()),
        ],
    );
    app.update(cx, |app, cx| {
        app.session_modal.as_mut().unwrap().detail = Some(detail);
        cx.notify();
    });
    cx.run_until_parked();

    let (offset, max) = app.read_with(cx, |app, _| {
        let s = &app.session_modal.as_ref().unwrap().scroll;
        (s.offset().y, s.max_offset().y)
    });
    assert!(max > px(100.0), "conversation should scroll");
    assert!(
        (offset - (-max)).abs() <= px(1.0),
        "short final report should clamp cleanly to bottom: offset={offset:?}, -max={:?}",
        -max
    );
}

#[gpui::test]
fn overview_keeps_following_bottom_for_working_thread(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    app.update(cx, |app, _| app.board_scope = None);
    open(&app, cx, 1);
    let tab = cx.debug_bounds("modal-tab-overview").expect("Overview tab");
    cx.simulate_click(tab.center(), Modifiers::default());
    cx.run_until_parked();

    let mut detail = detailed_request(
        1,
        "working",
        vec![
            thread_msg(1, "", "Owner agent brief.".into()),
            thread_msg(2, "claude", long_markdown("Streaming progress", 60)),
        ],
    );
    app.update(cx, |app, cx| {
        app.session_modal.as_mut().unwrap().detail = Some(detail.clone());
        cx.notify();
    });
    cx.run_until_parked();

    let (offset, max) = app.read_with(cx, |app, _| {
        let s = &app.session_modal.as_ref().unwrap().scroll;
        (s.offset().y, s.max_offset().y)
    });
    assert!(max > px(200.0), "working conversation should scroll");
    assert!(
        (offset - (-max)).abs() <= px(1.0),
        "working thread stays at bottom: offset={offset:?}, -max={:?}",
        -max
    );

    // A new report arrives and the thread transitions to review while at bottom:
    // it lands at the start of the new final report.
    detail.status = "review".into();
    detail.messages.push(thread_msg(3, "claude", long_markdown("Final report", 60)));
    app.update(cx, |app, cx| {
        app.session_modal.as_mut().unwrap().detail = Some(detail);
        cx.notify();
    });
    cx.run_until_parked();

    let view = cx.debug_bounds("overview-conversation").expect("overview list");
    let last = cx.debug_bounds("main-message-m3").expect("final report bubble");
    let (offset, max) = app.read_with(cx, |app, _| {
        let s = &app.session_modal.as_ref().unwrap().scroll;
        (s.offset().y, s.max_offset().y)
    });
    assert!(offset > -max + px(50.0), "final report should land at its start, not bottom");
    assert!(
        last.top() >= view.top() && last.top() - view.top() < px(80.0),
        "final report should start near top: last.top={:?}, view.top={:?}",
        last.top(),
        view.top()
    );
}

#[gpui::test]
fn overview_lands_at_start_of_async_parsed_large_markdown_report(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    app.update(cx, |app, _| {
        app.board_scope = None;
        app.requests.get_mut("fennec").unwrap().push(request(5, "resolved", ""));
    });
    open(&app, cx, 5);
    // > 4 KB forces TextViewState::markdown onto its background parser so the
    // first frame lays out with 0 height before expanding on a later frame.
    let huge_report = long_markdown("Large async final report", 160);
    assert!(huge_report.len() > 8 * 1024);
    let detail = detailed_request(
        5,
        "resolved",
        vec![
            thread_msg(1, "", "Owner agent brief.".into()),
            thread_msg(2, "claude", huge_report),
        ],
    );
    app.update(cx, |app, cx| {
        app.session_modal.as_mut().unwrap().detail = Some(detail);
        cx.notify();
    });
    // Wait for background Markdown parsing and skeleton reveal to settle.
    cx.run_until_parked();
    std::thread::sleep(std::time::Duration::from_millis(200));
    cx.update(|window, _| window.refresh());
    cx.run_until_parked();

    let view = cx.debug_bounds("overview-conversation").expect("overview list");
    let last = cx.debug_bounds("main-message-m2").expect("large final report bubble");
    let (offset, max) = app.read_with(cx, |app, _| {
        let s = &app.session_modal.as_ref().unwrap().scroll;
        (s.offset().y, s.max_offset().y)
    });
    assert!(max > px(400.0), "large report should scroll: max={max:?}");
    assert!(offset < px(-10.0), "large async report must scroll past origin+brief: offset={offset:?}");
    assert!(offset > -max + px(50.0), "large async report must not jump to bottom: offset={offset:?}, max={max:?}");
    assert!(
        last.top() >= view.top() && last.top() - view.top() < px(80.0),
        "large async report should start near top of overview: last.top={:?}, view.top={:?}",
        last.top(),
        view.top()
    );
}

/// FEN-608: Esc closes the detail from its Overview, as the modal's focus
/// comment promised; on the Session tab it stays with the terminal.
#[gpui::test]
fn escape_closes_the_overview_but_not_the_session_tab(cx: &mut TestAppContext) {
    use super::session_modal::ModalTab::{Overview, Session};
    let (app, cx) = window(cx);
    app.update(cx, |app, _| app.board_scope = None);
    open(&app, cx, 2);
    assert_eq!(tab_of(&app, cx), Some(Overview));
    cx.simulate_keystrokes("escape");
    cx.run_until_parked();
    assert_eq!(tab_of(&app, cx), None, "Esc closed the Overview");
    // FEN-1175: every open lands on Overview; pick Session to reach the terminal.
    open(&app, cx, 1);
    assert_eq!(tab_of(&app, cx), Some(Overview));
    cx.update(|window, cx| app.update(cx, |app, cx| app.pick_modal_tab(Session, window, cx)));
    cx.run_until_parked();
    assert_eq!(tab_of(&app, cx), Some(Session));
    cx.simulate_keystrokes("escape");
    cx.run_until_parked();
    assert_eq!(tab_of(&app, cx), Some(Session), "the terminal keeps Esc");
}

/// FEN-1175: a long working conversation already read, then the agent's
/// peek arrives (the real order: the thread is read before the cloud peek).
/// The peek must be on screen at the bottom, not below the fold.
#[gpui::test]
fn a_peek_arriving_after_a_long_conversation_is_on_screen(cx: &mut TestAppContext) {
    use super::thread_peek::{Peek, Run};
    let (app, cx) = window(cx);
    app.update(cx, |app, _| app.board_scope = None);
    open(&app, cx, 1);
    let detail = detailed_request(
        1,
        "working",
        vec![
            thread_msg(1, "", "Brief.".into()),
            thread_msg(2, "claude", long_markdown("Progress", 40)),
            thread_msg(3, "claude", long_markdown("More progress", 40)),
        ],
    );
    app.update(cx, |app, cx| {
        app.session_modal.as_mut().unwrap().detail = Some(detail);
        cx.notify();
    });
    cx.run_until_parked();
    cx.update(|window, _| window.refresh());
    cx.run_until_parked();
    app.update(cx, |app, cx| {
        let line = |t: &str| vec![Run { text: t.into(), ..Run::default() }];
        let lines = (1..=6).map(|i| line(&format!("● output line {i}"))).collect();
        app.thread_peek.insert("t1".into(), Peek { address: "t1".into(), lines, bg: None });
        cx.notify();
    });
    cx.run_until_parked();
    cx.update(|window, _| window.refresh());
    cx.run_until_parked();
    let view = cx.debug_bounds("overview-conversation").expect("overview list");
    let peek = cx.debug_bounds("overview-peek").expect("peek drawn");
    let working = cx.debug_bounds("overview-working").expect("working line");
    // Six lines of 11.5 px text, not squeezed to nothing.
    assert!(peek.size.height > px(60.0), "peek squeezed: {peek:?}");
    assert!(peek.top() >= working.bottom(), "peek sits under the working line");
    assert!(peek.bottom() <= view.bottom() + px(1.0), "peek below the fold: peek={peek:?} view={view:?}");
    assert!(peek.top() >= view.top(), "peek above the view");
}
