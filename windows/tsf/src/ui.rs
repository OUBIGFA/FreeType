//! 候选窗：每个线程一个不抢焦点的弹出窗口，用 DirectWrite 排版、Direct2D 双缓冲画。
//!
//! - 横排：顶上是标题（工具栏、表情面板、邮箱补全的说明）和编辑区拼音（小字），下面是
//!   「1 候选 2 候选 …」和翻页箭头；竖排、列表每个候选一行；网格（展开面板、表情）按列排。
//! - 鼠标停在候选、箭头上是手形指针并有浅色底；点候选选词，点箭头翻页。
//! - 长按候选（半秒）或右键候选：菜单里能删除这个词的记忆；右键任何地方都有「打开设置」。
//! - 切换中英文等提示只显示一小块，一会儿自动收起，位置按设置放在光标的某一边。
//!
//! 颜色跟随系统的浅色 / 深色模式。字体、字号来自设置。

use std::cell::{Cell, RefCell};
use std::rc::Rc;

use freetype_protocol::{parse_hex_rgb, CandidateAction, CandidateSkin, Frame, Panel};
use windows::core::{w, Error, Result, HSTRING, PCWSTR};
use windows::Win32::Foundation::{
    GetLastError, SetLastError, COLORREF, HINSTANCE, HWND, LPARAM, LRESULT, POINT, RECT,
    WIN32_ERROR, WPARAM,
};
use windows::Win32::Graphics::Dwm::{
    DwmSetWindowAttribute, DWMWA_WINDOW_CORNER_PREFERENCE, DWMWCP_ROUND,
};
use windows::Win32::Graphics::Gdi::{
    BeginPaint, BitBlt, CreateCompatibleBitmap, CreateCompatibleDC, DeleteDC, DeleteObject,
    EndPaint, GetMonitorInfoW, InvalidateRect, MonitorFromPoint, MonitorFromWindow, SelectObject,
    UpdateWindow, HDC, MONITORINFO, MONITOR_DEFAULTTONEAREST, PAINTSTRUCT, SRCCOPY,
};
use windows::Win32::System::Registry::{RegGetValueW, HKEY_CURRENT_USER, RRF_RT_REG_DWORD};
use windows::Win32::UI::HiDpi::GetDpiForWindow;

#[path = "ui_text.rs"]
mod text;
mod theme;
use theme::*;
mod layout;
use layout::*;
mod paint;
use paint::*;
mod window_proc;
use window_proc::*;
mod candidate_window;
mod editor;
use editor::*;

use text::{BadgeIcon, Fonts, Painter, Text};
use windows::Win32::System::Threading::{GetCurrentProcessId, GetCurrentThreadId};
use windows::Win32::UI::Input::KeyboardAndMouse::{
    GetCapture, GetFocus, ReleaseCapture, SetCapture, TrackMouseEvent, TME_LEAVE, TRACKMOUSEEVENT,
};
use windows::Win32::UI::WindowsAndMessaging::{
    CallNextHookEx, CreateWindowExW, DefWindowProcW, DestroyWindow, GetAncestor, GetClassNameW,
    GetCursor, GetCursorPos, GetSystemMetrics, GetWindowLongPtrW, GetWindowRect,
    GetWindowThreadProcessId, IsWindowVisible, KillTimer, LoadCursorW, PostMessageW,
    RegisterClassExW, SetCursor, SetTimer, SetWindowLongPtrW, SetWindowPos, SetWindowsHookExW,
    ShowWindow, UnhookWindowsHookEx, CS_DROPSHADOW, CS_HREDRAW, CS_VREDRAW, GA_ROOT,
    GWLP_HWNDPARENT, GWLP_USERDATA, GWL_STYLE, HC_ACTION, HHOOK, HWND_TOPMOST, IDC_ARROW, IDC_HAND,
    IDC_IBEAM, MA_NOACTIVATE, MOUSEHOOKSTRUCT, SM_CXDRAG, SM_CYDRAG, SWP_NOACTIVATE,
    SWP_SHOWWINDOW, SW_HIDE, WH_MOUSE, WM_ACTIVATEAPP, WM_APP, WM_CAPTURECHANGED, WM_LBUTTONDOWN,
    WM_LBUTTONUP, WM_MBUTTONDOWN, WM_MOUSEACTIVATE, WM_MOUSEHWHEEL, WM_MOUSEMOVE, WM_MOUSEWHEEL,
    WM_NCDESTROY, WM_NCLBUTTONDOWN, WM_NCMBUTTONDOWN, WM_NCRBUTTONDOWN, WM_NCXBUTTONDOWN, WM_PAINT,
    WM_RBUTTONDOWN, WM_RBUTTONUP, WM_SETCURSOR, WM_TIMER, WM_XBUTTONDOWN, WNDCLASSEXW, WS_CHILD,
    WS_EX_NOACTIVATE, WS_EX_TOOLWINDOW, WS_EX_TOPMOST, WS_POPUP,
};

