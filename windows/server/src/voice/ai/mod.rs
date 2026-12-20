//! 语音与选区 AI 后处理（润色、翻译、改写）。
//!
//! 复用开源社区成熟组件：
//! - HTTP / OpenAI 兼容协议层：`async-openai` 0.43.0（MIT）+ `reqwest` 0.13（MIT OR Apache-2.0）
//! - 语音听写预设、防提示词注入契约、选区 nonce 隔离与答案清洗：
//!   `sunerpy/voltip` `v0.0.20`（commit `25f3006a661c2cfd22ade80588e411292a4073db`，Apache-2.0）
//! - 推理模型自动降速/关闭思考与 4xx 回退缓存策略：
//!   `cjpais/Handy`（commit `da0efb5e43273ce8bd5901362079726b9843d62d`，MIT）
//!
//! 所有网络请求仅在 `--voice-host` 或独立后台线程 / 一次性子进程中执行，
//! 严禁进入服务进程的同步按键引擎线程。

pub mod presets;
pub mod prompt;

use std::{
    collections::HashSet,
    path::Path,
    sync::{Mutex, OnceLock},
    time::{Duration, Instant},
};

use async_openai::{config::OpenAIConfig, Client};
use freetype_protocol::{Config, VoiceAiKeyStatus};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};

pub use presets::{output_token_budget, Preset, MIN_OUTPUT_TOKENS, USER_OUTPUT_CAP};
pub use prompt::{
    edit_nonce, edit_system_prompt, edit_user_message, system_prompt, PromptContext, PromptHints,
    TEMPERATURE,
};

pub const SECRET_FILE: &str = "voice_ai_secret.json";
const MAX_ERROR_BODY_CHARS: usize = 240;

/// 服务商预设元信息：零内置密钥，仅提供官方默认接口地址与推荐快速模型。
#[derive(Clone, Copy, Debug)]
pub struct ProviderSpec {
    pub id: &'static str,
    pub label: &'static str,
    pub default_base_url: &'static str,
    pub default_model: &'static str,
    pub requires_key: bool,
}

pub const PROVIDERS: &[ProviderSpec] = &[
    ProviderSpec {
        id: "openai",
        label: "OpenAI",
        default_base_url: "https://api.openai.com/v1",
        default_model: "gpt-4.1-mini",
        requires_key: true,
    },
    ProviderSpec {
        id: "deepseek",
        label: "DeepSeek",
        default_base_url: "https://api.deepseek.com/v1",
        default_model: "deepseek-chat",
        requires_key: true,
    },
    ProviderSpec {
        id: "siliconflow",
        label: "硅基流动",
        default_base_url: "https://api.siliconflow.cn/v1",
        default_model: "Qwen/Qwen2.5-7B-Instruct",
        requires_key: true,
    },
    ProviderSpec {
        id: "dashscope",
        label: "阿里云百炼",
        default_base_url: "https://dashscope.aliyuncs.com/compatible-mode/v1",
        default_model: "qwen-plus",
        requires_key: true,
    },
    ProviderSpec {
        id: "zhipu",
        label: "智谱清言",
        default_base_url: "https://open.bigmodel.cn/api/paas/v4",
        default_model: "glm-4.5-air",
        requires_key: true,
    },
    ProviderSpec {
        id: "kimi",
        label: "Kimi（月之暗面）",
        default_base_url: "https://api.moonshot.cn/v1",
        default_model: "moonshot-v1-8k",
        requires_key: true,
    },
    ProviderSpec {
        id: "volcengine",
        label: "火山方舟",
        default_base_url: "https://ark.cn-beijing.volces.com/api/v3",
        default_model: "doubao-1-5-lite-32k-250115",
        requires_key: true,
    },
    ProviderSpec {
        id: "gemini",
        label: "Google Gemini",
        default_base_url: "https://generativelanguage.googleapis.com/v1beta/openai",
        default_model: "gemini-2.5-flash",
        requires_key: true,
    },
    ProviderSpec {
        id: "groq",
        label: "Groq",
        default_base_url: "https://api.groq.com/openai/v1",
        default_model: "llama-3.3-70b-versatile",
        requires_key: true,
    },
    ProviderSpec {
        id: "openrouter",
        label: "OpenRouter",
        default_base_url: "https://openrouter.ai/api/v1",
        default_model: "openai/gpt-4.1-mini",
        requires_key: true,
    },
    ProviderSpec {
        id: "ollama",
        label: "本机 Ollama",
        default_base_url: "http://127.0.0.1:11434/v1",
        default_model: "qwen2.5:7b",
        requires_key: false,
    },
    ProviderSpec {
        id: "custom",
        label: "自定义 OpenAI 兼容接口",
        default_base_url: "",
        default_model: "",
        requires_key: false,
    },
];

pub fn provider_spec(id: &str) -> ProviderSpec {
    PROVIDERS
        .iter()
        .copied()
        .find(|p| p.id == id)
        .unwrap_or(PROVIDERS[0])
}

