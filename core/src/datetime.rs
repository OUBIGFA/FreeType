// Modified by FreeType; compare with WowType 5656e136 for the original implementation.
//! 日期、时间候选：打 riqi / shijian / xingqi（或英文 date / time）时，在首选词后面
//! 给出当前日期、时间的几种写法。
//!
//! rq、sj 与完整名称共用结果；日期偏好按格式保存，不把每天的日期学成普通词。
//! 当前时间由调用方（输入法插件）按本地时区传进来，这里不读系统时钟，方便测试。

/// 本地时间。weekday：0 = 星期日，1 = 星期一 …… 6 = 星期六。
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct LocalTime {
    pub year: i32,
    pub month: u32,
    pub day: u32,
    pub hour: u32,
    pub minute: u32,
    pub second: u32,
    pub weekday: u32,
}

const WEEKDAYS: [&str; 7] = ["日", "一", "二", "三", "四", "五", "六"];

pub const MAX_DATE_FORMATS: usize = 32;
pub(crate) const DATE_HISTORY: &str = "datetime:date";

pub const TIME_FORMATS: &[&str] = &[
    "%H:%M",
    "%H:%M:%S",
    "%Y-%m-%d %H:%M",
    "%Y-%m-%d %H:%M:%S",
    "%-H时%-M分",
    "%Y年%-m月%-d日 %H:%M",
];
pub const DATETIME_FORMATS: &[&str] = &[
    "%Y年%-m月%-d日 %H:%M",
    "%Y-%m-%d %H:%M:%S",
    "%Y-%m-%d %H:%M",
    "%Y/%m/%d %H:%M",
];
pub const WEEKDAY_FORMATS: &[&str] = &["星期{星期}", "周{星期}"];

pub fn default_date_formats() -> Vec<String> {
    [
        "%Y年%-m月%-d日",
        "%Y-%m-%d",
        "%Y/%m/%d",
        "%Y.%m.%d",
        "%Y%m%d",
        "%-m月%-d日",
        "%Y年%-m月%-d日 星期{星期}",
    ]
    .into_iter()
    .map(str::to_owned)
    .collect()
}

pub fn normalize_key(key: &str) -> String {
    key.chars()
        .filter(|c| !matches!(c, '\'' | ' '))
        .flat_map(char::to_lowercase)
        .collect()
}

pub fn is_date_key(key: &str) -> bool {
    matches!(key, "riqi" | "rq" | "date")
}

/// Reuse Chrono's checked strftime parser; locale-independent Chinese weekday is explicit.
pub fn format_date(pattern: &str, now: &LocalTime) -> Result<String, String> {
    use chrono::{
        format::{Item, StrftimeItems},
        NaiveDate,
    };
    use std::fmt::Write;
    if pattern.is_empty() || pattern.chars().count() > 128 || pattern.chars().any(char::is_control)
    {
        return Err("每个格式需有 1–128 个字符，且不能换行".into());
    }
    let pattern = pattern.replace("{星期}", WEEKDAYS[(now.weekday % 7) as usize]);
    let items: Vec<_> = StrftimeItems::new(&pattern).collect();
    if items.iter().any(|item| matches!(item, Item::Error)) {
        return Err("日期格式无效，请检查 % 后的格式符".into());
    }
    let date = NaiveDate::from_ymd_opt(now.year, now.month, now.day)
        .and_then(|d| d.and_hms_opt(now.hour, now.minute, now.second))
        .ok_or("当前日期或时间无效")?;
    let mut text = String::new();
    write!(&mut text, "{}", date.format_with_items(items.iter()))
        .map_err(|_| "该格式需要时区等未提供的信息")?;
    if text.trim().is_empty() || text.chars().any(char::is_control) || text.chars().count() > 256 {
        return Err("日期结果为空、过长或包含换行".into());
    }
    Ok(text)
}

