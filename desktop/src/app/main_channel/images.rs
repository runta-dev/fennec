//! FEN-348: a channel message's images, drawn like Grok bot's: on their own
//! above the text bubble (not inside it), with large rounded corners and no
//! frame. A lone image keeps its aspect ratio inside a box and is drawn from
//! its file; several make a grid of square tiles drawn from the board's
//! square thumbnails. Sizes come from the attachment's recorded pixel size,
//! so nothing moves when a file loads, nor when a message on its way becomes
//! the saved one (same attachments, same size).
//!
//! gpui's `ObjectFit::Cover` paints past the element's bounds (it isn't
//! clipped, and `overflow_hidden` would square the rounded corners), so every
//! image here is drawn with `Fill` into a box of its own shape.
//!
//! FEN-408: like Grok Bot (`border-radius: 12px` and a `0 0 0 .5px`
//! `--sand-border-tertiary-translucent` ring, `#1c1c1c14`), every image gets
//! a hairline ring on its own rounded rect. Without it a dark screenshot on
//! the dark channel has no visible edge: the eye takes the shapes inside the
//! picture (a grey panel with square corners) for its outline, and the
//! radius seems to cut at random places.
use super::super::request_attachments::{
    attachment_display_name, file_format_kind, file_format_thumb, file_url_path,
    image_name_max_units, truncate_middle_filename,
};
use super::*;

/// The largest box a lone image is fitted into, in points.
const LONE_MAX: (f32, f32) = (280.0, 360.0);
/// A lone image's box when the attachment has no recorded size.
const LONE_UNKNOWN: f32 = 180.0;
const LONE_MIN: f32 = 48.0;
/// Corner radius of a lone image and of the tiles (Grok Bot: 12 px).
const RADIUS: f32 = 12.0;
const TILE_RADIUS: f32 = 12.0;
/// The ring's width (one device pixel on Retina) and strength: Grok Bot's
/// `#1c1c1c14`, the text color at 8%, so it follows the theme.
const RING: f32 = 0.5;
const RING_ALPHA: f32 = 0.08;
const GAP: f32 = 4.0;

/// How long a failed file lookup waits before the next render may try again
/// (the image may still be syncing to this computer).
const RETRY: Duration = Duration::from_secs(5);

/// A lone image's size in points: its aspect ratio inside `LONE_MAX`,
/// never larger than its own pixels at 2× (no upscaling), and no side under
/// `LONE_MIN`.
pub(super) fn lone_size(width: u32, height: u32) -> (f32, f32) {
    if width == 0 || height == 0 {
        return (LONE_UNKNOWN, LONE_UNKNOWN);
    }
    let (w, h) = (width as f32 / 2.0, height as f32 / 2.0);
    let scale = (LONE_MAX.0 / w).min(LONE_MAX.1 / h).min(1.0);
    ((w * scale).round().max(LONE_MIN), (h * scale).round().max(LONE_MIN))
}

/// The grid for `count` (≥ 2) images: columns and the tile side in points.
/// Two or four make 2 wide; three or more otherwise make rows of 3.
pub(super) fn grid(count: usize) -> (usize, f32) {
    // The board's thumbnails are 192 px, sharp up to about 2× these.
    match count {
        0..=2 | 4 => (2, 120.0),
        _ => (3, 92.0),
    }
}

impl FennecWindow {
    /// The attachments (images and files) of a channel message (`key` keeps
    /// element IDs apart), lined up on the sender's side.
    pub(in crate::app) fn chat_images(
        &self,
        attachments: &[board::Attachment],
        key: u64,
        agent: bool,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let images: Vec<board::Attachment> =
            attachments.iter().filter(|a| a.is_image()).cloned().collect();
        let files: Vec<board::Attachment> =
            attachments.iter().filter(|a| !a.is_image()).cloned().collect();
        let images_el = (!images.is_empty())
            .then(|| self.chat_image_tiles(&images, key, agent, window, cx));
        let files_el = (!files.is_empty())
            .then(|| self.chat_file_cards(&files, key, agent, cx));
        match (images_el, files_el) {
            (Some(imgs), Some(fls)) => v_flex()
                .gap(px(6.0))
                .when(!agent, |d| d.items_end())
                .when(agent, |d| d.items_start())
                .child(imgs)
                .child(fls)
                .into_any_element(),
            (Some(imgs), None) => imgs,
            (None, Some(fls)) => fls,
            (None, None) => div().into_any_element(),
        }
    }

