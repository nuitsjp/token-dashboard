// Package agentconfig loads and validates configuration for token-dashboard-agent.
package agentconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"token-monitor-turzx/internal/hubwire"
	"unicode"

	"token-monitor-turzx/internal/hubstore"
)

const (
	EnvUpdateToken         = "TOKEN_DASHBOARD_UPDATE_TOKEN"
	EnvUpstreamUpdateToken = "TOKEN_DASHBOARD_UPSTREAM_UPDATE_TOKEN"
	EnvIngestToken         = "TOKEN_DASHBOARD_INGEST_TOKEN"
	EnvReadToken           = "TOKEN_DASHBOARD_READ_TOKEN"
	EnvUpstreamIngestToken = "TOKEN_DASHBOARD_UPSTREAM_INGEST_TOKEN"
)

// Config represents the JSON configuration file of token-dashboard-agent.
type Config struct {
	AllowRemoteUpdate bool            `json:"allowRemoteUpdate"`
	AllowRemoteConfig bool            `json:"allowRemoteConfig"`
	HubID             string          `json:"hubId"`
	NodeID            string          `json:"nodeId"`
	NodeName          string          `json:"nodeName"`
	DataDir           string          `json:"dataDir"`
	Hub               HubConfig       `json:"hub"`
	Upstream          UpstreamConfig  `json:"upstream"`
	Collector         CollectorConfig `json:"collector"`
}

// HubConfig controls the Hub WebSocket server role.
type HubConfig struct {
	Enabled     bool   `json:"enabled"`
	Listen      string `json:"listen"`
	IngestToken string `json:"ingestToken"`
	UpdateToken string `json:"updateToken"`
	ReadToken   string `json:"readToken"`
}

// UpstreamConfig controls Outbound Push forwarding to an upstream Hub.
type UpstreamConfig struct {
	Enabled     bool   `json:"enabled"`
	URL         string `json:"url"`
	IngestToken string `json:"ingestToken"`
	UpdateToken string `json:"updateToken"`
}

// CollectorConfig controls local usage collection via tokscale.
type CollectorConfig struct {
	Enabled       bool   `json:"enabled"`
	CollectLimits *bool  `json:"collectLimits,omitempty"`
	TokscalePath  string `json:"tokscalePath,omitempty"`
	PollSeconds   int    `json:"pollSeconds,omitempty"`
	LimitsSeconds int    `json:"limitsSeconds,omitempty"`
}

// ShouldCollectLimits returns true unless collectLimits is explicitly set to false.
func (c CollectorConfig) ShouldCollectLimits() bool {
	return c.CollectLimits == nil || *c.CollectLimits
}

