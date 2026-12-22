use super::motion::Bezier;
use std::time::{Duration, Instant};
pub(super) const CURVE: Bezier = Bezier(0.23, 1.0, 0.32, 1.0);
/// Eased progress of something started at `since` lasting `length`; `None`
/// once it has finished.
pub(crate) fn progress(since: Instant, length: Duration, now: Instant) -> Option<f32> {
    let t = now.saturating_duration_since(since).as_secs_f32() / length.as_secs_f32();
    (t < 1.0).then(|| CURVE.at(t))
}
