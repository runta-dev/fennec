//! FEN-322: switching to another project and back shows the channel as it
//! was left, at once: its messages, its draft and its scroll position. Only
//! what is newer is read then, and merged in.

use super::request_attachments::main_draft;
use super::{FennecWindow, Route};
use crate::board::{MainChannel, MainMessage, Project};
use gpui::{point, px, size, Entity, TestAppContext, VisualTestContext};

fn message(id: u64, agent: bool) -> MainMessage {
    MainMessage {
        id,
        agent,
        author: if agent { "owner agent" } else { "jordanlee" }.into(),
        at: "2026-12-01T03:00:00Z".into(),
        body: format!("Message {id}"),
        ..Default::default()
    }
}

fn channel(count: u64) -> MainChannel {
    MainChannel {
        messages: (1..=count).map(|id| message(id, id % 2 == 0)).collect(),
        working: false,
        next: count + 1,
        ..Default::default()
    }
}

fn project(id: &str, key: &str) -> Project {
    Project { id: id.into(), name: id.into(), key: key.into(), ..Default::default() }
}

/// Alpha's channel is shown and loaded (40 messages, taller than the
/// window); beta has never been shown. No board scope, so nothing polls and
/// whatever shows comes from what the window kept.
fn window(cx: &mut TestAppContext) -> (Entity<FennecWindow>, &mut VisualTestContext) {
    cx.update(gpui_base::init);
    let (app, cx) = cx.add_window_view(|window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        // Nothing reads a board: without this, `go` refreshes from the
        // Fennec running on the test machine and replaces the projects.
        app.board_scope = None;
        app.projects = vec![project("alpha", "AL"), project("beta", "BE")];
        app.route = Some(Route::Project("alpha".into()));
        app.main.switch_channel(main_draft("alpha"), window, cx);
        app.main.project = Some("alpha".into());
        app.main.polling = Some("alpha".into());
        app.main.loaded = true;
        app.main.channel = channel(40);
        app
    });
    cx.simulate_resize(size(px(1200.0), px(800.0)));
    cx.run_until_parked();
    (app, cx)
}

fn go(app: &Entity<FennecWindow>, cx: &mut VisualTestContext, project: &str) {
    cx.update(|window, cx| {
        app.update(cx, |app, cx| app.go(Route::Project(project.into()), window, cx));
    });
}

#[gpui::test]
fn sidebar_preview_survives_switches_and_out_of_order_reads(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    cx.update(|_, cx| {
        app.update(cx, |app, cx| {
            app.show_main(channel(40), false, cx);
            assert_eq!(app.main_preview("alpha").as_deref(), Some("Message 40"));
            assert!(!app.update_main_preview("alpha", 39, "Old poll"));
        });
    });
    for _ in 0..3 {
        go(&app, cx, "beta");
        app.read_with(cx, |app, _| assert_eq!(app.main_preview("alpha").as_deref(), Some("Message 40")));
        go(&app, cx, "alpha");
        app.read_with(cx, |app, _| assert_eq!(app.main_preview("alpha").as_deref(), Some("Message 40")));
    }
    go(&app, cx, "beta");
    cx.update(|_, cx| {
        app.update(cx, |app, _| {
            assert!(app.update_main_preview("alpha", 43, "Newest agent reply"));
        });
    });
    go(&app, cx, "alpha");
    cx.update(|_, cx| {
        app.update(cx, |app, cx| {
            assert_eq!(app.main_preview("alpha").as_deref(), Some("Newest agent reply"));
            app.show_main(channel(41), true, cx);
            assert_eq!(app.main_preview("alpha").as_deref(), Some("Newest agent reply"));
            app.show_main(channel(43), true, cx);
            assert_eq!(app.main_preview("alpha").as_deref(), Some("Message 43"));
            assert!(!app.update_main_preview("alpha", 43, "Newest agent reply"));
        });
    });
    go(&app, cx, "beta");
    app.read_with(cx, |app, _| assert_eq!(app.main_preview("alpha").as_deref(), Some("Message 43")));
}

