//! 一个输入框的状态和按键规则。
//!
//! 核心的会话（`wowtype_core::session::Session`）管拼音、候选、选词和学习；这里补上外壳的规则
//! （Linux 版在 fcitx5 外壳里）：
//!
//! - 中 / 英两种状态，英文状态下按键交给应用（自动加空格打开时除外）；
//! - 中文标点：没在组字时按规则转换（数字后面原样、引号左右交替）；组字时先上屏候选再上屏标点；
//!   成对标点补全（（ “ 《 【 补上另一半，光标停在中间）；
//! - 工具栏（v + 空格）、表情面板（[`crate::tools`]）；
//! - 邮箱、网址补全（[`crate::raw`]）；
//! - 中英文之间自动加空格；
//! - 上屏联想：选的词上屏以后接着给出常跟在它后面的词（设置里打开才有，见 `ClientState::predict`）；
//! - 组字时会话不认的键一律吃掉，不让它漏给应用。

use freetype_protocol::{keysym, modifier, Config, Frame, Key, Mode, Panel};
use std::time::{Duration, Instant};
use wowtype_core::autospace;
use wowtype_core::predict::Prediction;
use wowtype_core::session::{self, CandidateKind, KeyAction, Session};
use wowtype_core::symbols;
use wowtype_core::Engine;

use crate::lookup_mode::{Action as LookupAction, Kind as LookupKind, LookupMode};
use crate::raw::{self, Raw};
use crate::tools::{self, Outcome, Page, Sources, Tool};

/// 光标前记多少个字当上文。
const CONTEXT_CHARS: usize = 30;
/// 标点上屏前最多连按几次空格把句首词选完。
const MAX_HEAD_COMMITS: usize = 32;
/// 只比较两次按键的间隔，不等待计时器，不延迟第一次翻页。
const SYMBOL_DOUBLE_PRESS: Duration = Duration::from_millis(400);

/// 成对标点：左半边 → 右半边。
const PAIRS: [(&str, &str); 7] = [
    ("（", "）"),
    ("【", "】"),
    ("《", "》"),
    ("「", "」"),
    ("“", "”"),
    ("‘", "’"),
    ("『", "』"),
];

/// 处理按键时要用的东西（宿主每次给）。
pub struct Env<'a> {
    pub config: &'a Config,
    pub mode: Mode,
    pub engine: Option<&'a Engine>,
    /// 工具栏常用语的完整内容，不包含按编码匹配的快捷短语。
    pub phrases: &'a [String],
    pub recent_emoji: &'a [String],
}

impl Env<'_> {
    fn sources(&self) -> Sources<'_> {
        Sources {
            engine: self.engine,
            phrases: self.phrases,
            recent: self.recent_emoji,
            clipboard_on: self.config.clipboard_history,
        }
    }

    fn autospace_flags(&self) -> u32 {
        autospace_flags(self.config)
    }

    fn shuangpin(&self) -> bool {
        self.engine.is_some_and(|e| e.config().shuangpin)
    }
}

/// 设置列表的字词显示与实际输入共用同一组空格开关。
pub(crate) fn autospace_flags(config: &Config) -> u32 {
    if !config.autospace {
        return 0;
    }
    let mut flags = 0;
    if config.autospace_letters {
        flags |= autospace::LETTERS;
    }
    if config.autospace_digits {
        flags |= autospace::DIGITS;
    }
    flags
}

/// 按键的结果：给 DLL 的应答，加上宿主要做的事。
#[derive(Default)]
pub struct Out {
    pub frame: Frame,
    /// 上屏了一个 emoji（记进最近用过的）。
    pub emoji: Option<String>,
    /// 忘掉了学过的词（马上存盘）。
    pub forgot: bool,
}

#[derive(Clone)]
pub struct ClientState {
    pub session: Session<'static>,
    /// 这个输入框里光标前的字（上屏的字，或 DLL 读到的）。
    pub context: String,
    /// 宿主最近确认的正文；只忽略与上屏前完全相同的迟到文本，空正文表示输入框已清空。
    reported_context: Option<String>,
    committed_from: Option<String>,
    /// 双引号、单引号上一次给的是不是左引号（没开成对补全时左右交替）。
    quote_open: [bool; 2],
    pub tool: Option<Tool>,
    pub raw: Option<Raw>,
    pending_symbol: Option<(u32, Instant)>,
    /// 刚因数字后规则而按半角上屏的 ASCII 标点（立即退格并重打时改出中文全角）。
    numeric_halfwidth: Option<char>,
    /// 刚刚被退格删掉的数字后半角标点；下一次紧接重打同一个标点时输出全角。
    halfwidth_undone: Option<char>,
    pub lookup: Option<LookupMode>,
    /// 上屏联想：刚上屏的词后面常接的词，候选窗正显示着。
    ///
    /// 这时没有在组字。数字键、空格或左右方向键（各有开关）选词，鼠标也能选；
    /// 确认后上屏、记下搭配、接着联想。Esc 收起；别的键先收起再照常处理。
    /// 光标前的字一变（[`ClientState::remember`]、[`ClientState::set_before`]）就作废。
    predict: Option<Vec<Prediction>>,
    /// 联想词当前的高亮位置；只在新一轮联想开始时归零，移动高亮不学习也不上屏。
    predict_cursor: usize,
    /// 应用的程序名（按应用记中英文时用）。
    pub app: String,
}

fn shown_text(text: &str) -> String {
    text.replace('\n', "⏎").replace('\t', "⇥")
}

fn utf16_len(text: &str) -> usize {
    text.encode_utf16().count()
}