const CLASS_NAME: PCWSTR = w!("FreeTypeCandidateWindow");
const CANDIDATE_CONTENT_PROPERTY: PCWSTR = w!("FreeTypeCandidateContent");
const EDITOR_CLASS: PCWSTR = w!("FreeTypeSentenceEditor");
const MENU_CLASS: PCWSTR = w!("FreeTypeCandidateMenu");
const HINT_TIMER: usize = 1;
const LONG_TIMER: usize = 2;
/// 成对标点等着挪光标（等用户松开 Shift）时隔一会儿再看一次。
const CARET_TIMER: usize = 3;
const CARET_RETRY_MS: u32 = 15;
/// 发给自己的消息：回到应用的消息循环以后，叫文本服务去挪光标（见 [`set_caret_handler`]）。
const WM_CARET_TICK: u32 = WM_APP + 1;
const WM_EDITOR_UNAVAILABLE: u32 = WM_APP + 5;
pub(crate) const WM_LANGUAGE_MENU: u32 = WM_APP + 2;
pub(crate) const WM_RESTORE_KEYBOARD_OPEN: u32 = WM_APP + 3;
pub(crate) const WM_HOST_CANDIDATE_ACTION: u32 = WM_APP + 6;
const HINT_MS: u32 = 1000;
/// 上屏联想显示着没人选：过这么久自己收起（见 [`Click::Dismiss`]）。
const PREDICT_TIMER: usize = 4;
const PREDICT_MS: u32 = 6000;
/// 单次空格暂留在输入法编辑区，双击窗口结束后提交为普通空格。
const PREDICTION_SPACE_TIMER: usize = 5;
const FOCUS_NOTICE_TIMER: usize = 6;
const ENHANCEMENT_TIMER: usize = 7;
const VOICE_TIMER: usize = 8;
/// 鼠标左键在文本光标处按住到期（见 [`CandidateWindow::watch_voice_press`]）。
const VOICE_PRESS_TIMER: usize = 9;
const VOICE_PREPARE_TIMER: usize = 10;
/// 按住多久后提前准备识别进程：普通点击（约 100 毫秒）不触发。
const VOICE_PREPARE_MS: u32 = 150;
/// 语音进行中的轮询间隔：状态和音量条在 50 毫秒内跟上。
const VOICE_POLL_MS: u32 = 50;
/// 按住多久算长按。
const LONG_PRESS_MS: u32 = 500;
/// 联想显示时，本线程里点到候选窗以外（见 [`watch_outside_clicks`]）。
const WM_OUTSIDE_CLICK: u32 = WM_APP + 4;
/// 单按 Shift 还没判定完：隔这么久看一次键盘和鼠标（见 [`CandidateWindow::watch_shift`]）。
/// 人按一下键至少几十毫秒，这个间隔看得到 Shift 按着期间按过的键。
const SHIFT_TIMER: usize = 11;
const SHIFT_POLL_MS: u32 = 10;
/// 单按 Shift 判定期间，本线程里有鼠标按下或滚轮（见 [`watch_shift_mouse`]）。
const WM_SHIFT_MOUSE: u32 = WM_APP + 7;
/// 鼠标离开窗口（TrackMouseEvent）。
const WM_MOUSELEAVE: u32 = 0x02a3;

