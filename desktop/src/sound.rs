//! FEN-550 / FEN-718: notification sound for owner agent messages.
//!
//! In macOS app bundles, asks the Fennec parent to submit a sound-only notification
//! (no title, body, or banner) so macOS itself enforces Focus / Do Not Disturb
//! without requiring the Communication Notifications entitlement or reading the
//! protected `~/Library/DoNotDisturb/DB/Assertions.json` database.
//!
//! When running unbundled (`cargo run`), when notification sound permission is
//! denied, or when a user configures a custom sound file outside macOS's
//! notification sound search paths, falls back to the in-process `AVAudioPlayer`
//! on a dedicated worker thread (0% idle CPU while idle).

use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicU64, Ordering};
use std::time::Instant;

/// Bundled default chime filename inside `Fennec.app/Contents/Resources/`.
#[cfg_attr(not(target_os = "macos"), allow(dead_code))]
const BUNDLED_SOUND_NAME: &str = "fennec-task-done.wav";

/// Embedded task-done chime (FEN-1152; 44.1 kHz stereo 16-bit PCM WAV) for direct fallback playback.
#[cfg_attr(not(target_os = "macos"), allow(dead_code))]
const DEFAULT_SOUND: &[u8] = include_bytes!("../../internal/desktopactivity/assets/task-done.wav");

/// The WAV is decoded with MP3 encoder padding removed, so it starts immediately.
#[cfg_attr(not(target_os = "macos"), allow(dead_code))]
const DEFAULT_START_SECS: f64 = 0.0;

/// Last recorded trigger-to-play latency in microseconds (0 if none yet).
static LAST_DELAY_US: AtomicU64 = AtomicU64::new(0);

/// Returns the most recently measured trigger-to-play latency in milliseconds.
#[allow(dead_code)]
pub fn last_delay_ms() -> Option<f64> {
    let us = LAST_DELAY_US.load(Ordering::Relaxed);
    (us > 0).then(|| us as f64 / 1000.0)
}

#[derive(serde::Deserialize, Default)]
struct SoundPrefs {
    enabled: Option<bool>,
    #[serde(default)]
    message: String,
    #[serde(default)]
    done: String,
}

/// Returns the sound filename if `path` resides directly inside `~/Library/Sounds/`
/// or `/Library/Sounds/`, where `UNNotificationSound(named:)` can load it.
#[cfg_attr(not(target_os = "macos"), allow(dead_code))]
pub(crate) fn system_notification_sound_name(home: &Path, custom: Option<&Path>) -> Option<String> {
    let path = custom?;
    let parent = path.parent()?;
    let user_sounds = home.join("Library").join("Sounds");
    let global_sounds = Path::new("/Library/Sounds");
    if parent == user_sounds || parent == global_sounds {
        return path.file_name().and_then(|n| n.to_str()).map(str::to_owned);
    }
    None
}


fn home_dir() -> Option<PathBuf> {
    std::env::var_os("HOME").map(PathBuf::from).filter(|p| !p.as_os_str().is_empty())
}

fn read_prefs(home: &Path) -> SoundPrefs {
    let path = home.join(".config").join("fennec").join("desktop-sounds.json");
    std::fs::read(&path)
        .ok()
        .and_then(|b| serde_json::from_slice(&b).ok())
        .unwrap_or_default()
}

fn custom_sound_path(home: &Path, prefs: &SoundPrefs) -> Option<PathBuf> {
    let raw = if !prefs.message.is_empty() {
        &prefs.message
    } else if !prefs.done.is_empty() {
        &prefs.done
    } else {
        return None;
    };
    let p = PathBuf::from(raw);
    if p.is_absolute() {
        Some(p)
    } else {
        Some(home.join(".config").join("fennec").join(p))
    }
}

