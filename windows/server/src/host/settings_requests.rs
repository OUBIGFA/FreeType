//! 设置与资源：快捷短语、导入词库、配置保存、整句模型和词库更新状态。
use super::*;

pub(super) fn read_pins(path: &Path) -> Result<wowtype_core::session::ManualPins, String> {
    match std::fs::read_to_string(path) {
        Ok(data) => {
            serde_json::from_str(&data).map_err(|error| format!("固定排位文件无法读取：{error}"))
        }
        Err(error) if error.kind() == std::io::ErrorKind::NotFound => Ok(Default::default()),
        Err(error) => Err(format!("读取固定排位失败：{error}")),
    }
}

impl Host {
    pub(super) fn load_phrases(&mut self) {
        self.phrases = match self.store.load_common_phrases() {
            Ok(phrases) => phrases,
            Err(error) => {
                crate::log(&error);
                Vec::new()
            }
        };
    }

    /// 快捷短语、导入的词库交给引擎（不用 &mut）。
    pub(super) fn apply_user_data(&mut self) {
        self.load_phrases();
        self.apply_quick_phrases();
        self.apply_dictionaries();
    }

    pub(super) fn apply_quick_phrases(&self) {
        let Some(engine) = self.engine.as_deref() else {
            return;
        };
        let phrases = if self.config.quick_phrases {
            msime::quick_phrases_to_custom_tsv(&self.store.load_quick_phrases())
        } else {
            String::new()
        };
        engine.lexicon().set_custom_tsv(&phrases);
    }

    /// 重新读入导入词库。几十万条时读盘、建索引要几百毫秒：有主循环时放到后台任务线程，
    /// 引擎线程只交换建好的索引；没有主循环（单元测试）时就地完成。文件没变就什么都不做。
    pub(super) fn apply_dictionaries(&mut self) {
        let store = Store::new(self.store.dir().to_path_buf());
        if self.dictionaries.as_ref() == Some(&store.dictionaries_signature()) {
            return;
        }
        let current = self.current_extra_words();
        if !self.tasks.has_main_loop() {
            let (signature, prepared, unchanged) = rebuilt_dictionaries(&store, current);
            self.install_dictionaries(signature, prepared, unchanged);
            return;
        }
        self.tasks.submit(
            Box::new(move || {
                let (signature, prepared, unchanged) = rebuilt_dictionaries(&store, current);
                Step::Apply(Box::new(move |host: &mut Host| {
                    host.install_dictionaries(signature, prepared, unchanged);
                    Response::ok()
                }))
            }),
            None,
        );
    }

    /// 引擎线程上取现在用的导入词表（只增加引用计数），交给后台线程比较内容。
    fn current_extra_words(&self) -> Option<SharedWords> {
        self.engine
            .as_deref()
            .map(|engine| engine.lexicon().extra_words_shared())
    }

    /// 引擎线程：换上后台建好的导入词库并刷新各输入框的候选。`unchanged` 是后台核对过
    /// 内容相同的那份词表；其间没换过就不换，免得白白清掉查询缓存。引擎线程只比较指针，
    /// 换下的旧索引和重复建好的索引都交给后台线程释放，不在这里析构几十万条数据。
    pub(super) fn install_dictionaries(
        &mut self,
        signature: crate::store::DictionariesSignature,
        prepared: ExtraWords,
        unchanged: Option<SharedWords>,
    ) {
        let Some(engine) = self.engine.as_deref() else {
            return;
        };
        self.dictionaries = Some(signature);
        let same = unchanged
            .as_ref()
            .is_some_and(|words| engine.lexicon().is_current_extra_words(words));
        let retired = if same {
            prepared
        } else {
            engine.lexicon().install_extra_words(prepared)
        };
        self.tasks.submit(
            Box::new(move || {
                drop((retired, unchanged));
                Step::Done
            }),
            None,
        );
        if same {
            return;
        }
        for client in self.clients.values_mut() {
            client.pending = None;
            client.state.session.refresh_candidates();
            client.state.dismiss_prediction();
        }
    }

