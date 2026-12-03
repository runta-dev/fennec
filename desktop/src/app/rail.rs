//! The sidebar, the window's left pane. FEN-106 made it a rail of queue
//! icons under a title bar across the window; FEN-287 turned the icons into
//! rows (icon, name, a second line) and FEN-304 made it resizable.
//!
//! FEN-318: three panes (sidebar | channel | project details), each with its
//! own top controls, and no title bar across the window. The sidebar's top
//! row holds the traffic lights, search (⌘K, which used to sit in the title
//! bar) and New project; then the projects, each with its channel's last
//! message as the second line and the needs-you / unread dot on its icon;
//! and at the foot who is signed in, with Settings beside the name. The
//! panes are set off by hairlines (FEN-308), never cards or margins.
use crate::ui::Hairline as _;
use super::*;

/// The sidebar's default width. FEN-287: a list of rows (icon, then the name
/// and a second line beside it, like a chat app's conversation list); it was
/// a 72 pt rail of icons lined up under the traffic lights. FEN-304: its right
/// edge drags it wider or narrower (`rail_width`, rail_resize.rs). FEN-378:
/// Grok Bot's `expandedWidth` 280 (was 232), then 320 (user asked for 40 more).
pub(crate) const RAIL_WIDTH: f32 = crate::app_preferences::RAIL_DEFAULT as f32;
/// The title bar's height; the traffic lights (y 17–29) sit in its middle.
pub(crate) const TITLEBAR_HEIGHT: f32 = 46.0;
/// The square a row's icon sits in, with room for the needs-you dot.
const RAIL_ITEM: f32 = 40.0;
/// A project icon, and a button's tile, at rest. FEN-318: larger, as in a
/// chat app's conversation list.
const RAIL_ICON: f32 = 36.0;
/// A project row: its name and the channel's last message.
const ROW_HEIGHT: f32 = 56.0;
/// The rows' inset from the sidebar's edges. FEN-378: Grok Bot's list
/// `padding-inline: 12px`; with the row's 6 and the icon box's 2 the icon
/// sits 20 from the edge, as with Grok's 8 px row padding.
const ROW_INSET: f32 = 12.0;

/// The rail's queue list: its top padding and the gap between icons, for
/// finding the slot under a dragged queue (FEN-281).
const QUEUES_PAD: f32 = 4.0;
const QUEUES_GAP: f32 = 2.0;
/// FEN-749: an Other Sessions row (agent icon, title, status) and its icon,
/// as dense as Fennec's early Sessions list (e0b8a066: 30 pt rows, 16 pt
/// agent icons, 13 pt titles); the user found 40 / 22 too loose.
const OTHER_ROW_HEIGHT: f32 = 30.0;
const OTHER_ICON: f32 = 16.0;

