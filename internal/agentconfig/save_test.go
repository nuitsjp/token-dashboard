package agentconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdateRemotePreservesEnvOnlyTokensAndStructure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agent.json")
	raw := `{
  "hubId": "home",
  "nodeId": "home-node",
  "nodeName": "home-ubuntu",
  "dataDir": "./data",
  "allowRemoteConfig": true,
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
	t.Setenv(EnvUpdateToken, "secret-env-admin")

	updated, err := UpdateRemote(path, "home-renamed", false, false)
	if err != nil {
		t.Fatalf("UpdateRemote failed: %v", err)
	}
	if updated.NodeName != "home-renamed" || updated.Collector.Enabled || updated.Collector.ShouldCollectLimits() {
		t.Fatalf("unexpected updated config: %#v", updated)
	}

	afterBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	after := string(afterBytes)
	for _, secret := range []string{"secret-env-ingest", "secret-env-read", "secret-env-admin"} {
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

func TestUpdateRemoteRejectsDisabledAndCollectorOnlyOff(t *testing.T) {
	dir := t.TempDir()
	disabled := filepath.Join(dir, "disabled.json")
	if err := os.WriteFile(disabled, []byte(`{"hubId":"h","dataDir":"./d","hub":{"enabled":true,"listen":"127.0.0.1:1","ingestToken":"i","readToken":"r"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := UpdateRemote(disabled, "x", false, false); err == nil {
		t.Fatal("expected disabled agent to reject remote update")
	}

	collectorOnly := filepath.Join(dir, "collector.json")
	if err := os.WriteFile(collectorOnly, []byte(`{"nodeId":"n","dataDir":"./d","allowRemoteConfig":true,"collector":{"enabled":true},"upstream":{"enabled":true,"url":"http://127.0.0.1:1","ingestToken":"i"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := UpdateRemote(collectorOnly, "n", false, false); err == nil {
		t.Fatal("expected collector-only agent to reject disabling collector")
	}
}
