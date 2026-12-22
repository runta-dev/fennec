use std::path::PathBuf;
use std::time::{Instant, SystemTime, UNIX_EPOCH};

/// FEN-1395: one New session click, followed until the window has painted
/// the session's input prompt. Written to the same opt-in launch profile as
/// `desktop.session.<stage>` lines; `started_unix_ms` is the click and
/// `elapsed_ms` the time since it. The viewer process writes its own stages
/// there (bytes written to the terminal); `text_painted` and
/// `prompt_painted` are later: the end of this window's paint of a frame
/// that shows them, on the main thread, before the GPU presents it.
struct SessionTiming {
    clicked: Instant,
    wall_ms: u64,
    agent: String,
    name: String,
    view: String,
    text: bool,
}

static SESSION_TIMING: std::sync::Mutex<Option<SessionTiming>> = std::sync::Mutex::new(None);
/// Whether a click is being followed, so a paint asks nothing else.
static SESSION_TIMED: std::sync::atomic::AtomicBool = std::sync::atomic::AtomicBool::new(false);

fn session_line(timing: &SessionTiming, stage: &str) {
    let Some(dir) = home().map(|h| h.join(".config/fennec")) else {
        return;
    };
    let line = serde_json::json!({
        "pid": std::process::id(),
        "stage": format!("desktop.session.{stage}"),
        "started_unix_ms": timing.wall_ms,
        "elapsed_ms": timing.clicked.elapsed().as_secs_f64() * 1000.0,
        "session": timing.name,
        "agent": timing.agent,
    });
    use std::io::Write;
    if let Ok(mut file) = std::fs::OpenOptions::new()
        .create(true)
        .append(true)
        .open(dir.join("launch-profile.jsonl"))
    {
        let _ = writeln!(file, "{line}");
    }
}

/// New session was clicked for `agent`. Does nothing unless the launch
/// profile is switched on.
pub(crate) fn session_clicked(agent: &str) {
    let on = home().is_some_and(|h| h.join(".config/fennec/launch-profile.enabled").exists());
    let Ok(mut timing) = SESSION_TIMING.lock() else {
        return;
    };
    *timing = on.then(|| SessionTiming {
        clicked: Instant::now(),
        wall_ms: SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .map(|d| d.as_millis() as u64)
            .unwrap_or(0),
        agent: agent.to_owned(),
        name: String::new(),
        view: String::new(),
        text: false,
    });
    SESSION_TIMED.store(on, std::sync::atomic::Ordering::Relaxed);
    if let Some(timing) = timing.as_ref() {
        session_line(timing, "click");
    }
}

/// The start request answered with the session's name (`None`: it failed).
pub(crate) fn session_started(name: Option<&str>) {
    if !SESSION_TIMED.load(std::sync::atomic::Ordering::Relaxed) {
        return;
    }
    let Ok(mut timing) = SESSION_TIMING.lock() else {
        return;
    };
    let Some(name) = name else {
        *timing = None;
        SESSION_TIMED.store(false, std::sync::atomic::Ordering::Relaxed);
        return;
    };
    if let Some(timing) = timing.as_mut().filter(|timing| timing.name.is_empty()) {
        timing.name = name.to_owned();
        session_line(timing, "started");
    }
}

/// The window's listing shows the session and it opens.
pub(crate) fn session_listed(name: &str) {
    if !SESSION_TIMED.load(std::sync::atomic::Ordering::Relaxed) {
        return;
    }
    let Ok(timing) = SESSION_TIMING.lock() else {
        return;
    };
    if let Some(timing) = timing.as_ref().filter(|timing| timing.name == name) {
        session_line(timing, "listed");
    }
}

/// The local terminal at `address` now runs the session's viewer.
pub(crate) fn session_view(name: &str, address: &str) {
    if !SESSION_TIMED.load(std::sync::atomic::Ordering::Relaxed) {
        return;
    }
    let Ok(mut timing) = SESSION_TIMING.lock() else {
        return;
    };
    if let Some(timing) = timing
        .as_mut()
        .filter(|timing| timing.name == name && timing.view.is_empty())
    {
        timing.view = address.to_owned();
        session_line(timing, "view_started");
    }
}

/// Whether the terminal at `address` is the followed session's view.
pub(crate) fn session_timed(address: &str) -> bool {
    SESSION_TIMED.load(std::sync::atomic::Ordering::Relaxed)
        && SESSION_TIMING
            .lock()
            .is_ok_and(|timing| timing.as_ref().is_some_and(|timing| timing.view == address))
}

/// The followed session's terminal finished painting `rows`. The prompt is
/// the agent's own input marker (Codex "\u{203a}", Claude Code "\u{276f}");
/// following ends when it is painted, or a minute after the click.
pub(crate) fn session_painted(rows: &[std::rc::Rc<Vec<crate::vt::Cell>>]) {
    let Ok(mut timing) = SESSION_TIMING.lock() else {
        return;
    };
    let Some(current) = timing.as_mut() else {
        return;
    };
    let cells = || rows.iter().flat_map(|row| row.iter());
    if !current.text && cells().any(|cell| !cell.text.trim().is_empty()) {
        current.text = true;
        session_line(current, "text_painted");
    }
    let prompt = cells().any(|cell| cell.text == "\u{203a}" || cell.text == "\u{276f}");
    if prompt {
        session_line(current, "prompt_painted");
    }
    if prompt || current.clicked.elapsed() > std::time::Duration::from_secs(60) {
        *timing = None;
        SESSION_TIMED.store(false, std::sync::atomic::Ordering::Relaxed);
    }
}

fn home() -> Option<PathBuf> {
    std::env::var_os("HOME")
        .filter(|h| !h.is_empty())
        .map(PathBuf::from)
}
