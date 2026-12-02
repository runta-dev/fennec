//! Request composer clipboard UI. Persistence and validation live in the Go daemon.
use super::*;
use base64::Engine as _;
use std::collections::HashSet;
use std::io::{Cursor, Write};
use std::path::PathBuf;
use std::rc::Rc;

#[derive(Default)]
pub(super) struct Drafts {
    pub by_queue: HashMap<String, Vec<board::Attachment>>,
    /// Pasted images the daemon is still importing. They show as tiles at
    /// once, with a local preview, instead of a wait on "Adding image…"
    /// (FEN-191).
    pub pending: HashMap<String, Vec<PendingImage>>,
    /// Drafts whose Post/Send was pressed while images were still pending:
    /// they go out as soon as the last one is imported.
    pub send_when_ready: HashSet<String>,
    pub errors: HashMap<String, &'static str>,
    /// The local preview of an imported image, by attachment ID: the tile
    /// keeps showing it instead of swapping to the board's thumbnail.
    previews: HashMap<String, Arc<Image>>,
    /// FEN-348: each channel image's file on disk, by attachment ID, once
    /// the daemon has resolved it; the channel draws the image whole from it.
    pub files: HashMap<String, PathBuf>,
    /// Attachment IDs whose file is being resolved (or waits to retry).
    pub resolving: HashSet<String>,
    /// FEN-376: channel grids' thumbnails, read apart from the messages.
    pub thumbs: super::main_channel::thumbs::Thumbs,
    next_token: u64,
}

pub(super) struct PendingImage {
    token: u64,
    /// A small square preview made here from the clipboard bytes, when the
    /// image crate can read them (PNG, TIFF, BMP).
    preview: Option<Arc<Image>>,
    /// Non-image file metadata shown immediately while importing.
    file_name: Option<String>,
    file_size: u64,
}

impl Drafts {
    pub(super) fn is_pending(&self, key: &str) -> bool {
        self.pending.get(key).is_some_and(|p| !p.is_empty())
    }

    /// Whether the draft under `key` has any image, imported or not.
    pub(super) fn has_images(&self, key: &str) -> bool {
        self.is_pending(key) || self.by_queue.get(key).is_some_and(|i| !i.is_empty())
    }

    /// Removes the pending image `token`; None when it was already gone
    /// (removed by hand, or the board scope changed).
    fn take_pending(&mut self, key: &str, token: u64) -> Option<PendingImage> {
        let list = self.pending.get_mut(key)?;
        let i = list.iter().position(|p| p.token == token)?;
        let taken = list.remove(i);
        if list.is_empty() {
            self.pending.remove(key);
        }
        Some(taken)
    }
}

/// The window's own full-size view of a request's images.
pub(super) struct Viewer {
    ids: Vec<String>,
    /// Pixel size of each image (0×0 when the attachment didn't record one).
    sizes: Vec<(u32, u32)>,
    index: usize,
    /// The shown image on disk, once the daemon has resolved it.
    path: Option<PathBuf>,
    failed: bool,
    /// Where the image stage was last laid out, to tell a click on the image
    /// from a click on the backdrop around it.
    stage: Rc<std::cell::Cell<Bounds<Pixels>>>,
}

/// Whether `click` lands on the picture itself, as `ObjectFit::Contain` draws an
/// image of `size` pixels inside `stage`. Clicks on the letterbox around it are
/// backdrop clicks and close the viewer. Without a recorded size the whole stage
/// counts as the picture.
fn hits_image(stage: Bounds<Pixels>, size: (u32, u32), click: Point<Pixels>) -> bool {
    if size.0 == 0 || size.1 == 0 {
        return stage.contains(&click);
    }
    let fitted = ObjectFit::Contain.get_bounds(
        stage,
        gpui::size(
            DevicePixels::from(size.0 as i32),
            DevicePixels::from(size.1 as i32),
        ),
    );
    fitted.contains(&click)
}

/// Maximum size of one non-image file attachment (matches board.MaxFileBytes
/// and herdr-core terminal.put).
pub(super) const MAX_FILE_BYTES: u64 = 8 << 20;

enum PasteSource {
    Image(Vec<u8>),
    ImageFile(PathBuf),
    File {
        path: PathBuf,
        name: String,
        size: u64,
    },
}

impl PasteSource {
    fn image_bytes(self) -> anyhow::Result<Vec<u8>> {
        match self {
            PasteSource::Image(bytes) => Ok(bytes),
            PasteSource::ImageFile(path) => {
                use std::io::Read as _;
                let mut bytes = Vec::new();
                std::fs::File::open(path)?
                    .take((64 << 20) + 1)
                    .read_to_end(&mut bytes)?;
                Ok(bytes)
            }
            PasteSource::File { .. } => anyhow::bail!("not an image"),
        }
    }
}

fn paste_source_from_path(path: PathBuf) -> Result<PasteSource, &'static str> {
    let meta = std::fs::metadata(&path).map_err(|e| {
        tracing::warn!("attach file metadata failed ({}): {e}", path.display());
        match e.kind() {
            std::io::ErrorKind::PermissionDenied => "attachment_permission",
            std::io::ErrorKind::NotFound => "attachment_not_found",
            _ => "attachment_error",
        }
    })?;
    if meta.is_dir() {
        return Err("attachment_folder");
    }
    if !meta.is_file() {
        return Err("attachment_error");
    }
    if is_image_path(&path) {
        return Ok(PasteSource::ImageFile(path));
    }
    if meta.len() == 0 {
        return Err("attachment_empty");
    }
    if meta.len() > MAX_FILE_BYTES {
        return Err("attachment_too_large");
    }
    let name = path
        .file_name()
        .and_then(|s| s.to_str())
        .filter(|s| !s.is_empty())
        .unwrap_or("file")
        .to_owned();
    Ok(PasteSource::File {
        path,
        name,
        size: meta.len(),
    })
}

