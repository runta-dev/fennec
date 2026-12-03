//! FEN-785: anonymous telemetry from the Desktop window (docs/telemetry.md).
//! The window never sends anything itself: it hands each event to the local
//! Fennec service (`telemetry.record`), which adds the common fields, applies
//! the Settings switch (on by default) and sends it. Only the schema's values,
//! numbers and booleans go in; never names, paths or text.

use serde_json::{json, Value};
use std::time::Instant;

/// Hands an event to the Fennec service in the background.
pub fn record(event: &'static str, fields: Value) {
    if cfg!(test) || crate::preview::active() || crate::shot::background() {
        return;
    }
    std::thread::spawn(move || {
        let _ = crate::control::call(
            "telemetry.record",
            json!({"client": "desktop", "event": event, "fields": fields}),
        );
    });
}

/// Records `operation_finished` for `op`, started at `started`.
pub fn telemetry_op(op: &'static str, started: Instant, ok: bool) {
    let mut fields = json!({
        "op": op,
        "outcome": if ok { "ok" } else { "failed" },
        "duration_ms": started.elapsed().as_millis() as u64,
    });
    if !ok {
        fields["error"] = json!("unknown");
    }
    record("operation_finished", fields);
}