pub fn validate_date_formats(formats: &[String]) -> Result<(), String> {
    if formats.is_empty() || formats.len() > MAX_DATE_FORMATS {
        return Err(format!("请保留 1–{MAX_DATE_FORMATS} 个日期格式"));
    }
    let now = LocalTime {
        year: 2026,
        month: 12,
        day: 1,
        hour: 9,
        minute: 5,
        second: 7,
        weekday: 2,
    };
    for (index, format) in formats.iter().enumerate() {
        format_date(format, &now).map_err(|error| format!("第 {} 行：{error}", index + 1))?;
        if formats[..index].contains(format) {
            return Err(format!("第 {} 行：格式重复", index + 1));
        }
    }
    Ok(())
}

impl crate::Engine {
    /// 使用格式标识而非当天的结果，避免日期变化后用户勾选失效。
    pub fn set_hidden_candidate_options(&self, formats: &[String]) {
        *self.hidden_candidate_options.write().unwrap() = formats.iter().cloned().collect();
    }

    pub(crate) fn time_candidates(&self, key: &str, now: &LocalTime) -> Vec<String> {
        let normalized = normalize_key(key);
        if normalized == "nongli" {
            return lunar_candidates(now);
        }
        let (kind, formats) = match normalized.as_str() {
            "shijian" | "sj" | "time" => ("time", TIME_FORMATS),
            "rqsj" | "riqishijian" | "datetime" => ("datetime", DATETIME_FORMATS),
            "xingqi" | "day" => ("weekday", WEEKDAY_FORMATS),
            _ => return Vec::new(),
        };
        let hidden = self.hidden_candidate_options.read().unwrap();
        formats
            .iter()
            .filter(|f| !hidden.contains(&format!("{kind}:{f}")))
            .filter_map(|f| format_date(f, now).ok())
            .collect()
    }

    pub fn set_date_formats(&self, formats: &[String]) -> Result<(), String> {
        validate_date_formats(formats)?;
        *self.date_formats.write().unwrap() = formats.to_vec();
        Ok(())
    }

    pub fn set_symbol_suggest(&self, enabled: bool) {
        self.symbol_suggest
            .store(enabled, std::sync::atomic::Ordering::Relaxed);
    }

    pub(crate) fn date_candidates(&self, now: &LocalTime) -> Vec<(String, String)> {
        let formats = self.date_formats.read().unwrap();
        let hidden = self.hidden_candidate_options.read().unwrap();
        let history = self.code_choices.read().unwrap();
        let mut ranked: Vec<_> = formats
            .iter()
            .filter(|f| !hidden.contains(&format!("date:{f}")))
            .map(|f| {
                (
                    f,
                    history
                        .get(DATE_HISTORY, f)
                        .map_or(0.0, |entry| entry.count),
                )
            })
            .collect();
        // Stable sort keeps the configured order for formats with equal usage.
        ranked.sort_by(|a, b| b.1.total_cmp(&a.1));
        let mut result = Vec::new();
        for (format, _) in ranked {
            if let Ok(text) = format_date(format, now) {
                if !result.iter().any(|(_, existing)| *existing == text) {
                    result.push((format.clone(), text));
                }
            }
        }
        result
    }

    pub(crate) fn record_date_format(&self, format: &str) {
        // Reuse the learning journal and background snapshot writer, without aging preferences.
        let mut codes = self.code_choices.write().unwrap();
        let before = codes.get(DATE_HISTORY, format);
        let after = crate::HistoryEntry {
            count: before.map_or(1.0, |entry| entry.count + 1.0),
            last_used_ms: crate::now_ms(),
        };
        codes.insert(DATE_HISTORY.into(), format.into(), after);
        self.note_learning(crate::learn::Change::Code(
            DATE_HISTORY.into(),
            format.into(),
            before,
            after,
        ));
    }
}

/// 触发词本身是哪个词（riqi -> 日期）：日期时间的写法挂在它后面，它要排第一。英文触发词没有。
pub fn trigger_word(key: &str) -> Option<&'static str> {
    match key {
        "riqi" | "rq" => Some("日期"),
        "shijian" | "sj" => Some("时间"),
        "rqsj" | "riqishijian" => Some("日期时间"),
        "xingqi" => Some("星期"),
        "nongli" => Some("农历"),
        _ => None,
    }
}

