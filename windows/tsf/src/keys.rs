//! Windows 虚拟键 → 服务进程的平台无关键码。

use freetype_protocol::{keysym, modifier, Key};

/// 不靠键盘布局就能翻的键：功能键、方向键、小键盘。可见字符返回 None（交给 ToUnicode）。
pub fn named_keysym(vk: u16) -> Option<u32> {
    Some(match vk {
        0x08 => keysym::BACKSPACE,
        0x09 => keysym::TAB,
        0x0d => keysym::RETURN,
        0x1b => keysym::ESCAPE,
        0x20 => 0x20,
        0x21 => keysym::PAGE_UP,
        0x22 => keysym::PAGE_DOWN,
        0x23 => keysym::END,
        0x24 => keysym::HOME,
        0x25 => keysym::LEFT,
        0x26 => keysym::UP,
        0x27 => keysym::RIGHT,
        0x28 => keysym::DOWN,
        0x2e => keysym::DELETE,
        0x60..=0x69 => keysym::KP_0 + u32::from(vk - 0x60),
        0x6a => keysym::KP_MULTIPLY,
        0x6b => keysym::KP_ADD,
        0x6d => keysym::KP_SUBTRACT,
        0x6e => keysym::KP_DECIMAL,
        0x6f => keysym::KP_DIVIDE,
        0x70..=0x7b => keysym::F1 + u32::from(vk - 0x70),
        _ => return None,
    })
}

/// 修饰键本身（只记状态，不当按键发给服务进程）。
pub fn is_modifier(vk: u16) -> bool {
    matches!(
        vk,
        0x10 | 0x11 | 0x12 | 0x14 | 0x5b | 0x5c | 0x90 | 0xa0..=0xa5
    )
}

pub const VK_SHIFT: u16 = 0x10;
pub const VK_CAPITAL: u16 = 0x14;

/// GetKeyState 的结果翻成修饰键位掩码。`state(vk)` 返回 GetKeyState(vk)。
pub fn modifiers(state: impl Fn(u16) -> i16) -> u32 {
    let down = |vk| state(vk) < 0;
    let toggled = |vk| state(vk) & 1 != 0;
    let mut m = 0;
    if down(0x10) {
        m |= modifier::SHIFT;
    }
    if down(0x11) {
        m |= modifier::CTRL;
    }
    if down(0x12) {
        m |= modifier::ALT;
    }
    if down(0x5b) || down(0x5c) {
        m |= modifier::SUPER;
    }
    if toggled(0x14) {
        m |= modifier::CAPS;
    }
    if toggled(0x90) {
        m |= modifier::NUMLOCK;
    }
    m
}

/// 是不是 Ctrl+空格（不带 Shift、Alt、Win）。Windows 也把它当作简体中文的输入法开关键。
pub fn is_ctrl_space(key: &Key) -> bool {
    key.keysym == 0x20
        && key.modifiers & (modifier::SHIFT | modifier::CTRL | modifier::ALT | modifier::SUPER)
            == modifier::CTRL
}

/// ToUnicode 给出的字符：只收可见 ASCII（别的字符原样交给应用）。
pub fn char_keysym(c: char) -> Option<u32> {
    c.is_ascii_graphic().then_some(c as u32)
}

/// Shortcut recording uses Windows virtual keys. Keep their unshifted identity
/// with Ctrl/Alt: Ctrl+Shift+1 is the 1 key, not an exclamation-mark binding.
/// Ordinary text still goes through ToUnicode and the active keyboard layout.
pub fn shortcut_keysym(vk: u16) -> Option<u32> {
    Some(match vk {
        0x30..=0x39 => u32::from(vk),
        0x41..=0x5a => u32::from(vk + 32),
        0xba => ';' as u32,
        0xbb => '=' as u32,
        0xbc => ',' as u32,
        0xbd => '-' as u32,
        0xbe => '.' as u32,
        0xbf => '/' as u32,
        0xc0 => '`' as u32,
        0xdb => '[' as u32,
        0xdc => '\\' as u32,
        0xdd => ']' as u32,
        0xde => '\'' as u32,
        _ => return None,
    })
}

/// 键码对应的虚拟键（[`named_keysym`]、[`shortcut_keysym`] 的反查），用来读物理按键状态。
pub fn virtual_key(keysym: u32) -> Option<u16> {
    (0x08u16..0xff).find(|&vk| named_keysym(vk).or_else(|| shortcut_keysym(vk)) == Some(keysym))
}

