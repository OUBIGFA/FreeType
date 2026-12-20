//! The voice child process. `serve` keeps one recognizer loaded and records one
//! session at a time; `run` feeds a WAV file through the same session code for
//! acceptance tests; `mic_test` streams live loudness for the settings page.
//! The child runs below normal priority without EcoQoS throttling: the user is
//! waiting for the result, not typing.
//!
//! V01: 支持松键短延录（`tail_ms`，默认 150 ms）。
//! V02: 推理异常时退出坏子进程，由宿主下次干净重建；VAD fail-open。
//! V03: 识别完成后执行本地个人词典与替换规则纠错。
//! V04: 开麦提示音时间窗置零（防外放/蓝牙提示音串入首字）与设置页麦克风电平测试。
//! V06: 可选流式预览 + 整句高精度二次出字。
//! AI: 在子进程内完成可选 LLM 润色/翻译/选区语音改写，失败时语音听写 Fail-Open 回退原文。

use super::{
    ai::{self, AiJobConfig},
    recognizer::Recognizer,
    vocabulary, Snapshot,
};
use freetype_protocol::VoiceVocabulary;
use serde::{Deserialize, Serialize};
use std::{
    io::{BufRead, Write},
    path::{Path, PathBuf},
    sync::{
        atomic::{AtomicBool, AtomicU32, Ordering},
        mpsc, Arc,
    },
    thread::JoinHandle,
    time::{Duration, Instant},
};

type Audio = Result<Vec<i16>, String>;

/// V04: 播完开始提示音后对开麦前 180 ms（16 kHz 下 2880 样本）做静默保护，避免提示音串入首字。
const CUE_MASK_SAMPLES: usize = 16_000 * 180 / 1000;

/// 父进程发给 `--voice-host` 的 `start` 负载（单行 JSON）。
#[derive(Clone, Debug, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct StartPayload {
    pub id: u64,
    pub microphone: String,
    pub tail_ms: u32,
    pub sound: bool,
    pub stream_preview: bool,
    pub vocabulary: VoiceVocabulary,
    pub ai: Option<AiJobConfig>,
    pub selection: Option<String>,
}

fn emit(session: u64, state: &str, text: &str, error: &str) -> Result<(), String> {
    send(&Snapshot {
        state: state.into(),
        text: text.into(),
        error: error.into(),
        level: 0,
        session,
    })
}

fn send(value: &Snapshot) -> Result<(), String> {
    // Capture and recognition threads both report; one locked line per event.
    let mut out = std::io::stdout().lock();
    serde_json::to_writer(&mut out, value).map_err(|e| e.to_string())?;
    writeln!(out)
        .and_then(|_| out.flush())
        .map_err(|e| e.to_string())
}

/// Microphone loudness for the listening indicator: -60..-10 dBFS maps to 0..100.
pub fn level(pcm: &[i16]) -> u32 {
    if pcm.is_empty() {
        return 0;
    }
    let power = pcm.iter().map(|&s| f64::from(s).powi(2)).sum::<f64>() / pcm.len() as f64;
    let db = 10.0 * (power.max(1.0) / (32768.0f64 * 32768.0)).log10();
    (((db + 60.0) / 50.0).clamp(0.0, 1.0) * 100.0) as u32
}

/// Translate device failures into the action a user can take.
fn microphone_error(error: &str) -> String {
    let lower = error.to_ascii_lowercase();
    if lower.contains("0x80070005")
        || lower.contains("access is denied")
        || error.contains("拒绝访问")
    {
        "麦克风权限已关闭；请在 Windows 设置 › 隐私和安全性 › 麦克风 中允许桌面应用访问".into()
    } else if error.contains("没有可用的录音设备") {
        "没有找到麦克风；请连接麦克风后重试".into()
    } else {
        format!("无法开始录音：{error}")
    }
}

/// Every installed piece is checked before the microphone opens, so a missing
/// download never records audio that cannot be recognized.
fn check_installed(root: &Path, model: &str) -> Result<(), String> {
    let catalog = super::catalog::catalog();
    let asset = super::catalog::model(model)?;
    super::catalog::ready(root, asset)?;
    super::catalog::ready(root, &catalog.runtime)?;
    // V02: Silero VAD 为 fail-open 辅助组件，存在则用、缺失时允许退回安全切段。
    Ok(())
}