/// 触发词（拼音或英文，小写、不带隔音符）对应的候选；不是触发词时返回空。
pub fn candidates(key: &str, now: &LocalTime) -> Vec<String> {
    let key: String = key
        .chars()
        .filter(|c| !matches!(c, '\'' | ' '))
        .flat_map(char::to_lowercase)
        .collect();
    let LocalTime {
        year: y,
        month: mo,
        day: d,
        weekday,
        ..
    } = *now;
    let week = WEEKDAYS[(weekday % 7) as usize];
    match key.as_str() {
        "riqi" | "rq" | "date" => vec![
            format!("{y}年{mo}月{d}日"),
            format!("{y}-{mo:02}-{d:02}"),
            format!("{y}/{mo:02}/{d:02}"),
            format!("{y}.{mo:02}.{d:02}"),
            format!("{y}{mo:02}{d:02}"),
            format!("{mo}月{d}日"),
            format!("{y}年{mo}月{d}日 星期{week}"),
        ],
        "shijian" | "sj" | "time" => TIME_FORMATS
            .iter()
            .filter_map(|f| format_date(f, now).ok())
            .collect(),
        "rqsj" | "riqishijian" | "datetime" => DATETIME_FORMATS
            .iter()
            .filter_map(|f| format_date(f, now).ok())
            .collect(),
        "xingqi" | "day" => WEEKDAY_FORMATS
            .iter()
            .filter_map(|f| format_date(f, now).ok())
            .collect(),
        "nongli" => lunar_candidates(now),
        _ => Vec::new(),
    }
}

/// 1900–2100 年农历压缩表（每位含义：bit 0..3 闰月，bit 4..15 正月至腊月大小月，bit 16 闰月大小月）。
const LUNAR_INFO: [u32; 201] = [
    0x04bd8, 0x04ae0, 0x0a570, 0x054d5, 0x0d260, 0x0d950, 0x16554, 0x056a0, 0x09ad0, 0x055d2,
    0x04ae0, 0x0a5b6, 0x0a4d0, 0x0d250, 0x1d255, 0x0b540, 0x0d6a0, 0x0ada2, 0x095b0, 0x14977,
    0x04970, 0x0a4b0, 0x0b4b5, 0x06a50, 0x06d40, 0x1ab54, 0x02b60, 0x09570, 0x052f2, 0x04970,
    0x06566, 0x0d4a0, 0x0ea50, 0x06e95, 0x05ad0, 0x02b60, 0x186e3, 0x092e0, 0x1c8d7, 0x0c950,
    0x0d4a0, 0x1d8a6, 0x0b550, 0x056a0, 0x1a5b4, 0x025d0, 0x092d0, 0x0d2b2, 0x0a950, 0x0b557,
    0x06ca0, 0x0b550, 0x15355, 0x04da0, 0x0a5b0, 0x14573, 0x052b0, 0x0a9a8, 0x0e950, 0x06aa0,
    0x0aea6, 0x0ab50, 0x04b60, 0x0aae4, 0x0a570, 0x05260, 0x0f263, 0x0d950, 0x05b57, 0x056a0,
    0x096d0, 0x04dd5, 0x04ad0, 0x0a4d0, 0x0d4d4, 0x0d250, 0x0d558, 0x0b540, 0x0b6a0, 0x195a6,
    0x095b0, 0x049b0, 0x0a974, 0x0a4b0, 0x0b27a, 0x06a50, 0x06d40, 0x0af46, 0x0ab60, 0x09570,
    0x04af5, 0x04970, 0x064b0, 0x074a3, 0x0ea50, 0x06b58, 0x05ac0, 0x0ab60, 0x096d5, 0x092e0,
    0x0c960, 0x0d954, 0x0d4a0, 0x0da50, 0x07552, 0x056a0, 0x0abb7, 0x025d0, 0x092d0, 0x0cab5,
    0x0a950, 0x0b4a0, 0x0baa4, 0x0ad50, 0x055d9, 0x04ba0, 0x0a5b0, 0x15176, 0x052b0, 0x0a930,
    0x07954, 0x06aa0, 0x0ad50, 0x05b52, 0x04b60, 0x0a6e6, 0x0a4e0, 0x0d260, 0x0ea65, 0x0d530,
    0x05aa0, 0x076a3, 0x096d0, 0x04afb, 0x04ad0, 0x0a4d0, 0x1d0b6, 0x0d250, 0x0d520, 0x0dd45,
    0x0b5a0, 0x056d0, 0x055b2, 0x049b0, 0x0a577, 0x0a4b0, 0x0aa50, 0x1b255, 0x06d20, 0x0ada0,
    0x14b63, 0x09370, 0x049f8, 0x04970, 0x064b0, 0x168a6, 0x0ea50, 0x06b20, 0x1a6c4, 0x0aae0,
    0x092e0, 0x0d2e3, 0x0c960, 0x0d557, 0x0d4a0, 0x0da50, 0x05d55, 0x056a0, 0x0a6d0, 0x055d4,
    0x052d0, 0x0a9b8, 0x0a950, 0x0b4a0, 0x0b6a6, 0x0ad50, 0x055a0, 0x0aba4, 0x0a5b0, 0x052b0,
    0x0b273, 0x06930, 0x07337, 0x06aa0, 0x0ad50, 0x14b55, 0x04b60, 0x0a570, 0x054e4, 0x0d160,
    0x0e968, 0x0d520, 0x0daa0, 0x16aa6, 0x056d0, 0x04ae0, 0x0a9d4, 0x0a4d0, 0x0d150, 0x0f252,
    0x0d520,
];