/// 单次 AI 任务所需的完整只读配置快照（从服务进程通过 stdin JSON 传入，绝不放命令行参数）。
#[derive(Clone, Debug, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct AiJobConfig {
    pub provider: String,
    pub base_url: String,
    pub model: String,
    pub api_mode: String,
    pub api_key: String,
    pub preset: String,
    pub custom_prompt: String,
    pub timeout_ms: u32,
    pub max_tokens: u32,
    pub glossary: Vec<String>,
    pub app_name: Option<String>,
    pub window_title: Option<String>,
    pub scene_instruction: Option<String>,
    pub proxy_url: Option<String>,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct AiResult {
    pub text: String,
    pub latency_ms: u64,
    pub model: String,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct AiTestOutput {
    pub ok: bool,
    #[serde(default)]
    pub text: String,
    #[serde(default)]
    pub model: String,
    #[serde(default)]
    pub latency_ms: u64,
    #[serde(default)]
    pub error: String,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct AiModelsOutput {
    pub ok: bool,
    #[serde(default)]
    pub models: Vec<String>,
    #[serde(default)]
    pub error: String,
}

/// 从 `Config` 与当前前台上下文构造一次 AI 任务配置；若被该应用规则设为 `off`，返回 `None`。
pub fn build_job_config(
    config: &Config,
    data_dir: &Path,
    glossary: Vec<String>,
    app_name: Option<&str>,
    window_title: Option<&str>,
) -> Option<AiJobConfig> {
    if !config.voice_ai_enabled {
        return None;
    }
    let mut preset = config.voice_ai_preset.clone();
    let mut scene_instruction: Option<String> = None;
    if let Some(app) = app_name.and_then(freetype_protocol::normalize_app_name) {
        if let Some(rule) = config.voice_ai_app_rules.iter().find(|r| r.app == app) {
            if rule.preset == "off" {
                return None;
            }
            preset = rule.preset.clone();
            if !rule.instruction.trim().is_empty() {
                scene_instruction = Some(rule.instruction.trim().to_string());
            }
        }
    }
    let spec = provider_spec(&config.voice_ai_provider);
    let base_url = if config.voice_ai_base_url.trim().is_empty() {
        spec.default_base_url.to_string()
    } else {
        config.voice_ai_base_url.trim().to_string()
    };
    let model = if config.voice_ai_model.trim().is_empty() {
        spec.default_model.to_string()
    } else {
        config.voice_ai_model.trim().to_string()
    };
    let api_key = load_api_key(data_dir).unwrap_or_default();
    Some(AiJobConfig {
        provider: config.voice_ai_provider.clone(),
        base_url,
        model,
        api_mode: config.voice_ai_api_mode.clone(),
        api_key,
        preset,
        custom_prompt: config.voice_ai_custom_prompt.clone(),
        timeout_ms: config.voice_ai_timeout_ms.clamp(3000, 60000),
        max_tokens: config.voice_ai_max_tokens.clamp(128, 16384),
        glossary,
        app_name: config
            .voice_ai_send_app_name
            .then(|| app_name.map(str::to_string))
            .flatten(),
        window_title: config
            .voice_ai_send_window_title
            .then(|| window_title.map(str::to_string))
            .flatten(),
        scene_instruction,
        proxy_url: None,
    })
}

pub fn preset_from_id<'a>(id: &str, custom_prompt: &'a str) -> Preset<'a> {
    match id {
        "punctuation" => Preset::Punctuation,
        "formal" => Preset::Formal,
        "chat" => Preset::Chat,
        "translate" => Preset::Translate,
        "prompt" => Preset::Prompt,
        "intent" => Preset::Intent,
        "notes" => Preset::Notes,
        "custom" if !custom_prompt.trim().is_empty() => Preset::Custom(custom_prompt.trim()),
        _ => Preset::Proofread,
    }
}

/// 规范化基础接口地址：去掉尾斜杠；若未含 `/v1`、`/v3`、`/v4`、`/openai`、`/compatible-mode` 则自动补 `/v1`。
pub fn normalize_base_url(raw: &str) -> Result<String, String> {
    let trimmed = raw.trim().trim_end_matches('/');
    if trimmed.is_empty() {
        return Err("请先填写 AI 接口地址".into());
    }
    let parsed = reqwest::Url::parse(trimmed).map_err(|_| "AI 接口地址格式无效".to_string())?;
    if !matches!(parsed.scheme(), "http" | "https") || parsed.host_str().is_none() {
        return Err("AI 接口地址必须以 http:// 或 https:// 开头".into());
    }
    if parsed.scheme() == "http" {
        let host = parsed.host_str().unwrap_or("");
        let is_local = host.eq_ignore_ascii_case("localhost")
            || host == "127.0.0.1"
            || host == "::1"
            || host == "[::1]";
        if !is_local {
            return Err("远程 AI 接口必须使用 https://（仅本机地址允许 http://）".into());
        }
    }
    let path = parsed.path().trim_end_matches('/');
    if path.is_empty() {
        Ok(format!("{trimmed}/v1"))
    } else {
        Ok(trimmed.to_string())
    }
}