/// Flags shared by the command reader, the capture thread and recognition.
#[derive(Clone)]
struct Controls {
    id: u64,
    /// Release or second press; silence and the length limit set it too.
    stop: Arc<AtomicBool>,
    /// A short press: end automatically after 1.5 seconds of silence.
    tap: Arc<AtomicBool>,
    cancel: Arc<AtomicBool>,
    /// Whether any frame contained speech: an empty result then names the cause.
    heard: Arc<AtomicBool>,
}

impl Controls {
    fn new(id: u64) -> Self {
        let flag = || Arc::new(AtomicBool::new(false));
        Self {
            id,
            stop: flag(),
            tap: flag(),
            cancel: flag(),
            heard: flag(),
        }
    }
    fn cancel(&self) {
        self.cancel.store(true, Ordering::Relaxed);
        self.stop.store(true, Ordering::Relaxed);
    }
}

struct Session {
    controls: Controls,
    payload: StartPayload,
    audio: mpsc::Receiver<Audio>,
    capture: JoinHandle<Result<(), String>>,
}

/// Microphone and command threads do almost no work but must not wait behind
/// model loading and decoding, which use the remaining cores.
fn responsive_thread() {
    use windows::Win32::System::Threading::{
        GetCurrentThread, SetThreadPriority, THREAD_PRIORITY_HIGHEST,
    };
    let _ = unsafe { SetThreadPriority(GetCurrentThread(), THREAD_PRIORITY_HIGHEST) };
}

/// At most 120 seconds of 16 kHz mono PCM can accumulate while the model loads.
fn audio_channel() -> (mpsc::SyncSender<Audio>, mpsc::Receiver<Audio>) {
    mpsc::sync_channel(6000)
}

/// Opens the microphone at once; audio is buffered until the recognizer is free.
fn record(
    controls: Controls,
    microphone: Option<String>,
    tail_ms: u32,
    mask_cue: bool,
    audio: mpsc::SyncSender<Audio>,
) -> Result<(), String> {
    responsive_thread();
    let id = controls.id;
    let failed = Arc::new(AtomicBool::new(false));
    let (tx, overflow) = (audio.clone(), failed.clone());
    let (errors, broken) = (audio.clone(), failed.clone());
    let mut count = 0usize;
    let mut masked_remaining = if mask_cue { CUE_MASK_SAMPLES } else { 0 };
    let mut detector = wowtype_voice::vad::Vad::default();
    let mut last_voice = Instant::now();
    let loudness = Arc::new(AtomicU32::new(0));
    let meter = loudness.clone();
    let flags = controls.clone();
    let stream = wowtype_voice::capture::start_with_error(
        microphone.as_deref(),
        move |mut pcm| {
            // V04: 开麦初期将提示音落入窗口的采样置零，防止外放/蓝牙提示音被录进首字。
            if masked_remaining > 0 {
                let to_zero = masked_remaining.min(pcm.len());
                pcm[..to_zero].fill(0);
                masked_remaining -= to_zero;
            }
            count += pcm.len();
            meter.store(level(&pcm), Ordering::Relaxed);
            for frame in pcm.chunks(320) {
                if detector.push(frame) {
                    last_voice = Instant::now();
                    flags.heard.store(true, Ordering::Relaxed);
                }
            }
            if count >= 16000 * 120
                || (flags.tap.load(Ordering::Relaxed)
                    && last_voice.elapsed() >= Duration::from_millis(1500))
            {
                flags.stop.store(true, Ordering::Relaxed);
            }
            if tx.try_send(Ok(pcm)).is_err() {
                overflow.store(true, Ordering::Relaxed);
            }
        },
        move |error| {
            let _ = errors.try_send(Err(format!("录音设备出错：{error}")));
            broken.store(true, Ordering::Relaxed);
        },
    )
    .map_err(|e| microphone_error(&format!("{e:#}")))?;
    emit(id, "recording", "", "")?;
    let mut reported = Instant::now();
    while !controls.stop.load(Ordering::Relaxed) && !failed.load(Ordering::Relaxed) {
        std::thread::sleep(Duration::from_millis(10));
        if reported.elapsed() >= Duration::from_millis(40) {
            send(&Snapshot {
                state: "level".into(),
                level: loudness.load(Ordering::Relaxed),
                session: id,
                ..Snapshot::default()
            })?;
            reported = Instant::now();
        }
    }
    // V01: 非取消的正常松键后继续延录 tail_ms（默认 150 ms），防止快语速吞掉末字。
    let effective_tail = tail_ms.min(500);
    if effective_tail > 0
        && !controls.cancel.load(Ordering::Relaxed)
        && !failed.load(Ordering::Relaxed)
        && !controls.tap.load(Ordering::Relaxed)
    {
        let tail_deadline = Instant::now() + Duration::from_millis(u64::from(effective_tail));
        while Instant::now() < tail_deadline
            && !controls.cancel.load(Ordering::Relaxed)
            && !failed.load(Ordering::Relaxed)
        {
            std::thread::sleep(Duration::from_millis(10));
        }
    }
    drop(stream);
    if failed.load(Ordering::Relaxed) {
        return Err("录音中断；请检查麦克风或使用较小的模型".into());
    }
    if !controls.cancel.load(Ordering::Relaxed) {
        emit(id, "recognizing", "", "")?;
    }
    Ok(())
}

