// Modified by FreeType; compare with WowType 5656e136 for the original implementation.
//! 中英文之间自动补空格（`你好Linux` → `你好 Linux`、`第5章` → `第 5 章`）。
//!
//! 只看「光标前一个字」和「要上屏的第一个字」这一处边界：词里本来就有的字母
//! （`T恤`、`卡拉OK`）不拆开。默认关闭，由外壳决定什么时候问（密码框、网址、
//! 邮箱输入框，读不到光标前文字时都不问）。

/// 汉字和字母之间补空格。
pub const LETTERS: u32 = 1;
/// 汉字和数字之间补空格。
pub const DIGITS: u32 = 2;

/// 是不是汉字（基本区、扩展 A–G、兼容区）。假名、谚文、全角标点都不算。
pub fn is_han(c: char) -> bool {
    matches!(c as u32,
        0x3400..=0x4DBF | 0x4E00..=0x9FFF | 0xF900..=0xFAFF | 0x20000..=0x3134F)
}

fn is_ascii_kind(c: char, flags: u32) -> bool {
    (flags & LETTERS != 0 && c.is_ascii_alphabetic()) || (flags & DIGITS != 0 && c.is_ascii_digit())
}

/// `prev` 是光标前一个字，`next` 是要上屏的第一个字：两者之间要不要补一个空格。
pub fn needs_space(prev: char, next: char, flags: u32) -> bool {
    (is_han(prev) && is_ascii_kind(next, flags)) || (is_ascii_kind(prev, flags) && is_han(next))
}