/// 按下、松开 Shift 那一刻的情况。
///
/// 和常见输入法一样：Shift 按下到松开之间没有按别的键就切换，按多久都算。
/// 和 Ctrl、Alt、Win 一起按（Ctrl+Shift 是切换输入语言）不算；按键回调收不到的组合
/// 由 [`other_input_held`] 在 Shift 按着期间认出。
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct Moment {
    /// Ctrl、Alt、Win 有没有按着。
    pub other_modifiers: bool,
}

/// 左边还是右边的 Shift。
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Side {
    Left,
    Right,
}

impl Side {
    pub fn name(self) -> &'static str {
        match self {
            Side::Left => "left",
            Side::Right => "right",
        }
    }
}

/// 认单按 Shift。
///
/// 系统对同一次按下、松开可能问几遍（先 OnTestKey*、再 OnKey*；浏览器内核的程序空闲时
/// 还会先看一眼消息再取走，多问一遍）。所以按下可以重复报，松开只有第一次报到时算数。
#[derive(Default)]
pub struct ShiftTap {
    /// Shift 按下了，之后还没按过别的键；记着按下那一刻已残留按下的非修饰键。
    down: Option<KeyMask>,
}

impl ShiftTap {
    /// 有键按下（`repeat`：按住不放的自动重复）。
    /// 本次新开启一段单按判定时返回 true。
    pub fn key_down(&mut self, vk: u16, at: Moment, repeat: bool) -> bool {
        if is_shift(vk) {
            if repeat || self.down.is_some() {
                return false;
            }
            if !at.other_modifiers {
                self.down = Some(KeyMask::default());
                return true;
            }
            return false;
        }
        if is_ignored_keydown(vk) {
            return false;
        }
        self.down = None;
        false
    }

    /// 记录本次按下开始时已处于按下态的非修饰键基线（不豁免修饰键与鼠标主按键）。
    pub fn set_baseline(&mut self, baseline: KeyMask) {
        if let Some(current) = self.down.as_mut() {
            *current = baseline;
        }
    }

    pub fn baseline(&self) -> Option<KeyMask> {
        self.down
    }

    /// 有键松开：是一次干净的单按 Shift 返回 true。同一次松开再报，返回 false。
    pub fn key_up(&mut self, vk: u16, at: Moment) -> bool {
        if !is_shift(vk) {
            return false;
        }
        match self.down.take() {
            Some(_) => !at.other_modifiers,
            None => false,
        }
    }

    pub fn cancel(&mut self) {
        self.down = None;
    }

    /// Shift 按下以后还没按过别的键：松开时会切换。
    pub fn pending(&self) -> bool {
        self.down.is_some()
    }
}

fn is_shift(vk: u16) -> bool {
    matches!(vk, 0x10 | 0xa0 | 0xa1)
}

fn is_ctrl(vk: u16) -> bool {
    matches!(vk, 0x11 | 0xa2 | 0xa3)
}

fn is_ignored_keydown(vk: u16) -> bool {
    matches!(vk, 0x00 | 0xe5 | 0xff)
}

pub fn is_shift_held(down: impl Fn(u16) -> bool) -> bool {
    down(0x10) || down(0xa0) || down(0xa1)
}

pub fn is_ctrl_held(down: impl Fn(u16) -> bool) -> bool {
    down(0x11) || down(0xa2) || down(0xa3)
}

/// 认单按 Ctrl（仅用于开启「左右 Ctrl 选词」时在有候选期间选第 2、3 项）。
#[derive(Default)]
pub struct CtrlTap {
    down: Option<KeyMask>,
}

impl CtrlTap {
    pub fn key_down(&mut self, vk: u16, at: Moment, repeat: bool) -> bool {
        if is_ctrl(vk) {
            if repeat || self.down.is_some() {
                return false;
            }
            if !at.other_modifiers {
                self.down = Some(KeyMask::default());
                return true;
            }
            return false;
        }
        if is_ignored_keydown(vk) {
            return false;
        }
        self.down = None;
        false
    }

    pub fn set_baseline(&mut self, baseline: KeyMask) {
        if let Some(current) = self.down.as_mut() {
            *current = baseline;
        }
    }

    pub fn baseline(&self) -> Option<KeyMask> {
        self.down
    }

