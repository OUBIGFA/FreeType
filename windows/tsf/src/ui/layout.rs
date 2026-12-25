//! 候选窗排版：拼音行、候选项、标签、箭头和提示的位置。
use super::*;

pub(super) fn rect(x: i32, y: i32, w: i32, h: i32) -> RECT {
    RECT {
        left: x,
        top: y,
        right: x + w,
        bottom: y + h,
    }
}

pub(super) fn layout(view: &View, fonts: &Fonts, scale: f32) -> Result<Layout> {
    layout_with_overflow(view, fonts, scale, None)
}

pub(super) fn layout_with_overflow(
    view: &View,
    fonts: &Fonts,
    scale: f32,
    overflow_start: Option<usize>,
) -> Result<Layout> {
    let s = |v: f32| (v * scale).round() as i32;
    // 工具网格、独立编辑区和状态提示保留自己的尺寸；普通候选的绘制与命中共用间距。
    let spacing = if view.hint.is_some() || view.sentence.is_some() || view.tool_grid_rows > 0 {
        freetype_protocol::CandidateSpacing::default()
    } else {
        view.candidate_spacing
    };
    let pad = s(spacing.window_x as f32);
    let pad_y = s(spacing.window_y as f32);
    let mut out = Layout::default();
    {
        if let Some(hint) = &view.hint {
            let text = fonts.hint.text(hint)?;
            let size = text.size;
            let side = size.cx.max(size.cy);
            out.width = side + 2 * pad;
            out.height = size.cy + 2 * pad;
            // 提示只有一两个字：墨迹放在窗口正中
            let (x, y) = text.centered_in(&rect(0, 0, out.width, out.height));
            out.parts.push(Piece::new(Part::Hint, text, x, y));
            return Ok(out);
        }
        let mut y = pad_y;
        let mut width = 0;
        let mut sentence_footer_title: Option<String> = None;
        if let Some(sentence) = &view.sentence {
            let limit = if view.available_width > 0 {
                view.available_width - pad
            } else {
                s(900.0)
            };
            let chip_px = s(8.0);
            let chip_gap = s(4.0);
            let row_gap = s(4.0);
            let mut x = pad;
            let height = fonts.main.text("中")?.size.cy + s(8.0);
            for (i, b) in sentence.blocks.iter().enumerate() {
                let text = fonts.main.text(&b.text)?;
                let w = text.size.cx + 2 * chip_px;
                if x > pad && x + w > limit {
                    x = pad;
                    y += height + row_gap;
                }
                let area = rect(x, y, w, height);
                out.sentence_hits.push((area, b.to));
                let tx = text.centered_x(&area);
                let ty = text.word_y(&area, None);
                out.parts
                    .push(Piece::new(Part::Sentence(i), text.clone(), tx, ty));
                width = width.max(area.right - pad);
                x += w + chip_gap;
            }
            y += height + s(6.0);
            // The raw-key row is the pointer equivalent of keyboard caret editing.
            let focused_span = sentence
                .blocks
                .iter()
                .find(|b| b.focused)
                .map(|b| (b.from, b.to));
            let block_starts: Vec<usize> = sentence
                .blocks
                .iter()
                .map(|b| b.from)
                .filter(|&from| from > 0)
                .collect();
            let raw_x = pad + s(2.0);
            let mut x = raw_x;
            let letter_h = fonts.small.text("a")?.size.cy;
            let raw_row = fonts.small.text(&sentence.raw)?;
            let box_h = letter_h + s(4.0);
            let caret_w = s(1.5).max(1);
            let mut focus_run: Option<RECT> = None;
            if !sentence.raw.is_empty() && sentence.cursor == Some(0) {
                out.sentence_caret = Some(rect(raw_x - caret_w, y + s(2.0), caret_w, letter_h));
            }
            for (at, ch) in sentence.raw.char_indices() {
                let in_focus = focused_span.is_some_and(|(from, to)| at >= from && at < to);
                if at > 0 && block_starts.contains(&at) && x > raw_x {
                    if !in_focus {
                        if let Some(run) = focus_run.take() {
                            out.sentence_focus_raw.push(run);
                        }
                    }
                    x += s(4.0);
                }
                let text = fonts.small.text(&ch.to_string())?;
                let w = text.size.cx.max(s(4.0));
                if x > raw_x && x + w > limit {
                    if let Some(run) = focus_run.take() {
                        out.sentence_focus_raw.push(run);
                    }
                    x = raw_x;
                    y += box_h + s(2.0);
                }
                let area = rect(x, y, w, box_h);
                out.letter_hits.push((area, at + ch.len_utf8()));
                let lx = text.centered_x(&area);
                let ly = text.top_on_baseline_of(&raw_row, &area);
                out.parts.push(Piece::new(Part::Letter(at), text, lx, ly));
                if in_focus {
                    let run_right = area.right + s(2.0);
                    match &mut focus_run {
                        Some(run) => run.right = run_right,
                        None => {
                            focus_run = Some(rect(
                                (area.left - s(2.0)).max(pad),
                                area.top,
                                run_right - (area.left - s(2.0)).max(pad),
                                box_h,
                            ));
                        }
                    }
                } else if let Some(run) = focus_run.take() {
                    out.sentence_focus_raw.push(run);
                }
                if sentence.cursor == Some(at + ch.len_utf8()) {
                    out.sentence_caret =
                        Some(rect(area.right, area.top + s(2.0), caret_w, letter_h));
                }
                width = width.max(area.right - pad);
                x += w;
            }
            if let Some(run) = focus_run.take() {
                out.sentence_focus_raw.push(run);
            }
            if sentence.cursor.is_none() && view.candidates.is_empty() {
                if let Some(hint_str) = view.title.as_deref().filter(|t| !t.is_empty()) {
                    let hint = fonts.caption.text(hint_str)?;
                    let hint_gap = s(12.0);
                    if x + hint_gap + hint.size.cx <= limit {
                        let hx = x + hint_gap;
                        let hy = hint.centered_y(&rect(hx, y, hint.size.cx, box_h));
                        width = width.max(hx + hint.size.cx - pad);
                        out.parts.push(Piece::new(Part::Title, hint, hx as f32, hy));
                        y += box_h;
                    } else {
                        y += box_h + s(4.0);
                        width = width.max(raw_x + hint.size.cx - pad);
                        let hy = y as f32;
                        y += hint.size.cy;
                        out.parts
                            .push(Piece::new(Part::Title, hint, raw_x as f32, hy));
                    }
                } else {
                    y += box_h;
                }
            } else {
                sentence_footer_title = view.title.clone().filter(|t| !t.is_empty());
                y += box_h + s(6.0);
                if !view.candidates.is_empty() {
                    let div_h = s(1.0).max(1);
                    out.sentence_divider = Some(rect(pad, y, 0, div_h));
                    y += div_h + s(6.0);
                }
            }
        }
        for (text, part) in [
            (
                if view.sentence.is_some() {
                    String::new()
                } else {
                    view.title.clone().unwrap_or_default()
                },
                Part::Title,
            ),
            (view.preedit.clone(), Part::Preedit),
        ] {
            if text.is_empty() {
                continue;
            }
            let font = if part == Part::Preedit {
                &fonts.preedit
            } else if view.sentence.is_some() {
                &fonts.caption
            } else {
                &fonts.small
            };
            let text = font.text(&text)?;
            let size = text.size;
            out.parts
                .push(Piece::new(part, text, (pad + s(4.0)) as f32, y as f32));
            width = width.max(size.cx + s(8.0));
            y += size.cy + s(4.0);
        }
        let line = fonts.main.text("中")?.size.cy;
        let item_pad = s(spacing.item_x as f32);
        let icon_size = ((view.font_size.max(12) as f32 * 0.72).max(11.0) * scale).round() as i32;
        let icon_gap = s(4.0);
        // 排版结果保留到绘制时使用；emoji 回退字体可能比中文行高，不能按“中”的高度裁切。
        let texts: Vec<(Option<Text>, Text, Option<BadgeIcon>)> = view
            .candidates
            .iter()
            .enumerate()
            .map(|(i, text)| -> Result<_> {
                let label = view.label(i);
                let label = if label.is_empty() {
                    None
                } else {
                    Some(fonts.small.text(&label)?)
                };
                let badge = view
                    .badges
                    .get(i)
                    .map(String::as_str)
                    .filter(|s| !s.is_empty());
                let badge_icon = match badge {
                    Some("📌") => Some(BadgeIcon::Pin),
                    Some("📎") => Some(BadgeIcon::Paperclip),
                    _ => None,
                };
                let mut display = match (badge, badge_icon) {
                    (Some(badge), None) => format!("{text} {badge}"),
                    _ => text.clone(),
                };
                if let Some(annotation) = view.annotations.get(i).filter(|s| !s.is_empty()) {
                    display.push_str("  ·  ");
                    display.push_str(annotation);
                }
                // 长释义不能把窗口撑出屏幕；仅截断显示，不改变服务端的提交文字。
                if view.available_width > 0 {
                    let reserve = if badge_icon.is_some() {
                        icon_gap + icon_size
                    } else {
                        0
                    };
                    let label_width = label
                        .as_ref()
                        .map_or(0, |label| label.size.cx - label.ink.left + s(4.0));
                    let overhead = (4 * pad + s(32.0)).max(2 * pad + 2 * item_pad + label_width);
                    let budget = (view.available_width - overhead - reserve).max(s(80.0));
                    if fonts.main.text(&display)?.size.cx > budget {
                        let chars: Vec<_> = display.chars().collect();
                        let (mut low, mut high) = (0, chars.len());
                        while low < high {
                            let mid = (low + high + 1) / 2;
                            let shortened = chars[..mid].iter().collect::<String>() + "…";
                            if fonts.main.text(&shortened)?.size.cx <= budget {
                                low = mid;
                            } else {
                                high = mid - 1;
                            }
                        }
                        display = chars[..low].iter().collect::<String>() + "…";
                    }
                }
                Ok((label, fonts.main.text(&display)?, badge_icon))
            })
            .collect::<Result<_>>()?;
        // 序号和正文分别定位，只需为最高的墨迹留出空间。
        let ink_height = |text: &Text| text.ink.bottom - text.ink.top;
        let tallest = texts.iter().fold(0, |height, (label, body, _)| {
            height
                .max(ink_height(body))
                .max(label.as_ref().map_or(0, ink_height))
        });
        // 普通候选保持统一的行高；更高的字形（例如回退的表情）再撑开。
        // A tool page always reserves its full grid, even on the last page.
        // Derive cell metrics from the configured fonts, independently of its glyphs.
        let fixed_grid = view.tool_grid_rows > 0 && view.panel == Panel::Grid;
        let h = if fixed_grid {
            (line + s(6.0)).max(fonts.main.text("😀")?.size.cy + s(4.0))
        } else {
            (line + s(2.0 * spacing.item_y as f32)).max(tallest + s(2.0))
        };
        // 一个候选的内容从标号的墨迹左边到正文的墨迹右边（含矢量角标），两头留一样的空；
        // 标号和正文之间照字体自己的字距再加一点
        let content = |(label, body, icon): &(Option<Text>, Text, Option<BadgeIcon>)| {
            let base = match label {
                Some(label) => label.size.cx - label.ink.left + s(4.0) + body.ink.right,
                None => body.ink.right - body.ink.left,
            };
            if icon.is_some() {
                base + icon_gap + icon_size
            } else {
                base
            }
        };
        let item_width =
            |item: &(Option<Text>, Text, Option<BadgeIcon>)| item_pad + content(item) + item_pad;
        // 格子里（表情面板）色块比内容宽，内容放中间；横排时色块正好包住内容；竖排靠左
        let centered = view.panel == Panel::Grid;
        let first_label = texts.iter().find_map(|(label, _, _)| label.as_ref());
        let place = |out: &mut Layout, i: usize, x: i32, y: i32, w: i32| {
            let (label, body, icon) = &texts[i];
            let item = rect(x, y, w, h);
            out.items.push(item);
            let spare = if centered {
                (w - item_width(&texts[i])).max(0) / 2
            } else {
                0
            };
            let mut left = (x + item_pad + spare) as f32;
            if let Some(label) = label {
                let at = left - label.ink.left as f32;
                out.parts.push(Piece::new(
                    Part::Label(i),
                    label.clone(),
                    at,
                    label.centered_y(&item),
                ));
                left = at + (label.size.cx + s(4.0)) as f32;
            } else {
                left -= body.ink.left as f32;
            }
            out.parts.push(Piece::new(
                Part::Candidate(i),
                body.clone(),
                left,
                body.word_y(&item, first_label),
            ));
            if let Some(icon) = *icon {
                let ix = (left + body.ink.right as f32).round() as i32 + icon_gap;
                let iy = (item.top + item.bottom - icon_size) / 2;
                out.badge_icons
                    .push((i, icon, rect(ix, iy, icon_size, icon_size)));
            }
        };
        let prev = fonts.main.text("‹")?;
        let next = fonts.main.text("›")?;
        let arrow_w = prev.size.cx.max(next.size.cx) + s((2 * spacing.item_x).max(4) as f32);
        let paging = view.has_prev || view.has_next;
        let horizontal = view.panel == Panel::Normal && !view.vertical;
        if horizontal {
            let mut x = pad;
            for i in 0..texts.len() {
                let w = item_width(&texts[i]);
                if view.wrap_width > 0 && x > pad && x + w + pad > view.wrap_width {
                    width = width.max(x - pad);
                    x = pad;
                    y += h;
                }
                place(&mut out, i, x, y, w);
                x += w + s(2.0);
            }
            width = width.max(x - pad);
            if paging {
                let mut ax = x + s(4.0);
                if view.wrap_width > 0 && ax + 2 * arrow_w + pad > view.wrap_width {
                    ax = pad;
                    y += h;
                }
                out.arrows
                    .push((rect(ax, y, arrow_w, h), false, prev.clone()));
                out.arrows
                    .push((rect(ax + arrow_w, y, arrow_w, h), true, next.clone()));
                width = width.max(ax + 2 * arrow_w - pad);
            }
            if !texts.is_empty() {
                y += h;
            }
        } else {
            let columns = if view.panel == Panel::Grid {
                view.columns.max(1)
            } else {
                1
            };
            let cell = texts.iter().map(item_width).max().unwrap_or(0);
            let cell = if fixed_grid {
                let desired = (s(view.font_size.clamp(12, 36) as f32) * 3) + 2 * item_pad;
                if view.available_width > 0 {
                    desired.min(
                        ((view.available_width - 2 * pad + s(2.0)) / columns as i32 - s(2.0))
                            .max(1),
                    )
                } else {
                    desired
                }
            } else if view.panel == Panel::Grid {
                cell.max(h)
            } else {
                cell.max(s(120.0))
            };
            let vertical_list = view.panel != Panel::Grid && !fixed_grid;
            let (start, end, page_size) =
                if vertical_list && view.available_height > 0 && h > 0 && !texts.is_empty() {
                    let base_reserve = pad_y
                        + if sentence_footer_title.is_some() {
                            s(24.0)
                        } else {
                            0
                        };
                    let fit_plain =
                        ((view.available_height - y - base_reserve) / h).max(1) as usize;
                    let visible = if !paging && texts.len() <= fit_plain {
                        texts.len()
                    } else {
                        (((view.available_height - y - base_reserve - h) / h).max(1) as usize)
                            .min(texts.len())
                    };
                    if visible < texts.len() {
                        let s_idx = match overflow_start {
                            Some(at) if at < texts.len() => (at / visible) * visible,
                            _ => view.cursor.map_or(0, |c| (c / visible) * visible),
                        };
                        let e_idx = (s_idx + visible).min(texts.len());
                        (s_idx, e_idx, visible)
                    } else {
                        (0, texts.len(), texts.len())
                    }
                } else {
                    (0, texts.len(), texts.len())
                };
            out.item_offset = start;
            out.overflow_page_size = page_size;
            out.has_prev_overflow = start > 0;
            out.has_next_overflow = end < texts.len();
            for i in start..end {
                let rel = i - start;
                let (row, col) = (rel / columns, rel % columns);
                place(
                    &mut out,
                    i,
                    pad + col as i32 * (cell + s(2.0)),
                    y + row as i32 * h,
                    cell,
                );
            }
            let shown_len = end - start;
            let rows = if fixed_grid {
                view.tool_grid_rows
            } else {
                shown_len.div_ceil(columns)
            } as i32;
            let cols = if fixed_grid {
                columns
            } else {
                columns.min(shown_len.max(1))
            } as i32;
            width = width.max(cols * (cell + s(2.0)) - s(2.0));
            y += rows * h;
            if paging || fixed_grid || out.has_prev_overflow || out.has_next_overflow {
                let ax = pad + width - 2 * arrow_w;
                out.arrows.push((rect(ax, y, arrow_w, h), false, prev));
                out.arrows
                    .push((rect(ax + arrow_w, y, arrow_w, h), true, next));
                width = width.max(2 * arrow_w);
                y += h;
            }
        }
        if let Some(footer) = sentence_footer_title {
            if !texts.is_empty() {
                y += s(4.0);
            }
            let cap = fonts.caption.text(&footer)?;
            let fx = pad + s(2.0);
            out.parts
                .push(Piece::new(Part::Title, cap.clone(), fx as f32, y as f32));
            width = width.max(fx + cap.size.cx - pad);
            y += cap.size.cy;
        }
        out.width = width.max(s(40.0)) + 2 * pad;
        out.height = y + pad_y;
        if let Some(div) = &mut out.sentence_divider {
            div.right = out.width - pad;
        }
    }
    Ok(out)
}