// —— Windows DPAPI 本机密钥存储（与 windows/app/sync_windows.go 格式一致）——

#[derive(Serialize, Deserialize)]
struct SecretEnvelope {
    version: u32,
    sealed: String,
}

pub fn mask_api_key(key: &str) -> String {
    let trimmed = key.trim();
    if trimmed.is_empty() {
        return String::new();
    }
    let chars: Vec<char> = trimmed.chars().collect();
    if chars.len() <= 8 {
        return "••••".into();
    }
    let prefix: String = chars[..4].iter().collect();
    let suffix: String = chars[chars.len() - 4..].iter().collect();
    format!("{prefix}…{suffix}")
}

pub fn key_status(data_dir: &Path) -> VoiceAiKeyStatus {
    match load_api_key(data_dir) {
        Some(key) if !key.trim().is_empty() => VoiceAiKeyStatus {
            has_key: true,
            masked: mask_api_key(&key),
        },
        _ => VoiceAiKeyStatus::default(),
    }
}

pub fn save_api_key(data_dir: &Path, api_key: &str) -> Result<VoiceAiKeyStatus, String> {
    let path = data_dir.join(SECRET_FILE);
    let trimmed = api_key.trim();
    if trimmed.is_empty() {
        if path.exists() {
            std::fs::remove_file(&path).map_err(|e| format!("无法删除已保存的密钥：{e}"))?;
        }
        return Ok(VoiceAiKeyStatus::default());
    }
    let sealed = dpapi_protect(trimmed.as_bytes())?;
    let env = SecretEnvelope { version: 1, sealed };
    let temp = data_dir.join(format!("{SECRET_FILE}.{}.tmp", std::process::id()));
    let json = serde_json::to_string_pretty(&env).map_err(|e| e.to_string())? + "\n";
    std::fs::write(&temp, json).map_err(|e| format!("无法写入密钥文件：{e}"))?;
    std::fs::rename(&temp, &path).map_err(|e| {
        let _ = std::fs::remove_file(&temp);
        format!("无法保存密钥文件：{e}")
    })?;
    Ok(VoiceAiKeyStatus {
        has_key: true,
        masked: mask_api_key(trimmed),
    })
}

pub fn load_api_key(data_dir: &Path) -> Option<String> {
    let path = data_dir.join(SECRET_FILE);
    let raw = std::fs::read_to_string(&path).ok()?;
    let env: SecretEnvelope = serde_json::from_str(&raw).ok()?;
    let plain = dpapi_unprotect(&env.sealed).ok()?;
    String::from_utf8(plain)
        .ok()
        .filter(|s| !s.trim().is_empty())
}

fn dpapi_protect(data: &[u8]) -> Result<String, String> {
    use windows::Win32::Foundation::{LocalFree, HLOCAL};
    use windows::Win32::Security::Cryptography::{
        CryptBinaryToStringW, CryptProtectData, CRYPTPROTECT_UI_FORBIDDEN, CRYPT_INTEGER_BLOB,
        CRYPT_STRING, CRYPT_STRING_BASE64, CRYPT_STRING_NOCRLF,
    };
    if data.is_empty() {
        return Ok(String::new());
    }
    unsafe {
        let input = CRYPT_INTEGER_BLOB {
            cbData: data.len() as u32,
            pbData: data.as_ptr() as *mut u8,
        };
        let mut output = CRYPT_INTEGER_BLOB::default();
        CryptProtectData(
            &input,
            None,
            None,
            None,
            None,
            CRYPTPROTECT_UI_FORBIDDEN,
            &mut output,
        )
        .map_err(|e| format!("DPAPI 加密失败：{e}"))?;
        let sealed = std::slice::from_raw_parts(output.pbData, output.cbData as usize).to_vec();
        let _ = LocalFree(Some(HLOCAL(output.pbData.cast())));
        let flags = CRYPT_STRING(CRYPT_STRING_BASE64.0 | CRYPT_STRING_NOCRLF);
        let mut len = 0u32;
        if !CryptBinaryToStringW(&sealed, flags, None, &mut len).as_bool() || len == 0 {
            return Err("Base64 编码失败".into());
        }
        let mut buf = vec![0u16; len as usize];
        if !CryptBinaryToStringW(
            &sealed,
            flags,
            Some(windows::core::PWSTR(buf.as_mut_ptr())),
            &mut len,
        )
        .as_bool()
        {
            return Err("Base64 编码失败".into());
        }
        let text = String::from_utf16_lossy(&buf[..(len as usize).min(buf.len())]);
        Ok(text.trim_end_matches('\0').to_string())
    }
}