fn printable(key: &Key) -> Option<char> {
    if key.modifiers & (modifier::CTRL | modifier::ALT | modifier::SUPER) != 0 {
        return None;
    }
    char::from_u32(key.keysym).filter(|c| c.is_ascii_graphic())
}

/// 可见的 ASCII 标点（字母、数字以外）。
fn punct_char(key: &Key) -> Option<char> {
    printable(key).filter(|c| !c.is_ascii_alphanumeric())
}

/// 小键盘数字键对应的字符。
fn keypad_digit(key: &Key) -> Option<char> {
    (keysym::KP_0..=keysym::KP_9)
        .contains(&key.keysym)
        .then(|| char::from(b'0' + (key.keysym - keysym::KP_0) as u8))
}

pub fn session_config(config: &Config) -> session::Config {
    session::Config {
        sentence_editor: config.sentence_editor,
        page_size: config.page_size as usize,
        calculator: config.calculator,
        date_time: config.date_time,
        emoji_suggest: config.emoji_suggest,
        horizontal: config.horizontal,
        page_keys: config.page_keys,
        select_keys: match config.select_keys.as_str() {
            "semicolon" => session::SelectKeys::Semicolon,
            "quote" => session::SelectKeys::SemicolonQuote,
            _ => session::SelectKeys::Off,
        },
        pick_char: config.pick_char,
        arrow_keys: match config.arrow_keys.as_str() {
            "caret" => session::ArrowKeys::Caret,
            _ => session::ArrowKeys::Candidates,
        },
        shuangpin_keys: config.shuangpin_show_keys,
        numpad_digits: config.numpad_digits,
    }
}

impl ClientState {
    pub fn open_lookup(&mut self, kind: LookupKind, env: &Env) -> Out {
        if self.session.learning_disabled() {
            return self.current(false, env);
        }
        let same = self
            .lookup
            .as_ref()
            .is_some_and(|lookup| lookup.kind == kind);
        self.clear();
        if same {
            return self.current(true, env);
        }
        if env.engine.and_then(Engine::input_tools).is_none() {
            let mut out = self.current(true, env);
            out.frame.hint = Some("查询词典未就绪；请检查安装数据".into());
            return out;
        }
        self.lookup = Some(LookupMode::new(kind));
        self.current(true, env)
    }

    fn lookup_action(&mut self, action: LookupAction, env: &Env) -> Out {
        match action {
            LookupAction::Stay => self.current(true, env),
            LookupAction::Close => {
                self.lookup = None;
                self.current(true, env)
            }
            LookupAction::Pass => self.current(false, env),
            LookupAction::Commit { text, learn } => {
                let english = self
                    .lookup
                    .as_ref()
                    .is_some_and(|lookup| lookup.kind == LookupKind::English);
                if learn {
                    self.session.learn_external_word(
                        text.trim(),
                        &wowtype_core::input_tools::letters(text.trim()),
                    );
                }
                self.lookup = if english {
                    Some(LookupMode::new(LookupKind::English))
                } else {
                    None
                };
                // 英文的补空格是独立开关；查询注解从来不进入提交路径。
                self.remember(&text);
                let mut out = self.current(true, env);
                if !text.is_empty() {
                    out.frame.commit = Some(text);
                }
                out.frame.undo_learning = learn && self.session.has_commit_learning();
                out
            }
        }
    }

    pub fn new(engine: Option<&'static Engine>, config: &Config, app: String) -> Self {
        let mut session = Session::new();
        session.set_engine(engine);
        session.configure(session_config(config));
        Self {
            session,
            context: String::new(),
            reported_context: None,
            committed_from: None,
            quote_open: [false; 2],
            tool: None,
            raw: None,
            pending_symbol: None,
            numeric_halfwidth: None,
            halfwidth_undone: None,
            lookup: None,
            predict: None,
            predict_cursor: 0,
            app,
        }
    }

    pub(crate) fn set_sensitive(&mut self, active: bool) {
        self.clear();
        self.set_before("");
        self.session.set_no_learn(active);
    }

    /// 浏览器无痕/隐私窗口（`IS_PRIVATE`）：允许正常组字与选词，但禁止落盘学习与诊断追踪。
    pub(crate) fn set_private(&mut self, active: bool) {
        self.session.set_no_learn(active);
    }

    /// 在组字、开着面板或邮箱补全。
    pub fn busy(&self) -> bool {
        self.session.composing()
            || self.tool.is_some()
            || self.raw.is_some()
            || self.lookup.is_some()
    }

    pub fn vim_escape_idle(&self) -> bool {
        !self.busy() && self.predict.is_none()
    }

    fn prev(&self) -> Option<char> {
        self.context.chars().last()
    }

    /// 光标前的字（DLL 读到的）。
    pub fn set_before(&mut self, before: &str) {
        let n = before.chars().count();
        let context: String = before
            .chars()
            .skip(n.saturating_sub(CONTEXT_CHARS))
            .collect();
        if !context.is_empty()
            && context != self.context
            && self.committed_from.as_ref() == Some(&context)
        {
            return;
        }
        self.committed_from = None;
        self.reported_context = Some(context.clone());
        if context != self.context {
            // 光标挪走了、应用里的字变了：联想词不再接得上
            self.predict = None;
        }
        self.context = context;
        self.session.set_context(&self.context.clone());
    }

    pub fn remember(&mut self, text: &str) {
        self.predict = None;
        self.context.push_str(text);
        let n = self.context.chars().count();
        if n > CONTEXT_CHARS {
            self.context = self.context.chars().skip(n - CONTEXT_CHARS).collect();
        }
        self.session.set_context(&self.context.clone());
    }

