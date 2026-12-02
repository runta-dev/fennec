//! FEN-414: a project's channel with no messages yet. It used to be one grey
//! paragraph about the owner agent, threads and follow-ups (the user: "could
//! this empty state be any uglier?"). Now it is the project's own avatar as
//! the anchor and one short title, nothing else: a subtitle and suggestion
//! chips were tried and the user asked to remove them.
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

impl FennecWindow {
    /// The empty channel of `project` (by id), centred in the list.
    pub(super) fn main_empty(&self, project: Option<&str>) -> AnyElement {
        let project = project.and_then(|id| self.projects.iter().find(|p| p.id == id));
        let avatar = match project {
            Some(p) => ui::project_icon(p, AVATAR),
            None => img(ui::fennec_project_asset()).size(px(AVATAR)).rounded_full().into_any_element(),
        };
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
            );
        let key = project.map(|p| p.id.as_str()).unwrap_or_default();
        motion::enter(SharedString::from(format!("main-empty-{key}")), ENTER, body, |el, dy| el.top(dy))
    }
}
