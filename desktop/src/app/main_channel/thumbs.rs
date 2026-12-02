//! FEN-376: a channel image grid's thumbnails, read apart from the messages.
//!
//! The channel's reads are bare (`board::main_read`): each image comes with
//! its ID and size only, so the grid keeps its place while its tiles show
//! the card color. When a grid without thumbnails comes within a view's
//! height of the view, its message is queued; the next turn reads the
//! queued messages' thumbnails, newest first, `board::MAIN_THUMBNAILS` per
//! call and the calls side by side, without holding up the text.
//!
//! Thumbnails are kept by attachment ID, which is the image's content hash,
//! so one never changes: in memory for the app session and on disk in
//! `~/Library/Caches/Fennec/thumbnails` across launches. An inline
//! thumbnail (an older cloud board, or a message on its way) is kept too, so
//! the saved, bare copy of a message just sent shows the same tiles.
use super::*;
use base64::Engine as _;
use std::cell::RefCell;
use std::collections::HashSet;
use std::path::PathBuf;

const PREFIX: &str = "data:image/jpeg;base64,";

/// How long a failed read waits before the message may be asked for again.
const RETRY: Duration = Duration::from_secs(5);

#[derive(Default)]
pub(crate) struct Thumbs {
    /// Decoded thumbnails by attachment ID. Behind a cell because render
    /// (`&self`) fills it from inline thumbnails and the disk.
    images: RefCell<HashMap<String, Arc<Image>>>,
    /// Attachment IDs the disk doesn't have, so render looks only once.
    not_on_disk: RefCell<HashSet<String>>,
    /// Messages (project, id) whose thumbnails were read or are being read:
    /// asked for once a session, again only after a failure.
    asked: HashSet<(String, u64)>,
    /// Messages (project, id) a frame found near the view, for the next read.
    queued: Vec<(String, u64)>,
}

/// Where thumbnails are kept across launches.
fn disk_dir() -> Option<PathBuf> {
    let home = std::env::var_os("HOME")?;
    Some(PathBuf::from(home).join("Library/Caches/Fennec/thumbnails"))
}

/// An attachment ID is a SHA-256 in hex; anything else never names a file.
fn valid_id(id: &str) -> bool {
    id.len() == 64 && id.bytes().all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(&b))
}

fn jpeg(url: &str) -> Option<Vec<u8>> {
    base64::engine::general_purpose::STANDARD.decode(url.strip_prefix(PREFIX)?).ok()
}

impl Thumbs {
    /// `image`'s thumbnail: its own inline one, else the one kept in memory
    /// or on disk. None until it has been read.
    pub(super) fn get(&self, image: &board::Attachment) -> Option<Arc<Image>> {
        if let Some(found) = self.images.borrow().get(&image.id) {
            return Some(found.clone());
        }
        let bytes = match jpeg(&image.thumbnail) {
            Some(bytes) => bytes,
            None => {
                if !valid_id(&image.id) || self.not_on_disk.borrow().contains(&image.id) {
                    return None;
                }
                match disk_dir().and_then(|dir| std::fs::read(dir.join(format!("{}.jpg", image.id))).ok()) {
                    Some(bytes) => bytes,
                    None => {
                        self.not_on_disk.borrow_mut().insert(image.id.clone());
                        return None;
                    }
                }
            }
        };
        let decoded = Arc::new(Image::from_bytes(ImageFormat::Jpeg, bytes));
        self.images.borrow_mut().insert(image.id.clone(), decoded.clone());
        Some(decoded)
    }

    /// Whether message `id` of `project` still needs its thumbnails read.
    pub(super) fn wants(&self, project: &str, id: u64) -> bool {
        let key = (project.to_owned(), id);
        !self.asked.contains(&key) && !self.queued.contains(&key)
    }

    /// Keeps thumbnails read from the board, in memory now and on disk
    /// (from the background: `save`).
    fn put(&mut self, read: &HashMap<String, Vec<u8>>) {
        let mut images = self.images.borrow_mut();
        let mut not_on_disk = self.not_on_disk.borrow_mut();
        for (id, bytes) in read {
            images.insert(id.clone(), Arc::new(Image::from_bytes(ImageFormat::Jpeg, bytes.clone())));
            not_on_disk.remove(id);
        }
    }
}

/// Decodes a read's data URLs, dropping anything that isn't a JPEG
/// thumbnail of a well-formed ID, and writes them to the disk cache.
fn save(read: HashMap<String, String>) -> HashMap<String, Vec<u8>> {
    let kept: HashMap<String, Vec<u8>> = read
        .into_iter()
        .filter(|(id, _)| valid_id(id))
        .filter_map(|(id, url)| Some((id, jpeg(&url)?)))
        .collect();
    if let Some(dir) = disk_dir().filter(|_| !kept.is_empty()) {
        if std::fs::create_dir_all(&dir).is_ok() {
            for (id, bytes) in &kept {
                // Written whole, then renamed: a reader never sees half.
                let tmp = dir.join(format!(".{id}.{}.tmp", std::process::id()));
                if std::fs::write(&tmp, bytes).is_ok() {
                    let _ = std::fs::rename(&tmp, dir.join(format!("{id}.jpg")));
                }
            }
        }
    }
    kept
}