fn classify_import_error(msg: &str) -> &'static str {
    let lower = msg.to_ascii_lowercase();
    if lower.contains("too_large") || lower.contains("8 mb") || lower.contains("too large") {
        "attachment_too_large"
    } else if lower.contains("empty_file") || lower.contains("empty files") {
        "attachment_empty"
    } else if lower.contains("permission_denied") || lower.contains("permission") {
        "attachment_permission"
    } else if lower.contains("not_found") || lower.contains("not found") {
        "attachment_not_found"
    } else if lower.contains("isn't running")
        || lower.contains("scope not loaded")
        || lower.contains("connection refused")
        || lower.contains("broken pipe")
        || lower.contains("timed out")
    {
        "attachment_disconnected"
    } else {
        "attachment_error"
    }
}

fn collect_paste_paths(paths: impl IntoIterator<Item = PathBuf>) -> (Vec<PasteSource>, Option<&'static str>) {
    let mut sources = Vec::new();
    let mut first_error = None;
    for path in paths {
        match paste_source_from_path(path) {
            Ok(source) => sources.push(source),
            Err(err) => {
                if first_error.is_none() {
                    first_error = Some(err);
                }
            }
        }
    }
    (sources, first_error)
}

pub(super) fn file_icon_name(media_type: &str, name: &str) -> &'static str {
    if media_type.starts_with("text/")
        || matches!(
            media_type,
            "application/pdf"
                | "application/json"
                | "application/x-ndjson"
                | "application/yaml"
                | "application/toml"
                | "application/xml"
                | "application/sql"
                | "application/javascript"
                | "application/typescript"
                | "application/x-sh"
                | "application/x-shellscript"
        )
    {
        return "file-text";
    }
    let ext = std::path::Path::new(name)
        .extension()
        .and_then(|s| s.to_str())
        .map(|s| s.to_ascii_lowercase());
    if matches!(
        ext.as_deref(),
        Some(
            "pdf"
                | "txt"
                | "log"
                | "md"
                | "markdown"
                | "json"
                | "jsonl"
                | "yaml"
                | "yml"
                | "toml"
                | "xml"
                | "csv"
                | "tsv"
                | "go"
                | "rs"
                | "py"
                | "js"
                | "ts"
                | "tsx"
                | "jsx"
                | "swift"
                | "sh"
                | "sql"
                | "html"
                | "css"
        )
    ) {
        "file-text"
    } else {
        "file"
    }
}

fn import_file(path: PathBuf, name: String) -> Result<board::Attachment, &'static str> {
    use std::io::Read as _;
    let mut file = std::fs::File::open(&path).map_err(|e| {
        tracing::warn!("attach file open failed ({}): {e}", path.display());
        match e.kind() {
            std::io::ErrorKind::PermissionDenied => "attachment_permission",
            std::io::ErrorKind::NotFound => "attachment_not_found",
            _ => "attachment_error",
        }
    })?;
    let mut bytes = Vec::new();
    file.take(MAX_FILE_BYTES + 1)
        .read_to_end(&mut bytes)
        .map_err(|e| {
            tracing::warn!("attach file read failed ({}): {e}", path.display());
            match e.kind() {
                std::io::ErrorKind::PermissionDenied => "attachment_permission",
                _ => "attachment_error",
            }
        })?;
    if bytes.is_empty() {
        return Err("attachment_empty");
    }
    if bytes.len() as u64 > MAX_FILE_BYTES {
        return Err("attachment_too_large");
    }
    // Stage into a private temporary file (like import_image) so the daemon
    // can always read it even when macOS TCC restricts the daemon from reading
    // the original folder directly.
    let stamp = std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map(|d| d.as_nanos())
        .unwrap_or(0);
    let staged = std::env::temp_dir().join(format!(
        "fennec-file-{}-{stamp}.bin",
        std::process::id()
    ));
    let mut options = std::fs::OpenOptions::new();
    options.write(true).create_new(true);
    #[cfg(unix)]
    {
        use std::os::unix::fs::OpenOptionsExt as _;
        options.mode(0o600);
    }
    let result = (|| {
        let mut out = options.open(&staged).map_err(|e| {
            tracing::warn!("attach file stage open failed ({}): {e}", staged.display());
            "attachment_error"
        })?;
        out.write_all(&bytes).map_err(|e| {
            tracing::warn!("attach file stage write failed ({}): {e}", staged.display());
            "attachment_error"
        })?;
        drop(out);
        let value = board::control_call(
            "board.attachment.import",
            serde_json::json!({"path": staged, "kind": "file", "name": name}),
        )
        .map_err(|e| {
            let msg = format!("{e:#}");
            tracing::warn!("board.attachment.import failed ({name}): {msg}");
            classify_import_error(&msg)
        })?;
        serde_json::from_value(value).map_err(|e| {
            tracing::warn!("board.attachment.import decode failed ({name}): {e}");
            "attachment_error"
        })
    })();
    let _ = std::fs::remove_file(&staged);
    result
}

fn open_path_with_system(path: &std::path::Path) -> bool {
    #[cfg(target_os = "macos")]
    let mut cmd = std::process::Command::new("open");
    #[cfg(not(target_os = "macos"))]
    let mut cmd = std::process::Command::new("xdg-open");
    cmd.arg(path).spawn().is_ok()
}

/// The draft key of a project's channel box (FEN-294, `MainState::key`; one
/// per project since FEN-298). Project drafts are keyed by project ID and
/// replies by `reply:<project>:<n>`; project IDs never hold a colon, so the
/// keys can't clash.
pub(super) fn main_draft(project: &str) -> String {
    format!("main:{project}")
}

/// The board-wide channel's draft key of before FEN-298; a saved draft under
/// it moves to the first project shown.
pub(super) const MAIN_DRAFT: &str = "main:";

fn is_image_path(path: &std::path::Path) -> bool {
    path.extension().and_then(|s| s.to_str()).is_some_and(|s| {
        matches!(
            s.to_ascii_lowercase().as_str(),
            "png" | "jpg" | "jpeg" | "webp" | "tif" | "tiff" | "bmp"
        )
    })
}

/// The side of the local preview: draft tiles are 80 pt squares on 2x displays.
const PREVIEW_SIDE: u32 = 160;

