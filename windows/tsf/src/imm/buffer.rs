//! Windows owns HIMC and HIMCC. Keep the locks short and publish messages only
//! after releasing them, following the traditional IMM32 IME contract.
use super::*;
use std::mem::size_of;

pub(super) struct Context(pub *mut INPUTCONTEXT, HIMC);
impl Context {
    pub fn lock(imc: HIMC) -> Result<Self> {
        let ptr = unsafe { ImmLockIMC(imc) };
        if ptr.is_null() {
            Err(E_FAIL.into())
        } else {
            Ok(Self(ptr, imc))
        }
    }
}
impl Drop for Context {
    fn drop(&mut self) {
        unsafe {
            let _ = ImmUnlockIMC(self.1);
        }
    }
}

pub(super) fn context(imc: HIMC) -> Result<INPUTCONTEXT> {
    let locked = Context::lock(imc)?;
    Ok(unsafe { *locked.0 })
}

pub(super) fn composition(imc: HIMC, frame: &Frame) -> Result<u32> {
    let preedit: Vec<u16> = frame
        .inline_preedit
        .as_deref()
        .unwrap_or(&frame.preedit)
        .encode_utf16()
        .collect();
    let result: Vec<u16> = frame
        .commit
        .as_deref()
        .unwrap_or("")
        .encode_utf16()
        .collect();
    let header = size_of::<COMPOSITIONSTRING>();
    // Clause arrays are DWORD-aligned, strings are UTF-16-aligned. Each offset
    // is relative to COMPOSITIONSTRING, never to the Rust allocation.
    let comp_offset = header + 16;
    let result_offset = comp_offset + (preedit.len() + 1) * 2;
    let attrs_offset = result_offset + (result.len() + 1) * 2;
    let size = attrs_offset + preedit.len();
    let mut bytes = vec![0u8; size];
    let info = COMPOSITIONSTRING {
        dwSize: size as u32,
        dwCompStrOffset: comp_offset as u32,
        dwCompStrLen: preedit.len() as u32,
        dwCompAttrOffset: attrs_offset as u32,
        dwCompAttrLen: preedit.len() as u32,
        dwCompClauseOffset: header as u32,
        dwCompClauseLen: if preedit.is_empty() { 0 } else { 8 },
        dwCursorPos: if frame.inline_preedit.is_some() {
            frame.inline_cursor
        } else {
            frame.preedit_cursor
        }
        .min(preedit.len()) as u32,
        dwResultStrOffset: result_offset as u32,
        dwResultStrLen: result.len() as u32,
        dwResultClauseOffset: (header + 8) as u32,
        dwResultClauseLen: if result.is_empty() { 0 } else { 8 },
        ..Default::default()
    };
    unsafe {
        std::ptr::write_unaligned(bytes.as_mut_ptr().cast::<COMPOSITIONSTRING>(), info);
    }
    bytes[header + 4..header + 8].copy_from_slice(&(preedit.len() as u32).to_le_bytes());
    bytes[header + 12..header + 16].copy_from_slice(&(result.len() as u32).to_le_bytes());
    for (offset, text) in [(comp_offset, &preedit), (result_offset, &result)] {
        for (index, value) in text.iter().enumerate() {
            bytes[offset + index * 2..offset + index * 2 + 2].copy_from_slice(&value.to_le_bytes());
        }
    }
    let locked = Context::lock(imc)?;
    unsafe {
        let context = &mut *locked.0;
        let handle = if context.hCompStr.is_invalid() {
            ImmCreateIMCC(size as u32)
        } else {
            ImmReSizeIMCC(context.hCompStr, size as u32)
        };
        if handle.is_invalid() {
            return Err(E_FAIL.into());
        }
        context.hCompStr = handle;
        let ptr = ImmLockIMCC(handle);
        if ptr.is_null() {
            return Err(E_FAIL.into());
        }
        std::ptr::copy_nonoverlapping(bytes.as_ptr(), ptr.cast::<u8>(), size);
        let _ = ImmUnlockIMCC(handle);
    }
    let mut flags = GCS_COMPSTR.0 | GCS_COMPATTR.0 | GCS_COMPCLAUSE.0 | GCS_CURSORPOS.0;
    if frame.commit.is_some() {
        flags |= GCS_RESULTSTR.0 | GCS_RESULTCLAUSE.0;
    }
    Ok(flags)
}