/// FEN-749: a one-line sidebar row, the early Sessions list's: the icon
/// at the row's padding, then the title.
fn rail_compact_row(icon: impl IntoElement, name: SharedString, bright: bool) -> Div {
    h_flex()
        .h(px(OTHER_ROW_HEIGHT))
        .px(px(8.0))
        .border_1()
        .border_color(transparent_black())
        .gap(px(9.0))
        .rounded(px(7.0))
        .child(div().size(px(OTHER_ICON)).flex_none().flex().items_center().justify_center().child(icon))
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

/// FEN-749: a sidebar group's label and count, styled as the Sessions and
/// Monitors groups' (`group_label`), its text in line with the rows' names'
/// column start (the Archived label's inset).
fn rail_group_label(key: &str, count: usize) -> Div {
    let label = if count == 0 {
        // FEN-749: the Sessions group stays for its +; no "0".
        h_flex().text_size(px(12.0)).text_color(c("f_muted")).child(t(match key {
            "other_sessions" => "rail_sessions",
            key => key,
        }))
    } else {
        FennecWindow::group_label(key, count, None)
    };
    label.px(px(ROW_INSET + 10.0)).pt(px(14.0)).pb(px(4.0))
}

pub(super) fn archived_label_optical_offset(label: SharedString, window: &Window) -> Pixels {
    let font_size = px(13.0);
    let font = gpui::font(crate::settings::get().ui_font_family.clone());
    let text_system = window.text_system();
    let line = text_system.shape_line(label.clone(), font_size, &[TextRun {
        len: label.len(),
        font: font.clone(),
        color: c("f_muted"),
        background_color: None,
        underline: None,
        strikethrough: None,
    }], None);
    let font_id = text_system.resolve_font(&font);
    let mut ink_center = text_system.x_height(font_id, font_size) / 2.0;
    if !label.is_ascii() {
        let centers: Vec<Pixels> = line.runs.iter().flat_map(|run| {
            run.glyphs.iter().filter_map(|glyph| {
                let character = label[glyph.index..].chars().next()?;
                text_system.typographic_bounds(run.font_id, font_size, character)
                    .ok().map(|bounds| bounds.center().y)
            })
        }).collect();
        if !centers.is_empty() {
            ink_center = centers.iter().copied().fold(px(0.0), |total, center| total + center)
                / centers.len() as f32;
        }
    }
    (line.ascent - line.descent) / 2.0 - ink_center
}

/// A queue being dragged to a new place in the rail (FEN-281).
#[derive(Clone)]
pub(crate) struct ProjectDrag {
    id: String,
    project: Project,
    /// The row's second line.
    detail: SharedString,
    /// The sidebar's width when the drag started.
    width: f32,
}

impl Render for ProjectDrag {
    fn render(&mut self, _: &mut Window, _: &mut Context<Self>) -> impl IntoElement {
        // Drawn where the icon was picked up (gpui keeps the pointer's offset
        // in the dragged element); the row is lifted by a shadow, the icon
        // stays flat (FEN-474).
        rail_row(
            ROW_HEIGHT,
            ui::project_icon(&self.project, RAIL_ICON),
            self.project.display_name().into(),
            Some(self.detail.clone()),
            true,
        )
        .w(px(self.width - 2.0 * ROW_INSET))
        .bg(c("f_field"))
        .shadow_lg()
    }
}

/// Dragging queues in the rail to reorder them (FEN-281).
#[derive(Default)]
pub(crate) struct RailDrag {
    /// The dragged queue and the slot it would land in.
    hover: Option<(String, usize)>,
    /// The order just dropped, shown until the board has it.
    pub(crate) pending: Option<Vec<String>>,
    scroll: ScrollHandle,
}

/// `ids` with `drag` moved to `slot` (counted without it).
fn moved(mut ids: Vec<String>, drag: &str, slot: usize) -> Vec<String> {
    if let Some(from) = ids.iter().position(|id| id == drag) {
        let id = ids.remove(from);
        ids.insert(slot.min(ids.len()), id);
    }
    ids
}

/// The hovered rail button. FEN-390: hovering only tints the row; the icon
/// no longer grows (FEN-125 scaled it by 10%).
#[derive(Default)]
pub(crate) struct RailHover {
    hovered: Option<SharedString>,
}

impl RailHover {
    fn set(&mut self, id: SharedString, hovered: bool) {
        if hovered {
            self.hovered = Some(id);
        } else if self.hovered.as_ref() == Some(&id) {
            self.hovered = None;
        }
    }

    fn is_hovered(&self, id: &str) -> bool {
        self.hovered.as_ref().is_some_and(|h| h == id)
    }
}

/// FEN-677: a project row as a Tab stop: its focus, whether the keyboard
/// focused it (the ring shows), and whether it is the search result ↑ / ↓
/// picked (lit like a hovered row).
pub(super) struct RowStop {
    focus: FocusHandle,
    ring: bool,
    picked: bool,
}

/// FEN-287: a sidebar row, as in a chat app's conversation list: the icon,
/// then the name with an optional second line (a project's description)
/// beside it. Long text ends in an ellipsis. It replaces FEN-119's hover
/// bubble, since the name is always shown.
fn rail_row(
    height: f32,
    icon: impl IntoElement,
    name: SharedString,
    detail: Option<SharedString>,
    bright: bool,
) -> Div {
    let detail = detail.filter(|d| !d.trim().is_empty());
    // FEN-677: a clear 1 px edge (inside the old 6 px inset) that turns
    // into the keyboard focus ring.
    h_flex()
        .h(px(height))
        .px(px(5.0))
        .border_1()
        .border_color(transparent_black())
        .gap(px(10.0))
        .rounded(px(8.0))
        .child(div().size(px(RAIL_ITEM)).flex_none().flex().items_center().justify_center().child(icon))
        .child(
            v_flex()
                .flex_1()
                .min_w_0()
                .gap(px(1.0))
                .child(
                    div()
                        .truncate()
                        .text_size(px(13.5))
                        .font_weight(FontWeight::MEDIUM)
                        .text_color(if bright { c("f_text") } else { c("f_muted") })
                        .child(name),
                )
                .children(detail.map(|d| {
                    div().truncate().text_size(px(12.0)).text_color(c("f_muted")).child(d)
                })),
        )
}

impl FennecWindow {
    /// The queue to come back to from settings or a terminal: the one shown,
    /// else the last one shown, else the first.
    pub(super) fn home_route(&self) -> Option<Route> {
        let id = self
            .project_id()
            .or_else(|| self.local_state.last_queue.clone())
            .filter(|id| self.projects.iter().any(|p| &p.id == id && !p.archived))
            .or_else(|| self.visible_projects().first().map(|p| p.id.clone()))?;
        Some(Route::Project(id))
    }

    pub(super) fn go_home(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        match self.home_route() {
            Some(route) => self.go(route, window, cx),
            None => {
                self.route = None;
                cx.notify();
            }
        }
    }

    /// ⌘N: a new request, from anywhere (FEN-106). FEN-298: the project's
    /// owner agent files threads, so ⌘N goes to its channel's box.
    pub(super) fn focus_new_request(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if !matches!(self.route, Some(Route::Project(_))) {
            self.go_home(window, cx);
        }
        self.close_session_modal(window, cx);
        self.main.input.read(cx).focus_handle(cx).focus(window, cx);
        cx.notify();
    }

    /// What the menu bar app asks (commands.rs). New request: the panel's Add
    /// my own agent row (JAR-13) lands in the channel's box, started with
    /// the catalog's starter text when the box holds no draft of its own.
    pub(super) fn run_command(
        &mut self,
        command: crate::commands::Command,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        match command {
            crate::commands::Command::Preview { url } => { self.open_file_preview(&url, window, cx); }
            crate::commands::Command::NewRequest { starter } => {
                self.focus_new_request(window, cx);
                let target = self.main.input.clone();
                if !starter.is_empty() && target.read(cx).value().trim().is_empty() {
                    let text = crate::i18n::t(&starter);
                    target.update(cx, |s, cx| {
                        s.set_value("", window, cx);
                        s.insert(text, window, cx);
                    });
                }
                window.activate_window();
            }
        }
    }

    /// ⌘K: search the queue's requests.
    pub(super) fn focus_search(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if !matches!(self.route, Some(Route::Project(_))) {
            self.go_home(window, cx);
        }
        self.search.read(cx).focus_handle(cx).focus(window, cx);
        cx.notify();
    }

    /// FEN-318: the sidebar's top row, where the window's title bar was. It
    /// moves the window like a native title bar, holds the traffic lights at
    /// its left (main.rs puts them at 16,17) and, at its right, search (⌘K)
    /// and New project. There is no title bar across the window: each pane
    /// has its own top controls.
    fn rail_top(&self, cx: &mut Context<Self>) -> impl IntoElement {
        h_flex()
            .id("rail-top")
            .debug_selector(|| "rail-top".into())
            .w_full()
            .h(px(TITLEBAR_HEIGHT))
            .flex_none()
            .pl(px(80.0))
            .pr(px(10.0))
            .gap(px(4.0))
            .on_mouse_down(MouseButton::Left, ui::drag_titlebar)
            .child(div().flex_1())
            .child(
                ui::key_stop(ui::icon_button("rail-search", "search"), ui::tab_tier::RAIL_TOP, true)
                    .debug_selector(|| "rail-search".into())
                    .when(self.search_shown_flag(), |d| d.bg(c("f_line")))
                    .on_click(cx.listener(|this, _, window, cx| this.toggle_search(window, cx))),
            )
            .child(
                ui::key_stop(ui::icon_button("rail-new-project", "plus"), ui::tab_tier::RAIL_TOP, true)
                    .debug_selector(|| "rail-new-project".into())
                    .on_click(cx.listener(|this, _, window, cx| this.open_new_project(window, cx))),
            )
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

    /// A project row's second line: the channel's last message, else the
    /// project's description.
    fn project_detail(&self, p: &Project) -> SharedString {
        match self.main_preview(&p.id).map(|body| super::card_preview::preview(&body).text) {
            Some(text) if !text.trim().is_empty() => text.into(),
            // A project row always has two lines, so drag slots stay
            // one height.
            _ => match p.display_description() {
                d if d.trim().is_empty() => " ".into(),
                d => d.into(),
            },
        }
    }

    /// The projects the sidebar shows for a search (`query` lowercased;
    /// empty keeps them all), in sidebar order.
    pub(super) fn search_hits(&self, query: &str) -> Vec<&Project> {
        let mut projects = self.visible_projects();
        if !query.is_empty() {
            projects.retain(|p| {
                [p.display_name(), p.display_description(), self.project_detail(p).to_string()]
                    .iter()
                    .any(|text| text.to_lowercase().contains(query))
            });
        }
        projects
    }

    /// FEN-675: Enter in search opens the first project it keeps, so ⌘K, a
    /// few letters and Enter reach a project without the mouse. The search
    /// closes and the cursor goes to that project's message box. FEN-677:
    /// with several kept, ↑ / ↓ pick which one Enter opens.
    pub(super) fn open_search_hit(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let query = self.query(cx);
        if query.is_empty() {
            return;
        }
        let Some(id) = self.search_picked(&query) else {
            return;
        };
        self.search.update(cx, |s, cx| s.set_value("", window, cx));
        self.search_shown.set(false);
        if self.route == Some(Route::Project(id.clone())) {
            self.show_channel(window, cx);
        } else {
            self.go(Route::Project(id), window, cx);
        }
    }

    /// FEN-675: Esc in an empty search closes it (the field clears itself
    /// on the first Esc) and gives the cursor back to the message box.
    pub(super) fn leave_search(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.search_shown.set(false);
        if matches!(self.route, Some(Route::Project(_))) {
            self.main.input.read(cx).focus_handle(cx).focus(window, cx);
        } else {
            self.focus.focus(window, cx);
        }
        cx.notify();
    }

    /// The project details panel's knowledge book (FEN-211): opens the
    /// current project's knowledge, or goes back to the project when it's
    /// already showing.
    fn knowledge_project(&self) -> Option<String> {
        self.project_id()
            .or_else(|| self.local_state.last_queue.clone())
            .filter(|id| self.projects.iter().any(|p| &p.id == id))
    }

    /// Opens that project's knowledge, or goes back to the project when it's
    /// already showing (the book button and ⌘⇧K, FEN-213).
    pub(super) fn toggle_knowledge(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let Some(id) = self.knowledge_project() else { return };
        let route = match self.route {
            Some(Route::Knowledge(_)) => Route::Project(id),
            _ => Route::Knowledge(id),
        };
        self.go(route, window, cx);
    }

    /// The book in the project details panel's top row.
    pub(super) fn knowledge_button(&self, cx: &mut Context<Self>) -> Stateful<Div> {
        let showing = matches!(self.route, Some(Route::Knowledge(_)));
        ui::icon_button("side-knowledge", "book")
            .debug_selector(|| "side-knowledge".into())
            .when(showing, |d| d.bg(c("f_line")))
            .when(self.knowledge_project().is_none(), |d| d.opacity(0.45))
            .on_click(cx.listener(|this, _, window, cx| this.toggle_knowledge(window, cx)))
    }

    /// The sidebar's search field (⌘K), under its top row while shown. It
    /// filters the project list and the shown project's Sessions.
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
            .child(div().text_size(px(11.0)).text_color(c("f_muted")).child("⌘K"))
    }

    /// FEN-619: collapsible Archived projects group right above the sidebar
    /// footer, aligned with Routines' Archived group (FEN-599) and Grok Bot's
    /// Hidden Bots row. Hidden when no projects are archived.
    fn rail_archived_section(
        &self,
        route: &Option<Route>,
        window: &Window,
        cx: &mut Context<Self>,
    ) -> Option<AnyElement> {
        let archived = self.archived_projects();
        if archived.is_empty() {
            return None;
        }
        let open = self.archived_projects_open;
        let label: SharedString = t("archived_projects").into();
        let optical_offset = archived_label_optical_offset(label.clone(), window);
        let chevron = ui::icon("chevron-centered", 10.0, c("f_muted"));
        let chevron = if open {
            chevron
        } else {
            chevron.with_transformation(Transformation::rotate(radians(-std::f32::consts::FRAC_PI_2)))
        };
        let rows: Vec<AnyElement> = if open {
            archived
                .iter()
                .map(|p| {
                    let selected = matches!(
                        route,
                        Some(Route::Project(id) | Route::Settings(id, _) | Route::Knowledge(id))
                            if id == &p.id
                    );
                    let id = p.id.clone();
                    let detail: SharedString = match p.display_description() {
                        d if d.trim().is_empty() => " ".into(),
                        d => d.into(),
                    };
                    let icon = div()
                        .relative()
                        .size(px(RAIL_ITEM))
                        .flex()
                        .items_center()
                        .justify_center()
                        .when(!selected, |d| d.opacity(0.72))
                        .child(
                            div()
                                .relative()
                                .size(px(RAIL_ICON))
                                .rounded_full()
                                .child(ui::project_icon(p, RAIL_ICON)),
                        )
                        .into_any_element();
                    self.context_row(
                        self.rail_item(
                            SharedString::from(format!("rail-archived-queue-{}", p.id)),
                            p.display_name().into(),
                            Some(detail),
                            selected,
                            icon,
                            None,
                            cx,
                        ),
                        context_menu::Target::Project(p.id.clone()),
                        cx,
                    )
                    .on_click(cx.listener(move |this, event: &ClickEvent, window, cx| {
                        if !event.is_right_click() && !event.modifiers().control {
                            if this.route == Some(Route::Project(id.clone())) {
                                this.show_channel(window, cx);
                            } else {
                                this.go(Route::Project(id.clone()), window, cx);
                            }
                        }
                    }))
                    .into_any_element()
                })
                .collect()
        } else {
            Vec::new()
        };
        Some(
            v_flex()
                .id("rail-archived-section")
                .debug_selector(|| "rail-archived-section".into())
                .w_full()
                .flex_none()
                .pb(px(2.0))
                .child(
                    div().w_full().px(px(ROW_INSET)).child(
                        h_flex()
                            .id("rail-archived-toggle")
                            .group("rail-archived-toggle")
                            .debug_selector(|| "rail-archived-toggle".into())
                            .w_full()
                            .items_center()
                            .gap(px(6.0))
                            .px(px(10.0))
                            .py(px(8.0))
                            .rounded(px(8.0))
                            .text_size(px(13.0))
                            .text_color(c("f_muted"))
                            .cursor_pointer()
                            .child(
                                div()
                                    .debug_selector(|| "rail-archived-label".into())
                                    .min_w_0()
                                    .child(label),
                            )
                            .child(
                                ui::round_shape("rail-archived-chevron", 18.0)
                                    .debug_selector(|| "rail-archived-chevron".into())
                                    .relative()
                                    .top(optical_offset)
                                    .opacity(0.6)
                                    .group_hover("rail-archived-toggle", |style| {
                                        style.opacity(1.0).bg(c("f_line"))
                                    })
                                    .group_active("rail-archived-toggle", |style| {
                                        style.opacity(1.0).bg(ui::press_bg())
                                    })
                                    .child(chevron),
                            )
                            .on_click(cx.listener(|this, _, _, cx| {
                                this.archived_projects_open = !this.archived_projects_open;
                                cx.notify();
                            })),
                    ),
                )
                .when(open, |d| {
                    d.child(
                        v_flex()
                            .id("rail-archived-list")
                            .debug_selector(|| "rail-archived-list".into())
                            .w_full()
                            .max_h(px(220.0))
                            .overflow_y_scroll()
                            .gap(px(QUEUES_GAP))
                            .pt(px(2.0))
                            .pb(px(4.0))
                            .children(rows),
                    )
                })
                .into_any_element(),
        )
    }

    /// FEN-318: the sidebar's foot: who is signed in (a letter avatar and
    /// the account's name) and, at its right, Settings.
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
            .child(avatar)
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
                ui::key_stop(ui::icon_button("rail-settings", "gear"), ui::tab_tier::RAIL_FOOT, true)
                    .debug_selector(|| "rail-settings".into())
                    .when(settings_shown, |d| d.bg(c("f_line")))
                    .on_click(cx.listener(|this, _, window, cx| this.open_app_settings(window, cx))),
            )
    }

    /// One rail button: its icon with its name beside it (FEN-287).
    /// `selected` brightens the name. FEN-390: hover tints the row only; the
    /// icon keeps its size.
    fn rail_item(
        &self,
        id: SharedString,
        name: SharedString,
        detail: Option<SharedString>,
        selected: bool,
        content: AnyElement,
        stop: Option<RowStop>,
        cx: &mut Context<Self>,
    ) -> Stateful<Div> {
        self.rail_item_sized(id, false, name, detail, selected, content, None, stop, cx)
    }

    /// `rail_item`, or with `compact` a one-line `rail_compact_row`, with
    /// `trailing` (a status mark) at the row's right (FEN-749's Other
    /// Sessions rows).
    #[allow(clippy::too_many_arguments)]
    fn rail_item_sized(
        &self,
        id: SharedString,
        compact: bool,
        name: SharedString,
        detail: Option<SharedString>,
        selected: bool,
        content: AnyElement,
        trailing: Option<AnyElement>,
        stop: Option<RowStop>,
        cx: &mut Context<Self>,
    ) -> Stateful<Div> {
        let hovered = self.rail_hover.is_hovered(&id);
        let ring = stop.as_ref().is_some_and(|s| s.ring);
        let picked = stop.as_ref().is_some_and(|s| s.picked);
        div()
            .id(id.clone())
            .debug_selector({
                let id = id.clone();
                move || id.to_string()
            })
            .relative()
            .w_full()
            .px(px(ROW_INSET))
            .flex_none()
            .group(id.clone())
            .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
            .on_hover(cx.listener({
                let id = id.clone();
                move |this, hovered: &bool, _, cx| {
                    this.rail_hover.set(id.clone(), *hovered);
                    cx.notify();
                }
            }))
            .when_some(stop.map(|s| s.focus), |d, focus| d.track_focus(&focus))
            .child(
                if compact {
                    rail_compact_row(content, name, selected || hovered || picked)
                } else {
                    rail_row(ROW_HEIGHT, content, name, detail, selected || hovered || picked)
                }
                    .when_some(trailing, |d, t| {
                        d.child(div().flex_none().pr(px(if compact { 2.0 } else { 6.0 })).flex().items_center().child(t))
                    })
                    .id(SharedString::from(format!("{id}-row")))
                    .when(selected, |d| d.bg(c("f_field")))
                    .when(!selected && (hovered || picked), |d| d.bg(c("f_line").opacity(0.5)))
                    .when(ring, |d| d.border_color(ui::focus_ring()))
                    // FEN-370: pressed, one step past hover (or past selected).
                    .group_active(id.clone(), move |s| {
                        s.bg(if selected { c("f_text").opacity(0.16) } else { c("f_line") })
                    }),
            )
    }

    /// The slot under a queue dragged over the rail's queue list.
    fn hover_project_slot(&mut self, event: &DragMoveEvent<ProjectDrag>, cx: &mut Context<Self>) {
        if !event.bounds.contains(&event.event.position) {
            return;
        }
        let drag = event.drag(cx).id.clone();
        let count = self.visible_projects().len();
        // FEN-749: the bounds are the project list's own, below the
        // Projects heading, and move with the scroll.
        let y = f32::from(event.event.position.y - event.bounds.top());
        // Each queue owns its icon and half the gap on either side.
        let slot = ((y - QUEUES_PAD + QUEUES_GAP / 2.0).max(0.0) / (ROW_HEIGHT + QUEUES_GAP))
            .floor() as usize;
        let next = Some((drag, slot.min(count.saturating_sub(1))));
        if self.rail_drag.hover != next {
            self.rail_drag.hover = next;
            cx.notify();
        }
    }

    /// A queue dropped outside the rail's queue list stays where it was.
    pub(super) fn cancel_project_drag(&mut self, cx: &mut Context<Self>) {
        if self.rail_drag.hover.take().is_some() {
            cx.notify();
        }
    }

    /// A dragged queue dropped on the rail: keep the new order and tell the
    /// board, which every device shows it in.
    fn drop_project(&mut self, drag: &ProjectDrag, window: &mut Window, cx: &mut Context<Self>) {
        let Some((id, slot)) = self.rail_drag.hover.take().filter(|(id, _)| id == &drag.id) else {
            return;
        };
        let ids: Vec<String> = self.visible_projects().iter().map(|p| p.id.clone()).collect();
        let order = moved(ids.clone(), &id, slot);
        cx.notify();
        if order == ids {
            return;
        }
        self.rail_drag.pending = Some(order.clone());
        if crate::preview::active() {
            return;
        }
        let Some(scope) = self.board_scope.clone() else { return };
        let worker_scope = scope.clone();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let sent = order.clone();
            let result = cx
                .background_spawn(async move { worker_scope.run(|| board::reorder_projects(&sent)) })
                .await;
            let _ = this.update_in(cx, |this, window, cx| {
                if this.board_scope.as_ref() != Some(&scope)
                    || this.rail_drag.pending.as_ref() != Some(&order)
                {
                    return;
                }
                match result {
                    Ok(()) => {
                        this.projects.sort_by_key(|p| {
                            order.iter().position(|id| id == &p.id).unwrap_or(usize::MAX)
                        });
                        this.rail_drag.pending = None;
                        this.refresh_now(window, cx);
                    }
                    Err(error) => {
                        tracing::warn!("reordering projects failed: {error:#}");
                        this.rail_drag.pending = None;
                        this.say(t("try_again"), cx);
                    }
                }
                cx.notify();
            });
        }));
    }

    pub(super) fn rail(&self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let route = self.route.clone();
        // FEN-281: while a queue is dragged, the others make room for it at
        // the slot under the pointer, and it shows there as a faint ghost.
        // A drop anywhere clears `hover` (`cancel_project_drag`), and a stale
        // one never shows without a drag going on.
        let dragging = self.rail_drag.hover.clone().filter(|_| cx.has_active_drag());
        let width = self.rail_width(window);
        // FEN-318: search lives in the sidebar now. While it holds a query
        // it filters the project list (name, description, last message) as
        // well as the shown project's Sessions; rows don't drag meanwhile,
        // since slots count the whole list.
        let query = self.query(cx);
        let focused = self.search.read(cx).focus_handle(cx).is_focused(window);
        self.search_shown.set(focused || !query.is_empty());
        let detail = |p: &Project| self.project_detail(p);
        let mut projects = self.search_hits(&query);
        if let Some((id, slot)) = &dragging {
            let order = moved(projects.iter().map(|p| p.id.clone()).collect(), id, *slot);
            projects.sort_by_key(|p| order.iter().position(|o| o == &p.id).unwrap_or(usize::MAX));
        }
        let picked = (!query.is_empty()).then(|| self.search_picked(&query)).flatten();
        let keyboard = window.last_input_was_keyboard();
        let queues: Vec<AnyElement> = projects
            .into_iter()
            .map(|p| {
                let focus = self
                    .rail_stops
                    .borrow_mut()
                    .entry(p.id.clone())
                    .or_insert_with(|| cx.focus_handle().tab_index(ui::tab_tier::RAIL).tab_stop(true))
                    .clone();
                let stop = RowStop {
                    ring: keyboard && focus.is_focused(window),
                    picked: picked.as_deref() == Some(p.id.as_str()),
                    focus,
                };
                let ghost = dragging.as_ref().is_some_and(|(id, _)| id == &p.id);
                let detail = detail(p);
                let drag = ProjectDrag { id: p.id.clone(), project: p.clone(), detail: detail.clone(), width };
                let selected = matches!(&route, Some(Route::Project(id) | Route::Settings(id, _) | Route::Knowledge(id)) if id == &p.id);
                let id = p.id.clone();
                let needs_you = p.needs_you;
                let unread = self.main_unread(&p.id);
                let icon = {
                    let size = RAIL_ICON;
                    div()
                        .relative()
                        .size(px(RAIL_ITEM))
                        .flex()
                        .items_center()
                        .justify_center()
                        .child(
                            div().relative().size(px(size)).child(
                            div()
                                .relative()
                                .size_full()
                                .rounded_full()
                                // FEN-474: the icon is flat in every state,
                                // with no shadow or edge; the row shows the
                                // selection.
                                .child(ui::project_icon(p, size)),
                            )
                            // Needs you: a dot outside the dimmed icon so it
                            // stays bright. FEN-474: at the bottom right, its
                            // centre on the circle's rim, flat with no ring.
                            .when(needs_you > 0, |d| {
                                    d.child(
                                        div()
                                            .absolute()
                                            .bottom(px(1.0))
                                            .right(px(1.0))
                                            .size(px(8.0))
                                            .rounded_full()
                                            .bg(c("orange")),
                                    )
                                })
                            // FEN-312: the owner agent wrote since the person
                            // last looked at the channel; Needs you wins.
                            .when(unread && needs_you == 0, |d| {
                                    d.child(
                                        div()
                                            .absolute()
                                            .bottom(px(1.0))
                                            .right(px(1.0))
                                            .size(px(8.0))
                                            .rounded_full()
                                            .bg(c("ok")),
                                    )
                                }),
                        )
                        .into_any_element()
                };
                self.context_row(
                    self.rail_item(
                        SharedString::from(format!("rail-queue-{}", p.id)),
                        p.display_name().into(),
                        Some(detail),
                        selected,
                        icon,
                        Some(stop),
                        cx,
                    ),
                    context_menu::Target::Project(p.id.clone()),
                    cx,
                )
                .when(ghost, |d| d.opacity(0.3))
                .when(query.is_empty(), |d| d.on_drag(drag, |drag, _, _, cx| cx.new(|_| drag.clone())))
                .on_click(cx.listener(move |this, event: &ClickEvent, window, cx| {
                    if !event.is_right_click() && !event.modifiers().control {
                        // FEN-298: the shown project again goes back from a
                        // thread to its owner agent's channel.
                        if this.route == Some(Route::Project(id.clone())) {
                            this.show_channel(window, cx);
                        } else {
                            this.go(Route::Project(id.clone()), window, cx);
                        }
                    }
                }))
                .into_any_element()
            })
            .collect();
        let project_count = queues.len();
        let other = self.rail_other_sessions(&route, &query, cx);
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
            // FEN-318: the traffic lights, search and New project on top,
            // the projects, then who is signed in and Settings at the foot.
            .child(self.rail_top(cx))
            .when(search_shown, |d| {
                d.child(div().w_full().flex_none().px(px(ROW_INSET)).pb(px(6.0)).child(self.search_field()))
            })
            .child(
                v_flex()
                    .id("rail-queues")
                    .w_full()
                    .flex_1()
                    .min_h_0()
                    .track_scroll(&self.rail_drag.scroll)
                    .overflow_y_scroll()
                    // FEN-749: two groups, Projects and Other Sessions, under
                    // the Sessions list's group labels.
                    .child(rail_group_label("projects", project_count))
                    .child(
                        v_flex()
                            .id("rail-project-list")
                            .w_full()
                            .flex_none()
                            .items_center()
                            .gap(px(QUEUES_GAP))
                            .py(px(QUEUES_PAD))
                            .on_drag_move::<ProjectDrag>(cx.listener(|this, event: &DragMoveEvent<ProjectDrag>, _, cx| {
                                this.hover_project_slot(event, cx)
                            }))
                            .on_drop(cx.listener(|this, drag: &ProjectDrag, window, cx| {
                                cx.stop_propagation();
                                this.drop_project(drag, window, cx)
                            }))
                            .children(queues),
                    )
                    .children(other),
            )
            .children(self.rail_archived_section(&route, window, cx))
            .child(self.rail_footer(cx))
            // FEN-304: drag the right edge to resize, double-click for the default.
            .child(self.rail_resize_handle(cx))
    }

    /// FEN-749: the cloud computer's sessions outside every project, under
    /// their own label below the projects; none, no group. A row opens the
    /// session's terminal in the main pane, as a thread's Session tab does.
    fn rail_other_sessions(&self, route: &Option<Route>, query: &str, cx: &mut Context<Self>) -> Option<AnyElement> {
        let query = query.trim().to_lowercase();
        let rows: Vec<AnyElement> = sessions::other_sessions(&self.sessions)
            .into_iter()
            .map(|s| (s, sessions::other_session_title(s)))
            .filter(|(s, title)| {
                query.is_empty()
                    || title.to_lowercase().contains(&query)
                    || sessions::agent_name(&s.agent).to_lowercase().contains(&query)
            })
            .map(|(s, title)| {
                let address = s.address.clone();
                let selected = matches!(route, Some(Route::Session(a)) if a == &address);
                let icon = ui::agent_icon(&s.agent, OTHER_ICON);
                let status = match s.state {
                    sessions::State::Working => {
                        Some(ui::activity_spinner(SharedString::from(format!("rail-other-spinner-{}", s.name))))
                    }
                    sessions::State::NeedsYou => {
                        Some(ui::card_state_mark(ui::CardState::NeedsYou).into_any_element())
                    }
                    _ => None,
                };
                // FEN-749: right-click (or Ctrl+click): Open, Stop session.
                self.context_row(
                    self.rail_item_sized(
                        SharedString::from(format!("rail-other-{}", s.name)),
                        true,
                        title.into(),
                        None,
                        selected,
                        icon,
                        status,
                        None,
                        cx,
                    ),
                    context_menu::Target::OtherSession(address.clone()),
                    cx,
                )
                .on_click(cx.listener(move |this, event: &ClickEvent, window, cx| {
                    if !event.is_right_click() && !event.modifiers().control {
                        this.go(Route::Session(address.clone()), window, cx);
                    }
                }))
                .into_any_element()
            })
            .collect();
        // FEN-749 (#2960): the group is "Sessions", with a + that offers a
        // Terminal or an agent on the cloud computer (Fennec's early
        // sidebar had it). While a search hides every row, so does the group.
        if rows.is_empty() && !query.is_empty() {
            return None;
        }
        let open = self.context_menu_for_new_session();
        let plus = ui::key_stop(ui::compact_icon_button("rail-new-session", "plus"), ui::tab_tier::RAIL, true)
            .debug_selector(|| "rail-new-session".into())
            .my(px(-6.0))
            .when(open, |d| d.bg(c("f_line")))
            .on_click(cx.listener(|this, event: &ClickEvent, window, cx| {
                let at = match event {
                    ClickEvent::Mouse(m) => m.up.position,
                    _ => window.mouse_position(),
                };
                this.open_new_session_menu(at, window, cx);
            }));
        Some(
            v_flex()
                .id("rail-other-sessions")
                .debug_selector(|| "rail-other-sessions".into())
                .w_full()
                .flex_none()
                .child(
                    rail_group_label("other_sessions", rows.len())
                        .pr(px(ROW_INSET + 2.0))
                        .child(div().flex_1())
                        .child(plus),
                )
                .child(
                    v_flex()
                        .w_full()
                        .items_center()
                        .gap(px(QUEUES_GAP))
                        .py(px(QUEUES_PAD))
                        .children(rows),
                )
                .into_any_element(),
        )
    }

    /// No project to show yet. The board always has one (FEN-231: the
    /// starter, with Fennec's icon, and the last project can't be deleted),
    /// so this only shows while the board loads; there is no "create your
    /// first project" page.
    pub(super) fn no_queue(&self, _window: &Window, _cx: &mut Context<Self>) -> AnyElement {
        v_flex()
            .id("no-queue")
            .flex_1()
            .min_w_0()
            .h_full()
            .bg(c("background"))
            .items_center()
            .justify_center()
            .gap(px(12.0))
            .on_mouse_down(MouseButton::Left, ui::drag_titlebar)
            .child(div().text_size(px(12.5)).text_color(c("f_muted")).child(t("loading")))
            .into_any_element()
    }
}

