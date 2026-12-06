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
    let value = Snapshot {
        state: state.into(),
        text: text.into(),
        error: error.into(),
    };
    let mut out = std::io::stdout().lock();
    serde_json::to_writer(&mut out, &value).map_err(|e| e.to_string())?;
    writeln!(out)
        .and_then(|_| out.flush())
        .map_err(|e| e.to_string())
}

pub fn run(root: &Path, model: &str, wav: Option<&Path>, check: bool) -> Result<(), String> {
    crate::background_thread();
    if check {
        return Recognizer::new(root, model).map(drop);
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
    let capture_stop = stop.clone();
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
        let stream = wowtype_voice::capture::start_with_error(
            None,
            move |pcm| {
                count += pcm.len();
                for frame in pcm.chunks(320) {
                    if detector.push(frame) {
                        last_voice = Instant::now();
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
        .map_err(|e| format!("无法开始录音：{e}"))?;
        emit("recording", "", "")?;
        while !capture_stop.load(Ordering::Relaxed) && !failed.load(Ordering::Relaxed) {
            std::thread::sleep(Duration::from_millis(20));
        }
        drop(stream);
        drop(audio);
        if failed.load(Ordering::Relaxed) {
            Err("录音中断；请检查麦克风或使用较小的模型".into())
        } else {
            Ok(())
        }
    });
    let result = (|| {
        emit("loading", "", "")?;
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
        Ok(text) => emit("done", &text, ""),
        Err(error) => {
            emit("error", "", &error)?;
            Err(error)
        }
    }
}
