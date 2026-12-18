//! 带符号的原样输入，以及邮箱、网址补全：编辑区保留原文，候选只显示补全后缀并上屏完整写法。
//!
//! - 打 `@`：候选只显示 `@qq.com`、`@gmail.com` 等邮箱后缀，选中后上屏 `abc@qq.com`、`abc@gmail.com`……，接着打 `@g` 只留 g 开头的；
//! - 打 `gmail.`、`www.baidu.`：候选只显示 `.com`、`.cn` 等结尾，选中后上屏完整网址/邮箱；`www.baidu.c` 只留 c 开头的；
//! - 有补全时候选只列补全后缀，空格和主键盘数字按序号上屏补全，回车原样上屏，小键盘数字输入正文，
//!   也可用方向键或鼠标选；没有匹配补全时仅保留原样输入且不占用主键盘数字。
//!
//! 什么时候进来由 [`crate::input`] 决定：打 `@`；打到一半按小键盘的点；打的是常见网站名、
//! 英文单词、www 开头时按句号；开启保留英文连接串后，在未选词的字母后打 `-` 或 `_`。

/// 常用邮箱后缀（国内、国际常见的在前）。
pub const EMAIL_DOMAINS: [&str; 16] = [
    "qq.com",
    "163.com",
    "gmail.com",
    "outlook.com",
    "126.com",
    "foxmail.com",
    "hotmail.com",
    "icloud.com",
    "sina.com",
    "yahoo.com",
    "139.com",
    "aliyun.com",
    "sohu.com",
    "live.com",
    "yeah.net",
    "protonmail.com",
];

/// 网址、邮箱结尾。
pub const TLDS: [&str; 10] = [
    "com", "cn", "net", "org", "com.cn", "io", "co", "edu.cn", "gov.cn", "top",
];

/// 按句号就进补全的名字（打完这些再按句号多半是在写网址、邮箱，不是句末）。
const SITE_NAMES: [&str; 40] = [
    "www",
    "gmail",
    "outlook",
    "hotmail",
    "qq",
    "163",
    "126",
    "yahoo",
    "icloud",
    "foxmail",
    "sina",
    "sohu",
    "aliyun",
    "github",
    "gitlab",
    "google",
    "baidu",
    "taobao",
    "tmall",
    "jd",
    "bilibili",
    "zhihu",
    "weibo",
    "youtube",
    "twitter",
    "facebook",
    "microsoft",
    "apple",
    "amazon",
    "live",
    "msn",
    "csdn",
    "douyin",
    "wikipedia",
    "reddit",
    "openai",
    "chatgpt",
    "mail",
    "http",
    "https",
];

/// 这串字母后面按句号要不要进补全。`english`：引擎把它当成英文单词（首选就是它）。
pub fn wants_completion(input: &str, english: bool) -> bool {
    let lower = input.to_ascii_lowercase();
    !lower.is_empty()
        && lower
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b == b'-')
        && (english || SITE_NAMES.contains(&lower.as_str()) || lower.starts_with("www"))
}

/// 能进编辑区的字符：字母、数字和网址、邮箱里常见的符号。
pub fn accepts(c: char) -> bool {
    c.is_ascii_alphanumeric() || "@.-_+/:?=&#%~".contains(c)
}

/// 邮箱、网址补全候选：显示后缀与实际上屏的完整内容分离。
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct RawCandidate {
    pub display: String,
    pub commit: String,
}

/// 编辑区。
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Raw {
    pub text: String,
    pub complete_addresses: bool,
    /// 仅连接串保存进入前的拼音；删回此处时恢复中文选词，不改变邮箱/网址规则。
    pub pinyin: Option<String>,
    /// 光标（全部候选里的序号）。
    pub cursor: usize,
}

impl Raw {
    pub fn new(text: impl Into<String>) -> Self {
        Self {
            text: text.into(),
            complete_addresses: true,
            pinyin: None,
            cursor: 0,
        }
    }

    pub fn push(&mut self, c: char) {
        self.text.push(c);
        self.cursor = 0;
    }

    /// 删最后一个字符；删空了返回 false。
    pub fn pop(&mut self) -> bool {
        self.text.pop();
        self.cursor = 0;
        !self.text.is_empty()
    }

    /// 关闭补全时，连接串里的点号和 @ 也只是正文。
    pub fn completions(&self) -> Vec<RawCandidate> {
        if self.complete_addresses {
            suggestions(&self.text)
        } else {
            Vec::new()
        }
    }

    /// 候选：有补全时仅列补全后缀；没有匹配补全时退回原样输入。
    pub fn candidates(&self) -> Vec<RawCandidate> {
        let items = self.completions();
        if !items.is_empty() {
            return items;
        }
        vec![RawCandidate {
            display: self.text.clone(),
            commit: self.text.clone(),
        }]
    }

    pub fn current(&self) -> String {
        let all = self.candidates();
        all.get(self.cursor.min(all.len() - 1))
            .map(|c| c.commit.clone())
            .unwrap_or_default()
    }

