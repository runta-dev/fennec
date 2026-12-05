//! Window screenshots for development and checks, as herdr-app's `shot`:
//! with FENNEC_DESKTOP_SHOT=<file.png>, writing `<file.png>.request` makes the
//! window show what it names (`project:<id>`, `request:<n>` (FEN-316: that
//! thread of the shown project in the session modal),
//! `settings:<id>:<general|channels>`, `session:<address>`,
//! `main[:<id>]` (a project's owner agent channel, FEN-298), `main-session:<n>`
//! (the home project's channel with that card's session modal open, as a
//! click on the card does),
//! `side-tab:<sessions|agenda|ingestions|usage>` (the column's tab beside a channel),
//! `side-scroll:<px>` (its list scrolled down; preview/background only),
//! `column-width:<pt>` (preview only),
//! `mark-done:<n>` (Mark done on the shown project's card, with its Undo toast),
//! `rail-width:<pt>` (the sidebar, 0 for the default width; preview only),
//! `hover:<x>,<y>` (a mouse move to that point, for hover states; preview only),
//! `press:<x>,<y>` (FEN-402: the left button held down there, for press states;
//! nothing is clicked; preview only),
//! `ingestion:<name>[:events|health]` (FEN-334: that ingestion's modal on a
//! tab, Overview by default), `watcher-flash:<name>` (its
//! card's 1 s highlight, as when it acts),
//! `other-menu:<session name>[:<x>,<y>]` (FEN-749: a sidebar Sessions row's
//! menu at the point), `new-session-menu[:<x>,<y>]` (FEN-749: the Sessions +'s menu),
//! `main-reply:<id>` (FEN-366: Reply on that channel message, its quote above
//! `notification-sound` triggers the production sound path in preview mode.
//! the box), `main-menu:<id>[:<x>,<y>]` (that message's menu at the point),
//! `compose:<text>` (FEN-428: the channel's draft, `\n` for new lines; preview
//! only), `grow-at:<t>` (FEN-428: the composer's last height change held at
//! `t` of its ease, 0..1, `off` lets go; preview only),
//! `motion-pin:<t>` (FEN-436: transitions started next hold at progress t,
//! `off` lets go; preview only), `agenda-open` (FEN-482: every folding agenda item
//! of the shown project opened; preview only), `agenda-open:<block>` (one folding
//! agenda item opened by its document block index), `theme:<dark|light>` (the theme switch, as
//! Settings makes it; preview only),
//! `language:<en-US|zh-CN>` (window-only language; preview/background shots),
//! `main-wait:<loading|connecting|reveal>` (FEN-384: the shown channel
//! waiting for its first read, or that read coming in; preview only),
//! `churn:<secs>` (FEN-693: a busy board's updates to the shown channel and
//! its Sessions list, logging the list's offset; preview only),
//! `keys:<key key …>` (FEN-677: those keys pressed and let go, in gpui's
//! notation, e.g. `keys:tab tab enter`; preview/background shots),
//! or nothing) and save its next frame to the PNG, then delete the request.

use std::io::Write as _;
use std::path::{Path, PathBuf};

#[derive(serde::Deserialize)]
struct ListExpectation {
    project: String,
    at: String,
    items: Vec<crate::board::Request>,
    #[serde(default)]
    require_remote: bool,
}

struct ListMeasurement {
    expected: ListExpectation,
    started: std::time::Instant,
    ready: bool,
    confirmed: bool,
    visible: bool,
    output: PathBuf,
}

static LIST_MEASUREMENT: std::sync::Mutex<Option<ListMeasurement>> = std::sync::Mutex::new(None);
static LIST_MEASURING: std::sync::atomic::AtomicBool = std::sync::atomic::AtomicBool::new(false);

pub fn measure_list(project: &str) -> anyhow::Result<()> {
    let shot = path().ok_or_else(|| anyhow::anyhow!("Screenshot mode is required"))?;
    let expected: ListExpectation = serde_json::from_slice(&std::fs::read(format!("{}.expected.json", shot.display()))?)?;
    anyhow::ensure!(expected.project == project && !expected.items.is_empty(), "Expected project rows are required");
    *LIST_MEASUREMENT.lock().unwrap() = Some(ListMeasurement {
        expected, started: std::time::Instant::now(), ready: false, confirmed: false, visible: false,
        output: PathBuf::from(format!("{}.measurement.json", shot.display())),
    });
    LIST_MEASURING.store(true, std::sync::atomic::Ordering::Relaxed);
    Ok(())
}

