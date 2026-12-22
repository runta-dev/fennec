//! Codex artifact links are a presentation layer over the terminal. The VT
//! retains the original URL for selection, search, copy and terminal reflow.
use crate::i18n::t;
use crate::sessions::Session;
use crate::terminal::{TerminalEvent, TerminalView};
use crate::ui::{self, c};
use crate::vt::{self, LinkHit, Vt};
use base64::Engine as _;
use gpui::prelude::FluentBuilder as _;
use gpui::*;
use gpui_base::{h_flex, v_flex};
use serde_json::{Value, json};
use std::cell::RefCell;
use std::collections::{HashMap, HashSet};
use std::ops::Range;
use std::path::Path;
use std::rc::Rc;
use std::sync::Arc;
use std::time::{Duration, Instant};

const PREFIX: &str = "sandbox:/";

fn link_range(text: &str, at: usize, scan: vt::LinkScan) -> Option<Range<usize>> {
    if !text.get(at..)?.starts_with(PREFIX)
        || text[..at].ends_with(|c: char| c.is_ascii_alphanumeric() || "_/=:".contains(c))
    {
        return None;
    }
    let mut depth = 0;
    let mut end = at;
    for ch in text[at..].chars() {
        if ch.is_whitespace() || ch.is_control() || "<>\"`[]{}|，。；！？、）】》".contains(ch)
        {
            break;
        }
        match ch {
            '(' => depth += 1,
            ')' if depth == 0 => break,
            ')' => depth -= 1,
            _ => {}
        }
        end += ch.len_utf8();
    }
    let uri = text[at..end].trim_end_matches(['.', ',', ';', ':', '!', '\'']);
    // The terminal also tries joining lines that a program broke near the
    // right edge. Don't consume a separate URL printed on the following line.
    if scan == vt::LinkScan::Joined && (uri.contains("://") || uri[PREFIX.len()..].contains(PREFIX))
    {
        return None;
    }
    Some(at..at + uri.len())
}

fn artifact_path(uri: &str, session: &str) -> Option<String> {
    let raw = uri.strip_prefix("sandbox:")?.split(['?', '#']).next()?;
    let path = percent_encoding::percent_decode_str(raw)
        .decode_utf8()
        .ok()?;
    if path.len() > 4096
        || path.contains(|ch: char| {
            ch.is_control()
                || matches!(ch, '\\' | '\u{202a}'..='\u{202e}' | '\u{2066}'..='\u{2069}')
        })
    {
        return None;
    }
    let relative = path.strip_prefix("/mnt/data/").or_else(|| {
        let (_, tail) = path.strip_prefix('/')?.split_once("/.fen/")?;
        tail.strip_prefix(session)?.strip_prefix('/')
    })?;
    if relative
        .split('/')
        .any(|part| matches!(part, "" | "." | ".."))
    {
        return None;
    }
    Some(path.into_owned())
}

struct Source {
    session: String,
    runtime: String,
    call: fn(&str, Value) -> anyhow::Result<Value>,
    open: fn(&Value) -> Result<(), &'static str>,
}

#[derive(Clone)]
struct File {
    source: Rc<Source>,
    path: String,
}

impl File {
    fn name(&self) -> &str {
        self.path.rsplit('/').next().unwrap_or_default()
    }

    // Both operations use the same immutable preview cache. Only an explicit
    // click promotes a background download and hands it to the local OS.
    async fn fetch(&self, open: bool, cx: &mut AsyncApp) -> Result<Value, &'static str> {
        let call = self.source.call;
        let request = json!({"session":self.source.session, "runtime_id":self.source.runtime,
            "path":self.path, "thumbnail":!open});
        let resolved = cx
            .background_spawn(async move { call("preview.sandbox", request) })
            .await
            .map_err(|_| "sandbox_unavailable")?;
        if resolved["too_large"] == true {
            return Err("sandbox_too_large");
        }
        let metadata = &resolved["metadata"];
        let reference = metadata["ref"].as_str().ok_or("sandbox_unavailable")?;
        if metadata["name"] != self.name() {
            return Err("sandbox_unavailable");
        }
        let quick_look = metadata["kind"] == "web"
            || metadata["kind"] == "video"
            || metadata["mime"] == "application/pdf";
        if !open && (!quick_look || metadata["size"].as_u64().unwrap_or_default() > 8 << 20) {
            return Ok(resolved);
        }
        let start = Instant::now();
        let mut delay = Duration::from_millis(100);
        loop {
            let request = json!({"session":self.source.session, "runtime_id":self.source.runtime, "ref":reference,
                "foreground":open, "thumbnail":!open});
            let state = cx
                .background_spawn(async move { call("preview.cache", request) })
                .await
                .map_err(|_| "sandbox_unavailable")?;
            if state["ready"] == true {
                if state["metadata"]["ref"] != reference || state["metadata"]["name"] != self.name()
                {
                    return Err("sandbox_unavailable");
                }
                return if !open && state["thumbnail"].is_null() {
                    Ok(resolved)
                } else {
                    Ok(state)
                };
            }
            if state["failed"] == true
                || start.elapsed() > Duration::from_secs(if open { 600 } else { 45 })
            {
                return if open {
                    Err("sandbox_unavailable")
                } else {
                    Ok(resolved)
                };
            }
            cx.background_executor().timer(delay).await;
            delay = (delay * 2).min(Duration::from_millis(750));
        }
    }
}