    /// 上屏一段字：交界和段内的中英混输共用同一规则（避开网址与路径），再记进上文。
    fn emit(&mut self, text: &str, env: &Env) -> String {
        let out = autospace::format_text_with_context(text, &self.context, env.autospace_flags());
        self.committed_from = self.reported_context.clone();
        self.remember(&out);
        out
    }

    /// 收起上屏联想（换了输入框）。
    pub fn dismiss_prediction(&mut self) {
        self.predict = None;
    }

    pub fn focus_context(&mut self) {
        self.committed_from = None;
    }

    /// 还作数的联想词：关了开关、切到英文（含大写锁定）就作废。
    fn live_prediction(&mut self, env: &Env) -> Option<&[Prediction]> {
        if !env.config.predict_next || env.mode != Mode::Chinese {
            self.predict = None;
        }
        self.predict.as_deref()
    }

    /// 刚上屏了字：按新的上文准备联想词（没开、没有可联想的就没有）。
    fn start_prediction(&mut self, env: &Env) {
        self.predict = None;
        self.predict_cursor = 0;
        if !env.config.predict_next || env.mode != Mode::Chinese || self.busy() {
            return;
        }
        let items = self.session.predictions(env.config.page_size as usize);
        self.predict = (!items.is_empty()).then_some(items);
    }

    /// 联想词画进应答（没在组字、没开面板时）。
    fn show_prediction(&mut self, frame: &mut Frame, env: &Env) {
        if self.busy() {
            return;
        }
        let Some(items) = self.live_prediction(env) else {
            return;
        };
        frame.candidates = items.iter().map(|item| shown_text(&item.text)).collect();
        // 数字键不选词时不标序号；空格或方向键选词时显示当前高亮
        frame.labels = if env.config.predict_digits {
            Vec::new()
        } else {
            vec![String::new(); items.len()]
        };
        frame.cursor =
            (env.config.predict_space || env.config.predict_arrows).then_some(self.predict_cursor);
        frame.predict_double_space = env.config.predict_space && env.config.predict_double_space;
        frame.has_prev = false;
        frame.has_next = false;
        frame.forgettable = false;
        frame.predict = true;
    }

    /// 选了第 index 个联想词：记搭配、上屏，接着联想下一个词。
    fn choose_prediction(&mut self, index: usize, env: &Env) -> Out {
        let Some(item) = self
            .predict
            .take()
            .and_then(|items| items.get(index).cloned())
        else {
            return self.current(true, env);
        };
        // 先记搭配（上文还是上屏之前的），再上屏
        self.session.learn_prediction(&item.word);
        let text = self.emit(&item.text, env);
        self.start_prediction(env);
        let mut out = self.current(true, env);
        out.frame.commit = Some(text);
        out.frame.selected_rank = index + 1;
        out.frame.undo_learning = self.session.has_commit_learning();
        out
    }

    /// 联想词显示着的时候来了一个键。Some：这个键处理完了；None：已收起联想，照常处理这个键。
    fn predict_key(&mut self, key: &Key, env: &Env) -> Option<Out> {
        let count = self.live_prediction(env)?.len();
        let plain = key.modifiers
            & (modifier::CTRL | modifier::ALT | modifier::SUPER | modifier::SHIFT)
            == 0;
        if plain && env.config.predict_space && env.config.predict_double_space {
            if key.keysym == 0x20 {
                return Some(self.current(false, env));
            }
            if key.keysym == keysym::SPACE_DOUBLE {
                let mut out = self.choose_prediction(self.predict_cursor, env);
                out.frame.replace_space = out.frame.commit.is_some();
                return Some(out);
            }
        }
        if plain && key.keysym == keysym::ESCAPE {
            self.predict = None;
            return Some(self.current(true, env));
        }
        if plain && env.config.predict_arrows && matches!(key.keysym, keysym::LEFT | keysym::RIGHT)
        {
            // 和组字候选一致：走到两头就停住，不绕回另一端，也不让光标挪进应用的正文。
            self.predict_cursor = if key.keysym == keysym::LEFT {
                self.predict_cursor.saturating_sub(1)
            } else {
                (self.predict_cursor + 1).min(count - 1)
            };
            return Some(self.current(true, env));
        }
        let digit = printable(key)
            .filter(char::is_ascii_digit)
            // 只限制上屏联想；普通组字仍使用独立的小键盘设置。
            .or_else(|| keypad_digit(key).filter(|_| !env.config.predict_digits_main_only));
        let index = if !plain {
            None
        } else if key.keysym == 0x20 && env.config.predict_space {
            Some(self.predict_cursor)
        } else if env.config.predict_digits {
            // 和候选的标号一样：1–9，0 是第 10 个
            digit
                .and_then(|c| c.to_digit(10))
                .map(|d| (d as usize + 9) % 10)
                .filter(|i| *i < count)
        } else {
            None
        };
        match index {
            Some(index) => Some(self.choose_prediction(index, env)),
            None => {
                self.predict = None;
                None
            }
        }
    }

    /// 关掉面板和邮箱补全，清空编辑区。
    pub fn clear(&mut self) {
        self.pending_symbol = None;
        self.numeric_halfwidth = None;
        self.halfwidth_undone = None;
        self.lookup = None;
        self.committed_from = None;
        self.predict = None;
        self.tool = None;
        self.raw = None;
        self.session.reset(false);
    }

