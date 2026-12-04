//! IMM32 兼容入口。沿用小狼毫 0.17.4 的 ImeProcessKey → 服务 →
//! COMPOSITIONSTRING / ImmGenerateMessage 流程，复用 FreeType 的引擎与候选窗。
//! Windows ABI 由 windows crate 提供；未复制小狼毫的 GPL 实现。

use crate::{client::Client, keys, ui, DllRef};
use freetype_protocol::{modifier, Command, Frame, Key, Mode, Request};
use std::cell::{Cell, RefCell};
use std::collections::HashMap;
use std::ffi::c_void;
use std::rc::Rc;
use std::sync::atomic::{AtomicBool, Ordering};
use windows::core::{w, Result, BOOL};
use windows::Win32::Foundation::{E_FAIL, HWND, LPARAM, LRESULT, POINT, RECT, WPARAM};
use windows::Win32::Graphics::Gdi::ClientToScreen;
use windows::Win32::UI::Input::Ime::*;
use windows::Win32::UI::Input::KeyboardAndMouse::{ToUnicode, HKL};
use windows::Win32::UI::WindowsAndMessaging::*;

mod buffer;
#[cfg(test)]
mod tests;

const CLASS: windows::core::PCWSTR = w!("FreeTypeImmUI");
static WINLOGON: AtomicBool = AtomicBool::new(false);
thread_local! {
    // HIMC belongs to its input thread; never share UI/COM objects across threads.
    static SESSIONS: RefCell<HashMap<usize, Rc<Session>>> = RefCell::new(HashMap::new());
}

struct Session {
    imc: HIMC,
    client: RefCell<Client>,
    window: RefCell<Option<ui::CandidateWindow>>,
    shift: RefCell<keys::ShiftTap>,
    composing: Cell<bool>,
    active: Cell<bool>,
    generation: Cell<u64>,
    frame: RefCell<Frame>,
    _dll: DllRef,
}

fn session(imc: HIMC) -> Option<Rc<Session>> {
    SESSIONS.with(|sessions| sessions.borrow().get(&(imc.0 as usize)).cloned())
}

fn report(result: Result<()>) -> BOOL {
    match result {
        Ok(()) => true.into(),
        Err(error) => {
            crate::log::write("旧式输入接入失败", &error.to_string());
            false.into()
        }
    }
}

impl Session {
    /// Window placement can synchronously reenter the host. Use the same take /
    /// restore pattern as the TSF adapter, with no borrow across Win32 calls.
    fn with_window<T>(&self, action: impl FnOnce(&mut ui::CandidateWindow) -> T) -> Option<T> {
        let mut window = self.window.borrow_mut().take()?;
        let result = action(&mut window);
        if !self.active.get() {
            window.hide();
        }
        *self.window.borrow_mut() = Some(window);
        Some(result)
    }

    fn request(&self, request: Request) -> Result<bool> {
        let response = self.client.borrow_mut().call(&request);
        let Some(response) = response.filter(|r| r.ok) else {
            // A disconnected service must not leave a stale composition or a
            // visible page which will consume the next application's keys.
            let mode = self.frame.borrow().mode;
            self.apply(Frame {
                mode,
                ..Default::default()
            })?;
            return Err(E_FAIL.into());
        };
        let Some(frame) = response.frame else {
            return if matches!(
                request,
                Request::Command {
                    command: Command::OpenSettings
                }
            ) {
                Ok(true)
            } else {
                Err(E_FAIL.into())
            };
        };
        if matches!(request, Request::RefreshEnhancement { revision } if !frame.handled && frame.page_revision == revision)
        {
            self.with_window(|window| window.poll_enhancement(frame.enhancement_pending));
            return Ok(false);
        }
        let handled = frame.handled;
        self.apply(frame)?;
        Ok(handled)
    }