/// Evaluates `desktop-sounds.json` preferences. Does not read the protected
/// macOS DoNotDisturb database; Focus / Do Not Disturb is enforced by macOS
/// through `UNUserNotificationCenter`.
pub(crate) fn should_play_in_home(home: &Path) -> (bool, Option<PathBuf>) {
    let prefs = read_prefs(home);
    if prefs.enabled == Some(false) {
        return (false, None);
    }
    (true, custom_sound_path(home, &prefs))
}

#[cfg(test)]
mod test_hook {
    use super::*;
    use std::cell::RefCell;

    #[derive(Clone, Debug)]
    pub(crate) struct PlayEvent {
        pub project: String,
        pub message_id: u64,
        pub delay_ms: f64,
    }

    // Thread-local so parallel tests calling start_capture/take_captured do not
    // overwrite or steal each other's recorded events.
    thread_local! {
        static RECORDED: RefCell<Option<Vec<PlayEvent>>> = const { RefCell::new(None) };
    }

    pub(crate) fn start_capture() {
        RECORDED.with(|slot| *slot.borrow_mut() = Some(Vec::new()));
    }

    pub(crate) fn take_captured() -> Vec<PlayEvent> {
        RECORDED.with(|slot| slot.borrow_mut().take().unwrap_or_default())
    }

    pub(crate) fn record_if_capturing(project: &str, message_id: u64, triggered_at: Instant) -> bool {
        RECORDED.with(|slot| {
            let mut guard = slot.borrow_mut();
            if let Some(list) = guard.as_mut() {
                let elapsed_us = triggered_at.elapsed().as_micros().max(1) as u64;
                LAST_DELAY_US.store(elapsed_us, Ordering::Relaxed);
                list.push(PlayEvent {
                    project: project.to_owned(),
                    message_id,
                    delay_ms: elapsed_us as f64 / 1000.0,
                });
                return true;
            }
            false
        })
    }
}

#[cfg(test)]
pub(crate) use test_hook::{start_capture, take_captured};

/// Prepares the notification sound worker on a background thread.
/// Safe to call multiple times; only initializes once.
pub fn prewarm() {
    if background_muted() { return; }
    #[cfg(target_os = "macos")]
    macos::prewarm();
}

/// Triggers the notification chime for a newly arrived owner agent message.
/// `triggered_at` should be captured at the moment the message is inserted into
/// the UI state so we can measure and log the exact trigger-to-play interval.
pub fn play(project: &str, message_id: u64, triggered_at: Instant) {
    if background_muted() { return; }
    #[cfg(test)]
    {
        let _ = test_hook::record_if_capturing(project, message_id, triggered_at);
    }
    #[cfg(all(target_os = "macos", not(test)))]
    macos::trigger(project.to_owned(), message_id, triggered_at);
    #[cfg(all(not(target_os = "macos"), not(test)))]
    {
        let _ = (project, message_id, triggered_at);
    }
}

pub(crate) fn parent_sound_reply(line: &str) -> bool {
    #[derive(serde::Deserialize)]
    struct Reply {
        command: String,
        delivered: bool,
    }
    let Ok(reply) = serde_json::from_str::<Reply>(line) else { return false };
    if reply.command != "notification-sound-result" { return false; }
    #[cfg(target_os = "macos")]
    macos::parent_reply(reply.delivered, false);
    #[cfg(not(target_os = "macos"))]
    let _ = reply.delivered;
    true
}

pub(crate) fn parent_disconnected() {
    #[cfg(target_os = "macos")]
    macos::parent_reply(false, true);
}

fn background_muted() -> bool {
    crate::shot::background()
        && std::env::var("FENNEC_DESKTOP_SHOT_SOUND").as_deref() != Ok("1")
}

#[cfg(target_os = "macos")]
mod macos {
    use super::*;
    use objc2::rc::autoreleasepool;
    use objc2::runtime::{AnyObject, Bool};
    use objc2::{class, msg_send};
    use std::ffi::c_void;
    use std::sync::mpsc::{self, RecvTimeoutError, Sender};
    use std::sync::{Mutex, OnceLock};
    use std::io::Write;
    use std::time::Duration;