/// 候选窗上的点击（交给文本服务处理）。
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Click {
    HostCandidateAction,
    HintTimeout,
    RefreshEnhancement(u64),
    PollVoice,
    /// 文本光标处按住鼠标左键达到设定时长。
    VoicePress,
    /// 按住不动已有一会儿：提前准备识别进程，到时长时立刻开麦克风。
    VoicePrepare,
    LanguageMenu(i32, i32),
    Candidate {
        action: CandidateAction,
        revision: u64,
    },
    /// 展开固定排位子菜单，带原候选页的绘制编号。
    PinChoices {
        owner: HWND,
        index: usize,
        revision: u64,
    },
    Settings,
    /// 上屏联想一会儿没选：收起来（服务进程那边也结束联想，数字键、空格不再选词）。
    Dismiss,
    /// 双击间隔结束，请文本服务提交仍保留着的单次空格。
    PredictionSpaceTimeout,
    FocusNotice,
    /// 离开 TSF 状态通知后恢复键盘打开，避免在锁定的 compartment 内写回。
    RestoreKeyboardOpen,
    /// 单按 Shift 判定期间到点看一次键盘和鼠标。
    ShiftWatch,
    /// 单按 Shift 判定期间本线程里按了鼠标或滚了滚轮：是 Shift 组合，不切换。
    ShiftMouse,
}

thread_local! {
    /// 点击交给文本服务处理（每个线程一个文本服务）。
    static HANDLER: RefCell<Option<std::rc::Rc<dyn Fn(Click)>>> = const { RefCell::new(None) };
    /// 这个线程的右键 / 长按菜单窗口。
    static MENU: RefCell<Option<HWND>> = const { RefCell::new(None) };
    /// 文本服务挪光标的处理函数：返回 true 表示还没挪成，过一会儿再叫一次。
    static CARET_HANDLER: RefCell<Option<Box<dyn Fn() -> bool>>> = const { RefCell::new(None) };
    /// 联想显示期间装着的本线程鼠标钩子，和要通知的候选窗。
    static OUTSIDE: Cell<Option<(HHOOK, HWND)>> = const { Cell::new(None) };
    /// 鼠标长按触发语音：钩子、接收计时器的候选窗、时长。
    static VOICE_PRESS: Cell<Option<(HHOOK, HWND, u32)>> = const { Cell::new(None) };
    /// 正在计时的左键按下位置；移动超出拖动阈值或松开即作废。
    static VOICE_PRESS_AT: Cell<Option<POINT>> = const { Cell::new(None) };
    /// 单按 Shift 判定期间装着的本线程鼠标钩子，和要通知的候选窗。
    static SHIFT_MOUSE: Cell<Option<(HHOOK, HWND)>> = const { Cell::new(None) };
}

pub fn set_click_handler(handler: Option<Box<dyn Fn(Click)>>) {
    HANDLER.with(|h| *h.borrow_mut() = handler.map(std::rc::Rc::from));
}

/// 候选窗是这个线程里输入法自己的窗口，文本服务借它「回到消息循环以后再做」和定时重试
/// （[`CandidateWindow::request_caret_tick`]）。
pub fn set_caret_handler(handler: Option<Box<dyn Fn() -> bool>>) {
    CARET_HANDLER.with(|h| *h.borrow_mut() = handler);
}

#[derive(Clone, Copy)]
struct Theme {
    background: COLORREF,
    border: COLORREF,
    text: COLORREF,
    muted: COLORREF,
    hover: COLORREF,
    /// 选中候选的底色；None 是搜狗那样不画底色块，只把字换成 `accent_text`。
    accent: Option<COLORREF>,
    /// 选中候选的字（和序号）的颜色。
    accent_text: COLORREF,
    /// 切换提示（中 / 英）的字色：强调色在背景上看得清的那一档。
    emphasis: COLORREF,
}

