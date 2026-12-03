use super::*;
use std::path::Path;

#[derive(Default)]
pub(super) struct Status {
    pub playing: bool,
    pub loading: bool,
    pub elapsed: f64,
    pub duration: f64,
}

#[cfg(target_os = "macos")]
mod native {
    use super::*;
    use objc2::rc::Retained;
    use objc2::runtime::{AnyObject, Bool};
    use objc2::{class, msg_send};
    use objc2_foundation::NSString;
    use std::cell::RefCell;

    #[derive(Default)]
    struct Playback {
        id: String,
        generation: u64,
        loading: bool,
        player: Option<Retained<AnyObject>>,
    }

    thread_local! { static PLAYBACK: RefCell<Playback> = RefCell::default(); }

    pub(super) fn stop() {
        PLAYBACK.with_borrow_mut(|state| unsafe {
            if let Some(player) = state.player.take() {
                let _: () = msg_send![&*player, stop];
            }
            state.generation = state.generation.wrapping_add(1);
            state.id.clear();
            state.loading = false;
        });
    }

    pub(super) fn begin(id: &str) -> Option<u64> {
        PLAYBACK.with_borrow_mut(|state| unsafe {
            if state.id == id {
                if let Some(player) = &state.player {
                    let playing: Bool = msg_send![&**player, isPlaying];
                    if playing.as_bool() {
                        let _: () = msg_send![&**player, pause];
                    } else {
                        let _: Bool = msg_send![&**player, play];
                    }
                    return None;
                }
            }
            if let Some(player) = state.player.take() {
                let _: () = msg_send![&*player, stop];
            }
            state.generation = state.generation.wrapping_add(1);
            state.id = id.to_owned();
            state.loading = true;
            Some(state.generation)
        })
    }

    pub(super) fn finish(id: &str, generation: u64, path: Option<&Path>) -> bool {
        PLAYBACK.with_borrow_mut(|state| unsafe {
            if state.id != id || state.generation != generation { return true; }
            state.loading = false;
            let Some(path) = path else { return false; };
            let url: Retained<AnyObject> = msg_send![class!(NSURL), fileURLWithPath: &*NSString::from_str(&path.to_string_lossy())];
            let allocated: *mut AnyObject = msg_send![class!(AVAudioPlayer), alloc];
            let mut error: *mut AnyObject = std::ptr::null_mut();
            let raw: *mut AnyObject = msg_send![allocated, initWithContentsOfURL: &*url, error: &mut error];
            let Some(player) = Retained::from_raw(raw) else { return false; };
            let playing: Bool = msg_send![&*player, play];
            state.player = Some(player);
            playing.as_bool()
        })
    }

    pub(super) fn status(id: &str) -> Status {
        PLAYBACK.with_borrow(|state| unsafe {
            if state.id != id {
                return Status::default();
            }
            let Some(player) = &state.player else {
                return Status {
                    loading: state.loading,
                    ..Default::default()
                };
            };
            let playing: Bool = msg_send![&**player, isPlaying];
            Status {
                playing: playing.as_bool(),
                loading: false,
                elapsed: msg_send![&**player, currentTime],
                duration: msg_send![&**player, duration],
            }
        })
    }
}

pub(super) fn status(id: &str) -> Status {
    #[cfg(target_os = "macos")]
    {
        native::status(id)
    }
    #[cfg(not(target_os = "macos"))]
    {
        let _ = id;
        Status::default()
    }
}

pub(super) fn stop() {
    #[cfg(target_os = "macos")]
    native::stop();
}

impl FennecWindow {
    pub(super) fn toggle_attachment_audio(
        &mut self,
        id: String,
        preview: Option<board::PreviewReference>,
        cx: &mut Context<Self>,
    ) {
        #[cfg(target_os = "macos")]
        {
            let Some(scope) = self.board_scope.clone() else {
                return;
            };
            if let Some(generation) = native::begin(&id) {
                let cached = self.request_images.files.get(&id).cloned().or_else(|| crate::preview::attachment_file(&id));
                let request = id.clone();
                let id = id.clone();
                self._tasks.push(cx.spawn(async move |this, cx| {
                    let worker_scope = scope.clone();
                    let path = cx.background_spawn(async move {
                        if let Some(preview) = preview {
                            for _ in 0..900 {
                                let state = crate::preview::call("GET", &format!("/previews/{}/{}", preview.session, preview.r#ref))
                                    .unwrap_or_else(|| crate::control::call("preview.cache", serde_json::json!({"session": preview.session, "ref": preview.r#ref, "foreground": true}))).ok()?;
                                if state["ready"] == true { return state["path"].as_str().map(std::path::PathBuf::from); }
                                if state["failed"] == true { return None; }
                                std::thread::sleep(Duration::from_millis(200));
                            }
                            return None;
                        }
                        cached.filter(|path| path.is_file() && !path.extension().and_then(|value| value.to_str()).is_some_and(|value| value.eq_ignore_ascii_case("ogg") || value.eq_ignore_ascii_case("oga"))).or_else(|| worker_scope.run(|| {
                            if crate::preview::active() { return None; }
                            board::control_call("board.attachment.url", serde_json::json!({"id": request, "audio": true})).ok()
                                .and_then(|value| value["url"].as_str().and_then(request_attachments::file_url_path))
                        }))
                    }).await;
                    let _ = this.update(cx, |this, cx| {
                        if this.board_scope.as_ref() != Some(&scope) {
                            native::finish(&id, generation, None);
                            return;
                        }
                        if !native::finish(&id, generation, path.as_deref()) { this.say(t("attachment_not_ready").to_string(), cx); }
                        if let Some(path) = path { this.request_images.files.insert(id, path); }
                        cx.notify();
                    });
                }));
            }
            cx.notify();
            self._tasks.push(cx.spawn(async move |this, cx| {
                loop {
                    cx.background_executor()
                        .timer(Duration::from_millis(200))
                        .await;
                    let active = this
                        .update(cx, |_, cx| {
                            let state = status(&id);
                            cx.notify();
                            state.loading || state.playing
                        })
                        .unwrap_or(false);
                    if !active {
                        break;
                    }
                }
            }));
        }
        #[cfg(not(target_os = "macos"))]
        {
            let _ = (id, preview);
            self.say(t("attachment_not_ready").to_string(), cx);
        }
    }
}
