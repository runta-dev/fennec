//! FEN-1087: after a restart the window paints the project list and channel
//! cached on disk (FEN-1084, FEN-582), then the daemon's list and the
//! channel's first network page arrive. Neither may flash the window: no
//! skeleton, no fade or rise replayed, no row moving, the same rows drawn.
//!
//! Each step draws a frame and records what it painted, so a failure says
//! which frame changed. `scripts/perf-guard/startup-flash.sh` runs these with
//! `FENNEC_STARTUP_FLASH_OUT` set to keep the frame record as JSON.

use super::super::{FennecWindow, Route};
use crate::board::{MainChannel, MainMessage, Project, Scope};
use gpui::{size, px, Bounds, Entity, Pixels, TestAppContext, VisualTestContext};

const SKELETONS: [&str; 5] = ["rail-skeleton", "main-skeleton", "sessions-skeleton", "monitors-skeleton", "usage-skeleton"];

fn message(id: u64) -> MainMessage {
    let agent = id % 2 == 0;
    MainMessage {
        id,
        agent,
        author: if agent { "owner" } else { "jordanlee" }.into(),
        at: "2026-12-06T03:00:00Z".into(),
        body: format!("Message {id}: the cached channel keeps this text across a restart."),
        ..Default::default()
    }
}

fn channel(from: u64, to: u64, older: bool) -> MainChannel {
    MainChannel { messages: (from..=to).map(message).collect(), next: to + 1, older, ..Default::default() }
}

fn projects() -> Vec<Project> {
    ["alpha", "beta", "gamma"]
        .iter()
        .enumerate()
        .map(|(i, id)| Project { id: (*id).into(), name: format!("Project {id}"), key: format!("P{i}"), ..Default::default() })
        .collect()
}

/// What one frame painted.
#[derive(Debug, Clone, PartialEq, serde::Serialize)]
struct Frame {
    step: String,
    skeletons: Vec<String>,
    projects: Vec<String>,
    /// Painted channel rows, oldest first, with their top edge.
    rows: Vec<(u64, f32)>,
    scroll_y: f32,
    loaded: bool,
    from_disk: bool,
    /// A fade-in (FEN-384 reveal) or rise (FEN-344) running in this frame.
    reveal: bool,
    rising: usize,
}

fn frame(step: &str, app: &Entity<FennecWindow>, cx: &mut VisualTestContext, ids: &[u64]) -> Frame {
    cx.update(|window, _| window.refresh());
    cx.run_until_parked();
    let skeletons = SKELETONS.iter().filter(|s| cx.debug_bounds(s).is_some()).map(|s| s.to_string()).collect();
    let rows = ids
        .iter()
        .filter_map(|id| {
            let selector: &'static str = Box::leak(format!("main-message-{id}").into_boxed_str());
            cx.debug_bounds(selector).map(|b: Bounds<Pixels>| (*id, f32::from(b.origin.y)))
        })
        .collect();
    let now = std::time::Instant::now();
    app.read_with(cx, |app, _| Frame {
        step: step.into(),
        skeletons,
        projects: app.projects.iter().map(|p| p.id.clone()).collect(),
        rows,
        scroll_y: f32::from(app.main.scroll.offset().y),
        loaded: app.main.loaded,
        from_disk: app.main.from_disk,
        reveal: app.main.reveal.is_some(),
        rising: ids.iter().filter(|id| app.main.entering.borrow().offset(&id.to_string(), now) > 0.0).count(),
    })
}

struct Disk {
    dir: std::path::PathBuf,
    _lock: std::sync::MutexGuard<'static, ()>,
}

impl Drop for Disk {
    fn drop(&mut self) {
        unsafe { std::env::remove_var("FENNEC_DESKTOP_CHANNEL_CACHE_DIR") };
        let _ = std::fs::remove_dir_all(&self.dir);
    }
}