/// 要画的东西。
#[derive(Clone, Default, PartialEq)]
struct View {
    sentence: Option<freetype_protocol::SentenceView>,
    editor_above: bool,
    title: Option<String>,
    preedit: String,
    candidates: Vec<String>,
    annotations: Vec<String>,
    badges: Vec<String>,
    labels: Vec<String>,
    cursor: Option<usize>,
    has_prev: bool,
    has_next: bool,
    hint: Option<String>,
    hint_position: String,
    font_size: u32,
    font_family: String,
    font_face: String,
    font_fallbacks: String,
    preedit_size: u32,
    lock_position: bool,
    wrap_width: i32,
    available_width: i32,
    available_height: i32,
    wrap: bool,
    /// 候选强调色，见 [`theme`]。
    candidate_style: String,
    theme_mode: String,
    candidate_skin: Option<CandidateSkin>,
    first_candidate_text: String,
    first_candidate_bg: String,
    candidate_spacing: freetype_protocol::CandidateSpacing,
    candidate_wheel: bool,
    revision: u64,
    pin_slots: Vec<Option<u8>>,
    pin_limit: u8,
    vertical: bool,
    panel: Panel,
    columns: usize,
    tool_grid_rows: usize,
    forgettable: bool,
    prediction: bool,
}

impl View {
    /// 同一批联想的高亮和发布版本不参与几何计算；工作区宽度是首次排版的结果。
    fn same_prediction_page(&self, next: &Self) -> bool {
        if !self.prediction || !next.prediction {
            return false;
        }
        let mut current = self.clone();
        current.cursor = next.cursor;
        current.revision = next.revision;
        current.wrap_width = next.wrap_width;
        current.available_width = next.available_width;
        current.available_height = next.available_height;
        current == *next
    }

    fn label(&self, i: usize) -> String {
        if self.labels.is_empty() {
            format!("{}", (i + 1) % 10)
        } else {
            self.labels.get(i).cloned().unwrap_or_default()
        }
    }
}

#[derive(Clone, Copy, PartialEq, Eq)]
enum Part {
    Sentence(usize),
    Letter(usize),
    Title,
    Preedit,
    Label(usize),
    Candidate(usize),
    Hint,
}

#[derive(Clone, Copy, PartialEq, Eq, Debug)]
enum Hover {
    Sentence(usize),
    Letter(usize),
    Item(usize),
    Arrow(bool),
}

/// 一段摆好位置的文字。
struct Piece {
    /// 墨迹占的地方（窗口坐标）。只有渲染测试用它核对文字没有越出窗口。
    #[cfg_attr(not(test), allow(dead_code))]
    ink: RECT,
    part: Part,
    text: Text,
    /// 文字的框画在哪（[`Painter::text`]）。
    at: (f32, f32),
}

impl Piece {
    fn new(part: Part, text: Text, x: f32, y: f32) -> Self {
        Self {
            ink: text.ink_at(x, y),
            part,
            text,
            at: (x, y),
        }
    }
}

/// 排好的版：每一块的位置。
#[derive(Default)]
struct Layout {
    sentence_hits: Vec<(RECT, usize)>,
    letter_hits: Vec<(RECT, usize)>,
    sentence_divider: Option<RECT>,
    sentence_caret: Option<RECT>,
    sentence_focus_raw: Vec<RECT>,
    badge_icons: Vec<(usize, BadgeIcon, RECT)>,
    width: i32,
    height: i32,
    parts: Vec<Piece>,
    /// 候选的底（点击区域）。
    items: Vec<RECT>,
    /// 竖排超出可用高度时的分页起始下标；正常未溢出时恒为 0。
    item_offset: usize,
    overflow_page_size: usize,
    has_prev_overflow: bool,
    has_next_overflow: bool,
    /// 翻页箭头（点击区域）。
    arrows: Vec<(RECT, bool, Text)>,
}

impl Layout {
    pub(super) fn item_rect(&self, index: usize) -> Option<&RECT> {
        index
            .checked_sub(self.item_offset)
            .and_then(|i| self.items.get(i))
    }
}

struct Data {
    // Windows destroys owned popups with their host; never reuse that stale HWND.
    alive: Rc<Cell<bool>>,
    view: View,
    layout: Layout,
    scale: f32,
    hovered: Option<Hover>,
    /// 松开时必须仍命中同一目标，避免内容更新或拖出后误选。
    pressed: Option<Hover>,
    /// 长按已经弹出菜单了（松开时不再选词）。
    long_fired: bool,
    // 精密滚轮可能分多条消息报告一格。
    wheel_delta: i32,
    painted_revision: u64,
    anchor: Option<RECT>,
    /// 竖排溢出时通过点击箭头或滚轮翻到的本页子页起点；视图变化时清空。
    overflow_start: Option<usize>,
}