/// 空白分隔的单个片段是否属于网址、邮箱或文件路径；此类片段内及紧邻续写时不插入中英空格。
pub fn is_url_or_path_token(token: &str) -> bool {
    let trimmed = token.trim_start_matches(|c: char| {
        matches!(
            c,
            '(' | '[' | '{' | '<' | '"' | '\'' | '（' | '【' | '《' | '「' | '“'
        )
    });
    if trimmed.len() < 2 {
        return false;
    }
    let lower = trimmed.to_ascii_lowercase();
    if lower.contains("://")
        || lower.starts_with("mailto:")
        || (lower.starts_with("www.") && lower.len() > 4)
    {
        return true;
    }
    let bytes = trimmed.as_bytes();
    // Windows 盘符路径（C:\...、D:/...）或 UNC 路径（\\server\...）
    if (bytes.len() >= 3
        && bytes[0].is_ascii_alphabetic()
        && bytes[1] == b':'
        && matches!(bytes[2], b'\\' | b'/'))
        || trimmed.starts_with(r"\\")
    {
        return true;
    }
    // 相对路径或 POSIX 路径（./、../、~/、.\、..\、/usr/...）
    if trimmed.starts_with("./")
        || trimmed.starts_with("../")
        || trimmed.starts_with("~/")
        || trimmed.starts_with(r".\")
        || trimmed.starts_with(r"..\")
        || (trimmed.starts_with('/') && bytes.len() >= 2 && bytes[1] != b'/')
    {
        return true;
    }
    // 邮箱（local@domain）
    if let Some((local, domain)) = trimmed.split_once('@') {
        if !local.is_empty()
            && !domain.is_empty()
            && local
                .bytes()
                .all(|b| b.is_ascii_alphanumeric() || matches!(b, b'.' | b'_' | b'-' | b'+'))
            && domain
                .bytes()
                .next()
                .is_some_and(|b| b.is_ascii_alphanumeric())
        {
            return true;
        }
    }
    // 带路径的域名（如 github.com/oubigfa/FreeType）
    if let Some((host, rest)) = trimmed.split_once('/') {
        if !rest.is_empty()
            && host.contains('.')
            && host
                .bytes()
                .all(|b| b.is_ascii_alphanumeric() || matches!(b, b'.' | b'-' | b':'))
            && host
                .bytes()
                .next()
                .is_some_and(|b| b.is_ascii_alphanumeric())
        {
            return true;
        }
    }
    false
}

/// 光标前文最后一个非空白片段是否正处于网址、邮箱或文件路径中。
pub fn ends_with_url_or_path(before: &str) -> bool {
    if before.is_empty() || before.chars().last().is_some_and(char::is_whitespace) {
        return false;
    }
    let token = before
        .rsplit(|c: char| c.is_whitespace())
        .next()
        .unwrap_or("");
    is_url_or_path_token(token)
}

/// 按指定字母/数字开关处理整段文字；显示和上屏共用，不重复或替换已有空白。
pub fn format_text(text: &str, before: Option<char>, flags: u32) -> String {
    let mut out = String::new();
    let mut previous = before;
    for next in text.chars() {
        if previous.is_some_and(|prev| needs_space(prev, next, flags)) {
            out.push(' ');
        }
        out.push(next);
        previous = Some(next);
    }
    out
}

/// 带光标前文上下文的中英自动加空格：处于网址、邮箱或文件路径片段内时不插入空格。
pub fn format_text_with_context(text: &str, before: &str, flags: u32) -> String {
    if flags == 0 || text.is_empty() {
        return text.to_string();
    }
    let mut out = String::with_capacity(text.len());
    let mut token = if before.is_empty() || before.chars().last().is_some_and(char::is_whitespace) {
        String::new()
    } else {
        before
            .rsplit(|c: char| c.is_whitespace())
            .next()
            .unwrap_or("")
            .to_string()
    };
    let mut previous = before.chars().last();
    for next in text.chars() {
        if next.is_whitespace() {
            token.clear();
            out.push(next);
            previous = Some(next);
            continue;
        }
        let in_protected = is_url_or_path_token(&token);
        if !in_protected && previous.is_some_and(|prev| needs_space(prev, next, flags)) {
            // 仅在紧邻非保护片段时补空格，同时开启新词段。
            out.push(' ');
            token.clear();
        }
        out.push(next);
        token.push(next);
        previous = Some(next);
    }
    out
}

/// 对照学习词条时去掉中英边界上的单个空格；不合并英文词，也不跨换行。
pub(crate) fn without_boundary_spaces(text: &str) -> String {
    let mut chars = text.chars().peekable();
    let mut out = String::new();
    let mut previous = None;
    while let Some(next) = chars.next() {
        if next == ' '
            && previous
                .zip(chars.peek().copied())
                .is_some_and(|(prev, after)| needs_space(prev, after, LETTERS | DIGITS))
        {
            continue;
        }
        out.push(next);
        previous = Some(next);
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    const BOTH: u32 = LETTERS | DIGITS;

    #[test]
    fn han_and_ascii() {
        assert!(needs_space('好', 'L', BOTH));
        assert!(needs_space('x', '系', BOTH));
        assert!(needs_space('第', '5', BOTH));
        assert!(needs_space('5', '章', BOTH));
        assert!(needs_space('𠀀', 'a', BOTH), "扩展 B 也是汉字");
    }

    #[test]
    fn flags_are_separate() {
        assert!(needs_space('好', 'L', LETTERS));
        assert!(!needs_space('第', '5', LETTERS));
        assert!(needs_space('第', '5', DIGITS));
        assert!(!needs_space('好', 'L', DIGITS));
        assert!(!needs_space('好', 'L', 0));
    }

    #[test]
    fn leaves_everything_else() {
        assert!(!needs_space('你', '好', BOTH), "纯中文");
        assert!(!needs_space('a', 'b', BOTH), "纯英文");
        assert!(!needs_space(' ', 'a', BOTH), "已经有空格");
        assert!(!needs_space('好', ' ', BOTH));
        assert!(!needs_space('，', 'a', BOTH), "全角标点");
        assert!(!needs_space('好', '.', BOTH), "ASCII 标点");
        assert!(!needs_space('(', '你', BOTH));
        assert!(!needs_space('あ', 'a', BOTH), "假名不算汉字");
        assert!(!needs_space('好', 'ａ', BOTH), "全角字母不算");
    }

    #[test]
    fn protects_urls_emails_and_paths() {
        assert!(ends_with_url_or_path("https://example.com/v1"));
        assert!(ends_with_url_or_path("访问 https://example.com/v1"));
        assert!(ends_with_url_or_path(r"C:\Projects\demo"));
        assert!(ends_with_url_or_path(r"\\server\share\doc2"));
        assert!(ends_with_url_or_path("/usr/local/bin"));
        assert!(ends_with_url_or_path("user@example.com"));
        assert!(!ends_with_url_or_path("https://example.com/v1 "));
        assert!(!ends_with_url_or_path("你好"));

        assert_eq!(
            format_text_with_context("文档", "https://example.com/v1", BOTH),
            "文档"
        );
        assert_eq!(
            format_text_with_context("报告", r"C:\docs\q1", BOTH),
            "报告"
        );
        assert_eq!(
            format_text_with_context("版本2", r"C:\docs\测试", BOTH),
            "版本2"
        );
        assert_eq!(
            format_text_with_context("https://example.com/v1文档", "打开", BOTH),
            " https://example.com/v1文档"
        );
        assert_eq!(format_text_with_context("Linux", "你好", BOTH), " Linux");
    }
}