fn lunar_candidates(now: &LocalTime) -> Vec<String> {
    const STEMS: [&str; 10] = ["甲", "乙", "丙", "丁", "戊", "己", "庚", "辛", "壬", "癸"];
    const BRANCHES: [&str; 12] = [
        "子", "丑", "寅", "卯", "辰", "巳", "午", "未", "申", "酉", "戌", "亥",
    ];
    const MONTHS: [&str; 12] = [
        "正", "二", "三", "四", "五", "六", "七", "八", "九", "十", "十一", "腊",
    ];
    const TENS: [&str; 4] = ["初", "十", "廿", "三"];
    const ONES: [&str; 10] = ["日", "一", "二", "三", "四", "五", "六", "七", "八", "九"];
    let Some(date) = chrono::NaiveDate::from_ymd_opt(now.year, now.month, now.day) else {
        return Vec::new();
    };
    let base = chrono::NaiveDate::from_ymd_opt(1900, 1, 31).unwrap();
    let mut offset = (date - base).num_days();
    if offset < 0 {
        return Vec::new();
    }
    let mut year_idx = None;
    for (idx, &info) in LUNAR_INFO.iter().enumerate() {
        let mut days = 348 + i64::from(((info >> 4) & 0xfff).count_ones());
        if info & 0xf != 0 {
            days += if info & 0x10000 != 0 { 30 } else { 29 };
        }
        if offset < days {
            year_idx = Some(idx);
            break;
        }
        offset -= days;
    }
    let Some(idx) = year_idx else {
        return Vec::new();
    };
    let info = LUNAR_INFO[idx];
    let leap = (info & 0xf) as usize;
    let mut chosen = None;
    for month in 1..=12usize {
        let normal_days = if info & (0x10000 >> month) != 0 {
            30
        } else {
            29
        };
        if offset < normal_days {
            chosen = Some((month, false, (offset + 1) as usize));
            break;
        }
        offset -= normal_days;
        if month == leap {
            let leap_days = if info & 0x10000 != 0 { 30 } else { 29 };
            if offset < leap_days {
                chosen = Some((month, true, (offset + 1) as usize));
                break;
            }
            offset -= leap_days;
        }
    }
    let Some((month, is_leap, day)) = chosen else {
        return Vec::new();
    };
    let year = 1900 + idx;
    let ganzhi = format!("{}{}", STEMS[(year - 4) % 10], BRANCHES[(year - 4) % 12]);
    let day_str = match day {
        10 => "初十".to_string(),
        20 => "二十".to_string(),
        30 => "三十".to_string(),
        d => format!("{}{}", TENS[d / 10], ONES[d % 10]),
    };
    let md = format!(
        "{}{}月{day_str}",
        if is_leap { "闰" } else { "" },
        MONTHS[month - 1]
    );
    vec![format!("{ganzhi}年{md}"), format!("农历{md}"), md]
}

