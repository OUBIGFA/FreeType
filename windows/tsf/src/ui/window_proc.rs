//! 候选窗的窗口过程、外部点击监视、定时器和窗口创建。
use super::*;

/// 联想显示时盯住本线程的鼠标按下，跟联想计时器同开同关。
///
/// 联想没有组字，应用不会因为点击结束它，只能自己看。只装线程钩子：不进别的进程，
/// 也看不到别的程序里的点击；切到别的程序由候选窗收到的 `WM_ACTIVATEAPP` 处理。
pub(super) fn watch_outside_clicks(hwnd: HWND, on: bool) {
    OUTSIDE.with(|cell| match (cell.get(), on) {
        (None, true) => {
            let hook = unsafe {
                SetWindowsHookExW(
                    WH_MOUSE,
                    Some(outside_click_proc),
                    None,
                    GetCurrentThreadId(),
                )
            };
            match hook {
                Ok(hook) => cell.set(Some((hook, hwnd))),
                // 受限的应用（如沙盒进程）可能不许装钩子：联想仍靠计时器收起，日志只记一次
                Err(error) => {
                    static LOGGED: std::sync::Once = std::sync::Once::new();
                    LOGGED.call_once(|| {
                        crate::log::write("联想点击监视安装失败", &error.to_string())
                    });
                }
            }
        }
        (Some((hook, _)), false) => {
            unsafe {
                let _ = UnhookWindowsHookEx(hook);
            }
            cell.set(None);
        }
        _ => {}
    });
}

/// 鼠标长按触发语音：`ms` 非零时装本线程鼠标钩子（换时长只改记录），为零时卸下。
/// 钩子只记按下位置和计时，点击照常交给应用；不吞任何鼠标消息。
pub(super) fn watch_voice_press(hwnd: HWND, ms: u32) {
    VOICE_PRESS.with(|cell| match (cell.get(), ms) {
        (None, 0) => {}
        (None, _) => {
            let hook = unsafe {
                SetWindowsHookExW(WH_MOUSE, Some(voice_press_proc), None, GetCurrentThreadId())
            };
            match hook {
                Ok(hook) => cell.set(Some((hook, hwnd, ms))),
                // Sandboxed hosts may refuse hooks; the keyboard shortcut still works.
                Err(error) => {
                    static LOGGED: std::sync::Once = std::sync::Once::new();
                    LOGGED.call_once(|| {
                        crate::log::write("语音长按监视安装失败", &error.to_string())
                    });
                }
            }
        }
        (Some((hook, owner, _)), 0) => {
            unsafe {
                let _ = UnhookWindowsHookEx(hook);
                let _ = KillTimer(Some(owner), VOICE_PRESS_TIMER);
                let _ = KillTimer(Some(owner), VOICE_PREPARE_TIMER);
            }
            cell.set(None);
            VOICE_PRESS_AT.with(|at| at.set(None));
        }
        (Some((hook, owner, _)), _) => cell.set(Some((hook, owner, ms))),
    });
}

