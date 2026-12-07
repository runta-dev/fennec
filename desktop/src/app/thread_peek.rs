//! FEN-1175: a working thread's Overview ends with its agent's latest
//! output, under "<agent> is working": a peek at its terminal through
//! herdr-core, drawn in the terminal's own colors. A click opens the Session
//! tab. Restored from the thread page's agent peek (THI-77, FEN-37, FEN-151;
//! removed with the page in FEN-316, 6bf51a9d). Local agents are watched on
//! this core (a watch-only attach); cloud agents with `sessions.peek`, which
//! watches them on the cloud computer the same way.
use super::*;
use crate::vt::{Cell, Rgb, Vt};
use serde_json::json;

/// Lines of the agent's output a thread shows.
const LINES: usize = 6;
/// The agent's input box and footer sit in these last lines of its screen.
const CHROME: usize = 8;
/// How often the open thread's agent screen is read: an agent's clock ticks each second.
const EVERY: Duration = Duration::from_millis(500);
/// How often the reader looks for a newly opened thread.
const TICK: Duration = Duration::from_millis(50);

/// Peek reads in flight, and when each agent's screen was last read.
#[derive(Default)]
pub(super) struct Reads {
    reading: std::collections::HashSet<String>,
    started: HashMap<String, std::time::Instant>,
    /// FEN-1175 diagnostics: what was last logged for the target and for
    /// each read, so the log says only what changed.
    logged_target: Option<String>,
    logged_read: HashMap<String, String>,
}

/// A stretch of a line drawn in one style.
#[derive(Clone, Debug, Default, PartialEq)]
pub(super) struct Run {
    pub text: String,
    pub fg: Option<Rgb>,
    pub bg: Option<Rgb>,
    pub bold: bool,
    pub italic: bool,
    pub faint: bool,
    pub underline: bool,
    pub strike: bool,
}

#[derive(Clone, Debug, Default, PartialEq)]
pub(super) struct Peek {
    /// The terminal it was read from: a peek is shown only for that one.
    pub address: String,
    pub lines: Vec<Vec<Run>>,
    /// The terminal's background, when the screen came with its colors.
    pub bg: Option<Rgb>,
}

/// What a read returns: the screen as the terminal draws it, or its text.
enum Screen {
    Paint {
        bytes: Vec<u8>,
        cols: u16,
        rows: u16,
    },
    Text(String),
}

impl FennecWindow {
    /// The agent session of the thread open on the modal's Overview, while
    /// it is working.
    pub(super) fn peek_target(&self) -> Option<&Session> {
        let m = self.session_modal.as_ref().filter(|m| m.tab == session_modal::ModalTab::Overview)?;
        let (project, n) = m.thread.as_ref()?;
        let listed = self.requests.get(project).and_then(|l| l.iter().find(|r| r.number == *n));
        let request = listed.or(m.detail.as_ref())?;
        if !session_modal::thread_running(&request.status) {
            return None;
        }
        request
            .active_session(&self.sessions)
            .or_else(|| self.sessions.iter().find(|s| Some(&s.address) == m.address.as_ref()))
    }

    /// FEN-1175: logs which session the Overview peeks at (or why none),
    /// when that changes.
    fn log_peek_target(&mut self) {
        let Some(m) = self.session_modal.as_ref().filter(|m| m.tab == session_modal::ModalTab::Overview) else {
            self.peek_reads.logged_target = None;
            return;
        };
        let Some((project, n)) = m.thread.as_ref() else { return };
        let listed = self.requests.get(project).and_then(|l| l.iter().find(|r| r.number == *n));
        let detail = m.detail.as_ref();
        let runs = |r: Option<&Request>| {
            r.map(|r| format!("{}:{:?}/{}", r.status, r.runs.iter().map(|x| x.session.as_str()).collect::<Vec<_>>(), r.session))
                .unwrap_or_else(|| "-".into())
        };
        let target = self.peek_target().map(|s| format!("{} ({})", s.address, s.name));
        let named: Vec<String> = [listed, detail]
            .into_iter()
            .flatten()
            .flat_map(|r| r.runs.iter().map(|x| x.session.clone()).chain([r.session.clone()]))
            .flat_map(|name| self.sessions.iter().filter(move |s| s.name == name).map(|s| s.address.clone()).collect::<Vec<_>>())
            .collect();
        let line = format!(
            "FEN-1175 peek target for {project}/{n}: {} · listed {} · detail {} · sessions with its names {:?} · {} sessions known",
            target.as_deref().unwrap_or("none"),
            runs(listed),
            runs(detail),
            named,
            self.sessions.len()
        );
        if self.peek_reads.logged_target.as_ref() != Some(&line) {
            tracing::info!("{line}");
            self.peek_reads.logged_target = Some(line);
        }
    }