    #[link(name = "AVFoundation", kind = "framework")]
    unsafe extern "C" {}

    struct PlayRequest {
        project: String,
        message_id: u64,
        triggered_at: Instant,
    }

    static TX: OnceLock<Sender<PlayRequest>> = OnceLock::new();
    #[derive(Default)]
    struct ParentReply {
        disconnected: bool,
        pending: Option<Sender<bool>>,
    }

    static PARENT_REPLY: Mutex<ParentReply> = Mutex::new(ParentReply {
        disconnected: false,
        pending: None,
    });

    pub(super) fn parent_reply(delivered: bool, disconnected: bool) {
        let mut state = PARENT_REPLY.lock().unwrap();
        state.disconnected |= disconnected;
        if let Some(sender) = state.pending.take() {
            let _ = sender.send(delivered);
        }
    }

    pub(super) fn prewarm() {
        let _ = ensure_worker();
    }

    fn ensure_worker() -> &'static Sender<PlayRequest> {
        TX.get_or_init(|| {
            let (tx, rx) = mpsc::channel::<PlayRequest>();
            let _ = std::thread::Builder::new()
                .name("fennec-sound".into())
                .spawn(move || worker_loop(rx));
            tx
        })
    }

    #[cfg_attr(test, allow(dead_code))]
    pub(super) fn trigger(project: String, message_id: u64, triggered_at: Instant) {
        let _ = ensure_worker().send(PlayRequest { project, message_id, triggered_at });
    }

    fn parent_available() -> bool {
        std::env::var("FENNEC_DESKTOP_SOUND_BRIDGE")
            .ok().and_then(|value| value.parse::<libc::pid_t>().ok())
            .is_some_and(|parent| parent == unsafe { libc::getppid() })
    }

    fn deliver_via_parent(req: &PlayRequest, sound_name: Option<&str>) -> bool {
        if !parent_available() {
            return false;
        }
        let (sender, receiver) = mpsc::channel();
        {
            let mut state = PARENT_REPLY.lock().unwrap();
            if state.disconnected {
                return false;
            }
            state.pending = Some(sender);
        }
        let request = serde_json::json!({
            "event": "notification-sound",
            "sound": sound_name.unwrap_or(BUNDLED_SOUND_NAME),
        });
        let sent = {
            let mut output = std::io::stdout().lock();
            writeln!(output, "{request}").and_then(|_| output.flush()).is_ok()
        };
        if !sent {
            parent_reply(false, true);
        }
        let delivered = receiver.recv().unwrap_or(false);
        if delivered {
            let elapsed_us = req.triggered_at.elapsed().as_micros().max(1) as u64;
            LAST_DELAY_US.store(elapsed_us, Ordering::Relaxed);
            tracing::info!(
                target: "fennec_desktop::sound",
                project = %req.project,
                message_id = req.message_id,
                delivery = "parent_user_notification",
                "notification sound handled by Fennec"
            );
        }
        delivered
    }

    struct AvPlayer {
        obj: *mut AnyObject,
        start_secs: f64,
        source_path: Option<PathBuf>,
    }

    impl AvPlayer {
        fn new_from_bytes(bytes: &[u8], start_secs: f64, source_path: Option<PathBuf>) -> Option<Self> {
            autoreleasepool(|_| unsafe {
                let data: *mut AnyObject = msg_send![
                    class!(NSData),
                    dataWithBytes: bytes.as_ptr() as *const c_void,
                    length: bytes.len()
                ];
                if data.is_null() {
                    return None;
                }
                let alloc: *mut AnyObject = msg_send![class!(AVAudioPlayer), alloc];
                let mut err: *mut AnyObject = std::ptr::null_mut();
                let obj: *mut AnyObject = msg_send![alloc, initWithData: data, error: &mut err];
                if obj.is_null() {
                    return None;
                }
                let _: () = msg_send![obj, setCurrentTime: start_secs];
                let _: Bool = msg_send![obj, prepareToPlay];
                Some(Self { obj, start_secs, source_path })
            })
        }

        /// Silent warm-up so CoreAudio HAL and AudioQueue are primed before
        /// direct fallback playback.
        fn warm_audio_hal(&self) {
            autoreleasepool(|_| unsafe {
                let _: () = msg_send![self.obj, setVolume: 0.0f32];
                let _: () = msg_send![self.obj, setCurrentTime: self.start_secs];
                let _: Bool = msg_send![self.obj, play];
                let _: () = msg_send![self.obj, pause];
                let _: () = msg_send![self.obj, setVolume: 1.0f32];
                let _: () = msg_send![self.obj, setCurrentTime: self.start_secs];
                let _: Bool = msg_send![self.obj, prepareToPlay];
            });
        }

        fn play_now(&self) -> bool {
            autoreleasepool(|_| unsafe {
                let playing: Bool = msg_send![self.obj, isPlaying];
                if playing.as_bool() {
                    let _: () = msg_send![self.obj, stop];
                    let _: () = msg_send![self.obj, setCurrentTime: self.start_secs];
                }
                let ok: Bool = msg_send![self.obj, play];
                ok.as_bool()
            })
        }

        fn reprepare(&self) {
            autoreleasepool(|_| unsafe {
                let playing: Bool = msg_send![self.obj, isPlaying];
                if !playing.as_bool() {
                    let _: () = msg_send![self.obj, setCurrentTime: self.start_secs];
                    let _: Bool = msg_send![self.obj, prepareToPlay];
                }
            });
        }
    }

    impl Drop for AvPlayer {
        fn drop(&mut self) {
            if !self.obj.is_null() {
                unsafe {
                    let _: () = msg_send![self.obj, stop];
                    let _: () = msg_send![self.obj, release];
                }
            }
        }
    }

    fn load_player(custom: Option<&Path>) -> Option<AvPlayer> {
        if let Some(path) = custom {
            if let Ok(bytes) = std::fs::read(path) {
                if let Some(p) = AvPlayer::new_from_bytes(&bytes, 0.0, Some(path.to_path_buf())) {
                    return Some(p);
                }
            }
        }
        AvPlayer::new_from_bytes(DEFAULT_SOUND, DEFAULT_START_SECS, None)
    }

    fn worker_loop(rx: mpsc::Receiver<PlayRequest>) {
        let prewarm_start = Instant::now();
        let mut player: Option<AvPlayer> = None;

        if !parent_available() {
            let initial_custom = home_dir().and_then(|h| {
                let prefs = read_prefs(&h);
                custom_sound_path(&h, &prefs)
            });
            player = load_player(initial_custom.as_deref());
            if let Some(p) = &player {
                p.warm_audio_hal();
                tracing::info!(
                    target: "fennec_desktop::sound",
                    prewarm_ms = format!("{:.2}", prewarm_start.elapsed().as_secs_f64() * 1000.0),
                    "notification sound prewarmed (direct fallback)"
                );
            }
        }

        let mut needs_reprepare = false;
        loop {
            let req = if needs_reprepare {
                match rx.recv_timeout(Duration::from_millis(1200)) {
                    Ok(req) => req,
                    Err(RecvTimeoutError::Timeout) => {
                        if let Some(p) = &player {
                            p.reprepare();
                        }
                        needs_reprepare = false;
                        continue;
                    }
                    Err(RecvTimeoutError::Disconnected) => return,
                }
            } else {
                match rx.recv() {
                    Ok(req) => req,
                    Err(_) => return,
                }
            };

            let Some(home) = home_dir() else {
                continue;
            };
            let (enabled, custom) = should_play_in_home(&home);
            let un_sound_name = system_notification_sound_name(&home, custom.as_deref());
            let has_external_custom = custom.is_some() && un_sound_name.is_none();
            if !enabled {
                continue;
            }
            if !has_external_custom && deliver_via_parent(&req, un_sound_name.as_deref()) {
                continue;
            }
            let (enabled, custom) = should_play_in_home(&home);
            if !enabled {
                continue;
            }

            // Direct AVAudioPlayer fallback: reload only if custom sound changed.
            if player.is_none() || player.as_ref().and_then(|p| p.source_path.as_deref()) != custom.as_deref() {
                player = load_player(custom.as_deref());
            }
            let Some(p) = &player else {
                continue;
            };
            if p.play_now() {
                let elapsed_us = req.triggered_at.elapsed().as_micros().max(1) as u64;
                LAST_DELAY_US.store(elapsed_us, Ordering::Relaxed);
                let delay_ms = elapsed_us as f64 / 1000.0;
                tracing::info!(
                    target: "fennec_desktop::sound",
                    project = %req.project,
                    message_id = req.message_id,
                    delay_ms = format!("{delay_ms:.2}"),
                    delivery = "direct_fallback",
                    "notification sound played"
                );
                needs_reprepare = true;
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn recognizes_parent_sound_replies_without_consuming_other_commands() {
        assert!(parent_sound_reply(r#"{"command":"notification-sound-result","delivered":true}"#));
        assert!(parent_sound_reply(r#"{"command":"notification-sound-result","delivered":false}"#));
        assert!(!parent_sound_reply(r#"{"command":"preview","url":"fennec-preview://test"}"#));
        assert!(!parent_sound_reply(r#"{"command":"notification-sound-result","delivered":"true"}"#));
        assert!(!parent_sound_reply("not json"));
    }

    #[test]
    fn respects_desktop_sounds_json_without_reading_dnd_db() {
        let dir = std::env::temp_dir().join(format!("fen718-sound-test-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(dir.join(".config/fennec")).unwrap();
        std::fs::create_dir_all(dir.join("Library/DoNotDisturb/DB")).unwrap();

        // Default: allowed, no custom path.
        assert_eq!(should_play_in_home(&dir), (true, None));

        // Disabled via desktop-sounds.json.
        std::fs::write(dir.join(".config/fennec/desktop-sounds.json"), r#"{"enabled":false}"#).unwrap();
        assert_eq!(should_play_in_home(&dir), (false, None));

        // Re-enabled with custom sound path.
        std::fs::write(
            dir.join(".config/fennec/desktop-sounds.json"),
            r#"{"enabled":true,"message":"custom.mp3"}"#,
        )
        .unwrap();
        assert_eq!(
            should_play_in_home(&dir),
            (true, Some(dir.join(".config/fennec/custom.mp3")))
        );

        // FEN-718: DoNotDisturb/DB/Assertions.json is no longer read (protected by
        // macOS TCC without Full Disk Access); Focus/DND is enforced by macOS via
        // UNUserNotificationCenter instead.
        std::fs::write(
            dir.join("Library/DoNotDisturb/DB/Assertions.json"),
            r#"{"data":[{"storeAssertionRecords":[{"assertionDetails":{}}]}]}"#,
        )
        .unwrap();
        assert_eq!(
            should_play_in_home(&dir),
            (true, Some(dir.join(".config/fennec/custom.mp3")))
        );

        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn resolves_system_notification_sound_names() {
        let home = Path::new("/Users/test");
        assert_eq!(system_notification_sound_name(home, None), None);
        assert_eq!(
            system_notification_sound_name(home, Some(Path::new("/Users/test/Library/Sounds/chime.aiff"))),
            Some("chime.aiff".to_owned())
        );
        assert_eq!(
            system_notification_sound_name(home, Some(Path::new("/Library/Sounds/chime.caf"))),
            Some("chime.caf".to_owned())
        );
        assert_eq!(
            system_notification_sound_name(home, Some(Path::new("/Users/test/.config/fennec/custom.mp3"))),
            None
        );
    }
}
