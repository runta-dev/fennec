//! Counts for `scripts/bench.py`: how often the window and terminals are drawn.
//! With HERDR_APP_BENCH=<file>, one JSON line per second goes there.
//! FEN-368: also while `/tmp/fennec-desktop-bench` exists (checked once a
//! second), into `/tmp/fennec-desktop-bench.jsonl`, so the running app can
//! be measured without restarting it with the variable set.

use std::sync::atomic::{AtomicU64, Ordering::Relaxed};

pub static WINDOW: AtomicU64 = AtomicU64::new(0);
pub static TERMINAL: AtomicU64 = AtomicU64::new(0);
pub static GRID: AtomicU64 = AtomicU64::new(0);
/// Terminal rows whose drawing was built again (the rest were kept).
pub static ROWS: AtomicU64 = AtomicU64::new(0);
/// Microseconds spent in the window's own render.
pub static WINDOW_US: AtomicU64 = AtomicU64::new(0);

/// Microseconds from the window's render to the end of its paint: the
/// main thread's work for a frame, before the GPU.
pub static FRAME_US: AtomicU64 = AtomicU64::new(0);
/// FEN-368: frames whose main-thread work took longer than a 120 Hz frame
/// (8.3 ms), and the longest frame, in microseconds.
pub static SLOW: AtomicU64 = AtomicU64::new(0);
pub static FRAME_MAX_US: AtomicU64 = AtomicU64::new(0);
/// FEN-368: times the channel's message list was built again (the rest of
/// the frames reused it).
pub static CHANNEL: AtomicU64 = AtomicU64::new(0);
/// FEN-452: messages built in full for the list (the rest were spacers),
/// and microseconds spent building the list.
pub static CHANNEL_ROWS: AtomicU64 = AtomicU64::new(0);
pub static CHANNEL_US: AtomicU64 = AtomicU64::new(0);