    fn chat_file_cards(
        &self,
        files: &[board::Attachment],
        key: u64,
        agent: bool,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let missing_previews: Vec<(String, String)> = files
            .iter()
            .filter_map(|file| file.preview.as_ref().map(|p| (file.size, p)))
            .filter(|(size, p)| *size == 0 && p.size == 0)
            .map(|(_, p)| (p.session.clone(), p.r#ref.clone()))
            .filter(|pair| {
                !self.preview_metadata.contains_key(pair)
                    && !self.preview_metadata_loading.contains(pair)
            })
            .collect();
        if !missing_previews.is_empty() {
            let this = cx.weak_entity();
            cx.defer(move |cx| {
                let _ = this.update(cx, |this, cx| this.fetch_preview_metadata(missing_previews, cx));
            });
        }
        v_flex()
            .gap(px(6.0))
            .when(!agent, |d| d.items_end())
            .when(agent, |d| d.items_start())
            .children(files.iter().enumerate().map(|(index, file)| {
                let id = file.id.clone();
                let preview = file.preview.clone();
                let meta = preview
                    .as_ref()
                    .and_then(|p| self.preview_metadata.get(&(p.session.clone(), p.r#ref.clone())));
                let selector = format!("chat-file-{}", file.id);
                let thumb_selector = format!("chat-file-thumb-{}", file.id);
                let name_selector = format!("chat-file-name-{}", file.id);
                let size_selector = format!("chat-file-size-{}", file.id);
                let effective_media = if !file.media_type.is_empty() && file.media_type != "application/octet-stream" {
                    file.media_type.as_str()
                } else if let Some(p) = preview.as_ref().filter(|p| !p.mime.is_empty()) {
                    p.mime.as_str()
                } else if let Some(m) = meta.filter(|m| !m.mime.is_empty()) {
                    m.mime.as_str()
                } else {
                    file.media_type.as_str()
                };
                let effective_ext_name = if let Some(m) = meta.filter(|m| !m.name.is_empty()) {
                    m.name.as_str()
                } else if let Some(p) = preview.as_ref().filter(|p| !p.name.is_empty()) {
                    p.name.as_str()
                } else {
                    file.name.as_str()
                };
                let kind = file_format_kind(effective_media, effective_ext_name);
                let audio = kind == request_attachments::FileFormatKind::Audio;
                let playback = attachment_audio::status(&id);
                let display_name = truncate_middle_filename(&file.name, 28);
                let resolved_size = if file.size > 0 {
                    Some(file.size)
                } else if let Some(p) = preview.as_ref().filter(|p| p.size > 0) {
                    Some(p.size)
                } else if let Some(m) = meta {
                    Some(m.size)
                } else if preview.is_none() {
                    Some(file.size)
                } else {
                    None
                };
                let size_label = resolved_size.map(board::format_bytes).unwrap_or_default();
                h_flex()
                    .id(SharedString::from(format!("chat-file-{key}-{index}")))
                    .debug_selector(move || selector.clone())
                    .h(px(56.0))
                    .min_w(px(190.0))
                    .max_w(px(280.0))
                    .items_center()
                    .gap(px(10.0))
                    .px(px(10.0))
                    .rounded(px(RADIUS))
                    .bg(c("f_card"))
                    .border_1()
                    .border_color(c("f_line"))
                    .cursor_pointer()
                    .hover(|s| s.bg(c("f_expanded")))
                    .active(|s| s.opacity(ui::PRESS_OPACITY))
                    .on_click(cx.listener(move |this, _, window, cx| {
                        if audio {
                            this.toggle_attachment_audio(id.clone(), preview.clone(), cx);
                        } else if let Some(preview) = &preview {
                            this.open_cached_preview(preview.session.clone(), preview.r#ref.clone(), window, cx);
                        } else {
                            this.open_attachment_file(id.clone(), window, cx);
                        }
                    }))
                    .child(file_format_thumb(kind, Some(thumb_selector)))
                    .child(
                        v_flex()
                            .flex_1()
                            .min_w_0()
                            .gap(px(2.0))
                            .child(
                                div()
                                    .debug_selector(move || name_selector.clone())
                                    .text_size(px(13.0))
                                    .font_weight(FontWeight::MEDIUM)
                                    .text_color(c("f_text"))
                                    .truncate()
                                    .child(display_name),
                            )
                            .child(
                                div()
                                    .debug_selector(move || size_selector.clone())
                                    .text_size(px(11.5))
                                    .text_color(c("f_muted"))
                                    .truncate()
                                    .child(if audio && playback.duration > 0.0 {
                                        if playback.duration < 10.0 { format!("{:.1} / {:.1} s", playback.elapsed, playback.duration) }
                                        else { format!("{}:{:02} / {}:{:02}", playback.elapsed as u64 / 60, playback.elapsed as u64 % 60, playback.duration as u64 / 60, playback.duration as u64 % 60) }
                                    } else { size_label }),
                            ),
                    )
                    .when(audio, |card| card.child(div().w(px(30.0)).text_size(px(17.0)).text_color(c("f_text"))
                        .child(if playback.loading { div().child("…").into_any_element() }
                            else { ui::icon(if playback.playing { "media-pause" } else { "media-play" }, 18.0, c("f_text")).into_any_element() })))
            }))
            .into_any_element()
    }

    fn chat_image_tiles(
        &self,
        images: &[board::Attachment],
        key: u64,
        agent: bool,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        // Only a lone image is drawn from its file.
        let missing: Vec<String> = images
            .iter()
            .filter(|_| images.len() == 1)
            .filter(|a| {
                !self.request_images.files.contains_key(&a.id)
                    && !self.request_images.resolving.contains(&a.id)
            })
            .map(|a| a.id.clone())
            .collect();
        if !missing.is_empty() {
            let this = cx.weak_entity();
            cx.defer(move |cx| {
                let _ = this.update(cx, |this, cx| this.resolve_chat_images(missing, cx));
            });
        }
        let viewer: Vec<(String, (u32, u32))> =
            images.iter().map(|a| (a.id.clone(), (a.width, a.height))).collect();
        let tile = |index: usize,
                    image: &board::Attachment,
                    (w, h): (f32, f32),
                    radius: f32,
                    body: AnyElement,
                    cx: &mut Context<Self>| {
            let viewer = viewer.clone();
            let display_name = truncate_middle_filename(
                attachment_display_name(image),
                image_name_max_units(w),
            );
            let name_selector = format!("chat-image-name-{}", image.id);
            v_flex()
                .w(px(w))
                .flex_none()
                .gap(px(4.0))
                .child(
                    div()
                        .id(SharedString::from(format!("chat-image-{key}-{index}")))
                        .debug_selector({
                            let id = image.id.clone();
                            move || format!("chat-image-{id}")
                        })
                        .relative()
                        .w(px(w))
                        .h(px(h))
                        .flex_none()
                        .rounded(px(radius))
                        .bg(c("f_card"))
                        .cursor_pointer()
                        .hover(|s| s.opacity(0.92))
                        .active(|s| s.opacity(ui::PRESS_OPACITY))
                        .child(body)
                        // Drawn over the image, on exactly its rect and radius, so
                        // the edge and the corners show on any picture and theme.
                        .child(
                            div()
                                .absolute()
                                .inset_0()
                                .rounded(px(radius))
                                .border(px(RING))
                                .border_color(c("f_text").opacity(RING_ALPHA)),
                        )
                        .on_click(cx.listener(move |this, _, window, cx| {
                            this.open_request_image(viewer.clone(), index, window, cx)
                        })),
                )
                .child(
                    div()
                        .debug_selector(move || name_selector.clone())
                        .w(px(w))
                        .px(px(2.0))
                        .text_size(px(11.5))
                        .line_height(px(15.0))
                        .text_color(c("f_muted"))
                        .whitespace_nowrap()
                        .truncate()
                        .child(display_name),
                )
                .into_any_element()
        };
        // FEN-372: each image fades in (180 ms) when it finishes loading.
        let fill = |name: String,
                    source: ImageSource,
                    (w, h): (f32, f32),
                    radius: f32,
                    window: &mut Window,
                    cx: &mut Context<Self>| {
            crate::app::motion::image(&name, &source, img(source.clone()), window, cx)
                .w(px(w))
                .h(px(h))
                .object_fit(ObjectFit::Fill)
                .rounded(px(radius))
        };
        if let [image] = images {
            let size = lone_size(image.width, image.height);
            // Until the file is known (or if it can't be read) the tile's own
            // card color shows; a square thumbnail would be stretched.
            let body = match self.request_images.files.get(&image.id) {
                Some(path) => fill(format!("chat-file:{}", image.id), path.clone().into(), size, RADIUS, window, cx)
                    .with_fallback(|| div().into_any_element())
                    .into_any_element(),
                None => div().into_any_element(),
            };
            return tile(0, image, size, RADIUS, body, cx);
        }
        let (columns, side) = grid(images.len());
        let width = columns as f32 * side + (columns - 1) as f32 * GAP;
        // FEN-376: thumbnails come apart from the messages; a tile shows
        // its card color until its thumbnail is here.
        let thumbs: Vec<Option<Arc<Image>>> = images.iter().map(|a| self.request_images.thumbs.get(a)).collect();
        // Rows on their way have keys counting down from u64::MAX, and
        // their images carry thumbnails.
        let watch = (key < u64::MAX / 2 && thumbs.iter().any(Option::is_none))
            .then(|| self.thumbs_watch(key, cx))
            .flatten();
        h_flex()
            .relative()
            .w(px(width))
            .flex_wrap()
            .when(!agent, |d| d.justify_end())
            .gap(px(GAP))
            .children(images.iter().zip(thumbs).enumerate().map(|(i, (image, thumb))| {
                let body = match thumb {
                    Some(thumb) => {
                        fill(format!("chat-thumb:{}", image.id), thumb.into(), (side, side), TILE_RADIUS, window, cx)
                            .into_any_element()
                    }
                    None => div().into_any_element(),
                };
                tile(i, image, (side, side), TILE_RADIUS, body, cx)
            }))
            .children(watch)
            .into_any_element()
    }

    /// Asks the daemon where each lone image's file is; the channel redraws
    /// with it. A failed lookup is retried by a later render after `RETRY`.
    fn resolve_chat_images(&mut self, ids: Vec<String>, cx: &mut Context<Self>) {
        if crate::preview::active() {
            for id in ids {
                // One without a fixture file stays a blank card.
                if let Some(path) = crate::preview::attachment_file(&id) {
                    self.request_images.files.insert(id, path);
                } else {
                    self.request_images.resolving.insert(id);
                }
            }
            self.notify_channel_pane(cx);
            return;
        }
        let Some(scope) = self.board_scope.clone() else { return };
        for id in ids {
            if self.request_images.files.contains_key(&id) || !self.request_images.resolving.insert(id.clone()) {
                continue;
            }
            let (scope, worker_scope) = (scope.clone(), scope.clone());
            self._tasks.push(cx.spawn(async move |this, cx| {
                let request = id.clone();
                let result = cx
                    .background_spawn(async move {
                        worker_scope.run(|| board::control_call("board.attachment.url", serde_json::json!({"id": request})))
                    })
                    .await;
                let path = result.ok().and_then(|value| value["url"].as_str().and_then(file_url_path));
                if path.is_none() {
                    cx.background_executor().timer(RETRY).await;
                }
                let _ = this.update(cx, |this, cx| {
                    if this.board_scope.as_ref() != Some(&scope) {
                        return;
                    }
                    this.request_images.resolving.remove(&id);
                    if let Some(path) = path {
                        this.request_images.files.insert(id, path);
                        // FEN-606: the tile already has the image's size,
                        // so no message changes shape (cull.rs).
                        this.notify_channel_pane(cx);
                    }
                });
            }));
        }
    }
}

#[cfg(test)]
mod tests {
    use super::{grid, lone_size};

    #[test]
    fn a_lone_image_keeps_its_shape_inside_the_box() {
        // A portrait iPhone screenshot: as tall as the box allows.
        assert_eq!(lone_size(1179, 2556), (166.0, 360.0));
        // A Retina Mac screenshot: as wide as the box allows.
        assert_eq!(lone_size(3024, 1964), (280.0, 182.0));
        // Small images aren't blown up past their pixels at 2×.
        assert_eq!(lone_size(200, 100), (100.0, 50.0));
        // A very thin one still has a side you can click.
        assert_eq!(lone_size(4000, 40), (280.0, 48.0));
        // No recorded size: a square.
        assert_eq!(lone_size(0, 0), (180.0, 180.0));
    }

    #[test]
    fn several_images_make_a_grid() {
        assert_eq!(grid(2).0, 2);
        assert_eq!(grid(3).0, 3);
        assert_eq!(grid(4).0, 2);
        assert_eq!(grid(5).0, 3);
    }
}
