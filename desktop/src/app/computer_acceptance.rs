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
thread_local! { static RECORDING: RefCell<Option<Retained<AnyObject>>> = const { RefCell::new(None) }; }

unsafe extern "C" {
    fn class_getClassMethod(class: *const AnyClass, selector: Sel) -> *mut std::ffi::c_void;
    fn method_setImplementation(method: *mut std::ffi::c_void, implementation: *mut std::ffi::c_void) -> *mut std::ffi::c_void;
    fn CFRelease(value: *const std::ffi::c_void);
    fn CGWindowListCreateImage(bounds: Rect, option: u32, window: u32, image_option: u32) -> *mut std::ffi::c_void;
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

fn capture_window(number: u32, output: &Path) {
    unsafe {
        let capture = CGWindowListCreateImage(Rect { origin: Point { x: f64::INFINITY, y: f64::INFINITY }, size: Size::default() }, 8, number, 1);
        if capture.is_null() { return; }
        let allocated: objc2::rc::Allocated<AnyObject> = msg_send![class!(NSBitmapImageRep), alloc];
        let bitmap: Retained<AnyObject> = msg_send![allocated, initWithCGImage: capture];
        let properties: Retained<AnyObject> = msg_send![class!(NSDictionary), new];
        let data: Retained<AnyObject> = msg_send![&*bitmap, representationUsingType: 4usize, properties: &*properties];
        let output = NSString::from_str(&output.to_string_lossy());
        let _: Bool = msg_send![&*data, writeToFile: &*output, atomically: Bool::YES];
        CFRelease(capture);
    }
}

fn capture_web(web: &AnyObject, output: std::path::PathBuf) {
    unsafe {
        let completion = block2::RcBlock::new(move |image: *mut AnyObject, error: *mut AnyObject| {
            if image.is_null() || !error.is_null() { return; }
            let data: Retained<AnyObject> = msg_send![image, TIFFRepresentation];
            let bitmap: Retained<AnyObject> = msg_send![class!(NSBitmapImageRep), imageRepWithData: &*data];
            let properties: Retained<AnyObject> = msg_send![class!(NSDictionary), new];
            let data: Retained<AnyObject> = msg_send![&*bitmap, representationUsingType: 4usize, properties: &*properties];
            let output = NSString::from_str(&output.to_string_lossy());
            let _: Bool = msg_send![&*data, writeToFile: &*output, atomically: Bool::YES];
        });
        let _: () = msg_send![web, takeSnapshotWithConfiguration: std::ptr::null::<AnyObject>(), completionHandler: &*completion];
    }
}

pub(super) fn perform(web: &AnyObject, container: &AnyObject, command: &Value, path: &Path) {
    if !crate::shot::background() { return; }
    let before = frontmost();
    let clipboard_before = clipboard_count();
    let mut hit_description = String::new();
    unsafe {
        let window: Retained<AnyObject> = msg_send![web, window];
        match command["action"].as_str().unwrap_or("inspect") {
            "frame-start" => {
                let started = std::time::Instant::now();
                let previous = std::cell::Cell::new(started);
                let intervals = RefCell::new(Vec::<f64>::new());
                let output = format!("{}.frame-times.json", path.display());
                let block = block2::RcBlock::new(move |timer: *mut AnyObject| {
                    let now = std::time::Instant::now();
                    intervals.borrow_mut().push(now.duration_since(previous.replace(now)).as_secs_f64() * 1000.0);
                    if started.elapsed().as_secs() >= 5 {
                        let _: () = msg_send![timer, invalidate];
                        let _ = std::fs::write(&output, serde_json::to_vec(&*intervals.borrow()).unwrap());
                    }
                });
                let _: Retained<AnyObject> = msg_send![class!(NSTimer), scheduledTimerWithTimeInterval: (1.0f64 / 120.0), repeats: Bool::YES, block: &*block];
            }
            "record-start" => {
                let number: isize = msg_send![&*window, windowNumber];
                let directory = std::path::PathBuf::from(format!("{}.recording", path.display()));
                let _ = std::fs::create_dir_all(&directory);
                let counter = std::cell::Cell::new(0u32);
                let started = std::time::Instant::now();
                let recorded_web = Retained::retain(web as *const AnyObject as *mut AnyObject).unwrap();
                let block = block2::RcBlock::new(move |timer: *mut AnyObject| {
                    if started.elapsed().as_secs() >= 60 { let _: () = msg_send![timer, invalidate]; return; }
                    let index = counter.get();
                    capture_window(number as u32, &directory.join(format!("{index:06}.png")));
                    capture_web(&recorded_web, directory.join(format!("{index:06}-web.png")));
                    let _ = std::fs::write(directory.join(format!("{index:06}.time")), started.elapsed().as_secs_f64().to_string());
                    counter.set(index + 1);
                });
                RECORDING.with(|recording| {
                    if let Some(timer) = recording.borrow_mut().take() { let _: () = msg_send![&*timer, invalidate]; }
                    let timer: Retained<AnyObject> = msg_send![class!(NSTimer), scheduledTimerWithTimeInterval: (1.0f64 / 15.0), repeats: Bool::YES, block: &*block];
                    recording.replace(Some(timer));
                });
            }
            "record-stop" => RECORDING.with(|recording| {
                if let Some(timer) = recording.borrow_mut().take() { let _: () = msg_send![&*timer, invalidate]; }
            }),
            "endpoint" => {
                let address = command["url"].as_str().unwrap_or("");
                if address.starts_with("http://127.0.0.1:") {
                    let address = NSString::from_str(address);
                    let url: Retained<AnyObject> = msg_send![class!(NSURL), URLWithString: &*address];
                    let request: Retained<AnyObject> = msg_send![class!(NSURLRequest), requestWithURL: &*url];
                    let _: *mut AnyObject = msg_send![web, loadRequest: &*request];
                }
            }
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
                if command["force_focus"].as_bool() == Some(true) {
                    let _: Bool = msg_send![&*window, makeFirstResponder: &*target];
                }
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
            "quality" => {
                let quality = command["quality"].as_u64().unwrap_or(2).min(9);
                let script = NSString::from_str(&format!("window.fennecComputerQuality?.({quality})"));
                let _: () = msg_send![web, evaluateJavaScript: &*script, completionHandler: std::ptr::null::<AnyObject>()];
            }
            "latency-arm" => {
                let script = NSString::from_str(include_str!("computer_latency.js"));
                let _: () = msg_send![web, evaluateJavaScript: &*script, completionHandler: std::ptr::null::<AnyObject>()];
            }
            "move" => {
                let x = command["x"].as_f64().unwrap_or(100.0);
                let y = command["y"].as_f64().unwrap_or(100.0);
                let script = NSString::from_str(&format!("(()=>{{const canvas=document.querySelector('#screen canvas');document.documentElement.dispatchEvent(new MouseEvent('mouseenter'));canvas.dispatchEvent(new MouseEvent('mousemove',{{clientX:{x},clientY:{y},bubbles:true}}));}})()"));
                let _: () = msg_send![web, evaluateJavaScript: &*script, completionHandler: std::ptr::null::<AnyObject>()];
            }
            "tab" => key(&window, "\t", 48, 0),
            "enter" => key(&window, "\r", 36, 0),
            "backspace" => key(&window, "\u{7f}", 51, 0),
            "escape" => key(&window, "\u{1b}", 53, 0),
            "scroll" => {
                let delta = command["delta"].as_i64().unwrap_or(400);
                let script = NSString::from_str(&format!("(()=>{{const canvas=document.querySelector('canvas');const rect=canvas.getBoundingClientRect();canvas.dispatchEvent(new WheelEvent('wheel',{{deltaY:{delta},clientX:rect.x+rect.width/2,clientY:rect.y+rect.height/2,bubbles:true,cancelable:true}}));}})()"));
                let _: () = msg_send![web, evaluateJavaScript: &*script, completionHandler: std::ptr::null::<AnyObject>()];
            }
            "mouseleave" => {
                let script = NSString::from_str("document.documentElement.dispatchEvent(new MouseEvent('mouseleave'))");
                let _: () = msg_send![web, evaluateJavaScript: &*script, completionHandler: std::ptr::null::<AnyObject>()];
            }
            "paste" => {
                private_clipboard(command["text"].as_str().unwrap_or(""));
                key(&window, "v", 9, 1usize << 20);
            }
            _ => {}
        }
        let visible: Bool = msg_send![&*window, isVisible];
        let number: isize = msg_send![&*window, windowNumber];
        let hidden: Bool = msg_send![container, isHidden];
        let layer: Retained<AnyObject> = msg_send![container, layer];
        let layer_z: f64 = msg_send![&*layer, zPosition];
        let mask: Option<Retained<AnyObject>> = msg_send![&*layer, mask];
        capture_window(number as u32, Path::new(&format!("{}.native-window.png", path.display())));
        let bounds: Rect = msg_send![web, bounds];
        let clip: Rect = msg_send![container, frame];
        let native_frame: Rect = msg_send![web, frame];
        let responder: Retained<AnyObject> = msg_send![&*window, firstResponder];
        let description: Retained<NSString> = msg_send![&*responder, description];
        let parent: Retained<AnyObject> = msg_send![web, superview];
        let result = json!({"surface":true,"action":command["action"],"hit":hit_description,"frontmost_before":before,"frontmost_after":frontmost(),"clipboard_before":clipboard_before,"clipboard_after":clipboard_count(),"bounds":frame(bounds),"container":frame(clip),"container_hidden":hidden.as_bool(),"layer_z":layer_z,"mask_active":mask.is_some(),"web_frame":frame(native_frame),"web_parent":format!("{:p}", &*parent),"window_visible":visible.as_bool(),"window_number":number,"responder":description.to_string()});
        let _ = std::fs::write(format!("{}.computer-result.json", path.display()), result.to_string());
        let output = format!("{}.web-state.json", path.display());
        let completion = block2::RcBlock::new(move |value: *mut AnyObject, error: *mut AnyObject| {
            if !error.is_null() || value.is_null() { return; }
            let text: Retained<NSString> = msg_send![value, description];
            let _ = std::fs::write(&output, text.to_string());
        });
        let script = NSString::from_str("JSON.stringify({host:location.host,session:location.pathname.split('/').pop(),input:window.fennecComputerState?.(),latency:window.fennecLatency,connected:document.getElementById('status').hidden,background:getComputedStyle(document.body).backgroundColor,close:document.getElementById('fennec-computer-close')?.title,canvas:(()=>{const canvas=document.querySelector('canvas');if(!canvas)return null;const rect=canvas.getBoundingClientRect();return {x:rect.x,y:rect.y,width:rect.width,height:rect.height}})()})");
        let _: () = msg_send![web, evaluateJavaScript: &*script, completionHandler: &*completion];
    }
}
