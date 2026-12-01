//! FEN-430: a Sessions card that changes group slides there from where it
//! was (its old slot closing, the new one opening), a card that leaves the
//! list fades out where it was, and the motion ends within 240 ms. The
//! list's clock is held (`glide::hold_clock`) so each frame is exact.

use super::glide;
use super::{FennecWindow, Route};
use crate::board::{Project, Request};
use gpui::{Entity, Pixels, TestAppContext, VisualTestContext, px, size};

fn request(number: u64, status: &str) -> Request {
    Request { number, title: format!("Request {number}"), status: status.into(), ..Default::default() }
}

/// Four running threads in the shown project; no board scope, so nothing polls.
fn window(cx: &mut TestAppContext) -> (Entity<FennecWindow>, &mut VisualTestContext) {
    cx.update(gpui_base::init);
    glide::hold_clock("freeze");
    let (app, cx) = cx.add_window_view(|window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        // FEN-470: the pane opens on Agenda; these look at Sessions.
        app.side_tab = super::SideTab::Sessions;
        app.board_scope = None;
        app.projects = vec![Project { id: "fennec".into(), name: "fennec".into(), key: "FEN".into(), ..Default::default() }];
        app.requests.insert("fennec".into(), (1..=4).map(|n| request(n, "working")).collect());
        app.route = Some(Route::Project("fennec".into()));
        app
    });
    cx.simulate_resize(size(px(1200.0), px(800.0)));
    cx.run_until_parked();
    redraw(&app, cx);
    (app, cx)
}

fn redraw(app: &Entity<FennecWindow>, cx: &mut VisualTestContext) {
    app.update(cx, |_, cx| cx.notify());
    cx.run_until_parked();
}

fn set_status(app: &Entity<FennecWindow>, cx: &mut VisualTestContext, number: u64, status: &str) {
    app.update(cx, |app, cx| {
        let all = app.requests.get_mut("fennec").expect("requests");
        all.iter_mut().find(|r| r.number == number).expect("request").status = status.into();
        cx.notify();
    });
    cx.run_until_parked();
}

/// Draws the list with its clock `seconds` past the freeze.
fn at(app: &Entity<FennecWindow>, cx: &mut VisualTestContext, seconds: f32) {
    glide::hold_clock(&seconds.to_string());
    redraw(app, cx);
}

fn top(cx: &mut VisualTestContext, selector: &'static str) -> Option<Pixels> {
    cx.debug_bounds(selector).map(|b| b.top())
}

#[gpui::test]
fn a_card_slides_to_its_new_group_and_lands_in_240_ms(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let was = top(cx, "session-card-4").expect("card 4");
    let first = top(cx, "session-card-1").expect("card 1");
    assert!(was > first);
    assert!(top(cx, "side-group-review").is_none());

    // FEN-4 goes to review: sorted first, under a new "In review" label.
    set_status(&app, cx, 4, "review");
    let start = top(cx, "session-card-4").expect("card 4 drawn");
    assert!((start - was).abs() < px(1.0), "starts where it was: {start:?} vs {was:?}");

    at(&app, cx, glide::SECONDS / 4.0);
    let quarter = top(cx, "session-card-4").expect("card 4 drawn");
    assert!(quarter < start, "on its way up: {quarter:?}");

    at(&app, cx, glide::SECONDS);
    let landed = top(cx, "session-card-4").expect("card 4 drawn");
    let label = top(cx, "side-group-review").expect("review label");
    let running = top(cx, "side-group-working").expect("running label");
    assert!(landed > label && landed < running, "under In review, above Running: {landed:?}");
    // Nothing asks for frames any more.
    app.read_with(cx, |app, _| assert!(!app.queue_glide.borrow().fading()));
    glide::hold_clock("off");
}

#[gpui::test]
fn a_card_that_leaves_fades_out_where_it_was(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let was = top(cx, "session-card-2").expect("card 2");
    let below = top(cx, "session-card-3").expect("card 3");

    set_status(&app, cx, 2, "resolved");
    // Its copy is still drawn in its place; the card under it starts from
    // where it was and glides up into the slot.
    let ghost = top(cx, "session-card-2").expect("fading copy drawn");
    assert!((ghost - was).abs() < px(1.0), "{ghost:?} vs {was:?}");
    assert!((top(cx, "session-card-3").unwrap() - below).abs() < px(1.0));

    at(&app, cx, glide::LEAVE_SECONDS / 2.0);
    assert!(top(cx, "session-card-3").unwrap() < below, "closing the slot");

    at(&app, cx, glide::LEAVE_SECONDS);
    assert!(top(cx, "session-card-2").is_none(), "gone once faded");
    assert!((top(cx, "session-card-3").unwrap() - was).abs() < px(1.0), "card 3 in card 2's place");
    app.read_with(cx, |app, _| assert!(!app.queue_glide.borrow().fading()));
    glide::hold_clock("off");
}

#[gpui::test]
fn the_group_count_rolls_then_rests(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    assert!(top(cx, "side-group-working-count").is_some());
    set_status(&app, cx, 1, "resolved");
    app.read_with(cx, |app, _| assert!(app.queue_glide.borrow().fading(), "rolling 4 → 3"));
    at(&app, cx, glide::ROLL_SECONDS);
    app.read_with(cx, |app, _| assert!(!app.queue_glide.borrow().fading()));
    glide::hold_clock("off");
}
