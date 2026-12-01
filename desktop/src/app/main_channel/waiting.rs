//! FEN-384: the channel before its first read ("Loading messages…", or
//! "Connecting to the cloud computer…" while the cloud computer isn't
//! ready). It replaces FEN-364's bare spinner with the Fennec fox, moving
//! exactly as the fox by the panel's title and in the menu bar does (#538:
//! "match this animation"): the same frames, length, easing, ear travel and
//! tilt origin, read from the one definition they use,
//! `native/macos/UI/fox-motion.json` (a 900 ms twitch: left ear flicks and
//! settles, then the right, a blink, a small body sway). The panel plays it
//! once when it opens; here it plays again after `REST`, with one quiet line
//! of text under it.
//!
//! The fox moves forever, so it is painted by the motion layer
//! (`motion_layer::mascot`, on its 30 fps frames, FEN-392): the cached
//! message list lays out an empty slot and its frames don't build the list
//! again. Only paint positions change per frame, never layout. Once faded
//! out it asks for no frames and doesn't keep macOS's native spinners off.
//!
//! In and out:
//! - It shows after `DELAY` and fades in over `FADE_IN` (the onboarding
//!   stage's `opacity .28s ease`), so a channel read within a moment never
//!   flashes it.
//! - The text swaps like Grok's status text: opacity + 4 px up, 300 ms
//!   `(.1,.9,.2,1)`.
//! - When the first read comes in, it fades out over `FADE_OUT` on Grok's
//!   exit curve while the messages fade in over `REVEAL` on its dialog
//!   curve, so the list never flashes in.
//! - Reduce motion: the fox stands still (no frames), fades are 120 ms.
use super::*;
use crate::app::motion::{self, Bezier};
use std::cell::Cell;

/// How long the channel waits before showing that it waits.
const DELAY: Duration = Duration::from_millis(150);
const FADE_IN: Duration = Duration::from_millis(280);
pub(super) const FADE_OUT: Duration = Duration::from_millis(160);
pub(super) const REVEAL: Duration = Duration::from_millis(240);
/// The fox's size (the onboarding's peeking fox is 58 px, its sign-in
/// logo 76 px).
const FOX: f32 = 56.0;
/// Grok's status-text swap curve.
const TEXT_SWAP: Bezier = Bezier(0.1, 0.9, 0.2, 1.0);

thread_local! {
    /// How visible the waiting state is now (0..=1): set by the pane's fade
    /// while it builds, read by the motion layer when it paints the fox.
    static ALPHA: Cell<f32> = const { Cell::new(0.0) };
}

/// How visible the waiting state is now.
pub(super) fn alpha() -> f32 {
    ALPHA.with(Cell::get)
}

/// Preview only: `motion-pin:<t>` (FEN-436) holds these fades at `t`.
fn pin(t: f32) -> f32 {
    crate::app::screen_motion::pinned().unwrap_or(t)
}

/// Whether a fade that started `since` ago and lasts `d` still runs (or
/// is held by `motion-pin`).
pub(super) fn running(since: Duration, d: Duration) -> bool {
    since < reduced(d) || crate::app::screen_motion::pinned().is_some()
}

fn reduced(d: Duration) -> Duration {
    if ui::reduce_motion() { motion::REDUCED.min(d) } else { d }
}

/// The waiting state, centred; `failed` when the last read failed (the
/// cloud computer isn't ready). `episode` names this wait: a new one
/// replays the fade in.
pub(super) fn waiting(episode: u64, failed: bool) -> AnyElement {
    let delay = if ui::reduce_motion() { Duration::ZERO } else { DELAY };
    let fade = reduced(FADE_IN);
    let total = delay + fade;
    let curve = motion::EASE;
    let at = move |t: f32| {
        let ms = t * total.as_secs_f32();
        curve.at(((ms - delay.as_secs_f32()) / fade.as_secs_f32()).clamp(0.0, 1.0))
    };
    let text = div()
        .relative()
        .text_size(px(13.0))
        .font_weight(FontWeight::MEDIUM)
        .text_color(c("f_muted"))
        .child(t(if failed { "main_connecting" } else { "main_loading" }));
    let swap = motion::Enter { duration: Duration::from_millis(300), curve: TEXT_SWAP, rise: 4.0 };
    let text = motion::enter(
        SharedString::from(format!("main-wait-text-{episode}-{}", u8::from(failed))),
        swap,
        text,
        |el, dy| el.top(dy),
    );
    v_flex()
        .id("main-loading")
        .debug_selector(|| "main-loading".to_owned())
        .items_center()
        .gap(px(14.0))
        .child(fox())
        .child(text)
        .with_animation(
            SharedString::from(format!("main-wait-{episode}")),
            Animation::new(total),
            move |el, t| {
                let a = at(pin(t));
                ALPHA.with(|c| c.set(a));
                el.opacity(a)
            },
        )
        .into_any_element()
}

