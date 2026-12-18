//! 绘制候选窗与命中测试。
use super::*;

pub(super) fn paint(hwnd: HWND, data: &mut Data) {
    unsafe {
        let mut ps = PAINTSTRUCT::default();
        let target = BeginPaint(hwnd, &mut ps);
        let (w, h) = (data.layout.width, data.layout.height);
        let hdc = CreateCompatibleDC(Some(target));
        let bitmap = CreateCompatibleBitmap(target, w, h);
        let old_bitmap = SelectObject(hdc, bitmap.into());
        match draw(hdc, data) {
            Ok(()) if BitBlt(target, 0, 0, w, h, Some(hdc), 0, 0, SRCCOPY).is_ok() => {
                data.painted_revision = data.view.revision;
            }
            Ok(()) => data.painted_revision = 0,
            Err(error) => {
                data.painted_revision = 0;
                crate::log::write("候选窗绘制失败", &error.to_string());
            }
        }
        SelectObject(hdc, old_bitmap);
        let _ = DeleteObject(bitmap.into());
        let _ = DeleteDC(hdc);
        let _ = EndPaint(hwnd, &ps);
    }
}

/// 窗口和离屏回归使用同一条绘制路径，验证实际字体与表情，不用近似预览代替候选窗。
pub(super) fn draw(hdc: HDC, data: &Data) -> Result<()> {
    let (w, h) = (data.layout.width, data.layout.height);
    let t = theme(
        &data.view.candidate_style,
        data.view.candidate_skin.as_ref(),
        &data.view.theme_mode,
    );
    let painter = Painter::new(hdc, &rect(0, 0, w, h), t.background)?;
    painter.border(&rect(0, 0, w, h), t.border);
    let radius = 4.0 * data.scale;
    let is_light = is_light_color(t.background);
    let focused_span = data
        .view
        .sentence
        .as_ref()
        .and_then(|s| s.blocks.iter().find(|b| b.focused).map(|b| (b.from, b.to)));
    if let Some(sentence) = &data.view.sentence {
        let stroke = (1.0 * data.scale).max(1.0);
        for (i, (area, to)) in data.layout.sentence_hits.iter().enumerate() {
            let block = sentence.blocks.get(i);
            let hovered = data.hovered == Some(Hover::Sentence(*to));
            let (fill, border, _) = sentence_block_style(&t, block, hovered);
            if let Some(fill) = fill {
                painter.fill_round(area, fill, radius);
            }
            if let Some(border) = border {
                painter.stroke_round(area, border, radius, stroke);
            }
        }
        let raw_focus_fill =
            blend_rgb(t.background, t.emphasis, if is_light { 0.10 } else { 0.16 });
        for r in &data.layout.sentence_focus_raw {
            painter.fill_round(r, raw_focus_fill, 2.5 * data.scale);
        }
        if let Some(Hover::Letter(at)) = data.hovered {
            if let Some((r, _)) = data
                .layout
                .letter_hits
                .iter()
                .find(|(_, hit_at)| *hit_at == at)
            {
                painter.fill_round(r, t.hover, 2.0 * data.scale);
            }
        }
        if let Some(caret) = &data.layout.sentence_caret {
            painter.fill_rect(caret, t.emphasis);
        }
        if let Some(div) = &data.layout.sentence_divider {
            painter.fill_rect(div, blend_rgb(t.background, t.border, 0.7));
        }
    }
    let is_candidate_list = data.view.hint.is_none() && data.view.sentence.is_none();
    let first_bg = is_candidate_list
        .then(|| parse_hex_rgb(&data.view.first_candidate_bg).map(|(r, g, b)| rgb(r, g, b)))
        .flatten();
    let first_text = is_candidate_list
        .then(|| parse_hex_rgb(&data.view.first_candidate_text).map(|(r, g, b)| rgb(r, g, b)))
        .flatten();
    if let (Some(r), Some(bg)) = (data.layout.item_rect(0), first_bg) {
        if data.view.cursor != Some(0) {
            painter.fill_round(r, bg, radius);
        }
    }
    match data.hovered {
        Some(Hover::Item(i)) if data.view.cursor != Some(i) => {
            if let Some(r) = data.layout.item_rect(i) {
                painter.fill_round(r, t.hover, radius);
            }
        }
        Some(Hover::Arrow(next)) => {
            if let Some((r, _, _)) = data.layout.arrows.iter().find(|(_, n, _)| *n == next) {
                painter.fill_round(r, t.hover, radius);
            }
        }
        _ => {}
    }
    if let Some(i) = data.view.cursor {
        if let Some(r) = data.layout.item_rect(i) {
            let fill = if i == 0 {
                first_bg.or(t.accent)
            } else {
                t.accent
            };
            if let Some(accent) = fill {
                painter.fill_round(r, accent, radius);
            }
        }
    }
    let selected = |i: usize| data.view.cursor == Some(i);
    for piece in &data.layout.parts {
        let color = match piece.part {
            Part::Hint => t.emphasis,
            Part::Letter(at) => {
                if focused_span.is_some_and(|(from, to)| at >= from && at < to) {
                    t.text
                } else {
                    t.muted
                }
            }
            Part::Sentence(i) => {
                let block = data.view.sentence.as_ref().and_then(|v| v.blocks.get(i));
                let hovered = block.is_some_and(|b| data.hovered == Some(Hover::Sentence(b.to)));
                sentence_block_style(&t, block, hovered).2
            }
            Part::Title | Part::Preedit => t.muted,
            Part::Label(i) => {
                if i == 0 {
                    first_text.unwrap_or(if selected(i) { t.accent_text } else { t.muted })
                } else if selected(i) {
                    t.accent_text
                } else {
                    t.muted
                }
            }
            Part::Candidate(i) => {
                if i == 0 {
                    first_text.unwrap_or(if selected(i) { t.accent_text } else { t.text })
                } else if selected(i) {
                    t.accent_text
                } else {
                    t.text
                }
            }
        };
        painter.text(piece.at.0, piece.at.1, &piece.text, color);
    }
    for &(i, icon, ref area) in &data.layout.badge_icons {
        let base = if selected(i) { t.accent_text } else { t.text };
        let icon_color = if i == 0 {
            first_text.unwrap_or(base)
        } else {
            base
        };
        painter.solar_badge(icon, area, icon_color, data.scale)?;
    }
    for (r, next, text) in &data.layout.arrows {
        let enabled = if *next {
            data.view.has_next || data.layout.has_next_overflow
        } else {
            data.view.has_prev || data.layout.has_prev_overflow
        };
        // 箭头是一个符号：墨迹放在它的格子正中
        let (x, y) = text.centered_in(r);
        painter.text(x, y, text, if enabled { t.text } else { t.border });
    }
    painter.finish()
}