    /// 到了全部候选的两头就停住，不绕到另一头（和主候选列表一致）。
    pub fn move_cursor(&mut self, prev: bool) {
        let n = self.candidates().len();
        self.cursor = if prev {
            self.cursor.saturating_sub(1)
        } else {
            (self.cursor + 1).min(n.saturating_sub(1))
        };
    }
}

/// 补全的写法（不含原样的输入）。
pub fn suggestions(text: &str) -> Vec<RawCandidate> {
    if let Some(at) = text.rfind('@') {
        let (local, domain) = (&text[..at], &text[at + 1..]);
        if domain.contains('.') {
            return complete_tld(text);
        }
        return EMAIL_DOMAINS
            .iter()
            .filter(|d| d.starts_with(domain) && **d != domain)
            .map(|d| RawCandidate {
                display: format!("@{d}"),
                commit: format!("{local}@{d}"),
            })
            .collect();
    }
    if text.contains('.') {
        return complete_tld(text);
    }
    Vec::new()
}

/// 最后一个点后面补上常见结尾：`gmail.` → 显示 `.com`、上屏 `gmail.com`；`www.baidu.c` → `.com`、`.cn` 等。
fn complete_tld(text: &str) -> Vec<RawCandidate> {
    let Some(dot) = text.rfind('.') else {
        return Vec::new();
    };
    let (head, tail) = (&text[..dot], &text[dot + 1..]);
    if head.is_empty() || head.ends_with('@') || TLDS.contains(&tail) {
        return Vec::new();
    }
    TLDS.iter()
        .filter(|t| t.starts_with(tail) && **t != tail)
        .map(|t| RawCandidate {
            display: format!(".{t}"),
            commit: format!("{head}.{t}"),
        })
        .collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    fn displays(items: &[RawCandidate]) -> Vec<&str> {
        items.iter().map(|c| c.display.as_str()).collect()
    }

    fn commits(items: &[RawCandidate]) -> Vec<&str> {
        items.iter().map(|c| c.commit.as_str()).collect()
    }

    #[test]
    fn at_lists_mail_domains_and_filters() {
        let raw = Raw::new("@");
        let all = raw.candidates();
        assert!(!raw.completions().is_empty());
        assert_eq!(all[0].display, "@qq.com");
        assert_eq!(all[0].commit, "@qq.com");
        assert!(all
            .iter()
            .any(|c| c.display == "@gmail.com" && c.commit == "@gmail.com"));
        assert_eq!(all.len(), EMAIL_DOMAINS.len());

        let raw = Raw::new("abc@g");
        let all = raw.candidates();
        assert!(!raw.completions().is_empty());
        assert_eq!(displays(&all), vec!["@gmail.com"]);
        assert_eq!(commits(&all), vec!["abc@gmail.com"]);

        let done = Raw::new("abc@qq.com");
        assert!(done.completions().is_empty(), "写完了就不补");
        assert_eq!(displays(&done.candidates()), vec!["abc@qq.com"]);
        assert_eq!(commits(&done.candidates()), vec!["abc@qq.com"]);
    }

    #[test]
    fn dot_completes_tld() {
        let raw = Raw::new("gmail.");
        let all = raw.candidates();
        assert!(!raw.completions().is_empty());
        assert_eq!(all[0].display, ".com");
        assert_eq!(all[0].commit, "gmail.com");

        let all = Raw::new("www.baidu.c").candidates();
        assert_eq!(displays(&all), vec![".com", ".cn", ".com.cn", ".co"]);
        assert_eq!(
            commits(&all),
            vec![
                "www.baidu.com",
                "www.baidu.cn",
                "www.baidu.com.cn",
                "www.baidu.co"
            ]
        );

        let all = Raw::new("a@company.").candidates();
        assert_eq!(all[0].display, ".com");
        assert_eq!(all[0].commit, "a@company.com");

        let dot = Raw::new(".");
        assert!(dot.completions().is_empty());
        assert_eq!(displays(&dot.candidates()), vec!["."]);
        assert_eq!(commits(&dot.candidates()), vec!["."]);
    }

    #[test]
    fn cursor_stops_at_ends_and_resets() {
        let mut raw = Raw::new("x@");
        raw.move_cursor(true);
        assert_eq!(
            raw.current(),
            format!("x@{}", EMAIL_DOMAINS[0]),
            "开头往前按应停在第一项"
        );
        for _ in 0..EMAIL_DOMAINS.len() + 2 {
            raw.move_cursor(false);
        }
        assert_eq!(
            raw.current(),
            format!("x@{}", EMAIL_DOMAINS[EMAIL_DOMAINS.len() - 1])
        );
        raw.move_cursor(true);
        assert_eq!(
            raw.current(),
            format!("x@{}", EMAIL_DOMAINS[EMAIL_DOMAINS.len() - 2])
        );
        raw.push('q');
        assert_eq!(raw.cursor, 0);
        assert!(raw.pop());
        assert!(raw.pop());
        assert!(!raw.pop());
    }

    #[test]
    fn completion_trigger() {
        assert!(wants_completion("gmail", false));
        assert!(wants_completion("WWW", false));
        assert!(wants_completion("hello", true));
        assert!(!wants_completion("nihao", false));
        assert!(!wants_completion("", true));
        assert!(accepts('@') && accepts('7') && !accepts(','));
    }
}