/// 左键在 I 形文本指针下按下时开始计时；移动超过系统拖动阈值（在选字）或松开就作废。
pub(super) unsafe extern "system" fn voice_press_proc(
    code: i32,
    wparam: WPARAM,
    lparam: LPARAM,
) -> LRESULT {
    if code == HC_ACTION as i32 {
        if let Some((_, owner, ms)) = VOICE_PRESS.with(Cell::get) {
            let info = unsafe { &*(lparam.0 as *const MOUSEHOOKSTRUCT) };
            match wparam.0 as u32 {
                WM_LBUTTONDOWN
                    if info.hwnd != owner && MENU.with(|m| *m.borrow()) != Some(info.hwnd) =>
                {
                    let text = unsafe {
                        LoadCursorW(None, IDC_IBEAM).is_ok_and(|beam| GetCursor() == beam)
                    };
                    if text {
                        VOICE_PRESS_AT.with(|at| at.set(Some(info.pt)));
                        unsafe {
                            SetTimer(Some(owner), VOICE_PRESS_TIMER, ms, None);
                            if ms > VOICE_PREPARE_MS {
                                SetTimer(Some(owner), VOICE_PREPARE_TIMER, VOICE_PREPARE_MS, None);
                            }
                        }
                    }
                }
                WM_MOUSEMOVE => {
                    let moved = VOICE_PRESS_AT.with(Cell::get).is_some_and(|start| unsafe {
                        (info.pt.x - start.x).abs() > GetSystemMetrics(SM_CXDRAG)
                            || (info.pt.y - start.y).abs() > GetSystemMetrics(SM_CYDRAG)
                    });
                    if moved {
                        VOICE_PRESS_AT.with(|at| at.set(None));
                        unsafe {
                            let _ = KillTimer(Some(owner), VOICE_PRESS_TIMER);
                            let _ = KillTimer(Some(owner), VOICE_PREPARE_TIMER);
                        }
                    }
                }
                WM_LBUTTONUP | WM_RBUTTONDOWN | WM_MBUTTONDOWN => {
                    VOICE_PRESS_AT.with(|at| at.set(None));
                    unsafe {
                        let _ = KillTimer(Some(owner), VOICE_PRESS_TIMER);
                        let _ = KillTimer(Some(owner), VOICE_PREPARE_TIMER);
                    }
                }
                _ => {}
            }
        }
    }
    unsafe { CallNextHookEx(None, code, wparam, lparam) }
}

/// 单按 Shift 判定期间盯住本线程的鼠标按下和滚轮（Shift+点击选字、Shift+滚轮横向滚动），
/// 跟判定同开同关。只装线程钩子，不吞消息；装不上时仍靠定时查看鼠标键。
pub(super) fn watch_shift_mouse(hwnd: HWND, on: bool) {
    SHIFT_MOUSE.with(|cell| match (cell.get(), on) {
        (None, true) => {
            let hook = unsafe {
                SetWindowsHookExW(WH_MOUSE, Some(shift_mouse_proc), None, GetCurrentThreadId())
            };
            match hook {
                Ok(hook) => cell.set(Some((hook, hwnd))),
                Err(error) => {
                    static LOGGED: std::sync::Once = std::sync::Once::new();
                    LOGGED.call_once(|| {
                        crate::log::write("Shift 鼠标监视安装失败", &error.to_string())
                    });
                }
            }
        }
        (Some((hook, _)), false) => {
            unsafe {
                let _ = UnhookWindowsHookEx(hook);
            }
            cell.set(None);
        }
        _ => {}
    });
}

/// 鼠标按下或滚轮：通知候选窗，回到消息循环再取消单按 Shift。
pub(super) unsafe extern "system" fn shift_mouse_proc(
    code: i32,
    wparam: WPARAM,
    lparam: LPARAM,
) -> LRESULT {
    let pressed = matches!(
        wparam.0 as u32,
        WM_LBUTTONDOWN
            | WM_RBUTTONDOWN
            | WM_MBUTTONDOWN
            | WM_XBUTTONDOWN
            | WM_NCLBUTTONDOWN
            | WM_NCRBUTTONDOWN
            | WM_NCMBUTTONDOWN
            | WM_NCXBUTTONDOWN
            | WM_MOUSEWHEEL
            | WM_MOUSEHWHEEL
    );
    if code == HC_ACTION as i32 && pressed {
        if let Some((_, owner)) = SHIFT_MOUSE.with(Cell::get) {
            unsafe {
                let _ = PostMessageW(Some(owner), WM_SHIFT_MOUSE, WPARAM(0), LPARAM(0));
            }
        }
    }
    unsafe { CallNextHookEx(None, code, wparam, lparam) }
}

