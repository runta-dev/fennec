//! Isolated visual fixtures for comparing the native renderer with the design.
//! No account, daemon, terminal process or remote service is used in this mode.
use serde_json::Value;
use std::sync::LazyLock;

static FIXTURE: LazyLock<Option<Value>> = LazyLock::new(|| {
    let path = std::env::var_os("FENNEC_DESKTOP_PREVIEW")?;
    let bytes = std::fs::read(path).ok()?;
    serde_json::from_slice(&bytes).ok()
});
pub fn active() -> bool {
    FIXTURE.is_some()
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
pub fn usage() -> Option<Value> {
    FIXTURE.as_ref()?.get("usage").cloned()
}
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