    /// 词库管理请求（导入、改名启停、删词条、删除）：改文件和建索引都在后台任务线程，
    /// 回到引擎线程只交换索引、登记修改。主循环经 [`Host::dispatch`] 提交，
    /// 直接调用 [`Host::handle`] 时由 [`Host::run_inline`] 就地执行同一份工作。
    pub(super) fn dictionary_job(&self, request: &Request) -> Option<Job> {
        let change: Box<dyn FnOnce(&Store) -> Response + Send> = match request.clone() {
            Request::AddUserWord { word, pinyin } => {
                return Some(self.add_user_word_job(word, pinyin))
            }
            Request::ImportDictionary { path, name } => {
                let Some(engine) = self.engine.as_deref() else {
                    return Some(Box::new(|| {
                        Step::Reply(Response::error("词库还在载入，请稍后再试"))
                    }));
                };
                let lexicon = engine.base_lexicon().clone();
                Box::new(move |store| {
                    let reading = |words: &[String]| -> Box<dyn dictfmt::Reading> {
                        Box::new(LexiconReading::new(lexicon.as_ref(), words))
                    };
                    Self::report(store.import_dictionary(Path::new(&path), &name, &reading))
                })
            }
            Request::ReplaceDictionary { name, path } => Box::new(move |store| {
                Self::report(store.replace_dictionary(&name, Path::new(&path)))
            }),
            Request::RemoveDictionary { name } => {
                Box::new(move |store| match store.remove_dictionary(&name) {
                    Ok(()) => Response::ok(),
                    Err(error) => Response::error(error),
                })
            }
            Request::UpdateDictionary {
                name,
                new_name,
                enabled,
                description,
            } => Box::new(move |store| {
                match store.update_dictionary(&name, &new_name, enabled, &description) {
                    Ok(_) => Response {
                        dictionaries: Some(store.list_dictionaries()),
                        ..Response::ok()
                    },
                    Err(error) => Response::error(error),
                }
            }),
            Request::DeleteDictionaryEntries { name, entries } => Box::new(move |store| {
                Self::report(
                    store
                        .delete_dictionary_entries(&name, &entries)
                        .map(|removed| ImportReport {
                            added: removed,
                            ..ImportReport::default()
                        }),
                )
            }),
            _ => return None,
        };
        let store = Store::new(self.store.dir().to_path_buf());
        let current = self.current_extra_words();
        Some(Box::new(move || {
            let response = change(&store);
            if !response.ok {
                return Step::Reply(response);
            }
            let (signature, prepared, unchanged) = rebuilt_dictionaries(&store, current);
            Step::Apply(Box::new(move |host: &mut Host| {
                host.install_dictionaries(signature, prepared, unchanged);
                host.after_edit(response, true, true, false)
            }))
        }))
    }

    /// 开着上屏联想：提前建好它的词频表（只建一次），免得第一次联想时那个键卡一下。
    pub(super) fn prepare_prediction(&self) {
        if let (true, Some(engine)) = (self.config.predict_next, self.engine.as_deref()) {
            engine.prepare_prediction();
        }
    }

    pub(super) fn set_config(&mut self, config: Config) {
        #[cfg(windows)]
        if !config.voice_enabled || config.voice_model != self.config.voice_model {
            // Turning voice off or switching models frees the loaded model at once.
            self.voice.shutdown();
        } else if config.hotkey_voice != self.config.hotkey_voice
            || config.voice_microphone != self.config.voice_microphone
        {
            self.voice.cancel();
        }
        // 保存设置、改变范围时只迁移基础状态，不能把当前软件的临时模式变成全局记忆。
        let current_mode = self.base_mode_of(self.current_app());
        let old_scope = self.config.mode_scope.clone();
        let old_lexicon = self.config.lexicon.clone();
        let quick_phrases_changed = config.quick_phrases != self.config.quick_phrases;
        if !config.typing_stats || !self.config.typing_stats {
            self.stats.break_activity();
        }
        if config.typing_stats && !self.config.typing_stats {
            self.stats.prepare();
        }
        self.config = config.sanitized();
        let brand_revision = self.config.brand_icon_revision();
        if brand_revision != self.brand_icon_revision {
            self.brand_icon_revision = brand_revision;
            if let Some(desktop) = &self.desktop {
                desktop.brand_icon_changed();
            }
        }
        if !self.config.app_presets
            || !self
                .config
                .app_preset_rules
                .iter()
                .any(|rule| rule.app == self.foreground)
        {
            self.preset_mode = None;
            self.preset_hint = false;
        }
        if self.config.lexicon != old_lexicon {
            self.lexicon_change = Some(self.config.lexicon.clone());
        }
        if self.config.mode_scope != old_scope {
            self.app_modes.clear();
        }
        // 切到全局时沿用当前应用的状态；改变范围也不应突然中英翻转。
        if self.config.default_mode == DefaultMode::Global || self.config.mode_scope != old_scope {
            self.mode = current_mode;
        }
        self.detach();
        if let Some(engine) = self.engine.as_deref_mut() {
            configure_engine(engine, &self.config);
        }
        self.attach();
        // 改外观、标点等普通设置时，输入线程无需重新读入所有导入词库。
        if quick_phrases_changed {
            self.apply_quick_phrases();
        }
        self.prepare_prediction();
        #[cfg(windows)]
        self.sync_voice_prewarm();
        self.notify_bar();
    }

    pub(super) fn save_config(&mut self, config: Config) -> Result<(), String> {
        wowtype_core::datetime::validate_date_formats(&config.date_formats)?;
        config.validate_hotkeys()?;
        let config = config.sanitized();
        if config.default_mode == DefaultMode::Global
            && self.config.default_mode != DefaultMode::Global
        {
            self.store
                .save_mode(self.base_mode_of(self.current_app()))
                .map_err(|e| format!("保存中英文状态失败：{e}"))?;
        }
        self.store
            .save_config(&config)
            .map_err(|e| format!("保存设置失败：{e}"))?;
        self.set_config(config);
        Ok(())
    }