#[gpui::test]
fn sidebar_preview_uses_the_same_rule_after_reload(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let body = format!("  {}  ", "é".repeat(250));
    let expected = "é".repeat(200);
    cx.update(|_, cx| {
        app.update(cx, |app, cx| {
            let head: crate::board::MainHead = serde_json::from_value(serde_json::json!({
                "next": 44, "agent": 40, "preview": expected,
            })).unwrap();
            app.update_main_preview("alpha", head.next, &head.preview);
            let mut latest = message(41, false);
            latest.body = body;
            let mut event = message(43, true);
            event.system = true;
            let mut blank = message(42, true);
            blank.body = " \n ".into();
            let read = MainChannel {
                messages: vec![latest, event, message(40, true), blank],
                next: 44,
                ..Default::default()
            };
            app.show_main(read.clone(), false, cx);
            assert_eq!(app.main_preview("alpha"), Some(expected.clone()));
            app.main.reset_unread(Default::default());
            app.show_main(read, false, cx);
            assert_eq!(app.main_preview("alpha"), Some(expected.clone()));
            assert!(!app.update_main_preview("alpha", head.next, &head.preview));
            app.show_main(MainChannel {
                messages: vec![MainMessage { id: 44, system: true, body: "Event".into(), ..Default::default() }],
                next: 45,
                ..Default::default()
            }, false, cx);
            assert_eq!(app.main_preview("alpha"), Some(expected));
        });
    });
}

#[gpui::test]
fn switching_back_shows_the_channel_at_once(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    app.update(cx, |app, cx| {
        app.main.scroll.scroll_to_bottom();
        cx.notify();
    });
    cx.run_until_parked();
    assert!(cx.debug_bounds("main-message-40").is_some(), "alpha's newest message shows");
    cx.update(|window, cx| {
        app.update(cx, |app, cx| {
            app.main.input.update(cx, |input, cx| input.set_value("Half a thought", window, cx));
        });
    });

    go(&app, cx, "beta");
    cx.run_until_parked();
    app.read_with(cx, |app, cx| {
        assert_eq!(app.main.project.as_deref(), Some("beta"));
        assert!(app.main.channel.messages.is_empty(), "beta has its own channel");
        assert!(app.main.input.read(cx).value().is_empty(), "beta has its own draft");
        assert_eq!(app.main.kept["alpha"].channel.messages.len(), 40, "alpha is kept");
    });
    assert!(cx.debug_bounds("main-message-40").is_none());

    go(&app, cx, "alpha");
    // The first frame after switching back already has the history: no
    // empty list waiting for a read.
    app.read_with(cx, |app, cx| {
        assert!(app.main.loaded, "shown from what was kept, not reloading");
        assert_eq!(app.main.channel.messages.len(), 40);
        assert_eq!(app.main.input.read(cx).value().as_ref(), "Half a thought");
        assert!(!app.main.kept.contains_key("alpha"));
    });
    cx.run_until_parked();
    assert!(cx.debug_bounds("main-message-40").is_some(), "history shows again");
}

#[gpui::test]
fn switching_back_keeps_the_scroll_position(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let scrolled = app.read_with(cx, |app, _| {
        let max = app.main.scroll.max_offset().y;
        assert!(max > px(200.0), "40 messages overflow the window");
        let y = -(max - px(150.0));
        app.main.scroll.set_offset(point(px(0.0), y));
        y
    });
    cx.run_until_parked();
    go(&app, cx, "beta");
    cx.run_until_parked();
    go(&app, cx, "alpha");
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        assert_eq!(app.main.scroll.offset().y, scrolled, "where it was left");
    });

    // Newer messages read on the way back are merged in, and the list
    // stays where the person left it.
    cx.update(|_, cx| {
        app.update(cx, |app, cx| {
            let delta = MainChannel { messages: vec![message(41, true)], working: true, next: 42, ..Default::default() };
            app.show_main(delta, true, cx);
        });
    });
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        assert_eq!(app.main.channel.messages.len(), 41);
        assert_eq!(app.main.channel.messages[0].id, 1, "the kept history is still there");
        assert!(app.main.channel.working);
        assert_eq!(app.main.scroll.offset().y, scrolled);
    });
}

