//! Fennec's desktop window, native on GPUI.
//!
//! Terminals are herdr-app's (https://github.com/herdrdev/herdr-app,
//! Apache-2.0): `terminal.rs`, `vt.rs`, `hc.rs` and the files beside them are
//! kept as herdr-app ships them (see UPSTREAM.md). Fennec's own parts are the
//! window, the board and the shims those files call (`settings`, `mods`,
//! `keys`, `core_bin`).

// herdr-app's terminal core, unchanged. Parts serve herdr-app features
// Fennec doesn't have (mods, benchmarks), hence the dead_code allowance.
#[cfg(any(test, feature = "qa"))]
#[allow(dead_code)]
mod bench;
#[cfg(not(any(test, feature = "qa")))]
#[allow(dead_code)]
mod bench {
    use std::sync::atomic::AtomicU64;

    pub static WINDOW: AtomicU64 = AtomicU64::new(0);
    pub static TERMINAL: AtomicU64 = AtomicU64::new(0);
    pub static GRID: AtomicU64 = AtomicU64::new(0);
    pub static ROWS: AtomicU64 = AtomicU64::new(0);
    pub static WINDOW_US: AtomicU64 = AtomicU64::new(0);
    pub static FRAME_US: AtomicU64 = AtomicU64::new(0);
    pub static SLOW: AtomicU64 = AtomicU64::new(0);
    pub static FRAME_MAX_US: AtomicU64 = AtomicU64::new(0);
    pub static CHANNEL: AtomicU64 = AtomicU64::new(0);
    pub static CHANNEL_ROWS: AtomicU64 = AtomicU64::new(0);
    pub static CHANNEL_US: AtomicU64 = AtomicU64::new(0);
    pub static SCRIPT_RENDERS: AtomicU64 = AtomicU64::new(0);
    pub static SCRIPT_US: AtomicU64 = AtomicU64::new(0);
    pub static MATERIALIZE: AtomicU64 = AtomicU64::new(0);
    pub static MATERIALIZE_US: AtomicU64 = AtomicU64::new(0);

    pub struct RpcCost;
    impl RpcCost {
        #[inline]
        pub fn done(self, _bytes: usize) {}
    }

    pub struct Timed;

