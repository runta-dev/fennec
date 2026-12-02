//! FEN-452: a steady trackpad-like scroll over the channel, for measuring
//! what a scroll frame costs (`scroll-sweep:<secs>` shot request, preview
//! only). Every 8 ms (a 120 Hz trackpad) it sends the window a real
//! `ScrollWheelEvent` over the middle of the list, so it takes the same
//! path as the person's: gpui's scroll listener, the list's own wheel
//! listener, hover under a still pointer. It goes up to the top, back down
//! to the bottom, and again, until `secs` have passed.
use super::*;

/// Pixels per event: ~1.4 screens a second on a 700 px list, a brisk swipe.
const STEP: f32 = 8.0;
const TICK: Duration = Duration::from_millis(8);

pub(in crate::app) fn run(scroll: ScrollHandle, secs: f32, window: &mut Window, cx: &mut Context<FennecWindow>) -> Task<()> {
    cx.spawn_in(window, async move |_, cx| {
        let end = std::time::Instant::now() + Duration::from_secs_f32(secs);
        let mut up = true;
        let mut first = true;
        while std::time::Instant::now() < end {
            let view = scroll.bounds();
            let position = view.center();
            let offset = f32::from(scroll.offset().y);
            let max = f32::from(scroll.max_offset().y);
            if up && offset >= -1.0 {
                up = false;
            } else if !up && offset <= -max + 1.0 {
                up = true;
            }
            let dy = if up { STEP } else { -STEP };
            let sent = cx.update(|window, cx| {
                if first {
                    window.dispatch_event(
                        PlatformInput::MouseMove(MouseMoveEvent { position, pressed_button: None, modifiers: Modifiers::default() }),
                        cx,
                    );
                }
                window.dispatch_event(
                    PlatformInput::ScrollWheel(ScrollWheelEvent {
                        position,
                        delta: ScrollDelta::Pixels(point(px(0.0), px(dy))),
                        modifiers: Modifiers::default(),
                        touch_phase: TouchPhase::Moved,
                    }),
                    cx,
                );
            });
            if sent.is_err() {
                return;
            }
            first = false;
            cx.background_executor().timer(TICK).await;
        }
    })
}
