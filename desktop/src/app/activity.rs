//! Native presentation and ordered delivery of core events to the local policy service.
use super::*;
use serde_json::{Value, json};

impl FennecWindow {
    pub(super) fn start_activity(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let (send, receive) = async_channel::unbounded::<(Value, Option<Arc<Core>>)>();
        self.activity_send = Some(send);
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let mut previous = Value::Null;
            while let Ok((mut input, core)) = receive.recv().await {
                input["previous"] = previous.clone();
                let result = cx.background_spawn(async move {
                    let records = input["terminals"].clone();
                    let runtime = input["cloud_runtime"].clone();
                    let mut result = crate::control::call("desktop.activity.update", input)?;
                    let writes = result["seen"].as_object().cloned().unwrap_or_default();
                    for (addr, turn) in writes {
                        let failed = if let Some(address) = addr.strip_prefix("cloud:") {
                            if runtime.as_str().is_some_and(|r| r.starts_with("fenbase:")) {
                                false
                            } else {
                                let session = records.as_array().into_iter().flatten().find(|r| r["address"] == addr).map(|r| r["labels"]["fennec.session"].clone()).unwrap_or_default();
                                crate::control::call("desktop.session.seen", json!({"address":address,"turn":turn,"session_id":session,"expected_runtime_id":runtime})).is_err()
                            }
                        } else {
                            core.as_ref().is_none_or(|source| source.call("terminal.label", json!({"terminal":addr,"labels":{"herdr.seen":turn.to_string()}})).is_err())
                        };
                        if failed {
                            result["previous"][&addr]["looked"] = Value::Null;
                            result["previous"][&addr]["written"] = Value::Null;
                            result["retry"] = json!(true);
                        }
                    }
                    anyhow::Ok(result)
                }).await;
                let Ok(result) = result else {
                    let _ = this.update(cx, |this, _| this.activity_input = Value::Null);
                    continue;
                };
                previous = result["previous"].clone();
                if this.update_in(cx, |this, _, cx| {
                    if result["retry"] == true { this.activity_input = Value::Null; }
                    // FEN-392: the same result again changes nothing shown.
                    if this.activity == result["terminals"] { return; }
                    crate::bench::cause("activity");
                    this.activity = result["terminals"].clone();
                    this.remember_programs();
                    this.apply_activity();
                    cx.notify();
                }).is_err() { break; }
            }
        }));
        // Focus and window activation also change shared attention without a
        // core event. FEN-392: activation is observed, and the window's
        // render looks for a change of what is looked at (`note_looking`);
        // this loop is only a fallback, once every 2 s instead of every
        // 200 ms (each pass copied every terminal's record into JSON).
        self._observe_activation = Some(cx.observe_window_activation(window, |this, window, _| {
            this.queue_activity(window);
        }));
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            loop {
                let every = Duration::from_secs(2);
                cx.background_executor().timer(every).await;
                if this
                    .update_in(cx, |this, window, _cx| {
                        this.queue_activity(window);
                    })
                    .is_err()
                {
                    break;
                }
            }
        }));
    }

    /// FEN-392: called by the window's render; asks for attention again
    /// when what the person looks at changed since the last ask.
    pub(super) fn note_looking(&mut self, window: &Window) {
        if self.looking(window) != self.activity_input["looking"] && self.activity_send.is_some() {
            self.queue_activity(window);
        }
    }

    pub(super) fn queue_activity(&mut self, window: &Window) {
        let looking = self.looking(window);
        self.queue_activity_for(looking);
    }

    /// The agent the person is looking at: the session modal's or the shown
    /// session's terminal, while the window is active.
    fn looking(&self, window: &Window) -> String {
        if window.is_window_active() {
            // FEN-316: a thread opens as its agent's screen in the session
            // modal, which counts as looking at that agent, the same as its
            // session's page: a finished agent goes done → idle.
            match (&self.session_modal, &self.route) {
                (Some(m), _) => m
                    .address
                    .as_deref()
                    .unwrap_or_default()
                    .trim_start_matches("local:")
                    .to_owned(),
                (None, Some(Route::Session(a))) => {
                    self.shown_tab(a).trim_start_matches("local:").to_owned()
                }
                _ => String::new(),
            }
        } else {
            String::new()
        }
    }

    fn queue_activity_for(&mut self, looking: String) {
        let Some(send) = &self.activity_send else {
            return;
        };
        let mut observed = HashMap::new();
        let mut resynced = false;
        if let Some(events) = &mut self.events {
            let (seen, reset) = events.take_seen();
            observed.extend(seen);
            resynced |= reset;
        }
        let mut quiet = Vec::new();
        if let Some(events) = &mut self.cloud_events {
            let (seen, reset) = events.take_seen();
            observed.extend(seen.into_iter().map(|(a, t)| (format!("cloud:{a}"), t)));
            resynced |= reset;
            if reset {
                quiet.push("cloud:");
            }
        }
        for terminal in self.cloud_listing["terminals"]
            .as_array()
            .into_iter()
            .flatten()
        {
            if let (Some(address), Some(seen)) = (
                terminal["address"].as_str(),
                terminal["labels"]["herdr.seen"]
                    .as_str()
                    .and_then(|s| s.parse::<u64>().ok()),
            ) {
                observed.insert(format!("cloud:{address}"), seen);
            }
        }
        let input = json!({"terminals": self.terminal_records(), "looking": looking,
            "observed_seen": observed, "resynced": resynced, "quiet_prefixes": quiet, "cloud_runtime": self.cloud_listing["runtime_id"]});
        if input == self.activity_input {
            return;
        }
        self.activity_input = input.clone();
        let _ = send.try_send((input, self.core.clone()));
    }

    pub(super) fn apply_activity(&mut self) {
        for s in &mut self.sessions {
            let p = &self.activity[s.address.strip_prefix("local:").unwrap_or(&s.address)];
            // FEN-749: the program's name names the agent only when it is
            // one (or nothing better is known): a Codex that never reported
            // a status runs under `fennec-terminal`, and that name replaced
            // its `fennec.agent` label, drawing a plain terminal icon.
            if let Some(name) = p["program"]["name"].as_str()
                && (sessions::agent_icon(name).is_some() || sessions::agent_icon(&s.agent).is_none())
            {
                s.agent = name.to_owned();
            }
            if p.is_object() {
                s.state = state(p["group_state"].as_str().unwrap_or_default());
            }
        }
    }

    /// Keeps each terminal's last known program, so a result that briefly
    /// lacks it doesn't flash the plain terminal glyph (FEN-161).
    pub(super) fn remember_programs(&mut self) {
        if let Some(terminals) = self.activity.as_object() {
            for (address, p) in terminals {
                if p["program"].is_object() {
                    self.programs_seen.insert(address.clone(), p["program"].clone());
                }
            }
        }
    }

    /// The program a terminal runs: from the latest activity result, else the
    /// last one seen for it.
    pub(super) fn program(&self, address: &str) -> &Value {
        let p = &self.activity[address]["program"];
        if p.is_object() {
            return p;
        }
        self.programs_seen.get(address).unwrap_or(&Value::Null)
    }

    pub(super) fn program_icon(&self, address: &str, fallback: &str, size: f32) -> AnyElement {
        let p = self.program(address);
        let Some(path) = p["icon"].as_str() else {
            return ui::agent_icon(fallback, size);
        };
        let path = SharedString::from(path.replacen("icons/", "programs/", 1));
        if p["tint"].as_bool().unwrap_or(true) {
            svg()
                .path(path)
                .size(px(size))
                .flex_none()
                .text_color(c("foreground"))
                .into_any_element()
        } else {
            img(path).size(px(size)).flex_none().into_any_element()
        }
    }

    pub(super) fn program_name(&self, address: &str, fallback: &str) -> String {
        self.program(address)["name"]
            .as_str()
            .unwrap_or(fallback)
            .to_owned()
    }

    pub(super) fn terminal_title(&self, address: &str, fallback: &str) -> String {
        let address = address.strip_prefix("local:").unwrap_or(address);
        // Sidebar rows and tabs ask for a title on every frame (a working
        // spinner animates), so look the record up in place rather than
        // copying every terminal through `terminal_records`.
        let record = match address.strip_prefix("cloud:") {
            Some(raw) => self.cloud_events.as_ref().and_then(|e| e.live_terminal(raw)),
            None => self.events.as_ref().and_then(|e| e.live_terminal(address)),
        };
        record
            .and_then(sessions::agent_terminal_title)
            .unwrap_or_else(|| self.program_name(address, fallback))
    }

    pub(super) fn activity_mark(&self, address: &str) -> AnyElement {
        self.activity_mark_for(address, "state")
    }
    fn activity_mark_for(&self, address: &str, role: &str) -> AnyElement {
        let word = self.activity[address][role].as_str().unwrap_or_default();
        if word == "working" {
            // FEN-392: painted by the motion layer (the session tab row is
            // in the window's own, cached, view).
            return super::motion_layer::spinner(SharedString::from(format!("working-{address}")));
        }
        div()
            .size(px(6.0))
            .rounded_full()
            .when(word == "blocked" || word == "done", |d| d.bg(c(word)))
            .into_any_element()
    }
}

pub(super) fn state(word: &str) -> State {
    match word {
        "blocked" => State::NeedsYou,
        "done" => State::Done,
        "working" => State::Working,
        "idle" => State::Idle,
        _ => State::Unknown,
    }
}
