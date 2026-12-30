//! 用户设置 Config：字段、默认值、取值白名单与规范化。
use super::*;

/// 鼠标长按触发语音的可选时长（毫秒）。
pub const VOICE_MOUSE_HOLD_MS: std::ops::RangeInclusive<u32> = 300..=5000;
/// 语音松开热键后短延录时长（毫秒），避免提前松键吞掉尾音。
pub const VOICE_TAIL_MS: std::ops::RangeInclusive<u32> = 0..=500;
/// 语音 AI 请求超时范围（毫秒）。
pub const VOICE_AI_TIMEOUT_MS: std::ops::RangeInclusive<u32> = 3000..=60000;
/// 语音 AI 单次输出 token 上限范围。
pub const VOICE_AI_MAX_TOKENS: std::ops::RangeInclusive<u32> = 128..=16384;

pub const VOICE_AI_PROVIDERS: [&str; 12] = [
    "openai",
    "deepseek",
    "siliconflow",
    "dashscope",
    "zhipu",
    "kimi",
    "volcengine",
    "gemini",
    "groq",
    "openrouter",
    "ollama",
    "custom",
];

pub const VOICE_AI_PRESETS: [&str; 9] = [
    "proofread",
    "punctuation",
    "formal",
    "chat",
    "translate",
    "prompt",
    "intent",
    "notes",
    "custom",
];

pub const VOICE_AI_API_MODES: [&str; 2] = ["chat", "responses"];

/// 按应用覆盖语音 AI 预设：可为指定软件切换预设、追加场景说明，或设为 `off` 关闭润色。
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct VoiceAiAppRule {
    pub app: String,
    pub preset: String,
    #[serde(default)]
    pub instruction: String,
}

/// 语音个人词典词条：正确写法（兼作 AI 术语表）与常见误识别写法。
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct VoiceTerm {
    pub term: String,
    #[serde(default)]
    pub aliases: Vec<String>,
}

/// 语音替换规则（字面或正则）。
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct VoiceRule {
    pub pattern: String,
    pub replacement: String,
    #[serde(default)]
    pub regex: bool,
    #[serde(default = "default_rule_enabled")]
    pub enabled: bool,
}

fn default_rule_enabled() -> bool {
    true
}

/// 语音个人词典与替换规则，独立保存为 `%APPDATA%\FreeType\voice_vocabulary.json`。
#[derive(Clone, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(default)]
pub struct VoiceVocabulary {
    pub terms: Vec<VoiceTerm>,
    pub rules: Vec<VoiceRule>,
}

/// 本机 DPAPI 加密保存的单条语音 AI 密钥元信息（默认仅返回脱敏摘要）。
#[derive(Clone, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(default)]
pub struct VoiceAiKeyEntry {
    pub id: String,
    pub label: String,
    /// 绑定服务商 ID；空串表示所有服务商通用。
    pub provider: String,
    pub masked: String,
    pub enabled: bool,
}

/// 本机 DPAPI 加密保存的语音 AI 密钥集合与调度策略状态。
#[derive(Clone, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(default)]
pub struct VoiceAiKeyStatus {
    pub has_key: bool,
    #[serde(default)]
    pub masked: String,
    #[serde(default)]
    pub strategy: String,
    #[serde(default)]
    pub keys: Vec<VoiceAiKeyEntry>,
}

/// 默认状态和正在输入的状态分开：Global 是记忆策略，不能作为中/英文状态发给 DLL。
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum DefaultMode {
    #[default]
    Chinese,
    English,
    Global,
}

impl DefaultMode {
    /// 把启动策略解析为可交给输入会话的中文或英文状态。
    pub fn resolve(self, remembered: Mode) -> Mode {
        match self {
            Self::Chinese => Mode::Chinese,
            Self::English => Mode::English,
            Self::Global => remembered,
        }
    }
}

/// 指定软件的预设输入状态：焦点从别的程序切进这个程序时切换一次。
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct AppPreset {
    /// 程序文件名，小写带扩展名（code.exe）。
    pub app: String,
    pub mode: Mode,
}

/// 一个可选择的程序（打开的窗口、运行中进程或开始菜单程序）。
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct AppWindow {
    /// 程序文件名，小写带扩展名。
    pub app: String,
    /// 显示名（窗口标题、程序描述或快捷方式名）。
    pub title: String,
    /// 来源：window（打开的窗口）、running（运行中进程）、start_menu（开始菜单）。
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub source: String,
    /// 可执行文件完整路径。
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub path: String,
}

/// 自定义候选窗皮肤颜色（十六进制 `#rrggbb`）。
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(default)]
pub struct CandidateSkin {
    pub background: String,
    pub border: String,
    pub text: String,
    pub muted: String,
    pub accent: String,
    pub accent_text: String,
    pub accent_fill: bool,
}

/// 候选窗与候选项的内边距，单位为 96 DPI 下的像素；旧配置保持原有尺寸。
#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(default)]
pub struct CandidateSpacing {
    pub window_x: u32,
    pub window_y: u32,
    pub item_x: u32,
    pub item_y: u32,
}

impl Default for CandidateSpacing {
    fn default() -> Self {
        Self {
            window_x: 8,
            window_y: 8,
            item_x: 6,
            item_y: 3,
        }
    }
}

