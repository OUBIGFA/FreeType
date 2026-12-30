//! 成对标点的文档锚点。只有当前选区确实位于这次插入的右标点前才移动或删除。
use std::cell::{Cell, RefCell};
use std::rc::Rc;

use super::{
    same_object, selection_range, set_selection, ITfContext, ITfRange, Result, State,
    TF_ANCHOR_END, TF_ANCHOR_START,
};
use freetype_protocol::{keysym, modifier, Frame, Key, PairEdit};
use windows::core::{Interface, BSTR};
use windows::Win32::Foundation::{E_ABORT, HWND};
use windows::Win32::UI::Controls::RichEdit::{ITextDocument, EM_GETOLEINTERFACE};
use windows::Win32::UI::TextServices::{
    ITfRangeACP, TF_E_SYNCHRONOUS, TF_GRAVITY_BACKWARD, TF_GRAVITY_FORWARD, TF_SD_READONLY,
    TF_SS_DISJOINTSEL,
};

#[derive(PartialEq)]
struct FeedSelection {
    window: HWND,
    start: usize,
    text: Vec<u16>,
}

const CONTEXT_WINDOW_RADIUS: usize = 1024;

fn feed_selection(window: Option<HWND>) -> Result<Option<FeedSelection>> {
    let Some(window) = window else {
        return Ok(None);
    };
    super::document_feed(window, |units, start, info| {
        let length = info.dwCompStrLen as usize;
        if length == 0 && info.dwTargetStrLen == 0 {
            return Ok(None);
        }
        if length != info.dwTargetStrLen as usize
            || info.dwCompStrOffset != info.dwTargetStrOffset
            || length > units.len() - start
            || length >= CONTEXT_WINDOW_RADIUS - 1 && (start == 0 || start + length == units.len())
        {
            return Err(E_ABORT.into());
        }
        Ok(Some(FeedSelection {
            window,
            start,
            text: units[start..start + length].to_vec(),
        }))
    })
    .map(Option::flatten)
}

fn range_text(range: &ITfRange, cookie: u32) -> Result<Vec<u16>> {
    let (mut start, mut length) = (0, 0);
    unsafe {
        range
            .cast::<ITfRangeACP>()?
            .GetExtent(&mut start, &mut length)?;
        if start < 0 || !(1..=1024 * 1024).contains(&length) {
            return Err(E_ABORT.into());
        }
        // 部分宿主（如 Firefox TSFTextStore::GetText）为末尾 NUL 预留 1 个槽位，
        // 每次最多写入 `capacity - 1` 个 UTF-16 单元；使用副本按段推进读取，兼顾单次分块返回。
        let expected = length as usize;
        let cursor = range.Clone()?;
        let mut text = Vec::with_capacity(expected);
        let mut chunk = vec![0u16; expected.min(4096) + 1];
        while text.len() < expected {
            let mut read = 0;
            cursor.GetText(
                cookie,
                windows::Win32::UI::TextServices::TF_TF_MOVESTART,
                &mut chunk,
                &mut read,
            )?;
            let got = read as usize;
            if got == 0 || text.len() + got > expected {
                return Err(E_ABORT.into());
            }
            text.extend_from_slice(&chunk[..got]);
        }
        Ok(text)
    }
}

enum Selection {
    Tsf(ITfRange, Option<Vec<u16>>),
    Imm32(FeedSelection),
    Excel(super::excel::Edit, Vec<u16>),
}

pub(super) struct Wrap {
    pub target: ITfContext,
    selection: Selection,
    opening: char,
    closing: char,
}

/// 编辑会话可能延后执行。先固定 Excel 插入点，包裹选区时再一起保存原文。
pub(super) fn capture(
    context: &ITfContext,
    client: u32,
    frame: &Frame,
) -> Result<(Option<super::excel::Pair>, Option<Rc<Wrap>>)> {
    let excel = super::excel::Pair::capture(context, frame)?;
    let wrap = if frame.pair_wrap_selection {
        Wrap::capture(context, client, frame, excel.map(|pair| pair.origin))?.map(Rc::new)
    } else {
        None
    };
    Ok((excel, wrap))
}

