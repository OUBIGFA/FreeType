//! Session-owned voice input. The input thread only sends commands and drains
//! small status messages; native models and microphone capture live in a child.
pub mod catalog;
mod cue;
mod ffi;
mod recognizer;
mod worker;

use std::os::windows::process::CommandExt;
use std::{
    io::{BufRead, BufReader, Write},
    path::{Path, PathBuf},
    process::{Command, Stdio},
    sync::mpsc,
    time::{Duration, Instant},
};
use wowtype_voice::hotkey::{Action, TriggerConfig, VoiceTrigger};

#[derive(Clone, Debug, Default, PartialEq, serde::Serialize, serde::Deserialize)]
pub struct Snapshot {
    pub state: String,
    #[serde(default)]
    pub text: String,
    #[serde(default)]
    pub error: String,
    /// Microphone loudness 0–100; `state == "level"` events carry only this.
    #[serde(default)]
    pub level: u32,
}

/// What one recording needs from the settings at the moment it starts.
pub struct Options {
    pub root: PathBuf,
    pub model: String,
    /// Empty selects the system default microphone.
    pub microphone: String,
    pub sound: bool,
}

pub struct Worker {
    pub owner: Option<u64>,
    pub token: u64,
    /// Triggering keysym; zero for a mouse long press.
    pub key: u32,
    trigger: VoiceTrigger,
    controls: Option<mpsc::Sender<&'static str>>,
    events: Option<mpsc::Receiver<Snapshot>>,
    pub snapshot: Snapshot,
    /// Stop was requested: show recognition before the child confirms it.
    stopping: bool,
    serial: u64,
}
impl Default for Worker {
    fn default() -> Self {
        Self {
            owner: None,
            token: 0,
            key: 0,
            trigger: VoiceTrigger::default(),
            controls: None,
            events: None,
            snapshot: Snapshot::default(),
            stopping: false,
            serial: 0,
        }
    }
}
impl Worker {
    pub fn press(&mut self, owner: u64, key: u32, options: Options) {
        if self.owner == Some(owner) {
            if self.trigger.on_down(Instant::now()).contains(&Action::Stop) {
                self.send("stop");
            }
            return;
        }
        self.cancel();
        self.serial = self.serial.wrapping_add(1).max(1);
        self.token = self.serial;
        self.owner = Some(owner);
        self.key = key;
        self.trigger = VoiceTrigger::new(TriggerConfig::default());
        self.trigger.on_down(Instant::now());
        self.snapshot = Snapshot {
            state: "starting".into(),
            ..Snapshot::default()
        };
        let (control, commands) = mpsc::channel();
        let (output, events) = mpsc::channel();
        self.controls = Some(control);
        self.events = Some(events);
        std::thread::spawn(move || {
            crate::background_thread();
            let sound = options.sound;
            if let Err(error) = run_child(options, commands, output.clone()) {
                if sound {
                    cue::play(cue::Cue::Error);
                }
                let _ = output.send(Snapshot {
                    state: "error".into(),
                    error,
                    ..Snapshot::default()
                });
            }
        });
    }
    pub fn release(&mut self, token: u64) {
        if token == 0 || token != self.token {
            return;
        }
        for action in self.trigger.on_up(Instant::now()) {
            match action {
                Action::Stop => self.send("stop"),
                Action::Continue => self.send("tap"),
                _ => {}
            }
        }
    }
    fn send(&mut self, command: &'static str) {
        self.stopping |= command == "stop";
        if let Some(sender) = &self.controls {
            let _ = sender.send(command);
        }
    }
    pub fn poll(&mut self) -> bool {
        let old = self.snapshot.clone();
        if let Some(events) = &self.events {
            for event in events.try_iter() {
                merge(&mut self.snapshot, event);
            }
        }
        self.snapshot != old
    }
    /// Short status beside the caret. Recognized words go to the composition,
    /// so the hint never repeats them.
    pub fn hint(&self) -> String {
        match self.snapshot.state.as_str() {
            "recording" if !self.stopping => format!("正在聆听 {}", meter(self.snapshot.level)),
            "recording" | "recognizing" => "正在识别".into(),
            _ => "正在打开麦克风".into(),
        }
    }
    pub fn cancel(&mut self) {
        // Dropping the sender asks the background supervisor to kill and reap
        // its child. Neither process shutdown nor model destruction blocks keys.
        self.controls = None;
        self.events = None;
        self.owner = None;
        self.token = 0;
        self.key = 0;
        self.stopping = false;
        self.snapshot = Snapshot::default();
    }
}
impl Drop for Worker {
    fn drop(&mut self) {
        self.cancel();
    }
}

/// Level events only move the meter. The capture thread's "recognizing"
/// notice carries no words and must not erase the partial result.
fn merge(snapshot: &mut Snapshot, event: Snapshot) {
    if event.state == "level" {
        snapshot.level = event.level;
        return;
    }
    let keep = event.text.is_empty() && matches!(event.state.as_str(), "recording" | "recognizing");
    let text = std::mem::take(&mut snapshot.text);
    let level = snapshot.level;
    *snapshot = event;
    snapshot.level = level;
    if keep {
        snapshot.text = text;
    }
}

