//go:build unix

package agentconfig

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadRejectsWorldReadableTokenFileOnUnix(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "agent.json")
	content := `{
  "hubId": "home-ubuntu",
  "dataDir": "` + filepath.Join(dir, "data") + `",
  "hub": {
    "enabled": true,
    "listen": "127.0.0.1:17321",
    "ingestToken": "tok-a",
    "readToken": "tok-b"
  }
}`
	if err := os.WriteFile(cfgPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(cfgPath); err == nil {
		t.Fatalf("expected 0644 token config file to be rejected on Unix")
	}
	if _, err := LoadHubTarget(cfgPath); err == nil {
		t.Fatal("status accepted a world-readable token file")
	}
	if err := os.Chmod(cfgPath, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(cfgPath); err != nil {
		t.Fatalf("expected 0600 token config file to succeed on Unix: %v", err)
	}
}

func TestLoadRejectsWorldReadableUpstreamTokenFileOnUnix(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "agent.json")
	content := `{
  "hubId": "work-hub",
  "dataDir": "` + filepath.Join(dir, "data") + `",
  "hub": {
    "enabled": true,
    "listen": "127.0.0.1:17322"
  },
  "upstream": {
    "enabled": true,
    "url": "http://127.0.0.1:17321",
    "ingestToken": "up-secret"
  }
}`
	t.Setenv(EnvIngestToken, "in-tok")
	t.Setenv(EnvReadToken, "read-tok")
	if err := os.WriteFile(cfgPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(cfgPath); err == nil {
		t.Fatalf("expected 0644 upstream token config file to be rejected on Unix")
	}
	if err := os.Chmod(cfgPath, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(cfgPath); err != nil {
		t.Fatalf("expected 0600 upstream token config file to succeed on Unix: %v", err)
	}
}
