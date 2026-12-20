//! Session-owned voice input. The input thread only sends commands and drains
//! small status messages; native models and microphone capture live in a child.
//! One child serves many recordings: it keeps the model loaded until it has
//! been idle for [`IDLE_RELEASE`], so a recording starts and ends without load time.
pub mod catalog;
mod cue;
mod ffi;
mod recognizer;
mod worker;

use std::os::windows::process::CommandExt;
use std::{
    collections::HashSet,
    io::{BufRead, BufReader, Write},
    path::{Path, PathBuf},
    process::{Command, Stdio},
    sync::{mpsc, Arc, Mutex},
    time::{Duration, Instant},
};
use wowtype_voice::hotkey::{Action, TriggerConfig, VoiceTrigger};

/// A loaded model stays in memory this long after the last recording, so the
/// next one starts and finishes without waiting for it to load again.
const IDLE_RELEASE: Duration = Duration::from_secs(180);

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
    /// Recording the event belongs to; zero reports a failure of the child itself.
    #[serde(default)]
    pub session: u64,
}

/// What one recording needs from the settings at the moment it starts.
pub struct Options {
    pub root: PathBuf,
    pub model: String,
    /// Empty selects the system default microphone.
    pub microphone: String,
    pub sound: bool,
}

/// The running child process for one model. Commands pass through `open`: once
/// the supervisor has released an idle child it refuses them, and the worker
/// starts a new child instead of losing a command.
struct Child {
    root: PathBuf,
    model: String,
    sound: bool,
    open: Arc<Mutex<bool>>,
    commands: mpsc::Sender<String>,
    events: mpsc::Receiver<Snapshot>,
}

impl Child {
    fn spawn(options: &Options) -> Self {
        let (commands, inbox) = mpsc::channel();
        let (output, events) = mpsc::channel();
        let open = Arc::new(Mutex::new(true));
        let (root, model, sound, gate) = (
            options.root.clone(),
            options.model.clone(),
            options.sound,
            open.clone(),
        );
        std::thread::spawn(move || {
            crate::background_thread();
            if let Err(error) = supervise(&root, &model, sound, &gate, inbox, output.clone()) {
                if sound {
                    cue::play(cue::Cue::Error);
                }
                let _ = output.send(Snapshot {
                    state: "error".into(),
                    error,
                    ..Snapshot::default()
                });
            }
            if let Ok(mut open) = gate.lock() {
                *open = false;
            }
        });
        Self {
            root: options.root.clone(),
            model: options.model.clone(),
            sound: options.sound,
            open,
            commands,
            events,
        }
    }

    fn send(&self, command: String) -> bool {
        self.open
            .lock()
            .is_ok_and(|open| *open && self.commands.send(command).is_ok())
    }
}

pub struct Worker {
    pub owner: Option<u64>,
    /// Current recording; also its session id in the child.
    pub token: u64,
    /// Triggering keysym; zero for a mouse long press.
    pub key: u32,
    trigger: VoiceTrigger,
    child: Option<Child>,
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
            child: None,
            snapshot: Snapshot::default(),
            stopping: false,
            serial: 0,
        }
    }
}
impl Worker {
    /// Sends a command to a child for these options, starting one if needed.
    /// An empty command only makes sure the child runs.
    fn command(&mut self, options: &Options, command: String) {
        let fits = self.child.as_ref().is_some_and(|c| {
            c.root == options.root && c.model == options.model && c.sound == options.sound
        });
        if fits && self.child.as_ref().is_some_and(|c| c.send(command.clone())) {
            return;
        }
        let child = Child::spawn(options);
        child.send(command);
        self.child = Some(child);
    }

