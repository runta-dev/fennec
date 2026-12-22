//! The Mac daemon's control socket (~/.config/fennec/ipc/control.sock):
//! one JSON line `{version, id, method, params}` per connection, one reply
//! line `{version, id, result | error}`. Same protocol as
//! native/macos/ControlClient.swift.

use anyhow::{Context as _, Result, bail};
use serde_json::{Value, json};
use std::io::{BufRead, BufReader, Write};
use std::path::{Path, PathBuf};
use std::time::{Duration, Instant, SystemTime};

pub fn socket() -> PathBuf {
    std::env::var_os("HOME")
        .map(PathBuf::from)
        .unwrap_or_default()
        .join(".config/fennec/ipc/control.sock")
}

pub fn available() -> bool {
    socket().exists()
}

pub fn computer_endpoint() -> Option<String> {
    let endpoint = std::fs::read_to_string(socket().with_file_name("computer.endpoint")).ok()?;
    valid_computer_endpoint(&endpoint).then_some(endpoint)
}

fn valid_computer_endpoint(endpoint: &str) -> bool {
    let Some((port, token)) = endpoint.strip_prefix("http://127.0.0.1:").and_then(|value| value.split_once('/')) else { return false; };
    port.parse::<u16>().is_ok_and(|port| port != 0)
        && token.len() >= 26
        && token.bytes().all(|byte| byte.is_ascii_alphanumeric())
}

#[test]
fn computer_endpoint_requires_loopback_port_and_capability() {
    assert!(valid_computer_endpoint("http://127.0.0.1:54321/ABCDEFGHIJKLMNOPQRSTUVWXYZ"));
    for endpoint in ["http://127.0.0.1:0/ABCDEFGHIJKLMNOPQRSTUVWXYZ", "http://127.0.0.1:70000/ABCDEFGHIJKLMNOPQRSTUVWXYZ", "http://example.com:54321/ABCDEFGHIJKLMNOPQRSTUVWXYZ", "http://127.0.0.1:54321/short", "http://127.0.0.1:54321/ABCDEFGHIJKLMNOPQRSTUVWXYZ/extra"] {
        assert!(!valid_computer_endpoint(endpoint));
    }
}

#[cfg(unix)]
fn daemon_restarting(socket: &Path) -> bool {
    let mut marker = socket.as_os_str().to_os_string();
    marker.push(".restarting");
    let Ok(meta) = std::fs::metadata(&marker) else {
        return false;
    };
    if meta.is_dir() {
        return false;
    }
    let Ok(modified) = meta.modified() else {
        return false;
    };
    match SystemTime::now().duration_since(modified) {
        Ok(age) => age <= Duration::from_secs(90),
        Err(err) => err.duration() <= Duration::from_secs(5),
    }
}

/// Blocking: call from a background task.
#[cfg(unix)]
pub fn call(method: &str, params: Value) -> Result<Value> {
    // FEN-464: what each call costs this thread, while the bench measures.
    let cost = crate::bench::rpc_start(method, &params);
    let sock = socket();
    let id = format!(
        "desktop-{}",
        SystemTime::now()
            .duration_since(std::time::UNIX_EPOCH)
            .map(|d| d.as_nanos())
            .unwrap_or(0)
    );
    let mut line =
        serde_json::to_vec(&json!({"version": 1, "id": id, "method": method, "params": params}))?;
    line.push(b'\n');
    let deadline = Instant::now() + Duration::from_secs(60);
    let mut delay = Duration::from_millis(150);
    loop {
        let mut stream = match std::os::unix::net::UnixStream::connect(&sock) {
            Ok(stream) => stream,
            Err(err) => {
                if method != "daemon.ping"
                    && daemon_restarting(&sock)
                    && Instant::now() < deadline
                {
                    let remaining = deadline.saturating_duration_since(Instant::now());
                    std::thread::sleep(delay.min(remaining));
                    delay = (delay * 2).min(Duration::from_millis(500));
                    continue;
                }
                return Err(err).context("Fennec isn't running");
            }
        };
        let read_secs = if method == "usage.reset" { 65 } else { 30 };
        stream.set_read_timeout(Some(Duration::from_secs(read_secs)))?;
        stream.set_write_timeout(Some(Duration::from_secs(30)))?;
        stream.write_all(&line)?;
        let mut reply = String::new();
        BufReader::new(stream).take(8 << 20).read_line(&mut reply)?;
        let bytes = reply.len();
        let mut reply: Value = serde_json::from_str(&reply).context("invalid reply from Fennec")?;
        if reply["id"] != id {
            bail!("invalid reply from Fennec");
        }
        if let Some(error) = reply.get("error").filter(|e| !e.is_null()) {
            if error["code"].as_str() == Some("daemon_restarting")
                && method != "daemon.ping"
                && Instant::now() < deadline
            {
                let remaining = deadline.saturating_duration_since(Instant::now());
                std::thread::sleep(delay.min(remaining));
                delay = (delay * 2).min(Duration::from_millis(500));
                continue;
            }
            if let Some(cost) = cost {
                cost.done(bytes);
            }
            return Err(Fault {
                code: error["code"].as_str().unwrap_or_default().to_owned(),
                message: error["message"]
                    .as_str()
                    .unwrap_or("Fennec could not do that")
                    .to_owned(),
            }
            .into());
        }
        if let Some(cost) = cost {
            cost.done(bytes);
        }
        return Ok(reply.get_mut("result").map(Value::take).unwrap_or(Value::Null));
    }
}

/// A refusal from the daemon. It reads as its message; a caller that has
/// words for a case matches `code` (FEN-960: `key_taken`).
#[derive(Debug)]
pub struct Fault {
    pub code: String,
    pub message: String,
}

impl std::fmt::Display for Fault {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str(&self.message)
    }
}

impl std::error::Error for Fault {}

/// The daemon's code for why a call failed, or "" (no answer, another error).
pub fn fault_code(error: &anyhow::Error) -> &str {
    error.downcast_ref::<Fault>().map_or("", |fault| fault.code.as_str())
}

#[cfg(not(unix))]
pub fn call(_: &str, _: Value) -> Result<Value> {
    bail!("Fennec isn't running")
}

use std::io::Read as _;
