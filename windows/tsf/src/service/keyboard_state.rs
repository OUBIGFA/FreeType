//! 键盘开关状态：敏感输入框、Ctrl+空格与系统中英文开关。
use super::*;

/// Publish the engine's actual mode through the standard TSF/IMM32 conversion
/// compartment, as Weasel does. OPENCLOSE remains open in both language modes.
pub(super) fn publish_input_mode(state: &Rc<RefCell<State>>) {
    use windows::Win32::UI::TextServices::{
        GUID_COMPARTMENT_KEYBOARD_INPUTMODE_CONVERSION, TF_CONVERSIONMODE_NATIVE,
    };
    let (manager, client, mode) = {
        let s = state.borrow();
        (s.thread_mgr.clone(), s.client_id, s.mode)
    };
    let Some(manager) = manager.and_then(|manager| manager.cast::<ITfCompartmentMgr>().ok()) else {
        return;
    };
    let previous = compartment_value(&manager, &GUID_COMPARTMENT_KEYBOARD_INPUTMODE_CONVERSION);
    let flags = (previous.unwrap_or(0) as u32 & !TF_CONVERSIONMODE_NATIVE)
        | if mode == Mode::Chinese {
            TF_CONVERSIONMODE_NATIVE
        } else {
            0
        };
    if previous == Some(flags as i32) {
        return;
    }
    // SetValue notifies the host synchronously. No RefCell borrow crosses it.
    let result = unsafe {
        manager
            .GetCompartment(&GUID_COMPARTMENT_KEYBOARD_INPUTMODE_CONVERSION)
            .and_then(|compartment| compartment.SetValue(client, &VARIANT::from(flags as i32)))
    };
    if let Err(error) = result {
        crate::log::write("更新系统输入模式失败", &error.to_string());
    }
}

pub(super) fn set_private(state: &Rc<RefCell<State>>, active: bool) {
    if std::mem::replace(&mut state.borrow_mut().private_scope, active) == active {
        return;
    }
    if let Some(frame) = call(state, &Request::PrivateFocus { active }) {
        note_frame(state, &frame);
    }
}

pub(super) fn set_sensitive(state: &Rc<RefCell<State>>, active: bool) {
    if active && state.borrow().caret_move.is_some() {
        pair::finish(state, false);
    }
    if active {
        finish_prediction_space(state, true, false);
        state.borrow_mut().private_scope = false;
    }
    if std::mem::replace(&mut state.borrow_mut().sensitive, active) == active {
        return;
    }
    if let Some(frame) = call(state, &Request::SensitiveFocus { active }) {
        note_frame(state, &frame);
    }
    if active {
        {
            let mut state = state.borrow_mut();
            state.key_preview = None;
            state.undo = None;
            state.space = None;
            state.prediction_escape = PredictionEscape::Free;
            state.pairs.clear();
        }
        candidate_ui::end(state);
        with_window(state, |window| window.hide());
    }
}

pub(super) fn check_sensitive(state: &Rc<RefCell<State>>, context: Option<&ITfContext>) -> bool {
    if disabled(context) {
        set_sensitive(state, true);
        return true;
    }
    if let Some(context) = context {
        let client_id = state.borrow().client_id;
        let (flag, input) = (Rc::new(std::cell::Cell::new(None)), context.clone());
        let out = flag.clone();
        edit_with(context, client_id, TF_ES_SYNC | TF_ES_READ, move |ec| {
            out.set(Some(input_scope_kind(&input, ec)));
            Ok(())
        });
        if let Some(kind) = flag.get() {
            let mut s = state.borrow_mut();
            s.sensitive_context = (kind == ScopeKind::Sensitive).then(|| context.clone());
            s.private_context = (kind == ScopeKind::Private).then(|| context.clone());
        }
    }
    // Like SampleIME/Weasel/msime, disabled compartments describe this key's
    // current context. Failure to obtain an optional read lock must not keep
    // an earlier non-editing surface disabled forever (RichEdit/CUAS).
    // A known password/PIN remains protected if its own read lock is unavailable.
    let (active, private) = {
        let s = state.borrow();
        let active = s
            .sensitive_context
            .as_ref()
            .is_some_and(|owner| context.is_some_and(|context| same_object(owner, context)));
        let private = !active
            && s.private_context
                .as_ref()
                .is_some_and(|owner| context.is_some_and(|context| same_object(owner, context)));
        (active, private)
    };
    set_sensitive(state, active);
    if !active {
        set_private(state, private);
    }
    active
}

