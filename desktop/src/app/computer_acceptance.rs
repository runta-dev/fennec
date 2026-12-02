use objc2::{class, msg_send, sel};
use objc2::encode::{Encode, Encoding};
use objc2::rc::Retained;
use objc2::runtime::{AnyClass, AnyObject, Bool, Sel};
use objc2_foundation::NSString;
use serde_json::{Value, json};
use std::cell::RefCell;
use std::path::Path;
use std::sync::atomic::{AtomicPtr, Ordering};

#[repr(C)]
#[derive(Clone, Copy, Default)]
struct Point { x: f64, y: f64 }
#[repr(C)]
#[derive(Clone, Copy, Default)]
struct Size { width: f64, height: f64 }
#[repr(C)]
#[derive(Clone, Copy, Default)]
struct Rect { origin: Point, size: Size }
unsafe impl Encode for Point { const ENCODING: Encoding = Encoding::Struct("CGPoint", &[f64::ENCODING, f64::ENCODING]); }
unsafe impl Encode for Size { const ENCODING: Encoding = Encoding::Struct("CGSize", &[f64::ENCODING, f64::ENCODING]); }
unsafe impl Encode for Rect { const ENCODING: Encoding = Encoding::Struct("CGRect", &[Point::ENCODING, Size::ENCODING]); }

static PRIVATE_BOARD: AtomicPtr<AnyObject> = AtomicPtr::new(std::ptr::null_mut());
static ORIGINAL_NAMED: AtomicPtr<std::ffi::c_void> = AtomicPtr::new(std::ptr::null_mut());
thread_local! { static SYSTEM_BOARD: RefCell<Option<Retained<AnyObject>>> = const { RefCell::new(None) }; }

unsafe extern "C" {
    fn class_getClassMethod(class: *const AnyClass, selector: Sel) -> *mut std::ffi::c_void;
    fn method_setImplementation(method: *mut std::ffi::c_void, implementation: *mut std::ffi::c_void) -> *mut std::ffi::c_void;
}

unsafe extern "C" fn private_general(_: *mut AnyObject, _: Sel) -> *mut AnyObject {
    PRIVATE_BOARD.load(Ordering::SeqCst)
}

unsafe extern "C" fn private_named(class: *mut AnyObject, selector: Sel, name: &NSString) -> *mut AnyObject {
    if name.to_string() == "NSGeneralPboard" { return PRIVATE_BOARD.load(Ordering::SeqCst); }
    let original: unsafe extern "C" fn(*mut AnyObject, Sel, &NSString) -> *mut AnyObject = unsafe { std::mem::transmute(ORIGINAL_NAMED.load(Ordering::SeqCst)) };
    unsafe { original(class, selector, name) }
}

fn private_clipboard(text: &str) {
    unsafe {
        if PRIVATE_BOARD.load(Ordering::SeqCst).is_null() {
            let original: Retained<AnyObject> = msg_send![class!(NSPasteboard), generalPasteboard];
            SYSTEM_BOARD.with(|board| board.replace(Some(original)));
            let private: Retained<AnyObject> = msg_send![class!(NSPasteboard), pasteboardWithUniqueName];
            PRIVATE_BOARD.store(Retained::into_raw(private), Ordering::SeqCst);
            let general = class_getClassMethod(class!(NSPasteboard), sel!(generalPasteboard));
            method_setImplementation(general, private_general as *const () as *mut _);
            let named = class_getClassMethod(class!(NSPasteboard), sel!(pasteboardWithName:));
            ORIGINAL_NAMED.store(method_setImplementation(named, private_named as *const () as *mut _), Ordering::SeqCst);
        }
        let board = PRIVATE_BOARD.load(Ordering::SeqCst);
        let _: isize = msg_send![board, clearContents];
        let text = NSString::from_str(text);
        let kind = NSString::from_str("public.utf8-plain-text");
        let _: Bool = msg_send![board, setString: &*text, forType: &*kind];
    }
}

fn frontmost() -> i32 {
    unsafe {
        let workspace: Retained<AnyObject> = msg_send![class!(NSWorkspace), sharedWorkspace];
        let app: Retained<AnyObject> = msg_send![&*workspace, frontmostApplication];
        msg_send![&*app, processIdentifier]
    }
}

fn clipboard_count() -> isize {
    SYSTEM_BOARD.with(|board| unsafe {
        match board.borrow().as_ref() {
            Some(board) => msg_send![&**board, changeCount],
            None => {
                let board: Retained<AnyObject> = msg_send![class!(NSPasteboard), generalPasteboard];
                msg_send![&*board, changeCount]
            }
        }
    })
}

fn key(window: &AnyObject, text: &str, code: u16, flags: usize) {
    unsafe {
        let number: isize = msg_send![window, windowNumber];
        let chars = NSString::from_str(text);
        for kind in [10usize, 11usize] {
            let event: Retained<AnyObject> = msg_send![class!(NSEvent), keyEventWithType: kind, location: Point::default(), modifierFlags: flags, timestamp: 0.0f64, windowNumber: number, context: std::ptr::null::<AnyObject>(), characters: &*chars, charactersIgnoringModifiers: &*chars, isARepeat: Bool::NO, keyCode: code];
            if flags != 0 && kind == 10 {
                let handled: Bool = msg_send![window, performKeyEquivalent: &*event];
                if handled.as_bool() { continue; }
            }
            let responder: Retained<AnyObject> = msg_send![window, firstResponder];
            if kind == 10 {
                let _: () = msg_send![&*responder, keyDown: &*event];
            } else {
                let _: () = msg_send![&*responder, keyUp: &*event];
            }
        }
    }
}

