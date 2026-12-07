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
                    || config.voice_microphone != self.config.voice_microphone
            }
            Request::Reload | Request::Shutdown => true,
            _ => false,
        };
        if cancel {
            self.voice.cancel();
        }
    }

    /// Passwords cannot acquire a recorder. A key or press that reaches the
    /// service already comes from the focused TSF document, so ownership does
    /// not depend on a Focus report (a reconnected client sends none).
    fn voice_allowed(&self, id: ClientId) -> bool {
        self.clients
            .get(&id)
            .is_some_and(|c| !c.state.session.learning_disabled())
    }

    /// Starts or (in tap mode) stops speech for this connection.
    fn start_voice(&mut self, id: ClientId, key: u32) -> Response {
        if self.voice.owner != Some(id) {
            // Starting speech must not silently discard a composed pinyin phrase.
            if self.clients.get(&id).is_some_and(|c| c.state.busy()) {
                let mut response = self.with_client(id, |state, env| state.current(true, env));
                if let Some(frame) = &mut response.frame {
                    frame.hint = Some("请先完成当前输入，再开始语音输入".into());
                }
                return response;
            }
        }
        let options = self.voice_options();
        self.voice.press(id, key, options);
        self.voice_frame(id, self.voice.token, true)
    }

    fn voice_options(&self) -> crate::voice::Options {
        crate::voice::Options {
            root: self.store.dir().join("voice"),
            model: self.config.voice_model.clone(),
            microphone: self.config.voice_microphone.clone(),
            sound: self.config.voice_sound,
        }
    }

    /// The mouse is held still at a text caret: load the model now, so the
    /// recording that may follow starts at once. Opens no microphone.
    pub(super) fn voice_prepare(&mut self, id: ClientId) -> Response {
        if self.config.voice_enabled && self.config.voice_mouse_hold && self.voice_allowed(id) {
            let options = self.voice_options();
            self.voice.prepare(&options);
        }
        Response::ok()
    }

    /// Mouse long press at a text caret; the TSF client reports the release.
    pub(super) fn voice_press(&mut self, id: ClientId) -> Response {
        if !self.config.voice_enabled || !self.config.voice_mouse_hold || !self.voice_allowed(id) {
            return self.with_client(id, |state, env| state.current(false, env));
        }
        self.start_voice(id, 0)
    }

    pub(super) fn voice_key(&mut self, id: ClientId, key: &Key) -> Option<Response> {
        let shortcut = self.config.voice_enabled
            && freetype_protocol::Hotkey::parse(&self.config.hotkey_voice)
                .is_some_and(|h| h.matches(key));
        if shortcut {
            if !self.voice_allowed(id) {
                return None;
            }
            if key.test {
                return Some(self.with_client(id, |state, env| state.current(true, env)));
            }
            if key.modifiers & modifier::REPEAT == 0 {
                return Some(self.start_voice(id, key.keysym));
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
                    let mut response = self.with_client(id, |state, env| state.current(true, env));
                    if let Some(frame) = &mut response.frame {
                        frame.hint = Some("已取消语音输入".into());
                    }
                    return Some(response);
                }
            }
        }
        None
    }

    pub(super) fn voice_frame(&mut self, id: ClientId, token: u64, initial: bool) -> Response {
        if token == 0 || self.voice.owner != Some(id) || self.voice.token != token {
            return self.with_client(id, |state, env| state.current(false, env));
        }
        let changed = self.voice.poll() || initial;
        let status = self.voice.snapshot.clone();
        let hint = self.voice.hint();
        let key = self.voice.key;
        let finished = matches!(status.state.as_str(), "done" | "error");
        let text = match self.engine.as_deref() {
            // Speech follows the same simplified/traditional output as typing.
            Some(engine) if self.config.traditional => engine.to_traditional(&status.text),
            _ => status.text.clone(),
        };
        let mut response =
            self.with_client(id, |state, env| state.current(changed || finished, env));
        if let Some(frame) = &mut response.frame {
            if finished {
                if status.state == "done" && !text.trim().is_empty() {
                    frame.commit = Some(text);
                    frame.hint = Some("语音输入完成".into());
                } else {
                    frame.hint = Some(if status.error.is_empty() {
                        "没有识别出文字".into()
                    } else {
                        status.error
                    });
                }
            } else {
                frame.voice_token = token;
                frame.voice_key = key;
                // Reuse the existing status hint. Pinyin candidate layout stays intact.
                frame.hint = Some(hint);
                frame.preedit = text;
                frame.preedit_cursor = frame.preedit.encode_utf16().count();
            }
        }
        if finished {
            self.voice.cancel();
        }
        response
    }
}