impl Data {
    fn click(&self, action: CandidateAction) -> Click {
        Click::Candidate {
            action,
            revision: self.painted_revision,
        }
    }
}

pub struct CandidateWindow {
    hwnd: HWND,
    instance: HINSTANCE,
    alive: Rc<Cell<bool>>,
    candidate_content: Cell<bool>,
    // 辅助区拥有独立窗口与排版；不能把其尺寸加入候选窗的几何计算。
    editor: RefCell<Option<EditorWindow>>,
    // 候选窗最近一次定位用的光标；整句编辑区换边时避开它，不遮住正在输入的文字。
    placed_caret: Cell<Option<RECT>>,
    // 应用给的 owner 原样留给整句编辑区；系统记下的可能是它在别的进程里的顶层窗口。
    owner: Cell<HWND>,
}

impl CandidateWindow {
    pub fn new(instance: HINSTANCE) -> Option<Self> {
        Self::create(instance, None)
    }

    fn create(instance: HINSTANCE, owner: Option<HWND>) -> Option<Self> {
        let hwnd = popup(instance, CLASS_NAME, owner)?;
        let alive = Rc::new(Cell::new(true));
        let data = Box::new(Data {
            alive: alive.clone(),
            view: View::default(),
            layout: Layout::default(),
            scale: 1.0,
            hovered: None,
            pressed: None,
            long_fired: false,
            wheel_delta: 0,
            painted_revision: 0,
            anchor: None,
            overflow_start: None,
        });
        unsafe {
            SetWindowLongPtrW(hwnd, GWLP_USERDATA, Box::into_raw(data) as _);
        }
        MENU.with(|m| *m.borrow_mut() = popup(instance, MENU_CLASS, Some(hwnd)));
        Some(Self {
            hwnd,
            instance,
            alive,
            candidate_content: Cell::new(false),
            editor: RefCell::new(None),
            placed_caret: Cell::new(None),
            owner: Cell::new(owner.unwrap_or_default()),
        })
    }

    /// Windows shell input requires an owned popup. Reuse it across keystrokes;
    /// if the host destroyed it, recover before displaying the next candidate page.
    /// Immersive hosts (Microsoft Store) keep only owned top-level windows and
    /// reject a later owner change (ERROR_INVALID_PARAMETER): their view window is
    /// a child of a frame in another process. They accept the owner passed to
    /// CreateWindowEx, as XAML popups and Microsoft's SampleIME use it, so
    /// recreate the popup with the owner instead.
    pub fn set_owner(&mut self, owner: HWND) -> Result<()> {
        let mut owner = owner;
        if !self.alive.get() || set_popup_owner(self.hwnd, owner).is_err() {
            // A view window in another process cannot own our popup there; the
            // focus window is the host's own view (Microsoft's GetWnd fallback).
            // Keep the old popup when neither is usable.
            let focus = unsafe { GetFocus() };
            let created = Self::create(self.instance, Some(owner)).or_else(|| {
                (!focus.is_invalid() && focus != owner)
                    .then(|| Self::create(self.instance, Some(focus)))
                    .flatten()
                    .inspect(|_| owner = focus)
            });
            let Some(window) = created else {
                let error = Error::from_thread();
                let detail = format!(
                    "{}；owner {}；焦点 {}",
                    error.message(),
                    describe_window(owner),
                    describe_window(focus)
                );
                return Err(Error::new(error.code(), detail));
            };
            if self.alive.get() {
                // Its owned menu goes with it; WM_NCDESTROY marks the old window dead.
                unsafe {
                    let _ = DestroyWindow(self.hwnd);
                }
            }
            *self = window;
            self.owner.set(owner);
        } else if unsafe { GetWindowLongPtrW(self.hwnd, GWLP_HWNDPARENT) } as isize
            == owner.0 as isize
        {
            self.owner.set(owner);
        }
        // 系统只记下顶层窗口时（创建时传入的是子窗口），整句编辑区仍用创建时的 owner。
        let owner = self.owner.get();
        let mut editor = self.editor.borrow_mut();
        if editor
            .as_ref()
            .is_some_and(|e| e.alive.get() && set_popup_owner(e.hwnd, owner).is_err())
        {
            // 下次显示时按同一 owner 重建。
            *editor = None;
        }
        Ok(())
    }

