//! 连服务进程的管道客户端。每个文本服务（每个线程）一条连接。
//!
//! 每次请求最多等 [`TIMEOUT_MS`]：服务进程没应答就断开，这个键交还给应用，不让应用卡住。
//! 连不上时按 `HKLM\SOFTWARE\FreeType\ServerPath` 拉起服务进程（隔 [`SPAWN_INTERVAL_MS`] 才再试）。
//! 连接断了（服务进程重启过）时马上重连、把这条请求再发一次，不让这个键漏给应用。
//! 出错都记进 `tsf.log`（见 [`crate::log`]）。

use std::ffi::c_void;

use freetype_protocol::{decode, encode, pipe_name, Request, Response};
use windows::core::{HSTRING, PWSTR};
use windows::Win32::Foundation::{
    CloseHandle, GetLastError, LocalFree, ERROR_IO_PENDING, ERROR_PIPE_BUSY, GENERIC_READ,
    GENERIC_WRITE, HANDLE, HLOCAL, WAIT_OBJECT_0,
};
use windows::Win32::Security::Authorization::ConvertSidToStringSidW;
use windows::Win32::Security::{GetTokenInformation, TokenUser, TOKEN_QUERY, TOKEN_USER};
use windows::Win32::Storage::FileSystem::{
    CreateFileW, ReadFile, WriteFile, FILE_FLAG_OVERLAPPED, FILE_SHARE_NONE, OPEN_EXISTING,
};
use windows::Win32::System::Pipes::WaitNamedPipeW;
use windows::Win32::System::Registry::{
    RegGetValueW, HKEY_LOCAL_MACHINE, RRF_RT_REG_SZ, RRF_SUBKEY_WOW6464KEY,
};
use windows::Win32::System::Threading::{
    CreateEventW, GetCurrentProcess, OpenProcessToken, WaitForSingleObject,
};
use windows::Win32::System::IO::{CancelIoEx, GetOverlappedResult, OVERLAPPED};

/// 一次请求最多等多久。
const TIMEOUT_MS: u32 = 1500;
/// 两次拉起服务进程至少隔多久。
const SPAWN_INTERVAL_MS: u64 = 10_000;

struct Connection {
    pipe: HANDLE,
    event: HANDLE,
    buf: Vec<u8>,
}

impl Drop for Connection {
    fn drop(&mut self) {
        unsafe {
            let _ = CloseHandle(self.pipe);
            let _ = CloseHandle(self.event);
        }
    }
}

pub struct Client {
    #[cfg(test)]
    test_host: Option<freetype_server::host::Host>,
    name: Option<String>,
    connection: Option<Connection>,
    last_spawn: Option<u64>,
    session: bool,
    legacy_input: bool,
    timeout_ms: u32,
}

fn now_ms() -> u64 {
    unsafe { windows::Win32::System::SystemInformation::GetTickCount64() }
}

fn current_user_sid() -> Option<String> {
    unsafe {
        let mut token = HANDLE::default();
        OpenProcessToken(GetCurrentProcess(), TOKEN_QUERY, &mut token).ok()?;
        let mut len = 0u32;
        let _ = GetTokenInformation(token, TokenUser, None, 0, &mut len);
        let mut buf = vec![0u8; len as usize];
        let ok = GetTokenInformation(
            token,
            TokenUser,
            Some(buf.as_mut_ptr() as *mut c_void),
            len,
            &mut len,
        );
        let _ = CloseHandle(token);
        ok.ok()?;
        let user = &*(buf.as_ptr() as *const TOKEN_USER);
        let mut text = PWSTR::null();
        ConvertSidToStringSidW(user.User.Sid, &mut text).ok()?;
        let sid = text.to_string().ok();
        let _ = LocalFree(Some(HLOCAL(text.0 as *mut c_void)));
        sid
    }
}