/// 按下落在候选窗和它的右键菜单以外就通知候选窗。钩子里不直接收起：
/// 收起要找服务进程，放回消息循环再做，点击照常交给应用（光标照常挪过去）。
pub(super) unsafe extern "system" fn outside_click_proc(
    code: i32,
    wparam: WPARAM,
    lparam: LPARAM,
) -> LRESULT {
    let down = matches!(
        wparam.0 as u32,
        WM_LBUTTONDOWN
            | WM_RBUTTONDOWN
            | WM_MBUTTONDOWN
            | WM_XBUTTONDOWN
            | WM_NCLBUTTONDOWN
            | WM_NCRBUTTONDOWN
            | WM_NCMBUTTONDOWN
            | WM_NCXBUTTONDOWN
    );
    if code == HC_ACTION as i32 && down {
        let target = unsafe { (*(lparam.0 as *const MOUSEHOOKSTRUCT)).hwnd };
        if let Some((_, owner)) = OUTSIDE.with(Cell::get) {
            if target != owner && MENU.with(|m| *m.borrow()) != Some(target) {
                unsafe {
                    let _ = PostMessageW(Some(owner), WM_OUTSIDE_CLICK, WPARAM(0), LPARAM(0));
                }
            }
        }
    }
    unsafe { CallNextHookEx(None, code, wparam, lparam) }
}

/// 点到外面或切到别的程序：联想还显示着就收起（同 [`Click::Dismiss`]）。
pub(super) fn dismiss_on_leave(hwnd: HWND) {
    if OUTSIDE.with(Cell::get).is_none() {
        return;
    }
    watch_outside_clicks(hwnd, false);
    unsafe {
        let _ = KillTimer(Some(hwnd), PREDICT_TIMER);
    }
    dispatch(Click::Dismiss);
}

pub(super) fn caret_tick(hwnd: HWND) {
    let again = CARET_HANDLER.with(|h| h.borrow().as_ref().is_some_and(|handler| handler()));
    unsafe {
        if again {
            SetTimer(Some(hwnd), CARET_TIMER, CARET_RETRY_MS, None);
        } else {
            let _ = KillTimer(Some(hwnd), CARET_TIMER);
        }
    }
}

pub(super) fn dispatch(click: Click) {
    if let Click::PinChoices {
        owner,
        index,
        revision,
    } = click
    {
        open_pin_choices(owner, index, revision);
        return;
    }
    // A native menu pumps messages. TSF can detach the service during a click.
    if let Some(handler) = HANDLER.with(|h| h.borrow().clone()) {
        handler(click);
    }
}

/// 右键、长按弹出的菜单：候选上的「删除记忆」和「打开设置」。
pub(super) fn open_menu(owner: HWND, item: Option<usize>) {
    let Some(data) = data_of(owner) else {
        return;
    };
    let mut entries: Vec<(String, Click)> = Vec::new();
    if let Some(i) = item.filter(|_| data.view.forgettable) {
        if data.view.pin_slots.get(i).is_some_and(Option::is_some) {
            entries.push((
                "置顶".into(),
                data.click(CandidateAction::Pin { index: i, place: 1 }),
            ));
            entries.push((
                "固定排位".into(),
                Click::PinChoices {
                    owner,
                    index: i,
                    revision: data.painted_revision,
                },
            ));
        }
        if let Some(word) = data.view.candidates.get(i) {
            entries.push((
                format!("删除 {word} 的学习记录"),
                data.click(CandidateAction::Forget { index: i }),
            ));
        }
    }
    entries.push(("打开 FreeType 设置".into(), Click::Settings));
    show_candidate_menu(owner, data, entries);
}

pub(super) fn open_pin_choices(owner: HWND, index: usize, revision: u64) {
    let Some(data) =
        data_of(owner).filter(|data| revision != 0 && data.painted_revision == revision)
    else {
        return;
    };
    let Some(Some(current)) = data.view.pin_slots.get(index) else {
        return;
    };
    let mut entries: Vec<_> = (1..=data.view.pin_limit)
        .map(|place| {
            let label = format!(
                "{}固定到第 {place} 位",
                if *current == place { "✓ " } else { "" }
            );
            (label, data.click(CandidateAction::Pin { index, place }))
        })
        .collect();
    if *current != 0 {
        entries.push((
            "取消固定".into(),
            data.click(CandidateAction::Pin { index, place: 0 }),
        ));
    }
    show_candidate_menu(owner, data, entries);
}

