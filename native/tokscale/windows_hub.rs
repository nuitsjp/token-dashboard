//! Windows Antigravity hubs publish their own local RPC endpoint in daemon/hub_*.json.
//! Process inspection and loopback listener checks use Win32 APIs directly so
//! Antigravity polling never spawns powershell.exe or netstat.exe.
use super::{
    extract_flag_value, home_dir, probe_https_heartbeat, remember_rpc_transport,
    AntigravityConnection, RpcTransport,
};
use anyhow::Result;
use serde::Deserialize;
use serde_json::{json, Value};
use std::collections::HashSet;
use std::ffi::c_void;
use std::{fs, path::Path};

const PROCESS_QUERY_INFORMATION: u32 = 0x0400;
const PROCESS_QUERY_LIMITED_INFORMATION: u32 = 0x1000;
const PROCESS_VM_READ: u32 = 0x0010;
const AF_INET: u32 = 2;
const TCP_TABLE_OWNER_PID_LISTENER: u32 = 3;
const MIB_TCP_STATE_LISTEN: u32 = 2;
const ERROR_INSUFFICIENT_BUFFER: u32 = 122;

#[repr(C)]
struct ProcessBasicInformation {
    reserved1: usize,
    peb_base_address: usize,
    reserved2: [usize; 2],
    unique_process_id: usize,
    reserved3: usize,
}

#[repr(C)]
struct MibTcpRowOwnerPid {
    state: u32,
    local_addr: u32,
    local_port: u32,
    remote_addr: u32,
    remote_port: u32,
    owning_pid: u32,
}

#[link(name = "kernel32")]
extern "system" {
    fn OpenProcess(dw_desired_access: u32, b_inherit_handle: i32, dw_process_id: u32) -> *mut c_void;
    fn CloseHandle(h_object: *mut c_void) -> i32;
    fn QueryFullProcessImageNameW(
        h_process: *mut c_void,
        dw_flags: u32,
        lp_exe_name: *mut u16,
        lpdw_size: *mut u32,
    ) -> i32;
    fn ReadProcessMemory(
        h_process: *mut c_void,
        lp_base_address: usize,
        lp_buffer: *mut u8,
        n_size: usize,
        lp_number_of_bytes_read: *mut usize,
    ) -> i32;
}

#[link(name = "ntdll")]
extern "system" {
    fn NtQueryInformationProcess(
        process_handle: *mut c_void,
        process_information_class: u32,
        process_information: *mut ProcessBasicInformation,
        process_information_length: u32,
        return_length: *mut u32,
    ) -> i32;
}

#[link(name = "iphlpapi")]
extern "system" {
    fn GetExtendedTcpTable(
        p_tcp_table: *mut u8,
        pdw_size: *mut u32,
        b_order: i32,
        ul_af: u32,
        table_class: u32,
        reserved: u32,
    ) -> u32;
}

struct ProcessHandle(*mut c_void);

impl Drop for ProcessHandle {
    fn drop(&mut self) {
        if !self.0.is_null() {
            unsafe {
                CloseHandle(self.0);
            }
        }
    }
}

// Match a superset of the WMI name filter. Process names only tell us when
// discovery can be skipped, never which server to trust.
fn candidate_name(name: &str) -> bool {
    let name = name.to_ascii_lowercase();
    name == "agy.exe" || name.starts_with("language") || name.starts_with("antigravity")
}

fn read_memory(handle: *mut c_void, address: usize, buf: &mut [u8]) -> bool {
    if address == 0 || buf.is_empty() {
        return false;
    }
    let mut read = 0usize;
    let ok = unsafe {
        ReadProcessMemory(
            handle,
            address,
            buf.as_mut_ptr(),
            buf.len(),
            &mut read as *mut usize,
        )
    };
    ok != 0 && read == buf.len()
}

fn read_executable_path(handle: *mut c_void) -> Option<String> {
    let mut buf = vec![0u16; 1024];
    let mut size = buf.len() as u32;
    let ok = unsafe { QueryFullProcessImageNameW(handle, 0, buf.as_mut_ptr(), &mut size) };
    if ok == 0 || size == 0 {
        return None;
    }
    Some(String::from_utf16_lossy(&buf[..size as usize]))
}

