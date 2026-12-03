//! FEN-804: the Dock icon follows Fennec's own theme (Dark, Light, or the
//! system's), not only the system's appearance. `settings::set` calls `show`
//! with the resolved dark flag on every change, so a switch in Settings, in the
//! menu bar, or of the system appearance (theme "system") updates it at once.
//!
//! The images are `native/macos/AppIcon.png` and `AppIcon-Dark.png` (the iOS
//! light and dark app icons on the macOS icon grid) at 512 px. Setting
//! `applicationIconImage` leaves the Dock tile's badge label alone. When the
//! window is not running, the bundle's `Assets.car` (from `AppIcon.icon`)
//! gives Finder and the Dock the system-appearance variant on macOS 26+.

const LIGHT: &[u8] = include_bytes!("../assets/dock-icon-light.png");
const DARK: &[u8] = include_bytes!("../assets/dock-icon-dark.png");

pub(crate) fn image(dark: bool) -> &'static [u8] {
    if dark { DARK } else { LIGHT }
}

#[cfg(target_os = "macos")]
pub(crate) fn show(dark: bool) {
    use objc2::rc::{Allocated, Retained};
    use objc2::runtime::AnyObject;
    use objc2::{class, msg_send};
    use std::cell::Cell;

    #[link(name = "AppKit", kind = "framework")]
    unsafe extern "C" {
        static NSApp: *mut AnyObject;
    }
    thread_local! { static SHOWN: Cell<Option<bool>> = const { Cell::new(None) }; }

    // Only on the main thread, and only once GPUI has made its NSApplication:
    // asking for `sharedApplication` earlier would create a plain one instead.
    if cfg!(test) || unsafe { libc::pthread_main_np() } == 0 {
        return;
    }
    let app = unsafe { NSApp };
    if app.is_null() || SHOWN.with(|s| s.get()) == Some(dark) {
        return;
    }
    let png = image(dark);
    unsafe {
        let data: Retained<AnyObject> = msg_send![
            class!(NSData),
            dataWithBytes: png.as_ptr().cast::<std::ffi::c_void>(),
            length: png.len()
        ];
        let alloc: Allocated<AnyObject> = msg_send![class!(NSImage), alloc];
        let image: Option<Retained<AnyObject>> = msg_send![alloc, initWithData: &*data];
        let Some(image) = image else { return };
        let _: () = msg_send![app, setApplicationIconImage: &*image];
    }
    SHOWN.with(|s| s.set(Some(dark)));
}

#[cfg(not(target_os = "macos"))]
pub(crate) fn show(_dark: bool) {}

#[cfg(test)]
mod tests {
    fn size(png: &[u8]) -> (u32, u32) {
        assert_eq!(&png[..8], b"\x89PNG\r\n\x1a\n");
        let n = |at: usize| u32::from_be_bytes(png[at..at + 4].try_into().unwrap());
        (n(16), n(20))
    }

    #[test]
    fn both_dock_icons_are_512_px_pngs_and_differ() {
        assert_eq!(size(super::image(false)), (512, 512));
        assert_eq!(size(super::image(true)), (512, 512));
        assert_ne!(super::image(false), super::image(true));
    }
}
