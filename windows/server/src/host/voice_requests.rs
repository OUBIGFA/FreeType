//! Voice never runs recognition or file I/O on the input thread. Ownership is
//! invalidated by the same focus/reset messages that delimit TSF compositions.
use super::*;

impl Host {
    pub(super) fn cancel_voice_for_request(&mut self, id: ClientId, request: &Request) {
        let Some(owner) = self.voice.owner else {
            return;
        };
        let cancel = match request {
            Request::Focus { active, .. } => {
                if *active {
                    owner != id
                } else {
                    owner == id
                }
            }
            Request::Reset { .. }
            | Request::SensitiveFocus { active: true }
            | Request::CapsLock { .. }
            | Request::Command { .. }
            | Request::ToggleMode { .. }
            | Request::CandidateAction { .. } => owner == id,
            Request::SetConfig { config } => {
                !config.voice_enabled
                    || config.voice_model != self.config.voice_model
                    || config.hotkey_voice != self.config.hotkey_voice
            }
            Request::Reload | Request::Shutdown => true,
            _ => false,
        };
        if cancel {
            self.voice.cancel();
        }
    }

    pub(super) fn voice_key(&mut self, id: ClientId, key: &Key) -> Option<Response> {
        let shortcut = self.config.voice_enabled
            && freetype_protocol::Hotkey::parse(&self.config.hotkey_voice)
                .is_some_and(|h| h.matches(key));
        if shortcut {
            // Passwords and unfocused/stale connections cannot acquire a recorder.
            if self.focused != Some(id) {
                return None;
            }
            if key.test {
                return Some(self.with_client(id, |state, env| state.current(true, env)));
            }
            if key.modifiers & modifier::REPEAT == 0 {
                if self.voice.owner != Some(id) {
                    // Starting speech must not silently discard a composed pinyin phrase.
                    if self.clients.get(&id).is_some_and(|c| c.state.busy()) {
                        let mut response =
                            self.with_client(id, |state, env| state.current(true, env));
                        if let Some(frame) = &mut response.frame {
                            frame.hint = Some("请先完成当前输入，再开始语音输入".into());
                        }
                        return Some(response);
                    }
                }
                self.voice.press(
                    id,
                    key.keysym,
                    self.store.dir().join("voice"),
                    self.config.voice_model.clone(),
                );
            }
            return Some(self.voice_frame(id, self.voice.token, true));
        }
        if self.voice.owner == Some(id) {
            if key.test {
                if key.keysym == keysym::ESCAPE {
                    return Some(self.with_client(id, |state, env| state.current(true, env)));
                }
                // Unhandled preview keys never receive a real key callback. Cancel
                // now so late speech cannot replace text typed in the meantime.
                self.voice.cancel();
            } else {
                self.voice.cancel();
                if key.keysym == keysym::ESCAPE {
                    return Some(self.with_client(id, |state, env| state.current(true, env)));
                }
            }
        }
        None
    }

    pub(super) fn voice_frame(&mut self, id: ClientId, token: u64, initial: bool) -> Response {
        if token == 0
            || self.voice.owner != Some(id)
            || self.voice.token != token
            || self.focused != Some(id)
        {
            return self.with_client(id, |state, env| state.current(false, env));
        }
        let changed = self.voice.poll() || initial;
        let status = self.voice.snapshot.clone();
        let key = self.voice.key;
        let finished = matches!(status.state.as_str(), "done" | "error");
        let mut response =
            self.with_client(id, |state, env| state.current(changed || finished, env));
        if let Some(frame) = &mut response.frame {
            if finished {
                if status.state == "done" && !status.text.trim().is_empty() {
                    frame.commit = Some(status.text);
                } else {
                    frame.hint = Some(if status.error.is_empty() {
                        "未识别到语音".into()
                    } else {
                        status.error
                    });
                }
            } else {
                frame.voice_token = token;
                frame.voice_key = key;
                // Reuse the existing status hint. Pinyin candidate layout stays intact.
                frame.hint = Some(match status.state.as_str() {
                    "recording" => "正在录音；Esc 取消".into(),
                    "recognizing" => "正在识别；Esc 取消".into(),
                    _ => "正在加载语音模型；Esc 取消".into(),
                });
                frame.preedit = status.text;
                frame.preedit_cursor = frame.preedit.encode_utf16().count();
            }
        }
        if finished {
            self.voice.cancel();
        }
        response
    }
}