    pub fn hide(&self) {
        if let Some(editor) = self.editor.borrow().as_ref() {
            editor.hide();
        }
        if !self.alive.get() {
            return;
        }
        menu::close();
        if let Some(data) = data_of(self.hwnd) {
            data.wheel_delta = 0;
            data.painted_revision = 0;
            data.anchor = None;
            data.overflow_start = None;
        }
        unsafe {
            let _ = KillTimer(Some(self.hwnd), PREDICT_TIMER);
            let _ = KillTimer(Some(self.hwnd), ENHANCEMENT_TIMER);
            let _ = KillTimer(Some(self.hwnd), VOICE_TIMER);
            let _ = ShowWindow(self.hwnd, SW_HIDE);
        }
        watch_outside_clicks(self.hwnd, false);
        // Keep our hidden timer/message window alive when the input host closes.
        self.owner.set(HWND::default());
        if let Err(error) = set_popup_owner(self.hwnd, HWND::default()) {
            crate::log::write("取消候选窗关联失败", &error.to_string());
        }
        if let Some(editor) = self.editor.borrow().as_ref().filter(|e| e.alive.get()) {
            if let Err(error) = set_popup_owner(editor.hwnd, HWND::default()) {
                crate::log::write("取消整句编辑区关联失败", &error.to_string());
            }
        }
    }

    /// UI-less hosts own drawing; keep only the page revision and model timer.
    /// Never show then hide: even one transient HWND flashes over game content.
    pub fn update_host_frame(&self, frame: &Frame) {
        self.hide();
        if let Some(data) = data_of(self.hwnd) {
            data.painted_revision = frame.page_revision;
            data.hovered = None;
            data.view.hint = frame.hint.clone();
        }
        self.poll_enhancement(frame.enhancement_pending);
        if frame.predict && !frame.candidates.is_empty() {
            unsafe {
                SetTimer(Some(self.hwnd), PREDICT_TIMER, PREDICT_MS, None);
            }
        }
        if frame.hint.is_some() {
            unsafe {
                SetTimer(Some(self.hwnd), HINT_TIMER, HINT_MS, None);
            }
        }
    }

    pub fn hwnd(&self) -> HWND {
        if self.alive.get() {
            self.hwnd
        } else {
            HWND::default()
        }
    }

    pub fn visible(&self) -> bool {
        self.alive.get() && unsafe { IsWindowVisible(self.hwnd).as_bool() }
    }

    pub fn painted_revision(&self) -> u64 {
        if !self.visible() {
            return 0;
        }
        data_of(self.hwnd).map_or(0, |data| data.painted_revision)
    }

    /// 回到应用的消息循环以后叫一次 [`set_caret_handler`] 的处理函数；它说还要等，就定时再叫。
    pub fn request_caret_tick(&self) -> bool {
        self.alive.get()
            && unsafe { PostMessageW(Some(self.hwnd), WM_CARET_TICK, WPARAM(0), LPARAM(0)).is_ok() }
    }

    /// 空格编辑区由文本服务拥有，窗口只负责投递一次超时通知。
    pub fn set_prediction_space_timeout(&self, delay_ms: Option<u32>) {
        if !self.alive.get() {
            return;
        }
        unsafe {
            match delay_ms {
                Some(ms) => {
                    SetTimer(Some(self.hwnd), PREDICTION_SPACE_TIMER, ms, None);
                }
                None => {
                    let _ = KillTimer(Some(self.hwnd), PREDICTION_SPACE_TIMER);
                }
            }
        }
    }