impl FennecWindow {
    /// An invisible layer over a grid without thumbnails: each frame that
    /// draws it within a view's height of the view queues message `id`.
    pub(super) fn thumbs_watch(&self, id: u64, cx: &mut Context<Self>) -> Option<AnyElement> {
        let project = self.main.project.as_deref()?;
        if crate::preview::active() || !self.request_images.thumbs.wants(project, id) {
            return None;
        }
        let this = cx.weak_entity();
        Some(
            canvas(
                move |bounds, window, cx| {
                    let view = window.content_mask().bounds;
                    let margin = view.size.height;
                    let near = bounds.bottom() > view.top() - margin && bounds.top() < view.bottom() + margin;
                    if near {
                        cx.defer(move |cx| {
                            let _ = this.update(cx, |this, cx| this.queue_thumbs(id, cx));
                        });
                    }
                },
                |_, _, _, _| {},
            )
            .absolute()
            .top_0()
            .left_0()
            .size_full()
            .into_any_element(),
        )
    }

    fn queue_thumbs(&mut self, id: u64, cx: &mut Context<Self>) {
        let Some(project) = self.main.project.clone() else { return };
        let thumbs = &mut self.request_images.thumbs;
        if !thumbs.wants(&project, id) {
            return;
        }
        // The first one queued this turn reads them all, after the others.
        if thumbs.queued.is_empty() {
            let this = cx.weak_entity();
            cx.defer(move |cx| {
                let _ = this.update(cx, |this, cx| this.read_thumbs(cx));
            });
        }
        thumbs.queued.push((project, id));
    }

    /// Reads the queued messages' thumbnails: newest first (the bottom of
    /// the list is what shows first), several calls at once.
    fn read_thumbs(&mut self, cx: &mut Context<Self>) {
        let queued = std::mem::take(&mut self.request_images.thumbs.queued);
        let (Some(project), Some(scope)) = (self.main.project.clone(), self.board_scope.clone()) else { return };
        // Another project's are left; a frame queues them again when shown.
        let mut ids: Vec<u64> = queued.into_iter().filter(|(p, _)| *p == project).map(|(_, id)| id).collect();
        ids.sort_unstable_by(|a, b| b.cmp(a));
        ids.dedup();
        for chunk in ids.chunks(board::MAIN_THUMBNAILS) {
            let chunk = chunk.to_vec();
            for &id in &chunk {
                self.request_images.thumbs.asked.insert((project.clone(), id));
            }
            let (project, scope) = (project.clone(), scope.clone());
            self._tasks.push(cx.spawn(async move |this, cx| {
                let (reading, asking) = (project.clone(), chunk.clone());
                let started = std::time::Instant::now();
                let read = cx
                    .background_spawn(async move { scope.run(|| board::main_thumbnails(&reading, &asking)).map(save) })
                    .await;
                match &read {
                    Ok(found) => tracing::info!(
                        "main channel thumbnails: {} for {} messages in {} ms",
                        found.len(),
                        chunk.len(),
                        started.elapsed().as_millis()
                    ),
                    Err(e) => {
                        tracing::warn!("main channel thumbnails: {e:#}");
                        cx.background_executor().timer(RETRY).await;
                    }
                }
                let _ = this.update(cx, |this, cx| {
                    let thumbs = &mut this.request_images.thumbs;
                    match read {
                        Ok(found) => thumbs.put(&found),
                        // Asked again when a frame next finds it near the view.
                        Err(_) => {
                            for id in chunk {
                                thumbs.asked.remove(&(project.clone(), id));
                            }
                        }
                    }
                    // FEN-606: tiles keep their size with or without a
                    // thumbnail, so no message changes shape (cull.rs).
                    this.notify_channel_pane(cx);
                });
            }));
        }
    }
}

#[cfg(test)]
mod tests {
    // Not `super::*`: gpui's `test` attribute would shadow `#[test]` (FEN-304).
    use super::{valid_id, Thumbs, PREFIX};
    use crate::board;
    use base64::Engine as _;

    fn attachment(id: &str, thumbnail: &str) -> board::Attachment {
        board::Attachment { id: id.to_owned(), thumbnail: thumbnail.to_owned(), width: 10, height: 10, ..Default::default() }
    }

    #[test]
    fn an_inline_thumbnail_is_kept_for_the_bare_copy() {
        let id = "a".repeat(64);
        let thumbs = Thumbs::default();
        let inline = format!("{PREFIX}{}", base64::engine::general_purpose::STANDARD.encode(b"jpeg bytes"));
        assert!(thumbs.get(&attachment(&id, &inline)).is_some());
        // The saved message comes bare: same ID, no thumbnail.
        assert!(thumbs.get(&attachment(&id, "")).is_some());
    }

    #[test]
    fn only_attachment_ids_name_files() {
        assert!(valid_id(&"0123456789abcdef".repeat(4)));
        assert!(!valid_id("../../etc/passwd"));
        assert!(!valid_id(&"A".repeat(64)));
        assert!(!valid_id(&"a".repeat(63)));
        let thumbs = Thumbs::default();
        assert!(thumbs.get(&attachment("../x", "")).is_none());
    }

    #[test]
    fn a_message_is_asked_for_once() {
        let mut thumbs = Thumbs::default();
        assert!(thumbs.wants("p", 7));
        thumbs.queued.push(("p".to_owned(), 7));
        assert!(!thumbs.wants("p", 7));
        thumbs.queued.clear();
        thumbs.asked.insert(("p".to_owned(), 7));
        assert!(!thumbs.wants("p", 7));
        assert!(thumbs.wants("q", 7));
    }
}