pub(super) fn show_candidate_menu(owner: HWND, data: &Data, entries: Vec<(String, Click)>) {
    let mut pt = POINT::default();
    unsafe {
        let _ = GetCursorPos(&mut pt);
    }
    menu::show(
        owner,
        pt,
        entries,
        data.view.font_family.clone(),
        &data.view.font_face,
        data.scale,
        data.view.candidate_style.clone(),
        data.view.candidate_skin.clone(),
        data.view.theme_mode.clone(),
    );
}

/// 将高分辨率滚轮的零碎移动折合成系统的一格（120）。
pub(super) fn wheel_steps(remainder: &mut i32, delta: i32) -> i32 {
    let total = *remainder + delta;
    *remainder = total % 120;
    total / 120
}

#[test]
pub(super) fn wheel_pages_accumulate_and_cancel() {
    let mut rest = 0;
    assert_eq!(wheel_steps(&mut rest, -40), 0);
    assert_eq!(wheel_steps(&mut rest, 30), 0);
    assert_eq!(wheel_steps(&mut rest, -120), -1);
    assert_eq!(rest, -10);
    assert_eq!(wheel_steps(&mut rest, 250), 2);
    assert_eq!(rest, 0);
}

pub(super) unsafe extern "system" fn window_proc(
    hwnd: HWND,
    msg: u32,
    wparam: WPARAM,
    lparam: LPARAM,
) -> LRESULT {
    match msg {
        WM_HOST_CANDIDATE_ACTION => {
            dispatch(Click::HostCandidateAction);
            LRESULT(0)
        }
        WM_RESTORE_KEYBOARD_OPEN => {
            dispatch(Click::RestoreKeyboardOpen);
            return LRESULT(0);
        }
        WM_LANGUAGE_MENU => {
            dispatch(Click::LanguageMenu(wparam.0 as i32, lparam.0 as i32));
            LRESULT(0)
        }
        WM_MOUSEACTIVATE => LRESULT(MA_NOACTIVATE as isize),
        WM_PAINT => {
            if let Some(data) = data_of(hwnd) {
                paint(hwnd, data);
                return LRESULT(0);
            }
            unsafe { DefWindowProcW(hwnd, msg, wparam, lparam) }
        }
        WM_SETCURSOR => {
            let hovering = data_of(hwnd).is_some_and(|d| d.hovered.is_some());
            unsafe {
                if let Ok(cursor) = LoadCursorW(None, if hovering { IDC_HAND } else { IDC_ARROW }) {
                    SetCursor(Some(cursor));
                }
            }
            LRESULT(1)
        }
        WM_MOUSEMOVE => {
            let (x, y) = lparam_point(lparam);
            if let Some(data) = data_of(hwnd) {
                let hovered = hit(data, x, y);
                if hovered != data.hovered {
                    data.hovered = hovered;
                    unsafe {
                        let _ = InvalidateRect(Some(hwnd), None, false);
                        if let Ok(cursor) = LoadCursorW(
                            None,
                            if hovered.is_some() {
                                IDC_HAND
                            } else {
                                IDC_ARROW
                            },
                        ) {
                            SetCursor(Some(cursor));
                        }
                    }
                }
            }
            unsafe {
                let mut track = TRACKMOUSEEVENT {
                    cbSize: std::mem::size_of::<TRACKMOUSEEVENT>() as u32,
                    dwFlags: TME_LEAVE,
                    hwndTrack: hwnd,
                    dwHoverTime: 0,
                };
                let _ = TrackMouseEvent(&mut track);
            }
            LRESULT(0)
        }
        WM_MOUSEWHEEL => {
            let delta = (wparam.0 >> 16) as i16 as i32;
            let steps = {
                let Some(data) = data_of(hwnd) else {
                    return LRESULT(0);
                };
                if !data.view.candidate_wheel
                    || !(data.view.has_prev
                        || data.view.has_next
                        || data.layout.has_prev_overflow
                        || data.layout.has_next_overflow)
                {
                    return unsafe { DefWindowProcW(hwnd, msg, wparam, lparam) };
                }
                wheel_steps(&mut data.wheel_delta, delta)
            };
            // dispatch 会更新窗口数据，不能带着上面的借用调用。
            for _ in 0..steps.unsigned_abs() {
                let next = steps < 0;
                if let Some(data) = data_of(hwnd) {
                    if step_overflow(hwnd, data, next) {
                        continue;
                    }
                }
                if !data_of(hwnd).is_some_and(|data| {
                    if next {
                        data.view.has_next
                    } else {
                        data.view.has_prev
                    }
                }) {
                    break;
                }
                if let Some(data) = data_of(hwnd) {
                    dispatch(
                        data.click(
                            if data
                                .view
                                .sentence
                                .as_ref()
                                .is_some_and(|v| v.cursor.is_some())
                            {
                                CandidateAction::SentencePage { next }
                            } else {
                                CandidateAction::Page { next }
                            },
                        ),
                    );
                }
            }
            LRESULT(0)
        }
        WM_MOUSELEAVE => {
            if let Some(data) = data_of(hwnd) {
                data.wheel_delta = 0;
                if data.hovered.take().is_some() {
                    unsafe {
                        let _ = InvalidateRect(Some(hwnd), None, false);
                    }
                }
            }
            LRESULT(0)
        }
        WM_LBUTTONDOWN => {
            let (x, y) = lparam_point(lparam);
            if let Some(data) = data_of(hwnd) {
                data.long_fired = false;
                data.pressed = hit(data, x, y);
                unsafe {
                    SetCapture(hwnd);
                    if matches!(data.pressed, Some(Hover::Item(_))) && data.view.forgettable {
                        SetTimer(Some(hwnd), LONG_TIMER, LONG_PRESS_MS, None);
                    }
                }
            }
            LRESULT(0)
        }
        WM_LBUTTONUP => {
            let (x, y) = lparam_point(lparam);
            unsafe {
                let _ = KillTimer(Some(hwnd), LONG_TIMER);
                if GetCapture() == hwnd {
                    let _ = ReleaseCapture();
                }
            }
            let click = data_of(hwnd).and_then(|data| {
                let pressed = data.pressed.take();
                if data.long_fired {
                    return None;
                }
                match hit(data, x, y) {
                    Some(Hover::Item(i)) if pressed == Some(Hover::Item(i)) => Some(
                        data.click(
                            if data
                                .view
                                .sentence
                                .as_ref()
                                .is_some_and(|v| v.cursor.is_some())
                            {
                                CandidateAction::SentenceChoose { index: i }
                            } else if wparam.0
                                & windows::Win32::System::SystemServices::MK_SHIFT.0 as usize
                                != 0
                            {
                                CandidateAction::ShiftSelect { index: i }
                            } else {
                                CandidateAction::Select { index: i }
                            },
                        ),
                    ),
                    Some(Hover::Sentence(at)) if pressed == Some(Hover::Sentence(at)) => {
                        Some(data.click(CandidateAction::SentenceFocus { at }))
                    }
                    Some(Hover::Letter(at)) if pressed == Some(Hover::Letter(at)) => {
                        Some(data.click(CandidateAction::SentenceCaret { at }))
                    }
                    Some(Hover::Arrow(next)) => {
                        if step_overflow(hwnd, data, next) {
                            None
                        } else {
                            Some(
                                data.click(
                                    if data
                                        .view
                                        .sentence
                                        .as_ref()
                                        .is_some_and(|v| v.cursor.is_some())
                                    {
                                        CandidateAction::SentencePage { next }
                                    } else {
                                        CandidateAction::Page { next }
                                    },
                                ),
                            )
                        }
                    }
                    _ => None,
                }
            });
            if let Some(click) = click {
                dispatch(click);
            }
            LRESULT(0)
        }
        WM_RBUTTONUP => {
            let (x, y) = lparam_point(lparam);
            let item = data_of(hwnd).and_then(|data| match hit(data, x, y) {
                Some(Hover::Item(i)) => Some(i),
                _ => None,
            });
            open_menu(hwnd, item);
            LRESULT(0)
        }
        WM_TIMER if wparam.0 == LONG_TIMER => {
            unsafe {
                let _ = KillTimer(Some(hwnd), LONG_TIMER);
                if GetCapture() == hwnd {
                    let _ = ReleaseCapture();
                }
            }
            let item = data_of(hwnd).and_then(|data| {
                let Some(Hover::Item(item)) = data.pressed else {
                    return None;
                };
                data.long_fired = true;
                Some(item)
            });
            if let Some(item) = item {
                open_menu(hwnd, Some(item));
            }
            LRESULT(0)
        }
        WM_TIMER if wparam.0 == CARET_TIMER => {
            caret_tick(hwnd);
            LRESULT(0)
        }
        WM_CARET_TICK => {
            caret_tick(hwnd);
            LRESULT(0)
        }
        WM_EDITOR_UNAVAILABLE => {
            if let Some(data) = data_of(hwnd)
                .filter(|d| d.painted_revision != 0 && d.painted_revision == wparam.0 as u64)
            {
                dispatch(data.click(CandidateAction::SentenceLeave));
            }
            LRESULT(0)
        }
        WM_TIMER if wparam.0 == PREDICT_TIMER => {
            // 鼠标正停在联想词上：用户可能要点，下一轮再看
            if data_of(hwnd).is_none_or(|d| d.hovered.is_none()) {
                unsafe {
                    let _ = KillTimer(Some(hwnd), PREDICT_TIMER);
                }
                watch_outside_clicks(hwnd, false);
                dispatch(Click::Dismiss);
            }
            LRESULT(0)
        }
        WM_OUTSIDE_CLICK => {
            dismiss_on_leave(hwnd);
            LRESULT(0)
        }
        WM_SHIFT_MOUSE => {
            dispatch(Click::ShiftMouse);
            LRESULT(0)
        }
        WM_TIMER if wparam.0 == SHIFT_TIMER => {
            dispatch(Click::ShiftWatch);
            LRESULT(0)
        }
        WM_ACTIVATEAPP if wparam.0 == 0 => {
            dismiss_on_leave(hwnd);
            LRESULT(0)
        }
        WM_TIMER if wparam.0 == PREDICTION_SPACE_TIMER => {
            unsafe {
                let _ = KillTimer(Some(hwnd), PREDICTION_SPACE_TIMER);
            }
            dispatch(Click::PredictionSpaceTimeout);
            LRESULT(0)
        }
        WM_TIMER if wparam.0 == FOCUS_NOTICE_TIMER => {
            unsafe {
                let _ = KillTimer(Some(hwnd), FOCUS_NOTICE_TIMER);
            }
            dispatch(Click::FocusNotice);
            LRESULT(0)
        }
        WM_TIMER if wparam.0 == ENHANCEMENT_TIMER => {
            unsafe {
                let _ = KillTimer(Some(hwnd), ENHANCEMENT_TIMER);
            }
            if let Some(data) = data_of(hwnd) {
                dispatch(Click::RefreshEnhancement(data.painted_revision));
            }
            LRESULT(0)
        }
        WM_TIMER if wparam.0 == HINT_TIMER => {
            unsafe {
                let _ = KillTimer(Some(hwnd), HINT_TIMER);
            }
            if data_of(hwnd).is_some_and(|d| d.view.hint.is_some()) {
                unsafe {
                    let _ = ShowWindow(hwnd, SW_HIDE);
                }
                dispatch(Click::HintTimeout);
            }
            LRESULT(0)
        }
        WM_TIMER if wparam.0 == VOICE_PREPARE_TIMER => {
            unsafe {
                let _ = KillTimer(Some(hwnd), VOICE_PREPARE_TIMER);
            }
            if VOICE_PRESS_AT.with(Cell::get).is_some() && primary_button_down() {
                dispatch(Click::VoicePrepare);
            }
            LRESULT(0)
        }
        WM_TIMER if wparam.0 == VOICE_PRESS_TIMER => {
            unsafe {
                let _ = KillTimer(Some(hwnd), VOICE_PRESS_TIMER);
            }
            // The hook saw no release or drag; confirm the button is still held.
            if VOICE_PRESS_AT.with(Cell::take).is_some() && primary_button_down() {
                dispatch(Click::VoicePress);
            }
            LRESULT(0)
        }
        WM_TIMER if wparam.0 == VOICE_TIMER => {
            unsafe {
                let _ = KillTimer(Some(hwnd), VOICE_TIMER);
            }
            dispatch(Click::PollVoice);
            LRESULT(0)
        }
        WM_NCDESTROY => unsafe {
            let _ = windows::Win32::UI::WindowsAndMessaging::RemovePropW(
                hwnd,
                CANDIDATE_CONTENT_PROPERTY,
            );
            if OUTSIDE
                .with(Cell::get)
                .is_some_and(|(_, owner)| owner == hwnd)
            {
                watch_outside_clicks(hwnd, false);
            }
            if VOICE_PRESS
                .with(Cell::get)
                .is_some_and(|(_, owner, _)| owner == hwnd)
            {
                watch_voice_press(hwnd, 0);
            }
            if SHIFT_MOUSE
                .with(Cell::get)
                .is_some_and(|(_, owner)| owner == hwnd)
            {
                watch_shift_mouse(hwnd, false);
            }
            let ptr = SetWindowLongPtrW(hwnd, GWLP_USERDATA, 0) as *mut Data;
            if !ptr.is_null() {
                (*ptr).alive.set(false);
                drop(Box::from_raw(ptr));
            }
            DefWindowProcW(hwnd, msg, wparam, lparam)
        },
        _ => unsafe { DefWindowProcW(hwnd, msg, wparam, lparam) },
    }
}

