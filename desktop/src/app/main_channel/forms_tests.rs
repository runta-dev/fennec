use super::{FennecWindow, form_label, form_values};
use crate::{board, app::Route};
use gpui::{Entity, Modifiers, TestAppContext, VisualTestContext, px, size};
use gpui_base::input::InputEvent;

#[gpui::test]
fn context_click_on_form_option_does_not_answer(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    let at = cx.debug_bounds("form-1-region-a").unwrap().center();
    for (button, modifiers) in [
        (gpui::MouseButton::Right, Modifiers::default()),
        (gpui::MouseButton::Left, Modifiers { control: true, ..Modifiers::default() }),
    ] {
        cx.simulate_mouse_down(at, button, modifiers);
        cx.simulate_mouse_up(at, button, modifiers);
        cx.run_until_parked();
        app.read_with(cx, |app, _| {
            assert_eq!(app.message_menu_open(), Some(1));
            let drafts = app.main.forms.borrow();
            assert_eq!(drafts[&("forms".into(), 1)].step, 0);
            assert!(drafts[&("forms".into(), 1)].values.is_empty());
        });
        cx.simulate_keystrokes("escape");
        cx.run_until_parked();
    }
}

#[gpui::test]
fn closed_form_releases_focus_and_cannot_advance(cx: &mut TestAppContext) {
    use gpui::Focusable as _;
    let (app, cx) = window(cx);
    let input = app.read_with(cx, |app, _| app.main.forms.borrow()[&("forms".into(), 1)].inputs["region"].clone());
    cx.update(|window, cx| {
        input.read(cx).focus_handle(cx).focus(window, cx);
        app.update(cx, |app, cx| {
            app.main.channel.messages[0].form.as_mut().unwrap().state = "closed".into();
            cx.notify();
        });
    });
    cx.run_until_parked();
    cx.update(|window, cx| {
        assert!(!input.read(cx).focus_handle(cx).is_focused(window));
        assert!(app.read(cx).main.input.read(cx).focus_handle(cx).is_focused(window));
    });
    let option = cx.debug_bounds("form-1-region-a").unwrap().center();
    cx.simulate_click(option, Modifiers::default());
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        let drafts = app.main.forms.borrow();
        assert_eq!(drafts[&("forms".into(), 1)].step, 0);
        assert!(drafts[&("forms".into(), 1)].values.is_empty());
    });
    assert!(cx.debug_bounds("form-send-1").is_none());
}

#[gpui::test]
fn single_choice_advances_without_submit_button(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    assert!(cx.debug_bounds("form-send-1").is_none());
    let option = cx.debug_bounds("form-1-region-a").unwrap().center();
    cx.simulate_click(option, Modifiers::default());
    cx.run_until_parked();
    app.read_with(cx, |app, _| assert_eq!(app.main.forms.borrow()[&("forms".into(), 1)].step, 1));
    assert!(cx.debug_bounds("form-input-1-name").is_some());
}

#[gpui::test]
fn settled_forms_stop_drawing_native_carets(cx: &mut TestAppContext) {
    use gpui::Focusable as _;
    use gpui_base::input::native_caret;
    let previous = native_caret::enabled();
    native_caret::set_enabled(true);
    let (app, cx) = window(cx);
    for kind in ["single", "multi", "text"] {
        for state in ["submitted", "closed"] {
            cx.update(|window, cx| app.update(cx, |app, cx| {
                let form = app.main.channel.messages[0].form.as_mut().unwrap();
                form.state = "pending".into();
                form.fields[0].kind = kind.into();
                window.activate_window();
                cx.notify();
            }));
            cx.run_until_parked();
            let input = app.read_with(cx, |app, _| app.main.forms.borrow()[&("forms".into(), 1)].inputs["region"].clone());
            cx.update(|window, cx| input.read(cx).focus_handle(cx).focus(window, cx));
            cx.run_until_parked();
            assert!(native_caret::carets().iter().any(|caret| caret.input == input.entity_id()));
            cx.update(|_, cx| app.update(cx, |app, cx| {
                app.main.channel.messages[0].form.as_mut().unwrap().state = state.into();
                cx.notify();
            }));
            cx.run_until_parked();
            cx.update(|window, cx| {
                assert!(!native_caret::carets().iter().any(|caret| caret.input == input.entity_id() && caret.focus.is_focused(window)));
                assert!(app.read(cx).main.input.read(cx).focus_handle(cx).is_focused(window));
            });
        }
    }
    native_caret::set_enabled(previous);
}

