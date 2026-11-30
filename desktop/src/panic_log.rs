//! Panics land in the daemon's daily log.
//!
//! A panic while the window draws unwinds into AppKit's callback and aborts
//! the process: macOS writes no crash report and stderr goes nowhere, so a
//! desktop app that quit on every launch left no trace of why. The hook writes
//! the message, location and backtrace to today's
//! `~/.config/fennec/logs/fennec-<date>.log` (the file Export logs collects)
//! before the default hook runs.

pub fn install() {
    let default_hook = std::panic::take_hook();
    std::panic::set_hook(Box::new(move |info| {
        write(&format!(
            "{info}\n{}",
            std::backtrace::Backtrace::force_capture()
        ));
        default_hook(info);
    }));
}

fn write(report: &str) {
    use std::io::Write as _;
    let Some(home) = std::env::var_os("HOME") else { return };
    let now = chrono::Local::now();
    let dir = std::path::Path::new(&home).join(".config/fennec/logs");
    let path = dir.join(format!("fennec-{}.log", now.format("%Y-%m-%d")));
    let _ = std::fs::create_dir_all(&dir);
    let file = std::fs::OpenOptions::new().create(true).append(true).open(path);
    if let Ok(mut file) = file {
        // One write, so the report doesn't interleave with the daemon's lines.
        let text = format!(
            "{} fennec-desktop panicked: {}\n",
            now.format("%Y/%m/%d %H:%M:%S"),
            report.trim_end()
        );
        let _ = file.write_all(text.as_bytes());
    }
}