/// Feeds the session's audio through the recognizer; `None` when cancelled.
fn recognize(recognizer: &mut Recognizer, session: &Session) -> Result<Option<String>, String> {
    let controls = &session.controls;
    recognizer.reset()?;
    let mut last = String::new();
    let mut last_emit = Instant::now();
    for pcm in session.audio.iter() {
        if controls.cancel.load(Ordering::Relaxed) {
            return Ok(None);
        }
        let floats = pcm?
            .into_iter()
            .map(|s| s as f32 / 32768.0)
            .collect::<Vec<_>>();
        let text = recognizer.accept(&floats)?;
        if text != last && last_emit.elapsed() >= Duration::from_millis(80) {
            let state = if controls.stop.load(Ordering::Relaxed) {
                "recognizing"
            } else {
                "recording"
            };
            emit(controls.id, state, &text, "")?;
            last = text;
            last_emit = Instant::now();
        }
    }
    if controls.cancel.load(Ordering::Relaxed) {
        return Ok(None);
    }
    emit(controls.id, "recognizing", &last, "")?;
    recognizer.finish().map(Some)
}

/// Waits for the capture thread, runs V03 vocabulary + optional AI post-processing,
/// and reports the one final result of a session.
fn finish(session: Session, result: Result<Option<String>, String>) -> Result<bool, String> {
    let controls = session.controls.clone();
    let payload = session.payload;
    controls.stop.store(true, Ordering::Relaxed);
    drop(session.audio);
    let captured = session
        .capture
        .join()
        .map_err(|_| "录音线程异常退出".to_string())?;
    let id = controls.id;
    let recognizer_failed = result.is_err();
    match result.and_then(|text| captured.map(|_| text)) {
        Ok(None) => Ok(false),
        Ok(Some(text)) if text.trim().is_empty() => {
            let error = if controls.heard.load(Ordering::Relaxed) {
                "没有识别出文字；请靠近麦克风再说一次"
            } else {
                "没有听到声音；请检查麦克风"
            };
            emit(id, "error", "", error)?;
            Ok(false)
        }
        Ok(Some(raw)) => {
            if controls.cancel.load(Ordering::Relaxed) {
                return Ok(false);
            }
            // V03: 确定性个人词典与替换规则纠正。
            let corrected = vocabulary::apply(&raw, &payload.vocabulary);
            // 选区语音改写：仅在配置了 AI 且有选区时执行；失败不改原选区。
            if let Some(selection) = payload
                .selection
                .as_deref()
                .filter(|s| !s.trim().is_empty())
            {
                let Some(ai_cfg) = payload.ai.as_ref() else {
                    emit(id, "error", "", "未开启语音 AI，无法改写选中文字")?;
                    return Ok(false);
                };
                emit(id, "refining", &corrected, "")?;
                match ai::edit_selection_blocking(ai_cfg, selection, Some(&corrected)) {
                    Ok(res) if !controls.cancel.load(Ordering::Relaxed) => {
                        emit(id, "done", &res.text, "")?;
                    }
                    Ok(_) => {}
                    Err(err) if !controls.cancel.load(Ordering::Relaxed) => {
                        emit(id, "error", "", &err)?;
                    }
                    Err(_) => {}
                }
                return Ok(false);
            }
            // 常规语音听写 AI 润色/翻译：Fail-Open，失败时回退上屏原文并带简短提示。
            if let Some(ai_cfg) = payload.ai.as_ref() {
                emit(id, "refining", &corrected, "")?;
                match ai::refine_blocking(ai_cfg, &corrected) {
                    Ok(res) if !controls.cancel.load(Ordering::Relaxed) => {
                        emit(id, "done", &res.text, "")?;
                    }
                    Ok(_) => {}
                    Err(err) if !controls.cancel.load(Ordering::Relaxed) => {
                        emit(id, "done", &corrected, &format!("{err}，已输入原文"))?;
                    }
                    Err(_) => {}
                }
                return Ok(false);
            }
            emit(id, "done", &corrected, "")?;
            Ok(false)
        }
        Err(_) if controls.cancel.load(Ordering::Relaxed) => Ok(false),
        Err(error) => {
            emit(id, "error", "", &error)?;
            Ok(recognizer_failed)
        }
    }
}

