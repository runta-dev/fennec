//! FEN-414: a project's channel with no messages yet. It used to be one grey
//! paragraph about the owner agent, threads and follow-ups (the user: "could
//! this empty state be any uglier?"). Now it reads like a chat app's first screen
//! (Grok Bot's): the project's own avatar as the anchor, a short title, one
//! plain line, and three suggestions that fill the box. No internal words.
//!
//! It shows only once the channel's first read came back empty
//! (`MainState::loaded`): before that the channel is waiting (FEN-364 /
//! FEN-384) and shows its own loading state, never this.
//!
//! Motion: one fade + 8 px rise on the dialog curve the first frame it
//! appears for a project, then nothing; it asks for no frames at rest
//! (FEN-392). Reduce motion: a 120 ms fade (`motion::enter`).
use super::*;
use crate::app::motion;

/// The avatar's size: the sidebar draws project icons at 40 px; this is the
/// screen's anchor, a size up.
const AVATAR: f32 = 56.0;

/// The entrance: the dialog curve, a little slower and higher than a dialog.
const ENTER: motion::Enter =
    motion::Enter { duration: Duration::from_millis(320), curve: motion::DIALOG_CURVE, rise: 8.0 };

/// The suggestions: (selector, icon, label key, the text it puts in the box).
pub(super) const SUGGESTIONS: [(&str, &str, &str, &str); 3] = [
    ("main-empty-bug", "bug", "main_suggest_bug", "main_suggest_bug_text"),
    ("main-empty-feature", "sparkle", "main_suggest_feature", "main_suggest_feature_text"),
    ("main-empty-status", "pulse", "main_suggest_status", "main_suggest_status_text"),
];

impl FennecWindow {
    /// The empty channel of `project` (by id), centred in the list.
    pub(super) fn main_empty(&self, project: Option<&str>, cx: &mut Context<Self>) -> AnyElement {
        let project = project.and_then(|id| self.projects.iter().find(|p| p.id == id));
        let avatar = match project {
            Some(p) => ui::project_icon(p, AVATAR),
            None => img("fennec-project.png").size(px(AVATAR)).rounded_full().into_any_element(),
        };
        let chips = SUGGESTIONS.iter().map(|&(id, icon, label, text)| {
            h_flex()
                .id(id)
                .debug_selector(move || id.to_owned())
                .h(px(34.0))
                .px(px(14.0))
                .gap(px(7.0))
                .rounded_full()
                .border_1()
                .border_color(c("f_field"))
                .bg(ui::secondary_fill(0.0))
                .hover(|s| s.bg(ui::secondary_fill(1.0)))
                .active(|s| s.bg(ui::secondary_press()))
                .cursor_pointer()
                .child(ui::icon(icon, 14.0, c("f_muted")))
                .child(div().text_size(px(13.0)).text_color(c("f_text")).child(t(label)))
                .on_click(cx.listener(move |this, _, window, cx| {
                    this.fill_main(t(text).to_string(), window, cx);
                }))
        });
        let body = v_flex()
            .id("main-empty")
            .debug_selector(|| "main-empty".to_owned())
            .relative()
            .max_w(px(520.0))
            .px(px(16.0))
            .items_center()
            .child(avatar)
            .child(
                div()
                    .mt(px(18.0))
                    .text_size(px(20.0))
                    .font_weight(FontWeight::SEMIBOLD)
                    .text_color(c("f_text"))
                    .text_center()
                    .child(t("main_empty_title")),
            )
            .child(
                div()
                    .mt(px(6.0))
                    .text_size(px(13.5))
                    .text_color(c("f_muted"))
                    .text_center()
                    .child(t("main_empty_hint")),
            )
            .child(h_flex().mt(px(22.0)).gap(px(8.0)).flex_wrap().justify_center().children(chips));
        let key = project.map(|p| p.id.as_str()).unwrap_or_default();
        motion::enter(SharedString::from(format!("main-empty-{key}")), ENTER, body, |el, dy| el.top(dy))
    }

    /// A suggestion goes into the box (replacing what's there only when the
    /// box is empty), with the caret at its end, ready to finish and send.
    pub(super) fn fill_main(&mut self, text: String, window: &mut Window, cx: &mut Context<Self>) {
        if self.main.input.read(cx).value().trim().is_empty() {
            self.main.input.update(cx, |s, cx| s.set_value(text, window, cx));
        }
        self.main.input.read(cx).focus_handle(cx).focus(window, cx);
        cx.notify();
    }
}
