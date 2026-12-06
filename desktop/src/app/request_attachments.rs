//! Request composer clipboard UI. Persistence and validation live in the Go daemon.
use super::*;
use base64::Engine as _;
use std::collections::HashSet;
use std::io::{Cursor, Write};
use std::path::PathBuf;
use std::rc::Rc;

struct AttachmentNameTip(String);

impl Render for AttachmentNameTip {
    fn render(&mut self, _: &mut Window, _: &mut Context<Self>) -> impl IntoElement {
        div().px(px(8.0)).py(px(4.0)).max_w(px(480.0))
            .rounded(px(6.0)).border_1().border_color(c("f_line"))
            .bg(c("f_card")).text_size(px(13.0)).text_color(c("f_text"))
            .child(self.0.clone())
    }
}

#[derive(Default)]
pub(super) struct Drafts {
    pub by_project: HashMap<String, Vec<board::Attachment>>,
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
    is_image: bool,
    /// Original filename shown immediately while importing.
    file_name: Option<String>,
    file_size: u64,
}

impl Drafts {
    pub(super) fn is_pending(&self, key: &str) -> bool {
        self.pending.get(key).is_some_and(|p| !p.is_empty())
    }

    /// Whether the draft under `key` has any image, imported or not.
    pub(super) fn has_images(&self, key: &str) -> bool {
        self.is_pending(key) || self.by_project.get(key).is_some_and(|i| !i.is_empty())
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
    pub(super) local: Option<super::file_preview::LocalPreview>,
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

impl Viewer {
    pub(super) fn local(local: super::file_preview::LocalPreview) -> Self {
        Self { local: Some(local), ids: Vec::new(), sizes: Vec::new(), index: 0, path: None, failed: false, stage: Rc::default() }
    }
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

/// FEN-611: why a pasted or dropped image didn't join the draft. A lost
/// connection or a file it may not read says so, like other files do; the
/// rest (too many pixels, too large, can't be decoded) is the image itself.
/// Images aren't held to the 8 MB file limit, so they don't quote it.
fn classify_image_import_error(msg: &str) -> &'static str {
    match classify_import_error(msg) {
        kind @ ("attachment_disconnected" | "attachment_permission" | "attachment_not_found") => kind,
        _ => "image_unreadable",
    }
}

/// Visual format category for non-image file attachment thumbnails (FEN-537).
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(super) enum FileFormatKind {
    Document,
    Pdf,
    Spreadsheet,
    Presentation,
    Archive,
    Audio,
    Video,
    CodeText,
    Other,
}

impl FileFormatKind {
    pub(super) fn slug(self) -> &'static str {
        match self {
            Self::Document => "doc",
            Self::Pdf => "pdf",
            Self::Spreadsheet => "sheet",
            Self::Presentation => "slide",
            Self::Archive => "archive",
            Self::Audio => "audio",
            Self::Video => "video",
            Self::CodeText => "code",
            Self::Other => "other",
        }
    }

    pub(super) fn glyph_icon(self) -> &'static str {
        match self {
            Self::Document => "file-thumb-doc",
            Self::Pdf => "file-thumb-pdf",
            Self::Spreadsheet => "file-thumb-sheet",
            Self::Presentation => "file-thumb-slide",
            Self::Archive => "file-thumb-archive",
            Self::Audio => "file-thumb-audio",
            Self::Video => "file-thumb-video",
            Self::CodeText => "file-thumb-code",
            Self::Other => "file-thumb-other",
        }
    }

    pub(super) fn band_color(self, dark: bool) -> Hsla {
        let hex = match (self, dark) {
            (Self::Document, true) => 0x2F80ED,
            (Self::Document, false) => 0x2B72D6,
            (Self::Pdf, true) => 0xD64545,
            (Self::Pdf, false) => 0xC93B3B,
            (Self::Spreadsheet, true) => 0x2E9E60,
            (Self::Spreadsheet, false) => 0x258750,
            (Self::Presentation, true) => 0xD97736,
            (Self::Presentation, false) => 0xC86828,
            (Self::Archive, true) => 0xA68252,
            (Self::Archive, false) => 0x8F6D40,
            (Self::Audio, true) => 0x8B5CF6,
            (Self::Audio, false) => 0x7647E0,
            (Self::Video, true) => 0x5C6BC0,
            (Self::Video, false) => 0x4B59AC,
            (Self::CodeText, true) => 0x3B8EA5,
            (Self::CodeText, false) => 0x2F7A90,
            (Self::Other, true) => 0x6E7178,
            (Self::Other, false) => 0x80848D,
        };
        rgb(hex).into()
    }
}

