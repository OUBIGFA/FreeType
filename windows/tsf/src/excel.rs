//! Excel 的 IMR_DOCUMENTFEED 会截断正文，选区偏移也可能为零。
//! 成对标点从同一次 xlGetFmlaInfo 读取正文和位置，不向工作表索取编辑框选区。
use super::*;
use windows::Win32::Foundation::E_ABORT;
use windows::Win32::System::LibraryLoader::{GetModuleHandleW, GetProcAddress};
use windows::Win32::UI::WindowsAndMessaging::{
    GetAncestor, GetClassNameW, GetParent, GetWindowThreadProcessId, IsWindowUnicode, GA_ROOT,
    WM_IME_CHAR,
};

// Excel SDK xlcall.h: LPenHelper(xlGetFmlaInfo, FMLAINFO*)。
#[repr(C)]
#[derive(Default)]
struct FormulaInfo {
    mode: i32,
    length: i32,
    text: *const u16,
    first: i32,
    last: i32,
    caret: i32,
}

const GRID: i32 = 0;
const ENTER: i32 = 1;
const EDIT: i32 = 2;
const XL_GET_FMLA_INFO: i32 = 0x400e;
const MAX_CELL_UNITS: usize = 32_767;
const MAX_CHAR_MESSAGES: usize = 1024;

#[derive(Clone, Copy, PartialEq)]
pub(super) struct Edit {
    window: HWND,
    mode: i32,
    length: usize,
    start: usize,
    end: usize,
}

impl Edit {
    fn from_info(window: HWND, info: &FormulaInfo) -> Result<Self> {
        if !matches!(info.mode, ENTER | EDIT)
            || info.first < 0
            || info.first > info.last
            || info.last > info.length
            || !(info.first..=info.last).contains(&info.caret)
        {
            return Err(windows::core::Error::new(
                E_ABORT,
                "Excel 未提供可用的编辑位置",
            ));
        }
        if info.length as usize > MAX_CELL_UNITS
            || (info.length > 0 && (info.text.is_null() || !info.text.is_aligned()))
        {
            return Err(windows::core::Error::new(
                E_ABORT,
                "Excel 未提供有效的编辑区正文",
            ));
        }
        Ok(Self {
            window,
            mode: info.mode,
            length: info.length as usize,
            start: info.first as usize,
            end: info.last as usize,
        })
    }

    pub fn selected(&self) -> bool {
        self.start != self.end
    }

    pub fn matches_selection(&self, context: &ITfContext, expected: &[u16]) -> Result<bool> {
        Ok(current(context, |edit, text| {
            edit == *self && &text[edit.start..edit.end] == expected
        })? == Some(true))
    }

    /// 工作表和临时 TSF 文档都可能接受写入却没有更新编辑框。只走一个上屏通道。
    /// 换行、制表符等不能逐字投递；长选区也沿用整段替换，避免阻塞按键和填满消息队列。
    pub fn send_chars(&self, text: &[u16]) -> Result<bool> {
        if !unsafe { IsWindowUnicode(self.window) }.as_bool()
            || text.len() > MAX_CHAR_MESSAGES
            || text.iter().any(|&unit| unit < 0x20 || unit == 0x7f)
        {
            return Ok(false);
        }
        for &unit in text {
            if focused_window() != self.window {
                return Err(windows::core::Error::new(
                    E_ABORT,
                    "写入标点时 Excel 焦点已变化",
                ));
            }
            unsafe {
                SendMessageW(
                    self.window,
                    WM_IME_CHAR,
                    Some(WPARAM(unit as usize)),
                    Some(LPARAM(1)),
                );
            }
        }
        Ok(true)
    }
}

fn focused_window() -> HWND {
    #[cfg(test)]
    if let Some(window) = TEST_EDIT.with_borrow(|v| v.as_ref().map(|(edit, _)| edit.window)) {
        return window;
    }
    unsafe { GetFocus() }
}

