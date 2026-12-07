//! The voice child process. `serve` keeps one recognizer loaded and records one
//! session at a time; `run` feeds a WAV file through the same session code for
//! acceptance tests. The child runs below normal priority without EcoQoS
//! throttling: the user is waiting for the result, not typing.
use super::{recognizer::Recognizer, Snapshot};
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
fn level(pcm: &[i16]) -> u32 {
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
    if asset.kind != "online" {
        super::catalog::ready(root, &catalog.vad)?;
    }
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
    audio: mpsc::Receiver<Audio>,
    capture: JoinHandle<Result<(), String>>,
}

/// Microphone and command threads do almost no work but must not wait behind
/// model loading and decoding, which use the remaining cores.
fn responsive_thread() {
    use windows::Win32::System::Threading::{
        GetCurrentThread, SetThreadPriority, THREAD_PRIORITY_HIGHEST,
    };
    // Failure only affects scheduling, never the result.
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
    audio: mpsc::SyncSender<Audio>,
) -> Result<(), String> {
    responsive_thread();
    let id = controls.id;
    let failed = Arc::new(AtomicBool::new(false));
    let (tx, overflow) = (audio.clone(), failed.clone());
    let (errors, broken) = (audio.clone(), failed.clone());
    let mut count = 0;
    let mut detector = wowtype_voice::vad::Vad::default();
    let mut last_voice = Instant::now();
    let loudness = Arc::new(AtomicU32::new(0));
    let meter = loudness.clone();
    let flags = controls.clone();
    let stream = wowtype_voice::capture::start_with_error(
        microphone.as_deref(),
        move |pcm| {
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
        // The meter keeps moving while a large model is still loading.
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
    drop(stream);
    if failed.load(Ordering::Relaxed) {
        return Err("录音中断；请检查麦克风或使用较小的模型".into());
    }
    if !controls.cancel.load(Ordering::Relaxed) {
        // Reported before the sender closes, so it precedes the final result.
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

/// Waits for the capture thread and reports the one final result of a session.
fn finish(session: Session, result: Result<Option<String>, String>) -> Result<(), String> {
    let controls = session.controls.clone();
    controls.stop.store(true, Ordering::Relaxed);
    drop(session.audio);
    let captured = session
        .capture
        .join()
        .map_err(|_| "录音线程异常退出".to_string())?;
    let id = controls.id;
    match result.and_then(|text| captured.map(|_| text)) {
        Ok(None) => Ok(()),
        Ok(Some(text)) if text.trim().is_empty() => {
            let error = if controls.heard.load(Ordering::Relaxed) {
                "没有识别出文字；请靠近麦克风再说一次"
            } else {
                "没有听到声音；请检查麦克风"
            };
            emit(id, "error", "", error)
        }
        Ok(Some(text)) => emit(id, "done", &text, ""),
        Err(_) if controls.cancel.load(Ordering::Relaxed) => Ok(()),
        Err(error) => emit(id, "error", "", &error),
    }
}

/// Long-lived child: loads the model at once, then serves sessions from stdin
/// commands `start <id> <microphone>`, `tap <id>`, `stop <id>` and `cancel <id>`.
/// The parent ends it by closing stdin (idle, disabled or another model).
pub fn serve(root: &Path, model: &str) -> Result<(), String> {
    let (sessions_tx, sessions) = mpsc::channel::<Session>();
    let (root_path, model_id) = (root.to_path_buf(), model.to_string());
    std::thread::spawn(move || commands(root_path, model_id, sessions_tx));
    let mut recognizer = check_installed(root, model).and_then(|_| Recognizer::new(root, model));
    for session in sessions {
        if recognizer.is_err() {
            // A model downloaded after this process started is picked up here.
            recognizer = check_installed(root, model).and_then(|_| Recognizer::new(root, model));
        }
        let result = match recognizer.as_mut() {
            Ok(recognizer) => recognize(recognizer, &session),
            Err(error) => Err(error.clone()),
        };
        finish(session, result)?;
    }
    Ok(())
}

fn commands(root: PathBuf, model: String, sessions: mpsc::Sender<Session>) {
    responsive_thread();
    let mut active: Option<Controls> = None;
    for line in std::io::stdin().lock().lines() {
        let Ok(line) = line else { break };
        let mut parts = line.splitn(3, ' ');
        let command = parts.next().unwrap_or("");
        let Some(id) = parts.next().and_then(|id| id.parse::<u64>().ok()) else {
            continue;
        };
        if command == "start" {
            if let Some(old) = active.take() {
                old.cancel();
            }
            if let Err(error) = check_installed(&root, &model) {
                let _ = emit(id, "error", "", &error);
                continue;
            }
            let microphone = parts.next().filter(|m| !m.is_empty()).map(str::to_string);
            let controls = Controls::new(id);
            let (audio_tx, audio) = audio_channel();
            let flags = controls.clone();
            let capture = std::thread::spawn(move || record(flags, microphone, audio_tx));
            active = Some(controls.clone());
            let session = Session {
                controls,
                audio,
                capture,
            };
            if sessions.send(session).is_err() {
                break;
            }
            continue;
        }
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

/// `--check-voice` loads the model; `--voice-transcribe` recognizes a WAV file.
pub fn run(root: &Path, model: &str, wav: Option<&Path>, check: bool) -> Result<(), String> {
    if check {
        return Recognizer::new(root, model).map(drop);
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
        audio,
        capture,
    };
    let result = Recognizer::new(root, model).and_then(|mut r| recognize(&mut r, &session));
    let failed = result.as_ref().err().cloned();
    finish(session, result)?;
    failed.map_or(Ok(()), Err)
}