impl Wrap {
    fn capture(
        context: &ITfContext,
        client: u32,
        frame: &Frame,
        excel: Option<super::excel::Edit>,
    ) -> Result<Option<Self>> {
        let Some(text) = frame.commit.as_deref() else {
            return Ok(None);
        };
        let mut marks = text.chars();
        let (Some(opening), Some(closing), None) = (marks.next(), marks.next(), marks.next())
        else {
            return Err(windows::Win32::Foundation::E_INVALIDARG.into());
        };
        if let Some(edit) = excel {
            return if edit.selected() {
                Ok(Some(Self {
                    target: context.clone(),
                    selection: Selection::Excel(edit, edit.selection()?),
                    opening,
                    closing,
                }))
            } else {
                Ok(None)
            };
        }
        let target = match super::surrounding(context) {
            super::Surrounding::Tsf(target) => target,
            super::Surrounding::Imm32 => {
                return Ok(
                    feed_selection(super::view_window(context))?.map(|selected| Self {
                        target: context.clone(),
                        selection: Selection::Imm32(selected),
                        opening,
                        closing,
                    }),
                );
            }
        };
        let captured = Rc::new(RefCell::new(None));
        let (document, output) = (target.clone(), captured.clone());
        let result = super::request_edit(
            &target,
            client,
            super::TF_ES_SYNC | super::TF_ES_READ,
            move |cookie| {
                let selection = single_selection(&document, cookie)?;
                if !unsafe { selection.IsEmpty(cookie)? }.as_bool() {
                    let text = if super::transitory(&document) {
                        Some(range_text(&selection, cookie)?)
                    } else {
                        // 预先读取一份纯文本副本，供 QueryInsert 展开长度的非临时宿主
                        // （如 Firefox TSFTextStore）回退到单次选区替换时复核。
                        range_text(&selection, cookie).ok()
                    };
                    *output.borrow_mut() = Some(Self {
                        target: document,
                        selection: Selection::Tsf(selection, text),
                        opening,
                        closing,
                    });
                }
                Ok(())
            },
        );
        if let Err(error) = result {
            if error.code() == TF_E_SYNCHRONOUS && same_object(&target, context) {
                return Ok(None);
            }
            return Err(error);
        }
        let selection = captured.borrow_mut().take();
        Ok(selection)
    }

    pub fn apply(&self, context: &ITfContext, cookie: u32) -> Result<()> {
        let (live, original, text) = match (&self.selection, super::surrounding(context)) {
            (Selection::Excel(expected, text), _) => {
                let bridge = single_selection(context, cookie)?;
                if super::excel::current(context)? == Some(*expected)
                    && expected.selection()? == *text
                {
                    let wrapped = wrapped_text(self.opening, self.closing, text)?;
                    if !expected.send_chars(context, &wrapped)?
                        && unsafe { bridge.IsEmpty(cookie)? }.as_bool()
                    {
                        return self.insert_wrapped(cookie, &wrapped);
                    }
                }
                return Ok(());
            }
            (Selection::Imm32(expected), super::Surrounding::Imm32) => {
                let bridge = single_selection(context, cookie)?;
                if unsafe { bridge.IsEmpty(cookie)? }.as_bool()
                    && feed_selection(super::view_window(context))?.as_ref() == Some(expected)
                {
                    return self.replace_selection(cookie, &expected.text);
                }
                return Ok(());
            }
            (Selection::Tsf(range, text), super::Surrounding::Tsf(live)) => (live, range, text),
            _ => return Ok(()),
        };
        if !same_object(&self.target, &live) {
            return Ok(());
        }
        let selection = single_selection(&live, cookie)?;
        unsafe {
            if selection.IsEmpty(cookie)?.as_bool()
                || selection.CompareStart(cookie, original, TF_ANCHOR_START)? != 0
                || selection.CompareEnd(cookie, original, TF_ANCHOR_END)? != 0
            {
                return Ok(());
            }
            if super::transitory(&live) {
                if let Some(expected) = text {
                    if range_text(&selection, cookie)? == *expected {
                        return self.replace_selection(cookie, expected);
                    }
                }
                return Ok(());
            }
            let left = selection.Clone()?;
            let right = selection.Clone()?;
            left.Collapse(cookie, TF_ANCHOR_START)?;
            right.Collapse(cookie, TF_ANCHOR_END)?;
            let mut in_place = true;
            for (edge, anchor) in [(&left, TF_ANCHOR_START), (&right, TF_ANCHOR_END)] {
                if !edge.AdjustForInsert(cookie, 1)?.as_bool()
                    || edge.CompareStart(cookie, &selection, anchor)? != 0
                {
                    return Err(windows::Win32::Foundation::E_FAIL.into());
                }
                if !edge.IsEmpty(cookie)?.as_bool() {
                    in_place = false;
                }
            }
            if !in_place {
                // 非临时文档但 QueryInsert(start, end, cch) 返回 [start, start + cch]
                // （如 Firefox TSFTextStore）：两端 AdjustForInsert 后不再为空。复核选区正文未变后，
                // 改用单次 InsertTextAtSelection 提交带标点的文字，避免两次 SetText/临时组字相互覆盖。
                let Some(expected) = text else {
                    return Err(windows::Win32::Foundation::E_FAIL.into());
                };
                if range_text(&selection, cookie)? != *expected {
                    return Ok(());
                }
                return self.replace_selection(cookie, expected);
            }
            if let Some(document) = rich_document(&live) {
                return self.wrap_rich(&document, &selection);
            }
            right.SetText(cookie, 0, self.closing.encode_utf16(&mut [0; 2]))?;
            if let Err(error) = left.SetText(cookie, 0, self.opening.encode_utf16(&mut [0; 2])) {
                if range_has(&right, cookie, self.closing) {
                    right.SetText(cookie, 0, &[])?;
                    set_selection(&live, cookie, &selection)?;
                }
                return Err(error);
            }
            right.Collapse(cookie, TF_ANCHOR_END)?;
            set_selection(&live, cookie, &right)
        }
    }

