//! 按键预处理：辅助键识别、光标前文字、退格撤销、成对标点跳过、键码翻译与大写锁定。
use super::*;

/// 正在处理的按键是不是 FreeType 为成对标点移动光标发出的按键。
pub(super) fn own_input() -> bool {
    matches!(
        unsafe { GetMessageExtraInfo() }.0 as usize,
        keys::OWN_INPUT_TAG | keys::CARET_END_TAG
    )
}

/// 只读一下光标前的字（同步）。
pub(super) fn read_before(state: &Rc<RefCell<State>>, context: &ITfContext) -> Option<String> {
    let target = match surrounding(context) {
        Surrounding::Imm32 => return imm32_before(context),
        Surrounding::Tsf(target) => target,
    };
    let client_id = state.borrow().client_id;
    let out: Rc<RefCell<Option<String>>> = Rc::new(RefCell::new(None));
    let (out2, context2) = (out.clone(), target.clone());
    edit_with(&target, client_id, TF_ES_SYNC | TF_ES_READ, move |ec| {
        *out2.borrow_mut() = before_text(&context2, ec);
        Ok(())
    });
    let text = out.borrow_mut().take();
    text
}

pub(super) fn key_before(state: &Rc<RefCell<State>>, context: &ITfContext) -> Option<String> {
    let wants = !composing(state) && {
        let s = state.borrow();
        s.mode == Mode::Chinese || s.want_before
    };
    if wants {
        read_before(state, context)
    } else {
        None
    }
}

pub(super) fn watch_backspace(state: &Rc<RefCell<State>>, context: Option<&ITfContext>, vk: u16) {
    if vk != 0x08
        || moment().other_modifiers
        || unsafe { GetAsyncKeyState(0x10) } < 0
        || composing(state)
    {
        state.borrow_mut().undo = None;
        return;
    }
    let Some(context) = context else {
        return;
    };
    let before = {
        let state = state.borrow();
        let Some(watch) = state
            .undo
            .as_ref()
            .filter(|watch| same_object(&watch.context, context))
        else {
            return;
        };
        watch.before.clone()
    };
    let valid = read_before(state, context).as_deref() == Some(before.as_str());
    let mut state = state.borrow_mut();
    if valid {
        if let Some(watch) = state.undo.as_mut() {
            watch.armed = true;
        }
    } else {
        state.undo = None;
    }
}

pub(super) fn confirm_backspace(state: &Rc<RefCell<State>>, context: Option<&ITfContext>) {
    let Some(context) = context.filter(|context| !disabled(Some(context))) else {
        return;
    };
    let expected = {
        let state = state.borrow();
        let Some(watch) = state
            .undo
            .as_ref()
            .filter(|watch| watch.armed && same_object(&watch.context, context))
        else {
            return;
        };
        watch.shortened.clone()
    };
    if read_before(state, context).is_some_and(|before| before.ends_with(&expected)) {
        state.borrow_mut().undo = None;
        let _ = call(state, &Request::UndoCommitLearning);
    }
}

pub(super) fn verified_pair_key(
    state: &Rc<RefCell<State>>,
    context: Option<&ITfContext>,
    key: Key,
) -> Option<(PairEdit, bool)> {
    let context = context?;
    let (action, composition, client_id, arrow_pending) = {
        let s = state.borrow();
        if !s.pair_enabled || (s.busy && s.composition.is_none()) {
            return None;
        }
        let action = s.pairs.last()?.for_key(key, s.composition.is_some())?;
        // 左右两半都要按 Shift（（）、《》）时，用户常一直按着 Shift 连打两半；
        // 补全的左移键要等 Shift 松开才发，右半标点会先到。
        let arrow_pending = s.pair_absorb_closing
            && action == PairEdit::Skip
            && s.composition.is_none()
            && s.caret_move.is_some()
            && s.pair_delivery.untouched()
            && !s.pair_delivery.absorbed;
        (action, s.composition.clone(), s.client_id, arrow_pending)
    };
    let accepted = Rc::new(std::cell::Cell::new(None));
    let (out, state, doc) = (accepted.clone(), state.clone(), context.clone());
    edit_with(context, client_id, TF_ES_SYNC | TF_ES_READ, move |ec| {
        let caret = if let Some(comp) = composition {
            unsafe {
                comp.GetRange()
                    .and_then(|range| {
                        range.Collapse(ec, TF_ANCHOR_END)?;
                        Ok(range)
                    })
                    .ok()
            }
        } else {
            selection_range(&doc, ec)
        };
        let state = state.borrow();
        if let (Some(caret), Some(last)) = (caret, state.pairs.last()) {
            if last.permits(&doc, ec, &caret, action) {
                out.set(Some(false));
            } else if arrow_pending && last.caret_after_closing(&doc, ec, &caret) {
                // 光标还在补全的右标点后面：吞掉这个右键，不再插入第二个右标点；
                // 待发的左移键照常发出，光标回到两半之间（Issue #13）。
                out.set(Some(true));
            }
        }
        Ok(())
    });
    accepted.get().map(|cancel_arrow| (action, cancel_arrow))
}