fn dpapi_unprotect(sealed_b64: &str) -> Result<Vec<u8>, String> {
    use windows::Win32::Foundation::{LocalFree, HLOCAL};
    use windows::Win32::Security::Cryptography::{
        CryptStringToBinaryW, CryptUnprotectData, CRYPTPROTECT_UI_FORBIDDEN, CRYPT_INTEGER_BLOB,
        CRYPT_STRING_BASE64,
    };
    if sealed_b64.is_empty() {
        return Ok(Vec::new());
    }
    let wide: Vec<u16> = sealed_b64.encode_utf16().collect();
    unsafe {
        let mut len = 0u32;
        CryptStringToBinaryW(&wide, CRYPT_STRING_BASE64, None, &mut len, None, None)
            .map_err(|e| format!("Base64 解码失败：{e}"))?;
        let mut raw = vec![0u8; len as usize];
        CryptStringToBinaryW(
            &wide,
            CRYPT_STRING_BASE64,
            Some(raw.as_mut_ptr()),
            &mut len,
            None,
            None,
        )
        .map_err(|e| format!("Base64 解码失败：{e}"))?;
        raw.truncate(len as usize);
        let input = CRYPT_INTEGER_BLOB {
            cbData: raw.len() as u32,
            pbData: raw.as_mut_ptr(),
        };
        let mut output = CRYPT_INTEGER_BLOB::default();
        CryptUnprotectData(
            &input,
            None,
            None,
            None,
            None,
            CRYPTPROTECT_UI_FORBIDDEN,
            &mut output,
        )
        .map_err(|e| format!("DPAPI 解密失败：{e}"))?;
        let plain = std::slice::from_raw_parts(output.pbData, output.cbData as usize).to_vec();
        let _ = LocalFree(Some(HLOCAL(output.pbData.cast())));
        Ok(plain)
    }
}

// —— Handy（MIT）推理模型反慢速参数与 4xx 拒绝缓存 ——

fn reasoning_rejections() -> &'static Mutex<HashSet<String>> {
    static REJECTED: OnceLock<Mutex<HashSet<String>>> = OnceLock::new();
    REJECTED.get_or_init(|| Mutex::new(HashSet::new()))
}

fn endpoint_key(base_url: &str, model: &str) -> String {
    format!("{}|{}", base_url.trim_end_matches('/'), model.trim())
}

fn is_reasoning_rejected(key: &str) -> bool {
    reasoning_rejections()
        .lock()
        .map(|s| s.contains(key))
        .unwrap_or(false)
}

fn remember_reasoning_rejection(key: String) {
    if let Ok(mut s) = reasoning_rejections().lock() {
        s.insert(key);
    }
}

/// 按服务商与模型决定推理关闭/降速字段以及是否省略 `temperature`（参考 cjpais/Handy MIT 与 voltip 实测）。
fn apply_model_compat(
    payload: &mut serde_json::Map<String, Value>,
    provider: &str,
    base_url: &str,
    model: &str,
    include_reasoning_hint: bool,
) -> u32 {
    let base = base_url.to_ascii_lowercase();
    let m = model.to_ascii_lowercase();
    let mut token_bonus = 0u32;

    // Kimi K2.5+/K3 与部分 o 系列推理模型拒绝自定义 temperature=0.2
    let omit_temp = provider == "kimi"
        || base.contains("moonshot.cn")
        || m.starts_with("kimi-k2")
        || m.starts_with("kimi-k3")
        || m.starts_with("o1")
        || m.starts_with("o3")
        || m.starts_with("o4");
    if !omit_temp {
        payload.insert("temperature".into(), json!(TEMPERATURE));
    }

    if !include_reasoning_hint {
        return token_bonus;
    }

    if provider == "dashscope" || base.contains("dashscope.aliyuncs.com") || m.contains("qwen3") {
        payload.insert("enable_thinking".into(), json!(false));
    } else if provider == "deepseek"
        || base.contains("api.deepseek.com")
        || provider == "zhipu"
        || base.contains("bigmodel.cn")
        || provider == "volcengine"
        || base.contains("volces.com")
        || m.starts_with("glm-4.5")
        || m.starts_with("glm-5")
        || m.contains("doubao")
        || m.contains("mimo")
    {
        payload.insert("thinking".into(), json!({ "type": "disabled" }));
    } else if provider == "openrouter" || base.contains("openrouter.ai") {
        payload.insert(
            "reasoning".into(),
            json!({ "effort": "none", "exclude": true }),
        );
    } else if provider == "gemini"
        || base.contains("generativelanguage.googleapis.com")
        || m.contains("gemini")
        || m.contains("gpt-oss")
        || m.starts_with("o1")
        || m.starts_with("o3")
        || m.starts_with("o4")
    {
        payload.insert("reasoning_effort".into(), json!("low"));
        token_bonus = 256;
    }
    token_bonus
}