    /// 核心的结果翻成应答（不带样式），记下上屏的字。
    fn core_frame(&mut self, core: session::Frame, env: &Env) -> Out {
        let mut out = Out {
            forgot: core.forgot,
            ..Out::default()
        };
        out.frame.sentence =
            self.session
                .sentence_view()
                .map(|v| freetype_protocol::SentenceView {
                    text: v.text.clone(),
                    raw: v.raw.clone(),
                    cursor: v.cursor,
                    blocks: v
                        .blocks
                        .iter()
                        .map(|b| freetype_protocol::SentenceBlock {
                            from: b.from,
                            to: b.to,
                            text: b.text.clone(),
                            confirmed: b.confirmed,
                            corrected: b.corrected,
                            focused: b.focused,
                            uncertain: b.uncertain,
                        })
                        .collect(),
                    alternatives: v
                        .alternatives
                        .iter()
                        .skip(v.page * 9)
                        .take(9)
                        .map(|a| a.text.clone())
                        .collect(),
                    page: v.page,
                    has_prev: v.page > 0,
                    has_next: (v.page + 1) * 9 < v.alternatives.len(),
                });
        out.frame.enhancement_pending = self.session.enhancement_pending();
        if let Some(text) = &core.commit {
            if let Some(choice) = self.session.last_choice() {
                if choice.kind == CandidateKind::Emoji && !choice.emoji.is_empty() {
                    out.emoji = Some(choice.emoji.clone());
                }
            }
            out.frame.commit = Some(self.emit(text, env));
            out.frame.undo_learning = self.session.has_commit_learning();
        }
        let candidates: Vec<String> = if core.cand_count > 0 {
            self.session.candidates()[core.cand_start..core.cand_start + core.cand_count]
                .iter()
                .map(|c| shown_text(&c.text))
                .collect()
        } else {
            Vec::new()
        };
        if !candidates.is_empty() {
            let shown =
                &self.session.candidates()[core.cand_start..core.cand_start + core.cand_count];
            out.frame.pin_slots = shown
                .iter()
                .map(|c| c.pin_key.as_ref().map(|_| c.pin_position))
                .collect();
            out.frame.pin_limit = env.config.page_size as u8;
            // TSF 渲染端将 "📌" / "📎" 识别为 Solar Icons 矢量图标（pin / paperclip）。
            let pin_badge = match env.config.pin_badge.as_str() {
                "pushpin" => "📌",
                "paperclip" => "📎",
                "dot" => "•",
                _ => "",
            };
            if env.config.typo_mark || !pin_badge.is_empty() {
                out.frame.badges = shown
                    .iter()
                    .map(|c| {
                        if c.pin_position > 0 {
                            pin_badge.into()
                        } else if env.config.typo_mark && c.corrected {
                            "*".into()
                        } else {
                            String::new()
                        }
                    })
                    .collect();
            }
        }
        let calculator = self.session.calc_active() && self.session.input().len() > 1;
        let expanded = core.panel == session::Panel::Expanded;
        if calculator {
            out.frame.labels = (0..candidates.len())
                .map(|i| char::from(b'a' + i as u8).to_string())
                .collect();
            out.frame.title = Some("字母选词；回车或 = 提交结果；$ 提交金额".into());
        } else if expanded {
            let row = core.cand_cursor.map(|c| c / session::GRID_COLS);
            out.frame.labels = (0..candidates.len())
                .map(|i| {
                    if Some(i / session::GRID_COLS) == row {
                        (i % session::GRID_COLS + 1).to_string()
                    } else {
                        String::new()
                    }
                })
                .collect();
            out.frame.panel = Panel::Grid;
            out.frame.columns = session::GRID_COLS;
        }
        out.frame.forgettable = !candidates.is_empty();
        out.frame.handled = core.handled;
        out.frame.selected_rank = core.selected_rank;
        out.frame.preedit_cursor =
            utf16_len(&core.preedit[..core.preedit_cursor.min(core.preedit.len())]);
        out.frame.preedit = core.preedit;
        match env.config.inline_preedit.as_str() {
            "spaces" => {
                // 只换显示分隔符，不改输入码、候选拼音与 UTF-16 光标偏移。
                out.frame.inline_preedit = Some(out.frame.preedit.replace('\'', " "));
                out.frame.inline_cursor = out.frame.preedit_cursor;
            }
            "raw" => {
                let (raw, cursor) = self.session.raw_preedit();
                out.frame.inline_cursor = utf16_len(&raw[..cursor]);
                out.frame.inline_preedit = Some(raw);
            }
            "off" => out.frame.inline_preedit = Some(String::new()),
            _ => {}
        }
        out.frame.candidates = candidates;
        out.frame.cursor = core.cand_cursor;
        out.frame.has_prev = core.has_prev;
        out.frame.has_next = core.has_next;
        // 局部备选只属于独立编辑区，不能替换普通候选或改变其排版。
        if out.frame.commit.is_some() {
            // 选的词上屏了：接着联想（原样上屏的字母、标点后面接不上，自然没有）
            self.start_prediction(env);
        }
        self.show_prediction(&mut out.frame, env);
        out
    }

    /// 现在的样子（不按键）。
    pub fn current(&mut self, handled: bool, env: &Env) -> Out {
        if let Some(lookup) = &self.lookup {
            return Out {
                frame: lookup.frame(handled, env.config),
                ..Out::default()
            };
        }
        if let Some(tool) = &self.tool {
            return Out {
                frame: tool_frame(tool, handled),
                ..Out::default()
            };
        }
        if let Some(raw) = &self.raw {
            return Out {
                frame: raw_frame(raw, handled, env.config),
                ..Out::default()
            };
        }
        let core = self.session.frame(handled);
        self.core_frame(core, env)
    }