    fn apply(&self, frame: Frame) -> Result<()> {
        // Release all Rust/IMM locks before notifying the app: its window proc
        // can synchronously ask the IME to cancel, deselect or change focus.
        let generation = self.generation.get().wrapping_add(1);
        self.generation.set(generation);
        let editing = self.composing.get() || frame.commit.is_some() || !frame.preedit.is_empty();
        let previous_candidates = !self.frame.borrow().candidates.is_empty();
        if frame.commit.is_some() || !frame.preedit.is_empty() {
            if !self.composing.replace(true) {
                buffer::send(self.imc, WM_IME_STARTCOMPOSITION, 0, 0)?;
                if self.generation.get() != generation {
                    return Ok(());
                }
            }
        }
        let flags = buffer::composition(self.imc, &frame)?;
        if editing {
            buffer::send(self.imc, WM_IME_COMPOSITION, 0, flags as isize)?;
            if self.generation.get() != generation {
                return Ok(());
            }
        }
        if frame.preedit.is_empty() && self.composing.replace(false) {
            buffer::send(self.imc, WM_IME_ENDCOMPOSITION, 0, 0)?;
            if self.generation.get() != generation {
                return Ok(());
            }
        }
        buffer::candidates(self.imc, &frame)?;
        if !frame.candidates.is_empty() || previous_candidates {
            let notification = if frame.candidates.is_empty() {
                IMN_CLOSECANDIDATE
            } else if previous_candidates {
                IMN_CHANGECANDIDATE
            } else {
                IMN_OPENCANDIDATE
            };
            buffer::send(self.imc, WM_IME_NOTIFY, notification as usize, 1)?;
            if self.generation.get() != generation {
                return Ok(());
            }
        }
        let context = buffer::context(self.imc)?;
        unsafe {
            let locked = buffer::Context::lock(self.imc)?;
            (*locked.0).fdwConversion = (context.fdwConversion & !IME_CMODE_NATIVE.0)
                | if frame.mode == Mode::Chinese {
                    IME_CMODE_NATIVE.0
                } else {
                    0
                };
        }
        *self.frame.borrow_mut() = frame.clone();
        if self.active.get() {
            if let Some(result) = self.with_window(|window| -> Result<()> {
                window.set_owner(context.hWnd)?;
                window.update(&frame, caret(&context));
                Ok(())
            }) {
                result?;
            }
        } else {
            self.with_window(|window| window.hide());
        }
        Ok(())
    }

    fn focus(self: &Rc<Self>, active: bool) -> Result<()> {
        let previous = self.active.replace(active);
        self.shift.borrow_mut().cancel();
        if active {
            let others = SESSIONS.with(|sessions| {
                sessions
                    .borrow()
                    .values()
                    .filter(|session| session.imc != self.imc && session.active.get())
                    .cloned()
                    .collect::<Vec<_>>()
            });
            for old in others {
                let _ = report(old.focus(false));
            }
            if self.window.borrow().is_none() {
                *self.window.borrow_mut() = Some(
                    ui::CandidateWindow::new(crate::exports::instance())
                        .ok_or_else(|| windows::core::Error::from_hresult(E_FAIL))?,
                );
            }
            let weak = Rc::downgrade(self);
            ui::set_click_handler(Some(Box::new(move |click| {
                let Some(session) = weak.upgrade().filter(|s| s.active.get()) else {
                    return;
                };
                let request = match click {
                    ui::Click::Candidate { action, revision } => {
                        Request::CandidateAction { action, revision }
                    }
                    ui::Click::RefreshEnhancement(revision) => {
                        Request::RefreshEnhancement { revision }
                    }
                    ui::Click::Settings => Request::Command {
                        command: Command::OpenSettings,
                    },
                    ui::Click::Dismiss => Request::Reset { commit: false },
                    ui::Click::HintTimeout => {
                        session.with_window(|window| window.hide());
                        return;
                    }
                    _ => return,
                };
                if let Err(error) = session.request(request) {
                    crate::log::write("旧式候选操作失败", &error.to_string());
                }
            })));
            if !previous {
                self.request(Request::Focus {
                    active: true,
                    before: None,
                })?;
            }
        } else {
            let result = if previous {
                let reset = self.request(Request::Reset { commit: false });
                let focus = self.request(Request::Focus {
                    active: false,
                    before: None,
                });
                reset.and(focus).map(|_| ())
            } else {
                Ok(())
            };
            // Candidate menus are thread-local. Only the active input context
            // owns a popup, so switching between two HIMCs cannot replace or
            // destroy another context's menu.
            let window = self.window.borrow_mut().take();
            drop(window);
            result?;
        }
        Ok(())
    }
}

