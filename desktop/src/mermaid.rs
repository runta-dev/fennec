//! Mermaid diagrams in Markdown (FEN-264): a ```mermaid fence is drawn as the
//! diagram instead of its source. mermaid-rs-renderer lays it out and writes
//! SVG in pure Rust (no browser), and gpui rasterizes that SVG like any image.
//!
//! The parse runs where gpui-kit parses Markdown (often a background task), so
//! the SVGs are made there, once per fence and theme; rendering only picks the
//! one that matches the current appearance. A fence that doesn't parse (a
//! typo, or the half a streaming reply has sent so far) falls back to the
//! ordinary code block, so the source is still readable.

use std::sync::Arc;

use gpui::*;
use gpui_base::text::{MarkdownNode, MarkdownParseContext, MarkdownPlugin, markdown_ast::Node};
use mermaid_rs_renderer as mmdr;

use crate::ui::c;

const NAME: &str = "mermaid";

/// Diagrams are rasterized at this multiple of their layout size, so they stay
/// sharp on Retina screens; they are drawn at their layout size.
const RASTER_SCALE: f32 = 2.0;

/// The smallest a diagram is drawn at, as a multiple of its natural size
/// (labels are 14 px there, so about 10.5 px at this scale).
const MIN_SCALE: f32 = 0.75;

pub struct MermaidPlugin;

/// One theme's rendering of a fence.
struct Drawn {
    image: Arc<Image>,
    width: f32,
    height: f32,
}

struct Diagram {
    light: Drawn,
    dark: Drawn,
}

/// The fence's diagram source when it is a Mermaid code block.
fn mermaid_source(node: &Node) -> Option<&str> {
    let Node::Code(code) = node else {
        return None;
    };
    let lang = code.lang.as_deref()?.trim();
    lang.eq_ignore_ascii_case(NAME).then_some(code.value.as_str())
}

/// Whether the fence's Markdown has its closing line. A reply still streaming
/// in has none yet (Markdown runs the fence to the end), and the renderer is
/// lenient enough to draw half a diagram, so it stays code until it's whole.
fn closed(fence: &str) -> bool {
    let mut lines = fence.trim_end().lines();
    let (Some(open), Some(last)) = (lines.next(), fence.trim_end().lines().last()) else {
        return false;
    };
    let marker = open.trim_start().chars().next().unwrap_or('`');
    let length = open.trim_start().chars().take_while(|&ch| ch == marker).count();
    let last = last.trim();
    lines.next().is_some()
        && length >= 3
        && last.len() >= length
        && last.chars().all(|ch| ch == marker)
}

fn draw(source: &str, theme: mmdr::Theme) -> Option<Drawn> {
    let parsed = mmdr::parse_mermaid_strict(source).ok()?;
    let config = mmdr::LayoutConfig::default();
    let layout = mmdr::compute_layout(&parsed.graph, &theme, &config);
    let size = mmdr::measure_svg_dimensions(&layout, &config, None);
    if !(size.width.is_finite() && size.height.is_finite())
        || size.width < 1.0
        || size.height < 1.0
    {
        return None;
    }
    let svg = mmdr::render::render_svg_with_dimensions(
        &layout,
        &theme,
        &config,
        Some((size.width * RASTER_SCALE, size.height * RASTER_SCALE)),
    );
    let svg = clear_canvas(svg, &theme.background);
    Some(Drawn {
        image: Arc::new(Image::from_bytes(ImageFormat::Svg, svg.into_bytes())),
        width: size.width,
        height: size.height,
    })
}

/// The renderer paints the whole canvas in the theme's background first (the
/// dark theme's is a grey that clashes with Fennec's); let the diagram sit on
/// the thread instead. Only that first rect changes: labels and pie strokes
/// still use the background color.
fn clear_canvas(mut svg: String, background: &str) -> String {
    let Some(start) = svg.find("<rect ") else {
        return svg;
    };
    let Some(len) = svg[start..].find("/>") else {
        return svg;
    };
    let fill = format!("fill=\"{background}\"");
    if let Some(at) = svg[start..start + len].find(&fill) {
        let at = start + at;
        svg.replace_range(at..at + fill.len(), "fill=\"none\"");
    }
    svg
}

/// Both themes' SVGs for a fence, or `None` when it isn't a diagram we can draw.
fn diagram(source: &str) -> Option<Diagram> {
    if source.trim().is_empty() {
        return None;
    }
    // The renderer is third-party code fed with whatever an agent wrote; a
    // panic in it must cost one diagram, not the window.
    std::panic::catch_unwind(|| {
        Some(Diagram {
            light: draw(source, mmdr::Theme::modern())?,
            dark: draw(source, mmdr::Theme::dark())?,
        })
    })
    .ok()
    .flatten()
}

impl MarkdownPlugin for MermaidPlugin {
    fn is_block(&self) -> bool {
        true
    }

    fn name(&self) -> &str {
        NAME
    }

    fn parse(&self, node: &Node, cx: &MarkdownParseContext<'_>) -> Option<MarkdownNode> {
        let source = mermaid_source(node)?;
        if !closed(cx.node_source(node)?) {
            return None;
        }
        let diagram = diagram(source)?;
        // Copying the diagram copies its source.
        Some(
            MarkdownNode::new(NAME, diagram)
                .text(source.to_string())
                .markdown(format!("```mermaid\n{source}\n```"))
                .accessibility_label("Mermaid diagram"),
        )
    }