pub(super) fn data_of(hwnd: HWND) -> Option<&'static mut Data> {
    unsafe {
        let ptr = GetWindowLongPtrW(hwnd, GWLP_USERDATA) as *mut Data;
        ptr.as_mut()
    }
}

pub(super) fn hit(data: &Data, x: i32, y: i32) -> Option<Hover> {
    let contains = |r: &RECT| x >= r.left && x < r.right && y >= r.top && y < r.bottom;
    if let Some((_, at)) = data.layout.sentence_hits.iter().find(|(r, _)| contains(r)) {
        return Some(Hover::Sentence(*at));
    }
    if let Some((_, at)) = data.layout.letter_hits.iter().find(|(r, _)| contains(r)) {
        return Some(Hover::Letter(*at));
    }
    let inside = |r: &RECT| x >= r.left && x < r.right && y >= r.top && y < r.bottom;
    if let Some((_, next, _)) = data.layout.arrows.iter().find(|(r, _, _)| inside(r)) {
        let enabled = if *next {
            data.view.has_next || data.layout.has_next_overflow
        } else {
            data.view.has_prev || data.layout.has_prev_overflow
        };
        return enabled.then_some(Hover::Arrow(*next));
    }
    data.layout
        .items
        .iter()
        .position(inside)
        .map(|i| Hover::Item(i + data.layout.item_offset))
}

pub(super) fn lparam_point(lparam: LPARAM) -> (i32, i32) {
    (
        (lparam.0 & 0xffff) as i16 as i32,
        ((lparam.0 >> 16) & 0xffff) as i16 as i32,
    )
}
