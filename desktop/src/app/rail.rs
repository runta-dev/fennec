use super::*;
use crate::ui::Hairline as _;
pub(crate) const RAIL_WIDTH: f32 = crate::app_preferences::RAIL_DEFAULT as f32;
pub(crate) const TITLEBAR_HEIGHT: f32 = 46.0;
pub(super) const ROW_INSET: f32 = 12.0;
pub(super) const OTHER_ROW_HEIGHT: f32 = 30.0;
/// The space between two rows of the session list.
pub(super) const ROW_GAP: f32 = 2.0;
pub(super) const OTHER_ICON: f32 = 16.0;
pub(super) const ROW_GLYPH: f32 = 12.0;
#[derive(Debug, PartialEq)]
pub(super) enum RowIcon {
    /// The agent's own icon (Claude, Codex, Kimi…).
    Agent(String),
    /// The foreground program's, as its tab shows it.
    Program,
}

/// FEN-749, FEN-875: a one-line sidebar row: 1 px border + 7 px padding = 8 px
/// inset (aligned with the avatar inset), with the 12 pt artwork
/// centered in its 16 pt box (aligned with the group labels at +10 px).
fn rail_compact_row(icon: impl IntoElement, name: SharedString, bright: bool) -> Div {
    h_flex()
        .h(px(OTHER_ROW_HEIGHT))
        .px(px(7.0))
        .border_1()
        .border_color(transparent_black())
        .gap(px(8.0))
        .rounded(px(7.0))
        .child(
            div()
                .size(px(OTHER_ICON))
                .flex_none()
                .flex()
                .items_center()
                .justify_center()
                .child(icon),
        )
        .child(
            div()
                .flex_1()
                .min_w_0()
                .truncate()
                .text_size(px(13.0))
                .text_color(if bright { c("f_text") } else { c("f_muted") })
                .child(name),
        )
}

/// Sessions and sub-agents share the same hit area, selection and activity marks.
pub(super) fn session_row(
    id: String,
    icon: AnyElement,
    title: SharedString,
    state: State,
    selected: bool,
    highlighted: bool,
) -> Stateful<Div> {
    let status = match state {
        State::Working => Some(ui::activity_spinner(SharedString::from(format!(
            "{id}-spinner"
        )))),
        State::NeedsYou => {
            Some(ui::icon("status-you", ui::SPINNER_SIZE, c("orange")).into_any_element())
        }
        State::Done => Some(
            div()
                .debug_selector(|| "rail-unread".into())
                .size(px(7.0))
                .rounded_full()
                .bg(c("done"))
                .into_any_element(),
        ),
        _ => None,
    };
    rail_compact_row(icon, title, selected)
        .child(
            div()
                .size(px(ui::SPINNER_SIZE))
                .flex_none()
                .flex()
                .items_center()
                .justify_center()
                .children(status),
        )
        .id(SharedString::from(id))
        .w_full()
        .flex_none()
        .cursor_pointer()
        .when(selected || highlighted, |d| d.bg(c("f_field")))
        .hover(|d| d.bg(c("f_line")))
}

fn new_session_button() -> Stateful<Div> {
    let text = c("f_text");
    let shade = |amount| c("f_card").blend(text.opacity(amount));
    let button = h_flex()
        .id("start-session")
        .h(px(32.0))
        .px(px(12.0))
        .gap(px(7.0))
        .rounded(px(ui::CONTROL_RADIUS))
        .bg(shade(0.055))
        .border_1()
        .border_color(shade(0.13))
        .text_color(text.opacity(0.8))
        .text_size(px(14.0))
        .font_weight(FontWeight::MEDIUM)
        .cursor_pointer()
        .hover(|s| s.bg(shade(0.10)).text_color(text))
        .active(|s| s.bg(shade(0.032)))
        .child(ui::icon("plus", 15.0, c("f_muted")))
        .child(t("new_session"));
    ui::key_stop(button, ui::tab_tier::PANE, false)
}