fn current<T>(context: &ITfContext, read: impl FnOnce(Edit, &[u16]) -> T) -> Result<Option<T>> {
    #[cfg(test)]
    if TEST_EDIT.with_borrow(Option::is_some) {
        return Ok(TEST_EDIT.with_borrow(|v| v.as_ref().map(|(edit, text)| read(*edit, text))));
    }
    unsafe {
        let window = focused_window();
        if window.is_invalid() || GetWindowThreadProcessId(window, None) != GetCurrentThreadId() {
            return Ok(None);
        }
        let mut class = [0; 16];
        let len = GetClassNameW(window, &mut class) as usize;
        let class = &class[..len];
        let grid = class == windows::core::w!("EXCEL7").as_wide();
        if !grid
            && class != windows::core::w!("EXCEL6").as_wide()
            && class != windows::core::w!("EXCEL<").as_wide()
        {
            return Ok(None);
        }
        let Some(pen) = GetProcAddress(GetModuleHandleW(None)?, windows::core::s!("_LPenHelper"))
        else {
            return Ok(None);
        };
        // 临时视图可能仍指向工作表。只认当前线程、同一工作簿窗口内的实际编辑焦点。
        if let Some(view) = view_window(context).filter(|&view| view != window) {
            let root = GetAncestor(window, GA_ROOT);
            if !transitory(context)
                || root.is_invalid()
                || GetWindowThreadProcessId(view, None) != GetCurrentThreadId()
                || GetAncestor(view, GA_ROOT) != root
            {
                return Err(windows::core::Error::new(
                    E_ABORT,
                    "Excel 编辑窗口与输入文档不匹配",
                ));
            }
        }
        if grid {
            // 只选中了单元格。开始输入后，工作表会创建同一父窗口下的单元格编辑器。
            return Ok(Some(read(
                Edit {
                    window,
                    mode: GRID,
                    length: 0,
                    start: 0,
                    end: 0,
                },
                &[],
            )));
        }
        let query: unsafe extern "system" fn(i32, *mut FormulaInfo) -> i32 =
            std::mem::transmute(pen);
        let mut info = FormulaInfo::default();
        if query(XL_GET_FMLA_INFO, &mut info) != 0 || GetFocus() != window {
            return Err(windows::core::Error::new(
                E_ABORT,
                "无法核对 Excel 当前编辑位置",
            ));
        }
        let edit = Edit::from_info(window, &info)?;
        let text = if edit.length == 0 {
            &[]
        } else {
            // FMLAINFO.lpch 是 Excel 当前线程借出的只读 UTF-16 正文，长度为 cch。
            // 在再次调用宿主前完成比较或复制，不能把指针带入延迟执行的编辑会话。
            std::slice::from_raw_parts(info.text, edit.length)
        };
        Ok(Some(read(edit, text)))
    }
}

#[derive(Clone, Copy)]
pub(super) struct Pair {
    pub origin: Edit,
    marks: [u16; 2],
    deadline: u64,
}

impl Pair {
    pub fn capture(context: &ITfContext, frame: &Frame) -> Result<Option<(Self, Vec<u16>)>> {
        // 即使不忽略连打的右标点，直接在工作表输入时也不能直接发送左箭头。
        if !frame.pair_enabled || frame.caret_back != 1 {
            return Ok(None);
        }
        let mut units = frame.commit.as_deref().unwrap_or_default().encode_utf16();
        let (Some(open), Some(close), None) = (units.next(), units.next(), units.next()) else {
            return Ok(None);
        };
        let deadline = now_ms() + keys::CaretMove::TIMEOUT_MS;
        current(context, |origin, text| {
            // 无论包裹选区还是插入一对标点，最终长度都会增加两个单元。
            // Excel 超限时会截掉末尾，所以先确认整次写入能够完整保留。
            if origin.length + 2 > MAX_CELL_UNITS {
                return Err(windows::core::Error::new(
                    E_ABORT,
                    "添加标点后将超出 Excel 单元格长度上限",
                ));
            }
            let selection = if frame.pair_wrap_selection && origin.selected() {
                text[origin.start..origin.end].to_vec()
            } else {
                Vec::new()
            };
            Ok((
                Self {
                    origin,
                    marks: [open, close],
                    deadline,
                },
                selection,
            ))
        })?
        .transpose()
    }

    pub fn send(&self, context: &ITfContext, cookie: u32) -> Result<bool> {
        // 工作表与编辑器可以共用同一份 TSF 文档，异步写锁不能把按键投到新的插入点。
        let bridge = pair::single_selection(context, cookie)?;
        let temporary = transitory(context);
        if current(context, |edit, _| edit)? != Some(self.origin)
            || (!temporary && !unsafe { bridge.IsEmpty(cookie)? }.as_bool())
        {
            return Err(E_ABORT.into());
        }
        if temporary {
            return self.origin.send_chars(&self.marks);
        }
        Ok(false)
    }

    pub fn closes(&self, key: Key) -> bool {
        let [Some(open), Some(close)] = self.marks.map(|unit| char::from_u32(unit.into())) else {
            return false;
        };
        key.modifiers & (modifier::CTRL | modifier::ALT | modifier::SUPER | modifier::REPEAT) == 0
            && char::from_u32(key.keysym).is_some_and(|ch| pair::closes_with(open, close, ch))
    }