/// A center-cropped square PNG of `bytes`, for the draft tile while the
/// daemon imports the image. None when the image crate can't read it; the
/// tile then stays blank until the import brings the board's thumbnail.
fn preview(bytes: &[u8]) -> Option<Arc<Image>> {
    let format = image::guess_format(bytes).ok()?;
    let (w, h) = image::ImageReader::with_format(Cursor::new(bytes), format)
        .into_dimensions()
        .ok()?;
    if w == 0 || h == 0 || u64::from(w) * u64::from(h) > 32_000_000 {
        return None;
    }
    let decoded = image::load_from_memory_with_format(bytes, format).ok()?;
    let side = w.min(h);
    let square = decoded
        .crop_imm((w - side) / 2, (h - side) / 2, side, side)
        .thumbnail(PREVIEW_SIDE, PREVIEW_SIDE);
    let mut png = Cursor::new(Vec::new());
    square.write_to(&mut png, image::ImageFormat::Png).ok()?;
    Some(Arc::new(Image::from_bytes(
        ImageFormat::Png,
        png.into_inner(),
    )))
}

fn import_image(mut bytes: Vec<u8>) -> anyhow::Result<board::Attachment> {
    if bytes.len() > 64 << 20 {
        anyhow::bail!("clipboard image is too large");
    }
    let format = image::guess_format(&bytes)?;
    if matches!(format, image::ImageFormat::Tiff | image::ImageFormat::Bmp) {
        let (w, h) =
            image::ImageReader::with_format(Cursor::new(&bytes), format).into_dimensions()?;
        if u64::from(w) * u64::from(h) > 32_000_000 {
            anyhow::bail!("clipboard image dimensions are too large");
        }
        let decoded = image::load_from_memory_with_format(&bytes, format)?;
        let mut output = Cursor::new(Vec::new());
        decoded.write_to(&mut output, image::ImageFormat::Png)?;
        bytes = output.into_inner();
    }
    if bytes.len() > 64 << 20 {
        anyhow::bail!("image is too large");
    }
    let stamp = std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)?
        .as_nanos();
    let path = std::env::temp_dir().join(format!(
        "fennec-request-{}-{stamp}.image",
        std::process::id()
    ));
    let mut options = std::fs::OpenOptions::new();
    options.write(true).create_new(true);
    #[cfg(unix)]
    {
        use std::os::unix::fs::OpenOptionsExt as _;
        options.mode(0o600);
    }
    let result = (|| {
        let mut file = options.open(&path)?;
        file.write_all(&bytes)?;
        drop(file);
        let value =
            board::control_call("board.attachment.import", serde_json::json!({"path":path}))?;
        Ok(serde_json::from_value(value)?)
    })();
    let _ = std::fs::remove_file(&path);
    result
}

/// The board's square JPEG thumbnail of `image`, when it has one.
pub(super) fn thumbnail_image(image: &board::Attachment) -> Option<Arc<Image>> {
    image
        .thumbnail
        .strip_prefix("data:image/jpeg;base64,")
        .and_then(|s| base64::engine::general_purpose::STANDARD.decode(s).ok())
        .map(|data| Arc::new(Image::from_bytes(ImageFormat::Jpeg, data)))
}

fn thumbnail(image: &board::Attachment, width: f32, height: f32) -> AnyElement {
    if let Some(data) = thumbnail_image(image) {
        return img(data)
            .w(px(width))
            .h(px(height))
            .object_fit(ObjectFit::Cover)
            .rounded(px(10.0))
            .into_any_element();
    }
    div()
        .w(px(width))
        .h(px(height))
        .child(t("request_image"))
        .into_any_element()
}