impl FennecWindow {
    pub(super) fn home_route(&self) -> Option<Route> {
        self.search_hits("")
            .first()
            .map(|s| Route::Session(s.address.clone()))
    }

    pub(super) fn go_home(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if let Some(route) = self.home_route() {
            self.go(route, window, cx);
        } else {
            self.route = None;
            cx.notify();
        }
    }

    pub(super) fn session_home(&self, cx: &mut Context<Self>) -> AnyElement {
        v_flex()
            .flex_1()
            .h_full()
            .items_center()
            .justify_center()
            .child(
                new_session_button().on_click(cx.listener(
                    |this, _, window, cx| {
                        let size = window.viewport_size();
                        this.open_new_session_menu(
                            point(size.width * 0.5, size.height * 0.45),
                            window,
                            cx,
                        );
                    },
                )),
            )
            .into_any_element()
    }

    pub(super) fn focus_search(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.search.read(cx).focus_handle(cx).focus(window, cx);
        cx.notify();
    }
    pub(super) fn search_hits(&self, query: &str) -> Vec<&Session> {
        self.placed(sessions::visible_sessions(&self.sessions))
            .into_iter()
            .filter(|s| {
                let key = s.address.strip_prefix("local:").unwrap_or(&s.address);
                let duplicate = self.activity[key]["session_duplicate_of"].as_str();
                !duplicate.is_some_and(|id| self.sessions.iter().any(|cloud| cloud.address == id))
                    && (query.is_empty()
                        || self.other_row_face(s).0.to_lowercase().contains(query)
                        || s.name.to_lowercase().contains(query)
                        || sessions::agent_name(&s.agent)
                            .to_lowercase()
                            .contains(query))
            })
            .collect()
    }

    pub(super) fn open_search_hit(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let hits = self.search_hits(&self.query(cx));
        if let Some(session) = hits.get(self.search_pick.min(hits.len().saturating_sub(1))) {
            self.go(Route::Session(session.address.clone()), window, cx);
        }
    }

    fn rail_top(&self, count: usize, cx: &mut Context<Self>) -> impl IntoElement {
        let plus = ui::key_stop(
            ui::icon_button("rail-new-session", "plus"),
            ui::tab_tier::RAIL_TOP,
            true,
        )
        .debug_selector(|| "rail-new-session".into())
        .when(self.context_menu_for_new_session(), |d| d.bg(c("f_line")))
        .on_click(cx.listener(|this, event: &ClickEvent, window, cx| {
            let at = match event {
                ClickEvent::Mouse(m) => m.up.position,
                _ => window.mouse_position(),
            };
            this.open_new_session_menu(at, window, cx);
        }));
        h_flex()
            .id("rail-top")
            .debug_selector(|| "rail-top".into())
            .w_full()
            .h(px(TITLEBAR_HEIGHT))
            .flex_none()
            .pl(px(88.0))
            .pr(px(10.0))
            .gap(px(4.0))
            .on_mouse_down(MouseButton::Left, ui::drag_titlebar)
            .child(
                h_flex()
                    .flex_1()
                    .min_w_0()
                    .gap(px(6.0))
                    .text_size(px(12.0))
                    .text_color(c("f_muted"))
                    .child(div().min_w_0().truncate().child(t("rail_sessions")))
                    .child(div().flex_none().child(count.to_string())),
            )
            .child(
                ui::key_stop(
                    ui::icon_button("rail-search", "search"),
                    ui::tab_tier::RAIL_TOP,
                    true,
                )
                .debug_selector(|| "rail-search".into())
                .when(self.search_shown_flag(), |d| d.bg(c("f_line")))
                .on_click(cx.listener(|this, _, window, cx| this.toggle_search(window, cx))),
            )
            .child(plus)
    }

    /// Whether the sidebar shows its search field: while it has the cursor
    /// or holds a query. Set each frame by `rail` (focus needs the window).
    fn search_shown_flag(&self) -> bool {
        self.search_shown.get()
    }

