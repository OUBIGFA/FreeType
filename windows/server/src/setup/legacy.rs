//! Register the traditional keyboard alongside TSF, as Weasel's stable IME
//! installer does. Only exact FreeType-owned layout entries may be removed.
use super::*;
use windows::Win32::Foundation::ERROR_NO_MORE_ITEMS;
use windows::Win32::System::Registry::*;
use windows::Win32::UI::Input::Ime::ImmInstallIMEW;
use windows::Win32::UI::Input::KeyboardAndMouse::{UnloadKeyboardLayout, HKL};

const IME_FILE: &str = "freetype_imm.ime";
const LAYOUTS: &str = r"SYSTEM\CurrentControlSet\Control\Keyboard Layouts";
const NAME: &str = "FreeType 兼容";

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

/// Weasel also registers the documented keyboard-layout values explicitly on
/// systems where ImmInstallIME refuses a legacy IME. Allocate a free id; never
/// replace an existing keyboard or assume that E0200804 belongs to us.
fn register_layout(root: HKEY, path: &str) -> Result<String, String> {
    if let Some(existing) = owned_layouts(root, path)?.into_iter().next() {
        return Ok(existing);
    }
    let layouts = open(root, path, KEY_READ | KEY_WRITE)?;
    for number in 0x20u32..=0xff {
        let name = format!("{:08X}", 0xe0000804u32 | (number << 16));
        let mut key = HKEY::default();
        let mut disposition = REG_CREATE_KEY_DISPOSITION::default();
        unsafe {
            RegCreateKeyExW(
                layouts.0,
                &HSTRING::from(&name),
                None,
                None,
                REG_OPTION_NON_VOLATILE,
                KEY_WRITE,
                None,
                &mut key,
                Some(&mut disposition),
            )
            .ok()
        }
        .map_err(|e| e.to_string())?;
        let key = Key(key);
        if disposition != REG_CREATED_NEW_KEY {
            continue;
        }
        for (field, value) in [
            ("Ime File", IME_FILE),
            ("Layout File", "kbdus.dll"),
            ("Layout Text", NAME),
        ] {
            let bytes: Vec<u8> = value
                .encode_utf16()
                .chain(Some(0))
                .flat_map(u16::to_le_bytes)
                .collect();
            unsafe {
                RegSetValueExW(key.0, &HSTRING::from(field), None, REG_SZ, Some(&bytes)).ok()
            }
            .map_err(|e| format!("无法写入兼容键盘布局：{e}"))?;
        }
        return Ok(name);
    }
    Err("没有可供兼容输入法使用的键盘布局编号".into())
}

pub(super) fn register(bin: &Path) -> Result<(), String> {
    let files = system_files();
    // Both bitnesses use one layout id and the same basename in their native
    // system directory. No second engine or independently built DLL is needed.
    for (source, target) in [
        (bin.join(DLL_NAME), &files[0]),
        (bin.join("x86").join(DLL_NAME), &files[1]),
    ] {
        let existing = match std::fs::read(target) {
            Ok(bytes) => Some(bytes),
            Err(error) if error.kind() == std::io::ErrorKind::NotFound => None,
            Err(error) => return Err(format!("无法检查现有兼容组件：{error}")),
        };
        if Some(std::fs::read(&source).map_err(|e| e.to_string())?) != existing {
            install_file(&source, target)?;
        }
    }
    let layouts = owned_layouts(HKEY_LOCAL_MACHINE, LAYOUTS)?;
    if layouts.is_empty() {
        let layout =
            unsafe { ImmInstallIMEW(&HSTRING::from(files[0].as_os_str()), &HSTRING::from(NAME)) };
        if layout.is_invalid() {
            register_layout(HKEY_LOCAL_MACHINE, LAYOUTS)?;
        }
    }
    if owned_layouts(HKEY_LOCAL_MACHINE, LAYOUTS)?.is_empty() {
        return Err("兼容输入组件登记后未找到键盘布局".into());
    }
    Ok(())
}

pub(super) fn user_tips() -> Result<Vec<String>, String> {
    Ok(owned_layouts(HKEY_LOCAL_MACHINE, LAYOUTS)?
        .iter()
        .map(|layout| format!("0804:{layout}"))
        .collect())
}

pub(super) fn unregister() -> Result<(), String> {
    let layouts = owned_layouts(HKEY_LOCAL_MACHINE, LAYOUTS)?;
    for name in layouts {
        let id = u32::from_str_radix(&name, 16).map_err(|e| e.to_string())?;
        // Other processes can keep the old module mapped until they exit.
        unsafe {
            let _ = UnloadKeyboardLayout(HKL(id as usize as *mut _));
        }
        unsafe {
            RegDeleteTreeW(
                HKEY_LOCAL_MACHINE,
                &HSTRING::from(format!(r"{LAYOUTS}\{name}")),
            )
            .ok()
        }
        .map_err(|e| format!("无法移除兼容输入登记：{e}"))?;
    }
    for file in system_files() {
        remove_file(&file)?;
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn layout_discovery_preserves_other_imes_and_reuses_our_existing_id() {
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
        create("E0220404", IME_FILE);
        create("00000804", IME_FILE);
        let result = owned_layouts(HKEY_CURRENT_USER, &path);
        assert_eq!(
            register_layout(HKEY_CURRENT_USER, &path).unwrap(),
            "E0210804"
        );
        unsafe {
            RegDeleteTreeW(HKEY_CURRENT_USER, &HSTRING::from(path))
                .ok()
                .unwrap();
        }
        assert_eq!(result.unwrap(), vec!["E0210804"]);
    }

    #[test]
    fn explicit_legacy_registration_allocates_free_layout_and_is_idempotent() {
        let path = format!(
            r"Software\FreeType-legacy-install-test-{}",
            std::process::id()
        );
        let mut key = HKEY::default();
        unsafe {
            RegCreateKeyExW(
                HKEY_CURRENT_USER,
                &HSTRING::from(format!(r"{path}\E0200804")),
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
            let bytes: Vec<u8> = "another.ime"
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
        let result = (|| {
            let first = register_layout(HKEY_CURRENT_USER, &path)?;
            let second = register_layout(HKEY_CURRENT_USER, &path)?;
            let other = open(HKEY_CURRENT_USER, &format!(r"{path}\E0200804"), KEY_READ)?;
            let ours = open(HKEY_CURRENT_USER, &format!(r"{path}\{first}"), KEY_READ)?;
            Ok::<_, String>((
                first,
                second,
                string(other.0, "Ime File")?,
                string(ours.0, "Layout File")?,
                string(ours.0, "Layout Text")?,
            ))
        })();
        unsafe {
            RegDeleteTreeW(HKEY_CURRENT_USER, &HSTRING::from(path))
                .ok()
                .unwrap();
        }
        assert_eq!(
            result.unwrap(),
            (
                "E0210804".into(),
                "E0210804".into(),
                Some("another.ime".into()),
                Some("kbdus.dll".into()),
                Some("FreeType 兼容".into())
            )
        );
    }
}
