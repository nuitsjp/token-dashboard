package agentconfig

import (
	"os"
	"path/filepath"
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

func TestLoadGeneratesMissingTokens(t *testing.T) {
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

	cfg, err := Load(cfgPath)
	if err != nil || cfg.Hub.ReadToken == "" || cfg.Hub.IngestToken != partialSecret {
		t.Fatal("missing or replaced token", err)
	}
	again, err := Load(cfgPath)
	if err != nil || again.Hub != cfg.Hub {
		t.Fatal("token was not persisted", err)
	}
}

func TestLoadUpstreamURLNormalizationAndEnvOverride(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "agent.json")
	content := `{
  "hubId": "work-hub",
  "dataDir": "` + filepath.ToSlash(filepath.Join(dir, "data")) + `",
  "hub": {
    "enabled": true,
    "listen": "127.0.0.1:17322",
    "ingestToken": "lower-in",
    "readToken": "lower-read"
  },
  "upstream": {
    "enabled": true,
    "url": "https://hub.example.ts.net:17321/",
    "ingestToken": "file-upstream-secret"
  }
}`
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvUpstreamIngestToken, "env-upstream-secret")

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Upstream.URL != "https://hub.example.ts.net:17321" {
		t.Fatalf("expected trimmed upstream URL, got %q", cfg.Upstream.URL)
	}
	if cfg.Upstream.IngestToken != "env-upstream-secret" {
		t.Fatalf("expected env upstream token override, got %q", cfg.Upstream.IngestToken)
	}
}

func TestLoadRejectsInvalidUpstreamConfig(t *testing.T) {
	t.Setenv(EnvIngestToken, "in-tok")
	t.Setenv(EnvReadToken, "read-tok")
	t.Setenv(EnvUpstreamIngestToken, "")

	for _, tc := range []struct {
		name     string
		upstream string
	}{
		{"empty url", `{"enabled":true,"url":"","ingestToken":"up-tok"}`},
		{"non-http scheme", `{"enabled":true,"url":"ftp://example.com","ingestToken":"up-tok"}`},
		{"missing host", `{"enabled":true,"url":"https:///path","ingestToken":"up-tok"}`},
		{"missing token", `{"enabled":true,"url":"http://127.0.0.1:17321","ingestToken":""}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			cfgPath := filepath.Join(dir, "agent.json")
			content := `{"hubId":"work-hub","dataDir":"` + filepath.ToSlash(filepath.Join(dir, "data")) + `","hub":{"enabled":true,"listen":"127.0.0.1:17322"},"upstream":` + tc.upstream + `}`
			if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(cfgPath); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestLoadHeadlessCollectorOnlyConfig(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "headless.json")
	content := `{
  "nodeId": "work-win-b",
  "nodeName": "Work Windows B",
  "dataDir": "` + filepath.ToSlash(filepath.Join(dir, "data")) + `",
  "hub": { "enabled": false },
  "collector": { "enabled": true, "collectLimits": false, "pollSeconds": 5 },
  "upstream": { "enabled": true, "url": "http://127.0.0.1:17321" }
}`
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvUpstreamIngestToken, "up-secret")
	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load headless collector: %v", err)
	}
	if cfg.Hub.Enabled || !cfg.Collector.Enabled || cfg.Collector.ShouldCollectLimits() || !cfg.Upstream.Enabled {
		t.Fatalf("unexpected headless config: %+v", cfg)
	}
}
