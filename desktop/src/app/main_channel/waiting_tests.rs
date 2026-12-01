//! FEN-384: the waiting fox moves as the onboarding's.
use super::waiting::{bob, pose};

#[test]
fn rests_at_the_start_and_end_of_its_cycle() {
    for p in [0.0, 0.999, 1.0, 2.0] {
        let (l, r, eye, tilt) = pose(p);
        assert!(l.abs() < 1e-2 && r.abs() < 1e-2 && (eye - 1.0).abs() < 1e-2 && tilt.abs() < 1e-1, "{p}: {l} {r} {eye} {tilt}");
    }
}

#[test]
fn twitches_left_then_right_then_blinks() {
    let (l, r, _, tilt) = pose(0.12);
    assert!((l - 1.0).abs() < 1e-3 && r.abs() < 1e-3 && (tilt + 2.2).abs() < 1e-3);
    let (l, r, _, tilt) = pose(0.40);
    assert!(l.abs() < 1e-3 && (r - 1.0).abs() < 1e-3 && (tilt - 2.2).abs() < 1e-3);
    let (_, _, eye, _) = pose(0.80);
    assert!((eye - 0.12).abs() < 1e-3);
}

#[test]
fn bobs_down_half_way_and_back() {
    assert!(bob(0.0).abs() < 1e-4);
    assert!((bob(0.5) - 3.5 / 58.0).abs() < 1e-3);
    assert!(bob(0.999) < 1e-3);
}

#[test]
fn a_twitching_ear_leans_forward_not_back() {
    use super::waiting::{EAR_X, EAR_Y};
    // The left ear's tip (8, 6) swings up and in toward the face, about as
    // far as a turn about the ear's root, and stays inside the 64-unit box.
    assert!(EAR_Y < 0.0 && EAR_X > 0.0);
    assert!(6.0 + EAR_Y > 0.0 && 5.0 + EAR_Y > 0.0);
}