// A click may open documents, but must not execute a program named by
// terminal output. Show other file types in Finder instead.
fn open_cached(state: &Value) -> Result<(), &'static str> {
    let path = Path::new(state["path"].as_str().ok_or("sandbox_unavailable")?);
    if !path.is_absolute() || !path.is_file() {
        return Err("sandbox_unavailable");
    }
    let ext = path
        .extension()
        .unwrap_or_default()
        .to_string_lossy()
        .to_ascii_lowercase();
    let document = matches!(
        ext.as_str(),
        "html"
            | "htm"
            | "pdf"
            | "txt"
            | "md"
            | "json"
            | "csv"
            | "tsv"
            | "rtf"
            | "doc"
            | "docx"
            | "xls"
            | "xlsx"
            | "ppt"
            | "pptx"
            | "pages"
            | "numbers"
            | "key"
            | "png"
            | "jpg"
            | "jpeg"
            | "webp"
            | "heic"
            | "gif"
            | "bmp"
            | "tif"
            | "tiff"
            | "svg"
            | "mp3"
            | "mp4"
            | "wav"
            | "m4a"
            | "mov"
            | "webm"
            | "zip"
    );
    #[cfg(target_os = "macos")]
    {
        let mut open = std::process::Command::new("/usr/bin/open");
        if !document {
            let text = state["metadata"]["mime"]
                .as_str()
                .is_some_and(|m| m.starts_with("text/"));
            open.arg(if text { "-t" } else { "-R" });
        }
        if open.arg(path).status().is_ok_and(|s| s.success()) {
            return Ok(());
        }
    }
    #[cfg(not(target_os = "macos"))]
    if document {
        crate::links::open(&crate::links::Target::File(path.to_owned()));
        return Ok(());
    }
    Err("sandbox_open_failed")
}

struct Tooltip {
    name: String,
    image: Option<Arc<Image>>,
    text: String,
    detail: String,
    _load: Task<()>,
}

impl Tooltip {
    fn new(file: File, cx: &mut Context<Self>) -> Self {
        let name = file.name().to_owned();
        let load = cx.spawn(async move |this, cx| {
            let result = file.fetch(false, cx).await;
            let _ = this.update(cx, |this, cx| {
                match result {
                    Ok(state) => {
                        this.image = state["thumbnail"]
                            .as_str()
                            .and_then(|s| base64::engine::general_purpose::STANDARD.decode(s).ok())
                            .map(|bytes| Arc::new(Image::from_bytes(ImageFormat::Webp, bytes)));
                        this.text = state["text"]
                            .as_str()
                            .unwrap_or_default()
                            .lines()
                            .take(7)
                            .collect::<Vec<_>>()
                            .join("\n");
                        let bytes = state["metadata"]["size"].as_u64().unwrap_or_default();
                        let size = if bytes >= 1 << 20 {
                            format!("{:.1} MB", bytes as f64 / 1048576.0)
                        } else if bytes >= 1024 {
                            format!("{:.1} KB", bytes as f64 / 1024.0)
                        } else {
                            format!("{bytes} B")
                        };
                        this.detail = format!("{size}  ·  {}", t("sandbox_open"));
                    }
                    Err(key) => this.detail = t(key),
                }
                cx.notify();
            });
        });
        Self {
            name,
            image: None,
            text: String::new(),
            detail: t("loading"),
            _load: load,
        }
    }
}