fn build_client(job: &AiJobConfig) -> Result<(Client<OpenAIConfig>, String), String> {
    let base = normalize_base_url(&job.base_url)?;
    let timeout = Duration::from_millis(u64::from(job.timeout_ms.clamp(3000, 60000)));
    let mut http_builder = reqwest::Client::builder()
        .timeout(timeout)
        .connect_timeout(Duration::from_secs(8))
        .user_agent("FreeType/1.0");
    if let Some(proxy_url) = job.proxy_url.as_deref().filter(|p| !p.trim().is_empty()) {
        if let Ok(proxy) = reqwest::Proxy::all(proxy_url.trim()) {
            http_builder = http_builder.proxy(proxy);
        }
    }
    let http = http_builder
        .build()
        .map_err(|e| format!("无法初始化网络客户端：{e}"))?;
    let mut cfg = OpenAIConfig::new().with_api_base(base.clone());
    if !job.api_key.trim().is_empty() {
        cfg = cfg.with_api_key(job.api_key.trim());
    } else {
        // async-openai 要求非空 api_key 字段；本机 Ollama 等无鉴权端点填占位值。
        cfg = cfg.with_api_key("local");
    }
    Ok((Client::with_config(cfg).with_http_client(http), base))
}

fn is_connect_error(err: &async_openai::error::OpenAIError) -> bool {
    match err {
        async_openai::error::OpenAIError::Reqwest(re) => re.is_connect(),
        _ => false,
    }
}

fn is_client_4xx(err: &async_openai::error::OpenAIError) -> bool {
    match err {
        async_openai::error::OpenAIError::ApiError(api) => {
            let msg = api.api_error.message.to_ascii_lowercase();
            msg.contains("unsupported")
                || msg.contains("unknown")
                || msg.contains("unrecognized")
                || msg.contains("extra_forbidden")
                || msg.contains("reasoning")
                || msg.contains("thinking")
        }
        async_openai::error::OpenAIError::Reqwest(re) => re
            .status()
            .is_some_and(|s| s.as_u16() == 400 || s.as_u16() == 422),
        _ => false,
    }
}

fn friendly_openai_error(err: &async_openai::error::OpenAIError) -> String {
    match err {
        async_openai::error::OpenAIError::Reqwest(re) if re.is_timeout() => "AI 润色超时".into(),
        async_openai::error::OpenAIError::Reqwest(re) if re.is_connect() => {
            "无法连接 AI 服务".into()
        }
        async_openai::error::OpenAIError::Reqwest(re)
            if re
                .status()
                .is_some_and(|s| s.as_u16() == 401 || s.as_u16() == 403) =>
        {
            "AI 密钥无效或无权限".into()
        }
        async_openai::error::OpenAIError::Reqwest(re)
            if re.status().is_some_and(|s| s.as_u16() == 429) =>
        {
            "AI 请求过于频繁".into()
        }
        async_openai::error::OpenAIError::ApiError(api) => {
            let msg: String = api
                .api_error
                .message
                .chars()
                .take(MAX_ERROR_BODY_CHARS)
                .collect();
            format!("AI 服务报错：{msg}")
        }
        other => {
            let msg: String = other
                .to_string()
                .chars()
                .take(MAX_ERROR_BODY_CHARS)
                .collect();
            format!("AI 处理失败：{msg}")
        }
    }
}

async fn complete_once(
    client: &Client<OpenAIConfig>,
    job: &AiJobConfig,
    base_url: &str,
    system: &str,
    user: &str,
    max_tokens: u32,
    include_reasoning_hint: bool,
) -> Result<(String, Option<String>, String), async_openai::error::OpenAIError> {
    if job.api_mode == "responses" {
        let mut body = serde_json::Map::new();
        body.insert("model".into(), json!(job.model));
        body.insert("instructions".into(), json!(system));
        body.insert("input".into(), json!(user));
        let bonus = apply_model_compat(
            &mut body,
            &job.provider,
            base_url,
            &job.model,
            include_reasoning_hint,
        );
        body.insert(
            "max_output_tokens".into(),
            json!(max_tokens.saturating_add(bonus)),
        );
        let resp: Value = client.responses().create_byot(Value::Object(body)).await?;
        let text = extract_responses_text(&resp);
        let incomplete = resp
            .get("status")
            .and_then(Value::as_str)
            .filter(|&s| s == "incomplete")
            .map(|_| "length".to_string());
        let model = resp
            .get("model")
            .and_then(Value::as_str)
            .filter(|m| !m.trim().is_empty())
            .unwrap_or(&job.model)
            .to_string();
        return Ok((text, incomplete, model));
    }

    let mut body = serde_json::Map::new();
    body.insert("model".into(), json!(job.model));
    body.insert(
        "messages".into(),
        json!([
            { "role": "system", "content": system },
            { "role": "user", "content": user }
        ]),
    );
    let bonus = apply_model_compat(
        &mut body,
        &job.provider,
        base_url,
        &job.model,
        include_reasoning_hint,
    );
    body.insert("max_tokens".into(), json!(max_tokens.saturating_add(bonus)));
    let resp: Value = client.chat().create_byot(Value::Object(body)).await?;
    let choice = resp
        .get("choices")
        .and_then(Value::as_array)
        .and_then(|arr| arr.first());
    let content = choice
        .and_then(|c| c.get("message"))
        .and_then(|m| m.get("content"))
        .and_then(Value::as_str)
        .unwrap_or("")
        .to_string();
    let finish_reason = choice
        .and_then(|c| c.get("finish_reason"))
        .and_then(Value::as_str)
        .map(str::to_string);
    let model = resp
        .get("model")
        .and_then(Value::as_str)
        .filter(|m| !m.trim().is_empty())
        .unwrap_or(&job.model)
        .to_string();
    Ok((content, finish_reason, model))
}

