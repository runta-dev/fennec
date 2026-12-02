//! The Mac daemon's control socket (~/.config/fennec/ipc/control.sock):
//! one JSON line `{version, id, method, params}` per connection, one reply
//! line `{version, id, result | error}`. Same protocol as
//! native/macos/ControlClient.swift.

use anyhow::{Context as _, Result, anyhow, bail};
use serde_json::{Value, json};
use std::io::{BufRead, BufReader, Write};
use std::path::PathBuf;
use std::time::Duration;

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

/// Blocking: call from a background task.
#[cfg(unix)]
pub fn call(method: &str, params: Value) -> Result<Value> {
    // FEN-464: what each call costs this thread, while the bench measures.
    let cost = crate::bench::rpc_start(method, &params);
    let mut stream =
        std::os::unix::net::UnixStream::connect(socket()).context("Fennec isn't running")?;
    stream.set_read_timeout(Some(Duration::from_secs(30)))?;
    stream.set_write_timeout(Some(Duration::from_secs(30)))?;
    let id = format!(
        "desktop-{}",
        std::time::SystemTime::now()
            .duration_since(std::time::UNIX_EPOCH)
            .map(|d| d.as_nanos())
            .unwrap_or(0)
    );
    let mut line =
        serde_json::to_vec(&json!({"version": 1, "id": id, "method": method, "params": params}))?;
    line.push(b'\n');
    stream.write_all(&line)?;
    let mut reply = String::new();
    BufReader::new(stream).take(8 << 20).read_line(&mut reply)?;
    let bytes = reply.len();
    let mut reply: Value = serde_json::from_str(&reply).context("invalid reply from Fennec")?;
    if let Some(cost) = cost {
        cost.done(bytes);
    }
    if reply["id"] != id {
        bail!("invalid reply from Fennec");
    }
    if let Some(error) = reply.get("error").filter(|e| !e.is_null()) {
        return Err(anyhow!(
            "{}",
            error["message"]
                .as_str()
                .unwrap_or("Fennec could not do that")
        ));
    }
    Ok(reply.get_mut("result").map(Value::take).unwrap_or(Value::Null))
}

#[cfg(not(unix))]
pub fn call(_: &str, _: Value) -> Result<Value> {
    bail!("Fennec isn't running")
}

use std::io::Read as _;