impl Render for Tooltip {
    fn render(&mut self, _: &mut Window, _: &mut Context<Self>) -> impl IntoElement {
        v_flex()
            .w(px(320.))
            .p(px(10.))
            .gap(px(7.))
            .rounded(px(ui::CONTROL_RADIUS))
            .bg(c("f_card"))
            .border_1()
            .border_color(c("f_field"))
            .text_color(c("f_text"))
            .text_size(px(13.))
            .child(
                h_flex()
                    .gap(px(6.))
                    .child(ui::icon("file", 15., c("f_muted")))
                    .child(
                        div()
                            .min_w_0()
                            .truncate()
                            .font_weight(FontWeight::MEDIUM)
                            .child(self.name.clone()),
                    ),
            )
            .when_some(self.image.clone(), |d, image| {
                d.child(
                    img(image)
                        .w_full()
                        .h(px(178.))
                        .object_fit(ObjectFit::Contain),
                )
            })
            .when(self.image.is_none() && !self.text.is_empty(), |d| {
                d.child(
                    div()
                        .w_full()
                        .max_h(px(130.))
                        .overflow_hidden()
                        .text_size(px(12.))
                        .child(self.text.clone()),
                )
            })
            .child(
                div()
                    .text_size(px(11.5))
                    .text_color(c("f_muted"))
                    .child(self.detail.clone()),
            )
    }
}

struct Row {
    source: Rc<Vec<vt::Cell>>,
    candidates: Vec<u16>,
    masked: Option<(Vec<(u16, u16)>, Rc<Vec<vt::Cell>>)>,
}

impl Row {
    fn new(source: &Rc<Vec<vt::Cell>>) -> Self {
        // Only inspect a changed row. Ask the VT for the full hit so that
        // wrapped lines, wide cells and OSC 8 destinations stay authoritative.
        let mut candidates = Vec::new();
        for (x, cell) in source.iter().enumerate() {
            let underlined =
                cell.underline.is_some() && (x == 0 || source[x - 1].underline.is_none());
            let starts = cell.text == "s"
                && source[x..]
                    .iter()
                    .zip(PREFIX.bytes())
                    .all(|(cell, b)| cell.text.as_bytes() == [b]);
            if starts || underlined {
                candidates.push(x as u16);
            }
        }
        Self {
            source: source.clone(),
            candidates,
            masked: None,
        }
    }

    // The terminal reuses shaped glyphs by row identity. Keep that property
    // when the only movement on screen is a cursor or a spinner elsewhere.
    fn mask(&mut self, spans: Vec<(u16, u16)>) -> Rc<Vec<vt::Cell>> {
        if let Some((previous, cells)) = &self.masked
            && *previous == spans
        {
            return cells.clone();
        }
        let mut cells = self.source.as_ref().clone();
        for &(start, end) in &spans {
            for c in &mut cells[start as usize..=end as usize] {
                c.text.clear();
                c.underline = None;
                c.strike = false;
                c.wide = false;
            }
        }
        let cells = Rc::new(cells);
        self.masked = Some((spans, cells.clone()));
        cells
    }
}

pub(crate) struct Pane {
    source: Rc<Source>,
    rows: Vec<Row>,
    hits: Vec<LinkHit>,
    opening: Rc<RefCell<HashSet<String>>>,
}

impl Pane {
    pub fn new(session: &Session) -> Rc<RefCell<Self>> {
        Self::with_source(Source {
            session: session.name.clone(),
            runtime: session.runtime_id.clone(),
            call: crate::control::call,
            open: open_cached,
        })
    }

    fn with_source(source: Source) -> Rc<RefCell<Self>> {
        Rc::new(RefCell::new(Self {
            source: Rc::new(source),
            rows: Vec::new(),
            hits: Vec::new(),
            opening: Rc::default(),
        }))
    }

    fn scan(&mut self, vt: &Vt, frame: &vt::Frame) {
        let mut changed = self.rows.len() != frame.rows.len();
        self.rows.truncate(frame.rows.len());
        for (y, cells) in frame.rows.iter().enumerate() {
            if let Some(row) = self.rows.get_mut(y) {
                if Rc::ptr_eq(&row.source, cells) {
                    continue;
                }
                *row = Row::new(cells);
            } else {
                self.rows.push(Row::new(cells));
            }
            changed = true;
        }
        if !changed {
            return;
        }
        self.hits.clear();
        for (y, row) in self.rows.iter().enumerate() {
            for &x in &row.candidates {
                let Some(mut hit) = vt.link_at(x, y as u16, link_range) else {
                    continue;
                };
                let Some(path) = artifact_path(&hit.target, &self.source.session) else {
                    continue;
                };
                hit.target = path;
                // Codex prints "label (sandbox:/...)". Hide just its paired
                // delimiters so the closing parenthesis doesn't float away.
                if let (Some(&(y0, a, _)), Some(&(y1, _, b))) =
                    (hit.spans.first(), hit.spans.last())
                    && a > 0
                    && self.rows[y0 as usize].source[a as usize - 1].text == "("
                    && self.rows[y1 as usize]
                        .source
                        .get(b as usize + 1)
                        .is_some_and(|c| c.text == ")")
                {
                    hit.spans.first_mut().unwrap().1 -= 1;
                    hit.spans.last_mut().unwrap().2 += 1;
                }
                if !self.hits.contains(&hit) {
                    self.hits.push(hit);
                }
            }
        }
    }