    pub fn sentence_action(&mut self, action: wowtype_core::sentence::Action, env: &Env) -> Out {
        self.pending_symbol = None;
        if self.tool.is_some() || self.raw.is_some() || self.lookup.is_some() {
            return self.current(false, env);
        }
        let frame = self.session.sentence_action(action);
        self.core_frame(frame, env)
    }

    /// 打开工具栏或表情面板（结束正在打的字）。
    pub fn open_tool(&mut self, page: Page, env: &Env) -> Out {
        self.pending_symbol = None;
        self.lookup = None;
        self.predict = None;
        self.raw = None;
        if self.session.composing() {
            self.session.reset(false);
        }
        self.tool = Some(Tool::open(page, &env.sources()));
        self.current(true, env)
    }

    /// 中文标点（数字后面按设置保持半角或例外全角；引号左右交替）。None：原样上屏 ASCII。
    fn punct_text(&mut self, c: char, env: &Env, prev: Option<char>) -> Option<String> {
        if !env.config.fullwidth_punct {
            return None;
        }
        if prev.is_some_and(|p| p.is_ascii_digit()) && !env.config.allows_fullwidth_after_digit(c) {
            return None;
        }
        if c == '"' || c == '\'' {
            let slot = usize::from(c == '\'');
            let (open, close) = if c == '"' {
                if env.config.corner_quotes {
                    ("「", "」")
                } else {
                    ("“", "”")
                }
            } else {
                ("‘", "’")
            };
            // 成对补全在终端里不启用：那里没有自动补上的右引号，仍要左右交替。
            if self.pairs_enabled(env.config) {
                return Some(open.to_string());
            }
            let want_open = prev.is_some_and(|p| p.is_whitespace() || "(（[【<《{「『".contains(p))
                || !self.quote_open[slot];
            self.quote_open[slot] = want_open;
            return Some(if want_open { open } else { close }.to_string());
        }
        symbols::fullwidth_punct(c).map(str::to_string)
    }

    pub fn pairs_enabled(&self, config: &Config) -> bool {
        config.auto_pair
            && config.fullwidth_punct
            && !matches!(
                self.app.as_str(),
                "windowsterminal.exe"
                    | "openconsole.exe"
                    | "conhost.exe"
                    | "cmd.exe"
                    | "powershell.exe"
                    | "pwsh.exe"
                    | "mintty.exe"
                    | "wezterm-gui.exe"
                    | "alacritty.exe"
            )
    }

    /// 标点要上屏的字和光标往回挪几个（成对补全）。
    fn punct_commit(&mut self, c: char, env: &Env, prev: Option<char>) -> (String, usize) {
        let text = self
            .punct_text(c, env, prev)
            .unwrap_or_else(|| c.to_string());
        if self.pairs_enabled(env.config) {
            if let Some((_, close)) = PAIRS.iter().find(|(open, _)| *open == text) {
                return (format!("{text}{close}"), utf16_len(close));
            }
        }
        (text, 0)
    }

    pub fn key(&mut self, key: &Key, env: &Env) -> Out {
        let kept_halfwidth = self.numeric_halfwidth.take();
        let undone_halfwidth = self.halfwidth_undone.take();
        // 每个其他按键都会打断连按；长按产生的重复键不算第二次按下。
        // Host 在克隆会话中预判，只有接受正式按键时才保存此状态。
        let double_symbol = self.pending_symbol.take().is_some_and(|(symbol, at)| {
            symbol == key.keysym
                && key.modifiers & modifier::REPEAT == 0
                && at.elapsed() <= SYMBOL_DOUBLE_PRESS
        });
        if let Some(lookup) = &mut self.lookup {
            let Some(engine) = env.engine else {
                self.lookup = None;
                return self.current(false, env);
            };
            let action = lookup.key(key, engine, env.config);
            return self.lookup_action(action, env);
        }
        if self.tool.is_some() {
            return self.tool_key(key, env);
        }
        if self.raw.is_some() {
            return self.raw_key(key, env, double_symbol);
        }
        if let Some(out) = self.predict_key(key, env) {
            return out;
        }
        if env.mode == Mode::English {
            return self.pass_or_space(key, env);
        }
        // 大写锁定开着时宿主给的就是英文状态（`Host::effective`），到不了下面
        let composing = self.session.composing();
        let plain = key.modifiers & (modifier::CTRL | modifier::ALT | modifier::SUPER) == 0;
        // 双拼保留小写 v 声母；单独的大写 V 接空格打开工具栏，接数字仍由计算器处理。
        if plain
            && key.keysym == 0x20
            && env.config.toolbar
            && self.session.input() == if env.shuangpin() { "V" } else { "v" }
        {
            return self.open_tool(Page::Menu, env);
        }
        if plain {
            if let Some(out) = self.maybe_raw(key, env, double_symbol) {
                return out;
            }
        }
        let prev = self.prev();
        let core_key = session::Key {
            keysym: key.keysym,
            modifiers: key.modifiers,
            release: false,
            prev_char: prev,
            action: KeyAction::None,
        };
        let core = self.session.key(&core_key);
        if core.handled || !composing {
            if core.handled {
                return self.core_frame(core, env);
            }
            // 没在组字：中文标点
            if let Some(c) = punct_char(key) {
                let force_full = undone_halfwidth == Some(c);
                let punct_prev = if force_full { None } else { prev };
                let (text, back) = self.punct_commit(c, env, punct_prev);
                if !force_full
                    && env.config.fullwidth_punct
                    && prev.is_some_and(|p| p.is_ascii_digit())
                    && !env.config.allows_fullwidth_after_digit(c)
                    && (matches!(c, '"' | '\'') || symbols::fullwidth_punct(c).is_some())
                {
                    self.numeric_halfwidth = Some(c);
                }
                let mut out = self.core_frame(core, env);
                out.frame.handled = true;
                out.frame.commit = Some(self.emit(&text, env));
                out.frame.caret_back = back;
                out.frame.pair_wrap_selection = back != 0 && env.config.auto_pair_wrap_selection;
                return out;
            }
            if key.keysym == keysym::BACKSPACE && plain && key.modifiers & modifier::REPEAT == 0 {
                self.halfwidth_undone =
                    kept_halfwidth.filter(|&c| prev.is_none() || prev == Some(c));
            }
            return self.pass_or_space(key, env);
        }
        // 组字时会话不认的键
        let Some(c) = punct_char(key) else {
            // 方向键以外的功能键、Ctrl 组合键：吃掉，不漏给应用
            let mut out = self.core_frame(core, env);
            out.frame.handled = true;
            return out;
        };
        let (head, emoji) = self.finish_for_punctuation(env);
        let prev = head.chars().last().or(prev);
        let (mark, back) = self.punct_commit(c, env, prev);
        if env.config.fullwidth_punct
            && prev.is_some_and(|p| p.is_ascii_digit())
            && !env.config.allows_fullwidth_after_digit(c)
            && (matches!(c, '"' | '\'') || symbols::fullwidth_punct(c).is_some())
        {
            self.numeric_halfwidth = Some(c);
        }
        self.remember(&mark);
        let mut out = self.current(true, env);
        out.frame.commit = Some(head + &mark);
        out.frame.caret_back = back;
        out.emoji = emoji;
        out
    }