pub(super) fn register_classes(instance: HINSTANCE) {
    static ONCE: std::sync::Once = std::sync::Once::new();
    ONCE.call_once(|| unsafe {
        for (name, proc_) in [
            (
                CLASS_NAME,
                window_proc as unsafe extern "system" fn(HWND, u32, WPARAM, LPARAM) -> LRESULT,
            ),
            (MENU_CLASS, menu::proc_),
            (EDITOR_CLASS, window_proc),
        ] {
            let class = WNDCLASSEXW {
                cbSize: std::mem::size_of::<WNDCLASSEXW>() as u32,
                // 辅助编辑区不投影，避免阴影覆盖最重要的候选窗。
                style: CS_HREDRAW
                    | CS_VREDRAW
                    | if name == EDITOR_CLASS {
                        Default::default()
                    } else {
                        CS_DROPSHADOW
                    },
                lpfnWndProc: Some(proc_),
                hInstance: instance,
                lpszClassName: name,
                ..Default::default()
            };
            RegisterClassExW(&class);
        }
    });
}

pub(super) fn round_corners(hwnd: HWND) {
    let corner = DWMWCP_ROUND;
    unsafe {
        let _ = DwmSetWindowAttribute(
            hwnd,
            DWMWA_WINDOW_CORNER_PREFERENCE,
            &corner as *const _ as *const _,
            std::mem::size_of_val(&corner) as u32,
        );
    }
}