    /// The search button: shows the field with the cursor in it, or, when
    /// it is already up, clears and hides it.
    fn toggle_search(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if self.search_shown.get() {
            self.search.update(cx, |s, cx| s.set_value("", window, cx));
            self.focus.focus(window, cx);
            self.search_shown.set(false);
            cx.notify();
        } else {
            self.focus_search(window, cx);
        }
    }
    pub(super) fn leave_search(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.search_shown.set(false);
        if let Some(Route::Session(id)) = &self.route {
            self.pending_focus = Some(self.shown_tab(id));
        } else {
            self.focus.focus(window, cx);
        }
        cx.notify();
    }

    fn search_field(&self) -> Stateful<Div> {
        h_flex()
            .id("rail-search-field")
            .debug_selector(|| "rail-search-field".into())
            .w_full()
            .h(px(30.0))
            .px(px(10.0))
            .gap(px(7.0))
            .rounded(px(15.0))
            .bg(c("f_line"))
            .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
            .child(ui::icon("search", 13.0, c("f_muted")))
            .child(
                div()
                    .flex_1()
                    .min_w_0()
                    .text_size(px(12.5))
                    .child(Input::new(&self.search)),
            )
            .child(
                div()
                    .text_size(px(11.0))
                    .text_color(c("f_muted"))
                    .child("⌘K"),
            )
    }
    fn rail_footer(&self, cx: &mut Context<Self>) -> impl IntoElement {
        let name = self.author();
        let avatar = account_avatar(&name, self.app_preferences.account_avatar(), 30.0);
        let settings_shown = self.route == Some(Route::AppSettings);
        h_flex()
            .id("rail-footer")
            .debug_selector(|| "rail-footer".into())
            .w_full()
            .h(px(56.0))
            .flex_none()
            .px(px(14.0))
            .gap(px(10.0))
            .child(div().flex_none().child(avatar))
            .child(
                div()
                    .flex_1()
                    .min_w_0()
                    .truncate()
                    .text_size(px(13.5))
                    .font_weight(FontWeight::MEDIUM)
                    .child(name),
            )
            .child(
                ui::key_stop(
                    ui::icon_button("rail-settings", "gear"),
                    ui::tab_tier::RAIL_FOOT,
                    true,
                )
                .debug_selector(|| "rail-settings".into())
                .when(settings_shown, |d| d.bg(c("f_line")))
                .on_click(cx.listener(|this, _, window, cx| this.open_app_settings(window, cx))),
            )
    }
    pub(super) fn rail(&self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let route = self.route.clone();
        let width = self.rail_width(window);
        let query = self.query(cx);
        let focused = self.search.read(cx).focus_handle(cx).is_focused(window);
        self.search_shown.set(focused || !query.is_empty());
        let hits = self.rail_rows(&query);
        let dragged = self.rail_reorder.dragged();
        let picked = self.search_pick.min(hits.len().saturating_sub(1));
        let rows = hits
            .into_iter()
            .enumerate()
            .map(|(i, s)| {
                let (title, row_icon) = self.other_row_face(s);
                let title = SharedString::from(title);
                let address = s.address.clone();
                let selected = matches!(&route, Some(Route::Session(a)) if a == &address);
                let key = s.address.strip_prefix("local:").unwrap_or(&s.address);
                let icon = match row_icon {
                    RowIcon::Agent(agent) => {
                        ui::agent_icon(&agent, ROW_GLYPH / ui::agent_icon_fill(&agent))
                    }
                    RowIcon::Program => {
                        let fill = self.program(key)["icon"]
                            .as_str()
                            .map_or(ui::LUCIDE_FILL, ui::program_icon_fill);
                        self.program_icon(key, &s.agent, ROW_GLYPH / fill)
                    }
                };
                let row = session_row(
                    format!("rail-session-{}", s.address),
                    icon,
                    title.clone(),
                    s.state,
                    selected,
                    focused && !query.is_empty() && i == picked,
                );
                let offset = self.rail_reorder.offset(&address);
                let row = self
                    .context_row(row, context_menu::Target::OtherSession(address.clone()), cx)
                    .debug_selector(|| format!("rail-session-{address}"))
                    .relative()
                    .top(px(offset))
                    .when(dragged == Some(&address), |d| d.opacity(0.4))
                    // A filtered list has no places to drag between.
                    .when(query.is_empty(), |d| {
                        d.on_drag(
                            rail_reorder::SessionDrag {
                                key: address.clone(),
                                title: title.clone(),
                            },
                            |drag, _, _, cx| cx.new(|_| drag.clone()),
                        )
                    });
                row.on_click(cx.listener(move |this, event: &ClickEvent, window, cx| {
                        if !event.is_right_click() && !event.modifiers().control {
                            this.go(Route::Session(address.clone()), window, cx);
                        }
                    }))
                    .into_any_element()
            })
            .collect::<Vec<_>>();
        let search_shown = self.search_shown.get();
        v_flex()
            .id("rail")
            .debug_selector(|| "rail".into())
            .relative()
            .w(px(width))
            .h_full()
            .flex_none()
            // FEN-308: one hairline between the sidebar and the content.
            .sep_r()
            .items_center()
            .child(self.rail_top(rows.len(), cx))
            .when(search_shown, |d| {
                d.child(
                    div()
                        .w_full()
                        .flex_none()
                        .px(px(ROW_INSET))
                        .pb(px(6.0))
                        .child(self.search_field()),
                )
            })
            .child(
                v_flex()
                    .id("session-list")
                    .w_full()
                    .flex_1()
                    .min_h_0()
                    .px(px(ROW_INSET))
                    .gap(px(ROW_GAP))
                    .overflow_y_scroll()
                    .track_scroll(&self.rail_reorder.scroll)
                    .on_drag_move::<rail_reorder::SessionDrag>(cx.listener(Self::drag_session))
                    .on_drop(cx.listener(Self::drop_session))
                    .children(rows),
            )
            .child(self.rail_footer(cx))
            // FEN-304: drag the right edge to resize, double-click for the default.
            .child(self.rail_resize_handle(rail_resize::Side::Sessions, cx))
    }
    pub(super) fn other_row_face(&self, s: &sessions::Session) -> (String, RowIcon) {
        let key = s.address.strip_prefix("local:").unwrap_or(&s.address);
        let path = self
            .directories
            .get(key)
            .filter(|p| !p.is_empty())
            .map(String::as_str)
            .unwrap_or(&s.directory);
        let title = sessions::session_title(s, path);
        let icon = match sessions::agent_icon(&s.agent) {
            Some(_) => RowIcon::Agent(s.agent.clone()),
            None => RowIcon::Program,
        };
        (title, icon)
    }
}
pub(crate) fn account_avatar(name: &str, picture: Option<Arc<Image>>, size: f32) -> AnyElement {
    let circle = div()
        .size(px(size))
        .flex_none()
        .rounded_full()
        .overflow_hidden();
    if let Some(picture) = picture {
        return circle
            .debug_selector(|| "account-avatar-picture".into())
            .bg(c("f_line"))
            .child(
                img(picture)
                    .size(px(size))
                    .rounded_full()
                    .object_fit(ObjectFit::Fill),
            )
            .into_any_element();
    }
    let initial = name
        .chars()
        .next()
        .map(|ch| ch.to_uppercase().collect::<String>())
        .unwrap_or_default();
    circle
        .debug_selector(|| "account-avatar-initial".into())
        .bg(c("orange"))
        .flex()
        .items_center()
        .justify_center()
        .text_size(px((size * 0.43).round()))
        .font_weight(FontWeight::SEMIBOLD)
        .text_color(gpui::white())
        .child(initial)
        .into_any_element()
}
