//! Session-owned voice input and optional AI post-processing. The input thread
//! only sends commands and drains small status messages; native models,
//! microphone capture and LLM HTTP calls live in a child or low-priority thread.
//! One child serves many recordings: it keeps the model loaded until it has
//! been idle for [`IDLE_RELEASE`], so a recording starts and ends without load time.
pub mod ai;
pub mod catalog;
mod cue;
mod ffi;
mod recognizer;
pub mod uia_selection;
pub mod vocabulary;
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
const IDLE_RELEASE: Duration = Duration::from_secs(900);

/// V05: 解析语音模型根目录；配置了有效自定义绝对目录时优先使用，否则落回默认 `data_dir/voice`。
pub fn resolve_voice_root(data_dir: &Path, custom_dir: &str) -> PathBuf {
    let trimmed = custom_dir.trim();
    if !trimmed.is_empty() {
        let candidate = PathBuf::from(trimmed);
        if candidate.is_absolute() {
            return candidate;
        }
    }
    data_dir.join("voice")
}

/// 移除常规语音听写结果末尾的单个句号（`。`、`.`、`．`）。
/// 仅去掉整段结尾的句末句号，保留句中句号、省略号、英文多段单字母缩写（如 `U.S.`、`e.g.`）
/// 以及仅含句号本身的结果。
pub fn strip_trailing_period(text: &str) -> String {
    let trimmed = text.trim_end();
    let Some(last) = trimmed.chars().next_back() else {
        return text.to_string();
    };
    if !matches!(last, '。' | '.' | '．') {
        return text.to_string();
    }
    let prefix = &trimmed[..trimmed.len() - last.len_utf8()];
    if prefix.trim().is_empty() {
        return text.to_string();
    }
    if prefix
        .chars()
        .next_back()
        .is_some_and(|ch| matches!(ch, '。' | '.' | '．'))
    {
        return text.to_string();
    }
    if matches!(last, '.' | '．') && ends_with_dotted_abbreviation(prefix) {
        return text.to_string();
    }
    prefix.to_string()
}

fn ends_with_dotted_abbreviation(prefix: &str) -> bool {
    let last_word = prefix
        .rsplit(|ch: char| ch.is_whitespace())
        .next()
        .unwrap_or("");
    let Some((_, tail)) = last_word.rsplit_once(['.', '．']) else {
        return false;
    };
    let mut chars = tail.chars();
    chars.next().is_some_and(|ch| ch.is_ascii_alphabetic()) && chars.next().is_none()
}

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
    pub keep_mic_warm: bool,
    pub sound: bool,
    pub tail_ms: u32,
    pub stream_preview: bool,
    pub vocabulary: freetype_protocol::VoiceVocabulary,
    pub ai: Option<ai::AiJobConfig>,
    pub selection: Option<String>,
}

/// The running child process for one model. Commands pass through `open`: once
/// the supervisor has released an idle child it refuses them, and the worker
/// starts a new child instead of losing a command.
struct Child {
    root: PathBuf,
    model: String,
    microphone: String,
    keep_mic_warm: bool,
    sound: bool,
    stream_preview: bool,
    open: Arc<Mutex<bool>>,
    commands: mpsc::Sender<String>,
    events: mpsc::Receiver<Snapshot>,
}