fn caret(context: &INPUTCONTEXT) -> Option<RECT> {
    if context.hWnd.is_invalid() {
        return None;
    }
    let candidate = context.cfCandForm[0];
    let mut point = if candidate.dwStyle & (CFS_CANDIDATEPOS | CFS_EXCLUDE) != 0 {
        candidate.ptCurrentPos
    } else if context.cfCompForm.dwStyle & (CFS_POINT | CFS_FORCE_POSITION | CFS_RECT) != 0 {
        context.cfCompForm.ptCurrentPos
    } else {
        let mut point = POINT::default();
        // Legacy games often draw their own caret and never call CreateCaret.
        // Follow the existing TSF fallback: keep candidates inside their input
        // window instead of leaving a valid page invisible.
        if unsafe { GetCaretPos(&mut point) }.is_err() {
            let mut client = RECT::default();
            unsafe {
                GetClientRect(context.hWnd, &mut client).ok()?;
            }
            point = POINT {
                x: client.left + 8,
                y: (client.bottom - 24).max(client.top),
            };
        }
        point
    };
    unsafe {
        ClientToScreen(context.hWnd, &mut point).ok().ok()?;
    }
    let height = unsafe { context.lfFont.W.lfHeight }.unsigned_abs().max(16) as i32;
    Some(RECT {
        left: point.x,
        top: point.y,
        right: point.x + 1,
        bottom: point.y + height,
    })
}

unsafe extern "system" fn ui_proc(hwnd: HWND, message: u32, wp: WPARAM, lp: LPARAM) -> LRESULT {
    let imc = HIMC(unsafe { GetWindowLongPtrW(hwnd, WINDOW_LONG_PTR_INDEX(0)) } as *mut c_void);
    if let Some(session) = session(imc) {
        if message == WM_IME_SETCONTEXT {
            let _ = report(session.focus(wp.0 != 0));
        } else if message == WM_IME_NOTIFY {
            if wp.0 == IMN_SETOPENSTATUS as usize && !unsafe { ImmGetOpenStatus(imc) }.as_bool() {
                let _ = report(
                    session
                        .request(Request::Reset { commit: false })
                        .map(|_| ()),
                );
            } else if matches!(
                wp.0 as u32,
                IMN_SETCANDIDATEPOS | IMN_SETCOMPOSITIONWINDOW | IMN_SETCOMPOSITIONFONT
            ) {
                if let Some(rect) = buffer::context(imc).ok().and_then(|c| caret(&c)) {
                    session.with_window(|window| window.reposition(rect));
                }
            }
        }
    }
    // IME windows consume the standard IME messages; DefWindowProc would send
    // them back to the default IME window and recurse.
    if matches!(
        message,
        WM_IME_STARTCOMPOSITION
            | WM_IME_ENDCOMPOSITION
            | WM_IME_COMPOSITION
            | WM_IME_NOTIFY
            | WM_IME_SETCONTEXT
            | WM_IME_CONTROL
            | WM_IME_COMPOSITIONFULL
            | WM_IME_SELECT
            | WM_IME_CHAR
    ) {
        LRESULT(0)
    } else {
        unsafe { DefWindowProcW(hwnd, message, wp, lp) }
    }
}

#[no_mangle]
unsafe extern "system" fn ImeInquire(info: *mut IMEINFO, class: *mut u16, flags: u32) -> BOOL {
    if info.is_null() || class.is_null() {
        return false.into();
    }
    WINLOGON.store(flags & IME_SYSINFO_WINLOGON != 0, Ordering::Relaxed);
    unsafe {
        let wnd = WNDCLASSW {
            style: CS_IME,
            lpfnWndProc: Some(ui_proc),
            cbWndExtra: (2 * std::mem::size_of::<isize>()) as i32,
            hInstance: crate::exports::instance(),
            lpszClassName: CLASS,
            ..Default::default()
        };
        if RegisterClassW(&wnd) == 0
            && windows::Win32::Foundation::GetLastError()
                != windows::Win32::Foundation::ERROR_CLASS_ALREADY_EXISTS
        {
            return false.into();
        }
        let name: Vec<u16> = "FreeTypeImmUI\0".encode_utf16().collect();
        std::ptr::copy_nonoverlapping(name.as_ptr(), class, name.len());
        *info = IMEINFO {
            fdwProperty: IME_PROP_UNICODE | IME_PROP_SPECIAL_UI,
            fdwConversionCaps: IME_CMODE_NATIVE.0,
            fdwUICaps: UI_CAP_2700,
            fdwSelectCaps: SELECT_CAP_CONVERSION,
            ..Default::default()
        };
    }
    true.into()
}

