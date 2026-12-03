//! FEN-550 / FEN-718: notification sound for owner agent messages.
//!
//! On macOS app bundles, plays a sound-only `UNUserNotificationCenter` request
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
const BUNDLED_SOUND_NAME: &str = "fennec-message.wav";

/// Embedded Sand Step chime (48 kHz mono PCM WAV) for direct fallback playback.
#[cfg_attr(not(target_os = "macos"), allow(dead_code))]
const DEFAULT_SOUND: &[u8] = include_bytes!("../../internal/desktopactivity/assets/message.wav");

/// Sand Step starts immediately, with no leading MP3 padding to skip.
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

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
#[cfg_attr(not(target_os = "macos"), allow(dead_code))]
pub(crate) enum NotificationAuth {
    /// Not running inside a `.app` bundle (or settings could not be queried).
    Unavailable,
    /// User has not yet answered the macOS notification authorization prompt.
    NotDetermined,
    /// Notification authorization is granted and sound playback is enabled.
    Authorized,
    /// Notification permission was denied or notification sounds are disabled.
    Denied,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
#[cfg_attr(not(target_os = "macos"), allow(dead_code))]
pub(crate) enum DeliveryPlan {
    /// Sound is disabled in `desktop-sounds.json`.
    Suppress,
    /// Deliver a sound-only `UNNotificationRequest` so macOS enforces Focus/DND.
    SystemNotification,
    /// Request `[.sound]` authorization once, then deliver if granted.
    RequestAuthThenDeliver,
    /// Play directly via `AVAudioPlayer` (fallback when unbundled, denied, or
    /// using an external custom sound path).
    DirectPlayback,
}

/// Maps raw `UNAuthorizationStatus` and `UNNotificationSetting` values from
/// `UNNotificationSettings` to `NotificationAuth`.
#[cfg_attr(not(target_os = "macos"), allow(dead_code))]
pub(crate) fn classify_notification_settings(auth_status: isize, sound_setting: isize) -> NotificationAuth {
    // UNAuthorizationStatus: NotDetermined=0, Denied=1, Authorized=2, Provisional=3
    // UNNotificationSetting: NotSupported=0, Disabled=1, Enabled=2
    match auth_status {
        0 => NotificationAuth::NotDetermined,
        2 | 3 if sound_setting == 2 => NotificationAuth::Authorized,
        _ => NotificationAuth::Denied,
    }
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

/// Chooses how a notification sound should be delivered.
#[cfg_attr(not(target_os = "macos"), allow(dead_code))]
pub(crate) fn plan_delivery(
    enabled: bool,
    auth: NotificationAuth,
    has_external_custom_sound: bool,
) -> DeliveryPlan {
    if !enabled {
        return DeliveryPlan::Suppress;
    }
    if has_external_custom_sound {
        return DeliveryPlan::DirectPlayback;
    }
    match auth {
        NotificationAuth::Authorized => DeliveryPlan::SystemNotification,
        NotificationAuth::NotDetermined => DeliveryPlan::RequestAuthThenDeliver,
        NotificationAuth::Denied | NotificationAuth::Unavailable => DeliveryPlan::DirectPlayback,
    }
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

fn background_muted() -> bool {
    crate::shot::background()
        && std::env::var("FENNEC_DESKTOP_SHOT_SOUND").as_deref() != Ok("1")
}

#[cfg(target_os = "macos")]
mod macos {
    use super::*;
    use block2::{Block, RcBlock};
    use objc2::rc::autoreleasepool;
    use objc2::runtime::{AnyClass, AnyObject, Bool, ClassBuilder, Sel};
    use objc2::{class, msg_send, sel};
    use objc2_foundation::NSString;
    use std::ffi::c_void;
    use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
    use std::sync::mpsc::{self, RecvTimeoutError, Sender};
    use std::sync::{Arc, Mutex, OnceLock};
    use std::time::Duration;

    #[link(name = "AVFoundation", kind = "framework")]
    unsafe extern "C" {}

    #[link(name = "UserNotifications", kind = "framework")]
    unsafe extern "C" {}

    const UN_AUTHORIZATION_OPTION_SOUND: usize = 1 << 1;
    const UN_NOTIFICATION_PRESENTATION_OPTION_SOUND: usize = 1 << 1;

    struct PlayRequest {
        project: String,
        message_id: u64,
        triggered_at: Instant,
        authorization_attempted: bool,
    }

    static TX: OnceLock<Sender<PlayRequest>> = OnceLock::new();
    static REQUEST_SEQ: AtomicU64 = AtomicU64::new(1);
    static AUTH_REQUEST_IN_FLIGHT: AtomicBool = AtomicBool::new(false);
    static DELEGATE_INSTALLED: OnceLock<usize> = OnceLock::new();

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
        let _ = ensure_worker().send(PlayRequest { project, message_id, triggered_at, authorization_attempted: false });
    }

    /// Returns true only when running inside a `.app` bundle with a bundle
    /// identifier. Calling `UNUserNotificationCenter.currentNotificationCenter`
    /// outside an app bundle throws `NSInternalInconsistencyException`.
    fn is_app_bundle() -> bool {
        autoreleasepool(|_| unsafe {
            let bundle: *mut AnyObject = msg_send![class!(NSBundle), mainBundle];
            if bundle.is_null() {
                return false;
            }
            let bundle_id: *mut AnyObject = msg_send![bundle, bundleIdentifier];
            if bundle_id.is_null() {
                return false;
            }
            let bundle_url: *mut AnyObject = msg_send![bundle, bundleURL];
            if bundle_url.is_null() {
                return false;
            }
            let ext: *mut NSString = msg_send![bundle_url, pathExtension];
            if ext.is_null() {
                return false;
            }
            (&*ext).to_string().eq_ignore_ascii_case("app")
        })
    }

    fn bundled_sound_exists() -> bool {
        autoreleasepool(|_| unsafe {
            let bundle: *mut AnyObject = msg_send![class!(NSBundle), mainBundle];
            if bundle.is_null() {
                return false;
            }
            let name = NSString::from_str("fennec-message");
            let ext = NSString::from_str("wav");
            let path: *mut AnyObject = msg_send![bundle, pathForResource: &*name, ofType: &*ext];
            !path.is_null()
        })
    }

    unsafe extern "C-unwind" fn will_present_notification(
        _this: &AnyObject,
        _sel: Sel,
        _center: *mut AnyObject,
        _notification: *mut AnyObject,
        completion_handler: *mut Block<dyn Fn(usize)>,
    ) {
        if !completion_handler.is_null() {
            unsafe { (*completion_handler).call((UN_NOTIFICATION_PRESENTATION_OPTION_SOUND,)) };
        }
    }

    fn install_notification_delegate() {
        if !is_app_bundle() {
            return;
        }
        let _ = DELEGATE_INSTALLED.get_or_init(|| {
            autoreleasepool(|_| unsafe {
                let cls: &AnyClass = if let Some(existing) = AnyClass::get(c"FennecSoundNotificationDelegate") {
                    existing
                } else {
                    let Some(mut builder) = ClassBuilder::new(c"FennecSoundNotificationDelegate", class!(NSObject)) else {
                        return 0;
                    };
                    builder.add_method(
                        sel!(userNotificationCenter:willPresentNotification:withCompletionHandler:),
                        will_present_notification as unsafe extern "C-unwind" fn(_, _, _, _, _),
                    );
                    builder.register()
                };
                let delegate: *mut AnyObject = msg_send![cls, new];
                if delegate.is_null() {
                    return 0;
                }
                let center: *mut AnyObject = msg_send![class!(UNUserNotificationCenter), currentNotificationCenter];
                let _: () = msg_send![center, setDelegate: delegate];
                // Intentionally retain delegate for the lifetime of the app
                // because UNUserNotificationCenter.delegate is weak.
                delegate as usize
            })
        });
    }

    fn query_notification_auth() -> NotificationAuth {
        if !is_app_bundle() {
            return NotificationAuth::Unavailable;
        }
        install_notification_delegate();
        let (tx, rx) = mpsc::channel::<NotificationAuth>();
        let tx = Arc::new(Mutex::new(Some(tx)));
        let block = RcBlock::new(move |settings: *mut AnyObject| {
            let auth = if settings.is_null() {
                NotificationAuth::Unavailable
            } else {
                unsafe {
                    let status: isize = msg_send![settings, authorizationStatus];
                    let sound: isize = msg_send![settings, soundSetting];
                    classify_notification_settings(status, sound)
                }
            };
            if let Ok(mut guard) = tx.lock() {
                if let Some(sender) = guard.take() {
                    let _ = sender.send(auth);
                }
            }
        });
        autoreleasepool(|_| unsafe {
            let center: *mut AnyObject = msg_send![class!(UNUserNotificationCenter), currentNotificationCenter];
            let _: () = msg_send![center, getNotificationSettingsWithCompletionHandler: &*block];
        });
        rx.recv_timeout(Duration::from_millis(500)).unwrap_or(NotificationAuth::Unavailable)
    }

    fn build_un_sound(sound_name: Option<&str>) -> *mut AnyObject {
        unsafe {
            if let Some(name) = sound_name {
                let ns_name = NSString::from_str(name);
                let sound: *mut AnyObject = msg_send![class!(UNNotificationSound), soundNamed: &*ns_name];
                if !sound.is_null() {
                    return sound;
                }
            }
            if bundled_sound_exists() {
                let ns_name = NSString::from_str(BUNDLED_SOUND_NAME);
                let sound: *mut AnyObject = msg_send![class!(UNNotificationSound), soundNamed: &*ns_name];
                if !sound.is_null() {
                    return sound;
                }
            }
            msg_send![class!(UNNotificationSound), defaultSound]
        }
    }

    /// Submits a sound-only `UNNotificationRequest` (no title, subtitle, or body)
    /// with `trigger: nil` for immediate delivery. Returns `true` if submitted
    /// without error, `false` if submission failed or timed out.
    fn deliver_user_notification(req: &PlayRequest, sound_name: Option<&str>) -> bool {
        if !is_app_bundle() {
            return false;
        }
        install_notification_delegate();
        let (tx, rx) = mpsc::channel::<bool>();
        let tx = Arc::new(Mutex::new(Some(tx)));
        let block = RcBlock::new(move |error: *mut AnyObject| {
            let ok = error.is_null();
            if !ok {
                let desc = autoreleasepool(|_| unsafe {
                    let d: *mut NSString = msg_send![error, localizedDescription];
                    if d.is_null() { String::from("unknown error") } else { (&*d).to_string() }
                });
                tracing::warn!(
                    target: "fennec_desktop::sound",
                    error = %desc,
                    "UNUserNotificationCenter sound submission failed"
                );
            }
            if let Ok(mut guard) = tx.lock() {
                if let Some(sender) = guard.take() {
                    let _ = sender.send(ok);
                }
            }
        });
        let seq = REQUEST_SEQ.fetch_add(1, Ordering::Relaxed);
        let id = format!("fennec-sound-{}-{}-{seq}", req.project, req.message_id);
        autoreleasepool(|_| unsafe {
            let content: *mut AnyObject = msg_send![class!(UNMutableNotificationContent), new];
            if content.is_null() {
                return;
            }
            let sound = build_un_sound(sound_name);
            let _: () = msg_send![content, setSound: sound];
            let ns_id = NSString::from_str(&id);
            let request: *mut AnyObject = msg_send![
                class!(UNNotificationRequest),
                requestWithIdentifier: &*ns_id,
                content: content,
                trigger: std::ptr::null::<AnyObject>()
            ];
            let _: () = msg_send![content, release];
            if request.is_null() {
                return;
            }
            let center: *mut AnyObject = msg_send![class!(UNUserNotificationCenter), currentNotificationCenter];
            let _: () = msg_send![center, addNotificationRequest: request, withCompletionHandler: &*block];
        });
        let ok = rx.recv_timeout(Duration::from_millis(500)).unwrap_or(false);
        if ok {
            let elapsed_us = req.triggered_at.elapsed().as_micros().max(1) as u64;
            LAST_DELAY_US.store(elapsed_us, Ordering::Relaxed);
            let delay_ms = elapsed_us as f64 / 1000.0;
            tracing::info!(
                target: "fennec_desktop::sound",
                project = %req.project,
                message_id = req.message_id,
                delay_ms = format!("{delay_ms:.2}"),
                delivery = "user_notification",
                "notification sound played"
            );
        }
        ok
    }

    /// Requests `[.sound]` notification authorization asynchronously on first use.
    /// Does not block the worker thread while the user decides on the system banner.
    fn request_sound_auth_async(req: PlayRequest, sound_name: Option<String>) {
        if AUTH_REQUEST_IN_FLIGHT.swap(true, Ordering::AcqRel) {
            return;
        }
        install_notification_delegate();
        let req_slot = Arc::new(Mutex::new(Some((req, sound_name))));
        let block = RcBlock::new(move |granted: Bool, error: *mut AnyObject| {
            AUTH_REQUEST_IN_FLIGHT.store(false, Ordering::Release);
            let granted = granted.as_bool() && error.is_null();
            tracing::info!(
                target: "fennec_desktop::sound",
                granted,
                "UNUserNotificationCenter sound authorization completed"
            );
            if let Ok(mut guard) = req_slot.lock() {
                if let Some((mut req, sound_name)) = guard.take() {
                    if granted {
                        let _ = deliver_user_notification(&req, sound_name.as_deref());
                    } else {
                        // User declined notification permission: retain normal playback
                        // via direct fallback without reading DoNotDisturb DB.
                        req.authorization_attempted = true;
                        let _ = ensure_worker().send(req);
                    }
                }
            }
        });
        autoreleasepool(|_| unsafe {
            let center: *mut AnyObject = msg_send![class!(UNUserNotificationCenter), currentNotificationCenter];
            let _: () = msg_send![
                center,
                requestAuthorizationWithOptions: UN_AUTHORIZATION_OPTION_SOUND,
                completionHandler: &*block
            ];
        });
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

        if is_app_bundle() {
            install_notification_delegate();
            let auth = query_notification_auth();
            tracing::info!(
                target: "fennec_desktop::sound",
                ?auth,
                prewarm_ms = format!("{:.2}", prewarm_start.elapsed().as_secs_f64() * 1000.0),
                "notification sound ready"
            );
        } else {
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
            let auth = match query_notification_auth() {
                NotificationAuth::NotDetermined if req.authorization_attempted => NotificationAuth::Unavailable,
                auth => auth,
            };
            match plan_delivery(enabled, auth, has_external_custom) {
                DeliveryPlan::Suppress => continue,
                DeliveryPlan::SystemNotification => {
                    if deliver_user_notification(&req, un_sound_name.as_deref()) {
                        continue;
                    }
                    // Fall through to direct playback if UNUserNotificationCenter
                    // rejected the request unexpectedly.
                }
                DeliveryPlan::RequestAuthThenDeliver => {
                    request_sound_auth_async(req, un_sound_name);
                    continue;
                }
                DeliveryPlan::DirectPlayback => {}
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
    fn classifies_un_notification_settings() {
        assert_eq!(classify_notification_settings(0, 0), NotificationAuth::NotDetermined);
        assert_eq!(classify_notification_settings(0, 2), NotificationAuth::NotDetermined);
        assert_eq!(classify_notification_settings(1, 0), NotificationAuth::Denied);
        assert_eq!(classify_notification_settings(1, 2), NotificationAuth::Denied);
        assert_eq!(classify_notification_settings(2, 2), NotificationAuth::Authorized);
        assert_eq!(classify_notification_settings(2, 1), NotificationAuth::Denied);
        assert_eq!(classify_notification_settings(2, 0), NotificationAuth::Denied);
        assert_eq!(classify_notification_settings(3, 2), NotificationAuth::Authorized);
        assert_eq!(classify_notification_settings(3, 1), NotificationAuth::Denied);
    }

    #[test]
    fn plans_delivery_by_notification_authorization() {
        assert_eq!(
            plan_delivery(false, NotificationAuth::Authorized, false),
            DeliveryPlan::Suppress
        );
        assert_eq!(
            plan_delivery(true, NotificationAuth::Authorized, false),
            DeliveryPlan::SystemNotification
        );
        assert_eq!(
            plan_delivery(true, NotificationAuth::NotDetermined, false),
            DeliveryPlan::RequestAuthThenDeliver
        );
        assert_eq!(
            plan_delivery(true, NotificationAuth::Denied, false),
            DeliveryPlan::DirectPlayback
        );
        assert_eq!(
            plan_delivery(true, NotificationAuth::Unavailable, false),
            DeliveryPlan::DirectPlayback
        );
        assert_eq!(
            plan_delivery(true, NotificationAuth::Authorized, true),
            DeliveryPlan::DirectPlayback
        );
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