impl Child {
    fn spawn(options: &Options) -> Self {
        let (commands, inbox) = mpsc::channel();
        let (output, events) = mpsc::channel();
        let open = Arc::new(Mutex::new(true));
        let (root, model, microphone, keep_mic_warm, sound, stream_preview, gate) = (
            options.root.clone(),
            options.model.clone(),
            options.microphone.clone(),
            options.keep_mic_warm,
            options.sound,
            options.stream_preview,
            open.clone(),
        );
        std::thread::spawn(move || {
            crate::background_thread();
            if let Err(error) = supervise(
                &root,
                &model,
                &microphone,
                keep_mic_warm,
                sound,
                stream_preview,
                &gate,
                inbox,
                output.clone(),
            ) {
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
            microphone: options.microphone.clone(),
            keep_mic_warm: options.keep_mic_warm,
            sound: options.sound,
            stream_preview: options.stream_preview,
            open,
            commands,
            events,
        }
    }

    fn is_open(&self) -> bool {
        self.open.lock().is_ok_and(|open| *open)
    }

    fn send(&self, command: String) -> bool {
        self.open
            .lock()
            .is_ok_and(|open| *open && self.commands.send(command).is_ok())
    }
}

pub struct Worker {
    pub owner: Option<u64>,
    /// Current recording or AI selection task; also its session id.
    pub token: u64,
    /// Triggering keysym; zero for mouse long press or AI selection edit.
    pub key: u32,
    /// Whether the final commit replaces the locked TSF selection range.
    pub replace_selection: bool,
    trigger: VoiceTrigger,
    child: Option<Child>,
    /// Background receiver for direct selection AI edits (`hotkey_ai_edit`).
    ai_events: Option<mpsc::Receiver<Snapshot>>,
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
            replace_selection: false,
            trigger: VoiceTrigger::default(),
            child: None,
            ai_events: None,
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
            c.root == options.root
                && c.model == options.model
                && c.microphone == options.microphone
                && c.keep_mic_warm == options.keep_mic_warm
                && c.sound == options.sound
                && c.stream_preview == options.stream_preview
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

    /// Returns whether a warm child matching these voice options is already alive.
    pub fn is_warm_for(&self, options: &Options) -> bool {
        self.child.as_ref().is_some_and(|c| {
            c.is_open()
                && c.root == options.root
                && c.model == options.model
                && c.microphone == options.microphone
                && c.keep_mic_warm == options.keep_mic_warm
                && c.sound == options.sound
                && c.stream_preview == options.stream_preview
        })
    }

    /// Releases the warm child immediately (for example when voice input is disabled).
    pub fn release_child(&mut self) {
        self.cancel();
        self.child = None;
    }

    pub fn press(&mut self, owner: u64, key: u32, options: Options) {
        if self.owner == Some(owner) && self.ai_events.is_none() {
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
        self.replace_selection = options
            .selection
            .as_deref()
            .is_some_and(|s| !s.trim().is_empty());
        self.trigger = VoiceTrigger::new(TriggerConfig::default());
        self.trigger.on_down(Instant::now());
        self.snapshot = Snapshot {
            state: "starting".into(),
            session: self.token,
            ..Snapshot::default()
        };
        let payload = worker::StartPayload {
            id: self.token,
            microphone: options.microphone.replace(['\r', '\n'], " "),
            tail_ms: options.tail_ms,
            sound: options.sound,
            stream_preview: options.stream_preview,
            vocabulary: options.vocabulary.clone(),
            ai: options.ai.clone(),
            selection: options.selection.clone(),
        };
        let encoded = serde_json::to_string(&payload).unwrap_or_default();
        self.command(&options, format!("start {encoded}"));
    }

    /// Starts a non-blocking background AI rewrite/translation for a selected text
    /// (`hotkey_ai_edit`), reusing the same token polling mechanism without opening
    /// the microphone or blocking the engine thread.
    pub fn start_ai_selection(
        &mut self,
        owner: u64,
        selection: String,
        job: ai::AiJobConfig,
        sound: bool,
    ) {
        self.cancel();
        self.serial = self.serial.wrapping_add(1).max(1);
        let token = self.serial;
        self.token = token;
        self.owner = Some(owner);
        self.key = 0;
        self.replace_selection = true;
        self.snapshot = Snapshot {
            state: "refining".into(),
            session: token,
            ..Snapshot::default()
        };
        let (tx, rx) = mpsc::channel();
        self.ai_events = Some(rx);
        std::thread::spawn(move || {
            crate::background_thread();
            let text = if selection.trim().is_empty() {
                uia_selection::read_focused_selection().unwrap_or_default()
            } else {
                selection
            };
            if text.trim().is_empty() {
                let _ = tx.send(Snapshot {
                    state: "error".into(),
                    error: "当前没有选中文字，或该程序不支持读取选区".into(),
                    session: token,
                    ..Snapshot::default()
                });
                return;
            }
            match ai::edit_selection_blocking(&job, &text, None) {
                Ok(res) => {
                    if sound {
                        cue::play(cue::Cue::Stop);
                    }
                    let _ = tx.send(Snapshot {
                        state: "done".into(),
                        text: res.text,
                        session: token,
                        ..Snapshot::default()
                    });
                }
                Err(error) => {
                    if sound {
                        cue::play(cue::Cue::Error);
                    }
                    let _ = tx.send(Snapshot {
                        state: "error".into(),
                        error,
                        session: token,
                        ..Snapshot::default()
                    });
                }
            }
        });
    }

    pub fn release(&mut self, token: u64) {
        if token == 0 || token != self.token || self.ai_events.is_some() {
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
        if let Some(rx) = &self.ai_events {
            for event in rx.try_iter() {
                if self.owner.is_some() && event.session == self.token {
                    merge(&mut self.snapshot, event);
                }
            }
        } else if let Some(child) = &self.child {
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
    /// so the hint never repeats them.
    pub fn hint(&self) -> String {
        if self.snapshot.state == "refining" {
            if self.replace_selection {
                "正在改写".into()
            } else {
                "正在润色".into()
            }
        } else if self.stopping || self.snapshot.state == "recognizing" {
            "正在识别".into()
        } else {
            format!("正在聆听 {}", meter(self.snapshot.level))
        }
    }
    /// Ends the current recording or AI task; the loaded model stays for the next one.
    pub fn cancel(&mut self) {
        if self.owner.is_some() && self.ai_events.is_none() {
            self.send("cancel");
        }
        self.owner = None;
        self.token = 0;
        self.key = 0;
        self.replace_selection = false;
        self.ai_events = None;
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

/// Level events only move the meter. The capture thread's "recognizing" / "refining"
/// notices carrying empty text must not erase the partial result.
fn merge(snapshot: &mut Snapshot, event: Snapshot) {
    if event.state == "level" {
        snapshot.level = event.level;
        return;
    }
    let keep = event.text.is_empty()
        && matches!(
            event.state.as_str(),
            "recording" | "recognizing" | "refining"
        );
    let text = std::mem::take(&mut snapshot.text);
    let level = snapshot.level;
    *snapshot = event;
    snapshot.level = level;
    if keep {
        snapshot.text = text;
    }
}

/// Five block characters shaped like a small waveform; louder speech is taller.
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

fn command_session_id(command: &str) -> Option<(&str, u64)> {
    let mut parts = command.splitn(2, ' ');
    let verb = parts.next()?;
    let rest = parts.next()?.trim();
    if verb == "start" && rest.starts_with('{') {
        let payload = serde_json::from_str::<worker::StartPayload>(rest).ok()?;
        Some((verb, payload.id))
    } else {
        let id = rest.split_whitespace().next()?.parse::<u64>().ok()?;
        Some((verb, id))
    }
}

/// Owns the child process: forwards commands, relays events with cues, and
/// releases an idle child after [`IDLE_RELEASE`].
fn supervise(
    root: &Path,
    model: &str,
    microphone: &str,
    keep_mic_warm: bool,
    sound: bool,
    stream_preview: bool,
    open: &Mutex<bool>,
    inbox: mpsc::Receiver<String>,
    output: mpsc::Sender<Snapshot>,
) -> Result<(), String> {
    let exe = std::env::current_exe().map_err(|e| e.to_string())?;
    let mut cmd = Command::new(exe);
    cmd.arg("--voice-host").arg(model).arg(root);
    if stream_preview {
        cmd.arg("--stream-preview");
    }
    if keep_mic_warm {
        cmd.arg("--warm-mic");
    }
    if !microphone.trim().is_empty() {
        cmd.arg("--microphone").arg(microphone.trim());
    }
    let mut child = cmd
        .creation_flags(0x08000000 | 0x00000020)
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .spawn()
        .map_err(|e| format!("启动语音识别失败：{e}"))?;
    let mut input = child.stdin.take().unwrap();
    let stream = child.stdout.take().unwrap();
    let busy = Arc::new(Mutex::new(HashSet::<u64>::new()));
    let pending = busy.clone();
    let reader = std::thread::spawn(move || {
        let (mut cued, mut started, mut stopped) = (0, false, false);
        for line in BufReader::new(stream).lines() {
            let Ok(line) = line else { break };
            let Ok(event) = serde_json::from_str::<Snapshot>(&line) else {
                continue;
            };
            if event.session != cued {
                (cued, started, stopped) = (event.session, false, false);
            }
            if matches!(event.state.as_str(), "done" | "error") {
                if let Ok(mut busy) = pending.lock() {
                    busy.remove(&event.session);
                }
            }
            if sound {
                if event.state == "error" {
                    cue::play(cue::Cue::Error);
                } else if !started && event.state == "recording" {
                    started = true;
                    cue::play(cue::Cue::Start);
                } else if !stopped && matches!(event.state.as_str(), "recognizing" | "done") {
                    stopped = true;
                    cue::play(cue::Cue::Stop);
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
                if let Some((verb, id)) = command_session_id(&command) {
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
pub fn serve(
    root: &Path,
    model: &str,
    stream_preview: bool,
    warm_mic: bool,
    microphone: Option<String>,
) -> Result<(), String> {
    worker::serve(root, model, stream_preview, warm_mic, microphone)
}

/// V04: `--voice-mic-test [microphone]`: streams loudness JSON lines for Settings.
pub fn mic_test(microphone: Option<&str>) -> Result<(), String> {
    worker::mic_test(microphone)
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
        merge(&mut snapshot, event("refining", "", 0));
        assert_eq!(snapshot.state, "refining");
        assert_eq!(snapshot.text, "今天");
        merge(&mut snapshot, event("done", "今天天气", 0));
        assert_eq!(snapshot.text, "今天天气");
    }

    #[test]
    fn listening_hint_follows_loudness_stop_and_refining() {
        let mut worker = Worker::default();
        assert_eq!(worker.hint(), "正在聆听 ▁▁▁▁▁");
        worker.snapshot = event("recording", "", 0);
        worker.snapshot.level = 100;
        assert_eq!(worker.hint(), "正在聆听 ▅▆▇▆▅");
        worker.stopping = true;
        assert_eq!(worker.hint(), "正在识别");
        worker.snapshot = event("refining", "原文", 0);
        assert_eq!(worker.hint(), "正在润色");
        worker.replace_selection = true;
        assert_eq!(worker.hint(), "正在改写");
    }

    #[test]
    fn strip_trailing_period_removes_single_sentence_period_and_preserves_edges() {
        assert_eq!(strip_trailing_period("今天天气不错。"), "今天天气不错");
        assert_eq!(strip_trailing_period("今天天气不错。  "), "今天天气不错");
        assert_eq!(strip_trailing_period("第一句。第二句。"), "第一句。第二句");
        assert_eq!(
            strip_trailing_period("第一句。\n第二句。"),
            "第一句。\n第二句"
        );
        assert_eq!(strip_trailing_period("Hello world."), "Hello world");
        assert_eq!(strip_trailing_period("打开 GitHub."), "打开 GitHub");
        assert_eq!(
            strip_trailing_period("Visit github.com."),
            "Visit github.com"
        );
        assert_eq!(strip_trailing_period("今天天气不错．"), "今天天气不错");
        assert_eq!(strip_trailing_period("好。"), "好");

        for preserved in [
            "",
            "。",
            ".",
            "．",
            "今天天气不错？",
            "太棒了！",
            "你好，",
            "等等……",
            "Wait...",
            "Wait..",
            "好吧。。",
            "See e.g.",
            "Made in U.S.",
            "She has a Ph.D.",
            "他说“你好。”",
            "3.14",
        ] {
            assert_eq!(
                strip_trailing_period(preserved),
                preserved,
                "should preserve {preserved:?}"
            );
        }
    }
}
