//! Session chimes and the sound preview in Settings.

use std::path::{Path, PathBuf};

#[cfg(all(target_os = "macos", not(test)))]
const DEFAULT_SOUND: &[u8] = include_bytes!("../../internal/desktopactivity/assets/task-done.wav");

/// The custom sound chosen in Settings, if one is set and its copy exists.
/// Only a name the daemon writes (`custom-<hash>.<ext>`) is accepted, so the
/// file cannot point outside `~/.config/fennec/sounds/`.
#[cfg_attr(not(target_os = "macos"), allow(dead_code))]
pub(crate) fn custom_sound_in_home(home: &Path) -> Option<PathBuf> {
    #[derive(serde::Deserialize, Default)]
    struct Settings {
        #[serde(default)]
        notification_sound_file: String,
    }
    let config = home.join(".config").join("fennec");
    let settings: Settings = std::fs::read(config.join("desktop-settings.json"))
        .ok()
        .and_then(|b| serde_json::from_slice(&b).ok())
        .unwrap_or_default();
    let name = settings.notification_sound_file;
    let ext = name.rsplit_once('.').map(|(_, e)| e).unwrap_or("");
    let safe = name.starts_with("custom-")
        && !name.contains(['/', '\\'])
        && !name.contains("..")
        && ["mp3", "wav", "m4a", "aiff", "aif"].contains(&ext);
    let path = config.join("sounds").join(name);
    (safe && path.is_file()).then_some(path)
}

/// The desktop settings switch is checked by the window. Keep honoring
/// the legacy mute as well, without loading its old sound paths.
#[cfg(any(test, target_os = "macos"))]
fn muted_in_home(home: &Path) -> bool {
    std::fs::read(home.join(".config/fennec/desktop-sounds.json"))
        .ok()
        .and_then(|b| serde_json::from_slice::<serde_json::Value>(&b).ok())
        .is_some_and(|p| p["enabled"] == false)
}

/// Fennec.app submits the bundled sound through Notification Center so
/// Focus applies. Only the sound name travels over the private pipe.
#[cfg(any(test, target_os = "macos"))]
fn request_chime(mut input: impl std::io::BufRead, mut output: impl std::io::Write) -> bool {
    let message = b"{\"event\":\"notification-sound\",\"sound\":\"fennec-task-done.wav\"}\n";
    if output.write_all(message).and_then(|_| output.flush()).is_err() {
        return false;
    }
    let mut reply = String::new();
    input.read_line(&mut reply).is_ok()
        && serde_json::from_str::<serde_json::Value>(&reply).is_ok_and(|reply| {
            reply["command"] == "notification-sound-result" && reply["delivered"] == true
        })
}

#[cfg(test)]
thread_local! {
    pub(crate) static CHIMES: std::cell::Cell<usize> = const { std::cell::Cell::new(0) };
}

pub fn notify() {
    if background_muted() {
        return;
    }
    #[cfg(test)]
    CHIMES.set(CHIMES.get() + 1);
    #[cfg(all(target_os = "macos", not(test)))]
    macos::play(macos::Playback::Notification);
}

/// Preview plays the chosen file or the default even with sounds switched off.
pub fn preview() {
    if background_muted() { return; }
    #[cfg(all(target_os = "macos", not(test)))]
    macos::play(macos::Playback::Preview);
}

fn background_muted() -> bool {
    crate::shot::background()
        && std::env::var("FENNEC_DESKTOP_SHOT_SOUND").as_deref() != Ok("1")
}

#[cfg(all(target_os = "macos", not(test)))]
mod macos {
    use super::*;
    use objc2::rc::autoreleasepool;
    use objc2::runtime::{AnyObject, Bool};
    use objc2::{class, msg_send};
    use std::ffi::c_void;
    use std::sync::{OnceLock, mpsc};

    #[link(name = "AVFoundation", kind = "framework")]
    unsafe extern "C" {}

    pub(super) enum Playback {
        Notification,
        Preview,
    }

    fn parent_chime() -> bool {
        std::env::var("FENNEC_DESKTOP_SOUND_BRIDGE")
            .ok()
            .and_then(|s| s.parse::<libc::pid_t>().ok())
            .is_some_and(|pid| pid == unsafe { libc::getppid() })
            && request_chime(std::io::stdin().lock(), std::io::stdout())
    }

