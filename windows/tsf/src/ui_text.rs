//! 候选文字的系统排版和绘制。测量与绘制共用同一个 DirectWrite layout，
//! 让变体选择符、组合字符、ZWJ 表情和字体回退在两边得到同一组字形。
use std::cell::RefCell;
use unicode_segmentation::UnicodeSegmentation;
use windows::core::{w, Interface, Result, HSTRING, PCWSTR};
use windows::Win32::Foundation::{COLORREF, RECT, SIZE};
use windows::Win32::Graphics::Direct2D::Common::{
    D2D1_ALPHA_MODE_IGNORE, D2D1_BEZIER_SEGMENT, D2D1_COLOR_F, D2D1_FIGURE_BEGIN_HOLLOW,
    D2D1_FIGURE_END_CLOSED, D2D1_FIGURE_END_OPEN, D2D1_PIXEL_FORMAT, D2D_RECT_F,
};
use windows::Win32::Graphics::Direct2D::{
    D2D1CreateFactory, ID2D1DCRenderTarget, ID2D1Factory, ID2D1SolidColorBrush,
    D2D1_CAP_STYLE_ROUND, D2D1_DRAW_TEXT_OPTIONS_ENABLE_COLOR_FONT,
    D2D1_FACTORY_TYPE_SINGLE_THREADED, D2D1_LINE_JOIN_ROUND, D2D1_RENDER_TARGET_PROPERTIES,
    D2D1_RENDER_TARGET_TYPE_SOFTWARE, D2D1_ROUNDED_RECT, D2D1_STROKE_STYLE_PROPERTIES,
};
use windows::Win32::Graphics::DirectWrite::{
    DWriteCreateFactory, IDWriteFactory, IDWriteFactory2, IDWriteFactory3, IDWriteFontCollection,
    IDWriteFontFallback, IDWriteTextFormat, IDWriteTextLayout, IDWriteTextLayout2,
    DWRITE_FACTORY_TYPE_SHARED, DWRITE_FONT_METRICS, DWRITE_FONT_STRETCH_NORMAL,
    DWRITE_FONT_STYLE_NORMAL, DWRITE_FONT_WEIGHT, DWRITE_FONT_WEIGHT_NORMAL,
    DWRITE_FONT_WEIGHT_SEMI_BOLD, DWRITE_LINE_METRICS, DWRITE_TEXT_METRICS, DWRITE_TEXT_RANGE,
    DWRITE_UNICODE_RANGE, DWRITE_WORD_WRAPPING_NO_WRAP,
};
use windows::Win32::Graphics::Dxgi::Common::DXGI_FORMAT_B8G8R8A8_UNORM;
use windows::Win32::Graphics::Gdi::HDC;
use windows_numerics::Vector2;

pub struct Font {
    factory: IDWriteFactory,
    format: IDWriteTextFormat,
    fallback: Option<IDWriteFontFallback>,
    isolated_face: bool,
    letter_height: Option<f32>,
}

pub struct Fonts {
    pub main: Font,
    pub small: Font,
    pub preedit: Font,
    pub hint: Font,
    pub caption: Font,
}

#[derive(Clone)]
struct FaceFormat {
    collection: Option<IDWriteFontCollection>,
    weight: DWRITE_FONT_WEIGHT,
    letter_height_em: Option<f32>,
}

// Reuse the selected face on subsequent keystrokes and across candidate/editor layouts.
thread_local! {
    static LAST_FACE: RefCell<Option<(String, String, FaceFormat)>> = const { RefCell::new(None) };
}

fn face_format(factory: &IDWriteFactory, family: &str, name: &str) -> Result<FaceFormat> {
    LAST_FACE.with_borrow_mut(|cache| {
        if let Some((f, n, format)) = cache {
            if f == family && n == name {
                return Ok(format.clone());
            }
        }
        let faces = crate::font_faces::installed(factory, family)?;
        let mut result = FaceFormat {
            collection: None,
            weight: DWRITE_FONT_WEIGHT_NORMAL,
            letter_height_em: None,
        };
        if let Some(face) = crate::font_faces::selected(&faces, name) {
            let mut metrics = DWRITE_FONT_METRICS::default();
            result.weight = face.weight();
            unsafe {
                face.font.GetMetrics(&mut metrics);
            }
            // 取大写和小写主体的平均高度，随所选字面缓存，不在按键时另排样本文字。
            if metrics.designUnitsPerEm > 0 && metrics.capHeight > 0 && metrics.xHeight > 0 {
                result.letter_height_em = Some(
                    (f32::from(metrics.capHeight) + f32::from(metrics.xHeight))
                        / (2.0 * f32::from(metrics.designUnitsPerEm)),
                );
            }
            if let Some(reference) = &face.exact {
                let factory: IDWriteFactory3 = factory.cast()?;
                unsafe {
                    let builder = factory.CreateFontSetBuilder()?;
                    builder.AddFontFaceReference2(reference)?;
                    result.collection = Some(
                        factory
                            .CreateFontCollectionFromFontSet(&builder.CreateFontSet()?)?
                            .cast()?,
                    );
                }
            }
        }
        *cache = Some((family.into(), name.into(), result.clone()));
        Ok(result)
    })
}

