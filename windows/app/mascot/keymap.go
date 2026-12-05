package mascot

// CodeForWindows maps a Windows VK + scan code + E0 extended flag to a DOM KeyboardEvent.code.
// Matches 7paws's keymap.rs 1:1 so every 65%, 98%, and 104-key visual cap animates accurately.
func CodeForWindows(vk, scan uint32, extended bool) string {
	if vk == 0x13 {
		return "Pause"
	}
	switch scan {
	case 0x01:
		return "Escape"
	case 0x02:
		return "Digit1"
	case 0x03:
		return "Digit2"
	case 0x04:
		return "Digit3"
	case 0x05:
		return "Digit4"
	case 0x06:
		return "Digit5"
	case 0x07:
		return "Digit6"
	case 0x08:
		return "Digit7"
	case 0x09:
		return "Digit8"
	case 0x0A:
		return "Digit9"
	case 0x0B:
		return "Digit0"
	case 0x0C:
		return "Minus"
	case 0x0D:
		return "Equal"
	case 0x0E:
		return "Backspace"
	case 0x0F:
		return "Tab"
	case 0x10:
		return "KeyQ"
	case 0x11:
		return "KeyW"
	case 0x12:
		return "KeyE"
	case 0x13:
		return "KeyR"
	case 0x14:
		return "KeyT"
	case 0x15:
		return "KeyY"
	case 0x16:
		return "KeyU"
	case 0x17:
		return "KeyI"
	case 0x18:
		return "KeyO"
	case 0x19:
		return "KeyP"
	case 0x1A:
		return "BracketLeft"
	case 0x1B:
		return "BracketRight"
	case 0x1C:
		if extended {
			return "NumpadEnter"
		}
		return "Enter"
	case 0x1D:
		if extended {
			return "ControlRight"
		}
		return "ControlLeft"
	case 0x1E:
		return "KeyA"
	case 0x1F:
		return "KeyS"
	case 0x20:
		return "KeyD"
	case 0x21:
		return "KeyF"
	case 0x22:
		return "KeyG"
	case 0x23:
		return "KeyH"
	case 0x24:
		return "KeyJ"
	case 0x25:
		return "KeyK"
	case 0x26:
		return "KeyL"
	case 0x27:
		return "Semicolon"
	case 0x28:
		return "Quote"
	case 0x29:
		return "Backquote"
	case 0x2A:
		return "ShiftLeft"
	case 0x2B:
		return "Backslash"
	case 0x2C:
		return "KeyZ"
	case 0x2D:
		return "KeyX"
	case 0x2E:
		return "KeyC"
	case 0x2F:
		return "KeyV"
	case 0x30:
		return "KeyB"
	case 0x31:
		return "KeyN"
	case 0x32:
		return "KeyM"
	case 0x33:
		return "Comma"
	case 0x34:
		return "Period"
	case 0x35:
		if extended {
			return "NumpadDivide"
		}
		return "Slash"
	case 0x36:
		return "ShiftRight"
	case 0x37:
		if extended {
			return "PrintScreen"
		}
		return "NumpadMultiply"
	case 0x38:
		if extended {
			return "AltRight"
		}
		return "AltLeft"
	case 0x39:
		return "Space"
	case 0x3A:
		return "CapsLock"
	case 0x3B:
		return "F1"
	case 0x3C:
		return "F2"
	case 0x3D:
		return "F3"
	case 0x3E:
		return "F4"
	case 0x3F:
		return "F5"
	case 0x40:
		return "F6"
	case 0x41:
		return "F7"
	case 0x42:
		return "F8"
	case 0x43:
		return "F9"
	case 0x44:
		return "F10"
	case 0x45:
		return "NumLock"
	case 0x46:
		return "ScrollLock"
	case 0x47:
		if extended {
			return "Home"
		}
		return "Numpad7"
	case 0x48:
		if extended {
			return "ArrowUp"
		}
		return "Numpad8"
	case 0x49:
		if extended {
			return "PageUp"
		}
		return "Numpad9"
	case 0x4A:
		return "NumpadSubtract"
	case 0x4B:
		if extended {
			return "ArrowLeft"
		}
		return "Numpad4"
	case 0x4C:
		return "Numpad5"
	case 0x4D:
		if extended {
			return "ArrowRight"
		}
		return "Numpad6"
	case 0x4E:
		return "NumpadAdd"
	case 0x4F:
		if extended {
			return "End"
		}
		return "Numpad1"
	case 0x50:
		if extended {
			return "ArrowDown"
		}
		return "Numpad2"
	case 0x51:
		if extended {
			return "PageDown"
		}
		return "Numpad3"
	case 0x52:
		if extended {
			return "Insert"
		}
		return "Numpad0"
	case 0x53:
		if extended {
			return "Delete"
		}
		return "NumpadDecimal"
	case 0x57:
		return "F11"
	case 0x58:
		return "F12"
	case 0x5B:
		return "MetaLeft"
	case 0x5C:
		return "MetaRight"
	case 0x5D:
		return "ContextMenu"
	default:
		return vkFallback(vk)
	}
}

