use gpui::{prelude::*, *};
use std::cell::RefCell;
use std::time::Instant;
use std::io::Write;

fn log_path() -> Option<&'static std::path::PathBuf> {
    static PATH: std::sync::OnceLock<Option<std::path::PathBuf>> = std::sync::OnceLock::new();
    PATH.get_or_init(|| std::env::var_os("FENNEC_DESKTOP_INTERACTION_LOG").map(Into::into)).as_ref()
}

pub fn action(operation: &str, project: &str, cached: bool) {
    if log_path().is_some() { begin(operation, project, cached); }
}

struct Sample {
    operation: String,
    project: String,
    started: Instant,
    cached: bool,
    row: Option<String>,
    ready: bool,
    painted: bool,
    reveal_after: Option<Instant>,
    /// FEN-600: for views drawn with `skeleton::reveal` (thread, side
    /// tabs): the reveal id prefix whose content ends the sample, and
    /// whether its skeleton was drawn first (then its reveal must have run
    /// 50 ms, like the channel's).
    marker: Option<String>,
    waited: bool,
}

impl Sample {
    fn complete(&self, now: Instant, opacity: f32) -> bool {
        self.painted && self.ready && opacity > 0.1
            && self.reveal_after.is_none_or(|after| now >= after)
    }

    fn accepts(&self, key: &str) -> bool {
        match self.row.as_deref() {
            Some(expected) => expected == key,
            None => self.operation != "send",
        }
    }
}

thread_local! {
    static SAMPLE: RefCell<Option<Sample>> = const { RefCell::new(None) };
    static SCROLL: RefCell<Option<Scroll>> = const { RefCell::new(None) };
}

pub fn begin(operation: &str, project: &str, cached: bool) {
    begin_at(operation, project, cached, Instant::now());
}

/// FEN-600: a sample that started earlier (cold start: at process start).
pub fn begin_at(operation: &str, project: &str, cached: bool, started: Instant) {
    SAMPLE.with(|sample| *sample.borrow_mut() = Some(Sample {
        operation: operation.into(), project: project.into(), started,
        cached, row: None, ready: false, painted: false, reveal_after: None,
        marker: None, waited: false,
    }));
}

/// FEN-600: a sample that ends when the view revealed under `marker` (a
/// `skeleton::reveal` id prefix) shows its content.
pub fn begin_view(operation: &str, project: &str, marker: &str, cached: bool) {
    begin(operation, project, cached);
    SAMPLE.with(|sample| {
        if let Some(sample) = sample.borrow_mut().as_mut() {
            sample.marker = Some(marker.into());
        }
    });
}

/// FEN-600: called by `skeleton::reveal` for every view it draws.
pub fn reveal(id: &str, content: bool) {
    SAMPLE.with(|sample| {
        let mut sample = sample.borrow_mut();
        let Some(sample) = sample.as_mut() else { return };
        if !sample.marker.as_deref().is_some_and(|marker| id.starts_with(marker)) || sample.ready {
            return;
        }
        if !content {
            sample.waited = true;
            return;
        }
        sample.ready = true;
        sample.painted = true;
        if sample.waited {
            sample.reveal_after = Some(Instant::now() + std::time::Duration::from_millis(50));
        }
    });
}

/// FEN-600: scrolling a long channel: each frame moves it `step` px towards
/// older messages, for `frames` frames; the main thread's time per frame is
/// recorded.
struct Scroll {
    project: String,
    step: f32,
    left: u32,
    frames: Vec<u64>,
    started: Instant,
}

pub fn begin_scroll(project: &str, step: f32, frames: u32) {
    SCROLL.with(|scroll| *scroll.borrow_mut() = Some(Scroll {
        project: project.into(), step, left: frames, frames: Vec::new(), started: Instant::now(),
    }));
}

/// The px to scroll the channel by in this frame, while scrolling is measured.
pub fn scroll_step() -> Option<f32> {
    SCROLL.with(|scroll| scroll.borrow().as_ref().filter(|s| s.left > 0).map(|s| s.step))
}

fn scroll_frame(us: u64) {
    let done = SCROLL.with(|scroll| {
        let mut scroll = scroll.borrow_mut();
        let s = scroll.as_mut()?;
        // The first frame is the one the request arrived in.
        s.frames.push(us);
        s.left = s.left.saturating_sub(1);
        if s.left == 0 { scroll.take() } else { None }
    });
    let Some(s) = done else { return };
    let mut frames = s.frames.clone();
    frames.sort_unstable();
    let ms = |us: u64| us as f64 / 1000.0;
    let p95 = frames[((frames.len() * 95).div_ceil(100)).saturating_sub(1).min(frames.len() - 1)];
    write(serde_json::json!({
        "operation": "scroll", "project": s.project, "cached": true,
        "milliseconds": ms(*frames.last().unwrap_or(&0)),
        "frame_p95_ms": ms(p95), "frames": frames.len(),
        "over_16ms": frames.iter().filter(|&&us| us > 16_667).count(),
        "duration_ms": s.started.elapsed().as_secs_f64() * 1000.0,
        "at": chrono::Utc::now().to_rfc3339(),
        "boundary": "main_thread_cpu_per_frame_while_scrolling",
        "gpu_presentation_measured": false,
    }));
}

