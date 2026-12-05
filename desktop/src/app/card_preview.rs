//! The one-line preview under a request card's title (THI-171).
//!
//! The card shows the first line of the request's latest message. Messages
//! are markdown, so showing that line verbatim put `**Conclusion: …**` markers on
//! the card. This turns the line into plain text plus the inline styles
//! (bold, italic, code, strikethrough) to draw it with, and drops the block
//! markers (headings, quotes, list bullets) that mean nothing on one line.

use std::ops::Range;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(super) enum Mark {
    Bold,
    Italic,
    Code,
    Strike,
}

#[derive(Debug, Default, PartialEq)]
pub(super) struct Preview {
    pub text: String,
    pub marks: Vec<(Range<usize>, Mark)>,
}

impl Preview {
    /// The marks as sorted, non-overlapping ranges on character boundaries,
    /// each with every mark that covers it.
    ///
    /// Marks nest: `**see `$` here**` is bold around code. `StyledText` lays
    /// its highlights end to end, so a nested range shifted every run after it
    /// by the code span's length. After `**…`$`…**，` the shifted run ended one
    /// byte into the three-byte `，`, CoreText panicked slicing it, and the
    /// request card drawn at launch crashed the desktop app on every start.
    #[cfg(test)]
    fn flat_marks(&self) -> Vec<(Range<usize>, Vec<Mark>)> {
        let text = &self.text;
        let marks: Vec<&(Range<usize>, Mark)> = self
            .marks
            .iter()
            .filter(|(r, _)| {
                r.start < r.end
                    && r.end <= text.len()
                    && text.is_char_boundary(r.start)
                    && text.is_char_boundary(r.end)
            })
            .collect();
        let mut cuts: Vec<usize> = marks.iter().flat_map(|(r, _)| [r.start, r.end]).collect();
        cuts.sort_unstable();
        cuts.dedup();
        cuts.windows(2)
            .filter_map(|w| {
                let range = w[0]..w[1];
                let covering: Vec<Mark> = marks
                    .iter()
                    .filter(|(r, _)| r.start <= range.start && range.end <= r.end)
                    .map(|(_, m)| *m)
                    .collect();
                (!covering.is_empty()).then_some((range, covering))
            })
            .collect()
    }
}

/// The first line of `body` with content, rendered from markdown.
pub(super) fn preview(body: &str) -> Preview {
    let mut in_fence = false;
    for line in body.lines() {
        let t = line.trim();
        if t.starts_with("```") || t.starts_with("~~~") {
            // A fence's own line has no text; its first code line does.
            in_fence = !in_fence;
            continue;
        }
        if t.is_empty() || (!in_fence && is_rule(t)) {
            continue;
        }
        if in_fence {
            return Preview {
                text: t.to_owned(),
                marks: vec![(0..t.len(), Mark::Code)],
            };
        }
        let p = inline(strip_block(t));
        if !p.text.trim().is_empty() {
            return p;
        }
    }
    Preview::default()
}

/// `---`, `***`, `___` and table separators like `|---|:--:|`.
fn is_rule(t: &str) -> bool {
    let c: String = t.chars().filter(|c| !c.is_whitespace()).collect();
    (c.len() >= 3 && ["-", "*", "_"].iter().any(|m| c.chars().all(|x| x.to_string() == *m)))
        || (c.contains('-') && c.chars().all(|x| matches!(x, '|' | '-' | ':')))
}

/// Drop heading, quote, list and task markers from the start of a line.
fn strip_block(mut t: &str) -> &str {
    loop {
        let before = t;
        if let Some(rest) = t.strip_prefix('>') {
            t = rest.trim_start();
        }
        let hashes = t.len() - t.trim_start_matches('#').len();
        if (1..=6).contains(&hashes) && t[hashes..].starts_with(' ') {
            t = t[hashes..].trim_start();
        }
        for bullet in ["- ", "* ", "+ "] {
            if let Some(rest) = t.strip_prefix(bullet) {
                t = rest.trim_start();
            }
        }
        let digits = t.len() - t.trim_start_matches(|c: char| c.is_ascii_digit()).len();
        if digits > 0 && (t[digits..].starts_with(". ") || t[digits..].starts_with(") ")) {
            t = t[digits + 1..].trim_start();
        }
        for task in ["[ ] ", "[x] ", "[X] "] {
            if let Some(rest) = t.strip_prefix(task) {
                t = rest.trim_start();
            }
        }
        if t == before {
            return t;
        }
    }
}