    fn replace_selection(&self, cookie: u32, text: &[u16]) -> Result<()> {
        let wrapped = wrapped_text(self.opening, self.closing, text)?;
        self.insert_wrapped(cookie, &wrapped)
    }

    fn insert_wrapped(&self, cookie: u32, wrapped: &[u16]) -> Result<()> {
        let insert: super::ITfInsertAtSelection = self.target.cast()?;
        unsafe {
            insert.InsertTextAtSelection(
                cookie,
                super::INSERT_TEXT_AT_SELECTION_FLAGS(0),
                wrapped,
            )?;
        }
        Ok(())
    }

    fn wrap_rich(&self, document: &ITextDocument, range: &ITfRange) -> Result<()> {
        unsafe {
            let (mut start, mut length) = (0, 0);
            range
                .cast::<ITfRangeACP>()?
                .GetExtent(&mut start, &mut length)?;
            let selection = document.GetSelection()?;
            let end = selection.GetEnd()?;
            if start < 0 || selection.GetStart()? != start || end - start != length {
                return Err(windows::Win32::Foundation::E_ABORT.into());
            }
            let left = document.Range(start, start)?;
            let right = document.Range(end, end)?;
            if left.CanEdit()? == 0 || right.CanEdit()? == 0 {
                return Err(windows::Win32::Foundation::E_ACCESSDENIED.into());
            }
            document.BeginEditCollection()?;
            let inserted = (|| -> Result<()> {
                let closing = BSTR::from(self.closing.to_string());
                right.SetText(&closing)?;
                if let Err(error) = left.SetText(&BSTR::from(self.opening.to_string())) {
                    if right.GetText()? == closing {
                        right.SetText(&BSTR::new())?;
                    }
                    return Err(error);
                }
                let caret = right.GetEnd()?;
                selection.SetRange(caret, caret)
            })();
            document.EndEditCollection()?;
            inserted
        }
    }
}

fn wrapped_text(opening: char, closing: char, text: &[u16]) -> Result<Vec<u16>> {
    if text.is_empty()
        || char::decode_utf16(text.iter().copied())
            .any(|unit| matches!(unit, Err(_) | Ok('\0' | '\u{fffc}')))
    {
        return Err(E_ABORT.into());
    }
    let mut wrapped = Vec::with_capacity(text.len() + 2);
    wrapped.extend_from_slice(opening.encode_utf16(&mut [0; 2]));
    wrapped.extend_from_slice(text);
    wrapped.extend_from_slice(closing.encode_utf16(&mut [0; 2]));
    Ok(wrapped)
}

pub(super) fn empty_selection(context: &ITfContext, cookie: u32) -> Result<bool> {
    if !unsafe { single_selection(context, cookie)?.IsEmpty(cookie)? }.as_bool() {
        return Ok(false);
    }
    match super::surrounding(context) {
        super::Surrounding::Imm32 => Ok(feed_selection(super::view_window(context))?.is_none()),
        super::Surrounding::Tsf(_) => Ok(true),
    }
}