#[gpui::test]
fn a_channel_left_at_the_bottom_comes_back_at_the_bottom(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    cx.update(|_, cx| {
        app.update(cx, |app, cx| {
            app.main.scroll.scroll_to_bottom();
            cx.notify();
        });
    });
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        let max = app.main.scroll.max_offset().y;
        assert!(max > px(0.0));
        assert_eq!(app.main.scroll.offset().y, -max, "left at the bottom");
    });
    go(&app, cx, "beta");
    cx.run_until_parked();
    go(&app, cx, "alpha");
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        let max = app.main.scroll.max_offset().y;
        assert!(max > px(0.0));
        assert_eq!(app.main.scroll.offset().y, -max);
    });
}

#[test]
fn merge_takes_a_delta_or_the_whole_channel() {
    let mut kept = channel(3);
    kept.merge(MainChannel { messages: vec![message(4, true)], working: true, next: 5, ..Default::default() });
    assert_eq!(kept.messages.iter().map(|m| m.id).collect::<Vec<_>>(), [1, 2, 3, 4]);
    assert!(kept.working);
    // A board without the delta routes sends everything: nothing twice.
    kept.merge(channel(5));
    assert_eq!(kept.messages.iter().map(|m| m.id).collect::<Vec<_>>(), [1, 2, 3, 4, 5]);
    assert!(!kept.working);
    assert_eq!(kept.next, 6);
    assert_eq!(kept.last_id(), 5);
}

/// FEN-358: messages `from..=to`, with more history before them.
fn page(from: u64, to: u64, older: bool) -> MainChannel {
    MainChannel {
        messages: (from..=to).map(|id| message(id, id % 2 == 0)).collect(),
        next: to + 1,
        older,
        ..Default::default()
    }
}

#[test]
fn an_earlier_page_goes_in_front_once() {
    let mut shown = page(4, 6, true);
    shown.prepend(page(1, 4, false));
    assert_eq!(shown.messages.iter().map(|m| m.id).collect::<Vec<_>>(), [1, 2, 3, 4, 5, 6]);
    assert!(!shown.older, "the board said nothing is left");
    // A delta read after it keeps what the page said.
    let mut later = page(40, 41, true);
    later.merge(MainChannel { messages: vec![message(42, true)], next: 43, ..Default::default() });
    assert!(later.older, "a delta doesn't say anything about history");
}

#[gpui::test]
fn an_earlier_page_keeps_the_view_still(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    cx.update(|_, cx| {
        app.update(cx, |app, cx| {
            app.main.channel = page(41, 80, true);
            app.main.scroll.scroll_to_bottom();
            cx.notify();
        });
    });
    cx.run_until_parked();
    // Scrolled up to near the top, where the earlier page is read.
    app.read_with(cx, |app, _| app.main.scroll.set_offset(point(px(0.0), px(-130.0))));
    cx.update(|_, cx| app.update(cx, |_, cx| cx.notify()));
    cx.run_until_parked();
    let before = cx.debug_bounds("main-message-45").expect("message 45 shows").top();

    cx.update(|_, cx| {
        app.update(cx, |app, cx| {
            app.main.put_older(page(11, 40, true));
            cx.notify();
        });
    });
    cx.run_until_parked();
    let after = cx.debug_bounds("main-message-45").expect("message 45 still shows").top();
    assert!((after - before).abs() < px(1.0), "no jump: {before:?} → {after:?}");
    app.read_with(cx, |app, _| {
        assert_eq!(app.main.channel.messages.first().map(|m| m.id), Some(11));
        assert!(app.main.channel.older);
    });
    assert!(cx.debug_bounds("main-message-40").is_some(), "the earlier page is in the list");
}