#[cfg(test)]
mod tests {
    use super::moved;

    fn ids(list: &[&str]) -> Vec<String> {
        list.iter().map(|s| s.to_string()).collect()
    }

    // FEN-281: the slot counts the other queues, so dropping on the last slot
    // puts the dragged one at the end, and an unknown id changes nothing.
    #[test]
    fn moving_a_queue_to_a_slot() {
        assert_eq!(moved(ids(&["a", "b", "c"]), "a", 2), ids(&["b", "c", "a"]));
        assert_eq!(moved(ids(&["a", "b", "c"]), "c", 0), ids(&["c", "a", "b"]));
        assert_eq!(moved(ids(&["a", "b", "c"]), "b", 1), ids(&["a", "b", "c"]));
        assert_eq!(moved(ids(&["a", "b", "c"]), "b", 9), ids(&["a", "c", "b"]));
        assert_eq!(moved(ids(&["a", "b"]), "x", 0), ids(&["a", "b"]));
    }
}

/// FEN-447: the signed-in account's avatar, a circle `size` wide: Runta's
/// picture once it is read, else (no picture, loading, failed) the orange
/// circle with the name's initial (FEN-318). The picture is a square PNG
/// at twice the size, so it is drawn 1:1 on Retina.
pub(crate) fn account_avatar(name: &str, picture: Option<Arc<Image>>, size: f32) -> AnyElement {
    let circle = div().size(px(size)).flex_none().rounded_full().overflow_hidden();
    if let Some(picture) = picture {
        return circle
            .debug_selector(|| "account-avatar-picture".into())
            .bg(c("f_line"))
            .child(img(picture).size(px(size)).rounded_full().object_fit(ObjectFit::Fill))
            .into_any_element();
    }
    let initial = name.chars().next().map(|ch| ch.to_uppercase().collect::<String>()).unwrap_or_default();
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