    /// Read the agent's screen a few times a second while its thread's
    /// Overview shows. Every read runs on its own: a newly opened thread's
    /// agent is read on the next tick instead of after the previous read
    /// comes back (each cloud read is a round trip to the cloud computer).
    pub(super) fn follow_thread_peek(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            loop {
                let alive = this.update(cx, |this, cx| {
                    this.log_peek_target();
                    if let Some(session) = this.peek_target().cloned() {
                        this.read_peek(session, EVERY, cx);
                    }
                });
                if alive.is_err() {
                    break;
                }
                cx.background_executor().timer(TICK).await;
            }
        }));
    }

    /// Start reading `session`'s screen unless a read is in flight or one
    /// started less than `every` ago.
    fn read_peek(&mut self, session: Session, every: Duration, cx: &mut Context<Self>) {
        let address = session.address.clone();
        if self.peek_reads.reading.contains(&address) {
            return;
        }
        let now = std::time::Instant::now();
        if self
            .peek_reads
            .started
            .get(&address)
            .is_some_and(|at| now.duration_since(*at) < every)
        {
            return;
        }
        self.peek_reads.reading.insert(address.clone());
        self.peek_reads.started.insert(address.clone(), now);
        let core = self.core.clone();
        let theme = crate::vt::theme();
        let scope = self.board_scope.clone();
        cx.spawn(async move |this, cx| {
            let read = {
                let address = address.clone();
                cx.background_spawn(async move {
                    read_screen(&session, core).map(|screen| peek(address, screen, theme))
                })
                .await
            };
            let _ = this.update(cx, |this, cx| {
                this.peek_reads.reading.remove(&address);
                if this.board_scope != scope {
                    return;
                }
                let outcome = match &read {
                    Ok(p) => format!("ok lines={} colored={}", p.lines.len(), p.bg.is_some()),
                    Err(e) => format!("error {e:#}"),
                };
                if this.peek_reads.logged_read.get(&address) != Some(&outcome) {
                    tracing::info!("FEN-1175 peek read {address}: {outcome}");
                    this.peek_reads.logged_read.insert(address.clone(), outcome);
                }
                let Ok(peek) = read else { return };
                if this.thread_peek.get(&address) != Some(&peek) {
                    let shown = this.peek_target().is_some_and(|s| s.address == address);
                    this.thread_peek.insert(address, peek);
                    if shown {
                        cx.notify();
                    }
                }
            });
        })
        .detach();
    }

    /// The box with the agent's last printed lines, under the Overview's
    /// "working" line (the old card's box, FEN-37). A click opens the
    /// Session tab. Nothing until a read returned lines.
    pub(super) fn thread_peek_box(&self, cx: &mut Context<Self>) -> Option<AnyElement> {
        let session = self.peek_target()?;
        let peek = self.thread_peek.get(&session.address)?;
        if peek.lines.is_empty() {
            return None;
        }
        let bg = peek.bg.map(crate::terminal::hsla).unwrap_or_else(|| c("f_card"));
        let font = crate::settings::get().font_family.clone();
        Some(
            v_flex()
                .id("thread-peek")
                .debug_selector(|| "overview-peek".into())
                .cursor_pointer()
                .on_click(cx.listener(|this, _, window, cx| {
                    this.pick_modal_tab(session_modal::ModalTab::Session, window, cx)
                }))
                .mt(px(8.0))
                .ml(px(23.0))
                .rounded(px(8.0))
                .overflow_hidden()
                .bg(bg)
                .border_1()
                .border_color(c("f_line"))
                .px(px(10.0))
                .py(px(7.0))
                .font_family(font)
                .text_size(px(11.5))
                .line_height(relative(1.45))
                .text_color(c("f_muted"))
                .children(peek.lines.iter().cloned().map(|line| {
                    h_flex()
                        .min_w_0()
                        .overflow_hidden()
                        .whitespace_nowrap()
                        .children(line.into_iter().map(run_element))
                }))
                .into_any_element(),
        )
    }
}

