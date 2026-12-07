//! Apache-2.0 sherpa-onnx 1.13.8 C layouts. Loaded only in the voice child process.
#![allow(dead_code, non_snake_case)]
pub mod offline_asr;
pub mod online_asr;
pub mod vad;
use libloading::Library;
pub use offline_asr::*;
pub use online_asr::*;
use std::{os::raw::c_char, path::Path};
pub use vad::*;

macro_rules! api {
    ($(fn $name:ident($($arg:ident: $ty:ty),*) $(-> $result:ty)?;)+) => {
        pub struct Api {
            $(pub $name: unsafe extern "C" fn($($ty),*) $(-> $result)?,)+
            _libraries: Vec<Library>,
        }
        impl Api {
            pub fn load(root: &Path) -> Result<Self, String> {
                let asset = &super::catalog::catalog().runtime;
                let dir = super::catalog::ready(root, asset)?;
                let mut libraries = Vec::new();
                for (file, hash) in asset.files.iter().zip(&asset.hashes) {
                    let path = dir.join(file);
                    if crate::dictionary_updates::file_sha256(&path)? != *hash {
                        return Err(format!("语音运行库校验失败：{file}"));
                    }
                    // Restrict dependency lookup to the verified runtime directory
                    // and normal system locations, never the current directory.
                    let lib = unsafe { libloading::os::windows::Library::load_with_flags(&path, 0x100 | 0x1000) }
                        .map_err(|e| format!("加载语音运行库失败：{e}"))?;
                    libraries.push(Library::from(lib));
                }
                let lib = libraries.last().unwrap();
                Ok(Self {
                    $($name: *unsafe { lib.get(concat!(stringify!($name), "\0").as_bytes()) }
                        .map_err(|e| e.to_string())?,)+
                    _libraries: libraries,
                })
            }
        }
    }
}
api! {
    fn SherpaOnnxCreateOfflineRecognizer(c: *const OfflineRecognizerConfig) -> *const OfflineRecognizer;
    fn SherpaOnnxDestroyOfflineRecognizer(r: *const OfflineRecognizer);
    fn SherpaOnnxCreateOfflineStream(r: *const OfflineRecognizer) -> *const OfflineStream;
    fn SherpaOnnxDestroyOfflineStream(s: *const OfflineStream);
    fn SherpaOnnxAcceptWaveformOffline(s: *const OfflineStream, rate: i32, samples: *const f32, n: i32);
    fn SherpaOnnxDecodeOfflineStream(r: *const OfflineRecognizer, s: *const OfflineStream);
    fn SherpaOnnxGetOfflineStreamResultAsJson(s: *const OfflineStream) -> *const c_char;
    fn SherpaOnnxDestroyOfflineStreamResultJson(s: *const c_char);
    fn SherpaOnnxCreateOnlineRecognizer(c: *const OnlineRecognizerConfig) -> *const OnlineRecognizer;
    fn SherpaOnnxDestroyOnlineRecognizer(r: *const OnlineRecognizer);
    fn SherpaOnnxCreateOnlineStream(r: *const OnlineRecognizer) -> *const OnlineStream;
    fn SherpaOnnxDestroyOnlineStream(s: *const OnlineStream);
    fn SherpaOnnxOnlineStreamAcceptWaveform(s: *const OnlineStream, rate: i32, samples: *const f32, n: i32);
    fn SherpaOnnxIsOnlineStreamReady(r: *const OnlineRecognizer, s: *const OnlineStream) -> i32;
    fn SherpaOnnxDecodeOnlineStream(r: *const OnlineRecognizer, s: *const OnlineStream);
    fn SherpaOnnxGetOnlineStreamResultAsJson(r: *const OnlineRecognizer, s: *const OnlineStream) -> *const c_char;
    fn SherpaOnnxDestroyOnlineStreamResultJson(s: *const c_char);
    fn SherpaOnnxOnlineStreamInputFinished(s: *const OnlineStream);
    fn SherpaOnnxOnlineStreamIsEndpoint(r: *const OnlineRecognizer, s: *const OnlineStream) -> i32;
    fn SherpaOnnxOnlineStreamReset(r: *const OnlineRecognizer, s: *const OnlineStream);
    fn SherpaOnnxCreateVoiceActivityDetector(c: *const VadModelConfig, seconds: f32) -> *const VoiceActivityDetector;
    fn SherpaOnnxDestroyVoiceActivityDetector(v: *const VoiceActivityDetector);
    fn SherpaOnnxVoiceActivityDetectorAcceptWaveform(v: *const VoiceActivityDetector, samples: *const f32, n: i32);
    fn SherpaOnnxVoiceActivityDetectorEmpty(v: *const VoiceActivityDetector) -> i32;
    fn SherpaOnnxVoiceActivityDetectorFront(v: *const VoiceActivityDetector) -> *const SpeechSegment;
    fn SherpaOnnxDestroySpeechSegment(s: *const SpeechSegment);
    fn SherpaOnnxVoiceActivityDetectorPop(v: *const VoiceActivityDetector);
    fn SherpaOnnxVoiceActivityDetectorFlush(v: *const VoiceActivityDetector);
    fn SherpaOnnxVoiceActivityDetectorReset(v: *const VoiceActivityDetector);
}
