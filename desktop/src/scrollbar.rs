//! Fennec's one scrollbar look, shared by the terminal and the project
//! channel (FEN-416). Grok Bot's (1.4.0 CSS): only a thumb, no track or
//! line, 6 px wide (`--scrollbar-size`), fully rounded, the text color at
//! 14% (`--cursor-scrollbar-thumb-background`), 26% while dragged; 2 px in
//! from the right edge. It shows whenever there is something to scroll and
//! doesn't fade, so it never asks for frames of its own (FEN-392).
//! (FEN-416's first version had a 4 px `muted` thumb on a 1 px rail; the
//! user found it over-designed.)

use gpui::{Bounds, Pixels, Window, fill, point, px, size};

/// The thumb's width.
pub const WIDTH: Pixels = px(6.0);
/// The gap between the thumb and the lane's right edge.
pub const INSET: Pixels = px(2.0);

/// A thumb's top and length in px inside a `track` px lane: the scrollable
/// content is `total` long, its `len` long viewport sits `offset` from its
/// top (any unit, the same for all three). None when nothing scrolls; `min`
/// keeps a thumb over very long content grabbable.
pub fn thumb(total: f32, offset: f32, len: f32, track: f32, min: f32) -> Option<(f32, f32)> {
    if total <= len || len <= 0.0 || track <= 0.0 {
        return None;
    }
    let thumb = (track * len / total).clamp(min.min(track), track);
    let travel = track - thumb;
    let top = if travel <= 0.0 { 0.0 } else { offset.clamp(0.0, total - len) / (total - len) * travel };
    Some((top, thumb))
}

/// Where a thumb dragged to `top` px puts the viewport, as its distance
/// from the content's top (`thumb`'s `offset`).
pub fn offset_at(total: f32, len: f32, track: f32, min: f32, top: f32) -> f32 {
    let Some((_, thumb)) = thumb(total, 0.0, len, track, min) else { return 0.0 };
    let travel = track - thumb;
    if travel <= 0.0 {
        return 0.0;
    }
    top.clamp(0.0, travel) / travel * (total - len)
}

/// Where in the thumb a press at `y` holds it: the press point when it is
/// on the thumb, otherwise its middle (a press on the rail centres the
/// thumb there).
pub fn grab_at(top: f32, len: f32, y: f32) -> f32 {
    if y >= top && y < top + len { y - top } else { len / 2.0 }
}

/// The thumb's opacity over the text color, at rest and while dragged.
const REST: f32 = 0.14;
const DRAGGED: f32 = 0.26;

/// Paints the thumb in a lane ending at `right` whose track starts at
/// `top`, the thumb `thumb_top` px down it and `thumb_len` long; `dragged`
/// while the person holds it. `snap` rounds a box to device pixels.
/// Returns the thumb's box.
pub fn paint(
    window: &mut Window,
    right: Pixels,
    top: Pixels,
    (thumb_top, thumb_len): (f32, f32),
    dragged: bool,
    snap: impl Fn(Bounds<Pixels>) -> Bounds<Pixels>,
) -> Bounds<Pixels> {
    let x = right - WIDTH - INSET;
    let color = crate::ui::c("f_text").opacity(if dragged { DRAGGED } else { REST });
    let thumb = Bounds::new(point(x, top + px(thumb_top)), size(WIDTH, px(thumb_len)));
    window.paint_quad(fill(snap(thumb), color).corner_radii(WIDTH / 2.0));
    thumb
}

#[cfg(test)]
mod tests {
    use super::{grab_at, offset_at, thumb};

    #[test]
    fn thumb_is_the_viewport_share_of_the_track() {
        assert_eq!(thumb(1000.0, 0.0, 250.0, 200.0, 20.0), Some((0.0, 50.0)));
        assert_eq!(thumb(1000.0, 750.0, 250.0, 200.0, 20.0), Some((150.0, 50.0)));
        assert_eq!(thumb(250.0, 0.0, 250.0, 200.0, 20.0), None);
        // Very long content keeps a grabbable thumb.
        assert_eq!(thumb(1_000_000.0, 0.0, 250.0, 200.0, 20.0), Some((0.0, 20.0)));
    }

    #[test]
    fn dragging_maps_back_to_the_offset() {
        assert_eq!(offset_at(1000.0, 250.0, 200.0, 20.0, 75.0), 375.0);
        assert_eq!(offset_at(1000.0, 250.0, 200.0, 20.0, 500.0), 750.0);
        assert_eq!(offset_at(1000.0, 250.0, 200.0, 20.0, -5.0), 0.0);
        assert_eq!(grab_at(10.0, 50.0, 30.0), 20.0);
        assert_eq!(grab_at(10.0, 50.0, 100.0), 25.0);
    }
}
