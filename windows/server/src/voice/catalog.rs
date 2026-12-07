//! Both settings and recognition read the same fixed, publisher-checked catalog.
use serde::Deserialize;
use std::{
    path::{Path, PathBuf},
    sync::OnceLock,
};

#[derive(Deserialize)]
pub struct Asset {
    pub id: String,
    pub sha256: String,
    pub files: Vec<String>,
    #[serde(default)]
    pub hashes: Vec<String>,
    #[serde(default)]
    pub kind: String,
}
#[derive(Deserialize)]
pub struct Catalog {
    pub runtime: Asset,
    pub vad: Asset,
    pub models: Vec<Asset>,
}
pub fn catalog() -> &'static Catalog {
    static VALUE: OnceLock<Catalog> = OnceLock::new();
    VALUE.get_or_init(|| {
        serde_json::from_str(include_str!("../../../app/voice_models.json")).expect("voice catalog")
    })
}
pub fn model(id: &str) -> Result<&'static Asset, String> {
    catalog()
        .models
        .iter()
        .find(|m| m.id == id)
        .ok_or_else(|| "未知语音模型".into())
}
pub fn ready(root: &Path, asset: &Asset) -> Result<PathBuf, String> {
    let dir = root.join(&asset.id);
    let marker = std::fs::read_to_string(dir.join(".installed"))
        .map_err(|_| "语音模型未下载；请在设置的「语音输入」中下载".to_string())?;
    if marker.trim() != asset.sha256 || asset.files.iter().any(|p| !dir.join(p).is_file()) {
        return Err("语音模型文件不完整；请在设置的「语音输入」中重新下载".into());
    }
    Ok(dir)
}
