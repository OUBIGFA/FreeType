//! The same capture/decoder pipeline serves live input and WAV acceptance tests.
use super::{recognizer::Recognizer, Snapshot};
use std::{
    io::{BufRead, Write},
    path::Path,
    sync::{
        atomic::{AtomicBool, Ordering},
        mpsc, Arc,
    },
    time::{Duration, Instant},
};

fn emit(state: &str, text: &str, error: &str) -> Result<(), String> {
    send(&Snapshot {
        state: state.into(),
        text: text.into(),
        error: error.into(),
        level: 0,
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

pub fn run(
    root: &Path,
    model: &str,
    wav: Option<&Path>,
    microphone: Option<&str>,
    check: bool,
) -> Result<(), String> {
    crate::background_thread();
    if check {
        return Recognizer::new(root, model).map(drop);
    }
    if let Err(error) = check_installed(root, model) {
        emit("error", "", &error)?;
        return Err(error);
    }
    let stop = Arc::new(AtomicBool::new(false));
    let tap = Arc::new(AtomicBool::new(false));
    if wav.is_none() {
        let (stop, tap) = (stop.clone(), tap.clone());
        std::thread::spawn(move || {
            for line in std::io::stdin().lock().lines() {
                match line.as_deref() {
                    Ok("tap") => tap.store(true, Ordering::Relaxed),
                    Ok("stop") => stop.store(true, Ordering::Relaxed),
                    _ => break,
                }
            }
            stop.store(true, Ordering::Relaxed);
        });
    }
    // At most 120 seconds of 16 kHz mono PCM can accumulate while loading.
    let (audio, chunks) = mpsc::sync_channel::<Result<Vec<i16>, String>>(6000);
    let wav = wav.map(Path::to_path_buf);
    let microphone = microphone.filter(|m| !m.is_empty()).map(str::to_string);
    let capture_stop = stop.clone();
    // Whether any frame contained speech: an empty result then names the cause.
    let heard = Arc::new(AtomicBool::new(wav.is_some()));
    let heard_capture = heard.clone();
    let capture = std::thread::spawn(move || -> Result<(), String> {
        crate::background_thread();
        if let Some(path) = wav {
            let (rate, channels, samples) =
                wowtype_voice::wav::read_wav(path).map_err(|e| e.to_string())?;
            if rate != 16000 || channels != 1 {
                return Err("测试音频需为 16 kHz 单声道 PCM WAV".into());
            }
            if samples.len() > 16000 * 120 {
                return Err("录音最长 120 秒".into());
            }
            for chunk in samples.chunks(320) {
                if audio.send(Ok(chunk.to_vec())).is_err() {
                    break;
                }
            }
            return Ok(());
        }
        let failed = Arc::new(AtomicBool::new(false));
        let (tx, overflow) = (audio.clone(), failed.clone());
        let (errors, broken) = (audio.clone(), failed.clone());
        let mut count = 0;
        let mut detector = wowtype_voice::vad::Vad::default();
        let mut last_voice = Instant::now();
        let (done, mode) = (capture_stop.clone(), tap);
        let loudness = Arc::new(std::sync::atomic::AtomicU32::new(0));
        let meter = loudness.clone();
        let stream = wowtype_voice::capture::start_with_error(
            microphone.as_deref(),
            move |pcm| {
                count += pcm.len();
                meter.store(level(&pcm), Ordering::Relaxed);
                for frame in pcm.chunks(320) {
                    if detector.push(frame) {
                        last_voice = Instant::now();
                        heard_capture.store(true, Ordering::Relaxed);
                    }
                }
                if count >= 16000 * 120
                    || (mode.load(Ordering::Relaxed)
                        && last_voice.elapsed() >= Duration::from_millis(1500))
                {
                    done.store(true, Ordering::Relaxed);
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
        emit("recording", "", "")?;
        let mut reported = Instant::now();
        while !capture_stop.load(Ordering::Relaxed) && !failed.load(Ordering::Relaxed) {
            std::thread::sleep(Duration::from_millis(20));
            // The meter keeps moving while a large model is still loading.
            if reported.elapsed() >= Duration::from_millis(80) {
                send(&Snapshot {
                    state: "level".into(),
                    level: loudness.load(Ordering::Relaxed),
                    ..Snapshot::default()
                })?;
                reported = Instant::now();
            }
        }
        drop(stream);
        if failed.load(Ordering::Relaxed) {
            drop(audio);
            Err("录音中断；请检查麦克风或使用较小的模型".into())
        } else {
            // Reported before the sender closes, so it precedes the final result.
            emit("recognizing", "", "")?;
            drop(audio);
            Ok(())
        }
    });
    let result = (|| {
        let mut recognizer = Recognizer::new(root, model)?;
        let mut last = String::new();
        let mut last_emit = Instant::now();
        for pcm in chunks {
            let floats = pcm?
                .into_iter()
                .map(|s| s as f32 / 32768.0)
                .collect::<Vec<_>>();
            let text = recognizer.accept(&floats)?;
            if text != last && last_emit.elapsed() >= Duration::from_millis(100) {
                emit(
                    if stop.load(Ordering::Relaxed) {
                        "recognizing"
                    } else {
                        "recording"
                    },
                    &text,
                    "",
                )?;
                last = text;
                last_emit = Instant::now();
            }
        }
        emit("recognizing", &last, "")?;
        let text = recognizer.finish()?;
        Ok(text)
    })();
    stop.store(true, Ordering::Relaxed);
    let captured = capture.join().map_err(|_| "录音线程异常退出".to_string())?;
    let result = result.and_then(|text| captured.map(|_| text));
    match result {
        Ok(text) if text.trim().is_empty() => {
            let error = if heard.load(Ordering::Relaxed) {
                "没有识别出文字；请靠近麦克风再说一次"
            } else {
                "没有听到声音；请检查麦克风"
            };
            emit("error", "", error)
        }
        Ok(text) => emit("done", &text, ""),
        Err(error) => {
            emit("error", "", &error)?;
            Err(error)
        }
    }
}