    /// Starts the recognizer ahead of a likely recording (mouse held at a caret).
    pub fn prepare(&mut self, options: &Options) {
        self.command(options, String::new());
    }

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
            session: self.token,
            ..Snapshot::default()
        };
        // The cue is the instant confirmation. It is shorter than the time the
        // microphone takes to open, so the recording does not pick it up.
        if options.sound {
            cue::play(cue::Cue::Start);
        }
        let microphone = options.microphone.replace(['\r', '\n'], " ");
        self.command(&options, format!("start {} {microphone}", self.token));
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
        if let Some(child) = &self.child {
            child.send(format!("{command} {}", self.token));
        }
    }
    pub fn poll(&mut self) -> bool {
        let old = self.snapshot.clone();
        if let Some(child) = &self.child {
            for event in child.events.try_iter() {
                // Late events of a cancelled recording never reach the next one.
                if self.owner.is_some() && (event.session == self.token || event.session == 0) {
                    merge(&mut self.snapshot, event);
                }
            }
        }
        self.snapshot != old
    }
    /// Short status beside the caret. Recognized words go to the composition,
    /// so the hint never repeats them. Listening shows from the first frame:
    /// the microphone opens within about 80 ms and audio is kept from then on.
    pub fn hint(&self) -> String {
        if self.stopping || self.snapshot.state == "recognizing" {
            "正在识别".into()
        } else {
            format!("正在聆听 {}", meter(self.snapshot.level))
        }
    }
    /// Ends the current recording; the loaded model stays for the next one.
    pub fn cancel(&mut self) {
        if self.owner.is_some() {
            self.send("cancel");
        }
        self.owner = None;
        self.token = 0;
        self.key = 0;
        self.stopping = false;
        self.snapshot = Snapshot::default();
    }
    /// Ends the recording and releases the child and its model at once.
    pub fn shutdown(&mut self) {
        self.cancel();
        self.child = None;
    }
}
impl Drop for Worker {
    fn drop(&mut self) {
        self.shutdown();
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

/// Owns the child process: forwards commands, relays events with cues, and
/// releases an idle child after [`IDLE_RELEASE`]. Dropping the worker's sender
/// also ends it. Neither process shutdown nor model destruction blocks keys.
fn supervise(
    root: &Path,
    model: &str,
    sound: bool,
    open: &Mutex<bool>,
    inbox: mpsc::Receiver<String>,
    output: mpsc::Sender<Snapshot>,
) -> Result<(), String> {
    let exe = std::env::current_exe().map_err(|e| e.to_string())?;
    let mut child = Command::new(exe)
        .arg("--voice-host")
        .arg(model)
        .arg(root)
        // NORMAL_PRIORITY_CLASS: below the input service (above normal), but not
        // throttled while the user waits for the microphone and the result.
        .creation_flags(0x08000000 | 0x00000020)
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .spawn()
        .map_err(|e| format!("启动语音识别失败：{e}"))?;
    let mut input = child.stdin.take().unwrap();
    let stream = child.stdout.take().unwrap();
    // Recordings still waiting for their final event; idle when empty.
    let busy = Arc::new(Mutex::new(HashSet::<u64>::new()));
    let pending = busy.clone();
    let reader = std::thread::spawn(move || {
        let (mut cued, mut stopped) = (0, false);
        for line in BufReader::new(stream).lines() {
            let Ok(line) = line else { break };
            let Ok(event) = serde_json::from_str::<Snapshot>(&line) else {
                continue;
            };
            if event.session != cued {
                (cued, stopped) = (event.session, false);
            }
            if matches!(event.state.as_str(), "done" | "error") {
                if let Ok(mut busy) = pending.lock() {
                    busy.remove(&event.session);
                }
            }
            if sound {
                match event.state.as_str() {
                    "recognizing" | "done" if !stopped => {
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
    });
    let mut idle_since = Instant::now();
    let initial_marker = catalog::installed_marker(root, model);
    let mut idle_ticks = 0u32;
    let result = loop {
        match inbox.recv_timeout(Duration::from_millis(250)) {
            Ok(command) => {
                idle_since = Instant::now();
                idle_ticks = 0;
                if command.is_empty() {
                    continue;
                }
                let mut parts = command.split(' ');
                if let (Some(verb), Some(Ok(id))) = (parts.next(), parts.next().map(str::parse)) {
                    if let Ok(mut busy) = busy.lock() {
                        match verb {
                            "start" => {
                                busy.clear();
                                busy.insert(id);
                            }
                            "cancel" => {
                                busy.remove(&id);
                            }
                            _ => {}
                        }
                    }
                }
                if writeln!(input, "{command}")
                    .and_then(|_| input.flush())
                    .is_err()
                {
                    break Err("语音识别进程已退出".to_string());
                }
            }
            Err(mpsc::RecvTimeoutError::Disconnected) => break Ok(()),
            Err(mpsc::RecvTimeoutError::Timeout) => {
                if !busy.lock().is_ok_and(|b| b.is_empty()) {
                    idle_since = Instant::now();
                    idle_ticks = 0;
                } else {
                    idle_ticks = idle_ticks.saturating_add(1);
                    let upgraded = idle_ticks % 4 == 0
                        && catalog::installed_marker(root, model) != initial_marker;
                    if upgraded || idle_since.elapsed() >= IDLE_RELEASE {
                        // Close the gate first; a command that slipped in keeps the child.
                        if let Ok(mut gate) = open.lock() {
                            match inbox.try_recv() {
                                Ok(_) => idle_since = Instant::now(),
                                Err(_) => {
                                    *gate = false;
                                    break Ok(());
                                }
                            }
                        }
                    }
                }
            }
        }
        if let Ok(Some(status)) = child.try_wait() {
            break Err(format!("语音识别进程退出：{status}"));
        }
    };
    drop(input);
    let _ = child.kill();
    let _ = child.wait();
    let _ = reader.join();
    result
}

pub fn run(root: &Path, model: &str, wav: Option<&Path>, check: bool) -> Result<(), String> {
    worker::run(root, model, wav, check)
}

/// `--voice-host`: the long-lived recognition child, see `worker::serve`.
pub fn serve(root: &Path, model: &str) -> Result<(), String> {
    worker::serve(root, model)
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
        assert_eq!(
            worker.hint(),
            "正在聆听 ▁▁▁▁▁",
            "listening shows before the first event"
        );
        worker.snapshot = event("recording", "", 0);
        assert_eq!(worker.hint(), "正在聆听 ▁▁▁▁▁");
        worker.snapshot.level = 100;
        assert_eq!(worker.hint(), "正在聆听 ▅▆▇▆▅");
        worker.stopping = true;
        assert_eq!(worker.hint(), "正在识别");
    }
}