/// FEN-620: scrolled to the very top, the anchor was the first message's
/// time divider. An earlier page close in time takes that divider away, so
/// the anchor pointed one item too far up and the view dropped by about a
/// message (seen on Jarvis: ~95 px).
#[gpui::test]
fn an_earlier_page_keeps_the_view_still_from_the_very_top(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    cx.update(|_, cx| {
        app.update(cx, |app, cx| {
            app.main.channel = page(41, 80, true);
            app.main.scroll.scroll_to_bottom();
            cx.notify();
        });
    });
    cx.run_until_parked();
    app.read_with(cx, |app, _| app.main.scroll.set_offset(point(px(0.0), px(0.0))));
    cx.update(|_, cx| app.update(cx, |_, cx| cx.notify()));
    cx.run_until_parked();
    let before = cx.debug_bounds("main-message-41").expect("message 41 shows").top();

    cx.update(|_, cx| {
        app.update(cx, |app, cx| {
            app.main.put_older(page(11, 40, true));
            cx.notify();
        });
    });
    cx.run_until_parked();
    let after = cx.debug_bounds("main-message-41").expect("message 41 still shows").top();
    assert!((after - before).abs() < px(1.0), "no jump: {before:?} → {after:?}");
}

#[gpui::test]
fn main_notify_chimes_only_when_notify_advances(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    cx.update(|_, cx| {
        app.update(cx, |app, _| {
            // First observation establishes baseline without playing a sound.
            assert!(!app.main.note_notify("alpha", 10));
            // Same notify id (e.g. a silent message arrived) does not chime.
            assert!(!app.main.note_notify("alpha", 10));
            // Advancing notify id chimes once.
            assert!(app.main.note_notify("alpha", 12));
            assert!(!app.main.note_notify("alpha", 12));
            // Board switch clears baseline so the next observation does not chime.
            app.main.reset_unread(Default::default());
            assert!(!app.main.note_notify("alpha", 12));
            assert!(app.main.note_notify("alpha", 15));
        });
    });
}

#[gpui::test]
fn show_main_plays_notifying_sound_in_same_update_under_budget(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    crate::sound::start_capture();
    cx.update(|_, cx| {
        app.update(cx, |app, cx| {
            // Simulate first load of a paged channel whose newest message is 40.
            app.main.loaded = false;
            app.main.reset_unread(Default::default());
            app.app_preferences.value.notification_sounds = true;
            app.show_main(channel(40), false, cx);

            // Older notify id reported later by main_heads must not falsely chime.
            assert!(!app.main.note_notify("alpha", 12));

            // A silent owner-agent message in show_main must not chime.
            let mut silent = message(41, true);
            silent.notify = false;
            app.show_main(
                MainChannel { messages: vec![silent], working: false, next: 42, ..Default::default() },
                true,
                cx,
            );

            // A notifying owner-agent message in show_main must chime in the same update.
            let mut loud = message(42, true);
            loud.notify = true;
            app.show_main(
                MainChannel { messages: vec![loud], working: false, next: 43, ..Default::default() },
                true,
                cx,
            );

            // Subsequent main_heads for the same id must not double-chime.
            assert!(!app.main.note_notify("alpha", 42));

            // Disabled notification_sounds suppresses playback.
            app.app_preferences.value.notification_sounds = false;
            let mut muted = message(43, true);
            muted.notify = true;
            app.show_main(
                MainChannel { messages: vec![muted], working: false, next: 44, ..Default::default() },
                true,
                cx,
            );
        });
    });
    let events = crate::sound::take_captured();
    assert_eq!(events.len(), 1, "expected exactly one chime, got {events:?}");
    assert_eq!(events[0].project, "alpha");
    assert_eq!(events[0].message_id, 42);
    assert!(
        events[0].delay_ms < 50.0,
        "trigger-to-play delay {:.2} ms exceeded 50 ms budget",
        events[0].delay_ms
    );
}