/// Long-lived child: loads the model at once, then serves sessions from stdin
/// commands `start <json>` (or legacy `start <id> <microphone>`), `tap <id>`,
/// `stop <id>` and `cancel <id>`.
pub fn serve(root: &Path, model: &str, stream_preview: bool) -> Result<(), String> {
    let (sessions_tx, sessions) = mpsc::channel::<Session>();
    let (root_path, model_id) = (root.to_path_buf(), model.to_string());
    std::thread::spawn(move || commands(root_path, model_id, sessions_tx));
    let mut recognizer =
        check_installed(root, model).and_then(|_| Recognizer::new(root, model, stream_preview));
    for session in sessions {
        if recognizer.is_err() {
            recognizer = check_installed(root, model)
                .and_then(|_| Recognizer::new(root, model, stream_preview));
        }
        let result = match recognizer.as_mut() {
            Ok(recognizer) => recognize(recognizer, &session),
            Err(error) => Err(error.clone()),
        };
        let bad_instance = finish(session, result)?;
        if bad_instance {
            // V02: 推理异常时主动退出子进程释放坏实例，下次由宿主干净重建。
            break;
        }
    }
    Ok(())
}

fn parse_start(rest: &str) -> Option<StartPayload> {
    let trimmed = rest.trim();
    if trimmed.starts_with('{') {
        serde_json::from_str::<StartPayload>(trimmed).ok()
    } else {
        let mut parts = trimmed.splitn(2, ' ');
        let id = parts.next()?.parse::<u64>().ok()?;
        let microphone = parts.next().unwrap_or("").to_string();
        Some(StartPayload {
            id,
            microphone,
            tail_ms: 150,
            sound: true,
            ..StartPayload::default()
        })
    }
}

fn commands(root: PathBuf, model: String, sessions: mpsc::Sender<Session>) {
    responsive_thread();
    let mut active: Option<Controls> = None;
    for line in std::io::stdin().lock().lines() {
        let Ok(line) = line else { break };
        let mut parts = line.splitn(2, ' ');
        let command = parts.next().unwrap_or("");
        let rest = parts.next().unwrap_or("");
        if command == "start" {
            let Some(payload) = parse_start(rest) else {
                continue;
            };
            if let Some(old) = active.take() {
                old.cancel();
            }
            if let Err(error) = check_installed(&root, &model) {
                let _ = emit(payload.id, "error", "", &error);
                continue;
            }
            let microphone = (!payload.microphone.trim().is_empty())
                .then(|| payload.microphone.trim().to_string());
            let controls = Controls::new(payload.id);
            let (audio_tx, audio) = audio_channel();
            let flags = controls.clone();
            let tail_ms = payload.tail_ms;
            let mask_cue = payload.sound;
            let capture =
                std::thread::spawn(move || record(flags, microphone, tail_ms, mask_cue, audio_tx));
            active = Some(controls.clone());
            let session = Session {
                controls,
                payload,
                audio,
                capture,
            };
            if sessions.send(session).is_err() {
                break;
            }
            continue;
        }
        let Some(id) = rest.trim().parse::<u64>().ok() else {
            continue;
        };
        let Some(controls) = active.as_ref().filter(|c| c.id == id) else {
            continue;
        };
        match command {
            "tap" => controls.tap.store(true, Ordering::Relaxed),
            "stop" => controls.stop.store(true, Ordering::Relaxed),
            "cancel" => controls.cancel(),
            _ => {}
        }
    }
    if let Some(controls) = active {
        controls.cancel();
    }
}

