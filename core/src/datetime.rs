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
        let (kind, formats) = match normalize_key(key).as_str() {
            "shijian" | "sj" | "time" => ("time", TIME_FORMATS),
            "xingqi" => ("weekday", WEEKDAY_FORMATS),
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
        "xingqi" => Some("星期"),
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
        "xingqi" => WEEKDAY_FORMATS
            .iter()
            .filter_map(|f| format_date(f, now).ok())
            .collect(),
        _ => Vec::new(),
    }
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
        let sunday = LocalTime {
            weekday: 0,
            ..now()
        };
        assert_eq!(candidates("xingqi", &sunday)[0], "星期日");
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
