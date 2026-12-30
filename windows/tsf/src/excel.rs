//! Excel 的 IMR_DOCUMENTFEED 提供正文，但实测选区和光标偏移均为零。
//! 仅在成对标点操作时向当前编辑器询问位置。不要用 IMR_RECONVERTSTRING，它会改变选区。
use super::*;
use windows::Win32::Foundation::E_ABORT;
use windows::Win32::System::LibraryLoader::{GetModuleHandleW, GetProcAddress};
use windows::Win32::UI::WindowsAndMessaging::{
    GetAncestor, GetClassNameW, GetParent, GetWindowThreadProcessId, IsWindowUnicode, GA_ROOT,
    WM_IME_CHAR,
};

// Excel SDK xlcall.h: LPenHelper(xlGetFmlaInfo, FMLAINFO*)。只取偏移，不解引用宿主的文本指针。
#[repr(C)]
#[derive(Default)]
struct FormulaInfo {
    mode: i32,
    length: i32,
    text: *const u8,
    first: i32,
    last: i32,
    caret: i32,
}

const GRID: i32 = 0;
const ENTER: i32 = 1;
const EDIT: i32 = 2;
const XL_GET_FMLA_INFO: i32 = 0x400e;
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
    fn from_info(window: HWND, info: FormulaInfo) -> Result<Self> {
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

    fn read<T>(&self, f: impl FnOnce(&[u16]) -> T) -> Result<T> {
        document_feed(self.window, |text, _, _| {
            if text.len() != self.length {
                return Err(windows::core::Error::new(
                    E_ABORT,
                    "Excel 返回的正文长度与编辑区不一致",
                ));
            }
            Ok(f(text))
        })?
        .ok_or_else(|| windows::core::Error::new(E_ABORT, "Excel 未返回编辑区正文"))
    }

    pub fn selection(&self) -> Result<Vec<u16>> {
        self.read(|text| text[self.start..self.end].to_vec())
    }

    /// Excel 的临时 TSF 文档接受写入后，文字可能仍留在临时选区。只走一个上屏通道。
    /// 换行、制表符等不能逐字投递；长选区也沿用整段替换，避免阻塞按键和填满消息队列。
    pub fn send_chars(&self, context: &ITfContext, text: &[u16]) -> Result<bool> {
        if !transitory(context)
            || !unsafe { IsWindowUnicode(self.window) }.as_bool()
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
    if let Some(edit) = TEST_EDIT.get() {
        return edit.window;
    }
    unsafe { GetFocus() }
}

pub(super) fn current(context: &ITfContext) -> Result<Option<Edit>> {
    #[cfg(test)]
    if let Some(edit) = TEST_EDIT.get() {
        return Ok(Some(edit));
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
            return Ok(Some(Edit {
                window,
                mode: GRID,
                length: 0,
                start: 0,
                end: 0,
            }));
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
        Edit::from_info(window, info).map(Some)
    }
}

#[derive(Clone, Copy)]
pub(super) struct Pair {
    pub origin: Edit,
    marks: [u16; 2],
    deadline: u64,
}

impl Pair {
    pub fn capture(context: &ITfContext, frame: &Frame) -> Result<Option<Self>> {
        // 即使不忽略连打的右标点，直接在工作表输入时也不能直接发送左箭头。
        if !frame.pair_enabled || frame.caret_back != 1 {
            return Ok(None);
        }
        let Some(origin) = current(context)? else {
            return Ok(None);
        };
        let mut units = frame.commit.as_deref().unwrap_or_default().encode_utf16();
        let (Some(open), Some(close), None) = (units.next(), units.next(), units.next()) else {
            return Ok(None);
        };
        Ok(Some(Self {
            origin,
            marks: [open, close],
            deadline: now_ms() + keys::CaretMove::TIMEOUT_MS,
        }))
    }

    pub fn send(&self, context: &ITfContext, cookie: u32) -> Result<bool> {
        // 工作表与编辑器可以共用同一份 TSF 文档，异步写锁不能把按键投到新的插入点。
        let bridge = pair::single_selection(context, cookie)?;
        if current(context)? != Some(self.origin)
            || (!transitory(context) && !unsafe { bridge.IsEmpty(cookie)? }.as_bool())
        {
            return Err(E_ABORT.into());
        }
        self.origin.send_chars(context, &self.marks)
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
        let edit = current(context).ok()??;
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
        edit.read(|text| self.position(&edit, text)).ok()?
    }
}

#[cfg(test)]
thread_local! {
    static TEST_EDIT: std::cell::Cell<Option<Edit>> = const { std::cell::Cell::new(None) };
}

#[cfg(test)]
pub(super) fn test_edit(window: HWND, length: usize, start: usize, end: usize) -> impl Drop {
    struct Reset(Option<Edit>);
    impl Drop for Reset {
        fn drop(&mut self) {
            TEST_EDIT.set(self.0);
        }
    }
    Reset(TEST_EDIT.replace(Some(Edit {
        window,
        mode: EDIT,
        length,
        start,
        end,
    })))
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
                FormulaInfo {
                    mode,
                    length: 4,
                    first,
                    last,
                    caret,
                    ..Default::default()
                }
            )
            .is_err());
        }
    }
}