    /// 单按 Shift 判定期间（`on`）定时看键盘和鼠标，并盯住本线程的鼠标按下和滚轮；
    /// 判定结束就停。平时打字不开，按住 Shift 打大写字母时随即停下。
    pub fn watch_shift(&self, on: bool) {
        if !self.alive.get() {
            return;
        }
        watch_shift_mouse(self.hwnd, on);
        unsafe {
            if on {
                SetTimer(Some(self.hwnd), SHIFT_TIMER, SHIFT_POLL_MS, None);
            } else {
                let _ = KillTimer(Some(self.hwnd), SHIFT_TIMER);
            }
        }
    }

    pub fn schedule_focus_notice(&self) {
        if self.alive.get() {
            unsafe {
                SetTimer(Some(self.hwnd), FOCUS_NOTICE_TIMER, 120, None);
            }
        }
    }

    /// 按应答更新；`caret` 是编辑区（或光标）在屏幕上的位置。
    /// 增强模型还在算当前输入时，每 100 毫秒问一次结果；结果到了或输入变了就停。
    pub fn poll_enhancement(&self, pending: bool) {
        unsafe {
            if pending {
                SetTimer(Some(self.hwnd), ENHANCEMENT_TIMER, 100, None);
            } else {
                let _ = KillTimer(Some(self.hwnd), ENHANCEMENT_TIMER);
            }
        }
    }

    /// 鼠标长按触发语音：`ms` 为零时卸下钩子。只装本线程钩子，不进别的进程。
    pub fn watch_voice_press(&self, ms: u32) {
        if self.alive.get() {
            window_proc::watch_voice_press(self.hwnd, ms);
        }
    }

    /// Speech polling also runs when the application owns the candidate UI.
    pub fn poll_voice(&self, pending: bool) {
        unsafe {
            if pending {
                let _ = KillTimer(Some(self.hwnd), HINT_TIMER);
                SetTimer(Some(self.hwnd), VOICE_TIMER, VOICE_POLL_MS, None);
            } else {
                let _ = KillTimer(Some(self.hwnd), VOICE_TIMER);
            }
        }
    }
}

#[cfg(test)]
impl CandidateWindow {
    /// The status hint the window currently shows, if it is visible.
    pub(crate) fn shown_hint(&self) -> Option<String> {
        self.visible()
            .then(|| data_of(self.hwnd).and_then(|data| data.view.hint.clone()))
            .flatten()
    }
}

/// Whether this thread has the long-press mouse hook installed (tests).
#[cfg(test)]
pub(crate) fn voice_press_hooked() -> bool {
    VOICE_PRESS.with(Cell::get).is_some()
}

/// 主键（通常是左键，交换左右键后是右键）现在是否按着；读物理状态，不依赖本线程消息。
pub fn primary_button_down() -> bool {
    use windows::Win32::UI::Input::KeyboardAndMouse::GetAsyncKeyState;
    use windows::Win32::UI::WindowsAndMessaging::{GetSystemMetrics, SM_SWAPBUTTON};
    let vk = if unsafe { GetSystemMetrics(SM_SWAPBUTTON) } != 0 {
        0x02
    } else {
        0x01
    };
    let state = unsafe { GetAsyncKeyState(vk) };
    state < 0
}

/// 整句编辑区只读取普通候选窗的最终矩形；一侧空间不足就换边，两侧都不足才收起，不反向挪动候选窗。
struct EditorWindow {
    hwnd: HWND,
    alive: Rc<Cell<bool>>,
}

/// 记日志用：窗口类、是否子窗口、是否本进程；不含输入内容。
fn describe_window(hwnd: HWND) -> String {
    if hwnd.is_invalid() {
        return "无".into();
    }
    let mut class = [0u16; 128];
    let mut pid = 0;
    let (len, child) = unsafe {
        GetWindowThreadProcessId(hwnd, Some(&mut pid));
        (
            GetClassNameW(hwnd, &mut class).max(0) as usize,
            GetWindowLongPtrW(hwnd, GWL_STYLE) as u32 & WS_CHILD.0 != 0,
        )
    };
    let process = if pid == unsafe { GetCurrentProcessId() } {
        "本进程"
    } else {
        "其他进程"
    };
    let kind = if child { "子窗口" } else { "顶层窗口" };
    format!(
        "{}（{kind}，{process}）",
        String::from_utf16_lossy(&class[..len])
    )
}

