// Package agentconfig loads and validates configuration for token-dashboard-agent.
package agentconfig

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode"

	"token-monitor-turzx/internal/hubinvite"
	"token-monitor-turzx/internal/hubstore"
	"token-monitor-turzx/internal/hubwire"
)

const (
	DefaultListen          = "0.0.0.0:17321"
	EnvIngestToken         = "TOKEN_DASHBOARD_INGEST_TOKEN"
	EnvReadToken           = "TOKEN_DASHBOARD_READ_TOKEN"
	EnvUpstreamIngestToken = "TOKEN_DASHBOARD_UPSTREAM_INGEST_TOKEN"
)

// Config represents the JSON configuration file of token-dashboard-agent.
type Config struct {
	HubID     string          `json:"hubId"`
	NodeID    string          `json:"nodeId"`
	NodeName  string          `json:"nodeName"`
	DataDir   string          `json:"dataDir"`
	Hub       HubConfig       `json:"hub"`
	Upstream  UpstreamConfig  `json:"upstream"`
	Collector CollectorConfig `json:"collector"`
}

// HubConfig controls the Hub WebSocket server role.
type HubConfig struct {
	Name        string `json:"name,omitempty"`
	Enabled     bool   `json:"enabled"`
	Listen      string `json:"listen"`
	IngestToken string `json:"ingestToken"`
	ReadToken   string `json:"readToken"`
}

// UpstreamConfig controls Outbound Push forwarding to an upstream Hub.
type UpstreamConfig struct {
	Enabled     bool   `json:"enabled"`
	URL         string `json:"url"`
	IngestToken string `json:"ingestToken"`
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
	if cfg.Hub.IngestToken != "" || cfg.Hub.ReadToken != "" || cfg.Upstream.IngestToken != "" {
		if err := checkSecretFilePermissions(info); err != nil {
			return Config{}, err
		}
	}

	if strings.TrimSpace(cfg.DataDir) == "" {
		return Config{}, errors.New("config: dataDir is required")
	}
	if cfg.Hub.Enabled {
		if cfg.HubID != "" && hubstore.ValidateID(cfg.HubID) != nil {
			return Config{}, errors.New("config: hubId must match ^[a-z0-9][a-z0-9._-]{0,63}$")
		}
	}
	return cfg, nil
}

// HubTarget is the non-secret configuration needed for a local status check.
type HubTarget struct {
	ID, Listen, DataDir string
}

// LoadHubTarget inspects the listener without needing the daemon's environment
// or generating missing credentials.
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

// effective reads, validates, and resolves environment overrides for the agent config file.
// Error messages never contain token values.
func effective(path string) (Config, error) {
	cfg, err := readFile(path)
	if err != nil {
		return Config{}, err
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

	if cfg.NodeName == "" {
		cfg.NodeName, err = os.Hostname()
		if err != nil {
			return Config{}, err
		}
	}
	return cfg, nil
}

func (c Config) HubName() string {
	if c.Hub.Name != "" {
		return c.Hub.Name
	}
	return c.NodeName
}

func (c *Config) defaults() {
	if c.Collector.Enabled && c.NodeID == "" {
		c.NodeID = hubwire.NewRoleID()
	}
	if !c.Hub.Enabled {
		return
	}
	if c.HubID == "" {
		c.HubID = hubwire.NewRoleID()
	}
	if c.Hub.Listen == "" {
		c.Hub.Listen = DefaultListen
	}
	if c.Hub.IngestToken == "" {
		c.Hub.IngestToken = rand.Text()
	}
	if c.Hub.ReadToken == "" {
		c.Hub.ReadToken = rand.Text()
	}
}

func Load(path string) (Config, error) {
	cfg, err := effective(path)
	if err != nil {
		return Config{}, err
	}
	before := cfg
	cfg.defaults()
	if err := validate(&cfg); err != nil {
		return Config{}, err
	}
	if cfg.Hub != before.Hub || cfg.NodeID != before.NodeID || cfg.HubID != before.HubID {
		return persist(path, cfg)
	}
	return cfg, nil
}

func validate(cfg *Config) error {
	if !cfg.Hub.Enabled && !cfg.Collector.Enabled {
		cfg.Upstream.Enabled = false
	}
	for _, token := range []string{cfg.Hub.IngestToken, cfg.Hub.ReadToken, cfg.Upstream.IngestToken} {
		if strings.ContainsFunc(token, unicode.IsControl) {
			return errors.New("config: token contains control characters")
		}
	}
	if cfg.Hub.Enabled && (!hubwire.ValidListenAddress(cfg.Hub.Listen) || hubstore.ValidateID(cfg.HubID) != nil) {
		return errors.New("config: invalid hub identity or listen address")
	}
	if cfg.Collector.Enabled {
		if hubstore.ValidateID(cfg.NodeID) != nil {
			return errors.New("config: invalid nodeId")
		}
		if cfg.Collector.PollSeconds < 0 || cfg.Collector.LimitsSeconds < 0 {
			return errors.New("config: collector intervals must be non-negative")
		}
	}
	if cfg.Upstream.Enabled {
		origin, ok := hubinvite.ParseOrigin(cfg.Upstream.URL)
		if !ok {
			return errors.New("config: invalid upstream.url")
		}
		cfg.Upstream.URL = origin
		if cfg.Upstream.IngestToken == "" {
			return errors.New("config: upstream.ingestToken is required when upstream.enabled is true")
		}
	}
	return nil
}