fn rich_document(context: &ITfContext) -> Option<ITextDocument> {
    use windows::Win32::UI::WindowsAndMessaging::{GetClassNameW, GetWindowThreadProcessId};
    let window = super::view_window(context)?;
    unsafe {
        if GetWindowThreadProcessId(window, None) != super::GetCurrentThreadId() {
            return None;
        }
        let mut class = [0; 64];
        let length = GetClassNameW(window, &mut class) as usize;
        let class = String::from_utf16_lossy(&class[..length]);
        if ![
            "RichEdit",
            "RichEdit20A",
            "RichEdit20W",
            "RichEdit50W",
            "RichEditD2D",
            "RichEditD2DPT",
        ]
        .iter()
        .any(|name| class.eq_ignore_ascii_case(name))
        {
            return None;
        }
        let mut ole: Option<windows::core::IUnknown> = None;
        super::SendMessageW(
            window,
            EM_GETOLEINTERFACE,
            None,
            Some(super::LPARAM(std::ptr::addr_of_mut!(ole) as isize)),
        );
        ole?.cast().ok()
    }
}

pub(super) fn single_selection(context: &ITfContext, cookie: u32) -> Result<ITfRange> {
    let status = unsafe { context.GetStatus()? };
    if status.dwDynamicFlags & TF_SD_READONLY != 0
        || super::disabled(Some(context))
        || super::sensitive_scope(context, cookie)
    {
        return Err(windows::Win32::Foundation::E_ACCESSDENIED.into());
    }
    if status.dwStaticFlags & TF_SS_DISJOINTSEL != 0 {
        let mut selections = [
            super::TF_SELECTION::default(),
            super::TF_SELECTION::default(),
        ];
        let mut count = 0;
        unsafe { context.GetSelection(cookie, 0, &mut selections, &mut count)? };
        let [first, second] = selections.map(|item| std::mem::ManuallyDrop::into_inner(item.range));
        if count != 1 || second.is_some() {
            return Err(windows::Win32::Foundation::E_ABORT.into());
        }
        return first.ok_or_else(|| windows::Win32::Foundation::E_FAIL.into());
    }
    selection_range(context, cookie).ok_or_else(|| windows::Win32::Foundation::E_FAIL.into())
}

#[derive(Clone)]
pub(super) struct Pair {
    pub context: ITfContext,
    left: ITfRange,
    right: ITfRange,
    opening: char,
    closing: char,
    terminal: bool,
}

impl Pair {
    pub fn suffix(&self) -> String {
        [self.opening, self.closing].into_iter().collect()
    }

    pub fn after_commit(context: &ITfContext, end: &ITfRange, ec: u32, text: &str) -> Option<Self> {
        let mut chars = text.chars().rev();
        let closing = chars.next()?;
        let opening = chars.next()?;
        unsafe {
            let right = end.Clone().ok()?;
            let mut moved = 0;
            right
                .ShiftStart(ec, -1, &mut moved, std::ptr::null())
                .ok()?;
            if moved != -1 {
                return None;
            }
            let left = right.Clone().ok()?;
            left.Collapse(ec, TF_ANCHOR_START).ok()?;
            left.ShiftStart(ec, -1, &mut moved, std::ptr::null()).ok()?;
            if moved != -1 {
                return None;
            }
            // Appending text at the boundary should leave the left range before the new text,
            // and push the right range after it.
            left.SetGravity(ec, TF_GRAVITY_BACKWARD, TF_GRAVITY_BACKWARD)
                .ok()?;
            right
                .SetGravity(ec, TF_GRAVITY_FORWARD, TF_GRAVITY_FORWARD)
                .ok()?;
            let terminal = super::transitory(context) && at_document_end(context, end, ec);
            let pair = Self {
                context: context.clone(),
                left,
                right,
                opening,
                closing,
                terminal,
            };
            pair.intact(ec).then_some(pair)
        }
    }

    pub fn for_key(&self, key: Key, composing: bool) -> Option<PairEdit> {
        if key.modifiers & (modifier::CTRL | modifier::ALT | modifier::SUPER) != 0 {
            return None;
        }
        if !composing && key.keysym == keysym::BACKSPACE && key.modifiers & modifier::SHIFT == 0 {
            return Some(PairEdit::Erase);
        }
        let typed = char::from_u32(key.keysym)?;
        closes_with(self.opening, self.closing, typed).then_some(PairEdit::Skip)
    }