impl Fonts {
    #[cfg(test)]
    pub fn new(size: f32, family: &str) -> Result<Self> {
        Self::styled(size, family, "", 0.0, "", 0.0)
    }

    pub fn styled(
        size: f32,
        family: &str,
        face: &str,
        preedit_size: f32,
        fallbacks: &str,
        caption_size: f32,
    ) -> Result<Self> {
        let factory: IDWriteFactory = unsafe { DWriteCreateFactory(DWRITE_FACTORY_TYPE_SHARED)? };
        let family = if family.trim().is_empty() {
            freetype_protocol::DEFAULT_FONT
        } else {
            family
        };
        let fallback = if fallbacks.is_empty() {
            None
        } else {
            Some(font_fallback(&factory, fallbacks)?)
        };
        let FaceFormat {
            collection,
            weight,
            letter_height_em,
        } = face_format(&factory, family, face)?;
        let make = |size, weight: DWRITE_FONT_WEIGHT| -> Result<Font> {
            let format = unsafe {
                factory.CreateTextFormat(
                    &HSTRING::from(family),
                    collection.as_ref(),
                    weight,
                    DWRITE_FONT_STYLE_NORMAL,
                    DWRITE_FONT_STRETCH_NORMAL,
                    size,
                    w!("zh-CN"),
                )?
            };
            unsafe {
                format.SetWordWrapping(DWRITE_WORD_WRAPPING_NO_WRAP)?;
            }
            Ok(Font {
                factory: factory.clone(),
                format,
                fallback: fallback.clone(),
                isolated_face: collection.is_some(),
                letter_height: letter_height_em.map(|height| height * size),
            })
        };
        Ok(Self {
            main: make(size, weight)?,
            small: make((size * 0.78).round(), weight)?,
            preedit: make(
                if preedit_size > 0.0 {
                    preedit_size
                } else {
                    (size * 0.78).round()
                },
                weight,
            )?,
            hint: make(
                size,
                if face.is_empty() && collection.is_none() {
                    DWRITE_FONT_WEIGHT_SEMI_BOLD
                } else {
                    weight
                },
            )?,
            caption: make(
                if caption_size > 0.0 {
                    caption_size
                } else {
                    size * 0.72
                },
                weight,
            )?,
        })
    }
}

fn font_fallback(factory: &IDWriteFactory, families: &str) -> Result<IDWriteFontFallback> {
    let factory: IDWriteFactory2 = factory.cast()?;
    let names: Vec<HSTRING> = families.split(',').map(HSTRING::from).collect();
    let names: Vec<_> = names.iter().map(|name| name.as_ptr()).collect();
    let ranges = [(0x2e80, 0x9fff), (0xf900, 0xfaff), (0x20000, 0x323af)]
        .map(|(first, last)| DWRITE_UNICODE_RANGE { first, last });
    unsafe {
        let builder = factory.CreateFontFallbackBuilder()?;
        builder.AddMapping(
            &ranges,
            &names,
            None::<&IDWriteFontCollection>,
            PCWSTR::null(),
            PCWSTR::null(),
            1.0,
        )?;
        builder.AddMappings(&factory.GetSystemFontFallback()?)?;
        builder.CreateFontFallback()
    }
}

/// 排好的一段文字。
///
/// 行框里的留白随字体变化，回退字体和不同字形的墨迹也不在同一高度。
/// 记录本段文字实际的墨迹与基线，供候选内容和图标在各自区域内对齐。
#[derive(Clone)]
pub struct Text {
    layout: IDWriteTextLayout,
    /// 行框加上溢出框外的墨迹；留位置、画的时候都按这个框。
    pub size: SIZE,
    offset: Vector2,
    /// 墨迹在框里的范围（像素，向外取整）。全是空白的文字没有墨迹，这时是整个框。
    pub ink: RECT,
    /// 基线在框里的高度。
    baseline: f32,
    /// 墨迹上下的中线在框里的高度。
    middle: f32,
    /// 字母主体的中线。没有字高数据时，优先参照同页序号，再用行框中线。
    letter_middle: Option<f32>,
    use_label_baseline: bool,
}