func readFile(path string) (Config, error) {
	if strings.TrimSpace(path) == "" {
		return Config{}, errors.New("config path is required")
	}
	info, err := os.Stat(path)
	if err != nil {
		return Config{}, fmt.Errorf("stat config file: %w", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config file: %w", err)
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, errors.New("parse config file: invalid json")
	}

	// Enforce 0600 on Unix/Linux when any token is stored directly in the config file.
	if cfg.Hub.UpdateToken != "" || cfg.Upstream.UpdateToken != "" || cfg.Hub.IngestToken != "" || cfg.Hub.ReadToken != "" || cfg.Upstream.IngestToken != "" {
		if err := checkSecretFilePermissions(info); err != nil {
			return Config{}, err
		}
	}

	if strings.TrimSpace(cfg.DataDir) == "" {
		return Config{}, errors.New("config: dataDir is required")
	}
	if cfg.Hub.Enabled {
		if err := hubstore.ValidateID(cfg.HubID); err != nil {
			return Config{}, errors.New("config: hubId must match ^[a-z0-9][a-z0-9._-]{0,63}$")
		}
		if strings.TrimSpace(cfg.Hub.Listen) == "" {
			return Config{}, errors.New("config: hub.listen is required when hub.enabled is true")
		}
	}
	return cfg, nil
}

// HubTarget is the non-secret configuration needed for a local status check.
type HubTarget struct {
	ID, Listen, DataDir string
}

// LoadHubTarget also works outside the service's environment. Starting the
// daemon still requires both tokens; inspecting it never authenticates as it.
func LoadHubTarget(path string) (HubTarget, error) {
	cfg, err := readFile(path)
	if err != nil {
		return HubTarget{}, err
	}
	if !cfg.Hub.Enabled {
		return HubTarget{}, errors.New("Hub is disabled in this configuration")
	}
	return HubTarget{ID: cfg.HubID, Listen: cfg.Hub.Listen, DataDir: cfg.DataDir}, nil
}

// Load reads, validates, and resolves environment overrides for the agent config file.
// Error messages never contain token values.
func Load(path string) (Config, error) {
	cfg, err := readFile(path)
	if err != nil {
		return Config{}, err
	}
	if v := os.Getenv(EnvUpdateToken); v != "" {
		cfg.Hub.UpdateToken = v
	}
	if v := os.Getenv(EnvUpstreamUpdateToken); v != "" {
		cfg.Upstream.UpdateToken = v
	}
	if v := os.Getenv(EnvIngestToken); v != "" {
		cfg.Hub.IngestToken = v
	}
	if v := os.Getenv(EnvReadToken); v != "" {
		cfg.Hub.ReadToken = v
	}
	if v := os.Getenv(EnvUpstreamIngestToken); v != "" {
		cfg.Upstream.IngestToken = v
	}

	if err := validate(&cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func validate(cfg *Config) error {
	for _, token := range []string{cfg.Hub.UpdateToken, cfg.Upstream.UpdateToken} {
		if token != "" && (strings.ContainsFunc(token, unicode.IsControl) || strings.TrimSpace(token) != token ||
			token == cfg.Hub.IngestToken || token == cfg.Hub.ReadToken || token == cfg.Upstream.IngestToken) {
			return errors.New("config: use a separate update token without control characters")
		}
	}
	if !cfg.Hub.Enabled && !cfg.Collector.Enabled {
		return errors.New("config: at least one role (hub or collector) must be enabled")
	}
	if cfg.Hub.Enabled {
		if cfg.Hub.IngestToken == "" || cfg.Hub.ReadToken == "" {
			return errors.New("config: hub.ingestToken and hub.readToken are required when hub.enabled is true")
		}
	}
	if cfg.Collector.Enabled {
		if err := hubstore.ValidateID(cfg.NodeID); err != nil {
			return errors.New("config: nodeId must match ^[a-z0-9][a-z0-9._-]{0,63}$")
		}
		if !cfg.Hub.Enabled && !cfg.Upstream.Enabled {
			return errors.New("config: collector requires hub.enabled or upstream.enabled")
		}
		if cfg.Collector.PollSeconds < 0 || cfg.Collector.LimitsSeconds < 0 {
			return errors.New("config: collector intervals must be non-negative")
		}
	}
	if cfg.Upstream.Enabled {
		normalized, err := normalizeUpstreamURL(cfg.Upstream.URL)
		if err != nil {
			return err
		}
		if (cfg.AllowRemoteUpdate || cfg.AllowRemoteConfig || cfg.Upstream.UpdateToken != "") && !hubwire.SecureURL(normalized) {
			return errors.New("config: remote updates require HTTPS or loopback")
		}
		cfg.Upstream.URL = normalized
		if cfg.Upstream.IngestToken == "" {
			return errors.New("config: upstream.ingestToken is required when upstream.enabled is true")
		}
	}
	return nil
}

func normalizeUpstreamURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("config: upstream.url is required when upstream.enabled is true")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", errors.New("config: upstream.url must be a valid http or https URL")
	}
	return strings.TrimRight(trimmed, "/"), nil
}