    /// 改一项设置并存盘（快捷键、状态栏切换的）。
    pub(super) fn change_config(&mut self, change: impl FnOnce(&mut Config)) -> Result<(), String> {
        let mut config = self.config.clone();
        change(&mut config);
        self.save_config(config)
    }

    pub(super) fn change_neural_model(&mut self, path: Option<String>) -> Response {
        use std::io::Read;
        use wowtype_core::nnlm::Nnlm;
        const MAX_BYTES: u64 = 32 << 20;
        let Some(engine) = self.engine.as_deref() else {
            return Response::error("词库还在载入，请稍后再试");
        };
        let target = self.store.dir().join("wetype/nlrgpt2_nnlm.bin");
        let result = (|| -> Result<(), String> {
            if let Some(source) = path {
                let file =
                    std::fs::File::open(&source).map_err(|e| format!("打开模型失败：{e}"))?;
                if !file.metadata().map_err(|e| e.to_string())?.is_file() {
                    return Err("请选择模型文件".into());
                }
                let mut data = Vec::new();
                file.take(MAX_BYTES + 1)
                    .read_to_end(&mut data)
                    .map_err(|e| format!("读取模型失败：{e}"))?;
                if data.len() as u64 > MAX_BYTES {
                    return Err("模型文件超过 32 MB".into());
                }
                let model = Nnlm::from_bytes(&data).map_err(|e| format!("模型校验失败：{e:#}"))?;
                crate::store::write_atomic_bytes(&target, &data)
                    .map_err(|e| format!("保存模型失败：{e}"))?;
                engine.install_nnlm(std::sync::Arc::new(model), target);
            } else {
                let bundled = crate::resource_dir().join("nnlm.bin");
                let model = Nnlm::load(&bundled).map_err(|e| format!("内置模型读取失败：{e:#}"))?;
                match std::fs::remove_file(&target) {
                    Ok(()) => {}
                    Err(error) if error.kind() == std::io::ErrorKind::NotFound => {}
                    Err(error) => return Err(format!("移除外部模型失败：{error}")),
                }
                engine.install_nnlm(std::sync::Arc::new(model), bundled);
            }
            Ok(())
        })();
        if let Err(error) = result {
            return Response::error(error);
        }
        for client in self.clients.values_mut() {
            client.state.session.refresh_candidates();
            client.state.dismiss_prediction();
            client.revision = 0;
            client.pending = None;
        }
        Response {
            status: Some(self.status()),
            ..Response::ok()
        }
    }

    pub(super) fn config_response(&self) -> Response {
        use wowtype_core::shuangpin::{encode, Scheme};
        let shuangpin_example = self
            .config
            .shuangpin
            .then(|| {
                let scheme = Scheme::from_name(&self.config.shuangpin_scheme)?;
                let keys: Vec<_> = ["ni", "hao"]
                    .iter()
                    .filter_map(|syllable| {
                        let pair = *encode(scheme, syllable).first()?;
                        String::from_utf8(pair.to_vec()).ok()
                    })
                    .collect();
                (keys.len() == 2).then(|| keys.join(" "))
            })
            .flatten();
        Response {
            config: Some(self.config.clone()),
            shuangpin_example,
            ..Response::ok()
        }
    }

    /// 词库更新的操作只读写一个小记录文件；校验大文件在设置程序和启动载入线程里做。
    pub(super) fn dictionary_update_response(&self, result: Result<(), String>) -> Response {
        let status = crate::dictionary_updates::status(
            &crate::dictionary_updates::root(),
            &crate::resource_dir(),
        );
        Response {
            dictionary_update: Some(status),
            ..result.map_or_else(Response::error, |()| Response::ok())
        }
    }
}

/// 现在用的导入词表（共享引用）。
type SharedWords = std::sync::Arc<Vec<(String, String, f64)>>;

/// 后台线程：读入并建好导入词库；内容与 `current` 相同时把它一并交回，
/// 引擎线程据此只比较指针，不再逐条比较几十万条词。
fn rebuilt_dictionaries(
    store: &Store,
    current: Option<SharedWords>,
) -> (
    crate::store::DictionariesSignature,
    ExtraWords,
    Option<SharedWords>,
) {
    let (signature, prepared) = prepared_dictionaries(store);
    let unchanged = current.filter(|words| prepared.same_words(words));
    (signature, prepared, unchanged)
}

/// 全部启用的导入词库，建好索引，连同读文件前的目录签名；只读文件，可在后台线程调用。
pub(crate) fn prepared_dictionaries(
    store: &Store,
) -> (crate::store::DictionariesSignature, ExtraWords) {
    let signature = store.dictionaries_signature();
    let prepared = ExtraWords::prepare(
        store
            .load_dictionaries()
            .into_iter()
            .flat_map(|(_, entries)| entries)
            .map(|e| (e.pinyin, e.word, f64::from(e.weight.max(1))))
            .collect(),
    );
    (signature, prepared)
}