impl CandidateSpacing {
    /// 窗口保留至少 2 像素，避免底色块贴住圆角边框；文字另按实际字形防裁切。
    fn sanitized(self) -> Self {
        Self {
            window_x: self.window_x.clamp(2, 24),
            window_y: self.window_y.clamp(2, 24),
            item_x: self.item_x.min(24),
            item_y: self.item_y.min(16),
        }
    }
}

impl Default for CandidateSkin {
    fn default() -> Self {
        Self {
            background: "#ffffff".into(),
            border: "#d6d6d6".into(),
            text: "#1f1f1f".into(),
            muted: "#616161".into(),
            accent: "#2b6ce6".into(),
            accent_text: "#ffffff".into(),
            accent_fill: true,
        }
    }
}

/// 解析十六进制 RGB 颜色（支持 `#rrggbb`、`rrggbb`、`#rgb`、`rgb`）。
pub fn parse_hex_rgb(raw: &str) -> Option<(u8, u8, u8)> {
    let trimmed = raw.trim();
    let hex = trimmed.strip_prefix('#').unwrap_or(trimmed);
    if !hex.is_ascii() {
        return None;
    }
    match hex.len() {
        6 => {
            let r = u8::from_str_radix(&hex[0..2], 16).ok()?;
            let g = u8::from_str_radix(&hex[2..4], 16).ok()?;
            let b = u8::from_str_radix(&hex[4..6], 16).ok()?;
            Some((r, g, b))
        }
        3 => {
            let nibble = |s: &str| u8::from_str_radix(s, 16).ok().map(|v| v * 17);
            Some((
                nibble(&hex[0..1])?,
                nibble(&hex[1..2])?,
                nibble(&hex[2..3])?,
            ))
        }
        _ => None,
    }
}

/// 规范化十六进制 RGB 颜色为小写 `#rrggbb`；无效输入返回 `None`。
pub fn normalize_hex_color(raw: &str) -> Option<String> {
    let (r, g, b) = parse_hex_rgb(raw)?;
    Some(format!("#{r:02x}{g:02x}{b:02x}"))
}

impl CandidateSkin {
    /// 将无效颜色回退为默认值，并统一格式化为小写 `#rrggbb`。
    pub fn sanitized(mut self) -> Self {
        let d = Self::default();
        self.background = normalize_hex_color(&self.background).unwrap_or(d.background);
        self.border = normalize_hex_color(&self.border).unwrap_or(d.border);
        self.text = normalize_hex_color(&self.text).unwrap_or(d.text);
        self.muted = normalize_hex_color(&self.muted).unwrap_or(d.muted);
        self.accent = normalize_hex_color(&self.accent).unwrap_or(d.accent);
        self.accent_text = normalize_hex_color(&self.accent_text).unwrap_or(d.accent_text);
        self
    }
}