    pub fn prepaint(
        &mut self,
        vt: &Vt,
        frame: &mut vt::Frame,
        origin: Point<Pixels>,
        cell: Size<Pixels>,
        view: WeakEntity<TerminalView>,
        window: &mut Window,
        cx: &mut App,
    ) -> Vec<AnyElement> {
        let mut elements = Vec::new();
        // During synchronized output the visible frame can still be the old
        // size while link_at already sees the program's new grid.
        if vt.render_hold_deadline().is_some() {
            if self.rows.len() != frame.rows.len()
                || self
                    .rows
                    .iter()
                    .zip(&frame.rows)
                    .any(|(row, cells)| !Rc::ptr_eq(&row.source, cells))
            {
                return elements;
            }
        } else {
            self.scan(vt, frame);
        }
        if self.hits.is_empty() || vt.selection_positions().is_some() {
            return elements;
        }
        let mut masks: HashMap<u16, Vec<(u16, u16)>> = HashMap::new();
        for hit in &self.hits {
            if hit.spans.iter().any(|&(y, a, b)| {
                frame
                    .cursor
                    .is_some_and(|cur| cur.y == y && (a..=b).contains(&cur.x))
                    || frame
                        .search_spans
                        .iter()
                        .any(|s| s.row == y && s.end >= a && s.start <= b)
            }) {
                continue;
            }
            let Some(&(y, a, b)) = hit.spans.iter().max_by_key(|&&(_, a, b)| b - a) else {
                continue;
            };
            // Blank only the rendered copy. All other text keeps its terminal
            // coordinates, including any punctuation or another link to the right.
            for &(row, start, end) in &hit.spans {
                masks.entry(row).or_default().push((start, end));
            }
            let file = File {
                source: self.source.clone(),
                path: hit.target.clone(),
            };
            let anchor = origin + point(cell.width * a as f32, cell.height * y as f32);
            let width = cell.width * (b - a + 1) as f32;
            let mut chip = self
                .chip(file, y, a, cell.height, width, view.clone())
                .into_any_element();
            chip.prepaint_as_root(
                anchor,
                size(
                    AvailableSpace::MaxContent,
                    AvailableSpace::Definite(cell.height),
                ),
                window,
                cx,
            );
            elements.push(chip);
        }
        for (row, spans) in masks {
            frame.rows[row as usize] = self.rows[row as usize].mask(spans);
        }
        elements
    }

    fn chip(
        &self,
        file: File,
        row: u16,
        col: u16,
        height: Pixels,
        width: Pixels,
        view: WeakEntity<TerminalView>,
    ) -> Stateful<Div> {
        let tip = file.clone();
        let opening = self.opening.clone();
        let busy = opening.borrow().contains(&file.path);
        let color = if crate::settings::get().dark {
            rgb(0x9dbded).into()
        } else {
            c("accent")
        };
        let icon = if busy {
            ui::activity_spinner("file-opening")
        } else {
            ui::icon("file", 14., color).into_any_element()
        };
        h_flex()
            .id(SharedString::from(format!(
                "artifact-{row}-{col}-{}",
                file.path
            )))
            .debug_selector(|| "sandbox-file".into())
            .max_w(width)
            .h(height)
            .px(px(4.))
            .gap(px(4.))
            .overflow_hidden()
            .rounded(px(4.))
            .bg(color.opacity(0.09))
            .hover(move |s| s.bg(color.opacity(0.17)))
            .active(move |s| s.bg(color.opacity(0.23)))
            .cursor_pointer()
            .text_size(px(
                crate::settings::font_size().min(f32::from(height) * 0.76)
            ))
            .text_color(color)
            .font_weight(FontWeight::MEDIUM)
            .child(icon)
            .child(div().min_w_0().truncate().child(file.name().to_owned()))
            .tooltip(move |_, cx| cx.new(|cx| Tooltip::new(tip.clone(), cx)).into())
            .tooltip_show_delay(Duration::from_millis(350))
            .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
            .on_click(move |_, _, cx| {
                cx.stop_propagation();
                if !opening.borrow_mut().insert(file.path.clone()) {
                    return;
                }
                let _ = view.update(cx, |_, cx| cx.notify());
                let (file, opening, view) = (file.clone(), opening.clone(), view.clone());
                cx.spawn(async move |cx| {
                    let result = match file.fetch(true, cx).await {
                        Ok(state) => {
                            let open = file.source.open;
                            cx.background_spawn(async move { open(&state) }).await
                        }
                        Err(key) => Err(key),
                    };
                    opening.borrow_mut().remove(&file.path);
                    let _ = view.update(cx, |_, cx| {
                        if let Err(key) = result {
                            cx.emit(TerminalEvent::Notice {
                                title: file.name().to_owned(),
                                body: t(key),
                            });
                        }
                        cx.notify();
                    });
                })
                .detach();
            })
    }
}

