//! 设置页按触发词列出会占用较多位置的候选；沿用后台任务，不阻塞按键。
use freetype_protocol::{CandidateOption, Response};

pub(super) fn catalog(formats: &[String]) -> Response {
    use wowtype_core::datetime::{format_date, DATETIME_FORMATS, TIME_FORMATS};
    let Some(now) = wowtype_core::session::system_time() else {
        return Response::error("无法读取本地时间");
    };
    let dates: Vec<_> = formats.iter().map(String::as_str).collect();
    let mut rows = Vec::new();
    for (kind, group, patterns) in [
        ("date", "日期", dates.as_slice()),
        ("time", "时间", TIME_FORMATS),
        ("datetime", "日期和时间", DATETIME_FORMATS),
    ] {
        for pattern in patterns {
            let text = match format_date(pattern, &now) {
                Ok(text) => text,
                Err(error) => return Response::error(error),
            };
            rows.push(CandidateOption {
                id: format!("{kind}:{pattern}"),
                group: group.into(),
                text,
            });
        }
    }
    for entry in wowtype_core::symbol_candidates::crowded_entries() {
        for symbol in entry.symbols() {
            rows.push(CandidateOption {
                id: format!("symbol:{}:{symbol}", entry.name),
                group: entry.name.into(),
                text: symbol.into(),
            });
        }
    }
    Response {
        candidate_options: Some(rows),
        ..Response::ok()
    }
}