impl FennecWindow {
    pub(super) fn request_image_status(&self, project: &str) -> Option<&'static str> {
        // Only a draft waiting to be sent says so; tiles show the rest.
        if self.request_images.send_when_ready.contains(project) {
            Some("attachment_adding")
        } else {
            self.request_images.errors.get(project).copied()
        }
    }

    pub(super) fn paste_request_image(
        &mut self,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> bool {
        if crate::preview::active() {
            return false;
        }
        // FEN-316: the channel's box is the only message box left.
        if !self.main.input.read(cx).focus_handle(cx).is_focused(window) {
            return false;
        }
        let key = self.main.key.clone();
        let Some(clipboard) = cx.read_from_clipboard() else {
            return false;
        };
        let mut file_sources = Vec::new();
        let mut first_error = None;
        let mut image_source = None;
        for entry in clipboard.into_entries() {
            match entry {
                // Prefer real file paths over clipboard image thumbnails:
                // Finder puts both the file URL and its icon image on the pasteboard.
                ClipboardEntry::ExternalPaths(files) if !files.paths().is_empty() => {
                    let (sources, err) = collect_paste_paths(files.paths().iter().cloned());
                    file_sources.extend(sources);
                    if first_error.is_none() {
                        first_error = err;
                    }
                }
                ClipboardEntry::Image(image) if image_source.is_none() => {
                    image_source = Some(PasteSource::Image(image.bytes));
                }
                _ => {}
            }
        }
        let sources = if !file_sources.is_empty() {
            file_sources
        } else if let Some(err) = first_error {
            self.request_images.errors.insert(key, err);
            cx.notify();
            return true;
        } else if let Some(image) = image_source {
            vec![image]
        } else {
            return false;
        };
        self.add_draft_images(key.clone(), sources, window, cx);
        if let Some(err) = first_error {
            self.request_images.errors.entry(key).or_insert(err);
            cx.notify();
        }
        true
    }

    /// Files or images dropped on the channel box join its draft, as if pasted.
    pub(super) fn drop_draft_images(
        &mut self,
        key: String,
        paths: &ExternalPaths,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        if crate::preview::active() {
            return;
        }
        let (sources, first_error) = collect_paste_paths(paths.paths().iter().cloned());
        if !sources.is_empty() {
            self.add_draft_images(key.clone(), sources, window, cx);
        }
        if let Some(err) = first_error {
            self.request_images.errors.entry(key).or_insert(err);
            cx.notify();
        }
    }

    /// FEN-318: the channel box's + button: pick files or images in a file
    /// panel; they join the draft as if dropped on the box.
    pub(super) fn pick_draft_images(&mut self, key: String, window: &mut Window, cx: &mut Context<Self>) {
        if crate::preview::active() {
            return;
        }
        let selected = cx.prompt_for_paths(PathPromptOptions {
            files: true,
            directories: false,
            multiple: true,
            prompt: Some(t("attach_files").into()),
        });
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let Ok(Ok(Some(paths))) = selected.await else {
                return;
            };
            let (sources, first_error) = collect_paste_paths(paths);
            if sources.is_empty() && first_error.is_none() {
                return;
            }
            let _ = this.update_in(cx, |this, window, cx| {
                if !sources.is_empty() {
                    this.add_draft_images(key.clone(), sources, window, cx);
                }
                if let Some(err) = first_error {
                    this.request_images.errors.entry(key).or_insert(err);
                    cx.notify();
                }
            });
        }));
    }

    fn add_draft_images(
        &mut self,
        project: String,
        sources: Vec<PasteSource>,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let drafts = &mut self.request_images;
        let held = drafts.by_queue.get(&project).map_or(0, Vec::len)
            + drafts.pending.get(&project).map_or(0, Vec::len);
        if held + sources.len() > 8 {
            drafts.errors.insert(project, "request_attachment_limit");
            cx.notify();
            return;
        }
        drafts.errors.remove(&project);
        let Some(scope) = self.board_scope.clone() else {
            return;
        };
        // FEN-191: every attachment shows at once; reading, previewing and
        // the daemon's import run in the background.
        for source in sources {
            let (file_name, file_size) = match &source {
                PasteSource::File { name, size, .. } => (Some(name.clone()), *size),
                PasteSource::Image(_) | PasteSource::ImageFile(_) => (None, 0),
            };
            if let PasteSource::File { size, .. } = &source {
                if *size > MAX_FILE_BYTES {
                    self.request_images
                        .errors
                        .insert(project.clone(), "attachment_too_large");
                    continue;
                }
                if *size == 0 {
                    self.request_images
                        .errors
                        .insert(project.clone(), "attachment_empty");
                    continue;
                }
            }
            let drafts = &mut self.request_images;
            drafts.next_token += 1;
            let token = drafts.next_token;
            drafts
                .pending
                .entry(project.clone())
                .or_default()
                .push(PendingImage {
                    token,
                    preview: None,
                    file_name,
                    file_size,
                });
            let key = project.clone();
            let scope = scope.clone();
            self._tasks.push(cx.spawn_in(window, async move |this, cx| {
                let result: Result<board::Attachment, &'static str> = match source {
                    PasteSource::File { path, name, .. } => {
                        let worker_scope = scope.clone();
                        cx.background_spawn(async move {
                            worker_scope.run(|| import_file(path, name))
                        })
                        .await
                    }
                    image_source => {
                        match cx.background_spawn(async move { image_source.image_bytes() }).await {
                            Ok(bytes) => {
                                let shown = bytes.clone();
                                let preview = cx.background_spawn(async move { preview(&shown) });
                                let worker_scope = scope.clone();
                                let import = cx.background_spawn(async move {
                                    worker_scope.run(|| import_image(bytes))
                                });
                                let preview = preview.await;
                                let preview_key = key.clone();
                                let _ = this.update(cx, |this, cx| {
                                    if let Some(p) = this
                                        .request_images
                                        .pending
                                        .get_mut(&preview_key)
                                        .and_then(|list| list.iter_mut().find(|p| p.token == token))
                                    {
                                        p.preview = preview;
                                        cx.notify();
                                    }
                                });
                                import.await.map_err(|e| {
                                    let msg = format!("{e:#}");
                                    if msg.contains("too large") || msg.contains("8 MB") {
                                        "attachment_too_large"
                                    } else {
                                        "request_image_error"
                                    }
                                })
                            }
                            Err(_) => Err("request_image_error"),
                        }
                    }
                };
                let _ = this.update_in(cx, |this, window, cx| {
                    if this.board_scope.as_ref() != Some(&scope) {
                        return;
                    }
                    this.finish_pending_image(key, token, result, window, cx);
                });
            }));
        }
        cx.notify();
    }

    /// Moves an imported attachment from pending into the draft, and sends the
    /// draft if Post/Send was pressed while it was pending.
    fn finish_pending_image(
        &mut self,
        key: String,
        token: u64,
        result: Result<board::Attachment, &'static str>,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let drafts = &mut self.request_images;
        let Some(pending) = drafts.take_pending(&key, token) else {
            return;
        };
        match result {
            Ok(image) => {
                // Keep previews only for images still in some draft.
                let by_queue = &drafts.by_queue;
                drafts
                    .previews
                    .retain(|id, _| by_queue.values().flatten().any(|a| &a.id == id));
                if let Some(preview) = pending.preview {
                    drafts.previews.insert(image.id.clone(), preview);
                }
                let draft = drafts.by_queue.entry(key.clone()).or_default();
                if !draft.iter().any(|a| a.id == image.id) {
                    draft.push(image);
                }
            }
            Err(error_key) => {
                drafts.errors.insert(key.clone(), error_key);
                // Don't send a draft that just lost an attachment; the error shows.
                drafts.send_when_ready.remove(&key);
            }
        }
        cx.notify();
        if drafts.is_pending(&key) || !drafts.send_when_ready.remove(&key) {
            return;
        }
        if key == self.main.key
            && self.main.project.is_some()
            && self.channel_project() == self.main.project.as_deref()
        {
            self.send_main(window, cx);
        }
    }

    /// Resolves a stored file attachment to its local path (pulling from the
    /// cloud on demand when needed) and opens it with the system default app.
    pub(super) fn open_attachment_file(&mut self, id: String, cx: &mut Context<Self>) {
        if crate::preview::active() {
            return;
        }
        if let Some(path) = self.request_images.files.get(&id).cloned() {
            if !open_path_with_system(&path) {
                self.say(t("attachment_not_ready").to_string(), cx);
            }
            return;
        }
        let Some(scope) = self.board_scope.clone() else {
            return;
        };
        let worker_scope = scope.clone();
        self._tasks.push(cx.spawn(async move |this, cx| {
            let request = id.clone();
            let result = cx
                .background_spawn(async move {
                    worker_scope.run(|| {
                        board::control_call(
                            "board.attachment.url",
                            serde_json::json!({"id": request}),
                        )
                    })
                })
                .await;
            let path = result
                .ok()
                .and_then(|value| value["url"].as_str().and_then(file_url_path));
            let opened = path.as_deref().is_some_and(open_path_with_system);
            let _ = this.update(cx, |this, cx| {
                if this.board_scope.as_ref() != Some(&scope) {
                    return;
                }
                if let Some(path) = path {
                    this.request_images.files.insert(id, path);
                }
                if !opened {
                    this.say(t("attachment_not_ready").to_string(), cx);
                }
            });
        }));
    }

    pub(super) fn draft_images(&self, project: &str, cx: &Context<Self>) -> Option<AnyElement> {
        let attachments = self
            .request_images
            .by_queue
            .get(project)
            .cloned()
            .unwrap_or_default();
        let pending: Vec<(u64, Option<Arc<Image>>, Option<String>, u64)> = self
            .request_images
            .pending
            .get(project)
            .map(|list| {
                list.iter()
                    .map(|p| (p.token, p.preview.clone(), p.file_name.clone(), p.file_size))
                    .collect()
            })
            .unwrap_or_default();
        if attachments.is_empty() && pending.is_empty() {
            return None;
        }
        let image_ids: Vec<(String, (u32, u32))> = attachments
            .iter()
            .filter(|a| a.is_image())
            .map(|a| (a.id.clone(), (a.width, a.height)))
            .collect();
        let mut image_index = 0usize;
        Some(
            v_flex()
                .w_full()
                .flex_none()
                .mt(px(8.0))
                .gap(px(6.0))
                .child(
                    h_flex()
                        .gap(px(8.0))
                        .flex_wrap()
                        .items_end()
                        .children(attachments.iter().cloned().map(|attachment| {
                            let project = project.to_owned();
                            let remove = attachment.id.clone();
                            let remove_button = div()
                                .absolute()
                                .top(px(-5.0))
                                .right(px(-5.0))
                                .child(
                                    div()
                                        .id(SharedString::from(format!(
                                            "remove-image-{}",
                                            attachment.id
                                        )))
                                        .flex()
                                        .items_center()
                                        .justify_center()
                                        .size(px(20.0))
                                        .invisible()
                                        .group_hover("request-attachment", |s| s.visible())
                                        .rounded_full()
                                        .bg(c("f_text"))
                                        .hover(|s| s.bg(c("f_text").opacity(0.9)))
                                        .active(|s| s.bg(c("f_text").opacity(0.8)))
                                        .on_mouse_down(MouseButton::Left, |_, _, cx| {
                                            cx.stop_propagation()
                                        })
                                        .child(ui::icon("close", 10.0, c("f_card")))
                                        .on_click(cx.listener(move |this, _, _, cx| {
                                            cx.stop_propagation();
                                            if let Some(list) =
                                                this.request_images.by_queue.get_mut(&project)
                                            {
                                                list.retain(|a| a.id != remove);
                                            }
                                            this.request_images.errors.remove(&project);
                                            cx.notify();
                                        })),
                                );
                            if attachment.is_image() {
                                let index = image_index;
                                image_index += 1;
                                let ids = image_ids.clone();
                                let (width, height) = (80.0, 80.0);
                                div()
                                    .id(SharedString::from(format!("draft-image-{}", attachment.id)))
                                    .group("request-attachment")
                                    .relative()
                                    .w(px(width))
                                    .h(px(height))
                                    .flex_none()
                                    .rounded(px(10.0))
                                    .border_1()
                                    .border_color(c("f_line"))
                                    .hover(|s| s.border_color(c("f_field")))
                                    .active(|s| s.opacity(ui::PRESS_OPACITY))
                                    .on_click(cx.listener(move |this, _, window, cx| {
                                        this.open_request_image(ids.clone(), index, window, cx)
                                    }))
                                    .child(
                                        div()
                                            .size(px(width))
                                            .rounded(px(10.0))
                                            .overflow_hidden()
                                            .child(
                                                match self.request_images.previews.get(&attachment.id) {
                                                    Some(preview) => img(preview.clone())
                                                        .w(px(width))
                                                        .h(px(height))
                                                        .object_fit(ObjectFit::Cover)
                                                        .rounded(px(10.0))
                                                        .into_any_element(),
                                                    None => thumbnail(&attachment, width, height),
                                                },
                                            ),
                                    )
                                    .child(remove_button)
                                    .into_any_element()
                            } else {
                                let open_id = attachment.id.clone();
                                let selector = format!("draft-file-{}", attachment.id);
                                let icon_name = file_icon_name(&attachment.media_type, &attachment.name);
                                let size_label = attachment.display_size();
                                h_flex()
                                    .id(SharedString::from(format!("draft-file-{}", attachment.id)))
                                    .debug_selector(move || selector.clone())
                                    .group("request-attachment")
                                    .relative()
                                    .h(px(48.0))
                                    .min_w(px(140.0))
                                    .max_w(px(220.0))
                                    .flex_none()
                                    .items_center()
                                    .gap(px(9.0))
                                    .px(px(10.0))
                                    .rounded(px(10.0))
                                    .bg(c("f_expanded"))
                                    .border_1()
                                    .border_color(c("f_line"))
                                    .cursor_pointer()
                                    .hover(|s| s.border_color(c("f_field")))
                                    .active(|s| s.opacity(ui::PRESS_OPACITY))
                                    .on_mouse_down(MouseButton::Left, |_, _, cx| {
                                        cx.stop_propagation()
                                    })
                                    .on_click(cx.listener(move |this, _, _, cx| {
                                        cx.stop_propagation();
                                        this.open_attachment_file(open_id.clone(), cx);
                                    }))
                                    .child(
                                        div()
                                            .size(px(28.0))
                                            .flex_none()
                                            .flex()
                                            .items_center()
                                            .justify_center()
                                            .rounded(px(7.0))
                                            .bg(c("f_card"))
                                            .child(ui::icon(icon_name, 15.0, c("f_text"))),
                                    )
                                    .child(
                                        v_flex()
                                            .flex_1()
                                            .min_w_0()
                                            .gap(px(1.0))
                                            .child(
                                                div()
                                                    .text_size(px(12.5))
                                                    .font_weight(FontWeight::MEDIUM)
                                                    .text_color(c("f_text"))
                                                    .truncate()
                                                    .child(attachment.name.clone()),
                                            )
                                            .child(
                                                div()
                                                    .text_size(px(11.0))
                                                    .text_color(c("f_muted"))
                                                    .truncate()
                                                    .child(size_label),
                                            ),
                                    )
                                    .child(remove_button)
                                    .into_any_element()
                            }
                        }))
                        .children(pending.into_iter().map(|(token, preview, file_name, file_size)| {
                            let project = project.to_owned();
                            let remove_pending = div()
                                .absolute()
                                .top(px(-5.0))
                                .right(px(-5.0))
                                .child(
                                    div()
                                        .id(SharedString::from(format!("remove-pending-{token}")))
                                        .flex()
                                        .items_center()
                                        .justify_center()
                                        .size(px(20.0))
                                        .invisible()
                                        .group_hover("request-attachment", |s| s.visible())
                                        .rounded_full()
                                        .bg(c("f_text"))
                                        .hover(|s| s.bg(c("f_text").opacity(0.9)))
                                        .active(|s| s.bg(c("f_text").opacity(0.8)))
                                        .on_mouse_down(MouseButton::Left, |_, _, cx| {
                                            cx.stop_propagation()
                                        })
                                        .child(ui::icon("close", 10.0, c("f_card")))
                                        .on_click(cx.listener(move |this, _, _, cx| {
                                            cx.stop_propagation();
                                            // The import finishes in the background
                                            // and is then dropped.
                                            let drafts = &mut this.request_images;
                                            drafts.take_pending(&project, token);
                                            if !drafts.is_pending(&project) {
                                                drafts.send_when_ready.remove(&project);
                                            }
                                            drafts.errors.remove(&project);
                                            cx.notify();
                                        })),
                                );
                            if let Some(name) = file_name {
                                let icon_name = file_icon_name("", &name);
                                h_flex()
                                    .id(SharedString::from(format!("pending-file-{token}")))
                                    .group("request-attachment")
                                    .relative()
                                    .h(px(48.0))
                                    .min_w(px(140.0))
                                    .max_w(px(220.0))
                                    .flex_none()
                                    .items_center()
                                    .gap(px(9.0))
                                    .px(px(10.0))
                                    .rounded(px(10.0))
                                    .bg(c("f_expanded"))
                                    .border_1()
                                    .border_color(c("f_line"))
                                    .opacity(0.75)
                                    .child(
                                        div()
                                            .size(px(28.0))
                                            .flex_none()
                                            .flex()
                                            .items_center()
                                            .justify_center()
                                            .rounded(px(7.0))
                                            .bg(c("f_card"))
                                            .child(ui::icon(icon_name, 15.0, c("f_muted"))),
                                    )
                                    .child(
                                        v_flex()
                                            .flex_1()
                                            .min_w_0()
                                            .gap(px(1.0))
                                            .child(
                                                div()
                                                    .text_size(px(12.5))
                                                    .font_weight(FontWeight::MEDIUM)
                                                    .text_color(c("f_text"))
                                                    .truncate()
                                                    .child(name),
                                            )
                                            .child(
                                                div()
                                                    .text_size(px(11.0))
                                                    .text_color(c("f_muted"))
                                                    .truncate()
                                                    .child(board::format_bytes(file_size)),
                                            ),
                                    )
                                    .child(remove_pending)
                                    .into_any_element()
                            } else {
                                let side = 80.0;
                                let body = match preview {
                                    Some(preview) => img(preview)
                                        .w(px(side))
                                        .h(px(side))
                                        .object_fit(ObjectFit::Cover)
                                        .rounded(px(10.0))
                                        .into_any_element(),
                                    None => div().size(px(side)).into_any_element(),
                                };
                                div()
                                    .id(SharedString::from(format!("pending-image-{token}")))
                                    .group("request-attachment")
                                    .relative()
                                    .w(px(side))
                                    .h(px(side))
                                    .flex_none()
                                    .rounded(px(10.0))
                                    .border_1()
                                    .border_color(c("f_line"))
                                    .child(
                                        div()
                                            .size(px(side))
                                            .rounded(px(10.0))
                                            .overflow_hidden()
                                            .child(body),
                                    )
                                    .child(remove_pending)
                                    .into_any_element()
                            }
                        })),
                )
                .into_any_element(),
        )
    }

    /// Opens `ids[index]` in the window's own image viewer, never in another app.
    pub(super) fn open_request_image(
        &mut self,
        images: Vec<(String, (u32, u32))>,
        index: usize,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        if crate::preview::active() || index >= images.len() {
            return;
        }
        let (ids, sizes) = images.into_iter().unzip();
        self.image_viewer = Some(Viewer {
            ids,
            sizes,
            index,
            path: None,
            failed: false,
            stage: Rc::default(),
        });
        // Keys go to the window while the viewer is up, not to the reply field.
        self.focus.focus(window, cx);
        self.load_viewer_image(cx);
        cx.notify();
    }

    fn load_viewer_image(&mut self, cx: &mut Context<Self>) {
        let Some(viewer) = self.image_viewer.as_mut() else {
            return;
        };
        viewer.path = None;
        viewer.failed = false;
        let id = viewer.ids[viewer.index].clone();
        let Some(scope) = self.board_scope.clone() else { return; };
        let worker_scope = scope.clone();
        self._tasks.push(cx.spawn(async move |this, cx| {
            let request = id.clone();
            let result = cx
                .background_spawn(async move { worker_scope.run(|| {
                    board::control_call("board.attachment.url", serde_json::json!({"id":request}))
                }) })
                .await;
            let path = result
                .ok()
                .and_then(|value| value["url"].as_str().and_then(file_url_path));
            let _ = this.update(cx, |this, cx| { if this.board_scope.as_ref() != Some(&scope) { return; }
                // A later image may have been chosen while this one resolved.
                let Some(viewer) = this.image_viewer.as_mut().filter(|v| v.ids[v.index] == id)
                else {
                    return;
                };
                viewer.failed = path.is_none();
                viewer.path = path;
                cx.notify();
            });
        }));
    }

    pub(super) fn close_image_viewer(&mut self, cx: &mut Context<Self>) {
        if let Some(viewer) = self.image_viewer.take() {
            self.leave(super::leaving::Ghost::Image(viewer), cx);
        }
    }

    fn step_image_viewer(&mut self, delta: isize, cx: &mut Context<Self>) {
        let Some(viewer) = self.image_viewer.as_mut() else {
            return;
        };
        let count = viewer.ids.len() as isize;
        let next = viewer.index as isize + delta;
        if count < 2 || next < 0 || next >= count {
            return;
        }
        viewer.index = next as usize;
        self.load_viewer_image(cx);
        cx.notify();
    }

    /// Esc closes the viewer and ←/→ move between the request's images.
    /// Every other key is swallowed while it is open.
    pub(super) fn image_viewer_key(&mut self, key: &str, cx: &mut Context<Self>) -> bool {
        if self.image_viewer.is_none() {
            return false;
        }
        match key {
            "escape" | "space" => self.close_image_viewer(cx),
            "left" => self.step_image_viewer(-1, cx),
            "right" => self.step_image_viewer(1, cx),
            _ => {}
        }
        cx.stop_propagation();
        true
    }

    pub(super) fn image_viewer_view(&self, window: &mut Window, cx: &mut Context<Self>) -> Option<AnyElement> {
        let viewer = self.image_viewer.as_ref()?;
        let count = viewer.ids.len();
        let (index, path, failed) = (viewer.index, viewer.path.clone(), viewer.failed);
        let has_image = path.is_some();
        let size = viewer.sizes.get(index).copied().unwrap_or_default();
        let stage = viewer.stage.clone();
        let measured = viewer.stage.clone();
        let on_dark = hsla(0.0, 0.0, 1.0, 0.92);
        let button = |id: &'static str, icon: &'static str| {
            div()
                .id(id)
                .size(px(36.0))
                .flex()
                .flex_none()
                .items_center()
                .justify_center()
                .rounded_full()
                .bg(hsla(0.0, 0.0, 1.0, 0.12))
                .hover(|s| s.bg(hsla(0.0, 0.0, 1.0, 0.22)))
                .active(|s| s.bg(hsla(0.0, 0.0, 1.0, 0.32)))
                .child(ui::icon(icon, 16.0, on_dark))
        };
        let body = match path {
            // FEN-372: fades in when it finishes loading.
            Some(path) => super::motion::image_file(&format!("viewer:{}", path.display()), path, window, cx)
                .size_full()
                .object_fit(ObjectFit::Contain)
                .with_fallback(|| {
                    div()
                        .text_color(hsla(0.0, 0.0, 1.0, 0.7))
                        .child(t("request_image_not_ready"))
                        .into_any_element()
                })
                .into_any_element(),
            None => div()
                .text_size(px(13.0))
                .text_color(hsla(0.0, 0.0, 1.0, 0.7))
                .when(failed, |d| d.child(t("request_image_not_ready")))
                .into_any_element(),
        };
        Some(
            div()
                .id("image-viewer")
                .absolute()
                .inset_0()
                .occlude()
                .on_click(cx.listener(|this, _, _, cx| this.close_image_viewer(cx)))
                // FEN-372: the dark backdrop fades in; the stage fades in
                // rising 8 px (top and bottom move together: same size).
                .child(super::motion::backdrop(
                    "image-viewer-backdrop-in",
                    div().absolute().inset_0().bg(hsla(0.0, 0.0, 0.0, 0.86)),
                ))
                .child(super::motion::enter(
                    "image-viewer-stage-in",
                    super::motion::DIALOG,
                    div()
                        .id("image-viewer-stage")
                        .absolute()
                        .top(px(56.0))
                        .bottom(px(56.0))
                        .left(px(72.0))
                        .right(px(72.0))
                        .flex()
                        .items_center()
                        .justify_center()
                        // Only the picture itself keeps a click; the letterbox
                        // around it is backdrop and closes the viewer.
                        .on_click(move |event, _, cx| {
                            if has_image && hits_image(stage.get(), size, event.position()) {
                                cx.stop_propagation();
                            }
                        })
                        .child(
                            canvas(move |bounds, _, _| measured.set(bounds), |_, _, _, _| {})
                                .absolute()
                                .size_full(),
                        )
                        .child(body),
                    |stage, dy| stage.top(px(56.0) + dy).bottom(px(56.0) - dy),
                ))
                .child(
                    h_flex()
                        .absolute()
                        .top(px(12.0))
                        .left_0()
                        .right_0()
                        .px(px(16.0))
                        .items_center()
                        .justify_between()
                        .child(
                            div()
                                .text_size(px(12.0))
                                .font_weight(FontWeight::MEDIUM)
                                .text_color(hsla(0.0, 0.0, 1.0, 0.7))
                                .when(count > 1, |d| d.child(format!("{} / {count}", index + 1))),
                        )
                        .child(button("image-viewer-close", "close").on_click(cx.listener(
                            |this, _, _, cx| {
                                cx.stop_propagation();
                                this.close_image_viewer(cx)
                            },
                        ))),
                )
                .when(count > 1 && index > 0, |d| {
                    d.child(
                        div()
                            .absolute()
                            .left(px(18.0))
                            .top_0()
                            .bottom_0()
                            .flex()
                            .items_center()
                            .child(
                                button("image-viewer-previous", "back").on_click(cx.listener(
                                    |this, _, _, cx| {
                                        cx.stop_propagation();
                                        this.step_image_viewer(-1, cx)
                                    },
                                )),
                            ),
                    )
                })
                .when(count > 1 && index + 1 < count, |d| {
                    d.child(
                        div()
                            .absolute()
                            .right(px(18.0))
                            .top_0()
                            .bottom_0()
                            .flex()
                            .items_center()
                            .child(button("image-viewer-next", "forward").on_click(cx.listener(
                                |this, _, _, cx| {
                                    cx.stop_propagation();
                                    this.step_image_viewer(1, cx)
                                },
                            ))),
                    )
                })
                .into_any_element(),
        )
    }
}