#[gpui::test]
fn disk_cache_shows_project_immediately_after_restart_without_loading_wait(cx: &mut TestAppContext) {
    let _env = super::main_channel::disk_cache::TEST_ENV.lock().unwrap_or_else(|e| e.into_inner());
    let dir = std::env::temp_dir().join(format!("fen582-disk-cache-{}", std::process::id()));
    let _ = std::fs::remove_dir_all(&dir);
    unsafe { std::env::set_var("FENNEC_DESKTOP_CHANNEL_CACHE_DIR", &dir); }

    let scope_a = crate::board::Scope("a".repeat(64));
    let scope_b = crate::board::Scope("b".repeat(64));
    let mut beta_channel = channel(80);
    beta_channel.messages[79].attachments.push(crate::board::Attachment {
        id: "1".repeat(64),
        thumbnail: "data:image/jpeg;base64,AAAA".to_owned(),
        ..Default::default()
    });
    super::main_channel::disk_cache::save_project(&scope_a.0, "beta", &beta_channel);

    // Loaded copy is bare (inline thumbnail stripped) and capped at 60 messages with older=true.
    let persisted = super::main_channel::disk_cache::load_project(&scope_a.0, "beta").expect("saved on disk");
    assert_eq!(persisted.messages.len(), 60);
    assert!(persisted.older);
    assert!(persisted.messages.last().unwrap().attachments[0].thumbnail.is_empty());
    assert!(super::main_channel::disk_cache::load_project(&scope_b.0, "beta").is_none(), "scope isolated");

    // Simulate a fresh window after restart (kept is empty).
    let (app, cx) = window(cx);
    cx.update(|window, cx| {
        app.update(cx, |app, cx| {
            app.board_scope = Some(scope_a.clone());
            assert!(app.main.kept.is_empty());
            let wait_before = app.main.wait_episode;
            app.main.switch_project("beta", Some(&scope_a), window, cx);
            assert!(app.main.loaded, "disk-cached channel must show immediately without loading wait");
            assert!(app.main.from_disk);
            assert_eq!(app.main.wait_episode, wait_before, "must not start Loading messages wait");
            assert_eq!(app.main.channel.messages.len(), 60);
            assert_eq!(app.main.channel.last_id(), 80);

            // First server refresh after disk hydration clears from_disk without spurious chime.
            crate::sound::start_capture();
            app.app_preferences.value.notification_sounds = true;
            let mut refreshed = page(51, 81, true);
            refreshed.messages.last_mut().unwrap().agent = true;
            refreshed.messages.last_mut().unwrap().notify = true;
            app.show_main(refreshed, false, cx);
            assert!(!app.main.from_disk);
            assert_eq!(app.main.channel.last_id(), 81);
            assert!(crate::sound::take_captured().is_empty(), "disk refresh must not chime");
        });
    });

    unsafe { std::env::remove_var("FENNEC_DESKTOP_CHANNEL_CACHE_DIR"); }
    let _ = std::fs::remove_dir_all(&dir);
}