/// Five block characters shaped like a small waveform; louder speech is taller.
/// ▄ and █ are left out: with Microsoft YaHei they come out wider than the
/// other bars, and the hint window would change width at every update.
fn meter(level: u32) -> String {
    const BARS: [char; 6] = ['▁', '▂', '▃', '▅', '▆', '▇'];
    [0.5f32, 0.8, 1.0, 0.8, 0.5]
        .iter()
        .map(|weight| {
            let height = (level.min(100) as f32 / 100.0 * weight * 5.0).round() as usize;
            BARS[height.min(5)]
        })
        .collect()
}

fn run_child(
    options: Options,
    commands: mpsc::Receiver<&'static str>,
    output: mpsc::Sender<Snapshot>,
) -> Result<(), String> {
    let exe = std::env::current_exe().map_err(|e| e.to_string())?;
    let mut child = Command::new(exe)
        .arg("--voice-worker")
        .arg(&options.model)
        .arg(&options.root)
        .arg(&options.microphone)
        .creation_flags(0x08000000 | 0x00004000)
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .spawn()
        .map_err(|e| format!("启动语音识别失败：{e}"))?;
    let mut input = child.stdin.take().unwrap();
    let stream = child.stdout.take().unwrap();
    let sound = options.sound;
    let reader = std::thread::spawn(move || -> bool {
        let mut complete = false;
        let (mut started, mut stopped) = (false, false);
        for line in BufReader::new(stream).lines() {
            let Ok(line) = line else { break };
            let Ok(event) = serde_json::from_str::<Snapshot>(&line) else {
                continue;
            };
            complete |= event.state == "done" || event.state == "error";
            // Cues play on this background thread, never on the input thread.
            if sound {
                match event.state.as_str() {
                    "recording" if !started => {
                        started = true;
                        cue::play(cue::Cue::Start);
                    }
                    "recognizing" | "done" if started && !stopped => {
                        stopped = true;
                        cue::play(cue::Cue::Stop);
                    }
                    "error" => cue::play(cue::Cue::Error),
                    _ => {}
                }
            }
            if output.send(event).is_err() {
                break;
            }
        }
        complete
    });
    let result = loop {
        match commands.recv_timeout(Duration::from_millis(20)) {
            Ok(command) => {
                if writeln!(input, "{command}")
                    .and_then(|_| input.flush())
                    .is_err()
                {
                    break Err("语音进程已退出".into());
                }
            }
            Err(mpsc::RecvTimeoutError::Disconnected) => break Ok(()),
            Err(mpsc::RecvTimeoutError::Timeout) => {}
        }
        match child.try_wait() {
            Ok(Some(status)) => {
                break if status.success() {
                    Ok(())
                } else {
                    Err(format!("语音识别进程退出：{status}"))
                }
            }
            Ok(None) => {}
            Err(e) => break Err(e.to_string()),
        }
    };
    let _ = child.kill();
    let _ = child.wait();
    drop(input);
    let complete = reader.join().unwrap_or(false);
    if complete {
        Ok(())
    } else {
        result
    }
}

pub fn run(
    root: &Path,
    model: &str,
    wav: Option<&Path>,
    microphone: Option<&str>,
    check: bool,
) -> Result<(), String> {
    worker::run(root, model, wav, microphone, check)
}

/// Input device names for the settings page, as one JSON array on stdout.
pub fn list_microphones() -> Result<(), String> {
    let names = wowtype_voice::capture::list_devices().map_err(|e| format!("{e:#}"))?;
    println!(
        "{}",
        serde_json::to_string(&names).map_err(|e| e.to_string())?
    );
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    fn event(state: &str, text: &str, level: u32) -> Snapshot {
        Snapshot {
            state: state.into(),
            text: text.into(),
            level,
            ..Snapshot::default()
        }
    }

    #[test]
    fn level_and_stop_notices_keep_the_partial_words() {
        let mut snapshot = Snapshot::default();
        merge(&mut snapshot, event("recording", "今天", 0));
        merge(&mut snapshot, event("level", "", 70));
        assert_eq!((snapshot.text.as_str(), snapshot.level), ("今天", 70));
        merge(&mut snapshot, event("recognizing", "", 0));
        assert_eq!(snapshot.state, "recognizing");
        assert_eq!(snapshot.text, "今天");
        merge(&mut snapshot, event("done", "今天天气", 0));
        assert_eq!(snapshot.text, "今天天气");
    }

    #[test]
    fn listening_hint_follows_loudness_and_stop_requests() {
        let mut worker = Worker::default();
        worker.snapshot = event("recording", "", 0);
        assert_eq!(worker.hint(), "正在聆听 ▁▁▁▁▁");
        worker.snapshot.level = 100;
        assert_eq!(worker.hint(), "正在聆听 ▅▆▇▆▅");
        worker.stopping = true;
        assert_eq!(worker.hint(), "正在识别");
    }
}