#[cfg(test)]
mod tests {
    use super::{Pane, Source, Vt, artifact_path};
    use crate::terminal::TerminalView;
    use gpui::{Modifiers, MouseButton, point, px};
    use serde_json::json;
    use std::sync::atomic::{AtomicUsize, Ordering::SeqCst};
    use std::time::Duration;

    #[test]
    fn sandbox_links_follow_the_grid_and_preserve_copy() {
        let mut vt = Vt::new(28, 8);
        let text = "Open (sandbox:/mnt/data/report%20%231.html)\r\nsandbox:/mnt/data/\u{56fe}.png\r\nhttps://example.com/a.png";
        vt.write(text.as_bytes());
        let pane = Pane::with_source(Source {
            session: "amber-cedar".into(),
            runtime: String::new(),
            call: |_, _| unreachable!(),
            open: |_| unreachable!(),
        });
        let frame = vt.frame();
        let mut pane = pane.borrow_mut();
        pane.scan(&vt, &frame);
        assert_eq!(pane.hits.len(), 2, "{:?}", pane.hits);
        assert_eq!(pane.hits[0].target, "/mnt/data/report #1.html");
        assert_eq!(pane.hits[0].spans.len(), 2);
        assert_eq!(pane.hits[0].spans[0].1, 5);
        assert_eq!(pane.hits[1].target, "/mnt/data/\u{56fe}.png");
        vt.select_all();
        assert!(
            vt.selection_text()
                .unwrap()
                .contains("sandbox:/mnt/data/report%20%231.html")
        );
        vt.clear_selection();
        vt.write(b"\x1b[2J\x1b[H\x1b]8;;sandbox:/mnt/data/plot.pdf\x1b\\\x1b[4mreport\x1b[0m\x1b]8;;\x1b\\");
        let frame = vt.frame();
        pane.scan(&vt, &frame);
        assert_eq!(pane.hits.len(), 1);
        assert_eq!(pane.hits[0].target, "/mnt/data/plot.pdf");
        let mut vt = Vt::new(80, 3);
        vt.write(b"sandbox:/mnt/data/a.png, then sandbox:/mnt/data/b.pdf.");
        let frame = vt.frame();
        pane.scan(&vt, &frame);
        assert_eq!(pane.hits.len(), 2);
        let spans: Vec<_> = pane
            .hits
            .iter()
            .map(|h| {
                let (_, a, b) = h.spans[0];
                (a, b)
            })
            .collect();
        let masked = pane.rows[0].mask(spans.clone());
        assert_eq!(
            masked.iter().map(|c| c.text.as_str()).collect::<String>(),
            ", then ."
        );
        assert!(std::rc::Rc::ptr_eq(&masked, &pane.rows[0].mask(spans)));
        assert_eq!(frame.rows[0][0].text, "s");
        for uri in [
            "sandbox:/etc/passwd",
            "sandbox:/mnt/data/%2e%2e/a",
            "sandbox:/mnt/data/%00.png",
            "sandbox:/mnt/data/%E2%80%AEcod.exe",
            "sandbox:/root/.fen/other-session/a",
            "sandbox://host/mnt/data/test.txt",
        ] {
            assert!(artifact_path(uri, "amber-cedar").is_none(), "{uri}");
        }
    }

