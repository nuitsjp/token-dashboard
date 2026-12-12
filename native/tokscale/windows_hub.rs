//! Windows Antigravity hubs publish their own local RPC endpoint in daemon/hub_*.json.
use super::{
    extract_flag_value, home_dir, probe_https_heartbeat, remember_rpc_transport,
    run_command_required, AntigravityConnection, RpcTransport,
};
use anyhow::Result;
use serde::Deserialize;
use serde_json::Value;
use std::{fs, path::Path};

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