/// 服务进程的位置（注册时写的）。
fn server_path() -> Option<String> {
    unsafe {
        let mut buf = vec![0u16; 1024];
        let mut size = (buf.len() * 2) as u32;
        let status = RegGetValueW(
            HKEY_LOCAL_MACHINE,
            &HSTRING::from(r"SOFTWARE\FreeType"),
            &HSTRING::from("ServerPath"),
            RRF_RT_REG_SZ | RRF_SUBKEY_WOW6464KEY,
            None,
            Some(buf.as_mut_ptr() as *mut c_void),
            Some(&mut size),
        );
        if status.is_err() {
            return None;
        }
        let len = (size as usize / 2).saturating_sub(1);
        Some(String::from_utf16_lossy(&buf[..len.min(buf.len())]))
    }
}

/// FreeType 还装着没有（卸载时注册表里服务进程的位置会删掉）。
pub(crate) fn installed() -> bool {
    server_path().is_some()
}

/// 一次请求为什么没成。
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Fail {
    /// 服务进程没在规定时间里应答（忙、卡住）。
    Timeout,
    /// 连接断了（服务进程退出、重启）。
    Broken,
}

/// 等一个重叠操作完成；超时就取消。返回传输的字节数。
fn finish(
    conn: &Connection,
    overlapped: &mut OVERLAPPED,
    started: windows::core::Result<()>,
    deadline: u64,
) -> Result<u32, Fail> {
    unsafe {
        if let Err(e) = started {
            if e.code() != ERROR_IO_PENDING.to_hresult() {
                return Err(Fail::Broken);
            }
            let remaining = deadline.saturating_sub(now_ms()).min(u32::MAX as u64) as u32;
            if WaitForSingleObject(conn.event, remaining) != WAIT_OBJECT_0 {
                let _ = CancelIoEx(conn.pipe, Some(overlapped));
                let mut n = 0;
                let _ = GetOverlappedResult(conn.pipe, overlapped, &mut n, true);
                return Err(Fail::Timeout);
            }
        }
        let mut n = 0u32;
        GetOverlappedResult(conn.pipe, overlapped, &mut n, false).map_err(|_| Fail::Broken)?;
        Ok(n)
    }
}

impl Connection {
    fn open(name: &str, deadline: u64) -> Result<Self, windows::core::Error> {
        let name = HSTRING::from(name);
        unsafe {
            let mut attempt = CreateFileW(
                &name,
                (GENERIC_READ | GENERIC_WRITE).0,
                FILE_SHARE_NONE,
                None,
                OPEN_EXISTING,
                FILE_FLAG_OVERLAPPED,
                None,
            );
            if attempt.is_err() && GetLastError() == ERROR_PIPE_BUSY {
                let remaining = deadline.saturating_sub(now_ms()).min(200) as u32;
                // WaitNamedPipe 的 0 表示服务端默认时限，并非不等待。
                if remaining > 0 {
                    let _ = WaitNamedPipeW(&name, remaining);
                }
                attempt = CreateFileW(
                    &name,
                    (GENERIC_READ | GENERIC_WRITE).0,
                    FILE_SHARE_NONE,
                    None,
                    OPEN_EXISTING,
                    FILE_FLAG_OVERLAPPED,
                    None,
                );
            }
            let pipe = attempt?;
            let event = match CreateEventW(None, true, false, None) {
                Ok(event) => event,
                Err(e) => {
                    let _ = CloseHandle(pipe);
                    return Err(e);
                }
            };
            Ok(Self {
                pipe,
                event,
                buf: Vec::new(),
            })
        }
    }

    fn write(&self, mut data: &[u8], deadline: u64) -> Result<(), Fail> {
        while !data.is_empty() {
            if now_ms() >= deadline {
                return Err(Fail::Timeout);
            }
            let mut overlapped = OVERLAPPED {
                hEvent: self.event,
                ..Default::default()
            };
            let started = unsafe { WriteFile(self.pipe, Some(data), None, Some(&mut overlapped)) };
            let n = finish(self, &mut overlapped, started, deadline)?;
            if n == 0 {
                return Err(Fail::Broken);
            }
            data = &data[n as usize..];
        }
        Ok(())
    }