#[no_mangle]
unsafe extern "system" fn ImeSelect(imc: HIMC, selected: BOOL) -> BOOL {
    if WINLOGON.load(Ordering::Relaxed) || imc.is_invalid() {
        return false.into();
    }
    if !selected.as_bool() {
        if let Some(old) = session(imc) {
            let _ = report(old.focus(false));
        }
        SESSIONS.with(|sessions| sessions.borrow_mut().remove(&(imc.0 as usize)));
        return true.into();
    }
    if session(imc).is_some() {
        return true.into();
    }
    let state = Rc::new(Session {
        imc,
        client: RefCell::new(Client::for_legacy_input()),
        window: RefCell::new(None),
        shift: RefCell::new(keys::ShiftTap::default()),
        composing: Cell::new(false),
        active: Cell::new(false),
        generation: Cell::new(0),
        frame: RefCell::new(Frame::default()),
        _dll: DllRef::new(),
    });
    if !report(buffer::composition(imc, &Frame::default()).map(|_| ())).as_bool() {
        return false.into();
    }
    SESSIONS.with(|sessions| sessions.borrow_mut().insert(imc.0 as usize, state));
    unsafe { ImmSetOpenStatus(imc, true) }
}

#[no_mangle]
unsafe extern "system" fn ImeSetActiveContext(imc: HIMC, active: BOOL) -> BOOL {
    // A null context is a valid IMM notification (also accepted by Weasel).
    // On deactivation clear this thread's old page instead of rejecting it.
    if imc.is_invalid() {
        if !active.as_bool() {
            let active = SESSIONS.with(|sessions| {
                sessions
                    .borrow()
                    .values()
                    .filter(|session| session.active.get())
                    .cloned()
                    .collect::<Vec<_>>()
            });
            for session in active {
                let _ = report(session.focus(false));
            }
        }
        return true.into();
    }
    session(imc).map_or(false.into(), |session| {
        report(session.focus(active.as_bool()))
    })
}

#[no_mangle]
unsafe extern "system" fn ImeProcessKey(
    imc: HIMC,
    vk: u32,
    data: LPARAM,
    keyboard: *const u8,
) -> BOOL {
    if keyboard.is_null()
        || WINLOGON.load(Ordering::Relaxed)
        || !unsafe { ImmGetOpenStatus(imc) }.as_bool()
    {
        return false.into();
    }
    let Some(session) = session(imc) else {
        return false.into();
    };
    if !session.active.get() {
        return false.into();
    }
    let keyboard: &[u8; 256] = unsafe { &*keyboard.cast() };
    let modifiers = keys::modifiers(|key| {
        ((keyboard[key as usize] as i16 & 0x80) << 8) | (keyboard[key as usize] as i16 & 1)
    });
    let moment = keys::Moment {
        other_modifiers: modifiers & (modifier::CTRL | modifier::ALT | modifier::SUPER) != 0,
    };
    let scan = ((data.0 >> 16) & 0xff) as u32;
    if (data.0 as u32) & 0x8000_0000 != 0 {
        if session.shift.borrow_mut().key_up(vk as u16, moment) {
            let _ = report(
                session
                    .request(Request::ToggleMode {
                        shift: Some(keys::shift_side(vk as u16, scan).name().into()),
                    })
                    .map(|_| ()),
            );
        }
        return false.into();
    }
    session
        .shift
        .borrow_mut()
        .key_down(vk as u16, moment, data.0 & (1 << 30) != 0);
    if vk == keys::VK_CAPITAL as u32 {
        let _ = report(
            session
                .request(Request::CapsLock {
                    on: keyboard[0x14] & 1 != 0,
                })
                .map(|_| ()),
        );
    }
    if keys::is_modifier(vk as u16) {
        return false.into();
    }
    let keysym = keys::named_keysym(vk as u16).or_else(|| {
        if modifiers & (modifier::CTRL | modifier::ALT) != 0 {
            return keys::shortcut_keysym(vk as u16);
        }
        let mut text = [0u16; 8];
        (unsafe { ToUnicode(vk, scan, Some(keyboard), &mut text, 4) } == 1)
            .then(|| char::from_u32(text[0] as u32).and_then(keys::char_keysym))
            .flatten()
    });
    let Some(keysym) = keysym else {
        return session.composing.get().into();
    };
    let revision = session
        .with_window(|window| window.painted_revision())
        .unwrap_or(0);
    match session.request(Request::PhysicalKey {
        key: Key {
            keysym,
            modifiers: modifiers
                | if data.0 & (1 << 30) != 0 {
                    modifier::REPEAT
                } else {
                    0
                },
            test: false,
        },
        before: None,
        scan: scan as u16,
        shown_revision: Some(revision),
    }) {
        Ok(handled) => handled.into(),
        Err(error) => {
            crate::log::write("旧式按键处理失败", &error.to_string());
            false.into()
        }
    }
}

