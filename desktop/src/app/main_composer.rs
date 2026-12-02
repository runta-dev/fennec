//! FEN-318: the channel's message box, a rounded capsule: + (attach images)
//! at its left, the text in the middle, a round send button at its right.
//! Enter sends and Shift-Enter starts a new line, as before (FEN-294);
//! pasting or dropping images still adds them to the draft, shown inside the
//! capsule above the text.
//!
//! FEN-428: its height eases when the content grows or shrinks
//! (`main_channel::grow`): the capsule's inner box is drawn at the eased
//! height and the content, laid out at full height, sits at its bottom and
//! is clipped while it grows. Only the frames of the ease are drawn.
use super::*;
use crate::ui::{self, c};

/// The capsule's buttons: a circle this wide.
const BUTTON: f32 = 30.0;

impl FennecWindow {
    pub(super) fn main_composer(
        &self,
        has_text: bool,
        focused: bool,
        key: &str,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        let pick_key = key.to_owned();
        let round = |id: &'static str| {
            div()
                .id(id)
                .debug_selector(move || id.into())
                .size(px(BUTTON))
                .flex_none()
                .rounded_full()
                .flex()
                .items_center()
                .justify_center()
                // The capsule focuses its box on press; the buttons don't.
                .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
        };
        let attach = round("main-attach")
            .hover(|s| s.bg(c("f_line")))
            .active(|s| s.bg(ui::press_bg()))
            .on_click(cx.listener(move |this, _, window, cx| this.pick_draft_images(pick_key.clone(), window, cx)))
            .child(ui::icon("plus", 17.0, c("f_muted")));
        let send = round("main-send")
            .when(has_text, |d| {
                d.bg(c("f_text"))
                    .cursor_pointer()
                    .hover(|s| s.bg(c("f_text").opacity(0.9)))
                    .active(|s| s.bg(c("f_text").opacity(0.8)))
                    .on_click(cx.listener(|this, _, window, cx| this.send_main(window, cx)))
            })
            .when(!has_text, |d| d.bg(c("f_line")))
            .child(ui::icon("arrow-up", 16.0, if has_text { c("f_card") } else { c("f_muted") }));
        // FEN-428: the height the inner box has this frame; the list reads
        // it to stay at the bottom while it changes.
        let (height, easing) = self.main.grow.get().height(std::time::Instant::now());
        if easing {
            window.request_animation_frame();
        }
        self.main.composer_drawn.set(height);
        let grow = self.main.grow.clone();
        let measure = canvas(
            move |bounds, window, _| {
                let mut g = grow.get();
                if g.measured(bounds.size.height.into(), bounds.size.width.into(), std::time::Instant::now(), ui::reduce_motion()) {
                    window.request_animation_frame();
                }
                grow.set(g);
            },
            |_, _, _, _| {},
        )
        .absolute()
        .top_0()
        .left_0()
        .size_full();
        div().flex_none().px(px(18.0)).pb(px(16.0)).child(
            v_flex()
                .relative()
                .on_mouse_down(
                    MouseButton::Left,
                    cx.listener(|this, _, window, cx| this.main.input.read(cx).focus_handle(cx).focus(window, cx)),
                )
                .rounded(px(BUTTON / 2.0 + 6.0))
                .bg(c("f_card"))
                .border_1()
                .border_color(if focused { c("f_text").opacity(0.22) } else { c("f_field") })
                // FEN-366: Esc drops the reply being written (Grok Bot's composer).
                .on_key_down(cx.listener(|this, e: &KeyDownEvent, _, cx| {
                    if e.keystroke.key == "escape" && this.cancel_reply(cx) {
                        cx.stop_propagation();
                    }
                }))
                // FEN-428: the box is as tall as the ease says; the content
                // keeps its full height at the box's bottom (the text line
                // being typed stays put) and the canvas reports that height.
                .child(
                    v_flex()
                        .debug_selector(|| "main-composer-box".into())
                        .w_full()
                        .overflow_hidden()
                        .justify_end()
                        .when_some(height, |d, h| d.h(px(h)))
                        .child(
                            v_flex()
                                .debug_selector(|| "main-composer-content".into())
                                .relative()
                                .flex_none()
                                .w_full()
                                .p(px(6.0))
                                .gap(px(4.0))
                                // FEN-366: the message being replied to, above everything in the box.
                                .when_some(self.composer_quote(cx), |d, quote| {
                                    d.child(div().px(px(2.0)).pt(px(2.0)).pb(px(2.0)).child(quote))
                                })
                                .when_some(self.draft_images(key, cx), |d, images| {
                                    d.child(div().px(px(6.0)).pt(px(2.0)).child(images))
                                })
                                .when_some(self.request_image_status(key), |d, status| {
                                    d.child(div().px(px(8.0)).text_size(px(11.0)).text_color(c("f_muted")).child(t(status)))
                                })
                                .child(
                                    h_flex()
                                        .items_end()
                                        .gap(px(6.0))
                                        .child(attach)
                                        .child(
                                            div()
                                                .flex_1()
                                                .min_w_0()
                                                .py(px(4.0))
                                                .text_size(px(13.5))
                                                .line_height(relative(1.6))
                                                .debug_selector(|| "main-input".into())
                                                .when({
                                                    static ENABLED: std::sync::OnceLock<bool> = std::sync::OnceLock::new();
                                                    *ENABLED.get_or_init(|| std::env::var("FENNEC_DESKTOP_INPUT_BENCH").as_deref() == Ok("1"))
                                                }, |element| {
                                                    element.relative().child(canvas(|_, _, _| {}, |bounds, _, window, _| {
                                                        if let Some(path) = crate::shot::path() {
                                                            let origin = window.bounds().origin;
                                                            let region = serde_json::json!({
                                                                "x": f32::from(origin.x + bounds.origin.x),
                                                                "y": f32::from(origin.y + bounds.origin.y),
                                                                "width": f32::from(bounds.size.width),
                                                                "height": f32::from(bounds.size.height),
                                                                "scale": window.scale_factor(),
                                                            });
                                                            static LAST: std::sync::Mutex<String> = std::sync::Mutex::new(String::new());
                                                            let region = region.to_string();
                                                            let mut last = LAST.lock().unwrap();
                                                            if *last != region {
                                                                if std::fs::write(format!("{}.input-region.json", path.display()), &region).is_ok() {
                                                                    *last = region;
                                                                }
                                                            }
                                                        }
                                                    }).absolute().size_full())
                                                })
                                                .child(Textarea::new(&self.main.input)),
                                        )
                                        .child(send),
                                )
                                .child(measure),
                        ),
                ),
        )
    }
}