    fn read_line(&mut self, deadline: u64) -> Result<Vec<u8>, Fail> {
        loop {
            if let Some(pos) = self.buf.iter().position(|&b| b == b'\n') {
                let line = self.buf[..pos].to_vec();
                self.buf.drain(..=pos);
                return Ok(line);
            }
            if now_ms() >= deadline {
                return Err(Fail::Timeout);
            }
            let mut chunk = [0u8; 8192];
            let mut overlapped = OVERLAPPED {
                hEvent: self.event,
                ..Default::default()
            };
            let started =
                unsafe { ReadFile(self.pipe, Some(&mut chunk), None, Some(&mut overlapped)) };
            let n = finish(self, &mut overlapped, started, deadline)?;
            if n == 0 {
                return Err(Fail::Broken);
            }
            self.buf.extend_from_slice(&chunk[..n as usize]);
        }
    }

    fn call(&mut self, request: &Request, deadline: u64) -> Result<Response, Fail> {
        self.write(&encode(request), deadline)?;
        let line = self.read_line(deadline)?;
        decode(&line).map_err(|_| Fail::Broken)
    }
}

impl Client {
    pub fn new() -> Self {
        Self {
            #[cfg(test)]
            test_host: None,
            name: current_user_sid().map(|sid| pipe_name(&sid)),
            connection: None,
            last_spawn: None,
            session: true,
            legacy_input: false,
            timeout_ms: TIMEOUT_MS,
        }
    }

    pub fn for_legacy_input() -> Self {
        Self {
            legacy_input: true,
            ..Self::new()
        }
    }

    /// 图标监视不创建输入会话、不启动服务；较短的超时不会沿用按键的 1.5 秒等待。
    pub fn for_brand_icon() -> Self {
        Self {
            session: false,
            timeout_ms: 200,
            ..Self::new()
        }
    }

    fn spawn_server(&mut self) {
        let now = now_ms();
        if self
            .last_spawn
            .is_some_and(|at| now.saturating_sub(at) < SPAWN_INTERVAL_MS)
        {
            return;
        }
        self.last_spawn = Some(now);
        let Some(path) = server_path() else {
            return;
        };
        use std::os::windows::process::CommandExt;
        const DETACHED_PROCESS: u32 = 0x0000_0008;
        const CREATE_BREAKAWAY_FROM_JOB: u32 = 0x0100_0000;
        let mut command = std::process::Command::new(&path);
        if command
            .creation_flags(DETACHED_PROCESS | CREATE_BREAKAWAY_FROM_JOB)
            .spawn()
            .is_err()
        {
            let _ = std::process::Command::new(&path)
                .creation_flags(DETACHED_PROCESS)
                .spawn();
        }
    }

    fn ensure(&mut self, deadline: u64) -> bool {
        if self.connection.is_some() {
            return true;
        }
        let Some(name) = self.name.clone() else {
            #[cfg(not(test))]
            crate::log::write("读不到当前用户", "管道名无法确定");
            return false;
        };
        match Connection::open(&name, deadline) {
            Ok(mut conn) => {
                let hello = conn.call(
                    &Request::Hello {
                        session: self.session,
                        app: crate::log::app_name(),
                    },
                    deadline,
                );
                match hello {
                    Ok(r) if r.ok => {
                        if self.legacy_input {
                            match conn.call(&Request::LegacyInput, deadline) {
                                Ok(response) if response.ok => {}
                                other => {
                                    crate::log::write("兼容输入握手失败", &format!("{other:?}"));
                                    return false;
                                }
                            }
                        }
                        self.connection = Some(conn);
                        true
                    }
                    other => {
                        crate::log::write(
                            "连接服务进程失败",
                            &format!("hello 没有成功：{other:?}"),
                        );
                        false
                    }
                }
            }
            Err(e) => {
                crate::log::write("连不上服务进程", &format!("{e}；尝试启动服务进程"));
                if self.session {
                    self.spawn_server();
                }
                false
            }
        }
    }

