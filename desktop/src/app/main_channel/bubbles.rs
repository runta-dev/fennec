//! FEN-300: the channel's messages as chat bubbles, like a messenger. The
//! person's sit on the right in a brighter bubble, the owner agent's on the
//! left; a time shows centred between messages that are far apart
//! (`local_time::chat_gap`), not on every one. Both colors are the text
//! color laid thinly over the page, so they follow the theme: in dark mode
//! the person's bubble is the lighter one, in light mode the deeper gray.
use super::*;

/// One message of the list, sent or on its way.
pub(super) struct Row {
    pub key: String,
    pub agent: bool,
    /// When it was sent (RFC 3339); now for a message on its way.
    pub at: String,
    pub body: String,
    pub images: Option<AnyElement>,
    pub pending: bool,
    /// FEN-312: a thread event, drawn centred as it is instead of a bubble.
    pub note: Option<AnyElement>,
}

/// The rows as bubbles, with the times between them.
pub(super) fn bubbles(rows: Vec<Row>) -> Vec<AnyElement> {
    let mut items = Vec::with_capacity(rows.len());
    // The side of the last bubble (None after an event line) and its time.
    let mut last: Option<(Option<bool>, String)> = None;
    for row in rows {
        let divider = match &last {
            None => !row.at.is_empty(),
            Some((_, prev)) => crate::local_time::chat_gap(prev, &row.at),
        };
        if divider {
            items.push(time_divider(&row.at));
        }
        // A message right after another from the same side sits closer to it.
        let follows = !divider && last.as_ref().is_some_and(|(agent, _)| *agent == Some(row.agent));
        let side = row.note.is_none().then_some(row.agent);
        if !row.at.is_empty() {
            last = Some((side, row.at.clone()));
        }
        match row.note {
            Some(note) => items.push(
                h_flex().w_full().justify_center().pt(px(10.0)).child(note).into_any_element(),
            ),
            None => items.push(bubble(row, follows)),
        }
    }
    items
}

fn time_divider(at: &str) -> AnyElement {
    h_flex()
        .w_full()
        .justify_center()
        .pt(px(16.0))
        .pb(px(6.0))
        .child(div().text_size(px(11.5)).text_color(c("f_muted")).child(crate::local_time::chat_divider(at)))
        .into_any_element()
}

fn bubble(row: Row, follows: bool) -> AnyElement {
    let dark = crate::settings::get().dark;
    let fill = match (row.agent, dark) {
        (true, true) => 0.065,
        (true, false) => 0.045,
        (false, true) => 0.15,
        (false, false) => 0.085,
    };
    let has_body = !row.body.trim().is_empty();
    let only_images = !has_body && row.images.is_some();
    h_flex()
        .w_full()
        .when(!row.agent, |d| d.justify_end())
        .pt(px(if follows { 4.0 } else { 10.0 }))
        .when(row.pending, |d| d.opacity(0.55))
        .child(
            v_flex()
                .flex_initial()
                .min_w_0()
                // The person's are narrower, like the reference; the agent's
                // carry lists and code, so they get more room.
                .max_w(relative(if row.agent { 0.8 } else { 0.68 }))
                .px(px(14.0))
                .py(px(9.0))
                // `stored_images` brings its own 6 px top margin.
                .when(only_images, |d| d.pt(px(3.0)))
                .rounded(px(16.0))
                .bg(c("f_text").opacity(fill))
                .when(has_body, |d| {
                    d.child(
                        gpui_base::text::TextView::markdown(SharedString::from(format!("main:{}", row.key)), row.body)
                            .style(ui::markdown_style())
                            .text_size(px(13.5))
                            .text_color(c("f_text")),
                    )
                })
                .children(row.images),
        )
        .into_any_element()
}