/// The waiting state leaving as the messages come in: from `from` (how
/// visible it was then) to nothing over `FADE_OUT`.
pub(super) fn leaving(episode: u64, failed: bool, from: f32) -> AnyElement {
    let curve = motion::EXIT;
    v_flex()
        .id("main-loading-out")
        .items_center()
        .gap(px(14.0))
        .child(fox())
        .child(
            div()
                .text_size(px(13.0))
                .font_weight(FontWeight::MEDIUM)
                .text_color(c("f_muted"))
                .child(t(if failed { "main_connecting" } else { "main_loading" })),
        )
        .with_animation(
            SharedString::from(format!("main-wait-out-{episode}")),
            Animation::new(reduced(FADE_OUT)).with_easing(move |t| curve.at(t)),
            move |el, t| {
                let a = from * (1.0 - pin(t));
                ALPHA.with(|c| c.set(a));
                el.opacity(a)
            },
        )
        .into_any_element()
}

/// The messages coming in after a wait: opacity 0→1 on the dialog curve.
pub(super) fn reveal<E: IntoElement + Styled + 'static>(episode: u64, list: E) -> AnyElement {
    let curve = motion::DIALOG_CURVE;
    list.with_animation(
        SharedString::from(format!("main-reveal-{episode}")),
        Animation::new(reduced(REVEAL)).with_easing(move |t| curve.at(t)),
        |el, t| el.opacity(pin(t)),
    )
    .into_any_element()
}

fn fox() -> AnyElement {
    let size = gpui::size(px(FOX), px(FOX));
    super::super::motion_layer::mascot(size, paint_fox, || alpha() > 0.0, move || {
        canvas(
            |_, _, _| {},
            |bounds, _, window, _| {
                if paint_fox(bounds, window) {
                    window.request_animation_frame();
                }
            },
        )
        .w(size.width)
        .h(size.height)
        .flex_none()
        .into_any_element()
    })
}

/// The fox's twitch, the same definition the macOS menu bar icon and the
/// panel's title fox play (`native/macos/UI/fox-motion.json`): frames of
/// (at, left ear, right ear, eye open, tilt in degrees) over `duration_ms`,
/// eased on cubic-bezier(`ease`) between frames.
#[derive(serde::Deserialize)]
pub(super) struct FoxMotion {
    pub(super) duration_ms: f32,
    pub(super) ease: [f32; 4],
    pub(super) ear_tip: [f32; 2],
    pub(super) tilt_origin: [f32; 2],
    pub(super) frames: Vec<[f32; 5]>,
}

pub(super) static MOTION: std::sync::LazyLock<FoxMotion> = std::sync::LazyLock::new(|| {
    serde_json::from_str(include_str!("../../../../native/macos/UI/fox-motion.json")).expect("fox-motion.json")
});

/// The panel plays the twitch once when it opens; while the channel waits
/// it plays again after this long at rest.
const REST: f32 = 1.6;

/// The fox's pose `secs` into its loop (the twitch, then `REST` still):
/// (left, right, eye, tilt).
pub(super) fn pose(secs: f32) -> (f32, f32, f32, f32) {
    let m = &*MOTION;
    let length = m.duration_ms / 1000.0;
    let p = secs.rem_euclid(length + REST) / length;
    if p >= 1.0 {
        let last = m.frames[m.frames.len() - 1];
        return (last[1], last[2], last[3], last[4]);
    }
    // As Fennec.swift's animateFoxIcon: the first frame at or past p, and
    // the one before it.
    let upper = m.frames.iter().position(|f| f[0] >= p).unwrap_or(m.frames.len() - 1).max(1);
    let (a, b) = (m.frames[upper - 1], m.frames[upper]);
    let t = ((p - a[0]) / (b[0] - a[0])).clamp(0.0, 1.0);
    let [x1, y1, x2, y2] = m.ease;
    let e = motion::Bezier(x1, y1, x2, y2).at(t);
    let mix = |k: usize| a[k] + (b[k] - a[k]) * e;
    (mix(1), mix(2), mix(3), mix(4))
}

fn clock() -> f32 {
    static START: std::sync::OnceLock<std::time::Instant> = std::sync::OnceLock::new();
    START.get_or_init(std::time::Instant::now).elapsed().as_secs_f32()
}

fn rgb(hex: u32) -> Hsla {
    gpui::rgb(hex).into()
}