    /// 发一条请求。连不上、超时、出错都返回 None（调用方把键交还给应用）。
    pub fn call(&mut self, request: &Request) -> Option<Response> {
        #[cfg(test)]
        if let Some(host) = &mut self.test_host {
            return Some(host.handle(1, request.clone()));
        }
        // 连接、握手、重连和分块应答共用一次期限，不能每个 I/O 都重新等 1.5 秒。
        let deadline = now_ms() + u64::from(self.timeout_ms);
        for attempt in 0..2 {
            if now_ms() >= deadline || !self.ensure(deadline) {
                return None;
            }
            let result = self.connection.as_mut()?.call(request, deadline);
            match result {
                Ok(response) => {
                    if !response.ok {
                        crate::log::write("服务进程报错", response.error.as_deref().unwrap_or(""));
                        return None;
                    }
                    return Some(response);
                }
                Err(fail) => {
                    // 连接坏了：丢掉（服务进程那边的会话也随之丢掉）
                    self.connection = None;
                    if fail == Fail::Timeout {
                        crate::log::write(
                            "服务进程没有应答",
                            &format!("{} ms 内没有应答", self.timeout_ms),
                        );
                        return None;
                    }
                    if attempt == 0 {
                        // 服务进程可能刚重启过：重连再发一次
                        continue;
                    }
                    crate::log::write("连接断开", "重连后仍然失败，这个键交给应用");
                }
            }
        }
        None
    }

    pub fn disconnect(&mut self) {
        self.connection = None;
    }

    #[cfg(test)]
    // Stand in for a disconnected server without contacting the active user session.
    pub(crate) fn without_server() -> Self {
        Self {
            name: None,
            ..Self::new()
        }
    }

    /// Exercise the real input engine and TSF callbacks without the user's server or data.
    #[cfg(test)]
    pub(crate) fn with_test_host(host: freetype_server::host::Host) -> Self {
        Self {
            test_host: Some(host),
            ..Self::without_server()
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use windows::Win32::Foundation::ERROR_PIPE_CONNECTED;
    use windows::Win32::Storage::FileSystem::PIPE_ACCESS_DUPLEX;
    use windows::Win32::System::Pipes::{
        ConnectNamedPipe, CreateNamedPipeW, PIPE_TYPE_BYTE, PIPE_WAIT,
    };

    #[test]
    fn partial_replies_share_one_request_deadline() {
        let name = format!(
            r"\\.\pipe\FreeType-deadline-{}-{}",
            std::process::id(),
            std::time::SystemTime::now()
                .duration_since(std::time::UNIX_EPOCH)
                .unwrap()
                .as_nanos()
        );
        let handle = unsafe {
            CreateNamedPipeW(
                &HSTRING::from(&name),
                PIPE_ACCESS_DUPLEX,
                PIPE_TYPE_BYTE | PIPE_WAIT,
                1,
                4096,
                4096,
                0,
                None,
            )
        };
        assert!(!handle.is_invalid());
        let raw = handle.0 as usize;
        let worker = std::thread::spawn(move || unsafe {
            let handle = HANDLE(raw as *mut c_void);
            let connected = ConnectNamedPipe(handle, None);
            assert!(
                connected.is_ok()
                    || connected.unwrap_err().code() == ERROR_PIPE_CONNECTED.to_hresult()
            );
            let mut request = [0; 512];
            let mut read = 0;
            ReadFile(handle, Some(&mut request), Some(&mut read), None).unwrap();
            for part in ["{", "\"ok\"", ":", "true", "}", "\n"] {
                std::thread::sleep(std::time::Duration::from_millis(40));
                let mut written = 0;
                if WriteFile(handle, Some(part.as_bytes()), Some(&mut written), None).is_err() {
                    break;
                }
            }
            let _ = CloseHandle(handle);
        });
        // 连接本身不在这次检查范围内；繁忙的测试机上连接可能超过 100 毫秒。
        let mut connection = Connection::open(&name, now_ms() + 5_000).unwrap();
        let deadline = now_ms() + 100;
        let response = connection.call(&Request::Status, deadline);
        drop(connection);
        worker.join().unwrap();
        assert!(
            matches!(response, Err(Fail::Timeout)),
            "partial replies reset the deadline: {response:?}"
        );
    }
}
