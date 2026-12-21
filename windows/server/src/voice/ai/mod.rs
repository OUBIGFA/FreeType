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
    collections::{HashMap, HashSet},
    path::Path,
    sync::{
        atomic::{AtomicU64, AtomicUsize, Ordering},
        Mutex, OnceLock,
    },
    time::{Duration, Instant, SystemTime, UNIX_EPOCH},
};

use async_openai::{config::OpenAIConfig, Client};
use freetype_protocol::{Config, VoiceAiKeyEntry, VoiceAiKeyStatus};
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
    #[serde(default)]
    pub api_keys: Vec<String>,
    #[serde(default)]
    pub key_strategy: String,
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
    let (api_keys, key_strategy) = load_api_keys_for_provider(data_dir, &config.voice_ai_provider);
    let api_key = api_keys.first().cloned().unwrap_or_default();
    Some(AiJobConfig {
        provider: config.voice_ai_provider.clone(),
        base_url,
        model,
        api_mode: config.voice_ai_api_mode.clone(),
        api_key,
        api_keys,
        key_strategy,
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

#[derive(Clone, Debug, Serialize, Deserialize)]
struct StoredKeyRecord {
    id: String,
    #[serde(default)]
    label: String,
    #[serde(default)]
    provider: String,
    api_key: String,
    #[serde(default = "default_key_enabled")]
    enabled: bool,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
struct SecretVaultPayload {
    #[serde(default)]
    keys: Vec<StoredKeyRecord>,
    #[serde(default = "default_key_strategy")]
    strategy: String,
}

impl Default for SecretVaultPayload {
    fn default() -> Self {
        Self {
            keys: Vec::new(),
            strategy: default_key_strategy(),
        }
    }
}

fn default_key_enabled() -> bool {
    true
}

fn default_key_strategy() -> String {
    "failover".into()
}

pub fn normalize_key_strategy(raw: &str) -> String {
    match raw.trim() {
        "round_robin" => "round_robin".into(),
        _ => "failover".into(),
    }
}

pub fn split_api_keys(raw: &str) -> Vec<String> {
    let mut out = Vec::new();
    for part in raw.split(|c: char| matches!(c, ',' | '，' | ';' | '；' | '\n' | '\r')) {
        let trimmed = part.trim();
        if !trimmed.is_empty() && !out.iter().any(|existing| existing == trimmed) {
            out.push(trimmed.to_string());
        }
    }
    out
}

fn next_key_id() -> String {
    static SEQ: AtomicU64 = AtomicU64::new(1);
    let millis = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_millis())
        .unwrap_or(0);
    let seq = SEQ.fetch_add(1, Ordering::Relaxed);
    format!("key-{millis}-{seq}")
}

fn vault_to_status(vault: &SecretVaultPayload) -> VoiceAiKeyStatus {
    let entries: Vec<VoiceAiKeyEntry> = vault
        .keys
        .iter()
        .map(|record| VoiceAiKeyEntry {
            id: record.id.clone(),
            label: record.label.clone(),
            provider: record.provider.clone(),
            masked: mask_api_key(&record.api_key),
            enabled: record.enabled,
        })
        .collect();
    let first_enabled = entries
        .iter()
        .find(|entry| entry.enabled)
        .or_else(|| entries.first());
    VoiceAiKeyStatus {
        has_key: !entries.is_empty(),
        masked: first_enabled.map(|e| e.masked.clone()).unwrap_or_default(),
        strategy: normalize_key_strategy(&vault.strategy),
        keys: entries,
    }
}

fn load_vault(data_dir: &Path) -> SecretVaultPayload {
    let path = data_dir.join(SECRET_FILE);
    let Ok(raw) = std::fs::read_to_string(&path) else {
        return SecretVaultPayload::default();
    };
    let Ok(env) = serde_json::from_str::<SecretEnvelope>(&raw) else {
        return SecretVaultPayload::default();
    };
    let Ok(plain) = dpapi_unprotect(&env.sealed) else {
        return SecretVaultPayload::default();
    };
    if env.version >= 2 {
        if let Ok(mut vault) = serde_json::from_slice::<SecretVaultPayload>(&plain) {
            vault.strategy = normalize_key_strategy(&vault.strategy);
            vault.keys.retain(|k| !k.api_key.trim().is_empty());
            return vault;
        }
    }
    if let Ok(single) = String::from_utf8(plain) {
        let trimmed = single.trim();
        if !trimmed.is_empty() {
            return SecretVaultPayload {
                keys: vec![StoredKeyRecord {
                    id: "key-1".into(),
                    label: "默认密钥".into(),
                    provider: String::new(),
                    api_key: trimmed.to_string(),
                    enabled: true,
                }],
                strategy: default_key_strategy(),
            };
        }
    }
    SecretVaultPayload::default()
}

fn save_vault(data_dir: &Path, vault: &SecretVaultPayload) -> Result<VoiceAiKeyStatus, String> {
    let path = data_dir.join(SECRET_FILE);
    let strategy = normalize_key_strategy(&vault.strategy);
    if vault.keys.is_empty() {
        if path.exists() {
            std::fs::remove_file(&path).map_err(|e| format!("无法删除已保存的密钥：{e}"))?;
        }
        return Ok(VoiceAiKeyStatus {
            has_key: false,
            masked: String::new(),
            strategy,
            keys: Vec::new(),
        });
    }
    let normalized = SecretVaultPayload {
        keys: vault.keys.clone(),
        strategy,
    };
    let payload = serde_json::to_vec(&normalized).map_err(|e| e.to_string())?;
    let sealed = dpapi_protect(&payload)?;
    let env = SecretEnvelope { version: 2, sealed };
    let temp = data_dir.join(format!("{SECRET_FILE}.{}.tmp", std::process::id()));
    let json = serde_json::to_string_pretty(&env).map_err(|e| e.to_string())? + "\n";
    std::fs::write(&temp, json).map_err(|e| format!("无法写入密钥文件：{e}"))?;
    std::fs::rename(&temp, &path).map_err(|e| {
        let _ = std::fs::remove_file(&temp);
        format!("无法保存密钥文件：{e}")
    })?;
    Ok(vault_to_status(&normalized))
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
    vault_to_status(&load_vault(data_dir))
}

pub fn save_api_key(data_dir: &Path, api_key: &str) -> Result<VoiceAiKeyStatus, String> {
    let mut vault = load_vault(data_dir);
    let keys = split_api_keys(api_key);
    if keys.is_empty() {
        vault.keys.clear();
        return save_vault(data_dir, &vault);
    }
    vault.keys = keys
        .into_iter()
        .enumerate()
        .map(|(index, key)| StoredKeyRecord {
            id: format!("key-{}", index + 1),
            label: if index == 0 {
                "默认密钥".into()
            } else {
                format!("密钥 #{}", index + 1)
            },
            provider: String::new(),
            api_key: key,
            enabled: true,
        })
        .collect();
    save_vault(data_dir, &vault)
}

pub fn upsert_api_key(
    data_dir: &Path,
    id: &str,
    label: &str,
    provider: &str,
    api_key: &str,
    enabled: bool,
) -> Result<VoiceAiKeyStatus, String> {
    let mut vault = load_vault(data_dir);
    let clean_id = id.trim();
    let clean_label = label.trim().to_string();
    let clean_provider = provider.trim().to_string();
    if !clean_id.is_empty() {
        let Some(existing) = vault.keys.iter_mut().find(|record| record.id == clean_id) else {
            return Err("未找到要更新的密钥".into());
        };
        if !clean_label.is_empty() {
            existing.label = clean_label;
        }
        existing.provider = clean_provider;
        existing.enabled = enabled;
        let new_key = api_key.trim();
        if !new_key.is_empty() {
            existing.api_key = new_key.to_string();
        }
        return save_vault(data_dir, &vault);
    }
    let parsed = split_api_keys(api_key);
    if parsed.is_empty() {
        return Err("请输入至少一个有效的 API 密钥".into());
    }
    let batch = parsed.len() > 1;
    for (index, key) in parsed.into_iter().enumerate() {
        if vault
            .keys
            .iter()
            .any(|record| record.api_key == key && record.provider == clean_provider)
        {
            continue;
        }
        let record_label = if clean_label.is_empty() {
            format!("密钥 #{}", vault.keys.len() + 1)
        } else if batch {
            format!("{clean_label} #{}", index + 1)
        } else {
            clean_label.clone()
        };
        vault.keys.push(StoredKeyRecord {
            id: next_key_id(),
            label: record_label,
            provider: clean_provider.clone(),
            api_key: key,
            enabled,
        });
    }
    save_vault(data_dir, &vault)
}

pub fn delete_api_key(data_dir: &Path, id: &str) -> Result<VoiceAiKeyStatus, String> {
    let mut vault = load_vault(data_dir);
    let clean_id = id.trim();
    if clean_id.is_empty() {
        vault.keys.clear();
    } else {
        vault.keys.retain(|record| record.id != clean_id);
    }
    save_vault(data_dir, &vault)
}

pub fn reveal_api_key(data_dir: &Path, id: &str) -> Result<String, String> {
    let vault = load_vault(data_dir);
    let clean_id = id.trim();
    let target = if clean_id.is_empty() {
        vault.keys.first()
    } else {
        vault.keys.iter().find(|record| record.id == clean_id)
    };
    target
        .map(|record| record.api_key.clone())
        .ok_or_else(|| "未找到对应的密钥".into())
}

pub fn set_key_strategy(data_dir: &Path, strategy: &str) -> Result<VoiceAiKeyStatus, String> {
    let mut vault = load_vault(data_dir);
    vault.strategy = normalize_key_strategy(strategy);
    save_vault(data_dir, &vault)
}

pub fn load_api_keys_for_provider(data_dir: &Path, provider: &str) -> (Vec<String>, String) {
    let vault = load_vault(data_dir);
    let clean_provider = provider.trim();
    let mut out = Vec::new();
    // 优先使用绑定当前服务商的启用密钥，其次回退到通用密钥。
    for record in vault
        .keys
        .iter()
        .filter(|r| r.enabled && !clean_provider.is_empty() && r.provider == clean_provider)
    {
        if !out.iter().any(|existing| existing == &record.api_key) {
            out.push(record.api_key.clone());
        }
    }
    for record in vault
        .keys
        .iter()
        .filter(|r| r.enabled && r.provider.is_empty())
    {
        if !out.iter().any(|existing| existing == &record.api_key) {
            out.push(record.api_key.clone());
        }
    }
    (out, normalize_key_strategy(&vault.strategy))
}

pub fn load_api_key(data_dir: &Path) -> Option<String> {
    let vault = load_vault(data_dir);
    vault
        .keys
        .iter()
        .find(|r| r.enabled)
        .or_else(|| vault.keys.first())
        .map(|r| r.api_key.clone())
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

// —— 多密钥调度与故障切换（参考 LiteLLM / OpenAI Gateway 密钥池模式）——

const COOLDOWN_AUTH: Duration = Duration::from_secs(300);
const COOLDOWN_RATE_LIMIT: Duration = Duration::from_secs(60);
const COOLDOWN_TRANSIENT: Duration = Duration::from_secs(15);

fn key_cooldowns() -> &'static Mutex<HashMap<String, Instant>> {
    static COOLDOWNS: OnceLock<Mutex<HashMap<String, Instant>>> = OnceLock::new();
    COOLDOWNS.get_or_init(|| Mutex::new(HashMap::new()))
}

fn round_robin_cursor() -> &'static AtomicUsize {
    static CURSOR: AtomicUsize = AtomicUsize::new(0);
    &CURSOR
}

fn key_cooldown_id(base_url: &str, api_key: &str) -> String {
    format!("{}|{}", base_url.trim_end_matches('/'), api_key.trim())
}

fn mark_key_cooldown(base_url: &str, api_key: &str, duration: Duration) {
    if api_key.trim().is_empty() {
        return;
    }
    if let Ok(mut map) = key_cooldowns().lock() {
        map.insert(
            key_cooldown_id(base_url, api_key),
            Instant::now() + duration,
        );
    }
}

fn clear_key_cooldown(base_url: &str, api_key: &str) {
    if api_key.trim().is_empty() {
        return;
    }
    if let Ok(mut map) = key_cooldowns().lock() {
        map.remove(&key_cooldown_id(base_url, api_key));
    }
}

fn is_key_cooling_down(base_url: &str, api_key: &str, now: Instant) -> bool {
    if api_key.trim().is_empty() {
        return false;
    }
    key_cooldowns()
        .lock()
        .ok()
        .and_then(|map| map.get(&key_cooldown_id(base_url, api_key)).copied())
        .is_some_and(|until| until > now)
}

/// 解析本次请求可用的候选密钥序列：支持顺序故障切换（failover）与轮询均衡（round_robin），
/// 并优先尝试未处于冷却期的健康密钥。无密钥时返回单个空串以兼容本机 Ollama 等无鉴权端点。
fn resolve_candidate_keys(job: &AiJobConfig, base_url: &str) -> Vec<String> {
    let mut pool = Vec::new();
    for key in &job.api_keys {
        for piece in split_api_keys(key) {
            if !pool.iter().any(|existing| existing == &piece) {
                pool.push(piece);
            }
        }
    }
    for piece in split_api_keys(&job.api_key) {
        if !pool.iter().any(|existing| existing == &piece) {
            pool.push(piece);
        }
    }
    if pool.is_empty() {
        return vec![String::new()];
    }
    if pool.len() > 1 && normalize_key_strategy(&job.key_strategy) == "round_robin" {
        let start = round_robin_cursor().fetch_add(1, Ordering::Relaxed) % pool.len();
        pool.rotate_left(start);
    }
    let now = Instant::now();
    let mut healthy = Vec::with_capacity(pool.len());
    let mut cooling = Vec::new();
    for key in pool {
        if is_key_cooling_down(base_url, &key, now) {
            cooling.push(key);
        } else {
            healthy.push(key);
        }
    }
    healthy.extend(cooling);
    healthy
}

fn classify_failover_cooldown(err: &async_openai::error::OpenAIError) -> Option<Duration> {
    match err {
        async_openai::error::OpenAIError::Reqwest(re) => match re.status().map(|s| s.as_u16()) {
            Some(401 | 403) => Some(COOLDOWN_AUTH),
            Some(429) => Some(COOLDOWN_RATE_LIMIT),
            Some(500..=599) => Some(COOLDOWN_TRANSIENT),
            _ if re.is_connect() || re.is_timeout() => Some(COOLDOWN_TRANSIENT),
            _ => None,
        },
        async_openai::error::OpenAIError::ApiError(api) => {
            let code = api
                .api_error
                .code
                .as_deref()
                .unwrap_or("")
                .to_ascii_lowercase();
            let kind = api
                .api_error
                .r#type
                .as_deref()
                .unwrap_or("")
                .to_ascii_lowercase();
            let msg = api.api_error.message.to_ascii_lowercase();
            if code.contains("invalid_api_key")
                || code.contains("authentication")
                || kind.contains("authentication")
                || msg.contains("invalid api key")
                || msg.contains("incorrect api key")
                || msg.contains("unauthorized")
            {
                Some(COOLDOWN_AUTH)
            } else if code.contains("rate_limit")
                || code.contains("insufficient_quota")
                || kind.contains("rate_limit")
                || kind.contains("insufficient_quota")
                || msg.contains("rate limit")
                || msg.contains("quota")
            {
                Some(COOLDOWN_RATE_LIMIT)
            } else {
                None
            }
        }
        _ => None,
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

fn build_client_with_key(
    job: &AiJobConfig,
    api_key: &str,
) -> Result<(Client<OpenAIConfig>, String), String> {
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
    if !api_key.trim().is_empty() {
        cfg = cfg.with_api_key(api_key.trim());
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

/// 带多密钥故障切换/轮询、连接失败微重试（300 ms / 1000 ms）与 Handy 推理字段 4xx 自动回退的统一补全调用。
async fn complete_with_resilience(
    job: &AiJobConfig,
    system: &str,
    user: &str,
    max_tokens: u32,
) -> Result<(String, Option<String>, String, u64), String> {
    if job.model.trim().is_empty() {
        return Err("请先填写或选择 AI 模型名称".into());
    }
    let base_url = normalize_base_url(&job.base_url)?;
    let candidates = resolve_candidate_keys(job, &base_url);
    let key = endpoint_key(&base_url, &job.model);
    let mut use_reasoning = !is_reasoning_rejected(&key);
    let started = Instant::now();
    let backoffs = [Duration::from_millis(300), Duration::from_millis(1000)];
    let mut last_error: Option<String> = None;

    for (index, candidate_key) in candidates.iter().enumerate() {
        let has_next_key = index + 1 < candidates.len();
        let (client, _) = build_client_with_key(job, candidate_key)?;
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
                    clear_key_cooldown(&base_url, candidate_key);
                    let latency_ms =
                        u64::try_from(started.elapsed().as_millis()).unwrap_or(u64::MAX);
                    return Ok((content, finish_reason, model, latency_ms));
                }
                Err(err) if use_reasoning && is_client_4xx(&err) => {
                    remember_reasoning_rejection(key.clone());
                    use_reasoning = false;
                }
                Err(err) if has_next_key && classify_failover_cooldown(&err).is_some() => {
                    if let Some(cd) = classify_failover_cooldown(&err) {
                        mark_key_cooldown(&base_url, candidate_key, cd);
                    }
                    last_error = Some(friendly_openai_error(&err));
                    break;
                }
                Err(err) if is_connect_error(&err) && connect_attempt < backoffs.len() => {
                    tokio::time::sleep(backoffs[connect_attempt]).await;
                    connect_attempt += 1;
                }
                Err(err) => {
                    if let Some(cd) = classify_failover_cooldown(&err) {
                        mark_key_cooldown(&base_url, candidate_key, cd);
                    }
                    return Err(friendly_openai_error(&err));
                }
            }
        }
    }
    Err(last_error.unwrap_or_else(|| "AI 处理失败".into()))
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
        let base_url = match normalize_base_url(&job.base_url) {
            Ok(url) => url,
            Err(error) => {
                return AiModelsOutput {
                    ok: false,
                    models: vec![],
                    error,
                }
            }
        };
        let candidates = resolve_candidate_keys(job, &base_url);
        let mut last_error = String::new();
        for (index, candidate_key) in candidates.iter().enumerate() {
            let (client, _) = match build_client_with_key(job, candidate_key) {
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
                    clear_key_cooldown(&base_url, candidate_key);
                    let mut models: Vec<String> = list
                        .data
                        .into_iter()
                        .map(|m| m.id)
                        .filter(|id| !id.trim().is_empty())
                        .collect();
                    models.sort();
                    models.dedup();
                    return AiModelsOutput {
                        ok: true,
                        models,
                        error: String::new(),
                    };
                }
                Err(err) => {
                    if let Some(cd) = classify_failover_cooldown(&err) {
                        mark_key_cooldown(&base_url, candidate_key, cd);
                    }
                    last_error = friendly_openai_error(&err);
                    if index + 1 >= candidates.len() || classify_failover_cooldown(&err).is_none() {
                        break;
                    }
                }
            }
        }
        AiModelsOutput {
            ok: false,
            models: vec![],
            error: last_error,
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

    #[test]
    fn multi_key_vault_supports_reveal_provider_scoping_and_v1_migration() {
        let dir = std::env::temp_dir().join(format!("freetype-ai-multi-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();

        // 写入旧版 v1 单密钥信封，验证自动迁移并可随时解密查看。
        let sealed = dpapi_protect(b"sk-legacy-11112222").unwrap();
        let legacy = serde_json::to_string(&SecretEnvelope { version: 1, sealed }).unwrap();
        std::fs::write(dir.join(SECRET_FILE), legacy).unwrap();
        let migrated = key_status(&dir);
        assert!(migrated.has_key);
        assert_eq!(migrated.keys.len(), 1);
        assert_eq!(
            reveal_api_key(&dir, &migrated.keys[0].id).unwrap(),
            "sk-legacy-11112222"
        );

        // 批量添加两个 OpenAI 密钥 + 一个 DeepSeek 密钥。
        let status = upsert_api_key(
            &dir,
            "",
            "主池",
            "openai",
            "sk-openai-aaaa1111, sk-openai-bbbb2222",
            true,
        )
        .unwrap();
        assert_eq!(status.keys.len(), 3);
        let status =
            upsert_api_key(&dir, "", "深度求索", "deepseek", "sk-ds-cccc3333", true).unwrap();
        assert_eq!(status.keys.len(), 4);

        // 切换策略为 round_robin，验证按服务商筛选（绑定服务商优先，通用兜底）。
        let status = set_key_strategy(&dir, "round_robin").unwrap();
        assert_eq!(status.strategy, "round_robin");
        let (openai_keys, strat) = load_api_keys_for_provider(&dir, "openai");
        assert_eq!(strat, "round_robin");
        assert_eq!(
            openai_keys,
            vec![
                "sk-openai-aaaa1111".to_string(),
                "sk-openai-bbbb2222".to_string(),
                "sk-legacy-11112222".to_string(),
            ]
        );
        let (ds_keys, _) = load_api_keys_for_provider(&dir, "deepseek");
        assert_eq!(
            ds_keys,
            vec![
                "sk-ds-cccc3333".to_string(),
                "sk-legacy-11112222".to_string(),
            ]
        );

        // 随时重新查看指定密钥明文，并验证删除后立即生效。
        let ds_id = status
            .keys
            .iter()
            .find(|k| k.provider == "deepseek")
            .unwrap()
            .id
            .clone();
        assert_eq!(reveal_api_key(&dir, &ds_id).unwrap(), "sk-ds-cccc3333");
        let after_delete = delete_api_key(&dir, &ds_id).unwrap();
        assert_eq!(after_delete.keys.len(), 3);
        assert!(reveal_api_key(&dir, &ds_id).is_err());

        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn key_pool_router_rotates_and_skips_cooled_down_keys() {
        let base = "https://api.example-router-test.invalid/v1";
        let job = AiJobConfig {
            api_keys: vec!["sk-pool-1".into(), "sk-pool-2".into(), "sk-pool-3".into()],
            key_strategy: "failover".into(),
            ..AiJobConfig::default()
        };
        assert_eq!(
            resolve_candidate_keys(&job, base),
            vec!["sk-pool-1", "sk-pool-2", "sk-pool-3"]
        );
        // 第一个密钥进入冷却后自动排到末尾，立即优先尝试第二个健康密钥。
        mark_key_cooldown(base, "sk-pool-1", Duration::from_secs(60));
        assert_eq!(
            resolve_candidate_keys(&job, base),
            vec!["sk-pool-2", "sk-pool-3", "sk-pool-1"]
        );
        clear_key_cooldown(base, "sk-pool-1");

        // round_robin 模式每次轮转起始密钥。
        let rr = AiJobConfig {
            key_strategy: "round_robin".into(),
            ..job
        };
        let first = resolve_candidate_keys(&rr, base);
        let second = resolve_candidate_keys(&rr, base);
        assert_ne!(first[0], second[0]);
    }
}