    pub fn close_pair(&mut self, env: &Env) -> Out {
        if self.raw.is_some() {
            return self.reset(true, env);
        }
        self.dismiss_prediction();
        let (text, emoji) = self.finish_for_punctuation(env);
        let mut out = self.current(true, env);
        out.frame.commit = (!text.is_empty()).then_some(text);
        out.emoji = emoji;
        out
    }

    fn finish_for_punctuation(&mut self, env: &Env) -> (String, Option<String>) {
        let mut text = String::new();
        let mut emoji = None;
        for _ in 0..MAX_HEAD_COMMITS {
            if !self.session.composing() {
                break;
            }
            let space = self
                .session
                .key(&session::Key::press(session::keysym::SPACE));
            if let Some(choice) = self.session.last_choice() {
                if choice.kind == CandidateKind::Emoji {
                    emoji = Some(choice.emoji.clone());
                }
            }
            if let Some(commit) = space.commit {
                text.push_str(&commit);
            }
            if !space.handled {
                break;
            }
        }
        if self.session.composing() {
            // 没有候选可选：原样上屏字母
            if let Some(commit) = self.session.commit_input().commit {
                text.push_str(&commit);
            }
        }
        (self.emit(&text, env), emoji.filter(|e| !e.is_empty()))
    }

    /// 交给应用的键；自动加空格时字母、数字前面可能要先补一个空格（自己上屏）。
    fn pass_or_space(&mut self, key: &Key, env: &Env) -> Out {
        let mut out = self.current(false, env);
        let Some(c) = printable(key).or_else(|| keypad_digit(key)) else {
            return out;
        };
        let flags = env.autospace_flags();
        if let Some(prev) = self.prev() {
            if flags != 0
                && c.is_ascii_alphanumeric()
                && !autospace::ends_with_url_or_path(&self.context)
                && autospace::needs_space(prev, c, flags)
            {
                out.frame.handled = true;
                out.frame.commit = Some(self.emit(&c.to_string(), env));
                return out;
            }
        }
        // 交给应用的字也记进上文（下一个键判断要不要加空格、标点用）
        self.remember(&c.to_string());
        out
    }

    /// 要不要进入带符号的原样输入、邮箱网址补全，或让小键盘的点直接上屏。
    fn maybe_raw(&mut self, key: &Key, env: &Env, double_symbol: bool) -> Option<Out> {
        if self.session.stroke_filter_active() {
            return None;
        }
        // V 模式的负号和小数点交给核心，不能把负数或小数当成英文、网址。
        if matches!(key.keysym, 0x2d | 0x2e | keysym::KP_DECIMAL) && self.session.calc_active() {
            return None;
        }
        let composing = self.session.composing();
        let plain_input = composing
            && self.session.selections().is_empty()
            && self
                .session
                .input()
                .bytes()
                .all(|b| b.is_ascii_alphanumeric());
        if env.config.symbol_input
            && plain_input
            && matches!(key.keysym, 0x2d | 0x5f)
            && self
                .session
                .input()
                .bytes()
                .all(|b| b.is_ascii_alphabetic())
            && !(env.config.sentence_editor
                && self
                    .session
                    .sentence_view()
                    .is_some_and(|view| view.cursor.is_some()))
        {
            if key.keysym == 0x2d && env.config.symbol_input_double_press && !double_symbol {
                self.arm_symbol(key);
                // 第一次减号照常后退翻页；其余情况只保留拼音，不能提前上屏标点。
                if key.keysym == 0x2d
                    && env.config.page_keys & freetype_protocol::page_keys::MINUS != 0
                {
                    // 明确使用翻页动作；核心的单页减号原本会提交标点。
                    self.session.key(&session::Key::action(KeyAction::PrevPage));
                }
                return Some(self.current(true, env));
            }
            // 保存原始大小写与双拼键位；删掉入口符号时一次恢复，不逐键重放或学习。
            let mark = char::from_u32(key.keysym).unwrap();
            let input = self.session.input().to_owned();
            let out = self.start_raw(format!("{input}{mark}"), env);
            self.raw.as_mut().unwrap().pinyin = Some(input);
            return Some(out);
        }
        if key.keysym == keysym::KP_DECIMAL && env.config.numpad_dot {
            if plain_input {
                return Some(self.start_raw(format!("{}.", self.session.input()), env));
            }
            if !composing {
                let mut out = self.current(true, env);
                out.frame.commit = Some(self.emit(".", env));
                return Some(out);
            }
            return None;
        }
        if !env.config.email_completion {
            return None;
        }
        if key.keysym == u32::from(b'@') {
            if plain_input {
                return Some(self.start_raw(format!("{}@", self.session.input()), env));
            }
            if !composing {
                return Some(self.start_raw("@".to_string(), env));
            }
        }
        if key.keysym == u32::from(b'.') && plain_input {
            let input = self.session.input().to_string();
            let english = self
                .session
                .candidates()
                .first()
                .is_some_and(|c| c.text.is_ascii() && c.text.eq_ignore_ascii_case(&input));
            if raw::wants_completion(&input, english) {
                return Some(self.start_raw(format!("{input}."), env));
            }
        }
        None
    }

