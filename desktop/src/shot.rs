//! Window screenshots for development and checks, as herdr-app's `shot`:
//! with FENNEC_DESKTOP_SHOT=<file.png>, writing `<file.png>.request` makes the
//! window show what it names (`project:<id>`, `request:<n>` (FEN-316: that
//! thread of the shown project in the session modal),
//! `settings:<id>:<general|knowledge|channels>`, `session:<address>`,
//! `main[:<id>]` (a project's owner agent channel, FEN-298), `main-session:<n>`
//! (the home project's channel with that card's session modal open, as a
//! click on the card does),
//! `side-tab:<sessions|ingestions>` (the column's tab beside a channel,
//! drawn in the title bar), `column-width:<pt>` (preview only),
//! `mark-done:<n>` (Mark done on the shown project's card, with its Undo toast),
//! `rail-width:<pt>` (the sidebar, 0 for the default width; preview only),
//! `hover:<x>,<y>` (a mouse move to that point, for hover states; preview only),
//! `press:<x>,<y>` (FEN-402: the left button held down there, for press states;
//! nothing is clicked; preview only),
//! `ingestion:<name>[:events|health]` (FEN-334: that ingestion's modal on a
//! tab, Overview by default), `watcher-flash:<name>` (its
//! card's 1 s highlight, as when it acts),
//! `main-reply:<id>` (FEN-366: Reply on that channel message, its quote above
//! the box), `main-menu:<id>[:<x>,<y>]` (that message's menu at the point),
//! `compose:<text>` (FEN-428: the channel's draft, `\n` for new lines; preview
//! only), `grow-at:<t>` (FEN-428: the composer's last height change held at
//! `t` of its ease, 0..1, `off` lets go; preview only),
//! `motion-pin:<t>` (FEN-436: transitions started next hold at progress t,
//! `off` lets go; preview only), `agenda-open` (FEN-482: every folding agenda item
//! of the shown project opened; preview only), `theme:<dark|light>` (the theme switch, as
//! Settings makes it; preview only),
//! `main-wait:<loading|connecting|reveal>` (FEN-384: the shown channel
//! waiting for its first read, or that read coming in; preview only),
//! or nothing) and save its next frame to the PNG, then delete the request.

use std::io::Write as _;
use std::path::{Path, PathBuf};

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