/// The local path of a `file://` URL as the daemon writes it (percent-encoded).
pub(super) fn file_url_path(url: &str) -> Option<PathBuf> {
    let encoded = url.strip_prefix("file://")?;
    if !encoded.starts_with('/') {
        return None;
    }
    let bytes = encoded.as_bytes();
    let mut out = Vec::with_capacity(bytes.len());
    let mut i = 0;
    while i < bytes.len() {
        if bytes[i] == b'%' {
            let hex = std::str::from_utf8(bytes.get(i + 1..i + 3)?).ok()?;
            out.push(u8::from_str_radix(hex, 16).ok()?);
            i += 3;
        } else {
            out.push(bytes[i]);
            i += 1;
        }
    }
    Some(PathBuf::from(String::from_utf8(out).ok()?))
}

#[cfg(test)]
mod tests {
    use super::{
        classify_import_error, collect_paste_paths, file_icon_name, file_url_path, hits_image,
        paste_source_from_path, preview, PasteSource, MAX_FILE_BYTES,
    };
    use crate::board::{format_bytes, Attachment};
    use gpui::{bounds, point, px, size};
    use std::path::PathBuf;

    #[test]
    fn letterbox_clicks_miss_the_image() {
        // A 2:1 screenshot in a 1000×1000 stage is drawn 1000×500, centered.
        let stage = bounds(point(px(0.0), px(0.0)), size(px(1000.0), px(1000.0)));
        assert!(hits_image(stage, (3024, 1512), point(px(500.0), px(500.0))));
        assert!(!hits_image(
            stage,
            (3024, 1512),
            point(px(500.0), px(100.0))
        ));
        assert!(!hits_image(
            stage,
            (3024, 1512),
            point(px(500.0), px(900.0))
        ));
        // A tall image leaves the sides as backdrop instead.
        assert!(!hits_image(stage, (500, 1000), point(px(100.0), px(500.0))));
        // No recorded size: the whole stage counts as the image.
        assert!(hits_image(stage, (0, 0), point(px(500.0), px(100.0))));
    }