/// V04: `--voice-mic-test [microphone]`：设置页麦克风实时电平测试，stdin 关闭时退出。
pub fn mic_test(microphone: Option<&str>) -> Result<(), String> {
    let stop = Arc::new(AtomicBool::new(false));
    let stop_reader = stop.clone();
    std::thread::spawn(move || {
        for line in std::io::stdin().lock().lines() {
            if line.is_err() || line.as_deref().ok() == Some("stop") {
                break;
            }
        }
        stop_reader.store(true, Ordering::Relaxed);
    });
    let loudness = Arc::new(AtomicU32::new(0));
    let meter = loudness.clone();
    let broken = Arc::new(AtomicBool::new(false));
    let broken_cb = broken.clone();
    let err_slot = Arc::new(std::sync::Mutex::new(String::new()));
    let err_cb = err_slot.clone();
    let _stream = wowtype_voice::capture::start_with_error(
        microphone.filter(|m| !m.trim().is_empty()),
        move |pcm| {
            meter.store(level(&pcm), Ordering::Relaxed);
        },
        move |error| {
            if let Ok(mut e) = err_cb.lock() {
                *e = format!("{error:#}");
            }
            broken_cb.store(true, Ordering::Relaxed);
        },
    )
    .map_err(|e| microphone_error(&format!("{e:#}")))?;

    let mut out = std::io::stdout().lock();
    while !stop.load(Ordering::Relaxed) {
        if broken.load(Ordering::Relaxed) {
            let msg = err_slot.lock().map(|e| e.clone()).unwrap_or_default();
            let _ = writeln!(out, "{}", serde_json::json!({"error": msg}));
            let _ = out.flush();
            return Err(msg);
        }
        let lv = loudness.load(Ordering::Relaxed);
        if writeln!(out, "{}", serde_json::json!({"level": lv}))
            .and_then(|_| out.flush())
            .is_err()
        {
            break;
        }
        std::thread::sleep(Duration::from_millis(50));
    }
    Ok(())
}

/// `--check-voice` loads the model; `--voice-transcribe` recognizes a WAV file.
pub fn run(root: &Path, model: &str, wav: Option<&Path>, check: bool) -> Result<(), String> {
    if check {
        return Recognizer::new(root, model, false).map(drop);
    }
    let path = wav.ok_or("需要测试音频")?.to_path_buf();
    if let Err(error) = check_installed(root, model) {
        emit(1, "error", "", &error)?;
        return Err(error);
    }
    let controls = Controls::new(1);
    controls.heard.store(true, Ordering::Relaxed);
    let (audio_tx, audio) = audio_channel();
    let capture = std::thread::spawn(move || -> Result<(), String> {
        let (rate, channels, samples) =
            wowtype_voice::wav::read_wav(path).map_err(|e| e.to_string())?;
        if rate != 16000 || channels != 1 {
            return Err("测试音频需为 16 kHz 单声道 PCM WAV".into());
        }
        if samples.len() > 16000 * 120 {
            return Err("录音最长 120 秒".into());
        }
        for chunk in samples.chunks(320) {
            if audio_tx.send(Ok(chunk.to_vec())).is_err() {
                break;
            }
        }
        Ok(())
    });
    let session = Session {
        controls,
        payload: StartPayload {
            id: 1,
            ..StartPayload::default()
        },
        audio,
        capture,
    };
    let result = Recognizer::new(root, model, false).and_then(|mut r| recognize(&mut r, &session));
    let failed = result.as_ref().err().cloned();
    let _ = finish(session, result)?;
    failed.map_or(Ok(()), Err)
}