impl Text {
    pub fn centered_x(&self, area: &RECT) -> f32 {
        let x = (area.left + area.right - self.ink.left - self.ink.right) as f32 / 2.0;
        x.round()
    }

    /// 墨迹在 `area` 里上下左右都居中时，框的左上角该在哪。
    pub fn centered_in(&self, area: &RECT) -> (f32, f32) {
        (self.centered_x(area), self.centered_y(area))
    }

    /// 对齐本段墨迹的中线；不拿汉字样本的基线套用到英文、标点和回退字形。
    pub fn centered_y(&self, area: &RECT) -> f32 {
        let middle = (area.top + area.bottom) as f32 / 2.0;
        // Direct2D 绘制时会对齐基线，先在这里吸附到同一个像素网格。
        (middle + self.baseline - self.middle).round() - self.baseline
    }

    /// 让同一字体的单词共用基线，升部和降部不参与居中。紧凑间距下仍须容纳全部笔画。
    pub fn word_y(&self, area: &RECT, label: Option<&Text>) -> f32 {
        let Some(middle) = self.letter_middle else {
            return self.centered_y(area);
        };
        let y = (area.top + area.bottom) as f32 / 2.0 - middle;
        let y = label
            .filter(|_| self.use_label_baseline)
            .map_or(y, |label| self.top_on_baseline_of(label, area));
        let top = (area.top - self.ink.top) as f32;
        let bottom = (area.bottom - self.ink.bottom) as f32;
        (y.max(top).min(bottom) + self.baseline).round() - self.baseline
    }

    /// 与 `row` 同一基线时框的上边。逐字排开的同一行共用整行的基线，
    /// 不按各字的墨迹上下居中，否则 d、g 这类字母会高低错开。
    pub fn top_on_baseline_of(&self, row: &Text, area: &RECT) -> f32 {
        row.centered_y(area) + row.baseline - self.baseline
    }

    /// 框的左上角在 (x, y) 时墨迹占的地方（向外取整）。
    pub fn ink_at(&self, x: f32, y: f32) -> RECT {
        RECT {
            left: (x + self.ink.left as f32).floor() as i32,
            top: (y + self.ink.top as f32).floor() as i32,
            right: (x + self.ink.right as f32).ceil() as i32,
            bottom: (y + self.ink.bottom as f32).ceil() as i32,
        }
    }
}

#[cfg(test)]
impl Text {
    pub(super) fn baseline(&self) -> f32 {
        self.baseline
    }

    pub(super) fn cluster_lengths(&self, capacity: usize) -> Result<Vec<u16>> {
        use windows::Win32::Graphics::DirectWrite::DWRITE_CLUSTER_METRICS;

        let mut metrics = vec![DWRITE_CLUSTER_METRICS::default(); capacity];
        let mut count = 0;
        unsafe {
            self.layout
                .GetClusterMetrics(Some(&mut metrics), &mut count)?
        };
        metrics.truncate(count as usize);
        Ok(metrics.into_iter().map(|cluster| cluster.length).collect())
    }
}