pub(super) fn file_format_kind(media_type: &str, name: &str) -> FileFormatKind {
    let media = media_type
        .split(';')
        .next()
        .unwrap_or("")
        .trim()
        .to_ascii_lowercase();
    let ext = std::path::Path::new(name)
        .extension()
        .and_then(|s| s.to_str())
        .map(|s| s.to_ascii_lowercase());

    // Specific extensions first so e.g. `.csv` (text/csv) or `.rtf` (text/rtf)
    // don't get swallowed by generic `text/*`.
    if let Some(ext) = ext.as_deref() {
        match ext {
            "doc" | "docx" | "rtf" | "odt" | "pages" => return FileFormatKind::Document,
            "pdf" => return FileFormatKind::Pdf,
            "xls" | "xlsx" | "csv" | "tsv" | "ods" | "numbers" => {
                return FileFormatKind::Spreadsheet
            }
            "ppt" | "pptx" | "odp" | "key" => return FileFormatKind::Presentation,
            "zip" | "tar" | "gz" | "tgz" | "bz2" | "xz" | "7z" | "rar" | "dmg" | "pkg"
            | "zst" => return FileFormatKind::Archive,
            "mp3" | "wav" | "m4a" | "aac" | "flac" | "ogg" | "oga" | "opus" | "aiff" | "aif" | "wma"
            | "mid" | "midi" => return FileFormatKind::Audio,
            "mp4" | "mov" | "mkv" | "webm" | "avi" | "m4v" | "wmv" | "flv" | "mpeg" | "mpg" => {
                return FileFormatKind::Video
            }
            "txt" | "log" | "md" | "markdown" | "json" | "jsonl" | "ndjson" | "yaml" | "yml"
            | "toml" | "xml" | "go" | "rs" | "py" | "js" | "mjs" | "cjs" | "ts" | "tsx" | "jsx"
            | "swift" | "c" | "cc" | "cpp" | "cxx" | "h" | "hpp" | "java" | "kt" | "kts" | "rb"
            | "php" | "sh" | "bash" | "zsh" | "fish" | "sql" | "html" | "htm" | "css" | "scss"
            | "less" | "env" | "ini" | "conf" | "cfg" | "diff" | "patch" | "proto" | "graphql"
            | "vue" | "svelte" | "lua" | "zig" | "nix" => return FileFormatKind::CodeText,
            _ => {}
        }
    }

    match media.as_str() {
        "application/pdf" => FileFormatKind::Pdf,
        "application/msword"
        | "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
        | "application/rtf"
        | "text/rtf"
        | "application/vnd.oasis.opendocument.text" => FileFormatKind::Document,
        "application/vnd.ms-excel"
        | "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
        | "text/csv"
        | "text/tab-separated-values"
        | "application/vnd.oasis.opendocument.spreadsheet" => FileFormatKind::Spreadsheet,
        "application/vnd.ms-powerpoint"
        | "application/vnd.openxmlformats-officedocument.presentationml.presentation"
        | "application/vnd.oasis.opendocument.presentation" => FileFormatKind::Presentation,
        "application/zip"
        | "application/x-zip-compressed"
        | "application/gzip"
        | "application/x-gzip"
        | "application/x-tar"
        | "application/x-7z-compressed"
        | "application/vnd.rar"
        | "application/x-rar-compressed"
        | "application/x-bzip2"
        | "application/x-xz" => FileFormatKind::Archive,
        m if m.starts_with("audio/") => FileFormatKind::Audio,
        m if m.starts_with("video/") => FileFormatKind::Video,
        m if m.starts_with("text/") => FileFormatKind::CodeText,
        "application/json"
        | "application/x-ndjson"
        | "application/yaml"
        | "application/x-yaml"
        | "application/toml"
        | "application/xml"
        | "application/sql"
        | "application/javascript"
        | "application/typescript"
        | "application/x-sh"
        | "application/x-shellscript" => FileFormatKind::CodeText,
        _ => FileFormatKind::Other,
    }
}

pub(super) const FILE_THUMB_W: f32 = 32.0;
pub(super) const FILE_THUMB_H: f32 = 38.0;

/// Flat vector SVG file-format thumbnail (document silhouette + format glyph +
/// restrained colored bottom band, no shadows).
pub(super) fn file_format_thumb(kind: FileFormatKind, selector: Option<String>) -> AnyElement {
    let dark = crate::settings::get().dark;
    let base: Hsla = if dark { rgb(0x2B2B2F).into() } else { rgb(0xF1F1F4).into() };
    let glyph: Hsla = if dark {
        hsla(0.0, 0.0, 1.0, 0.34)
    } else {
        hsla(0.0, 0.0, 0.0, 0.28)
    };
    let band = kind.band_color(dark);
    let border = c("f_line");
    let mut tile = div()
        .relative()
        .w(px(FILE_THUMB_W))
        .h(px(FILE_THUMB_H))
        .flex_none();
    if let Some(selector) = selector {
        tile = tile.debug_selector(move || selector.clone());
    }
    tile.child(
        div()
            .absolute()
            .inset_0()
            .child(ui::icon_rect("file-thumb-base", FILE_THUMB_W, FILE_THUMB_H, base)),
    )
    .child(
        div()
            .absolute()
            .inset_0()
            .child(ui::icon_rect("file-thumb-band", FILE_THUMB_W, FILE_THUMB_H, band)),
    )
    .child(
        div()
            .absolute()
            .inset_0()
            .child(ui::icon_rect(kind.glyph_icon(), FILE_THUMB_W, FILE_THUMB_H, glyph)),
    )
    .child(
        div()
            .absolute()
            .inset_0()
            .child(ui::icon_rect("file-thumb-border", FILE_THUMB_W, FILE_THUMB_H, border)),
    )
    .into_any_element()
}

