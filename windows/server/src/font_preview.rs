use crate::font_faces::{installed, selected};
use serde_json::{json, Value};
use windows::core::{Interface, Result};
use windows::Win32::Graphics::DirectWrite::*;

/// File paths are used only by the local settings preview, never stored in user settings.
pub fn list(family: &str) -> Result<Value> {
    unsafe {
        let factory: IDWriteFactory = DWriteCreateFactory(DWRITE_FACTORY_TYPE_SHARED)?;
        let faces = installed(&factory, family)?;
        let default = selected(&faces, "").map(|f| &f.name);
        let mut options = Vec::new();
        for face in &faces {
            let mut option = json!({"name": face.name, "weight": face.weight().0});
            if let Some(reference) = &face.exact {
                let file = reference.GetFontFile()?;
                let loader: IDWriteLocalFontFileLoader = file.GetLoader()?.cast()?;
                let (mut key, mut size) = (std::ptr::null_mut(), 0);
                file.GetReferenceKey(&mut key, &mut size)?;
                let len = loader.GetFilePathLengthFromKey(key, size)?;
                let mut path = vec![0; len as usize + 1];
                loader.GetFilePathFromKey(key, size, &mut path)?;
                option["file"] = String::from_utf16_lossy(&path[..len as usize]).into();
                option["index"] = reference.GetFontFaceIndex().into();
            }
            options.push(option);
        }
        Ok(json!({"default": default, "faces": options}))
    }
}