pub(super) fn plain_key(key: Key) -> bool {
    key.modifiers & (modifier::SHIFT | modifier::CTRL | modifier::ALT | modifier::SUPER) == 0
}

/// 虚拟键翻成键码；翻不出来（非 ASCII 字符、功能键）返回 None。
pub(super) fn translate(wparam: WPARAM, lparam: LPARAM, test: bool) -> Option<Key> {
    let vk = wparam.0 as u16;
    let modifiers = keys::modifiers(|vk| unsafe { GetKeyState(i32::from(vk)) })
        | if lparam.0 & (1 << 30) != 0 {
            modifier::REPEAT
        } else {
            0
        };
    if let Some(keysym) = keys::named_keysym(vk) {
        return Some(Key {
            keysym,
            modifiers,
            test,
        });
    }
    if modifiers & (modifier::CTRL | modifier::ALT) != 0 {
        if let Some(keysym) = keys::shortcut_keysym(vk) {
            return Some(Key {
                keysym,
                modifiers,
                test,
            });
        }
    }
    unsafe {
        let mut state = [0u8; 256];
        GetKeyboardState(&mut state).ok()?;
        // Ctrl、Alt 按着时也要拿到字母本身（Ctrl+C 是 c，不是控制字符）
        for vk in [0x11, 0x12, 0xa2, 0xa3, 0xa4, 0xa5] {
            state[vk] = 0;
        }
        let scan = ((lparam.0 >> 16) & 0xff) as u32;
        let mut buf = [0u16; 8];
        // 4：不改动键盘状态（不打断死键）。美式国际键盘等布局下 `"`/`'`/`~`/`^`/`` ` ``
        // 会返回 -1（死键）并在 buf[0] 给出基础符号：中文模式下应交由服务进程输出中文标点，
        // 英文模式下服务进程放行，宿主仍正常完成死键组合。
        let n = ToUnicode(u32::from(vk), scan, Some(&state), &mut buf, 4);
        if n != 1 && n != -1 {
            return None;
        }
        let keysym = char::from_u32(u32::from(buf[0])).and_then(keys::char_keysym)?;
        Some(Key {
            keysym,
            modifiers,
            test,
        })
    }
}

/// 大写锁定现在开着没有（按处理到这条按键消息时的状态）。
pub(super) fn caps_on() -> bool {
    unsafe { GetKeyState(i32::from(keys::VK_CAPITAL)) & 1 != 0 }
}

/// Caps Lock 按下、松开时：大写锁定变了就告诉服务进程，按应答上屏打到一半的字母、提示新状态。
///
/// 按下和松开都看一遍：浏览器内核的程序先看一眼消息再取走，按下那一刻状态可能还没更新；
/// 同一次变化只报一遍（`State::caps` 记着上次报的）。应用禁用输入法的地方（密码框）不提示，
/// 服务进程从之后每个按键带的修饰键状态里照样能跟上。
pub(super) fn caps_changed(state: &Rc<RefCell<State>>, context: Option<&ITfContext>) {
    let on = caps_on();
    if std::mem::replace(&mut state.borrow_mut().caps, on) == on || disabled(context) {
        return;
    }
    if let Some(frame) = call(state, &Request::CapsLock { on }) {
        // 和单按 Shift 一样不强求同步：系统只是先问一声的时候不一定给同步的编辑会话
        apply(state, context, frame, false);
    }
}