#[no_mangle]
unsafe extern "system" fn NotifyIME(imc: HIMC, action: u32, index: u32, _value: u32) -> BOOL {
    if action == NI_CONTEXTUPDATED {
        let Some(session) = session(imc) else {
            return false.into();
        };
        return report((|| {
            let context = buffer::context(imc)?;
            if index == IMC_SETOPENSTATUS && !context.fOpen.as_bool() {
                session.request(Request::Reset { commit: false })?;
            } else if index == IMC_SETCONVERSIONMODE {
                let chinese = context.fdwConversion & IME_CMODE_NATIVE.0 != 0;
                if (session.frame.borrow().mode == Mode::Chinese) != chinese {
                    session.request(Request::ToggleMode { shift: None })?;
                }
            } else if matches!(
                index,
                IMC_SETCANDIDATEPOS | IMC_SETCOMPOSITIONWINDOW | IMC_SETCOMPOSITIONFONT
            ) {
                if let Some(rect) = caret(&context) {
                    session.with_window(|window| window.reposition(rect));
                }
            }
            Ok(())
        })());
    }
    if action != NI_COMPOSITIONSTR.0 || !matches!(index, 1 | 4) {
        return false.into();
    }
    session(imc).map_or(false.into(), |session| {
        report(
            session
                .request(Request::Reset {
                    commit: index == CPS_COMPLETE.0,
                })
                .map(|_| ()),
        )
    })
}

// Like Weasel, all output is generated in ImeProcessKey. Returning messages here
// as well would commit twice when the app calls ImmTranslateMessage.
#[no_mangle]
unsafe extern "system" fn ImeToAsciiEx(
    _: u32,
    _: u32,
    _: *const u8,
    _: *mut TRANSMSGLIST,
    _: u32,
    _: HIMC,
) -> u32 {
    0
}
#[no_mangle]
unsafe extern "system" fn ImeDestroy(_: u32) -> BOOL {
    let sessions = SESSIONS.with(|s| std::mem::take(&mut *s.borrow_mut()));
    for session in sessions.values() {
        let _ = report(session.focus(false));
    }
    true.into()
}
#[no_mangle]
unsafe extern "system" fn ImeConfigure(_: HKL, _: HWND, _: u32, _: *mut c_void) -> BOOL {
    false.into()
}
#[no_mangle]
unsafe extern "system" fn ImeEscape(_: HIMC, _: u32, _: *mut c_void) -> LRESULT {
    LRESULT(0)
}
#[no_mangle]
unsafe extern "system" fn ImeConversionList(
    _: HIMC,
    _: *const u16,
    _: *mut CANDIDATELIST,
    _: u32,
    _: u32,
) -> u32 {
    0
}
#[no_mangle]
unsafe extern "system" fn ImeRegisterWord(_: *const u16, _: u32, _: *const u16) -> BOOL {
    false.into()
}
#[no_mangle]
unsafe extern "system" fn ImeUnregisterWord(_: *const u16, _: u32, _: *const u16) -> BOOL {
    false.into()
}
#[no_mangle]
unsafe extern "system" fn ImeGetRegisterWordStyle(_: u32, _: *mut STYLEBUFW) -> u32 {
    0
}
#[no_mangle]
unsafe extern "system" fn ImeEnumRegisterWord(
    _: *const c_void,
    _: *const u16,
    _: u32,
    _: *const u16,
    _: *mut c_void,
) -> u32 {
    0
}
#[no_mangle]
unsafe extern "system" fn ImeSetCompositionString(
    _: HIMC,
    _: u32,
    _: *const c_void,
    _: u32,
    _: *const c_void,
    _: u32,
) -> BOOL {
    false.into()
}