/// FEN-392: why the window was notified, per second: `cause("board")` at
/// each notify site that runs without user input, and "window" for every
/// notify of the window (counted where the panes observe it). The line gets
/// an `n_<cause>` field for each.
static CAUSES: std::sync::Mutex<Vec<(&'static str, u64)>> = std::sync::Mutex::new(Vec::new());

pub fn cause(name: &'static str) {
    let mut causes = CAUSES.lock().unwrap();
    match causes.iter_mut().find(|(n, _)| *n == name) {
        Some((_, count)) => *count += 1,
        None => causes.push((name, 1)),
    }
}

fn take_causes() -> String {
    let mut causes = CAUSES.lock().unwrap();
    let mut s: String = causes.iter().map(|(n, c)| format!(r#","n_{n}":{c}"#)).collect();
    causes.iter_mut().for_each(|(_, c)| *c = 0);
    // Which source lines asked for animation frames (gpui's counter).
    let raf: Vec<String> = gpui::frame_requests::take().into_iter().take(10).map(|(at, n)| format!(r#""{at}":{n}"#)).collect();
    s.push_str(&format!(r#","raf":{{{}}}"#, raf.join(",")));
    s
}

/// FEN-464: the bench is writing lines (counters below are kept only then).
static MEASURING: std::sync::atomic::AtomicBool = std::sync::atomic::AtomicBool::new(false);

/// FEN-464: control calls per second while measuring: per method (a board
/// call per path, ids as `*`), the calls, the calling thread's CPU time in
/// microseconds (sending, reading and parsing the reply; not the wait) and
/// the reply's bytes.
static RPC: std::sync::Mutex<Vec<(String, u64, u64, u64)>> = std::sync::Mutex::new(Vec::new());

/// A control call being measured (`rpc_start`).
pub struct RpcCost {
    key: String,
    cpu: u64,
}

/// Starts measuring a control call, while the bench measures.
pub fn rpc_start(method: &str, params: &serde_json::Value) -> Option<RpcCost> {
    if !MEASURING.load(Relaxed) {
        return None;
    }
    let key = match params.get("path").and_then(|p| p.as_str()) {
        Some(path) => {
            let path = path.split('?').next().unwrap_or_default();
            let mut prev = "";
            let parts: Vec<&str> = path
                .split('/')
                .map(|part| {
                    let id = matches!(prev, "projects" | "requests" | "sessions" | "threads" | "triggers" | "ingestions")
                        || (!part.is_empty() && part.bytes().all(|b| b.is_ascii_digit()));
                    prev = part;
                    if id { "*" } else { part }
                })
                .collect();
            format!("{} {}", params.get("method").and_then(|m| m.as_str()).unwrap_or(""), parts.join("/"))
        }
        None => method.to_owned(),
    };
    Some(RpcCost { key, cpu: thread_cpu_us() })
}

impl RpcCost {
    pub fn done(self, bytes: usize) {
        let cpu = thread_cpu_us().saturating_sub(self.cpu);
        let mut rpc = RPC.lock().unwrap();
        match rpc.iter_mut().find(|(k, ..)| *k == self.key) {
            Some((_, n, us, b)) => {
                *n += 1;
                *us += cpu;
                *b += bytes as u64;
            }
            None => rpc.push((self.key, 1, cpu, bytes as u64)),
        }
    }
}

/// This thread's CPU time so far, in microseconds.
#[cfg(not(target_os = "macos"))]
fn thread_cpu_us() -> u64 {
    0
}

#[cfg(target_os = "macos")]
fn thread_cpu_us() -> u64 {
    let mut ts = libc::timespec { tv_sec: 0, tv_nsec: 0 };
    unsafe { libc::clock_gettime(libc::CLOCK_THREAD_CPUTIME_ID, &mut ts) };
    ts.tv_sec as u64 * 1_000_000 + ts.tv_nsec as u64 / 1000
}

fn take_rpc() -> String {
    let mut rpc = RPC.lock().unwrap();
    let s: Vec<String> = rpc
        .iter()
        .filter(|(_, n, ..)| *n > 0)
        .map(|(k, n, us, b)| format!(r#"{}:[{n},{us},{b}]"#, serde_json::Value::from(k.as_str())))
        .collect();
    rpc.clear();
    format!(r#","rpc":{{{}}}"#, s.join(","))
}

/// FEN-464: every thread's CPU time (microseconds) by its name (the first
/// one listed is the main thread; unnamed ones by their thread id).
#[cfg(target_os = "macos")]
fn threads_cpu() -> Vec<(String, u64)> {
    unsafe extern "C" {
        fn mach_port_deallocate(task: libc::mach_port_t, name: libc::mach_port_t) -> libc::kern_return_t;
    }
    let mut out = Vec::new();
    unsafe {
        let task = libc::mach_task_self();
        let mut list: libc::thread_act_array_t = std::ptr::null_mut();
        let mut n: libc::mach_msg_type_number_t = 0;
        if libc::task_threads(task, &mut list, &mut n) != 0 {
            return out;
        }
        for i in 0..n as usize {
            let thread = *list.add(i);
            let mut basic: libc::thread_basic_info = std::mem::zeroed();
            let mut count = libc::THREAD_BASIC_INFO_COUNT;
            let ok = libc::thread_info(thread, libc::THREAD_BASIC_INFO as _, &mut basic as *mut _ as libc::thread_info_t, &mut count) == 0;
            let mut ext: libc::thread_extended_info = std::mem::zeroed();
            let mut count = libc::THREAD_EXTENDED_INFO_COUNT;
            libc::thread_info(thread, libc::THREAD_EXTENDED_INFO as _, &mut ext as *mut _ as libc::thread_info_t, &mut count);
            let mut ident: libc::thread_identifier_info = std::mem::zeroed();
            let mut count = libc::THREAD_IDENTIFIER_INFO_COUNT;
            libc::thread_info(thread, libc::THREAD_IDENTIFIER_INFO as _, &mut ident as *mut _ as libc::thread_info_t, &mut count);
            mach_port_deallocate(task, thread);
            if !ok {
                continue;
            }
            let us = |t: libc::time_value_t| t.seconds as u64 * 1_000_000 + t.microseconds as u64;
            let name = std::ffi::CStr::from_ptr(ext.pth_name.as_ptr()).to_string_lossy().into_owned();
            let name = match (i, name.is_empty()) {
                (0, _) => "main".to_owned(),
                (_, true) => format!("t{}", ident.thread_id),
                (_, false) => format!("{name}#{}", ident.thread_id),
            };
            out.push((name, us(basic.user_time) + us(basic.system_time)));
        }
        libc::vm_deallocate(task, list as libc::vm_address_t, n as usize * std::mem::size_of::<libc::thread_act_t>());
    }
    out
}

#[cfg(not(target_os = "macos"))]
fn threads_cpu() -> Vec<(String, u64)> {
    Vec::new()
}

/// FEN-464: the threads that used CPU since `last` (microseconds this
/// second, busiest first, at most 8, and the rest summed as `other`).
fn take_threads(last: &mut std::collections::HashMap<String, u64>) -> String {
    let now = threads_cpu();
    let mut busy: Vec<(String, u64)> = now
        .iter()
        .map(|(name, us)| (name.clone(), us.saturating_sub(last.get(name).copied().unwrap_or(*us))))
        .filter(|(_, d)| *d > 0)
        .collect();
    *last = now.into_iter().collect();
    busy.sort_by(|a, b| b.1.cmp(&a.1));
    let other: u64 = busy.iter().skip(8).map(|(_, d)| d).sum();
    let mut s: Vec<String> = busy.iter().take(8).map(|(n, d)| format!(r#"{}:{d}"#, serde_json::Value::from(n.as_str()))).collect();
    if other > 0 {
        s.push(format!(r#""other":{other}"#));
    }
    format!(r#","threads_us":{{{}}}"#, s.join(","))
}

/// FEN-368: while `/tmp/fennec-desktop-nocache` exists, the panes are drawn
/// as before (uncached, spinners in place, nothing derived kept), to compare
/// both ways in the same running app.
pub static NO_CACHE: std::sync::atomic::AtomicBool = std::sync::atomic::AtomicBool::new(false);

pub fn no_cache() -> bool {
    NO_CACHE.load(Relaxed)
}

/// FEN-392: while `/tmp/fennec-desktop-fen392-off` exists, idle work is
/// done as before FEN-392 (the motion layer at the display's rate, its
/// frames rendering the window's view, every poll and core event notifying
/// the window, attention polled every 200 ms), to compare both ways in the
/// same running app.
pub static OLD_IDLE: std::sync::atomic::AtomicBool = std::sync::atomic::AtomicBool::new(false);

pub fn old_idle() -> bool {
    OLD_IDLE.load(Relaxed)
}

/// FEN-392: while `/tmp/fennec-desktop-nonative` exists, the motion layer
/// paints in gpui at 30 fps instead of using native layers (macOS).
pub static NO_NATIVE: std::sync::atomic::AtomicBool = std::sync::atomic::AtomicBool::new(false);

pub fn no_native() -> bool {
    NO_NATIVE.load(Relaxed)
}

/// FEN-464: while `/tmp/fennec-desktop-gpui-caret` exists, a focused
/// input's caret blinks in gpui as before (a frame every 500 ms), not as a
/// native layer (macOS).
pub static GPUI_CARET: std::sync::atomic::AtomicBool = std::sync::atomic::AtomicBool::new(false);

pub fn gpui_caret() -> bool {
    GPUI_CARET.load(Relaxed)
}

/// FEN-452: while `/tmp/fennec-desktop-nocull` exists, the channel builds
/// every message on every frame it draws, as before (no spacers for the
/// ones far from the view), to compare both ways in the same running app.
pub static NO_CULL: std::sync::atomic::AtomicBool = std::sync::atomic::AtomicBool::new(false);

pub fn no_cull() -> bool {
    NO_CULL.load(Relaxed)
}

/// FEN-459: whether nested cached views are reused (bench line `nested`).
static NESTED: std::sync::atomic::AtomicBool = std::sync::atomic::AtomicBool::new(true);
static FRAME_START: std::sync::Mutex<Option<std::time::Instant>> = std::sync::Mutex::new(None);

pub fn frame_start() {
    *FRAME_START.lock().unwrap() = Some(std::time::Instant::now());
}

/// Put last in the window: painted last, it ends the frame's clock.
pub fn frame_end() -> impl gpui::IntoElement {
    gpui::canvas(|_, _, _| {}, |_, _, _, _| {
        crate::shot::measure_list_painted();
        let us = FRAME_START.lock().unwrap().take().map(|t| t.elapsed().as_micros() as u64);
        crate::interaction::frame_end(us);
        if let Some(us) = us {
            FRAME_US.fetch_add(us, Relaxed);
            FRAME_MAX_US.fetch_max(us, Relaxed);
            if us > 8_333 {
                SLOW.fetch_add(1, Relaxed);
            }
        }
    })
}

/// The mods runtime's totals so far (scripts run, native rebuilds), copied
/// in by the window.
pub static SCRIPT_RENDERS: AtomicU64 = AtomicU64::new(0);
pub static SCRIPT_US: AtomicU64 = AtomicU64::new(0);
pub static MATERIALIZE: AtomicU64 = AtomicU64::new(0);
pub static MATERIALIZE_US: AtomicU64 = AtomicU64::new(0);

pub fn note_mods(m: &gpui_shell::metrics::RuntimeMetrics) {
    SCRIPT_RENDERS.store(m.script_renders(), Relaxed);
    SCRIPT_US.store(m.script_render_time().as_micros() as u64, Relaxed);
    MATERIALIZE.store(m.materializations(), Relaxed);
    MATERIALIZE_US.store(m.materialize_time().as_micros() as u64, Relaxed);
}

/// Adds the time until it's dropped to a counter.
pub struct Timed(&'static AtomicU64, std::time::Instant);

pub fn timed(c: &'static AtomicU64) -> Timed {
    Timed(c, std::time::Instant::now())
}

impl Drop for Timed {
    fn drop(&mut self) {
        self.0.fetch_add(self.1.elapsed().as_micros() as u64, Relaxed);
    }
}

thread_local! {
    /// FEN-452: list builds on this thread, for tests (the global counter
    /// also counts other tests' windows built in parallel).
    static CHANNEL_HERE: std::cell::Cell<u64> = const { std::cell::Cell::new(0) };
}

/// The channel's message list was built.
pub fn channel_built() {
    count(&CHANNEL);
    CHANNEL_HERE.with(|c| c.set(c.get() + 1));
}

/// List builds so far on this thread.
pub fn channel_builds_here() -> u64 {
    CHANNEL_HERE.with(|c| c.get())
}

pub fn count(c: &AtomicU64) {
    c.fetch_add(1, Relaxed);
}

pub fn start() {
    let env = std::env::var_os("HERDR_APP_BENCH").map(std::path::PathBuf::from);
    let _ = std::thread::Builder::new().name("fennec-bench".into()).spawn(move || {
        use std::io::Write;
        let toggle = std::path::Path::new("/tmp/fennec-desktop-bench");
        let mut last = [0u64; 4];
        let mut last_threads = std::collections::HashMap::new();
        loop {
            std::thread::sleep(std::time::Duration::from_secs(1));
            NO_CACHE.store(std::path::Path::new("/tmp/fennec-desktop-nocache").exists(), Relaxed);
            OLD_IDLE.store(std::path::Path::new("/tmp/fennec-desktop-fen392-off").exists(), Relaxed);
            NO_NATIVE.store(std::path::Path::new("/tmp/fennec-desktop-nonative").exists(), Relaxed);
            NO_CULL.store(std::path::Path::new("/tmp/fennec-desktop-nocull").exists(), Relaxed);
            GPUI_CARET.store(std::path::Path::new("/tmp/fennec-desktop-gpui-caret").exists(), Relaxed);
            // FEN-459: while `/tmp/fennec-desktop-fen459-off` exists, a cached
            // view rendering again rebuilds every cached view inside it, as
            // before (the message list on each caret blink or rail frame).
            let nested = !std::path::Path::new("/tmp/fennec-desktop-fen459-off").exists();
            NESTED.store(nested, Relaxed);
            gpui::nested_view_cache::set(nested);
            let path = match &env {
                Some(p) => p.clone(),
                None if toggle.exists() => toggle.with_extension("jsonl"),
                None => {
                    MEASURING.store(false, Relaxed);
                    RPC.lock().unwrap().clear();
                    last_threads.clear();
                    gpui::frame_requests::set_counting(false);
                    // Not measuring: start the next second from zero.
                    for c in [&WINDOW, &TERMINAL, &GRID, &ROWS, &WINDOW_US, &FRAME_US, &SLOW, &FRAME_MAX_US, &CHANNEL, &CHANNEL_ROWS, &CHANNEL_US] {
                        c.store(0, Relaxed);
                    }
                    take_causes();
                    continue;
                }
            };
            gpui::frame_requests::set_counting(true);
            MEASURING.store(true, Relaxed);
            let threads = take_threads(&mut last_threads);
            let Ok(mut f) = std::fs::OpenOptions::new().create(true).append(true).open(&path) else { continue };
            let t = std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).map(|d| d.as_secs()).unwrap_or(0);
            let now = [SCRIPT_RENDERS.load(Relaxed), SCRIPT_US.load(Relaxed), MATERIALIZE.load(Relaxed), MATERIALIZE_US.load(Relaxed)];
            let d: Vec<u64> = now.iter().zip(last).map(|(n, l)| n.saturating_sub(l)).collect();
            last = now;
            let frames = WINDOW.swap(0, Relaxed);
            let frame_us = FRAME_US.swap(0, Relaxed);
            let _ = writeln!(
                f,
                r#"{{"t":{t},"cached":{},"fen392":{},"native":{},"cull":{},"nested":{},"native_caret":{},"fps":{frames},"frame_ms":{},"frame_avg_ms":{:.2},"frame_max_ms":{:.2},"over_8_3ms":{},"window_ms":{},"channel":{},"channel_rows":{},"channel_ms":{:.2},"terminal":{},"grid":{},"rows":{},"scripts":{},"script_ms":{},"materialize":{},"materialize_ms":{}{}{}{}}}"#,
                !no_cache(),
                !old_idle(),
                !no_native(),
                !no_cull(),
                NESTED.load(Relaxed),
                !gpui_caret(),
                frame_us as f64 / 1000.0,
                if frames == 0 { 0.0 } else { frame_us as f64 / 1000.0 / frames as f64 },
                FRAME_MAX_US.swap(0, Relaxed) as f64 / 1000.0,
                SLOW.swap(0, Relaxed),
                WINDOW_US.swap(0, Relaxed) as f64 / 1000.0,
                CHANNEL.swap(0, Relaxed),
                CHANNEL_ROWS.swap(0, Relaxed),
                CHANNEL_US.swap(0, Relaxed) as f64 / 1000.0,
                TERMINAL.swap(0, Relaxed),
                GRID.swap(0, Relaxed),
                ROWS.swap(0, Relaxed),
                d[0],
                d[1] as f64 / 1000.0,
                d[2],
                d[3] as f64 / 1000.0,
                take_causes(),
                take_rpc(),
                threads,
            );
        }
    });
}
