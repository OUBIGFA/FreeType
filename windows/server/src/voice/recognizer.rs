//! Shared sherpa-onnx engines used by MetasequoiaIME and Nextalk. Windows owns
//! capture and delivery; model inference is confined to a disposable child.
use super::{catalog, ffi::*};
use std::{
    ffi::{CStr, CString},
    path::Path,
    ptr,
};

pub struct Recognizer {
    api: Api,
    online: *const OnlineRecognizer,
    stream: *const OnlineStream,
    offline: *const OfflineRecognizer,
    vad: *const VoiceActivityDetector,
    pending: Vec<f32>,
    text: String,
    partial: String,
}
impl Recognizer {
    pub fn new(root: &Path, id: &str) -> Result<Self, String> {
        let model = catalog::model(id)?;
        let (dir, model_files) = catalog::ready_files(root, model)?;
        let required_files = match model.kind.as_str() {
            "online" | "offline" => 4,
            "sensevoice" => 2,
            "funasr" => 6,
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
            pending: Vec::new(),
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
                c.rule2_min_trailing_silence = 1.0;
                c.rule3_min_utterance_length = 20.0;
                result.online = (result.api.SherpaOnnxCreateOnlineRecognizer)(&c);
                if result.online.is_null() {
                    return Err("语音模型加载失败".into());
                }
                result.stream = (result.api.SherpaOnnxCreateOnlineStream)(result.online);
                if result.stream.is_null() {
                    return Err("无法建立语音识别会话".into());
                }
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
                let tokenizer = CString::new(dir.join("Qwen3-0.6B").to_string_lossy().as_bytes())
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
                        c.model_config.funasr_nano.tokenizer = tokenizer.as_ptr();
                        c.model_config.funasr_nano.itn = 1;
                        c.model_config.funasr_nano.hotwords = c"".as_ptr();
                    }
                    _ => return Err("未知语音模型类型".into()),
                }
                result.offline = (result.api.SherpaOnnxCreateOfflineRecognizer)(&c);
                if result.offline.is_null() {
                    return Err("语音模型加载失败".into());
                }
                let path = catalog::ready(root, &catalog::catalog().vad)?.join("silero_vad.onnx");
                let path =
                    CString::new(path.to_string_lossy().as_bytes()).map_err(|e| e.to_string())?;
                let mut v: VadModelConfig = std::mem::zeroed();
                v.silero_vad = SileroVadModelConfig {
                    model: path.as_ptr(),
                    threshold: 0.5,
                    min_silence_duration: 0.6,
                    min_speech_duration: 0.25,
                    window_size: 512,
                    max_speech_duration: 20.0,
                };
                v.sample_rate = 16000;
                v.num_threads = 1;
                v.provider = c"cpu".as_ptr();
                result.vad = (result.api.SherpaOnnxCreateVoiceActivityDetector)(&v, 60.0);
                if result.vad.is_null() {
                    return Err("语音分段模型加载失败".into());
                }
            }
        }
        Ok(result)
    }

    /// Clears one session's state so the loaded model can serve the next one.
    pub fn reset(&mut self) -> Result<(), String> {
        self.pending.clear();
        self.text.clear();
        self.partial.clear();
        unsafe {
            if !self.online.is_null() {
                // A finished stream has seen its input end; start a fresh one.
                if !self.stream.is_null() {
                    (self.api.SherpaOnnxDestroyOnlineStream)(self.stream);
                }
                self.stream = (self.api.SherpaOnnxCreateOnlineStream)(self.online);
                if self.stream.is_null() {
                    return Err("无法建立语音识别会话".into());
                }
            } else {
                (self.api.SherpaOnnxVoiceActivityDetectorReset)(self.vad);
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
            } else {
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
            }
        }
        Ok(self.text.clone() + &self.partial)
    }
    pub fn finish(&mut self) -> Result<String, String> {
        unsafe {
            if !self.online.is_null() {
                // Sherpa streaming encoders need the final right context. Nextalk
                // and sherpa examples flush it before taking/resetting the result.
                self.accept(&vec![0.0; 10667])?;
                (self.api.SherpaOnnxOnlineStreamInputFinished)(self.stream);
                self.decode_online()?;
            } else {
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
    unsafe fn decode_segments(&mut self) -> Result<(), String> {
        while (self.api.SherpaOnnxVoiceActivityDetectorEmpty)(self.vad) == 0 {
            let segment = (self.api.SherpaOnnxVoiceActivityDetectorFront)(self.vad);
            if segment.is_null() {
                return Err("读取语音片段失败".into());
            }
            let stream = (self.api.SherpaOnnxCreateOfflineStream)(self.offline);
            if stream.is_null() {
                (self.api.SherpaOnnxDestroySpeechSegment)(segment);
                return Err("建立语音片段失败".into());
            }
            (self.api.SherpaOnnxAcceptWaveformOffline)(
                stream,
                16000,
                (*segment).samples,
                (*segment).n,
            );
            (self.api.SherpaOnnxDecodeOfflineStream)(self.offline, stream);
            let json = (self.api.SherpaOnnxGetOfflineStreamResultAsJson)(stream);
            let text = read_text(json);
            if !json.is_null() {
                (self.api.SherpaOnnxDestroyOfflineStreamResultJson)(json);
            }
            (self.api.SherpaOnnxDestroyOfflineStream)(stream);
            (self.api.SherpaOnnxDestroySpeechSegment)(segment);
            (self.api.SherpaOnnxVoiceActivityDetectorPop)(self.vad);
            self.text.push_str(&text?);
        }
        Ok(())
    }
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