pub(super) fn popup(instance: HINSTANCE, class: PCWSTR, owner: Option<HWND>) -> Option<HWND> {
    register_classes(instance);
    unsafe {
        let hwnd = CreateWindowExW(
            WS_EX_TOOLWINDOW | WS_EX_TOPMOST | WS_EX_NOACTIVATE,
            class,
            &HSTRING::from("FreeType"),
            WS_POPUP,
            0,
            0,
            1,
            1,
            owner,
            None,
            Some(instance),
            None,
        )
        .ok()?;
        round_corners(hwnd);
        Some(hwnd)
    }
}

pub(super) fn set_popup_owner(hwnd: HWND, owner: HWND) -> Result<()> {
    unsafe {
        let current = GetWindowLongPtrW(hwnd, GWLP_HWNDPARENT) as isize;
        // CreateWindowEx records a child owner's top-level window.
        let created = current != 0 && current == GetAncestor(owner, GA_ROOT).0 as isize;
        if current != owner.0 as isize && !created {
            // Zero can also mean success when the previous owner was null.
            SetLastError(WIN32_ERROR(0));
            if SetWindowLongPtrW(hwnd, GWLP_HWNDPARENT, owner.0 as _) == 0 {
                let error = GetLastError();
                if error.0 != 0 {
                    return Err(Error::from_hresult(error.to_hresult()));
                }
            }
        }
    }
    Ok(())
}

