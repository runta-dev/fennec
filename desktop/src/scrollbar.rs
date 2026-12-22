//! Terminal scrollbar geometry and painting.

use gpui::{Bounds, Pixels, Window, fill, point, px, size};

/// The thumb's width.
pub const WIDTH: Pixels = px(6.0);
/// The gap between the thumb and the lane's right edge.
pub const INSET: Pixels = px(2.0);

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