/// 有键按下（OnTestKeyDown、OnKeyDown 共用）：记给单按 Shift 的判定。
/// 有的应用不先问就直接报按下，所以两处都记；重复记同一下没有影响。
///
/// 导航、删除或快捷键可能换了插入点；普通字母的预询问不表示光标已移动。
pub(super) fn note_key_down(state: &Rc<RefCell<State>>, wparam: WPARAM, lparam: LPARAM) {
    note_key_down_with(state, wparam, lparam, |vk| unsafe {
        GetAsyncKeyState(i32::from(vk)) < 0
    });
}

pub(super) fn note_key_down_with(
    state: &Rc<RefCell<State>>,
    wparam: WPARAM,
    lparam: LPARAM,
    held: impl Fn(u16) -> bool,
) {
    let vk = wparam.0 as u16;
    let repeat = lparam.0 & (1 << 30) != 0;
    let modifiers = moment_with(&held);
    let ctrl_mods = ctrl_moment_with(&held);
    {
        let mut s = state.borrow_mut();
        if s.shift.key_down(vk, modifiers, repeat) {
            s.shift
                .set_baseline(keys::KeyMask::capture_non_always(&held));
        }
        if s.select_keys_ctrl {
            if s.ctrl.key_down(vk, ctrl_mods, repeat) {
                s.ctrl
                    .set_baseline(keys::KeyMask::capture_non_always(&held));
            }
        } else {
            s.ctrl.cancel();
        }
        if !keys::is_modifier(vk) {
            s.focus_notice.cancel();
        }
    }
    watch_shift_with(state, held);
    if (matches!(vk, 0x08 | 0x09 | 0x0d | 0x1b | 0x21..=0x28 | 0x2d | 0x2e)
        || (!keys::is_modifier(vk) && modifiers.other_modifiers))
        && state.borrow().caret_move.is_some()
    {
        pair::finish(state, true);
    }
}

/// 单按 Shift 还没判定完时，Shift 按着的同时还按着别的键或鼠标键（[`keys::other_input_held`]）
/// 就是组合键，取消这次单按。按键回调收不到的组合（被系统热键吃掉的键、Shift+点击）也这样认出。
///
/// 只在 Shift 还按着时看：处理这条按键消息时可能已经晚了，Shift 松开以后才按下的键
/// （单按 Shift 后马上打的字）不算，不会让这次切换失效。判定还没完就交给候选窗定时再看
/// （[`shift_watch_tick`]），判定结束（切换、取消、Shift 已松开）就停。
pub(super) fn watch_shift(state: &Rc<RefCell<State>>) {
    watch_shift_with(state, |vk| unsafe { GetAsyncKeyState(i32::from(vk)) } < 0);
}

/// [`watch_shift`]，`held` 报告虚拟键此刻是否按着（测试的私有桌面看不到真实键盘，由测试给出）。
pub(super) fn watch_shift_with(state: &Rc<RefCell<State>>, held: impl Fn(u16) -> bool) {
    let shift = keys::is_shift_held(&held);
    let ctrl = keys::is_ctrl_held(&held);
    let watch = {
        let mut s = state.borrow_mut();
        if let Some(baseline) = s.shift.baseline() {
            if shift && keys::other_input_held_since(&held, baseline) {
                s.shift.cancel();
            }
        }
        if let Some(baseline) = s.ctrl.baseline() {
            if ctrl && keys::other_input_held_except_ctrl_since(&held, baseline) {
                s.ctrl.cancel();
            }
        }
        (s.shift.pending() && shift) || (s.ctrl.pending() && ctrl)
    };
    if std::mem::replace(&mut state.borrow_mut().shift_watch, watch) != watch {
        with_window(state, |window| window.watch_shift(watch));
    }
}

/// 取消单按监视（用于失焦、切换上下文或 Shift 点选候选后立即释放定时器和鼠标钩子）。
pub(super) fn stop_shift_watch(state: &Rc<RefCell<State>>) {
    if std::mem::replace(&mut state.borrow_mut().shift_watch, false) {
        with_window(state, |window| window.watch_shift(false));
    }
}

/// 候选窗定时到点：再看一次单按 Shift。`mouse`：判定期间本线程按了鼠标或滚了滚轮。
/// 鼠标消息排在 Shift 松开之前（同一个输入队列按时间排），所以一定发生在 Shift 按着时。
pub(super) fn shift_watch_tick(state: &Rc<RefCell<State>>, mouse: bool) {
    if mouse {
        let mut s = state.borrow_mut();
        s.shift.cancel();
        s.ctrl.cancel();
    }
    watch_shift(state);
}