fn char_display_units(ch: char) -> usize {
    if ch.is_ascii() { 1 } else { 2 }
}

fn str_display_units(s: &str) -> usize {
    s.chars().map(char_display_units).sum()
}

fn take_prefix_units(s: &str, max_units: usize) -> &str {
    let mut units = 0usize;
    let mut end = 0usize;
    for (idx, ch) in s.char_indices() {
        let w = char_display_units(ch);
        if units + w > max_units {
            break;
        }
        units += w;
        end = idx + ch.len_utf8();
    }
    &s[..end]
}

fn take_suffix_units(s: &str, max_units: usize) -> &str {
    if max_units == 0 {
        return "";
    }
    let mut units = 0usize;
    let mut start = s.len();
    for (idx, ch) in s.char_indices().rev() {
        let w = char_display_units(ch);
        if units + w > max_units {
            break;
        }
        units += w;
        start = idx;
    }
    &s[start..]
}

/// Truncates a long filename in the middle while preserving its extension
/// (e.g. `Very-Long-Launch-Brief.docx` -> `Very-Long-La…ef.docx`).
pub(super) fn truncate_middle_filename(name: &str, max_units: usize) -> String {
    if str_display_units(name) <= max_units || max_units < 4 {
        return name.to_owned();
    }
    if let Some(dot) = name.rfind('.') {
        let stem = &name[..dot];
        let ext = &name[dot..]; // includes '.'
        let ext_body = &ext[1..];
        let has_valid_ext = !stem.is_empty()
            && !ext_body.is_empty()
            && ext_body.len() <= 8
            && ext_body.chars().all(|c| c.is_ascii_alphanumeric());
        if has_valid_ext {
            let ext_units = str_display_units(ext);
            if ext_units + 3 <= max_units {
                let budget = max_units - ext_units - 1; // reserve 1 unit for '…'
                let tail_budget = if budget >= 6 { (budget / 3).min(4) } else { 0 };
                let head_budget = budget - tail_budget;
                let head = take_prefix_units(stem, head_budget);
                let tail = take_suffix_units(stem, tail_budget);
                return format!("{head}…{tail}{ext}");
            }
        }
    }
    let budget = max_units - 1;
    let head_budget = (budget + 1) * 3 / 5;
    let tail_budget = budget.saturating_sub(head_budget);
    let head = take_prefix_units(name, head_budget);
    let tail = take_suffix_units(name, tail_budget);
    format!("{head}…{tail}")
}

/// Display filename for an attachment (FEN-973): uses its recorded name,
/// or the existing default `image.<ext>` when an image has no name, never blank.
pub(super) fn attachment_display_name(attachment: &board::Attachment) -> &str {
    let trimmed = attachment.name.trim();
    if !trimmed.is_empty() {
        return trimmed;
    }
    match attachment.media_type.as_str() {
        "image/png" => "image.png",
        "image/jpeg" => "image.jpg",
        "image/webp" => "image.webp",
        _ if attachment.is_image() => "image.png",
        _ => "file",
    }
}

/// Character-unit budget for a single-line middle-truncated image filename
/// drawn at 11.5 px beneath a thumbnail of width `tile_width` (pt).
pub(super) fn image_name_max_units(tile_width: f32) -> usize {
    ((tile_width / 6.8).floor() as usize).clamp(7, 36)
}

