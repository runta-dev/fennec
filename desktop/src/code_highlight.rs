use std::{
    collections::{HashMap, VecDeque},
    ops::Range,
    sync::{LazyLock, Mutex},
    time::{Duration, Instant},
};

use gpui::{App, HighlightStyle, SharedString, rgb};
use gpui_base::text::{CodeBlock, TextViewDefaults};
use syntect::{
    parsing::{ParseState, Scope, ScopeStack, SyntaxSet},
    util::LinesWithEndings,
};

static SYNTAXES: LazyLock<SyntaxSet> = LazyLock::new(SyntaxSet::load_defaults_newlines);
static CACHE: Mutex<VecDeque<Entry>> = Mutex::new(VecDeque::new());
const MAX_CODE_BYTES: usize = 64 * 1024;
const MAX_LINE_BYTES: usize = 4096;
const MAX_ENTRIES: usize = 16;
const PARSE_BUDGET: Duration = Duration::from_millis(4);

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Token {
    Comment,
    String,
    Number,
    Keyword,
    Function,
    Type,
    Variable,
}

type Tokens = Vec<(Range<usize>, Token)>;

struct Entry {
    language: String,
    source: SharedString,
    complete: usize,
    parser: ParseState,
    scopes: ScopeStack,
    tokens: Tokens,
    visible: Tokens,
    names: HashMap<Scope, Option<Token>>,
}

pub fn install(cx: &mut App) {
    let ready = cx.background_executor().spawn(async {
        LazyLock::force(&SYNTAXES);
        for name in [
            "sh", "py", "rs", "js", "json", "go", "yaml", "html", "css", "sql",
        ] {
            let _ = parse(
                name,
                "# comment\nconst name = \"hello\";\nfunction call(value) { return 42; }\n".into(),
            );
        }
    });
    cx.spawn(async move |cx| {
        ready.await;
        let _ = cx.update(|cx| {
            TextViewDefaults::global(cx)
                .with_code_block_highlighter(|code| highlight(code, false))
                .with_dark_code_block_highlighter(|code| highlight(code, true))
                .install(cx);
            cx.refresh_windows();
        });
    })
    .detach();
}

fn language(language: &str) -> String {
    let name = language
        .split_whitespace()
        .next()
        .unwrap_or("")
        .to_ascii_lowercase();
    match name.as_str() {
        "bash" | "shell" | "shellscript" | "zsh" => "sh",
        "javascript" | "jsx" | "typescript" | "ts" | "tsx" => "js",
        "python" | "python3" | "py3" => "py",
        "rust" => "rs",
        "c++" => "cpp",
        "csharp" | "c#" => "cs",
        "yml" => "yaml",
        "golang" => "go",
        _ => &name,
    }
    .to_owned()
}

fn token(scope: Scope) -> Option<Token> {
    let name = scope.build_string();
    if name.starts_with("comment") {
        Some(Token::Comment)
    } else if name.starts_with("string") {
        Some(Token::String)
    } else if name.starts_with("constant") || name.starts_with("support.constant") {
        Some(Token::Number)
    } else if name.starts_with("keyword") || name.starts_with("storage") {
        Some(Token::Keyword)
    } else if name.starts_with("entity.name.function")
        || name.starts_with("support.function")
        || name.starts_with("variable.function")
    {
        Some(Token::Function)
    } else if name.starts_with("entity.name.type")
        || name.starts_with("entity.name.class")
        || name.starts_with("entity.name.tag")
        || name.starts_with("support.type")
    {
        Some(Token::Type)
    } else if name.starts_with("variable") || name.starts_with("entity.other.attribute-name") {
        Some(Token::Variable)
    } else {
        None
    }
}

fn push(
    tokens: &mut Tokens,
    range: Range<usize>,
    scopes: &ScopeStack,
    names: &mut HashMap<Scope, Option<Token>>,
) {
    if range.is_empty() {
        return;
    }
    let kind = scopes
        .scopes
        .iter()
        .rev()
        .find_map(|scope| *names.entry(*scope).or_insert_with(|| token(*scope)));
    if let Some(kind) = kind {
        if let Some((previous, previous_kind)) = tokens.last_mut()
            && *previous_kind == kind
            && previous.end == range.start
        {
            previous.end = range.end;
            return;
        }
        tokens.push((range, kind));
    }
}