func vkFallback(vk uint32) string {
	switch vk {
	case 0x08:
		return "Backspace"
	case 0x09:
		return "Tab"
	case 0x0D:
		return "Enter"
	case 0x10, 0xA0:
		return "ShiftLeft"
	case 0xA1:
		return "ShiftRight"
	case 0x11, 0xA2:
		return "ControlLeft"
	case 0xA3:
		return "ControlRight"
	case 0x12, 0xA4:
		return "AltLeft"
	case 0xA5:
		return "AltRight"
	case 0x1B:
		return "Escape"
	case 0x20:
		return "Space"
	case 0x25:
		return "ArrowLeft"
	case 0x26:
		return "ArrowUp"
	case 0x27:
		return "ArrowRight"
	case 0x28:
		return "ArrowDown"
	case 0x2C:
		return "PrintScreen"
	case 0x2E:
		return "Delete"
	case 0x30:
		return "Digit0"
	case 0x31:
		return "Digit1"
	case 0x32:
		return "Digit2"
	case 0x33:
		return "Digit3"
	case 0x34:
		return "Digit4"
	case 0x35:
		return "Digit5"
	case 0x36:
		return "Digit6"
	case 0x37:
		return "Digit7"
	case 0x38:
		return "Digit8"
	case 0x39:
		return "Digit9"
	case 0x41:
		return "KeyA"
	case 0x42:
		return "KeyB"
	case 0x43:
		return "KeyC"
	case 0x44:
		return "KeyD"
	case 0x45:
		return "KeyE"
	case 0x46:
		return "KeyF"
	case 0x47:
		return "KeyG"
	case 0x48:
		return "KeyH"
	case 0x49:
		return "KeyI"
	case 0x4A:
		return "KeyJ"
	case 0x4B:
		return "KeyK"
	case 0x4C:
		return "KeyL"
	case 0x4D:
		return "KeyM"
	case 0x4E:
		return "KeyN"
	case 0x4F:
		return "KeyO"
	case 0x50:
		return "KeyP"
	case 0x51:
		return "KeyQ"
	case 0x52:
		return "KeyR"
	case 0x53:
		return "KeyS"
	case 0x54:
		return "KeyT"
	case 0x55:
		return "KeyU"
	case 0x56:
		return "KeyV"
	case 0x57:
		return "KeyW"
	case 0x58:
		return "KeyX"
	case 0x59:
		return "KeyY"
	case 0x5A:
		return "KeyZ"
	case 0x5B:
		return "MetaLeft"
	case 0x5C:
		return "MetaRight"
	case 0x5D:
		return "ContextMenu"
	case 0x70:
		return "F1"
	case 0x71:
		return "F2"
	case 0x72:
		return "F3"
	case 0x73:
		return "F4"
	case 0x74:
		return "F5"
	case 0x75:
		return "F6"
	case 0x76:
		return "F7"
	case 0x77:
		return "F8"
	case 0x78:
		return "F9"
	case 0x79:
		return "F10"
	case 0x7A:
		return "F11"
	case 0x7B:
		return "F12"
	case 0x90:
		return "NumLock"
	default:
		return "Unidentified"
	}
}

// IsLeftHand reports whether a DOM key code belongs to the left paw in privacy mode.
func IsLeftHand(code string) bool {
	switch code {
	case "Escape", "F1", "F2", "F3", "F4", "F5",
		"Backquote", "Digit1", "Digit2", "Digit3", "Digit4", "Digit5",
		"Tab", "KeyQ", "KeyW", "KeyE", "KeyR", "KeyT",
		"CapsLock", "KeyA", "KeyS", "KeyD", "KeyF", "KeyG",
		"ShiftLeft", "KeyZ", "KeyX", "KeyC", "KeyV", "KeyB",
		"ControlLeft", "AltLeft", "MetaLeft":
		return true
	default:
		return false
	}
}