    fn intact(&self, ec: u32) -> bool {
        range_has(&self.left, ec, self.opening) && range_has(&self.right, ec, self.closing)
    }

    fn insert_before(&self, ec: u32, text: &str) -> Result<()> {
        if !self.intact(ec) {
            return Err(windows::Win32::Foundation::E_FAIL.into());
        }
        unsafe {
            let insertion = self.right.Clone()?;
            insertion.Collapse(ec, TF_ANCHOR_START)?;
            insertion.SetText(ec, 0, &super::wide(text))
        }
    }

    pub fn permits(
        &self,
        context: &ITfContext,
        ec: u32,
        caret: &ITfRange,
        action: PairEdit,
    ) -> bool {
        same_object(&self.context, context)
            && self.intact(ec)
            && unsafe {
                caret.IsEmpty(ec).is_ok_and(|empty| empty.as_bool())
                    && caret.CompareStart(ec, &self.right, TF_ANCHOR_START) == Ok(0)
                    && (action == PairEdit::Skip
                        || self.left.CompareEnd(ec, &self.right, TF_ANCHOR_START) == Ok(0))
            }
    }

    /// 补全的左移键还没发出时，光标仍紧跟在补全的右标点后面。
    pub fn caret_after_closing(&self, context: &ITfContext, ec: u32, caret: &ITfRange) -> bool {
        same_object(&self.context, context)
            && self.intact(ec)
            && unsafe {
                caret.IsEmpty(ec).is_ok_and(|empty| empty.as_bool())
                    && caret.CompareStart(ec, &self.right, TF_ANCHOR_END) == Ok(0)
            }
    }

    pub fn apply(&self, context: &ITfContext, ec: u32, action: PairEdit) -> Result<bool> {
        let Some(caret) = selection_range(context, ec) else {
            return Ok(false);
        };
        if !self.permits(context, ec, &caret, action) {
            return Ok(false);
        }
        unsafe {
            let at = self.right.Clone()?;
            if action == PairEdit::Erase {
                let mut moved = 0;
                at.ShiftStart(ec, -1, &mut moved, std::ptr::null())?;
                if moved != -1 {
                    return Ok(false);
                }
                at.SetText(ec, 0, &[])?;
            }
            at.Collapse(ec, TF_ANCHOR_END)?;
            set_selection(context, ec, &at)?;
        }
        Ok(true)
    }
}

fn range_has(range: &ITfRange, ec: u32, expected: char) -> bool {
    let mut text = [0u16; 2];
    let mut read = 0;
    (unsafe { range.GetText(ec, 0, &mut text, &mut read).is_ok() })
        && text[..(read as usize).min(text.len())]
            .iter()
            .copied()
            .eq(expected.encode_utf16(&mut [0; 2]).iter().copied())
}

fn at_document_end(context: &ITfContext, range: &ITfRange, cookie: u32) -> bool {
    (|| -> Result<bool> {
        unsafe {
            let end = context.GetEnd(cookie)?;
            if range.CompareEnd(cookie, &end, TF_ANCHOR_END)? == 0 {
                return Ok(true);
            }
            let tail = range.Clone()?;
            tail.Collapse(cookie, TF_ANCHOR_END)?;
            let mut moved = 0;
            tail.ShiftEnd(cookie, 2, &mut moved, std::ptr::null())?;
            if tail.CompareEnd(cookie, &end, TF_ANCHOR_END)? != 0 {
                return Ok(false);
            }
            let mut buffer = [0u16; 3];
            let mut read = 0;
            tail.GetText(cookie, 0, &mut buffer, &mut read)?;
            Ok(matches!(
                &buffer[..read as usize],
                [10] | [13] | [13, 10] | [10, 10]
            ))
        }
    })()
    .unwrap_or(false)
}