    fn start_raw(&mut self, text: String, env: &Env) -> Out {
        if self.session.composing() {
            self.session.reset(false);
        }
        self.raw = Some(Raw {
            complete_addresses: env.config.email_completion,
            ..Raw::new(text)
        });
        self.current(true, env)
    }

    fn finish_raw(&mut self, text: String, env: &Env) -> Out {
        self.raw = None;
        let mut out = self.current(true, env);
        out.frame.commit = Some(self.emit(&text, env));
        out
    }

    fn arm_symbol(&mut self, key: &Key) {
        if key.modifiers & modifier::REPEAT == 0 {
            self.pending_symbol = Some((key.keysym, Instant::now()));
        }
    }

    fn raw_key(&mut self, key: &Key, env: &Env, double_symbol: bool) -> Out {
        if key.modifiers & (modifier::CTRL | modifier::ALT | modifier::SUPER) == 0
            && key.keysym == 0x2d
            && env.config.symbol_input
            && env.config.symbol_input_double_press
            && self.raw.as_ref().is_some_and(|raw| raw.pinyin.is_some())
            && !double_symbol
        {
            self.arm_symbol(key);
            return self.current(true, env);
        }
        let Some(raw) = self.raw.as_mut() else {
            return self.current(false, env);
        };
        if key.modifiers & (modifier::CTRL | modifier::ALT | modifier::SUPER) != 0 {
            // 组字时的组合键：吃掉
            return self.current(true, env);
        }
        // 只有真正提供补全时才占用主键盘数字；小键盘仍可输入地址中的数字。
        if key.modifiers & !(modifier::CAPS | modifier::NUMLOCK) == 0
            && (0x30..=0x39).contains(&key.keysym)
        {
            let all = raw.completions();
            if !all.is_empty() {
                let page = env.config.page_size.max(1) as usize;
                let index = (key.keysym - 0x30 + 9) as usize % 10;
                if index < page {
                    if let Some(candidate) = all.get(raw.cursor / page * page + index) {
                        let text = candidate.commit.clone();
                        return self.finish_raw(text, env);
                    }
                }
                return self.current(true, env);
            }
        }
        match key.keysym {
            0x20 => {
                let text = raw.current();
                return self.finish_raw(text, env);
            }
            keysym::RETURN | keysym::KP_ENTER => {
                let text = raw.text.clone();
                return self.finish_raw(text, env);
            }
            keysym::ESCAPE => {
                self.raw = None;
                return self.current(true, env);
            }
            keysym::BACKSPACE => {
                if !raw.pop() {
                    self.raw = None;
                } else if raw.pinyin.as_deref() == Some(raw.text.as_str()) {
                    self.session.append(&raw.text);
                    self.raw = None;
                }
            }
            keysym::LEFT | keysym::UP => raw.move_cursor(true),
            keysym::RIGHT | keysym::DOWN | keysym::TAB => raw.move_cursor(false),
            // 这些键没有邮箱正文含义，和候选框的翻页箭头使用同一入口。
            keysym::PAGE_UP | keysym::PAGE_DOWN => {
                return self.page(key.keysym == keysym::PAGE_DOWN, env)
            }
            keysym::KP_DECIMAL => raw.push('.'),
            sym => {
                let c = char::from_u32(sym)
                    .filter(|c| c.is_ascii_graphic())
                    .or_else(|| keypad_digit(key));
                match c {
                    Some(c) if raw::accepts(c) => raw.push(c),
                    Some(c) => {
                        // 别的标点：原样上屏编辑区，再照常上屏这个标点
                        let text = raw.text.clone();
                        self.raw = None;
                        let head = self.emit(&text, env);
                        let (mark, back) = self.punct_commit(c, env, head.chars().last());
                        self.remember(&mark);
                        let mut out = self.current(true, env);
                        out.frame.commit = Some(head + &mark);
                        out.frame.caret_back = back;
                        return out;
                    }
                    None => {}
                }
            }
        }
        self.current(true, env)
    }

    fn tool_key(&mut self, key: &Key, env: &Env) -> Out {
        let sources = env.sources();
        let Some(tool) = self.tool.as_mut() else {
            return self.current(false, env);
        };
        let outcome = tool.key(key, &sources);
        self.tool_outcome(outcome, env)
    }