impl Font {
    pub fn text(&self, text: &str) -> Result<Text> {
        unsafe {
            let layout = self.factory.CreateTextLayout(
                &text.encode_utf16().collect::<Vec<_>>(),
                &self.format,
                32768.0,
                32768.0,
            )?;
            if let Some(fallback) = &self.fallback {
                layout
                    .cast::<IDWriteTextLayout2>()?
                    .SetFontFallback(fallback)?;
            }
            // 部分中文字体也收录数字和组合框；系统默认回退会把 8 + VS16 + keycap
            // 分到不同字体。按完整字素指定 Emoji 字体，正文仍保留用户选择的字体。
            let mut start = 0;
            let mut cased = false;
            let mut mixed = false;
            for cluster in text.graphemes(true) {
                let length = cluster.encode_utf16().count() as u32;
                let emoji = !cluster.contains('\u{fe0e}')
                    && (cluster.contains(['\u{fe0f}', '\u{20e3}'])
                        || cluster
                            .chars()
                            .any(|c| ('\u{1f000}'..='\u{1faff}').contains(&c)));
                // 混排汉字或表情时保留整段墨迹居中，组合音标跟随所在字素。
                if !mixed {
                    let base = cluster.chars().next().unwrap();
                    if base.is_lowercase() || base.is_uppercase() {
                        cased = true;
                    } else if emoji || base.is_alphabetic() {
                        mixed = true;
                    }
                }
                if emoji {
                    if self.isolated_face {
                        layout.SetFontCollection(
                            None,
                            DWRITE_TEXT_RANGE {
                                startPosition: start,
                                length,
                            },
                        )?;
                    }
                    layout.SetFontFamilyName(
                        w!("Segoe UI Emoji"),
                        DWRITE_TEXT_RANGE {
                            startPosition: start,
                            length,
                        },
                    )?;
                }
                start += length;
            }
            let mut metrics = DWRITE_TEXT_METRICS::default();
            layout.GetMetrics(&mut metrics)?;
            let (width, height) = (
                metrics.widthIncludingTrailingWhitespace.max(1.0),
                metrics.height.max(1.0),
            );
            layout.SetMaxWidth(width)?;
            layout.SetMaxHeight(height)?;
            let overhang = layout.GetOverhangMetrics()?;
            let left = overhang.left.max(0.0).ceil();
            let top = overhang.top.max(0.0).ceil();
            let size = SIZE {
                cx: (width + left + overhang.right.max(0.0)).ceil() as i32,
                cy: (height + top + overhang.bottom.max(0.0)).ceil() as i32,
            };
            // 候选都只有一行（换行已经画成 ⏎）；万一有几行，按第一行的基线
            let mut lines = [DWRITE_LINE_METRICS::default()];
            let mut count = 0;
            let _ = layout.GetLineMetrics(Some(&mut lines), &mut count);
            let baseline = top + if count > 0 { lines[0].baseline } else { height };
            // 溢出量是从行框的边往外算的：负数表示墨迹在框里面
            let ink = D2D_RECT_F {
                left: left - overhang.left,
                top: top - overhang.top,
                right: left + width + overhang.right,
                bottom: top + height + overhang.bottom,
            };
            let blank = ink.right <= ink.left || ink.bottom <= ink.top;
            Ok(Text {
                layout,
                size,
                offset: Vector2 { X: left, Y: top },
                ink: if blank {
                    RECT {
                        left: 0,
                        top: 0,
                        right: size.cx,
                        bottom: size.cy,
                    }
                } else {
                    RECT {
                        left: ink.left.floor() as i32,
                        top: ink.top.floor() as i32,
                        right: ink.right.ceil() as i32,
                        bottom: ink.bottom.ceil() as i32,
                    }
                },
                baseline,
                use_label_baseline: self.letter_height.is_none(),
                letter_middle: (cased && !mixed).then(|| {
                    // 字体标注的字高可能偏大，基线不低于行框居中时的位置。
                    let line_middle = top + height / 2.0;
                    self.letter_height
                        .map_or(line_middle, |h| (baseline - h / 2.0).max(line_middle))
                }),
                middle: if blank {
                    size.cy as f32 / 2.0
                } else {
                    (ink.top + ink.bottom) / 2.0
                },
            })
        }
    }
}

fn color(c: COLORREF) -> D2D1_COLOR_F {
    D2D1_COLOR_F {
        r: (c.0 & 255) as f32 / 255.0,
        g: ((c.0 >> 8) & 255) as f32 / 255.0,
        b: ((c.0 >> 16) & 255) as f32 / 255.0,
        a: 1.0,
    }
}