    #[inline]
    pub fn cause(_name: &'static str) {}
    #[inline]
    pub fn rpc_start(_method: &str, _params: &serde_json::Value) -> Option<RpcCost> { None }
    #[inline]
    pub fn no_cache() -> bool { false }
    #[inline]
    pub fn old_idle() -> bool { false }
    #[inline]
    pub fn no_native() -> bool { false }
    #[inline]
    pub fn gpui_caret() -> bool { false }
    #[inline]
    pub fn no_cull() -> bool { false }
    #[inline]
    pub fn frame_start() {}
    #[inline]
    pub fn frame_end() -> impl gpui::IntoElement { gpui::Empty }
    #[inline]
    pub fn note_mods(_m: &gpui_shell::metrics::RuntimeMetrics) {}
    #[inline]
    pub fn timed(_c: &'static AtomicU64) -> Timed { Timed }
    #[inline]
    pub fn channel_built() {}
    #[inline]
    pub fn count(_c: &AtomicU64) {}
    #[inline]
    pub fn start() {}
}
// The unchanged upstream terminal suite also exercises Herdr's edit-menu adapter.
#[cfg(test)]
#[path = "upstream_test_menu.rs"]
mod macos;
#[allow(dead_code)]
mod hc;
#[allow(dead_code)]
mod links;
#[allow(dead_code)]
mod process_cwd;
#[allow(dead_code)]
mod spawn;
#[allow(dead_code)]
mod sprites;
#[allow(dead_code)]
mod terminal;
#[allow(dead_code)]
mod vt;
#[allow(dead_code)]
mod win32_keys;

// What the terminal core asks of the app, answered by Fennec.
mod core_bin;
mod keys;
mod mirror;
mod mods;
mod settings;

// Fennec.
mod app;
mod app_archive;
mod app_preferences;
#[cfg(feature = "qa")]
mod preview;
#[cfg(not(feature = "qa"))]
#[allow(dead_code)]
mod preview {
    use serde_json::Value;
    use std::collections::HashMap;
    use std::path::PathBuf;

    #[inline]
    pub fn active() -> bool { false }
    #[inline]
    pub fn set_status(_number: u64, _status: &str) {}
    #[inline]
    pub fn request_images() -> HashMap<String, Vec<crate::board::Attachment>> { HashMap::new() }
    #[inline]
    pub fn attachment_file(_id: &str) -> Option<PathBuf> { None }
    #[inline]
    pub fn terminals() -> Vec<Value> { Vec::new() }
    #[inline]
    pub fn activity() -> Value { Value::Null }
    #[inline]
    pub fn shells() -> HashMap<String, Vec<String>> { HashMap::new() }
    #[inline]
    pub fn call(_method: &str, _path: &str) -> Option<anyhow::Result<Value>> { None }
    #[inline]
    pub fn swap_pin() -> Option<f32> { None }
    #[inline]
    pub fn swap_from(_id: &str) -> Option<String> { None }
    #[inline]
    pub fn profile() -> Option<Value> { None }
    #[inline]
    pub fn billing() -> Option<Value> { None }
}
mod board;
mod commands;
mod control;
mod cursor;
mod dispatch_env;
mod dock_icon;
mod i18n;
mod inertia;
mod knowledge_kept;
mod local_time;
mod mermaid;
mod code_copy;
mod code_highlight;
mod panic_log;
mod project_settings;
#[cfg(feature = "qa")]
mod shot;
#[cfg(not(feature = "qa"))]
#[allow(dead_code)]
mod shot {
    use std::path::{Path, PathBuf};

    #[inline]
    pub fn measure_list(_project: &str) -> anyhow::Result<()> { Ok(()) }
    #[inline]
    pub fn measure_list_confirmed(_project: &str, _requested_at: std::time::Instant) {}
    #[inline]
    pub fn measuring_list() -> bool { false }
    #[inline]
    pub fn measure_list_reveal(_id: &str, _visible: bool) {}
    #[inline]
    pub fn measure_list_rows(_project: &str, _shown: &[&crate::board::Request], _visible: bool) {}
    #[inline]
    pub fn measure_list_painted() {}
    #[inline]
    pub fn path() -> Option<PathBuf> { None }
    #[inline]
    pub fn background() -> bool { false }
    #[inline]
    pub fn request(_shot: &Path) -> Option<String> { None }
    #[inline]
    pub fn save<C: gpui::AppContext>(_window: gpui::AnyWindowHandle, _cx: &mut C, _path: &Path) -> anyhow::Result<()> { Ok(()) }
}
#[cfg(feature = "qa")]
mod interaction;
#[cfg(not(feature = "qa"))]
#[allow(dead_code)]
mod interaction {
    use gpui::AnyElement;
    use std::time::Instant;

    #[inline]
    pub fn action(_operation: &str, _project: &str, _cached: bool) {}
    #[inline]
    pub fn begin(_operation: &str, _project: &str, _cached: bool) {}
    #[inline]
    pub fn begin_at(_operation: &str, _project: &str, _cached: bool, _started: Instant) {}
    #[inline]
    pub fn begin_view(_operation: &str, _project: &str, _marker: &str, _cached: bool) {}
    #[inline]
    pub fn reveal(_id: &str, _content: bool) {}
    #[inline]
    pub fn begin_scroll(_project: &str, _step: f32, _frames: u32) {}
    #[inline]
    pub fn scroll_step() -> Option<f32> { None }
    #[inline]
    pub fn sent(_row: String) {}
    #[inline]
    pub fn rekey(_from: &str, _to: &str) {}
    #[inline]
    pub fn view(_project: &str, _loaded: bool, _reveal_after: Option<Instant>) {}
    #[inline]
    pub fn row(_key: &str, item: AnyElement) -> AnyElement { item }
    #[inline]
    pub fn frame_end(_us: Option<u64>) {}
}
mod scrollbar;
mod sessions;
mod sound;
mod telemetry;
mod ui;

use gpui::*;

#[cfg(test)]
pub(crate) fn test_tmp() -> std::path::PathBuf {
    std::env::temp_dir()
}

fn main() {
    let process_start = std::time::Instant::now();
    panic_log::install();
    // FEN-368: frames/s and frame times, see bench.rs.
    bench::start();
    // Before any thread or terminal core exists: shells opened here must hand
    // `claude`, `codex`, ... to the cloud computer like any other shell.
    dispatch_env::clear();
    tracing_subscriber::fmt()
        .with_env_filter(
            tracing_subscriber::EnvFilter::try_from_env("FENNEC_DESKTOP_LOG")
                .unwrap_or_else(|_| "warn,fennec_desktop=info".into()),
        )
        .init();
    // FEN-600: the benchmark's cold start, from here to the first channel
    // row drawn (background test windows only).
    if shot::background() && std::env::var_os("FENNEC_DESKTOP_MEASURE_COLD_START").is_some() {
        interaction::begin_at("cold_start", "", false, process_start);
    }
    // Buttons and links keep the arrow cursor (cursor.rs).
    gpui::Application::with_platform(cursor::platform(gpui_platform::current_platform(false)))
        .with_assets(ui::Assets)
        .run(move |cx| {
            gpui_base::init(cx);
            if !preview::active() {
                sound::prewarm();
            }
            code_copy::install(cx);
            code_highlight::install(cx);
            settings::load_bundled_fonts(cx);
            keys::install_user(cx);
            let system_dark = matches!(
                cx.window_appearance(),
                WindowAppearance::Dark | WindowAppearance::VibrantDark
            );
            let app_preferences = if preview::active() {
                app_preferences::State::default()
            } else {
                app_preferences::State::load()
            };
            let dark = if preview::active() {
                match std::env::var("FENNEC_PREVIEW_THEME").as_deref() { Ok("dark") => true, Ok("light") => false, _ => system_dark }
            } else {
                cx.set_window_appearance(app_preferences.value.window_appearance());
                app_preferences.value.dark(system_dark)
            };
            settings::set_dark(dark);
            let requests = mods::requests();
            commands::listen();
            // The window opens filling the screen's visible area (below the menu
            // bar, beside the Dock), like WeChat; macOS animates it in from 98%.
            let screen = cx
                .primary_display()
                .map(|display| display.visible_bounds())
                .unwrap_or_else(|| Bounds::centered(None, size(px(1280.0), px(820.0)), cx));
            // FEN-296: FENNEC_PREVIEW_SIZE=<w>x<h> opens the preview that size,
            // to check narrow layouts.
            let screen = if preview::active() {
                std::env::var("FENNEC_PREVIEW_SIZE")
                    .ok()
                    .and_then(|s| {
                        let (w, h) = s.split_once('x')?;
                        Some(Bounds::centered(None, size(px(w.parse().ok()?), px(h.parse().ok()?)), cx))
                    })
                    .unwrap_or(screen)
            } else {
                screen
            };
            let options = WindowOptions {
                window_bounds: Some(WindowBounds::Windowed(screen)),
                titlebar: Some(TitlebarOptions {
                    title: Some(if preview::active() { "Fennec design preview" } else { "Fennec" }.into()),
                    appears_transparent: true,
                    traffic_light_position: Some(point(px(16.0), px(17.0))),
                }),
                app_owns_titlebar_drag: cfg!(target_os = "macos"),
                window_decorations: Some(WindowDecorations::Client),
                app_id: Some("fennec-desktop".into()),
                window_min_size: Some(size(px(900.0), px(560.0))),
                // On macOS the window is shown by `show_after_first_frame`.
                show: !cfg!(target_os = "macos"),
                focus: !launch_background(),
                inactive_frame_interval: if shot::background() && std::env::var_os("FENNEC_DESKTOP_BACKGROUND_FRAMES").is_some() { None } else { Some(std::time::Duration::from_micros(33_333)) },
                ..Default::default()
            };
            let handle = cx
                .open_window(options, |window, cx| {
                    // FEN-362: draw text plain antialiased, as Grok Bot and Fennec's
                    // own panel do (`-webkit-font-smoothing: antialiased`). CoreGraphics
                    // smoothing thickened the near-white dark-theme text so much that
                    // semibold (600) Markdown bold read as full bold. The terminal keeps
                    // smoothing (`paint_grid`).
                    window.set_font_smoothing(false);
                    // FEN-392: the root view caches the window's own view.
                    let app = cx.new(|cx| app::FennecWindow::new(requests, window, cx, app_preferences));
                    cx.new(|_| app::root::Root::new(app))
                })
                .expect("cannot open the Fennec window");
            #[cfg(target_os = "macos")]
            show_after_first_frame(handle, cx);
            #[cfg(not(target_os = "macos"))]
            let _ = handle;
            if !launch_background() {
                cx.activate(true);
            }
            // The window is the program: closing it ends it (the menu bar app starts it again).
            cx.on_window_closed(|cx, _| {
                if cx.windows().is_empty() {
                    cx.quit();
                }
            })
            .detach();
        });
}

/// Orders the window front only once it is drawn as it will look, so the system
/// open animation (scale in from 98%) carries the content, as WeChat's window
/// does, instead of an empty window that fills in partway through. GPUI orders a
/// window front before it has presented anything; this opens it hidden instead,
/// waits briefly for the board (`board_ready`, at most `BOARD_WAIT`), draws once
/// so images start loading, then draws again and shows it.
#[cfg(target_os = "macos")]
fn show_after_first_frame(handle: WindowHandle<app::root::Root>, cx: &mut App) {
    use objc2::{msg_send, runtime::AnyObject};
    use raw_window_handle::{HasWindowHandle, RawWindowHandle};
    use std::time::{Duration, Instant};
    const BOARD_WAIT: Duration = Duration::from_millis(600);
    const IMAGE_WAIT: Duration = Duration::from_millis(40);
    let view = handle
        .update(cx, |_, window, _| match HasWindowHandle::window_handle(window).map(|h| h.as_raw()) {
            Ok(RawWindowHandle::AppKit(appkit)) => Some(appkit.ns_view.as_ptr() as usize),
            _ => None,
        })
        .ok()
        .flatten();
    let Some(view) = view else {
        // Not an AppKit view (never expected): show it the ordinary way.
        if !launch_background() {
            let _ = handle.update(cx, |_, window, _| window.activate_window());
        }
        return;
    };
    // Draws and presents a frame into the (hidden) window now: `displayLayer:`
    // runs GPUI's frame callback, which borrows the App, so this is only called
    // between awaits below, never inside an update.
    let draw = move || unsafe {
        let view = view as *mut AnyObject;
        let layer: *mut AnyObject = msg_send![view, layer];
        let _: () = msg_send![view, displayLayer: layer];
    };
    let started = Instant::now();
    cx.spawn(async move |cx| {
        while started.elapsed() < BOARD_WAIT
            && !handle.update(cx, |root, _, cx| root.app().read(cx).board_ready()).unwrap_or(true)
        {
            cx.background_executor().timer(Duration::from_millis(8)).await;
        }
        unsafe {
            // Size the hidden layer for the screen's scale before drawing into it.
            let _: () = msg_send![view as *mut AnyObject, viewDidChangeBackingProperties];
        }
        draw();
        cx.background_executor().timer(IMAGE_WAIT).await;
        draw();
        unsafe {
            let window: *mut AnyObject = msg_send![view as *mut AnyObject, window];
            if launch_background() {
                let _: () = msg_send![window, orderBack: std::ptr::null_mut::<AnyObject>()];
            } else {
                let _: () = msg_send![window, makeKeyAndOrderFront: std::ptr::null_mut::<AnyObject>()];
            }
        }
        if shot::background() {
            if let Some(output) = std::env::var_os("FENNEC_DESKTOP_BACKGROUND_FRAMES").map(std::path::PathBuf::from) {
                let request = output.with_extension("request");
                loop {
                    cx.background_executor().timer(Duration::from_millis(100)).await;
                    if handle.update(cx, |_, _, _| ()).is_err() { break; }
                    if !request.exists() { continue; }
                    let _ = std::fs::remove_file(&request);
                    let utc = std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).unwrap_or_default().as_secs_f64();
                    let started = Instant::now();
                    let mut samples = Vec::new();
                    for frame in 0..600 {
                        let deadline = started + Duration::from_secs_f64(frame as f64 / 60.0);
                        cx.background_executor().timer(deadline.saturating_duration_since(Instant::now())).await;
                        if handle.update(cx, |_, _, _| ()).is_err() { break; }
                        let at = Instant::now();
                        draw();
                        samples.push(serde_json::json!({"at_ms": at.duration_since(started).as_secs_f64() * 1000.0, "draw_ms": at.elapsed().as_secs_f64() * 1000.0}));
                    }
                    let report = serde_json::json!({"utc_epoch": utc, "boundary": "background AppKit displayLayer callback, manually paced at 60 Hz; not physical display FPS", "samples": samples});
                    let _ = std::fs::write(&output, report.to_string());
                }
            }
        }
    })
    .detach();
}

/// True when the window should open without activating or stealing focus from
/// the user's current application (e.g., background dev-build upgrades or
/// off-focus screenshot runs).
fn launch_background() -> bool {
    launch_background_from(shot::background(), std::env::args())
}

fn launch_background_from<I, S>(shot_background: bool, args: I) -> bool
where
    I: IntoIterator<Item = S>,
    S: AsRef<str>,
{
    shot_background || args.into_iter().any(|arg| arg.as_ref() == "--background")
}

#[cfg(test)]
mod tests {
    use super::launch_background_from;

    #[test]
    fn launch_background_accepts_cli_flag_or_shot_background() {
        assert!(!launch_background_from(false, ["fennec-desktop"]));
        assert!(launch_background_from(false, ["fennec-desktop", "--background"]));
        assert!(launch_background_from(true, ["fennec-desktop"]));
    }
}
