//! Retire the duplicate IMM entry introduced by the first issue #37 test build.
//! Discover ownership before deleting anything; never allocate another layout.
use super::*;
use windows::Win32::Foundation::ERROR_NO_MORE_ITEMS;
use windows::Win32::System::Registry::*;

const IME_FILE: &str = "freetype_imm.ime";
const LAYOUTS: &str = r"SYSTEM\CurrentControlSet\Control\Keyboard Layouts";

struct Key(HKEY);
impl Drop for Key {
    fn drop(&mut self) {
        unsafe {
            let _ = RegCloseKey(self.0);
        }
    }
}

fn open(root: HKEY, path: &str, access: REG_SAM_FLAGS) -> Result<Key, String> {
    let mut key = HKEY::default();
    unsafe { RegOpenKeyExW(root, &HSTRING::from(path), None, access, &mut key).ok() }
        .map_err(|e| format!("无法打开兼容输入登记：{e}"))?;
    Ok(Key(key))
}

fn string(key: HKEY, name: &str) -> Result<Option<String>, String> {
    let mut data = [0u16; 512];
    let mut bytes = std::mem::size_of_val(&data) as u32;
    let status = unsafe {
        RegGetValueW(
            key,
            None,
            &HSTRING::from(name),
            RRF_RT_REG_SZ,
            None,
            Some(data.as_mut_ptr().cast()),
            Some(&mut bytes),
        )
    };
    if status == ERROR_FILE_NOT_FOUND {
        return Ok(None);
    }
    status.ok().map_err(|e| e.to_string())?;
    let len = data.iter().position(|&c| c == 0).unwrap_or(data.len());
    Ok(Some(String::from_utf16_lossy(&data[..len])))
}

fn owned_layouts(root: HKEY, path: &str) -> Result<Vec<String>, String> {
    let key = open(root, path, KEY_READ)?;
    let mut result = Vec::new();
    let mut index = 0;
    loop {
        let mut name = [0u16; 256];
        let mut length = name.len() as u32;
        let status = unsafe {
            RegEnumKeyExW(
                key.0,
                index,
                Some(windows::core::PWSTR(name.as_mut_ptr())),
                &mut length,
                None,
                None,
                None,
                None,
            )
        };
        if status == ERROR_NO_MORE_ITEMS {
            break;
        }
        status.ok().map_err(|e| e.to_string())?;
        index += 1;
        let name = String::from_utf16_lossy(&name[..length as usize]);
        let id = u32::from_str_radix(&name, 16).ok();
        if name.len() != 8 || !id.is_some_and(|id| id & 0xf000ffff == 0xe0000804) {
            continue;
        }
        let child = open(key.0, &name, KEY_READ)?;
        if string(child.0, "Ime File")?.is_some_and(|file| file.eq_ignore_ascii_case(IME_FILE)) {
            result.push(name);
        }
    }
    Ok(result)
}

fn system_files() -> [PathBuf; 2] {
    let windows =
        PathBuf::from(std::env::var_os("SystemRoot").unwrap_or_else(|| r"C:\Windows".into()));
    [
        windows.join("System32").join(IME_FILE),
        windows.join("SysWOW64").join(IME_FILE),
    ]
}

pub(super) fn user_tips() -> Result<Vec<String>, String> {
    Ok(owned_layouts(HKEY_LOCAL_MACHINE, LAYOUTS)?
        .iter()
        .map(|layout| format!("0804:{layout}"))
        .collect())
}

fn remove_layouts(root: HKEY, path: &str) -> Result<(), String> {
    for name in owned_layouts(root, path)? {
        unsafe { RegDeleteTreeW(root, &HSTRING::from(format!(r"{path}\{name}"))).ok() }
            .map_err(|e| format!("无法移除兼容输入登记：{e}"))?;
    }
    Ok(())
}

pub(super) fn unregister() -> Result<(), String> {
    remove_layouts(HKEY_LOCAL_MACHINE, LAYOUTS)?;
    // Existing processes may keep the retired DLL mapped until they exit.
    for file in system_files() {
        remove_file(&file)?;
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn retiring_legacy_layouts_removes_only_owned_entries_and_is_idempotent() {
        let path = format!(
            r"Software\FreeType-setup-test-{}-{}",
            std::process::id(),
            std::time::SystemTime::now()
                .duration_since(std::time::UNIX_EPOCH)
                .unwrap()
                .as_nanos()
        );
        let create = |name: &str, file: &str| {
            let mut key = HKEY::default();
            unsafe {
                RegCreateKeyExW(
                    HKEY_CURRENT_USER,
                    &HSTRING::from(format!(r"{path}\{name}")),
                    None,
                    None,
                    REG_OPTION_NON_VOLATILE,
                    KEY_WRITE,
                    None,
                    &mut key,
                    None,
                )
                .ok()
                .unwrap();
                let bytes: Vec<u8> = file
                    .encode_utf16()
                    .chain(Some(0))
                    .flat_map(u16::to_le_bytes)
                    .collect();
                RegSetValueExW(
                    key,
                    windows::core::w!("Ime File"),
                    None,
                    REG_SZ,
                    Some(&bytes),
                )
                .ok()
                .unwrap();
                RegCloseKey(key).ok().unwrap();
            }
        };
        create("E0200804", "another.ime");
        create("E0210804", "FREETYPE_IMM.IME");
        create("E0230804", IME_FILE);
        create("E0220404", IME_FILE);
        create("00000804", IME_FILE);
        assert_eq!(
            owned_layouts(HKEY_CURRENT_USER, &path).unwrap(),
            vec!["E0210804", "E0230804"]
        );
        remove_layouts(HKEY_CURRENT_USER, &path).unwrap();
        remove_layouts(HKEY_CURRENT_USER, &path).unwrap();
        assert!(owned_layouts(HKEY_CURRENT_USER, &path).unwrap().is_empty());
        for name in ["E0200804", "E0220404", "00000804"] {
            assert!(open(HKEY_CURRENT_USER, &format!(r"{path}\{name}"), KEY_READ).is_ok());
        }
        for name in ["E0210804", "E0230804"] {
            assert!(open(HKEY_CURRENT_USER, &format!(r"{path}\{name}"), KEY_READ).is_err());
        }
        unsafe {
            RegDeleteTreeW(HKEY_CURRENT_USER, &HSTRING::from(path))
                .ok()
                .unwrap();
        }
    }
}
