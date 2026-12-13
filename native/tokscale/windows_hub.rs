//! Windows Antigravity hubs publish their own local RPC endpoint in daemon/hub_*.json.
use super::{
    extract_flag_value, home_dir, probe_https_heartbeat, remember_rpc_transport,
    run_command_required, AntigravityConnection, RpcTransport,
};
use anyhow::Result;
use serde::Deserialize;
use serde_json::Value;
use std::{fs, path::Path};

// Match a superset of the WMI name filter. Process names only tell us when
// discovery can be skipped, never which server to trust.
fn candidate_name(name: &str) -> bool {
    let name = name.to_ascii_lowercase();
    name == "agy.exe" || name.starts_with("language") || name.starts_with("antigravity")
}

pub(super) fn has_candidate_process() -> std::io::Result<bool> {
    use std::os::windows::io::{AsRawHandle, FromRawHandle, OwnedHandle};
    use windows_sys::Win32::Foundation::{ERROR_NO_MORE_FILES, INVALID_HANDLE_VALUE};
    use windows_sys::Win32::System::Diagnostics::ToolHelp::{
        CreateToolhelp32Snapshot, Process32FirstW, Process32NextW, PROCESSENTRY32W,
        TH32CS_SNAPPROCESS,
    };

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
                return Ok(true);
            }
            found = Process32NextW(snapshot.as_raw_handle(), &mut entry);
        }
        let err = std::io::Error::last_os_error();
        if err.raw_os_error() == Some(ERROR_NO_MORE_FILES as i32) {
            Ok(false)
        } else {
            Err(err)
        }
    }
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
    fn owns_endpoint(&self, netstat: &str) -> bool {
        let endpoint = format!("127.0.0.1:{}", self.https_port);
        let pid = self.pid.to_string();
        netstat.lines().any(|line| {
            let mut fields = line.split_whitespace();
            fields.next() == Some("TCP")
                && fields.next() == Some(&endpoint)
                && fields.nth(1) == Some("LISTENING")
                && fields.next() == Some(&pid)
        })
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
    let listeners = run_command_required("netstat", &["-ano", "-p", "TCP"])?;
    let mut connections = Vec::new();
    for hub in hubs {
        let pid = hub.pid;
        let port = hub.https_port;
        if hub.owns_endpoint(&listeners) && probe_https_heartbeat(port, &hub.csrf_token) {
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
    use super::super::{run_windows_powershell, windows_processes};
    use super::*;
    use serde_json::json;

    #[test]
    fn process_snapshot_covers_all_wmi_candidate_families() {
        assert!(candidate_name("AGY.exe"));
        assert!(candidate_name("Antigravity IDE.exe"));
        assert!(candidate_name("language_server_windows_x64.exe"));
        assert!(!candidate_name("tokscale.exe"));
        has_candidate_process().unwrap();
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
    fn powershell_json_round_trips_japanese_process_arguments() {
        let output =
            run_windows_powershell(r#"@{ CommandLine = '表示' } | ConvertTo-Json -Compress"#)
                .unwrap();
        assert_eq!(
            windows_processes(&output).unwrap()[0]["CommandLine"],
            "表示"
        );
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
        assert!(hub.owns_endpoint("  TCP    127.0.0.1:4568    0.0.0.0:0    LISTENING    1234\r\n"));
        assert!(!hub.owns_endpoint(
            "TCP 127.0.0.1:4568 0.0.0.0:0 LISTENING 5678\n\
             TCP 127.0.0.1:4567 0.0.0.0:0 LISTENING 1234\n\
             TCP 0.0.0.0:4568 0.0.0.0:0 LISTENING 1234\n\
             TCP 127.0.0.1:4568 127.0.0.1:8900 ESTABLISHED 1234"
        ));
    }
}
