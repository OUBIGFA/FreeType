//! Installed upright faces of one DirectWrite family, shared by settings and the candidate window.
use windows::core::{w, Interface, Result, BOOL, HSTRING};
use windows::Win32::Graphics::DirectWrite::*;

pub struct Face {
    pub name: String,
    pub font: IDWriteFont,
    // Only ambiguous faces need an isolated collection. Ordinary and variable fonts use
    // their system collection, including its native weight matching and fallback.
    pub exact: Option<IDWriteFontFaceReference>,
}

impl Face {
    pub fn weight(&self) -> DWRITE_FONT_WEIGHT {
        unsafe { self.font.GetWeight() }
    }
}

pub fn installed(factory: &IDWriteFactory, name: &str) -> Result<Vec<Face>> {
    unsafe {
        let mut system = None;
        factory.GetSystemFontCollection(&mut system, false)?;
        let Some(system) = system else {
            return Ok(Vec::new());
        };
        let (mut index, mut exists) = (0, BOOL::default());
        system.FindFamilyName(&HSTRING::from(name), &mut index, &mut exists)?;
        if !exists.as_bool() {
            return Ok(Vec::new());
        }
        let family = system.GetFontFamily(index)?;
        let mut faces = Vec::new();
        let mut ambiguous = false;
        for i in 0..family.GetFontCount() {
            let font = family.GetFont(i)?;
            if font.GetStyle() != DWRITE_FONT_STYLE_NORMAL
                || font.GetSimulations() != DWRITE_FONT_SIMULATIONS_NONE
            {
                continue;
            }
            let names = font.GetFaceNames()?;
            let (mut index, mut exists) = (0, BOOL::default());
            names.FindLocaleName(w!("en-us"), &mut index, &mut exists)?;
            let index = if exists.as_bool() { index } else { 0 };
            let mut buffer = vec![0; names.GetStringLength(index)? as usize + 1];
            names.GetString(index, &mut buffer)?;
            let name = String::from_utf16_lossy(&buffer[..buffer.len() - 1]);
            let weight = font.GetWeight();
            let matched: IDWriteFont3 = family
                .GetFirstMatchingFont(weight, DWRITE_FONT_STRETCH_NORMAL, DWRITE_FONT_STYLE_NORMAL)?
                .cast()?;
            let face: IDWriteFont3 = font.cast()?;
            ambiguous |= !matched.Equals(&font).as_bool();
            let exact = Some(face.GetFontFaceReference()?);
            faces.push(Face { name, font, exact });
        }
        // Registering one aliased file can also shadow the system family in the preview.
        // Bind every choice in such a family explicitly, including the first matching face.
        if !ambiguous {
            for face in &mut faces {
                face.exact = None;
            }
        }
        Ok(faces)
    }
}

/// Prefer the explicitly named regular face when several files all declare weight 400.
pub fn selected<'a>(faces: &'a [Face], name: &str) -> Option<&'a Face> {
    faces
        .iter()
        .find(|f| f.name == name)
        .or_else(|| {
            faces.iter().find(|f| {
                matches!(
                    f.name.to_ascii_lowercase().as_str(),
                    "regular" | "normal" | "roman"
                )
            })
        })
        .or_else(|| {
            faces
                .iter()
                .min_by_key(|f| (f.weight().0.abs_diff(400), f.exact.is_some()))
        })
}