/// 用户设置，存为 `%APPDATA%\FreeType\config.json`。缺的字段取默认值。
///
/// 位置等字符串取值按下表校验；快捷键接受预设和 [`crate::Hotkey`] 的组合语法。
/// 无效值在 [`Config::sanitized`] 里换成默认值。
#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct Config {
    /// 界面主题：system 跟随系统（默认）、light 浅色、dark 深色。
    pub theme_mode: String,
    // —— 候选窗 ——
    /// 一页几个候选（3–10）。
    pub page_size: u32,
    /// 候选横排。
    pub horizontal: bool,
    /// 候选窗字号（像素，按 96 DPI 计）。
    pub font_size: u32,
    /// 候选窗字体（字体族名）。
    pub font_family: String,
    /// Installed face name within the family. Empty selects its regular face.
    pub font_face: String,
    /// 上一次替换的自定义字体，只供设置页回退。
    pub previous_font_family: String,
    pub previous_font_face: String,
    /// 选中候选的样式：pink 玫瑰粉、blue 蓝、green 微信绿、sogou 无底色块、custom 自定义配色。
    pub candidate_style: String,
    /// 自定义候选窗皮肤颜色；切换内置样式后仍保留。
    pub candidate_skin: CandidateSkin,
    /// 可选的首候选文字与背景覆盖色（`#rrggbb`）；空串表示跟随当前主题或皮肤。
    pub first_candidate_text: String,
    pub first_candidate_bg: String,
    pub candidate_spacing: CandidateSpacing,
    /// 窗口、托盘及系统输入指示器的品牌图标：default、white、custom。
    pub brand_icon: String,
    /// 自定义图像转为 256 px PNG 后以 Base64 保存，让备份和同步不依赖本机路径。
    #[serde(skip_serializing_if = "String::is_empty")]
    pub custom_brand_icon: String,
    /// 鼠标悬停候选窗时允许滚轮翻页。
    pub candidate_wheel: bool,
    /// 行内预编辑：segmented、raw、off；候选窗预编辑独立控制。
    pub inline_preedit: String,
    /// 候选窗预编辑独立控制。
    pub candidate_preedit: bool,
    /// 切到其他输入框或窗口时清除未选词的拼音；默认关闭（保留）。
    pub clear_composition_on_blur: bool,
    /// 独立显示整句编辑区；旧配置缺字段时也默认关闭。
    pub sentence_editor: bool,
    /// below（默认）或 above；一侧空间不足时换到另一侧，两侧都不足时收起，不挪动候选窗。
    pub sentence_editor_position: String,
    /// 0 按候选字号自动缩放。
    pub preedit_size: u32,
    pub candidate_follow: bool,
    pub candidate_single_line: bool,
    /// 应用声称自己显示候选时仍显示 FreeType 候选窗；默认开启。部分游戏接管后不显示候选，
    /// 关闭后才按应用的 BeginUIElement 回答交出显示；候选列表始终照常发布给应用。
    pub force_candidate_window: bool,
    /// 逗号分隔的字体族名，按顺序供 DirectWrite 补字。
    pub font_fallbacks: String,

    // —— 拼音 ——
    /// 模糊音总开关；打开时用 [`Config::fuzzy_groups`] 里的几组。
    pub fuzzy: bool,
    pub fuzzy_groups: u32,
    /// 双拼及方案：ziranma xiaohe microsoft sogou abc ziguang pinyinjiajia。
    pub shuangpin: bool,
    pub shuangpin_scheme: String,
    /// 双拼时编辑区直接显示按下的键（如 `nihc`），不展开成全拼；默认展开。
    pub shuangpin_show_keys: bool,
    /// 按错键纠错。
    pub typo_correction: bool,
    /// 乱序、邻键、漏字、多字。旧设置缺字段时保持全部开启。
    pub typo_kinds: u8,
    pub typo_mark: bool,
    /// 固定排位的显示角标：off、pushpin、paperclip、dot。
    pub pin_badge: String,
    /// 也出 CJK 扩展 B 区以后的生僻单字（常见字体显示不了，默认不出）。
    pub rare_chars: bool,
    /// 自定义主词库（`拼音<Tab>词<Tab>词频`）的路径；为空或无法载入时使用安装包的默认词库。
    pub lexicon: String,

    // —— 按键 ——
    /// 单按哪个 Shift 切换中英文：both left right off。
    pub shift_toggle: String,
    /// 翻页键（[`page_keys`]），PgUp PgDn 一直能用。
    pub page_keys: u32,
    /// 分号、引号选第 2、3 个候选：off semicolon quote。
    pub select_keys: String,
    /// 有候选时单按左/右 Shift 选第 2、3 个候选（可与分号、引号并用）；默认关闭。
    pub select_keys_shift: bool,
    /// 有候选时单按左/右 Ctrl 选第 2、3 个候选（可与分号、引号并用）；默认关闭。
    pub select_keys_ctrl: bool,
    /// 以词定字：`[` 上屏候选的第一个字、`]` 最后一个字。
    pub pick_char: bool,
    /// 左右方向键用途：`candidates` 移候选；`caret` 移拼音里的光标（Home、End、Delete 同管光标，
    /// 上下键改为选词，横排也不再用下键展开面板）。
    pub arrow_keys: String,
    /// 小键盘的点直接上屏半角「.」；打字途中按小键盘的点进入网址、邮箱输入。
    pub numpad_dot: bool,
    /// 小键盘数字进输入串（默认关）：打字途中按小键盘数字当正文（zhe100nianlishi -> 这100年历史），
    /// 不再选词；主键盘数字照常选词。没在打字时小键盘数字照常直接上屏。
    pub numpad_digits: bool,

    // —— 中英文与标点 ——
    /// 中文状态下标点用中文（，。）；关掉是英文标点。
    pub fullwidth_punct: bool,
    /// 中文标点下，数字后面的标点保持半角（如 3.14、3,000）。
    pub digit_halfwidth_punct: bool,
    /// 数字标点保持半角时，允许勾选的例外标点仍输出全角。
    pub digit_punct_exceptions: bool,
    /// 数字后面仍保持全角的例外标点位掩码（[`digit_punct`]），默认勾选顿号「、」。
    pub digit_punct_fullwidth: u32,
    /// 中文标点下，双引号改用直角引号「」替代默认弯引号“ ”。
    pub corner_quotes: bool,
    /// 成对标点自动补全：打（ “ 《 【 时补上另一半，光标放中间。
    pub auto_pair: bool,
    /// 习惯连打左右两半时，补全后紧接着按下的右半标点不再重复插入（默认关）。
    pub auto_pair_absorb_closing: bool,
    pub auto_pair_wrap_selection: bool,
    /// 每七天检查并下载词库更新包（默认关）；下载校验后在下次服务启动时生效。
    pub dictionary_auto_update: bool,
    /// 中英文之间自动加空格（总开关，默认开）；字母、数字两种分别控制。
    pub autospace: bool,
    pub autospace_letters: bool,
    pub autospace_digits: bool,
    /// 启动、切到新应用时的状态；global 沿用最后主动切换的状态，所有应用共用并存盘。
    pub default_mode: DefaultMode,
    /// 中英文状态：global 全局统一，app 每个应用各记各的；default_mode 为 global 时忽略此项。
    pub mode_scope: String,
    /// 输出繁体。
    pub traditional: bool,
    /// 指定软件自动切换中英文（总开关）：只在焦点从别的程序切进规则里的程序时切换一次，
    /// 软件内部可手动切换；离开后恢复基础状态，不覆盖普通程序或全局记忆。
    pub app_presets: bool,
    /// 各程序切进来时的状态，见 [`Config::app_presets`]。
    pub app_preset_rules: Vec<AppPreset>,
    /// 仅这些程序在空闲的单次 Esc 时切英文；按键继续交给宿主。
    pub vim_mode_apps: Vec<String>,
    pub english_correction: bool,
    pub english_space: bool,
    pub english_gloss: bool,
    pub hotkey_english: String,
    pub hotkey_radical: String,
    /// 离线语音默认关闭；模型文件仅在本机按需安装。
    pub voice_enabled: bool,
    pub voice_model: String,
    pub hotkey_voice: String,
    /// 开始、结束和出错时播放短提示音；默认开启。
    pub voice_sound: bool,
    /// 文本光标（I 形指针）处按住鼠标左键达到时长后开始语音；默认关闭。
    pub voice_mouse_hold: bool,
    /// 鼠标长按触发时长，毫秒，范围见 [`VOICE_MOUSE_HOLD_MS`]。
    pub voice_mouse_hold_ms: u32,
    /// 录音设备名称；空串使用系统默认麦克风，设备不在时也回到默认。
    pub voice_microphone: String,
    /// 语音输入启用时保持麦克风低占用热待命并保留 300 毫秒预录缓冲（默认开启），按下即录不漏首字。
    pub voice_keep_mic_warm: bool,
    /// 每七天检查已安装语音识别模型更新并自动替换（默认关闭）。
    pub voice_model_auto_update: bool,
    /// 松开语音热键后延录时长（毫秒，默认 150），避免提前松键丢尾字。
    pub voice_tail_ms: u32,
    /// 自定义语音模型保存目录；空串使用默认 `%APPDATA%\FreeType\voice`。
    pub voice_model_dir: String,
    /// 使用整句模型时同时用已装的流式模型做实时预览（默认关闭）。
    pub voice_stream_preview: bool,
    /// 语音听写上屏前自动移除句末句号（默认开启）；不影响句中标点和选区改写。
    pub voice_strip_trailing_period: bool,
    /// 语音 AI 后处理总开关（默认关闭、完全离线）；开启后将识别文字发往用户配置的接口或本机 Ollama。
    pub voice_ai_enabled: bool,
    /// 服务商预设（openai / deepseek / siliconflow / dashscope / zhipu / kimi / volcengine / gemini / groq / openrouter / ollama / custom）。
    pub voice_ai_provider: String,
    /// 自定义接口地址；空串使用所选服务商默认地址。
    pub voice_ai_base_url: String,
    /// 模型名称；空串使用所选服务商默认模型。
    pub voice_ai_model: String,
    /// 接口形态：chat（`/chat/completions`）或 responses（`/responses`）。
    pub voice_ai_api_mode: String,
    /// AI 预设：proofread / punctuation / formal / chat / translate / prompt / intent / notes / custom。
    pub voice_ai_preset: String,
    /// 自定义预设指令（仅 `voice_ai_preset == "custom"` 时使用）。
    pub voice_ai_custom_prompt: String,
    /// AI 请求超时（毫秒，默认 15000）。
    pub voice_ai_timeout_ms: u32,
    /// AI 单次输出 token 上限（默认 4096）。
    pub voice_ai_max_tokens: u32,
    /// 发送前台程序名作术语与语气参考（仅开启 AI 时生效，默认开启）。
    pub voice_ai_send_app_name: bool,
    /// 发送窗口标题作上下文参考（默认关闭）。
    pub voice_ai_send_window_title: bool,
    /// 有选中文字时启动语音，将口述内容作为对选区的改写指令（默认关闭）。
    pub voice_ai_selection_edit: bool,
    /// 快捷键直接用当前 AI 预设润色或翻译当前选中文字（默认关闭）。
    pub hotkey_ai_edit: String,
    /// 按应用覆盖 AI 预设或关闭润色。
    pub voice_ai_app_rules: Vec<VoiceAiAppRule>,

    // —— 实用功能 ——
    /// 快捷短语混入候选（编码完整对上时排第一）。
    pub quick_phrases: bool,
    /// 打字时推荐 emoji。
    pub emoji_suggest: bool,
    /// riqi、shijian 给日期时间候选。
    pub date_time: bool,
    /// strftime templates; list order breaks ties between equally used formats.
    pub date_formats: Vec<String>,
    /// 按类别和稳定标识隐藏辅助推荐；空列表保留全部，旧配置沿用默认行为。
    pub hidden_candidate_options: Vec<String>,
    pub symbol_suggest: bool,
    /// V 模式计算器、数字转大写。
    pub calculator: bool,
    /// 只打 v 再按空格打开工具栏（剪贴板、常用语、符号、表情）。
    pub toolbar: bool,
    /// 记录剪贴板历史（只在内存里），工具栏里能选。
    pub clipboard_history: bool,
    /// 在符号、表情面板按住 Shift 选择时上屏后不关面板，默认关。
    pub shift_keeps_panel: bool,
    /// 邮箱、网址补全：打 @ 出常用邮箱后缀，打 gmail. 出 .com 等。
    pub email_completion: bool,
    /// 词语前缀补全：中文至少两个完整音节，英文见 `add_english_prefix`；默认开启，与上屏联想独立。
    pub long_word_completion: bool,
    /// 中英混输（默认关）：全拼里夹着英文词时给出中英混排的整句（zhegeideabucuo -> 这个idea不错）。
    pub mixed_english: bool,
    /// 未选词的字母后输入 - 或 _ 时保留整串，默认关闭。
    pub symbol_input: bool,
    /// 仅在保留英文连接串时生效；两次减号才插入一个连字符，默认关闭。
    pub symbol_input_double_press: bool,
    /// 上屏联想：一个词上屏以后，候选窗接着给出常跟在它后面的词（默认关）。
    pub predict_next: bool,
    /// 上屏联想时数字键选联想词（默认关，数字照常输入）。
    pub predict_digits: bool,
    /// 仅在数字键选联想词时生效；小键盘数字照常输入，默认关闭。
    pub predict_digits_main_only: bool,
    /// 上屏联想时允许用空格选当前高亮的联想词（默认开）。
    pub predict_space: bool,
    /// 默认开；仅在允许空格选词时生效，单次空格照常交给应用。
    pub predict_double_space: bool,
    /// 上屏联想时左右方向键移动候选高亮（默认开，独立于组字时的方向键设置）。
    pub predict_arrows: bool,
    /// 只在本机统计每日聚合数字，默认关闭。
    pub typing_stats: bool,
    /// 本机候选诊断，默认关闭；含正文，不随备份或同步启用。
    pub candidate_diagnostics: bool,
    /// 0 表示永久；其余是保留天数。
    pub stats_retention: u32,

    // —— 快捷键（off 表示不用） ——
    /// 表情面板：预设或自定义组合，off 表示关闭。
    pub hotkey_emoji: String,
    /// 可选的工具栏组合键，全拼与双拼共用。
    pub hotkey_toolbar: String,
    /// 中英文标点：预设或自定义组合。
    pub hotkey_punct: String,
    /// 简繁切换：预设或自定义组合。
    pub hotkey_traditional: String,
    /// 切换中英文：Shift 以外的预设或自定义组合。
    pub hotkey_mode: String,

    // —— 状态提示 ——
    /// 通知区域（托盘）里的 FreeType 图标。
    pub tray_icon: bool,
    /// 桌面上的悬浮状态栏。
    pub status_bar: bool,
    /// 状态栏一会儿不用就隐藏，切换状态时再出来。
    pub status_bar_autohide: bool,
    pub bar_scale: u32,
    pub bar_icon_size: u32,
    pub bar_hide_seconds: u32,
    pub bar_shadow: bool,
    /// 标点、简繁、表情、设置，位 0–3；中英切换始终显示。
    pub bar_parts: u8,
    /// 切换中英、标点、简繁时在光标旁提示。
    pub hint_on_toggle: bool,
    /// 换到另一个输入框时在光标旁提示当前中英文状态。
    pub hint_on_focus: bool,
    /// 提示在光标的哪边：top-left top top-right bottom-left bottom bottom-right。
    pub hint_position: String,
    /// 开启后由托盘程序后台下载更新，下一次启动时交给完整安装器；默认关闭。
    pub auto_update: bool,
    /// 公共 GitHub 更新和下载代理；空串为直连，custom 使用自定义 HTTPS 前缀。
    pub update_proxy: String,
    pub custom_update_proxy: String,
    /// 安装或更新完成后自动打开设置页；默认关闭，主动打开设置不受影响。
    pub show_settings_after_update: bool,
}

