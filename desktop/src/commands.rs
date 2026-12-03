//! What the menu bar app asks of the window, one JSON object per line on
//! stdin (native/macos/DesktopWindow.swift). Started by hand from a terminal,
//! the window reads nothing.

use serde::Deserialize;
use std::io::{BufRead, IsTerminal};
use std::sync::Mutex;

#[derive(Debug, PartialEq, Deserialize)]
#[serde(tag = "command", rename_all = "kebab-case")]
pub enum Command {
    Preview { url: String },
    /// Focus the New Request box, holding the catalog's `desktop.<starter>`
    /// text when the box is empty (JAR-13: Add my own agent).
    NewRequest {
        #[serde(default)]
        starter: String,
    },
}

static RECEIVER: Mutex<Option<async_channel::Receiver<Command>>> = Mutex::new(None);
static SENDER: Mutex<Option<async_channel::Sender<Command>>> = Mutex::new(None);

pub fn preview(url: &str) -> bool {
    if !["fennec-preview://", "http://localhost:47823/p/", "http://127.0.0.1:47823/p/"].iter().any(|prefix| url.starts_with(prefix)) { return false; }
    SENDER.lock().unwrap().as_ref().is_some_and(|sender| sender.try_send(Command::Preview { url: url.to_owned() }).is_ok())
}

/// Starts reading stdin; call once at start, before the window opens.
pub fn listen() {
    let stdin = std::io::stdin();
    let (tx, rx) = async_channel::unbounded();
    *RECEIVER.lock().unwrap() = Some(rx);
    *SENDER.lock().unwrap() = Some(tx.clone());
    if stdin.is_terminal() { return; }
    std::thread::spawn(move || {
        for line in stdin.lock().lines() {
            let Ok(line) = line else { break };
            match parse(&line) {
                Some(command) => {
                    if tx.send_blocking(command).is_err() {
                        break;
                    }
                }
                None if line.trim().is_empty() => {}
                None => tracing::warn!("ignored a command the window does not know"),
            }
        }
    });
}

/// The window's end of the commands; the first caller gets them.
pub fn take() -> Option<async_channel::Receiver<Command>> {
    RECEIVER.lock().unwrap().take()
}

fn parse(line: &str) -> Option<Command> {
    serde_json::from_str(line.trim()).ok()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parses_new_request() {
        assert_eq!(
            parse(r#"{"command":"new-request","starter":"add_own_agent_draft"}"#),
            Some(Command::NewRequest { starter: "add_own_agent_draft".into() })
        );
        assert_eq!(
            parse(r#"{"command":"new-request"}"#),
            Some(Command::NewRequest { starter: String::new() })
        );
        assert_eq!(parse(r#"{"command":"other"}"#), None);
        assert_eq!(parse("not json"), None);
    }
}