fn run_element(run: Run) -> Div {
    let mut d = div().flex_none().whitespace_nowrap().child(run.text);
    if let Some(fg) = run.fg {
        let mut color = crate::terminal::hsla(fg);
        if run.faint {
            color = color.opacity(0.6);
        }
        d = d.text_color(color);
    }
    if let Some(bg) = run.bg {
        d = d.bg(crate::terminal::hsla(bg));
    }
    if run.bold {
        d = d.font_weight(FontWeight::BOLD);
    }
    if run.italic {
        d = d.italic();
    }
    if run.underline {
        d = d.underline();
    }
    if run.strike {
        d = d.line_through();
    }
    d
}

fn read_screen(session: &Session, core: Option<Arc<Core>>) -> anyhow::Result<Screen> {
    if let Some(address) = session.address.strip_prefix("cloud:") {
        let params = json!({"session_id": session.name, "address": address});
        // Older Fennec services only read the text.
        let read = crate::control::call("sessions.peek", params.clone())
            .or_else(|_| crate::control::call("sessions.read", params))?;
        if let Some(bytes) = read["vt"].as_str().and_then(|b| {
            use base64::Engine;
            base64::engine::general_purpose::STANDARD.decode(b).ok()
        }) {
            let size = |k: &str| read[k].as_u64().unwrap_or(0) as u16;
            return Ok(Screen::Paint {
                bytes,
                cols: size("cols"),
                rows: size("rows"),
            });
        }
        return Ok(Screen::Text(
            read["screen"]["text"]
                .as_str()
                .unwrap_or_default()
                .to_owned(),
        ));
    }
    let core = core.ok_or_else(|| anyhow::anyhow!("not connected"))?;
    // A finished terminal has no watchers: its text is still there to read.
    if let Ok(paint) = observe(&core, &session.address) {
        return Ok(paint);
    }
    let screen = core.call(
        "terminal.read",
        json!({"terminal": session.address, "lines": 0}),
    )?;
    Ok(Screen::Text(
        screen["text"].as_str().unwrap_or_default().to_owned(),
    ))
}

/// The first paint a watcher of this terminal gets.
fn observe(core: &Core, address: &str) -> anyhow::Result<Screen> {
    let watch = core.observe(address)?;
    let size = |k: &str| watch.terminal[k].as_u64().unwrap_or(0) as u16;
    let (cols, rows) = (size("cols"), size("rows"));
    let mut bytes = Vec::new();
    let mut last = std::time::Instant::now();
    let deadline = last + Duration::from_secs(2);
    // The paint comes at once; what follows is the program drawing.
    loop {
        match watch.stream.try_recv() {
            Ok(Stream::Data(data)) => {
                core.credit(watch.channel, data.len());
                bytes.extend(data);
                last = std::time::Instant::now();
            }
            Ok(_) | Err(async_channel::TryRecvError::Closed) => break,
            Err(async_channel::TryRecvError::Empty) => {
                let now = std::time::Instant::now();
                if now > deadline || (!bytes.is_empty() && now - last > Duration::from_millis(30)) {
                    break;
                }
                std::thread::sleep(Duration::from_millis(5));
            }
        }
    }
    core.detach(watch.channel);
    if bytes.is_empty() {
        anyhow::bail!("no paint");
    }
    Ok(Screen::Paint { bytes, cols, rows })
}

fn peek(address: String, screen: Screen, theme: crate::vt::Theme) -> Peek {
    match screen {
        Screen::Text(text) => {
            let lines: Vec<String> = text.lines().map(|l| l.replace('\u{a0}', " ")).collect();
            Peek {
                address,
                lines: snippet(&lines, LINES)
                    .into_iter()
                    .map(|i| {
                        vec![Run {
                            text: lines[i].trim_end().to_owned(),
                            ..Run::default()
                        }]
                    })
                    .collect(),
                bg: None,
            }
        }
        Screen::Paint { bytes, cols, rows } => {
            // Unknown sizes come from older services: wide enough not to wrap.
            let (cols, rows) = if cols == 0 || rows == 0 {
                (400, 200)
            } else {
                (cols, rows)
            };
            let mut vt = Vt::new(cols, rows);
            vt.set_theme(theme);
            vt.write(&bytes);
            let frame = vt.frame();
            let cells: Vec<&[Cell]> = frame.rows.iter().map(|r| r.as_slice()).collect();
            let lines: Vec<String> = cells.iter().map(|r| row_text(r)).collect();
            Peek {
                address,
                lines: snippet(&lines, LINES)
                    .into_iter()
                    .map(|i| runs(cells[i], frame.bg))
                    .collect(),
                bg: Some(frame.bg),
            }
        }
    }
}