    // Only the audio thread waits for the host's reply. Keep at most one
    // pending sound while macOS asks for notification permission.
    pub(super) fn play(request: Playback) {
        static TX: OnceLock<mpsc::SyncSender<Playback>> = OnceLock::new();
        let tx = TX.get_or_init(|| {
            let (tx, rx) = mpsc::sync_channel(1);
            std::thread::spawn(move || {
                let mut current: Option<AvPlayer> = None;
                let home = std::env::var_os("HOME")
                    .filter(|h| !h.is_empty())
                    .map(PathBuf::from);
                while let Ok(request) = rx.recv() {
                    let notify = matches!(request, Playback::Notification);
                    if notify && home.as_deref().is_some_and(muted_in_home) {
                        continue;
                    }
                    drop(current.take());
                    current = home.as_deref()
                        .and_then(custom_sound_in_home)
                        .and_then(|file| std::fs::read(file).ok())
                        .and_then(|bytes| AvPlayer::new_from_bytes(&bytes));
                    if current.is_none() {
                        if notify && parent_chime() {
                            continue;
                        }
                        current = AvPlayer::new_from_bytes(DEFAULT_SOUND);
                    }
                    if let Some(player) = &current {
                        player.play();
                    }
                }
            });
            tx
        });
        let _ = tx.try_send(request);
    }

    struct AvPlayer {
        obj: *mut AnyObject,
    }

    impl AvPlayer {
        fn new_from_bytes(bytes: &[u8]) -> Option<Self> {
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
                let _: Bool = msg_send![obj, prepareToPlay];
                Some(Self { obj })
            })
        }

        fn play(&self) {
            autoreleasepool(|_| unsafe {
                let _: Bool = msg_send![self.obj, play];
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
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn notification_pipe_sends_only_a_sound_and_checks_the_host_reply() {
        for (reply, delivered) in [
            (r#"{"command":"notification-sound-result","delivered":true}"#, true),
            (r#"{"command":"notification-sound-result","delivered":false}"#, false),
            (r#"{"command":"unrelated","delivered":true}"#, false),
            ("", false),
        ] {
            let mut sent = Vec::new();
            assert_eq!(request_chime(reply.as_bytes(), &mut sent), delivered);
            assert_eq!(sent.last(), Some(&b'\n'));
            assert_eq!(
                serde_json::from_slice::<serde_json::Value>(&sent).unwrap(),
                serde_json::json!({"event": "notification-sound", "sound": "fennec-task-done.wav"})
            );
        }
    }

    #[test]
    fn custom_sound_comes_only_from_settings_copies() {
        let dir = std::env::temp_dir().join(format!("fen1152-custom-sound-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        let config = dir.join(".config/fennec");
        std::fs::create_dir_all(config.join("sounds")).unwrap();
        assert_eq!(custom_sound_in_home(&dir), None);
        assert!(!muted_in_home(&dir));
        std::fs::write(config.join("desktop-sounds.json"), r#"{"enabled":false}"#).unwrap();
        assert!(muted_in_home(&dir));

        // The legacy Herdr path in desktop-sounds.json is never a custom sound.
        std::fs::write(config.join("desktop-sounds.json"), r#"{"done":"custom-sounds/herdr-soft-pair.mp3"}"#).unwrap();
        assert_eq!(custom_sound_in_home(&dir), None);

        let settings = config.join("desktop-settings.json");
        std::fs::write(&settings, r#"{"notification_sound_file":"custom-0123456789abcdef.mp3"}"#).unwrap();
        // Missing copy: the default plays.
        assert_eq!(custom_sound_in_home(&dir), None);
        std::fs::write(config.join("sounds/custom-0123456789abcdef.mp3"), b"x").unwrap();
        assert_eq!(custom_sound_in_home(&dir), Some(config.join("sounds/custom-0123456789abcdef.mp3")));

        // Names the daemon never writes are refused.
        for bad in ["../desktop-sounds.json", "custom-a/../../x.mp3", "custom-x.txt", "herdr.mp3"] {
            std::fs::write(&settings, format!(r#"{{"notification_sound_file":"{bad}"}}"#)).unwrap();
            assert_eq!(custom_sound_in_home(&dir), None, "{bad}");
        }
        let _ = std::fs::remove_dir_all(&dir);
    }
}