#[cfg(target_pointer_width = "64")]
fn read_command_line(handle: *mut c_void) -> Option<String> {
    let mut pbi = ProcessBasicInformation {
        reserved1: 0,
        peb_base_address: 0,
        reserved2: [0; 2],
        unique_process_id: 0,
        reserved3: 0,
    };
    let mut ret_len = 0u32;
    let status = unsafe {
        NtQueryInformationProcess(
            handle,
            0,
            &mut pbi as *mut ProcessBasicInformation,
            std::mem::size_of::<ProcessBasicInformation>() as u32,
            &mut ret_len as *mut u32,
        )
    };
    if status != 0 || pbi.peb_base_address == 0 {
        return None;
    }
    // 64-bit Windows PEB + 0x20 -> RTL_USER_PROCESS_PARAMETERS*
    let mut ptr_buf = [0u8; 8];
    if !read_memory(handle, pbi.peb_base_address.checked_add(0x20)?, &mut ptr_buf) {
        return None;
    }
    let proc_params = usize::from_ne_bytes(ptr_buf);
    if proc_params == 0 {
        return None;
    }
    // RTL_USER_PROCESS_PARAMETERS + 0x70 -> CommandLine (UNICODE_STRING)
    let mut us_buf = [0u8; 16];
    if !read_memory(handle, proc_params.checked_add(0x70)?, &mut us_buf) {
        return None;
    }
    let len = u16::from_ne_bytes([us_buf[0], us_buf[1]]) as usize;
    let cmd_ptr = usize::from_ne_bytes(us_buf[8..16].try_into().ok()?);
    if len == 0 || len > 32768 || len % 2 != 0 || cmd_ptr == 0 {
        return None;
    }
    let mut raw = vec![0u8; len];
    if !read_memory(handle, cmd_ptr, &mut raw) {
        return None;
    }
    let units: Vec<u16> = raw
        .chunks_exact(2)
        .map(|chunk| u16::from_ne_bytes([chunk[0], chunk[1]]))
        .collect();
    Some(String::from_utf16_lossy(&units))
}

#[cfg(not(target_pointer_width = "64"))]
fn read_command_line(_handle: *mut c_void) -> Option<String> {
    None
}

fn read_process_details(pid: u32) -> Option<(String, String)> {
    let mut raw = unsafe { OpenProcess(PROCESS_QUERY_INFORMATION | PROCESS_VM_READ, 0, pid) };
    if raw.is_null() {
        raw = unsafe { OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, 0, pid) };
    }
    if raw.is_null() {
        return None;
    }
    let handle = ProcessHandle(raw);
    let exe = read_executable_path(handle.0)?;
    let cmd = read_command_line(handle.0).unwrap_or_default();
    Some((exe, cmd))
}

pub(super) fn enumerate_candidate_processes() -> std::io::Result<Vec<Value>> {
    use std::os::windows::io::{AsRawHandle, FromRawHandle, OwnedHandle};
    use windows_sys::Win32::Foundation::{ERROR_NO_MORE_FILES, INVALID_HANDLE_VALUE};
    use windows_sys::Win32::System::Diagnostics::ToolHelp::{
        CreateToolhelp32Snapshot, Process32FirstW, Process32NextW, PROCESSENTRY32W,
        TH32CS_SNAPPROCESS,
    };

    let mut matches: Vec<(u32, u32)> = Vec::new();
    // SAFETY: Take ownership of the valid snapshot exactly once. The entry
    // stays writable and its size is set for both enumeration calls.
    unsafe {
        let raw = CreateToolhelp32Snapshot(TH32CS_SNAPPROCESS, 0);
        if raw == INVALID_HANDLE_VALUE {
            return Err(std::io::Error::last_os_error());
        }
        let snapshot = OwnedHandle::from_raw_handle(raw);
        let mut entry: PROCESSENTRY32W = std::mem::zeroed();
        entry.dwSize = std::mem::size_of_val(&entry) as u32;
        let mut found = Process32FirstW(snapshot.as_raw_handle(), &mut entry);
        while found != 0 {
            let name = entry.szExeFile.split(|&c| c == 0).next().unwrap();
            if candidate_name(&String::from_utf16_lossy(name)) {
                matches.push((entry.th32ProcessID, entry.th32ParentProcessID));
            }
            found = Process32NextW(snapshot.as_raw_handle(), &mut entry);
        }
        let err = std::io::Error::last_os_error();
        if err.raw_os_error() != Some(ERROR_NO_MORE_FILES as i32) {
            return Err(err);
        }
    }

    let mut items = Vec::with_capacity(matches.len());
    for (pid, ppid) in matches {
        if let Some((exe, cmd)) = read_process_details(pid) {
            items.push(json!({
                "ProcessId": pid,
                "ParentProcessId": ppid,
                "ExecutablePath": exe,
                "CommandLine": cmd,
            }));
        }
    }
    Ok(items)
}