/// 竖排候选超出屏幕可用高度时，点击翻页箭头或滚轮优先在当前页内翻看溢出子页。
fn step_overflow(hwnd: HWND, data: &mut Data, next: bool) -> bool {
    if data
        .view
        .sentence
        .as_ref()
        .is_some_and(|v| v.cursor.is_some())
    {
        return false;
    }
    let step = data.layout.overflow_page_size.max(1);
    let target = if next && data.layout.has_next_overflow {
        data.layout.item_offset + step
    } else if !next && data.layout.has_prev_overflow {
        data.layout.item_offset.saturating_sub(step)
    } else {
        return false;
    };
    let result = Fonts::styled(
        data.view.font_size.max(12) as f32 * data.scale,
        &data.view.font_family,
        &data.view.font_face,
        data.view.preedit_size as f32 * data.scale,
        &data.view.font_fallbacks,
        0.0,
    )
    .and_then(|fonts| layout_with_overflow(&data.view, &fonts, data.scale, Some(target)));
    let Ok(new_layout) = result else {
        return false;
    };
    let (w, h) = (new_layout.width, new_layout.height);
    data.overflow_start = Some(new_layout.item_offset);
    data.layout = new_layout;
    data.hovered = None;
    data.pressed = None;
    unsafe {
        let mut current = RECT::default();
        if GetWindowRect(hwnd, &mut current).is_ok() {
            let work = work_area(current.left, current.top);
            let x = current.left.min(work.right - w).max(work.left);
            let y = current.top.min(work.bottom - h).max(work.top);
            let _ = SetWindowPos(
                hwnd,
                Some(HWND_TOPMOST),
                x,
                y,
                w,
                h,
                SWP_NOACTIVATE | SWP_SHOWWINDOW,
            );
        }
        let _ = InvalidateRect(Some(hwnd), None, false);
        let _ = UpdateWindow(hwnd);
    }
    true
}

/// 屏幕上能放窗口的区域（光标所在显示器的工作区）。
pub(super) fn work_area(x: i32, y: i32) -> RECT {
    unsafe {
        let monitor = MonitorFromPoint(POINT { x, y }, MONITOR_DEFAULTTONEAREST);
        let mut info = MONITORINFO {
            cbSize: std::mem::size_of::<MONITORINFO>() as u32,
            ..Default::default()
        };
        if GetMonitorInfoW(monitor, &mut info).as_bool() {
            info.rcWork
        } else {
            rect(0, 0, 1 << 15, 1 << 15)
        }
    }
}