    fn position(&self, edit: &Edit, text: &[u16]) -> Option<Position> {
        let start = self.origin.start;
        if edit.selected()
            || edit.length != self.origin.length - (self.origin.end - start) + 2
            || text.get(start..start + 2) != Some(&self.marks)
        {
            return None;
        }
        match edit.start.checked_sub(start)? {
            1 => Some(Position::Inside),
            2 if edit.mode == ENTER => Some(Position::Entering),
            2 => Some(Position::After),
            _ => None,
        }
    }

    /// 仅同一编辑器或从工作表转入的单元格编辑器可沿用这次补全。
    pub fn verify(&self, context: &ITfContext) -> Option<Position> {
        if now_ms() > self.deadline {
            return None;
        }
        let grid = (self.origin.mode == GRID).then_some(self.origin.window);
        let (edit, position) =
            current(context, |edit, text| (edit, self.position(&edit, text))).ok()??;
        if edit.mode == GRID {
            return None;
        }
        if let Some(grid) = grid {
            unsafe {
                if GetParent(grid).ok()? != GetParent(edit.window).ok()? {
                    return None;
                }
            }
        } else if edit.window != self.origin.window {
            return None;
        }
        position
    }
}

#[cfg(test)]
thread_local! {
    static TEST_EDIT: RefCell<Option<(Edit, Vec<u16>)>> = const { RefCell::new(None) };
}

#[cfg(test)]
pub(super) fn test_edit(window: HWND, text: &str, start: usize, end: usize) -> impl Drop {
    struct Reset(Option<(Edit, Vec<u16>)>);
    impl Drop for Reset {
        fn drop(&mut self) {
            TEST_EDIT.replace(self.0.take());
        }
    }
    let units: Vec<_> = text.encode_utf16().collect();
    Reset(TEST_EDIT.replace(Some((
        Edit {
            window,
            mode: EDIT,
            length: units.len(),
            start,
            end,
        },
        units,
    ))))
}

#[derive(Debug, PartialEq)]
pub(super) enum Position {
    Entering,
    After,
    Inside,
}

#[cfg(test)]
mod tests {
    use super::*;

    fn pair(mode: i32) -> Pair {
        Pair {
            origin: Edit {
                window: HWND::default(),
                mode,
                length: 0,
                start: 0,
                end: 0,
            },
            marks: [0xff08, 0xff09],
            deadline: now_ms() + 1_000,
        }
    }

    fn edit(mode: i32, start: usize) -> Edit {
        Edit {
            window: HWND::default(),
            mode,
            length: 2,
            start,
            end: start,
        }
    }

    #[test]
    fn new_cell_pair_needs_edit_mode_before_the_left_move() {
        let pair = pair(GRID);
        assert_eq!(
            pair.position(&edit(ENTER, 2), &[0xff08, 0xff09]),
            Some(Position::Entering)
        );
    }

    #[test]
    fn existing_edit_mode_does_not_request_f2() {
        let pair = pair(EDIT);
        assert_eq!(
            pair.position(&edit(EDIT, 2), &[0xff08, 0xff09]),
            Some(Position::After)
        );
    }

    #[test]
    fn left_move_places_the_caret_inside_the_pair() {
        let pair = pair(EDIT);
        assert_eq!(
            pair.position(&edit(EDIT, 1), &[0xff08, 0xff09]),
            Some(Position::Inside)
        );
    }

    #[test]
    fn changed_marks_reject_the_saved_pair() {
        let pair = pair(EDIT);
        assert_eq!(pair.position(&edit(EDIT, 2), &[0xff08, 0x4e2d]), None);
    }

    #[test]
    fn editor_rejects_unknown_modes_and_invalid_utf16_offsets() {
        let text = [0u16; 4];
        for (mode, first, last, caret) in [
            (GRID, 0, 0, 0),
            (3, 1, 1, 1),
            (EDIT, -1, 0, 0),
            (EDIT, 2, 1, 1),
            (ENTER, 1, 5, 1),
            (EDIT, 0, 1, 2),
        ] {
            assert!(Edit::from_info(
                HWND::default(),
                &FormulaInfo {
                    mode,
                    length: 4,
                    text: text.as_ptr(),
                    first,
                    last,
                    caret,
                }
            )
            .is_err());
        }
    }

    #[test]
    fn formula_requires_a_readable_text_buffer_only_for_nonempty_edits() {
        let mut info = FormulaInfo {
            mode: EDIT,
            ..Default::default()
        };
        let window = HWND::default();
        assert!(Edit::from_info(window, &info).is_ok());
        info.length = 1;
        assert!(Edit::from_info(window, &info).is_err());
        let text = [0x4e2du16];
        info.text = text.as_ptr();
        assert!(Edit::from_info(window, &info).is_ok());
        info.length = MAX_CELL_UNITS as i32 + 1;
        assert!(Edit::from_info(window, &info).is_err());
    }
}