/// Paints the fox into `bounds` as it is now; whether it wants another
/// frame (not while it stands still or can't be seen).
fn paint_fox(bounds: Bounds<Pixels>, window: &mut Window) -> bool {
    let alpha = alpha();
    if alpha <= 0.0 {
        return false;
    }
    let still = ui::reduce_motion();
    let now = clock();
    let (left, right, eye, tilt) = if still { (0.0, 0.0, 1.0, 0.0) } else { pose(now) };
    let s = f32::from(bounds.size.width) / 64.0;
    let (sin, cos) = tilt.to_radians().sin_cos();
    let (ox, oy) = (f32::from(bounds.origin.x), f32::from(bounds.origin.y));
    // SVG units (64×64) to the window: tilted about `tilt_origin` (32, 48), the
    // panel's `transform-origin: 50% 75%` / the icon's (9, 13.5) of 18.
    let [px0, py0] = MOTION.tilt_origin;
    let at = move |x: f32, y: f32| {
        let (dx, dy) = (x - px0, y - py0);
        let (x, y) = (px0 + dx * cos - dy * sin, py0 + dx * sin + dy * cos);
        point(px(ox + x * s), px(oy + y * s))
    };
    let fill = |window: &mut Window, color: u32, build: &dyn Fn(&mut PathBuilder)| {
        let mut path = PathBuilder::fill();
        build(&mut path);
        if let Ok(path) = path.build() {
            window.paint_path(path, rgb(color).opacity(alpha));
        }
    };
    let [ex, ey] = MOTION.ear_tip;
    let (lx, ly, rx, ry) = (left * ex, left * ey, right * ex, right * ey);
    // Head with both ears, the ears' tips moved by the twitch.
    fill(window, 0xFFD8A1, &|p| {
        p.move_to(at(5.0, 39.0));
        p.line_to(at(5.0 + lx, 9.0 + ly));
        p.cubic_bezier_to(at(9.0 + lx, 7.0 + ly), at(5.0 + lx, 6.0 + ly), at(7.0 + lx, 5.0 + ly));
        p.line_to(at(32.0, 22.0));
        p.line_to(at(55.0 - rx, 7.0 + ry));
        p.cubic_bezier_to(at(59.0 - rx, 9.0 + ry), at(57.0 - rx, 5.0 + ry), at(59.0 - rx, 6.0 + ry));
        p.line_to(at(59.0, 39.0));
        p.line_to(at(34.0, 57.0));
        p.cubic_bezier_to(at(30.0, 57.0), at(32.8, 57.9), at(31.2, 57.9));
        p.close();
    });
    fill(window, 0xFFB953, &|p| {
        p.move_to(at(8.0 + lx, 6.0 + ly));
        p.line_to(at(32.0, 22.0));
        p.line_to(at(20.0, 31.0));
        p.close();
    });
    fill(window, 0xF7A136, &|p| {
        p.move_to(at(56.0 - rx, 6.0 + ry));
        p.line_to(at(32.0, 22.0));
        p.line_to(at(44.0, 31.0));
        p.close();
    });
    // Face.
    fill(window, 0xF38D25, &|p| {
        p.move_to(at(5.0, 39.0));
        p.line_to(at(30.0, 22.0));
        p.cubic_bezier_to(at(34.0, 22.0), at(31.2, 21.2), at(32.8, 21.2));
        p.line_to(at(59.0, 39.0));
        p.line_to(at(34.0, 57.0));
        p.cubic_bezier_to(at(30.0, 57.0), at(32.8, 57.9), at(31.2, 57.9));
        p.close();
    });
    // Its lit left half.
    fill(window, 0xFFA83F, &|p| {
        p.move_to(at(5.0, 39.0));
        p.line_to(at(32.0, 22.0));
        p.line_to(at(32.0, 58.0));
        p.line_to(at(30.0, 57.0));
        p.close();
    });
    // Eyes (squeezed by the blink) and nose.
    for (cx, cy, rx, ry) in [(24.0, 40.0, 2.6, 2.6 * eye), (40.0, 40.0, 2.6, 2.6 * eye), (32.0, 52.0, 3.2, 3.3)] {
        fill(window, 0x3B332E, &|p| ellipse(p, &at, cx, cy, rx, ry.max(0.05)));
    }
    !still
}

/// An ellipse as four cubic arcs, through `at`.
fn ellipse(p: &mut PathBuilder, at: &dyn Fn(f32, f32) -> Point<Pixels>, cx: f32, cy: f32, rx: f32, ry: f32) {
    const K: f32 = 0.552_284_8;
    let (kx, ky) = (rx * K, ry * K);
    p.move_to(at(cx + rx, cy));
    p.cubic_bezier_to(at(cx, cy + ry), at(cx + rx, cy + ky), at(cx + kx, cy + ry));
    p.cubic_bezier_to(at(cx - rx, cy), at(cx - kx, cy + ry), at(cx - rx, cy + ky));
    p.cubic_bezier_to(at(cx, cy - ry), at(cx - rx, cy - ky), at(cx - kx, cy - ry));
    p.cubic_bezier_to(at(cx + rx, cy), at(cx + kx, cy - ry), at(cx + rx, cy - ky));
    p.close();
}