fn extract_responses_text(resp: &Value) -> String {
    if let Some(s) = resp.get("output_text").and_then(Value::as_str) {
        if !s.is_empty() {
            return s.to_string();
        }
    }
    let mut out = String::new();
    if let Some(items) = resp.get("output").and_then(Value::as_array) {
        for item in items {
            if let Some(parts) = item.get("content").and_then(Value::as_array) {
                for part in parts {
                    if let Some(text) = part.get("text").and_then(Value::as_str) {
                        out.push_str(text);
                    }
                }
            }
        }
    }
    out
}

/// 带连接失败微重试（300 ms / 1000 ms）与 Handy 推理字段 4xx 自动回退的统一补全调用。
async fn complete_with_resilience(
    job: &AiJobConfig,
    system: &str,
    user: &str,
    max_tokens: u32,
) -> Result<(String, Option<String>, String, u64), String> {
    if job.model.trim().is_empty() {
        return Err("请先填写或选择 AI 模型名称".into());
    }
    let (client, base_url) = build_client(job)?;
    let key = endpoint_key(&base_url, &job.model);
    let mut use_reasoning = !is_reasoning_rejected(&key);
    let started = Instant::now();
    let backoffs = [Duration::from_millis(300), Duration::from_millis(1000)];
    let mut connect_attempt = 0usize;

    loop {
        match complete_once(
            &client,
            job,
            &base_url,
            system,
            user,
            max_tokens,
            use_reasoning,
        )
        .await
        {
            Ok((content, finish_reason, model)) => {
                let latency_ms = u64::try_from(started.elapsed().as_millis()).unwrap_or(u64::MAX);
                return Ok((content, finish_reason, model, latency_ms));
            }
            Err(err) if use_reasoning && is_client_4xx(&err) => {
                remember_reasoning_rejection(key.clone());
                use_reasoning = false;
            }
            Err(err) if is_connect_error(&err) && connect_attempt < backoffs.len() => {
                tokio::time::sleep(backoffs[connect_attempt]).await;
                connect_attempt += 1;
            }
            Err(err) => return Err(friendly_openai_error(&err)),
        }
    }
}

/// 语音听写后处理（校对、翻译、要点纪要、口语聊天等预设）。
pub fn refine_blocking(job: &AiJobConfig, raw_transcript: &str) -> Result<AiResult, String> {
    let trimmed = raw_transcript.trim();
    if trimmed.is_empty() {
        return Err("识别文字为空".into());
    }
    let rt = tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()
        .map_err(|e| format!("无法建立异步运行时：{e}"))?;
    rt.block_on(async {
        let preset = preset_from_id(&job.preset, &job.custom_prompt);
        let hints = PromptHints {
            preset,
            language: None,
            glossary: &job.glossary,
            context: PromptContext {
                app_name: job.app_name.as_deref(),
                window_title: job.window_title.as_deref(),
                instruction: job.scene_instruction.as_deref(),
            },
        };
        let system = system_prompt(&hints);
        let budget = output_token_budget(
            &preset,
            trimmed.chars().count(),
            job.max_tokens.clamp(MIN_OUTPUT_TOKENS, 16384),
        );
        let (content, finish_reason, model, latency_ms) =
            complete_with_resilience(job, &system, trimmed, budget).await?;
        if matches!(finish_reason.as_deref(), Some("length" | "max_tokens")) {
            return Err("AI 输出被截断，已保留原文".into());
        }
        let cleaned = clean_answer(&content);
        if cleaned.trim().is_empty() {
            return Err("AI 返回空内容，已保留原文".into());
        }
        Ok(AiResult {
            text: cleaned,
            latency_ms,
            model,
        })
    })
}