/// Inline markdown of one line: emphasis, code spans, links, escapes.
fn inline(src: &str) -> Preview {
    let mut out = Preview::default();
    // Open delimiters: (marker, mark, start offset in out.text).
    let mut open: Vec<(&'static str, Mark, usize)> = Vec::new();
    let mut i = 0;
    while i < src.len() {
        let rest = &src[i..];
        // `\*` is a literal star.
        if let Some(c) = rest.strip_prefix('\\').and_then(|r| r.chars().next())
            && c.is_ascii_punctuation()
        {
            out.text.push(c);
            i += 1 + c.len_utf8();
            continue;
        }
        // `code` runs to the matching run of backticks.
        if rest.starts_with('`') {
            let ticks = rest.len() - rest.trim_start_matches('`').len();
            let fence = &rest[..ticks];
            if let Some(end) = rest[ticks..].find(fence) {
                let code = rest[ticks..ticks + end].trim();
                let start = out.text.len();
                out.text.push_str(code);
                out.marks.push((start..out.text.len(), Mark::Code));
                i += ticks + end + ticks;
                continue;
            }
        }
        // [text](url) and ![alt](url) keep only their text.
        let bang = rest.starts_with("![");
        if (bang || rest.starts_with('['))
            && let Some((label, used)) = link(&rest[bang as usize..])
        {
            let inner = inline(label);
            let base = out.text.len();
            out.text.push_str(&inner.text);
            out.marks
                .extend(inner.marks.into_iter().map(|(r, m)| (r.start + base..r.end + base, m)));
            i += bang as usize + used;
            continue;
        }
        // <https://…> autolinks.
        if rest.starts_with('<')
            && let Some(end) = rest.find('>')
            && rest[1..end].contains("://")
            && !rest[1..end].contains(' ')
        {
            out.text.push_str(&rest[1..end]);
            i += end + 1;
            continue;
        }
        if let Some((marker, mark)) = delimiter(src, i, &open) {
            if let Some(pos) = open.iter().rposition(|(m, _, _)| *m == marker) {
                let (_, mark, start) = open.remove(pos);
                open.truncate(pos);
                if out.text.len() > start {
                    out.marks.push((start..out.text.len(), mark));
                }
            } else {
                open.push((marker, mark, out.text.len()));
            }
            i += marker.len();
            continue;
        }
        let c = rest.chars().next().unwrap_or_default();
        out.text.push(c);
        i += c.len_utf8();
    }
    // An unclosed marker was literal text after all: put it back.
    for (marker, _, start) in open.into_iter().rev() {
        out.text.insert_str(start, marker);
        for (r, _) in &mut out.marks {
            if r.start >= start {
                r.start += marker.len();
            }
            if r.end > start {
                r.end += marker.len();
            }
        }
    }
    out.marks.sort_by_key(|(r, _)| r.start);
    out
}

/// An emphasis marker at `i` that may open or close a span.
fn delimiter(src: &str, i: usize, open: &[(&'static str, Mark, usize)]) -> Option<(&'static str, Mark)> {
    const MARKERS: [(&str, Mark); 6] = [
        ("***", Mark::Bold),
        ("**", Mark::Bold),
        ("__", Mark::Bold),
        ("~~", Mark::Strike),
        ("*", Mark::Italic),
        ("_", Mark::Italic),
    ];
    let rest = &src[i..];
    let (marker, mark) = MARKERS.into_iter().find(|(m, _)| rest.starts_with(m))?;
    // `***x***` is bold italic; keep it simple and treat it as bold.
    let before = src[..i].chars().next_back();
    let after = rest[marker.len()..].chars().next();
    let closing = open.iter().any(|(m, _, _)| *m == marker);
    if closing {
        // A closer follows text, not space: `**a **` stays literal.
        return before.filter(|c| !c.is_whitespace()).map(|_| (marker, mark));
    }
    // An opener precedes text.
    after.filter(|c| !c.is_whitespace())?;
    // snake_case and 2*3*4 are not emphasis.
    if before.is_some_and(|c| c.is_alphanumeric()) && (marker.starts_with('_') || marker == "*") {
        return None;
    }
    Some((marker, mark))
}

/// `[label](target)` at the start of `s`: the label and bytes consumed.
fn link(s: &str) -> Option<(&str, usize)> {
    let mut depth = 0;
    let mut close = None;
    for (j, c) in s.char_indices() {
        match c {
            '[' => depth += 1,
            ']' => {
                depth -= 1;
                if depth == 0 {
                    close = Some(j);
                    break;
                }
            }
            _ => {}
        }
    }
    let close = close?;
    let after = s[close + 1..].strip_prefix('(')?;
    let end = after.find(')')?;
    Some((&s[1..close], close + 1 + 1 + end + 1))
}

/// FEN-316 (moved from the thread page's question card): the card's
/// preview line for an asking request.
pub(super) fn question_preview(q: Option<&crate::board::Question>) -> String {
    let Some(q) = q else {
        return crate::i18n::t("asking");
    };
    if q.permission() {
        return match q.call() {
            Some((_, what)) if !what.is_empty() => {
                crate::i18n::tf("asking_permission_preview", &[("command", &what)])
            }
            Some((tool, _)) if !tool.is_empty() => {
                crate::i18n::tf("asking_permission_preview", &[("command", &tool)])
            }
            _ => crate::i18n::t("asking_unknown_tool"),
        };
    }
    if let Some(first) = q.items.first() {
        let options = first
            .options
            .iter()
            .map(|o| o.label.as_str())
            .collect::<Vec<_>>()
            .join(" / ");
        let mut line = if options.is_empty() {
            crate::i18n::tf("asking_question_preview", &[("question", &first.question)])
        } else {
            crate::i18n::tf(
                "asking_question_options_preview",
                &[("question", &first.question), ("options", &options)],
            )
        };
        if q.items.len() > 1 {
            line.push_str(&format!(" · +{}", q.items.len() - 1));
        }
        return line;
    }
    if !q.text.is_empty() {
        return crate::i18n::tf("asking_question_preview", &[("question", &q.text)]);
    }
    crate::i18n::t("asking")
}

/// FEN-603: a thread message the board wrote for a submitted form is
/// `Form response: {json}` (plus, for "cannot", a note to the agent). The
/// agent reads it as is; the person saw that raw JSON in the Sessions hover
/// panel. This is what they answered, in words: Completed / Ignored (FEN-643), the
/// picked option labels and typed answers, else Submitted. Other bodies are returned unchanged.
pub(super) fn readable_body(body: &str) -> String {
    let Some(rest) = body.trim_start().strip_prefix("Form response:") else {
        return body.to_owned();
    };
    let json = rest.trim().lines().next().unwrap_or_default();
    let Ok(v) = serde_json::from_str::<serde_json::Value>(json) else {
        return crate::i18n::t("form_submitted");
    };
    // The channel's copy wraps the response with its message and fields.
    let response = v.get("response").filter(|r| r.is_object()).unwrap_or(&v);
    match response["action"].as_str().unwrap_or_default() {
        "done" => return crate::i18n::t("form_done"),
        "cannot" | "ignored" => return crate::i18n::t("form_ignored"),
        _ => {}
    }
    let mut answers: Vec<String> = Vec::new();
    if let Some(values) = response["values"].as_object() {
        for (id, value) in values {
            let field = v["fields"].as_array().and_then(|fields| fields.iter().find(|field| field["id"].as_str() == Some(id.as_str())));
            // FEN-979: picked options are answers too. Responses carry their
            // fields since FEN-901; older ones have only option ids, so they
            // keep reading as the typed text or Submitted.
            let options = field.and_then(|field| field["options"].as_array());
            let picked: Vec<&str> = value["picks"].as_array().into_iter().flatten().filter_map(|pick| {
                options?.iter().find(|option| option["id"] == *pick)?["label"].as_str().map(str::trim).filter(|label| !label.is_empty())
            }).collect();
            if !picked.is_empty() {
                answers.push(picked.join(", "));
            }
            for key in ["text", "other"] {
                if let Some(text) = value[key].as_str().map(str::trim).filter(|t| !t.is_empty()) {
                    let hint = format!("{} {}", id.replace('_', " "), field.and_then(|field| field["label"].as_str()).unwrap_or_default());
                    let label = hint.as_str();
                    let numeric_code = field.is_none() && (4..=10).contains(&text.len()) && text.bytes().all(|byte| byte.is_ascii_digit());
                    let label = if (field.is_none() && id == "code") || numeric_code { "verification code" } else { label };
                    let password = field.and_then(|field| field["kind"].as_str()) == Some("password")
                        || value["secret_ref"].as_str().is_some_and(|value| !value.is_empty());
                    answers.push(if password { "\u{2022}".repeat(6) } else {
                        super::main_channel::shown_form_answer(&crate::board::FormField { label: label.to_owned(), ..Default::default() }, text)
                    });
                }
            }
        }
    }
    if answers.is_empty() {
        crate::i18n::t("form_submitted")
    } else {
        answers.join("\n")
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn styled(p: &Preview) -> Vec<(&str, Mark)> {
        p.marks.iter().map(|(r, m)| (&p.text[r.clone()], *m)).collect()
    }

    #[test]
    fn bold_markers_become_a_bold_run() {
        let p = preview("**结论：只解决了一半。** \"派出去\"这一半做得很好");
        assert_eq!(p.text, "结论：只解决了一半。 \"派出去\"这一半做得很好");
        assert_eq!(styled(&p), vec![("结论：只解决了一半。", Mark::Bold)]);
    }

    #[test]
    fn inline_code_italic_strike_and_links() {
        let p = preview("Use `fen start` and *then* ~~not~~ see [the docs](https://x.y/z).");
        assert_eq!(p.text, "Use fen start and then not see the docs.");
        assert_eq!(
            styled(&p),
            vec![("fen start", Mark::Code), ("then", Mark::Italic), ("not", Mark::Strike)]
        );
    }

    #[test]
    fn block_markers_and_blank_lines_are_skipped() {
        assert_eq!(preview("\n\n## Summary\nbody").text, "Summary");
        assert_eq!(preview("> - [x] **done** it").text, "done it");
        assert_eq!(preview("1. first").text, "first");
        assert_eq!(preview("---\n\nreal").text, "real");
        assert_eq!(preview("|---|---|\n| a |").text, "| a |");
    }

    #[test]
    fn code_fence_shows_its_first_line() {
        let p = preview("```sh\nfen start\n```");
        assert_eq!(p.text, "fen start");
        assert_eq!(styled(&p), vec![("fen start", Mark::Code)]);
    }

    #[test]
    fn literal_markers_stay() {
        assert_eq!(preview("snake_case_name").text, "snake_case_name");
        assert_eq!(preview("2*3*4 = 24").text, "2*3*4 = 24");
        assert_eq!(preview("a ** b").text, "a ** b");
        assert_eq!(preview("**unclosed bold").text, "**unclosed bold");
        assert_eq!(preview(r"\*not italic\*").text, "*not italic*");
        let p = preview("**open** and **unclosed");
        assert_eq!(p.text, "open and **unclosed");
        assert_eq!(styled(&p), vec![("open", Mark::Bold)]);
    }

    /// Highlights as `StyledText` lays them out: sorted, disjoint, on
    /// character boundaries, inside the text.
    fn assert_well_formed(p: &Preview) {
        let mut end = 0;
        for (r, marks) in p.flat_marks() {
            assert!(r.start >= end && r.start < r.end && r.end <= p.text.len(), "{r:?} in {:?}", p.text);
            assert!(p.text.is_char_boundary(r.start) && p.text.is_char_boundary(r.end), "{r:?} in {:?}", p.text);
            assert!(!marks.is_empty());
            end = r.end;
        }
    }

    #[test]
    fn code_inside_bold_before_cjk_punctuation_is_split_into_disjoint_runs() {
        // This latest reply crashed the desktop app on launch: the code mark
        // nested in the bold one shifted the run after it into the `，`.
        let p = preview(
            "找到原因了：切到 Codex 也显示\"没有 skills\"，不是 Codex 的问题。**app 里的 `$` 列表从 FEN-260 起就从来没请求成功过**，Claude 也一样。已修好（256c49a），MacBook 已装 **0.3.11301722-dev**，请再输入一次 `$` 试试。",
        );
        assert_well_formed(&p);
        let flat: Vec<(&str, Vec<Mark>)> =
            p.flat_marks().into_iter().map(|(r, m)| (&p.text[r], m)).collect();
        assert_eq!(
            flat,
            vec![
                ("app 里的 ", vec![Mark::Bold]),
                ("$", vec![Mark::Bold, Mark::Code]),
                (" 列表从 FEN-260 起就从来没请求成功过", vec![Mark::Bold]),
                ("0.3.11301722-dev", vec![Mark::Bold]),
                ("$", vec![Mark::Code]),
            ]
        );
    }

    #[test]
    fn nested_and_adjacent_marks_stay_well_formed() {
        for body in [
            "**粗体 *斜体* 粗体**，后面",
            "***全部***，后面",
            "~~删掉 `代码` 删掉~~。后面",
            "**[链接 `代码`](https://x.y)**（括号）",
            "**a**`b`*c*~~d~~，",
            "**未闭合 `代码`，后面",
            "`代码` **粗体 `代码` 粗体** `代码`。",
            "**🦊 emoji `🦊` 🦊**，🦊",
        ] {
            assert_well_formed(&preview(body));
        }
    }

    #[test]
    fn form_response_actions_and_secrets_are_safe() {
        for (action, key) in [("ignored", "form_ignored"), ("approve", "form_submitted"), ("reject", "form_submitted")] {
            let response = format!(r#"{{"action":"{action}"}}"#);
            for payload in [response.clone(), format!(r#"{{"message":3,"response":{response}}}"#)] {
                assert_eq!(readable_body(&format!("Form response:{payload}\nAgent guidance")), crate::i18n::t(key));
            }
        }
        let mask = "\u{2022}".repeat(6);
        for payload in [
            r#"{"values":{"code":{"text":"123456"}}}"#,
            r#"{"values":{"answer":{"other":"123456"}}}"#,
            r#"{"fields":[{"id":"answer","label":"Verification code"}],"response":{"values":{"answer":{"text":"123456"}}}}"#,
        ] {
            assert_eq!(readable_body(&format!("Form response: {payload}")), format!("1{mask}6"));
        }
        for payload in [
            r#"{"values":{"api_token":{"text":"abc"}}}"#,
            r#"{"fields":[{"id":"answer","kind":"password"}],"values":{"answer":{"text":"private"}}}"#,
            r#"{"values":{"answer":{"text":"private","secret_ref":"private-ref"}}}"#,
        ] {
            assert_eq!(readable_body(&format!("Form response: {payload}")), mask);
        }
        // A 24-character credential keeps 24 / 6 = 4 characters at each end,
        // as on the submitted card (forms::shown_answer).
        assert_eq!(readable_body(r#"Form response: {"values":{"why":{"text":"abcd1234567890123456wxyz"}}}"#), format!("abcd{mask}wxyz"));
        assert_eq!(readable_body(r#"Form response: {"fields":[{"id":"postal","label":"Postal code"}],"values":{"postal":{"text":"018956"}}}"#), "018956");
        assert_eq!(readable_body(r#"Form response: {"values":{"token":{"secret_ref":"private-ref"}}}"#), crate::i18n::t("form_submitted"));
        assert_eq!(readable_body("Form response: []"), crate::i18n::t("form_submitted"));
        // FEN-979: picked options read as their labels; without fields they can't.
        let fields = r#""fields":[{"id":"checks","kind":"multi","options":[{"id":"picker","label":"File picker"},{"id":"drop","label":"Drag and drop"}]},{"id":"note","kind":"text"}]"#;
        assert_eq!(readable_body(&format!(r#"Form response: {{{fields},"values":{{"checks":{{"picks":["picker","drop"]}},"note":{{"text":"paste needs a real keyboard"}}}}}}"#)), "File picker, Drag and drop\npaste needs a real keyboard");
        assert_eq!(readable_body(r#"Form response: {"values":{"checks":{"picks":["picker"]}}}"#), crate::i18n::t("form_submitted"));
    }

    #[test]
    fn form_responses_read_as_words() {
        let done = r#"Form response: {"action":"done","by":"jordanlee","at":"2026-12-02T14:58:42Z"}"#;
        assert_eq!(readable_body(done), crate::i18n::t("form_done"));
        let cannot = "Form response: {\"action\":\"cannot\",\"by\":\"a\",\"at\":\"x\"}\nThe person cannot complete this action.";
        assert_eq!(readable_body(cannot), crate::i18n::t("form_ignored"));
        let typed = r#"Form response: {"values":{"why":{"text":"Use Codex"},"pick":{"picks":["b"],"other":"Both"}},"by":"a","at":"x"}"#;
        let text = readable_body(typed);
        assert!(text.contains("Use Codex") && text.contains("Both") && !text.contains('{'), "{text}");
        let picks = r#"Form response: {"values":{"pick":{"picks":["b"]}},"by":"a","at":"x"}"#;
        assert_eq!(readable_body(picks), crate::i18n::t("form_submitted"));
        let channel = r#"Form response: {"message":3,"response":{"action":"done","by":"a","at":"x"}}"#;
        assert_eq!(readable_body(channel), crate::i18n::t("form_done"));
        assert_eq!(readable_body("**Done.** Pushed"), "**Done.** Pushed");
        assert_eq!(readable_body("Form response: not json"), crate::i18n::t("form_submitted"));
    }
}