fn bounds(r: &RECT) -> D2D_RECT_F {
    D2D_RECT_F {
        left: r.left as f32,
        top: r.top as f32,
        right: r.right as f32,
        bottom: r.bottom as f32,
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum BadgeIcon {
    Pin,
    Paperclip,
}

pub struct Painter {
    factory: ID2D1Factory,
    target: ID2D1DCRenderTarget,
    brush: ID2D1SolidColorBrush,
}

impl Painter {
    pub fn new(dc: HDC, area: &RECT, background: COLORREF) -> Result<Self> {
        unsafe {
            let factory: ID2D1Factory = D2D1CreateFactory(D2D1_FACTORY_TYPE_SINGLE_THREADED, None)?;
            let target = factory.CreateDCRenderTarget(&D2D1_RENDER_TARGET_PROPERTIES {
                r#type: D2D1_RENDER_TARGET_TYPE_SOFTWARE,
                pixelFormat: D2D1_PIXEL_FORMAT {
                    format: DXGI_FORMAT_B8G8R8A8_UNORM,
                    alphaMode: D2D1_ALPHA_MODE_IGNORE,
                },
                // 外层已经按实际屏幕 DPI 缩放坐标，不能让 Direct2D 再缩放一次。
                dpiX: 96.0,
                dpiY: 96.0,
                ..Default::default()
            })?;
            target.BindDC(dc, area)?;
            let brush = target.CreateSolidColorBrush(&color(background), None)?;
            target.BeginDraw();
            target.Clear(Some(&color(background)));
            Ok(Self {
                factory,
                target,
                brush,
            })
        }
    }

    pub fn border(&self, area: &RECT, c: COLORREF) {
        unsafe {
            self.brush.SetColor(&color(c));
            let mut r = bounds(area);
            r.left += 0.5;
            r.top += 0.5;
            r.right -= 0.5;
            r.bottom -= 0.5;
            self.target.DrawRectangle(&r, &self.brush, 1.0, None);
        }
    }

    pub fn fill_round(&self, area: &RECT, c: COLORREF, radius: f32) {
        unsafe {
            self.brush.SetColor(&color(c));
            self.target.FillRoundedRectangle(
                &D2D1_ROUNDED_RECT {
                    rect: bounds(area),
                    radiusX: radius,
                    radiusY: radius,
                },
                &self.brush,
            );
        }
    }

    pub fn stroke_round(&self, area: &RECT, c: COLORREF, radius: f32, width: f32) {
        unsafe {
            self.brush.SetColor(&color(c));
            let inset = width * 0.5;
            let mut r = bounds(area);
            r.left += inset;
            r.top += inset;
            r.right -= inset;
            r.bottom -= inset;
            let inner_radius = (radius - inset).max(0.0);
            self.target.DrawRoundedRectangle(
                &D2D1_ROUNDED_RECT {
                    rect: r,
                    radiusX: inner_radius,
                    radiusY: inner_radius,
                },
                &self.brush,
                width,
                None,
            );
        }
    }

    pub fn fill_rect(&self, area: &RECT, c: COLORREF) {
        unsafe {
            self.brush.SetColor(&color(c));
            self.target.FillRectangle(&bounds(area), &self.brush);
        }
    }

    /// 原样绘制 Solar Icons Linear（24×24）的 pin 或 paperclip 矢量路径，保持细线在任意字号下清晰。
    pub fn solar_badge(&self, icon: BadgeIcon, area: &RECT, c: COLORREF, scale: f32) -> Result<()> {
        let size = (area.right - area.left).min(area.bottom - area.top) as f32;
        if size <= 0.0 {
            return Ok(());
        }
        let left = area.left as f32;
        let top = area.top as f32;
        let unit = size / 24.0;
        let pt = |x: f32, y: f32| Vector2 {
            X: left + x * unit,
            Y: top + y * unit,
        };
        let bz = |x1: f32, y1: f32, x2: f32, y2: f32, x3: f32, y3: f32| D2D1_BEZIER_SEGMENT {
            point1: pt(x1, y1),
            point2: pt(x2, y2),
            point3: pt(x3, y3),
        };
        unsafe {
            let geometry = self.factory.CreatePathGeometry()?;
            let sink = geometry.Open()?;
            match icon {
                BadgeIcon::Pin => {
                    sink.BeginFigure(pt(2.0, 22.0), D2D1_FIGURE_BEGIN_HOLLOW);
                    sink.AddLine(pt(6.65323, 17.342));
                    sink.EndFigure(D2D1_FIGURE_END_OPEN);

                    sink.BeginFigure(pt(19.0716, 8.03562), D2D1_FIGURE_BEGIN_HOLLOW);
                    sink.AddLine(pt(15.9894, 4.9502));
                    sink.AddBezier(&bz(13.8823, 2.84101, 12.8288, 1.78641, 11.6973, 2.03606));
                    sink.AddBezier(&bz(10.5657, 2.28571, 10.0527, 3.68593, 9.02665, 6.48636));
                    sink.AddLine(pt(8.3322, 8.38177));
                    sink.AddBezier(&bz(8.05866, 9.12835, 7.92189, 9.50164, 7.67582, 9.79038));
                    sink.AddBezier(&bz(7.56541, 9.91994, 7.43978, 10.0357, 7.30167, 10.1351));
                    sink.AddBezier(&bz(6.99386, 10.3567, 6.61092, 10.4623, 5.84504, 10.6735));
                    sink.AddBezier(&bz(4.11881, 11.1494, 3.2557, 11.3873, 2.93045, 11.9521));
                    sink.AddBezier(&bz(2.78985, 12.1962, 2.71668, 12.4734, 2.71846, 12.7552));
                    sink.AddBezier(&bz(2.72258, 13.4071, 3.35561, 14.0408, 4.62169, 15.3081));
                    sink.AddLine(pt(8.73837, 19.429));
                    sink.AddBezier(&bz(10.0125, 20.7044, 10.6496, 21.3421, 11.3052, 21.3431));
                    sink.AddBezier(&bz(11.5816, 21.3435, 11.8532, 21.2717, 12.0933, 21.1347));
                    sink.AddBezier(&bz(12.6629, 20.8096, 12.9021, 19.9401, 13.3806, 18.2012));
                    sink.AddBezier(&bz(13.5909, 17.4366, 13.6961, 17.0543, 13.9169, 16.7466));
                    sink.AddBezier(&bz(14.0136, 16.6119, 14.1257, 16.489, 14.251, 16.3805));
                    sink.AddBezier(&bz(14.5372, 16.1326, 14.9081, 15.9933, 15.6498, 15.7146));
                    sink.AddLine(pt(17.5669, 14.9943));
                    sink.AddBezier(&bz(20.3364, 13.9537, 21.7211, 13.4335, 21.9652, 12.3049));
                    sink.AddBezier(&bz(22.2092, 11.1764, 21.1633, 10.1295, 19.0716, 8.03562));
                    sink.EndFigure(D2D1_FIGURE_END_CLOSED);
                }
                BadgeIcon::Paperclip => {
                    sink.BeginFigure(pt(7.9175, 17.8068), D2D1_FIGURE_BEGIN_HOLLOW);
                    sink.AddLine(pt(15.8084, 10.2535));
                    sink.AddBezier(&bz(16.7558, 9.34668, 16.7558, 7.87637, 15.8084, 6.96951));
                    sink.AddBezier(&bz(14.861, 6.06265, 13.325, 6.06265, 12.3776, 6.96951));
                    sink.AddLine(pt(4.54387, 14.4681));
                    sink.AddBezier(&bz(2.74382, 16.1911, 2.74382, 18.9847, 4.54387, 20.7077));
                    sink.AddBezier(&bz(6.34391, 22.4308, 9.26237, 22.4308, 11.0624, 20.7077));
                    sink.AddLine(pt(19.0105, 13.0997));
                    sink.AddBezier(&bz(21.6632, 10.5605, 21.6632, 6.44362, 19.0105, 3.90441));
                    sink.AddBezier(&bz(16.3578, 1.3652, 12.0569, 1.3652, 9.40419, 3.90441));
                    sink.AddLine(pt(3.0, 10.0346));
                    sink.EndFigure(D2D1_FIGURE_END_OPEN);
                }
            }
            sink.Close()?;
            let stroke_style = self.factory.CreateStrokeStyle(
                &D2D1_STROKE_STYLE_PROPERTIES {
                    startCap: D2D1_CAP_STYLE_ROUND,
                    endCap: D2D1_CAP_STYLE_ROUND,
                    lineJoin: D2D1_LINE_JOIN_ROUND,
                    ..Default::default()
                },
                None,
            )?;
            let stroke_width = (1.5 * unit).max(1.4 * scale);
            self.brush.SetColor(&color(c));
            self.target
                .DrawGeometry(&geometry, &self.brush, stroke_width, Some(&stroke_style));
            Ok(())
        }
    }

    /// 把文字画出来，框的左上角在 (x, y)。
    pub fn text(&self, x: f32, y: f32, text: &Text, c: COLORREF) {
        unsafe {
            self.brush.SetColor(&color(c));
            // Windows 不默认启用彩色字形；这里必须显式打开，不能再退回 GDI 拆画 emoji。
            self.target.DrawTextLayout(
                Vector2 {
                    X: x + text.offset.X,
                    Y: y + text.offset.Y,
                },
                &text.layout,
                &self.brush,
                D2D1_DRAW_TEXT_OPTIONS_ENABLE_COLOR_FONT,
            );
        }
    }

    pub fn finish(self) -> Result<()> {
        unsafe { self.target.EndDraw(None, None) }
    }
}