impl Drop for CandidateWindow {
    fn drop(&mut self) {
        if !self.alive.get() {
            return;
        }
        menu::destroy();
        unsafe {
            let _ = DestroyWindow(self.hwnd);
        }
    }
}

/// 测试用：像鼠标一样按下、松开这一屏的第 index 个候选。
#[cfg(test)]
pub(crate) fn click_item(hwnd: HWND, index: usize, shift: bool) {
    let r = data_of(hwnd)
        .and_then(|data| data.layout.item_rect(index).copied())
        .expect("候选窗没有这一项");
    let point = LPARAM((((r.top + r.bottom) / 2) << 16 | ((r.left + r.right) / 2)) as isize);
    let keys = WPARAM(if shift {
        windows::Win32::System::SystemServices::MK_SHIFT.0 as usize
    } else {
        0
    });
    unsafe {
        windows::Win32::UI::WindowsAndMessaging::SendMessageW(
            hwnd,
            WM_LBUTTONDOWN,
            Some(keys),
            Some(point),
        );
        windows::Win32::UI::WindowsAndMessaging::SendMessageW(
            hwnd,
            WM_LBUTTONUP,
            Some(keys),
            Some(point),
        );
    }
}

/// 候选窗的菜单：不抢焦点（不然应用的编辑区会被结束），用鼠标捕获判断点在菜单外面。
mod menu;

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn hint_sits_on_the_chosen_side() {
        let caret = RECT {
            left: 100,
            top: 200,
            right: 102,
            bottom: 220,
        };
        assert_eq!(hint_origin("bottom-right", caret, 30, 30, 4), (106, 224));
        assert_eq!(hint_origin("top-left", caret, 30, 30, 4), (66, 166));
        assert_eq!(hint_origin("bottom", caret, 30, 30, 4), (85, 224));
        assert_eq!(
            hint_origin("bogus", caret, 30, 30, 4),
            (106, 224),
            "不认识的写法放右下"
        );
    }

    #[test]
    fn sentence_editor_switches_sides_when_the_chosen_one_is_short() {
        let work = rect(0, 0, 1000, 1000);
        let caret = rect(100, 900, 2, 20);
        // 横排候选窗放在光标下方，下面只剩 20 像素。
        let candidate = rect(100, 924, 400, 56);
        assert_eq!(
            editor_y(candidate, Some(caret), 80, 6, work, false),
            Some(814)
        );
        assert_eq!(
            editor_y(candidate, Some(caret), 80, 6, work, true),
            Some(814),
            "上方同样避开光标所在的行"
        );
        // 下方空间够时保持原有位置。
        let candidate = rect(100, 324, 400, 56);
        let caret = rect(100, 300, 2, 20);
        assert_eq!(
            editor_y(candidate, Some(caret), 80, 6, work, false),
            Some(386)
        );
        assert_eq!(
            editor_y(candidate, Some(caret), 80, 6, work, true),
            Some(214)
        );
        // 候选窗翻到光标上方时，下方编辑区排在光标之下。
        let candidate = rect(100, 600, 200, 296);
        let caret = rect(100, 900, 2, 20);
        assert_eq!(
            editor_y(candidate, Some(caret), 60, 6, work, false),
            Some(926)
        );
        assert_eq!(
            editor_y(candidate, Some(caret), 80, 6, work, false),
            Some(514)
        );
        assert_eq!(
            editor_y(candidate, Some(caret), 700, 6, work, false),
            None,
            "两侧都放不下时收起"
        );
        assert_eq!(
            editor_y(candidate, None, 80, 6, work, false),
            Some(902),
            "没有光标时只按候选窗计算"
        );
    }

    #[test]
    fn labels_default_to_numbers() {
        let view = View {
            candidates: vec!["a".into(), "b".into()],
            ..View::default()
        };
        assert_eq!(view.label(1), "2");
        assert_eq!(view.label(9), "0", "第 10 个候选标出实际选择键");
        let view = View {
            labels: vec!["".into(), "3".into()],
            ..view
        };
        assert_eq!(view.label(0), "");
        assert_eq!(view.label(1), "3");
    }
}

#[cfg(test)]
#[path = "ui_render_tests.rs"]
pub(crate) mod render_tests;