pub(super) fn prepare_commit(
    state: &Rc<RefCell<State>>,
    context: &ITfContext,
    frame: &Frame,
    client: u32,
) -> Option<Pair> {
    if frame.commit.as_ref().is_none_or(String::is_empty)
        || frame.replace_space
        || frame.pair_edit.is_some()
        || frame.caret_back != 0
        || !frame.preedit.is_empty()
    {
        return None;
    }
    let (pair, composition, generation) = {
        let service = state.borrow();
        let pair = service.pairs.last().filter(|pair| pair.terminal)?.clone();
        (pair, service.composition.clone()?, service.generation)
    };
    if !same_object(&pair.context, context) {
        return None;
    }
    let prepared = Rc::new(Cell::new(false));
    let (done, shared, original) = (prepared.clone(), state.clone(), pair.clone());
    let result = super::request_edit(
        context,
        client,
        super::TF_ES_SYNC | super::TF_ES_READWRITE,
        move |cookie| unsafe {
            let range = composition.GetRange()?;
            if range.IsEmpty(cookie)?.as_bool() {
                return Ok(());
            }
            let caret = range.Clone()?;
            caret.Collapse(cookie, TF_ANCHOR_END)?;
            if !original.permits(&original.context, cookie, &caret, PairEdit::Skip)
                || !at_document_end(&original.context, &original.right, cookie)
            {
                return Ok(());
            }
            range.SetText(cookie, 0, &[])?;
            range.Collapse(cookie, TF_ANCHOR_START)?;
            set_selection(&original.context, cookie, &range)?;
            {
                let mut service = shared.borrow_mut();
                if service.generation != generation
                    || !service
                        .composition
                        .as_ref()
                        .is_some_and(|live| same_object(live, &composition))
                {
                    return Err(windows::Win32::Foundation::E_ABORT.into());
                }
                service.composition = None;
            }
            if let Err(error) = composition.EndComposition(cookie) {
                let mut service = shared.borrow_mut();
                if service.generation == generation
                    && service.composition.is_none()
                    && service
                        .context
                        .as_ref()
                        .is_some_and(|live| same_object(live, &original.context))
                {
                    service.composition = Some(composition);
                }
                return Err(error);
            }
            done.set(true);
            Ok(())
        },
    );
    if let Err(error) = result {
        crate::log::write("分段结束预编辑失败", &error.to_string());
    }
    prepared.get().then_some(pair)
}

pub(super) fn commit_prepared(
    state: &Rc<RefCell<State>>,
    pair: Pair,
    frame: Rc<Frame>,
    client: u32,
) {
    let entered = Rc::new(Cell::new(false));
    let submit = |flags| {
        let (ran, shared, target, update) =
            (entered.clone(), state.clone(), pair.clone(), frame.clone());
        super::request_edit(&pair.context, client, flags, move |cookie| {
            ran.set(true);
            let (current, composing) = {
                let service = shared.borrow();
                (service.context.clone(), service.composition.is_some())
            };
            let in_place = !composing
                && current
                    .as_ref()
                    .is_some_and(|live| same_object(live, &target.context))
                && selection_range(&target.context, cookie).is_some_and(|caret| {
                    target.permits(&target.context, cookie, &caret, PairEdit::Skip)
                });
            let result = if in_place {
                super::apply_document(&shared, &target.context, &update, cookie, None)
            } else {
                target.insert_before(cookie, update.commit.as_deref().expect("prepared commit"))
            };
            if let Err(error) = &result {
                crate::log::write("更新文档失败", &error.to_string());
                if update.undo_learning {
                    let _ = super::call(&shared, &freetype_protocol::Request::UndoCommitLearning);
                }
            } else if in_place {
                super::show_window(&shared, &update);
            }
            result
        })
    };
    if submit(super::TF_ES_SYNC | super::TF_ES_READWRITE).is_err() && !entered.get() {
        if let Err(error) = submit(super::TF_ES_ASYNCDONTCARE | super::TF_ES_READWRITE) {
            if !entered.get() {
                crate::log::write("更新文档失败", &error.to_string());
                if frame.undo_learning {
                    let _ = super::call(state, &freetype_protocol::Request::UndoCommitLearning);
                }
            }
        }
    }
}

pub(super) fn closes_with(open: char, close: char, key: char) -> bool {
    key == close
        || matches!(
            (open, close, key),
            ('（', '）', ')')
                | ('【', '】', ']')
                | ('《', '》', '>')
                | ('「', '」', '}')
                | ('“', '”', '"')
                | ('「', '」', '"')
                | ('‘', '’', '\'')
        )
}

#[derive(Default)]
pub(super) struct Delivery {
    pub sent: bool,
    pub released: bool,
    /// 左移键发出前已吞掉一个右键；同一次补全只吞一次，再按的右标点是用户要输入的。
    pub absorbed: bool,
    frames: Vec<freetype_protocol::Frame>,
}

impl Delivery {
    /// 还没发出左移键，也没有排队等它的文字。
    pub fn untouched(&self) -> bool {
        !self.sent && self.frames.is_empty()
    }