pub fn sent(row: String) {
    SAMPLE.with(|sample| {
        if let Some(sample) = sample.borrow_mut().as_mut() {
            sample.row = Some(row);
        }
    });
}

pub fn rekey(from: &str, to: &str) {
    SAMPLE.with(|sample| {
        if let Some(sample) = sample.borrow_mut().as_mut() {
            if sample.row.as_deref() == Some(from) { sample.row = Some(to.into()); }
        }
    });
}

pub fn view(project: &str, loaded: bool, reveal_after: Option<Instant>) {
    SAMPLE.with(|sample| {
        if let Some(sample) = sample.borrow_mut().as_mut() {
            if sample.marker.is_some() {
                return;
            }
            // FEN-600: a cold start opens whichever project comes first.
            if sample.operation == "cold_start" && sample.project.is_empty() && loaded {
                sample.project = project.into();
            }
            sample.ready = sample.project == project && loaded;
            sample.reveal_after = reveal_after;
        }
    });
}

pub fn row(key: &str, item: AnyElement) -> AnyElement {
    static ENABLED: std::sync::OnceLock<bool> = std::sync::OnceLock::new();
    if !ENABLED.get_or_init(|| crate::shot::background() || log_path().is_some()) { return item; }
    let key = key.to_owned();
    div().relative().w_full().child(item).child(
        canvas(|_, _, _| {}, move |bounds, _, window, _| {
            let visible = bounds.intersect(&window.content_mask().bounds);
            if visible.size.width > px(0.0) && visible.size.height > px(0.0) {
                SAMPLE.with(|sample| {
                    if let Some(sample) = sample.borrow_mut().as_mut() {
                        if sample.accepts(&key) {
                            sample.painted = true;
                        }
                    }
                });
            }
        }).absolute().size_full(),
    ).into_any_element()
}

#[cfg(test)]
mod tests {
    use super::{begin, rekey, sent, view, SAMPLE};
    use std::time::Instant;

    #[test]
    fn cached_rows_become_visible_without_another_child_paint() {
        begin("open", "project", true);
        let now = Instant::now();
        view("project", true, Some(now + std::time::Duration::from_millis(50)));
        SAMPLE.with(|sample| {
            let mut pending = sample.borrow_mut();
            let sample = pending.as_mut().unwrap();
            sample.painted = true;
            assert!(!sample.complete(now, 1.0));
            let later = now + std::time::Duration::from_millis(60);
            assert!(!sample.complete(later, 0.0));
            assert!(sample.complete(later, 0.2));
            pending.take();
        });
    }

    #[test]
    fn sending_requires_its_own_bubble_even_when_confirmed_before_paint() {
        begin("send", "project", true);
        SAMPLE.with(|sample| assert!(!sample.borrow().as_ref().unwrap().accepts("old")));
        sent("pending-1".into());
        rekey("unrelated", "99");
        SAMPLE.with(|sample| assert!(sample.borrow().as_ref().unwrap().accepts("pending-1")));
        rekey("pending-1", "42");
        SAMPLE.with(|sample| {
            let mut sample = sample.borrow_mut();
            let sample = sample.take().unwrap();
            assert!(sample.accepts("42"));
            assert!(!sample.accepts("pending-1"));
            assert!(!sample.accepts("old"));
        });
    }
}

/// The end of a frame whose main-thread work took `us` (None: unknown).
pub fn frame_end(us: Option<u64>) {
    if let Some(us) = us {
        scroll_frame(us);
    }
    let complete = SAMPLE.with(|sample| {
        let mut sample = sample.borrow_mut();
        let now = Instant::now();
        if sample.as_ref().is_some_and(|sample| sample.complete(now,
            crate::app::screen_motion::project_opacity(now))) {
            sample.take()
        } else { None }
    });
    let Some(sample) = complete else { return };
    let elapsed = sample.started.elapsed().as_secs_f64() * 1000.0;
    write(serde_json::json!({
        "operation": sample.operation, "project": sample.project, "cached": sample.cached,
        "milliseconds": elapsed, "at": chrono::Utc::now().to_rfc3339(),
        "boundary": if sample.marker.is_some() {
            "action_dispatch_to_view_content_cpu_paint_end"
        } else if sample.operation == "cold_start" {
            "process_start_to_visible_channel_row_cpu_paint_end"
        } else {
            "action_dispatch_to_visible_row_cpu_paint_end"
        },
        "gpu_presentation_measured": false,
    }));
}

fn write(result: serde_json::Value) {
    if let Some(path) = crate::shot::path() {
        if let Err(error) = std::fs::write(format!("{}.interaction.json", path.display()), result.to_string()) {
            tracing::warn!("interaction measurement: {error}");
        }
    }
    if let Some(path) = log_path() {
        let written = std::fs::OpenOptions::new().create(true).append(true).open(path)
            .and_then(|mut file| writeln!(file, "{result}"));
        if let Err(error) = written { tracing::warn!("interaction measurement: {error}"); }
    }
}