/// A row's text, one character per cell (a wide character's second cell adds none).
fn row_text(cells: &[Cell]) -> String {
    let mut text = String::new();
    let mut tail = false;
    for cell in cells {
        if std::mem::take(&mut tail) {
            continue;
        }
        text.push_str(if cell.text.is_empty() {
            " "
        } else {
            &cell.text
        });
        tail = cell.wide;
    }
    text.replace('\u{a0}', " ")
}

/// A row as runs of one style, without its trailing blanks.
fn runs(cells: &[Cell], screen_bg: Rgb) -> Vec<Run> {
    let mut out: Vec<Run> = Vec::new();
    let mut tail = false;
    let blank = |c: &Cell| c.text.trim().is_empty() && c.bg.is_none_or(|bg| bg == screen_bg);
    let end = cells.iter().rposition(|c| !blank(c)).map_or(0, |i| i + 1);
    for cell in &cells[..end] {
        if std::mem::take(&mut tail) {
            continue;
        }
        tail = cell.wide;
        let text = if cell.text.is_empty() {
            " "
        } else {
            cell.text.as_str()
        };
        let text = if text == "\u{a0}" { " " } else { text };
        let style = Run {
            text: String::new(),
            fg: Some(cell.fg),
            bg: cell.bg.filter(|bg| *bg != screen_bg),
            bold: cell.bold,
            italic: cell.italic,
            faint: cell.faint,
            underline: cell.underline.is_some(),
            strike: cell.strike,
        };
        match out.last_mut() {
            Some(last)
                if Run {
                    text: String::new(),
                    ..last.clone()
                } == style =>
            {
                last.text.push_str(text)
            }
            _ => out.push(Run {
                text: text.to_owned(),
                ..style
            }),
        }
    }
    out
}

/// Which of a screen's lines to show: the last `max` printed lines above its input box.
pub(super) fn snippet<S: AsRef<str>>(lines: &[S], max: usize) -> Vec<usize> {
    let lines: Vec<&str> = lines.iter().map(|l| l.as_ref().trim_end()).collect();
    let mut end = lines.len();
    while end > 0 && lines[end - 1].trim().is_empty() {
        end -= 1;
    }
    // Agents draw their input box between rules at the bottom: cut at the topmost.
    if let Some(i) = (end.saturating_sub(CHROME)..end).find(|&i| is_rule(lines[i])) {
        end = i;
    }
    let mut out: Vec<usize> = (0..end)
        .rev()
        .filter(|&i| !lines[i].trim().is_empty() && !is_rule(lines[i]))
        .take(max)
        .collect();
    out.reverse();
    out
}

fn is_rule(line: &str) -> bool {
    let line = line.trim();
    line.chars().count() >= 12 && line.chars().all(|c| "─━═╌┄-▔▁╭╮╰╯┌┐└┘".contains(c))
}

#[cfg(test)]
mod tests {
    use super::snippet;

    fn shown(screen: &str, max: usize) -> Vec<String> {
        let lines: Vec<&str> = screen.lines().collect();
        snippet(&lines, max)
            .into_iter()
            .map(|i| lines[i].trim_end().replace('\u{a0}', " "))
            .collect()
    }

    #[test]
    fn keeps_the_output_above_claude_codes_input_box() {
        let rule = "─".repeat(80);
        let screen = format!(
            "\n\n● Reading the queue thread code\n  ⎿ Read 40 lines\n\n✽ Undulating… (1m 40s)\n\n{rule}\n❯\u{a0}\n{rule}\n  ⏵⏵ bypass permissions on\n\n"
        );
        assert_eq!(
            shown(&screen, 6),
            [
                "● Reading the queue thread code",
                "  ⎿ Read 40 lines",
                "✽ Undulating… (1m 40s)"
            ]
        );
    }

    #[test]
    fn keeps_the_last_lines_of_a_screen_without_an_input_box() {
        let screen = (1..=10)
            .map(|n| format!("line {n}"))
            .collect::<Vec<_>>()
            .join("\n");
        assert_eq!(shown(&screen, 3), ["line 8", "line 9", "line 10"]);
    }

    #[test]
    fn a_rule_far_above_the_bottom_is_output() {
        let rule = "─".repeat(40);
        let mut lines = vec!["before".to_owned(), rule, "after".to_owned()];
        lines.extend((1..=10).map(|n| format!("out {n}")));
        assert_eq!(shown(&lines.join("\n"), 2), ["out 9", "out 10"]);
        assert!(shown("", 6).is_empty());
    }
}