    fn tool_outcome(&mut self, outcome: Outcome, env: &Env) -> Out {
        match outcome {
            Outcome::English => self.open_lookup(LookupKind::English, env),
            Outcome::Radical => self.open_lookup(LookupKind::Radical, env),
            Outcome::Stay { .. } => self.current(true, env),
            Outcome::Close => {
                self.tool = None;
                self.current(true, env)
            }
            Outcome::Pass => {
                self.tool = None;
                self.current(false, env)
            }
            Outcome::Commit { text, emoji, keep } => {
                if !(keep && env.config.shift_keeps_panel) {
                    self.tool = None;
                }
                let mut out = self.current(true, env);
                out.frame.commit = Some(self.emit(&text, env));
                if emoji {
                    out.emoji = Some(text);
                }
                out
            }
        }
    }

    /// 按住 Shift 点了这一屏的第 index 个：符号、表情面板按设置保持打开，其他同 [`Self::select`]。
    pub fn shift_select(&mut self, index: usize, env: &Env) -> Out {
        if self.lookup.is_none() {
            if let Some(tool) = self.tool.as_mut() {
                self.pending_symbol = None;
                let outcome = tool.click(index, true, &env.sources());
                return self.tool_outcome(outcome, env);
            }
        }
        self.select(index, env)
    }

    /// 鼠标点了这一屏的第 index 个。
    pub fn select(&mut self, index: usize, env: &Env) -> Out {
        self.pending_symbol = None;
        if let Some(lookup) = &self.lookup {
            let page = env.config.page_size as usize;
            let action = lookup.select(lookup.cursor / page * page + index, env.config, true);
            return self.lookup_action(action, env);
        }
        if let Some(tool) = self.tool.as_mut() {
            let outcome = tool.click(index, false, &env.sources());
            return self.tool_outcome(outcome, env);
        }
        if let Some(raw) = &self.raw {
            let all = raw.candidates();
            let page = env.config.page_size.max(1) as usize;
            let start = raw.cursor / page * page;
            if let Some(candidate) = all.get(start + index) {
                let text = candidate.commit.clone();
                return self.finish_raw(text, env);
            }
            return self.current(true, env);
        }
        if self.live_prediction(env).is_some() {
            return self.choose_prediction(index, env);
        }
        let core = self.session.select(index);
        self.core_frame(core, env)
    }

    pub fn page(&mut self, next: bool, env: &Env) -> Out {
        self.pending_symbol = None;
        if let Some(lookup) = &mut self.lookup {
            lookup.page(next, env.config.page_size as usize);
            return self.current(true, env);
        }
        if let Some(tool) = self.tool.as_mut() {
            tool.page(next);
            return self.current(true, env);
        }
        if let Some(raw) = self.raw.as_mut() {
            let page = env.config.page_size.max(1) as usize;
            let n = raw.candidates().len();
            raw.cursor = if next {
                ((raw.cursor / page + 1) * page).min(n - 1)
            } else {
                (raw.cursor / page).saturating_sub(1) * page
            };
            return self.current(true, env);
        }
        let action = if next {
            KeyAction::NextPage
        } else {
            KeyAction::PrevPage
        };
        let core = self.session.key(&session::Key::action(action));
        self.core_frame(core, env)
    }

    /// 输入框没了焦点、应用要结束组字：`commit` 时原样上屏。
    pub fn reset(&mut self, commit: bool, env: &Env) -> Out {
        self.pending_symbol = None;
        self.numeric_halfwidth = None;
        self.halfwidth_undone = None;
        if let Some(lookup) = self.lookup.take() {
            let mut out = self.current(true, env);
            if commit && !lookup.query.is_empty() {
                out.frame.commit = Some(lookup.query);
            }
            return out;
        }
        self.predict = None;
        self.tool = None;
        if let Some(raw) = self.raw.take() {
            let mut out = self.current(true, env);
            if commit {
                out.frame.commit = Some(self.emit(&raw.text, env));
            }
            return out;
        }
        let core = if commit && self.session.composing() {
            self.session.commit_input()
        } else {
            self.session.reset(false)
        };
        self.core_frame(core, env)
    }
}

fn tool_frame(tool: &Tool, handled: bool) -> Frame {
    let view: tools::View = tool.view();
    Frame {
        handled,
        preedit_cursor: utf16_len(&view.preedit),
        preedit: view.preedit,
        title: Some(view.title),
        candidates: view.items,
        labels: view.labels,
        cursor: view.cursor,
        has_prev: view.has_prev,
        has_next: view.has_next,
        panel: view.panel,
        columns: view.columns,
        tool_grid_rows: if view.panel == Panel::Grid {
            tools::GRID_ROWS
        } else {
            0
        },
        ..Frame::default()
    }
}

fn raw_frame(raw: &Raw, handled: bool, config: &Config) -> Frame {
    let all = raw.candidates();
    let has_completions = all[0].commit != raw.text;
    let page = config.page_size.max(1) as usize;
    let cursor = raw.cursor.min(all.len() - 1);
    let start = cursor / page * page;
    let end = (start + page).min(all.len());
    let candidates: Vec<String> = all[start..end].iter().map(|c| c.display.clone()).collect();
    Frame {
        handled,
        preedit_cursor: utf16_len(&raw.text),
        preedit: raw.text.clone(),
        // 原样输入仍使用普通候选窗；说明行会撑大窗口并把候选行向下推。
        labels: (0..candidates.len())
            .map(|i| {
                if has_completions {
                    ((i + 1) % 10).to_string()
                } else {
                    String::new()
                }
            })
            .collect(),
        candidates,
        cursor: Some(cursor - start),
        has_prev: start > 0,
        has_next: end < all.len(),
        ..Frame::default()
    }
}