#[gpui::test]
fn in_place_checklist_edit_updates_message_and_chimes_only_on_notify_rev(cx: &mut TestAppContext) {
    crate::sound::start_capture();
    let (app, cx) = window(cx);
    cx.update(|_, cx| {
        app.update(cx, |app, cx| {
            app.main.loaded = false;
            app.main.reset_unread(Default::default());
            app.app_preferences.value.notification_sounds = true;

            let mut checklist = message(10, true);
            checklist.body = "Checklist:\n\n**FEN-1**".into();
            checklist.reviews = vec![1];
            checklist.review_items = vec![crate::board::ReviewItem { number: 1, end: checklist.body.len(), reopen: false }];
            checklist.notify = true;
            app.show_main(
                MainChannel { messages: vec![checklist.clone()], working: false, next: 11, revision: 0, notify_rev: 0, ..Default::default() },
                false,
                cx,
            );
            assert_eq!(app.main.channel.stamp(), "11-0");

            // Silent in-place edit: same ID, revision bumps, notify_rev stays 0 -> no chime.
            let mut silent_edit = checklist.clone();
            silent_edit.body = "Checklist (updated):\n\n**FEN-1**".into();
            silent_edit.review_items = vec![crate::board::ReviewItem { number: 1, end: silent_edit.body.len(), reopen: false }];
            silent_edit.edited_at = "2026-12-03T01:20:00Z".into();
            let mut merged = app.main.channel.clone();
            merged.merge(MainChannel {
                messages: vec![silent_edit],
                working: false,
                next: 11,
                revision: 1,
                notify_rev: 0,
                ..Default::default()
            });
            app.show_main(merged, true, cx);
            assert_eq!(app.main.channel.messages.len(), 1);
            assert_eq!(app.main.channel.messages[0].id, 10);
            assert_eq!(app.main.channel.stamp(), "11-0-1");

            // In-place edit adding a new item: notify_rev advances to 1 -> chimes once.
            let mut loud_edit = app.main.channel.messages[0].clone();
            loud_edit.body = "Checklist:\n\n**FEN-1**\n\n**FEN-2**".into();
            loud_edit.reviews = vec![1, 2];
            loud_edit.review_items = vec![
                crate::board::ReviewItem { number: 1, end: 21, reopen: false },
                crate::board::ReviewItem { number: 2, end: loud_edit.body.len(), reopen: false },
            ];
            loud_edit.notify_rev = 1;
            let mut merged2 = app.main.channel.clone();
            merged2.merge(MainChannel {
                messages: vec![loud_edit],
                working: false,
                next: 11,
                revision: 2,
                notify_rev: 1,
                ..Default::default()
            });
            app.show_main(merged2, true, cx);
            assert_eq!(app.main.channel.messages.len(), 1);
            assert_eq!(app.main.channel.stamp(), "11-0-2");
        });
    });
    let events = crate::sound::take_captured();
    assert_eq!(events.len(), 1, "expected exactly 1 chime for notify_rev advance, got {events:?}");
}

/// FEN-983: the owner's agent_sign_in notice keeps its English fallback body
/// on the board; the sidebar line shows the app's copy, like the channel does.
#[gpui::test]
fn sidebar_preview_of_the_sign_in_notice_is_in_the_apps_language(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    cx.update(|_, cx| {
        app.update(cx, |app, _| {
            app.update_main_preview_notice("alpha", 5, "Board fallback text", "agent_sign_in");
            assert_eq!(app.main_preview("alpha"), Some(crate::i18n::t("channel_sign_in_agent_hint")));
            app.update_main_preview_notice("alpha", 6, "Plain reply", "");
            assert_eq!(app.main_preview("alpha").as_deref(), Some("Plain reply"));
        });
    });
}

/// FEN-997: switching back to a scrolled-up channel keeps its scroll position
/// even when the composer resets (`Some(h) -> None -> Some(h)`), a trailing
/// indicator appears, and `show_main` clears `hold_scroll` before the first
/// frame lays out the restored list.
#[gpui::test]
fn switching_back_keeps_scroll_when_show_main_clears_hold_scroll_before_first_layout(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let scrolled = app.read_with(cx, |app, _| {
        let max = app.main.scroll.max_offset().y;
        assert!(max > px(200.0), "40 messages overflow the window");
        let y = -(max - px(180.0));
        app.main.scroll.set_offset(point(px(0.0), y));
        app.main.composer_drawn.set(Some(42.0));
        y
    });
    cx.update(|_, cx| app.update(cx, |_, cx| cx.notify()));
    cx.run_until_parked();

    go(&app, cx, "beta");
    cx.run_until_parked();

    // Switch back to alpha, simulate a fast `show_main` clearing `hold_scroll`
    // before the first frame paints, and a trailing indicator appearing while
    // `max_offset` is still beta's (0).
    go(&app, cx, "alpha");
    cx.update(|_, cx| {
        app.update(cx, |app, cx| {
            let delta = MainChannel { messages: vec![], working: true, next: 41, ..Default::default() };
            app.show_main(delta, true, cx);
        });
    });
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        assert_eq!(app.main.scroll.offset().y, scrolled, "restored offset survives early show_main and composer reset");
    });
}