    fn render(&self, node: &MarkdownNode, _window: &mut Window, _cx: &mut App) -> impl IntoElement {
        let Some(diagram) = node.data::<Diagram>() else {
            return div().into_any_element();
        };
        let drawn = if crate::settings::get().dark {
            &diagram.dark
        } else {
            &diagram.light
        };
        // Natural size, shrunk to the column when wider (keeping its shape),
        // but no smaller than MIN_SCALE: a long `flowchart LR` in a chat
        // bubble would otherwise get 5 px labels (FEN-396). Past that it
        // scrolls sideways; vertical wheel moves still scroll the page.
        let at = node.source_range().map_or(0, |r| r.start);
        div()
            .id(("mermaid", at))
            .my_1()
            .p_2()
            .w_full()
            .rounded_md()
            .border_1()
            .border_color(c("f_line"))
            .overflow_x_scroll()
            .restrict_scroll_to_axis()
            .child(
                img(ImageSource::Image(drawn.image.clone()))
                    .w_full()
                    .min_w(px(drawn.width * MIN_SCALE))
                    .max_w(px(drawn.width))
                    .aspect_ratio(drawn.width / drawn.height)
                    .object_fit(ObjectFit::Contain),
            )
            .into_any_element()
    }
}

#[cfg(test)]
mod tests {
    use super::{clear_canvas, closed, diagram, mermaid_source};
    use gpui_base::text::markdown_ast::{Code, Node};

    fn code(lang: Option<&str>, value: &str) -> Node {
        Node::Code(Code {
            value: value.into(),
            position: None,
            lang: lang.map(Into::into),
            meta: None,
        })
    }

    #[test]
    fn only_mermaid_fences_are_claimed() {
        assert_eq!(mermaid_source(&code(Some("mermaid"), "graph TD; A-->B")), Some("graph TD; A-->B"));
        assert_eq!(mermaid_source(&code(Some("Mermaid"), "x")), Some("x"));
        assert_eq!(mermaid_source(&code(Some("rust"), "x")), None);
        assert_eq!(mermaid_source(&code(None, "x")), None);
    }

    #[test]
    fn a_diagram_draws_in_both_themes_at_twice_its_size() {
        let d = diagram("flowchart LR\n  A[Start] --> B{Ok?}\n  B -->|yes| C[Done]").unwrap();
        for drawn in [&d.light, &d.dark] {
            assert!(drawn.width > 10.0 && drawn.height > 10.0);
            let svg = std::str::from_utf8(drawn.image.bytes()).unwrap();
            assert!(svg.starts_with("<svg"));
            assert!(svg.contains(&format!("width=\"{}\"", drawn.width * 2.0)));
        }
    }

    #[test]
    fn broken_or_empty_sources_fall_back_to_the_code_block() {
        assert!(diagram("").is_none());
        assert!(diagram("not a diagram at all").is_none());
        assert!(diagram("flowchart LR\n  A --> B -->").is_none());
    }

    #[test]
    fn only_the_canvas_background_is_cleared() {
        let svg = r##"<svg><rect x="0" y="0" width="9" height="9" fill="#333"/><rect fill="#333"/></svg>"##;
        assert_eq!(
            clear_canvas(svg.into(), "#333"),
            r##"<svg><rect x="0" y="0" width="9" height="9" fill="none"/><rect fill="#333"/></svg>"##
        );
        let d = diagram("flowchart LR\n  A --> B").unwrap();
        let dark = std::str::from_utf8(d.dark.image.bytes()).unwrap();
        let first = &dark[dark.find("<rect ").unwrap()..];
        assert!(first[..first.find("/>").unwrap()].contains("fill=\"none\""));
    }

    /// FEN-396: the two diagrams the owner agent posted in the channel.
    #[test]
    fn the_channel_test_diagrams_draw_with_chinese_labels() {
        let flow = "flowchart LR\n    A[你在频道发消息] --> B[owner agent]\n    B --> C{是要做的事吗?}\n    C -->|是| D[开 thread]\n    D --> E[coding agent 干活]\n    E --> F[待验收]\n    F --> G[你点 Mark done]\n    C -->|否| H[直接回复你]";
        let seq = "sequenceDiagram\n    participant 你\n    participant Owner as owner agent\n    participant Agent as coding agent\n    你->>Owner: 提需求\n    Owner->>Agent: 开 FEN-N\n    Agent-->>Owner: 进入 review\n    Owner-->>你: 背景 / 结果 / 怎么验收";
        let pie = "pie title FEN-264 时间分布\n    \"实现\" : 35\n    \"测试\" : 25";
        for (source, label) in [(flow, "你在频道发消息"), (seq, "提需求"), (pie, "实现")] {
            let d = diagram(source).unwrap_or_else(|| panic!("{source}"));
            let svg = std::str::from_utf8(d.light.image.bytes()).unwrap();
            assert!(svg.contains(label), "{label}");
        }
    }

    #[test]
    fn only_closed_fences_are_drawn() {
        assert!(closed("```mermaid\ngraph TD\n  A-->B\n```"));
        assert!(closed("~~~~mermaid\ngraph TD\n~~~~\n"));
        assert!(closed("  ```mermaid\ngraph TD\n  ````"));
        // Still streaming in: Markdown runs the fence to the end.
        assert!(!closed("```mermaid\ngraph TD\n  A-->"));
        assert!(!closed("````mermaid\ngraph TD\n```"));
        assert!(!closed("```mermaid"));
    }
}