/// 把系统的「键盘打开」设成打开（中英文由 FreeType 自己管）。
pub(super) fn set_keyboard_open(thread_mgr: &ITfThreadMgr, client_id: u32) {
    let Ok(mgr) = thread_mgr.cast::<ITfCompartmentMgr>() else {
        return;
    };
    if compartment_value(&mgr, &GUID_COMPARTMENT_KEYBOARD_OPENCLOSE) == Some(1) {
        return;
    }
    unsafe {
        let Ok(compartment) = mgr.GetCompartment(&GUID_COMPARTMENT_KEYBOARD_OPENCLOSE) else {
            return;
        };
        let mut value = VARIANT::default();
        (*value.Anonymous.Anonymous).vt = VT_I4;
        (*value.Anonymous.Anonymous).Anonymous.lVal = 1;
        if let Err(error) = compartment.SetValue(client_id, &value) {
            crate::log::write("恢复键盘打开状态失败", &error.to_string());
        }
    }
}

/// 系统把「键盘打开 / 关闭」改成关闭时正按着的组合键（带 Ctrl 或 Alt 的一个普通键）。
/// 这是 Windows「输入法/非输入法切换」热键吃掉了按键：默认是 Ctrl+空格，用户可在系统
/// 「输入语言热键」里改成别的组合（例如 Ctrl+Shift+空格），按下根本到不了文本服务。
pub(super) fn held_system_chord() -> Option<Key> {
    system_chord(|vk| unsafe { GetAsyncKeyState(i32::from(vk)) } < 0)
}

/// `down` 报告虚拟键是否按着。系统的输入法开关热键总带 Ctrl 或 Alt；只按 Shift 的
/// 组合（如 Shift+字母）不算：应用在打大写字母时改动开关状态，不能把这个字母再打一遍。
pub(super) fn system_chord(down: impl Fn(u16) -> bool) -> Option<Key> {
    if down(0x5b) || down(0x5c) {
        return None;
    }
    let mut modifiers = 0;
    for (vk, bit) in [
        (0x11, modifier::CTRL),
        (0x10, modifier::SHIFT),
        (0x12, modifier::ALT),
    ] {
        if down(vk) {
            modifiers |= bit;
        }
    }
    if modifiers & (modifier::CTRL | modifier::ALT) == 0 {
        return None;
    }
    // Only runs on a system state change, never per key; 0x08–0xFE covers every key.
    let keysym = (0x08u16..0xff)
        .filter(|&vk| !keys::is_modifier(vk) && down(vk))
        .find_map(|vk| keys::named_keysym(vk).or_else(|| keys::shortcut_keysym(vk)))?;
    Some(Key {
        keysym,
        modifiers,
        test: false,
    })
}

/// 系统热键吃掉了 `chord` 并关闭了键盘：把它当成一次按键发给服务进程，由它按设置决定
/// 切换中英文、开始语音或什么也不做。服务处理了这个键才恢复键盘打开；没处理时保留系统行为。
/// OnChange 中不能 SetValue（TSF 返回 E_UNEXPECTED）；排队到回调结束后再打开，
/// 否则下一次 Ctrl+空格 只会重新打开系统状态，表现为按两次才切换。
pub(super) fn system_toggle_closed(state: &Rc<RefCell<State>>, chord: Key) {
    let ms = unsafe { GetMessageTime() } as u32;
    if !ctrl_space_handled(state, ms, false) {
        // 带上大写锁定的状态：服务进程按每个键里的这一位同步大写锁定
        let caps = keys::modifiers(|vk| unsafe { GetKeyState(i32::from(vk)) }) & modifier::CAPS;
        let key = Key {
            modifiers: chord.modifiers | caps,
            ..chord
        };
        let Some(frame) = call(
            state,
            &Request::PhysicalKey {
                key,
                before: None,
                scan: 0,
                shown_revision: None,
            },
        ) else {
            return;
        };
        if !frame.handled {
            return;
        }
        state.borrow_mut().ctrl_space_toggled = Some(ms);
        let context = state.borrow().context.clone();
        apply(state, context.as_ref(), frame, false);
    }
    if let Some(window) = &state.borrow().window {
        if let Err(error) = unsafe {
            PostMessageW(
                Some(window.hwnd()),
                ui::WM_RESTORE_KEYBOARD_OPEN,
                WPARAM(0),
                LPARAM(0),
            )
        } {
            crate::log::write("安排恢复键盘打开状态失败", &error.to_string());
        }
    }
}

/// 同一条按键消息的预询问、正式处理和系统通知只切换一次；长按重复也不再切换。
pub(super) fn ctrl_space_handled(state: &Rc<RefCell<State>>, ms: u32, repeat: bool) -> bool {
    let mut s = state.borrow_mut();
    if s.ctrl_space_toggled
        .is_some_and(|previous| previous == ms || repeat)
    {
        s.ctrl_space_toggled = Some(ms);
        true
    } else {
        false
    }
}

pub(super) fn open_close_source(thread_mgr: &ITfThreadMgr) -> Option<ITfSource> {
    let mgr = thread_mgr.cast::<ITfCompartmentMgr>().ok()?;
    unsafe {
        mgr.GetCompartment(&GUID_COMPARTMENT_KEYBOARD_OPENCLOSE)
            .ok()?
            .cast()
            .ok()
    }
}
