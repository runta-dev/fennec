//! Play the notification sound chosen in Settings on explicit preview.

use std::path::{Path, PathBuf};

#[cfg_attr(not(target_os = "macos"), allow(dead_code))]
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

/// FEN-1152: Settings › Custom sound › Preview. Plays the current sound (the
/// chosen file, or the default) right away, even with sounds switched off.
pub fn preview() {
    if background_muted() { return; }
    #[cfg(all(target_os = "macos", not(test)))]
    macos::preview();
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
    use std::sync::{OnceLock, mpsc};

    #[link(name = "AVFoundation", kind = "framework")]
    unsafe extern "C" {}

    // Keep the player alive between clicks. The audio thread starts on the
    // first preview and owns the native player for its entire lifetime.
    pub(super) fn preview() {
        static TX: OnceLock<mpsc::Sender<()>> = OnceLock::new();
        let tx = TX.get_or_init(|| {
            let (tx, rx) = mpsc::channel();
            std::thread::spawn(move || {
                let mut current: Option<AvPlayer> = None;
                while rx.recv().is_ok() {
                    drop(current.take());
                    current = std::env::var_os("HOME")
                        .filter(|home| !home.is_empty())
                        .and_then(|home| custom_sound_in_home(Path::new(&home)))
                        .and_then(|file| std::fs::read(file).ok())
                        .and_then(|bytes| AvPlayer::new_from_bytes(&bytes))
                        .or_else(|| AvPlayer::new_from_bytes(DEFAULT_SOUND));
                    if let Some(player) = &current {
                        player.play();
                    }
                }
            });
            tx
        });
        let _ = tx.send(());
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
    fn custom_sound_comes_only_from_settings_copies() {
        let dir = std::env::temp_dir().join(format!("fen1152-custom-sound-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        let config = dir.join(".config/fennec");
        std::fs::create_dir_all(config.join("sounds")).unwrap();
        assert_eq!(custom_sound_in_home(&dir), None);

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