/// 选中文本 AI 改写（语音指令改写或快捷键按当前预设润色/翻译）：
/// 使用 voltip v0.0.20（Apache-2.0）nonce 标签隔离选区，保留原选区首尾空白与引号/代码块。
pub fn edit_selection_blocking(
    job: &AiJobConfig,
    selection: &str,
    spoken_instruction: Option<&str>,
) -> Result<AiResult, String> {
    let core = selection.trim();
    if core.is_empty() {
        return Err("当前没有选中文字".into());
    }
    let rt = tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()
        .map_err(|e| format!("无法建立异步运行时：{e}"))?;
    rt.block_on(async {
        let preset = preset_from_id(&job.preset, &job.custom_prompt);
        let hints = PromptHints {
            preset,
            language: None,
            glossary: &job.glossary,
            context: PromptContext {
                app_name: job.app_name.as_deref(),
                window_title: job.window_title.as_deref(),
                instruction: job.scene_instruction.as_deref(),
            },
        };
        let (system, user, nonce) = if let Some(instruction) =
            spoken_instruction.map(str::trim).filter(|s| !s.is_empty())
        {
            let nonce = edit_nonce(&[core, instruction]);
            (
                edit_system_prompt(&hints),
                edit_user_message(core, instruction, &nonce),
                Some(nonce),
            )
        } else {
            (system_prompt(&hints), core.to_string(), None)
        };
        let cap = job.max_tokens.clamp(MIN_OUTPUT_TOKENS, 16384);
        let budget = edit_token_budget(core.chars().count()).min(cap);
        let (content, finish_reason, model, latency_ms) =
            complete_with_resilience(job, &system, &user, budget).await?;
        if matches!(finish_reason.as_deref(), Some("length" | "max_tokens")) {
            return Err("AI 输出被截断，已保留原选区".into());
        }
        let cleaned = match &nonce {
            Some(n) => clean_edit_answer(&content, selection, n),
            None => preserve_selection_edges(&clean_answer(&content), selection),
        };
        if cleaned.trim().is_empty() {
            return Err("AI 返回空内容，已保留原选区".into());
        }
        Ok(AiResult {
            text: cleaned,
            latency_ms,
            model,
        })
    })
}

/// 一次性 CLI `--voice-ai-models`：使用 `async-openai` `models().list()` 拉取端点可用模型。
pub fn list_models_blocking(job: &AiJobConfig) -> AiModelsOutput {
    let rt = match tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()
    {
        Ok(rt) => rt,
        Err(e) => {
            return AiModelsOutput {
                ok: false,
                models: vec![],
                error: format!("无法建立异步运行时：{e}"),
            }
        }
    };
    rt.block_on(async {
        let (client, _) = match build_client(job) {
            Ok(v) => v,
            Err(error) => {
                return AiModelsOutput {
                    ok: false,
                    models: vec![],
                    error,
                }
            }
        };
        match client.models().list().await {
            Ok(list) => {
                let mut models: Vec<String> = list
                    .data
                    .into_iter()
                    .map(|m| m.id)
                    .filter(|id| !id.trim().is_empty())
                    .collect();
                models.sort();
                models.dedup();
                AiModelsOutput {
                    ok: true,
                    models,
                    error: String::new(),
                }
            }
            Err(err) => AiModelsOutput {
                ok: false,
                models: vec![],
                error: friendly_openai_error(&err),
            },
        }
    })
}

/// 一次性 CLI `--voice-ai-test`：发一条极短样本实测接口连通性、推理参数与响应速度。
pub fn test_connection_blocking(job: &AiJobConfig) -> AiTestOutput {
    let sample = "嗯那个明天上午十点开会啊不对是十点半";
    match refine_blocking(job, sample) {
        Ok(res) => AiTestOutput {
            ok: true,
            text: res.text,
            model: res.model,
            latency_ms: res.latency_ms,
            error: String::new(),
        },
        Err(error) => AiTestOutput {
            ok: false,
            text: String::new(),
            model: job.model.clone(),
            latency_ms: 0,
            error,
        },
    }
}

// —— Adapted from sunerpy/voltip v0.0.20 (Apache-2.0) crates/voltip-refine/src/client.rs ——

/// Output token budget for voice edit: 3× input chars + 128, clamped to [128, USER_OUTPUT_CAP].
pub fn edit_token_budget(input_chars: usize) -> u32 {
    let wanted = u32::try_from(input_chars)
        .unwrap_or(u32::MAX)
        .saturating_mul(3)
        .saturating_add(128);
    wanted.clamp(MIN_OUTPUT_TOKENS, USER_OUTPUT_CAP)
}

/// Tidy a model answer into plain text: normalize line endings, trim, unwrap a code fence that
/// encloses the whole answer, then strip one pair of quotes that wraps the whole answer.
pub fn clean_answer(raw: &str) -> String {
    let normalised = raw.replace("\r\n", "\n").replace('\r', "\n");
    let mut text = normalised.trim();
    text = strip_fence(text).trim();
    text = strip_wrapping_quotes(text).trim();
    text.to_string()
}

