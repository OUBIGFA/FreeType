//! Both settings and recognition read the same fixed, publisher-checked catalog.
use serde::Deserialize;
use std::{
    path::{Component, Path, PathBuf},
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
struct InstalledRelease {
    sha256: String,
    #[serde(default)]
    files: Vec<String>,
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
fn valid_sha256(value: &str) -> bool {
    value.len() == 64
        && value
            .bytes()
            .all(|byte| matches!(byte, b'0'..=b'9' | b'a'..=b'f'))
}
fn safe_relative_file(path: &str) -> bool {
    if path.is_empty() || path.starts_with('/') || path.starts_with('\\') {
        return false;
    }
    let mut has_normal = false;
    for component in Path::new(path).components() {
        match component {
            Component::Normal(_) => has_normal = true,
            _ => return false,
        }
    }
    has_normal
}
pub fn installed_marker(root: &Path, id: &str) -> Option<String> {
    std::fs::read_to_string(root.join(id).join(".installed"))
        .ok()
        .map(|text| text.trim().to_string())
        .filter(|text| !text.is_empty())
}
pub fn ready_files(root: &Path, asset: &Asset) -> Result<(PathBuf, Vec<String>), String> {
    let dir = root.join(&asset.id);
    let marker = std::fs::read_to_string(dir.join(".installed"))
        .map_err(|_| "语音模型未下载；请在设置的「语音输入」中下载".to_string())?;
    let marker = marker.trim();
    let mut expected_sha = asset.sha256.as_str();
    let mut files = asset.files.clone();
    // Runtime DLLs and VAD remain pinned to the built-in catalog hashes;
    // recognition models may carry a verified release.json from an upgrade.
    if !asset.kind.is_empty() {
        let release_path = dir.join("release.json");
        if release_path.is_file() {
            let data = std::fs::read_to_string(&release_path).map_err(|_| {
                "语音模型版本记录无法读取；请在设置的「语音输入」中重新下载".to_string()
            })?;
            let release: InstalledRelease = serde_json::from_str(&data).map_err(|_| {
                "语音模型版本记录损坏；请在设置的「语音输入」中重新下载".to_string()
            })?;
            if !valid_sha256(&release.sha256) {
                return Err("语音模型校验记录无效；请在设置的「语音输入」中重新下载".into());
            }
            if !release.files.is_empty() {
                if release.files.iter().any(|entry| !safe_relative_file(entry)) {
                    return Err("语音模型文件清单无效；请在设置的「语音输入」中重新下载".into());
                }
                files = release.files;
            }
            if marker != release.sha256 {
                return Err("语音模型文件不完整；请在设置的「语音输入」中重新下载".into());
            }
            expected_sha = marker;
        }
    }
    if marker != expected_sha || files.iter().any(|p| !dir.join(p).is_file()) {
        return Err("语音模型文件不完整；请在设置的「语音输入」中重新下载".into());
    }
    Ok((dir, files))
}
pub fn ready(root: &Path, asset: &Asset) -> Result<PathBuf, String> {
    ready_files(root, asset).map(|(dir, _)| dir)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn temp_dir(name: &str) -> PathBuf {
        let dir = std::env::temp_dir().join(format!(
            "freetype-voice-catalog-{name}-{}",
            std::process::id()
        ));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        dir
    }

    #[test]
    fn model_accepts_catalog_and_upgraded_release_metadata() {
        let root = temp_dir("upgraded");
        let sense = model("sense-voice-small").unwrap();
        let dir = root.join(&sense.id);
        std::fs::create_dir_all(&dir).unwrap();
        for name in &sense.files {
            std::fs::write(dir.join(name), b"model").unwrap();
        }
        std::fs::write(dir.join(".installed"), format!("{}\n", sense.sha256)).unwrap();
        assert!(ready_files(&root, sense).is_ok());

        let upgraded_sha = "7305f7905bfcf77fa0b39388a313f3da35c68d971661a65475b56fb2162c8e63";
        std::fs::write(dir.join(".installed"), format!("{upgraded_sha}\n")).unwrap();
        std::fs::write(
            dir.join("release.json"),
            format!(r#"{{"sha256":"{upgraded_sha}","files":["model.int8.onnx","tokens.txt"]}}"#),
        )
        .unwrap();
        let (_, files) = ready_files(&root, sense).unwrap();
        assert_eq!(files, vec!["model.int8.onnx", "tokens.txt"]);

        std::fs::write(
            dir.join("release.json"),
            format!(r#"{{"sha256":"{upgraded_sha}","files":["../escape.onnx","tokens.txt"]}}"#),
        )
        .unwrap();
        assert!(ready_files(&root, sense).is_err());
        let _ = std::fs::remove_dir_all(&root);
    }

    #[test]
    fn runtime_ignores_release_override() {
        let root = temp_dir("runtime");
        let runtime = &catalog().runtime;
        let dir = root.join(&runtime.id);
        std::fs::create_dir_all(&dir).unwrap();
        for name in &runtime.files {
            std::fs::write(dir.join(name), b"dll").unwrap();
        }
        let other_sha = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";
        std::fs::write(dir.join(".installed"), format!("{other_sha}\n")).unwrap();
        std::fs::write(
            dir.join("release.json"),
            format!(r#"{{"sha256":"{other_sha}"}}"#),
        )
        .unwrap();
        assert!(ready(&root, runtime).is_err());
        let _ = std::fs::remove_dir_all(&root);
    }
}
