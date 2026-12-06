//! Session-owned voice input. The input thread only sends commands and drains
//! small status messages; native models and microphone capture live in a child.
pub mod catalog;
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
}

pub struct Worker {
    pub owner: Option<u64>,
    pub token: u64,
    pub key: u32,
    trigger: VoiceTrigger,
    controls: Option<mpsc::Sender<&'static str>>,
    events: Option<mpsc::Receiver<Snapshot>>,
    pub snapshot: Snapshot,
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
            serial: 0,
        }
    }
}
impl Worker {
    pub fn press(&mut self, owner: u64, key: u32, root: PathBuf, model: String) {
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
            state: "loading".into(),
            ..Snapshot::default()
        };
        let (control, commands) = mpsc::channel();
        let (output, events) = mpsc::channel();
        self.controls = Some(control);
        self.events = Some(events);
        std::thread::spawn(move || {
            crate::background_thread();
            let result = run_child(root, model, commands, output.clone());
            if let Err(error) = result {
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
    fn send(&self, command: &'static str) {
        if let Some(sender) = &self.controls {
            let _ = sender.send(command);
        }
    }
    pub fn poll(&mut self) -> bool {
        let old = self.snapshot.clone();
        if let Some(events) = &self.events {
            for event in events.try_iter() {
                self.snapshot = event;
            }
        }
        self.snapshot != old
    }
    pub fn cancel(&mut self) {
        // Dropping the sender asks the background supervisor to kill and reap
        // its child. Neither process shutdown nor model destruction blocks keys.
        self.controls = None;
        self.events = None;
        self.owner = None;
        self.token = 0;
        self.key = 0;
        self.snapshot = Snapshot::default();
    }
}
impl Drop for Worker {
    fn drop(&mut self) {
        self.cancel();
    }
}

fn run_child(
    root: PathBuf,
    model: String,
    commands: mpsc::Receiver<&'static str>,
    output: mpsc::Sender<Snapshot>,
) -> Result<(), String> {
    let exe = std::env::current_exe().map_err(|e| e.to_string())?;
    let mut child = Command::new(exe)
        .arg("--voice-worker")
        .arg(model)
        .arg(root)
        .creation_flags(0x08000000 | 0x00004000)
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .spawn()
        .map_err(|e| format!("启动语音识别失败：{e}"))?;
    let mut input = child.stdin.take().unwrap();
    let stream = child.stdout.take().unwrap();
    let reader = std::thread::spawn(move || -> bool {
        let mut complete = false;
        for line in BufReader::new(stream).lines() {
            let Ok(line) = line else { break };
            let Ok(event) = serde_json::from_str::<Snapshot>(&line) else {
                continue;
            };
            complete |= event.state == "done" || event.state == "error";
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

pub fn run(root: &Path, model: &str, wav: Option<&Path>, check: bool) -> Result<(), String> {
    worker::run(root, model, wav, check)
}