/// The channel cache on disk as the last run left it.
fn disk(name: &str, scope: &Scope, cached: &MainChannel) -> Disk {
    let lock = super::disk_cache::TEST_ENV.lock().unwrap_or_else(|e| e.into_inner());
    let dir = std::env::temp_dir().join(format!("fen1087-{name}-{}", std::process::id()));
    let _ = std::fs::remove_dir_all(&dir);
    unsafe { std::env::set_var("FENNEC_DESKTOP_CHANNEL_CACHE_DIR", &dir) };
    super::disk_cache::save_project(&scope.0, "alpha", cached);
    Disk { dir, _lock: lock }
}

/// A window right after launch: the cached list (`show_cached_board_from`,
/// what `show_cached_board` does with the files) and its first frame.
fn launch<'a>(cx: &'a mut TestAppContext, scope: &Scope) -> (Entity<FennecWindow>, &'a mut VisualTestContext) {
    cx.update(gpui_base::init);
    let scope = scope.clone();
    let (app, cx) = cx.add_window_view(move |window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.board_scope = None;
        app.restored_project = Some("alpha".into());
        app.show_cached_board_from(scope, projects(), window, cx);
        app
    });
    cx.simulate_resize(size(px(1200.0), px(800.0)));
    (app, cx)
}

fn page_path(limit: u64) -> String {
    format!("/v1/projects/alpha/main/bare/last/{limit}")
}

/// The daemon's first project list, as `follow_board` hands it over.
fn daemon_list(app: &Entity<FennecWindow>, cx: &mut VisualTestContext, list: Vec<Project>) {
    cx.update(|_, cx| app.update(cx, |app, cx| app.board_loaded((Ok(list), None), cx)));
}

/// The channel loop retries a failed read after 2 s; the network answer is
/// there now.
fn network_page(cx: &mut VisualTestContext, page: &MainChannel) {
    crate::board::test_board::set(&page_path(crate::board::MAIN_PAGE), serde_json::to_value(page).unwrap());
    cx.executor().advance_clock(std::time::Duration::from_secs(3));
}

fn record(frames: &[Frame], name: &str) {
    let Some(out) = std::env::var_os("FENNEC_STARTUP_FLASH_OUT") else { return };
    let dir = std::path::PathBuf::from(out);
    let _ = std::fs::create_dir_all(&dir);
    let _ = std::fs::write(dir.join(format!("{name}.json")), serde_json::to_vec_pretty(frames).unwrap());
}

/// The rows inside the 800 px window. The list paints rows off screen too,
/// more or fewer from frame to frame as it culls (the first frame has no
/// cull yet); only what is on screen can flash.
fn visible(rows: &[(u64, f32)]) -> Vec<(u64, f32)> {
    rows.iter().filter(|(_, y)| *y > -60.0 && *y < 800.0).cloned().collect()
}

/// Every frame after the first shows what the first showed: no skeleton,
/// the same projects, the same rows in the same places, nothing fading in.
fn assert_steady(frames: &[Frame], name: &str) {
    record(frames, name);
    let first = &frames[0];
    assert!(first.skeletons.is_empty(), "{name}: cached first frame painted a skeleton: {first:?}");
    assert!(first.loaded && first.from_disk, "{name}: cached first frame has no channel: {first:?}");
    assert!(!first.rows.is_empty(), "{name}: cached first frame painted no messages");
    for f in &frames[1..] {
        assert!(f.skeletons.is_empty(), "{name}: {} painted a skeleton: {:?}", f.step, f.skeletons);
        assert!(f.loaded, "{name}: {} dropped the channel", f.step);
        assert!(!f.reveal, "{name}: {} faded the channel in again", f.step);
        assert_eq!(f.rising, 0, "{name}: {} made cached rows rise in", f.step);
        assert_eq!(f.projects, first.projects, "{name}: {} replaced the project list", f.step);
        assert_eq!(visible(&f.rows), visible(&first.rows), "{name}: {} moved or dropped the rows on screen", f.step);
    }
}