#[cfg(test)]
mod tests {
    use super::*;

    fn now() -> LocalTime {
        LocalTime {
            year: 2026,
            month: 11,
            day: 10,
            hour: 9,
            minute: 5,
            second: 1,
            weekday: 2,
        }
    }

    #[test]
    fn date_formats() {
        let c = candidates("riqi", &now());
        assert_eq!(c[0], "2026年11月10日");
        assert!(c.contains(&"2026-11-10".to_string()));
        assert!(c.contains(&"2026/11/10".to_string()));
        assert!(c.contains(&"2026.11.10".to_string()));
        assert!(c.contains(&"20261110".to_string()));
        assert!(c.contains(&"2026年11月10日 星期二".to_string()));
        assert_eq!(candidates("date", &now()), c);
        assert_eq!(candidates("ri'qi", &now()), c);
    }

    #[test]
    fn time_formats() {
        let c = candidates("shijian", &now());
        assert_eq!(c[0], "09:05");
        assert!(c.contains(&"09:05:01".to_string()));
        assert!(c.contains(&"2026-11-10 09:05".to_string()));
        assert!(c.contains(&"9时5分".to_string()));
        assert_eq!(candidates("TIME", &now()), c);
    }

    #[test]
    fn weekday() {
        assert_eq!(candidates("xingqi", &now()), vec!["星期二", "周二"]);
        assert_eq!(candidates("day", &now()), vec!["星期二", "周二"]);
        let sunday = LocalTime {
            weekday: 0,
            ..now()
        };
        assert_eq!(candidates("xingqi", &sunday)[0], "星期日");
    }

    #[test]
    fn combined_datetime_and_lunar() {
        let dt = candidates("rqsj", &now());
        assert!(dt.contains(&"2026-11-10 09:05:01".to_string()), "{dt:?}");
        assert_eq!(candidates("datetime", &now()), dt);
        assert_eq!(candidates("riqishijian", &now()), dt);
        assert_eq!(trigger_word("rqsj"), Some("日期时间"));
        assert_eq!(trigger_word("nongli"), Some("农历"));
        assert_eq!(
            candidates("nongli", &now()),
            vec!["丙午年十月初二", "农历十月初二", "十月初二"]
        );
        let leap = LocalTime {
            year: 2025,
            month: 7,
            day: 25,
            ..now()
        };
        assert_eq!(candidates("nongli", &leap)[0], "乙巳年闰六月初一");
        let jan = LocalTime {
            year: 2026,
            month: 1,
            day: 1,
            ..now()
        };
        assert_eq!(candidates("nongli", &jan)[0], "乙巳年十一月十三");
        for (year, month, day) in [(1800, 1, 1), (2200, 1, 1), (2026, 2, 30)] {
            assert!(candidates(
                "nongli",
                &LocalTime {
                    year,
                    month,
                    day,
                    ..now()
                }
            )
            .is_empty());
        }
    }

    #[test]
    fn abbreviations_do_not_trigger() {
        assert_eq!(candidates("rq", &now()), candidates("riqi", &now()));
        assert_eq!(candidates("sj", &now()), candidates("shijian", &now()));
        for key in ["xq", "riq", "shij", "dat", ""] {
            assert!(candidates(key, &now()).is_empty(), "{key} 不该出日期时间");
        }
    }
}