fn frame(value: Rect) -> Value { json!([value.origin.x, value.origin.y, value.size.width, value.size.height]) }

pub(super) fn perform(web: &AnyObject, container: &AnyObject, command: &Value, path: &Path) {
    if !crate::shot::background() { return; }
    let before = frontmost();
    let clipboard_before = clipboard_count();
    let mut hit_description = String::new();
    unsafe {
        let window: Retained<AnyObject> = msg_send![web, window];
        match command["action"].as_str().unwrap_or("inspect") {
            "click" => {
                let bounds: Rect = msg_send![web, bounds];
                let flipped: Bool = msg_send![web, isFlipped];
                let x = command["x"].as_f64().unwrap_or(0.0);
                let y = command["y"].as_f64().unwrap_or(0.0);
                let local = Point { x, y: if flipped.as_bool() { y } else { bounds.size.height-y } };
                let location: Point = msg_send![web, convertPoint: local, toView: std::ptr::null::<AnyObject>()];
                let number: isize = msg_send![&*window, windowNumber];
                let content: Retained<AnyObject> = msg_send![&*window, contentView];
                let target: Retained<AnyObject> = msg_send![&*content, hitTest: location];
                let description: Retained<NSString> = msg_send![&*target, description];
                hit_description = description.to_string();
                let _: Bool = msg_send![&*window, makeFirstResponder: &*target];
                for kind in [1usize, 2usize] {
                    let event: Retained<AnyObject> = msg_send![class!(NSEvent), mouseEventWithType: kind, location: location, modifierFlags: 0usize, timestamp: 0.0f64, windowNumber: number, context: std::ptr::null::<AnyObject>(), eventNumber: 0isize, clickCount: 1isize, pressure: 1.0f32];
                    if kind == 1 {
                        let _: () = msg_send![&*target, mouseDown: &*event];
                    } else {
                        let _: () = msg_send![&*target, mouseUp: &*event];
                    }
                }
            }
            "type" => {
                for character in command["text"].as_str().unwrap_or("").chars() {
                    let code = match character { 'a' => 0, 's' => 1, 'd' => 2, 'f' => 3, 'h' => 4, 'g' => 5, 'z' => 6, 'x' => 7, 'c' => 8, 'v' => 9, 'b' => 11, 'q' => 12, 'w' => 13, 'e' => 14, 'r' => 15, 'y' => 16, 't' => 17, 'o' => 31, 'u' => 32, 'i' => 34, 'p' => 35, 'l' => 37, 'j' => 38, 'k' => 40, 'n' => 45, 'm' => 46, _ => 0 };
                    key(&window, &character.to_string(), code, 0);
                }
            }
            "tab" => key(&window, "\t", 48, 0),
            "enter" => key(&window, "\r", 36, 0),
            "paste" => {
                private_clipboard(command["text"].as_str().unwrap_or(""));
                key(&window, "v", 9, 1usize << 20);
            }
            _ => {}
        }
        let visible: Bool = msg_send![&*window, isVisible];
        let number: isize = msg_send![&*window, windowNumber];
        let hidden: Bool = msg_send![container, isHidden];
        let bounds: Rect = msg_send![web, bounds];
        let clip: Rect = msg_send![container, frame];
        let native_frame: Rect = msg_send![web, frame];
        let responder: Retained<AnyObject> = msg_send![&*window, firstResponder];
        let description: Retained<NSString> = msg_send![&*responder, description];
        let result = json!({"surface":true,"action":command["action"],"hit":hit_description,"frontmost_before":before,"frontmost_after":frontmost(),"clipboard_before":clipboard_before,"clipboard_after":clipboard_count(),"bounds":frame(bounds),"container":frame(clip),"container_hidden":hidden.as_bool(),"web_frame":frame(native_frame),"window_visible":visible.as_bool(),"window_number":number,"responder":description.to_string()});
        let _ = std::fs::write(format!("{}.computer-result.json", path.display()), result.to_string());
        let output = format!("{}.web-state.json", path.display());
        let completion = block2::RcBlock::new(move |value: *mut AnyObject, error: *mut AnyObject| {
            if !error.is_null() || value.is_null() { return; }
            let text: Retained<NSString> = msg_send![value, description];
            let _ = std::fs::write(&output, text.to_string());
        });
        let script = NSString::from_str("JSON.stringify({connected:document.getElementById('status').hidden,canvas:(()=>{const canvas=document.querySelector('canvas');if(!canvas)return null;const rect=canvas.getBoundingClientRect();return {x:rect.x,y:rect.y,width:rect.width,height:rect.height}})()})");
        let _: () = msg_send![web, evaluateJavaScript: &*script, completionHandler: &*completion];
    }
}