    pub fn can_absorb(&self) -> bool {
        !self.absorbed && self.frames.is_empty()
    }

    pub fn defer(&mut self, frame: &freetype_protocol::Frame) -> bool {
        if frame.commit.is_none() && frame.preedit.is_empty() && self.frames.is_empty() {
            return false;
        }
        if self
            .frames
            .last()
            .is_some_and(|previous| previous.commit.is_none() && !previous.preedit.is_empty())
        {
            self.frames.pop();
        }
        self.frames.push(frame.clone());
        true
    }
}

#[derive(Clone, Copy, PartialEq, Eq)]
pub(super) enum Placement {
    Inside,
    AfterTerminal,
    Unknown,
}

pub(super) fn placement(state: &Rc<RefCell<State>>) -> Placement {
    let (target, pair, excel, client) = {
        let service = state.borrow();
        (
            service.context.clone(),
            service.pairs.last().cloned(),
            service.excel_pair,
            service.client_id,
        )
    };
    if let Some(excel) = excel {
        use super::excel::Position;
        return match target.as_ref().and_then(|context| excel.verify(context)) {
            Some(Position::Inside) => Placement::Inside,
            Some(Position::After | Position::Entering) => Placement::AfterTerminal,
            None => Placement::Unknown,
        };
    }
    let (Some(target), Some(pair)) = (target, pair) else {
        return Placement::Unknown;
    };
    if !same_object(&target, &pair.context) {
        return Placement::Unknown;
    }
    let result = Rc::new(Cell::new(Placement::Unknown));
    let (checked, context) = (result.clone(), target.clone());
    super::edit_with(
        &target,
        client,
        super::TF_ES_SYNC | super::TF_ES_READ,
        move |cookie| {
            if let Some(caret) = selection_range(&context, cookie) {
                if pair.intact(cookie) && unsafe { caret.IsEmpty(cookie)?.as_bool() } {
                    if unsafe { caret.CompareStart(cookie, &pair.right, TF_ANCHOR_START)? } == 0 {
                        checked.set(Placement::Inside);
                    } else if pair.terminal
                        && unsafe { caret.CompareStart(cookie, &pair.right, TF_ANCHOR_END)? } == 0
                    {
                        checked.set(Placement::AfterTerminal);
                    }
                }
            }
            Ok(())
        },
    );
    result.get()
}

pub(super) fn finish(state: &std::rc::Rc<std::cell::RefCell<super::State>>, same_field: bool) {
    let (delivery, context, client, anchor) = {
        let mut service = state.borrow_mut();
        service.caret_move = None;
        let delivery = std::mem::take(&mut service.pair_delivery);
        if !same_field || !delivery.sent || !service.pair_absorb_closing || !delivery.can_absorb() {
            service.excel_pair = None;
        }
        if delivery.frames.is_empty() {
            return;
        }
        (
            delivery,
            service.context.clone(),
            service.client_id,
            service.pairs.last().cloned(),
        )
    };
    let Some(context) = context else {
        return;
    };
    if same_field {
        // 由定时器或 KeyUp 排空时不在 OnKeyDown 的同步写锁保证内。
        // 让 TSF 在宿主允许时写入，不能因暂时拒绝同步锁丢掉已接管的文字。
        for frame in delivery.frames {
            super::apply(state, Some(&context), frame, false);
        }
    } else {
        let _ = super::call(state, &freetype_protocol::Request::Reset { commit: false });
        let committed: String = delivery
            .frames
            .into_iter()
            .filter_map(|frame| frame.commit)
            .collect();
        if committed.is_empty() {
            return;
        }
        let Some(anchor) = anchor.filter(|anchor| same_object(&context, &anchor.context)) else {
            crate::log::write("更新文档失败", "原输入框的成对标点位置已失效");
            return;
        };
        let result = super::request_edit(
            &context,
            client,
            super::TF_ES_ASYNCDONTCARE | super::TF_ES_READWRITE,
            move |cookie| anchor.insert_before(cookie, &committed),
        );
        if let Err(error) = result {
            crate::log::write("更新文档失败", &error.to_string());
        }
    }
}

#[test]
fn closing_key_depends_on_pair() {
    assert!(closes_with('（', '）', ')'));
    assert!(closes_with('「', '」', '"'));
    assert!(!closes_with('【', '】', ')'));
}