    #[test]
    fn previews_are_made_for_screenshots_only() {
        let mut png = std::io::Cursor::new(Vec::new());
        image::RgbaImage::from_pixel(300, 200, image::Rgba([10, 20, 30, 255]))
            .write_to(&mut png, image::ImageFormat::Png)
            .unwrap();
        assert!(preview(png.get_ref()).is_some());
        assert!(preview(b"not an image").is_none());
    }

    #[test]
    fn file_urls_decode_to_paths() {
        assert_eq!(
            file_url_path("file:///Users/me/Library/Application%20Support/a.png"),
            Some(PathBuf::from("/Users/me/Library/Application Support/a.png"))
        );
        assert_eq!(
            file_url_path("file:///tmp/%23%25.jpg"),
            Some(PathBuf::from("/tmp/#%.jpg"))
        );
        assert_eq!(file_url_path("https://example.com/a.png"), None);
        assert_eq!(file_url_path("file:///bad%2"), None);
    }

    #[test]
    fn file_attachments_format_and_classify_cleanly() {
        assert_eq!(format_bytes(512), "512 B");
        assert_eq!(format_bytes(2048), "2.0 KB");
        assert_eq!(format_bytes(45 * 1024), "45 KB");
        assert_eq!(format_bytes(3 * 1024 * 1024 / 2), "1.5 MB");

        let pdf = Attachment {
            id: "a".repeat(64),
            name: "spec.pdf".into(),
            media_type: "application/pdf".into(),
            size: 120_000,
            ..Default::default()
        };
        assert!(!pdf.is_image());
        assert_eq!(pdf.short_ext().as_deref(), Some("PDF"));
        assert_eq!(file_icon_name(&pdf.media_type, &pdf.name), "file-text");

        let zip = Attachment {
            id: "b".repeat(64),
            name: "logs.zip".into(),
            media_type: "application/zip".into(),
            size: 4096,
            ..Default::default()
        };
        assert!(!zip.is_image());
        assert_eq!(zip.short_ext().as_deref(), Some("ZIP"));
        assert_eq!(file_icon_name(&zip.media_type, &zip.name), "file");

        let img = Attachment {
            id: "c".repeat(64),
            name: "shot.webp".into(),
            media_type: "image/webp".into(),
            size: 8192,
            width: 100,
            height: 100,
            ..Default::default()
        };
        assert!(img.is_image());
    }

