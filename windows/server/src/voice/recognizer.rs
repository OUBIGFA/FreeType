//! Shared sherpa-onnx engines used by MetasequoiaIME and Nextalk. Windows owns
//! capture and delivery; model inference is confined to a disposable child.
//!
//! V01: 流式模型收尾补足 1.2 s（19200 样本）静音，并将断句静音阈值调至 1.2 s。
//! V02: 离线短片段零填充至 1.25 s；超过 28 s 的连续音频在末尾 5 s 能量最低 200 ms 处切段；
//!      Silero VAD 缺失或失败时自动 fail-open，直接按能量安全分段送离线识别。
//! V05: 原生接入 sherpa-onnx v1.13.8 的 Qwen3-ASR 0.6B（Apache-2.0）。
//! V06: 可选在整句识别时并行使用已安装的 X-ASR 流式模型提供实时预览。
use super::{catalog, ffi::*};
use std::{
    ffi::{CStr, CString},
    path::Path,
    ptr,
};

const SAMPLE_RATE: usize = 16_000;
/// V01: 480 ms 块流式 Zipformer 末尾补 1.2 s 静音以冲刷最后几个字。
const STREAMING_TAIL_SAMPLES: usize = 19_200;
/// V02: 离线模型最短送入 1.25 s，避免极短语音不稳定。
const MIN_OFFLINE_SAMPLES: usize = 20_000;
/// V02: 单段离线音频上限 28 s（避开 SenseVoice/Qwen3-ASR 超过 30 s 漏字拐点）。
const MAX_OFFLINE_CHUNK_SAMPLES: usize = 28 * SAMPLE_RATE;
/// V02: 超长段在末尾 5 s 搜索能量最低的 200 ms 窗口切开。
const SPLIT_SEARCH_TAIL_SAMPLES: usize = 5 * SAMPLE_RATE;
const SPLIT_WINDOW_SAMPLES: usize = SAMPLE_RATE / 5;
const STREAMING_PREVIEW_MODEL_ID: &str = "x-asr-zh-en-streaming";

pub struct Recognizer {
    api: Api,
    online: *const OnlineRecognizer,
    stream: *const OnlineStream,
    offline: *const OfflineRecognizer,
    vad: *const VoiceActivityDetector,
    /// V06: 整句识别时的可选流式预览解码器（独立于主模型，不改变最终整句出字）。
    preview_online: *const OnlineRecognizer,
    preview_stream: *const OnlineStream,
    preview_text: String,
    preview_partial: String,
    pending: Vec<f32>,
    /// V02: VAD 未加载（fail-open）时缓存离线音频并在结束时安全切段。
    fallback_pcm: Vec<f32>,
    text: String,
    partial: String,
}