/// 有键松开（OnTestKeyUp、OnKeyUp 共用）：是单按 Shift 就切换中英文。
///
/// 系统对同一次松开可能问几遍：浏览器内核的程序（Electron、Chrome）空闲时先看一眼消息再取走，
/// 两次都走到 OnTestKeyUp。所以第一次报到就切换，[`ShiftTap`] 保证同一次松开不切第二遍。
/// （以前 OnTestKeyUp 只记下结果、等 OnKeyUp 去切换；第二遍 OnTestKeyUp 把记下的结果清掉，
/// 并回答「不要这个键」，OnKeyUp 不再被调用，这类程序里就切换不了。）
///
/// 不吃这个键：应用照常收到 Shift 松开，不会以为 Shift 还按着。
///
/// 成对标点还等着挪光标的话，修饰键一松开就去挪（见 [`caret_tick`]）。
pub(super) fn key_released(
    state: &Rc<RefCell<State>>,
    context: Option<&ITfContext>,
    wparam: WPARAM,
    lparam: LPARAM,
) {
    let vk = wparam.0 as u16;
    if own_input() {
        if vk == VK_LEFT.0
            && unsafe { GetMessageExtraInfo() }.0 as usize == keys::CARET_END_TAG
            && state.borrow().pair_delivery.sent
        {
            state.borrow_mut().pair_delivery.released = true;
            if pair::placement(state) != pair::Placement::AfterTerminal {
                pair::finish(state, true);
            }
        }
        return;
    }
    state.borrow_mut().key_preview = None;
    let voice = state.borrow().voice.clone();
    if let Some(task) = voice.filter(|task| task.key != 0) {
        if keys::named_keysym(vk).or_else(|| keys::shortcut_keysym(vk)) == Some(task.key)
            && context.is_some_and(|c| same_object(c, &task.context))
        {
            if let Some(frame) = call(state, &Request::ReleaseVoice { token: task.token }) {
                apply(state, context, frame, false);
            }
        }
    }
    if vk == 0x20 {
        state.borrow_mut().ctrl_space_toggled = None;
    }
    if vk == 0x08 {
        confirm_backspace(state, context);
    }
    if keys::is_modifier(vk) && state.borrow().caret_move.is_some() {
        caret_tick(state);
    }
    if vk == keys::VK_CAPITAL {
        caps_changed(state, context);
        return;
    }
    let (shift, ctrl) = {
        let mut s = state.borrow_mut();
        (
            s.shift.key_up(vk, moment()),
            s.ctrl.key_up(vk, ctrl_moment()),
        )
    };
    watch_shift(state);
    if (!shift && !ctrl) || check_sensitive(state, context) {
        return;
    }
    let (select_shift, select_ctrl, count, busy) = {
        let s = state.borrow();
        (
            s.select_keys_shift,
            s.select_keys_ctrl,
            s.candidate_count,
            s.busy,
        )
    };
    let request = if ctrl {
        if !select_ctrl || !busy || count == 0 {
            return;
        }
        let extended = (lparam.0 >> 24) & 1 != 0;
        let index = match keys::ctrl_side(vk, extended) {
            keys::Side::Left => 1,
            keys::Side::Right => 2,
        };
        if index >= count {
            return;
        }
        Request::Select { index }
    } else {
        let scan = ((lparam.0 >> 16) & 0xff) as u32;
        let side = keys::shift_side(vk, scan);
        if select_shift && busy && count > 0 {
            let index = match side {
                keys::Side::Left => 1,
                keys::Side::Right => 2,
            };
            if index >= count {
                return;
            }
            Request::Select { index }
        } else {
            Request::ToggleMode {
                shift: Some(side.name().to_string()),
            }
        }
    };
    state.borrow_mut().undo = None;
    if let Some(frame) = call(state, &request) {
        // 不强求同步：系统只是先问一声（OnTestKeyUp）的时候不一定给同步的编辑会话，
        // 这样写它能同步就同步、不能就排到后面，打到一半的字母照样能上屏
        apply(state, context, frame, false);
    }
}