    #[test]
    fn paste_and_drop_paths_report_specific_errors() {
        let dir = std::env::temp_dir().join(format!("fen537-test-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();

        let pdf = dir.join("brief.pdf");
        std::fs::write(&pdf, b"%PDF-1.4\nhello").unwrap();
        assert!(matches!(
            paste_source_from_path(pdf.clone()),
            Ok(PasteSource::File { ref name, size: 14, .. }) if name == "brief.pdf"
        ));

        let png = dir.join("shot.png");
        std::fs::write(&png, b"\x89PNG").unwrap();
        assert!(matches!(
            paste_source_from_path(png.clone()),
            Ok(PasteSource::ImageFile(_))
        ));

        let empty = dir.join("empty.txt");
        std::fs::write(&empty, b"").unwrap();
        assert_eq!(paste_source_from_path(empty.clone()).err(), Some("attachment_empty"));

        let big = dir.join("big.bin");
        std::fs::write(&big, vec![0u8; (MAX_FILE_BYTES + 1) as usize]).unwrap();
        assert_eq!(paste_source_from_path(big.clone()).err(), Some("attachment_too_large"));

        let subdir = dir.join("folder");
        std::fs::create_dir_all(&subdir).unwrap();
        assert_eq!(paste_source_from_path(subdir.clone()).err(), Some("attachment_folder"));

        let missing = dir.join("nope.txt");
        assert_eq!(paste_source_from_path(missing.clone()).err(), Some("attachment_not_found"));

        let (sources, err) = collect_paste_paths([pdf, empty, png]);
        assert_eq!(sources.len(), 2);
        assert_eq!(err, Some("attachment_empty"));

        assert_eq!(classify_import_error("Use a file up to 8 MB"), "attachment_too_large");
        assert_eq!(classify_import_error("Empty files cannot be attached"), "attachment_empty");
        assert_eq!(classify_import_error("No permission to read this file"), "attachment_permission");
        assert_eq!(classify_import_error("File not found"), "attachment_not_found");
        assert_eq!(classify_import_error("Fennec isn't running"), "attachment_disconnected");
        assert_eq!(classify_import_error("queue scope not loaded"), "attachment_disconnected");
        assert_eq!(classify_import_error("something else"), "attachment_error");

        let _ = std::fs::remove_dir_all(&dir);
    }
}
