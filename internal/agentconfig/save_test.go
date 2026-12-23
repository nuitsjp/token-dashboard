package agentconfig

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"token-monitor-turzx/internal/fault"
	"token-monitor-turzx/internal/fleet"
)

func TestUpdateRemotePreservesEnvOnlyTokensAndStructure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agent.json")
	raw := `{
  "hubId": "home",
  "nodeId": "home-node",
  "nodeName": "home-ubuntu",
  "dataDir": "./data",
  "hub": {
    "enabled": true,
    "listen": "127.0.0.1:17321"
  },
  "collector": {
    "enabled": true,
    "collectLimits": true,
    "pollSeconds": 45
  }
}
`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvIngestToken, "secret-env-ingest")
	t.Setenv(EnvReadToken, "secret-env-read")
	t.Setenv(EnvUpstreamIngestToken, "secret-env-upstream")

	updated, err := UpdateRemote(path, fleet.RemoteConfigSave{NodeName: "home-renamed", HubEnabled: true, UpstreamEnabled: true, UpstreamURL: "http://up", UpstreamToken: "ignored-input"})
	if err != nil {
		t.Fatalf("UpdateRemote failed: %v", err)
	}
	if updated.NodeName != "home-renamed" || updated.Collector.Enabled || updated.Collector.ShouldCollectLimits() || updated.Upstream.IngestToken != "secret-env-upstream" {
		t.Fatalf("unexpected updated config: %#v", updated)
	}

	afterBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	after := string(afterBytes)
	for _, secret := range []string{"secret-env-ingest", "secret-env-read", "secret-env-upstream", "ignored-input"} {
		if strings.Contains(after, secret) {
			t.Fatalf("env-supplied token leaked into agent.json: %s", secret)
		}
	}
	if !strings.Contains(after, `"pollSeconds": 45`) {
		t.Fatalf("unrelated field pollSeconds was lost: %s", after)
	}
	if !strings.Contains(after, `"home-renamed"`) {
		t.Fatalf("updated nodeName missing: %s", after)
	}
}

func TestRemoteRolesAndSecretPermissions(t *testing.T) {
	for _, env := range []string{EnvIngestToken, EnvReadToken, EnvUpstreamIngestToken} {
		t.Setenv(env, "")
	}
	path := filepath.Join(t.TempDir(), "agent.json")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"dataDir":"data","collector":{"tokscalePath":"` + filepath.ToSlash(exe) + `"}}`)
	if err := os.WriteFile(path, raw, 0644); err != nil {
		t.Fatal(err)
	}
	req := fleet.RemoteConfigSave{CollectorEnabled: true, HubEnabled: true, HubName: "Home", UpstreamEnabled: true, UpstreamURL: "http://parent", UpstreamToken: "send"}
	cfg, err := UpdateRemote(path, req)
	if err != nil {
		t.Fatal(err)
	}
	uuid := regexp.MustCompile("^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$")
	if !uuid.MatchString(cfg.NodeID) || !uuid.MatchString(cfg.HubID) || cfg.HubName() != "Home" || cfg.Hub.Listen != "0.0.0.0:17321" || cfg.Hub.IngestToken == "" || cfg.Hub.ReadToken == "" {
		t.Fatal("missing generated fields")
	}
	if info, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	again, err := Load(path)
	if err != nil || again.Hub != cfg.Hub || again.Upstream != cfg.Upstream {
		t.Fatal(err)
	}
	req.UpstreamToken = ""
	if _, err := UpdateRemote(path, req); err != nil {
		t.Fatal(err)
	}
	req.UpstreamURL = "http://other"
	if _, err := UpdateRemote(path, req); err == nil {
		t.Fatal("reused token on new origin")
	}
	for _, collect := range []bool{true, false} {
		if _, err := UpdateRemote(path, fleet.RemoteConfigSave{CollectorEnabled: collect}); err != nil {
			t.Fatal(err)
		}
		if c, err := Load(path); err != nil || c.Hub.Enabled || c.Upstream.Enabled || c.Collector.Enabled != collect {
			t.Fatal(err)
		}
	}
}

func TestAgentValidationLeavesFileUntouched(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.json")
	raw := `{"dataDir":"data","collector":{"tokscalePath":"does-not-exist"}}`
	if err := os.WriteFile(path, []byte(raw), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvIngestToken, "env")
	t.Setenv(EnvReadToken, "env")
	_, err := UpdateRemote(path, fleet.RemoteConfigSave{HubEnabled: true, HubListen: "bad", HubIngestToken: "new", HubReadToken: "new", CollectorEnabled: true, UpstreamEnabled: true, UpstreamURL: "http://bad/path"})
	var fe *fault.Error
	if !errors.As(err, &fe) {
		t.Fatal(err)
	}
	for _, key := range []string{"hubListen", "hubIngestToken", "hubReadToken", "collectorEnabled", "upstreamUrl"} {
		if fe.FieldErrors[key] == "" {
			t.Fatal(key)
		}
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != raw {
		t.Fatal("file changed", err)
	}
}
