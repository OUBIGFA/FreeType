//! Shared shortcut grammar. Parsing the six configured chords on a key press
//! uses only borrowed strings and integers, with no allocation or system calls.
use crate::{keysym, modifier, Config, Key};

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Hotkey {
    keysym: u32,
    modifiers: u32,
}

impl Hotkey {
    /// Parse a canonical chord. Ordinary keys require Ctrl or Alt so typing and
    /// Shift case changes remain available; function keys can stand alone.
    pub fn parse(value: &str) -> Option<Self> {
        let mut parts = value.split('+').peekable();
        let mut modifiers = 0;
        while let Some(part) = parts.next() {
            if parts.peek().is_none() {
                let key = key_code(part)?;
                let function = (keysym::F1..=keysym::F1 + 11).contains(&key);
                if !function && modifiers & (modifier::CTRL | modifier::ALT) == 0 {
                    return None;
                }
                if reserved(key, modifiers) {
                    return None;
                }
                return Some(Self {
                    keysym: key,
                    modifiers,
                });
            }
            let bit = match part {
                "ctrl" => modifier::CTRL,
                "alt" => modifier::ALT,
                "shift" => modifier::SHIFT,
                _ => return None,
            };
            if modifiers & bit != 0 {
                return None;
            }
            modifiers |= bit;
        }
        None
    }

    pub fn matches(self, key: &Key) -> bool {
        let symbol = if (b'A' as u32..=b'Z' as u32).contains(&key.keysym) {
            key.keysym + 32
        } else {
            key.keysym
        };
        self.keysym == symbol
            && self.modifiers
                == key.modifiers
                    & (modifier::CTRL | modifier::ALT | modifier::SHIFT | modifier::SUPER)
    }
}

fn key_code(name: &str) -> Option<u32> {
    if name.len() == 1 && name.as_bytes()[0].is_ascii_alphanumeric() {
        return Some(u32::from(name.as_bytes()[0].to_ascii_lowercase()));
    }
    if let Some(n) = name.strip_prefix('f').and_then(|n| n.parse::<u32>().ok()) {
        return if (1..=12).contains(&n) {
            Some(keysym::F1 + n - 1)
        } else {
            None
        };
    }
    Some(match name {
        "space" => 0x20,
        "tab" => keysym::TAB,
        "enter" => keysym::RETURN,
        "backspace" => keysym::BACKSPACE,
        "delete" => keysym::DELETE,
        "home" => keysym::HOME,
        "end" => keysym::END,
        "pageup" => keysym::PAGE_UP,
        "pagedown" => keysym::PAGE_DOWN,
        "left" => keysym::LEFT,
        "right" => keysym::RIGHT,
        "up" => keysym::UP,
        "down" => keysym::DOWN,
        "period" => b'.' as u32,
        "comma" => b',' as u32,
        "minus" => b'-' as u32,
        "equal" => b'=' as u32,
        "slash" => b'/' as u32,
        "semicolon" => b';' as u32,
        "quote" => b'\'' as u32,
        "bracketleft" => b'[' as u32,
        "bracketright" => b']' as u32,
        "backslash" => b'\\' as u32,
        "backquote" => b'`' as u32,
        _ => return None,
    })
}

fn reserved(key: u32, mods: u32) -> bool {
    // System switching/closing and FreeType's existing delete-learning command.
    (mods & modifier::ALT != 0 && (key == keysym::TAB || key == keysym::F1 + 3 || key == 0x20))
        || (mods == modifier::CTRL && matches!(key, keysym::DELETE | keysym::BACKSPACE))
        || (mods & (modifier::CTRL | modifier::ALT) == modifier::CTRL | modifier::ALT
            && key == keysym::DELETE)
        || (mods == modifier::SHIFT && key == keysym::F1 + 9)
}

/// Normalize persisted/received values, retaining the legacy "off" format.
pub fn normalize_hotkey(raw: &str) -> Option<String> {
    let raw = raw.trim().to_ascii_lowercase();
    if raw.is_empty() || raw == "off" {
        return Some("off".into());
    }
    let chord = Hotkey::parse(&raw)?;
    let mut out = String::new();
    for (name, bit) in [
        ("ctrl+", modifier::CTRL),
        ("alt+", modifier::ALT),
        ("shift+", modifier::SHIFT),
    ] {
        if chord.modifiers & bit != 0 {
            out.push_str(name);
        }
    }
    if (keysym::F1..=keysym::F1 + 11).contains(&chord.keysym) {
        out.push_str(&format!("f{}", chord.keysym - keysym::F1 + 1));
    } else {
        out.push_str(raw.rsplit('+').next()?);
    }
    Some(out)
}

impl Config {
    /// User-facing names match the settings page, including conflict messages.
    pub fn hotkeys(&self) -> [(&str, &str); 8] {
        [
            ("表情面板", &self.hotkey_emoji),
            ("打开工具栏", &self.hotkey_toolbar),
            ("英文候选", &self.hotkey_english),
            ("拆字查字", &self.hotkey_radical),
            ("语音输入", &self.hotkey_voice),
            ("中文 / 英文标点", &self.hotkey_punct),
            ("简体 / 繁体", &self.hotkey_traditional),
            ("切换中文 / 英文", &self.hotkey_mode),
        ]
    }

    pub fn validate_hotkeys(&self) -> Result<(), String> {
        let mut used = Vec::new();
        for (name, raw) in self.hotkeys() {
            let value =
                normalize_hotkey(raw).ok_or_else(|| format!("{name}的快捷键无效或已保留"))?;
            if value == "off" {
                continue;
            }
            if let Some((_, previous)) = used.iter().find(|(key, _)| key == &value) {
                return Err(format!("{name}与{previous}使用了相同的快捷键"));
            }
            used.push((value, name));
        }
        Ok(())
    }
}
