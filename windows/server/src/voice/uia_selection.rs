//! Windows UI Automation（UIA）选区读取兜底。
//!
//! 复用开源社区成熟的 `uiautomation` 0.25.3（`leexgone/uiautomation-rs`，Apache-2.0）。
//! 优先由 TSF 原生读取并原地替换选区（复用 Google Mozc BSD-3-Clause 思路）；
//! 仅当宿主未通过 TSF / `IMR_DOCUMENTFEED` 暴露选区时，在后台线程尝试通过 UIA
//! `TextPattern` 读取当前焦点控件的选中文本。

use uiautomation::{patterns::UITextPattern, types::ControlType, UIAutomation};

const MAX_SELECTION_CHARS: usize = 16_000;

/// 通过 Windows UI Automation 读取当前焦点元素的非敏感选中文本。
/// 若控件为密码框、无选区或不支持 `TextPattern`，返回 `None`。
pub fn read_focused_selection() -> Option<String> {
    let automation = UIAutomation::new().ok()?;
    let focused = automation.get_focused_element().ok()?;
    if focused.is_password().unwrap_or(false) {
        return None;
    }
    // 排除明显不是文本编辑区的控件类型，避免读取无关界面文本。
    if matches!(
        focused.get_control_type().ok(),
        Some(ControlType::Button | ControlType::MenuItem | ControlType::TabItem)
    ) {
        return None;
    }
    let pattern: UITextPattern = focused.get_pattern().ok()?;
    let ranges = pattern.get_selection().ok()?;
    let first = ranges.first()?;
    let text = first.get_text(MAX_SELECTION_CHARS as i32).ok()?;
    if text.trim().is_empty() {
        None
    } else {
        Some(text)
    }
}