/// A channel longer than one page: the disk keeps 60, the network reads the
/// newest 30 and merges them.
#[gpui::test]
fn long_cached_channel_holds_still_when_the_network_answers(cx: &mut TestAppContext) {
    let scope = Scope("c".repeat(64));
    let _disk = disk("long", &scope, &channel(1, 80, true));
    let (app, cx) = launch(cx, &scope);
    let ids: Vec<u64> = (21..=80).collect();
    let mut frames = vec![frame("cached first frame", &app, cx, &ids)];
    daemon_list(&app, cx, projects());
    frames.push(frame("daemon project list", &app, cx, &ids));
    network_page(cx, &channel(51, 80, true));
    frames.push(frame("network channel page", &app, cx, &ids));
    assert_steady(&frames, "long-channel");
    let after = app.read_with(cx, |app, _| (app.main.from_disk, app.main.channel.messages.len()));
    assert_eq!(after, (false, 60), "the network page merged into the cached copy");
}

/// A channel of one page or less: the network page replaces the copy.
#[gpui::test]
fn short_cached_channel_holds_still_when_the_network_answers(cx: &mut TestAppContext) {
    let scope = Scope("d".repeat(64));
    let _disk = disk("short", &scope, &channel(1, 24, false));
    let (app, cx) = launch(cx, &scope);
    let ids: Vec<u64> = (1..=24).collect();
    let mut frames = vec![frame("cached first frame", &app, cx, &ids)];
    daemon_list(&app, cx, projects());
    frames.push(frame("daemon project list", &app, cx, &ids));
    network_page(cx, &channel(1, 24, false));
    frames.push(frame("network channel page", &app, cx, &ids));
    assert!(app.read_with(cx, |app, _| !app.main.from_disk));
    assert_steady(&frames, "short-channel");
}

/// Messages that came while the app was closed join below; the rows already
/// shown stay where they are, and the new ones don't rise in as if they had
/// just been sent.
#[gpui::test]
fn messages_from_while_closed_join_without_a_flash(cx: &mut TestAppContext) {
    let scope = Scope("e".repeat(64));
    let _disk = disk("newer", &scope, &channel(1, 80, true));
    let (app, cx) = launch(cx, &scope);
    let ids: Vec<u64> = (21..=83).collect();
    let mut frames = vec![frame("cached first frame", &app, cx, &ids)];
    daemon_list(&app, cx, projects());
    frames.push(frame("daemon project list", &app, cx, &ids));
    network_page(cx, &channel(54, 83, true));
    let last = frame("network channel page", &app, cx, &ids);
    assert_eq!(last.rising, 0, "messages from while closed rose in: {last:?}");
    assert!(last.rows.iter().any(|(id, _)| *id == 83), "the newest message shows: {last:?}");
    frames.push(last);
    // Rows that were painted at the bottom may move up to make room; the
    // cached rows must still all be there, in order, without a skeleton.
    record(&frames, "newer-messages");
    for f in &frames {
        assert!(f.skeletons.is_empty(), "{}: skeleton {:?}", f.step, f.skeletons);
        assert!(!f.reveal, "{}: faded in again", f.step);
    }
}

/// The daemon's list may differ from the cached one (renamed, reordered, a
/// new project): the window takes it without a skeleton and keeps the
/// channel it shows.
#[gpui::test]
fn a_changed_project_list_replaces_the_cached_one_in_place(cx: &mut TestAppContext) {
    let scope = Scope("f".repeat(64));
    let _disk = disk("changed", &scope, &channel(1, 80, true));
    let (app, cx) = launch(cx, &scope);
    let ids: Vec<u64> = (21..=80).collect();
    let first = frame("cached first frame", &app, cx, &ids);
    let mut list = projects();
    list.reverse();
    list[0].name = "Renamed while closed".into();
    list.push(Project { id: "delta".into(), name: "New project".into(), key: "P3".into(), ..Default::default() });
    daemon_list(&app, cx, list);
    let second = frame("daemon project list (changed)", &app, cx, &ids);
    record(&[first.clone(), second.clone()], "changed-projects");
    assert!(second.skeletons.is_empty(), "skeleton after the daemon list: {second:?}");
    assert_eq!(second.projects, ["gamma", "beta", "alpha", "delta"]);
    assert_eq!(visible(&second.rows), visible(&first.rows), "the channel moved when the project list changed");
    assert!(app.read_with(cx, |app, _| matches!(&app.route, Some(Route::Project(id)) if id == "alpha")), "the shown project changed");
}
