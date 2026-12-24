//! Voice and optional AI post-processing never run recognition, capture or HTTP
//! calls on the input thread. Ownership is invalidated by the same focus/reset
//! messages that delimit TSF compositions.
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
            | Request::PrivateFocus { active: true }
            | Request::CapsLock { .. }
            | Request::Command { .. }
            | Request::ToggleMode { .. }
            | Request::CandidateAction { .. } => owner == id,
            Request::SetConfig { config } => {
                !config.voice_enabled
                    || config.voice_model != self.config.voice_model
                    || config.voice_model_dir != self.config.voice_model_dir
                    || config.voice_stream_preview != self.config.voice_stream_preview
                    || config.hotkey_voice != self.config.hotkey_voice
                    || config.voice_microphone != self.config.voice_microphone
                    || config.voice_keep_mic_warm != self.config.voice_keep_mic_warm
            }
            Request::Reload | Request::Shutdown => true,
            _ => false,
        };
        if cancel {
            self.voice.cancel();
        }
    }

    /// Passwords and `IS_PRIVATE` fields cannot acquire a recorder or AI edit.
    fn voice_allowed(&self, id: ClientId) -> bool {
        self.clients
            .get(&id)
            .is_some_and(|c| !c.state.session.learning_disabled())
    }

    fn voice_root(&self) -> PathBuf {
        crate::voice::resolve_voice_root(self.store.dir(), &self.config.voice_model_dir)
    }

    fn client_app_and_title(&self, id: ClientId) -> (Option<String>, Option<String>) {
        let app = self
            .clients
            .get(&id)
            .map(|c| c.state.app.clone())
            .filter(|a| !a.is_empty());
        let title = if self.config.voice_ai_send_window_title {
            crate::desktop::foreground_window_title()
        } else {
            None
        };
        (app, title)
    }

    /// Starts or (in tap mode) stops speech for this connection.
    fn start_voice(&mut self, id: ClientId, key: u32, selection: Option<String>) -> Response {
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
        let options = self.voice_options(id, selection);
        self.voice.press(id, key, options);
        self.voice_frame(id, self.voice.token, true)
    }

    fn voice_options(&self, id: ClientId, selection: Option<String>) -> crate::voice::Options {
        let vocabulary = crate::voice::vocabulary::load(self.store.dir());
        let glossary = crate::voice::vocabulary::glossary_terms(&vocabulary);
        let (app, title) = self.client_app_and_title(id);
        let ai = crate::voice::ai::build_job_config(
            &self.config,
            self.store.dir(),
            glossary,
            app.as_deref(),
            title.as_deref(),
        );
        crate::voice::Options {
            root: self.voice_root(),
            model: self.config.voice_model.clone(),
            microphone: self.config.voice_microphone.clone(),
            keep_mic_warm: self.config.voice_keep_mic_warm,
            sound: self.config.voice_sound,
            tail_ms: self.config.voice_tail_ms,
            stream_preview: self.config.voice_stream_preview,
            vocabulary,
            ai,
            selection,
        }
    }

    /// 当开启语音输入且所选模型已安装时，在后台预热 `--voice-host`（含模型与可选热待命麦克风），
    /// 让首次按下快捷键即可零等待开麦识别；关闭语音输入时立即释放子进程和音频资源。
    /// 该方法只在真实桌面会话中预热，避免无音频设备的单元测试拉起多余子进程。
    pub(super) fn sync_voice_prewarm(&mut self) {
        if !self.config.voice_enabled {
            self.voice.release_child();
            return;
        }
        if self.desktop.is_none() {
            return;
        }
        let root = self.voice_root();
        let options = crate::voice::Options {
            root: root.clone(),
            model: self.config.voice_model.clone(),
            microphone: self.config.voice_microphone.clone(),
            keep_mic_warm: self.config.voice_keep_mic_warm,
            sound: self.config.voice_sound,
            tail_ms: self.config.voice_tail_ms,
            stream_preview: self.config.voice_stream_preview,
            vocabulary: freetype_protocol::VoiceVocabulary::default(),
            ai: None,
            selection: None,
        };
        if self.voice.is_warm_for(&options) {
            return;
        }
        let catalog = crate::voice::catalog::catalog();
        let ready = crate::voice::catalog::model(&options.model)
            .and_then(|asset| crate::voice::catalog::ready(&root, asset))
            .and_then(|_| crate::voice::catalog::ready(&root, &catalog.runtime))
            .is_ok();
        if ready {
            self.voice.prepare(&options);
        }
    }

    /// The mouse is held still at a text caret: load the model now, so the
    /// recording that may follow starts at once. Opens no microphone.
    pub(super) fn voice_prepare(&mut self, id: ClientId) -> Response {
        if self.config.voice_enabled && self.config.voice_mouse_hold && self.voice_allowed(id) {
            let options = self.voice_options(id, None);
            self.voice.prepare(&options);
        }
        Response::ok()
    }

    /// Mouse long press at a text caret; the TSF client reports the release.
    pub(super) fn voice_press(&mut self, id: ClientId) -> Response {
        if !self.config.voice_enabled || !self.config.voice_mouse_hold || !self.voice_allowed(id) {
            return self.with_client(id, |state, env| state.current(false, env));
        }
        self.start_voice(id, 0, None)
    }

    /// Starts voice dictation with an optional captured selection for voice edit.
    pub(super) fn start_voice_selection(
        &mut self,
        id: ClientId,
        selection: String,
        key: u32,
    ) -> Response {
        if !self.config.voice_enabled || !self.voice_allowed(id) {
            return self.with_client(id, |state, env| state.current(false, env));
        }
        let selected = (!selection.trim().is_empty()).then_some(selection);
        self.start_voice(id, key, selected)
    }

    /// Runs the configured AI preset directly on the captured selection (`hotkey_ai_edit`).
    pub(super) fn start_ai_selection(&mut self, id: ClientId, selection: String) -> Response {
        if !self.config.voice_ai_enabled || !self.voice_allowed(id) {
            return self.with_client(id, |state, env| state.current(false, env));
        }
        if self.clients.get(&id).is_some_and(|c| c.state.busy()) {
            let mut response = self.with_client(id, |state, env| state.current(true, env));
            if let Some(frame) = &mut response.frame {
                frame.hint = Some("请先完成当前输入，再使用 AI 改写".into());
            }
            return response;
        }
        let vocabulary = crate::voice::vocabulary::load(self.store.dir());
        let glossary = crate::voice::vocabulary::glossary_terms(&vocabulary);
        let (app, title) = self.client_app_and_title(id);
        let Some(job) = crate::voice::ai::build_job_config(
            &self.config,
            self.store.dir(),
            glossary,
            app.as_deref(),
            title.as_deref(),
        ) else {
            let mut response = self.with_client(id, |state, env| state.current(true, env));
            if let Some(frame) = &mut response.frame {
                frame.hint = Some("当前应用已关闭 AI 润色".into());
            }
            return response;
        };
        self.voice
            .start_ai_selection(id, selection, job, self.config.voice_sound);
        self.voice_frame(id, self.voice.token, true)
    }

    pub(super) fn voice_key(&mut self, id: ClientId, key: &Key) -> Option<Response> {
        let ai_shortcut = self.config.voice_ai_enabled
            && freetype_protocol::Hotkey::parse(&self.config.hotkey_ai_edit)
                .is_some_and(|h| h.matches(key));
        if ai_shortcut {
            if !self.voice_allowed(id) {
                return None;
            }
            if key.test {
                return Some(self.with_client(id, |state, env| state.current(true, env)));
            }
            if key.modifiers & modifier::REPEAT == 0 {
                // 让 TSF 原生读取选区（复用 Mozc TSF 方案），再通过 StartAiSelection 送回服务端。
                let mut response = self.with_client(id, |state, env| state.current(true, env));
                if let Some(frame) = &mut response.frame {
                    frame.capture_ai_selection = true;
                }
                return Some(response);
            }
            return Some(self.with_client(id, |state, env| state.current(true, env)));
        }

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
                if self.voice.owner != Some(id)
                    && self.config.voice_ai_enabled
                    && self.config.voice_ai_selection_edit
                {
                    let mut response = self.with_client(id, |state, env| state.current(true, env));
                    if let Some(frame) = &mut response.frame {
                        frame.capture_voice_selection = true;
                        frame.voice_key = key.keysym;
                    }
                    return Some(response);
                }
                return Some(self.start_voice(id, key.keysym, None));
            }
            return Some(self.voice_frame(id, self.voice.token, true));
        }
        if self.voice.owner == Some(id) {
            if key.test {
                if key.keysym == keysym::ESCAPE {
                    return Some(self.with_client(id, |state, env| state.current(true, env)));
                }
                // Unhandled preview keys never receive a real key callback. Cancel
                // now so late speech or AI output cannot replace text typed in the meantime.
                self.voice.cancel();
            } else {
                let was_ai_edit = self.voice.replace_selection && self.voice.key == 0;
                self.voice.cancel();
                if key.keysym == keysym::ESCAPE {
                    let mut response = self.with_client(id, |state, env| state.current(true, env));
                    if let Some(frame) = &mut response.frame {
                        frame.hint = Some(if was_ai_edit {
                            "已取消 AI 改写".into()
                        } else {
                            "已取消语音输入".into()
                        });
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
        let replace_selection = self.voice.replace_selection;
        let finished = matches!(status.state.as_str(), "done" | "error");
        let mut text = match self.engine.as_deref() {
            // Speech follows the same simplified/traditional output as typing.
            Some(engine) if self.config.traditional => engine.to_traditional(&status.text),
            _ => status.text.clone(),
        };
        if finished
            && status.state == "done"
            && !replace_selection
            && self.config.voice_strip_trailing_period
        {
            text = crate::voice::strip_trailing_period(&text);
        }
        let mut response =
            self.with_client(id, |state, env| state.current(changed || finished, env));
        if let Some(frame) = &mut response.frame {
            if finished {
                if status.state == "done" && !text.trim().is_empty() {
                    frame.commit = Some(text);
                    frame.replace_selection = replace_selection;
                    frame.hint = Some(if !status.error.is_empty() {
                        status.error
                    } else if replace_selection {
                        "AI 改写完成".into()
                    } else {
                        "语音输入完成".into()
                    });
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
                frame.hint = Some(hint);
                // 选区改写期间保持宿主原选区高亮不被预编辑覆盖，直到改写结果正式提交。
                if !replace_selection {
                    frame.preedit = text;
                    frame.preedit_cursor = frame.preedit.encode_utf16().count();
                }
            }
        }
        if finished {
            self.voice.cancel();
        }
        response
    }
}