fn import_file(path: PathBuf, name: String) -> Result<board::Attachment, &'static str> {
    use std::io::Read as _;
    let file = std::fs::File::open(&path).map_err(|e| {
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
            "png" | "jpg" | "jpeg" | "webp" | "tif" | "tiff" | "bmp" | "heic" | "heif"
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

fn import_image(mut bytes: Vec<u8>, name: Option<String>) -> anyhow::Result<board::Attachment> {
    if bytes.len() > 64 << 20 {
        anyhow::bail!("clipboard image is too large");
    }
    let format = image::guess_format(&bytes).ok();
    let name = name.or_else(|| format.map(|format| format!("image.{}", format.extensions_str()[0])));
    if let Some(format @ (image::ImageFormat::Tiff | image::ImageFormat::Bmp)) = format {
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
        let mut params = serde_json::json!({"path": path});
        if let Some(name) = name.filter(|s| !s.trim().is_empty()) {
            params["name"] = serde_json::json!(name);
        }
        let value = board::control_call("board.attachment.import", params)?;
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
        let held = drafts.by_project.get(&project).map_or(0, Vec::len)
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
            let (is_image, file_name, file_size) = match &source {
                PasteSource::File { name, size, .. } => (false, Some(name.clone()), *size),
                PasteSource::ImageFile(path) => (
                    true,
                    path.file_name()
                        .and_then(|s| s.to_str())
                        .filter(|s| !s.is_empty())
                        .map(str::to_owned),
                    0,
                ),
                PasteSource::Image(_) => (true, None, 0),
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
            let image_name = file_name.clone();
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
                    is_image,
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
                                    worker_scope.run(|| import_image(bytes, image_name))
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
                                import
                                    .await
                                    .map_err(|e| classify_image_import_error(&format!("{e:#}")))
                            }
                            Err(_) => Err("image_unreadable"),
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
                let by_project = &drafts.by_project;
                drafts
                    .previews
                    .retain(|id, _| by_project.values().flatten().any(|a| &a.id == id));
                if let Some(preview) = pending.preview {
                    drafts.previews.insert(image.id.clone(), preview);
                }
                let draft = drafts.by_project.entry(key.clone()).or_default();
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
    pub(super) fn open_attachment_file(&mut self, id: String, window: &mut Window, cx: &mut Context<Self>) {
        if crate::preview::active() {
            if let Some(path) = crate::preview::attachment_file(&id) { self.open_local_preview(path, window, cx); }
            return;
        }
        if let Some(path) = self.request_images.files.get(&id).cloned() {
            if path.is_file() { self.open_local_preview(path, window, cx); return; }
        }
        let Some(scope) = self.board_scope.clone() else {
            return;
        };
        let worker_scope = scope.clone();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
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
            let _ = this.update_in(cx, |this, window, cx| {
                if this.board_scope.as_ref() != Some(&scope) {
                    return;
                }
                if let Some(path) = path {
                    this.request_images.files.insert(id, path.clone());
                    this.open_local_preview(path, window, cx);
                } else {
                    this.say(t("attachment_not_ready").to_string(), cx);
                }
            });
        }));
    }

    pub(super) fn draft_images(&self, project: &str, cx: &Context<Self>) -> Option<AnyElement> {
        let attachments = self
            .request_images
            .by_project
            .get(project)
            .cloned()
            .unwrap_or_default();
        let pending: Vec<(u64, Option<Arc<Image>>, bool, Option<String>, u64)> = self
            .request_images
            .pending
            .get(project)
            .map(|list| {
                list.iter()
                    .map(|p| (p.token, p.preview.clone(), p.is_image, p.file_name.clone(), p.file_size))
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
                        .items_start()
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
                                                this.request_images.by_project.get_mut(&project)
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
                                let display_name = attachment_display_name(&attachment).to_owned();
                                let name_width = (str_display_units(&display_name) as f32 * 6.8 + 4.0).clamp(width, 320.0);
                                let full_name = display_name.clone();
                                let tile_selector = format!("draft-image-{}", attachment.id);
                                let name_selector = format!("draft-image-name-{}", attachment.id);
                                v_flex()
                                    .w(px(name_width))
                                    .max_w_full()
                                    .min_w_0()
                                    .gap(px(4.0))
                                    .child(
                                        div()
                                            .id(SharedString::from(format!("draft-image-{}", attachment.id)))
                                            .debug_selector(move || tile_selector.clone())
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
                                            .child(remove_button),
                                    )
                                    .child(
                                        div()
                                            .id(SharedString::from(format!("draft-image-name-{}", attachment.id)))
                                            .debug_selector(move || name_selector.clone())
                                            .w_full()
                                            .px(px(2.0))
                                            .text_size(px(11.5))
                                            .line_height(px(15.0))
                                            .text_color(c("f_muted"))
                                            .whitespace_nowrap()
                                            .truncate()
                                            .text_ellipsis_middle()
                                            .tooltip(move |_, cx| cx.new(|_| AttachmentNameTip(full_name.clone())).into())
                                            .child(display_name),
                                    )
                                    .into_any_element()
                            } else {
                                let open_id = attachment.id.clone();
                                let selector = format!("draft-file-{}", attachment.id);
                                let thumb_selector = format!("draft-file-thumb-{}", attachment.id);
                                let name_selector = format!("draft-file-name-{}", attachment.id);
                                let size_selector = format!("draft-file-size-{}", attachment.id);
                                let kind = file_format_kind(&attachment.media_type, &attachment.name);
                                let display_name = attachment.name.clone();
                                let full_name = display_name.clone();
                                let size_label = attachment.display_size();
                                h_flex()
                                    .id(SharedString::from(format!("draft-file-{}", attachment.id)))
                                    .debug_selector(move || selector.clone())
                                    .group("request-attachment")
                                    .relative()
                                    .h(px(56.0))
                                    .w(px((str_display_units(&display_name) as f32 * 7.5 + 76.0).clamp(190.0, 400.0)))
                                    .max_w_full()
                                    .min_w_0()
                                    .items_center()
                                    .gap(px(10.0))
                                    .px(px(10.0))
                                    .rounded(px(12.0))
                                    .bg(c("f_expanded"))
                                    .border_1()
                                    .border_color(c("f_line"))
                                    .cursor_pointer()
                                    .tooltip(move |_, cx| cx.new(|_| AttachmentNameTip(full_name.clone())).into())
                                    .hover(|s| s.border_color(c("f_field")))
                                    .active(|s| s.opacity(ui::PRESS_OPACITY))
                                    .on_mouse_down(MouseButton::Left, |_, _, cx| {
                                        cx.stop_propagation()
                                    })
                                    .on_click(cx.listener(move |this, _, window, cx| {
                                        cx.stop_propagation();
                                        this.open_attachment_file(open_id.clone(), window, cx);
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
                                                    .text_ellipsis_middle()
                                                    .child(display_name),
                                            )
                                            .child(
                                                div()
                                                    .debug_selector(move || size_selector.clone())
                                                    .text_size(px(11.5))
                                                    .text_color(c("f_muted"))
                                                    .truncate()
                                                    .child(size_label),
                                            ),
                                    )
                                    .child(remove_button)
                                    .into_any_element()
                            }
                        }))
                        .children(pending.into_iter().map(|(token, preview, is_image, file_name, file_size)| {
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
                            if !is_image {
                                let name = file_name.unwrap_or_else(|| "file".to_owned());
                                let kind = file_format_kind("", &name);
                                let display_name = name.clone();
                                h_flex()
                                    .id(SharedString::from(format!("pending-file-{token}")))
                                    .group("request-attachment")
                                    .relative()
                                    .h(px(56.0))
                                    .w(px((str_display_units(&display_name) as f32 * 7.5 + 76.0).clamp(190.0, 400.0)))
                                    .max_w_full()
                                    .min_w_0()
                                    .items_center()
                                    .gap(px(10.0))
                                    .px(px(10.0))
                                    .rounded(px(12.0))
                                    .bg(c("f_expanded"))
                                    .border_1()
                                    .border_color(c("f_line"))
                                    .opacity(0.75)
                                    .tooltip(move |_, cx| cx.new(|_| AttachmentNameTip(name.clone())).into())
                                    .child(file_format_thumb(kind, None))
                                    .child(
                                        v_flex()
                                            .flex_1()
                                            .min_w_0()
                                            .gap(px(2.0))
                                            .child(
                                                div()
                                                    .text_size(px(13.0))
                                                    .font_weight(FontWeight::MEDIUM)
                                                    .text_color(c("f_text"))
                                                    .truncate()
                                                    .text_ellipsis_middle()
                                                    .child(display_name),
                                            )
                                            .child(
                                                div()
                                                    .text_size(px(11.5))
                                                    .text_color(c("f_muted"))
                                                    .truncate()
                                                    .child(board::format_bytes(file_size)),
                                            ),
                                    )
                                    .child(remove_pending)
                                    .into_any_element()
                            } else {
                                let side = 80.0;
                                let raw_name = file_name
                                    .as_deref()
                                    .filter(|s| !s.trim().is_empty())
                                    .unwrap_or("image.png");
                                let display_name = raw_name.to_owned();
                                let name_width = (str_display_units(raw_name) as f32 * 6.8 + 4.0).clamp(side, 320.0);
                                let full_name = display_name.clone();
                                let body = match preview {
                                    Some(preview) => img(preview)
                                        .w(px(side))
                                        .h(px(side))
                                        .object_fit(ObjectFit::Cover)
                                        .rounded(px(10.0))
                                        .into_any_element(),
                                    None => div().size(px(side)).into_any_element(),
                                };
                                v_flex()
                                    .w(px(name_width))
                                    .max_w_full()
                                    .min_w_0()
                                    .gap(px(4.0))
                                    .child(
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
                                            .child(remove_pending),
                                    )
                                    .child(
                                        div()
                                            .id(SharedString::from(format!("pending-image-name-{token}")))
                                            .w_full()
                                            .px(px(2.0))
                                            .text_size(px(11.5))
                                            .line_height(px(15.0))
                                            .text_color(c("f_muted"))
                                            .whitespace_nowrap()
                                            .truncate()
                                            .text_ellipsis_middle()
                                            .tooltip(move |_, cx| cx.new(|_| AttachmentNameTip(full_name.clone())).into())
                                            .child(display_name),
                                    )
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
            local: None,
            ids,
            sizes,
            index,
            path: None,
            failed: false,
            stage: Rc::default(),
        });
        // Keys go to the window while the viewer is up, not to the reply field.
        self.focus_viewer(window, cx);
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

    /// FEN-867: a preview or image takes the keys while it is up; remember
    /// what had them (the composer, usually) so closing gives them back.
    pub(super) fn focus_viewer(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if self.viewer_return.is_none() {
            self.viewer_return = window.focused(cx).filter(|handle| *handle != self.focus);
        }
        self.viewer_refocus = false;
        self.focus.focus(window, cx);
    }

    /// After the viewer closed: the keys go back to what had them before it
    /// opened, or to the composer. A focus the person moved meanwhile (a
    /// click elsewhere) is left alone.
    pub(super) fn restore_viewer_focus(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if self.image_viewer.is_some() || !std::mem::take(&mut self.viewer_refocus) { return; }
        let target = self.viewer_return.take().unwrap_or_else(|| self.main.input.read(cx).focus_handle(cx));
        if self.focus.is_focused(window) || window.focused(cx).is_none() { target.focus(window, cx); }
    }

    pub(super) fn close_image_viewer(&mut self, cx: &mut Context<Self>) {
        if let Some(viewer) = self.image_viewer.take() {
            self.viewer_refocus = true;
            if let Some(local) = &viewer.local { local.close(); }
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
        let has_image = path.is_some() || viewer.local.as_ref().is_some_and(|local| local.is_image());
        let has_document = viewer.local.as_ref().is_some_and(|local| local.is_document());
        let size = viewer.local.as_ref().map(|local| local.size).unwrap_or_else(|| viewer.sizes.get(index).copied().unwrap_or_default());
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
        let body = if let Some(local) = &viewer.local {
            local.view(window, cx)
        } else { match path {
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
        } };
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
                            if has_document || has_image && hits_image(stage.get(), size, event.position()) {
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
        attachment_display_name, classify_image_import_error, classify_import_error,
        collect_paste_paths, file_format_kind, file_url_path, hits_image, image_name_max_units,
        main_draft, paste_source_from_path, preview, truncate_middle_filename, FileFormatKind,
        PasteSource, FILE_THUMB_H, FILE_THUMB_W, MAX_FILE_BYTES,
    };
    use crate::app::{FennecWindow, Route};
    use crate::board::{format_bytes, Attachment, MainChannel, MainMessage, Project};
    use gpui::{bounds, point, px, size, TestAppContext};
    use std::collections::HashSet;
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

        let cases = [
            ("Fennec-Launch-Brief.docx", "", FileFormatKind::Document),
            ("notes.DOC", "", FileFormatKind::Document),
            ("memo.rtf", "text/rtf", FileFormatKind::Document),
            ("spec.pdf", "application/pdf", FileFormatKind::Pdf),
            ("report.PDF", "", FileFormatKind::Pdf),
            ("budget.xlsx", "", FileFormatKind::Spreadsheet),
            ("metrics.csv", "text/csv", FileFormatKind::Spreadsheet),
            ("deck.pptx", "", FileFormatKind::Presentation),
            ("slides.key", "", FileFormatKind::Presentation),
            ("logs.zip", "application/zip", FileFormatKind::Archive),
            ("release.tar.gz", "", FileFormatKind::Archive),
            ("theme.mp3", "", FileFormatKind::Audio),
            ("voice", "audio/aac", FileFormatKind::Audio),
            ("demo.mp4", "", FileFormatKind::Video),
            ("clip", "video/quicktime", FileFormatKind::Video),
            ("main.rs", "", FileFormatKind::CodeText),
            ("server.log", "text/plain", FileFormatKind::CodeText),
            ("payload", "application/json", FileFormatKind::CodeText),
            ("mystery.bin", "application/octet-stream", FileFormatKind::Other),
            ("README", "", FileFormatKind::Other),
        ];
        for (name, media, expected) in cases {
            assert_eq!(
                file_format_kind(media, name),
                expected,
                "name={name} media={media}"
            );
        }

        // Every format category has its own distinct flat SVG glyph and slug.
        let all = [
            FileFormatKind::Document,
            FileFormatKind::Pdf,
            FileFormatKind::Spreadsheet,
            FileFormatKind::Presentation,
            FileFormatKind::Archive,
            FileFormatKind::Audio,
            FileFormatKind::Video,
            FileFormatKind::CodeText,
            FileFormatKind::Other,
        ];
        let glyphs: HashSet<&str> = all.iter().map(|k| k.glyph_icon()).collect();
        let slugs: HashSet<&str> = all.iter().map(|k| k.slug()).collect();
        assert_eq!(glyphs.len(), all.len());
        assert_eq!(slugs.len(), all.len());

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
    fn middle_ellipsis_preserves_extension_for_long_filenames() {
        assert_eq!(
            truncate_middle_filename("Fennec-Launch-Brief.docx", 26),
            "Fennec-Launch-Brief.docx"
        );
        let long_docx = truncate_middle_filename("Fennec-Launch-Brief-2026-Final-Draft.docx", 24);
        assert!(long_docx.ends_with(".docx"), "got {long_docx}");
        assert!(long_docx.contains('…'), "got {long_docx}");
        assert!(long_docx.starts_with("Fennec-"), "got {long_docx}");

        // Wide (CJK) characters count as 2 display units; extension stays intact.
        let wide_name = format!("{}.mp3", "\u{4e2d}".repeat(16));
        let long_cjk = truncate_middle_filename(&wide_name, 22);
        assert!(long_cjk.ends_with(".mp3"), "got {long_cjk}");
        assert!(long_cjk.contains('…'), "got {long_cjk}");

        let no_ext = truncate_middle_filename("Dockerfile-production-release-artifact", 20);
        assert!(no_ext.contains('…'), "got {no_ext}");
        assert!(no_ext.starts_with("Dockerfile"), "got {no_ext}");

        let dotfile = truncate_middle_filename(".gitignore", 20);
        assert_eq!(dotfile, ".gitignore");
    }

    #[gpui::test]
    fn files_dropped_anywhere_in_channel_reach_the_same_draft(cx: &mut TestAppContext) {
        cx.update(gpui_base::init);
        let (app, cx) = cx.add_window_view(|window, cx| {
            let (_, receive) = async_channel::unbounded();
            let mut app = FennecWindow::build(receive, window, cx, false);
            app.board_scope = None;
            app.projects = vec![Project {
                id: "fennec".into(), name: "Fennec".into(), key: "FEN".into(),
                ..Default::default()
            }];
            app.route = Some(Route::Project("fennec".into()));
            app.main.switch_channel(main_draft("fennec"), window, cx);
            app.main.project = Some("fennec".into());
            app.main.polling = Some("fennec".into());
            app.show_main(MainChannel::default(), false, cx);
            app
        });
        cx.simulate_resize(size(px(1200.0), px(800.0)));
        cx.run_until_parked();
        let zone = cx.debug_bounds("main-drop-zone").unwrap();
        let composer = cx.debug_bounds("main-composer-box").unwrap();
        let positions = [
            point(zone.left() + px(30.0), zone.top() + px(30.0)),
            zone.center(),
            composer.center(),
        ];
        for position in positions {
            app.update(cx, |app, _| app.request_images.errors.clear());
            cx.simulate_event(gpui::FileDropEvent::Entered {
                position,
                paths: gpui::ExternalPaths([PathBuf::from("/fen614-missing-file.pdf")].into_iter().collect()),
            });
            cx.run_until_parked();
            cx.simulate_event(gpui::FileDropEvent::Submit { position });
            cx.run_until_parked();
            app.read_with(cx, |app, _| {
                assert_eq!(app.request_images.errors.get(&main_draft("fennec")), Some(&"attachment_not_found"));
                assert_eq!(app.request_images.errors.len(), 1);
            });
        }
    }

    #[gpui::test]
    fn file_attachment_cards_layout_in_composer_and_channel(cx: &mut TestAppContext) {
        cx.update(gpui_base::init);
        const DRAFT_ID: &str = "draftdocx1";
        const SENT_ID: &str = "sentpdf1";
        let (app, cx) = cx.add_window_view(|window, cx| {
            let (_, receive) = async_channel::unbounded();
            let mut app = FennecWindow::build(receive, window, cx, false);
            app.board_scope = None;
            app.projects = vec![Project {
                id: "fennec".into(),
                name: "Fennec".into(),
                key: "FEN".into(),
                ..Default::default()
            }];
            app.route = Some(Route::Project("fennec".into()));
            app.main.switch_channel(main_draft("fennec"), window, cx);
            app.main.project = Some("fennec".into());
            app.main.polling = Some("fennec".into());
            let channel = MainChannel {
                messages: vec![MainMessage {
                    id: 1,
                    author: "jordanlee".into(),
                    body: "See attached spec".into(),
                    at: "2026-12-02T05:50:00Z".into(),
                    attachments: vec![Attachment {
                        id: SENT_ID.into(),
                        name: "Q4-Architecture-Review-Final.pdf".into(),
                        media_type: "application/pdf".into(),
                        size: 245_760,
                        ..Default::default()
                    }],
                    ..Default::default()
                }],
                handled: Some(1),
                next: 2,
                ..Default::default()
            };
            app.show_main(channel, false, cx);
            app.request_images.by_project.insert(
                main_draft("fennec"),
                vec![Attachment {
                    id: DRAFT_ID.into(),
                    name: "Fennec-Launch-Brief.docx".into(),
                    media_type: "application/vnd.openxmlformats-officedocument.wordprocessingml.document".into(),
                    size: 678_912,
                    ..Default::default()
                }],
            );
            app
        });
        let _ = app;
        cx.simulate_resize(size(px(1200.0), px(800.0)));
        cx.run_until_parked();

        // Draft file card sits inside the composer, above the text input row.
        let composer = cx.debug_bounds("main-composer-box").unwrap();
        let input = cx.debug_bounds("main-input").unwrap();
        let draft_card = cx.debug_bounds("draft-file-draftdocx1").unwrap();
        let draft_thumb = cx.debug_bounds("draft-file-thumb-draftdocx1").unwrap();
        let draft_name = cx.debug_bounds("draft-file-name-draftdocx1").unwrap();
        let draft_size = cx.debug_bounds("draft-file-size-draftdocx1").unwrap();

        assert!(draft_card.top() >= composer.top());
        assert!(draft_card.bottom() <= input.top());
        assert_eq!(draft_thumb.size.width, px(FILE_THUMB_W));
        assert_eq!(draft_thumb.size.height, px(FILE_THUMB_H));
        assert!(draft_thumb.right() < draft_name.left());
        assert!(draft_thumb.right() < draft_size.left());
        assert!(draft_name.bottom() <= draft_size.top());
        assert!(draft_size.bottom() <= draft_card.bottom());

        // Sent channel file card uses the same left-thumbnail, two-line layout.
        let chat_card = cx.debug_bounds("chat-file-sentpdf1").unwrap();
        let chat_thumb = cx.debug_bounds("chat-file-thumb-sentpdf1").unwrap();
        let chat_name = cx.debug_bounds("chat-file-name-sentpdf1").unwrap();
        let chat_size = cx.debug_bounds("chat-file-size-sentpdf1").unwrap();

        assert_eq!(chat_thumb.size.width, px(FILE_THUMB_W));
        assert_eq!(chat_thumb.size.height, px(FILE_THUMB_H));
        assert!(chat_thumb.right() < chat_name.left());
        assert!(chat_thumb.right() < chat_size.left());
        assert!(chat_name.bottom() <= chat_size.top());
        assert!(chat_size.bottom() <= chat_card.bottom());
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

        for extension in ["heic", "HEIC", "heif", "HEIF"] {
            let photo = dir.join(format!("photo.{extension}"));
            std::fs::copy(&big, &photo).unwrap();
            assert!(matches!(paste_source_from_path(photo), Ok(PasteSource::ImageFile(_))));
        }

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
        assert_eq!(classify_import_error("board scope not loaded"), "attachment_disconnected");
        assert_eq!(classify_import_error("something else"), "attachment_error");

        // FEN-611: a pasted screenshot while the app is reconnecting doesn't
        // ask for "a PNG or JPEG up to 8 MB".
        assert_eq!(classify_image_import_error("Fennec isn't running"), "attachment_disconnected");
        assert_eq!(classify_image_import_error("No permission to read this file"), "attachment_permission");
        assert_eq!(classify_image_import_error("image is too large"), "image_unreadable");
        assert_eq!(classify_image_import_error("invalid image dimensions"), "image_unreadable");
        assert_eq!(classify_image_import_error("clipboard image dimensions are too large"), "image_unreadable");
        assert_eq!(classify_image_import_error("The image format could not be determined"), "image_unreadable");
        assert_eq!(classify_image_import_error("unexpected EOF"), "image_unreadable");

        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn image_display_name_falls_back_to_default_and_truncates() {
        let named = Attachment {
            id: "a".into(),
            name: "dashboard-before.png".into(),
            media_type: "image/png".into(),
            width: 800,
            height: 600,
            ..Default::default()
        };
        assert_eq!(attachment_display_name(&named), "dashboard-before.png");

        let unnamed_webp = Attachment {
            id: "b".into(),
            name: "   ".into(),
            media_type: "image/webp".into(),
            width: 800,
            height: 600,
            ..Default::default()
        };
        assert_eq!(attachment_display_name(&unnamed_webp), "image.webp");

        let unnamed_jpg = Attachment {
            id: "c".into(),
            name: "".into(),
            media_type: "image/jpeg".into(),
            width: 800,
            height: 600,
            ..Default::default()
        };
        assert_eq!(attachment_display_name(&unnamed_jpg), "image.jpg");

        let truncated = truncate_middle_filename(
            "dashboard-screenshot-comparison-before.png",
            image_name_max_units(120.0),
        );
        assert!(truncated.ends_with(".png"), "got {truncated}");
        assert!(truncated.contains('…'), "got {truncated}");
    }

    #[gpui::test]
    fn image_thumbnails_show_filenames_in_composer_and_channel(cx: &mut TestAppContext) {
        cx.update(gpui_base::init);
        let (app, cx) = cx.add_window_view(|window, cx| {
            let (_, receive) = async_channel::unbounded();
            let mut app = FennecWindow::build(receive, window, cx, false);
            app.board_scope = None;
            app.projects = vec![Project {
                id: "fennec".into(),
                name: "Fennec".into(),
                key: "FEN".into(),
                ..Default::default()
            }];
            app.route = Some(Route::Project("fennec".into()));
            app.main.switch_channel(main_draft("fennec"), window, cx);
            app.main.project = Some("fennec".into());
            app.main.polling = Some("fennec".into());
            let channel = MainChannel {
                messages: vec![MainMessage {
                    id: 1,
                    author: "jordanlee".into(),
                    body: "Compare these two".into(),
                    at: "2026-12-05T05:56:00+08:00".into(),
                    attachments: vec![
                        Attachment {
                            id: "img1".into(),
                            name: "dashboard-v1-before.png".into(),
                            media_type: "image/png".into(),
                            width: 1200,
                            height: 800,
                            ..Default::default()
                        },
                        Attachment {
                            id: "img2".into(),
                            name: "dashboard-v1-after.png".into(),
                            media_type: "image/png".into(),
                            width: 1200,
                            height: 800,
                            ..Default::default()
                        },
                    ],
                    ..Default::default()
                }],
                handled: Some(1),
                next: 2,
                ..Default::default()
            };
            app.show_main(channel, false, cx);
            app.request_images.by_project.insert(
                main_draft("fennec"),
                vec![Attachment {
                    id: "draftimg1".into(),
                    name: "composer-shot.png".into(),
                    media_type: "image/png".into(),
                    width: 800,
                    height: 600,
                    ..Default::default()
                }],
            );
            app
        });
        let _ = app;
        cx.simulate_resize(size(px(1200.0), px(800.0)));
        cx.run_until_parked();

        // Channel 2-image grid tiles keep 120x120 size with filename below each tile.
        for (thumb, name) in [
            ("chat-image-img1", "chat-image-name-img1"),
            ("chat-image-img2", "chat-image-name-img2"),
        ] {
            let thumb = cx.debug_bounds(thumb).unwrap();
            let name = cx.debug_bounds(name).unwrap();
            assert_eq!(thumb.size.width, px(120.0));
            assert_eq!(thumb.size.height, px(120.0));
            assert!(name.top() >= thumb.bottom());
            assert_eq!(name.size.width, thumb.size.width);
        }

        // Composer draft image keeps 80x80 size with filename below it; the
        // name may use more width than the tile, up to 320px (FEN-1083).
        let draft_thumb = cx.debug_bounds("draft-image-draftimg1").unwrap();
        let draft_name = cx.debug_bounds("draft-image-name-draftimg1").unwrap();
        assert_eq!(draft_thumb.size.width, px(80.0));
        assert_eq!(draft_thumb.size.height, px(80.0));
        assert!(draft_name.top() >= draft_thumb.bottom());
        assert!(draft_name.size.width > draft_thumb.size.width, "composer-shot.png is wider than the tile");
        assert!(draft_name.size.width <= px(320.0));
    }
}
