//! FEN-785: usage telemetry from the Desktop window (docs/telemetry.md).
//! The window never sends anything itself: it hands each event to the local
//! Fennec service (`telemetry.record`), which adds the common fields, applies
//! the Settings switch (on by default) and sends it. Only the schema's values,
//! numbers and booleans go in; never names, paths or text.

use serde_json::{Value, json};

pub fn terminal_send(identity: &str) {
    use sha2::{Digest, Sha256};
    let mut digest = Sha256::digest(format!("fennec-terminal:{identity}").as_bytes());
    digest[6] = (digest[6] & 0x0f) | 0x40;
    digest[8] = (digest[8] & 0x3f) | 0x80;
    let hex: Vec<String> = digest[..16].iter().map(|byte| format!("{byte:02x}")).collect();
    let identity = [hex[..4].concat(), hex[4..6].concat(), hex[6..8].concat(), hex[8..10].concat(), hex[10..16].concat()].join("-");
    record("operation_finished", json!({"op": "message_send", "message_kind": "session", "run_id": identity, "outcome": "ok", "duration_ms": 0}));
}

/// Hands an event to the Fennec service in the background.
pub fn record(event: &'static str, fields: Value) {
    let qa = cfg!(debug_assertions) && std::env::var("FENNEC_TELEMETRY_TEST").as_deref() == Ok("1");
    if cfg!(test) || crate::preview::active() || (crate::shot::background() && !qa) {
        return;
    }
    std::thread::spawn(move || {
        let _ = crate::control::call(
            "telemetry.record",
            json!({"client": "desktop", "event": event, "fields": fields}),
        );
    });
}