    pub fn key_up(&mut self, vk: u16, at: Moment) -> bool {
        if !is_ctrl(vk) {
            return false;
        }
        match self.down.take() {
            Some(_) => !at.other_modifiers,
            None => false,
        }
    }

    pub fn cancel(&mut self) {
        self.down = None;
    }

    pub fn pending(&self) -> bool {
        self.down.is_some()
    }
}

/// 256 个虚拟键的位掩码，用于记录按下 Shift/Ctrl 那一刻系统异步按键表里已残留按下的非修饰键。
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct KeyMask([u64; 4]);

impl KeyMask {
    pub fn contains(&self, vk: u16) -> bool {
        if vk >= 256 {
            return false;
        }
        let idx = usize::from(vk >> 6);
        let bit = 1u64 << (vk & 63);
        self.0[idx] & bit != 0
    }

    fn insert(&mut self, vk: u16) {
        if vk < 256 {
            let idx = usize::from(vk >> 6);
            let bit = 1u64 << (vk & 63);
            self.0[idx] |= bit;
        }
    }

    /// 仅记录按下前已经处于按下态的非修饰/非鼠标主按键组合虚拟键。
    /// Ctrl/Alt/Win/Shift 与鼠标左右键永不进入基线：先按修饰键或拖选再按 Shift 仍视为组合键。
    pub fn capture_non_always(down: impl Fn(u16) -> bool) -> Self {
        let mut mask = Self::default();
        for vk in 0x01u16..0xff {
            if is_combo_vk(vk) && !is_always_combo_vk(vk) && down(vk) {
                mask.insert(vk);
            }
        }
        mask
    }
}

/// 属于真实键盘或鼠标组合输入的虚拟键。
/// 排除未分配/保留位、IME 内部码、OEM 专有码、手柄键、睡眠与媒体/音量/浏览器键、
/// `VK_CANCEL`、`VK_PROCESSKEY`、`VK_PACKET`，避免外设驱动或系统虚键误取消单按判定。
fn is_combo_vk(vk: u16) -> bool {
    matches!(
        vk,
        0x01 | 0x02 | 0x04..=0x06
            | 0x08 | 0x09 | 0x0c | 0x0d
            | 0x10..=0x14
            | 0x1b
            | 0x20..=0x2e
            | 0x30..=0x39
            | 0x41..=0x5d
            | 0x60..=0x87
            | 0x90 | 0x91
            | 0xa0..=0xa5
            | 0xba..=0xc0
            | 0xdb..=0xdf
            | 0xe2
    )
}

/// 永不由基线豁免的虚拟键：修饰键与鼠标左右主按键。
fn is_always_combo_vk(vk: u16) -> bool {
    matches!(
        vk,
        0x01 | 0x02 | 0x10 | 0x11 | 0x12 | 0x5b | 0x5c | 0xa0..=0xa5
    )
}

fn other_input_held_except(
    down: impl Fn(u16) -> bool,
    ignore: fn(u16) -> bool,
    baseline: KeyMask,
) -> bool {
    (0x01u16..0xff).any(|vk| {
        is_combo_vk(vk)
            && !ignore(vk)
            && (is_always_combo_vk(vk) || !baseline.contains(vk))
            && down(vk)
    })
}

/// Shift 以外还有没有别的键或鼠标键按着（`down` 报告虚拟键此刻是否按着）。
///
/// 按键回调认不全 Shift 组合键：系统的「输入语言」热键（如 Ctrl+Shift）和输入法热键
/// （如 Shift+空格）在文本服务之前吃掉按键，Shift+点击、点到别的窗口也不经过按键回调。
/// 系统的按键状态表照样记着这些键，Shift 按着期间看它就能认出来。
pub fn other_input_held(down: impl Fn(u16) -> bool) -> bool {
    other_input_held_since(down, KeyMask::default())
}

/// 相对按下 Shift 时的基线，是否有其它真实键或鼠标键处于组合按下态。
pub fn other_input_held_since(down: impl Fn(u16) -> bool, baseline: KeyMask) -> bool {
    other_input_held_except(down, is_shift, baseline)
}

/// Ctrl 以外还有没有别的键或鼠标键按着（判定单按 Ctrl 选词用）。
pub fn other_input_held_except_ctrl(down: impl Fn(u16) -> bool) -> bool {
    other_input_held_except_ctrl_since(down, KeyMask::default())
}

