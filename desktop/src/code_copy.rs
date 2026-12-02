use std::time::Duration;

use gpui::{
    App, AppContext, ClipboardItem, Context, InteractiveElement, IntoElement, ParentElement,
    Render, RenderOnce, SharedString, StatefulInteractiveElement, Styled, Task, Window, div, px,
};
use gpui_base::text::TextViewDefaults;

use crate::{i18n::t, ui};

pub fn install(cx: &mut App) {
    TextViewDefaults::global(cx)
        .with_code_block_actions(|block, _, _| CodeActions {
            code: block.code(),
            language: block.lang().unwrap_or_default(),
        })
        .install(cx);
}

#[derive(IntoElement)]
struct CodeActions {
    code: SharedString,
    language: SharedString,
}

impl RenderOnce for CodeActions {
    fn render(self, window: &mut Window, cx: &mut App) -> impl IntoElement {
        let state = window.use_keyed_state("code-copy-state", cx, |_, _| CodeCopy {
            code: self.code.clone(),
            copied: false,
            reset: None,
        });
        state.update(cx, |state, cx| {
            if state.code != self.code {
                state.code = self.code;
                state.copied = false;
                state.reset = None;
                cx.notify();
            }
        });
        let mut row = div()
            .debug_selector({
                let language = self.language.clone();
                move || format!("code-actions-{language}")
            })
            .flex()
            .items_center()
            .gap(px(6.))
            .font_family(".AppleSystemUIFont")
            .text_size(px(11.))
            .text_color(ui::c("f_muted"));
        if !self.language.is_empty() {
            row = row.child(self.language);
        }
        row.child(state)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use gpui::{Modifiers, MouseButton, TestAppContext, VisualTestContext, point};
    use gpui_base::text::TextView;

    struct Markdown(String);

    impl Render for Markdown {
        fn render(&mut self, _: &mut Window, _: &mut Context<Self>) -> impl IntoElement {
            div()
                .w(px(520.))
                .child(TextView::markdown("copy-fixture", self.0.clone()))
        }
    }

    fn click(selector: &'static str, cx: &mut VisualTestContext) {
        let bounds = cx.debug_bounds(selector).expect("code actions");
        let position = point(bounds.right() - px(14.), bounds.center().y);
        cx.simulate_mouse_down(position, MouseButton::Left, Modifiers::default());
        cx.simulate_mouse_up(position, MouseButton::Left, Modifiers::default());
        cx.run_until_parked();
    }

    #[gpui::test]
    fn copies_full_blocks_without_fences_and_keeps_each_button_independent(
        cx: &mut TestAppContext,
    ) {
        cx.update(|cx| {
            gpui_base::init(cx);
            install(cx);
            crate::code_highlight::install(cx);
        });
        let multiline = "printf 'hello'\n\tprintf 'indented'\n\n  echo done  ";
        let long = format!("echo {}\n    exit 0", "abcdefghij".repeat(200));
        let source = format!("```bash\n{multiline}\n```\n\n```text\n{long}\n```");
        let (_, cx) = cx.add_window_view(|_, _| Markdown(source));
        cx.run_until_parked();
        click("code-actions-bash", cx);
        assert_eq!(
            cx.update(|_, cx| cx.read_from_clipboard().unwrap().text().unwrap()),
            multiline
        );
        click("code-actions-text", cx);
        assert_eq!(
            cx.update(|_, cx| cx.read_from_clipboard().unwrap().text().unwrap()),
            long
        );
        click("code-actions-bash", cx);
        assert_eq!(
            cx.update(|_, cx| cx.read_from_clipboard().unwrap().text().unwrap()),
            multiline
        );
    }

    #[gpui::test]
    fn unlabeled_and_streaming_blocks_copy_the_current_text(cx: &mut TestAppContext) {
        cx.update(|cx| {
            gpui_base::init(cx);
            install(cx);
            crate::code_highlight::install(cx);
        });
        let (view, cx) = cx.add_window_view(|_, _| Markdown("```\nfirst".into()));
        cx.run_until_parked();
        click("code-actions-", cx);
        assert_eq!(
            cx.update(|_, cx| cx.read_from_clipboard().unwrap().text().unwrap()),
            "first"
        );
        view.update(cx, |view, cx| {
            view.0 = "```\nfirst\n  second\n```".into();
            cx.notify();
        });
        cx.run_until_parked();
        click("code-actions-", cx);
        assert_eq!(
            cx.update(|_, cx| cx.read_from_clipboard().unwrap().text().unwrap()),
            "first\n  second"
        );
    }

    #[gpui::test]
    fn styled_single_line_and_long_horizontal_code_blocks_align_and_copy(cx: &mut TestAppContext) {
        struct StyledMarkdown(String);

        impl Render for StyledMarkdown {
            fn render(&mut self, _: &mut Window, _: &mut Context<Self>) -> impl IntoElement {
                div()
                    .debug_selector(|| "code-host".into())
                    .w(px(360.))
                    .child(
                        TextView::markdown("styled-copy-fixture", self.0.clone())
                            .style(ui::markdown_style()),
                    )
            }
        }

        cx.update(|cx| {
            gpui_base::init(cx);
            install(cx);
            crate::code_highlight::install(cx);
        });
        let single = "xyz.runta.auth,com.runta.fennec.ios";
        let long = format!("curl -fsSL https://runfennec.com/{}", "segment/".repeat(40));
        let source = format!("```\n{single}\n```\n\n```bash\n{long}\n```");
        let (_, cx) = cx.add_window_view(|_, _| StyledMarkdown(source));
        cx.run_until_parked();

        let host = cx.debug_bounds("code-host").expect("code host");
        let unlabeled = cx.debug_bounds("code-actions-").expect("unlabeled actions");
        let bash = cx.debug_bounds("code-actions-bash").expect("bash actions");

        // Floating copy actions stay inside the 360 px host even when a long line
        // overflows horizontally, and unlabeled blocks stay compact (no tall header row).
        assert!(unlabeled.right() <= host.right());
        assert!(bash.right() <= host.right());
        assert!(
            bash.top() - unlabeled.top() < px(80.),
            "single-line block should not reserve an extra header row"
        );

        click("code-actions-", cx);
        assert_eq!(
            cx.update(|_, cx| cx.read_from_clipboard().unwrap().text().unwrap()),
            single
        );
        click("code-actions-bash", cx);
        assert_eq!(
            cx.update(|_, cx| cx.read_from_clipboard().unwrap().text().unwrap()),
            long
        );
    }
}

struct CodeCopy {
    code: SharedString,
    copied: bool,
    reset: Option<Task<()>>,
}

struct CopyTip;

impl Render for CopyTip {
    fn render(&mut self, _: &mut Window, _: &mut Context<Self>) -> impl IntoElement {
        div()
            .px_2()
            .py_1()
            .bg(ui::c("f_card"))
            .text_color(ui::c("f_text"))
            .text_size(px(12.))
            .child(t("code_copy"))
    }
}

impl Render for CodeCopy {
    fn render(&mut self, _: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        div()
            .flex()
            .items_center()
            .gap(px(4.))
            .children(self.copied.then(|| div().child(t("code_copied"))))
            .child(
                ui::compact_icon_button("code-copy", if self.copied { "check" } else { "copy" })
                    .tooltip(|_, cx| cx.new(|_| CopyTip).into())
                    .on_click(cx.listener(|this, _, _, cx| {
                        cx.stop_propagation();
                        cx.write_to_clipboard(ClipboardItem::new_string(this.code.to_string()));
                        this.copied = true;
                        this.reset = Some(cx.spawn(async move |this, cx| {
                            cx.background_executor().timer(Duration::from_secs(2)).await;
                            let _ = this.update(cx, |this, cx| {
                                this.copied = false;
                                cx.notify();
                            });
                        }));
                        cx.notify();
                    })),
            )
    }
}
