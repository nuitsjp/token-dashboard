package agentconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadResolvesEnvOverridesAndValidates(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "agent.json")
	content := `{
  "hubId": "home-ubuntu",
  "dataDir": "` + filepath.ToSlash(filepath.Join(dir, "data")) + `",
  "hub": {
    "enabled": true,
    "listen": "127.0.0.1:17321",
    "ingestToken": "file-ingest",
    "readToken": "file-read"
  },
  "collector": {
    "enabled": false
  }
}`
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv(EnvIngestToken, "env-ingest")
	t.Setenv(EnvReadToken, "env-read")

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Hub.IngestToken != "env-ingest" || cfg.Hub.ReadToken != "env-read" {
		t.Fatalf("expected env tokens to take precedence, got %+v", cfg.Hub)
	}
}

func TestLoadRejectsMissingTokensWithoutLeaking(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "agent.json")
	const partialSecret = "only-ingest-secret-xyz"
	content := `{
  "hubId": "home-ubuntu",
  "dataDir": "` + filepath.ToSlash(filepath.Join(dir, "data")) + `",
  "hub": {
    "enabled": true,
    "listen": "127.0.0.1:17321",
    "ingestToken": "` + partialSecret + `"
  }
}`
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvIngestToken, "")
	t.Setenv(EnvReadToken, "")

	_, err := Load(cfgPath)
	if err == nil {
		t.Fatalf("expected error when readToken is missing")
	}
	if strings.Contains(err.Error(), partialSecret) {
		t.Fatalf("error leaked secret token: %v", err)
	}
}