fn window(cx: &mut TestAppContext) -> (Entity<FennecWindow>, &mut VisualTestContext) {
    cx.update(gpui_base::init);
    let (app, cx) = cx.add_window_view(|window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.board_scope = None;
        app.projects = vec![board::Project { id: "forms".into(), name: "Forms".into(), key: "FORM".into(), ..Default::default() }];
        app.route = Some(Route::Project("forms".into()));
        app.main.switch_channel(crate::app::request_attachments::main_draft("forms"), window, cx);
        app.main.project = Some("forms".into());
        app.main.polling = Some("forms".into());
        app.main.loaded = true;
        let form = serde_json::json!({"kind":"form","state":"pending","stepwise":true,"fields":[
            {"id":"region","kind":"single","label":"Recovery method","required":true,"other":true,"options":[
                {"id":"a","label":"Reconnect the SSD"},
                {"id":"b","label":"Restore the latest backup to a new directory, verify every repository and route the service to the recovered copy without losing existing data. 从备份恢复到新目录，核对仓库后再切换服务，保留现有数据。"},
                {"id":"c","label":"Wait"}]},
            {"id":"name","kind":"text","label":"Your name","required":true}
        ]});
        app.show_main(board::MainChannel { messages: vec![board::MainMessage {
            id: 1, author: "owner".into(), agent: true, body: "Choose a recovery method.".into(),
            form: Some(serde_json::from_value(form).unwrap()), ..Default::default()
        }], next: 2, ..Default::default() }, false, cx);
        app
    });
    cx.simulate_resize(size(px(1000.0), px(900.0)));
    cx.run_until_parked();
    (app, cx)
}

#[gpui::test]
fn form_long_labels_wrap_and_letters_align(cx: &mut TestAppContext) {
    let (_app, cx) = window(cx);
    let short = cx.debug_bounds("form-label-1-region-a").unwrap();
    let long = cx.debug_bounds("form-label-1-region-b").unwrap();
    let row = cx.debug_bounds("form-1-region-b").unwrap();
    assert_eq!(short.left(), long.left());
    assert!(long.size.height > short.size.height);
    assert!(long.right() <= row.right());
    for selector in ["form-letter-1-region-a", "form-letter-1-region-b", "form-letter-1-region-c"] {
        assert_eq!(cx.debug_bounds(selector).unwrap().size.width, px(24.0));
    }
    assert!(cx.debug_bounds("form-input-1-region").is_some());
}

#[gpui::test]
fn form_other_is_directly_editable_and_enter_advances(cx: &mut TestAppContext) {
    use gpui::Focusable as _;
    let (app, cx) = window(cx);
    let input = app.read_with(cx, |app, _| app.main.forms.borrow()[&("forms".into(), 1)].inputs["region"].clone());
    cx.update(|window, cx| input.update(cx, |input, cx| input.set_value("Old answer", window, cx)));
    cx.run_until_parked();
    cx.update(|window, cx| {
        input.read(cx).focus_handle(cx).focus(window, cx);
        input.update(cx, |input, cx| {
        input.set_value("Another recovery method", window, cx);
        cx.emit(InputEvent::Change);
        cx.emit(InputEvent::PressEnter { secondary: false, shift: false });
        });
    });
    cx.run_until_parked();
    app.read_with(cx, |app, cx| {
        let drafts = app.main.forms.borrow();
        let draft = &drafts[&("forms".into(), 1)];
        assert_eq!(draft.step, 1);
        let form = app.main.channel.messages[0].form.as_ref().unwrap();
        let (values, _) = form_values(draft, &form.fields[..1], cx).unwrap();
        assert_eq!(values["region"].other, "Another recovery method");
        assert!(values["region"].picks.is_empty());
    });
    assert!(cx.debug_bounds("form-input-1-name").is_some());
    cx.update(|window, cx| assert!(app.read(cx).main.input.read(cx).focus_handle(cx).is_focused(window)));
}