pub(super) fn send(imc: HIMC, message: u32, wparam: usize, lparam: isize) -> Result<()> {
    {
        let locked = Context::lock(imc)?;
        unsafe {
            let context = &mut *locked.0;
            let count = context.dwNumMsgBuf as usize;
            let bytes = (count + 1)
                .checked_mul(size_of::<TRANSMSG>())
                .and_then(|n| u32::try_from(n).ok())
                .ok_or_else(|| windows::core::Error::from_hresult(E_FAIL))?;
            let handle = if context.hMsgBuf.is_invalid() {
                ImmCreateIMCC(bytes)
            } else {
                ImmReSizeIMCC(context.hMsgBuf, bytes)
            };
            if handle.is_invalid() {
                return Err(E_FAIL.into());
            }
            context.hMsgBuf = handle;
            let ptr = ImmLockIMCC(handle).cast::<TRANSMSG>();
            if ptr.is_null() {
                return Err(E_FAIL.into());
            }
            ptr.add(count).write(TRANSMSG {
                message,
                wParam: WPARAM(wparam),
                lParam: LPARAM(lparam),
            });
            context.dwNumMsgBuf += 1;
            let _ = ImmUnlockIMCC(handle);
        }
    }
    unsafe { ImmGenerateMessage(imc).ok() }
}

/// Publish the same page as the popup for applications which query IMM32.
pub(super) fn candidates(imc: HIMC, frame: &Frame) -> Result<()> {
    let count = frame.candidates.len();
    let list_header = std::mem::offset_of!(CANDIDATELIST, dwOffset) + count * 4;
    let strings: Vec<Vec<u16>> = frame
        .candidates
        .iter()
        .map(|text| text.encode_utf16().chain(Some(0)).collect())
        .collect();
    let list_size = list_header + strings.iter().map(|s| s.len() * 2).sum::<usize>();
    let offset = size_of::<CANDIDATEINFO>();
    let size = offset + list_size.max(size_of::<CANDIDATELIST>());
    let mut bytes = vec![0u8; size];
    let mut info = CANDIDATEINFO {
        dwSize: size as u32,
        dwCount: u32::from(count > 0),
        ..Default::default()
    };
    info.dwOffset[0] = offset as u32;
    let list = CANDIDATELIST {
        dwSize: list_size as u32,
        dwStyle: IME_CAND_READ,
        dwCount: count as u32,
        dwSelection: frame.cursor.unwrap_or(0) as u32,
        dwPageStart: 0,
        dwPageSize: count as u32,
        ..Default::default()
    };
    unsafe {
        std::ptr::write_unaligned(bytes.as_mut_ptr().cast::<CANDIDATEINFO>(), info);
        std::ptr::write_unaligned(bytes.as_mut_ptr().add(offset).cast::<CANDIDATELIST>(), list);
    }
    let mut position = list_header;
    for (index, text) in strings.iter().enumerate() {
        let entry = offset + std::mem::offset_of!(CANDIDATELIST, dwOffset) + index * 4;
        bytes[entry..entry + 4].copy_from_slice(&(position as u32).to_le_bytes());
        for value in text {
            bytes[offset + position..offset + position + 2].copy_from_slice(&value.to_le_bytes());
            position += 2;
        }
    }
    let locked = Context::lock(imc)?;
    unsafe {
        let context = &mut *locked.0;
        let handle = if context.hCandInfo.is_invalid() {
            ImmCreateIMCC(size as u32)
        } else {
            ImmReSizeIMCC(context.hCandInfo, size as u32)
        };
        if handle.is_invalid() {
            return Err(E_FAIL.into());
        }
        context.hCandInfo = handle;
        let ptr = ImmLockIMCC(handle);
        if ptr.is_null() {
            return Err(E_FAIL.into());
        }
        std::ptr::copy_nonoverlapping(bytes.as_ptr(), ptr.cast::<u8>(), size);
        let _ = ImmUnlockIMCC(handle);
    }
    Ok(())
}