impl Default for Config {
    fn default() -> Self {
        Self {
            theme_mode: "system".into(),
            page_size: 7,
            horizontal: true,
            font_size: 18,
            font_family: DEFAULT_FONT.into(),
            font_face: String::new(),
            previous_font_family: String::new(),
            previous_font_face: String::new(),
            candidate_style: "pink".into(),
            candidate_skin: CandidateSkin::default(),
            first_candidate_text: String::new(),
            first_candidate_bg: String::new(),
            candidate_spacing: CandidateSpacing::default(),
            brand_icon: "default".into(),
            custom_brand_icon: String::new(),
            candidate_wheel: false,
            inline_preedit: "segmented".into(),
            candidate_preedit: true,
            clear_composition_on_blur: false,
            sentence_editor: false,
            sentence_editor_position: "below".into(),
            preedit_size: 0,
            candidate_follow: true,
            candidate_single_line: true,
            force_candidate_window: true,
            font_fallbacks: String::new(),
            fuzzy: false,
            fuzzy_groups: fuzzy::DEFAULT,
            shuangpin: false,
            shuangpin_scheme: "xiaohe".into(),
            shuangpin_show_keys: false,
            typo_correction: true,
            typo_kinds: 0xf,
            typo_mark: false,
            pin_badge: "pushpin".into(),
            rare_chars: false,
            lexicon: String::new(),
            shift_toggle: "both".into(),
            page_keys: page_keys::MINUS,
            select_keys: "off".into(),
            select_keys_shift: false,
            select_keys_ctrl: false,
            pick_char: true,
            arrow_keys: "candidates".into(),
            numpad_dot: true,
            numpad_digits: false,
            fullwidth_punct: true,
            digit_halfwidth_punct: true,
            digit_punct_exceptions: true,
            digit_punct_fullwidth: digit_punct::DEFAULT,
            corner_quotes: false,
            auto_pair: true,
            auto_pair_absorb_closing: false,
            auto_pair_wrap_selection: false,
            dictionary_auto_update: false,
            autospace: true,
            autospace_letters: true,
            autospace_digits: true,
            default_mode: DefaultMode::Chinese,
            mode_scope: "global".into(),
            traditional: false,
            app_presets: false,
            app_preset_rules: Vec::new(),
            vim_mode_apps: Vec::new(),
            english_correction: true,
            english_space: true,
            english_gloss: true,
            hotkey_english: "off".into(),
            hotkey_radical: "off".into(),
            voice_enabled: false,
            voice_model: "x-asr-zh-en-streaming".into(),
            hotkey_voice: "off".into(),
            voice_sound: true,
            voice_mouse_hold: false,
            voice_mouse_hold_ms: 500,
            voice_microphone: String::new(),
            voice_keep_mic_warm: true,
            voice_model_auto_update: false,
            voice_tail_ms: 150,
            voice_model_dir: String::new(),
            voice_stream_preview: false,
            voice_strip_trailing_period: true,
            voice_ai_enabled: false,
            voice_ai_provider: "openai".into(),
            voice_ai_base_url: String::new(),
            voice_ai_model: String::new(),
            voice_ai_api_mode: "chat".into(),
            voice_ai_preset: "proofread".into(),
            voice_ai_custom_prompt: String::new(),
            voice_ai_timeout_ms: 15000,
            voice_ai_max_tokens: 4096,
            voice_ai_send_app_name: true,
            voice_ai_send_window_title: false,
            voice_ai_selection_edit: false,
            hotkey_ai_edit: "off".into(),
            voice_ai_app_rules: Vec::new(),
            quick_phrases: true,
            emoji_suggest: true,
            date_time: true,
            date_formats: [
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
            .collect(),
            hidden_candidate_options: Vec::new(),
            symbol_suggest: true,
            calculator: true,
            toolbar: true,
            clipboard_history: false,
            shift_keeps_panel: false,
            email_completion: true,
            long_word_completion: true,
            mixed_english: false,
            symbol_input: false,
            symbol_input_double_press: false,
            predict_next: false,
            predict_digits: false,
            predict_digits_main_only: false,
            predict_space: true,
            predict_double_space: true,
            predict_arrows: true,
            typing_stats: false,
            candidate_diagnostics: false,
            stats_retention: 365,
            hotkey_emoji: "off".into(),
            hotkey_toolbar: "off".into(),
            hotkey_punct: "off".into(),
            hotkey_traditional: "off".into(),
            hotkey_mode: "off".into(),
            tray_icon: true,
            status_bar: false,
            status_bar_autohide: false,
            bar_scale: 100,
            bar_icon_size: 15,
            bar_hide_seconds: 4,
            bar_shadow: true,
            bar_parts: 0b1011,
            hint_on_toggle: true,
            hint_on_focus: false,
            hint_position: "top-left".into(),
            auto_update: false,
            update_proxy: String::new(),
            custom_update_proxy: String::new(),
            show_settings_after_update: false,
        }
    }
}

/// 双拼方案。
pub const SHUANGPIN_SCHEMES: [&str; 7] = [
    "ziranma",
    "xiaohe",
    "microsoft",
    "sogou",
    "abc",
    "ziguang",
    "pinyinjiajia",
];

pub const CANDIDATE_STYLES: [&str; 5] = ["pink", "blue", "green", "sogou", "custom"];

pub const SHIFT_TOGGLES: [&str; 4] = ["both", "left", "right", "off"];

pub const SELECT_KEYS: [&str; 3] = ["off", "semicolon", "quote"];

pub const ARROW_KEYS: [&str; 2] = ["candidates", "caret"];

pub const MODE_SCOPES: [&str; 2] = ["global", "app"];

pub const HINT_POSITIONS: [&str; 6] = [
    "top-left",
    "top",
    "top-right",
    "bottom-left",
    "bottom",
    "bottom-right",
];

pub const HOTKEYS_EMOJI: [&str; 3] = ["off", "ctrl+shift+e", "ctrl+alt+e"];

pub const HOTKEYS_PUNCT: [&str; 2] = ["off", "ctrl+period"];

pub const HOTKEYS_TRADITIONAL: [&str; 3] = ["off", "ctrl+shift+f", "ctrl+shift+t"];

pub const HOTKEYS_MODE: [&str; 2] = ["off", "ctrl+space"];

/// 指定软件的规则最多几条（设置里手工维护的列表，不需要更多）。
pub const MAX_APP_PRESETS: usize = 200;

/// 规则里的程序名统一成小写文件名：去掉路径，没写扩展名的补上 `.exe`。写不成文件名的返回 None。
pub fn normalize_app_name(name: &str) -> Option<String> {
    let name = name.trim().trim_matches('"');
    let name = name
        .rsplit(['\\', '/'])
        .next()
        .unwrap_or(name)
        .trim()
        .to_lowercase();
    if name.is_empty()
        || name.len() > 260
        || name
            .chars()
            .any(|c| c.is_control() || r#"<>:"|?*"#.contains(c))
    {
        return None;
    }
    Some(if name.ends_with(".exe") {
        name
    } else {
        name + ".exe"
    })
}

/// 不在 `allowed` 里就换成 `fallback`。
pub(super) fn pick(value: &mut String, allowed: &[&str], fallback: &str) {
    if !allowed.contains(&value.as_str()) {
        *value = fallback.into();
    }
}

impl Config {
    /// 只用来判断图像是否变化，不是签名。未选中的自定义图像不影响当前图标缓存。
    pub fn brand_icon_revision(&self) -> u64 {
        use std::hash::{Hash, Hasher};
        let mut hash = std::collections::hash_map::DefaultHasher::new();
        self.brand_icon.hash(&mut hash);
        if self.brand_icon == "custom" {
            self.custom_brand_icon.hash(&mut hash);
        }
        hash.finish()
    }

    /// 把越界的值拉回范围，不认识的取值换成默认值。
    pub fn sanitized(mut self) -> Self {
        let d = Config::default();
        pick(
            &mut self.theme_mode,
            &["system", "light", "dark"],
            &d.theme_mode,
        );
        pick(
            &mut self.update_proxy,
            &["", "gh-proxy.com", "gh-proxy.org", "ghfast.top", "custom"],
            &d.update_proxy,
        );
        self.page_size = self.page_size.clamp(3, 10);
        self.font_size = self.font_size.clamp(12, 72);
        self.first_candidate_text =
            normalize_hex_color(&self.first_candidate_text).unwrap_or_default();
        self.first_candidate_bg = normalize_hex_color(&self.first_candidate_bg).unwrap_or_default();
        self.candidate_spacing = self.candidate_spacing.sanitized();
        for face in [&mut self.font_face, &mut self.previous_font_face] {
            if face.len() > 128 || face.chars().any(char::is_control) {
                face.clear();
            }
        }
        if self.preedit_size != 0 {
            self.preedit_size = self.preedit_size.clamp(10, 36);
        }
        pick(
            &mut self.inline_preedit,
            &["segmented", "spaces", "raw", "off"],
            &d.inline_preedit,
        );
        pick(
            &mut self.sentence_editor_position,
            &["below", "above"],
            &d.sentence_editor_position,
        );
        self.font_fallbacks = self
            .font_fallbacks
            .split([',', '，'])
            .map(str::trim)
            .filter(|name| {
                !name.is_empty() && name.len() <= 64 && !name.chars().any(char::is_control)
            })
            .take(6)
            .collect::<Vec<_>>()
            .join(",");
        let previous = self.previous_font_family.trim();
        self.previous_font_family =
            if previous.len() <= 64 && !previous.chars().any(char::is_control) {
                previous.to_owned()
            } else {
                String::new()
            };
        let family = self.font_family.trim();
        self.font_family = if family.is_empty() || family.len() > 64 {
            d.font_family.clone()
        } else {
            family.to_string()
        };
        self.lexicon = self.lexicon.trim().to_string();
        if self.lexicon.len() > 1024 {
            self.lexicon.clear();
        }
        self.fuzzy_groups &= 0xffff;
        self.bar_scale = self.bar_scale.clamp(75, 150);
        self.bar_icon_size = self.bar_icon_size.clamp(12, 23);
        self.bar_hide_seconds = self.bar_hide_seconds.clamp(1, 60);
        self.bar_parts &= 0xf;
        self.typo_kinds &= 0xf;
        pick(
            &mut self.pin_badge,
            &["off", "pushpin", "paperclip", "dot"],
            &d.pin_badge,
        );
        if ![0, 30, 90, 180, 365].contains(&self.stats_retention) {
            self.stats_retention = d.stats_retention;
        }
        self.page_keys &= 0xf;
        self.digit_punct_fullwidth &= digit_punct::ALL;
        pick(
            &mut self.candidate_style,
            &CANDIDATE_STYLES,
            &d.candidate_style,
        );
        self.candidate_skin = self.candidate_skin.sanitized();
        pick(
            &mut self.brand_icon,
            &["default", "white", "custom"],
            &d.brand_icon,
        );
        // 显示端只导入 256 px PNG；限制配置体积，保留未选中的自定义图标供再次选择。
        if self.custom_brand_icon.len() > 512 * 1024 {
            self.custom_brand_icon.clear();
        }
        if self.brand_icon == "custom" && self.custom_brand_icon.is_empty() {
            self.brand_icon = d.brand_icon.clone();
        }
        pick(
            &mut self.shuangpin_scheme,
            &SHUANGPIN_SCHEMES,
            &d.shuangpin_scheme,
        );
        pick(&mut self.shift_toggle, &SHIFT_TOGGLES, &d.shift_toggle);
        pick(&mut self.select_keys, &SELECT_KEYS, &d.select_keys);
        pick(&mut self.arrow_keys, &ARROW_KEYS, &d.arrow_keys);
        pick(&mut self.mode_scope, &MODE_SCOPES, &d.mode_scope);
        pick(&mut self.hint_position, &HINT_POSITIONS, &d.hint_position);
        // Loading old/imported settings accepts the same grammar as the editor.
        // Invalid or duplicate entries are disabled; interactive saves reject them.
        let mut used = Vec::new();
        for value in [
            &mut self.hotkey_emoji,
            &mut self.hotkey_toolbar,
            &mut self.hotkey_english,
            &mut self.hotkey_radical,
            &mut self.hotkey_voice,
            &mut self.hotkey_ai_edit,
            &mut self.hotkey_punct,
            &mut self.hotkey_traditional,
            &mut self.hotkey_mode,
        ] {
            *value = crate::normalize_hotkey(value).unwrap_or_else(|| "off".into());
            if value != "off" {
                if used.contains(value) {
                    *value = "off".into();
                } else {
                    used.push(value.clone());
                }
            }
        }
        if ![
            "x-asr-zh-en-streaming",
            "x-asr-zh-en-offline",
            "sense-voice-small",
            "fun-asr-nano",
            "qwen3-asr-0.6b",
        ]
        .contains(&self.voice_model.as_str())
        {
            self.voice_model = d.voice_model;
        }
        self.voice_mouse_hold_ms = self
            .voice_mouse_hold_ms
            .clamp(*VOICE_MOUSE_HOLD_MS.start(), *VOICE_MOUSE_HOLD_MS.end());
        self.voice_tail_ms = self
            .voice_tail_ms
            .clamp(*VOICE_TAIL_MS.start(), *VOICE_TAIL_MS.end());
        if self.voice_microphone.len() > 256 || self.voice_microphone.chars().any(char::is_control)
        {
            self.voice_microphone.clear();
        }
        self.voice_model_dir = self.voice_model_dir.trim().to_string();
        if self.voice_model_dir.len() > 260 || self.voice_model_dir.chars().any(char::is_control) {
            self.voice_model_dir.clear();
        }
        if !VOICE_AI_PROVIDERS.contains(&self.voice_ai_provider.as_str()) {
            self.voice_ai_provider = d.voice_ai_provider;
        }
        self.voice_ai_base_url = self.voice_ai_base_url.trim().to_string();
        if self.voice_ai_base_url.len() > 512
            || self.voice_ai_base_url.chars().any(char::is_control)
        {
            self.voice_ai_base_url.clear();
        }
        self.voice_ai_model = self.voice_ai_model.trim().to_string();
        if self.voice_ai_model.len() > 160 || self.voice_ai_model.chars().any(char::is_control) {
            self.voice_ai_model.clear();
        }
        if !VOICE_AI_API_MODES.contains(&self.voice_ai_api_mode.as_str()) {
            self.voice_ai_api_mode = d.voice_ai_api_mode;
        }
        if !VOICE_AI_PRESETS.contains(&self.voice_ai_preset.as_str()) {
            self.voice_ai_preset = d.voice_ai_preset;
        }
        self.voice_ai_custom_prompt = self
            .voice_ai_custom_prompt
            .trim()
            .chars()
            .take(1000)
            .collect();
        self.voice_ai_timeout_ms = self
            .voice_ai_timeout_ms
            .clamp(*VOICE_AI_TIMEOUT_MS.start(), *VOICE_AI_TIMEOUT_MS.end());
        self.voice_ai_max_tokens = self
            .voice_ai_max_tokens
            .clamp(*VOICE_AI_MAX_TOKENS.start(), *VOICE_AI_MAX_TOKENS.end());
        let mut ai_rules: Vec<VoiceAiAppRule> = Vec::new();
        for rule in std::mem::take(&mut self.voice_ai_app_rules) {
            let Some(app) = normalize_app_name(&rule.app) else {
                continue;
            };
            let preset = if rule.preset == "off" || VOICE_AI_PRESETS.contains(&rule.preset.as_str())
            {
                rule.preset
            } else {
                "proofread".into()
            };
            let instruction: String = rule.instruction.trim().chars().take(500).collect();
            if ai_rules.len() < MAX_APP_PRESETS && ai_rules.iter().all(|r| r.app != app) {
                ai_rules.push(VoiceAiAppRule {
                    app,
                    preset,
                    instruction,
                });
            }
        }
        self.voice_ai_app_rules = ai_rules;
        // 同一个程序只留最先的一条：匹配时不分大小写，重复的规则没有意义
        let mut rules: Vec<AppPreset> = Vec::new();
        for rule in std::mem::take(&mut self.app_preset_rules) {
            let Some(app) = normalize_app_name(&rule.app) else {
                continue;
            };
            if rules.len() < MAX_APP_PRESETS && rules.iter().all(|r| r.app != app) {
                rules.push(AppPreset {
                    app,
                    mode: rule.mode,
                });
            }
        }
        self.app_preset_rules = rules;
        self.vim_mode_apps = self
            .vim_mode_apps
            .iter()
            .filter_map(|name| normalize_app_name(name))
            .collect::<std::collections::BTreeSet<_>>()
            .into_iter()
            .collect();
        self
    }

    /// 数字后面的这个 ASCII 标点要不要按中文全角标点输出。
    pub fn allows_fullwidth_after_digit(&self, ascii: char) -> bool {
        if !self.digit_halfwidth_punct {
            return true;
        }
        if !self.digit_punct_exceptions {
            return false;
        }
        let bit = digit_punct::bit_of(ascii);
        bit != 0 && (self.digit_punct_fullwidth & bit) != 0
    }
}

#[cfg(test)]
mod tests {
    use super::Config;

    #[test]
    fn pin_badge_defaults_to_pushpin_and_accepts_paperclip() {
        assert_eq!(Config::default().pin_badge, "pushpin");
        let paperclip = Config {
            pin_badge: "paperclip".into(),
            ..Config::default()
        };
        assert_eq!(paperclip.sanitized().pin_badge, "paperclip");
        let unknown = Config {
            pin_badge: "unknown".into(),
            ..Config::default()
        };
        assert_eq!(unknown.sanitized().pin_badge, "pushpin");
    }

    #[test]
    fn font_size_allows_up_to_72_and_first_candidate_colors_sanitize() {
        let cfg = Config {
            font_size: 96,
            first_candidate_text: "#ABC".into(),
            first_candidate_bg: "not-a-color".into(),
            ..Config::default()
        }
        .sanitized();
        assert_eq!(cfg.font_size, 72);
        assert_eq!(cfg.first_candidate_text, "#aabbcc");
        assert_eq!(cfg.first_candidate_bg, "");
    }
}