/// 相对按下 Ctrl 时的基线，是否有其它真实键或鼠标键处于组合按下态。
pub fn other_input_held_except_ctrl_since(down: impl Fn(u16) -> bool, baseline: KeyMask) -> bool {
    other_input_held_except(down, is_ctrl, baseline)
}

/// 哪边的 Ctrl：虚拟键分得出就用它，分不出（0x11）看 lParam 扩展键位（第 24 位，右 Ctrl 为 true）。
pub fn ctrl_side(vk: u16, extended: bool) -> Side {
    match vk {
        0xa3 => Side::Right,
        0xa2 => Side::Left,
        _ if extended => Side::Right,
        _ => Side::Left,
    }
}

/// 哪边的 Shift：虚拟键分得出就用它，分不出（0x10）看扫描码（右 Shift 是 0x36）。
pub fn shift_side(vk: u16, scan: u32) -> Side {
    match vk {
        0xa1 => Side::Right,
        0xa0 => Side::Left,
        _ if scan == 0x36 => Side::Right,
        _ => Side::Left,
    }
}

/// FreeType 自己发给应用的键（成对标点后的 ←）带这个记号（`dwExtraInfo`）。按键回调认出来
/// 就直接放行：不当成用户按的键发给服务进程，也不影响单按 Shift 的判定。
pub const OWN_INPUT_TAG: usize = 0x4654_5950;
pub const CARET_END_TAG: usize = OWN_INPUT_TAG + 1;

/// 成对标点上屏以后，等着把光标挪到两半中间的这一次。
///
/// 不在上屏的当时发 ←，而是回到应用的消息循环以后再发：
/// - 应用这时已经把字落好了，← 不会抢在上屏前面；
/// - （、《、“ 是按着 Shift 打的，Shift 按着时应用把 ← 当成 Shift+←（选中右半边），
///   Ctrl+← 是跳一个词、Win+← 是把窗口贴到左边。所以等用户松开这些键再发。
///
/// 换输入框、导航或等待超时会取消本次移动；普通输入等待宿主收到左移键再写文档。
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct CaretMove {
    steps: usize,
    /// 过了这个时刻（毫秒）就作废。
    deadline: u64,
}

/// 现在该拿 [`CaretMove`] 怎么办。
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum CaretStep {
    /// 修饰键还按着：过一会儿再看。
    Wait,
    /// 发这么多下 ←。
    Send(usize),
    /// 作废。
    Drop,
}

impl CaretMove {
    /// 最多等多久（按住 Shift 不放的人，过后光标已经不在原处了）。
    pub const TIMEOUT_MS: u64 = 2000;
    /// 一次最多挪几下。
    const MAX_STEPS: usize = 4;

    pub fn new(steps: usize, now: u64) -> Self {
        Self {
            steps: steps.min(Self::MAX_STEPS),
            deadline: now + Self::TIMEOUT_MS,
        }
    }