fn parse(language: &str, source: SharedString) -> Tokens {
    if source.len() > MAX_CODE_BYTES {
        return Vec::new();
    }
    let Some(syntax) = SYNTAXES
        .find_syntax_by_token(language)
        .or_else(|| SYNTAXES.find_syntax_by_extension(language))
    else {
        return Vec::new();
    };
    let mut cache = CACHE.lock().unwrap_or_else(|error| error.into_inner());
    if let Some(index) = cache
        .iter()
        .position(|entry| entry.language == language && entry.source == source)
    {
        let entry = cache.remove(index).unwrap();
        let tokens = entry.visible.clone();
        cache.push_front(entry);
        return tokens;
    }
    let previous = cache.iter().position(|entry| {
        entry.language == language
            && entry.complete > 0
            && source.starts_with(&entry.source[..entry.complete])
    });
    let mut entry = previous
        .and_then(|index| cache.remove(index))
        .unwrap_or_else(|| Entry {
            language: language.to_owned(),
            source: "".into(),
            complete: 0,
            parser: ParseState::new(syntax),
            scopes: ScopeStack::new(),
            tokens: Vec::new(),
            visible: Vec::new(),
            names: HashMap::new(),
        });
    let started = Instant::now();
    let mut visible = entry.tokens.clone();
    let mut offset = entry.complete;
    for line in LinesWithEndings::from(&source[entry.complete..]) {
        if line.len() > MAX_LINE_BYTES || started.elapsed() >= PARSE_BUDGET {
            break;
        }
        let mut parser = entry.parser.clone();
        let mut scopes = entry.scopes.clone();
        let Ok(operations) = parser.parse_line(line, &SYNTAXES) else {
            break;
        };
        let mut cursor = 0;
        for (index, operation) in operations {
            push(
                &mut visible,
                offset + cursor..offset + index,
                &scopes,
                &mut entry.names,
            );
            if scopes.apply(&operation).is_err() {
                return Vec::new();
            }
            cursor = index;
        }
        push(
            &mut visible,
            offset + cursor..offset + line.len(),
            &scopes,
            &mut entry.names,
        );
        offset += line.len();
        if line.ends_with('\n') {
            entry.parser = parser;
            entry.scopes = scopes;
            entry.complete = offset;
        }
    }
    entry.tokens = visible
        .iter()
        .filter(|(range, _)| range.start < entry.complete)
        .map(|(range, kind)| (range.start..range.end.min(entry.complete), *kind))
        .collect();
    entry.source = source;
    entry.visible = visible.clone();
    cache.push_front(entry);
    cache.truncate(MAX_ENTRIES);
    visible
}

fn highlight(code: &CodeBlock, dark: bool) -> Vec<(Range<usize>, HighlightStyle)> {
    let Some(name) = code.lang() else {
        return Vec::new();
    };
    parse(&language(&name), code.code())
        .into_iter()
        .map(|(range, kind)| {
            let color = match (dark, kind) {
                (true, Token::Comment) => 0x9da7b3,
                (false, Token::Comment) => 0x57606a,
                (true, Token::String) => 0xa5d6ff,
                (false, Token::String) => 0x0a3069,
                (true, Token::Number) => 0x79c0ff,
                (false, Token::Number) => 0x0550ae,
                (true, Token::Keyword) => 0xff7b72,
                (false, Token::Keyword) => 0xcf222e,
                (true, Token::Function) => 0xd2a8ff,
                (false, Token::Function) => 0x8250df,
                (true, Token::Type | Token::Variable) => 0xffa657,
                (false, Token::Type | Token::Variable) => 0x953800,
            };
            (
                range,
                HighlightStyle {
                    color: Some(rgb(color).into()),
                    ..Default::default()
                },
            )
        })
        .collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    #[ignore]
    fn measure_streaming_highlight_work() {
        let mut source = "#!/bin/sh\n".to_owned();
        let _ = parse("sh", "echo warmup\n".into());
        let mut elapsed = Vec::new();
        for line in 0..500 {
            source.push_str(&format!("printf '%s\\n' \"line {line}\"\n"));
            let started = Instant::now();
            let _ = parse("sh", source.clone().into());
            elapsed.push(started.elapsed());
        }
        elapsed.sort();
        eprintln!(
            "500 appended lines: median {:?}, p95 {:?}, max {:?}; {} bytes",
            elapsed[250],
            elapsed[475],
            elapsed[499],
            source.len()
        );
        let started = Instant::now();
        for _ in 0..1000 {
            let _ = parse("sh", source.clone().into());
        }
        eprintln!("1000 unchanged cache reads: {:?}", started.elapsed());
    }

    #[test]
    fn common_languages_and_aliases_have_colored_tokens() {
        for (language, source) in [
            ("sh", "sudo launchctl kickstart -k system/service"),
            ("bash", "if true; then echo \"hello\"; fi"),
            ("python", "def greet():\n    return \"hello\""),
            ("rust", "fn main() { let count = 42; }"),
            ("typescript", "const count = 42;"),
            ("json", "{\"hello\": true}"),
            ("go", "func main() { println(42) }"),
            ("yaml", "name: hello"),
            ("html", "<div class=\"hello\">test</div>"),
            ("css", "body { color: red; }"),
            ("sql", "SELECT name FROM users;"),
        ] {
            let block = CodeBlock::from_code(source, Some(language));
            let dark = highlight(&block, true);
            let light = highlight(&block, false);
            assert!(!dark.is_empty(), "{language}");
            assert_ne!(dark[0].1.color, light[0].1.color, "{language}");
            assert_eq!(block.code().as_ref(), source);
            for (range, _) in dark {
                assert!(source.get(range).is_some());
            }
        }
    }

    #[test]
    fn unknown_and_oversized_inputs_fall_back_to_plain_text() {
        assert!(
            highlight(
                &CodeBlock::from_code("hello", Some("unknown-language")),
                true
            )
            .is_empty()
        );
        assert!(
            highlight(
                &CodeBlock::from_code("x".repeat(MAX_CODE_BYTES + 1), Some("sh")),
                true
            )
            .is_empty()
        );
        assert!(
            highlight(
                &CodeBlock::from_code("x".repeat(MAX_LINE_BYTES + 1), Some("sh")),
                true
            )
            .is_empty()
        );
    }

    #[test]
    fn streaming_resumes_at_complete_lines_and_preserves_utf8() {
        let prefix = "#!/bin/sh\necho \"hello\"\n";
        let complete = format!("{prefix}printf '%s' 'café'\n");
        let before = parse("sh", prefix.into());
        let after = parse("sh", complete.clone().into());
        assert!(after.starts_with(&before));
        assert!(
            after
                .iter()
                .all(|(range, _)| complete.get(range.clone()).is_some())
        );
        assert_eq!(after, parse("sh", complete.into()));
    }
}
