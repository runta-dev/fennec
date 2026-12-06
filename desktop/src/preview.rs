//! Isolated visual fixtures for comparing the native renderer with the design.
//! No account, daemon, terminal process or production board is used in this mode.
use serde_json::Value;
use std::sync::{LazyLock, Mutex};

static FIXTURE: LazyLock<Option<Value>> = LazyLock::new(|| {
    let path = std::env::var_os("FENNEC_DESKTOP_PREVIEW")?;
    let bytes = std::fs::read(path).ok()?;
    serde_json::from_slice(&bytes).ok()
});
pub fn active() -> bool {
    FIXTURE.is_some()
}

/// FEN-430: request statuses changed by the shot hook
/// `request-status:<n>:<status>`, served over the fixture's so polls keep them.
static STATUS: Mutex<Vec<(u64, String)>> = Mutex::new(Vec::new());

pub fn set_status(number: u64, status: &str) {
    let mut changed = STATUS.lock().unwrap_or_else(|e| e.into_inner());
    changed.retain(|(n, _)| *n != number);
    changed.push((number, status.to_owned()));
}

fn with_statuses(path: &str, mut value: Value) -> Value {
    if path.ends_with("/requests")
        && let Some(items) = value.as_array_mut()
    {
        let changed = STATUS.lock().unwrap_or_else(|e| e.into_inner());
        for item in items {
            if let Some((_, status)) = changed.iter().find(|(n, _)| item["number"].as_u64() == Some(*n)) {
                item["status"] = Value::String(status.clone());
            }
        }
    }
    value
}

pub fn request_images() -> std::collections::HashMap<String, Vec<crate::board::Attachment>> {
    FIXTURE
        .as_ref()
        .and_then(|f| serde_json::from_value(f["request_images"].clone()).ok())
        .unwrap_or_default()
}
/// FEN-348: a channel image's file, from the fixture's `attachment_files`
/// (`{"<attachment id>": "/absolute/path.png"}`), standing in for the
/// daemon's `board.attachment.url`.
pub fn attachment_file(id: &str) -> Option<std::path::PathBuf> {
    FIXTURE.as_ref()?["attachment_files"][id].as_str().map(Into::into)
}
pub fn terminals() -> Vec<Value> {
    FIXTURE
        .as_ref()
        .and_then(|f| f["terminals"].as_array())
        .cloned()
        .unwrap_or_default()
}
/// Optional per-terminal activity presentations, as `desktop.activity.update` returns them.
pub fn activity() -> Value {
    FIXTURE
        .as_ref()
        .map(|f| f["activity"].clone())
        .unwrap_or_default()
}
/// Optional extra tabs per session group: `{"<group>": ["<terminal address>", ...]}`.
pub fn shells() -> std::collections::HashMap<String, Vec<String>> {
    FIXTURE
        .as_ref()
        .and_then(|f| serde_json::from_value(f["shells"].clone()).ok())
        .unwrap_or_default()
}
pub fn call(method: &str, path: &str) -> Option<anyhow::Result<Value>> {
    let fixture = FIXTURE.as_ref()?;
    // FEN-398: `"delays": {"<path prefix>": <ms>}` holds matching reads that
    // long (board reads run off the main thread), to show loading states.
    if let Some(delays) = fixture["delays"].as_object() {
        if let Some(ms) = delays.iter().find(|(prefix, _)| path.starts_with(prefix.as_str())).and_then(|(_, ms)| ms.as_u64()) {
            std::thread::sleep(std::time::Duration::from_millis(ms));
        }
    }
    Some(if method != "GET" {
        // FEN-342: a fixture may let a write succeed, to show its result
        // (`"writes": {"PATCH /v1/projects/p/requests/1": {}}`).
        fixture["writes"]
            .get(format!("{method} {path}"))
            .cloned()
            .map(|reply| fresh_message(path, reply))
            .ok_or_else(|| anyhow::anyhow!("Visual preview is read-only"))
    } else {
        fixture["responses"]
            .get(path)
            .or_else(|| prefixed(fixture, path))
            .cloned()
            .map(|value| with_statuses(path, value))
            .ok_or_else(|| anyhow::anyhow!("No preview fixture for {path}"))
    })
}
/// FEN-600: each post to a channel gets its own id (the fixture's plus how
/// many went before), as the board would give it.
fn fresh_message(path: &str, mut reply: Value) -> Value {
    static POSTED: std::sync::atomic::AtomicU64 = std::sync::atomic::AtomicU64::new(0);
    if path.ends_with("/main/messages") && let Some(id) = reply["id"].as_u64() {
        reply["id"] = Value::from(id + POSTED.fetch_add(1, std::sync::atomic::Ordering::Relaxed));
    }
    reply
}
/// FEN-600: `"prefixes": {"<path prefix>": <reply>}` answers reads whose path
/// carries a stamp or id (long polls, deltas) by their longest matching
/// prefix; pair them with `delays` so a long poll waits as it would.
fn prefixed<'a>(fixture: &'a Value, path: &str) -> Option<&'a Value> {
    fixture["prefixes"]
        .as_object()?
        .iter()
        .filter(|(prefix, _)| path.starts_with(prefix.as_str()))
        .max_by_key(|(prefix, _)| prefix.len())
        .map(|(_, value)| value)
}
/// FEN-434: `"swap_pin": 0.5` holds every `Swap` transition (status text,
/// skeleton crossfade) at that point, for screenshots of the motion.
pub fn swap_pin() -> Option<f32> {
    FIXTURE.as_ref().and_then(|f| f["swap_pin"].as_f64()).map(|t| t as f32)
}
/// FEN-434: `"swap_from": {"<swap id>": "<old value>"}`: that swap starts as
/// if its value had just changed from the old one.
pub fn swap_from(id: &str) -> Option<String> {
    FIXTURE.as_ref().and_then(|f| f["swap_from"][id].as_str().map(str::to_owned))
}
/// FEN-447: optional `account.profile` reply (`display_name`, `email`,
/// `avatar_url`, and `avatar_file`: a PNG to draw instead of asking the
/// daemon); without it a preview reads the running daemon's.
pub fn profile() -> Option<Value> {
    FIXTURE.as_ref().map(|f| f["profile"].clone()).filter(|v| v.is_object())
}
/// FEN-1078: optional `agent_state`, a daemon `state.get` reply the
/// window reads agent readiness from (sign-in and choose-model hints).
pub fn agent_state() -> Option<Value> {
    FIXTURE.as_ref().map(|f| f["agent_state"].clone()).filter(|v| v.is_object())
}
/// Optional `account.billing` reply for the plan label and Settings › Billing & plan.
pub fn billing() -> Option<Value> {
    FIXTURE.as_ref().map(|f| f["billing"].clone()).filter(|v| !v.is_null())
}