#[gpui::test]
fn form_multi_keeps_other_with_selected_options(cx: &mut TestAppContext) {
    let (app, cx) = window(cx);
    cx.update(|window, cx| app.update(cx, |app, cx| {
        let mut form = app.main.channel.messages[0].form.clone().unwrap();
        form.fields[0].kind = "multi".into();
        let mut drafts = app.main.forms.borrow_mut();
        let draft = drafts.get_mut(&("forms".into(), 1)).unwrap();
        draft.inputs["region"].update(cx, |input, cx| input.set_value("Additional region", window, cx));
        draft.values.entry("region".into()).or_default().picks = vec!["a".into(), "c".into()];
        let (values, _) = form_values(draft, &form.fields[..1], cx).unwrap();
        assert_eq!(values["region"].picks, ["a", "c"]);
        assert_eq!(values["region"].other, "Additional region");
        draft.values.get_mut("region").unwrap().picks.clear();
        assert!(form_values(draft, &form.fields[..1], cx).is_some());
    }));
}

#[gpui::test]
fn form_carets_match_composer_across_themes(cx: &mut TestAppContext) {
    use gpui::Focusable as _;
    use gpui_base::input::native_caret;
    let previous_theme = crate::settings::get().dark;
    let previous_native = native_caret::enabled();
    let (app, cx) = window(cx);
    native_caret::set_enabled(true);
    for dark in [true, false] {
        crate::settings::set_dark(dark);
        cx.update(|window, cx| app.update(cx, |app, cx| {
            app.sync_input_styles(cx);
            window.activate_window();
            cx.notify();
        }));
        for (step, field) in ["region", "name"].into_iter().enumerate() {
            cx.update(|_, cx| app.update(cx, |app, cx| {
                app.main.forms.borrow_mut().get_mut(&("forms".into(), 1)).unwrap().step = step;
                cx.notify();
            }));
            cx.run_until_parked();
            let targets = app.read_with(cx, |app, cx| {
                let input = app.main.forms.borrow()[&("forms".into(), 1)].inputs[field].clone();
                [
                    (app.main.input.entity_id(), app.main.input.read(cx).focus_handle(cx)),
                    (input.entity_id(), input.read(cx).focus_handle(cx)),
                ]
            });
            let mut widths = Vec::new();
            for (id, focus) in targets {
                cx.update(|window, cx| focus.focus(window, cx));
                cx.run_until_parked();
                let caret = native_caret::carets().into_iter().find(|caret| caret.input == id).unwrap();
                assert_eq!(caret.color, crate::ui::c("f_text"));
                assert_eq!(caret.bounds.len(), 1);
                widths.push(caret.bounds[0].size.width);
            }
            assert_eq!(widths[0], widths[1]);
        }
    }
    crate::settings::set_dark(previous_theme);
    native_caret::set_enabled(previous_native);
}

/// FEN-643: a task card's secondary button reads Ignore and its settled badge
/// Ignored, in English and Chinese; what the agent gets is still "cannot".
#[test]
fn task_cannot_reads_as_ignore() {
    use crate::i18n::text_in;
    assert_eq!(text_in("form_ignore", "en-US"), "Ignore");
    assert_eq!(text_in("form_ignore", "zh-CN"), "\u{5ffd}\u{7565}");
    assert_eq!(text_in("form_ignored", "en-US"), "Ignored");
    assert_eq!(text_in("form_ignored", "zh-CN"), "\u{5df2}\u{5ffd}\u{7565}");
    let catalog = include_str!("../../../../native/macos/UI/translations.json");
    assert!(!catalog.contains("Can't do it") && !catalog.contains("form_cannot"));
    let form = board::MessageForm {
        kind: "task".into(),
        state: "answered".into(),
        response: Some(board::FormResponse { action: "cannot".into(), ..Default::default() }),
        ..Default::default()
    };
    assert_eq!(form_label(&form), crate::i18n::t("form_ignored"));
}