    #[gpui::test]
    fn hovering_a_large_image_decodes_only_the_webp_thumbnail(cx: &mut gpui::TestAppContext) {
        use base64::Engine as _;
        use gpui::AppContext as _;
        let file = super::File {
            path: "/mnt/data/large.png".into(),
            source: std::rc::Rc::new(Source {
                session: "amber-cedar".into(),
                runtime: "test-runtime".into(),
                call: |method, request| {
                    assert_eq!(method, "preview.sandbox");
                    assert_eq!(request["thumbnail"], true);
                    let mut bytes = std::io::Cursor::new(Vec::new());
                    image::DynamicImage::new_rgba8(2, 1)
                        .write_to(&mut bytes, image::ImageFormat::WebP)?;
                    let thumbnail =
                        base64::engine::general_purpose::STANDARD.encode(bytes.into_inner());
                    Ok(
                        json!({"metadata":{"ref":"large", "name":"large.png", "kind":"image",
                        "size":15000000}, "thumbnail":thumbnail}),
                    )
                },
                open: |_| unreachable!(),
            }),
        };
        let tip = cx.new(|cx| super::Tooltip::new(file, cx));
        cx.run_until_parked();
        tip.read_with(cx, |tip, _| {
            let image = tip.image.as_ref().expect("missing thumbnail");
            assert_eq!(image.format, gpui::ImageFormat::Webp);
            let decoded = image::load_from_memory(&image.bytes).unwrap();
            assert_eq!((decoded.width(), decoded.height()), (2, 1));
        });
    }

    #[gpui::test]
    fn sandbox_artifact_previews_on_hover_and_opens_on_plain_click(cx: &mut gpui::TestAppContext) {
        static PREVIEWS: AtomicUsize = AtomicUsize::new(0);
        static OPENED: AtomicUsize = AtomicUsize::new(0);
        PREVIEWS.store(0, SeqCst);
        OPENED.store(0, SeqCst);
        let pane = Pane::with_source(Source {
            session: "amber-cedar".into(),
            runtime: "test-runtime".into(),
            call: |method, request| {
                assert_eq!(request["session"], "amber-cedar");
                assert_eq!(request["runtime_id"], "test-runtime");
                let metadata =
                    json!({"ref":"report", "name":"new-session.html", "kind":"web", "size":5607});
                match method {
                    "preview.sandbox" => {
                        assert_eq!(request["path"], "/mnt/data/new-session.html");
                        Ok(json!({"metadata":metadata, "text":"New session"}))
                    }
                    "preview.cache" => {
                        assert_eq!(request["ref"], "report");
                        if request["thumbnail"] == true {
                            assert_eq!(request["foreground"], false);
                            PREVIEWS.fetch_add(1, SeqCst);
                        }
                        Ok(
                            json!({"ready":true,"metadata":metadata,"path":"/cache/new-session.html","text":"New session"}),
                        )
                    }
                    _ => panic!("unexpected method {method}"),
                }
            },
            open: |state| {
                assert_eq!(state["path"], "/cache/new-session.html");
                OPENED.fetch_add(1, SeqCst);
                Ok(())
            },
        });
        cx.update(gpui_base::init);
        let (_, cx) = cx.add_window_view(|_, cx| {
            let mut term = TerminalView::attach(crate::hc::offline(), "t1".into(), (100, 10), cx);
            term.sandbox_links = Some(pane);
            term.ingest(
                [crate::hc::Stream::Data(
                    b"Preview (sandbox:/mnt/data/new-session.html)\r\n".to_vec(),
                )],
                cx,
            );
            term
        });
        cx.run_until_parked();
        let bounds = cx
            .debug_bounds("sandbox-file")
            .expect("the artifact is visible");
        let at = bounds.center();
        let away = at + point(px(0.), px(60.));
        cx.simulate_mouse_move(at, None, Modifiers::default());
        cx.simulate_mouse_move(away, None, Modifiers::default());
        cx.executor().advance_clock(Duration::from_millis(400));
        cx.run_until_parked();
        assert_eq!(PREVIEWS.load(SeqCst), 0);
        cx.simulate_mouse_move(at, None, Modifiers::default());
        cx.run_until_parked();
        cx.executor().advance_clock(Duration::from_millis(400));
        cx.run_until_parked();
        assert_eq!(PREVIEWS.load(SeqCst), 1);
        assert_eq!(OPENED.load(SeqCst), 0);
        cx.simulate_mouse_down(at, MouseButton::Left, Modifiers::default());
        cx.simulate_mouse_up(at, MouseButton::Left, Modifiers::default());
        cx.run_until_parked();
        assert_eq!(OPENED.load(SeqCst), 1);
    }
}