impl Recognizer {
    pub fn new(root: &Path, id: &str, stream_preview: bool) -> Result<Self, String> {
        let model = catalog::model(id)?;
        let (dir, model_files) = catalog::ready_files(root, model)?;
        let required_files = match model.kind.as_str() {
            "online" | "offline" => 4,
            "sensevoice" => 2,
            "funasr" | "qwen3" => 6,
            _ => return Err("未知语音模型类型".into()),
        };
        if model_files.len() < required_files {
            return Err("语音模型文件清单不完整；请在设置的「语音输入」中重新下载".into());
        }
        let api = Api::load(root)?;
        let mut result = Self {
            api,
            online: ptr::null(),
            stream: ptr::null(),
            offline: ptr::null(),
            vad: ptr::null(),
            preview_online: ptr::null(),
            preview_stream: ptr::null(),
            preview_text: String::new(),
            preview_partial: String::new(),
            pending: Vec::new(),
            fallback_pcm: Vec::new(),
            text: String::new(),
            partial: String::new(),
        };
        let files = model_files
            .iter()
            .map(|f| {
                CString::new(dir.join(f).to_string_lossy().as_bytes()).map_err(|e| e.to_string())
            })
            .collect::<Result<Vec<_>, _>>()?;
        unsafe {
            if model.kind == "online" {
                let (online, stream) = create_online_zipformer(&result.api, &files)?;
                result.online = online;
                result.stream = stream;
            } else {
                let mut c: OfflineRecognizerConfig = std::mem::zeroed();
                c.feat_config = FeatureConfig {
                    sample_rate: 16000,
                    feature_dim: 80,
                };
                c.model_config.num_threads = 2;
                c.model_config.provider = c"cpu".as_ptr();
                c.decoding_method = c"greedy_search".as_ptr();
                c.max_active_paths = 4;
                let funasr_tokenizer =
                    CString::new(dir.join("Qwen3-0.6B").to_string_lossy().as_bytes())
                        .map_err(|e| e.to_string())?;
                let qwen3_tokenizer =
                    CString::new(dir.join("tokenizer").to_string_lossy().as_bytes())
                        .map_err(|e| e.to_string())?;
                match model.kind.as_str() {
                    "offline" => {
                        c.model_config.transducer = OfflineTransducerModelConfig {
                            encoder: files[0].as_ptr(),
                            decoder: files[1].as_ptr(),
                            joiner: files[2].as_ptr(),
                        };
                        c.model_config.tokens = files[3].as_ptr();
                        c.model_config.model_type = c"transducer".as_ptr();
                        c.decoding_method = c"modified_beam_search".as_ptr();
                        c.max_active_paths = 16;
                    }
                    "sensevoice" => {
                        c.model_config.sense_voice = OfflineSenseVoiceModelConfig {
                            model: files[0].as_ptr(),
                            language: c"auto".as_ptr(),
                            use_itn: 1,
                        };
                        c.model_config.tokens = files[1].as_ptr();
                    }
                    "funasr" => {
                        c.model_config.funasr_nano.encoder_adaptor = files[0].as_ptr();
                        c.model_config.funasr_nano.llm = files[1].as_ptr();
                        c.model_config.funasr_nano.embedding = files[2].as_ptr();
                        c.model_config.funasr_nano.tokenizer = funasr_tokenizer.as_ptr();
                        c.model_config.funasr_nano.itn = 1;
                        c.model_config.funasr_nano.hotwords = c"".as_ptr();
                    }
                    "qwen3" => {
                        c.model_config.qwen3_asr = OfflineQwen3ASRModelConfig {
                            conv_frontend: files[0].as_ptr(),
                            encoder: files[1].as_ptr(),
                            decoder: files[2].as_ptr(),
                            tokenizer: qwen3_tokenizer.as_ptr(),
                            max_total_len: 512,
                            max_new_tokens: 128,
                            temperature: 1e-6,
                            top_p: 0.8,
                            seed: 42,
                            hotwords: c"".as_ptr(),
                        };
                    }
                    _ => return Err("未知语音模型类型".into()),
                }
                result.offline = (result.api.SherpaOnnxCreateOfflineRecognizer)(&c);
                if result.offline.is_null() {
                    return Err("语音模型加载失败".into());
                }
                // V02: Silero VAD fail-open；可用时做停顿分段，缺失或初始化失败时退回安全切段。
                if let Ok(vad_dir) = catalog::ready(root, &catalog::catalog().vad) {
                    if let Ok(path) =
                        CString::new(vad_dir.join("silero_vad.onnx").to_string_lossy().as_bytes())
                    {
                        let mut v: VadModelConfig = std::mem::zeroed();
                        v.silero_vad = SileroVadModelConfig {
                            model: path.as_ptr(),
                            threshold: 0.5,
                            min_silence_duration: 0.6,
                            min_speech_duration: 0.25,
                            window_size: 512,
                            max_speech_duration: 28.0,
                        };
                        v.sample_rate = 16000;
                        v.num_threads = 1;
                        v.provider = c"cpu".as_ptr();
                        result.vad = (result.api.SherpaOnnxCreateVoiceActivityDetector)(&v, 60.0);
                    }
                }
                // V06: 可选加载 X-ASR 流式模型作实时预览；未安装或加载失败时静默降级，不阻断整句识别。
                if stream_preview {
                    if let Ok(preview_asset) = catalog::model(STREAMING_PREVIEW_MODEL_ID) {
                        if let Ok((pdir, pfiles)) = catalog::ready_files(root, preview_asset) {
                            if pfiles.len() >= 4 {
                                if let Ok(c_files) = pfiles
                                    .iter()
                                    .map(|f| {
                                        CString::new(pdir.join(f).to_string_lossy().as_bytes())
                                    })
                                    .collect::<Result<Vec<_>, _>>()
                                {
                                    if let Ok((online, stream)) =
                                        create_online_zipformer(&result.api, &c_files)
                                    {
                                        result.preview_online = online;
                                        result.preview_stream = stream;
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
        Ok(result)
    }

    /// Clears one session's state so the loaded model can serve the next one.
    pub fn reset(&mut self) -> Result<(), String> {
        self.pending.clear();
        self.fallback_pcm.clear();
        self.text.clear();
        self.partial.clear();
        self.preview_text.clear();
        self.preview_partial.clear();
        unsafe {
            if !self.online.is_null() {
                if !self.stream.is_null() {
                    (self.api.SherpaOnnxDestroyOnlineStream)(self.stream);
                }
                self.stream = (self.api.SherpaOnnxCreateOnlineStream)(self.online);
                if self.stream.is_null() {
                    return Err("无法建立语音识别会话".into());
                }
            } else {
                if !self.vad.is_null() {
                    (self.api.SherpaOnnxVoiceActivityDetectorReset)(self.vad);
                }
                if !self.preview_online.is_null() {
                    if !self.preview_stream.is_null() {
                        (self.api.SherpaOnnxDestroyOnlineStream)(self.preview_stream);
                    }
                    self.preview_stream =
                        (self.api.SherpaOnnxCreateOnlineStream)(self.preview_online);
                }
            }
        }
        Ok(())
    }

    pub fn accept(&mut self, pcm: &[f32]) -> Result<String, String> {
        unsafe {
            if !self.online.is_null() {
                (self.api.SherpaOnnxOnlineStreamAcceptWaveform)(
                    self.stream,
                    16000,
                    pcm.as_ptr(),
                    pcm.len() as i32,
                );
                self.decode_online()?;
                if (self.api.SherpaOnnxOnlineStreamIsEndpoint)(self.online, self.stream) != 0 {
                    self.text.push_str(&self.partial);
                    self.partial.clear();
                    (self.api.SherpaOnnxOnlineStreamReset)(self.online, self.stream);
                }
                return Ok(self.text.clone() + &self.partial);
            }

            if !self.vad.is_null() {
                self.pending.extend_from_slice(pcm);
                let consumed = self.pending.len() / 512 * 512;
                for chunk in self.pending[..consumed].chunks_exact(512) {
                    (self.api.SherpaOnnxVoiceActivityDetectorAcceptWaveform)(
                        self.vad,
                        chunk.as_ptr(),
                        512,
                    );
                }
                self.pending.drain(..consumed);
                self.decode_segments()?;
            } else {
                self.fallback_pcm.extend_from_slice(pcm);
            }

            if !self.preview_online.is_null() && !self.preview_stream.is_null() {
                (self.api.SherpaOnnxOnlineStreamAcceptWaveform)(
                    self.preview_stream,
                    16000,
                    pcm.as_ptr(),
                    pcm.len() as i32,
                );
                if self.decode_preview().is_ok()
                    && (self.api.SherpaOnnxOnlineStreamIsEndpoint)(
                        self.preview_online,
                        self.preview_stream,
                    ) != 0
                {
                    self.preview_text.push_str(&self.preview_partial);
                    self.preview_partial.clear();
                    (self.api.SherpaOnnxOnlineStreamReset)(
                        self.preview_online,
                        self.preview_stream,
                    );
                }
                let live = self.preview_text.clone() + &self.preview_partial;
                if !live.is_empty() {
                    return Ok(live);
                }
            }
        }
        Ok(self.text.clone() + &self.partial)
    }

    pub fn finish(&mut self) -> Result<String, String> {
        unsafe {
            if !self.online.is_null() {
                // V01: 480 ms 块流式编码器末尾补足 1.2 s 静音，防止吞掉最后几个字。
                self.accept(&vec![0.0; STREAMING_TAIL_SAMPLES])?;
                (self.api.SherpaOnnxOnlineStreamInputFinished)(self.stream);
                self.decode_online()?;
            } else if !self.vad.is_null() {
                if !self.pending.is_empty() {
                    self.pending.resize(512, 0.0);
                    (self.api.SherpaOnnxVoiceActivityDetectorAcceptWaveform)(
                        self.vad,
                        self.pending.as_ptr(),
                        512,
                    );
                    self.pending.clear();
                }
                (self.api.SherpaOnnxVoiceActivityDetectorFlush)(self.vad);
                self.decode_segments()?;
            } else if !self.fallback_pcm.is_empty() {
                let pcm = std::mem::take(&mut self.fallback_pcm);
                self.decode_offline_slice(&pcm)?;
            }
        }
        Ok((self.text.clone() + &self.partial).trim().to_string())
    }

    unsafe fn decode_online(&mut self) -> Result<(), String> {
        while (self.api.SherpaOnnxIsOnlineStreamReady)(self.online, self.stream) != 0 {
            (self.api.SherpaOnnxDecodeOnlineStream)(self.online, self.stream);
        }
        let json = (self.api.SherpaOnnxGetOnlineStreamResultAsJson)(self.online, self.stream);
        let text = read_text(json);
        if !json.is_null() {
            (self.api.SherpaOnnxDestroyOnlineStreamResultJson)(json);
        }
        self.partial = text?;
        Ok(())
    }

    unsafe fn decode_preview(&mut self) -> Result<(), String> {
        while (self.api.SherpaOnnxIsOnlineStreamReady)(self.preview_online, self.preview_stream)
            != 0
        {
            (self.api.SherpaOnnxDecodeOnlineStream)(self.preview_online, self.preview_stream);
        }
        let json = (self.api.SherpaOnnxGetOnlineStreamResultAsJson)(
            self.preview_online,
            self.preview_stream,
        );
        let text = read_text(json);
        if !json.is_null() {
            (self.api.SherpaOnnxDestroyOnlineStreamResultJson)(json);
        }
        self.preview_partial = text?;
        Ok(())
    }

    unsafe fn decode_segments(&mut self) -> Result<(), String> {
        while (self.api.SherpaOnnxVoiceActivityDetectorEmpty)(self.vad) == 0 {
            let segment = (self.api.SherpaOnnxVoiceActivityDetectorFront)(self.vad);
            if segment.is_null() {
                return Err("读取语音片段失败".into());
            }
            let samples = if (*segment).n > 0 && !(*segment).samples.is_null() {
                std::slice::from_raw_parts((*segment).samples, (*segment).n as usize).to_vec()
            } else {
                Vec::new()
            };
            (self.api.SherpaOnnxDestroySpeechSegment)(segment);
            (self.api.SherpaOnnxVoiceActivityDetectorPop)(self.vad);
            if !samples.is_empty() {
                self.decode_offline_slice(&samples)?;
            }
        }
        Ok(())
    }

    /// V02: 超长片段在能量最低处切段，超短片段零填充至 1.25 s 再送离线解码。
    unsafe fn decode_offline_slice(&mut self, samples: &[f32]) -> Result<(), String> {
        for chunk in split_long_audio(samples, MAX_OFFLINE_CHUNK_SAMPLES) {
            let padded = pad_short_audio(chunk, MIN_OFFLINE_SAMPLES);
            let stream = (self.api.SherpaOnnxCreateOfflineStream)(self.offline);
            if stream.is_null() {
                return Err("建立语音片段失败".into());
            }
            (self.api.SherpaOnnxAcceptWaveformOffline)(
                stream,
                16000,
                padded.as_ptr(),
                padded.len() as i32,
            );
            (self.api.SherpaOnnxDecodeOfflineStream)(self.offline, stream);
            let json = (self.api.SherpaOnnxGetOfflineStreamResultAsJson)(stream);
            let text = read_text(json);
            if !json.is_null() {
                (self.api.SherpaOnnxDestroyOfflineStreamResultJson)(json);
            }
            (self.api.SherpaOnnxDestroyOfflineStream)(stream);
            self.text.push_str(&text?);
        }
        Ok(())
    }
}

unsafe fn create_online_zipformer(
    api: &Api,
    files: &[CString],
) -> Result<(*const OnlineRecognizer, *const OnlineStream), String> {
    let mut c: OnlineRecognizerConfig = std::mem::zeroed();
    c.feat_config = FeatureConfig {
        sample_rate: 16000,
        feature_dim: 80,
    };
    c.model_config.transducer = OnlineTransducerModelConfig {
        encoder: files[0].as_ptr(),
        decoder: files[1].as_ptr(),
        joiner: files[2].as_ptr(),
    };
    c.model_config.tokens = files[3].as_ptr();
    c.model_config.num_threads = 2;
    c.model_config.provider = c"cpu".as_ptr();
    c.model_config.model_type = c"zipformer2".as_ptr();
    c.decoding_method = c"greedy_search".as_ptr();
    c.max_active_paths = 4;
    c.enable_endpoint = 1;
    c.rule1_min_trailing_silence = 2.4;
    // V01: 1.0 s -> 1.2 s 避免说话思考停顿被过早切句。
    c.rule2_min_trailing_silence = 1.2;
    c.rule3_min_utterance_length = 20.0;
    let online = (api.SherpaOnnxCreateOnlineRecognizer)(&c);
    if online.is_null() {
        return Err("语音模型加载失败".into());
    }
    let stream = (api.SherpaOnnxCreateOnlineStream)(online);
    if stream.is_null() {
        (api.SherpaOnnxDestroyOnlineRecognizer)(online);
        return Err("无法建立语音识别会话".into());
    }
    Ok((online, stream))
}

/// V02: 短于 `min_samples`（1.25 s）的离线音频右侧补零，避免短句漏字或识别不稳。
fn pad_short_audio(samples: &[f32], min_samples: usize) -> std::borrow::Cow<'_, [f32]> {
    if samples.len() >= min_samples {
        std::borrow::Cow::Borrowed(samples)
    } else {
        let mut padded = Vec::with_capacity(min_samples);
        padded.extend_from_slice(samples);
        padded.resize(min_samples, 0.0);
        std::borrow::Cow::Owned(padded)
    }
}

/// V02: 将超过 `max_chunk` 的连续音频在每段末尾 5 s 内能量最低的 200 ms 窗口中点切开。
fn split_long_audio(samples: &[f32], max_chunk: usize) -> Vec<&[f32]> {
    if samples.is_empty() {
        return Vec::new();
    }
    let mut chunks = Vec::new();
    let mut start = 0usize;
    while start < samples.len() {
        let remaining = samples.len() - start;
        if remaining <= max_chunk {
            chunks.push(&samples[start..]);
            break;
        }
        let search_end = start + max_chunk;
        let search_start = search_end
            .saturating_sub(SPLIT_SEARCH_TAIL_SAMPLES)
            .max(start + max_chunk / 2);
        let split = quietest_split_point(samples, search_start, search_end);
        chunks.push(&samples[start..split]);
        start = split;
    }
    chunks
}

fn quietest_split_point(samples: &[f32], search_start: usize, search_end: usize) -> usize {
    if search_end <= search_start + SPLIT_WINDOW_SAMPLES {
        return search_end;
    }
    let step = (SPLIT_WINDOW_SAMPLES / 4).max(1);
    let mut best_pos = search_end;
    let mut best_energy = f64::INFINITY;
    let mut pos = search_start;
    while pos + SPLIT_WINDOW_SAMPLES <= search_end {
        let energy: f64 = samples[pos..pos + SPLIT_WINDOW_SAMPLES]
            .iter()
            .map(|&s| f64::from(s) * f64::from(s))
            .sum();
        if energy < best_energy {
            best_energy = energy;
            best_pos = pos + SPLIT_WINDOW_SAMPLES / 2;
        }
        pos += step;
    }
    best_pos
}

unsafe fn read_text(json: *const std::os::raw::c_char) -> Result<String, String> {
    if json.is_null() {
        return Err("语音识别未返回结果".into());
    }
    let value: serde_json::Value =
        serde_json::from_slice(CStr::from_ptr(json).to_bytes()).map_err(|e| e.to_string())?;
    value["text"]
        .as_str()
        .map(str::to_string)
        .ok_or_else(|| "语音识别结果缺少正文".into())
}

impl Drop for Recognizer {
    fn drop(&mut self) {
        unsafe {
            if !self.preview_stream.is_null() {
                (self.api.SherpaOnnxDestroyOnlineStream)(self.preview_stream);
            }
            if !self.preview_online.is_null() {
                (self.api.SherpaOnnxDestroyOnlineRecognizer)(self.preview_online);
            }
            if !self.stream.is_null() {
                (self.api.SherpaOnnxDestroyOnlineStream)(self.stream);
            }
            if !self.online.is_null() {
                (self.api.SherpaOnnxDestroyOnlineRecognizer)(self.online);
            }
            if !self.offline.is_null() {
                (self.api.SherpaOnnxDestroyOfflineRecognizer)(self.offline);
            }
            if !self.vad.is_null() {
                (self.api.SherpaOnnxDestroyVoiceActivityDetector)(self.vad);
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn short_audio_is_zero_padded_to_minimum() {
        let short = vec![0.5f32; 4000];
        let padded = pad_short_audio(&short, MIN_OFFLINE_SAMPLES);
        assert_eq!(padded.len(), MIN_OFFLINE_SAMPLES);
        assert_eq!(padded[3999], 0.5);
        assert_eq!(padded[4000], 0.0);

        let long = vec![0.25f32; MIN_OFFLINE_SAMPLES + 10];
        let unchanged = pad_short_audio(&long, MIN_OFFLINE_SAMPLES);
        assert!(matches!(unchanged, std::borrow::Cow::Borrowed(_)));
    }

    #[test]
    fn long_audio_splits_at_quietest_window() {
        let mut samples = vec![0.6f32; MAX_OFFLINE_CHUNK_SAMPLES + 8000];
        // 在末尾 5 s 内人为制造一段 400 ms 静音，验证切点落在静音区内。
        let quiet_start = MAX_OFFLINE_CHUNK_SAMPLES - 32_000;
        let quiet_end = quiet_start + 6400;
        for s in &mut samples[quiet_start..quiet_end] {
            *s = 0.0;
        }
        let chunks = split_long_audio(&samples, MAX_OFFLINE_CHUNK_SAMPLES);
        assert_eq!(chunks.len(), 2);
        assert!(
            (quiet_start..=quiet_end).contains(&chunks[0].len()),
            "split point {} should fall inside quiet region {}..{}",
            chunks[0].len(),
            quiet_start,
            quiet_end
        );
        assert_eq!(chunks[0].len() + chunks[1].len(), samples.len());
    }
}
