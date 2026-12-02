//! FEN-384: the waiting fox moves as the panel's title fox and the menu
//! bar icon do, from their one definition (`fox-motion.json`).
use super::waiting::{pose, MOTION};

#[test]
fn it_reads_the_definition_the_menu_bar_fox_plays() {
    let m = &*MOTION;
    assert_eq!(m.duration_ms, 900.0);
    assert_eq!(m.ease, [0.3, 0.0, 0.3, 1.0]);
    assert_eq!(m.ear_tip, [4.27, 4.98]);
    assert_eq!(m.tilt_origin, [32.0, 48.0]);
    assert_eq!(m.frames.first().map(|f| f[0]), Some(0.0));
    assert_eq!(m.frames.last().map(|f| f[0]), Some(1.0));
    assert!(m.frames.windows(2).all(|w| w[0][0] < w[1][0]));
}

#[test]
fn it_lands_on_each_frame_as_the_panel_does() {
    // Exactly at a frame's time the pose is that frame (Fennec.swift's
    // animateFoxIcon interpolates from the frame before to the first at or
    // past the progress).
    for f in &MOTION.frames[1..] {
        let (l, r, eye, tilt) = pose(f[0] * MOTION.duration_ms / 1000.0);
        assert!((l - f[1]).abs() < 1e-3 && (r - f[2]).abs() < 1e-3, "{f:?}");
        assert!((eye - f[3]).abs() < 1e-3 && (tilt - f[4]).abs() < 1e-3, "{f:?}");
    }
}

#[test]
fn it_rests_between_twitches_and_plays_again() {
    let rest = pose(1.2);
    assert_eq!(rest, (0.0, 0.0, 1.0, 0.0));
    let length = MOTION.duration_ms / 1000.0;
    let period = length + 1.6;
    let (l, ..) = pose(period + 0.12 * length);
    assert!((l - 1.0).abs() < 1e-3);
}
