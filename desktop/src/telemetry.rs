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

use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};

static TIMING_ACTIVE: AtomicBool = AtomicBool::new(true);
static TIMING_GENERATION: AtomicU64 = AtomicU64::new(1);

/// FEN-1041: mirrors iOS FEN-1039 `setTimingActive`. When the app goes to the
/// background or the window is minimized/hidden, invalidate all in-flight
/// operation timers and do not start new ones until active and visible again.
pub fn set_timing_active(active: bool) {
    let was = TIMING_ACTIVE.swap(active, Ordering::AcqRel);
    if !active && was {
        TIMING_GENERATION.fetch_add(1, Ordering::AcqRel);
    }
}

/// An in-flight Desktop telemetry timing span (FEN-1041).
#[derive(Clone, Copy, Debug)]
pub struct OpSpan {
    op: &'static str,
    started: Instant,
    generation: u64,
    step: Option<&'static str>,
}

impl OpSpan {
    pub fn set_step(&mut self, step: &'static str) {
        self.step = Some(step);
    }

    fn is_valid(&self) -> bool {
        TIMING_ACTIVE.load(Ordering::Acquire)
            && TIMING_GENERATION.load(Ordering::Acquire) == self.generation
    }
}

/// Starts timing `op` when the window is active and visible.
pub fn begin_op(op: &'static str) -> Option<OpSpan> {
    begin_op_with_step(op, None)
}

/// Starts timing `op` with an optional schema `step` value.
pub fn begin_op_with_step(op: &'static str, step: Option<&'static str>) -> Option<OpSpan> {
    if !TIMING_ACTIVE.load(Ordering::Acquire) {
        return None;
    }
    let generation = TIMING_GENERATION.load(Ordering::Acquire);
    Some(OpSpan { op, started: Instant::now(), generation, step })
}

/// Finishes `span` and records `operation_finished` unless the window was
/// backgrounded or minimized while it was in flight.
pub fn finish_op(span: OpSpan, result: Result<(), &anyhow::Error>) {
    if !span.is_valid() {
        return;
    }
    let mut fields = json!({
        "op": span.op,
        "duration_ms": span.started.elapsed().as_millis() as u64,
    });
    if let Some(step) = span.step {
        fields["step"] = json!(step);
    }
    match result {
        Ok(()) => {
            fields["outcome"] = json!("ok");
        }
        Err(err) => {
            let (outcome, kind) = classify_error(err);
            fields["outcome"] = json!(outcome);
            fields["error"] = json!(kind);
        }
    }
    record("operation_finished", fields);
}

fn classify_text(text: &str) -> Option<&'static str> {
    let lower = text.to_ascii_lowercase();
    if lower.contains("context canceled") || lower.contains("context cancelled") {
        return Some("canceled");
    }
    if lower.contains("timeout")
        || lower.contains("timed out")
        || lower.contains("deadline exceeded")
    {
        return Some("timeout");
    }
    if lower.contains("invalid reply from fennec") {
        return Some("decode");
    }
    if lower.contains("fennec isn't running") {
        return Some("unavailable");
    }
    if lower.contains("connection")
        || lower.contains("disconnected")
        || lower.contains("eof")
        || lower.contains("network is unreachable")
        || lower.contains("network is down")
        || lower.contains("no route to host")
        || lower.contains("no such host")
        || lower.contains("broken pipe")
    {
        return Some("network");
    }
    None
}

/// Reduces a Desktop board/control error to the existing telemetry schema's
/// `(outcome, error)` enum pair (matching `internal/cli/board_telemetry.go`
/// and `internal/telemetry/errors.go`). Never sends raw error text.
pub fn classify_error(err: &anyhow::Error) -> (&'static str, &'static str) {
    let kind = if err.chain().any(|cause| cause.is::<serde_json::Error>()) {
        "decode"
    } else if let Some(fault) = err
        .chain()
        .find_map(|cause| cause.downcast_ref::<crate::control::Fault>())
    {
        match fault.code.as_str() {
            "not_found" => "not_found",
            "conflict" | "key_taken" | "board_changed" => "conflict",
            "model_refused" => "http_4xx",
            "invalid_params" => {
                if fault.message == "Invalid board request" {
                    "invalid"
                } else {
                    "http_4xx"
                }
            }
            "board_failed" => "http_5xx",
            "timeout" => "timeout",
            "canceled" => "canceled",
            "login_required" => "auth",
            "not_ready" | "unavailable" => {
                classify_text(&fault.message).unwrap_or("unavailable")
            }
            _ => classify_text(&fault.message).unwrap_or("unknown"),
        }
    } else if let Some(io_err) = err
        .chain()
        .find_map(|cause| cause.downcast_ref::<std::io::Error>())
    {
        use std::io::ErrorKind;
        match io_err.kind() {
            ErrorKind::TimedOut | ErrorKind::WouldBlock => "timeout",
            ErrorKind::ConnectionRefused
            | ErrorKind::ConnectionReset
            | ErrorKind::ConnectionAborted
            | ErrorKind::NotConnected
            | ErrorKind::BrokenPipe
            | ErrorKind::UnexpectedEof => "network",
            ErrorKind::NotFound => "unavailable",
            _ => classify_text(&format!("{err:#}")).unwrap_or("unknown"),
        }
    } else {
        classify_text(&format!("{err:#}")).unwrap_or("unknown")
    };
    let outcome = match kind {
        "timeout" => "timeout",
        "canceled" => "canceled",
        _ => "failed",
    };
    (outcome, kind)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn classify_error_maps_faults_io_and_decode() {
        let fault = |code: &str, message: &str| {
            anyhow::Error::new(crate::control::Fault {
                code: code.to_owned(),
                message: message.to_owned(),
            })
        };
        assert_eq!(classify_error(&fault("timeout", "request timed out")), ("timeout", "timeout"));
        assert_eq!(classify_error(&fault("canceled", "context canceled")), ("canceled", "canceled"));
        assert_eq!(classify_error(&fault("not_found", "missing")), ("failed", "not_found"));
        assert_eq!(classify_error(&fault("board_failed", "500")), ("failed", "http_5xx"));
        assert_eq!(classify_error(&fault("login_required", "sign in")), ("failed", "auth"));
        assert_eq!(classify_error(&fault("unavailable", "cloud sleeping")), ("failed", "unavailable"));
        assert_eq!(
            classify_error(&fault("not_ready", "context deadline exceeded")),
            ("timeout", "timeout")
        );
        let io_timeout = anyhow::Error::new(std::io::Error::new(std::io::ErrorKind::TimedOut, "timed out"));
        assert_eq!(classify_error(&io_timeout), ("timeout", "timeout"));
        let decode_err: anyhow::Error = serde_json::from_str::<serde_json::Value>("{").unwrap_err().into();
        assert_eq!(classify_error(&decode_err), ("failed", "decode"));
    }

    #[test]
    fn backgrounding_invalidates_in_flight_spans() {
        set_timing_active(true);
        let span = begin_op_with_step("project_switch_fresh", Some("cache_hit")).expect("active span");
        assert!(span.is_valid());
        set_timing_active(false);
        assert!(!span.is_valid());
        assert!(begin_op("channel_open_fresh").is_none());
        set_timing_active(true);
        // Old span stays invalid after returning to foreground.
        assert!(!span.is_valid());
        let fresh = begin_op("channel_open_fresh").expect("new span after foreground");
        assert!(fresh.is_valid());
    }
}