pub(super) fn tcp_loopback_listeners() -> std::io::Result<HashSet<(u32, u16)>> {
    let mut size = 0u32;
    let first = unsafe {
        GetExtendedTcpTable(
            std::ptr::null_mut(),
            &mut size as *mut u32,
            0,
            AF_INET,
            TCP_TABLE_OWNER_PID_LISTENER,
            0,
        )
    };
    if first != ERROR_INSUFFICIENT_BUFFER && first != 0 {
        return Err(std::io::Error::from_raw_os_error(first as i32));
    }
    if size < 4 {
        return Ok(HashSet::new());
    }
    let mut buf = vec![0u8; size as usize];
    for _ in 0..4 {
        let rc = unsafe {
            GetExtendedTcpTable(
                buf.as_mut_ptr(),
                &mut size as *mut u32,
                0,
                AF_INET,
                TCP_TABLE_OWNER_PID_LISTENER,
                0,
            )
        };
        if rc == 0 {
            let count = u32::from_ne_bytes(buf[0..4].try_into().unwrap()) as usize;
            let row_size = std::mem::size_of::<MibTcpRowOwnerPid>();
            let max_rows = (buf.len().saturating_sub(4)) / row_size;
            let rows = count.min(max_rows);
            let loopback = u32::from_ne_bytes([127, 0, 0, 1]);
            let mut out = HashSet::with_capacity(rows);
            for i in 0..rows {
                let ptr = unsafe { buf.as_ptr().add(4 + i * row_size) as *const MibTcpRowOwnerPid };
                let row = unsafe { std::ptr::read_unaligned(ptr) };
                if row.state == MIB_TCP_STATE_LISTEN && row.local_addr == loopback {
                    let port = u16::from_be((row.local_port & 0xFFFF) as u16);
                    out.insert((row.owning_pid, port));
                }
            }
            return Ok(out);
        }
        if rc != ERROR_INSUFFICIENT_BUFFER {
            return Err(std::io::Error::from_raw_os_error(rc as i32));
        }
        buf.resize(size as usize, 0);
    }
    Ok(HashSet::new())
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct Hub {
    pid: u32,
    http_port: u16,
    https_port: u16,
    csrf_token: String,
}

impl Hub {
    fn matches_process(&self, item: &Value) -> bool {
        if item["ProcessId"].as_u64() != Some(u64::from(self.pid)) {
            return false;
        }
        let Some(path) = item["ExecutablePath"].as_str() else {
            return false;
        };
        let Some(command) = item["CommandLine"].as_str() else {
            return false;
        };
        let exe = Path::new(path)
            .file_name()
            .and_then(|s| s.to_str())
            .unwrap_or_default();
        if exe.eq_ignore_ascii_case("agy.exe") {
            command.split_whitespace().any(|arg| arg == "--hub")
                && extract_flag_value(command, "--hub-port").and_then(|p| p.parse().ok())
                    == Some(self.http_port)
        } else {
            exe.eq_ignore_ascii_case("language_server.exe")
                && extract_flag_value(command, "--subclient_type").as_deref() == Some("hub")
                && extract_flag_value(command, "--app_data_dir").as_deref() == Some("antigravity")
        }
    }

    // Stale registrations can outlive a process and Windows can reuse PIDs and ports.
    // Never try a registration's token on other listeners, even under the same PID.
    fn owns_endpoint_in(&self, listeners: &HashSet<(u32, u16)>) -> bool {
        listeners.contains(&(self.pid, self.https_port))
    }
}

fn registrations(dir: &Path, processes: &[Value]) -> Vec<Hub> {
    let Ok(entries) = fs::read_dir(dir) else {
        return Vec::new();
    };
    entries
        .flatten()
        .filter_map(|entry| {
            let name = entry.file_name();
            let http_port: u16 = name
                .to_str()?
                .strip_prefix("hub_")?
                .strip_suffix(".json")?
                .parse()
                .ok()?;
            if !entry.file_type().ok()?.is_file() || entry.metadata().ok()?.len() > 4096 {
                return None;
            }
            let hub: Hub = serde_json::from_slice(&fs::read(entry.path()).ok()?).ok()?;
            (hub.http_port == http_port
                && http_port != 0
                && hub.https_port != 0
                && hub.csrf_token.len() >= 32
                && hub
                    .csrf_token
                    .chars()
                    .all(|c| c.is_ascii_hexdigit() || c == '-')
                && processes.iter().any(|item| hub.matches_process(item)))
            .then_some(hub)
        })
        .collect()
}

pub(super) fn discover(processes: &[Value]) -> Result<Vec<AntigravityConnection>> {
    let gemini = home_dir()?.join(".gemini");
    let hubs: Vec<_> = ["antigravity", "antigravity-ide"]
        .into_iter()
        .flat_map(|root| registrations(&gemini.join(root).join("daemon"), processes))
        .collect();
    if hubs.is_empty() {
        return Ok(Vec::new());
    }
    let listeners = tcp_loopback_listeners()?;
    let mut connections = Vec::new();
    for hub in hubs {
        let pid = hub.pid;
        let port = hub.https_port;
        if hub.owns_endpoint_in(&listeners) && probe_https_heartbeat(port, &hub.csrf_token) {
            remember_rpc_transport(pid, port, RpcTransport::Https);
            connections.push(AntigravityConnection {
                pid,
                port,
                csrf_token: hub.csrf_token,
                fingerprint: format!("pid:{pid}:port:{port}"),
            });
        }
    }
    Ok(connections)
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;
    use std::net::TcpListener;

    #[test]
    fn process_snapshot_covers_all_wmi_candidate_families() {
        assert!(candidate_name("AGY.exe"));
        assert!(candidate_name("Antigravity IDE.exe"));
        assert!(candidate_name("language_server_windows_x64.exe"));
        assert!(!candidate_name("tokscale.exe"));
        enumerate_candidate_processes().unwrap();
    }

    #[test]
    fn reads_current_process_path_and_command_line_via_win32_peb() {
        let (exe, cmd) = read_process_details(std::process::id()).expect("current process details");
        assert!(!exe.is_empty());
        assert!(!cmd.is_empty());
    }

    #[test]
    fn detects_loopback_tcp_listener_via_iphlpapi() {
        let listener = TcpListener::bind("127.0.0.1:0").expect("bind loopback");
        let port = listener.local_addr().unwrap().port();
        let listeners = tcp_loopback_listeners().expect("tcp table");
        assert!(listeners.contains(&(std::process::id(), port)));
    }

    fn process(exe: &str, args: &str) -> Value {
        json!({
            "ProcessId": 1234,
            "ExecutablePath": format!(r"C:\表示\{exe}"),
            "CommandLine": format!(r#""C:\表示\{exe}" {args}"#),
        })
    }

    fn registration() -> Value {
        json!({
            "pid": 1234, "httpsPort": 4568, "httpPort": 4567,
            "csrfToken": "12345678-1234-1234-1234-123456789abc"
        })
    }

    #[test]
    fn reads_only_the_live_hub_and_uses_its_https_port() {
        let tmp = tempfile::tempdir().unwrap();
        let dir = tmp.path();
        let items = [process(
            "agy.exe",
            "--hub --hub-port=4567 --app_data_dir=antigravity",
        )];
        assert!(registrations(dir, &items).is_empty());
        fs::write(dir.join("hub_4567.json"), registration().to_string()).unwrap();
        fs::write(dir.join("hub_4565.json"), r#"{"pid":"#).unwrap();
        fs::write(dir.join("hub_4566.json"), registration().to_string()).unwrap();
        let mut stale = registration();
        stale["pid"] = json!(5678);
        stale["httpPort"] = json!(4564);
        fs::write(dir.join("hub_4564.json"), stale.to_string()).unwrap();
        let found = registrations(dir, &items);
        assert_eq!(found.len(), 1);
        assert_eq!(found[0].https_port, 4568);
        assert!(registrations(dir, &[]).is_empty());
        let mut invalid = registration();
        invalid["csrfToken"] = json!("invalid");
        fs::write(dir.join("hub_4567.json"), invalid.to_string()).unwrap();
        assert!(registrations(dir, &items).is_empty());
    }

    #[test]
    fn requires_the_matching_ide_or_language_server() {
        let hub: Hub = serde_json::from_value(registration()).unwrap();
        assert!(hub.matches_process(&process("agy.exe", "--hub --hub-port 4567")));
        assert!(hub.matches_process(&process(
            "language_server.exe",
            "--subclient_type hub --app_data_dir antigravity"
        )));
        assert!(!hub.matches_process(&process("agy.exe", "--hub-port 4567")));
        assert!(!hub.matches_process(&process("agy.exe", "--hub --hub-port 9999")));
        assert!(!hub.matches_process(&process("other.exe", "--hub --hub-port 4567")));
        assert!(!hub.matches_process(&process(
            "language_server.exe",
            "--subclient_type hub --app_data_dir other"
        )));
        let mut reused = process("agy.exe", "--hub --hub-port 4567");
        reused["ProcessId"] = json!(8888);
        assert!(!hub.matches_process(&reused));
    }

    #[test]
    fn only_sends_to_the_registered_processes_loopback_tls_listener() {
        let hub: Hub = serde_json::from_value(registration()).unwrap();
        assert!(hub.owns_endpoint_in(&HashSet::from([(1234, 4568)])));
        assert!(!hub.owns_endpoint_in(&HashSet::from([(5678, 4568), (1234, 4567)])));
    }
}