fn strip_fence(text: &str) -> &str {
    let Some(rest) = text.strip_prefix("```") else {
        return text;
    };
    let Some(newline) = rest.find('\n') else {
        return text;
    };
    let after_open = &rest[newline + 1..];
    let Some(body) = after_open.strip_suffix("```") else {
        return text;
    };
    body
}

/// Clean an edit answer while preserving original outer whitespace, CRLF style, and intentional
/// fences or quotes present in the original selection.
pub fn clean_edit_answer(raw: &str, selection: &str, nonce: &str) -> String {
    let normalised = raw.replace("\r\n", "\n").replace('\r', "\n");
    let mut text = normalised.trim();
    let open = format!("<selection-{nonce}>");
    let close = format!("</selection-{nonce}>");
    if let Some(inner) = text.strip_prefix(open.as_str()) {
        text = inner.trim();
    }
    if let Some(inner) = text.strip_suffix(close.as_str()) {
        text = inner.trim();
    }
    let core = selection.trim();
    if strip_fence(core) == core {
        text = strip_fence(text).trim();
    }
    if strip_wrapping_quotes(core) == core {
        text = strip_wrapping_quotes(text).trim();
    }
    preserve_selection_edges(text, selection)
}

fn preserve_selection_edges(text: &str, selection: &str) -> String {
    if text.is_empty() {
        return String::new();
    }
    let body = if selection.contains("\r\n") {
        text.replace('\n', "\r\n")
    } else {
        text.to_string()
    };
    let lead = &selection[..selection.len() - selection.trim_start().len()];
    let trail = &selection[selection.trim_end().len()..];
    format!("{lead}{body}{trail}")
}

const QUOTE_PAIRS: [(char, char); 5] = [
    ('"', '"'),
    ('“', '”'),
    ('「', '」'),
    ('『', '』'),
    ('‘', '’'),
];

fn strip_wrapping_quotes(text: &str) -> &str {
    let mut chars = text.chars();
    let (Some(first), Some(last)) = (chars.next(), chars.next_back()) else {
        return text;
    };
    if QUOTE_PAIRS.contains(&(first, last)) {
        return &text[first.len_utf8()..text.len() - last.len_utf8()];
    }
    text
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn clean_answer_strips_code_fences_and_outer_quotes() {
        assert_eq!(
            clean_answer("```text\n明天十点半开会。\n```"),
            "明天十点半开会。"
        );
        assert_eq!(clean_answer("“你好世界”"), "你好世界");
        assert_eq!(clean_answer("「普通内容」"), "普通内容");
    }

    #[test]
    fn clean_edit_answer_preserves_selection_whitespace_and_crlf() {
        let sel = "  hello\r\nworld  ";
        let out = clean_edit_answer("<selection-abc>你好\n世界</selection-abc>", sel, "abc");
        assert_eq!(out, "  你好\r\n世界  ");
    }

    #[test]
    fn reasoning_compat_sets_provider_specific_fields() {
        let mut p = serde_json::Map::new();
        apply_model_compat(
            &mut p,
            "dashscope",
            "https://dashscope.aliyuncs.com/compatible-mode/v1",
            "qwen3-32b",
            true,
        );
        assert_eq!(p.get("enable_thinking"), Some(&json!(false)));

        let mut p2 = serde_json::Map::new();
        apply_model_compat(
            &mut p2,
            "deepseek",
            "https://api.deepseek.com/v1",
            "deepseek-chat",
            true,
        );
        assert_eq!(p2.get("thinking"), Some(&json!({ "type": "disabled" })));

        let mut p3 = serde_json::Map::new();
        apply_model_compat(
            &mut p3,
            "kimi",
            "https://api.moonshot.cn/v1",
            "kimi-k2.5",
            true,
        );
        assert!(p3.get("temperature").is_none());
    }

    #[test]
    fn normalize_base_url_blocks_remote_http_and_allows_localhost() {
        assert_eq!(
            normalize_base_url("http://127.0.0.1:11434").unwrap(),
            "http://127.0.0.1:11434/v1"
        );
        assert!(normalize_base_url("http://api.example.com/v1").is_err());
        assert_eq!(
            normalize_base_url("https://api.openai.com/").unwrap(),
            "https://api.openai.com/v1"
        );
    }

    #[test]
    fn dpapi_round_trip_protects_api_key() {
        let dir = std::env::temp_dir().join(format!("freetype-ai-key-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        let st = save_api_key(&dir, "sk-test-1234567890abcd").unwrap();
        assert!(st.has_key);
        assert_eq!(st.masked, "sk-t…abcd");
        let raw = std::fs::read_to_string(dir.join(SECRET_FILE)).unwrap();
        assert!(!raw.contains("1234567890"));
        assert_eq!(
            load_api_key(&dir).as_deref(),
            Some("sk-test-1234567890abcd")
        );
        let cleared = save_api_key(&dir, "").unwrap();
        assert!(!cleared.has_key);
        assert_eq!(load_api_key(&dir), None);
        let _ = std::fs::remove_dir_all(&dir);
    }
}