pub fn measure_list_confirmed(project: &str, requested_at: std::time::Instant) {
    if !LIST_MEASURING.load(std::sync::atomic::Ordering::Relaxed) { return; }
    if let Some(measurement) = LIST_MEASUREMENT.lock().unwrap().as_mut()
        && measurement.expected.project == project && requested_at >= measurement.started {
        measurement.confirmed = true;
    }
}

pub fn measuring_list() -> bool {
    LIST_MEASURING.load(std::sync::atomic::Ordering::Relaxed)
}

pub fn measure_list_reveal(id: &str, visible: bool) {
    if let Some(measurement) = LIST_MEASUREMENT.lock().unwrap().as_mut()
        && id == format!("sessions-reveal-{}", measurement.expected.project) {
        measurement.visible = visible;
    }
}

pub fn measure_list_rows(project: &str, shown: &[&crate::board::Request], visible: bool) {
    if !LIST_MEASURING.load(std::sync::atomic::Ordering::Relaxed) { return; }
    if let Some(measurement) = LIST_MEASUREMENT.lock().unwrap().as_mut() {
        let expected = &measurement.expected;
        measurement.ready = visible && project == expected.project && shown.len() >= expected.items.len()
            && shown.iter().zip(&expected.items).all(|(actual, expected)| {
                actual.number == expected.number && actual.title == expected.title
                    && actual.status == expected.status && actual.updated == expected.updated
            });
    }
}

pub fn measure_list_painted() {
    if !LIST_MEASURING.load(std::sync::atomic::Ordering::Relaxed) { return; }
    let mut pending = LIST_MEASUREMENT.lock().unwrap();
    if !pending.as_ref().is_some_and(|measurement| measurement.ready && measurement.visible && (!measurement.expected.require_remote || measurement.confirmed)) { return; }
    let measurement = pending.take().unwrap();
    LIST_MEASURING.store(false, std::sync::atomic::Ordering::Relaxed);
    let result = serde_json::json!({"project": measurement.expected.project,
        "expected_at": measurement.expected.at, "rows": measurement.expected.items.len(),
        "seconds": measurement.started.elapsed().as_secs_f64(),
        "visible": true,
        "boundary": if measurement.expected.require_remote { "open_to_cloud_confirmed_rows_painted" } else { "open_to_fresh_rows_painted" }});
    if let Err(error) = std::fs::write(&measurement.output, result.to_string()) {
        tracing::warn!("list measurement: {error}");
    }
}

pub fn path() -> Option<PathBuf> {
    std::env::var_os("FENNEC_DESKTOP_SHOT").map(PathBuf::from)
}

pub fn background() -> bool {
    path().is_some() && std::env::var("FENNEC_DESKTOP_SHOT_BACKGROUND").as_deref() == Ok("1")
}

pub fn request(shot: &Path) -> Option<String> {
    let request = PathBuf::from(format!("{}.request", shot.display()));
    let text = std::fs::read_to_string(&request).ok()?;
    let _ = std::fs::remove_file(&request);
    Some(text.trim().to_owned())
}

/// herdr-app's control::save_shot.
pub fn save<C: gpui::AppContext>(window: gpui::AnyWindowHandle, cx: &mut C, path: &Path) -> anyhow::Result<()> {
    let image = window.render_current_to_image(cx)?;
    let mut bytes = Vec::new();
    {
        let mut encoder = png::Encoder::new(&mut bytes, image.width(), image.height());
        encoder.set_color(png::ColorType::Rgba);
        encoder.set_depth(png::BitDepth::Eight);
        encoder.set_source_srgb(png::SrgbRenderingIntent::Perceptual);
        encoder.write_header()?.write_image_data(image.as_raw())?;
    }
    let temporary = path.with_file_name(format!(".fennec-shot-{}.png", std::process::id()));
    let mut file = std::fs::File::create(&temporary)?;
    file.write_all(&bytes)?;
    file.sync_all()?;
    std::fs::rename(&temporary, path)?;
    Ok(())
}
