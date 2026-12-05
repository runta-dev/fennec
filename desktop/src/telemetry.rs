//! FEN-785: usage telemetry from the Desktop window (docs/telemetry.md).
//! The window never sends anything itself: it hands each event to the local
//! Fennec service (`telemetry.record`), which adds the common fields, applies
//! the Settings switch (on by default) and sends it. Only the schema's values,
//! numbers and booleans go in; never names, paths or text.

use serde_json::{Value, json};
use std::time::Instant;

pub fn terminal_send(identity: &str) {
    use sha2::{Digest, Sha256};
    let mut digest = Sha256::digest(format!("fennec-terminal:{identity}").as_bytes());
    digest[6] = (digest[6] & 0x0f) | 0x40;
    digest[8] = (digest[8] & 0x3f) | 0x80;
    let hex: Vec<String> = digest[..16].iter().map(|byte| format!("{byte:02x}")).collect();
    let identity = [hex[..4].concat(), hex[4..6].concat(), hex[6..8].concat(), hex[8..10].concat(), hex[10..16].concat()].join("-");
    record("operation_finished", json!({"op": "message_send", "message_kind": "session", "run_id": identity, "outcome": "ok", "duration_ms": 0}));
}

#[derive(Clone, Debug, Default, PartialEq, serde::Deserialize, serde::Serialize)]
#[serde(default)]
pub struct Trace {
    pub project_id: String,
    pub message_id: String,
    pub run_id: String,
    pub sent_at_ms: u64,
}

fn sent_messages() -> &'static std::sync::Mutex<std::collections::HashSet<String>> {
    static SENT: std::sync::OnceLock<std::sync::Mutex<std::collections::HashSet<String>>> =
        std::sync::OnceLock::new();
    SENT.get_or_init(Default::default)
}

pub fn sent(trace: &Trace) {
    if let Ok(mut messages) = sent_messages().lock() {
        if messages.len() >= 4096 {
            messages.clear();
        }
        messages.insert(trace.message_id.clone());
    }
}

pub fn reply(event: &'static str, traces: &[Trace]) {
    use std::collections::HashSet;
    use std::sync::{Mutex, OnceLock};
    static SEEN: OnceLock<Mutex<HashSet<String>>> = OnceLock::new();
    let now = std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .unwrap_or_default()
        .as_millis() as u64;
    let Ok(mut seen) = SEEN.get_or_init(Default::default).lock() else {
        return;
    };
    for trace in traces {
        if trace.run_id.is_empty() || now.saturating_sub(trace.sent_at_ms) > 86_400_000 {
            continue;
        }
        let key = format!("{event}:{}:{}", trace.message_id, trace.run_id);
        if seen.len() >= 4096 {
            seen.clear();
        }
        if seen.insert(key) {
            let live = sent_messages()
                .lock()
                .is_ok_and(|messages| messages.contains(&trace.message_id));
            record(
                event,
                json!({"project_id": trace.project_id, "message_id": trace.message_id,
                "run_id": trace.run_id, "duration_ms": now.saturating_sub(trace.sent_at_ms), "outcome": "ok",
                "step": if live { "live" } else { "history" }}),
            );
        }
    }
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