    /// `focused`：这个线程还有输入焦点；`modifiers_held`：Shift、Ctrl、Alt、Win 有按着的。
    pub fn step(&self, now: u64, focused: bool, modifiers_held: bool) -> CaretStep {
        if !focused || now > self.deadline {
            CaretStep::Drop
        } else if modifiers_held {
            CaretStep::Wait
        } else {
            CaretStep::Send(self.steps)
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn shift_tap_survives_repeated_queries() {
        // 浏览器内核的程序对同一次按键会多问几遍（OnTestKeyDown / OnTestKeyUp 重复调用）
        let mut tap = ShiftTap::default();
        tap.key_down(0x10, PLAIN, false);
        tap.key_down(0x10, PLAIN, false);
        assert!(tap.key_up(0x10, PLAIN), "第一次问到松开就切换");
        assert!(!tap.key_up(0x10, PLAIN), "同一次松开再问：不再切换");
        assert!(!tap.key_up(0x10, PLAIN));
        tap.key_down(0x10, PLAIN, false);
        assert!(tap.key_up(0x10, PLAIN), "下一次单按照常切换");
    }

    #[test]
    fn two_clean_shift_taps_preserve_the_mode_and_following_shortcut_is_not_an_extra_toggle() {
        let mut tap = ShiftTap::default();
        let mut chinese = true;
        for _ in 0..2 {
            tap.key_down(VK_SHIFT, PLAIN, false);
            tap.key_down(VK_SHIFT, PLAIN, false);
            if tap.key_up(VK_SHIFT, PLAIN) {
                chinese = !chinese;
            }
            assert!(!tap.key_up(VK_SHIFT, PLAIN));
        }
        assert!(chinese, "双击 Shift 后模式回到原状态，宿主仍收到两次按键");
        tap.key_down(VK_SHIFT, PLAIN, false);
        tap.key_down(0x41, PLAIN, false);
        assert!(
            !tap.key_up(VK_SHIFT, PLAIN),
            "Shift 组合键不再触发一次模式切换"
        );
    }

    #[test]
    fn caret_move_waits_for_modifiers() {
        let pending = CaretMove::new(1, 1000);
        assert_eq!(
            pending.step(1000, true, true),
            CaretStep::Wait,
            "Shift 还按着：等"
        );
        assert_eq!(
            pending.step(1100, true, false),
            CaretStep::Send(1),
            "松手了：发 ←"
        );
        assert_eq!(
            pending.step(1100, false, false),
            CaretStep::Drop,
            "焦点换走了：不发"
        );
        assert_eq!(
            pending.step(1000 + CaretMove::TIMEOUT_MS, true, true),
            CaretStep::Wait
        );
        assert_eq!(
            pending.step(1001 + CaretMove::TIMEOUT_MS, true, false),
            CaretStep::Drop,
            "等太久：作废"
        );
        assert_eq!(
            CaretMove::new(99, 0).step(0, true, false),
            CaretStep::Send(4),
            "一次最多挪 4 下"
        );
    }

    #[test]
    fn named_keys() {
        assert_eq!(named_keysym(0x08), Some(keysym::BACKSPACE));
        assert_eq!(named_keysym(0x63), Some(keysym::KP_0 + 3));
        assert_eq!(named_keysym(0x41), None, "字母交给 ToUnicode");
    }

    #[test]
    fn modifier_mask() {
        let m = modifiers(|vk| match vk {
            0x10 => -128,
            0x14 => 1,
            _ => 0,
        });
        assert_eq!(m, modifier::SHIFT | modifier::CAPS);
    }

    #[test]
    fn ctrl_space_needs_ctrl_only() {
        let key = |modifiers| Key {
            keysym: 0x20,
            modifiers,
            ..Key::default()
        };
        assert!(is_ctrl_space(&key(modifier::CTRL)));
        assert!(
            is_ctrl_space(&key(modifier::CTRL | modifier::CAPS)),
            "大写锁定不影响"
        );
        assert!(!is_ctrl_space(&key(0)));
        assert!(!is_ctrl_space(&key(modifier::CTRL | modifier::SHIFT)));
        assert!(!is_ctrl_space(&Key {
            keysym: 'a' as u32,
            modifiers: modifier::CTRL,
            ..Key::default()
        }));
    }

    const PLAIN: Moment = Moment {
        other_modifiers: false,
    };
    const CTRL: Moment = Moment {
        other_modifiers: true,
    };

    #[test]
    fn shift_tap_rules() {
        let mut tap = ShiftTap::default();
        tap.key_down(0x10, PLAIN, false);
        tap.key_down(0x10, PLAIN, true);
        assert!(tap.key_up(0x10, PLAIN), "干净的单按，按住久了自动重复也算");
        tap.key_down(0x10, PLAIN, false);
        tap.key_down(0x41, PLAIN, false);
        assert!(!tap.key_up(0x10, PLAIN), "中间按了 A：是 Shift+A");
        assert!(!tap.key_up(0x10, PLAIN), "没按下过");
    }

    #[test]
    fn shift_with_ctrl_alt_win_is_not_a_tap() {
        let mut tap = ShiftTap::default();
        tap.key_down(0x10, CTRL, false);
        assert!(!tap.key_up(0x10, PLAIN), "Ctrl 先按着：Ctrl+Shift");
        tap.key_down(0x10, PLAIN, false);
        assert!(!tap.key_up(0x10, CTRL), "松开前按了 Ctrl");
    }

    #[test]
    fn other_keys_and_mouse_buttons_make_a_shift_combination() {
        let held = |keys: &[u16]| other_input_held(|vk| keys.contains(&vk));
        assert!(!held(&[]));
        assert!(!held(&[0x10, 0xa0, 0xa1]), "只按着左右 Shift");
        assert!(!held(&[0x10, 0xe5, 0xe7]), "软件发的记号不是按键");
        // 未分配/保留、IME 内部、媒体音量、手柄与 OEM 虚键不算 Shift 组合
        for ignored in [
            0x03, 0x07, 0x15, 0x19, 0x5f, 0x88, 0x92, 0xad, 0xb3, 0xc3, 0xe8, 0xfc, 0xfe,
        ] {
            assert!(
                !held(&[0x10, ignored]),
                "非组合虚键 {ignored:#x} 不应误取消单按 Shift"
            );
        }
        // Ctrl、左 Ctrl、Alt、Win、空格、字母、鼠标左右键和侧键
        for other in [0x11, 0xa2, 0x12, 0x5b, 0x20, 0x41, 0x01, 0x02, 0x05] {
            assert!(held(&[0xa0, other]), "Shift 和 {other:#x} 一起按着");
        }
    }

    #[test]
    fn stuck_non_modifier_keys_in_baseline_do_not_break_shift_or_ctrl_tap() {
        // 鼠标侧键、F13、ScrollLock 或游戏漏发 key-up 残留的普通键已在按下前处于按下态
        let stuck = |vk: u16| matches!(vk, 0x05 | 0x7c | 0x91 | 0x20 | 0x57);
        let baseline = KeyMask::capture_non_always(stuck);
        assert!(!other_input_held_since(
            |vk| matches!(vk, 0x10 | 0xa0) || stuck(vk),
            baseline
        ));
        assert!(!other_input_held_except_ctrl_since(
            |vk| matches!(vk, 0x11 | 0xa2) || stuck(vk),
            baseline
        ));
        // 在此基础上新按下其它组合键（如 A、鼠标右键、Ctrl）仍能识别为组合
        for added in [0x41, 0x01, 0x02, 0x11, 0x12, 0x5b, 0x06] {
            assert!(
                other_input_held_since(
                    |vk| matches!(vk, 0x10 | 0xa0) || stuck(vk) || vk == added,
                    baseline
                ),
                "基线外新增 {added:#x} 仍应取消单按 Shift"
            );
        }
        // 修饰键和鼠标左右主按键不会被基线豁免
        for always in [0x01, 0x02, 0x11, 0xa2, 0x12, 0x5b] {
            let bad_baseline = KeyMask::capture_non_always(|vk| vk == always);
            assert!(
                other_input_held_since(
                    |vk| matches!(vk, 0x10 | 0xa0) || vk == always,
                    bad_baseline
                ),
                "修饰键或鼠标主按键 {always:#x} 不应被基线豁免"
            );
        }
        // 虚拟哨兵键码不会打断正在判定的单按
        let mut tap = ShiftTap::default();
        assert!(tap.key_down(0x10, PLAIN, false));
        assert!(!tap.key_down(0xe5, PLAIN, false));
        assert!(!tap.key_down(0xff, PLAIN, false));
        assert!(tap.key_up(0x10, PLAIN));
    }

    #[test]
    fn shift_sides() {
        assert_eq!(shift_side(0x10, 0x36), Side::Right);
        assert_eq!(shift_side(0x10, 0x2a), Side::Left);
        assert_eq!(shift_side(0xa1, 0), Side::Right);
        assert_eq!(Side::Left.name(), "left");
    }

    #[test]
    fn ctrl_tap_and_sides() {
        let mut tap = CtrlTap::default();
        tap.key_down(0x11, PLAIN, false);
        assert!(tap.key_up(0x11, PLAIN));
        tap.key_down(0x11, PLAIN, false);
        tap.key_down(0x43, PLAIN, false);
        assert!(!tap.key_up(0x11, PLAIN));
        tap.key_down(0x11, CTRL, false);
        assert!(!tap.key_up(0x11, PLAIN));
        assert_eq!(ctrl_side(0x11, true), Side::Right);
        assert_eq!(ctrl_side(0x11, false), Side::Left);
        assert_eq!(ctrl_side(0xa3, false), Side::Right);
        assert_eq!(ctrl_side(0xa2, true), Side::Left);
        assert!(!other_input_held_except_ctrl(|vk| matches!(
            vk,
            0x11 | 0xa2
        )));
        assert!(other_input_held_except_ctrl(|vk| matches!(vk, 0x11 | 0x43)));
    }

    #[test]
    fn visible_ascii_only() {
        assert_eq!(char_keysym('a'), Some('a' as u32));
        assert_eq!(char_keysym(' '), None);
        assert_eq!(char_keysym('é'), None);
    }
}
